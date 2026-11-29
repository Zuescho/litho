package shape

import (
	"errors"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// fragsBox returns the bounding box of the path points of frags, groups
// included, b grown by them.
func fragsBox(frags []typeset.Fragment, b [4]float64) [4]float64 {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Path:
			b = opsBox(v.Ops, b)
		case *typeset.Group:
			b = fragsBox(v.Content, b)
		}
	}
	return b
}

// TestScene_ProjectsAsPowerPointPrints checks where a perspective camera
// puts a shape and its extrusion against PowerPoint's bitmaps of them.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_perspectiveContrastingLeft prints its
//     snipped rectangle extruded 144 points over x 162.7 to 345.3 and y
//     119.5 to 362.5.
//   - libreoffice/pptx: oox/Scene3d_legacyPerspectiveTopRight prints its
//     plaque's front unscaled at x 178.4 and its extrusion's far corner at
//     (376.9, 88.5).
func TestScene_ProjectsAsPowerPointPrints(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		scene Scene
		geom  *Geometry
		box   typeset.Rect
		want  [4]float64
	}{
		{"perspectiveContrastingLeftFacing", Scene{Camera: "perspectiveContrastingLeftFacing", Depth: 144, Side: typeset.Color{A: 1}}, &Geometry{Preset: "snip1Rect", Adjust: []Adjust{{Name: "adj", Value: 50000}}}, typeset.Rect{X: emu(1912690), Y: emu(1602297), Width: emu(1440000), Height: emu(2880000)}, [4]float64{162.7, 345.3, 119.5, 362.5}},
		{"legacyPerspectiveTopRight", Scene{Camera: "legacyPerspectiveTopRight", Depth: 288, Side: typeset.Color{A: 1}}, &Geometry{Preset: "plaque", Adjust: []Adjust{{Name: "adj", Value: 50000}}}, typeset.Rect{X: emu(2265405), Y: emu(1491049), Width: emu(2160000), Height: emu(2160000)}, [4]float64{178.4, 376.9, 88.5, emu(1491049 + 2160000)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			paths := Paths(tc.geom, tc.box)
			sol := tc.scene.Solid(paths, tc.box, 0, false, false, typeset.Color{A: 1})
			var front []typeset.Fragment
			for _, p := range paths {
				front = append(front, &typeset.Path{Ops: p.Ops, Fill: &typeset.Fill{Color: typeset.Black}})
			}
			proj, err := tc.scene.Project(front, tc.box, 0, false, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := fragsBox(append(append(proj, sol.Under...), sol.Over...), [4]float64{math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)})
			for i := range got {
				if math.Abs(got[i]-tc.want[i]) > 1.5 {
					t.Errorf("bounds %v, want %v within 1.5 points", got, tc.want)
					break
				}
			}
		})
	}
}

// TestScene_ProjectsTheFieldOfView checks that a camera's field of view
// moves its viewpoint as LibreOffice's 15976 / tan(fov / 2) hundredths of
// a millimetre put it: a wider view brings the viewpoint nearer and
// enlarges what lies toward it.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_cropped_image's arrow under a field of
//     view of 120 degrees covers 98.2 % of PowerPoint's from 260 points,
//     at most 91.2 % from any viewpoint 40 points nearer or farther.
func TestScene_ProjectsTheFieldOfView(t *testing.T) {
	t.Parallel()
	s := Scene{Camera: "perspectiveContrastingRightFacing", FOV: 120, HasFOV: true}
	if got, want := s.view().dist, 15976*72.0/2540/math.Tan(math.Pi/3); math.Abs(got-want) > 1e-6 {
		t.Errorf("viewpoint %v points away, want %v", got, want)
	}
	if got := (&Scene{Camera: "perspectiveFront"}).view().dist; math.Abs(got-1089.95) > 0.01 {
		t.Errorf("perspectiveFront's viewpoint %v points away, want 1089.95", got)
	}
}

