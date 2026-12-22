package remediation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/typography/cff"
)

// fdCIDSetTarget names an indirect FontDescriptor whose existing /CIDSet must
// be updated after its /FontFile3 stream grows.
type fdCIDSetTarget struct {
	ref     ast.PdfIndirectRef
	dict    ast.PdfDict
	cidFont ast.PdfDict
}

// cidWidthRange records the minimum and maximum PDF-declared widths (in
// 1/1000 text space units) observed for one missing CID across all sharing
// CIDFonts in a /FontFile3 group.
type cidWidthRange struct {
	minD float64
	maxD float64
}

// fixInvisibleCFFNotdef synthesizes empty (endchar-only) glyphs inside
// embedded CID-keyed CFF version 1.0 (/FontFile3 /Subtype /CIDFontType0C)
// programs whose referenced fonts are proven to be shown exclusively in
// invisible text rendering mode (3 Tr) across the entire document.
//
// Because rendering mode 3 paints no ink and the existing content stream,
// encoding, and /ToUnicode mappings remain untouched, the repair is both
// visually lossless and text-preserving, so it runs under PreserveContent as
// well as default remediation.
func fixInvisibleCFFNotdef(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ Options, _ []compliance.Violation, _ string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, fmt.Errorf("resolving catalog: %w", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return nil, fmt.Errorf("resolving pages: %w", err)
	}
	if len(pages) == 0 {
		return nil, nil
	}

	w := newCFFNotdefWalk(alloc, doc)
	entries := pageTreeEntries(ctx, alloc, doc, pages)
	for i := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if w.abortAll {
			return nil, nil
		}
		pe := pageTreeEntry(ctx, alloc, doc, entries[i])
		var pageChain []resFrame
		if holder, ok := resourcesHolder(ctx, alloc, doc, pe); ok {
			res := liveDictValue(ctx, alloc, doc, holder.dict["Resources"])
			owner := resourcesOwner{node: &holder}
			pageChain = pushResFrame(nil, res, owner, resFrameKey(holder.dict, owner))
		}

		data, cerr := strictPageContentData(ctx, alloc, doc, pe.dict)
		if cerr != nil {
			doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unreadable page content",
				slog.Int("page", i+1), slog.Any("err", cerr))
			w.markChainUnsafe(ctx, pageChain)
		} else if len(data) > 0 {
			ops, perr := content.ParseStreamData(ctx, data, content.ForRepair())
			if perr != nil {
				doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unparseable page content",
					slog.Int("page", i+1), slog.Any("err", perr))
				w.markChainUnsafe(ctx, pageChain)
			} else {
				w.walkOps(ctx, ops, pageChain, nil, 0, 0)
			}
		}
		w.walkAnnotations(ctx, pe.dict)
	}

	liveCatalog := catalog.Dict
	if catRef, ok := catalogRefForFixer(ctx, doc); ok {
		if d := resolveFromAllocOrDoc(ctx, alloc, doc, catRef); d != nil {
			liveCatalog = d
		}
	}
	w.walkAcroForm(ctx, liveCatalog)

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if w.abortAll {
		return nil, nil
	}

	groups, provenIndirect, provenInline := w.candidateGroups(ctx)
	if len(groups) == 0 {
		return nil, nil
	}

	if err := pruneUnsafeSharedFF3(ctx, alloc, doc, groups, provenIndirect, provenInline); err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return nil, nil
	}

	var fixes []string
	cidSets := newCIDSetRepair(true, false)
	for _, ff3ObjNum := range slices.Sorted(maps.Keys(groups)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fix := repairOneInvisibleCFF(ctx, alloc, doc, ff3ObjNum, groups[ff3ObjNum], cidSets)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if fix != "" {
			fixes = append(fixes, fix)
		}
	}
	return fixes, nil
}

