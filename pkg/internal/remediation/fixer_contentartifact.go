package remediation

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// fixContentArtifact repairs the tagged pages whose author left part of what
// they paint outside the structure. ISO 14289-1, 7.1 t3 and ISO 14289-2, 8.2.2
// t1 require each piece of content to be tagged or marked as an artifact, and
// ISO 14289-1, 7.1 requires real content to be tagged: an artifact is what is
// not real content, the page furniture and the decoration of a layout (ISO
// 32000-1, 14.8.2.2). The content-tag fixer tags the pages that hold no marked
// content at all; this one repairs the pages whose author tagged some of it.
//
// A page counts as tagged when one of its sequences carries an /MCID. A page
// whose sequences carry none, optional content alone for instance, has no
// tagged content to read the rest against, and is left as it is.
//
// Content is tagged or exempt inside a sequence with an /MCID or an /Artifact
// one. What a tagged page paints outside both is read in runs: a text run, a
// text-showing operator or the Do of a form that paints text and marks
// nothing, and a graphics run, a path from its first construction operator to
// the one that paints it (ISO 32000-1, 14.6 places marked content between
// graphics objects, never inside a path), a shading, an inline image, or the
// Do of an image or of a form that paints no text. Consecutive operators of one
// kind share a run while no text object, graphics state save or restore, or
// other sequence starts or ends between them, so a run never straddles one. A
// form that opens marked content of its own stays as it is: an artifact around
// tagged content fails ISO 14289-1, 7.1 t2.
//
// Each run takes the marking of what it is:
//   - A graphics run is decoration, rules, borders and backgrounds, and goes in
//     an /Artifact sequence. An image the author left untagged on a page they
//     tagged stays decoration too: no text is in it.
//   - A text run that is page furniture, a running header, footer or page
//     number ([untaggedFurniture]), goes in a pagination artifact sequence, as
//     auto-tagging marks furniture (ISO 32000-1, 14.8.2.2.2).
//   - Any other text run is real content and is tagged: it goes in a /P
//     sequence with an /MCID of its own, and the runs of one block share one /P
//     structure element placed in the tree as the page draws it, or by its
//     position on the page when it is drawn out of the flow of the tagged
//     text ([untaggedBlocks], [placeUntaggedBlocks]).
//   - A text run that cannot be tagged faithfully stays as it is, and its
//     finding stays a residual: on a page whose content stream other pages
//     share, which one set of /MCID values cannot serve; on a page whose
//     /ParentTree entry is no array, or that has none and a /ParentTree with
//     /Kids to put one in; and a run whose glyphs map to no character,
//     the pictures of a Type 3 font among them, which no reader can tell from
//     decoration.
//
// Read in the tree or as furniture, the text a reader is given is the text the
// page shows: no text run becomes a plain artifact.
//
// The markers go between the operators in the page's bytes, which are kept as
// they are, in one new stream. Pages sharing one /Contents object share it, as
// with the content-tag fixer ([fixContentTag]). Pages alone are repaired:
// content a form paints outside its own sequences takes the marking around its
// Do.
//
// It shares [matchContentTag], the matcher of the findings it repairs, and
// runs after the content-tag and marked-content-close fixers, whose rewrites
// it reads.
//
// See https://github.com/gotenberg/gotenberg/issues/1772: Chromium's tagged
// output leaves its header and footer templates, and the borders CSS draws,
// outside the structure. Its templates repeat at one place on every page, and
// its borders are paths.
//
// # Corpus evidence
//
//   - litho forbidden_mix.pdf: its only sequence is an /OC one, so it tags
//     nothing, and marking its text as an artifact would hide it.
//   - facturx v1__correct_Intarsys_ZUGFeRD_1p0_BASIC_Einfach.pdf: the producer
//     tagged 11 paragraphs of an invoice; marking the rest as artifacts took
//     1,136 characters of page 1 down to 256 in the text a reader is given,
//     the addresses and the amounts among them, in an output that claimed
//     PDF/UA-1.
//   - pdfjs bug858128.pdf: its tree holds 19 Figures and no text, and every
//     page's text became an artifact.
func fixContentArtifact(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ Options, _ []compliance.Violation, _ string) ([]string, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, nil //nolint:nilerr // No catalog holds no content to mark; validation reports the broken document.
	}
	if _, tagged := catalog.Dict["StructTreeRoot"]; !tagged {
		return nil, nil
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return nil, nil //nolint:nilerr // No page tree holds no content to mark; validation reports the broken document.
	}

	tree := readUntaggedTree(ctx, alloc, doc)
	namers := contentsNamers(ctx, alloc, doc, pages)
	var read []*untaggedPage
	// rest lists the pages with content that hold nothing to repair, whose
	// margin lines the furniture pass may read.
	var rest []int
	for pi, page := range pages {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if page.Ref.ObjectNum == 0 {
			continue
		}
		pageDict := livePageDict(ctx, alloc, doc, page)
		contentsObj, ok := pageDict["Contents"]
		if !ok {
			continue
		}
		contentsRef, isRef := contentsObj.(ast.PdfIndirectRef)
		data, err := liveContentBytes(ctx, alloc, doc, contentsObj)
		if err != nil || len(data) == 0 {
			continue
		}
		res, _ := document.ResolveDict(ctx, doc, pageDict["Resources"])
		if res == nil {
			res = page.DrawResources
		}
		scan, ok := scanUnmarkedContent(ctx, doc, data, res)
		if !ok {
			rest = append(rest, pi)
			continue
		}
		up := readUntaggedPage(ctx, alloc, doc, page, pi, scan)
		up.dict = pageDict
		up.shared = isRef && namers[contentsRef.ObjectNum] > 1
		if isRef {
			up.contentsNum = contentsRef.ObjectNum
		}
		up.key, up.slots = tree.pageSlots(ctx, doc, pageDict)
		up.unregistered = up.slots == nil && tree.flat && !tree.registered(ctx, doc, pageDict)
		read = append(read, up)
	}
	if len(read) == 0 {
		return nil, nil
	}

	// The pages with nothing to repair are read only when a margin line
	// could be furniture: a running head must repeat on most pages that
	// show text, theirs among them.
	var others []marginPage
	if hasFurnitureCandidate(read) {
		for _, pi := range rest {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			page := pages[pi]
			if mp, shows := readMarginPage(ctx, alloc, doc, page, livePageDict(ctx, alloc, doc, page), pi); shows {
				others = append(others, mp)
			}
		}
	}
	untaggedFurniture(read, others)
	blocks := untaggedBlocks(ctx, read, tree)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tagged := placeUntaggedBlocks(ctx, alloc, doc, tree, blocks)

	markedContents := make(map[int]ast.PdfObject)
	taggedPages := make(map[int]bool)
	artifacted := make(map[int]bool)
	for _, up := range read {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if marked, done := markedContents[up.contentsNum]; up.shared && done {
			setPageContents(alloc, up.page, up.dict, marked)
			artifacted[up.index] = true
			continue
		}
		data, err := liveContentBytes(ctx, alloc, doc, up.dict["Contents"])
		if err != nil || len(data) == 0 {
			continue
		}
		body, ok := markUnmarkedRuns(data, up.runs)
		if !ok {
			continue
		}
		contents := alloc.Alloc(filter.FlateStream(nil, body))
		if up.shared {
			markedContents[up.contentsNum] = contents
		}
		setPageContents(alloc, up.page, up.dict, contents)
		for _, r := range up.runs {
			switch r.mark {
			case markTag:
				taggedPages[up.index] = true
			case markArtifact, markHeader, markFooter:
				artifacted[up.index] = true
			case markNone:
			}
		}
	}
	var descs []string
	if n := len(artifacted); n > 0 {
		descs = append(descs, fmt.Sprintf("marked the untagged decoration and page furniture of %d tagged page(s) as artifacts", n))
	}
	if tagged > 0 {
		descs = append(descs, fmt.Sprintf("tagged %d untagged text block(s) of %d tagged page(s) as paragraphs", tagged, len(taggedPages)))
	}
	return descs, nil
}

