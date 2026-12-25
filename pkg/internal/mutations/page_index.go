package mutations

import (
	"slices"
)

// pageIndex says which entries of a list concern which pages, so an operation
// that takes a few pages of a long document reads the entries of those pages
// and passes over the others. A page is the number the list knows it by: its
// object number, or its place in the document for an outline.
type pageIndex struct {
	// every holds the positions of the entries that concern the operation
	// whatever pages it takes.
	every []int
	// byPage holds, for each page, the positions of the entries it brings in.
	byPage map[int][]int
}

// add records the entry at position at, which pages bring in, or every
// operation when always is set. Positions are added in ascending order.
func (x *pageIndex) add(at int, pages []int, always bool) {
	if always {
		x.every = append(x.every, at)
		return
	}
	if x.byPage == nil {
		x.byPage = make(map[int][]int)
	}
	for _, page := range pages {
		x.byPage[page] = append(x.byPage[page], at)
	}
}

// positions returns, in ascending order, the positions of the entries that
// concern an operation taking pages.
func (x *pageIndex) positions(pages map[int]bool) []int {
	out := slices.Clone(x.every)
	for page := range pages {
		out = append(out, x.byPage[page]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// sortedUnion returns the numbers of sets, ascending and each once. A lone set
// is returned as it is, so the many entries on one page share one slice.
func sortedUnion(sets [][]int) []int {
	var out []int
	owned := false
	for _, set := range sets {
		switch {
		case len(set) == 0 || slices.Equal(out, set):
		case out == nil:
			out = set
		case owned:
			out = append(out, set...)
		default:
			out = append(slices.Clone(out), set...)
			owned = true
		}
	}
	if owned {
		slices.Sort(out)
		out = slices.Compact(out)
	}
	return out
}

// touchesAny reports whether one of the ascending numbers is in pages.
func touchesAny(numbers []int, pages map[int]bool) bool {
	if len(numbers) <= len(pages) {
		return slices.ContainsFunc(numbers, func(n int) bool { return pages[n] })
	}
	for page := range pages {
		if _, found := slices.BinarySearch(numbers, page); found {
			return true
		}
	}
	return false
}
