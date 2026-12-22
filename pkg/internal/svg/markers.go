package svg

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxMarkers caps the marker instances one rendering draws. Anti-DoS
// guard, not spec-mandated: a chart marks a few thousand data points, and
// a path of many vertices would otherwise multiply its marker's content.
const maxMarkers = 20_000

// maxMarkerChain caps the markers drawn inside the content of another
// marker. Anti-DoS guard, not spec-mandated: a marker whose content is
// marked again is rare, and a marker reached again from its own content
// is a circular reference the renderer drops.
const maxMarkerChain = 4

// vertex is a place a marker is drawn at (SVG 2, 13.7.4): a point of the
// path and the direction, in radians, a marker of orient auto takes there.
type vertex struct {
	p     typeset.Point
	angle float64
}

// segDirs are the ends of one drawing segment and its directions there,
// zero for a segment of zero length.
type segDirs struct {
	from, to  typeset.Point
	din, dout typeset.Point
}

// subpath is a run of drawing segments from a moveto, closed or not;
// explicit reports one a moveto starts, whose first point is a vertex.
type subpath struct {
	start    typeset.Point
	segs     []segDirs
	closed   bool
	explicit bool
}

// markerVertices returns the vertices of the path ops whose segments are
// segs (SVG 2, 13.7.4): the first point of each subpath a moveto starts,
// then the end of each segment. A segment's direction is the tangent at
// its ends, a zero-length one taking the direction before it, else the
// one after it (SVG 2, 9.5.2). A vertex inside a subpath, and the first
// and last vertex of a closed one, takes the bisector of the directions
// into it and out of it; the ends of an open subpath take the one
// direction they have.
func markerVertices(ops []typeset.PathOp, segs []pathSeg) []vertex {
	var subs []subpath
	var cur, start typeset.Point
	begin := 0
	for _, sg := range segs {
		part := ops[begin:sg.end]
		begin = sg.end
		switch sg.kind {
		case segMove:
			if len(part) == 0 {
				continue
			}
			cur = part[len(part)-1].P[0]
			start = cur
			subs = append(subs, subpath{start: cur, explicit: true})
		case segDraw, segClose:
			if len(subs) == 0 {
				continue
			}
			if len(part) > 0 && part[0].Kind == typeset.MoveTo {
				// A segment after a closepath starts a subpath at the
				// same point, which is no vertex of its own.
				part = part[1:]
				subs = append(subs, subpath{start: start})
			}
			sp := &subs[len(subs)-1]
			if sp.closed {
				subs = append(subs, subpath{start: start})
				sp = &subs[len(subs)-1]
			}
			d := segDirs{from: cur}
			if sg.kind == segClose {
				d.to = start
				d.din = sub(start, cur)
				d.dout = d.din
				sp.closed = true
			} else {
				d.din, d.dout = opsDirs(cur, part)
				if len(part) > 0 {
					d.to = part[len(part)-1].P[pointsOf(part[len(part)-1].Kind)-1]
				} else {
					d.to = cur
				}
			}
			cur = d.to
			sp.segs = append(sp.segs, d)
		}
	}
	var out []vertex
	for i := range subs {
		sp := &subs[i]
		resolveDirs(sp.segs)
		n := len(sp.segs)
		if sp.explicit {
			switch {
			case n == 0:
				out = append(out, vertex{p: sp.start})
			case sp.closed:
				out = append(out, vertex{p: sp.start, angle: bisect(sp.segs[n-1].dout, sp.segs[0].din)})
			default:
				out = append(out, vertex{p: sp.start, angle: angleOf(sp.segs[0].din)})
			}
		}
		for j, d := range sp.segs {
			next := d.dout
			switch {
			case j+1 < n:
				next = sp.segs[j+1].din
			case sp.closed:
				next = sp.segs[0].din
			}
			out = append(out, vertex{p: d.to, angle: bisect(d.dout, next)})
		}
	}
	return out
}

// opsDirs returns the directions at the start and the end of the drawing
// operators part, which start at from: a cubic's tangent from its first
// control point that differs from the end (SVG 2, 9.5.2).
func opsDirs(from typeset.Point, part []typeset.PathOp) (din, dout typeset.Point) {
	p := from
	for _, op := range part {
		switch op.Kind {
		case typeset.LineTo:
			if v := sub(op.P[0], p); !zero(v) {
				if zero(din) {
					din = v
				}
				dout = v
			}
			p = op.P[0]
		case typeset.CurveTo:
			pts := [4]typeset.Point{p, op.P[0], op.P[1], op.P[2]}
			var a, b typeset.Point
			for k := 1; k < 4 && zero(a); k++ {
				a = sub(pts[k], pts[0])
			}
			for k := 2; k >= 0 && zero(b); k-- {
				b = sub(pts[3], pts[k])
			}
			if !zero(a) {
				if zero(din) {
					din = a
				}
				dout = b
			}
			p = op.P[2]
		case typeset.MoveTo, typeset.ClosePath:
		}
	}
	return din, dout
}

