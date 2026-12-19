package sheet

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestConvert_SplitChartText locks the text of a chart that crosses a page
// break: under Excel's rules each page writes the chart's text that
// reaches it, so the title at the top of the chart is written on the first
// page alone; under Calc's every page the chart crosses writes all of it,
// under the clip.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/fdo54361.xlsx, a chart cut by the right
//     edge of page 1: Excel writes the categories 2008 to 2011 and the
//     value axis labels on page 1, 2013 and 2014 on page 2, and the cut
//     2012 on both.
//   - probe, xlsx: Calc, printing chart2/external_str_ref.xlsx and
//     chart2/chart-text-can-overlap.xlsx, writes every label and title of
//     the chart on both pages.
func TestConvert_SplitChartText(t *testing.T) {
	for _, excel := range []bool{true, false} {
		sh := &Sheet{Name: "S", Drawings: []Drawing{{
			From: Anchor{}, Width: 300, Height: 1200, Name: "Chart 1",
			Chart: &chart.Chart{Title: &chart.Title{Text: "Sales", Style: chart.TextStyle{Size: 14}}},
		}}}
		doc := newDoc(sh)
		doc.ExcelRules = excel
		out := convert(t, doc, office.Options{})
		if len(out.Pages) != 2 {
			t.Fatalf("excel %v: %d pages, want 2", excel, len(out.Pages))
		}
		first, second := slices.Contains(texts(out.Pages[0]), "Sales"), slices.Contains(texts(out.Pages[1]), "Sales")
		if !first || second != !excel {
			t.Errorf("excel %v: title on page 1 %v, page 2 %v", excel, first, second)
		}
	}
}

// TestConvert_ChartOverlay draws a chart's overlay, the shapes its drawing
// part places on it, over the chart in the chart's box.
func TestConvert_ChartOverlay(t *testing.T) {
	var got typeset.Rect
	overlay := &layout.Picture{Width: 1, Height: 1, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		got = r
		return nil
	}}
	sh := &Sheet{Name: "S", Drawings: []Drawing{{
		From: Anchor{}, Width: 300, Height: 200, Name: "Chart 1",
		Chart:   &chart.Chart{Title: &chart.Title{Text: "Sales", Style: chart.TextStyle{Size: 14}}},
		Overlay: overlay,
	}}}
	convert(t, excelDoc(sh), office.Options{})
	if got.Width != 300 || got.Height != 200 {
		t.Errorf("overlay drawn in %+v, want the chart's 300 by 200 box", got)
	}
}

// TestConvert_LineDrawings locks that a shape of no height or no width, a
// line along a row or a column, is drawn, and one of neither is not; a
// picture of no width shows nothing and is not drawn.
func TestConvert_LineDrawings(t *testing.T) {
	for _, tc := range []struct {
		w, h  float64
		shape bool
		want  bool
	}{{100, 0, true, true}, {0, 100, true, true}, {0, 0, true, false}, {0, 100, false, false}} {
		drawn := false
		pic := &layout.Picture{Width: 1, Height: 1, Vector: func(context.Context, typeset.Rect) []typeset.Fragment {
			drawn = true
			return nil
		}}
		sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "cell", nil)}}}, Drawings: []Drawing{{
			From: Anchor{Row: 1}, Width: tc.w, Height: tc.h, Name: "Line", Picture: pic, Shape: tc.shape,
		}}}
		convert(t, excelDoc(sh), office.Options{})
		if drawn != tc.want {
			t.Errorf("a drawing %v by %v, shape %v, drawn %v, want %v", tc.w, tc.h, tc.shape, drawn, tc.want)
		}
	}
}

