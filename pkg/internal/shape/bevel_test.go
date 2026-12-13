package shape

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// bandAt returns the colour the bands paint at pt, the last band whose
// subpath holds it, false for none.
func bandAt(frags []typeset.Fragment, pt typeset.Point) (typeset.Color, bool) {
	var c typeset.Color
	found := false
	var walk func(frags []typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Path:
				var poly []typeset.Point
				for _, op := range v.Ops {
					switch op.Kind {
					case typeset.MoveTo, typeset.LineTo:
						poly = append(poly, op.P[0])
					case typeset.ClosePath:
						if contains(poly, pt) {
							c, found = v.Fill.Color, true
						}
						poly = poly[:0]
					case typeset.CurveTo:
					}
				}
			}
		}
	}
	walk(frags)
	return c, found
}

// TestScene_BevelLightsAsPowerPointPrints checks the shades of a bevel's
// bands seen square on against PowerPoint's print of them, within 16
// levels a channel (the light rig's model departs most on the bottom
// side, which faces away from its lights): a third and two thirds of the way across the band of
// each side of a rectangle, for a quarter circle, a chamfer and a profile
// that falls back toward the face.
//
// # Corpus evidence
//
//   - litho/pptx: effects-3d prints its rectangles of 139 by 220 points in
//     5B9BD5 with bevels 15 points wide and high under threePt: the
//     colours below, read on its bitmap.
func TestScene_BevelLightsAsPowerPointPrints(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{X: 100, Y: 100, Width: 139, Height: 220}
	fill := typeset.Color{R: 0x5B / 255.0, G: 0x9B / 255.0, B: 0xD5 / 255.0, A: 1}
	// Each side's outward direction, then the colour at a third of the
	// band in and at two thirds.
	sides := [4][2]float64{{1, 0}, {-1, 0}, {0, -1}, {0, 1}}
	for _, tc := range []struct {
		preset string
		want   [4][2][3]float64
	}{
		{"circle", [4][2][3]float64{{{51, 90, 124}, {83, 143, 197}}, {{81, 138, 189}, {102, 170, 231}}, {{109, 178, 242}, {145, 215, 255}}, {{63, 97, 128}, {95, 151, 202}}}},
		{"angle", [4][2][3]float64{{{54, 94, 129}, {54, 94, 129}}, {{78, 133, 183}, {78, 133, 183}}, {{102, 171, 235}, {102, 171, 235}}, {{57, 89, 119}, {57, 89, 119}}}},
		{"relaxedInset", [4][2][3]float64{{{51, 89, 121}, {77, 131, 180}}, {{80, 137, 189}, {60, 103, 142}}, {{114, 185, 247}, {68, 105, 138}}, {{55, 86, 115}, {101, 171, 235}}}},
	} {
		t.Run(tc.preset, func(t *testing.T) {
			t.Parallel()
			s := Scene{Camera: "orthographicFront", Top: &Bevel{Preset: tc.preset, Width: 15, Height: 15}}
			bands := s.Bevel(Paths(nil, box), box, 0, false, false, fill)
			cx, cy := box.X+box.Width/2, box.Y+box.Height/2
			for i, side := range sides {
				for j, u := range [2]float64{0.3, 0.7} {
					// The point u of the band in from the middle of the side.
					pt := typeset.Point{
						X: cx + side[0]*(box.Width/2-u*15),
						Y: cy + side[1]*(box.Height/2-u*15),
					}
					c, ok := bandAt(bands, pt)
					if !ok {
						t.Fatalf("side %v: no band at %v", side, pt)
					}
					got := [3]float64{level(c.R), level(c.G), level(c.B)}
					for k := range got {
						if math.Abs(got[k]-tc.want[i][j][k]) > 16 {
							t.Errorf("side %v at %v: %v, want %v within 16 levels", side, u, got, tc.want[i][j])
							break
						}
					}
				}
			}
		})
	}
}

// TestScene_BevelSetsTheWallsBack checks that a top bevel's edge lies its
// height behind the face for a quarter circle and a chamfer, and that the
// walls of an extrusion start there.
func TestScene_BevelSetsTheWallsBack(t *testing.T) {
	t.Parallel()
	for _, preset := range []string{"circle", "angle"} {
		if got := (&Bevel{Preset: preset, Width: 6, Height: 4}).Depth(); math.Abs(got-4) > 0.05 {
			t.Errorf("%s: edge %v behind the face, want 4", preset, got)
		}
	}
	box := typeset.Rect{Width: 100, Height: 50}
	flat := Scene{Camera: "isometricOffAxis1Right", Depth: 20, Side: typeset.Color{A: 1}}
	bevelled := flat
	bevelled.Top = &Bevel{Width: 6, Height: 10}
	a := solidBox(box, flat.Map(box, 0, false, false), flat.Solid(Paths(nil, box), box, 0, false, false, typeset.Color{A: 1}))
	b := solidBox(box, flat.Map(box, 0, false, false), bevelled.Solid(Paths(nil, box), box, 0, false, false, typeset.Color{A: 1}))
	if b[0] >= a[0]-1 {
		t.Errorf("walls reach x %v with a bevel, %v without: want them set back, further left", b[0], a[0])
	}
}

