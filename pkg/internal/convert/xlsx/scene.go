package xlsx

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// scene3D returns the 3-D scene of a drawing whose shape properties are
// spPr and whose style element is styleEl (ECMA-376 Part 1, 20.1.4.1.26
// scene3d, 20.1.5.12 sp3d, else the theme's effect style styleEl
// references: [ooxml.ParseStyledScene3D]), nil for none, the colour of
// its extrusion's walls resolved from style. A camera 20.1.10.47 does not list and a bevel are
// reported and drawn flat.
func (r *reader) scene3D(spPr, styleEl *ooxml.Element, style ooxml.ShapeStyle) *shape.Scene {
	sc, ok := ooxml.ParseStyledScene3D(spPr, styleEl, r.theme)
	if !ok {
		return nil
	}
	if !sc.Scene.Drawn() {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's unknown 3-D camera is not drawn: the drawing prints flat")
		return nil
	}
	if sc.BottomBevel {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's 3-D bottom bevel is not drawn")
	}
	scene := sc.Scene
	scene.Side, _ = style.SideColor(sc.Extrusion, r.theme)
	return &scene
}

// textScene3D returns the 3-D scene a shape's text body properties give
// its text (bodyPr scene3d and sp3d), nil for none: its camera turns or
// projects the text, and its depth extrudes the glyphs, their walls in
// the extrusion colour, else in the colour of the text's first run
// ([textWalls]). A bevel on text is reported and not drawn. Text the body
// keeps flat (ECMA-376 Part 1, 20.1.5.8 flatTx) has no scene: it is not
// drawn in 3-D.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/3DRotation-O12-XL-OartTextEffects
//     prints in Excel its last WordArt, under an orthographic camera
//     turned by 26.4, 124.1 and 84.2 degrees with flatTx, upright and
//     front facing, where its neighbour turned by 60, 120 and 150 degrees
//     without flatTx prints mirrored.
func (r *reader) textScene3D(body *ooxml.Element) *shape.Scene {
	if body.Child(ooxml.NSA, "flatTx") != nil {
		return nil
	}
	sc, ok := ooxml.ParseScene3D(body)
	if !ok {
		return nil
	}
	if !sc.Scene.Drawn() {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a text's unknown 3-D camera is not drawn: the text prints flat")
		return nil
	}
	if sc.Scene.Top != nil || sc.BottomBevel {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a text's 3-D bevel is not drawn")
	}
	scene := sc.Scene
	scene.Top = nil
	if c, ok := (ooxml.ShapeStyle{}).SideColor(sc.Extrusion, r.theme); ok {
		scene.Side = c
	}
	return &scene
}

// matrix returns the transform that draws the leaf's content fitted to
// box: its 3-D scene's camera map, or its turn and flips about box's
// centre; false when it changes nothing.
func (l *leaf) matrix(box typeset.Rect) (typeset.Matrix, bool) {
	if l.scene != nil {
		return l.scene.Map(box, l.rot, l.flipH, l.flipV), true
	}
	return transform(box, l.rot, l.flipH, l.flipV)
}

// onFront returns content, drawn in the coordinates of a shape fitted to
// box and turned clockwise by rot degrees and mirrored by flipH and
// flipV, as the camera of sc shows it on the shape's front: under the map
// m, or projected by a perspective camera, its text as projected glyph
// outlines over invisible text, read with ol. A shape that reaches its
// camera's viewpoint is drawn flat, turned and mirrored, with a warning
// added to late.
func onFront(sc *shape.Scene, content []typeset.Fragment, box typeset.Rect, rot float64, flipH, flipV bool, m typeset.Matrix, ol *text.Outlines, late *lateWarnings) []typeset.Fragment {
	if len(content) == 0 {
		return nil
	}
	if !sc.Perspective() {
		return []typeset.Fragment{&typeset.Group{Transform: m, Content: content}}
	}
	out, err := sc.Project(content, box, rot, flipH, flipV, ol.Run)
	switch {
	case errors.Is(err, shape.ErrNearViewpoint):
		late.add(warn.ContentUnsupported, warn.Approximated, "a 3-D shape reaches its perspective camera's viewpoint: it prints flat")
		if flat, ok := transform(box, rot, flipH, flipV); ok {
			return []typeset.Fragment{&typeset.Group{Transform: flat, Content: content}}
		}
		return content
	case errors.Is(err, shape.ErrProjectionCapped):
		late.add(warn.LimitReached, warn.Omitted, fmt.Sprintf("a 3-D projection writes more than %d path operations; the rest is left out", shape.MaxProjectedOps))
	}
	return out
}

