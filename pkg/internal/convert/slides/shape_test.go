package slides

import (
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// paths returns the paths of a page with the transforms they sit under.
func paths(frags []typeset.Fragment, m typeset.Matrix, out *[]placedPath) {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Path:
			*out = append(*out, placedPath{v, m})
		case *typeset.Group:
			t := v.Transform
			if t == (typeset.Matrix{}) {
				t = typeset.Identity
			}
			paths(v.Content, then(t, m), out)
		}
	}
}

type placedPath struct {
	p *typeset.Path
	m typeset.Matrix
}

// bounds returns the page bounding box of a placed path.
func (pp placedPath) bounds() typeset.Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range pp.p.Ops {
		n := 1
		if op.Kind == typeset.CurveTo {
			n = 3
		}
		if op.Kind == typeset.ClosePath {
			continue
		}
		for _, q := range op.P[:n] {
			x, y := apply(pp.m, q.X, q.Y)
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

func rectNear(a, b typeset.Rect, tol float64) bool {
	return near(a.X, b.X, tol) && near(a.Y, b.Y, tol) && near(a.Width, b.Width, tol) && near(a.Height, b.Height, tol)
}

var red = css.Color{R: 1, A: 1}

func TestShape_Geometry(t *testing.T) {
	solid := Fill{Kind: FillSolid, Color: red}
	for _, tc := range []struct {
		name string
		sh   *Shape
		want typeset.Rect
	}{
		{"plain", &Shape{Box: typeset.Rect{X: 100, Y: 100, Width: 200, Height: 100}, Fill: solid}, typeset.Rect{X: 100, Y: 100, Width: 200, Height: 100}},
		// p3.pptx: a 200 by 100 box at 400, 300 turned 90 degrees about its
		// centre covers 450..550 by 250..450.
		{"rot90", &Shape{Box: typeset.Rect{X: 400, Y: 300, Width: 200, Height: 100}, Rotation: 90, Fill: solid}, typeset.Rect{X: 450, Y: 250, Width: 100, Height: 200}},
		{"flip", &Shape{Box: typeset.Rect{X: 10, Y: 20, Width: 30, Height: 40}, FlipH: true, FlipV: true, Fill: solid}, typeset.Rect{X: 10, Y: 20, Width: 30, Height: 40}},
		{"group", &Shape{
			Kind: KindGroup, Box: typeset.Rect{X: 100, Y: 100, Width: 200, Height: 200}, Child: typeset.Rect{Width: 100, Height: 100},
			Kids: []*Shape{{Box: typeset.Rect{X: 50, Y: 50, Width: 50, Height: 25}, Fill: solid}},
		}, typeset.Rect{X: 200, Y: 200, Width: 100, Height: 50}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pg := convert(t, deck(&Slide{Shapes: []*Shape{tc.sh}}), office.Options{}).Pages[0]
			var ps []placedPath
			paths(pg.Content, typeset.Identity, &ps)
			if len(ps) != 1 {
				t.Fatalf("%d paths", len(ps))
			}
			if got := ps[0].bounds(); !rectNear(got, tc.want, 0.01) {
				t.Errorf("bounds %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestShape_TextTurns checks that text turns with its shape, a vertical
// flip turning it half a turn and a horizontal one leaving it (p3.pptx).
func TestShape_TextTurns(t *testing.T) {
	mk := func(rot float64, fh, fv bool) *Shape {
		s := box(100, 300, 200, 100, para("T", arial(20)))
		s.Rotation, s.FlipH, s.FlipV = rot, fh, fv
		return s
	}
	for _, tc := range []struct {
		name string
		sh   *Shape
		x, y float64
	}{
		// The baseline stands 19.44 points below the top of the turned box
		// ([powerPointSingleAscent]).
		{"flipH", mk(0, true, false), 100, 319.44},
		{"flipV", mk(0, false, true), 300, 380.56},
		{"rot90", mk(90, false, false), 230.56, 250},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pg := convert(t, deck(&Slide{Shapes: []*Shape{tc.sh}}), office.Options{}).Pages[0]
			if r := find(t, pg, "T"); !near(r.x, tc.x, 0.2) || !near(r.y, tc.y, 0.2) {
				t.Errorf("T at %.2f, %.2f, want %v, %v", r.x, r.y, tc.x, tc.y)
			}
		})
	}
}

func TestShape_Fills(t *testing.T) {
	box := typeset.Rect{X: 0, Y: 0, Width: 200, Height: 100}
	b := &builder{warned: map[string]bool{}}
	ops := rectOps(box)
	lin := b.fill(&Fill{Kind: FillGradient, Gradient: &Gradient{Stops: []Stop{{0.2, red}, {1, css.Color{B: 1, A: 1}}}}}, box, ops, shape.FillNorm)
	sh := lin[0].(*typeset.Path).Fill.Shading
	if sh.Kind != typeset.Axial || !near(sh.From.X, 0, 1e-9) || !near(sh.To.X, 200, 1e-9) || len(sh.Stops) != 3 || sh.Stops[0].Offset != 0 {
		t.Errorf("linear shading %+v", sh)
	}
	down := b.fill(&Fill{Kind: FillGradient, Gradient: &Gradient{Angle: 90, Stops: []Stop{{0, red}, {1, red}}}}, box, ops, shape.FillNorm)
	if sh := down[0].(*typeset.Path).Fill.Shading; !near(sh.From.Y, 0, 1e-9) || !near(sh.To.Y, 100, 1e-9) {
		t.Errorf("downward shading %+v", sh)
	}
	rad := b.fill(&Fill{Kind: FillGradient, Gradient: &Gradient{Radial: true, Stops: []Stop{{0, red}, {1, red}}}}, box, ops, shape.FillNorm)
	// The engine draws a radial gradient as the unit circle mapped onto
	// the ellipse through the box's corners, centred on the box.
	if sh := rad[0].(*typeset.Path).Fill.Shading; sh.Kind != typeset.Radial || !near(sh.Transform.E, 100, 1e-9) || !near(sh.Transform.F, 50, 1e-9) ||
		!near(sh.Transform.A, 200/math.Sqrt2, 1e-9) || !near(sh.Transform.D, 100/math.Sqrt2, 1e-9) {
		t.Errorf("radial shading %+v", sh)
	}
	off := b.fill(&Fill{Kind: FillGradient, Gradient: &Gradient{Radial: true, CenterX: 0.25, CenterY: 1, Stops: []Stop{{0, red}, {1, red}}}}, box, ops, shape.FillNorm)
	if sh := off[0].(*typeset.Path).Fill.Shading; !near(sh.Transform.E, 50, 1e-9) || !near(sh.Transform.F, 100, 1e-9) || !near(sh.Transform.A, 200/math.Sqrt2, 1e-9) {
		t.Errorf("off-centre radial shading %+v", sh)
	}
	// PowerPoint prints a circle path gradient as the circle through the
	// corners of its tile rectangle, centred on it, whatever its centre.
	circ := b.fill(&Fill{Kind: FillGradient, Gradient: &Gradient{Radial: true, Circle: true, CenterX: 1, CenterY: 1, Stops: []Stop{{0, red}, {1, red}}}}, box, ops, shape.FillNorm)
	if sh := circ[0].(*typeset.Path).Fill.Shading; !near(sh.Transform.E, 100, 1e-9) || !near(sh.Transform.F, 50, 1e-9) ||
		!near(sh.Transform.A, math.Hypot(200, 100)/2, 1e-9) || !near(sh.Transform.D, sh.Transform.A, 1e-9) {
		t.Errorf("circle shading %+v", sh)
	}
	tiled := b.fill(&Fill{Kind: FillGradient, Gradient: &Gradient{Radial: true, Circle: true, Tile: [4]float64{-1, -1, 0, 0}, Stops: []Stop{{0, red}, {1, red}}}}, box, ops, shape.FillNorm)
	if sh := tiled[0].(*typeset.Path).Fill.Shading; !near(sh.Transform.E, 0, 1e-9) || !near(sh.Transform.F, 0, 1e-9) || !near(sh.Transform.A, math.Hypot(400, 200)/2, 1e-9) {
		t.Errorf("tiled circle shading %+v", sh)
	}
	// A rect path gradient is four shaded triangles meeting at the centre.
	rect := b.fill(&Fill{Kind: FillGradient, Gradient: &Gradient{Radial: true, Rect: true, CenterX: 1, CenterY: 1, Stops: []Stop{{0, red}, {1, red}}}}, box, ops, shape.FillNorm)
	if g, ok := rect[0].(*typeset.Group); !ok || len(g.Content) != 4 {
		t.Errorf("rect gradient %+v", rect)
	} else if sh := g.Content[0].(*typeset.Path).Fill.Shading; sh.Kind != typeset.Axial || !near(sh.From.X, 100, 1e-9) || !near(sh.From.Y, 50, 1e-9) {
		t.Errorf("rect gradient's first triangle %+v", sh)
	}
	bordered := b.fill(&Fill{Kind: FillGradient, Gradient: &Gradient{Border: 0.5, Stops: []Stop{{0, red}, {1, css.Color{B: 1, A: 1}}}}}, box, ops, shape.FillNorm)
	if st := bordered[0].(*typeset.Path).Fill.Shading.Stops; len(st) != 3 || st[1].Offset != 0.5 || st[1].Color != st[0].Color || st[2].Offset != 1 {
		t.Errorf("bordered stops %+v", st)
	}
	// narVert is Impress's hatch of vertical lines 0.5 millimetre apart:
	// 141 or 142 lines across the 200-point box, over the background.
	pat := b.fill(&Fill{Kind: FillPattern, Pattern: "narVert", Color: red, Background: css.Color{A: 1}}, box, ops, shape.FillNorm)
	if len(pat) != 2 {
		t.Fatalf("pattern %+v", pat)
	}
	if bg, ok := pat[0].(*typeset.Path); !ok || bg.Fill == nil || bg.Fill.Color.A != 1 {
		t.Errorf("pattern background %+v", pat[0])
	}
	if g, ok := pat[1].(*typeset.Group); !ok || g.Clip == nil || len(g.Content) != 1 {
		t.Errorf("pattern %+v", pat)
	} else if l := g.Content[0].(*typeset.Path); l.Stroke == nil || l.Stroke.Width != 0.1 || inside(l.Ops, -0.01, 200) < 141 || !near(l.Ops[0].P[0].X, l.Ops[1].P[0].X, 1e-9) {
		t.Errorf("hatch lines %d, stroke %+v", len(l.Ops), l.Stroke)
	}
	unknown := b.fill(&Fill{Kind: FillPattern, Pattern: "nope", Color: red}, box, ops, shape.FillNorm)
	if p, ok := unknown[0].(*typeset.Path); !ok || p.Fill.Color.A != 0.5 || len(b.warnings) != 1 {
		t.Errorf("unknown pattern %+v, warnings %v", unknown, b.warnings)
	}
	pic := tinyPicture(t)
	pic.Width, pic.Height = 8, 8
	tiles := b.fill(&Fill{Kind: FillPicture, Tile: true, Picture: pic}, box, ops, shape.FillNorm)
	if g := tiles[0].(*typeset.Group); len(g.Content) != 1 {
		t.Errorf("%d fragments, want one path filled by a tiling pattern", len(g.Content))
	} else if p := g.Content[0].(*typeset.Path); p.Fill == nil || p.Fill.Tiling == nil || p.Fill.Tiling.Width != 8 || p.Fill.Tiling.XStep != 8 || len(p.Fill.Tiling.Content) != 1 {
		t.Errorf("tiled fill %+v, want one 8-point cell of the picture", p.Fill)
	}
}

// TestShape_TiledFillRule checks a tile rule: the cell scaled, placed by
// the rule's alignment and offsets; and that a fill past maxTileCells is
// stretched with a warning.
func TestShape_TiledFillRule(t *testing.T) {
	b := &builder{warned: map[string]bool{}}
	box := typeset.Rect{X: 10, Y: 20, Width: 200, Height: 100}
	ops := rectOps(box)
	pic := tinyPicture(t)
	pic.Width, pic.Height = 8, 8
	tiling := func(rule *TileRule) *typeset.Tiling {
		t.Helper()
		frags := b.fill(&Fill{Kind: FillPicture, Tile: true, TileRule: rule, Picture: pic}, box, ops, shape.FillNorm)
		p := frags[0].(*typeset.Group).Content[0].(*typeset.Path)
		if p.Fill == nil || p.Fill.Tiling == nil {
			t.Fatalf("fill %+v, want a tiling pattern", p.Fill)
		}
		return p.Fill.Tiling
	}
	tl := tiling(&TileRule{ScaleX: 0.5, ScaleY: 0.25, OffsetX: 3})
	if tl.Width != 4 || tl.Height != 2 || len(tl.Content) != 1 || tl.Transform.E != 13 || tl.Transform.F != 20 {
		t.Errorf("scaled %+v, want one 4 by 2 cell at (13, 20)", tl)
	}
	al := tiling(&TileRule{ScaleX: 1, ScaleY: 1, AlignX: 1, AlignY: 0.5})
	if al.Width != 8 || al.Transform.E != 202 || al.Transform.F != 66 {
		t.Errorf("aligned %+v, want the first tile at the right middle (202, 66)", al)
	}
	tiny := b.fill(&Fill{Kind: FillPicture, Tile: true, TileRule: &TileRule{ScaleX: 0.001, ScaleY: 0.001}, Picture: pic}, box, ops, shape.FillNorm)
	if img, ok := tiny[0].(*typeset.Group).Content[0].(*typeset.Image); !ok || img.Rect != box {
		t.Errorf("tiles past the cap %+v, want the picture stretched", tiny[0].(*typeset.Group).Content)
	}
	if len(b.warnings) != 1 {
		t.Errorf("warnings %v, want the stretched tiles'", b.warnings)
	}
}

func TestShape_Arrowheads(t *testing.T) {
	b := &builder{warned: map[string]bool{}}
	for _, tc := range []struct {
		kind ArrowKind
		// docked reports a line shortened to meet its arrowhead.
		docked bool
	}{
		{ArrowNone, false},
		{ArrowTriangle, true},
		{ArrowOpen, true},
		{ArrowOval, true},
	} {
		l := &Line{Width: 1, Color: red, Tail: Arrow{Kind: tc.kind}}
		out := b.stroke(l, lineOps(0, 0, 100, 0))
		if len(out) < 1 || (tc.kind != ArrowNone && len(out) < 2) {
			t.Errorf("kind %d: %d fragments", tc.kind, len(out))
			continue
		}
		end := out[0].(*typeset.Path).Ops[1].P[0].X
		if tc.docked && (math.IsNaN(end) || end >= 100) || !tc.docked && !near(end, 100, 1e-9) {
			t.Errorf("kind %d: line ends at %v", tc.kind, end)
		}
		if tc.kind == ArrowTriangle {
			// The arrowhead's tip sits at the line's end.
			tip := 0.0
			for _, op := range out[1].(*typeset.Path).Ops {
				for _, pt := range op.P {
					tip = max(tip, pt.X)
				}
			}
			if !near(tip, 100, 1e-6) {
				t.Errorf("tip at %v", tip)
			}
		}
	}
	if out := b.stroke(&Line{Width: 2, Color: red, Dash: []float64{4, 2}, Head: Arrow{Kind: ArrowTriangle}}, rectOps(typeset.Rect{Width: 5, Height: 5})); len(out) != 1 || len(out[0].(*typeset.Path).Stroke.Dash) != 2 {
		t.Errorf("closed dashed outline %+v", out)
	}
}

// TestShape_PaintedLine checks that a gradient line paints its stroke's
// outline with the gradient over the outline's bounds, filled by the
// nonzero rule, and that a gradient line with an arrowhead is stroked in
// its colour.
func TestShape_PaintedLine(t *testing.T) {
	b := &builder{warned: map[string]bool{}}
	g := &Fill{Kind: FillGradient, Gradient: &Gradient{Stops: []Stop{{0, red}, {1, css.Color{B: 1, A: 1}}}}}
	out := b.stroke(&Line{Width: 4, Color: red, Paint: g}, rectOps(typeset.Rect{X: 10, Y: 10, Width: 100, Height: 50}))
	if len(out) != 1 {
		t.Fatalf("fragments %+v", out)
	}
	p, ok := out[0].(*typeset.Path)
	if !ok || p.Stroke != nil || p.Fill == nil || p.Fill.Shading == nil || p.Fill.Rule != typeset.NonZero {
		t.Fatalf("path %+v, want the stroke's outline filled with a shading", out[0])
	}
	if sh := p.Fill.Shading; !near(sh.From.X, 10, 1e-9) || !near(sh.To.X, 110, 1e-9) {
		t.Errorf("shading from %v to %v, want across the outline's bounds", sh.From, sh.To)
	}
	arrowed := b.stroke(&Line{Width: 4, Color: red, Paint: g, Tail: Arrow{Kind: ArrowTriangle}}, lineOps(0, 0, 100, 0))
	if p, ok := arrowed[0].(*typeset.Path); !ok || p.Stroke == nil {
		t.Errorf("arrowed gradient line %+v, want a solid stroke", arrowed[0])
	}
}

// TestShape_TableGrows checks that a row grows to the text of its cells.
func TestShape_TableGrows(t *testing.T) {
	cell := func(s string) TableCell {
		return TableCell{Text: &TextBody{Paragraphs: []Paragraph{para(s, arial(20))}, Wrap: true}, Borders: [4]Line{css.Bottom: {Width: 1, Color: red}}}
	}
	tbl := &Shape{Kind: KindTable, Box: typeset.Rect{X: 0, Y: 0, Width: 200, Height: 20}, Table: &Table{
		ColumnWidths: []float64{100, 100},
		Rows: []TableRow{
			{Height: 10, Cells: []TableCell{cell("one two three four"), cell("x")}},
			{Height: 10, Cells: []TableCell{cell("y"), cell("z")}},
		},
	}}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{tbl}}), office.Options{})
	z := find(t, pg.Pages[0], "z")
	// "one two three four" wraps to two 24-point lines.
	if !near(z.y, 48+19.44, 0.3) || !near(z.x, 100, 0.3) {
		t.Errorf("z at %.2f, %.2f", z.x, z.y)
	}
}

// TestShape_TableBackground checks that a table's background paints the
// whole table under its cells' fills.
func TestShape_TableBackground(t *testing.T) {
	blue := css.Color{B: 1, A: 1}
	tbl := &Shape{Kind: KindTable, Box: typeset.Rect{X: 10, Y: 20, Width: 100, Height: 40}, Table: &Table{
		ColumnWidths: []float64{100},
		Rows:         []TableRow{{Height: 20, Cells: []TableCell{{Fill: Fill{Kind: FillSolid, Color: red}}}}, {Height: 20, Cells: []TableCell{{}}}},
		Background:   &Fill{Kind: FillSolid, Color: blue},
	}}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{tbl}}), office.Options{})
	var ps []placedPath
	paths(pg.Pages[0].Content, typeset.Identity, &ps)
	var filled []placedPath
	for _, p := range ps {
		if p.p.Fill != nil {
			filled = append(filled, p)
		}
	}
	if len(filled) < 2 || filled[0].p.Fill.Color != colorOf(blue) || filled[1].p.Fill.Color != colorOf(red) {
		t.Fatalf("fills %+v, want the blue table under the red cell", filled)
	}
	if b := filled[0].bounds(); !near(b.Height, 40, 1e-6) || !near(b.Width, 100, 1e-6) {
		t.Errorf("background %+v, want the whole table", b)
	}
}

