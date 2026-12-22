package sheet

import (
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestDrawingCells_FarAbsolute checks that a drawing placed past the
// sheet's last row, or at an infinite or undefined position, covers cells
// inside the sheet: its bottom edge stays within the row index.
func TestDrawingCells_FarAbsolute(t *testing.T) {
	for _, y := range []float64{1e30, math.Inf(1), math.NaN()} {
		sh := &Sheet{Drawings: []Drawing{{Absolute: true, X: 10, Y: y, Width: 20, Height: 20}}}
		g := newGrid(t.Context(), newDoc(sh), sh)
		r, ok := g.drawingCells(t.Context(), &sh.Drawings[0])
		if ok && (r.FirstRow < 0 || r.LastRow >= maxRows || r.LastRow < r.FirstRow) {
			t.Errorf("y %v: cells %+v", y, r)
		}
	}
}

// TestCalcPrinted checks the lengths Calc prints rows and columns at,
// measured in its PDFs: whole twips truncated to 1/100 mm.
func TestCalcPrinted(t *testing.T) {
	tests := []struct{ twips, hmm float64 }{
		{256, 451}, {283, 499}, {288, 508}, {299, 527}, {300, 529},
		{306, 539}, {307, 541}, {340, 599}, {480, 846}, {960, 1693},
		{1280, 2257}, {1600, 2822}, {0.4, 1},
	}
	for _, tt := range tests {
		if got, want := calcPrinted(tt.twips/20), tt.hmm*72/2540; math.Abs(got-want) > 1e-9 {
			t.Errorf("calcPrinted(%v twips) = %v, want %v", tt.twips, got, want)
		}
	}
	for _, v := range []float64{0, -1, math.NaN()} {
		if got := calcPrinted(v); got != 0 {
			t.Errorf("calcPrinted(%v) = %v, want 0", v, got)
		}
	}
}

// TestGrid_PrintedAndLayout checks that under Calc's rules the cells add
// up printed heights while pages and drawings keep the layout ones, and
// that Excel's rules print the layout heights as they are.
func TestGrid_PrintedAndLayout(t *testing.T) {
	rows := make([]Row, 20)
	for i := range rows {
		rows[i] = Row{Index: i, Height: 14.95, CustomHeight: true}
	}
	sh := &Sheet{Rows: rows, Columns: []Column{{First: 0, Last: 0, Width: 48}}}
	doc := newDoc(sh)
	g := newGrid(t.Context(), doc, sh)
	if got, want := g.rowY(20), 20*527*72/2540.0; math.Abs(got-want) > 1e-9 {
		t.Errorf("rowY(20) = %v, want %v", got, want)
	}
	if got := g.layoutRowY(20); math.Abs(got-299) > 1e-9 {
		t.Errorf("layoutRowY(20) = %v, want 299", got)
	}
	if got, want := g.colX(1), 1693*72/2540.0; math.Abs(got-want) > 1e-9 {
		t.Errorf("colX(1) = %v, want %v", got, want)
	}
	if got := g.layoutColX(1); got != 48 {
		t.Errorf("layoutColX(1) = %v, want 48", got)
	}
	doc.ExcelRules = true
	g = newGrid(t.Context(), doc, sh)
	if got := g.rowY(20); math.Abs(got-299) > 1e-9 {
		t.Errorf("Excel rowY(20) = %v, want 299", got)
	}
}

// TestCalcOrigin checks where Calc starts a page's cells, measured in its
// PDFs: the margin and header in twips, truncated to 1/100 mm, at the
// zoom's scale.
func TestCalcOrigin(t *testing.T) {
	// hmm is the page's hundredths: the unzoomed ones scaled by z.
	tests := []struct{ twips, z, hmm float64 }{
		{355, 1, 626}, {700, 1, 1234}, {1141, 1, 2012}, {1559, 1, 2749}, {1134, 1, 2000},
		{1134, 0.5, 2000}, {355, 0.5, 626}, {700, 0.73, 1691 * 0.73},
	}
	for _, tt := range tests {
		got := calcOrigin(tt.twips/20, tt.z)
		if want := tt.hmm * 72 / 2540; math.Abs(got-want) > 1e-9 {
			t.Errorf("calcOrigin(%v twips, %v) = %v, want %v", tt.twips, tt.z, got, want)
		}
	}
}

// TestGrid_UnlistedRowsHidden takes no room for the rows a sheet hidden by
// default does not list (ECMA-376 Part 1, 18.3.1.81 zeroHeight), and the
// default height for them otherwise.
func TestGrid_UnlistedRowsHidden(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		sh := &Sheet{Name: "S", DefaultRowHeight: 15, UnlistedRowsHidden: hidden, Rows: []Row{
			{Index: 0, Height: 20, Cells: []Cell{numCell(0, 1, nil)}},
			{Index: 3, Height: 20, Cells: []Cell{numCell(0, 2, nil)}},
		}}
		doc := newDoc(sh)
		doc.ExcelRules = true
		g := newGrid(t.Context(), doc, sh)
		want := 50.0
		if hidden {
			want = 20
		}
		if got := g.rowY(3); math.Abs(got-want) > 1e-9 || g.rowHidden(1) != hidden || g.rowHidden(3) {
			t.Errorf("hidden %v: row 4 at %v, want %v", hidden, got, want)
		}
	}
}

