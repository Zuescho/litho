package sheet

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestFont_PrintedSize locks the size Excel's printer sets cell text at:
// a whole number of its 600 dpi pixels at the print scale, the nearest,
// half up; a script at two thirds of the size, rounded alike; Calc's
// rules and a font without a scale keep the stated size.
func TestFont_PrintedSize(t *testing.T) {
	tests := []struct {
		f    font
		want float64
	}{
		{font{size: 11, excel: true, zoom: 1}, 11.04},
		{font{size: 10, excel: true, zoom: 1}, 9.96},
		{font{size: 9, excel: true, zoom: 1}, 9},
		{font{size: 14, excel: true, zoom: 0.5}, 6.96 / 0.5},
		{font{size: 10, excel: true, zoom: 0.63}, 6.36 / 0.63},
		{font{size: 11, excel: true, zoom: 1, script: Superscript}, 7.32},
		{font{size: 11, zoom: 1}, 11},
		{font{size: 11, excel: true}, 11},
	}
	for _, tc := range tests {
		st := &css.Style{}
		tc.f.apply(st)
		if math.Abs(st.FontSize-tc.want) > 1e-9 {
			t.Errorf("%+v: %v, want %v", tc.f, st.FontSize, tc.want)
		}
	}
}

// TestConvert_ExcelPrintedSize locks the size a sheet's cell text prints
// at under Excel's rules, whole printer pixels at the scale the sheet
// prints at: its own at 100%, a stated scale and the scale a fit to pages
// finds; Calc's rules print the scaled size as it is.
func TestConvert_ExcelPrintedSize(t *testing.T) {
	ten := &Style{Font: Font{Families: []string{"Carlito"}, Size: 10}}
	one := func(doc func(*Sheet) *Document, scale int) float64 {
		sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "ten", ten)}}}}
		d := doc(sh)
		sh.Page.Scale = scale
		return find(t, convert(t, d, office.Options{}).Pages[0], "ten").size
	}
	for _, tc := range []struct {
		name  string
		doc   func(*Sheet) *Document
		scale int
		want  float64
	}{
		{"Excel at 100%", excelDoc, 100, 9.96},
		{"Excel at 63%", excelDoc, 63, 6.36},
		{"Calc at 63%", newDoc, 63, 6.3},
	} {
		if got := one(tc.doc, tc.scale); !near(got, tc.want, 1e-3) {
			t.Errorf("%s: 10 points print at %.3f, want %.2f", tc.name, got, tc.want)
		}
	}
	// Fitted one page wide, the sheet prints at the zoom the fit finds.
	ps := a4()
	ps.Scale, ps.FitWidth = 0, 1
	doc := excelDoc(grid150(ps))
	b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{})
	z := b.planOf(t, 0, doc.Sheets[0]).zoom
	if z >= 1 || near(11*z/excelPixel, math.Round(11*z/excelPixel), 1e-6) {
		t.Fatalf("fit zoom %v sets 11 points on the grid already, want one off it", z)
	}
	want := math.Round(11*z/excelPixel) * excelPixel
	if got := find(t, convert(t, doc, office.Options{}).Pages[0], "r0c0").size; !near(got, want, 1e-3) {
		t.Errorf("fitted at %v: 11 points print at %.3f, want %.2f", z, got, want)
	}
}

// TestExcelInsets locks the room Excel keeps beside a cell's text, in
// printer pixels: a quarter of the widest digit of the cell's font at the
// print scale, rounded up, and 8 more on the left at any scale.
func TestExcelInsets(t *testing.T) {
	b := newBuilder(context.Background(), excelDoc(&Sheet{Name: "S"}), pinnedFonts(t), office.Options{})
	for _, tc := range []struct{ size, zoom, right float64 }{
		{11, 1, 12}, {11, 0.87, 11}, {11, 0.6, 7}, {11, 0.39, 5}, {11, 0.12, 2},
		{6, 1, 7}, {14, 1, 15}, {24, 1, 26}, {36, 1, 38}, {14, 2, 30},
	} {
		l, r, _ := b.excelInsets(font{families: []string{"Carlito"}, size: tc.size, excel: true, zoom: tc.zoom})
		if k := tc.zoom / excelPixel; !near(r*k, tc.right, 1e-6) || !near(l*k, tc.right+8, 1e-6) {
			t.Errorf("%v points at %v: insets %.3f and %.3f pixels, want %v and %v", tc.size, tc.zoom, l*k, r*k, tc.right+8, tc.right)
		}
	}
}

// TestConvert_ExcelWrapsAtStatedSize locks where Excel breaks a wrapped
// cell's text set at the printer's size: where the text at its stated size
// breaks, so a line that fits at 11 points stays whole at 11.04.
func TestConvert_ExcelWrapsAtStatedSize(t *testing.T) {
	const s = "wrapped words"
	m := newMeasurer(context.Background(), pinnedFonts(t), "")
	w := m.width(font{families: []string{"Carlito"}, size: 11}, s)
	sh := &Sheet{Name: "S"}
	doc := excelDoc(sh)
	pad := doc.Default.Padding[css.Left] + doc.Default.Padding[css.Right]
	// Wider than the text at 11 points, narrower than at 11.04.
	sh.Columns = []Column{{First: 0, Last: 0, Width: pad + w*1.002}}
	sh.Rows = []Row{{Index: 0, Cells: []Cell{textCell(0, s, &Style{Align: Alignment{Wrap: true}})}}}
	pg := convert(t, doc, office.Options{}).Pages[0]
	for _, r := range runs(pg) {
		if r.text == s {
			return
		}
	}
	t.Errorf("%q broken in a cell it fits at 11 points:\n%s", s, dump(pg))
}
