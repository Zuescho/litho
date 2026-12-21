package remediation

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/mutations"
)

// stripHiddenOptionalContent leaves out of every page what optional content
// hides under the document's default configuration (ISO 32000-1, 8.11.4.3),
// and takes the optional content marks off what it shows, before ISO 19005-1,
// 6.1.13 has the configuration removed. Without it every optional content
// group is on: the content a reader never saw shows, and content a group off
// showed, under an expression such as "A and not C" (8.11.2.2), hides.
//
// The content streams lose what a BDC tagged /OC hides, the XObjects whose
// /OC is off, and every BDC tagged /OC with its EMC ([invisibleFilter]); the
// XObjects they still draw lose their /OC. An annotation whose /OC, or whose
// normal appearance's, is off loses its appearance with nothing drawn
// ([mutations.BakeAnnotations]), keeping its dictionary; one shown loses the
// /OC of both. The visibility is the document's, not a page's, so a form
// several pages draw is rewritten once for all of them.
//
// It reports false, having queued nothing, when what optional content hides
// or shows cannot all be kept as it is seen: a show whose advance places
// visible text in a rendering mode a form inherits, or an annotation written
// in /Annots itself whose /OC it shows. The configuration then stays, and the
// rule a residual, rather than change what the page shows.
//
// # Corpus evidence
//
//   - pdfjs issue269_2.pdf: 1,039 of its 1,041 layers are off. The PDF/A-1b
//     output drew 111,166 pixels apart from the source at 50 dpi, every
//     layer shown; with them left out, 238.
//   - pdfjs visibility_expressions.pdf: "A and (not C)" shows while C is off.
//     With the configuration removed and the mark kept, it hid.
func stripHiddenOptionalContent(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) ([]string, bool, error) {
	snap := alloc.Snapshot()
	refuse := func(err error) ([]string, bool, error) {
		alloc.Restore(snap)
		return nil, false, err
	}
	f := &invisibleFilter{ctx: ctx, alloc: alloc, doc: doc, oc: true}
	if _, err := filterInvisible(f, "catalog-cleanup"); err != nil {
		return refuse(err)
	}
	if f.left > 0 {
		doc.Logger.Debug("remediation: optional content hides content that cannot be left out, keeping /OCProperties",
			"left", f.left)
		return refuse(nil)
	}
	unmarked := 0
	for _, num := range slices.Sorted(maps.Keys(f.marked)) {
		if unmarkStream(ctx, alloc, doc, f.marked[num]) {
			unmarked++
		}
	}
	emptied, annotsUnmarked, ok, err := optionalContentAnnotations(ctx, alloc, doc)
	if err != nil || !ok {
		return refuse(err)
	}
	var lines []string
	if f.removed > 0 {
		lines = append(lines, fmt.Sprintf("left out %d operation(s) that optional content hid by default", f.removed))
	}
	if emptied > 0 {
		lines = append(lines, fmt.Sprintf("removed the appearance of %d annotation(s) that optional content hid by default", emptied))
	}
	if n := f.unmarked + unmarked + annotsUnmarked; n > 0 {
		lines = append(lines, fmt.Sprintf("removed the optional content marks of %d content stream(s), XObject(s) and annotation(s) it showed", n))
	}
	return lines, true, nil
}

// unmarkStream removes the /OC of the stream ref names, queuing the edit on
// alloc, and reports whether it had one.
func unmarkStream(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, ref ast.PdfIndirectRef) bool {
	s, ok := liveStream(ctx, alloc, doc, ref)
	if !ok {
		return false
	}
	if _, has := s.Dict["OC"]; !has {
		return false
	}
	dict := maps.Clone(s.Dict)
	delete(dict, "OC")
	return alloc.AllocAt(ref.ObjectNum, ast.NewLazyStream(dict, s.Bytes))
}

