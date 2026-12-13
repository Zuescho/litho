package shape

import (
	"cmp"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// MaxSolidEdges caps the edges of an outline an extrusion builds walls
// on, after its curves are cut into chords. Anti-DoS guard, not
// spec-mandated: every preset of Annex D cuts into a few hundred edges at
// [solidCurveSteps] chords a curve, a glyph of Calibri into about 180, so
// the cap holds a text body of about 360 characters, and an outline past
// it keeps its first edges' walls ([Solid.Partial]). The walls are
// charged to the conversion's budget by the caller.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/asSources/presentation/Text_withExtrusion_200chars
//     extrudes a body of 200 Calibri characters, 35,763 edges, which a cap
//     of 16,384 cut after "The percentage have", leaving the rest of the
//     body flat (layout 0.76; 0.90 with every wall).
const MaxSolidEdges = 1 << 16

// solidCurveSteps is the number of chords a Bézier segment of an outline
// is cut into for the walls along it: at 8, a quarter circle's chords
// stand within 0.5 % of its radius of the arc, under a point for any
// shape of a slide.
const solidCurveSteps = 8

// Solid is what an extruded shape draws besides its front: the faces
// behind the front, painted before it, and the faces in front of it when
// the shape turns its back to the viewer, painted after it. Under a
// wireframe material, Edges holds the edges of every face to stroke with
// the shape's line instead, and the front is not filled.
type Solid struct {
	Under, Over []typeset.Fragment
	Edges       []typeset.PathOp
	// FrontAway reports that the front faces away from the viewer: what
	// is drawn on it lies behind the solid.
	FrontAway bool
	// Partial reports that the outline passed [MaxSolidEdges] edges: the
	// walls of the edges past the cap are left out.
	Partial bool
}

// Wireframe reports whether s draws its solid as the edges of its faces
// alone (20.1.10.50 legacyWireframe).
func (s *Scene) Wireframe() bool {
	return s != nil && s.Material == "legacyWireframe"
}

// loop is one closed subpath of an outline, cut into points, with the
// indexes of the points that end a command of the outline: its corners.
type loop struct {
	pts     []typeset.Point
	corners []bool
}

// Solid returns the faces of the extrusion of the filled outlines of
// paths, a shape fitted to box, turned clockwise by rot degrees and
// mirrored by flipH and flipV, as s's camera shows them: one wall
// for each edge of the outlines, between the front at depth Z and the back
// Depth points behind it, in the scene's Side colour, and the back
// face in back, each lit by s's rig as it faces. A wall that faces away is
// left out: the solid hides it. The rest are painted far to near, which
// draws a convex outline's solid exactly and a concave one's as a
// painter's approximation. Under a perspective camera a wall faces the
// viewer when its viewpoint lies on its outer side. The zero Solid for a
// scene whose camera 20.1.10.47 does not list, or that has no depth.
func (s *Scene) Solid(paths []Path, box typeset.Rect, rot float64, flipH, flipV bool, back typeset.Color) Solid {
	if !s.Drawn() || !numeric.Positive(s.Depth) || !numeric.Finite(s.Depth) {
		return Solid{}
	}
	p := s.projector(box, rot, flipH, flipV)
	loops, whole := outlineLoops(paths, &p)
	if len(loops) == 0 {
		return Solid{}
	}
	l := s.lighting(&p)
	z0 := s.Z - s.Top.Depth()
	z1 := z0 - s.Depth
	toViewer := l.toViewer
	if p.v.legacy {
		toViewer = transposed(l.space).apply(toViewer)
	}
	eye, persp := p.eyeInShape()
	if persp && !p.clear(box, z0, z1) {
		// The shape reaches the viewpoint: [Scene.Project] refuses its
		// front, which is drawn flat, and the walls are left out with it.
		return Solid{}
	}
	out := Solid{Partial: !whole}
	out.FrontAway = toViewer[2] < 0
	if persp {
		out.FrontAway = eye[2] < z0
	}
	project := func(pt typeset.Point, z float64) (typeset.Point, float64) {
		x, y, d := p.place(pt.X, pt.Y, z)
		return typeset.Point{X: x, Y: y}, d
	}
	if s.Wireframe() {
		out.Edges = wireEdges(loops, project, z0, z1)
		return out
	}
	type face struct {
		ops      []typeset.PathOp
		depth    float64
		from, to typeset.Color
		axis     [2]typeset.Point
		smooth   bool
	}
	var faces []face
	for li := range loops {
		lp := &loops[li]
		normals := edgeNormals(lp, outward(loops, li))
		n := len(lp.pts)
		for i := range n {
			nrm := normals[i]
			a, b := lp.pts[i], lp.pts[(i+1)%n]
			look := toViewer
			if persp {
				look = [3]float64{eye[0] - float64((a.X+b.X)/2), eye[1] - float64((a.Y+b.Y)/2), eye[2] - float64((z0+z1)/2)}
			}
			if nrm == ([3]float64{}) || dot(nrm, look) <= 0 {
				continue
			}
			a0, d0 := project(a, z0)
			b0, d1 := project(b, z0)
			b1, d2 := project(b, z1)
			a1, d3 := project(a, z1)
			f := face{
				ops:   []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{a0}}, {Kind: typeset.LineTo, P: [3]typeset.Point{b0}}, {Kind: typeset.LineTo, P: [3]typeset.Point{b1}}, {Kind: typeset.LineTo, P: [3]typeset.Point{a1}}, {Kind: typeset.ClosePath}},
				depth: float64(d0+d1+d2+d3) / 4,
			}
			// Along a curve, a wall is shaded from the normal at its start to
			// the normal at its end, each the mean of the two walls that meet
			// there, as Office shades a curved side smoothly; at a corner the
			// wall keeps its own normal.
			na, nb := nrm, nrm
			if !lp.corners[i] {
				na = unit3(add3(normals[(i+n-1)%n], nrm))
			}
			if !lp.corners[(i+1)%n] {
				nb = unit3(add3(nrm, normals[(i+1)%n]))
			}
			f.from, f.to = l.shade(s.Side, na), l.shade(s.Side, nb)
			if f.from != f.to {
				f.axis, f.smooth = acrossDepth(a0, b0, a1)
				if f.smooth && detmath.Hypot(f.axis[1].X-f.axis[0].X, f.axis[1].Y-f.axis[0].Y) < minSmoothWall {
					// A wall narrower than a pixel takes the mean of its two
					// colours: a shading would cost an object and show
					// nothing more.
					f.from, f.smooth = mix(f.from, f.to), false
				}
			}
			faces = append(faces, f)
		}
	}
	// Equal depths keep the outline's order, so the paint order is the
	// same on every run.
	slices.SortStableFunc(faces, func(a, b face) int { return cmp.Compare(a.depth, b.depth) })
	var last *typeset.Path
	for _, f := range faces {
		if !f.smooth && last != nil && last.Fill.Shading == nil && last.Fill.Color == f.from {
			// Neighbours in the paint order of one colour, as the flat
			// walls of a polygon or a glyph often are, share one path.
			last.Ops = append(last.Ops, f.ops...)
			continue
		}
		fill := &typeset.Fill{Color: f.from, Rule: typeset.NonZero}
		seam := f.from
		if f.smooth {
			fill.Shading = &typeset.Shading{Kind: typeset.Axial, From: f.axis[0], To: f.axis[1], Stops: []typeset.ColorStop{{Offset: 0, Color: f.from}, {Offset: 1, Color: f.to}}}
			seam = mix(f.from, f.to)
		}
		// A wall is stroked as well as filled, so the seams between
		// neighbouring walls do not show the page through.
		last = &typeset.Path{
			Ops:    f.ops,
			Fill:   fill,
			Stroke: &typeset.Stroke{Color: seam, Width: wallSeam, Join: typeset.RoundJoin},
		}
		out.Under = append(out.Under, last)
	}
	backFace := &typeset.Path{Fill: &typeset.Fill{Color: l.shade(back, [3]float64{0, 0, -1}), Rule: FillRule}}
	for _, lp := range loops {
		for i, pt := range lp.pts {
			q, _ := project(pt, z1)
			kind := typeset.LineTo
			if i == 0 {
				kind = typeset.MoveTo
			}
			backFace.Ops = append(backFace.Ops, typeset.PathOp{Kind: kind, P: [3]typeset.Point{q}})
		}
		backFace.Ops = append(backFace.Ops, typeset.PathOp{Kind: typeset.ClosePath})
	}
	if out.FrontAway {
		// The back faces the viewer: the walls lie behind it, and the front
		// behind them all.
		out.Over = slices.Concat(out.Under, []typeset.Fragment{backFace})
		out.Under = nil
	}
	return out
}