// TestScene_BevelBoundsItsBands checks that a bevel on an outline of many
// edges draws at most [MaxBevelQuads] quadrilaterals, and that a bevel
// wider than half the shape is narrowed to it.
func TestScene_BevelBoundsItsBands(t *testing.T) {
	t.Parallel()
	const n = 4 * MaxSolidEdges
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 100, Y: 50}}}}
	for i := 1; i < n; i++ {
		a := 2 * math.Pi * float64(i) / n
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 50 + 50*math.Cos(a), Y: 50 + 50*math.Sin(a)}}})
	}
	ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	box := typeset.Rect{Width: 100, Height: 100}
	s := Scene{Camera: "orthographicFront", Top: &Bevel{Width: 1000, Height: 6}}
	quads := 0
	var walk func(frags []typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Path:
				quads += len(v.Ops) / 5
			}
		}
	}
	walk(s.Bevel([]Path{{Ops: ops, Fill: true}}, box, 0, false, false, typeset.Black))
	if quads == 0 || quads > MaxBevelQuads {
		t.Errorf("%d quadrilaterals, want between 1 and %d", quads, MaxBevelQuads)
	}
}

// TestScene_BevelOverlayKeepsTheRigsRatio checks that the overlays of a
// bevel over a picture turn the front's light into each band's: a band
// darker than the front multiplies by its ratio to the front, a lighter
// one dodges by one less the inverse of that ratio, both in the order and
// at the places of the bevel's bands.
func TestScene_BevelOverlayKeepsTheRigsRatio(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{X: 100, Y: 100, Width: 139, Height: 220}
	s := Scene{Camera: "orthographicFront", Top: &Bevel{Preset: "circle", Width: 15, Height: 15}}
	var lit, over []*typeset.Path
	var blends []typeset.BlendMode
	var walk func(frags []typeset.Fragment, out *[]*typeset.Path, blend typeset.BlendMode)
	walk = func(frags []typeset.Fragment, out *[]*typeset.Path, blend typeset.BlendMode) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				b := blend
				if v.Blend != typeset.BlendNormal {
					b = v.Blend
				}
				walk(v.Content, out, b)
			case *typeset.Path:
				*out = append(*out, v)
				if out == &over {
					blends = append(blends, blend)
				}
			}
		}
	}
	walk(s.Bevel(Paths(nil, box), box, 0, false, false, bevelProbe), &lit, typeset.BlendNormal)
	walk(s.BevelOverlay(Paths(nil, box), box, 0, false, false), &over, typeset.BlendNormal)
	if len(lit) == 0 || len(lit) != len(over) {
		t.Fatalf("%d bands, %d overlays", len(lit), len(over))
	}
	front := s.Shade(bevelProbe, box, 0, false, false)
	darks, lights := 0, 0
	for i, b := range lit {
		k, want := over[i].Fill.Color, b.Fill.Color
		var got float64
		switch blends[i] {
		case typeset.BlendMultiply:
			darks++
			got = float64(front.R * k.R)
		case typeset.BlendColorDodge:
			lights++
			got = min(1, front.R/(1-k.R))
		default:
			t.Fatalf("overlay %d blends by %v", i, blends[i])
		}
		if math.Abs(got-want.R) > 1e-9 && want.R <= 1 {
			t.Errorf("overlay %d turns the front's %v into %v, want the band's %v", i, front.R, got, want.R)
		}
	}
	if darks == 0 || lights == 0 {
		t.Errorf("%d dark and %d light overlays, want both", darks, lights)
	}
}