// runKind is what an unmarked run paints.
type runKind int

const (
	// runGraphics paints no text.
	runGraphics runKind = iota
	// runText shows text.
	runText
	// runForm is the Do of a form that marks nothing: text or graphics,
	// as what it paints says ([readUntaggedPage]).
	runForm
)

// runMark is the marking an unmarked run takes.
type runMark int

const (
	// markArtifact wraps the run in an /Artifact BMC sequence.
	markArtifact runMark = iota
	// markHeader and markFooter wrap it in a pagination artifact sequence.
	markHeader
	markFooter
	// markTag wraps it in a /P sequence with the run's /MCID.
	markTag
	// markNone leaves it as it is: its finding stays a residual.
	markNone
)

// unmarkedRun is a run of operations a tagged page paints outside every
// tagged and /Artifact sequence.
type unmarkedRun struct {
	// first and last are the indexes of its operations.
	first, last int
	kind        runKind
	// joins reports that the run follows the one before it with nothing
	// between them that a sequence may not straddle, so two graphics runs
	// can share one sequence.
	joins bool
	// segment counts the tagged sequences opened or closed before the run:
	// runs of one segment have no tagged content between them.
	segment int
	// anchor is the /MCID of the last tagged sequence opened before the run,
	// -1 when none was, and next the /MCID of the first one opened after it,
	// -1 when none is.
	anchor, next int
}