// TestShape_TableDiagonals checks that a cell's diagonals stroke from
// corner to corner after its sides.
func TestShape_TableDiagonals(t *testing.T) {
	tbl := &Shape{Kind: KindTable, Box: typeset.Rect{X: 10, Y: 20, Width: 100, Height: 40}, Table: &Table{
		ColumnWidths: []float64{100},
		Rows: []TableRow{{Height: 40, Cells: []TableCell{{
			Borders:   [4]Line{css.Top: {Width: 1, Color: red}},
			Diagonals: [2]Line{{Width: 2, Color: red}, {Width: 3, Color: red}},
		}}}},
	}}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{tbl}}), office.Options{})
	var ps []placedPath
	paths(pg.Pages[0].Content, typeset.Identity, &ps)
	var widths []float64
	var down, up typeset.Rect
	for _, p := range ps {
		if p.p.Stroke == nil {
			continue
		}
		widths = append(widths, p.p.Stroke.Width)
		switch p.p.Stroke.Width {
		case 2:
			down = p.bounds()
		case 3:
			up = p.bounds()
		}
	}
	if !slices.Equal(widths, []float64{1, 2, 3}) {
		t.Fatalf("stroke widths %v, want the top side, then the two diagonals", widths)
	}
	cellBox := typeset.Rect{X: 10, Y: 20, Width: 100, Height: 40}
	if !rectNear(down, cellBox, 0.01) || !rectNear(up, cellBox, 0.01) {
		t.Errorf("diagonals over %+v and %+v, want the cell %+v", down, up, cellBox)
	}
}