// maxSolidGlyphs caps the glyphs of a text body whose outlines are
// extruded. Anti-DoS guard, not spec-mandated: a drawing's WordArt of a
// few hundred characters stays far under it, and the walls of the glyphs
// past it are left out, the text itself drawn.
const maxSolidGlyphs = 2000

// textWalls returns the extrusion of the glyphs of txt, a text drawn in
// box and turned by rot degrees, by its 3-D scene sc: the walls of each
// glyph's outline, read with ol, lit by the scene's rig, in the scene's
// Side colour, else the colour of the text's first run; the glyphs
// themselves stay text ([onFront]). The zero Solid without a depth. Past
// [maxSolidGlyphs] glyphs the rest have no walls, with a warning added to
// late.
//
// The walls are the ones a slide's extruded text body draws
// (slides.builder.textSolid), the body's scene being the same element
// (ECMA-376 Part 1, 21.1.2.1.1 bodyPr scene3d and sp3d).
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Text_withExtrusion_100chars
//     prints its glyphs' walls under them in PowerPoint; no Excel print
//     of the corpora extrudes a drawing's text.
func textWalls(sc *shape.Scene, txt []typeset.Fragment, box typeset.Rect, rot float64, ol *text.Outlines, late *lateWarnings) shape.Solid {
	if sc == nil || sc.Depth <= 0 {
		return shape.Solid{}
	}
	ops, all := ol.Fragments(nil, txt, maxSolidGlyphs)
	if !all {
		late.add(warn.LimitReached, warn.Omitted, fmt.Sprintf("the 3-D extrusion of more than %d glyphs of a text is not drawn", maxSolidGlyphs))
	}
	if len(ops) == 0 {
		return shape.Solid{}
	}
	walled := *sc
	if !(walled.Side.A > 0) {
		walled.Side = firstRunColor(txt)
	}
	if !(walled.Side.A > 0) {
		return shape.Solid{}
	}
	return walled.Solid([]shape.Path{{Ops: ops, Fill: true}}, box, rot, false, false, walled.Side)
}

// firstRunColor returns the colour of the first text run of frags that
// paints one, the zero colour for none.
func firstRunColor(frags []typeset.Fragment) typeset.Color {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if v.Color.A > 0 {
				return v.Color
			}
		case *typeset.Group:
			if c := firstRunColor(v.Content); c.A > 0 {
				return c
			}
		}
	}
	return typeset.Color{}
}

// splitLines returns frags, a shape's painted outline, cut before its
// first stroked path: its fills, then its lines.
func splitLines(frags []typeset.Fragment) (fills, lines []typeset.Fragment) {
	for i, f := range frags {
		if p, ok := f.(*typeset.Path); ok && p.Stroke != nil {
			return frags[:i:i], frags[i:]
		}
	}
	return frags, nil
}

// bevel returns the bands of the leaf's top bevel fitted to box
// ([shape.Scene.Bevel]), in the colour [ooxml.ShapeStyle.BevelColor]
// gives; nil without a top bevel, a geometry or that colour.
func (l *leaf) bevel(box typeset.Rect) []typeset.Fragment {
	if l.scene == nil || l.scene.Top == nil || l.geom == nil {
		return nil
	}
	c, ok := l.style.BevelColor()
	if !ok {
		return nil
	}
	return l.scene.Bevel(shape.Paths(l.geom, box), box, l.rot, l.flipH, l.flipV, c)
}

// lit returns the leaf's style in the colours its 3-D scene's rig lights
// its front with, fitted to box.
func (l *leaf) lit(box typeset.Rect) ooxml.ShapeStyle {
	if l.scene == nil {
		return l.style
	}
	return l.style.Lit(func(c typeset.Color) typeset.Color {
		return l.scene.Shade(c, box, l.rot, l.flipH, l.flipV)
	})
}

// solid returns the walls of the leaf's extrusion fitted to box: a
// shape's outline or a picture's box, in its scene's Side colour; the
// zero Solid without a scene, a depth or a side colour.
func (l *leaf) solid(box typeset.Rect) shape.Solid {
	if l.scene == nil || l.scene.Side.A <= 0 {
		return shape.Solid{}
	}
	paths := []shape.Path{{Ops: shape.RectOps(box), Fill: true}}
	back := l.scene.Side
	if l.geom != nil {
		paths = shape.Paths(l.geom, box)
		if l.style.Fill != nil {
			back = typeset.Color{R: l.style.Fill.R, G: l.style.Fill.G, B: l.style.Fill.B, A: l.style.Fill.A}
		}
	}
	return l.scene.Solid(paths, box, l.rot, l.flipH, l.flipV, back)
}
