package shape

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// emu returns a length in EMU in points.
func emu(v float64) float64 { return v / 12700 }

// opsBox returns the bounding box of the points of ops.
func opsBox(ops []typeset.PathOp, b [4]float64) [4]float64 {
	for _, op := range ops {
		if op.Kind == typeset.ClosePath {
			continue
		}
		p := op.P[0]
		b = [4]float64{min(b[0], p.X), max(b[1], p.X), min(b[2], p.Y), max(b[3], p.Y)}
	}
	return b
}

// solidBox returns the bounding box of the front of box mapped by m and
// of every face of sol.
func solidBox(box typeset.Rect, m typeset.Matrix, sol Solid) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)}
	for _, p := range [4][2]float64{{box.X, box.Y}, {box.X + box.Width, box.Y}, {box.X, box.Y + box.Height}, {box.X + box.Width, box.Y + box.Height}} {
		x, y := m.A*p[0]+m.C*p[1]+m.E, m.B*p[0]+m.D*p[1]+m.F
		b = [4]float64{min(b[0], x), max(b[1], x), min(b[2], y), max(b[3], y)}
	}
	for _, f := range append(sol.Under, sol.Over...) {
		b = opsBox(f.(*typeset.Path).Ops, b)
	}
	return b
}

// TestScene_PlacesAsPowerPointPrints checks where a parallel camera puts
// a shape and its extrusion against the bounds of PowerPoint's bitmap of
// it, which reach a pixel at 100 pixels an inch (0.72 point) past the
// shape on each side.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_lightRig_default prints its frame
//     extruded 72 points under isometricOffAxis1Right over x 13.68 to
//     199.08 and y 59.76 to 373.32.
//   - libreoffice/pptx: oox/Scene3d_lightRig_modernCamera prints its arrow
//     extruded 36 points under orthographicFront turned by longitude 300
//     over x 95.76 to 383.4, y 23.03 to 111.25 with its 1-point line.
//   - libreoffice/pptx: oox/Scene3d_material_wireframe prints the back of
//     its rectangle extruded 144 points under obliqueTopLeft 30.5 points
//     up and left of its front.
func TestScene_PlacesAsPowerPointPrints(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		scene Scene
		box   typeset.Rect
		want  [4]float64
	}{
		{"isometricOffAxis1Right", Scene{Camera: "isometricOffAxis1Right", Depth: 72}, typeset.Rect{X: emu(473048), Y: emu(1079725), Width: emu(2160000), Height: emu(3600000)}, [4]float64{13.68, 199.08, 59.76, 373.32}},
		{"orthographicFront turned by longitude 300", Scene{Camera: "orthographicFront", HasRot: true, Lon: 300, Depth: 36}, typeset.Rect{X: 0, Y: emu(315305), Width: emu(6480000), Height: emu(1080000)}, [4]float64{95.76, 383.4, 23.03 + 1, 111.25 - 1}},
		{"obliqueTopLeft", Scene{Camera: "obliqueTopLeft", Depth: 144}, typeset.Rect{X: emu(2382683), Y: emu(1439725), Width: emu(4320000), Height: emu(2880000)}, [4]float64{emu(2382683) - 30.5, emu(2382683 + 4320000), emu(1439725) - 30.5, emu(1439725 + 2880000)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			paths := Paths(nil, tc.box)
			sol := tc.scene.Solid(paths, tc.box, 0, false, false, typeset.Color{A: 1})
			got := solidBox(tc.box, tc.scene.Map(tc.box, 0, false, false), sol)
			for i := range got {
				if math.Abs(got[i]-tc.want[i]) > 1.5 {
					t.Errorf("bounds %v, want %v within 1.5 points", got, tc.want)
					break
				}
			}
		})
	}
}

