package shape

import (
	"errors"
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// ErrNearViewpoint reports a shape a perspective camera cannot project: a
// corner of its box, front or back, lies within [minEyeShare] twice over
// of the camera's distance from its viewpoint, or behind it.
var ErrNearViewpoint = errors.New("shape: a 3-D shape reaches its camera's viewpoint")

// ErrProjectionCapped reports a projection that stopped at
// [MaxProjectedOps]: what lies past the cap is left out, text staying as
// invisible text.
var ErrProjectionCapped = errors.New("shape: a 3-D projection reaches its cap")

// MaxProjectedOps caps the path operations a projection writes for one
// shape. Anti-DoS guard, not spec-mandated: a slide's shape draws a few
// hundred, the glyphs of a body of a few hundred characters some ten
// thousand, and what lies past the cap is left out.
const MaxProjectedOps = 1 << 17

// maxImageMesh caps the pieces a picture on a perspective front is cut
// into across and down. Anti-DoS guard, not spec-mandated: 16 pieces a side
// keep a picture turned 80 degrees under the widest field of view within a
// quarter point of its projection on a slide.
const maxImageMesh = 16

// meshTolerance is how far in points the affine piece of a picture may
// stray from the projection at its corners: a third of a pixel at 96
// pixels an inch.
const meshTolerance = 0.25

// meshOverlap is how far in points each piece of a picture reaches past
// its neighbours, so that the seams between pieces do not show the page.
const meshOverlap = 0.35

// curveTolerance is how far in points a projected Bézier may stray from
// the projection of the curve before it is cut in two.
const curveTolerance = 0.1

// maxCurveDepth bounds the halvings of one Bézier segment: 16 pieces at
// most, which keeps a quarter circle of a slide within curveTolerance.
const maxCurveDepth = 4

// GlyphOutlines appends to ops the outlines of the glyphs of a text run,
// in the run's coordinates, as [text.Outlines.Run] does.
type GlyphOutlines func(ops []typeset.PathOp, t *typeset.Text) []typeset.PathOp

// Project returns frags, painted in the coordinates of a shape fitted to
// box, turned clockwise by rot degrees and mirrored by flipH and flipV,
// as s's perspective camera shows them on the front of the shape: each
// point drawn where the line from the viewpoint through it meets the page.
//
// A projective map is not affine, so nothing is drawn under a transform:
//
//   - Paths are projected point by point, a Bézier cut until its
//     projection stays within [curveTolerance] of the projected curve; a
//     stroke is drawn as its outline, filled. A gradient or a pattern
//     takes the affine map that agrees with the projection at the centre
//     of what it fills.
//   - Text is drawn as its projected glyph outlines, from glyphs, over the
//     same run set invisible under that affine map, so that it stays text
//     to search, select and tag (ISO 32000-1, 9.3.6, rendering mode 3).
//     Without glyphs the run is drawn under the affine map.
//   - A picture is cut into a mesh of affine pieces, each clipped to its
//     projected cell and reaching [meshOverlap] past it so the seams do
//     not show; the mesh is clipped to the picture's projected edge. A PDF
//     page paints no image through a projective map: a mesh of pieces of
//     one image object is the closest a viewer draws.
//   - Groups keep their opacity, blending and masks; their transforms and
//     clips are projected.
//
// ErrNearViewpoint, with nothing drawn, when the camera is not a
// perspective one or the shape's box comes near its viewpoint: the
// caller draws the shape flat. ErrProjectionCapped, with what was drawn,
// past [MaxProjectedOps].
func (s *Scene) Project(frags []typeset.Fragment, box typeset.Rect, rot float64, flipH, flipV bool, glyphs GlyphOutlines) ([]typeset.Fragment, error) {
	if !s.Perspective() {
		return nil, ErrNearViewpoint
	}
	p := s.projector(box, rot, flipH, flipV)
	if !p.clear(box, s.Z, s.Z-max(0, s.Depth)) {
		return nil, ErrNearViewpoint
	}
	g := max(box.Width, box.Height)
	pr := projection{p: &p, z: s.Z, glyphs: glyphs, reach: typeset.Rect{X: box.X - g, Y: box.Y - g, Width: float64(box.Width + float64(2*g)), Height: float64(box.Height + float64(2*g))}}
	out := pr.frags(frags, typeset.Identity, 0)
	if pr.capped {
		return out, ErrProjectionCapped
	}
	return out, nil
}

// clear reports whether every corner of box, at the depths front and
// back, keeps twice [minEyeShare] of the camera's distance from its
// viewpoint; the box's points between them then do too.
func (p *projector) clear(box typeset.Rect, front, back float64) bool {
	d := p.v.dist
	for _, z := range [2]float64{front, back} {
		for _, c := range [4][2]float64{{box.X, box.Y}, {box.X + box.Width, box.Y}, {box.X, box.Y + box.Height}, {box.X + box.Width, box.Y + box.Height}} {
			lx, ly := p.local(c[0], c[1])
			w := p.v.m.apply([3]float64{lx, ly, z})
			if !(d-w[2] >= float64(2*d*minEyeShare)) {
				return false
			}
		}
	}
	return true
}

// projection projects the fragments of one shape.
type projection struct {
	p      *projector
	z      float64
	glyphs GlyphOutlines
	ops    int
	capped bool
	// reach is the part of the shape's plane a clip is kept within: the
	// box grown by its larger side on every side.
	reach typeset.Rect
}

// maxProjectDepth bounds the nesting of groups a projection follows.
// Anti-DoS guard, not spec-mandated: a shape's content nests a few groups,
// and deeper ones are left out.
const maxProjectDepth = 32

// at returns where the point q, in coordinates m maps to the box's, lands
// on the page.
func (pr *projection) at(m typeset.Matrix, q typeset.Point) typeset.Point {
	x, y := applyMatrix(m, q.X, q.Y)
	lx, ly := pr.p.local(x, y)
	px, py, _ := pr.p.place(lx, ly, pr.z)
	return typeset.Point{X: px, Y: py}
}

// affineAt returns the affine map, from coordinates m maps to the box's
// to the page, that agrees with the projection at q to first order.
func (pr *projection) affineAt(m typeset.Matrix, q typeset.Point) typeset.Matrix {
	const h = 0.5
	o := pr.at(m, q)
	l, r := pr.at(m, typeset.Point{X: q.X - h, Y: q.Y}), pr.at(m, typeset.Point{X: q.X + h, Y: q.Y})
	u, d := pr.at(m, typeset.Point{X: q.X, Y: q.Y - h}), pr.at(m, typeset.Point{X: q.X, Y: q.Y + h})
	a := typeset.Matrix{A: (r.X - l.X) / (2 * h), B: (r.Y - l.Y) / (2 * h), C: (d.X - u.X) / (2 * h), D: (d.Y - u.Y) / (2 * h)}
	a.E = o.X - float64(a.A*q.X) - float64(a.C*q.Y)
	a.F = o.Y - float64(a.B*q.X) - float64(a.D*q.Y)
	return a
}

// frags returns frags, in coordinates m maps to the box's, projected.
func (pr *projection) frags(frags []typeset.Fragment, m typeset.Matrix, depth int) []typeset.Fragment {
	var out []typeset.Fragment
	for _, f := range frags {
		if pr.capped {
			return out
		}
		switch v := f.(type) {
		case *typeset.Path:
			out = append(out, pr.path(v, m)...)
		case *typeset.Text:
			out = append(out, pr.text(v, m)...)
		case *typeset.Image:
			if g := pr.image(v, m); g != nil {
				out = append(out, g)
			}
		case *typeset.Group:
			if depth >= maxProjectDepth {
				continue
			}
			t := v.Transform
			if t == (typeset.Matrix{}) {
				t = typeset.Identity
			}
			inner := mulMatrix(t, m)
			g := *v
			g.Transform = typeset.Identity
			g.Content = pr.frags(v.Content, inner, depth+1)
			if v.Clip != nil {
				c := *v.Clip
				c.Ops = pr.ops2(pr.reachable(v.Clip.Ops, inner), typeset.Identity)
				c.Stroke = nil
				g.Clip = &c
			}
			if tg := v.Transparency; tg != nil && tg.Mask != nil {
				ntg := *tg
				mask := *tg.Mask
				mask.Content = pr.frags(tg.Mask.Content, inner, depth+1)
				ntg.Mask = &mask
				g.Transparency = &ntg
			}
			if len(g.Content) > 0 {
				out = append(out, &g)
			}
		}
	}
	return out
}

// reachable returns the clip ops, in coordinates m maps to the box's, in
// the box's coordinates with each point brought within [projection.reach].
// A clip that only bounds a run's lines on one axis (a band of the
// layout, tens of thousands of points long) would otherwise reach past
// the camera's viewpoint, where a projection folds it into a wedge that
// cuts the text; within the reach it projects to a band again, and what
// lies past the reach is not drawn whatever the clip.
func (pr *projection) reachable(ops []typeset.PathOp, m typeset.Matrix) []typeset.PathOp {
	r := pr.reach
	out := make([]typeset.PathOp, len(ops))
	for i, op := range ops {
		out[i] = op
		for k := range op.P {
			x, y := applyMatrix(m, op.P[k].X, op.P[k].Y)
			out[i].P[k] = typeset.Point{X: min(r.X+r.Width, max(r.X, x)), Y: min(r.Y+r.Height, max(r.Y, y))}
		}
	}
	return out
}

// ops2 returns ops, in coordinates m maps to the box's, projected onto
// the page: lines stay lines, which a projective map keeps straight, and
// each Bézier is cut in halves until projecting its control points draws
// the projected curve within [curveTolerance].
func (pr *projection) ops2(ops []typeset.PathOp, m typeset.Matrix) []typeset.PathOp {
	out := make([]typeset.PathOp, 0, len(ops))
	var cur typeset.Point
	for _, op := range ops {
		if pr.ops >= MaxProjectedOps {
			pr.capped = true
			return out
		}
		switch op.Kind {
		case typeset.MoveTo, typeset.LineTo:
			cur = op.P[0]
			out = append(out, typeset.PathOp{Kind: op.Kind, P: [3]typeset.Point{pr.at(m, cur)}})
			pr.ops++
		case typeset.CurveTo:
			out = pr.curve(out, m, cur, op.P[0], op.P[1], op.P[2], 0)
			cur = op.P[2]
		case typeset.ClosePath:
			out = append(out, op)
			pr.ops++
		}
	}
	return out
}

// curve appends the projection of the Bézier p0 p1 p2 p3 to out.
func (pr *projection) curve(out []typeset.PathOp, m typeset.Matrix, p0, p1, p2, p3 typeset.Point, depth int) []typeset.PathOp {
	q1, q2, q3 := pr.at(m, p1), pr.at(m, p2), pr.at(m, p3)
	if depth < maxCurveDepth {
		q0 := pr.at(m, p0)
		mid := pr.at(m, cubicAt(p0, p1, p2, p3, 0.5))
		if got := cubicAt(q0, q1, q2, q3, 0.5); detmath.Hypot(got.X-mid.X, got.Y-mid.Y) > curveTolerance {
			a1, a2, mm, b1, b2 := splitCubic(p0, p1, p2, p3)
			out = pr.curve(out, m, p0, a1, a2, mm, depth+1)
			return pr.curve(out, m, mm, b1, b2, p3, depth+1)
		}
	}
	pr.ops++
	return append(out, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{q1, q2, q3}})
}

