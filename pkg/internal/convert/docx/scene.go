package docx

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// scene3D returns the 3-D scene of a drawing whose shape properties are
// spPr (ECMA-376 Part 1, 20.1.4.1.26 scene3d, 20.1.5.12 sp3d), nil for
// none or for a front camera that neither turns nor extrudes the drawing.
// A perspective camera and a bevel are reported and drawn flat.
func (d *document) scene3D(spPr *ooxml.Element) *shape.Scene {
	sc, ok := ooxml.ParseScene3D(spPr)
	if !ok {
		return nil
	}
	if sc.Bevel || sc.Scene.Depth > 0 {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's 3-D extrusion or bevel is drawn flat")
	}
	if !sc.Scene.Parallel() {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's 3-D perspective camera is not drawn: the drawing prints flat")
		return nil
	}
	if sc.Scene.Flat() && sc.Scene.Map(typeset.Rect{Width: 1, Height: 1}, 0, false, false) == typeset.Identity {
		return nil
	}
	scene := sc.Scene
	return &scene
}

// setSceneTransform sets on st, the style of a drawing's box of w by h
// points, the transform its 3-D scene's camera maps the drawing by,
// turned by rot degrees and mirrored by flipH and flipV, about the box's
// centre.
func setSceneTransform(st *css.Style, sc *shape.Scene, w, h, rot float64, flipH, flipV bool) {
	m := sc.Map(typeset.Rect{X: -w / 2, Y: -h / 2, Width: w, Height: h}, rot, flipH, flipV)
	st.Transform = append(st.Transform, css.TransformFunc{Kind: css.TransformMatrix, V: [6]float64{m.A, m.B, m.C, m.D, m.E, m.F}})
}

// litShape returns the vector picture of a shape of geometry g and style
// ss in the 3-D scene sc, a box of w by h points turned by rot degrees
// and mirrored by flipH and flipV: its front in the colours the scene's
// rig lights it with.
func litShape(st *css.Style, g *shape.Geometry, ss ooxml.ShapeStyle, sc *shape.Scene, w, h, rot float64, flipH, flipV bool) *layout.Node {
	n := vectorShape(st, g, ss, w, h)
	n.Picture.Vector = func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return ss.Lit(func(c typeset.Color) typeset.Color { return sc.Shade(c, r, rot, flipH, flipV) }).Paint(g, r)
	}
	return n
}
