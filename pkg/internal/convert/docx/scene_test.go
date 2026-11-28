package docx

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestDrawing_SceneTurnsTheDrawing checks that a picture and a shape in a
// 3-D scene of a parallel camera (ECMA-376 Part 1, 20.1.4.1.26 scene3d)
// are drawn through the camera's map about their centres: under
// isometricRightUp a box's width runs up to the right and its height
// stays upright, shortened; a front camera that does not turn leaves the drawing as it is.
func TestDrawing_SceneTurnsTheDrawing(t *testing.T) {
	t.Parallel()
	scene := func(prst string) string {
		return `<a:scene3d><a:camera prst="` + prst + `"/><a:lightRig rig="threePt" dir="t"/></a:scene3d>`
	}
	pic := func(spPr string) string {
		return `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="1" name="p"/><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture">` +
			`<pic:pic><pic:nvPicPr><pic:cNvPr id="1" name="p"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="rIda"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>` +
			`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1270000" cy="635000"/></a:xfrm><a:prstGeom prst="rect"/>` + spPr + `</pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	}
	shp := func(spPr string) string {
		return `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="2" name="s"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:wsp><wps:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1270000" cy="635000"/></a:xfrm><a:prstGeom prst="ellipse"/><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>` + spPr + `</wps:spPr><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	}
	b := build(t, pic(scene("isometricRightUp"))+shp(scene("isometricRightUp")+`<a:sp3d extrusionH="63500"/>`)+pic(scene("orthographicFront")), map[string]string{"word/media/a.png": pngData(t, 4, 2)})
	drawn := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(drawn) != 3 {
		t.Fatalf("%d drawings, want 3", len(drawn))
	}
	for i, n := range drawn[:2] {
		tr := n.Style.Transform
		if len(tr) != 1 || tr[0].Kind != css.TransformMatrix {
			t.Fatalf("drawing %d transform %+v, want one matrix", i, tr)
		}
		// x runs to the right and up, y straight down and shortened.
		if v := tr[0].V; v[0] <= 0 || v[1] >= 0 || math.Abs(v[2]) > 1e-9 || v[3] <= 0 || v[3] >= 1 || math.Abs(v[4])+math.Abs(v[5]) > 1e-9 {
			t.Errorf("drawing %d matrix %v, want isometricRightUp's about the centre", i, v)
		}
	}
	if tr := drawn[2].Style.Transform; len(tr) != 0 {
		t.Errorf("front camera transform %+v, want none", tr)
	}
}
