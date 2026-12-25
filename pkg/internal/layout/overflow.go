package layout

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// flowOverflow returns, for each of ids whose first box is laid out, how far
// the content in flow in that box passes its border box above and below, for
// [Result.FlowOverflow].
func flowOverflow(rb *box, ids []string) map[string][2]float64 {
	out := make(map[string][2]float64, len(ids))
	var walk func(*box)
	walk = func(b *box) {
		if b.laidOut && slices.Contains(ids, b.id) {
			if _, ok := out[b.id]; !ok {
				top, bottom := flowSides(b, b.x, b.y, b.borderW(), b.borderH())
				lo, hi := flowSpan(b, top, bottom)
				out[b.id] = [2]float64{top - lo, hi - bottom}
			}
		}
		for _, k := range b.kids {
			walk(k)
		}
	}
	walk(rb)
	return out
}

// flowSpan returns the top and the bottom, in the document's flow, of what is
// in flow in b: lo and hi moved to hold the lines, the floats and the boxes of
// its content with their margins. An absolutely positioned or fixed box takes no room
// in the flow (CSS 2.1, 9.3.1) and is left out with what it holds, and so is
// what a box clips.
func flowSpan(b *box, lo, hi float64) (float64, float64) {
	if _, turned := frameTurn(b); !turned {
		for _, l := range b.lines {
			t, u := flowSides(b, l.x, l.y, 0, l.h)
			lo, hi = min(lo, t), max(hi, u)
		}
	}
	for _, k := range b.kids {
		if k.abs || k.fixed {
			continue
		}
		if k.laidOut && k.kind != kindInline && k.kind != kindText && k.kind != kindBreak {
			mt, mb := max(k.m[css.Top], 0), max(k.m[css.Bottom], 0)
			t, u := flowSides(k, k.x, k.y-mt, k.borderW(), mt+k.borderH()+mb)
			lo, hi = min(lo, t), max(hi, u)
		}
		if !clipsContent(k) {
			lo, hi = flowSpan(k, lo, hi)
		}
	}
	return lo, hi
}

// flowSides returns the top and the bottom, in the document's flow, of the
// rectangle x, y, w, h of the coordinates b is laid out in.
func flowSides(b *box, x, y, w, h float64) (float64, float64) {
	m, turned := frameTurn(b)
	if !turned {
		_, top := toFlow(b, x, y)
		return top, top + h
	}
	_, p := applyPoint(m, x, y)
	_, q := applyPoint(m, x+w, y+h)
	return min(p, q), max(p, q)
}
