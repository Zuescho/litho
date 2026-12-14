package sheet

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// filledPaths returns the filled paths of a page, their points in page
// coordinates from the bottom edge.
func filledPaths(pg *typeset.Page) [][]typeset.Point {
	var out [][]typeset.Point
	var walk func(frags []typeset.Fragment, m typeset.Matrix)
	walk = func(frags []typeset.Fragment, m typeset.Matrix) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Fill == nil || v.Fill.Color.A == 0 {
					continue
				}
				var pts []typeset.Point
				for _, op := range v.Ops {
					if op.Kind == typeset.MoveTo || op.Kind == typeset.LineTo {
						p := op.P[0]
						pts = append(pts, typeset.Point{X: m.A*p.X + m.C*p.Y + m.E, Y: pg.Height - (m.B*p.X + m.D*p.Y + m.F)})
					}
				}
				out = append(out, pts)
			case *typeset.Group:
				t := v.Transform
				if t == (typeset.Matrix{}) {
					t = typeset.Identity
				}
				walk(v.Content, mul(t, m))
			}
		}
	}
	walk(pg.Content, typeset.Identity)
	return out
}

// TestConvert_ExcelTurnedText locks how Excel sets turned cell text: a
// bordered cell is a parallelogram whose top edge moves h/tan(angle)
// along the row, its left-aligned baseline 1.1955 font sizes from the
// left side measured square to it and starting 1.7 points above the
// bottom; a cell without a border keeps its rectangle and sets the
// line's box 1.1 points inside its left edge; a quarter turn sets a
// right-aligned line 0.15 font sizes and 3.27 points from the right edge,
// starting 0.66 points above the bottom.
func TestConvert_ExcelTurnedText(t *testing.T) {
	line := Border{Line: LineSolid, Width: 0.75, Color: css.Color{A: 1}}
	box := [4]Border{line, line, line, line}
	fill := Fill{Color: css.Color{R: 0.8, G: 0.9, B: 1, A: 1}}
	bordered := &Style{Border: box, Fill: fill, Align: Alignment{Rotation: 45, Horizontal: HLeft, Vertical: VBottom}}
	plain := &Style{Align: Alignment{Rotation: 45, Horizontal: HLeft, Vertical: VBottom}}
	up := &Style{Align: Alignment{Rotation: 90, Horizontal: HRight, Vertical: VBottom}}
	sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Height: 60, CustomHeight: true, Cells: []Cell{
		textCell(0, "Bordered", bordered), textCell(2, "Plain", plain), textCell(4, "Up", up),
	}}}}
	pg := convert(t, excelDoc(sh), office.Options{}).Pages[0]
	var cell []typeset.Point
	for _, p := range filledPaths(pg) {
		// The sheared fill, not a border's band.
		if len(p) == 4 && p[3].X-p[0].X > 1 {
			cell = p
		}
	}
	if cell == nil {
		t.Fatalf("no parallelogram filled: %v", filledPaths(pg))
	}
	x0, bottom := cell[0].X, cell[0].Y
	w, h := cell[1].X-cell[0].X, cell[3].Y-cell[0].Y
	if !near(cell[3].X-x0, h, 0.01) || !near(cell[2].X-cell[1].X, h, 0.01) {
		t.Errorf("parallelogram %v: top edge moves %.2f, want the row's %.2f", cell, cell[3].X-x0, h)
	}
	s := math.Sqrt(0.5)
	a := 11 * excelTurnAscent
	if r := find(t, pg, "Bordered"); !near(s*(r.x-x0)-s*(r.y-bottom), a, 0.05) || !near(r.y-bottom, excelTurnStart, 0.05) {
		t.Errorf("bordered line at (%.2f, %.2f) of the cell: %.2f from the side, want %.2f, %.2f above the bottom", r.x-x0, r.y-bottom, s*(r.x-x0)-s*(r.y-bottom), a, excelTurnStart)
	}
	if r := find(t, pg, "Plain"); !near(r.x-(x0+2*w)-a*s, excelTurnInset, 0.05) {
		t.Errorf("plain line's box %.2f inside the cell, want %.2f", r.x-(x0+2*w)-a*s, excelTurnInset)
	}
	right := 11*excelTurnDescent + excelTurnSide
	if r := find(t, pg, "Up"); !near(x0+5*w-r.x, right, 0.05) || !near(r.y-bottom, excelQuarterStart, 0.05) {
		t.Errorf("quarter turn at %.2f from the right, %.2f above the bottom, want %.2f and %.2f", x0+5*w-r.x, r.y-bottom, right, excelQuarterStart)
	}
}