// TestGrid_ColumnSumsReachTheColumnsRead holds the column sums a sheet's
// grid keeps to the columns it reads: a sheet whose cells end at column D
// keeps five, not the 16,385 of every column a sheet may have, which a
// workbook of 20,000 small sheets held as 2.6 GB. The colAt search still
// sees every column.
func TestGrid_ColumnSumsReachTheColumnsRead(t *testing.T) {
	g := newPlainGrid(t.Context(), &Document{}, &Sheet{})
	x := g.colX(4)
	if len(g.colPrefix) > 5 {
		t.Errorf("reading column 4 keeps %d sums, want 5 at most", len(g.colPrefix))
	}
	if again := g.colX(4); again != x {
		t.Errorf("colX(4) = %v, then %v", x, again)
	}
	if got := g.colAt(g.layoutColX(maxColumns) + 1); got != maxColumns-1 {
		t.Errorf("colAt past the last column = %d, want %d", got, maxColumns-1)
	}
}

// TestLinePaths_ExcelBands locks where Excel prints a cell's rule: a band
// of whole printer pixels that starts 4 pixels past the edge less half its
// pixels, rounded down, running past both ends as far as the line's width
// reaches from its centre, shifted alike; Calc's line stays centred on the
// edge.
func TestLinePaths_ExcelBands(t *testing.T) {
	px := excelPixel
	for _, tc := range []struct {
		name        string
		w           float64
		excel       float64
		y, from, to float64
	}{
		{"thin", 8 * px, 1, 20 + 4*px, 10, 110 + 8*px},
		{"medium", 16 * px, 1, 20 + 4*px, 10 - 4*px, 110 + 12*px},
		{"thick", 24 * px, 1, 20 + 4*px, 10 - 8*px, 110 + 16*px},
		{"hair", px, 1, 20 + 4.5*px, 10 + 4*px, 110 + 5*px},
		{"Calc thin", 0.75, 0, 20, 10 - 0.375, 110 + 0.375},
	} {
		x0, y0, x1, y1 := ruleBox(linePaths(Border{Line: LineSolid, Width: tc.w}, 10, 20, 110, 20, true, tc.excel)[0].(*typeset.Path))
		if !near((y0+y1)/2, tc.y, 1e-9) || !near(y1-y0, tc.w, 1e-9) || !near(x0, tc.from, 1e-9) || !near(x1, tc.to, 1e-9) {
			t.Errorf("%s: band %.3f..%.3f across, %.3f..%.3f along; want centred on %.3f, %.3f wide, from %.3f to %.3f", tc.name, y0, y1, x0, x1, tc.y, tc.w, tc.from, tc.to)
		}
	}
	// At a print scale z the 4 pixels stay whole, and a rule keeps the
	// pixels it scales to, one at least.
	for _, tc := range []struct{ z, w, top, thick float64 }{
		{0.87, 8, 1, 7}, {0.6, 8, 2, 5}, {0.39, 8, 3, 3}, {0.12, 8, 4, 1}, {0.12, 1, 4, 1}, {0.5, 16, 0, 8}, {2, 8, -4, 16},
	} {
		_, y0, _, y1 := ruleBox(linePaths(Border{Line: LineSolid, Width: tc.w * px}, 10, 20, 110, 20, true, tc.z)[0].(*typeset.Path))
		if top, thick := (y0-20)*tc.z/px, (y1-y0)*tc.z/px; !near(top, tc.top, 1e-6) || !near(thick, tc.thick, 1e-6) {
			t.Errorf("a rule of %v pixels at %v starts %.3f pixels past its edge, %.3f thick; want %v, %v", tc.w, tc.z, top, thick, tc.top, tc.thick)
		}
	}
	two := linePaths(Border{Line: LineDouble, Width: 24 * px, Gap: 8 * px}, 10, 20, 110, 20, true, 0.68)
	_, y0, _, y1 := ruleBox(two[0].(*typeset.Path))
	_, y2, _, y3 := ruleBox(two[1].(*typeset.Path))
	if k := 0.68 / px; !near((y1-y0)*k, 5, 1e-6) || !near((y2-y1)*k, 6, 1e-6) || !near((y3-y2)*k, 5, 1e-6) {
		t.Errorf("a double rule at 68%% is %.3f, %.3f and %.3f pixels, want 5, 6 and 5", (y1-y0)*k, (y2-y1)*k, (y3-y2)*k)
	}
	// A vertical rule moves right and down alike.
	x0, y0, x1, y1 := ruleBox(linePaths(Border{Line: LineSolid, Width: 8 * px}, 30, 0, 30, 50, true, 1)[0].(*typeset.Path))
	if !near(x0, 30, 1e-9) || !near(x1, 30+8*px, 1e-9) || !near(y0, 0, 1e-9) || !near(y1, 50+8*px, 1e-9) {
		t.Errorf("vertical thin rule fills %.3f..%.3f across, %.3f..%.3f along", x0, x1, y0, y1)
	}
}

