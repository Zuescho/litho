package sheet

import (
	"context"
	"fmt"
	"image"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// tableWidths returns the columns each row of the Table tbl counts, the
// cells a rowspan above carries down included.
func tableWidths(tbl *typeset.StructElem) []int {
	carry := map[int]int{}
	out := make([]int, len(tbl.Kids))
	for i, tr := range tbl.Kids {
		n := carry[i]
		for _, td := range tr.Kids {
			cs, rs := max(td.ColSpan, 1), max(td.RowSpan, 1)
			n += cs
			for k := 1; k < rs; k++ {
				carry[i+k] += cs
			}
		}
		out[i] = n
	}
	return out
}

// cellText returns the text of the fragments of pg whose parent is el or
// one of its kids.
func cellText(pg *typeset.Page, el *typeset.StructElem) string {
	in := map[*typeset.StructElem]bool{el: true}
	for _, k := range el.Kids {
		in[k] = true
	}
	var sb strings.Builder
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Text:
				if in[v.Parent] {
					for gi := range v.Glyphs {
						sb.WriteString(v.GlyphText(gi))
					}
				}
			}
		}
	}
	walk(pg.Content)
	return sb.String()
}

// TestConvert_TableHeadersHeadEveryCell locks that every data cell finds
// its header cells by their Scope (ISO 14289-1, 7.5): an empty cell in a
// table's header row, beside it, continues the row as a header cell, and
// a cell with content beside the header row takes that row's header cells
// out, as do cells under a first column that no header row heads.
//
// # Corpus evidence
//
//   - litho/xlsx tables: the gap between two tables' header rows was a TD
//     that the first table's column headers did not head.
func TestConvert_TableHeadersHeadEveryCell(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rows    []Row
		headers []Header
		want    string
	}{
		{"gap beside the header row", []Row{
			{Index: 0, Cells: []Cell{textCell(0, "A", nil), textCell(1, "B", nil), textCell(3, "C", nil)}},
			{Index: 1, Cells: []Cell{textCell(0, "1", nil), textCell(1, "2", nil), textCell(3, "3", nil)}},
		}, []Header{{Cells: Range{LastColumn: 1}}, {Cells: Range{FirstColumn: 3, LastColumn: 3}}}, "TH2 TH2 TH2 TH2|TD TD TD TD"},
		{"content beside the header row", []Row{
			{Index: 0, Cells: []Cell{textCell(0, "A", nil), textCell(1, "B", nil), textCell(2, "note", nil)}},
			{Index: 1, Cells: []Cell{textCell(0, "1", nil), textCell(1, "2", nil), textCell(2, "3", nil)}},
		}, []Header{{Cells: Range{LastColumn: 1}}}, "TD TD TD|TD TD TD"},
		{"first column alone", []Row{
			{Index: 0, Cells: []Cell{textCell(0, "A", nil), textCell(1, "1", nil)}},
			{Index: 1, Cells: []Cell{textCell(0, "B", nil), textCell(1, "2", nil)}},
			{Index: 2, Cells: []Cell{textCell(0, "below", nil), textCell(1, "3", nil)}},
		}, []Header{{Cells: Range{LastRow: 1}, Row: true}}, "TD TD|TD TD|TD TD"},
	} {
		sh := &Sheet{Name: "S", Rows: tc.rows, Headers: tc.headers}
		out := convert(t, newDoc(sh), office.Options{})
		tbl := out.Structure.Kids[0]
		var trs []string
		for _, tr := range tbl.Kids {
			var cs []string
			for _, c := range tr.Kids {
				if c.Role == "TH" {
					cs = append(cs, "TH"+strconv.Itoa(int(c.Scope)))
				} else {
					cs = append(cs, c.Role)
				}
			}
			trs = append(trs, strings.Join(cs, " "))
		}
		if got := strings.Join(trs, "|"); got != tc.want {
			t.Errorf("%s: cells %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestConvert_TableHeaders locks the header cells of a table the sheet
// holds: its header row TH heading the columns, its first column below it
// TH heading the rows when the table sets it apart, every other cell a
// TD; a sheet without tables keeps TD alone.
func TestConvert_TableHeaders(t *testing.T) {
	rows := []Row{
		{Index: 0, Cells: []Cell{textCell(0, "Region", nil), textCell(1, "Sales", nil)}},
		{Index: 1, Cells: []Cell{textCell(0, "North", nil), textCell(1, "10", nil)}},
		{Index: 2, Cells: []Cell{textCell(0, "South", nil), textCell(1, "20", nil)}},
	}
	type cell struct {
		role  string
		scope typeset.TableScope
	}
	for _, tc := range []struct {
		name    string
		headers []Header
		want    [3][2]cell
	}{
		{"none", nil, [3][2]cell{{{"TD", 0}, {"TD", 0}}, {{"TD", 0}, {"TD", 0}}, {{"TD", 0}, {"TD", 0}}}},
		{"header row", []Header{{Cells: Range{LastColumn: 1}}}, [3][2]cell{
			{{"TH", typeset.ScopeColumn}, {"TH", typeset.ScopeColumn}}, {{"TD", 0}, {"TD", 0}}, {{"TD", 0}, {"TD", 0}}}},
		{"first column", []Header{{Cells: Range{LastColumn: 1}}, {Cells: Range{FirstRow: 1, LastRow: 2}, Row: true}}, [3][2]cell{
			{{"TH", typeset.ScopeColumn}, {"TH", typeset.ScopeColumn}}, {{"TH", typeset.ScopeRow}, {"TD", 0}}, {{"TH", typeset.ScopeRow}, {"TD", 0}}}},
	} {
		sh := &Sheet{Name: "S", Rows: rows, Headers: tc.headers}
		out := convert(t, newDoc(sh), office.Options{})
		if len(out.Structure.Kids) != 1 || out.Structure.Kids[0].Role != "Table" {
			t.Fatalf("%s: structure %+v", tc.name, out.Structure.Kids)
		}
		tbl := out.Structure.Kids[0]
		if len(tbl.Kids) != 3 {
			t.Fatalf("%s: %d rows, want 3", tc.name, len(tbl.Kids))
		}
		for i, tr := range tbl.Kids {
			for j, c := range tr.Kids {
				if j < 2 && (c.Role != tc.want[i][j].role || c.Scope != tc.want[i][j].scope) {
					t.Errorf("%s: cell %d, %d is %s scope %d, want %s %d", tc.name, i, j, c.Role, c.Scope, tc.want[i][j].role, tc.want[i][j].scope)
				}
			}
		}
	}
}

// TestConvert_MergeCutByAPageBreak locks the tagging of a merge a manual
// page break cuts: each page paints its text, and the page that holds
// its first row tags it, the next painting it as an artifact, so a reader
// hears it once.
//
// # Corpus evidence
//
//   - litho/xlsx merged_cells: A15:B18 under a break before row 17 was
//     tagged on both pages.
func TestConvert_MergeCutByAPageBreak(t *testing.T) {
	sh := &Sheet{Name: "S", Page: a4(), Rows: []Row{
		{Index: 0, Cells: []Cell{textCell(0, "Across", nil), textCell(2, "x", nil)}},
		{Index: 3, Cells: []Cell{textCell(2, "y", nil)}},
	}}
	sh.Merges = []Range{{FirstRow: 0, LastRow: 3, FirstColumn: 0, LastColumn: 1}}
	sh.Page.RowBreaks = []int{2}
	out := convert(t, newDoc(sh), office.Options{})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(out.Pages))
	}
	for i, pg := range out.Pages {
		var tagged, painted int
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Group:
					walk(v.Content)
				case *typeset.Text:
					var b strings.Builder
					for gi := range v.Glyphs {
						b.WriteString(v.GlyphText(gi))
					}
					if b.String() != "Across" {
						continue
					}
					painted++
					if v.Parent != nil && inTree(out.Structure, v.Parent) {
						tagged++
					}
				}
			}
		}
		walk(pg.Content)
		if want := min(1, 1-i); painted != 1 || tagged != want {
			t.Errorf("page %d paints the merge's text %d times and tags it %d times, want 1 and %d", i+1, painted, tagged, want)
		}
	}
}