// edgeNormals returns the outward normal in the shape's space of each
// edge of lp, the edge from point i to point i+1, sign saying which side
// is out ([outward]); the zero vector for an edge of no length.
func edgeNormals(lp *loop, sign float64) [][3]float64 {
	n := len(lp.pts)
	out := make([][3]float64, n)
	for i := range n {
		a, b := lp.pts[i], lp.pts[(i+1)%n]
		ex, ey := b.X-a.X, b.Y-a.Y
		if ex == 0 && ey == 0 {
			continue
		}
		l := math.Sqrt(float64(ex*ex) + float64(ey*ey))
		out[i] = [3]float64{float64(sign*ey) / l, float64(-sign*ex) / l, 0}
	}
	return out
}

// acrossDepth returns the axis of a smooth wall's shading: from a0 to the
// foot of b0 on the line through a0 square to the depth direction a0 to
// a1, so that the shading runs along the outline and stays even along the
// depth; false when the wall is seen edge on.
func acrossDepth(a0, b0, a1 typeset.Point) ([2]typeset.Point, bool) {
	dx, dy := a1.X-a0.X, a1.Y-a0.Y
	ux, uy := b0.X-a0.X, b0.Y-a0.Y
	if dd := float64(dx*dx) + float64(dy*dy); dd > 0 {
		t := (float64(ux*dx) + float64(uy*dy)) / dd
		ux, uy = ux-float64(t*dx), uy-float64(t*dy)
	}
	if !numeric.Positive(math.Abs(ux) + math.Abs(uy)) {
		return [2]typeset.Point{}, false
	}
	return [2]typeset.Point{a0, {X: a0.X + ux, Y: a0.Y + uy}}, true
}