// ruleBox returns the box a rule covers: its filled rectangle, or its
// stroked segment widened by the stroke.
func ruleBox(p *typeset.Path) (x0, y0, x1, y1 float64) {
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	for _, op := range p.Ops {
		if op.Kind == typeset.ClosePath {
			continue
		}
		x0, x1 = min(x0, op.P[0].X), max(x1, op.P[0].X)
		y0, y1 = min(y0, op.P[0].Y), max(y1, op.P[0].Y)
	}
	if p.Stroke != nil {
		h := p.Stroke.Width / 2
		if y0 == y1 {
			y0, y1 = y0-h, y1+h
		} else {
			x0, x1 = x0-h, x1+h
		}
	}
	return x0, y0, x1, y1
}

// TestConvert_ExcelFillGrid locks where Excel fills a cell: from 4
// printer pixels right of and below its edges to 5 past its far ones;
// Calc fills the cell itself.
func TestConvert_ExcelFillGrid(t *testing.T) {
	fill := &Style{Fill: Fill{Color: css.Color{R: 1, G: 0.8, B: 0.8, A: 1}}}
	for _, excel := range []bool{false, true} {
		sh := &Sheet{Name: "S", DefaultColumnWidth: 50, Rows: []Row{{Index: 0, Height: 20, CustomHeight: true, Cells: []Cell{textCell(0, "a", fill)}}}}
		doc := newDoc(sh)
		if excel {
			doc = excelDoc(sh)
		}
		pg := convert(t, doc, office.Options{}).Pages[0]
		var box []typeset.Point
		for _, p := range filledPaths(pg) {
			if len(p) == 4 {
				box = p
			}
		}
		if box == nil {
			t.Fatalf("excel %v: no fill", excel)
		}
		x0, x1 := min(box[0].X, box[1].X), max(box[0].X, box[1].X)
		top := max(box[0].Y, box[2].Y)
		start, w, want := 0.0, calcPrinted(50), 36.0
		if excel {
			start, w = 4*excelPixel, 50+excelPixel
		}
		if !near(x0, want+start, 0.02) || !near(x1-x0, w, 1e-6) || !near(pg.Height-top, 36+start, 0.02) {
			t.Errorf("excel %v: fill from (%.3f, %.3f), %.3f wide; want from %.3f, %.3f wide", excel, x0, pg.Height-top, x1-x0, want+start, w)
		}
	}
}