// TestConvert_DrawingLinks locks the link a drawing carries: one link
// annotation over the drawing's box on each page it prints on, each in a
// Link element, the first holding the drawing's Figure, which the outline
// entry of a sheet that prints only the drawing names (ISO 14289-2, 8.8).
//
// # Corpus evidence
//
//   - libreoffice/xlsx sc/image_hyperlink.xlsx: the outline entry of a
//     sheet whose only drawing carries a link named no element and failed
//     ISO 14289-2, 8.8.
func TestConvert_DrawingLinks(t *testing.T) {
	sh := &Sheet{Name: "S", Drawings: []Drawing{{
		From: Anchor{}, Width: 300, Height: 1200, Name: "Chart 1", Href: "https://example.com/",
		Chart: &chart.Chart{Title: &chart.Title{Text: "Sales", Style: chart.TextStyle{Size: 14}}},
	}}}
	out := convert(t, excelDoc(sh), office.Options{})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(out.Pages))
	}
	for i, pg := range out.Pages {
		if len(pg.Links) != 1 {
			t.Fatalf("page %d: %d links, want 1", i+1, len(pg.Links))
		}
		l := pg.Links[0]
		if l.URI != "https://example.com/" || l.Rect.Width < 200 || l.Rect.Height < 200 {
			t.Errorf("page %d: link %+v", i+1, l)
		}
		if l.Parent == nil || l.Parent.Role != "Link" {
			t.Errorf("page %d: link parent %+v, want a Link", i+1, l.Parent)
		} else if i == 0 && (len(l.Parent.Kids) != 1 || l.Parent.Kids[0].Role != "Figure") {
			t.Errorf("page 1: link kids %+v, want the Figure", l.Parent.Kids)
		} else if i == 0 && (len(out.Outline) != 1 || out.Outline[0].Dest.Elem != l.Parent.Kids[0]) {
			t.Errorf("outline %+v, want an entry naming the linked Figure", out.Outline)
		}
	}
}

// TestConvert_DrawingLinkIntoTheBook locks that a drawing linked to a place
// in the book links to the page that prints it, as a cell's link does.
func TestConvert_DrawingLinkIntoTheBook(t *testing.T) {
	a := &Sheet{Name: "A", Drawings: []Drawing{{
		From: Anchor{}, Width: 100, Height: 50, Name: "Picture 1", Href: "#Other!A1",
		Picture: &layout.Picture{Width: 1, Height: 1, Source: &typeset.ImageSource{Width: 1, Height: 1}},
	}}}
	b := &Sheet{Name: "Other", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "target", nil)}}}}
	doc := excelDoc(a)
	b.DefaultColumnWidth, b.DefaultRowHeight, b.Page = 64, 12.78, a4()
	doc.Sheets = append(doc.Sheets, b)
	out := convert(t, doc, office.Options{})
	if len(out.Pages) != 2 || len(out.Pages[0].Links) != 1 {
		t.Fatalf("%d pages, first with %d links, want 2 and 1", len(out.Pages), len(out.Pages[0].Links))
	}
	if l := out.Pages[0].Links[0]; l.URI != "" || l.Dest == nil || l.Dest.Page != 2 || l.Contents != "Other!A1" {
		t.Errorf("link %+v, want one to page 2 described Other!A1", l)
	}
}

// TestConvert_ShapeTextOnThePagesItShows locks that a shape cut by a page
// break writes on each page only the text that shows there: a run under a
// clip that ends before the break is written on the first page alone, a
// run at the shape's foot on the second alone. A run the page's clip
// hides draws nothing, and a reader of that page must not find it.
//
// # Corpus evidence
//
//   - poi/xlsx spreadsheet/56514.xlsx: a text box crossing the right edge
//     of page 1 wrote its last letter, "t", on page 2 outside the cells
//     the page shows; Excel's page 2 holds no text.
//   - litho/xlsx groups_connectors: the "A" and "End" of shapes on page 1
//     were written again on page 2, where Excel writes "B" and "Grouped
//     shapes" alone.
func TestConvert_ShapeTextOnThePagesItShows(t *testing.T) {
	run := func(s string, x, y float64) *typeset.Text {
		tx := &typeset.Text{Size: 12, Color: typeset.Black, Origin: typeset.Point{X: x, Y: y}}
		for i, r := range s {
			tx.Glyphs = append(tx.Glyphs, typeset.Glyph{GID: 1, X: float64(i) * 6, Text: string(r)})
		}
		return tx
	}
	pic := &layout.Picture{Width: 1, Height: 1, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{
			&typeset.Group{
				Transform: typeset.Identity, Opacity: 1,
				Clip:    &typeset.Path{Ops: rectOps(r.X, r.Y, r.Width, 100), Fill: &typeset.Fill{}},
				Content: []typeset.Fragment{run("Head", r.X+10, r.Y+50)},
			},
			run("Foot", r.X+10, r.Y+r.Height-20),
		}
	}}
	sh := &Sheet{Name: "S", Drawings: []Drawing{{
		From: Anchor{}, Width: 300, Height: 1200, Name: "Box", Alt: "Box", Picture: pic, Shape: true,
	}}}
	out := convert(t, excelDoc(sh), office.Options{})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(out.Pages))
	}
	for i, want := range [][]string{{"Head"}, {"Foot"}} {
		if got := texts(out.Pages[i]); !slices.Equal(got, want) {
			t.Errorf("page %d: text %q, want %q", i+1, got, want)
		}
	}
}

