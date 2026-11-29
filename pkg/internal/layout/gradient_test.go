package layout

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// gstops returns gradient stops of colours at px positions, NaN for none.
func gstops(v ...any) []css.GradientStop {
	var out []css.GradientStop
	for i := 0; i < len(v); i += 2 {
		s := css.GradientStop{Position: css.Dimension{Kind: css.Auto}}
		if c, ok := v[i].(css.Color); ok {
			s.Color = c
		} else {
			s.Hint = true
		}
		switch p := v[i+1].(type) {
		case float64:
			if !math.IsNaN(p) {
				s.Position = css.Pts(px(p))
			}
		case css.Dimension:
			s.Position = p
		}
		out = append(out, s)
	}
	return out
}

// grad sets a background gradient.
func grad(g *css.Gradient) func(*css.Style) {
	return func(s *css.Style) { s.BackgroundGradient = g }
}

func TestGradient_LinearSharpStops(t *testing.T) {
	t.Parallel()
	g := &css.Gradient{Angle: 90, Stops: gstops(lime, 2.0, blue, 0.0, blue, 4.0, red, 0.0)}
	res := run(t, doc(el(sty(width(6), height(2), grad(g)))), page(6, 2))
	assertPixels(t, res, 1, `
		GGBBRR
		GGBBRR`)
}

func TestGradient_ToCornerAndRepeat(t *testing.T) {
	t.Parallel()
	// to bottom right on a square: the line runs along the diagonal, the
	// switch at its middle cuts the anti-diagonal.
	g := &css.Gradient{Corner: [2]int8{1, 1}, Stops: gstops(red, css.Dimension{Kind: css.Percent, Value: 0.5}, blue, css.Dimension{Kind: css.Percent, Value: 0.5})}
	res := run(t, doc(el(sty(width(4), height(4), grad(g)))), page(4, 4))
	assertPixels(t, res, 1, `
		RRR?
		RR?B
		R?BB
		?BBB`)
	// A 2px period from 1px repeats both ways along a 6px line.
	g = &css.Gradient{Angle: 90, Repeating: true, Stops: gstops(red, 1.0, red, 2.0, blue, 2.0, blue, 3.0)}
	res = run(t, doc(el(sty(width(6), height(1), grad(g)))), page(6, 1))
	assertPixels(t, res, 1, `BRBRBR`)
}

func TestGradient_RadialCircle(t *testing.T) {
	t.Parallel()
	g := &css.Gradient{
		Kind: css.RadialGradient, Circle: true, Size: css.RadialExplicit,
		Radius: [2]css.Dimension{css.Pts(px(2)), css.Pts(px(2))},
		Center: [2]css.Dimension{{Kind: css.Percent, Value: 0.5}, {Kind: css.Percent, Value: 0.5}},
		Stops:  gstops(red, css.Dimension{Kind: css.Percent, Value: 1}, blue, css.Dimension{Kind: css.Percent, Value: 1}),
	}
	res := run(t, doc(el(sty(width(6), height(6), grad(g)))), page(6, 6))
	assertPixels(t, res, 1, `
		BBBBBB
		BBRRBB
		BRRRRB
		BRRRRB
		BBRRBB
		BBBBBB`)
}

func TestGradient_Conic(t *testing.T) {
	t.Parallel()
	// From 90deg, right: red over the first half turn, through bottom,
	// blue over the second, through top (CSS Images 4, 3.3).
	half := css.Dimension{Kind: css.Percent, Value: 0.5}
	g := &css.Gradient{
		Kind: css.ConicGradient, Angle: 90,
		Center: [2]css.Dimension{{Kind: css.Percent, Value: 0.5}, {Kind: css.Percent, Value: 0.5}},
		Stops:  gstops(red, half, blue, half),
	}
	res := run(t, doc(el(sty(width(6), height(6), grad(g)))), page(6, 6))
	assertPixels(t, res, 1, `
		BBBBBB
		BBBBBB
		BBBBBB
		RRRRRR
		RRRRRR
		RRRRRR`)
	// A repeating conic gradient of four sectors.
	q := css.Dimension{Kind: css.Percent, Value: 0.25}
	g = &css.Gradient{
		Kind: css.ConicGradient, Repeating: true,
		Center: [2]css.Dimension{{Kind: css.Percent, Value: 0.5}, {Kind: css.Percent, Value: 0.5}},
		Stops:  gstops(red, css.Dimension{Kind: css.Percent}, red, q, blue, q, blue, half),
	}
	res = run(t, doc(el(sty(width(4), height(4), grad(g)))), page(4, 4))
	assertPixels(t, res, 1, `
		BBRR
		BBRR
		RRBB
		RRBB`)
}

