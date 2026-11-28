package xlsx

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestRead_SceneTurnsShapeAndText checks that a shape in a 3-D scene of a
// parallel camera (ECMA-376 Part 1, 20.1.4.1.26 scene3d) is drawn whole
// through the camera's map, the walls of its extrusion under it, and that
// the scene of a text body turns its text alone.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/3D_Rotation_Parallel_-O12-XL-OartEffects
//     prints its pictures under isometricLeftDown, isometricOffAxis1Top and
//     isometricOffAxis1Right turned, sheared and shortened as the cameras
//     map them; 3DRotation-O12-XL-OartTextEffects prints its WordArt text
//     under the same cameras, the shapes unfilled.
func TestRead_SceneTurnsShapeAndText(t *testing.T) {
	t.Parallel()
	sp := func(spPr, bodyPr string) string {
		return `<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
			`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>` + spPr + `</xdr:spPr>` +
			`<xdr:txBody>` + bodyPr + `<a:p><a:r><a:t>T</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor>`
	}
	scene := `<a:scene3d><a:camera prst="isometricLeftDown"/><a:lightRig rig="threePt" dir="t"/></a:scene3d>`
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}},
		minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
			sp(scene+`<a:sp3d extrusionH="127000"/>`, `<a:bodyPr/>`) + sp("", `<a:bodyPr>`+scene+`</a:bodyPr>`) + `</xdr:wsDr>`})
	doc, _ := readBytes(t, zipFiles(t, files))
	ds := doc.Sheets[0].Drawings
	if len(ds) != 2 {
		t.Fatalf("%d drawings, want 2", len(ds))
	}
	frags := ds[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
	var walls int
	var turned *typeset.Group
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Path:
			if turned == nil {
				walls++
			}
		case *typeset.Group:
			if f.Clip != nil {
				t.Errorf("a shape in a 3-D scene is clipped to its anchor")
			}
			turned = f
		}
	}
	if walls != 2 || turned == nil || turned.Transform.B == 0 {
		t.Errorf("fragments %+v: want two walls, then the front turned", frags)
	}
	frags = ds[1].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
	var fill *typeset.Path
	var text *typeset.Group
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Path:
			fill = f
		case *typeset.Group:
			if f.Transform.B != 0 {
				text = f
			}
		}
	}
	if fill == nil || text == nil {
		t.Errorf("fragments %+v: want the shape unturned and its text turned", frags)
	}
}