// TestShape_TableSharedEdges checks that under
// Table.SharedEdgesFromBefore an edge two cells share takes the border of
// the cell before it when either cell states its own there, and both
// borders when the table style gives them; without it every cell strokes
// its four sides.
func TestShape_TableSharedEdges(t *testing.T) {
	stated := [4]bool{true, true, true, true}
	widths := func(before bool) []float64 {
		tbl := &Shape{Kind: KindTable, Box: typeset.Rect{X: 10, Y: 20, Width: 200, Height: 80}, Table: &Table{
			ColumnWidths:          []float64{100, 100},
			SharedEdgesFromBefore: before,
			Rows: []TableRow{
				// A stated right border of 1 point against a stated left
				// one of 6, then a stated bottom of none against the
				// lower cell's stated top of 2.
				{Height: 40, Cells: []TableCell{
					{Borders: [4]Line{css.Right: {Width: 1, Color: red}}, Stated: stated},
					{Borders: [4]Line{css.Left: {Width: 6, Color: red}}, Stated: [4]bool{css.Left: true}},
				}},
				// The upper right cell's bottom of none and the lower
				// right cell's top of 4 come from the style: both
				// stroke.
				{Height: 40, Cells: []TableCell{
					{Borders: [4]Line{css.Top: {Width: 2, Color: red}}, Stated: stated},
					{Borders: [4]Line{css.Top: {Width: 4, Color: red}}},
				}},
			},
		}}
		pg := convert(t, deck(&Slide{Shapes: []*Shape{tbl}}), office.Options{})
		var ps []placedPath
		paths(pg.Pages[0].Content, typeset.Identity, &ps)
		var out []float64
		for _, p := range ps {
			if p.p.Stroke != nil {
				out = append(out, p.p.Stroke.Width)
			}
		}
		return out
	}
	if got := widths(true); !slices.Equal(got, []float64{1, 4}) {
		t.Errorf("shared edges from before: stroke widths %v, want 1 and 4", got)
	}
	if got := widths(false); !slices.Equal(got, []float64{1, 6, 2, 4}) {
		t.Errorf("every side: stroke widths %v, want 1, 6, 2 and 4", got)
	}
}

