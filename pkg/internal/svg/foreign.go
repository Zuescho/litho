package svg

import (
	"fmt"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// foreign draws a foreignObject element n, styled st (SVG 2, 5.9): its
// content, which [Options.Foreign] lays out in a box at x and y of width
// by height, both 0 by default, which disables it, under the element's
// transform, opacity, clip, mask and filter, and clipped to the box unless
// its overflow is visible (SVG 2, the user agent style sheet).
func (r *renderer) foreign(n *html.Node, st *style, s sink) {
	x := r.length(n, "x", st, axisX, 0)
	y := r.length(n, "y", st, axisY, 0)
	w := r.length(n, "width", st, axisX, 0)
	h := r.length(n, "height", st, axisY, 0)
	if !numeric.Positive(w) || !numeric.Positive(h) || !st.visible {
		return
	}
	box := bbox{x0: x, y0: y, x1: x + w, y1: y + h, ok: true}
	r.mark(s, box, nil)
	inner, done := r.open(s, n, st, &box)
	defer done()
	if inner.alpha <= 0 {
		return
	}
	var clip *typeset.Path
	if !st.overflowOK {
		clip = &typeset.Path{Ops: rectOps(0, 0, float64(w*ptPerPx), float64(h*ptPerPx)), Fill: &typeset.Fill{}}
	}
	// The content's group is one more level of the drawing's nesting,
	// which it must leave room for; past the cap, opacity folded into
	// colours the laid out content does not take.
	room := maxGroupNesting - inner.nest - 1
	if room < 0 || inner.alpha < 1 {
		r.d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a foreign object under opacity, clipping, masks and blending nested deeper than %d levels was left out", maxGroupNesting-1))
		return
	}
	frags, links := r.d.opts.Foreign(r.ctx, n, w*ptPerPx, h*ptPerPx, room)
	r.foreignLinks(inner, links, x, y, w, h, clip != nil)
	if len(frags) == 0 {
		return
	}
	m := mul(mul(inner.pending, translate(x, y)), scale(1/ptPerPx, 1/ptPerPx))
	r.emitGroup(inner, &typeset.Group{Transform: m, Clip: clip, Opacity: 1, Content: frags}, 1+leaves(frags, maxFragments))
}

// emitGroup adds the group g, in the coordinates of the sink's container,
// to the sink, counted as n fragments: the group and what it holds, which
// each instance of a marker, use or pattern cell repeats.
func (r *renderer) emitGroup(s sink, g *typeset.Group, n int) {
	if r.frags+n > maxFragments {
		r.d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the drawing produced more than %d fragments; the rest were left out", maxFragments))
		r.full = true
		return
	}
	r.frags += n
	s.c.out = append(s.c.out, g)
	s.c.last = nil
}

// leaves returns the fragments frags holds at every depth, counted up to
// limit.
func leaves(frags []typeset.Fragment, limit int) int {
	n := 0
	for _, f := range frags {
		if n >= limit {
			break
		}
		n++
		if g, ok := f.(*typeset.Group); ok {
			n += leaves(g.Content, limit-n)
		}
	}
	return n
}
