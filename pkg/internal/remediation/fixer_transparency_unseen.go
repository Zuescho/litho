package remediation

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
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

// opaqueWhereUnseen sets opaque the transparency of the pages of entries, as
// the aggressive [opaqueEntries] does, where doing so alters nothing a reader
// sees, and returns how many properties it changed.
//
// A graphics state no content applies is set opaque at once. Every page the
// rest would change is drawn by litho's renderer at [unseenDPI] under the
// document's render limits, its annotations included, as the output would
// hold it before the change and after it. Pages whose changes share an
// object, a graphics state or a form two pages name, are judged together:
// when every pixel of every one of them lies within [unseenLevels] on every
// channel, they are changed, and otherwise left as they are. A page that
// does not render whole within the limits is left as it is ([drawsAlike]).
func opaqueWhereUnseen(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, entries []annotPageEntry) (int, error) {
	before := doc.ForkStaged(alloc.Pending())
	sets, _, err := opaqueChanges(ctx, before, len(entries))
	if err != nil || len(sets) == 0 {
		return 0, err
	}
	total := 0
	pages, err := pagesOf(ctx, before)
	if err != nil {
		return 0, unreadBack(ctx, doc, err)
	}
	for _, set := range sets {
		states := &appliedStates{names: make(map[ast.PdfName]bool), objects: make(map[int]bool)}
		for _, i := range set {
			states.page(ctx, before, pages[i])
		}
		n, err := opaqueEntries(ctx, alloc, doc, entriesAt(entries, set), &opaqueWalk{states: states})
		if err != nil {
			return 0, err
		}
		total += n
	}
	if total > 0 {
		before = doc.ForkStaged(alloc.Pending())
		if pages, err = pagesOf(ctx, before); err != nil {
			return total, unreadBack(ctx, doc, err)
		}
	}
	sets, changes, err := opaqueChanges(ctx, before, len(entries))
	if err != nil || len(sets) == 0 {
		return total, err
	}
	after := before.ForkStaged(changes)
	opaque, err := pagesOf(ctx, after)
	if err != nil {
		return total, unreadBack(ctx, doc, err)
	}
	if len(opaque) != len(pages) {
		return total, unreadBack(ctx, doc, fmt.Errorf("%d pages, %d once opaque", len(pages), len(opaque)))
	}
	for _, set := range sets {
		alike := true
		for _, i := range set {
			if alike, err = drawsAlike(ctx, before, pages[i], after, opaque[i]); err != nil {
				return 0, err
			}
			if !alike {
				doc.Logger.Debug("remediation: transparency left, the page draws otherwise once opaque or does not render", slog.Int("page", i+1))
				break
			}
		}
		if !alike {
			continue
		}
		n, err := opaqueEntries(ctx, alloc, doc, entriesAt(entries, set), &opaqueWalk{})
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// opaqueChanges returns the objects that setting the transparency of every
// page of doc opaque replaces, by object number, and the pages it changes,
// by index, in sets whose changes share no object. It returns none when doc
// does not hold count pages.
func opaqueChanges(ctx context.Context, doc *document.Document, count int) (sets [][]int, changes map[int]ast.PdfObject, err error) {
	pages, err := pagesOf(ctx, doc)
	if err != nil {
		return nil, nil, unreadBack(ctx, doc, err)
	}
	if len(pages) != count {
		return nil, nil, unreadBack(ctx, doc, fmt.Errorf("%d pages, %d as written", count, len(pages)))
	}
	entries := pageTreeEntries(ctx, writer.NewObjAllocator(0), doc, pages)
	changes = make(map[int]ast.PdfObject)
	changed := make([][]int, count)
	for i := range entries {
		// An allocator of its own holds what this page's walk replaces.
		own := writer.NewObjAllocator(0)
		if _, err := opaqueEntries(ctx, own, doc, entries[i:i+1], &opaqueWalk{}); err != nil {
			return nil, nil, err
		}
		changed[i] = slices.Sorted(maps.Keys(own.Pending()))
		maps.Copy(changes, own.Pending())
	}
	return pagesSharing(changed), changes, nil
}

// entriesAt returns the entries at the indexes of set.
func entriesAt(entries []annotPageEntry, set []int) []annotPageEntry {
	out := make([]annotPageEntry, len(set))
	for k, i := range set {
		out[k] = entries[i]
	}
	return out
}

// pagesSharing returns the pages that change some object, by index, in sets
// whose changes share no object with another set's, each sorted, the sets in
// the order of their first page.
func pagesSharing(changed [][]int) [][]int {
	parent := make([]int, len(changed))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	owner := make(map[int]int)
	for i, nums := range changed {
		for _, num := range nums {
			j, ok := owner[num]
			if !ok {
				owner[num] = i
				continue
			}
			if a, b := find(i), find(j); a != b {
				parent[max(a, b)] = min(a, b)
			}
		}
	}
	var sets [][]int
	at := make(map[int]int)
	for i, nums := range changed {
		if len(nums) == 0 {
			continue
		}
		root := find(i)
		k, ok := at[root]
		if !ok {
			k = len(sets)
			at[root] = k
			sets = append(sets, nil)
		}
		sets[k] = append(sets[k], i)
	}
	return sets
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
func drawsAlike(ctx context.Context, docA *document.Document, a *document.Page, docB *document.Document, b *document.Page) (bool, error) {
	ca, whole, err := drawWhole(ctx, docA, a)
	if err != nil || !whole {
		return false, err
	}
	cb, whole, err := drawWhole(ctx, docB, b)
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
func drawWhole(ctx context.Context, doc *document.Document, pg *document.Page) ([]byte, bool, error) {
	c, report, err := page.Render(ctx, doc, pg, page.Options{DPI: unseenDPI, Background: [4]float32{1, 1, 1, 1}, ImagePixels: unseenImagePixels, StopOverBudget: true})
	if err != nil {
		return nil, false, ctx.Err()
	}
	if report.Unsupported[page.TransparencyOverBudget]+report.Unsupported[page.UnreadableGlyph]+report.Unsupported[page.Skipped] > 0 {
		return nil, false, nil
	}
	return c.Image().Pix, true, nil
}

// appliedStates holds the graphics state parameter dictionaries the content
// of some pages applies (ISO 32000-1, 8.4.5): the names its gs operators
// name, and the numbers of the objects they resolve to, which other pages may
// name otherwise. all is set when some content does not read, and any state
// may be applied.
type appliedStates struct {
	names   map[ast.PdfName]bool
	objects map[int]bool
	all     bool
	seen    map[int]bool
}

// applied reports whether the state named name, the object num or 0 for one
// written directly, may be applied. A nil s, a walk that does not ask, knows
// of none.
func (s *appliedStates) applied(name ast.PdfName, num int) bool {
	return s != nil && (s.all || s.names[name] || num > 0 && s.objects[num])
}

// page records what the content of pg applies, and that of every form,
// pattern, glyph procedure, soft mask and appearance its resources and
// annotations name, painted or not.
func (s *appliedStates) page(ctx context.Context, doc *document.Document, pg *document.Page) {
	s.seen = make(map[int]bool)
	s.content(ctx, doc, pg.Dict, pg.DrawResources, 0)
	annots, _ := document.ResolveArray(ctx, doc, pg.Dict["Annots"])
	for _, obj := range annots {
		annot, err := document.ResolveDict(ctx, doc, obj)
		if err != nil {
			continue
		}
		ap, err := document.ResolveDict(ctx, doc, annot["AP"])
		if err != nil {
			continue
		}
		for _, which := range []ast.PdfName{"N", "R", "D"} {
			switch v, _ := document.ResolveObject(ctx, doc, ap[which]); v := v.(type) {
			case ast.PdfStream:
				s.stream(ctx, doc, ap[which], nil, 1)
			case ast.PdfDict:
				for _, state := range sortedDictKeys(v) {
					s.stream(ctx, doc, v[state], nil, 1)
				}
			}
		}
	}
}

// stream records what obj, a stream of page content, applies. One that states
// no resources reads scope, those a Type 3 font gives its glyph procedures
// (ISO 32000-1, 9.6.5). With neither, it reads those in force where it is
// painted (7.8.3), which its place among the resources does not tell: any
// state may then be the one it applies.
func (s *appliedStates) stream(ctx context.Context, doc *document.Document, obj ast.PdfObject, scope ast.PdfDict, depth int) {
	if s.all {
		return
	}
	stream, err := document.ResolveStream(ctx, doc, obj)
	if err != nil || stream.Dict == nil {
		return
	}
	if ref, ok := obj.(ast.PdfIndirectRef); ok {
		if s.seen[ref.ObjectNum] {
			return
		}
		s.seen[ref.ObjectNum] = true
	}
	res, err := document.ResolveDict(ctx, doc, stream.Dict["Resources"])
	if err != nil || res == nil {
		res = scope
	}
	if s.content(ctx, doc, stream, res, depth) && res == nil {
		s.all = true
	}
}

// content records what the content of node, a page or a stream, applies with
// res, and what the streams res names apply. It reports whether the content
// of node itself applies any state.
func (s *appliedStates) content(ctx context.Context, doc *document.Document, node ast.PdfObject, res ast.PdfDict, depth int) (applies bool) {
	if depth > maxTransparencyResourceDepth {
		s.all = true
		return false
	}
	ops, err := content.ParsePageContent(ctx, doc, node, content.SplitGluedOperators(), content.ViewerFilterChains())
	if err != nil {
		s.all = true
		return false
	}
	states, _ := document.ResolveDict(ctx, doc, res["ExtGState"])
	for _, op := range ops {
		if op.Operator != "gs" || len(op.Operands) == 0 {
			continue
		}
		if name, ok := op.Operands[len(op.Operands)-1].(ast.PdfName); ok {
			applies = true
			s.names[name] = true
			if ref, ok := states[name].(ast.PdfIndirectRef); ok {
				s.objects[ref.ObjectNum] = true
			}
		}
	}
	for _, name := range sortedDictKeys(states) {
		gs, err := document.ResolveDict(ctx, doc, states[name])
		if err != nil {
			continue
		}
		if mask, err := document.ResolveDict(ctx, doc, gs["SMask"]); err == nil && mask != nil {
			s.stream(ctx, doc, mask["G"], nil, depth+1)
		}
	}
	xobjects, _ := document.ResolveDict(ctx, doc, res["XObject"])
	for _, name := range sortedDictKeys(xobjects) {
		stream, err := document.ResolveStream(ctx, doc, xobjects[name])
		if err != nil {
			continue
		}
		if subtype, _ := document.ResolveName(ctx, doc, stream.Dict["Subtype"]); subtype != "Image" {
			s.stream(ctx, doc, xobjects[name], nil, depth+1)
		}
	}
	patterns, _ := document.ResolveDict(ctx, doc, res["Pattern"])
	for _, name := range sortedDictKeys(patterns) {
		obj := patterns[name]
		pattern, err := document.ResolveObject(ctx, doc, obj)
		if err != nil {
			continue
		}
		switch v := pattern.(type) {
		case ast.PdfStream:
			s.stream(ctx, doc, obj, nil, depth+1)
		case ast.PdfDict:
			// A shading pattern applies the state it names (8.7.4.1,
			// Table 76).
			if ref, ok := v["ExtGState"].(ast.PdfIndirectRef); ok {
				s.objects[ref.ObjectNum] = true
			}
		}
	}
	fonts, _ := document.ResolveDict(ctx, doc, res["Font"])
	for _, name := range sortedDictKeys(fonts) {
		font, err := document.ResolveDict(ctx, doc, fonts[name])
		if err != nil {
			continue
		}
		if subtype, _ := document.ResolveName(ctx, doc, font["Subtype"]); subtype != "Type3" {
			continue
		}
		own, _ := document.ResolveDict(ctx, doc, font["Resources"])
		procs, _ := document.ResolveDict(ctx, doc, font["CharProcs"])
		for _, name := range sortedDictKeys(procs) {
			s.stream(ctx, doc, procs[name], own, depth+1)
		}
	}
	return applies
}