// optionalContentAnnotations removes, with nothing drawn, the appearance of
// each annotation of the pages that optional content hides, by its own /OC
// or by the /OC of the normal appearance a viewer draws (ISO 32000-1,
// 8.11.3.3, 12.5.5), as litho's renderer leaves it out, and removes both /OC
// of each one it shows. It returns how many it emptied and unmarked, and
// false when an annotation it shows is written in /Annots itself, which it
// does not rewrite.
func optionalContentAnnotations(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) (emptied, unmarked int, ok bool, err error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return 0, 0, false, fmt.Errorf("resolving catalog: %w", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return 0, 0, false, fmt.Errorf("resolving pages: %w", err)
	}
	for i, pg := range pages {
		if err := ctx.Err(); err != nil {
			return 0, 0, false, err
		}
		if pg.Ref.ObjectNum == 0 {
			continue
		}
		pageDict := livePageDict(ctx, alloc, doc, pg)
		var bakes []mutations.AnnotationBake
		for j, entry := range liveArray(ctx, alloc, doc, pageDict["Annots"]) {
			annot := liveAnnotation(ctx, alloc, doc, entry)
			if annot == nil {
				continue
			}
			appearances := normalAppearances(ctx, alloc, doc, annot)
			if annotationHidden(ctx, alloc, doc, annot, appearances) {
				bakes = append(bakes, mutations.AnnotationBake{Index: j})
				continue
			}
			marked := false
			for _, ref := range appearances {
				marked = unmarkStream(ctx, alloc, doc, ref) || marked
			}
			if _, has := annot["OC"]; has {
				ref, isRef := entry.(ast.PdfIndirectRef)
				if !isRef {
					return 0, 0, false, nil
				}
				work := maps.Clone(annot)
				delete(work, "OC")
				marked = alloc.AllocAt(ref.ObjectNum, work) || marked
			}
			if marked {
				unmarked++
			}
		}
		if len(bakes) == 0 {
			continue
		}
		if err := mutations.BakeAnnotations(ctx, alloc, doc, pg, bakes); err != nil {
			return 0, 0, false, fmt.Errorf("page %d: removing hidden annotations' appearance: %w", i+1, err)
		}
		emptied += len(bakes)
	}
	return emptied, unmarked, true, nil
}

// normalAppearances returns the normal appearance streams of annot: its /N,
// or each state of a subdictionary of them, the one /AS selects first
// (ISO 32000-1, 12.5.5).
func normalAppearances(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, annot ast.PdfDict) []ast.PdfIndirectRef {
	normal, ok := liveDictValue(ctx, alloc, doc, annot["AP"])["N"]
	if !ok {
		return nil
	}
	if ref, isRef := normal.(ast.PdfIndirectRef); isRef {
		if _, ok := liveStream(ctx, alloc, doc, ref); ok {
			return []ast.PdfIndirectRef{ref}
		}
	}
	states := liveDictValue(ctx, alloc, doc, normal)
	state, _ := document.ResolveName(ctx, doc, annot["AS"])
	var out []ast.PdfIndirectRef
	if ref, isRef := states[state].(ast.PdfIndirectRef); isRef {
		out = append(out, ref)
	}
	for _, name := range slices.Sorted(maps.Keys(states)) {
		if ref, isRef := states[name].(ast.PdfIndirectRef); isRef && name != state {
			out = append(out, ref)
		}
	}
	return out
}

// annotationHidden reports whether optional content hides annot: its /OC, or
// that of the normal appearance stream it shows, the first of appearances
// ([normalAppearances]).
func annotationHidden(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, annot ast.PdfDict, appearances []ast.PdfIndirectRef) bool {
	if oc, ok := annot["OC"]; ok && !document.OCVisible(ctx, doc, oc) {
		return true
	}
	if len(appearances) == 0 {
		return false
	}
	s, ok := liveStream(ctx, alloc, doc, appearances[0])
	if !ok {
		return false
	}
	oc, has := s.Dict["OC"]
	return has && !document.OCVisible(ctx, doc, oc)
}
