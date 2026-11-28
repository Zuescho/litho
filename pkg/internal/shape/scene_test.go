package shape

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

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
		normal [3]float64
		color  [3]float64
		want   [3]float64
	}{
		{"harsh, top wall", Scene{Camera: "isometricOffAxis1Right", Rig: "harsh"}, [3]float64{0, -1, 0}, [3]float64{237, 125, 49}, [3]float64{189, 100, 39}},
		{"harsh, left wall", Scene{Camera: "isometricOffAxis1Right", Rig: "harsh"}, [3]float64{-1, 0, 0}, [3]float64{237, 125, 49}, [3]float64{255, 189, 74}},
		{"harsh, front", Scene{Camera: "isometricOffAxis1Right", Rig: "harsh"}, [3]float64{0, 0, 1}, [3]float64{197, 224, 180}, [3]float64{165, 187, 150}},
		{"twoPt, modern camera", Scene{Camera: "orthographicFront", HasRot: true, Lon: 300, Rig: "twoPt"}, [3]float64{0, 0, 1}, [3]float64{251, 229, 214}, [3]float64{247, 225, 211}},
		{"twoPt, legacy camera", Scene{Camera: "legacyObliqueFront", HasRot: true, Lon: 300, Rig: "twoPt"}, [3]float64{0, 0, 1}, [3]float64{251, 229, 214}, [3]float64{94, 86, 80}},
		{"threePt, top wall", Scene{Camera: "isometricRightUp", Rig: "threePt"}, [3]float64{0, -1, 0}, [3]float64{169, 209, 142}, [3]float64{126, 153, 104}},
		{"threePt, front with its highlight", Scene{Camera: "isometricRightUp", Rig: "threePt"}, [3]float64{0, 0, 1}, [3]float64{169, 209, 142}, [3]float64{191, 233, 163}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := tc.scene.projector(box, 0, false, false)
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

// TestScene_LightsEveryMaterialAsWarmMatte checks that a dkEdge front
// takes the light a warmMatte one does, as PowerPoint prints it, not the
// 0.7 of it LibreOffice's table gives.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/bnc862510_5's dkEdge box and sd-data/n819614's
//     dkEdge nodes print their fronts in their fill colour.
func TestScene_LightsEveryMaterialAsWarmMatte(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 100, Height: 50}
	c := typeset.Color{R: 0.8, G: 0.8, B: 0.8, A: 1}
	warm := (&Scene{Camera: "orthographicFront"}).Shade(c, box, 0, false, false)
	for _, m := range []string{"dkEdge", "legacyMetal", "plastic", "metal"} {
		if got := (&Scene{Camera: "orthographicFront", Material: m}).Shade(c, box, 0, false, false); got != warm {
			t.Errorf("%s front %+v, want warmMatte's %+v", m, got, warm)
		}
	}
}