// splitCubic returns the control points of the two halves of the Bézier
// p0 p1 p2 p3 cut at t = 1/2: a1 and a2 for the first, its end mm, then
// b1 and b2 for the second.
func splitCubic(p0, p1, p2, p3 typeset.Point) (a1, a2, mm, b1, b2 typeset.Point) {
	half := func(a, b typeset.Point) typeset.Point {
		return typeset.Point{X: float64((a.X + b.X) / 2), Y: float64((a.Y + b.Y) / 2)}
	}
	m01, m12, m23 := half(p0, p1), half(p1, p2), half(p2, p3)
	a2, b1 = half(m01, m12), half(m12, m23)
	return m01, a2, half(a2, b1), b1, m23
}

// opsCentre returns the centre of the bounding box of ops, false for no
// point.
func opsCentre(ops []typeset.PathOp) (typeset.Point, bool) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range ops {
		n := 1
		switch op.Kind {
		case typeset.ClosePath:
			n = 0
		case typeset.CurveTo:
			n = 3
		case typeset.MoveTo, typeset.LineTo:
		}
		for _, q := range op.P[:n] {
			x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
		}
	}
	if x0 > x1 {
		return typeset.Point{}, false
	}
	return typeset.Point{X: (x0 + x1) / 2, Y: (y0 + y1) / 2}, true
}

