package layout

import (
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// extents returns, for every node with an ID whose first box is a laid out
// block-level, inline-block or replaced box landing on one of the n pages,
// its border box less its padding on the page its top lands on, for
// [Result.Extents], and the slack of those whose content ends with a
// line, for [Result.TrailingSlack].
func (e *engine) extents(rb *box, n int) (map[string]typeset.Rect, map[string]float64) {
	out := map[string]typeset.Rect{}
	var slack map[string]float64
	var walk func(*box)
	walk = func(b *box) {
		if b.id != "" && b.laidOut && b.kind != kindInline && b.kind != kindText && b.kind != kindBreak {
			if _, ok := out[b.id]; !ok {
				x, y := toFlow(b, b.x, b.y)
				d := e.flowDest(clamp(x), max(clamp(y), 0))
				if d.Page <= n {
					r := typeset.Rect{
						X: d.X + b.pd[css.Left], Y: d.Y + b.pd[css.Top],
						Width:  max(b.borderW()-b.pd[css.Left]-b.pd[css.Right], 0),
						Height: max(b.borderH()-b.pd[css.Top]-b.pd[css.Bottom], 0),
					}
					if turn := e.pageTurn(d.Page - 1); turn != css.HorizontalTB {
						r = turnRect(e.box(d.Page-1), turn, r)
					}
					out[b.id] = r
					if sl := trailingSlack(b); sl > 0 {
						if slack == nil {
							slack = map[string]float64{}
						}
						slack[b.id] = sl
					}
				}
			}
		}
		for _, k := range b.kids {
			walk(k)
		}
	}
	walk(rb)
	return out, slack
}

// trailingSlack returns the slack of the last line box in flow inside b
// when nothing follows it in b's content box ([trailingLine]).
func trailingSlack(b *box) float64 {
	l, _ := trailingLine(b, false)
	if l == nil {
		return 0
	}
	return min(l.slack, l.h)
}

// trailingLine returns the last line box in flow inside b and the block
// container holding it when nothing follows the line in b's content box:
// the line's bottom is the content box's, through last children whose
// bottom border edge is their parent's content bottom and who have no
// bottom border or padding; nil otherwise. With margins set, a last
// child's own bottom margin may lie between its border edge and its
// parent's content bottom.
func trailingLine(b *box, margins bool) (*lineBox, *box) {
	for b != nil {
		bottom := b.contentY() + b.h
		if len(b.lines) > 0 {
			l := b.lines[len(b.lines)-1]
			if math.Abs(l.y+l.h-bottom) > slackEps {
				return nil, nil
			}
			return l, b
		}
		var last *box
		for _, k := range slices.Backward(b.kids) {
			if k.inline || k.float != css.FloatNone || k.abs || !k.laidOut {
				continue
			}
			last = k
			break
		}
		if last == nil || last.kind != kindBlock || last.mc != nil || last.flex != nil || last.grid != nil ||
			last.bd[css.Bottom] > 0 || last.pd[css.Bottom] > 0 {
			return nil, nil
		}
		gap := bottom - (last.y + last.borderH())
		if math.Abs(gap) > slackEps && (!margins || last.m[css.Bottom] <= 0 || math.Abs(gap-last.m[css.Bottom]) > slackEps) {
			return nil, nil
		}
		b = last
	}
	return nil, nil
}

// slackEps is how far apart, in points, a line's bottom and its box's
// may lie for the line to end the box: the rounding of positions summed
// down a tree of boxes.
const slackEps = 1e-3

// containers returns the content box size of the first laid out
// block-level, inline-block or replaced box of every node that is a
// container for size queries, for [Result.Containers]. A container of
// inline-size answers no query of its block axis, whose size it reports
// as 0: its content sizes that axis, and a size no query reads must not
// ask for another layout.
func containers(rb *box) map[*Node][2]float64 {
	out := map[*Node][2]float64{}
	var walk func(*box)
	walk = func(b *box) {
		if n := b.node; n != nil && b.laidOut && b.kind != kindInline && b.kind != kindText && b.kind != kindBreak && b.st == n.Style && n.Style.SizeContainer() {
			if _, ok := out[n]; !ok {
				w, h := max(b.w, 0), max(b.h, 0)
				if n.Style.ContainerType&css.ContainerSize == 0 {
					if n.Style.WritingMode == css.HorizontalTB {
						h = 0
					} else {
						w = 0
					}
				}
				out[n] = [2]float64{w, h}
			}
		}
		for _, k := range b.kids {
			walk(k)
		}
	}
	walk(rb)
	return out
}