// TestInBlackAndWhite draws a shape's solid fill white and its line and
// text black, keeping their opacity and the shape it was given.
func TestInBlackAndWhite(t *testing.T) {
	orange := typeset.Color{R: 1, G: 0.65, A: 0.5}
	path := &typeset.Path{Fill: &typeset.Fill{Color: orange}, Stroke: &typeset.Stroke{Color: typeset.Color{G: 1, A: 1}, Width: 2}}
	txt := &typeset.Text{Color: typeset.Color{B: 1, A: 1}}
	out := inBlackAndWhite([]typeset.Fragment{&typeset.Group{Content: []typeset.Fragment{path, txt}}})
	g := out[0].(*typeset.Group)
	p, x := g.Content[0].(*typeset.Path), g.Content[1].(*typeset.Text)
	if p.Fill.Color != (typeset.Color{R: 1, G: 1, B: 1, A: 0.5}) || p.Stroke.Color != (typeset.Color{A: 1}) || p.Stroke.Width != 2 || x.Color != (typeset.Color{A: 1}) {
		t.Errorf("fill %+v, line %+v, text %+v", p.Fill.Color, p.Stroke, x.Color)
	}
	if path.Fill.Color != orange || txt.Color.B != 1 {
		t.Error("the shape given was changed")
	}
}

// TestConvert_ShapePathsOnThePagesTheyReach locks that a shape cut by a
// page break writes each of its paths on the pages the path reaches and
// nowhere else: a square at the shape's head on the first page alone, one
// at its foot on the second alone, and a frame round the whole shape on
// both.
func TestConvert_ShapePathsOnThePagesTheyReach(t *testing.T) {
	red, blue := typeset.Color{R: 1, A: 1}, typeset.Color{B: 1, A: 1}
	pic := &layout.Picture{Width: 1, Height: 1, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{
			&typeset.Path{Ops: rectOps(r.X+10, r.Y+10, 20, 20), Fill: &typeset.Fill{Color: red}},
			&typeset.Path{Ops: rectOps(r.X+10, r.Y+r.Height-30, 20, 20), Fill: &typeset.Fill{Color: blue}},
			&typeset.Path{Ops: rectOps(r.X, r.Y, r.Width, r.Height), Stroke: &typeset.Stroke{Color: typeset.Black, Width: 1}},
		}
	}}
	sh := &Sheet{Name: "S", Drawings: []Drawing{{
		From: Anchor{}, Width: 300, Height: 1200, Name: "Box", Picture: pic, Shape: true,
	}}}
	out := convert(t, excelDoc(sh), office.Options{})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(out.Pages))
	}
	for i, want := range [][]string{{"red", "frame"}, {"blue", "frame"}} {
		var got []string
		walkPaths(out.Pages[i].Content, func(p *typeset.Path) {
			switch {
			case p.Fill != nil && p.Fill.Color == red:
				got = append(got, "red")
			case p.Fill != nil && p.Fill.Color == blue:
				got = append(got, "blue")
			case p.Stroke != nil && p.Fill == nil:
				got = append(got, "frame")
			}
		})
		if !slices.Equal(got, want) {
			t.Errorf("page %d: paths %q, want %q", i+1, got, want)
		}
	}
}

