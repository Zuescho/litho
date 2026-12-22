package svg

import (
	"math"
	"sort"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxTextPathPoints caps the points the path of one textPath is flattened
// into. Anti-DoS guard, not spec-mandated: a curve becomes at most 32
// points, and a path text follows holds a few dozen segments.
const maxTextPathPoints = 50_000

// textPath is the path a run of characters is set along (SVG 2, 11.8):
// the path flattened into segments, in the user space of the text
// element, the distance along it the run starts at and the anchor that
// places the run there.
type textPath struct {
	segs   []pathSegment
	length float64
	start  float64
	anchor anchor
	// shift is the distance the anchor moves the run by along the path,
	// set once the run is shaped.
	shift float64
}

// pathSegment is one straight piece of a flattened path, from a to b,
// starting at distance at along the path.
type pathSegment struct {
	a, b typeset.Point
	at   float64
	len  float64
}

// resolveTextPath returns the path the textPath element n, styled st,
// names by its href, nil when it names no path element (SVG 2, 11.8.1:
// Chromium follows path elements alone, and so does litho). The path's own
// transform applies, and its pathLength scales startOffset.
func (r *renderer) resolveTextPath(n *html.Node, st *style) *textPath {
	id, ok := strings.CutPrefix(strings.TrimSpace(href(n)), "#")
	if !ok {
		r.hrefOutside(n, warn.Omitted, "a textPath element was left out: the document it references is not loaded")
		return nil
	}
	el := r.d.ids[id]
	if el == nil || el.Data != "path" {
		return nil
	}
	ops := r.geometry(el, r.d.styleOf(el, 0))
	if t, ok := attrOK(el, "transform"); ok {
		if m, good := parseTransform(t); good {
			ops = transformOps(ops, m)
		}
	}
	tp := &textPath{anchor: st.anchor}
	tp.flatten(ops)
	if !numeric.PositiveFinite(tp.length) {
		return nil
	}
	if v, ok := attrOK(n, "startOffset"); ok {
		if l, good := parseLength(v); good {
			if l.u == unitPercent {
				tp.start = float64(l.v/100) * tp.length
			} else {
				tp.start = l.resolve(r.lc(st), axisX)
				if pl, good := parseNumberList(attrOf(el, "pathLength"), 1); good && len(pl) == 1 && numeric.Positive(pl[0]) {
					tp.start *= tp.length / pl[0]
				}
			}
		}
	}
	if !numeric.Finite(tp.start) {
		// An offset past a float's range, or a pathLength so small that
		// it scales none, sets the text from the path's start, as an
		// invalid startOffset does (SVG 2, 11.8.1).
		tp.start = 0
	}
	return tp
}

// flatten turns ops into straight segments, until [maxTextPathPoints].
func (tp *textPath) flatten(ops []typeset.PathOp) {
	straighten(ops, func(a, b typeset.Point, l float64) {
		if len(tp.segs) < maxTextPathPoints {
			tp.segs = append(tp.segs, pathSegment{a: a, b: b, at: tp.length, len: l})
			tp.length += l
		}
	})
}

// pathLength returns the length of ops, its subpaths' together.
func pathLength(ops []typeset.PathOp) float64 {
	sum := 0.0
	straighten(ops, func(_, _ typeset.Point, l float64) { sum += l })
	return sum
}

// straighten calls add with each straight segment of ops and its length,
// zero ones left out: a cubic makes at most 32, by its control polygon's
// length.
func straighten(ops []typeset.PathOp, add func(a, b typeset.Point, l float64)) {
	var cur, start typeset.Point
	to := func(b typeset.Point) {
		if l := detmath.Hypot(b.X-cur.X, b.Y-cur.Y); l > 0 {
			add(cur, b, l)
		}
		cur = b
	}
	for _, op := range ops {
		switch op.Kind {
		case typeset.MoveTo:
			cur, start = op.P[0], op.P[0]
		case typeset.LineTo:
			to(op.P[0])
		case typeset.CurveTo:
			p0 := cur
			poly := detmath.Hypot(op.P[0].X-p0.X, op.P[0].Y-p0.Y) + detmath.Hypot(op.P[1].X-op.P[0].X, op.P[1].Y-op.P[0].Y) + detmath.Hypot(op.P[2].X-op.P[1].X, op.P[2].Y-op.P[1].Y)
			n := numeric.ClampInt(math.Ceil(poly/2), 4, 32)
			for i := 1; i <= n; i++ {
				t := float64(i) / float64(n)
				u := 1 - t
				b0, b1, b2, b3 := float64(u*u)*u, 3*float64(u*u)*t, 3*float64(u*t)*t, float64(t*t)*t
				to(typeset.Point{
					X: float64(b0*p0.X) + float64(b1*op.P[0].X) + float64(b2*op.P[1].X) + float64(b3*op.P[2].X),
					Y: float64(b0*p0.Y) + float64(b1*op.P[0].Y) + float64(b2*op.P[1].Y) + float64(b3*op.P[2].Y),
				})
			}
		case typeset.ClosePath:
			to(start)
		}
	}
}

// at returns the point at distance d along the path and the direction of
// the path there, in radians; false off the path's ends.
func (tp *textPath) at(d float64) (typeset.Point, float64, bool) {
	if !(d >= 0 && d <= tp.length) || len(tp.segs) == 0 {
		return typeset.Point{}, 0, false
	}
	i := sort.Search(len(tp.segs), func(i int) bool { return tp.segs[i].at+tp.segs[i].len >= d })
	if i == len(tp.segs) {
		i--
	}
	s := tp.segs[i]
	t := (d - s.at) / s.len
	p := typeset.Point{X: s.a.X + float64(t*(s.b.X-s.a.X)), Y: s.a.Y + float64(t*(s.b.Y-s.a.Y))}
	return p, detmath.Atan2(s.b.Y-s.a.Y, s.b.X-s.a.X), true
}

// pathGlyph is one glyph of a piece set along a path: a run of the glyph
// alone, and the transform that puts it on the path.
type pathGlyph struct {
	run *typeset.Text
	m   typeset.Matrix
}

// pathGlyphs returns the glyphs of the piece p, which a path carries,
// each set upright on the path (SVG 2, 11.8.3): the midpoint of its
// advance at its distance along the path, turned to the path's direction
// there and moved off it by the piece's y. A glyph whose midpoint falls
// off the path is not drawn.
func pathGlyphs(p *piece) []pathGlyph {
	type pos struct {
		run *typeset.Text
		i   int
		x   float64
	}
	var all []pos
	for _, t := range p.runs {
		for i, g := range t.Glyphs {
			all = append(all, pos{run: t, i: i, x: t.Origin.X + g.X})
		}
	}
	var out []pathGlyph
	for k, g := range all {
		next := p.width
		if k+1 < len(all) {
			next = all[k+1].x
		}
		half := float64((next - g.x) / 2)
		pt, angle, ok := p.path.at(p.path.start + p.path.shift + p.x + g.x + half)
		if !ok {
			continue
		}
		run := *g.run
		run.Origin = typeset.Point{X: -half, Y: g.run.GlyphY(g.i) + g.run.Origin.Y}
		run.DropGlyphs()
		run.AppendGlyphs(g.run, g.i, g.i+1)
		run.Glyphs[0].X = 0
		run.SetGlyphY(0, 0)
		cos, sin := detmath.Cos(angle), detmath.Sin(angle)
		m := mul(mul(translate(pt.X, pt.Y), typeset.Matrix{A: cos, B: sin, C: -sin, D: cos}), translate(0, p.y))
		out = append(out, pathGlyph{run: &run, m: m})
	}
	return out
}