// TestShape_Hairline checks that a hairline strokes a zero-width PDF line
// whatever its width, a 0.1-point one with an arrowhead, and that a zero
// width without it strokes nothing.
func TestShape_Hairline(t *testing.T) {
	b := &builder{warned: map[string]bool{}}
	arrow := Arrow{Kind: ArrowTriangle, Width: 1, Length: 1}
	for _, tc := range []struct {
		line  Line
		n     int
		width float64
	}{
		{Line{Hairline: true, Color: red}, 1, 0},
		{Line{Hairline: true, Width: 3, Color: red}, 1, 0},
		{Line{Hairline: true, Color: red, Tail: arrow}, 2, 0.1},
		{Line{Color: red}, 0, 0},
	} {
		out := b.stroke(&tc.line, lineOps(0, 0, 100, 0))
		if len(out) < tc.n {
			t.Errorf("%+v: %d fragments", tc.line, len(out))
			continue
		}
		if tc.n == 0 && len(out) != 0 {
			t.Errorf("%+v: %d fragments, want none", tc.line, len(out))
		}
		for _, f := range out {
			if p, ok := f.(*typeset.Path); ok && p.Stroke != nil && p.Stroke.Width != tc.width {
				t.Errorf("%+v: stroke %+v, want width %v", tc.line, p.Stroke, tc.width)
			}
		}
	}
}