// walkPaths calls f on every path of frags, those inside groups included.
func walkPaths(frags []typeset.Fragment, f func(*typeset.Path)) {
	for _, fr := range frags {
		switch v := fr.(type) {
		case *typeset.Path:
			f(v)
		case *typeset.Group:
			walkPaths(v.Content, f)
		}
	}
}

// TestPageCull locks what a region of a page leaves out of a drawing: a
// fragment nothing of whose paint, its stroke's reach and the transforms
// above it included, comes within the margin of the printed area, and a
// group all of whose content is left out. A fragment that reaches it, or
// whose bounds are not numbers, stays.
func TestPageCull(t *testing.T) {
	shown := typeset.Rect{X: 0, Y: 0, Width: 100, Height: 100}
	sq := func(x, y float64) []typeset.PathOp { return rectOps(x, y, 10, 10) }
	fill := &typeset.Fill{Color: typeset.Black}
	pen := func(w float64, c typeset.LineCap, j typeset.LineJoin, miter float64) *typeset.Stroke {
		return &typeset.Stroke{Color: typeset.Black, Width: w, Cap: c, Join: j, Miter: miter}
	}
	for _, tc := range []struct {
		name string
		f    typeset.Fragment
		kept bool
	}{
		{"fill inside", &typeset.Path{Ops: sq(40, 40), Fill: fill}, true},
		{"fill across the edge", &typeset.Path{Ops: sq(95, 40), Fill: fill}, true},
		{"fill within the margin", &typeset.Path{Ops: sq(101.5, 40), Fill: fill}, true},
		{"fill past the margin", &typeset.Path{Ops: sq(102.5, 40), Fill: fill}, false},
		{"fill far below", &typeset.Path{Ops: sq(40, 500), Fill: fill}, false},
		{"round stroke reaching in", &typeset.Path{Ops: sq(106, 40), Stroke: pen(10, typeset.RoundCap, typeset.RoundJoin, 0)}, true},
		{"round stroke short of it", &typeset.Path{Ops: sq(108, 40), Stroke: pen(10, typeset.RoundCap, typeset.RoundJoin, 0)}, false},
		{"square cap reaching in", &typeset.Path{Ops: sq(108, 40), Stroke: pen(10, typeset.SquareCap, typeset.RoundJoin, 0)}, true},
		{"miter join of the default limit", &typeset.Path{Ops: sq(150, 40), Stroke: pen(10, typeset.ButtCap, typeset.MiterJoin, 0)}, true},
		{"miter join past its limit", &typeset.Path{Ops: sq(150, 40), Stroke: pen(10, typeset.ButtCap, typeset.MiterJoin, 4)}, false},
		{"hairline within the margin", &typeset.Path{Ops: sq(101, 40), Stroke: pen(0, typeset.ButtCap, typeset.BevelJoin, 0)}, true},
		{"curve control point reaching in", &typeset.Path{Ops: []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 120, Y: 40}}}, {Kind: typeset.CurveTo, P: [3]typeset.Point{{X: 90, Y: 40}, {X: 90, Y: 50}, {X: 120, Y: 50}}}}, Fill: fill}, true},
		{"point not a number", &typeset.Path{Ops: []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: math.NaN(), Y: 500}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 500, Y: 500}}}}, Fill: fill}, true},
		{"pen not a number", &typeset.Path{Ops: sq(500, 500), Stroke: pen(math.Inf(1), typeset.ButtCap, typeset.BevelJoin, 0)}, true},
		{"picture outside", &typeset.Image{Rect: typeset.Rect{X: 300, Y: 0, Width: 50, Height: 50}}, false},
		{"picture inside", &typeset.Image{Rect: typeset.Rect{X: 30, Y: 0, Width: 50, Height: 50}}, true},
		{"text outside, kept without text", &typeset.Text{Size: 10, Origin: typeset.Point{X: 500, Y: 500}, Glyphs: []typeset.Glyph{{GID: 1}}}, true},
		{"group moving a square in", &typeset.Group{Transform: typeset.Matrix{A: 1, D: 1, E: -460}, Content: []typeset.Fragment{&typeset.Path{Ops: sq(500, 40), Fill: fill}}}, true},
		{"group scaling a square out", &typeset.Group{Transform: typeset.Matrix{A: 20, D: 20}, Content: []typeset.Fragment{&typeset.Path{Ops: sq(6, 0), Fill: fill}}}, false},
		{"group whose clip misses the region", &typeset.Group{Clip: &typeset.Path{Ops: sq(300, 0)}, Content: []typeset.Fragment{&typeset.Path{Ops: rectOps(0, 0, 400, 100), Fill: fill}}}, false},
		{"group of nothing kept", &typeset.Group{Transform: typeset.Matrix{A: 1, D: 1, E: 900}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := []typeset.Fragment{tc.f}
			got, culled := pageCull{pad: drawnPad(1)}.part(in, typeset.Identity, shown)
			if culled == tc.kept || (len(got) == 1) != tc.kept {
				t.Errorf("kept %v (culled %v), want %v", len(got) == 1, culled, tc.kept)
			}
		})
	}
	t.Run("group kept in part", func(t *testing.T) {
		in, out := &typeset.Path{Ops: sq(40, 40), Fill: fill}, &typeset.Path{Ops: sq(400, 40), Fill: fill}
		g := &typeset.Group{Opacity: 0.5, Blend: typeset.BlendMultiply, Clip: &typeset.Path{Ops: rectOps(0, 0, 1000, 1000)}, Content: []typeset.Fragment{in, out}}
		got, culled := pageCull{pad: drawnPad(1)}.part([]typeset.Fragment{g}, typeset.Identity, shown)
		if !culled || len(got) != 1 {
			t.Fatalf("got %d fragments, culled %v", len(got), culled)
		}
		ng := got[0].(*typeset.Group)
		if ng == g || ng.Opacity != 0.5 || ng.Blend != typeset.BlendMultiply || ng.Clip != g.Clip || len(ng.Content) != 1 || ng.Content[0] != in {
			t.Errorf("group %+v", ng)
		}
		if len(g.Content) != 2 {
			t.Error("the group given was changed")
		}
	})
	t.Run("zoom", func(t *testing.T) {
		// At a tenth of the size, the margin is ten times as wide in the
		// cells' coordinates.
		got, _ := pageCull{pad: drawnPad(0.1)}.part([]typeset.Fragment{&typeset.Path{Ops: sq(115, 40), Fill: fill}}, typeset.Identity, shown)
		if len(got) != 1 {
			t.Error("a square within the margin at zoom 0.1 was left out")
		}
		if math.IsInf(drawnPad(0), 1) == false {
			t.Error("a zoom of 0 culls")
		}
	})
	t.Run("nothing left out", func(t *testing.T) {
		in := []typeset.Fragment{
			&typeset.Path{Ops: sq(40, 40), Fill: fill},
			&typeset.Group{Clip: &typeset.Path{Ops: sq(0, 0)}, Content: []typeset.Fragment{&typeset.Path{Ops: sq(0, 0), Fill: fill}}},
		}
		c := pageCull{text: true, pad: drawnPad(1)}
		var got []typeset.Fragment
		var culled bool
		allocs := testing.AllocsPerRun(10, func() { got, culled = c.part(in, typeset.Identity, shown) })
		if culled || &got[0] != &in[0] {
			t.Error("a drawing left whole was copied")
		}
		if allocs > 0 {
			t.Errorf("%v allocations, want none", allocs)
		}
	})
}