// repairOneInvisibleCFF decodes one proven invisible-only /FontFile3 CFF
// stream, synthesizes empty glyphs for the union of missing non-zero CIDs
// across all sharing fonts, writes back the compressed stream, and updates any
// pre-existing non-null /CIDSet atomically.
func repairOneInvisibleCFF(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, ff3ObjNum int, group *ff3Group, cidSets *cidSetRepair) string {
	fontData, err := decodeCompleteStream(ctx, doc, group.stream)
	if err != nil {
		doc.Logger.Debug("remediation: invisible-cff-notdef: skipping unreadable FontFile3 stream",
			slog.Int("obj", ff3ObjNum), slog.Any("err", err))
		return ""
	}
	// Bare CFF version 1.0 only (Adobe Technical Note #5176, section 6),
	// matching typography.ReadUnitsPerEm and typography.ExtractValidCIDs.
	if len(fontData) < 4 || fontData[0] != 1 || fontData[1] != 0 {
		return ""
	}
	validCIDs, err := cff.ValidCIDs(fontData)
	if err != nil {
		doc.Logger.Debug("remediation: invisible-cff-notdef: skipping unreadable CFF program",
			slog.Int("obj", ff3ObjNum), slog.Any("err", err))
		return ""
	}
	if validCIDs == nil {
		// validCIDs == nil signals a name-keyed CFF; skip cleanly.
		return ""
	}

	fdWithCIDSet := make(map[int]fdCIDSetTarget)
	for _, m := range group.members {
		hasCIDSet, err := hasLiveCIDSet(ctx, alloc, doc, m.chain.fd)
		if err != nil {
			doc.Logger.Debug("remediation: invisible-cff-notdef: skipping stream with unreadable /CIDSet",
				slog.Int("obj", ff3ObjNum), slog.Any("err", err))
			return ""
		}
		if !hasCIDSet {
			continue
		}
		if m.chain.fdRef.ObjectNum <= 0 {
			// Direct FontDescriptor with /CIDSet cannot be updated in place;
			// skip the stream rather than leave /CIDSet stale.
			doc.Logger.Debug("remediation: invisible-cff-notdef: skipping stream with direct FontDescriptor /CIDSet",
				slog.Int("obj", ff3ObjNum))
			return ""
		}
		fdWithCIDSet[m.chain.fdRef.ObjectNum] = fdCIDSetTarget{
			ref:     m.chain.fdRef,
			dict:    m.chain.fd,
			cidFont: m.chain.cidFont,
		}
	}

	unitsPerEm := compliance.FontProgramUnitsPerEm(fontData)
	fd0UPM, ok := cff.FD0UnitsPerEm(fontData)
	if !ok || unitsPerEm == 0 || fd0UPM != unitsPerEm {
		doc.Logger.Debug("remediation: invisible-cff-notdef: skipping stream whose FD 0 FontMatrix disagrees with font units-per-em",
			slog.Int("obj", ff3ObjNum), slog.Int("fd0_upm", int(fd0UPM)), slog.Int("upm", int(unitsPerEm)))
		return ""
	}
	missingRanges := make(map[uint16]cidWidthRange)
	var sweepWidthFonts []ast.PdfDict
	for _, m := range group.members {
		encFont := liveEncodingFont(ctx, alloc, doc, m.font.dict)
		widthFont := liveWidthCIDFont(alloc, m.chain.cidFont)
		usedCIDs, sweepAll, ok := decodeValidShownCIDs(ctx, doc, encFont, m.font.shown)
		if !ok {
			// When a sharing member's /Encoding cannot be decoded, compliance's
			// checkCIDFontWidths falls back to sweeping all of its /W entries,
			// so synthesizing any glyph risks introducing a width mismatch.
			doc.Logger.Debug("remediation: invisible-cff-notdef: skipping stream with undecodable member /Encoding",
				slog.Int("obj", ff3ObjNum))
			return ""
		}
		// Under a non-Identity CMap on a shared stream, one page can show
		// unmapped bytes (making type0UsedCIDs return nil and sweeping all /W
		// entries) while another page shows valid CIDs in the whole-doc batch.
		if !sweepAll && len(group.members) > 1 && hasShownBytes(m.font.shown) {
			encName, _ := document.ResolveName(ctx, doc, encFont["Encoding"])
			if encName != "Identity-H" && encName != "Identity-V" {
				sweepAll = true
			}
		}
		if sweepAll {
			sweepWidthFonts = append(sweepWidthFonts, widthFont)
		}
		for _, cid := range slices.Sorted(maps.Keys(usedCIDs)) {
			if cid == 0 || validCIDs[cid] {
				continue
			}
			mergeCIDWidthRange(missingRanges, cid, compliance.DeclaredCIDWidth(ctx, doc, widthFont, cid))
		}
	}
	if len(missingRanges) == 0 {
		return ""
	}
	for _, wf := range sweepWidthFonts {
		for _, cid := range slices.Sorted(maps.Keys(missingRanges)) {
			mergeCIDWidthRange(missingRanges, cid, compliance.DeclaredCIDWidth(ctx, doc, wf, cid))
		}
	}

	glyphs := make([]cff.EmptyCIDGlyph, 0, len(missingRanges))
	for _, cid := range slices.Sorted(maps.Keys(missingRanges)) {
		r := missingRanges[cid]
		if math.IsNaN(r.minD) || math.IsInf(r.minD, 0) || math.IsNaN(r.maxD) || math.IsInf(r.maxD, 0) {
			doc.Logger.Debug("remediation: invisible-cff-notdef: skipping CID with non-finite declared width",
				slog.Int("obj", ff3ObjNum), slog.Int("cid", int(cid)))
			continue
		}
		chosenPDF := r.minD + float64((r.maxD-r.minD)/2.0)
		if chosenPDF < 0 {
			chosenPDF = 0
		}
		if (r.minD != r.maxD && !compliance.WidthsConsistent(r.minD, r.maxD)) ||
			!compliance.WidthsConsistent(r.minD, chosenPDF) ||
			!compliance.WidthsConsistent(r.maxD, chosenPDF) {
			doc.Logger.Debug("remediation: invisible-cff-notdef: skipping CID with conflicting or unrepresentable declared widths",
				slog.Int("obj", ff3ObjNum), slog.Int("cid", int(cid)),
				slog.Float64("min_width", r.minD), slog.Float64("max_width", r.maxD))
			continue
		}
		designWidth := chosenPDF * float64(unitsPerEm) / 1000.0
		if math.IsNaN(designWidth) || math.IsInf(designWidth, 0) {
			continue
		}
		if designWidth < 0 {
			designWidth = 0
		}
		glyphs = append(glyphs, cff.EmptyCIDGlyph{CID: cid, Width: &designWidth})
	}
	if len(glyphs) == 0 {
		return ""
	}

	newCFF, changed, err := cff.AddEmptyCIDGlyphs(ctx, fontData, glyphs)
	if err != nil {
		doc.Logger.Debug("remediation: invisible-cff-notdef: skipping CFF rewrite",
			slog.Int("obj", ff3ObjNum), slog.Any("err", err))
		return ""
	}
	if !changed {
		return ""
	}

	// Verify actual synthesized advances against every showing member's
	// declared width before committing, dropping any CID whose requested width
	// fell back to defaultWidthX (for example outside Type 2 16.16 range) or
	// quantized outside the 1-unit glyph width tolerance.
	actualWidths, err := cff.CIDWidths(ctx, newCFF)
	newUPM := compliance.FontProgramUnitsPerEm(newCFF)
	if err != nil || newUPM == 0 {
		doc.Logger.Debug("remediation: invisible-cff-notdef: skipping CFF rewrite after width verification failure",
			slog.Int("obj", ff3ObjNum), slog.Int("upm", int(newUPM)), slog.Any("err", err))
		return ""
	}
	keep := make([]cff.EmptyCIDGlyph, 0, len(glyphs))
	for _, g := range glyphs {
		bw, hasWidth := actualWidths[g.CID]
		actualPDF := bw * 1000.0 / float64(newUPM)
		r := missingRanges[g.CID]
		if !hasWidth ||
			!compliance.WidthsConsistent(r.minD, actualPDF) ||
			!compliance.WidthsConsistent(r.maxD, actualPDF) {
			doc.Logger.Debug("remediation: invisible-cff-notdef: skipping CID whose synthesized width disagrees with declared width",
				slog.Int("obj", ff3ObjNum), slog.Int("cid", int(g.CID)),
				slog.Float64("min_width", r.minD), slog.Float64("max_width", r.maxD),
				slog.Float64("actual_width", actualPDF))
			continue
		}
		keep = append(keep, g)
	}
	if len(keep) == 0 {
		return ""
	}
	if len(keep) < len(glyphs) {
		newCFF, changed, err = cff.AddEmptyCIDGlyphs(ctx, fontData, keep)
		if err != nil || !changed {
			doc.Logger.Debug("remediation: invisible-cff-notdef: skipping filtered CFF rewrite",
				slog.Int("obj", ff3ObjNum), slog.Any("err", err))
			return ""
		}
		glyphs = keep
	}

	rebuilt := filter.FlateStream(stripStreamStorageKeys(group.stream.Dict, "Length1", "Length2", "Length3"), newCFF)
	if !alloc.AllocAt(ff3ObjNum, rebuilt) {
		return ""
	}

	cidSetUpdated := false
	for _, fdObjNum := range slices.Sorted(maps.Keys(fdWithCIDSet)) {
		target := fdWithCIDSet[fdObjNum]
		if cidSets.settle(ctx, doc, alloc, target.dict, target.ref, newCFF, target.cidFont) {
			cidSetUpdated = true
		}
	}

	baseName := fontBaseName(group.members[0].font.dict)
	if cidSetUpdated {
		return fmt.Sprintf("synthesized %d empty glyph(s) for invisible CFF font %s and updated /CIDSet", len(glyphs), baseName)
	}
	return fmt.Sprintf("synthesized %d empty glyph(s) for invisible CFF font %s", len(glyphs), baseName)
}

