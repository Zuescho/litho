package xlsx

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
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

// TestRead_PerspectiveProjectsShapeAndText checks that a shape under a
// perspective camera is drawn projected, under no transform, and that the
// text of a body under one is drawn as glyph outlines over the same text
// set invisible.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/3DRotation-O12-XL-OartTextEffects
//     prints its WordArt text under perspectiveRight, perspectiveAbove,
//     perspectiveRelaxed and the two contrasting cameras narrowing toward
//     its far side.
func TestRead_PerspectiveProjectsShapeAndText(t *testing.T) {
	t.Parallel()
	sp := func(spPr, bodyPr string) string {
		return `<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
			`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>` + spPr + `</xdr:spPr>` +
			`<xdr:txBody>` + bodyPr + `<a:p><a:r><a:rPr sz="2000"/><a:t>T</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor>`
	}
	scene := `<a:scene3d><a:camera prst="perspectiveRight"/><a:lightRig rig="threePt" dir="t"/></a:scene3d>`
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}},
		minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
			sp(scene, `<a:bodyPr/>`) + sp("", `<a:bodyPr>`+scene+`</a:bodyPr>`) + `</xdr:wsDr>`})
	doc, _ := readBytes(t, zipFiles(t, files))
	ds := doc.Sheets[0].Drawings
	if len(ds) != 2 {
		t.Fatalf("%d drawings, want 2", len(ds))
	}
	frags := ds[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
	front, ok := frags[0].(*typeset.Path)
	if !ok || front.Fill == nil {
		t.Fatalf("first fragment %T, want the front projected on the page", frags[0])
	}
	frags = ds[1].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
	var hidden, outlines int
	var walk func(frags []typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				if v.Invisible {
					hidden++
				}
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Color.G < 0.5 {
					outlines++
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(frags)
	if hidden != 1 || outlines != 1 {
		t.Errorf("%d invisible runs and %d glyph paths, want one of each", hidden, outlines)
	}
}

// TestRead_BevelPaintsBetweenFillAndLine checks that a shape's top bevel
// draws its lit bands over the shape's fill and under its line.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Bevel-O12-XL-OartEffects
//     prints six rectangles bevelled by six presets, their bands lit
//     inside their edges.
func TestRead_BevelPaintsBetweenFillAndLine(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}},
		minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
			`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
			`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="5B9BD5"/></a:solidFill><a:ln w="12700"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:ln>` +
			`<a:scene3d><a:camera prst="orthographicFront"/><a:lightRig rig="threePt" dir="t"/></a:scene3d><a:sp3d><a:bevelT/></a:sp3d></xdr:spPr></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`})
	doc, _ := readBytes(t, zipFiles(t, files))
	frags := doc.Sheets[0].Drawings[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
	var order []string
	var walk func(frags []typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Path:
				switch {
				case v.Stroke != nil:
					order = append(order, "line")
				case len(order) == 0:
					order = append(order, "fill")
				case order[len(order)-1] != "bands":
					order = append(order, "bands")
				}
			}
		}
	}
	walk(frags)
	if len(order) != 3 || order[0] != "fill" || order[1] != "bands" || order[2] != "line" {
		t.Errorf("paint order %v, want the fill, the bands, then the line", order)
	}
}

// TestRead_TextSceneExtrudesGlyphs checks that the depth of a text body's
// scene extrudes its glyphs: walls in the extrusion colour under the text,
// which stays text.
func TestRead_TextSceneExtrudesGlyphs(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}},
		minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
			`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
			`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
			`<xdr:txBody><a:bodyPr><a:scene3d><a:camera prst="isometricOffAxis1Right"/><a:lightRig rig="threePt" dir="t"/></a:scene3d><a:sp3d extrusionH="127000"><a:extrusionClr><a:srgbClr val="FF0000"/></a:extrusionClr></a:sp3d></a:bodyPr>` +
			`<a:p><a:r><a:rPr sz="4000"/><a:t>T</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`})
	doc, warnings := readBytes(t, zipFiles(t, files))
	for _, w := range warnings {
		if w.Code == warn.ContentUnsupported {
			t.Errorf("warning %q: the extrusion is drawn", w.Message)
		}
	}
	frags := doc.Sheets[0].Drawings[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
	walls, text := 0, false
	var walk func(frags []typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Text:
				text = true
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Color.R > 0.3 && v.Fill.Color.G < 0.1 {
					if text {
						t.Error("a wall paints over the text")
					}
					walls++
				}
			}
		}
	}
	walk(frags)
	if walls == 0 || !text {
		t.Errorf("%d walls, text %v: want red walls under the text", walls, text)
	}
}

// TestRead_FlatTextIgnoresItsScene checks that a text body that keeps its
// text flat (flatTx) draws it unturned, whatever its own camera, where the
// same body without flatTx turns it.
func TestRead_FlatTextIgnoresItsScene(t *testing.T) {
	t.Parallel()
	for _, flat := range []bool{false, true} {
		body := `<a:bodyPr><a:scene3d><a:camera prst="orthographicFront"><a:rot lat="1584000" lon="7446000" rev="5052000"/></a:camera><a:lightRig rig="threePt" dir="t"/></a:scene3d>`
		if flat {
			body += `<a:flatTx/>`
		}
		body += `</a:bodyPr>`
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}},
			minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
				`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
				`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
				`<xdr:txBody>` + body + `<a:p><a:r><a:rPr sz="2000"/><a:t>T</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`})
		doc, _ := readBytes(t, zipFiles(t, files))
		frags := doc.Sheets[0].Drawings[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
		turned, text := false, false
		var walk func(frags []typeset.Fragment, under bool)
		walk = func(frags []typeset.Fragment, under bool) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Group:
					walk(v.Content, under || v.Transform.B != 0 || v.Transform.C != 0)
				case *typeset.Text:
					text = true
					turned = turned || under
				}
			}
		}
		walk(frags, false)
		if !text || turned == flat {
			t.Errorf("flatTx %v: text %v, turned %v; want the text turned only without flatTx", flat, text, turned)
		}
	}
}