// TestScene_BevelRaisesTheLine checks that a bevel starts at its line's
// outer edge and lights the line's width in the line's colour, the rest
// in the front's; that a front of no colour shows the line's bands
// alone; and that a turned camera hands back the face's outline the
// front is clipped to, which a front seen square on does not need.
//
// # Corpus evidence
//
//   - probe, pptx: a 5B9BD5 rectangle with a 6-point circle bevel and a
//     4.5-point 1F3864 line prints the line's colour shaded by the slope
//     from its outer edge, the face's colour only past it; an unfilled
//     rectangle's line under the default bevel prints lit.
func TestScene_BevelRaisesTheLine(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{X: 100, Y: 100, Width: 200, Height: 100}
	fill := typeset.Color{R: 0x5B / 255.0, G: 0x9B / 255.0, B: 0xD5 / 255.0, A: 1}
	line := Rim{Width: 4.5, Color: typeset.Color{R: 0x1F / 255.0, G: 0x38 / 255.0, B: 0x64 / 255.0, A: 1}}
	s := Scene{Camera: "orthographicFront", Top: &Bevel{Width: 6, Height: 6}}
	bands, face := s.BevelRim(Paths(nil, box), box, 0, false, false, fill, line)
	if face != nil {
		t.Error("a front seen square on hands back a face outline")
	}
	dark := func(c typeset.Color) bool { return c.B < 0.6 }
	// The bands reach half the line's width past the outline, no further.
	if _, ok := bandAt(bands, typeset.Point{X: 101, Y: 97}); ok {
		t.Error("a band reaches past the line's outer edge at a corner")
	}
	if _, ok := bandAt(bands, typeset.Point{X: 101, Y: 98}); !ok {
		t.Error("no band at the line's outer edge by a corner")
	}
	// Outside the outline, within the line's outer half: a band in the line's colour.
	if c, ok := bandAt(bands, typeset.Point{X: 200, Y: 98.5}); !ok || !dark(c) {
		t.Errorf("at the line's outer half: %+v %v, want a band lit in the line's colour", c, ok)
	}
	if c, ok := bandAt(bands, typeset.Point{X: 200, Y: 102.6}); !ok || dark(c) {
		t.Errorf("past the line: %+v %v, want a band lit in the front's colour", c, ok)
	}
	none, _ := s.BevelRim(Paths(nil, box), box, 0, false, false, typeset.Color{}, line)
	if _, ok := bandAt(none, typeset.Point{X: 200, Y: 99}); !ok {
		t.Error("an unfilled front draws no band on its line")
	}
	if _, ok := bandAt(none, typeset.Point{X: 200, Y: 103}); ok {
		t.Error("an unfilled front draws a band past its line")
	}
	turned := Scene{Camera: "isometricRightUp", Top: &Bevel{Width: 12, Height: 12}, Depth: 40}
	if _, face := turned.BevelRim(Paths(nil, box), box, 0, false, false, fill, Rim{}); len(face) == 0 {
		t.Error("a turned camera hands back no face outline")
	}
	if !s.Covers(line) || s.Covers(Rim{Width: 8}) {
		t.Error("a 6-point bevel covers a 4.5-point line and not an 8-point one")
	}
}

// rectOps returns the closed outline of the rectangle x, y, w, h.
func rectOps(x, y, w, h float64) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + w, Y: y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + w, Y: y + h}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x, Y: y + h}}},
		{Kind: typeset.ClosePath},
	}
}

// TestScene_GlyphBevelMeetsInTheStroke checks that a glyph's bevel wider
// than half its stroke insets each point no further than the stroke's
// middle, where an unlimited inset crosses over past the far side, and a
// wide outline keeps the whole bevel; and that the face the bands rise to
// clips the glyph under a turned camera alone.
func TestScene_GlyphBevelMeetsInTheStroke(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 100, Height: 100}
	s := Scene{Camera: "orthographicFront", Top: &Bevel{Width: 3, Height: 3}}
	p := s.projector(box, 0, false, false)
	thin, _ := outlineLoops([]Path{{Ops: rectOps(10, 0, 4, 100), Fill: true}}, &p)
	normals := [][][3]float64{edgeNormals(&thin[0], outward(thin, 0))}
	for i, lim := range insetLimits(thin, normals, 3)[0] {
		if math.Abs(lim-2) > 1e-6 {
			t.Errorf("point %d of a 4-point stroke insets to %v, want its middle at 2", i, lim)
		}
	}
	wide, _ := outlineLoops([]Path{{Ops: rectOps(0, 0, 50, 50), Fill: true}}, &p)
	normals = [][][3]float64{edgeNormals(&wide[0], outward(wide, 0))}
	for i, lim := range insetLimits(wide, normals, 3)[0] {
		if lim != 3 {
			t.Errorf("point %d of a 50-point square insets to %v, want the whole bevel", i, lim)
		}
	}
	glyph := []Path{{Ops: rectOps(10, 0, 4, 100), Fill: true}}
	if bands, face := s.GlyphBevel(glyph, box, 0, typeset.Color{B: 1, A: 1}); len(bands) == 0 || face != nil {
		t.Errorf("square on: %d bands, face %v, want bands and no face clip", len(bands), face)
	}
	turned := Scene{Camera: "isometricOffAxis2Left", Top: &Bevel{Width: 3, Height: 3}}
	if bands, face := turned.GlyphBevel(glyph, box, 0, typeset.Color{B: 1, A: 1}); len(bands) == 0 || len(face) == 0 {
		t.Errorf("turned: %d bands, %d face operations, want both", len(bands), len(face))
	}
}