// TestConvert_TableIsRegular locks the structure of a printed page: a
// Table of a TR for every printed row that holds content, holding a
// cell for every printed column, a merge one cell with its spans, a run
// of empty cells one cell spanning them, the
// repeated rows TH with a column scope, the headings artifacts and a
// cell's link inside its cell.
func TestConvert_TableIsRegular(t *testing.T) {
	sh := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, Cells: []Cell{textCell(0, "Head", nil), textCell(2, "H2", nil)}},
		{Index: 1, Cells: []Cell{textCell(1, "b", nil)}},
		{Index: 3, Cells: []Cell{textCell(0, "merged", nil), {Column: 3, Value: Value{Kind: Text, Text: "link"}, Href: "https://example.com/"}}},
	}}
	sh.Merges = []Range{{FirstRow: 3, LastRow: 4, FirstColumn: 0, LastColumn: 1}}
	doc := newDoc(sh)
	sh.Page.Headings = true
	sh.Page.RepeatRows = &Range{FirstRow: 0, LastRow: 0}
	out := convert(t, doc, office.Options{})
	if len(out.Structure.Kids) != 1 || out.Structure.Kids[0].Role != "Table" {
		t.Fatalf("structure %+v", out.Structure.Kids)
	}
	tbl := out.Structure.Kids[0]
	// The empty third row is left out.
	if len(tbl.Kids) != 4 {
		t.Fatalf("%d rows, want 4", len(tbl.Kids))
	}
	for i, w := range tableWidths(tbl) {
		if w != 4 {
			t.Errorf("row %d counts %d columns, want 4", i, w)
		}
	}
	for _, th := range tbl.Kids[0].Kids {
		if th.Role != "TH" || th.Scope != typeset.ScopeColumn {
			t.Errorf("first row cell %s scope %d, want TH column", th.Role, th.Scope)
		}
	}
	pg := out.Pages[0]
	if got := cellText(pg, tbl.Kids[0].Kids[0]); got != "Head" {
		t.Errorf("A1 holds %q", got)
	}
	m := tbl.Kids[2].Kids[0]
	if m.Role != "TD" || m.ColSpan != 2 || m.RowSpan != 2 || cellText(pg, m) != "merged" {
		t.Errorf("merge %s %dx%d %q", m.Role, m.ColSpan, m.RowSpan, cellText(pg, m))
	}
	// The empty cells of a row are one cell spanning them.
	if k := tbl.Kids[3].Kids; len(k) != 1 || k[0].ColSpan != 2 {
		t.Errorf("row under the merge holds %d cells, want 1 of two columns", len(k))
	}
	l := tbl.Kids[2].Kids[2]
	if len(l.Kids) != 1 || l.Kids[0].Role != "Link" || len(pg.Links) != 1 || pg.Links[0].Parent != l.Kids[0] {
		t.Errorf("link cell %+v, links %+v", l, pg.Links)
	}
	// The headings print "A" and "1": no structure holds them.
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Text:
				if v.Parent == tbl {
					t.Error("text hangs from the Table")
				}
			}
		}
	}
	walk(pg.Content)
}

