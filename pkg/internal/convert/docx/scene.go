package docx

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// scene3D returns the 3-D scene of a drawing whose shape properties are
// spPr and whose style is style (ECMA-376 Part 1, 20.1.4.1.26 scene3d,
// 20.1.5.12 sp3d, else the theme's effect style the style references:
// [ooxml.ParseStyledScene3D]), nil for none or for a front camera that
// neither turns, extrudes nor bevels the drawing.
// A camera 20.1.10.47 does not list and a bevel are reported and drawn
// flat.
func (d *document) scene3D(spPr, style *ooxml.Element) *shape.Scene {
	sc, ok := ooxml.ParseStyledScene3D(spPr, style, d.theme)
	if !ok {
		return nil
	}
	if sc.BottomBevel {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's 3-D bottom bevel is not drawn")
	}
	if !sc.Scene.Drawn() {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a drawing's unknown 3-D camera is not drawn: the drawing prints flat")
		return nil
	}
	if sc.Scene.Parallel() && sc.Scene.Depth <= 0 && sc.Scene.Top == nil && sc.Scene.Map(typeset.Rect{Width: 1, Height: 1}, 0, false, false) == typeset.Identity {
		return nil
	}
	scene := sc.Scene
	return &scene
}

// setSceneTransform sets on st, the style of a drawing's box of w by h
// points, the transform its 3-D scene's camera maps the drawing by,
// turned by rot degrees and mirrored by flipH and flipV, about the box's
// centre. A perspective camera sets none: the drawing's picture projects
// itself ([document.onFront]).
func setSceneTransform(st *css.Style, sc *shape.Scene, w, h, rot float64, flipH, flipV bool) {
	if sc.Perspective() {
		return
	}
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
	n := d.vectorShape(st, g, ss, w, h)
	n.Picture.Vector = func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		lit := ss.Lit(func(c typeset.Color) typeset.Color { return sc.Shade(c, r, rot, flipH, flipV) })
		frontFrags := lit.Paint(g, r)
		if bands := d.bevel(sc, ss, g, r, rot, flipH, flipV); len(bands) > 0 {
			// A bevel's bands paint over the fill and under the line, in the
			// box's coordinates through the inverse of a parallel camera's
			// map, which the box's transform undoes.
			placed := bands
			if !sc.Perspective() {
				if inv, ok := invert(sc.Map(r, rot, flipH, flipV)); ok {
					placed = []typeset.Fragment{&typeset.Group{Transform: inv, Content: bands}}
				}
			}
			frontFrags = bevelled(frontFrags, placed, ss.Translucent())
		}
		if !hasSide {
			return d.onFront(sc, frontFrags, r, rot, flipH, flipV)
		}
		sol := walled.Solid(shape.Paths(g, r), r, rot, flipH, flipV, back)
		if sc.Perspective() {
			// The box is not transformed: the walls and the front are drawn
			// in its coordinates as the camera projects them.
			return slices.Concat(sol.Under, d.onFront(sc, frontFrags, r, rot, flipH, flipV), sol.Over)
		}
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

// bevelled returns content, a shape's painted front, with bands painted
// over its fills and under its first stroked path ([shape.OverFace]).
func bevelled(content, bands []typeset.Fragment, translucent bool) []typeset.Fragment {
	i := len(content)
	for k, c := range content {
		if p, ok := c.(*typeset.Path); ok && p.Stroke != nil {
			i = k
			break
		}
	}
	return append(shape.OverFace(content[:i:i], bands, translucent), content[i:]...)
}

// bevel returns the bands of the top bevel of a drawing of geometry g
// and style ss in the scene sc, fitted to r ([shape.Scene.Bevel]), in the
// colour [ooxml.ShapeStyle.BevelColor] gives; nil without a top bevel or
// that colour.
func (d *document) bevel(sc *shape.Scene, ss ooxml.ShapeStyle, g *shape.Geometry, r typeset.Rect, rot float64, flipH, flipV bool) []typeset.Fragment {
	if sc.Top == nil {
		return nil
	}
	c, ok := ss.BevelColor()
	if !ok {
		return nil
	}
	return sc.Bevel(shape.Paths(g, r), r, rot, flipH, flipV, c)
}

// onFront returns frags, the front of a drawing fitted to r, turned
// clockwise by rot degrees and mirrored by flipH and flipV, as the
// perspective camera of sc projects it, its text as projected glyph
// outlines over invisible text; frags themselves under any other camera,
// whose map the drawing's box transform applies. A drawing that reaches
// its camera's viewpoint is drawn flat, turned and mirrored, with a
// warning.
func (d *document) onFront(sc *shape.Scene, frags []typeset.Fragment, r typeset.Rect, rot float64, flipH, flipV bool) []typeset.Fragment {
	if !sc.Perspective() || len(frags) == 0 {
		return frags
	}
	var ol text.Outlines
	out, err := sc.Project(frags, r, rot, flipH, flipV, ol.Run)
	switch {
	case errors.Is(err, shape.ErrNearViewpoint):
		d.warn(warn.ContentUnsupported, warn.Approximated, "a 3-D drawing reaches its perspective camera's viewpoint: it prints flat")
		// A front camera that does not turn maps the plane by the
		// drawing's own turn and flips alone.
		flat := (&shape.Scene{Camera: "orthographicFront"}).Map(r, rot, flipH, flipV)
		return []typeset.Fragment{&typeset.Group{Transform: flat, Content: frags}}
	case errors.Is(err, shape.ErrProjectionCapped):
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a 3-D projection writes more than %d path operations; the rest is left out", shape.MaxProjectedOps))
	}
	return out
}

// projectedPicture returns pic, a picture of a drawing turned by rot
// degrees and mirrored by flipH and flipV, drawn as the perspective
// camera of sc projects it ([document.onFront]).
func (d *document) projectedPicture(pic *layout.Picture, sc *shape.Scene, rot float64, flipH, flipV bool) *layout.Picture {
	out := &layout.Picture{Width: pic.Width, Height: pic.Height, NoNaturalWidth: pic.NoNaturalWidth, NoNaturalHeight: pic.NoNaturalHeight, NoRatio: pic.NoRatio}
	out.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		var content []typeset.Fragment
		if pic.Vector != nil {
			content = pic.Vector(ctx, r)
		} else if pic.Source != nil {
			content = []typeset.Fragment{&typeset.Image{Rect: r, Source: pic.Source}}
		}
		return d.onFront(sc, content, r, rot, flipH, flipV)
	}
	return out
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