// unmarkedScan is what [scanUnmarkedContent] reads of a tagged page's content.
type unmarkedScan struct {
	ops    []content.Operation
	ranges []content.ByteRange
	runs   []unmarkedRun
	// maxMCID is the highest /MCID the content carries, firstMCID the first
	// in content order.
	maxMCID, firstMCID int
}

// scanUnmarkedContent returns the runs data paints outside every tagged and
// /Artifact sequence, and whether it read a tagged page holding one. Content
// that holds no tagged sequence reads as nothing to do, and so does content
// that leaves a sequence open, which is the marked-content-close fixer's.
func scanUnmarkedContent(ctx context.Context, doc *document.Document, data []byte, res ast.PdfDict) (*unmarkedScan, bool) {
	ops, ranges, err := content.ParseStreamDataWithOffsets(ctx, data, content.ForRepair())
	if err != nil || len(ops) != len(ranges) {
		doc.Logger.Debug("remediation: content-artifact skipped an unparsable page", slog.Any("err", err))
		return nil, false
	}
	if tail, open := content.UnclosedMarkedContent(ops); open > 0 || tail < len(ops) {
		return nil, false
	}

	scan := &unmarkedScan{ops: ops, ranges: ranges, maxMCID: -1, firstMCID: -1}
	// levels holds, per open sequence, whether it or one around it is tagged,
	// by an /MCID, or an /Artifact, and whether it carries an /MCID itself:
	// what lies in a covered sequence is tagged or exempt already. Another
	// sequence, an /OC one among them, tags nothing (ISO 32000-1, 14.7.4.2),
	// so what it holds is marked inside it.
	type level struct{ covered, tags bool }
	var levels []level
	tagged := false
	segment, anchor := 0, -1
	// named counts the runs whose next tagged sequence is read.
	named := 0
	pathStart := -1
	runOpen := false
	extend := func(start, end int, kind runKind) {
		if n := len(scan.runs); runOpen && kind != runForm && scan.runs[n-1].kind == kind {
			scan.runs[n-1].last = end
			return
		}
		scan.runs = append(scan.runs, unmarkedRun{first: start, last: end, kind: kind, joins: runOpen, segment: segment, anchor: anchor, next: -1})
		runOpen = true
	}
	for i, op := range ops {
		if i%spliceCheckInterval == 0 && ctx.Err() != nil {
			return nil, false
		}
		switch op.Operator {
		case "BMC", "BDC":
			mcid, hasMCID := -1, false
			if op.Operator == "BDC" {
				mcid, hasMCID = markedContentMCID(ctx, doc, res, op)
			}
			if hasMCID {
				tagged = true
				segment++
				anchor = mcid
				for k := named; k < len(scan.runs); k++ {
					scan.runs[k].next = mcid
				}
				named = len(scan.runs)
				scan.maxMCID = max(scan.maxMCID, mcid)
				if scan.firstMCID < 0 {
					scan.firstMCID = mcid
				}
			}
			var tag ast.PdfName
			if len(op.Operands) > 0 {
				tag, _ = op.Operands[0].(ast.PdfName)
			}
			covered := hasMCID || tag == "Artifact"
			if n := len(levels); n > 0 && levels[n-1].covered {
				covered = true
			}
			levels = append(levels, level{covered: covered, tags: hasMCID})
			runOpen = false
			pathStart = -1
			continue
		case "EMC":
			if n := len(levels); n > 0 {
				if levels[n-1].tags {
					segment++
				}
				levels = levels[:n-1]
			}
			runOpen = false
			pathStart = -1
			continue
		case "BT", "ET", "q", "Q":
			runOpen = false
			continue
		}
		if n := len(levels); n > 0 && levels[n-1].covered {
			pathStart = -1
			continue
		}
		switch op.Operator {
		case "m", "re":
			if pathStart < 0 {
				pathStart = i
			}
		case "l", "c", "v", "y", "h", "W", "W*":
			if pathStart < 0 {
				pathStart = i
			}
		case "n":
			pathStart = -1
		case "f", "F", "f*", "S", "s", "B", "B*", "b", "b*":
			start := i
			if pathStart >= 0 {
				start = pathStart
			}
			pathStart = -1
			extend(start, i, runGraphics)
		case "Tj", "TJ", "'", "\"":
			extend(i, i, runText)
		case "sh", "BI":
			extend(i, i, runGraphics)
		case "Do":
			if formMarksContent(ctx, doc, res, op, 0, map[int]bool{}) {
				runOpen = false
				continue
			}
			if drawsForm(ctx, doc, res, op) {
				extend(i, i, runForm)
				continue
			}
			extend(i, i, runGraphics)
		}
	}
	if !tagged || len(scan.runs) == 0 {
		return nil, false
	}
	return scan, true
}