// mergeCIDWidthRange folds declared (in 1/1000 text space units) into
// ranges[cid], propagating NaN so non-finite widths never hide behind finite
// ones.
func mergeCIDWidthRange(ranges map[uint16]cidWidthRange, cid uint16, declared float64) {
	r, seen := ranges[cid]
	if !seen {
		ranges[cid] = cidWidthRange{minD: declared, maxD: declared}
		return
	}
	if declared < r.minD || math.IsNaN(declared) {
		r.minD = declared
	}
	if declared > r.maxD || math.IsNaN(declared) {
		r.maxD = declared
	}
	ranges[cid] = r
}

// decodeValidShownCIDs decodes shown through encFont's /Encoding into the set
// of valid CIDs. It returns ok=false when the encoding itself cannot be
// decoded, and sweepAll=true whenever compliance's width check can fall back
// to sweeping all /W entries on the font (decode-level .notdef or non-empty
// shown bytes decoding to no CID). When a batch decode triggers a decode-level
// .notdef (such as an odd-length Identity tail or CID > 65535), it falls back
// to per-string decoding so well-formed strings on other pages still receive
// glyph synthesis.
func decodeValidShownCIDs(ctx context.Context, doc *document.Document, encFont ast.PdfDict, shown []ast.PdfString) (cids map[uint16]bool, sweepAll, ok bool) {
	usedCIDs, decodeNotdef, ok := compliance.DecodeType0CIDs(ctx, doc, encFont, shown)
	if !ok {
		return nil, false, false
	}
	if !decodeNotdef {
		return usedCIDs, len(usedCIDs) == 0 && hasShownBytes(shown), true
	}
	out := make(map[uint16]bool)
	for _, s := range shown {
		strCIDs, strNotdef, strOK := compliance.DecodeType0CIDs(ctx, doc, encFont, []ast.PdfString{s})
		if !strOK || strNotdef {
			continue
		}
		for cid := range strCIDs {
			out[cid] = true
		}
	}
	return out, true, true
}