// TestScene_MapTurnsAsPowerPoint checks the senses and the order of a
// camera's turns and of the shape's own: a revolution turns the shape
// anticlockwise, and under an oblique camera the shape's turn applies
// after the projection.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/camera-rotation-revolution-nonwps's text box
//     of revolution 90 prints turned a quarter anticlockwise.
//   - libreoffice/pptx: oox/Scene3d_obliqueTopRight's snipped rectangle,
//     turned 60 degrees, under obliqueTopRight turned by latitude 50,
//     longitude 10 and revolution 40, prints its width along (0.849,
//     0.448) and its height along (0, 0.667) a point.
func TestScene_MapTurnsAsPowerPoint(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 100, Height: 50}
	front := Scene{Camera: "orthographicFront", HasRot: true, Rev: 90}
	if m := front.Map(box, 0, false, false); math.Abs(m.A) > 1e-9 || math.Abs(m.B+1) > 1e-9 {
		t.Errorf("revolution 90 maps x to (%v, %v), want (0, -1)", m.A, m.B)
	}
	oblique := Scene{Camera: "obliqueTopRight", HasRot: true, Lat: 50, Lon: 10, Rev: 40}
	m := oblique.Map(box, 60, false, false)
	for i, want := range [4]float64{0.849, 0.448, 0, 0.667} {
		if got := [4]float64{m.A, m.B, m.C, m.D}[i]; math.Abs(got-want) > 0.02 {
			t.Errorf("map %+v, want axes (0.849, 0.448) and (0, 0.667)", m)
			break
		}
	}
	if (&Scene{Camera: "perspectiveFront"}).Parallel() || (&Scene{Camera: "nonesuch"}).Parallel() {
		t.Error("a perspective or unknown camera reads as parallel")
	}
}

// level returns a colour channel in [0, 1] as a level of 255.
func level(v float64) float64 { return math.Round(v * 255) }

// TestScene_LightsAsPowerPointPrints checks the colours a rig lights a
// face with against PowerPoint's prints, within 2 levels a channel.
//
// # Corpus evidence
//
//   - probe, pptx: rectangles of F4B183 extruded in 89C064 under
//     legacyObliqueBottomRight turned by revolution 90, and by longitude
//     10 and revolution 20, print the fronts and walls of the legacy
//     cases; FFC000 rectangles under legacyPerspectiveTopRight turned 90
//     degrees in their plane print the right wall BE8F01.
//   - libreoffice/pptx: oox/Scene3d_lightRig_default prints under harsh
//     light its frame's top wall of ED7D31 as BD6427, its left wall as
//     FFBD4A, its front of C5E0B4 as A5BB96.
//   - libreoffice/pptx: oox/Scene3d_lightRig_modernCamera and
//     Scene3d_lightRig_legacyCamera print under twoPt their arrow's front
//     of FBE5D6 as F7E1D3 and 5E5650, the shape turned by longitude 300
//     under the modern and the legacy camera.
//   - libreoffice/pptx: oox/Scene3d_isometricRightUp prints under threePt
//     its home plate's top wall of A9D18E as 7E9968 and its front as
//     BFE9A3.
func TestScene_LightsAsPowerPointPrints(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 100, Height: 50}
	for _, tc := range []struct {
		name   string
		scene  Scene
		turn   float64
		normal [3]float64
		color  [3]float64
		want   [3]float64
	}{
		{"harsh, top wall", Scene{Camera: "isometricOffAxis1Right", Rig: "harsh"}, 0, [3]float64{0, -1, 0}, [3]float64{237, 125, 49}, [3]float64{189, 100, 39}},
		{"harsh, left wall", Scene{Camera: "isometricOffAxis1Right", Rig: "harsh"}, 0, [3]float64{-1, 0, 0}, [3]float64{237, 125, 49}, [3]float64{255, 189, 74}},
		{"harsh, front", Scene{Camera: "isometricOffAxis1Right", Rig: "harsh"}, 0, [3]float64{0, 0, 1}, [3]float64{197, 224, 180}, [3]float64{165, 187, 150}},
		{"twoPt, modern camera", Scene{Camera: "orthographicFront", HasRot: true, Lon: 300, Rig: "twoPt"}, 0, [3]float64{0, 0, 1}, [3]float64{251, 229, 214}, [3]float64{247, 225, 211}},
		{"twoPt, legacy camera", Scene{Camera: "legacyObliqueFront", HasRot: true, Lon: 300, Rig: "twoPt"}, 0, [3]float64{0, 0, 1}, [3]float64{251, 229, 214}, [3]float64{94, 86, 80}},
		{"threePt, top wall", Scene{Camera: "isometricRightUp", Rig: "threePt"}, 0, [3]float64{0, -1, 0}, [3]float64{169, 209, 142}, [3]float64{126, 153, 104}},
		{"legacy revolution, front", Scene{Camera: "legacyObliqueBottomRight", HasRot: true, Rev: 90}, 0, [3]float64{0, 0, 1}, [3]float64{244, 177, 131}, [3]float64{255, 192, 144}},
		// PowerPoint prints this wall 8FC76C, 3 levels a channel below the
		// model, which the case pins.
		{"legacy revolution, bottom wall", Scene{Camera: "legacyObliqueBottomRight", HasRot: true, Rev: 90}, 0, [3]float64{0, 1, 0}, [3]float64{137, 192, 100}, [3]float64{146, 201, 110}},
		{"legacy revolution, left wall", Scene{Camera: "legacyObliqueBottomRight", HasRot: true, Rev: 90}, 0, [3]float64{-1, 0, 0}, [3]float64{137, 192, 100}, [3]float64{81, 113, 59}},
		{"legacy revolution and longitude, front", Scene{Camera: "legacyObliqueBottomRight", HasRot: true, Lon: 10, Rev: 20}, 0, [3]float64{0, 0, 1}, [3]float64{244, 177, 131}, [3]float64{255, 242, 192}},
		{"legacy own turn, right wall", Scene{Camera: "legacyPerspectiveTopRight"}, 90, [3]float64{1, 0, 0}, [3]float64{255, 192, 0}, [3]float64{190, 143, 1}},
		{"threePt, front with its highlight", Scene{Camera: "isometricRightUp", Rig: "threePt"}, 0, [3]float64{0, 0, 1}, [3]float64{169, 209, 142}, [3]float64{191, 233, 163}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := tc.scene.projector(box, tc.turn, false, false)
			l := tc.scene.lighting(&p)
			c := l.shade(typeset.Color{R: tc.color[0] / 255, G: tc.color[1] / 255, B: tc.color[2] / 255, A: 1}, tc.normal)
			got := [3]float64{level(c.R), level(c.G), level(c.B)}
			for i := range got {
				if math.Abs(got[i]-tc.want[i]) > 2 {
					t.Errorf("lit %v, want %v within 2 levels", got, tc.want)
					break
				}
			}
		})
	}
}

