package docx

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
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

// TestDrawing_PerspectiveProjectsTheDrawing checks that a shape and a
// picture under a perspective camera keep their boxes untransformed and
// draw themselves projected: the shape's walls before its front, the
// picture as pieces of one image.
func TestDrawing_PerspectiveProjectsTheDrawing(t *testing.T) {
	t.Parallel()
	scene := `<a:scene3d><a:camera prst="perspectiveRelaxedModerately"/><a:lightRig rig="threePt" dir="t"/></a:scene3d>`
	pic := `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="1" name="p"/><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture">` +
		`<pic:pic><pic:nvPicPr><pic:cNvPr id="1" name="p"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="rIda"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>` +
		`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1270000" cy="635000"/></a:xfrm><a:prstGeom prst="rect"/>` + scene + `</pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	shp := `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="2" name="s"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
		`<wps:wsp><wps:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1270000" cy="635000"/></a:xfrm><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>` + scene + `<a:sp3d extrusionH="254000"/></wps:spPr><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	b := build(t, pic+shp, map[string]string{"word/media/a.png": pngData(t, 4, 2)})
	drawn := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(drawn) != 2 {
		t.Fatalf("%d drawings, want 2", len(drawn))
	}
	r := typeset.Rect{Width: 100, Height: 50}
	for i, n := range drawn {
		if len(n.Style.Transform) != 0 || n.Picture.Vector == nil {
			t.Fatalf("drawing %d transform %+v, want none and a picture that projects itself", i, n.Style.Transform)
		}
	}
	frags := drawn[0].Picture.Vector(context.Background(), r)
	if len(frags) != 1 {
		t.Fatalf("picture %d fragments, want one mesh", len(frags))
	}
	if g, ok := frags[0].(*typeset.Group); !ok || len(g.Content) < 2 {
		t.Errorf("picture %+v, want a mesh of pieces", frags[0])
	}
	frags = drawn[1].Picture.Vector(context.Background(), r)
	if len(frags) < 2 {
		t.Fatalf("shape %d fragments, want walls and the front", len(frags))
	}
	front, ok := frags[len(frags)-1].(*typeset.Path)
	if !ok || front.Fill == nil || front.Fill.Color.R < 0.5 {
		t.Fatalf("last fragment %T, want the red front over the walls", frags[len(frags)-1])
	}
	// perspectiveRelaxedModerately tilts the top away: the front's top
	// edge prints narrower than its bottom one.
	var top, bottom []float64
	for _, op := range front.Ops {
		if op.Kind != typeset.ClosePath {
			if op.P[0].Y < 25 {
				top = append(top, op.P[0].X)
			} else {
				bottom = append(bottom, op.P[0].X)
			}
		}
	}
	if len(top) != 2 || len(bottom) != 2 || math.Abs(top[1]-top[0]) >= math.Abs(bottom[1]-bottom[0]) {
		t.Errorf("front %+v, want its top edge narrower than its bottom", front.Ops)
	}
}

// TestDrawing_BevelPaintsBetweenFillAndLine checks that a shape whose
// only 3-D property is a top bevel keeps its scene, untransformed, and
// draws its lit bands over its fill and under its line.
//
// # Corpus evidence
//
//   - litho/docx: shapes-effects-3d prints its rounded rectangle bevelled
//     12 points wide and 4 high with lit bands inside its edge.
func TestDrawing_BevelPaintsBetweenFillAndLine(t *testing.T) {
	t.Parallel()
	shp := `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="2" name="s"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
		`<wps:wsp><wps:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1270000" cy="635000"/></a:xfrm><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="5B9BD5"/></a:solidFill><a:ln w="12700"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill><a:prstDash val="dash"/></a:ln>` +
		`<a:scene3d><a:camera prst="orthographicFront"/><a:lightRig rig="threePt" dir="t"/></a:scene3d><a:sp3d><a:bevelT w="152400" h="50800"/></a:sp3d></wps:spPr><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	b := build(t, shp, nil)
	drawn := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(drawn) != 1 || drawn[0].Picture.Vector == nil {
		t.Fatalf("%d drawings, want one vector shape", len(drawn))
	}
	frags := drawn[0].Picture.Vector(context.Background(), typeset.Rect{Width: 100, Height: 50})
	var order []string
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Group:
			order = append(order, "bands")
		case *typeset.Path:
			if v.Stroke != nil {
				order = append(order, "line")
			} else {
				order = append(order, "fill")
			}
		}
	}
	if len(order) != 3 || order[0] != "fill" || order[1] != "bands" || order[2] != "line" {
		t.Errorf("paint order %v, want the fill, the bands, then the line", order)
	}
}
