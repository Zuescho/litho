package remediation

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/typography/cff"
)

// blankStub is a font program and the advance, in thousandths of an em, of
// each CID the document shows with it.
type blankStub struct {
	stream   ast.PdfStream
	widths   map[uint16]float64
	conflict bool
}

// matchBlankNotdef matches the rules a font program of .notdef alone breaks:
// text shows .notdef, and at PDF/A-1, which allows that, visible text shows a
// glyph the program lacks (ISO 19005-1, 6.3.5 t1).
func matchBlankNotdef(v compliance.Violation) bool {
	return matchTextControl(v) || v.Rule.Clause == "6.3.5" && v.Rule.TestNumber == 1
}

// fixBlankNotdefStub adds a blank glyph for each CID the document shows with a
// CID-keyed CFF program that holds .notdef alone, and a .notdef that draws
// nothing: the HiddenHorzOCR font Acrobat and Adobe Scan write the text layer
// of a scan with. Every CID of such a font references .notdef, which ISO
// 19005-2, 6.2.11.8 forbids in any rendering mode. A blank glyph takes the
// place of a blank .notdef, so nothing the pages draw changes, whatever the
// rendering mode and wherever the font is shown.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_200_200565.pdf and pdfjs issue12963.pdf: the only two
//     documents of the corpora with such a program, the 270 bytes of Acrobat's
//     HiddenHorzOCR. veraPDF reports .notdef on both, and on neither once each
//     CID has its glyph. issue12963.pdf shows it in mode 0 on one page too.
func fixBlankNotdefStub(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ Options, _ []compliance.Violation, _ string) ([]string, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, fmt.Errorf("resolving catalog: %w", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return nil, fmt.Errorf("resolving pages: %w", err)
	}
	uses := collectFontUses(ctx, alloc, doc, pages, pageTreeEntries(ctx, alloc, doc, pages))
	stubs := make(map[int]*blankStub)
	// The CMaps cmap-flatten embeds are queued objects, which doc does not
	// hold.
	live := doc.ForkStaged(alloc.Pending())
	// add takes what the document shows with font.
	add := func(font ast.PdfDict, shown []ast.PdfString) {
		descendants := liveArray(ctx, alloc, doc, font["DescendantFonts"])
		if len(descendants) == 0 {
			return
		}
		cidFont := liveDictValue(ctx, alloc, doc, descendants[0])
		ref, ok := liveDictValue(ctx, alloc, doc, cidFont["FontDescriptor"])["FontFile3"].(ast.PdfIndirectRef)
		if !ok {
			return
		}
		stub := stubs[ref.ObjectNum]
		if stub == nil {
			stream, ok := liveStream(ctx, alloc, doc, ref)
			if !ok {
				return
			}
			stub = &blankStub{stream: stream, widths: make(map[uint16]float64)}
			stubs[ref.ObjectNum] = stub
		}
		for cid := range compliance.Type0ShownCIDs(ctx, live, font, shown) {
			if cid == 0 {
				continue
			}
			width := compliance.DeclaredCIDWidth(ctx, live, cidFont, cid)
			if seen, ok := stub.widths[cid]; ok && seen != width {
				// Fonts sharing the program declare two advances for one glyph.
				stub.conflict = true
			}
			stub.widths[cid] = width
		}
	}
	for _, objNum := range slices.Sorted(maps.Keys(uses.composite)) {
		add(resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: objNum}), uses.composite[objNum])
	}
	for _, use := range uses.inline {
		add(use.font, use.composite)
	}

	var fixes []string
	for _, objNum := range slices.Sorted(maps.Keys(stubs)) {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("adding blank glyphs: %w", err)
		}
		stub := stubs[objNum]
		if stub.conflict || len(stub.widths) == 0 {
			continue
		}
		data, err := doc.DecodeStream(ctx, stub.stream)
		if err != nil {
			doc.Logger.Debug("remediation: blank-notdef: cannot decode a font program", slog.Int("object", objNum), slog.Any("error", err))
			continue
		}
		upm := float64(compliance.FontProgramUnitsPerEm(data))
		for cid, width := range stub.widths {
			stub.widths[cid] = width * upm / 1000
		}
		program, err := cff.AddBlankGlyphs(data, stub.widths)
		if err != nil {
			// Most programs hold the glyphs they show: not a stub.
			continue
		}
		if alloc.AllocAt(objNum, filter.FlateStream(ast.PdfDict{"Subtype": ast.PdfName("CIDFontType0C")}, program)) {
			fixes = append(fixes, fmt.Sprintf("added %d blank glyph(s) to the font program of object %d, which held .notdef alone", len(stub.widths), objNum))
		}
	}
	return fixes, nil
}