// TestScene_SolidHidesAndOrders checks that an extrusion keeps the walls
// that face the viewer, and that a shape turned away draws its walls and
// back over its front.
func TestScene_SolidHidesAndOrders(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{X: 10, Y: 10, Width: 100, Height: 50}
	paths := Paths(nil, box)
	side := typeset.Color{R: 1, A: 1}
	iso := Scene{Camera: "isometricOffAxis1Right", Depth: 20, Side: side}
	sol := iso.Solid(paths, box, 0, false, false, side)
	if len(sol.Under) != 2 || len(sol.Over) != 0 || sol.FrontAway {
		t.Errorf("isometricOffAxis1Right: %d walls under, %d over, away %v; want the left and top walls under", len(sol.Under), len(sol.Over), sol.FrontAway)
	}
	back := Scene{Camera: "orthographicFront", HasRot: true, Lon: 225, Depth: 20, Side: side}
	sol = back.Solid(paths, box, 0, false, false, side)
	if !sol.FrontAway || len(sol.Under) != 0 || len(sol.Over) != 2 {
		t.Errorf("longitude 225: %d under, %d over, away %v; want one wall and the back over the front", len(sol.Under), len(sol.Over), sol.FrontAway)
	}
	wire := Scene{Camera: "obliqueTopLeft", Depth: 20, Material: "legacyWireframe"}
	if sol := wire.Solid(paths, box, 0, false, false, side); len(sol.Under) != 0 || len(sol.Edges) == 0 {
		t.Errorf("wireframe: %d faces, %d edge ops; want edges alone", len(sol.Under), len(sol.Edges))
	}
	if sol := (&Scene{Camera: "perspectiveFront", Depth: 20, Side: side}).Solid(paths, box, 0, false, false, side); len(sol.Under)+len(sol.Over) != 0 {
		t.Errorf("perspectiveFront: %d walls, want none: its viewpoint faces the front's centre", len(sol.Under)+len(sol.Over))
	}
	if sol := (&Scene{Camera: "legacyPerspectiveLeft", Depth: 20, Side: side}).Solid(paths, box, 0, false, false, side); len(sol.Under) != 1 {
		t.Errorf("legacyPerspectiveLeft: %d walls, want the left one, which its viewpoint sees", len(sol.Under))
	}
}