// resolveDirs gives each zero-length direction of segs the direction
// before it in the subpath, else the first after it (SVG 2, 9.5.2); a
// subpath with no direction at all points along the x axis.
func resolveDirs(segs []segDirs) {
	var prev typeset.Point
	for i := range segs {
		if zero(segs[i].din) {
			segs[i].din = prev
		}
		if zero(segs[i].dout) {
			segs[i].dout = segs[i].din
		}
		prev = segs[i].dout
	}
	var next typeset.Point
	for i := len(segs) - 1; i >= 0; i-- {
		if zero(segs[i].dout) {
			segs[i].dout = next
		}
		if zero(segs[i].din) {
			segs[i].din = segs[i].dout
		}
		next = segs[i].din
	}
}

func sub(a, b typeset.Point) typeset.Point { return typeset.Point{X: a.X - b.X, Y: a.Y - b.Y} }

func zero(v typeset.Point) bool { return v.X == 0 && v.Y == 0 }

// angleOf returns the direction of v in radians, 0 for a zero vector.
func angleOf(v typeset.Point) float64 {
	if zero(v) {
		return 0
	}
	return detmath.Atan2(v.Y, v.X)
}

// bisect returns the direction halfway between in and out, turning the
// short way (SVG 2, 13.7.3, orient auto).
func bisect(in, out typeset.Point) float64 {
	a, b := angleOf(in), angleOf(out)
	if math.Abs(b-a) > math.Pi {
		b -= math.Copysign(2*math.Pi, b-a)
	}
	return (a + b) / 2
}

// shapeVertices returns the vertices a marker of the shape n is drawn at:
// those of its path data for a path, of its points for a polyline and a
// polygon, and the two ends of a line. Other shapes have none (SVG 2,
// 13.7: markable elements).
func (r *renderer) shapeVertices(n *html.Node, ops []typeset.PathOp) []vertex {
	switch n.Data {
	case "path":
		var segs []pathSeg
		ops, _ = parsePathSegs(r.d.geometryOf(n, "d"), &segs)
		return markerVertices(ops, segs)
	case "line", "polyline", "polygon":
		segs := make([]pathSeg, len(ops))
		for i, op := range ops {
			segs[i] = pathSeg{end: i + 1, kind: segDraw}
			switch op.Kind {
			case typeset.MoveTo:
				segs[i].kind = segMove
			case typeset.ClosePath:
				segs[i].kind = segClose
			case typeset.LineTo, typeset.CurveTo:
			}
		}
		return markerVertices(ops, segs)
	}
	return nil
}

// markers draws the markers of the shape n, styled st, at its vertices
// (SVG 2, 13.7): marker-start at the first, marker-end at the last,
// marker-mid at every other, in that order.
func (r *renderer) markers(n *html.Node, st *style, s sink, ops []typeset.PathOp, depth int) {
	if st.markerBad != ([3]bool{}) {
		r.d.warn(warn.ContentUnsupported, warn.Omitted, "a marker outside the SVG drawing was left out: the document it references is not loaded")
	}
	if st.markerStart == "" && st.markerMid == "" && st.markerEnd == "" {
		return
	}
	vs := r.shapeVertices(n, ops)
	if len(vs) == 0 {
		return
	}
	sw := st.strokeWidth.resolve(r.lc(st), axisDiag)
	if st.markerStart != "" {
		r.marker(st.markerStart, vs[0], true, sw, s, depth)
	}
	if st.markerMid != "" {
		for _, v := range vs[1 : len(vs)-1] {
			if r.full {
				return
			}
			r.marker(st.markerMid, v, false, sw, s, depth)
		}
	}
	if st.markerEnd != "" {
		r.marker(st.markerEnd, vs[len(vs)-1], false, sw, s, depth)
	}
}