// TestPlan_DrawingReach locks the pages of a drawing that paints past its
// anchors ([Drawing.Reach]): a page its painted box reaches past a manual
// break prints, and draws the drawing in the anchors' box it is given;
// one that paints within its anchors prints a page alone.
//
// # Corpus evidence
//
//   - probe, xlsx: x61a-painted-extent prints a second page for each of
//     six rectangles anchored above a page break that paint past it.
func TestPlan_DrawingReach(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reach float64
		want  int
	}{{"within", 0, 1}, {"past", 20, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			var drawn []typeset.Rect
			pic := &layout.Picture{Width: 40, Height: 20, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
				drawn = append(drawn, r)
				return []typeset.Fragment{&typeset.Path{Ops: rectOps(r.X, r.Y+r.Height, r.Width, tc.reach), Fill: &typeset.Fill{Color: typeset.Color{A: 1}}}}
			}}
			sh := &Sheet{Name: "S", Page: a4(), Rows: []Row{{Index: 0, Cells: []Cell{numCell(0, 1, nil)}}}}
			sh.Page.RowBreaks = []int{16}
			d := Drawing{From: Anchor{Row: 10}, To: &Anchor{Row: 15, Column: 1, DY: 5}, Shape: true, Picture: pic}
			if tc.reach > 0 {
				d.Reach = func(_ context.Context, box typeset.Rect) []typeset.Rect {
					return []typeset.Rect{{X: box.X, Y: box.Y, Width: box.Width, Height: box.Height + tc.reach}}
				}
			}
			sh.Drawings = []Drawing{d}
			doc := newDoc(sh)
			doc.ExcelRules = true
			if n := len(convert(t, doc, office.Options{}).Pages); n != tc.want || len(drawn) != tc.want {
				t.Errorf("%d pages, drawn %d times, want %d", n, len(drawn), tc.want)
			}
		})
	}
}