func TestGradient_BackgroundSizeTilesAndClip(t *testing.T) {
	t.Parallel()
	// A 2px tile of red then blue, repeated over the padding box from the
	// content box's corner.
	g := &css.Gradient{Angle: 90, Stops: gstops(red, 1.0, blue, 1.0)}
	res := run(t, doc(el(sty(width(4), height(1), padding(1), grad(g), func(s *css.Style) {
		s.BackgroundSize = css.BackgroundSize{Kind: css.SizeExplicit, Width: css.Pts(px(2)), Height: css.Dimension{Kind: css.Auto}}
		s.BackgroundOrigin = css.ContentEdge
	}))), page(6, 3))
	assertPixels(t, res, 1, `
		BRBRBR
		BRBRBR
		BRBRBR`)
}

func TestGradient_PageBackground(t *testing.T) {
	t.Parallel()
	st := css.Initial()
	st.BackgroundGradient = &css.Gradient{Angle: 180, Stops: gstops(red, 2.0, blue, 2.0)}
	pb := page(3, 4)
	pb.Background = st
	res := run(t, doc(), pb)
	assertPixels(t, res, 1, `
		RRR
		RRR
		BBB
		BBB`)
	hidden := el(sty(display(css.DisplayNone)))
	res = run(t, hidden, pb)
	assertPixels(t, res, 1, `
		___
		___
		___
		___`)
}

