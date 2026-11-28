package layout

import (
	"image/color"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestBorders_Lines draws a thin-thick border's bands in the same order
// from the top or the left on every side: the thick line above or left of
// the gap and the thin line, on the bottom and the right sides too.
func TestBorders_Lines(t *testing.T) {
	root := doc(el(sty(width(2), height(2), border(4, css.Double, red), func(s *css.Style) {
		for i := range s.Border {
			// A thick line of 1.5 points, 2 pixels, then a gap and a thin
			// line of 0.75 points, a pixel each.
			s.Border[i].Lines = css.BorderLines{Kind: css.LinesThinThickSmall, Eighths: 12}
		}
	})))
	img := render(t, run(t, root, page(10, 10)), 1)
	red := color.NRGBA{255, 0, 0, 255}
	want := []bool{true, true, false, true, false, false, true, true, false, true}
	for i, ink := range want {
		if i == 4 || i == 5 {
			continue
		}
		for _, p := range [][2]int{{4, i}, {i, 4}} {
			if got := at(img, p[0], p[1]) == red; got != ink {
				t.Errorf("pixel (%d, %d) inked %v, want %v", p[0], p[1], got, ink)
			}
		}
	}
}

// TestWordShades derives the light, middle and dark bands of a 3-D
// border from its colour as Word prints them, to 3 levels of 255, but
// the middle band of FF8080, which Word also makes less saturated.
func TestWordShades(t *testing.T) {
	hex := func(v uint32) typeset.Color {
		return typeset.Color{R: float64(v>>16) / 255, G: float64(v>>8&0xff) / 255, B: float64(v&0xff) / 255, A: 1}
	}
	tests := []struct {
		c                uint32
		light, mid, dark uint32
	}{
		{0x000000, 0xC0C0C0, 0x606060, 0x000000},
		{0x202020, 0x747474, 0x2A2A2A, 0x1F1F1F},
		{0x404040, 0x6A6A6A, 0x202020, 0x151515},
		{0x800000, 0xD50000, 0x400000, 0x2B0000},
		{0x0070C0, 0x159CFF, 0x004A80, 0x003E6A},
		{0x00B050, 0x06FF76, 0x007133, 0x005B29},
		{0xFF0000, 0xFF0000, 0x6B0000, 0x550000},
		{0xFF8080, 0xFF8080, 0xD51616, 0xD50000},
		{0xE0E0E0, 0xE0E0E0, 0x959595, 0x8B8B8B},
		{0xFFFFFF, 0xFFFFFF, 0xA0A0A0, 0x808080},
	}
	for _, tt := range tests {
		got := wordShades(hex(tt.c))
		for i, w := range [3]uint32{tt.light, tt.mid, tt.dark} {
			want, tol := hex(w), 3.0/255
			if tt.c == 0xFF8080 && i == 1 {
				tol = 23.0 / 255
			}
			if math.Abs(got[i].R-want.R) > tol || math.Abs(got[i].G-want.G) > tol || math.Abs(got[i].B-want.B) > tol {
				t.Errorf("%06X band %d = %+v, want %06X", tt.c, i, got[i], w)
			}
		}
	}
}