// TestPlan_DrawingReachesApart locks the pages of a drawing that reaches
// two boxes ([Drawing.Reach]): a page beside one, below the other, that
// their union alone reaches does not print.
//
// # Corpus evidence
//
//   - probe, xlsx: x63a-painted-extent-bounds's textwide, an unfilled
//     text box B12:H16 whose lines run in column B past a row break, with
//     a column break after E, prints three pages: not F to H below the
//     break.
func TestPlan_DrawingReachesApart(t *testing.T) {
	pic := &layout.Picture{Width: 40, Height: 20, Vector: func(context.Context, typeset.Rect) []typeset.Fragment { return nil }}
	sh := &Sheet{Name: "S", Page: a4(), Rows: []Row{{Index: 0, Cells: []Cell{numCell(0, 1, nil)}}}}
	sh.Page.RowBreaks, sh.Page.ColumnBreaks = []int{19}, []int{5}
	sh.Drawings = []Drawing{{From: Anchor{Row: 11, Column: 1}, To: &Anchor{Row: 16, Column: 8}, Shape: true, Picture: pic,
		Reach: func(_ context.Context, box typeset.Rect) []typeset.Rect {
			return []typeset.Rect{box, {X: box.X, Y: box.Y, Width: 20, Height: box.Height + 100}}
		}}}
	doc := newDoc(sh)
	doc.ExcelRules = true
	if n := len(convert(t, doc, office.Options{}).Pages); n != 3 {
		t.Errorf("%d pages, want 3", n)
	}
}

// TestDrawingCells_Reach locks the cells a drawing with a Reach covers:
// the rows its painted box reaches, on a sheet printed at its scale and
// on one fitted to a page across, whose fit counts them.
//
// # Corpus evidence
//
//   - litho/xlsx: shapes_textboxes, fitted to a page, prints its turned
//     box whole below the last row its cells and anchors reach.
func TestDrawingCells_Reach(t *testing.T) {
	for _, fit := range []bool{false, true} {
		sh := &Sheet{Name: "S", Page: a4()}
		if fit {
			sh.Page.Scale, sh.Page.FitWidth = 0, 1
		}
		sh.Drawings = []Drawing{{From: Anchor{Row: 10}, To: &Anchor{Row: 15, Column: 1}, Shape: true, Reach: func(_ context.Context, box typeset.Rect) []typeset.Rect {
			return []typeset.Rect{{X: box.X, Y: box.Y, Width: box.Width, Height: box.Height + 20}}
		}}}
		doc := newDoc(sh)
		doc.ExcelRules = true
		g := newGrid(t.Context(), doc, sh)
		// The anchors end at the top of row 15; 20 points more, at
		// 12.78-point rows, reach into row 16.
		if r, ok := g.drawingCells(t.Context(), &sh.Drawings[0]); !ok || r.LastRow != 16 {
			t.Errorf("fitted %t: cells %+v %t, want last row 16", fit, r, ok)
		}
	}
}