// TestTurnedLines locks how a turned cell's text breaks: at its line
// breaks, and at the last space before a line would grow past the room,
// a word longer than the room kept whole.
// TestConvert_ExcelTurnedWrapClipped locks that Excel clips the lines of
// a wrapped turned cell to the cell across the row and writes no line
// the clip hides whole, where text that does not wrap runs past the cell.
func TestConvert_ExcelTurnedWrapClipped(t *testing.T) {
	line := Border{Line: LineSolid, Width: 0.75, Color: css.Color{A: 1}}
	box := [4]Border{line, line, line, line}
	wrapped := &Style{Border: box, Align: Alignment{Rotation: 90, Horizontal: HLeft, Wrap: true}}
	plain := &Style{Border: box, Align: Alignment{Rotation: 90, Horizontal: HLeft}}
	sh := &Sheet{Name: "S", Columns: []Column{{First: 0, Last: 0, Width: 36}, {First: 2, Last: 2, Width: 36}},
		Rows: []Row{{Index: 0, Height: 44.25, CustomHeight: true, Cells: []Cell{
			textCell(0, "text rotated by 90 degrees", wrapped), textCell(2, "unwrapped", plain),
		}}}}
	pg := convert(t, excelDoc(sh), office.Options{}).Pages[0]
	for _, r := range runs(pg) {
		if r.text == "degrees" {
			t.Errorf("the wrapped line past the cell's side is written:\n%s", dump(pg))
		}
	}
	find(t, pg, "by 90 ")
	find(t, pg, "unwrapped")
}

func TestTurnedLines(t *testing.T) {
	b := &pageBuilder{builder: &builder{m: newMeasurer(t.Context(), pinnedFonts(t), "")}}
	f := font{families: []string{"Carlito"}, size: 11}
	one := b.m.width(f, "alpha")
	for _, tc := range []struct {
		text string
		room float64
		want []string
	}{
		{"alpha beta", 0, []string{"alpha beta"}},
		{"alpha beta\ngamma", 0, []string{"alpha beta", "gamma"}},
		{"alpha beta gamma", one + 1, []string{"alpha ", "beta ", "gamma"}},
		{"alphabetagamma delta", one, []string{"alphabetagamma ", "delta"}},
	} {
		d := &display{text: tc.text}
		var got []string
		for _, l := range b.turnedLines(d, f, tc.room) {
			got = append(got, l.text)
		}
		if len(got) != len(tc.want) {
			t.Errorf("%q in %.1f: %q, want %q", tc.text, tc.room, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%q in %.1f: %q, want %q", tc.text, tc.room, got, tc.want)
				break
			}
		}
	}
}

// TestConvert_ExcelStackedText locks Excel's stacked text: characters a
// printed line apart, centred in the cell under the general alignment, as
// a centred line is.
func TestConvert_ExcelStackedText(t *testing.T) {
	stacked := &Style{Align: Alignment{Stacked: true, Vertical: VTop}}
	centred := &Style{Align: Alignment{Horizontal: HCenter}}
	sh := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, Height: 60, CustomHeight: true, Cells: []Cell{textCell(0, "XY", stacked)}},
		{Index: 1, Cells: []Cell{textCell(0, "X", centred)}},
	}}
	pg := convert(t, excelDoc(sh), office.Options{}).Pages[0]
	var xs, ys []float64
	for _, r := range runs(pg) {
		if r.text == "X" || r.text == "Y" {
			xs, ys = append(xs, r.x), append(ys, r.y)
		}
	}
	if len(ys) != 3 {
		t.Fatalf("runs %v, want X, Y and X:\n%s", ys, dump(pg))
	}
	if !near(ys[0]-ys[1], 14.52, 0.01) {
		t.Errorf("stacked characters %.2f apart, want 14.52", ys[0]-ys[1])
	}
	if !near(xs[0], xs[2], 0.01) {
		t.Errorf("stacked X at %.2f, centred X at %.2f", xs[0], xs[2])
	}
}