// add3 returns a plus b.
func add3(a, b [3]float64) [3]float64 {
	return [3]float64{a[0] + b[0], a[1] + b[1], a[2] + b[2]}
}

// mix returns the colour halfway between a and b.
func mix(a, b typeset.Color) typeset.Color {
	return typeset.Color{R: (a.R + b.R) / 2, G: (a.G + b.G) / 2, B: (a.B + b.B) / 2, A: (a.A + b.A) / 2}
}

// minSmoothWall is the width in points across the outline under which a
// wall along a curve is filled flat rather than shaded: a 96 pixels an
// inch pixel. The walls of glyphs fall under it, a shape's mostly not.
const minSmoothWall = 0.75

// wallSeam is the width in points of the stroke that closes the seams
// between an extrusion's walls: a quarter of a 96 pixels an inch pixel.
const wallSeam = 0.2

// outlineLoops returns the closed subpaths of the filled paths, in the
// shape's space through p, curves cut into [solidCurveSteps] chords, at
// most [MaxSolidEdges] edges in all: false when the cap cut them.
func outlineLoops(paths []Path, p *projector) ([]loop, bool) {
	var out []loop
	edges := 0
	var cur loop
	var at typeset.Point
	flush := func() {
		if len(cur.pts) >= 3 {
			out = append(out, cur)
		}
		cur = loop{}
	}
	whole := true
	add := func(pt typeset.Point, corner bool) bool {
		if edges >= MaxSolidEdges {
			whole = false
			return false
		}
		if !numeric.Finite(pt.X) || !numeric.Finite(pt.Y) {
			return false
		}
		x, y := p.local(pt.X, pt.Y)
		q := typeset.Point{X: x, Y: y}
		if n := len(cur.pts); n > 0 && cur.pts[n-1] == q {
			cur.corners[n-1] = cur.corners[n-1] || corner
			return true
		}
		cur.pts = append(cur.pts, q)
		cur.corners = append(cur.corners, corner)
		edges++
		return true
	}
	for _, path := range paths {
		if !path.Fill {
			continue
		}
		for _, op := range path.Ops {
			ok := true
			switch op.Kind {
			case typeset.MoveTo:
				flush()
				at = op.P[0]
				ok = add(at, true)
			case typeset.LineTo:
				at = op.P[0]
				ok = add(at, true)
			case typeset.CurveTo:
				p0 := at
				for k := 1; k <= solidCurveSteps; k++ {
					if !add(cubicAt(p0, op.P[0], op.P[1], op.P[2], float64(k)/solidCurveSteps), k == solidCurveSteps) {
						ok = false
						break
					}
				}
				at = op.P[2]
			case typeset.ClosePath:
				if n := len(cur.pts); n > 1 && cur.pts[n-1] == cur.pts[0] {
					cur.pts, cur.corners = cur.pts[:n-1], cur.corners[:n-1]
				}
				flush()
			}
			if !ok {
				flush()
				return out, whole
			}
		}
		flush()
	}
	return out, whole
}

