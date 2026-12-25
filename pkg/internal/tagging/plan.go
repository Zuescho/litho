package tagging

import (
	"context"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// pagePlan is the marked content of one page, written by [AutoTag] from the
// reading of the page its classification made, so that [emit] does not read
// the page again: the outcome of marking the page, the compressed marked
// content when there is one, and what the plan was made from, which emit
// checks before it takes it ([emitter.planned]). It holds no decoded content:
// a document's plans hold the marked content compressed, as the allocator
// holds it once emit queues it, and that of a stream several pages name once
// ([sharedContents]).
type pagePlan struct {
	// reread tells emit to read the page and mark it when it reaches it, as
	// [Emit] does every page.
	reread bool
	// err is the error the page's content could not be assembled with.
	err error
	// markErr is the error the marks were refused with ([injectMarks]).
	markErr error
	// marked is the page's marked content, compressed, none when the page has
	// no content to mark.
	marked []markedPart
	// leaves are the page's structure leaves in MCID order and furniture its
	// pagination artifacts, as [emitter.build] records them.
	leaves, furniture []markSpan
	// reads are the object numbers the page's content was read from: the
	// page and the objects its /Contents names.
	reads []int
}

// marker writes the marked content of the pages of a document as alloc stages
// them.
type marker struct {
	alloc  *writer.ObjAllocator
	doc    *document.Document
	pages  []*document.Page
	forms  *formReader
	shared *sharedContents
}

func newMarker(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, pages []*document.Page) *marker {
	return &marker{alloc: alloc, doc: doc, pages: pages, forms: newFormReader(alloc, doc), shared: readSharedContents(ctx, alloc, doc, pages)}
}

// planPage returns the plan of page index pi, whose elements in the tree are
// kids and whose content reading holds, or readErr when it could not be read.
// A page whose elements [emitter.build] would not number as [pageLeaves] reads
// them is planned to be read again.
func (m *marker) planPage(ctx context.Context, pi int, kids []*Element, reading *pageReading, readErr error) pagePlan {
	leaves, furniture, ok := pageLeaves(kids, pi)
	if !ok {
		return pagePlan{reread: true}
	}
	plan := pagePlan{leaves: leaves, furniture: furniture, reads: contentNumbers(ctx, m.alloc, m.doc, m.pages[pi])}
	if readErr != nil {
		plan.err = readErr
		return plan
	}
	entries := make([]leafEntry, 0, len(leaves)+len(furniture))
	for _, l := range leaves {
		entries = append(entries, leafEntry{span: l})
	}
	for _, f := range furniture {
		entries = append(entries, leafEntry{span: f})
	}
	plan.marked, plan.markErr = m.markContent(ctx, m.pages[pi], reading, entries)
	return plan
}

// markContent returns the content reading holds with the spans of leaves
// marked, leaves being a page's structure leaves then its pagination
// artifacts, each in the order [emitter.build] records them, and none when
// the content is empty or holds nothing to mark. It is the marking
// [emitter.applyMarks] writes for a page: one stream, or one for each stretch
// of streams when pages share some of them ([sharedContents]).
func (m *marker) markContent(ctx context.Context, page *document.Page, reading *pageReading, leaves []leafEntry) ([]markedPart, error) {
	data := reading.data
	if len(data) == 0 {
		return nil, nil
	}
	sort.Slice(leaves, func(i, j int) bool { return leaves[i].span.start < leaves[j].span.start })

	// The spans stop where the last token that terminates ends, so the EMC
	// closing the trailing artifact is never written inside a string the
	// stream leaves open; the bytes past it are copied after the EMC.
	terminated := data[:content.TerminatedEnd(ctx, data)]
	var textTokens []textToken
	if slices.ContainsFunc(leaves, func(l leafEntry) bool { return l.span.inText }) {
		if len(terminated) == len(data) {
			// The whole content, parsed as the classification parsed it.
			ops, ranges, err := reading.parse(ctx)
			if err == nil {
				textTokens = operationTokens(ops, ranges)
			}
		} else {
			textTokens = textObjectTokens(ctx, terminated)
		}
	}
	spans, _ := pageSpans(terminated, leaves, m.forms.textBearingXObjects(ctx, page), textTokens)
	if len(spans) == 0 {
		return nil, nil
	}
	cuts := m.shared.cuts(ctx, reading, leaves, len(terminated))
	return m.shared.mark(reading, cutArtifacts(data, spans, cuts), cuts)
}

// pageLeaves returns the structure leaves of page index pi in MCID order and
// its pagination artifacts, as [emitter.build] records them from kids, the
// page's elements in the tree, and false when an element is one build refuses
// or names another page.
func pageLeaves(kids []*Element, pi int) (leaves, furniture []markSpan, ok bool) {
	var walk func(nodes []*Element, depth int) bool
	walk = func(nodes []*Element, depth int) bool {
		if depth > maxTagDepth {
			return false
		}
		for _, node := range nodes {
			if node.Pagination != "" {
				if node.Span == nil || len(node.Kids) > 0 || node.Span.PageIndex != pi {
					return false
				}
				furniture = append(furniture, markSpan{start: node.Span.Start, end: node.Span.End, artifact: true, pagination: node.Pagination, inText: node.Span.InText})
				continue
			}
			switch {
			case node.Span != nil && len(node.Kids) > 0, node.Span == nil && len(node.Continued) > 0:
				return false
			case node.Span != nil:
				for _, span := range append([]ContentSpan{*node.Span}, node.Continued...) {
					if span.PageIndex != pi {
						return false
					}
					leaves = append(leaves, markSpan{start: span.Start, end: span.End, mcid: len(leaves), tag: node.Role, inText: span.InText})
				}
			default:
				if !walk(node.Kids, depth+1) {
					return false
				}
			}
		}
		return true
	}
	if !walk(kids, 1) {
		return nil, nil, false
	}
	return leaves, furniture, true
}

// contentNumbers returns the object numbers [pageContentBytes] reads page's
// content from: the page's own, its /Contents, and the streams an array of
// contents names.
func contentNumbers(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, page *document.Page) []int {
	nums := []int{page.Ref.ObjectNum}
	contentsObj := stagedPageDict(alloc, page)["Contents"]
	if ref, ok := contentsObj.(ast.PdfIndirectRef); ok {
		nums = append(nums, ref.ObjectNum)
	}
	if arr, err := stagedObject(ctx, alloc, doc, contentsObj); err == nil {
		if items, ok := arr.(ast.PdfArray); ok {
			for _, item := range items {
				if ref, ok := item.(ast.PdfIndirectRef); ok {
					nums = append(nums, ref.ObjectNum)
				}
			}
		}
	}
	return nums
}

// planned returns the plan of page index pi when there is one emit may take:
// the page is not to be read again, the tree numbered its leaves as the plan
// did, and nothing the emitter queued sits at a number the page's content was
// read from. Otherwise the page is read and marked as it stands.
func (e *emitter) planned(pi int) (*pagePlan, bool) {
	if e.plans == nil || e.plans[pi].reread {
		return nil, false
	}
	plan := &e.plans[pi]
	if len(plan.leaves) != len(e.perPage[pi]) || !slices.Equal(plan.furniture, e.furniture[pi]) {
		return nil, false
	}
	for i, l := range e.perPage[pi] {
		if l.span != plan.leaves[i] {
			return nil, false
		}
	}
	if slices.ContainsFunc(plan.reads, func(n int) bool { return e.written[n] }) {
		return nil, false
	}
	return plan, true
}

// markNow reads page index pi as it stands and marks it as its plan would.
func (e *emitter) markNow(ctx context.Context, pi int) pagePlan {
	reading, err := readPage(ctx, e.alloc, e.doc, e.pages[pi])
	if err != nil {
		return pagePlan{err: err}
	}
	leaves := slices.Clone(e.perPage[pi])
	for _, f := range e.furniture[pi] {
		leaves = append(leaves, leafEntry{span: f})
	}
	var plan pagePlan
	plan.marked, plan.markErr = e.markContent(ctx, e.pages[pi], reading, leaves)
	return plan
}