// markUnmarkedRuns returns data with each run wrapped in the sequence its mark
// names, consecutive artifact runs that join sharing one, and whether it
// wrapped any.
func markUnmarkedRuns(data []byte, runs []pageRun) ([]byte, bool) {
	const closing = "\nEMC\n"
	out := make([]byte, 0, len(data)+len(runs)*48)
	last := 0
	wrapped := false
	for i := 0; i < len(runs); i++ {
		r := runs[i]
		if r.mark == markNone {
			continue
		}
		end := r.end
		if r.mark == markArtifact {
			for i+1 < len(runs) && runs[i+1].mark == markArtifact && runs[i+1].joins {
				i++
				end = runs[i].end
			}
		}
		if r.start < last || end > len(data) || r.start > end {
			return nil, false
		}
		out = append(out, data[last:r.start]...)
		switch r.mark {
		case markHeader:
			out = append(out, "\n/Artifact <</Type /Pagination /Subtype /Header>> BDC\n"...)
		case markFooter:
			out = append(out, "\n/Artifact <</Type /Pagination /Subtype /Footer>> BDC\n"...)
		case markTag:
			out = append(out, fmt.Sprintf("\n/P <</MCID %d>> BDC\n", r.mcid)...)
		case markArtifact:
			out = append(out, "\n/Artifact BMC\n"...)
		case markNone:
			// A run left as it is was passed over above.
			continue
		}
		out = append(out, data[r.start:end]...)
		out = append(out, closing...)
		last = end
		wrapped = true
	}
	if !wrapped {
		return nil, false
	}
	out = append(out, data[last:]...)
	return out, true
}