// TestScene_ProjectKeepsTextAsText checks that projected text is drawn as
// glyph outlines over the same run set invisible, and that a picture is
// cut into pieces of one image, clipped to its projected edge.
func TestScene_ProjectKeepsTextAsText(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 200, Height: 100}
	s := Scene{Camera: "perspectiveHeroicExtremeLeftFacing"}
	run := &typeset.Text{Size: 12, Color: typeset.Black, Origin: typeset.Point{X: 20, Y: 50}, Glyphs: []typeset.Glyph{{GID: 1, Text: "A"}}}
	square := func(ops []typeset.PathOp, t *typeset.Text) []typeset.PathOp {
		o := t.Origin
		return append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{o}}, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: o.X + 8, Y: o.Y}}}, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: o.X + 8, Y: o.Y - 8}}}, typeset.PathOp{Kind: typeset.ClosePath})
	}
	src := &typeset.ImageSource{Width: 1, Height: 1}
	out, err := s.Project([]typeset.Fragment{run, &typeset.Image{Rect: box, Source: src}}, box, 0, false, false, square)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 {
		t.Fatalf("%d fragments, want the glyphs' path, the invisible run and the picture", len(out))
	}
	if p, ok := out[0].(*typeset.Path); !ok || p.Fill == nil || p.Fill.Color != typeset.Black {
		t.Errorf("first fragment %T, want the glyphs filled in the run's colour", out[0])
	}
	if g, ok := out[1].(*typeset.Group); !ok || len(g.Content) != 1 || !g.Content[0].(*typeset.Text).Invisible || g.Content[0].(*typeset.Text).Glyphs[0].Text != "A" {
		t.Errorf("second fragment %T, want the run, invisible, under the affine map", out[1])
	}
	pic, ok := out[2].(*typeset.Group)
	if !ok || pic.Clip == nil || len(pic.Content) < 4 {
		t.Fatalf("picture %T, want a clipped mesh of pieces", out[2])
	}
	for _, piece := range pic.Content {
		g := piece.(*typeset.Group)
		if g.Clip == nil || g.Content[0].(*typeset.Image).Source != src {
			t.Fatal("a piece is not the picture clipped to its cell")
		}
	}
}

// TestScene_ProjectKeepsALongClipBeforeTheViewpoint checks that a clip
// reaching far past the shape on one axis, as the layout bounds a run's
// lines, projects to a band over the shape and not to a wedge folded at
// the camera's viewpoint, which cut a tilted shape's text to its middle.
//
// # Corpus evidence
//
//   - probe, pptx: a rectangle under perspectiveRelaxed holding the
//     line "perspectiveRelaxed" printed "tive" alone.
func TestScene_ProjectKeepsALongClipBeforeTheViewpoint(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{X: 260, Y: 140, Width: 170, Height: 110}
	s := Scene{Camera: "perspectiveRelaxed"}
	band := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 0, Y: -14400}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 155, Y: -14400}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 155, Y: 28800}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 0, Y: 28800}}},
		{Kind: typeset.ClosePath},
	}
	dot := &typeset.Path{Ops: []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 1, Y: 1}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 2, Y: 1}}}, {Kind: typeset.ClosePath}}, Fill: &typeset.Fill{Color: typeset.Black}}
	g := &typeset.Group{Transform: typeset.Matrix{A: 1, D: 1, E: 267, F: 186}, Opacity: 1, Clip: &typeset.Path{Ops: band, Fill: &typeset.Fill{}}, Content: []typeset.Fragment{dot}}
	out, err := s.Project([]typeset.Fragment{g}, box, 0, false, false, nil)
	if err != nil || len(out) != 1 {
		t.Fatalf("%d fragments, %v; want the clipped group", len(out), err)
	}
	clip := out[0].(*typeset.Group).Clip
	for _, op := range clip.Ops {
		if op.Kind == typeset.ClosePath {
			continue
		}
		if p := op.P[0]; math.Abs(p.X-345) > 600 || math.Abs(p.Y-195) > 600 {
			t.Fatalf("clip point %+v lies far past the shape: the band folded at the viewpoint", p)
		}
	}
}

// TestScene_ProjectRefusesTheViewpoint checks that a shape reaching its
// camera's viewpoint is refused, front and walls, so that it prints flat,
// and that a projection stops at its cap.
func TestScene_ProjectRefusesTheViewpoint(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 400, Height: 400}
	near := Scene{Camera: "perspectiveLeft", FOV: 179, HasFOV: true, Depth: 200, Side: typeset.Color{A: 1}}
	front := []typeset.Fragment{&typeset.Path{Ops: RectOps(box), Fill: &typeset.Fill{Color: typeset.Black}}}
	if _, err := near.Project(front, box, 0, false, false, nil); !errors.Is(err, ErrNearViewpoint) {
		t.Errorf("error %v, want ErrNearViewpoint", err)
	}
	if sol := near.Solid(Paths(nil, box), box, 0, false, false, typeset.Color{A: 1}); len(sol.Under)+len(sol.Over) != 0 {
		t.Error("the walls of a shape that reaches its viewpoint are drawn")
	}
	var ops []typeset.PathOp
	for i := range MaxProjectedOps + 10 {
		ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: float64(i % 100), Y: 1}}})
	}
	out, err := (&Scene{Camera: "perspectiveFront"}).Project([]typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: typeset.Black}}}, box, 0, false, false, nil)
	if !errors.Is(err, ErrProjectionCapped) || len(out) != 1 || len(out[0].(*typeset.Path).Ops) != MaxProjectedOps {
		t.Errorf("error %v, want ErrProjectionCapped with %d operations", err, MaxProjectedOps)
	}
}
