package typeset

import (
	"context"
	"fmt"
	"slices"
)

// Place is where a page comes in the order a selection writes its pages:
// a selection whose order is that of its parts, each part's pages in
// ascending order, places a page at the first part that names it.
type Place struct {
	// Part is the index of the part that first names the page.
	Part int
	// Page is the page's number in the document, from 1.
	Page int
}

// before reports whether p comes before q.
func (p Place) before(q Place) bool {
	return p.Part < q.Part || p.Part == q.Part && p.Page < q.Page
}

// Order is a page selection decided page by page, before the page count is
// known, for a converter that cannot count its pages before it paints: a
// page the selection drops leaves memory as soon as the selection decides
// it, and a page it writes is written as soon as no later page can come
// before it.
type Order interface {
	// Settled returns how many of the first received pages the selection
	// decides: those whose fate does not hang on pages to come, such as
	// whether a page is the last.
	Settled(received int) int
	// Place returns where the decided page n is written, and false when
	// the selection drops it.
	Place(n int) (Place, bool)
	// Bound returns a place no page after the first settled ones comes
	// before.
	Bound(settled int) Place
	// Resolve returns the pages written for a document of count pages, 1
	// based and in order, as the resolve function of [Stream.Select]. The
	// places of the decided pages agree with it.
	Resolve(count int) ([]int, error)
}

// orderState is the progress of an [Order] through the pages.
type orderState struct {
	order Order
	// settled counts the pages the order has decided.
	settled int
	// unsettled holds the pages received and not decided yet, in order.
	unsettled []heldPage
	// queue holds the decided pages that wait for their turn, by place.
	queue []queuedPage
	// written lists the pages written, in order.
	written []int
}

// heldPage is a page a Stream holds, with what it costs the budget.
type heldPage struct {
	page *Page
	cost int64
}

// queuedPage is a decided page that waits for its turn.
type queuedPage struct {
	heldPage
	place Place
}

// SelectInOrder writes, instead of every page, the pages order selects,
// as [Stream.Select] does with order's Resolve, but decides each page as
// it comes: a page the order drops is not held, and a page it writes is
// held only until the pages that come before it are written. A page
// whose fate hangs on the count, or whose turn comes after pages still to
// come, is held, and its glyphs charged to the conversion's budget. The
// selection's end, the order's Resolve against the page count, is checked
// at [Stream.Close]. A page that links to a page of the document fails the
// Stream: the order cannot tell, before the end, whether the page it links
// to is written. It is called before the first page; a converter that
// calls [Stream.Expect] resolves the selection then, as [Stream.Select]
// does.
func (s *Stream) SelectInOrder(order Order) {
	if s.received > 0 {
		s.record(fmt.Errorf("%w: a page selection after the first page", ErrInvalidPage))
		return
	}
	s.resolve = order.Resolve
	s.ord = &orderState{order: order}
}

// ordered takes the page p, the last one received, under an [Order].
func (s *Stream) ordered(ctx context.Context, p *Page) error {
	o := s.ord
	for _, l := range p.Links {
		if l.Dest != nil {
			return s.fail(fmt.Errorf("page %d: %w: a link to a page of the document under a selection made as the pages come", s.received, ErrInvalidPage))
		}
	}
	h := heldPage{page: p}
	if err := s.charge(p, &h.cost); err != nil {
		return s.fail(err)
	}
	s.charged += h.cost
	o.unsettled = append(o.unsettled, h)
	settled := min(o.order.Settled(s.received), s.received)
	for o.settled < settled {
		o.settled++
		h, o.unsettled = o.unsettled[0], o.unsettled[1:]
		place, ok := o.order.Place(o.settled)
		if !ok {
			s.release(h.cost)
			continue
		}
		i, _ := slices.BinarySearchFunc(o.queue, place, func(q queuedPage, p Place) int {
			switch {
			case q.place.before(p):
				return -1
			case p.before(q.place):
				return 1
			}
			return 0
		})
		o.queue = slices.Insert(o.queue, i, queuedPage{heldPage: h, place: place})
	}
	if len(o.unsettled) == 0 {
		o.unsettled = nil
	}
	bound := o.order.Bound(o.settled)
	n := 0
	for ; n < len(o.queue) && o.queue[n].place.before(bound); n++ {
		q := o.queue[n]
		if err := s.write(ctx, q.place.Page, q.page, q.page.Links); err != nil {
			return s.fail(err)
		}
		o.written = append(o.written, q.place.Page)
		s.release(q.cost)
		o.queue[n] = queuedPage{}
	}
	o.queue = o.queue[n:]
	return nil
}

// release gives back cost of what the Stream held.
func (s *Stream) release(cost int64) {
	s.w.mem.Release(cost)
	s.charged -= cost
}

// closeOrdered resolves the selection of an [Order] against the page
// count, checks that the pages written so far begin it, writes the pages
// it still holds at their turn, and leaves the resolved selection for
// [Stream.end].
func (s *Stream) closeOrdered(ctx context.Context) error {
	o := s.ord
	pages, err := o.order.Resolve(s.received)
	if err != nil {
		return err
	}
	sel := newSelection(pages, s.received)
	if sel == nil {
		return fmt.Errorf("%w: the selection names no page of %d", ErrInvalidPage, s.received)
	}
	if len(o.written) > len(sel.order) || !slices.Equal(o.written, sel.order[:len(o.written)]) {
		return fmt.Errorf("%w: the pages written in order disagree with the selection", ErrInvalidPage)
	}
	held := make(map[int]heldPage, len(o.queue)+len(o.unsettled))
	for _, q := range o.queue {
		held[q.place.Page] = q.heldPage
	}
	for i, h := range o.unsettled {
		held[o.settled+i+1] = h
	}
	o.queue, o.unsettled = nil, nil
	for _, n := range sel.order[len(o.written):] {
		h, ok := held[n]
		if !ok {
			return fmt.Errorf("%w: the selection names page %d, which was not held", ErrInvalidPage, n)
		}
		if err := s.write(ctx, n, h.page, h.page.Links); err != nil {
			return err
		}
		s.release(h.cost)
		delete(held, n)
	}
	sel.next = len(sel.order)
	s.sel, s.ord = sel, nil
	return nil
}