// TestConvert_TableDropsRowsAMergeCovers locks that a row every printed
// column of which continues a merge from the row above is left out, the
// merges spanning one row fewer, so that no TR is left without a cell.
//
// # Corpus evidence
//
//   - litho/xlsx: real_dashboard's title merge over two rows and every
//     printed column left its second row a TR without a cell, which
//     veraPDF counts as no column.
func TestConvert_TableDropsRowsAMergeCovers(t *testing.T) {
	sh := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, Cells: []Cell{textCell(0, "Title", nil)}},
		{Index: 2, Cells: []Cell{textCell(0, "a", nil), textCell(1, "b", nil), textCell(2, "c", nil)}},
	}}
	sh.Merges = []Range{{FirstRow: 0, LastRow: 1, FirstColumn: 0, LastColumn: 2}}
	out := convert(t, newDoc(sh), office.Options{})
	tbl := out.Structure.Kids[0]
	if len(tbl.Kids) != 2 {
		t.Fatalf("%d rows, want 2", len(tbl.Kids))
	}
	if m := tbl.Kids[0].Kids; len(m) != 1 || m[0].ColSpan != 3 || m[0].RowSpan != 0 {
		t.Errorf("title row %+v, want one cell of three columns and one row", m)
	}
	for i, w := range tableWidths(tbl) {
		if w != 3 {
			t.Errorf("row %d counts %d columns, want 3", i, w)
		}
	}
}

