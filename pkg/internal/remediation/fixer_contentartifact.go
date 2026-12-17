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
)

// fixContentArtifact marks as artifacts the content a tagged page paints
// outside every tagged sequence. ISO 14289-1, 7.1 t3 and ISO 14289-2, 8.2.2 t1
// require each piece of content to be tagged or marked as an artifact. The
// content-tag fixer tags the pages that hold no marked content at all, so this
// one repairs the pages whose author tagged some of it: what they tagged is
// the page's real content, and what they left out of the structure is what
// assistive technology, which reads the structure tree, already skips. Marking
// it as an artifact states what the reader already does, and changes nothing
// it reads. Running headers and footers, and the borders and backgrounds of a
// layout, are artifacts in ISO 32000-1, 14.8.2.2.
//
// A page counts as tagged when one of its sequences carries an /MCID. A page
// whose sequences carry none, optional content alone for instance, has no
// tagged content to read the rest against, and is left as it is: marking all
// it paints as artifacts would hide it from the reader.
//
// Content is tagged or exempt inside a sequence with an /MCID or an /Artifact
// one. Each painting operator outside both goes in an /Artifact BMC sequence,
// inside any other sequence around it, an /OC one among them: a text-showing
// operator, a path from its first construction operator to the one that
// paints it (ISO 32000-1, 14.6 places marked content between graphics
// objects, never inside a path), a shading, an inline image, and the Do of an
// image or of a form that marks nothing. A form that opens marked content of
// its own stays as it is: an artifact around tagged content fails ISO
// 14289-1, 7.1 t2. Consecutive operators share one sequence while no text
// object, graphics state save or restore, or other sequence starts or ends
// between them, so a sequence never straddles one.
//
// The markers go between the operators in the page's bytes, which are kept as
// they are, in one new stream. Pages sharing one /Contents object share it,
// as with the content-tag fixer ([fixContentTag]). Pages alone are repaired:
// content a form paints outside its own sequences takes the marking around
// its Do, which this fixer gives it when the form marks nothing.
//
// It shares [matchContentTag], the matcher of the findings it repairs, and
// runs after the content-tag and marked-content-close fixers, whose rewrites
// it reads.
//
// See https://github.com/gotenberg/gotenberg/issues/1772: Chromium's tagged
// output leaves its header and footer templates, and the borders CSS draws,
// outside the structure.
//
// # Corpus evidence
//
//   - litho forbidden_mix.pdf: its only sequence is an /OC one, so it tags
//     nothing, and marking its text as an artifact would hide it.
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

	namers := contentsNamers(ctx, alloc, doc, pages)
	markedContents := make(map[int]ast.PdfObject)
	var count int
	for _, page := range pages {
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
		shared := isRef && namers[contentsRef.ObjectNum] > 1
		if marked, done := markedContents[contentsRef.ObjectNum]; shared && done {
			setPageContents(alloc, page, pageDict, marked)
			count++
			continue
		}
		data, err := liveContentBytes(ctx, alloc, doc, contentsObj)
		if err != nil || len(data) == 0 {
			continue
		}
		res, _ := document.ResolveDict(ctx, doc, pageDict["Resources"])
		if res == nil {
			res = page.DrawResources
		}
		body, ok := artifactUnmarkedContent(ctx, doc, data, res)
		if !ok {
			continue
		}
		contents := alloc.Alloc(filter.FlateStream(nil, body))
		if shared {
			markedContents[contentsRef.ObjectNum] = contents
		}
		setPageContents(alloc, page, pageDict, contents)
		count++
	}
	if count == 0 {
		return nil, nil
	}
	return []string{fmt.Sprintf("marked the untagged content of %d tagged page(s) as artifacts", count)}, nil
}