// path returns the path v, in coordinates m maps to the box's, projected:
// its fill, then its stroke as a filled outline.
func (pr *projection) path(v *typeset.Path, m typeset.Matrix) []typeset.Fragment {
	var out []typeset.Fragment
	if v.Fill != nil {
		f := *v.Fill
		if f.Shading != nil || f.Tiling != nil {
			if c, ok := opsCentre(v.Ops); ok {
				a := pr.affineAt(m, c)
				if f.Shading != nil {
					sh := *f.Shading
					sh.Transform = mulMatrix(orIdentity(sh.Transform), a)
					f.Shading = &sh
				}
				if f.Tiling != nil {
					tl := *f.Tiling
					tl.Transform = mulMatrix(orIdentity(tl.Transform), a)
					f.Tiling = &tl
				}
			}
		}
		if ops := pr.ops2(v.Ops, m); len(ops) > 0 {
			out = append(out, &typeset.Path{Ops: ops, Fill: &f, Parent: v.Parent, Order: v.Order})
		}
	}
	if st := v.Stroke; st != nil && st.Color.A > 0 {
		if numeric.PositiveFinite(st.Width) {
			// The stroke's outline in the box's coordinates, projected,
			// thickens and thins with the plane as the camera sees it.
			line := strokeOutline(transformOps(v.Ops, m), st.Width*matrixScale(m), st.Cap, st.Join, st.Miter, scaleDash(st.Dash, matrixScale(m)), st.DashPhase*matrixScale(m))
			if ops := pr.ops2(line, typeset.Identity); len(ops) > 0 {
				out = append(out, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: st.Color, Rule: typeset.NonZero}, Parent: v.Parent, Order: v.Order})
			}
		} else if ops := pr.ops2(v.Ops, m); len(ops) > 0 {
			// A hairline stays the thinnest line a device draws.
			out = append(out, &typeset.Path{Ops: ops, Stroke: st, Parent: v.Parent, Order: v.Order})
		}
	}
	return out
}

