package layout

import (
	"fmt"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// ditemCost is what one item of the display list holds besides its
// fragment: the [ditem], 80 bytes on a 64-bit platform, and its slot in
// its group's kids.
const ditemCost = 96

// groupFxCost is the effects of a group that has some, a [groupFx] of 112
// bytes, its transform and its clip's path aside.
const groupFxCost = 112

// matrixCost is a group's transform, a [typeset.Matrix] of 48 bytes.
const matrixCost = 48

// itemCost returns what the display list item d holds, its kids aside:
// the item, and a leaf's fragment or a group's effects. A run is the
// painter's copy of its line's run, which shares its glyphs.
func itemCost(d *ditem) int64 {
	if !d.group {
		n := ditemCost + typeset.FragmentCost(d.frag)
		if t, ok := d.frag.(*typeset.Text); ok && t != nil {
			n += limits.RunCost
		}
		return n
	}
	n := int64(ditemCost)
	if fx := d.fx; fx != nil {
		n += groupFxCost
		if fx.clip != nil {
			n += typeset.FragmentCost(fx.clip)
		}
		if fx.transform != nil {
			n += matrixCost
		}
		if fx.mask != nil {
			n += typeset.ContentCost(fx.mask.Content)
		}
		if bd := fx.backdrop; bd != nil {
			n += backdropCost + typeset.FragmentCost(bd.edge)
		}
	}
	return n
}

// displayCost returns what the display list d holds, every item under it
// included.
func displayCost(d *ditem) int64 {
	if d == nil {
		return 0
	}
	var n int64
	stack := []*ditem{d}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n += itemCost(it)
		stack = append(stack, it.kids...)
	}
	return n
}

// emitChargeStep is how many bytes of display list items the painter
// emits between two charges of the conversion's budget.
const emitChargeStep = 64 << 10

// chargeEmitted counts the display list item d the painter emitted,
// charging the items counted once they reach [emitChargeStep]: a block of
// many lines, each painting many fragments, is refused as it paints them
// rather than once the list is done. The context is checked at each
// charge, so such a block also stops soon after the conversion is
// cancelled.
func (e *engine) chargeEmitted(d *ditem) {
	e.pending += itemCost(d)
	if e.pending >= emitChargeStep {
		n := e.pending
		e.pending = 0
		e.chargeDrawn(n)
		if err := e.ctx.Err(); err != nil {
			e.fail(fmt.Errorf("laying out: %w", err))
		}
	}
}

// dropDrawn gives back what the engine charged for a display list it
// paints again.
func (e *engine) dropDrawn() {
	e.mem.Release(e.drawn - e.taken)
	e.held -= e.drawn
	e.handover += e.taken
	e.drawn, e.pending, e.taken = 0, 0, 0
}

// chargeDrawn charges the conversion's budget n bytes of display list
// items as the painter makes them: a box that paints many items, the tiles
// of a repeated background, is refused as it paints them rather than once
// the list is done.
//
// What the engine took over of the charges of the vector pictures it
// placed (handover) counts as part of n: only the rest is charged anew, so
// a picture's fragments are never charged twice nor, in between, not at
// all.
func (e *engine) chargeDrawn(n int64) {
	k := min(e.handover, n)
	e.charge(n-k, "the display list")
	if e.err == nil {
		e.held += k
		e.handover -= k
		e.taken += k
		e.drawn += n
	}
}

// heldCharge is what the engine took over of a vector picture's charge,
// from the picture's Held.
type heldCharge struct {
	from *atomic.Int64
	n    int64
}

// takeOver takes over at most n bytes of the charge held, what a placement
// of the picture counts in the display list, to be counted as part of it
// ([engine.chargeDrawn]) and put back on held when the engine releases
// its charge.
func (e *engine) takeOver(held *atomic.Int64, n int64) {
	for n > 0 {
		have := held.Load()
		k := min(have, n)
		if k <= 0 {
			return
		}
		if held.CompareAndSwap(have, have-k) {
			e.owed = append(e.owed, heldCharge{from: held, n: k})
			e.handover += k
			return
		}
	}
}

// settleDrawn brings what the engine charged for its display list, the
// painted list d and the footnote areas, to what they hold
// ([displayCost]): the items charged as they were painted and the rest.
// The engine holds the charge until the layout drops it.
func (e *engine) settleDrawn(d *ditem) {
	e.pending = 0
	total := displayCost(d)
	if f := e.foot; f != nil {
		for _, nd := range f.disp {
			total += displayCost(nd)
		}
	}
	switch {
	case total > e.drawn:
		e.chargeDrawn(total - e.drawn)
	case total < e.drawn:
		// The part taken over of the pictures' charges is given back
		// last, to be counted again.
		d := e.drawn - total
		own := min(d, e.drawn-e.taken)
		e.mem.Release(own)
		e.taken -= d - own
		e.handover += d - own
		e.held -= d
		e.drawn = total
	}
}

// Sizes of the fragments a page's assembly copies, in their allocation
// size classes on a 64-bit platform, with their slot in a page's or a
// group's content: a [typeset.Path] or a [typeset.Image] of 56 bytes, a
// [typeset.Text] of 168 and a [typeset.Group] of 104.
const (
	leafCopyCost  = 64 + 16
	textCopyCost  = 176 + 16
	groupCopyCost = 112 + 16
)

// copyCost returns what a copy of f that shares what f points to holds:
// its struct and its slot ([cloneFragment]).
func copyCost(f typeset.Fragment) int64 {
	switch f.(type) {
	case *typeset.Text:
		return textCopyCost
	case *typeset.Group:
		return groupCopyCost
	}
	return leafCopyCost
}

// copiedCost returns what the copies [adopt] or [engine.flatten] made of
// frags hold: each fragment's struct and slot, groups' content at every
// depth.
func copiedCost(frags []typeset.Fragment) int64 {
	var n int64
	for _, f := range frags {
		n += copyCost(f)
		if g, ok := f.(*typeset.Group); ok {
			n += copiedCost(g.Content)
		}
	}
	return n
}

// chargeCopied counts n bytes of the copies the assembly of the pages
// makes of what the display list already holds (a fragment that reaches
// several pages, a group rebuilt on each, a fixed box repeated on every
// page), charging them once they reach [emitChargeStep] and at the end of
// the assembly (final): the display list is charged once, and a box that
// reaches thousands of pages is copied on each. The engine holds the
// charge until the layout drops it.
func (e *engine) chargeCopied(n int64, final bool) {
	e.copied += n
	if e.copied >= emitChargeStep || final && e.copied > 0 {
		n := e.copied
		e.copied = 0
		e.charge(n, "the pages' copies of the display list")
	}
}