// hasLiveCIDSet reports whether fd carries a non-null /CIDSet entry (ISO
// 32000-1, 7.3.7 and 7.3.10: null and dangling indirect references count as
// absent).
func hasLiveCIDSet(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, fd ast.PdfDict) (bool, error) {
	raw, ok := fd["CIDSet"]
	if !ok || isNullOrNilObj(raw) {
		return false, nil
	}
	resolved, err := resolveLiveObject(ctx, alloc, doc, raw)
	if err != nil {
		if errors.Is(err, document.ErrObjectNotFound) {
			return false, nil //nolint:nilerr // ISO 32000-1, 7.3.10 treats an undefined indirect reference as null (absent).
		}
		return false, err
	}
	return !isNullOrNilObj(resolved), nil
}

// decodeCompleteStream decodes stream and returns an error if decoding fails
// or any filter was skipped or cut short at damaged data.
func decodeCompleteStream(ctx context.Context, doc *document.Document, stream ast.PdfStream) ([]byte, error) {
	if stream.Dict == nil {
		return nil, errors.New("stream has nil dictionary")
	}
	data, report, err := doc.DecodeStreamReport(ctx, stream)
	if err != nil {
		return nil, fmt.Errorf("decoding stream: %w", err)
	}
	if report.Incomplete() {
		return nil, errors.New("stream decode was incomplete")
	}
	return data, nil
}

// liveWidthCIDFont returns cidFont with pending /W or /DW indirect references
// substituted inline so [compliance.DeclaredCIDWidth] reads earlier repairs.
func liveWidthCIDFont(alloc *writer.ObjAllocator, cidFont ast.PdfDict) ast.PdfDict {
	var out ast.PdfDict
	for _, key := range []ast.PdfName{"W", "DW"} {
		ref, ok := cidFont[key].(ast.PdfIndirectRef)
		if !ok || ref.ObjectNum <= 0 {
			continue
		}
		pending, exists := alloc.Pending()[ref.ObjectNum]
		if !exists {
			continue
		}
		if out == nil {
			out = maps.Clone(cidFont)
		}
		out[key] = pending
	}
	if out != nil {
		return out
	}
	return cidFont
}
