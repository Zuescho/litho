package xlsx

import (
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// scene3D returns the 3-D scene of a drawing whose shape properties are
// spPr and whose style is style (ECMA-376 Part 1, 20.1.4.1.26 scene3d,
// 20.1.5.12 sp3d), nil for none, the colour of its extrusion's walls
// resolved from style. A perspective camera and a bevel are reported and
// drawn flat.
func (r *reader) scene3D(spPr *ooxml.Element, style ooxml.ShapeStyle) *shape.Scene {
	sc, ok := ooxml.ParseScene3D(spPr)
	if !ok {
		return nil
	}
	if !sc.Scene.Parallel() {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's 3-D perspective camera is not drawn: the drawing prints flat")
		return nil
	}
	if sc.Bevel {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's 3-D bevel is not drawn")
	}
	scene := sc.Scene
	scene.Side, _ = style.SideColor(sc.Extrusion, r.theme)
	return &scene
}

// textScene3D returns the 3-D scene a shape's text body properties give
// its text (bodyPr scene3d and sp3d), nil for none: its camera turns the
// text, which is not extruded.
func (r *reader) textScene3D(body *ooxml.Element) *shape.Scene {
	sc, ok := ooxml.ParseScene3D(body)
	if !ok {
		return nil
	}
	if !sc.Scene.Parallel() {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a text's 3-D perspective camera is not drawn: the text prints flat")
		return nil
	}
	if sc.Scene.Depth > 0 || sc.Bevel {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a text's 3-D extrusion or bevel is not drawn")
	}
	scene := sc.Scene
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
