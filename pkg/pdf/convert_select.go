package pdf

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// openPageEnd stands for the page count in the parts of a page range
// specification read before the count is known: a part that runs to it,
// "3-", "even" or "odd", ends there, and "last" is the part of that one
// page. No document has that many pages, so an explicit page number as
// large names no page either: its specification fails once the count is
// known, as [ParsePageRanges] fails it.
const openPageEnd = math.MaxInt32

// pageRangeOrder decides the selection of a page range specification page
// by page, as [typeset.Order] asks, for a converter that writes each page as
// it lays it out: [ParsePageRanges] lists the pages of its included parts
// part by part, each part's pages in ascending order, a page at the first
// part that names it, so a page's place is that part and its number.
type pageRangeOrder struct {
	spec  string
	parts []pagePart
	// included holds the indexes in parts of the included parts.
	included []int
	// last reports a part "last", included or excluded: the last page is
	// decided only once the count is known.
	last bool
}

// newPageRangeOrder returns the order of spec, and false when spec does
// not read without a page count: it then resolves against the count, as
// [typeset.Stream.Select] resolves it, and fails there as
// [ParsePageRanges] fails it.
func newPageRangeOrder(spec string) (*pageRangeOrder, bool) {
	o := &pageRangeOrder{spec: spec}
	err := scanPageRanges(spec, openPageEnd, func(p pagePart) {
		if p.first == openPageEnd {
			o.last = true
		}
		if !p.exclude {
			o.included = append(o.included, len(o.parts))
		}
		o.parts = append(o.parts, p)
	})
	if err != nil {
		return nil, false
	}
	return o, true
}

// holds reports whether part p holds page n of a document of more than n
// pages: "last" holds none of them.
func (p pagePart) holds(n int) bool {
	return p.first != openPageEnd && n >= p.first && n <= p.last && (n-p.first)%p.step == 0
}

// Settled implements [typeset.Order]: every page received, but the last
// one received when the specification names the last page.
func (o *pageRangeOrder) Settled(received int) int {
	if o.last {
		return received - 1
	}
	return received
}

// Place implements [typeset.Order].
func (o *pageRangeOrder) Place(n int) (typeset.Place, bool) {
	for _, p := range o.parts {
		if p.exclude && p.holds(n) {
			return typeset.Place{}, false
		}
	}
	if len(o.included) == 0 {
		// A specification without an included part starts from every
		// page.
		return typeset.Place{Page: n}, true
	}
	for _, i := range o.included {
		if o.parts[i].holds(n) {
			return typeset.Place{Part: i, Page: n}, true
		}
	}
	return typeset.Place{}, false
}

// Bound implements [typeset.Order]: the place of the first page after
// settled that the first included part able to name one names. An
// exclusion may drop that page; the bound is then early, never late.
func (o *pageRangeOrder) Bound(settled int) typeset.Place {
	next := settled + 1
	if len(o.included) == 0 {
		return typeset.Place{Page: next}
	}
	for _, i := range o.included {
		p := o.parts[i]
		if p.first == openPageEnd {
			return typeset.Place{Part: i, Page: next}
		}
		n := max(p.first, next)
		if r := (n - p.first) % p.step; r != 0 {
			n += p.step - r
		}
		if n <= p.last {
			return typeset.Place{Part: i, Page: n}
		}
	}
	return typeset.Place{Part: len(o.parts)}
}

// Resolve implements [typeset.Order] with [ParsePageRanges].
func (o *pageRangeOrder) Resolve(count int) ([]int, error) {
	return resolvePageRanges(o.spec, count)
}
