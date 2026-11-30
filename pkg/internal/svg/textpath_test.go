package svg

import (
	"math"
	"strings"
	"testing"
)

// TestTextPath_Measure holds the distances along a flattened path: a
// point and a direction on the path, none past its ends, and the cap on
// the points a path is flattened into.
func TestTextPath_Measure(t *testing.T) {
	t.Parallel()
	ops, _ := parsePath("M0 0 H10 V10")
	tp := &textPath{}
	tp.flatten(ops)
	if tp.length != 20 {
		t.Fatalf("length %v, want 20", tp.length)
	}
	p, a, ok := tp.at(15)
	if !ok || math.Abs(p.X-10) > 1e-9 || math.Abs(p.Y-5) > 1e-9 || math.Abs(a-math.Pi/2) > 1e-9 {
		t.Errorf("at 15: %v %v %v, want (10, 5) down", p, a, ok)
	}
	if _, _, ok := tp.at(21); ok {
		t.Errorf("a point past the end")
	}
	many, _ := parsePath("M0 0" + strings.Repeat(" c 1 5 2 -5 3 0", 5000))
	big := &textPath{}
	big.flatten(many)
	if len(big.segs) != maxTextPathPoints {
		t.Errorf("%d segments, want the cap %d", len(big.segs), maxTextPathPoints)
	}
}

// TestDraw_TextPath holds how text is set along a path (SVG 2, 11.8):
// each glyph's middle at its distance along the path, from startOffset,
// turned with the path, the glyphs past its end left out, the path's own
// transform applied, a percentage of the path's length, pathLength
// scaling the offset, text-anchor anchoring the run on the path, text
// after the path continuing at its end, and nothing for a textPath that
// names no path.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints text along an arc, along a wave
//     centred at half its length with a bold tspan, along a translated
//     arc, cut at the end of a line with the text after it at the line's
//     end, and nothing on a circle; litho prints the same 1,423 of 359,040
//     pixels apart at 144 dpi.
func TestDraw_TextPath(t *testing.T) {
	t.Parallel()
	// Ahem glyphs are full em squares, the ascent 0.8 em: on a path going
	// down, a glyph of 10 covers 2 to the left of the path and 8 to its
	// right.
	tests := []struct {
		name   string
		src    string
		probes []probe
	}{
		{"down", `<svg width="100" height="100"><path id="p" d="M50 10 V90"/><text font-family="Ahem" font-size="10" fill="blue"><textPath href="#p">XX</textPath></text></svg>`,
			[]probe{{55, 15, blue}, {55, 25, blue}, {45, 15, white}, {55, 35, white}}},
		{"past-the-end", `<svg width="100" height="100"><path id="p" d="M50 10 V25"/><text font-family="Ahem" font-size="10" fill="blue"><textPath href="#p">XXX</textPath></text></svg>`,
			[]probe{{55, 15, blue}, {55, 28, blue}, {55, 33, white}}},
		{"offset-percent", `<svg width="100" height="100"><path id="p" d="M10 50 H90"/><text font-family="Ahem" font-size="10" fill="blue"><textPath href="#p" startOffset="50%">X</textPath></text></svg>`,
			[]probe{{55, 45, blue}, {45, 45, white}}},
		{"path-length", `<svg width="100" height="100"><path id="p" d="M10 50 H90" pathLength="8"/><text font-family="Ahem" font-size="10" fill="blue"><textPath href="#p" startOffset="4">X</textPath></text></svg>`,
			[]probe{{55, 45, blue}, {45, 45, white}}},
		{"anchor", `<svg width="100" height="100"><path id="p" d="M10 50 H90"/><text font-family="Ahem" font-size="10" fill="blue" text-anchor="middle"><textPath href="#p" startOffset="40">XX</textPath></text></svg>`,
			[]probe{{45, 45, blue}, {55, 45, blue}, {35, 45, white}, {65, 45, white}}},
		{"transform", `<svg width="100" height="100"><path id="p" d="M0 0 H80" transform="translate(10 50)"/><text font-family="Ahem" font-size="10" fill="blue"><textPath href="#p">X</textPath></text></svg>`,
			[]probe{{15, 45, blue}, {15, 55, white}}},
		{"after", `<svg width="100" height="100"><path id="p" d="M10 50 H30"/><text font-family="Ahem" font-size="10" fill="blue"><textPath href="#p">X</textPath>X</text></svg>`,
			[]probe{{15, 45, blue}, {25, 45, blue}, {35, 45, white}}},
		{"no-path", `<svg width="100" height="100"><circle id="p" cx="50" cy="50" r="30"/><text font-family="Ahem" font-size="10" fill="blue"><textPath href="#p">XX</textPath></text></svg>`,
			[]probe{{85, 50, white}, {50, 15, white}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := parse(t, tt.src)
			checkProbes(t, drawDoc(t, d, 100, 100), 40, tt.probes)
			if ws := d.Warnings(); len(ws) != 0 {
				t.Errorf("warnings %+v", ws)
			}
		})
	}
}

// TestDraw_TextPathOfNoFiniteOffset draws text on paths whose length or
// start offset leaves a float's range: the text starts at the path's start
// or is left out, and the drawing writes, its clip paths included.
func TestDraw_TextPathOfNoFiniteOffset(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		`<svg width="100" height="100"><path id="p" d="M10 50 H90" pathLength="5e-324"/><clipPath id="c"><text font-family="Ahem" font-size="10"><textPath href="#p" startOffset="0">X</textPath></text></clipPath><rect width="100" height="100" fill="blue" clip-path="url(#c)"/></svg>`,
		`<svg width="100" height="100"><path id="p" d="M10 50 H90" pathLength="5e-324"/><text font-family="Ahem" font-size="10" fill="blue"><textPath href="#p" startOffset="1">X</textPath></text></svg>`,
		`<svg width="100" height="100"><path id="p" d="M0 0 L1e308 1e308 L-1e308 -1e308"/><clipPath id="c"><text font-family="Ahem" font-size="10"><textPath href="#p">X</textPath></text></clipPath><rect width="100" height="100" fill="blue" clip-path="url(#c)"/></svg>`,
	} {
		drawDoc(t, parse(t, src), 100, 100)
	}
}
