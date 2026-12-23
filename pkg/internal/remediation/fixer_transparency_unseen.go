package remediation

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/render/page"
)

// unseenDPI is the resolution [opaqueWhereUnseen] compares a page at: a
// screen's, at which a reader sees the page whole.
const unseenDPI = 72

// unseenLevels is how far apart, in 8-bit levels on any channel, a pixel of
// a page may draw before and after its transparency is set opaque for the
// change to count as unseen: the rounding of compositing in float and
// storing in 8 bits, well under what an eye tells apart.
const unseenLevels = 8

// unseenImagePixels is the size past which [opaqueWhereUnseen] draws an image
// from a reduced reading. It is eight times the pixels of a Letter page at
// [unseenDPI], and decodes to 28 MB, where the composite of a long page a
// flattening wrote decodes to ten times that.
const unseenImagePixels = 1 << 22

// unseenSharedPixels bounds the glyph coverage the pages
// [opaqueWhereUnseen] draws share, four bytes a pixel: that of a Letter page
// at [unseenDPI], twice over.
const unseenSharedPixels = 1 << 20

// opaqueWhereUnseen sets opaque the transparency of the pages of entries, as
// the aggressive [opaqueEntries] does, where doing so alters nothing a reader
// sees, and returns how many properties it changed, and how many images of
// glyphs it composited over white ([glyphImages.overPaper]).
//
// A graphics state no content applies is set opaque at once. Every page the
// rest would change is drawn by litho's renderer at [unseenDPI] under the
// document's render limits, its annotations included, as the output would
// hold it before the change and after it. Pages whose changes share an
// object, a graphics state or a form two pages name, are judged together:
// when every pixel of every one of them lies within [unseenLevels] on every
// channel, they are changed, and otherwise left as they are. A page that
// does not render whole within the limits is left as it is ([drawsAlike]).
func opaqueWhereUnseen(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, entries []annotPageEntry, glyphs *glyphImages) (int, int, error) {
	before := doc.ForkStaged(alloc.Pending())
	change, err := changeOpaque(ctx, before, len(entries), alloc.NextObjNum(), glyphs)
	if err != nil || len(change.sets) == 0 {
		return 0, 0, err
	}
	total := 0
	only := change.graph.changing()
	for _, set := range change.sets {
		walk := &opaqueWalk{states: change.graph.applied(ctx, set), only: only}
		n, err := opaqueEntries(ctx, alloc, doc, entriesAt(entries, set), walk)
		if err != nil {
			return 0, 0, err
		}
		total += n
	}
	if total > 0 {
		before = doc.ForkStaged(alloc.Pending())
	}
	if change, err = changeOpaque(ctx, before, len(entries), alloc.NextObjNum(), glyphs); err != nil || len(change.sets) == 0 {
		return total, 0, err
	}
	after := before.ForkStaged(change.objects)
	opaque, err := pagesOf(ctx, after)
	if err != nil {
		return total, 0, unreadBack(ctx, doc, err)
	}
	if len(opaque) != len(change.pages) {
		return total, 0, unreadBack(ctx, doc, fmt.Errorf("%d pages, %d once opaque", len(change.pages), len(opaque)))
	}
	shared := page.NewShared(unseenSharedPixels)
	var unseen []int
	for _, set := range change.sets {
		alike := true
		for _, i := range set {
			if alike, err = drawsAlike(ctx, before, change.pages[i], after, opaque[i], shared); err != nil {
				return 0, 0, err
			}
			if !alike {
				doc.Logger.Debug("remediation: transparency left, the page draws otherwise once opaque or does not render", slog.Int("page", i+1))
				break
			}
		}
		if alike {
			unseen = append(unseen, set...)
		}
	}
	walk := &opaqueWalk{glyphs: glyphs}
	n, err := opaqueEntries(ctx, alloc, doc, entriesAt(entries, unseen), walk)
	if err != nil {
		return 0, 0, err
	}
	return total + n, walk.composited, nil
}

