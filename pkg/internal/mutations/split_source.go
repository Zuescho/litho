package mutations

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// SplitSource is a document [Split] takes pages from, with what a split reads
// of the whole document: its structure tree, its form, its outline, its named
// destinations, its page labels and its page sizes. Each is read once, by the
// first split that needs it, and indexed by page. A split then reads what
// concerns its own pages, so writing every page of a document to a file of its
// own costs what the files hold rather than the pages times the document.
//
// What it holds grows with the document, never with the splits made from it.
// It is safe for concurrent use: whatever it hands out is only read.
type SplitSource struct {
	// doc is the document as every split reads it. It is only ever forked, so
	// it caches no object.
	doc   *document.Document
	pages []*document.Page
	// pageNums holds the object numbers of pages.
	pageNums map[int]bool
	// names answers the named destinations the links of the pages name.
	names *destNames

	annotPages sourceMemo[map[int][]int]
	structure  sourceMemo[*structIndex]
	form       sourceMemo[*formIndex]
	outline    sourceMemo[*outlineList]
	dests      sourceMemo[*destTables]
	labels     sourceMemo[pageLabels]
	boxes      sourceMemo[sourceBoxes]
}

// NewSplitSource returns the source of splits of doc, whose pages are pages.
// Nothing may modify either afterwards.
func NewSplitSource(doc *document.Document, pages []*document.Page) *SplitSource {
	return &SplitSource{
		doc:      doc,
		pages:    pages,
		pageNums: pageObjectNums(pages),
		names:    newDestNames(doc.Fork()),
	}
}

// sourceMemo holds a value read from the whole of a document once.
type sourceMemo[T any] struct {
	mu    sync.Mutex
	done  bool
	value T
}

// get returns the value read gives, calling it until one call completes: a
// call ctx cut short leaves nothing behind, and the next one reads again.
func (m *sourceMemo[T]) get(ctx context.Context, read func() T) (T, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done {
		return m.value, nil
	}
	value := read()
	if err := ctx.Err(); err != nil {
		var none T
		return none, fmt.Errorf("reading the source document: %w", err)
	}
	m.value, m.done = value, true
	return value, nil
}

// leftOut returns what tells the pages of the source that a split keeping the
// pages numbered kept leaves out.
func (s *SplitSource) leftOut(kept map[int]bool) func(int) bool {
	return func(num int) bool { return s.pageNums[num] && !kept[num] }
}

// annotationPages maps each annotation the pages list in /Annots to the object
// numbers of the pages listing it, ascending.
func (s *SplitSource) annotationPages(ctx context.Context) (map[int][]int, error) {
	return s.annotPages.get(ctx, func() map[int][]int {
		doc := s.doc.Fork()
		out := make(map[int][]int)
		for _, page := range s.pages {
			if ctx.Err() != nil {
				return nil
			}
			annotsObj, has := page.Dict["Annots"]
			if !has {
				continue
			}
			annots, err := document.ResolveArray(ctx, doc, annotsObj)
			if err != nil {
				continue
			}
			for _, annot := range annots {
				if ref, isRef := annot.(ast.PdfIndirectRef); isRef {
					out[ref.ObjectNum] = append(out[ref.ObjectNum], page.Ref.ObjectNum)
				}
			}
		}
		for num, pages := range out {
			if len(pages) > 1 {
				slices.Sort(pages)
				out[num] = slices.Compact(pages)
			}
		}
		return out
	})
}

// mediaBoxes returns the page sizes a page with no media box can take (see
// [document.MediaBoxCandidates]).
func (s *SplitSource) mediaBoxes(ctx context.Context) ([]ast.PdfArray, error) {
	boxes, err := s.boxes.get(ctx, func() sourceBoxes {
		sizes, err := document.MediaBoxCandidates(ctx, []*document.Document{s.doc.Fork()})
		return sourceBoxes{sizes: sizes, err: err}
	})
	if err != nil {
		return nil, err
	}
	return boxes.sizes, boxes.err
}

// sourceBoxes is what [document.MediaBoxCandidates] returned.
type sourceBoxes struct {
	sizes []ast.PdfArray
	err   error
}

// pageLabels returns the labels the pages show (see [documentPageLabels]).
func (s *SplitSource) pageLabels(ctx context.Context) (pageLabels, error) {
	return s.labels.get(ctx, func() pageLabels {
		return documentPageLabels(ctx, s.doc.Fork(), len(s.pages))
	})
}