// TestShape_Jump checks that a shape's jump links to the page of the
// slide it names, hidden slides counted in the show and left without a
// page, and that a jump to an unprinted slide links nowhere.
func TestShape_Jump(t *testing.T) {
	jump := func(n int) *Shape {
		return &Shape{Box: typeset.Rect{X: 10, Y: 10, Width: 50, Height: 20}, Jump: n}
	}
	doc := deck(&Slide{Shapes: []*Shape{jump(3), jump(2), jump(9)}}, &Slide{Hidden: true}, &Slide{})
	pg := convert(t, doc, office.Options{}).Pages[0]
	if len(pg.Links) != 1 || pg.Links[0].Dest == nil || pg.Links[0].Dest.Page != 2 || pg.Links[0].Rect.Width != 50 {
		t.Errorf("links %+v", pg.Links)
	}
}

// inside counts the vertical lines of ops between x0 and x1.
func inside(ops []typeset.PathOp, x0, x1 float64) int {
	n := 0
	for i := 0; i+1 < len(ops); i += 2 {
		if x := ops[i].P[0].X; x >= x0 && x <= x1 && near(x, ops[i+1].P[0].X, 1e-9) {
			n++
		}
	}
	return n
}

// TestShape_GroupKidKeepsItsShape checks that a kid turned near a quarter
// turn in a group that scales one axis keeps its proportions, its extents
// scaled along the axes they run on after the turn, its centre where the
// group maps it.
func TestShape_GroupKidKeepsItsShape(t *testing.T) {
	child := typeset.Rect{X: 0, Y: 0, Width: 300, Height: 300}
	box := typeset.Rect{X: 10, Y: 10, Width: 300, Height: 200}
	for _, tc := range []struct {
		rot  float64
		want typeset.Rect
	}{
		{0, typeset.Rect{X: 10, Y: 76.67, Width: 200, Height: 66.67}},
		{80, typeset.Rect{X: 43.33, Y: 60, Width: 133.33, Height: 100}},
		{270, typeset.Rect{X: 43.33, Y: 60, Width: 133.33, Height: 100}},
		{170, typeset.Rect{X: 10, Y: 76.67, Width: 200, Height: 66.67}},
	} {
		k := &Shape{Box: typeset.Rect{X: 0, Y: 100, Width: 200, Height: 100}, Rotation: tc.rot}
		got := kidBox(k, child, box, box.Width/child.Width, box.Height/child.Height)
		if !near(got.X, tc.want.X, 0.01) || !near(got.Y, tc.want.Y, 0.01) || !near(got.Width, tc.want.Width, 0.01) || !near(got.Height, tc.want.Height, 0.01) {
			t.Errorf("turned %g: %+v, want %+v", tc.rot, got, tc.want)
		}
	}
}

