package shape

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// covered reports whether (x, y) lies inside ops filled by the even-odd
// rule, its subpaths polygons.
func covered(ops []typeset.PathOp, x, y float64) bool {
	in := false
	var poly []typeset.Point
	flush := func() {
		for i := range poly {
			a, b := poly[i], poly[(i+1)%len(poly)]
			if (a.Y > y) != (b.Y > y) && x < a.X+(y-a.Y)*(b.X-a.X)/(b.Y-a.Y) {
				in = !in
			}
		}
		poly = nil
	}
	for _, op := range ops {
		switch op.Kind {
		case typeset.MoveTo:
			flush()
			poly = append(poly, op.P[0])
		case typeset.LineTo:
			poly = append(poly, op.P[0])
		case typeset.ClosePath:
			flush()
		}
	}
	flush()
	return in
}

// TestStroke_CompoundBands checks that a solid compound line around a
// clockwise rectangle is its bands filled as rings, the left of the
// path's direction outside: across the left edge of a 12 pt line, dbl
// paints the outer and inner thirds, thickThin three fifths outside and a
// fifth inside, thinThick the reverse, tri sixths and the middle third.
func TestStroke_CompoundBands(t *testing.T) {
	rect := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 100, Y: 100}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 300, Y: 100}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 300, Y: 200}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 100, Y: 200}}},
		{Kind: typeset.ClosePath},
	}
	black := typeset.Color{A: 1}
	for _, tc := range []struct {
		c    Compound
		want string // across the left edge from x = 94.5 to 105.5, 1 pt apart
	}{
		{CompoundDouble, "####....####"},
		{CompoundThickThin, "#######...##"},
		{CompoundThinThick, "##...#######"},
		{CompoundTriple, "##..####..##"},
	} {
		frags := Stroke(rect, Line{Width: 12, Color: black, Compound: tc.c})
		var got []byte
		for x := 94.5; x < 106; x++ {
			c := byte('.')
			for _, f := range frags {
				p, ok := f.(*typeset.Path)
				if !ok || p.Fill == nil || p.Stroke != nil || p.Fill.Rule != typeset.EvenOdd {
					t.Fatalf("%v: fragment %+v, want even-odd fills alone", tc.c, f)
				}
				if covered(p.Ops, x, 150) {
					c = '#'
				}
			}
			got = append(got, c)
		}
		if string(got) != tc.want {
			t.Errorf("%v across the left edge %s, want %s", tc.c, got, tc.want)
		}
	}
}

// TestStroke_CompoundPastCapIsSingle checks that a compound line whose
// outline flattens past maxCompoundPoints is stroked single, and that a
// dashed compound line is stroked single and dashed, as Word prints a
// dotted double line, or as its bands dashed, as PowerPoint prints it.
func TestStroke_CompoundPastCapIsSingle(t *testing.T) {
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{}}}}
	for i := range maxCompoundPoints/compoundSteps + 1 {
		x := float64(i + 1)
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: x - 0.7, Y: 1}, {X: x - 0.3, Y: 1}, {X: x}}})
	}
	frags := Stroke(ops, Line{Width: 3, Color: typeset.Color{A: 1}, Compound: CompoundDouble})
	if len(frags) != 1 || frags[0].(*typeset.Path).Stroke == nil {
		t.Errorf("%d fragments, want the single stroke past the cap", len(frags))
	}
	short := ops[:3]
	if frags := Stroke(short, Line{Width: 3, Color: typeset.Color{A: 1}, Compound: CompoundDouble}); len(frags) != 2 {
		t.Errorf("%d fragments under the cap, want the two bands", len(frags))
	}
	frags = Stroke(short, Line{Width: 3, Color: typeset.Color{A: 1}, Compound: CompoundDouble, Dash: []float64{3, 9}})
	if len(frags) != 1 || frags[0].(*typeset.Path).Stroke == nil || len(frags[0].(*typeset.Path).Stroke.Dash) != 2 {
		t.Errorf("dashed compound line %+v, want one dashed stroke", frags)
	}
	frags = Stroke(short, Line{Width: 3, Color: typeset.Color{A: 1}, Compound: CompoundDouble, Dash: []float64{3, 9}, DashBands: true})
	if len(frags) != 2 {
		t.Fatalf("%d fragments, want the two bands dashed", len(frags))
	}
	for _, f := range frags {
		if st := f.(*typeset.Path).Stroke; st == nil || st.Width != 1 || len(st.Dash) != 2 {
			t.Errorf("band %+v, want a dashed stroke a third of the width", f)
		}
	}
}

// TestParseCompound reads the values of ST_CompoundLine.
func TestParseCompound(t *testing.T) {
	for v, want := range map[string]Compound{"sng": CompoundSingle, "dbl": CompoundDouble, "thickThin": CompoundThickThin, "thinThick": CompoundThinThick, "tri": CompoundTriple, "bogus": CompoundSingle} {
		if got := ParseCompound(v); got != want {
			t.Errorf("ParseCompound(%q) = %v, want %v", v, got, want)
		}
	}
}