// text returns the run v, in coordinates m maps to the box's, as its
// projected glyph outlines over the run set invisible.
func (pr *projection) text(v *typeset.Text, m typeset.Matrix) []typeset.Fragment {
	if len(v.Glyphs) == 0 {
		return nil
	}
	a := pr.affineAt(m, v.Origin)
	if pr.glyphs == nil || v.Invisible {
		return []typeset.Fragment{&typeset.Group{Transform: a, Opacity: 1, Content: []typeset.Fragment{v}}}
	}
	var out []typeset.Fragment
	outline := pr.glyphs(nil, v)
	if v.Color.A > 0 && len(outline) > 0 {
		p := &typeset.Path{Ops: pr.ops2(outline, m), Fill: &typeset.Fill{Color: v.Color, Rule: typeset.NonZero}}
		if v.Stroke > 0 {
			p.Stroke = &typeset.Stroke{Color: v.Color, Width: float64(v.Stroke * matrixScale(a)), Join: typeset.RoundJoin}
		}
		out = append(out, p)
	}
	if pen := v.Outline; pen != nil && pen.Color.A > 0 && len(outline) > 0 {
		line := strokeOutline(transformOps(outline, m), pen.Width*matrixScale(m), typeset.ButtCap, pen.Join, pen.Miter, nil, 0)
		if ops := pr.ops2(line, typeset.Identity); len(ops) > 0 {
			out = append(out, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: pen.Color, Rule: typeset.NonZero}})
		}
	}
	hidden := *v
	hidden.Invisible, hidden.Stroke, hidden.Outline = true, 0, nil
	if !(hidden.Color.A > 0) {
		hidden.Color = typeset.Black
	}
	return append(out, &typeset.Group{Transform: a, Opacity: 1, Content: []typeset.Fragment{&hidden}})
}

