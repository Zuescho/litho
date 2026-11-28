package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestShape_SceneMapsLightsAndExtrudes checks that a shape in a 3-D scene
// is drawn through its camera, its front in the colour its rig lights it
// with, its text turned with it and kept as text, and the walls of its
// extrusion painted before its front.
func TestShape_SceneMapsLightsAndExtrudes(t *testing.T) {
	t.Parallel()
	s := box(100, 100, 200, 100, para("T", arial(20)))
	s.Fill = Fill{Kind: FillSolid, Color: css.Color{R: 197.0 / 255, G: 224.0 / 255, B: 180.0 / 255, A: 1}}
	s.Scene = &shape.Scene{Camera: "isometricOffAxis1Right", Rig: "harsh", Depth: 30, Side: colorOf(red)}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var ps []placedPath
	paths(pg.Content, typeset.Identity, &ps)
	if len(ps) != 3 {
		t.Fatalf("%d paths, want two walls and the front", len(ps))
	}
	for _, w := range ps[:2] {
		if c := w.p.Fill.Color; c.G > 0.5 || c.R < 0.5 {
			t.Errorf("wall colour %+v, want a lit red", c)
		}
	}
	front := ps[2]
	if c := front.p.Fill.Color; !near(c.G*255, 187, 2) {
		t.Errorf("front colour %+v, want C5E0B4 lit by harsh light to A5BB96", c)
	}
	// isometricOffAxis1Right turns the shape's right side away: the front
	// is narrower than the box and its top edge slants.
	if b := front.bounds(); b.Width >= 200 || b.Height <= 100 {
		t.Errorf("front bounds %+v, want the box turned", b)
	}
	if r := find(t, pg, "T"); r.x <= 100 || r.x >= 300 {
		t.Errorf("text at %v, want it on the turned front", r.x)
	}
}

// TestShape_TextSceneExtrudesGlyphs checks that the text's own 3-D scene
// turns the text alone, about its lines, and extrudes the outlines of its
// glyphs into walls painted before it, the text staying text.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Text_withExtrusion_100chars
//     prints its title and bullets tilted back by latitude 30, their
//     glyphs extruded 10 points in accent2 below them.
func TestShape_TextSceneExtrudesGlyphs(t *testing.T) {
	t.Parallel()
	s := box(100, 100, 400, 300, para("Hello", arial(40)))
	s.Text.Scene = &shape.Scene{Camera: "orthographicFront", HasRot: true, Lat: 30, Depth: 10, Side: colorOf(red)}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var ps []placedPath
	paths(pg.Content, typeset.Identity, &ps)
	if len(ps) == 0 {
		t.Fatal("no walls under the text")
	}
	for _, p := range ps {
		// Red lit by the rig: a shade of red, or that with a white
		// highlight.
		if c := p.p.Fill.Color; c.R < c.G || c.G != c.B {
			t.Errorf("wall colour %+v, want a shade of red", c)
		}
	}
	// The line stays at the top of the box: the text turns about its
	// lines, not the box.
	if r := find(t, pg, "Hello"); r.y < 100 || r.y > 160 {
		t.Errorf("text baseline at %v, want it near the box's top", r.y)
	}
}
