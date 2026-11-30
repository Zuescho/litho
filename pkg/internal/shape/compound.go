package shape

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Compound is a compound line: one line or several parallel bands across
// the line's width (ECMA-376 Part 1, 20.1.10.15 ST_CompoundLine).
type Compound uint8

// The compound lines; the zero value is a single line.
const (
	CompoundSingle Compound = iota
	// CompoundDouble is two equal lines (dbl).
	CompoundDouble
	// CompoundThickThin is a thick line on the left of the path's
	// direction, a thin one on its right (thickThin).
	CompoundThickThin
	// CompoundThinThick is a thin line on the left, a thick one on the
	// right (thinThick).
	CompoundThinThick
	// CompoundTriple is a thin line, a thick one and a thin one (tri).
	CompoundTriple
)

// ParseCompound returns the compound line of an ST_CompoundLine value
// (20.1.10.15), single for "sng" and an unknown value.
func ParseCompound(v string) Compound {
	switch v {
	case "dbl":
		return CompoundDouble
	case "thickThin":
		return CompoundThickThin
	case "thinThick":
		return CompoundThinThick
	case "tri":
		return CompoundTriple
	}
	return CompoundSingle
}

// Bands returns the bands of c across a line of width 1, each the span of
// signed offsets from the path it covers, the left of the path's direction
// positive (outside a clockwise outline, y down): dbl one third, a third's
// gap, one third; thickThin three fifths on the left, a fifth's gap, a
// fifth on the right, thinThick the same mirrored; tri a sixth, a sixth's
// gap, a third, a sixth's gap, a sixth. It returns nil for a single line.
//
// # Corpus evidence
//
//   - litho/pptx: line-styles prints in PowerPoint rectangles of 12 pt
//     lines whose left and right edges, at 600 dpi, cross bands of 3.96,
//     4.08 and 3.96 pt (dbl), 7.2, 2.4 and 2.4 pt with the thick band
//     outside (thickThin) and inside (thinThick), and 1.92, 2.16, 3.84,
//     2.16 and 1.92 pt (tri), each line losing about 0.04 pt to the
//     threshold on either side.
func (c Compound) Bands() [][2]float64 {
	switch c {
	case CompoundDouble:
		return [][2]float64{{1.0 / 6, 0.5}, {-0.5, -1.0 / 6}}
	case CompoundThickThin:
		return [][2]float64{{-0.1, 0.5}, {-0.5, -0.3}}
	case CompoundThinThick:
		return [][2]float64{{0.3, 0.5}, {-0.5, 0.1}}
	case CompoundTriple:
		return [][2]float64{{1.0 / 3, 0.5}, {-1.0 / 6, 1.0 / 6}, {-0.5, -1.0 / 3}}
	case CompoundSingle:
	}
	return nil
}

// maxCompoundPoints caps the points one compound line is flattened into.
// Anti-DoS guard, not spec-mandated: a preset outline flattens into a few
// hundred points; past the cap the line is drawn single.
const maxCompoundPoints = 1 << 14

// compoundSteps is the number of segments a cubic of a compound line is
// flattened into: under a point's error for any curve a slide holds.
const compoundSteps = 24

// compoundMiter caps how far a band's corner reaches from its path point,
// in band widths, past which the corner is cut square: the miter limit
// of a stroke ([typeset.MiterJoin] at PDF's default 10, halved).
const compoundMiter = 5

// CompoundBands returns what draws the line l along ops as the bands of
// its compound line ([Compound.Bands]): a solid line's band the strip
// between two offsets of the path, flattened, with mitred corners and
// flat ends, filled in l's colour by the even-odd rule, so a closed
// subpath's band is a ring; a dashed line's band its middle offset
// stroked at the band's width with l's dash, flat caps and mitred joins.
// It returns nil for a single line, a line of no width, or an outline
// past [maxCompoundPoints], which the caller strokes single.
//
// # Corpus evidence
//
//   - probe, pptx: a dashed dbl rectangle prints in PowerPoint as two
//     dashed bands, a third of the width each, their dashes side by side.
func CompoundBands(ops []typeset.PathOp, l Line) []typeset.Fragment {
	bands := l.Compound.Bands()
	if bands == nil || !numeric.PositiveFinite(l.Width) {
		return nil
	}
	subs, ok := flattenSubpaths(ops)
	if !ok {
		return nil
	}
	out := make([]typeset.Fragment, 0, len(bands))
	for _, b := range bands {
		lo, hi := float64(b[0]*l.Width), float64(b[1]*l.Width)
		if len(l.Dash) > 0 {
			var mid []typeset.PathOp
			for _, s := range subs {
				mid = appendOffset(mid, s, float64((lo+hi)/2), l.Width)
			}
			if len(mid) > 0 {
				out = append(out, &typeset.Path{Ops: mid, Stroke: &typeset.Stroke{
					Color: l.Color, Width: hi - lo, Cap: typeset.ButtCap, Join: typeset.MiterJoin, Dash: l.Dash,
				}})
			}
			continue
		}
		var strip []typeset.PathOp
		for _, s := range subs {
			strip = appendStrip(strip, s, lo, hi, l.Width)
		}
		if len(strip) > 0 {
			out = append(out, &typeset.Path{Ops: strip, Fill: &typeset.Fill{Color: l.Color, Rule: typeset.EvenOdd}})
		}
	}
	return out
}

// appendOffset appends to ops the polyline s moved d to the left of its
// direction, closed when s is.
func appendOffset(ops []typeset.PathOp, s polyline, d, width float64) []typeset.PathOp {
	if len(s.pts) < 2 {
		return ops
	}
	pts, ok := offsetPolyline(s, d, width)
	if !ok {
		return ops
	}
	for i, p := range pts {
		k := typeset.LineTo
		if i == 0 {
			k = typeset.MoveTo
		}
		ops = append(ops, typeset.PathOp{Kind: k, P: [3]typeset.Point{p}})
	}
	if s.closed {
		ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	}
	return ops
}