// TestConvert_ExcelTextHangsBelowRow locks how low Excel's cell clips
// reach: past the baseline and the descenders of a text that fits between
// its row's top inset and its baseline, the last row's included, however
// far a small print scale sets the baseline below the row; to the row's
// bottom for a text taller than its row, and under Calc's rules.
func TestConvert_ExcelTextHangsBelowRow(t *testing.T) {
	big := &Style{Font: Font{Families: []string{"Carlito"}, Size: 14}}
	for _, tc := range []struct {
		name  string
		doc   func(*Sheet) *Document
		scale int
		style *Style
		hangs bool
	}{
		{"Excel at 12%", excelDoc, 12, nil, true},
		{"Excel at 50%", excelDoc, 50, nil, true},
		{"Excel at 12%, taller than its row", excelDoc, 12, big, false},
		{"Calc at 12%", newDoc, 12, nil, false},
	} {
		sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "first", tc.style)}}, {Index: 1, Cells: []Cell{textCell(0, "last", tc.style)}}}}
		doc := tc.doc(sh)
		sh.Page.Scale = tc.scale
		pg := convert(t, doc, office.Options{}).Pages[0]
		row := math.Round(sh.DefaultRowHeight*float64(tc.scale)/100/excelPixel) * excelPixel
		for i, s := range []string{"first", "last"} {
			r := find(t, pg, s)
			feet := pg.Height - r.y + 0.24*r.size
			bottom := clipBottom(pg, s)
			if tc.hangs && bottom < feet {
				t.Errorf("%s: %q is cut at %.2f, its descenders reach %.2f", tc.name, s, bottom, feet)
			}
			if end := 36 + float64(i+1)*row; !tc.hangs && bottom > end+0.2 {
				t.Errorf("%s: %q is cut at %.2f, want at its row's bottom, %.2f", tc.name, s, bottom, end)
			}
		}
	}
}

// clipBottom returns how far down the page the clips around the run s let
// it show.
func clipBottom(pg *typeset.Page, s string) float64 {
	out := math.Inf(-1)
	var walk func(frags []typeset.Fragment, m typeset.Matrix, low float64)
	walk = func(frags []typeset.Fragment, m typeset.Matrix, low float64) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				var b strings.Builder
				for gi := range v.Glyphs {
					b.WriteString(v.GlyphText(gi))
				}
				if b.String() == s {
					out = max(out, low)
				}
			case *typeset.Group:
				g := v.Transform
				if g == (typeset.Matrix{}) {
					g = typeset.Identity
				}
				g = mul(g, m)
				in := low
				if v.Clip != nil {
					end := math.Inf(-1)
					for _, op := range v.Clip.Ops {
						if op.Kind != typeset.ClosePath {
							end = max(end, g.B*op.P[0].X+g.D*op.P[0].Y+g.F)
						}
					}
					in = min(in, end)
				}
				walk(v.Content, g, in)
			}
		}
	}
	walk(pg.Content, typeset.Identity, math.Inf(1))
	return out
}