// opaqueChange is what setting the transparency of every page of a document
// opaque changes.
type opaqueChange struct {
	// pages holds the document's pages, and graph what they reach.
	pages []*document.Page
	graph *resourceGraph
	// objects holds the objects it replaces, by object number.
	objects map[int]ast.PdfObject
	// sets holds the pages it changes, by index, in sets whose changes share
	// no object.
	sets [][]int
}

// changeOpaque returns the [opaqueChange] of doc, with no sets when nothing
// changes or doc does not hold count pages. The objects it adds are numbered
// from next.
func changeOpaque(ctx context.Context, doc *document.Document, count, next int, glyphs *glyphImages) (opaqueChange, error) {
	pages, err := pagesOf(ctx, doc)
	if err != nil {
		return opaqueChange{}, unreadBack(ctx, doc, err)
	}
	if len(pages) != count {
		return opaqueChange{}, unreadBack(ctx, doc, fmt.Errorf("%d pages, %d as written", count, len(pages)))
	}
	alloc := writer.NewObjAllocator(next - 1)
	entries := pageTreeEntries(ctx, alloc, doc, pages)
	if _, err := opaqueEntries(ctx, alloc, doc, entries, &opaqueWalk{glyphs: glyphs}); err != nil || len(alloc.Pending()) == 0 {
		return opaqueChange{}, err
	}
	graph, err := newResourceGraph(ctx, doc, pages, entries)
	if err != nil {
		return opaqueChange{}, err
	}
	return opaqueChange{pages: pages, graph: graph, objects: alloc.Pending(), sets: graph.sets(alloc.Pending())}, nil
}

// entriesAt returns the entries at the indexes of set.
func entriesAt(entries []annotPageEntry, set []int) []annotPageEntry {
	out := make([]annotPageEntry, len(set))
	for k, i := range set {
		out[k] = entries[i]
	}
	return out
}

// pagesOf returns the pages of doc.
func pagesOf(ctx context.Context, doc *document.Document) ([]*document.Page, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, err
	}
	return document.ResolvePages(ctx, doc, catalog)
}

// unreadBack logs why the edited pages could not be read, leaving their
// transparency as it is, and returns the context's error, if any.
func unreadBack(ctx context.Context, doc *document.Document, err error) error {
	doc.Logger.Debug("remediation: transparency left, the edited pages do not read", slog.Any("err", err))
	return ctx.Err()
}

// drawsAlike reports whether page a of docA and page b of docB draw within
// [unseenLevels] of each other at [unseenDPI], and false when either does not
// render within the render limits, or renders without something it holds: a
// group past the pixel budget, an image or a glyph that does not read, a
// form that does not parse. What the render lacks, another viewer may draw.
func drawsAlike(ctx context.Context, docA *document.Document, a *document.Page, docB *document.Document, b *document.Page, shared *page.Shared) (bool, error) {
	ca, whole, err := drawWhole(ctx, docA, a, shared)
	if err != nil || !whole {
		return false, err
	}
	cb, whole, err := drawWhole(ctx, docB, b, shared)
	if err != nil || !whole {
		return false, err
	}
	if len(ca) != len(cb) {
		return false, nil
	}
	for i := range ca {
		if d := int(ca[i]) - int(cb[i]); d > unseenLevels || d < -unseenLevels {
			return false, nil
		}
	}
	return true, nil
}

// drawWhole draws pg over white paper at [unseenDPI] and returns its 8-bit
// samples, and false when it does not render whole. The error is the
// context's alone.
func drawWhole(ctx context.Context, doc *document.Document, pg *document.Page, shared *page.Shared) ([]byte, bool, error) {
	c, report, err := page.Render(ctx, doc, pg, page.Options{DPI: unseenDPI, Background: [4]float32{1, 1, 1, 1}, ImagePixels: unseenImagePixels, Shared: shared, StopOverBudget: true})
	if err != nil {
		return nil, false, ctx.Err()
	}
	if report.Unsupported[page.TransparencyOverBudget]+report.Unsupported[page.UnreadableGlyph]+report.Unsupported[page.Skipped]+report.Unsupported[page.ImageOverBudget] > 0 {
		return nil, false, nil
	}
	return c.Image().Pix, true, nil
}
