package docx

import (
	"context"
	"math"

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
	if sc.Bevel {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's 3-D bevel is drawn flat")
	}
	if !sc.Scene.Parallel() {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's 3-D perspective camera is not drawn: the drawing prints flat")
		return nil
	}
	if sc.Scene.Depth <= 0 && sc.Scene.Map(typeset.Rect{Width: 1, Height: 1}, 0, false, false) == typeset.Identity {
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

// solidShape returns the vector picture of a shape of geometry g and
// style ss in the 3-D scene sc, spPr its properties, a box of w by h
// points turned by rot degrees and mirrored by flipH and flipV: its front
// in the colours the scene's rig lights it with, over the walls of its
// extrusion. The walls are drawn in the box's coordinates through the
// inverse of the camera's map, which the box's transform
// ([setSceneTransform]) undoes.
func (d *document) solidShape(st *css.Style, g *shape.Geometry, ss ooxml.ShapeStyle, sc *shape.Scene, spPr *ooxml.Element, w, h, rot float64, flipH, flipV bool) *layout.Node {
	sp3d, _ := ooxml.ParseScene3D(spPr)
	side, hasSide := ss.SideColor(sp3d.Extrusion, d.theme)
	walled := *sc
	walled.Side = side
	back := side
	if ss.Fill != nil {
		back = typeset.Color{R: ss.Fill.R, G: ss.Fill.G, B: ss.Fill.B, A: ss.Fill.A}
	}
	n := vectorShape(st, g, ss, w, h)
	n.Picture.Vector = func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		lit := ss.Lit(func(c typeset.Color) typeset.Color { return sc.Shade(c, r, rot, flipH, flipV) })
		frontFrags := lit.Paint(g, r)
		if !hasSide {
			return frontFrags
		}
		sol := walled.Solid(shape.Paths(g, r), r, rot, flipH, flipV, back)
		inv, ok := invert(sc.Map(r, rot, flipH, flipV))
		if !ok {
			return frontFrags
		}
		var out []typeset.Fragment
		if len(sol.Under) > 0 {
			out = append(out, &typeset.Group{Transform: inv, Content: sol.Under})
		}
		out = append(out, frontFrags...)
		if len(sol.Over) > 0 {
			out = append(out, &typeset.Group{Transform: inv, Content: sol.Over})
		}
		return out
	}
	return n
}

// invert returns the inverse of m, false when m is singular.
func invert(m typeset.Matrix) (typeset.Matrix, bool) {
	det := float64(m.A*m.D) - float64(m.B*m.C)
	if math.Abs(det) < 1e-9 {
		return typeset.Matrix{}, false
	}
	a, b, c, dd := m.D/det, -m.B/det, -m.C/det, m.A/det
	return typeset.Matrix{A: a, B: b, C: c, D: dd, E: -(float64(m.E*a) + float64(m.F*c)), F: -(float64(m.E*b) + float64(m.F*dd))}, true
}
