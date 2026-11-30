package odp

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestScene_SphereIsDrawn checks that a 3-D scene of one sphere is read
// as a lit sphere in the box its perspective projection leaves, with the
// scene's ambient colour and its enabled lights, and that a scene of
// anything else is left out with a warning.
func TestScene_SphereIsDrawn(t *testing.T) {
	scene := func(objects string) string {
		return `<draw:page draw:name="p" draw:master-page-name="Default"><dr3d:scene svg:x="8cm" svg:y="2.5cm" svg:width="3.5cm" svg:height="3.5cm" dr3d:vrp="(0 0 16885.7142857143)" dr3d:projection="perspective" dr3d:ambient-color="#666666">` +
			`<dr3d:light dr3d:diffuse-color="#cccccc" dr3d:direction="(0.57735026918963 0.57735026918963 0.57735026918963)" dr3d:enabled="true" dr3d:specular="true"/>` +
			`<dr3d:light dr3d:diffuse-color="#ffffff" dr3d:direction="(0 0 1)" dr3d:enabled="false"/>` + objects + `</dr3d:scene></draw:page>`
	}
	doc, w := read(t, flat{body: scene(`<dr3d:sphere/>`)}.bytes())
	if len(w) != 0 {
		t.Errorf("warnings %v, want none", w)
	}
	s := doc.Slides[0].Shapes[0]
	if s.Kind != slides.KindSphere || s.Sphere == nil {
		t.Fatalf("shape %+v, want a sphere", s)
	}
	// The default sphere's radius over its distance, 2500 over 16885.7,
	// shrinks the box to 0.861 of its side about its centre.
	if got := s.Box.Width / cm(3.5); math.Abs(got-0.861) > 0.002 {
		t.Errorf("outline %.3f of the box, want 0.861", got)
	}
	if c := s.Box.X + s.Box.Width/2; math.Abs(c-cm(9.75)) > 0.01 {
		t.Errorf("outline centred at %v, want the box's centre", c)
	}
	if len(s.Sphere.Lights) != 1 || !s.Sphere.Lights[0].Specular || math.Abs(s.Sphere.Ambient.R-0.4) > 1e-9 {
		t.Errorf("lights %+v, ambient %+v: want the one enabled light and 666666", s.Sphere.Lights, s.Sphere.Ambient)
	}
	doc, w = read(t, flat{body: scene(`<dr3d:cube/>`)}.bytes())
	if len(doc.Slides[0].Shapes) != 0 || !hasWarningAbout(w, warn.ContentUnsupported, "3D scenes") {
		t.Errorf("shapes %d, warnings %v: want a cube left out with a warning", len(doc.Slides[0].Shapes), w)
	}
}
