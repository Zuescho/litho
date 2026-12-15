package metafile

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// pt is a point in logical or device units.
type pt = typeset.Point

// then returns the transform that applies m, then n: GDI's row-vector
// product m·n ([MS-EMF] 2.2.28, XForm). Each product is rounded before
// it is summed, so the result does not depend on the machine.
func then(m, n typeset.Matrix) typeset.Matrix {
	return typeset.Matrix{
		A: float64(m.A*n.A) + float64(m.B*n.C),
		B: float64(m.A*n.B) + float64(m.B*n.D),
		C: float64(m.C*n.A) + float64(m.D*n.C),
		D: float64(m.C*n.B) + float64(m.D*n.D),
		E: float64(m.E*n.A) + float64(m.F*n.C) + n.E,
		F: float64(m.E*n.B) + float64(m.F*n.D) + n.F,
	}
}

// apply maps p through m.
func apply(m typeset.Matrix, p pt) pt {
	return pt{
		X: float64(m.A*p.X) + float64(m.C*p.Y) + m.E,
		Y: float64(m.B*p.X) + float64(m.D*p.Y) + m.F,
	}
}

// vec maps the vector v through the linear part of m.
func vec(m typeset.Matrix, v pt) pt {
	return pt{X: float64(m.A*v.X) + float64(m.C*v.Y), Y: float64(m.B*v.X) + float64(m.D*v.Y)}
}

// det returns the determinant of the linear part of m.
func det(m typeset.Matrix) float64 { return float64(m.A*m.D) - float64(m.B*m.C) }

// meanScale returns the factor m scales lengths by on average, the square
// root of its area scale: a pen's width in logical units maps to device
// units by it.
func meanScale(m typeset.Matrix) float64 { return math.Sqrt(math.Abs(det(m))) }

// length returns the length of v.
func length(v pt) float64 { return detmath.Hypot(v.X, v.Y) }

// boundedMatrix reports whether every entry of m is finite and at most
// limit in magnitude.
func boundedMatrix(m typeset.Matrix, limit float64) bool {
	for _, v := range [6]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
		if !(math.Abs(v) <= limit) {
			return false
		}
	}
	return true
}

// finiteMatrix reports whether every entry of m is finite.
func finiteMatrix(m typeset.Matrix) bool {
	for _, v := range [6]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// box is an axis-aligned rectangle by its edges.
type box struct {
	x0, y0, x1, y1 float64
}

// norm returns b with x0 <= x1 and y0 <= y1.
func (b box) norm() box {
	if b.x0 > b.x1 {
		b.x0, b.x1 = b.x1, b.x0
	}
	if b.y0 > b.y1 {
		b.y0, b.y1 = b.y1, b.y0
	}
	return b
}

func (b box) w() float64 { return b.x1 - b.x0 }
func (b box) h() float64 { return b.y1 - b.y0 }

// intersect returns the overlap of a and b, empty (zero width or height)
// when they do not overlap.
func intersect(a, b box) box {
	a, b = a.norm(), b.norm()
	r := box{max(a.x0, b.x0), max(a.y0, b.y0), min(a.x1, b.x1), min(a.y1, b.y1)}
	if r.x1 < r.x0 {
		r.x1 = r.x0
	}
	if r.y1 < r.y0 {
		r.y1 = r.y0
	}
	return r
}

// rectOps returns the closed path of b.
func rectOps(b box) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: b.x0, Y: b.y0}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: b.x1, Y: b.y0}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: b.x1, Y: b.y1}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: b.x0, Y: b.y1}}},
		{Kind: typeset.ClosePath},
	}
}

// arcSegments returns the cubic Bézier curves of the arc of the ellipse of
// centre c and radii rx, ry from parameter t0 by the signed sweep, the
// ellipse's point at t being (c.X + rx cos t, c.Y - ry sin t): a positive
// sweep turns counterclockwise as a y-down page shows it. Each curve spans
// at most a quarter turn, its control points at 4/3 tan(θ/4) of the radii.
// The ops start with a curve; the caller moves or draws to the start.
func arcSegments(c pt, rx, ry, t0, sweep float64) []typeset.PathOp {
	n := int(math.Ceil(math.Abs(sweep) / (math.Pi / 2))) // fits int: |sweep| is at most 2π, checked by the callers
	n = max(n, 1)
	d := sweep / float64(n)
	k := float64(4.0/3.0) * detmath.Tan(d/4)
	at := func(t float64) (pt, pt) {
		s, co := detmath.Sincos(t)
		p := pt{X: c.X + float64(rx*co), Y: c.Y - float64(ry*s)}
		tan := pt{X: -float64(rx * s), Y: -float64(ry * co)}
		return p, tan
	}
	ops := make([]typeset.PathOp, 0, n)
	t := t0
	p0, d0 := at(t)
	for range n {
		t1 := t + d
		p1, d1 := at(t1)
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{
			{X: p0.X + float64(k*d0.X), Y: p0.Y + float64(k*d0.Y)},
			{X: p1.X - float64(k*d1.X), Y: p1.Y - float64(k*d1.Y)},
			p1,
		}})
		t, p0, d0 = t1, p1, d1
	}
	return ops
}

// ellipsePoint returns the point of the arc parameter t of the ellipse of
// centre c and radii rx, ry, as [arcSegments] places it.
func ellipsePoint(c pt, rx, ry, t float64) pt {
	s, co := detmath.Sincos(t)
	return pt{X: c.X + float64(rx*co), Y: c.Y - float64(ry*s)}
}

// rayAngle returns the parameter of the point where the ray from the
// centre c of the ellipse of radii rx, ry through p meets it ([MS-EMF]
// 2.3.5.2 places the ends of an arc so).
func rayAngle(c pt, rx, ry float64, p pt) float64 {
	return detmath.Atan2(-float64((p.Y-c.Y)*rx), float64((p.X-c.X)*ry))
}