func TestGradient_ColorStops(t *testing.T) {
	t.Parallel()
	e := newEngine(t.Context(), nil, Options{}, 100, 100)
	for _, tc := range []struct {
		name  string
		g     *css.Gradient
		solid typeset.Color
	}{
		{"one stop", &css.Gradient{Stops: gstops(red, math.NaN())}, typeset.Color{R: 1, A: 1}},
		{
			"repeating without period: equidistant average", &css.Gradient{Repeating: true, Stops: gstops(black, 3.0, black, 3.0, css.Color{R: 0.5, B: 0.5, A: 1}, 3.0, css.Color{R: 0.5, B: 0.5, A: 1}, 3.0)},
			typeset.Color{R: 0.25, B: 0.25, A: 1},
		},
		{"radial before its centre", &css.Gradient{Stops: gstops(red, -3.0, blue, -1.0)}, typeset.Color{B: 1, A: 1}},
	} {
		_, _, _, solid, ok := e.colorStops(tc.g, px(10), px(10), tc.name == "radial before its centre", false, 0)
		if ok || math.Abs(solid.R-tc.solid.R) > 1e-6 || math.Abs(solid.B-tc.solid.B) > 1e-6 || solid.A != tc.solid.A {
			t.Errorf("%s: solid %v %v, want %v", tc.name, solid, ok, tc.solid)
		}
	}
	// Too many periods fall back to the average colour, with a warning.
	g := &css.Gradient{Repeating: true, Stops: gstops(red, 0.0, blue, 0.01)}
	if _, _, _, _, ok := e.colorStops(g, 1000, 1000, false, false, 0); ok || len(e.warnings) != 1 {
		t.Errorf("unrolled %v, warnings %v", ok, e.warnings)
	}
	// A hint and a change of alpha split their ramp; the stops stay in
	// order within [0, 1].
	g = &css.Gradient{Stops: gstops(red, 0.0, nil, 2.0, css.Color{B: 1, A: 0.5}, 10.0)}
	stops, lo, hi, _, ok := e.colorStops(g, px(10), px(10), false, false, 0)
	if !ok || len(stops) < gradientSplits || math.IsNaN(hi) || math.IsNaN(lo) || hi <= lo || stops[0].Offset != 0 || stops[len(stops)-1].Offset != 1 {
		t.Fatalf("stops %v over [%v, %v]", stops, lo, hi)
	}
	sh := &typeset.Shading{To: typeset.Point{X: 1}, Stops: stops}
	doc := &typeset.Document{Pages: []*typeset.Page{{Width: 10, Height: 10, Content: []typeset.Fragment{
		&typeset.Path{Ops: rectOps(typeset.Rect{Width: 10, Height: 10}), Fill: &typeset.Fill{Shading: sh}},
	}}}}
	if err := doc.Validate(t.Context()); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

// TestGradient_ReplacedPicture locks that a gradient picture fills the
// content box of its replaced box, sized there as an image without a
// natural size (CSS Images 3, 5.2).
func TestGradient_ReplacedPicture(t *testing.T) {
	t.Parallel()
	g := &css.Gradient{Angle: 90, Stops: gstops(lime, 2.0, blue, 0.0, blue, 4.0, red, 0.0)}
	pic := &Picture{Gradient: g, Width: px(300), Height: px(150), NoNaturalWidth: true, NoNaturalHeight: true, NoRatio: true}
	root := doc(&Node{Kind: Replaced, Style: sty(width(6), height(2), margin(1), func(s *css.Style) { s.Display = css.Block }), Picture: pic})
	res := run(t, root, page(8, 4))
	assertPixels(t, res, 1, `
		________
		_GGBBRR_
		_GGBBRR_
		________`)
}

// TestGradient_DiagonalCorner checks a Diagonal corner gradient, as a
// prefixed legacy one is drawn: its line runs from corner to corner, so
// the switch at its middle crosses a wide box almost upright, where "to
// bottom right" cuts it along the other diagonal (RRRRRRBB over
// RRBBBBBB).
func TestGradient_DiagonalCorner(t *testing.T) {
	t.Parallel()
	half := css.Dimension{Kind: css.Percent, Value: 0.5}
	g := &css.Gradient{Corner: [2]int8{1, 1}, Diagonal: true, Stops: gstops(red, half, blue, half)}
	res := run(t, doc(el(sty(width(8), height(2), grad(g)))), page(8, 2))
	assertPixels(t, res, 1, `
		RRRRBBBB
		RRRRBBBB`)
}

// TestGradient_Points checks a gradient placed by points of its box, as
// -webkit-gradient() writes it (css.GradientPoints): a linear one along
// the line between its points, padded past them, and a radial one between
// two circles.
func TestGradient_Points(t *testing.T) {
	t.Parallel()
	half := css.Dimension{Kind: css.Percent, Value: 0.5}
	quarter := css.Dimension{Kind: css.Percent, Value: 0.25}
	g := &css.Gradient{
		Points: &css.GradientPoints{From: [2]css.Dimension{css.Pts(px(1)), half}, To: [2]css.Dimension{css.Pts(px(5)), half}},
		Stops:  gstops(red, quarter, blue, quarter),
	}
	res := run(t, doc(el(sty(width(6), height(1), grad(g)))), page(6, 1))
	assertPixels(t, res, 1, `RRBBBB`)
	full := css.Dimension{Kind: css.Percent, Value: 1}
	g = &css.Gradient{
		Kind:   css.RadialGradient,
		Points: &css.GradientPoints{From: [2]css.Dimension{half, half}, To: [2]css.Dimension{half, half}, ToRadius: px(2)},
		Stops:  gstops(red, full, blue, full),
	}
	res = run(t, doc(el(sty(width(6), height(6), grad(g)))), page(6, 6))
	assertPixels(t, res, 1, `
		BBBBBB
		BBRRBB
		BRRRRB
		BRRRRB
		BBRRBB
		BBBBBB`)
}