// artifactUnmarkedContent returns data with the painting operators it holds
// outside every tagged and /Artifact sequence wrapped in /Artifact sequences,
// and whether it wrapped any. Content that holds no tagged sequence reads as
// no change, and so does content that leaves a sequence open, which is the
// marked-content-close fixer's.
func artifactUnmarkedContent(ctx context.Context, doc *document.Document, data []byte, res ast.PdfDict) ([]byte, bool) {
	ops, ranges, err := content.ParseStreamDataWithOffsets(ctx, data, content.ForRepair())
	if err != nil || len(ops) != len(ranges) {
		doc.Logger.Debug("remediation: content-artifact skipped an unparsable page", slog.Any("err", err))
		return nil, false
	}
	if tail, open := content.UnclosedMarkedContent(ops); open > 0 || tail < len(ops) {
		return nil, false
	}

	// spans holds the [start, end] operator indexes of each run to wrap.
	var spans [][2]int
	// covered holds, per open sequence, whether it or one around it is
	// tagged, by an /MCID, or an /Artifact: what lies in such a sequence is
	// tagged or exempt already. Another sequence, an /OC one among them,
	// tags nothing (ISO 32000-1, 14.7.4.2), so what it holds is wrapped
	// inside it.
	var covered []bool
	tagged := false
	pathStart := -1
	runOpen := false
	extend := func(start, end int) {
		if runOpen {
			spans[len(spans)-1][1] = end
			return
		}
		spans = append(spans, [2]int{start, end})
		runOpen = true
	}
	for i, op := range ops {
		if i%spliceCheckInterval == 0 && ctx.Err() != nil {
			return nil, false
		}
		switch op.Operator {
		case "BMC", "BDC":
			hasMCID := op.Operator == "BDC" && markedContentHasMCID(ctx, doc, res, op)
			tagged = tagged || hasMCID
			var tag ast.PdfName
			if len(op.Operands) > 0 {
				tag, _ = op.Operands[0].(ast.PdfName)
			}
			level := hasMCID || tag == "Artifact"
			if n := len(covered); n > 0 && covered[n-1] {
				level = true
			}
			covered = append(covered, level)
			runOpen = false
			pathStart = -1
			continue
		case "EMC":
			if n := len(covered); n > 0 {
				covered = covered[:n-1]
			}
			runOpen = false
			pathStart = -1
			continue
		case "BT", "ET", "q", "Q":
			runOpen = false
			continue
		}
		if n := len(covered); n > 0 && covered[n-1] {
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
			extend(start, i)
		case "Tj", "TJ", "'", "\"", "sh", "BI":
			extend(i, i)
		case "Do":
			if formMarksContent(ctx, doc, res, op, 0, map[int]bool{}) {
				runOpen = false
				continue
			}
			extend(i, i)
		}
	}
	if !tagged || len(spans) == 0 {
		return nil, false
	}

	const open, closing = "\n/Artifact BMC\n", "\nEMC\n"
	out := make([]byte, 0, len(data)+len(spans)*(len(open)+len(closing)))
	last := 0
	for _, s := range spans {
		start, end := ranges[s[0]].Start, ranges[s[1]].End
		out = append(out, data[last:start]...)
		out = append(out, open...)
		out = append(out, data[start:end]...)
		out = append(out, closing...)
		last = end
	}
	out = append(out, data[last:]...)
	return out, true
}

// markedContentHasMCID reports whether the BDC op carries an /MCID, in its
// property list written inline or named from the /Properties of res (ISO
// 32000-1, 14.6.2).
func markedContentHasMCID(ctx context.Context, doc *document.Document, res ast.PdfDict, op content.Operation) bool {
	if len(op.Operands) < 2 {
		return false
	}
	props, _ := document.ResolveDict(ctx, doc, op.Operands[1])
	if name, ok := op.Operands[1].(ast.PdfName); ok && res != nil {
		named, _ := document.ResolveDict(ctx, doc, res["Properties"])
		props, _ = document.ResolveDict(ctx, doc, named[name])
	}
	_, ok := props["MCID"]
	return ok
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
