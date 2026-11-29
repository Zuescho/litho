package office

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestHatchLines draws the sets of a hatch through the area's top-left
// corner, distance apart, a double hatch's second set at a right angle and
// a triple hatch's third 45 degrees clockwise of the first, and refuses a
// hatch without spacing or of too many lines.
func TestHatchLines(t *testing.T) {
	r := typeset.Rect{X: 10, Y: 20, Width: 100, Height: 50}
	// lines returns the direction of each line, in degrees counter-
	// clockwise with y down, and its offset from the top-left corner along
	// its normal.
	type line struct{ angle, offset float64 }
	lines := func(ops []typeset.PathOp) []line {
		var out []line
		for i := 0; i+1 < len(ops); i += 2 {
			p, q := ops[i].P[0], ops[i+1].P[0]
			a := math.Mod(math.Atan2(-(q.Y-p.Y), q.X-p.X)*180/math.Pi+360, 180)
			l := math.Hypot(q.X-p.X, q.Y-p.Y)
			nx, ny := -(q.Y-p.Y)/l, (q.X-p.X)/l
			out = append(out, line{math.Round(a*1000) / 1000, (p.X-r.X)*nx + (p.Y-r.Y)*ny})
		}
		return out
	}
	cases := []struct {
		style  HatchStyle
		angle  float64
		angles []float64
	}{
		{HatchSingle, 0, []float64{0}},
		{HatchDouble, 45, []float64{45, 135}},
		{HatchTriple, 30, []float64{30, 120, 165}},
	}
	for _, tc := range cases {
		ls := lines(HatchLines(tc.style, 7, tc.angle, r))
		seen := map[float64]int{}
		for _, l := range ls {
			seen[l.angle]++
			// Every line lies a whole number of distances from the corner.
			if k := l.offset / 7; math.Abs(k-math.Round(k)) > 1e-6 {
				t.Errorf("style %d: a line at %g lies %g from the corner, not a multiple of 7", tc.style, l.angle, l.offset)
			}
		}
		if len(seen) != len(tc.angles) {
			t.Errorf("style %d at %g: sets %v, want %v", tc.style, tc.angle, seen, tc.angles)
		}
		for _, a := range tc.angles {
			if seen[a] == 0 {
				t.Errorf("style %d at %g: no line at %g (sets %v)", tc.style, tc.angle, a, seen)
			}
		}
	}
	if got := HatchLines(HatchSingle, 0, 0, r); got != nil {
		t.Errorf("a hatch without spacing drew %d ops", len(got))
	}
	if got := HatchLines(HatchSingle, 1e-6, 0, r); got != nil {
		t.Errorf("a hatch of %d lines drew them", len(got)/2)
	}
}