// destTables returns the source's named destinations.
func (s *SplitSource) destTables(ctx context.Context) (*destTables, error) {
	return s.dests.get(ctx, func() *destTables {
		tables := readDestTables(ctx, s.doc.Fork())
		tables.indexPages()
		return tables
	})
}

// outlineOn returns the outline items a split keeping pages, numbered from 1,
// can write under policy: those naming one of them or no page, with the items
// above. An item that [models.OrphanDrop] would leave out with all it holds is
// passed over; any other policy writes every item. It also reports whether the
// source has an outline.
func (s *SplitSource) outlineOn(ctx context.Context, pages map[int]bool, policy models.OrphanPolicy) ([]OutlineItem, bool, error) {
	list, err := s.outline.get(ctx, func() *outlineList {
		items, err := sourceOutline(ctx, s.doc.Fork(), s.pages, 0)
		if err != nil {
			s.doc.Logger.Debug("reading source outline for split failed", "err", err)
		}
		list, _, _ := newOutlineList(items)
		return list
	})
	if err != nil {
		return nil, false, err
	}
	if policy != models.OrphanDrop {
		return list.items, len(list.items) > 0, nil
	}
	return list.on(pages), len(list.items) > 0, nil
}

// outlineList is one level of an outline, indexed by the pages its items and
// the items below them name.
type outlineList struct {
	items []OutlineItem
	below []*outlineList
	index pageIndex
}

// newOutlineList indexes items. It returns the pages they and the items below
// them name, and whether one of them names none, which any split keeps.
func newOutlineList(items []OutlineItem) (list *outlineList, pages []int, always bool) {
	list = &outlineList{items: items, below: make([]*outlineList, len(items))}
	all := make([][]int, 0, len(items))
	for i, item := range items {
		below, belowPages, belowAlways := newOutlineList(item.Children)
		list.below[i] = below
		keep := belowAlways || item.PageNumber <= 0
		named := sortedUnion([][]int{{item.PageNumber}, belowPages})
		list.index.add(i, named, keep)
		all = append(all, named)
		always = always || keep
	}
	return list, sortedUnion(all), always
}

// on returns the items of the list that name one of pages or no page, or stand
// above one that does.
func (l *outlineList) on(pages map[int]bool) []OutlineItem {
	positions := l.index.positions(pages)
	if len(positions) == 0 {
		return nil
	}
	out := make([]OutlineItem, len(positions))
	for i, at := range positions {
		out[i] = l.items[at]
		out[i].Children = l.below[at].on(pages)
	}
	return out
}

// copyPlan is [pageCopyPlan] for a split of the source, read as doc, that
// takes pages, kept holding the object numbers of every page of the output.
// The overrides of the objects the copy may never reach, a form field and a
// structure element of the pages left out, are not in the map: late gives
// them as the copier comes to each.
//
// Drawing a signed signature into its page adds to the structure tree and to
// the form, so the pages of a signed one are planned from the whole document.
func (s *SplitSource) copyPlan(ctx context.Context, doc *document.Document, pages []*document.Page, kept map[int]bool) (overrides map[int]ast.PdfObject, late func(int) (ast.PdfObject, bool), structs *structSource, err error) {
	values := NewSignatureValues(ctx, nil, doc)
	for _, page := range pages {
		if page.Ref.ObjectNum != 0 && presentsSignedSignature(ctx, doc, values, page) {
			overrides, structs, err = pageCopyPlan(ctx, doc, s.pages, pages, s.leftOut(kept), bakeTagged)
			return overrides, nil, structs, err
		}
	}

	overrides = pageCopyOverrides(pages)
	pageDestOverrides(ctx, doc, pages, s.leftOut(kept), s.names, overrides)
	taken := pageObjectNums(pages)
	form, err := s.formIndex(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	if !form.regular {
		maps.Copy(overrides, leftOutFieldOverrides(ctx, doc, s.pages, pages))
	}
	for num := range overrides {
		if field, patched := form.override(num, taken); patched {
			overrides[num] = field
		}
	}
	structure, err := s.structIndex(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	structs, overrides, err = newStructSource(ctx, doc, overrides, pages, structure)
	if err != nil {
		return nil, nil, nil, err
	}
	late = func(num int) (ast.PdfObject, bool) {
		if structs != nil {
			if elem, patched := structs.passedOver(ctx, num); patched {
				return elem, true
			}
		}
		return form.override(num, taken)
	}
	return overrides, late, structs, nil
}
