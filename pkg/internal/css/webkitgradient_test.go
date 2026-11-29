package css

import (
	"reflect"
	"testing"
)

// TestWebkitGradient checks -webkit-gradient(), read as Chromium paints
// it: a linear gradient between two points of its box and a radial one
// between two circles, points by keyword, number of pixels and
// percentage, stops from(), to() and color-stop() clamped to 0 to 1 and
// sorted by offset; and the values it refuses.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 paints six -webkit-gradient() backgrounds
//     (top to bottom, three stops across, a radial glow, corner to corner,
//     between two pixel points, between two offset circles) as litho does.
func TestWebkitGradient(t *testing.T) {
	t.Parallel()
	red, lime, blue := rgb(255, 0, 0), rgb(0, 255, 0), rgb(0, 0, 255)
	at := func(c Color, p float64) GradientStop { return GradientStop{Color: c, Position: pct(p)} }
	for _, tc := range []struct {
		decl string
		want *Gradient
	}{
		{"-webkit-gradient(linear, left top, left bottom, from(red), to(blue))", &Gradient{
			Points: &GradientPoints{From: [2]Dimension{pct(0), pct(0)}, To: [2]Dimension{pct(0), pct(1)}},
			Stops:  []GradientStop{at(red, 0), at(blue, 1)},
		}},
		{"-webkit-gradient(linear, 20 10, 100% center, to(blue), color-stop(150%, lime), color-stop(0.3, red))", &Gradient{
			Points: &GradientPoints{From: [2]Dimension{pts(15), pts(7.5)}, To: [2]Dimension{pct(1), pct(0.5)}},
			Stops:  []GradientStop{at(red, 0.3), at(blue, 1), at(lime, 1)},
		}},
		{"-webkit-gradient(radial, 50% 50%, 0, right bottom, 40, from(red), to(blue))", &Gradient{
			Kind:   RadialGradient,
			Points: &GradientPoints{From: [2]Dimension{pct(0.5), pct(0.5)}, To: [2]Dimension{pct(1), pct(1)}, ToRadius: 30},
			Stops:  []GradientStop{at(red, 0), at(blue, 1)},
		}},
	} {
		s := styleOf(t, "background-image: "+tc.decl)
		if !reflect.DeepEqual(exported(s.BackgroundGradient), tc.want) {
			t.Errorf("%s:\n got %+v %+v\nwant %+v %+v", tc.decl, s.BackgroundGradient, s.BackgroundGradient.Points, tc.want, tc.want.Points)
		}
	}
	for _, decl := range []string{
		"-webkit-gradient(conic, left top, left bottom, from(red), to(blue))",
		"-webkit-gradient(linear, left, left bottom, from(red))",
		"-webkit-gradient(linear, top left, left bottom, from(red))",
		"-webkit-gradient(radial, 0 0, -1, 0 0, 10, from(red))",
		"-webkit-gradient(linear, 0 0, 0 1, red)",
		"-webkit-gradient(linear, 0 0, 0 1, color-stop(red, 1))",
	} {
		if s := styleOf(t, "background-image: "+decl); s.BackgroundGradient != nil {
			t.Errorf("%s: parsed as %+v", decl, s.BackgroundGradient)
		}
	}
}