// TestShape_UprightText checks that the text of an upright body stays
// level in a turned shape, laid out in the text rectangle turned a
// quarter turn when the shape is turned nearer a quarter turn than a half
// one, about the rectangle's centre, and that without it the text turns.
func TestShape_UprightText(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rot        float64
		upright    bool
		level      bool
		x, maxLeft float64
	}{
		// 200 by 50 turned a quarter turn: a level box 50 wide from x 175.
		{"quarter turn", 90, true, true, 175, 225},
		// Turned 30 degrees: the box keeps its 200 points from x 100.
		{"thirty degrees", 30, true, true, 100, 300},
		{"not upright", 90, false, false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := box(100, 100, 200, 50, para("aaa bbb ccc ddd", arial(10)))
			s.Rotation = tc.rot
			s.Text.Upright = tc.upright
			pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{})
			rs := runs(pg.Pages[0])
			if len(rs) == 0 {
				t.Fatal("no text")
			}
			if !tc.level {
				if near(rs[0].size, 10, 0.01) {
					t.Errorf("text level %+v, want it turned with the shape", rs[0])
				}
				return
			}
			for _, r := range rs {
				if !near(r.size, 10, 0.01) || r.x < tc.x-0.5 || r.x > tc.maxLeft {
					t.Errorf("run %+v, want level text from x %v", r, tc.x)
				}
			}
			if tc.rot == 90 && len(rs) < 2 {
				t.Errorf("runs %+v, want the text wrapped at 50 points", rs)
			}
		})
	}
}