// outward returns 1 when the right-hand normal (ey, -ex) of an edge of
// loops[i] points out of the filled area, -1 when it points in: the area
// lies inside a loop that winds clockwise on the page and is not a hole
// (inside an even number of the others, the outline's even-odd rule).
func outward(loops []loop, i int) float64 {
	pts := loops[i].pts
	area := 0.0
	for k := range pts {
		a, b := pts[k], pts[(k+1)%len(pts)]
		area += float64(a.X*b.Y) - float64(b.X*a.Y)
	}
	sign := 1.0
	if area < 0 {
		sign = -1
	}
	holes := 0
	for j := range loops {
		if j != i && contains(loops[j].pts, pts[0]) {
			holes++
		}
	}
	if holes%2 == 1 {
		sign = -sign
	}
	return sign
}

// contains reports whether pt lies inside the polygon pts by the
// even-odd rule.
func contains(pts []typeset.Point, pt typeset.Point) bool {
	in := false
	for k := range pts {
		a, b := pts[k], pts[(k+1)%len(pts)]
		if (a.Y > pt.Y) != (b.Y > pt.Y) {
			x := a.X + float64((pt.Y-a.Y)*(b.X-a.X))/(b.Y-a.Y)
			if pt.X < x {
				in = !in
			}
		}
	}
	return in
}

// wireEdges returns the edges of an extrusion's faces: the front and back
// outlines, and a line between them at each corner of the outline.
func wireEdges(loops []loop, project func(typeset.Point, float64) (typeset.Point, float64), z0, z1 float64) []typeset.PathOp {
	var ops []typeset.PathOp
	for _, lp := range loops {
		for _, z := range [2]float64{z0, z1} {
			for i, pt := range lp.pts {
				q, _ := project(pt, z)
				kind := typeset.LineTo
				if i == 0 {
					kind = typeset.MoveTo
				}
				ops = append(ops, typeset.PathOp{Kind: kind, P: [3]typeset.Point{q}})
			}
			ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
		}
		for i, pt := range lp.pts {
			if !lp.corners[i] {
				continue
			}
			a, _ := project(pt, z0)
			b, _ := project(pt, z1)
			ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{a}}, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{b}})
		}
	}
	return ops
}
