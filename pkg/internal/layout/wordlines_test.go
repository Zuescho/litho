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

// TestWriterShades derives the shades of Writer's groove and ridge
// borders, and the dark band of its insets and outsets, from their
// colour as LibreOffice prints them, to 3 levels of 255.
func TestWriterShades(t *testing.T) {
	hex := func(v uint32) typeset.Color {
		return typeset.Color{R: float64(v>>16) / 255, G: float64(v>>8&0xff) / 255, B: float64(v&0xff) / 255, A: 1}
	}
	tests := []struct{ c, dark, mid, light, half uint32 }{
		{0x000000, 0x000000, 0x2A2A2A, 0x535353, 0x000000},
		{0x808080, 0x2B2B2B, 0x565656, 0x838383, 0x404040},
		{0xFF0000, 0x550000, 0xAB0000, 0xFF0606, 0x800000},
		{0x6666FF, 0x0000BB, 0x1212FF, 0x6C6CFF, 0x0000B3},
		{0x99FF66, 0x3EBB00, 0x61FF12, 0x9DFF6C, 0x3CB300},
		{0xFFFFFF, 0xAAAAAA, 0xD5D5D5, 0xFFFFFF, 0x808080},
		{0x003366, 0x003264, 0x005DBA, 0x0D86FF, 0x001A33},
	}
	for _, tt := range tests {
		dark, mid, light, half := writerShades(hex(tt.c))
		for i, pair := range [4]struct {
			got  typeset.Color
			want uint32
		}{{dark, tt.dark}, {mid, tt.mid}, {light, tt.light}, {half, tt.half}} {
			want := hex(pair.want)
			if math.Abs(pair.got.R-want.R) > 3.0/255 || math.Abs(pair.got.G-want.G) > 3.0/255 || math.Abs(pair.got.B-want.B) > 3.0/255 {
				t.Errorf("%06X shade %d = %+v, want %06X", tt.c, i, pair.got, pair.want)
			}
		}
	}
}

// TestBorders_WriterLines draws Writer's double line from the box's outer
// edge in on every side: the wide line outside, the thin one inside, on
// the bottom and the right sides too.
func TestBorders_WriterLines(t *testing.T) {
	root := doc(el(sty(width(2), height(2), border(4, css.Double, red), func(s *css.Style) {
		for i := range s.Border {
			// A line of 2 pixels outside, a gap and a line of a pixel each.
			s.Border[i].Lines = css.BorderLines{Kind: css.LinesWriterDouble, Twips: [3]uint8{30, 15, 15}}
		}
	})))
	img := render(t, run(t, root, page(10, 10)), 1)
	red := color.NRGBA{255, 0, 0, 255}
	want := []bool{true, true, false, true, false, false, true, false, true, true}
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

// TestBorders_WriterHairline draws a band of Writer's double line
// thinner than the thinnest stroke at that stroke, centred on the band.
func TestBorders_WriterHairline(t *testing.T) {
	g := &ditem{group: true}
	bdr := css.Border{Width: 0.8, Style: css.Double, Lines: css.BorderLines{Kind: css.LinesWriterDouble, Twips: [3]uint8{15, 0, 1}}}
	linesSide(g, css.Top, bdr, typeset.Color{A: 1}, typeset.Rect{Width: 10, Height: 10}, [4]float64{0.8, 0.8, 0.8, 0.8})
	if len(g.kids) != 2 {
		t.Fatalf("%d bands", len(g.kids))
	}
	ops := g.kids[1].frag.(*typeset.Path).Ops
	if y0, y1 := ops[0].P[0].Y, ops[2].P[0].Y; !near(y0, 0.725) || !near(y1, 0.825) {
		t.Errorf("thin band from %v to %v, want 0.725 to 0.825", y0, y1)
	}
}

// TestWaveSide draws a wave border's side as a zigzag stroked inside its
// band, teeth of half the period from the side's start to its end, and
// each zigzag of a doubleWave border in its own band.
func TestWaveSide(t *testing.T) {
	r := typeset.Rect{X: 10, Y: 20, Width: 60, Height: 30}
	p := waveSide(css.Top, r, 0, 3, 6, typeset.Color{A: 1})
	if p.Stroke == nil || p.Fill != nil || len(p.Ops) != 21 {
		t.Fatalf("path of %d ops, stroke %v, fill %v; want 20 stroked teeth", len(p.Ops), p.Stroke, p.Fill)
	}
	for i, op := range p.Ops {
		pt := op.P[0]
		want := 3 - waveStroke/2
		if i%2 == 1 {
			want = waveStroke / 2
		}
		if math.Abs(pt.X-(10+3*float64(i))) > 1e-9 || math.Abs(pt.Y-(20+want)) > 1e-9 {
			t.Errorf("op %d at %+v", i, pt)
		}
	}
	b := waveSide(css.Right, r, 2.625, 5.25, 6, typeset.Color{A: 1})
	for _, op := range b.Ops {
		if x := op.P[0].X; x > 70-2.625+1e-9 || x < 70-5.25-1e-9 {
			t.Errorf("right side zigzag at x %v, want within its band", x)
		}
	}
	if wave, period := (css.BorderLines{Kind: css.LinesDoubleWave}).Wave(); !wave || period != 6 {
		t.Errorf("doubleWave draws a wave %v of period %v", wave, period)
	}
}