// TestConvert_TableRepeatsTitlesPerPage locks that every page of a sheet
// cut over pages is its own regular Table, its repeated rows first.
func TestConvert_TableRepeatsTitlesPerPage(t *testing.T) {
	sh := grid150(a4())
	sh.Page.RepeatRows = &Range{FirstRow: 0, LastRow: 1}
	out := convert(t, newDoc(sh), office.Options{})
	if len(out.Pages) < 4 || len(out.Structure.Kids) != len(out.Pages) {
		t.Fatalf("%d pages, %d tables", len(out.Pages), len(out.Structure.Kids))
	}
	for p, tbl := range out.Structure.Kids {
		ws := tableWidths(tbl)
		for i, w := range ws {
			if w != ws[0] {
				t.Fatalf("page %d row %d counts %d columns, row 0 %d", p+1, i, w, ws[0])
			}
		}
		if got := cellText(out.Pages[p], tbl.Kids[0].Kids[0]); !strings.HasPrefix(got, "r0c") {
			t.Errorf("page %d starts with %q", p+1, got)
		}
		if tbl.Kids[2].Kids[0].Role != "TD" || tbl.Kids[1].Kids[0].Role != "TH" {
			t.Errorf("page %d: titles not TH", p+1)
		}
	}
	// Page 2 continues the rows of page 1.
	if got, want := cellText(out.Pages[1], out.Structure.Kids[1].Kids[2].Kids[0]), fmt.Sprintf("r%dc0", len(out.Structure.Kids[0].Kids)); got != want {
		t.Errorf("page 2 first band row %q, want %q", got, want)
	}
}

// TestConvert_DestinationsNameTheTable locks that the outline entry of a
// sheet and a link into the book name the Table of the page they show as
// their structure destination (ISO 14289-2, 8.8).
func TestConvert_DestinationsNameTheTable(t *testing.T) {
	a := &Sheet{Name: "A", Rows: []Row{{Index: 0, Cells: []Cell{{Column: 0, Value: Value{Kind: Text, Text: "to B"}, Href: "#B!A1"}}}}}
	bs := &Sheet{Name: "B", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "b", nil)}}}}
	doc := newDoc(a)
	newDoc(bs)
	doc.Sheets = append(doc.Sheets, bs)
	out := convert(t, doc, office.Options{})
	if len(out.Pages) != 2 || len(out.Outline) != 2 || len(out.Structure.Kids) != 2 {
		t.Fatalf("%d pages, %d outline entries, %d tables", len(out.Pages), len(out.Outline), len(out.Structure.Kids))
	}
	for i, o := range out.Outline {
		if o.Dest.Elem != out.Structure.Kids[i] {
			t.Errorf("outline entry %d names %+v", i, o.Dest.Elem)
		}
	}
	if l := out.Pages[0].Links; len(l) != 1 || l[0].Dest == nil || l[0].Dest.Elem != out.Structure.Kids[1] {
		t.Errorf("links %+v", l)
	}
}

// TestConvert_OutlineSkipsBlankFirstPages locks the destination of a
// sheet's outline entry when the sheet starts with blank pages, which
// Excel prints before the first page that holds a cell: the entry names
// the Table of that page, since a blank page holds no element to be the
// structure destination ISO 14289-2, 8.8 asks for.
func TestConvert_OutlineSkipsBlankFirstPages(t *testing.T) {
	sh := &Sheet{Name: "Far", Rows: []Row{{Index: 200, Cells: []Cell{textCell(0, "far", nil)}}}}
	doc := newDoc(sh)
	doc.ExcelRules = true
	out := convert(t, doc, office.Options{})
	if len(out.Pages) < 2 {
		t.Fatalf("%d pages, want the blank pages before the cell's", len(out.Pages))
	}
	last := len(out.Pages)
	find(t, out.Pages[last-1], "far")
	if len(out.Outline) != 1 {
		t.Fatalf("%d outline entries, want 1", len(out.Outline))
	}
	if d := out.Outline[0].Dest; d.Elem == nil || d.Page != last {
		t.Errorf("outline entry names page %d and element %v, want the Table of page %d", d.Page, d.Elem, last)
	}
}