// polyline is a flattened subpath: its points, and whether it closes.
type polyline struct {
	pts    []typeset.Point
	closed bool
}

// flattenSubpaths returns ops flattened into polylines, repeated points
// dropped; false past [maxCompoundPoints].
func flattenSubpaths(ops []typeset.PathOp) ([]polyline, bool) {
	var subs []polyline
	var cur *polyline
	n := 0
	add := func(p typeset.Point) bool {
		if cur == nil {
			subs = append(subs, polyline{})
			cur = &subs[len(subs)-1]
		}
		if k := len(cur.pts); k > 0 && cur.pts[k-1] == p {
			return true
		}
		n++
		if n > maxCompoundPoints {
			return false
		}
		cur.pts = append(cur.pts, p)
		return true
	}
	for _, op := range ops {
		switch op.Kind {
		case typeset.MoveTo:
			subs = append(subs, polyline{})
			cur = &subs[len(subs)-1]
			if !add(op.P[0]) {
				return nil, false
			}
		case typeset.LineTo:
			if !add(op.P[0]) {
				return nil, false
			}
		case typeset.CurveTo:
			if cur == nil || len(cur.pts) == 0 {
				continue
			}
			p0 := cur.pts[len(cur.pts)-1]
			for i := 1; i <= compoundSteps; i++ {
				if !add(cubicAt(p0, op.P[0], op.P[1], op.P[2], float64(i)/compoundSteps)) {
					return nil, false
				}
			}
		case typeset.ClosePath:
			if cur != nil {
				if k := len(cur.pts); k > 1 && cur.pts[0] == cur.pts[k-1] {
					cur.pts = cur.pts[:k-1]
				}
				cur.closed = true
				cur = nil
			}
		}
	}
	return subs, true
}

// appendStrip appends to ops the strip of s between the offsets lo and hi
// (left of the direction positive), width the line's width bounding a
// corner's reach: for a closed polyline the two offset rings, for an open
// one the outline of the strip with flat ends.
func appendStrip(ops []typeset.PathOp, s polyline, lo, hi, width float64) []typeset.PathOp {
	if len(s.pts) < 2 {
		return ops
	}
	a, okA := offsetPolyline(s, lo, width)
	b, okB := offsetPolyline(s, hi, width)
	if !okA || !okB {
		return ops
	}
	if s.closed {
		ops = appendPolygon(ops, a)
		return appendPolygon(ops, b)
	}
	ring := make([]typeset.Point, 0, len(a)+len(b))
	ring = append(ring, b...)
	for i := len(a) - 1; i >= 0; i-- {
		ring = append(ring, a[i])
	}
	return appendPolygon(ops, ring)
}

// appendPolygon appends the closed polygon pts to ops.
func appendPolygon(ops []typeset.PathOp, pts []typeset.Point) []typeset.PathOp {
	for i, p := range pts {
		k := typeset.LineTo
		if i == 0 {
			k = typeset.MoveTo
		}
		ops = append(ops, typeset.PathOp{Kind: k, P: [3]typeset.Point{p}})
	}
	return append(ops, typeset.PathOp{Kind: typeset.ClosePath})
}

// offsetPolyline returns s moved d to the left of its direction, each
// corner the meeting of its two moved sides, cut square where that lies
// past [compoundMiter] times width; false when a side has no direction.
func offsetPolyline(s polyline, d, width float64) ([]typeset.Point, bool) {
	n := len(s.pts)
	normal := func(i, j int) (typeset.Point, bool) {
		dx, dy := s.pts[j].X-s.pts[i].X, s.pts[j].Y-s.pts[i].Y
		l := detmath.Hypot(dx, dy)
		if !numeric.PositiveFinite(l) {
			return typeset.Point{}, false
		}
		// The left of (dx, dy) with y down is (dy, -dx).
		return typeset.Point{X: dy / l, Y: -dx / l}, true
	}
	out := make([]typeset.Point, 0, n+2)
	limit := compoundMiter * width
	for i := range n {
		prev, next := i-1, i+1
		if s.closed {
			prev, next = (i+n-1)%n, (i+1)%n
		}
		var nIn, nOut typeset.Point
		var okIn, okOut bool
		if prev >= 0 {
			nIn, okIn = normal(prev, i)
		}
		if next < n {
			nOut, okOut = normal(i, next)
		}
		p := s.pts[i]
		switch {
		case okIn && okOut:
			mx, my := nIn.X+nOut.X, nIn.Y+nOut.Y
			dot := float64(mx*nOut.X) + float64(my*nOut.Y)
			if dot > 1e-9 {
				k := d / dot
				if math.Abs(float64(k*detmath.Hypot(mx, my))) <= limit {
					out = append(out, typeset.Point{X: p.X + float64(k*mx), Y: p.Y + float64(k*my)})
					continue
				}
			}
			out = append(out,
				typeset.Point{X: p.X + float64(d*nIn.X), Y: p.Y + float64(d*nIn.Y)},
				typeset.Point{X: p.X + float64(d*nOut.X), Y: p.Y + float64(d*nOut.Y)})
		case okIn:
			out = append(out, typeset.Point{X: p.X + float64(d*nIn.X), Y: p.Y + float64(d*nIn.Y)})
		case okOut:
			out = append(out, typeset.Point{X: p.X + float64(d*nOut.X), Y: p.Y + float64(d*nOut.Y)})
		default:
			return nil, false
		}
	}
	return out, true
}