// marker draws one instance of the marker element of id at the vertex v
// (SVG 2, 13.7.2): its content in a viewport of markerWidth by
// markerHeight, in the stroke width of the shape for markerUnits
// strokeWidth, its viewBox mapped onto the viewport, refX and refY on the
// vertex, turned by orient, and clipped to the viewport unless its
// overflow is visible. The content is styled from the marker's own
// ancestors, not from the shape. start reports the first vertex, which
// auto-start-reverse turns round.
func (r *renderer) marker(id string, v vertex, start bool, sw float64, s sink, depth int) {
	me := r.d.ids[id]
	if me == nil || me.Data != "marker" || r.marking[me] {
		return
	}
	if r.markerCount >= maxMarkers || len(r.marking) >= maxMarkerChain {
		r.d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("markers past %d, or nested deeper than %d, were left out", maxMarkers, maxMarkerChain))
		return
	}
	r.markerCount++
	ms := r.d.styleOf(me, 0)
	lc := r.lc(ms)
	size := func(key string) float64 {
		l, ok := parseLength(attrOf(me, key))
		if !ok {
			return 3
		}
		return l.resolve(lc, axisX)
	}
	mw, mh := size("markerWidth"), size("markerHeight")
	if !numeric.Positive(mw) || !numeric.Positive(mh) {
		// A zero width or height disables the marker (SVG 2, 13.7.2).
		return
	}
	k := 1.0
	if attrOf(me, "markerUnits") != "userSpaceOnUse" {
		k = sw
	}
	if !numeric.Positive(k) {
		return
	}
	vbT := identity
	vb := parseViewBox(attrOf(me, "viewBox"))
	if vb.ok {
		m, ok := viewBoxTransform(vb, parseAspect(attrOf(me, "preserveAspectRatio")), mw, mh)
		if !ok {
			return
		}
		vbT = m
	}
	ref := apply(vbT, typeset.Point{X: markerRef(attrOf(me, "refX"), vb.ok, vb.x, vb.w, mw, lc, axisX), Y: markerRef(attrOf(me, "refY"), vb.ok, vb.y, vb.h, mh, lc, axisY)})
	angle, ok := markerOrient(attrOf(me, "orient"), v.angle, start)
	if !ok {
		angle = 0
	}
	cos, sin := detmath.Cos(angle), detmath.Sin(angle)
	place := mul(mul(translate(v.p.X, v.p.Y), typeset.Matrix{A: cos, B: sin, C: -sin, D: cos}), mul(scale(k, k), translate(-ref.X, -ref.Y)))
	inner := s.with(place)
	done := func() {}
	if !ms.overflowOK {
		clip := &typeset.Path{Ops: rectOps(0, 0, mw, mh), Fill: &typeset.Fill{}}
		inner, done = r.openGroup(inner, 1, clip, effects{})
	}
	if r.marking == nil {
		r.marking = map[*html.Node]bool{}
	}
	r.marking[me] = true
	ovw, ovh := r.vw, r.vh
	if vb.ok {
		r.vw, r.vh = vb.w, vb.h
	} else {
		r.vw, r.vh = mw, mh
	}
	r.children(me, ms, inner.with(vbT), depth)
	r.vw, r.vh = ovw, ovh
	delete(r.marking, me)
	done()
}

// markerRef reads refX or refY (SVG 2, 13.7.2): a length or a number in
// the marker's content coordinates, or left, center and right (top,
// center and bottom) for the edges and the middle of its viewBox, else of
// its viewport of size extent. An absent or invalid value is 0.
func markerRef(v string, hasVB bool, vbStart, vbSize, extent float64, lc lengthCtx, a axis) float64 {
	o, w := 0.0, extent
	if hasVB {
		o, w = vbStart, vbSize
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "left", "top":
		return o
	case "center":
		return o + float64(w/2)
	case "right", "bottom":
		return o + w
	}
	l, ok := parseLength(v)
	if !ok {
		return 0
	}
	return l.resolve(lc, a)
}

// markerOrient reads orient (SVG 2, 13.7.2): auto, the direction of the
// path at the vertex; auto-start-reverse, the same turned round at the
// first vertex; or an angle in degrees, or with a deg, grad, rad or turn
// unit. It returns the angle in radians and reports a valid value; an
// absent one is 0.
func markerOrient(v string, auto float64, start bool) (float64, bool) {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "":
		return 0, true
	case "auto":
		return auto, true
	case "auto-start-reverse":
		if start {
			return auto + math.Pi, true
		}
		return auto, true
	}
	unit := 1.0
	lower := strings.ToLower(v)
	for _, u := range []struct {
		suffix string
		k      float64
	}{{"deg", 1}, {"grad", 0.9}, {"rad", 180 / math.Pi}, {"turn", 360}} {
		if strings.HasSuffix(lower, u.suffix) {
			v, unit = v[:len(v)-len(u.suffix)], u.k
			break
		}
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || !numeric.Finite(f) {
		return 0, false
	}
	// A finite angle can pass the range of a float once in degrees: it
	// turns the marker by no angle, as an invalid one does.
	deg := math.Mod(f*unit, 360)
	if !numeric.Finite(deg) {
		return 0, false
	}
	return deg * math.Pi / 180, true
}