// TestConvert_DrawingsAreFigures locks how a sheet's drawings read: a
// picture is a Figure carrying its description, a chart without one its
// title, a decorative picture and an undescribed shape artifacts, and
// the outline entry of a
// page that prints only drawings names its first Figure (ISO 14289-1,
// 7.3; ISO 14289-2, 8.8).
func TestConvert_DrawingsAreFigures(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	pic := &layout.Picture{Source: source(t, img), Width: 2, Height: 2}
	box := &layout.Picture{Width: 2, Height: 2, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Path{Ops: rectOps(r.X, r.Y, r.Width, r.Height), Fill: &typeset.Fill{}}}
	}}
	sh := &Sheet{
		Name: "S",
		Drawings: []Drawing{
			{From: Anchor{Row: 2, Column: 3}, Width: 20, Height: 20, Picture: box, Name: "rect", Shape: true},
			{From: Anchor{Row: 0, Column: 0}, Width: 40, Height: 20, Picture: pic, Name: "shown", Alt: "A red square"},
			{From: Anchor{Row: 3, Column: 0}, Width: 40, Height: 20, Picture: pic, Name: "border", Decorative: true},
			{From: Anchor{Row: 6, Column: 0}, Width: 200, Height: 120, Chart: &chart.Chart{Title: &chart.Title{Text: "Sales\n 2026"}}, Name: "chart"},
		},
	}
	out := convert(t, newDoc(sh), office.Options{})
	if len(out.Pages) != 1 {
		t.Fatalf("%d pages, want 1", len(out.Pages))
	}
	var figs []*typeset.StructElem
	for _, k := range out.Structure.Kids {
		if k.Role == "Figure" {
			figs = append(figs, k)
		}
	}
	if len(figs) != 2 || figs[0].Alt != "A red square" || figs[1].Alt != "Sales 2026" {
		t.Fatalf("figures %+v, want the picture's and the chart's", figs)
	}
	var tagged, artifacts, shapes int
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Image:
				switch v.Parent {
				case figs[0]:
					tagged++
				case nil:
					artifacts++
				}
			case *typeset.Path:
				if v.Fill != nil && v.Parent == nil && len(v.Ops) == 5 {
					shapes++
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(out.Pages[0].Content)
	if tagged != 1 || artifacts != 1 || shapes == 0 {
		t.Errorf("%d pictures in the Figure, %d artifacts, %d shape paths untagged, want 1, 1 and some", tagged, artifacts, shapes)
	}
	if len(out.Outline) != 1 || out.Outline[0].Dest.Elem != figs[0] {
		t.Errorf("outline %+v, want an entry naming the first Figure", out.Outline)
	}
}