// markedContentMCID returns the /MCID the BDC op carries, in its property list
// written inline or named from the /Properties of res (ISO 32000-1, 14.6.2),
// and whether it carries one. A value that is no integer in range carries one
// all the same, read as -1.
func markedContentMCID(ctx context.Context, doc *document.Document, res ast.PdfDict, op content.Operation) (int, bool) {
	if len(op.Operands) < 2 {
		return -1, false
	}
	props, _ := document.ResolveDict(ctx, doc, op.Operands[1])
	if name, ok := op.Operands[1].(ast.PdfName); ok && res != nil {
		named, _ := document.ResolveDict(ctx, doc, res["Properties"])
		props, _ = document.ResolveDict(ctx, doc, named[name])
	}
	v, ok := props["MCID"]
	if !ok {
		return -1, false
	}
	n, isInt := v.(ast.PdfInt)
	if !isInt || n < 0 || n > maxParentTreeMCID {
		return -1, true
	}
	return intconv.Clamp(n), true
}

// drawsForm reports whether the Do op draws a form XObject res names.
func drawsForm(ctx context.Context, doc *document.Document, res ast.PdfDict, op content.Operation) bool {
	if res == nil || len(op.Operands) < 1 {
		return false
	}
	name, ok := op.Operands[0].(ast.PdfName)
	if !ok {
		return false
	}
	xobjects, _ := document.ResolveDict(ctx, doc, res["XObject"])
	if xobjects == nil {
		return false
	}
	stream, err := document.ResolveStream(ctx, doc, xobjects[name])
	if err != nil || stream.Dict == nil {
		return false
	}
	subtype, _ := document.ResolveName(ctx, doc, stream.Dict["Subtype"])
	return subtype == "Form"
}

// maxArtifactFormDepth bounds how deep [formMarksContent] reads forms that
// draw forms. A form past it reads as marking content, and is left unwrapped.
const maxArtifactFormDepth = 16

// formMarksContent reports whether the Do op draws a form XObject that opens
// marked content, in its own content or in a form it draws. An image, or a
// name res does not resolve, marks nothing. A form it cannot read reads as
// marking content, so that no artifact is put around content that may be
// tagged.
func formMarksContent(ctx context.Context, doc *document.Document, res ast.PdfDict, op content.Operation, depth int, onChain map[int]bool) bool {
	if res == nil || len(op.Operands) < 1 {
		return false
	}
	name, ok := op.Operands[0].(ast.PdfName)
	if !ok {
		return false
	}
	xobjects, _ := document.ResolveDict(ctx, doc, res["XObject"])
	if xobjects == nil {
		return false
	}
	obj, ok := xobjects[name]
	if !ok {
		return false
	}
	stream, err := document.ResolveStream(ctx, doc, obj)
	if err != nil || stream.Dict == nil {
		return false
	}
	if subtype, _ := document.ResolveName(ctx, doc, stream.Dict["Subtype"]); subtype != "Form" {
		return false
	}
	if depth >= maxArtifactFormDepth {
		return true
	}
	if ref, isRef := obj.(ast.PdfIndirectRef); isRef {
		if onChain[ref.ObjectNum] {
			return false
		}
		onChain[ref.ObjectNum] = true
		defer delete(onChain, ref.ObjectNum)
	}
	data, err := doc.DecodeStream(ctx, stream)
	if err != nil {
		return true
	}
	ops, err := content.ParseStreamData(ctx, data, content.ForRepair())
	if err != nil {
		return true
	}
	// A form with no /Resources of its own resolves the names it uses in the
	// resources of the stream that draws it.
	formRes, _ := document.ResolveDict(ctx, doc, stream.Dict["Resources"])
	if formRes == nil {
		formRes = res
	}
	for _, inner := range ops {
		switch inner.Operator {
		case "BMC", "BDC":
			return true
		case "Do":
			if formMarksContent(ctx, doc, formRes, inner, depth+1, onChain) {
				return true
			}
		}
	}
	return false
}