// image returns the picture v, in coordinates m maps to the box's, as a
// mesh of affine pieces clipped to its projected edge; nil for a picture
// of no size.
func (pr *projection) image(v *typeset.Image, m typeset.Matrix) typeset.Fragment {
	r := v.Rect
	if !numeric.PositiveFinite(r.Width) || !numeric.PositiveFinite(r.Height) {
		return nil
	}
	corner := func(u, w float64) typeset.Point {
		return typeset.Point{X: r.X + float64(u*r.Width), Y: r.Y + float64(w*r.Height)}
	}
	centre := corner(0.5, 0.5)
	whole := pr.affineAt(m, centre)
	strays := 0.0
	for _, c := range [4][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		q := corner(c[0], c[1])
		got := pr.at(m, q)
		x, y := applyMatrix(whole, q.X, q.Y)
		strays = max(strays, detmath.Hypot(got.X-x, got.Y-y))
	}
	n := 1
	if strays > meshTolerance {
		// The error of an affine piece falls with the square of its size.
		n = int(math.Min(maxImageMesh, math.Ceil(math.Sqrt(strays/meshTolerance)))) // fits int: at most maxImageMesh, an infinite or NaN stray clamped in float first
	}
	edge := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{pr.at(m, corner(0, 0))}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{pr.at(m, corner(1, 0))}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{pr.at(m, corner(1, 1))}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{pr.at(m, corner(0, 1))}},
		{Kind: typeset.ClosePath},
	}
	pieces := make([]typeset.Fragment, 0, n*n) // fits int: n <= maxImageMesh (16); a NaN stray leaves n = 1
	for j := range n {
		for i := range n {
			u0, u1 := float64(i)/float64(n), float64(i+1)/float64(n)
			w0, w1 := float64(j)/float64(n), float64(j+1)/float64(n)
			c00, c10, c01, c11 := corner(u0, w0), corner(u1, w0), corner(u0, w1), corner(u1, w1)
			q00, q10, q01, q11 := pr.at(m, c00), pr.at(m, c10), pr.at(m, c01), pr.at(m, c11)
			a, ok := affineThrough(c00, c10, c01, q00, q10, q01)
			if !ok {
				continue
			}
			inv, ok := invertMatrix(a)
			if !ok {
				continue
			}
			quad := grow([4]typeset.Point{q00, q10, q11, q01}, meshOverlap)
			clip := make([]typeset.PathOp, 0, 5)
			for k, q := range quad {
				kind := typeset.LineTo
				if k == 0 {
					kind = typeset.MoveTo
				}
				x, y := applyMatrix(inv, q.X, q.Y)
				clip = append(clip, typeset.PathOp{Kind: kind, P: [3]typeset.Point{{X: x, Y: y}}})
			}
			clip = append(clip, typeset.PathOp{Kind: typeset.ClosePath})
			piece := *v
			pieces = append(pieces, &typeset.Group{Transform: a, Clip: &typeset.Path{Ops: clip}, Opacity: 1, Content: []typeset.Fragment{&piece}})
			pr.ops += 6
		}
	}
	if len(pieces) == 0 {
		return nil
	}
	return &typeset.Group{Transform: typeset.Identity, Clip: &typeset.Path{Ops: edge}, Opacity: 1, Content: pieces}
}