// TestScene_SolidBoundsItsEdges checks that an outline of more edges than
// [MaxSolidEdges] builds at most that many walls.
func TestScene_SolidBoundsItsEdges(t *testing.T) {
	t.Parallel()
	const n = 3 * MaxSolidEdges
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 50, Y: 0}}}}
	for i := 1; i < n; i++ {
		a := 2 * math.Pi * float64(i) / n
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 50 + 50*math.Cos(a), Y: 50 + 50*math.Sin(a)}}})
	}
	ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	box := typeset.Rect{Width: 100, Height: 100}
	sol := (&Scene{Camera: "obliqueTopLeft", Depth: 10, Side: typeset.Color{A: 1}}).Solid([]Path{{Ops: ops, Fill: true}}, box, 0, false, false, typeset.Color{A: 1})
	if len(sol.Under) > MaxSolidEdges || len(sol.Under) == 0 || !sol.Partial {
		t.Errorf("%d walls, partial %v; want between 1 and %d, partial", len(sol.Under), sol.Partial, MaxSolidEdges)
	}
}

// TestScene_SolidKeepsATextBodysWalls checks that the outlines of a text
// body of a few hundred characters, 9,000 squares of 36,000 edges in all,
// keep every wall the camera sees: two a square under obliqueTopLeft.
func TestScene_SolidKeepsATextBodysWalls(t *testing.T) {
	t.Parallel()
	const squares = 9000
	var ops []typeset.PathOp
	for i := range squares {
		x, y := float64(i%100)*4, float64(i/100)*4
		ops = append(ops,
			typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: y}}},
			typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + 2, Y: y}}},
			typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + 2, Y: y + 2}}},
			typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x, Y: y + 2}}},
			typeset.PathOp{Kind: typeset.ClosePath})
	}
	box := typeset.Rect{Width: 400, Height: 360}
	sol := (&Scene{Camera: "obliqueTopLeft", Depth: 10, Side: typeset.Color{A: 1}}).Solid([]Path{{Ops: ops, Fill: true}}, box, 0, false, false, typeset.Color{A: 1})
	if got := len(sol.Under) + len(sol.Over); got != 2*squares || sol.Partial {
		t.Errorf("%d walls, partial %v; want %d, whole", got, sol.Partial, 2*squares)
	}
}

// TestScene_LightsMaterialsAsPowerPointPrints checks the front, top and
// left walls of five materials against PowerPoint's print, within 4
// levels a channel, and that a dkEdge front seen square on keeps its
// colour.
//
// # Corpus evidence
//
//   - probe, pptx: 5B9BD5 rectangles extruded under isometricOffAxis1Right
//     and threePt, one a material.
//   - libreoffice/pptx: sd/bnc862510_5's dkEdge box and sd-data/n819614's
//     dkEdge nodes print their fronts in their fill colour.
func TestScene_LightsMaterialsAsPowerPointPrints(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 100, Height: 50}
	c := typeset.Color{R: 91.0 / 255, G: 155.0 / 255, B: 213.0 / 255, A: 1}
	normals := [3][3]float64{{0, 0, 1}, {0, -1, 0}, {-1, 0, 0}}
	for _, tc := range []struct {
		material string
		want     [3][3]float64
	}{
		{"warmMatte", [3][3]float64{{98, 165, 225}, {66, 114, 157}, {105, 143, 177}}},
		{"matte", [3][3]float64{{94, 161, 221}, {66, 114, 157}, {52, 90, 124}}},
		{"plastic", [3][3]float64{{97, 164, 224}, {66, 114, 157}, {140, 178, 212}}},
		{"dkEdge", [3][3]float64{{92, 157, 217}, {34, 60, 82}, {85, 111, 133}}},
		{"legacyMetal", [3][3]float64{{65, 112, 154}, {44, 76, 104}, {0, 0, 0}}},
	} {
		t.Run(tc.material, func(t *testing.T) {
			t.Parallel()
			s := Scene{Camera: "isometricOffAxis1Right", Material: tc.material}
			p := s.projector(box, 0, false, false)
			l := s.lighting(&p)
			for f, n := range normals {
				if tc.want[f] == [3]float64{} {
					continue
				}
				lit := l.shade(c, n)
				got := [3]float64{level(lit.R), level(lit.G), level(lit.B)}
				for i := range got {
					if math.Abs(got[i]-tc.want[f][i]) > 4 {
						t.Errorf("face %d lit %v, want %v within 4 levels", f, got, tc.want[f])
						break
					}
				}
			}
		})
	}
	g := typeset.Color{R: 0.8, G: 0.8, B: 0.8, A: 1}
	warm := (&Scene{Camera: "orthographicFront"}).Shade(g, box, 0, false, false)
	if got := (&Scene{Camera: "orthographicFront", Material: "dkEdge"}).Shade(g, box, 0, false, false); math.Abs(got.R-warm.R) > 0.03 {
		t.Errorf("dkEdge front %+v, want within 0.03 of warmMatte's %+v", got, warm)
	}
}