// TestConvert_ShapeTextIsFigure locks how an undescribed drawing of shapes
// that shows text reads: its text is real content (ISO 14289-1, 7.1), so
// the drawing is a Figure whose Alt repeats it (7.3) and not an artifact,
// and the outline entry of a page that prints only it names that Figure
// (ISO 14289-2, 8.8). A described one keeps its description.
//
// # Corpus evidence
//
//   - libreoffice/xlsx sc/tdf106197_import_upright.xlsx,
//     sc/tdf137000_export_upright.xlsx, sc/tdf142881.xlsx, poi/xlsx
//     spreadsheet/56514.xlsx, openxmlsdk/xlsx
//     O14ISOStrict/Graphics/3DRotation-O12-XL-OartTextEffects.xlsx,
//     libreoffice/ods sc/LargeAnchorOffset.ods,
//     sc/measurelineHideColSave.ods, sc/tdf137081_RTL_page_anchored.ods:
//     sheets whose only content is text in shapes or on dimension lines,
//     drawn as artifacts, left their outline entry no element to name and
//     failed ISO 14289-2, 8.8; as Figures they pass PDF/UA-1 and PDF/UA-2.
func TestConvert_ShapeTextIsFigure(t *testing.T) {
	box := &layout.Picture{Width: 2, Height: 2, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Path{Ops: rectOps(r.X, r.Y, r.Width, r.Height), Fill: &typeset.Fill{}}}
	}}
	sh := &Sheet{
		Name: "S",
		Drawings: []Drawing{
			{From: Anchor{Row: 1, Column: 1}, Width: 40, Height: 20, Picture: box, Name: "note", Shape: true, Text: ShownText([]string{" my  styled", "text "})},
			{From: Anchor{Row: 4, Column: 1}, Width: 40, Height: 20, Picture: box, Name: "described", Shape: true, Text: "shown", Alt: "A callout"},
		},
	}
	out := convert(t, newDoc(sh), office.Options{})
	var figs []*typeset.StructElem
	for _, k := range out.Structure.Kids {
		if k.Role == "Figure" {
			figs = append(figs, k)
		}
	}
	if len(figs) != 2 || figs[0].Alt != "my styled text" || figs[1].Alt != "A callout" {
		t.Fatalf("figures %+v, want the shape's text and the description", figs)
	}
	if len(out.Outline) != 1 || out.Outline[0].Dest.Elem != figs[0] {
		t.Errorf("outline %+v, want an entry naming the first Figure", out.Outline)
	}
	if long := ShownText([]string{strings.Repeat("é", office.MaxAltText)}); len(long) > office.MaxAltText || !utf8.ValidString(long) {
		t.Errorf("ShownText of a long text is %d bytes, valid %v", len(long), utf8.ValidString(long))
	}
}

// TestConvert_DerivedAltText holds what office.Options.DerivedAltText
// changes in a sheet: a chart its source does not describe takes the
// description chart.AltText derives, its title first, the Figure stating
// English in a workbook of another language; a described chart, a
// picture, a decorative drawing and an undescribed shape are as without
// the option.
func TestConvert_DerivedAltText(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	pic := &layout.Picture{Source: source(t, img), Width: 2, Height: 2}
	bars := func(title string) *chart.Chart {
		return &chart.Chart{Title: &chart.Title{Text: title}, Groups: []*chart.Group{{Kind: chart.Bar, Series: []*chart.Series{{Name: "North", Values: chart.Data{Values: []chart.Value{chart.Num(1)}, Cached: true}}}}}}
	}
	sh := &Sheet{
		Name: "S",
		Drawings: []Drawing{
			{From: Anchor{Row: 0, Column: 0}, Width: 40, Height: 20, Picture: pic, Name: "Picture 1"},
			{From: Anchor{Row: 3, Column: 0}, Width: 200, Height: 120, Chart: bars("Sales"), Name: "Chart 1"},
			{From: Anchor{Row: 12, Column: 0}, Width: 200, Height: 120, Chart: bars("Costs"), Name: "Chart 2", Alt: "Own"},
		},
	}
	doc := newDoc(sh)
	doc.Meta.Lang = "de-DE"
	figures := func(opts office.Options) []string {
		var got []string
		for _, k := range convert(t, doc, opts).Structure.Kids {
			if k.Role == "Figure" {
				got = append(got, k.Alt+"|"+k.Lang)
			}
		}
		return got
	}
	want := []string{"|", "Sales. Clustered column chart, 1 series (North), 1 category|en", "Own|"}
	if got := figures(office.Options{DerivedAltText: true}); strings.Join(got, "/") != strings.Join(want, "/") {
		t.Errorf("figures %q, want %q", got, want)
	}
	if got, want := figures(office.Options{}), []string{"|", "Sales|", "Own|"}; strings.Join(got, "/") != strings.Join(want, "/") {
		t.Errorf("figures without the option %q, want %q", got, want)
	}
}