// grow returns the quadrilateral q with each corner moved d points away
// from its centre.
func grow(q [4]typeset.Point, d float64) [4]typeset.Point {
	cx := float64((q[0].X + q[1].X + q[2].X + q[3].X) / 4)
	cy := float64((q[0].Y + q[1].Y + q[2].Y + q[3].Y) / 4)
	for i := range q {
		dx, dy := q[i].X-cx, q[i].Y-cy
		if l := detmath.Hypot(dx, dy); l > 0 {
			q[i] = typeset.Point{X: q[i].X + float64(dx*d)/l, Y: q[i].Y + float64(dy*d)/l}
		}
	}
	return q
}

// affineThrough returns the affine map that takes a, b and c to p, q and
// r, false when a, b and c lie on one line.
func affineThrough(a, b, c, p, q, r typeset.Point) (typeset.Matrix, bool) {
	src := typeset.Matrix{A: b.X - a.X, B: b.Y - a.Y, C: c.X - a.X, D: c.Y - a.Y, E: a.X, F: a.Y}
	inv, ok := invertMatrix(src)
	if !ok {
		return typeset.Matrix{}, false
	}
	dst := typeset.Matrix{A: q.X - p.X, B: q.Y - p.Y, C: r.X - p.X, D: r.Y - p.Y, E: p.X, F: p.Y}
	return mulMatrix(inv, dst), true
}

// mulMatrix returns the map that applies a, then b, each product rounded
// on its own so that every architecture computes the same matrix.
func mulMatrix(a, b typeset.Matrix) typeset.Matrix {
	return typeset.Matrix{
		A: float64(a.A*b.A) + float64(a.B*b.C),
		B: float64(a.A*b.B) + float64(a.B*b.D),
		C: float64(a.C*b.A) + float64(a.D*b.C),
		D: float64(a.C*b.B) + float64(a.D*b.D),
		E: float64(a.E*b.A) + float64(a.F*b.C) + b.E,
		F: float64(a.E*b.B) + float64(a.F*b.D) + b.F,
	}
}

// applyMatrix returns m applied to (x, y).
func applyMatrix(m typeset.Matrix, x, y float64) (float64, float64) {
	return float64(m.A*x) + float64(m.C*y) + m.E, float64(m.B*x) + float64(m.D*y) + m.F
}

// invertMatrix returns the inverse of m, false when it has none.
func invertMatrix(m typeset.Matrix) (typeset.Matrix, bool) {
	det := float64(m.A*m.D) - float64(m.B*m.C)
	if !numeric.Finite(det) || math.Abs(det) < 1e-12 {
		return typeset.Matrix{}, false
	}
	inv := typeset.Matrix{A: m.D / det, B: -m.B / det, C: -m.C / det, D: m.A / det}
	inv.E = -float64(inv.A*m.E) - float64(inv.C*m.F)
	inv.F = -float64(inv.B*m.E) - float64(inv.D*m.F)
	return inv, true
}

// orIdentity returns m, the identity for the zero matrix.
func orIdentity(m typeset.Matrix) typeset.Matrix {
	if m == (typeset.Matrix{}) {
		return typeset.Identity
	}
	return m
}

// matrixScale returns the factor by which m scales a length on average:
// the square root of the area it scales by.
func matrixScale(m typeset.Matrix) float64 {
	return math.Sqrt(math.Abs(float64(m.A*m.D) - float64(m.B*m.C)))
}

// transformOps returns ops mapped by m.
func transformOps(ops []typeset.PathOp, m typeset.Matrix) []typeset.PathOp {
	out := make([]typeset.PathOp, len(ops))
	for i, op := range ops {
		for k := range op.P {
			op.P[k].X, op.P[k].Y = applyMatrix(m, op.P[k].X, op.P[k].Y)
		}
		out[i] = op
	}
	return out
}

// scaleDash returns the dash array d scaled by k, nil for none.
func scaleDash(d []float64, k float64) []float64 {
	if len(d) == 0 {
		return nil
	}
	out := make([]float64, len(d))
	for i, v := range d {
		out[i] = float64(v * k)
	}
	return out
}
