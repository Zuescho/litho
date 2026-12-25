package compliance

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// pagePart is one stream of a page's /Contents array that more than one
// page names: a letterhead, a watermark or a background a producer writes once
// and lists in every page's array. ISO 32000-1, 7.8.2 makes the streams of
// such an array one content cut into parts, so each page reads its own whole,
// and veraPDF judges each page's whole content (see [markJudgedContents]): two
// pages whose arrays share a stream fail each test it fails once each. What
// the stream is, though, is the same on every page: its decoded bytes, and the
// operations it parses to when it ends between two operations. A part holds
// those once for the run: reading each page's array whole would decode,
// parse and keep the shared stream once a page, in time and memory the pages
// times the stream.
//
// A page whose array names one is a composed page: it holds its parts, the
// shared ones by reference, and no whole copy of its content
// ([pageCtx.parts]). Its operations are its parts' operations end to end when
// that reading is the whole content's ([composeParts]), else the whole
// content's, read again; either way they are built when a check asks for them
// and kept by the run's bounded cache, not by the page ([pageReadings]). A
// stream of the page's own is a part too, kept by the page as the entry that
// names it alone, and decoded and parsed again for each reading
// ([readParts]).
//
// # Corpus evidence
//
//   - probe, pdf: 30 pages whose arrays list one letterhead of 1 MB, 157,000
//     operations, before a stream of their own took 1.3 GiB of resident
//     memory at PDF/UA-1 and 650 MiB at PDF/A-2b, each page keeping its whole
//     content and its operations; 100 such pages take 234 and 321 MiB, and
//     every rule fails as often, whether the letterhead comes first, last or
//     between two streams of the page's own, or ends inside an operation.
type pagePart struct {
	ref ast.PdfIndirectRef
	// item is the /Contents array entry the part was read from.
	item ast.PdfObject
	// shared is true for a part more than one page names, which keeps its
	// bytes and its reading for the run; a part of one page's own keeps
	// neither once its page is collected ([readParts]).
	shared bool

	decode sync.Once
	// data is the stream's decoded bytes and the newline that
	// [readPageContentBytes] writes after each part, nil when veraPDF reads no
	// operator from it or it is no stream.
	data []byte

	parse  sync.Once
	parsed partContent

	probe sync.Once
	// ends is true when the part, read alone, ends between two operations:
	// every byte after its last operator is white space, so no operand, array,
	// string or reading past a stray "]" reaches the part after it.
	ends bool
}

// partContent is what [content.ParseStreamDataForCompliance] reads from a
// content: what [content.ParseStreamDataWithOverflows] and
// [content.ParseStreamData] read from it too, and its format violations.
type partContent struct {
	ops       []content.Operation
	overflows []float64
	format    []content.FormatViolation
	err       error
	// inline is true when the content holds an inline image, whose data a
	// reading of a whole content the part is cut from ends by offsets into it
	// ([content.ParseStreamDataForCompliance]).
	inline bool
	// kept is the memory a page's reading keeps alive beside what the run
	// keeps for its shared parts, which [pageReadings] counts: its
	// [readingBytes], less the operands it shares with a shared part.
	kept int64
}

// shareParts records in set every stream more than one of pages names in its
// /Contents, whole or in an array, when some page names one in an array: those
// are the parts a composed page reads ([pagePart]).
func shareParts(ctx context.Context, doc *document.Document, set *sharedPageContents, pages []pageObject) {
	named := make(map[int]int)
	inArray := false
	for _, p := range pages {
		if ctx.Err() != nil {
			return
		}
		refs, array := contentStreamRefs(ctx, doc, p.dict["Contents"])
		inArray = inArray || array
		for _, ref := range refs {
			named[ref.ObjectNum]++
		}
	}
	if !inArray {
		return
	}
	for num, n := range named {
		if n < 2 {
			continue
		}
		if set.parts == nil {
			set.parts = make(map[int]*pagePart)
		}
		set.parts[num] = &pagePart{ref: ast.PdfIndirectRef{ObjectNum: num}, shared: true}
	}
}

// contentStreamRefs returns the references a page's /Contents names its
// streams by, each once, and whether it names them in an array. A
// /Contents that is a reference names itself when it resolves to no array.
func contentStreamRefs(ctx context.Context, doc *document.Document, contents ast.PdfObject) ([]ast.PdfIndirectRef, bool) {
	arr, ok := contents.(ast.PdfArray)
	if !ok {
		ref, isRef := contents.(ast.PdfIndirectRef)
		if !isRef {
			return nil, false
		}
		resolved, err := document.ResolveObject(ctx, doc, ref)
		if err != nil {
			return nil, false
		}
		if arr, ok = resolved.(ast.PdfArray); !ok {
			return []ast.PdfIndirectRef{ref}, false
		}
	}
	refs := make([]ast.PdfIndirectRef, 0, len(arr))
	seen := make(map[int]bool, len(arr))
	for _, item := range arr {
		if ref, isRef := item.(ast.PdfIndirectRef); isRef && !seen[ref.ObjectNum] {
			seen[ref.ObjectNum] = true
			refs = append(refs, ref)
		}
	}
	return refs, true
}

// composedParts returns the parts of page's content when it is a composed
// page, an array that names shared parts ([pagePart]) holding at least
// [MinSharedPartBytes] decoded bytes and that no other page names whole, with
// true; false for any other page, which
// [readPageContentBytes] reads whole. The parts are the streams
// [readPageContentBytes] reads, in its order, the shared ones from the run's
// set and the others decoded here. An error is the one
// [readPageContentBytes] gives the same page.
func composedParts(ctx context.Context, doc *document.Document, page ast.PdfDict) ([]*pagePart, bool, error) {
	set, _ := ctx.Value(sharedPageContentsKey{}).(*sharedPageContents)
	if set == nil || set.parts == nil {
		return nil, false, nil
	}
	contents := page["Contents"]
	if key, ok := pageContentKey(contents); ok && set.byKey[key] != nil {
		return nil, false, nil
	}
	arr, ok := contents.(ast.PdfArray)
	if !ok {
		ref, isRef := contents.(ast.PdfIndirectRef)
		if !isRef {
			return nil, false, nil
		}
		resolved, err := document.ResolveObject(ctx, doc, ref)
		if err != nil {
			return nil, false, nil //nolint:nilerr // A /Contents that does not resolve is no composed page; readPageContentBytes reads it and reports the error.
		}
		if arr, ok = resolved.(ast.PdfArray); !ok {
			return nil, false, nil
		}
	}
	shares := false
	for _, item := range arr {
		if ref, isRef := item.(ast.PdfIndirectRef); isRef && set.parts[ref.ObjectNum] != nil {
			shares = true
			break
		}
	}
	if !shares || sharedPartBytes(ctx, doc, set, arr) < MinSharedPartBytes {
		return nil, false, nil
	}

	// The reading of readPageContentBytes, part by part: a stream the array
	// lists again is read where it is first listed, an entry that is no
	// stream and a stream veraPDF reads no operator from add nothing, and the
	// sum is bounded by the page budget.
	var parts []*pagePart
	listed := make(map[int]bool, len(arr))
	size := int64(0)
	for _, item := range arr {
		ref, isRef := item.(ast.PdfIndirectRef)
		if isRef {
			if listed[ref.ObjectNum] {
				continue
			}
			listed[ref.ObjectNum] = true
		}
		part := set.parts[ref.ObjectNum]
		if !isRef || part == nil {
			part = &pagePart{ref: ref, item: item}
			if !isRef {
				part.ref = ast.PdfIndirectRef{}
			}
			part.read(ctx, doc, item)
		} else {
			part.decode.Do(func() { part.read(ctx, doc, ref) })
		}
		if err := ctx.Err(); err != nil {
			return nil, true, err
		}
		if part.data == nil {
			continue
		}
		parts = append(parts, part)
		size += int64(len(part.data))
		if limit := limits.MaxPageContentBytes(doc.Limits()); size > limit {
			noteUnchecked(ctx, pageContentUnchecked(limit))
			return nil, true, fmt.Errorf("%w of %d bytes", limits.ErrPageContentTooLarge, limit)
		}
	}
	return parts, true, nil
}

// MinSharedPartBytes is how many decoded bytes the streams a page's /Contents
// array shares with other pages hold at least for the page to be read, and
// repaired by remediation, stream by stream rather than whole. Not
// spec-mandated: reading a page as parts saves decoding and parsing a large
// shared stream, a letterhead, a watermark or a background, once a page, and
// costs a probe of each cut and a composition of the parts' operations on
// every reading; a repair stream by stream keeps each stream an object of its
// own, where the whole repair writes one copy. Below 1 KiB the shared streams
// cost less read and copied with each page than the parts cost, and a real
// letterhead holds more.
const MinSharedPartBytes = 1 << 10

// sharedPartBytes returns the decoded bytes the shared parts of set that arr
// names hold, each counted once. Each is decoded once for the run, as a
// composed page reads it ([pagePart.read]).
func sharedPartBytes(ctx context.Context, doc *document.Document, set *sharedPageContents, arr ast.PdfArray) int {
	n := 0
	counted := make(map[int]bool, len(arr))
	for _, item := range arr {
		ref, isRef := item.(ast.PdfIndirectRef)
		if !isRef || counted[ref.ObjectNum] {
			continue
		}
		part := set.parts[ref.ObjectNum]
		if part == nil {
			continue
		}
		counted[ref.ObjectNum] = true
		part.decode.Do(func() { part.read(ctx, doc, ref) })
		if len(part.data) > 0 {
			// read writes a newline after the decoded bytes.
			n += len(part.data) - 1
		}
	}
	return n
}

// read decodes the stream item names into the part's data, as
// [readPageContentBytes] reads a part of an array.
func (p *pagePart) read(ctx context.Context, doc *document.Document, item ast.PdfObject) {
	stream, err := document.ResolveStream(ctx, doc, item)
	if err != nil {
		if ctx.Err() == nil {
			doc.Logger.Debug("compliance: /Contents array entry is no stream; skipping",
				slog.Any("err", err))
		}
		return
	}
	data, reads := decodeContentStream(ctx, doc, stream)
	if !reads {
		return
	}
	p.data = make([]byte, len(data)+1)
	copy(p.data, data)
	p.data[len(data)] = '\n'
}

// content returns what the part's bytes read to alone, parsed once for a
// shared part and at each call for a part of a page's own.
func (p *pagePart) content(ctx context.Context) partContent {
	if !p.shared {
		return parsePart(ctx, p.data)
	}
	p.parse.Do(func() { p.parsed = parsePart(ctx, p.data) })
	return p.parsed
}

// parsePart returns what data reads to alone.
func parsePart(ctx context.Context, data []byte) partContent {
	ops, overflows, format, err := content.ParseStreamDataForCompliance(ctx, data)
	r := partContent{ops: ops, overflows: overflows, format: format, err: err}
	for _, op := range ops {
		if op.Operator == "BI" || op.Operator == "ID" {
			r.inline = true
			break
		}
	}
	return r
}

// endsBetweenOperations reports whether the part, read alone to n
// operations, ends between two operations ([pagePart.ends]), found once for
// a shared part.
func (p *pagePart) endsBetweenOperations(ctx context.Context, n int) bool {
	if !p.shared {
		return partEnds(ctx, p.data, n)
	}
	p.probe.Do(func() { p.ends = partEnds(ctx, p.data, n) })
	return p.ends
}

// partEnds reports whether data, which reads alone to n operations, ends
// between two operations ([pagePart.ends]).
func partEnds(ctx context.Context, data []byte, n int) bool {
	ops, ranges, err := content.ParseStreamDataWithOffsets(ctx, data)
	if err != nil || len(ops) != len(ranges) || len(ops) != n {
		return false
	}
	end := 0
	if len(ranges) > 0 {
		end = ranges[len(ranges)-1].End
	}
	return end <= len(data) && blankContent(data[end:])
}

// releaseOwnParts drops the bytes of the parts of parts a page has of its
// own, which [readParts] reads again: a composed page keeps no decoded
// content of its own for the run.
func releaseOwnParts(parts []*pagePart) {
	for _, p := range parts {
		if !p.shared {
			p.data = nil
		}
	}
}

// readParts returns parts with the bytes of each part of the page's own that
// [releaseOwnParts] dropped read again, in new parts: parts is left as it
// is, so that pages reading it at once each read their own.
func readParts(ctx context.Context, doc *document.Document, parts []*pagePart) []*pagePart {
	out := parts
	for i, p := range parts {
		if p.shared || p.data != nil {
			continue
		}
		if &out[0] == &parts[0] {
			out = slices.Clone(parts)
		}
		again := &pagePart{ref: p.ref, item: p.item}
		again.read(ctx, doc, p.item)
		out[i] = again
	}
	return out
}

// blankContent reports whether data holds white space alone (ISO 32000-1,
// 7.2.2, Table 1), the null character aside: a reading that took it for a
// token would leave an operand for the part after it, so it counts as one.
func blankContent(data []byte) bool {
	for _, c := range data {
		if c == 0 || !isPdfWhitespaceByte(c) {
			return false
		}
	}
	return true
}

// composeParts returns what a composed page's whole content reads to: its
// parts' readings end to end when that is the whole content's reading, else
// the whole content read again.
//
// The parts' readings are the whole content's when every part reads to the
// end of its bytes and every part but the last ends between two operations
// ([pagePart.endsBetweenOperations]): ISO 32000-1, 7.8.2 lets a page cut
// its content between any two tokens, so an operation may take its operands
// from the part before it, and only a cut between two operations leaves each
// part's operations its own. A part fails that when it gives no operation
// for bytes that hold some, which a reading that gives up on the content
// ([content.ParseStreamData]) or a stray "]" that ends it leaves, and when
// its reading fails. A part that holds an inline image fails it too: the
// data of an inline image is read through a buffer of the whole content's
// offsets ([content.ParseStreamDataForCompliance]).
func composeParts(ctx context.Context, parts []*pagePart) partContent {
	reads := make([]partContent, len(parts))
	for i, p := range parts {
		reads[i] = p.content(ctx)
	}
	if readAlone(ctx, parts, reads) {
		var n, no, nf int
		for _, r := range reads {
			n += len(r.ops)
			no += len(r.overflows)
			nf += len(r.format)
		}
		out := partContent{ops: make([]content.Operation, 0, n)}
		if no > 0 {
			out.overflows = make([]float64, 0, no)
		}
		if nf > 0 {
			out.format = make([]content.FormatViolation, 0, nf)
		}
		for _, r := range reads {
			out.ops = append(out.ops, r.ops...)
			out.overflows = append(out.overflows, r.overflows...)
			out.format = append(out.format, r.format...)
		}
		if len(out.ops) == 0 {
			out.ops = nil
		}
		// The operands of a shared part stay the part's, which the run keeps
		// once: the page's reading keeps its own headers and its own parts'.
		out.kept = int64(len(out.ops))*operationBytes + extrasBytes(out)
		for i, p := range parts {
			if !p.shared {
				for _, op := range reads[i].ops {
					out.kept += operandsBytes(op.Operands)
				}
			}
		}
		return out
	}
	ops, overflows, format, err := content.ParseStreamDataForCompliance(ctx, joinParts(parts))
	out := partContent{ops: ops, overflows: overflows, format: format, err: err}
	out.kept = readingBytes(out)
	return out
}

// readAlone reports whether parts, whose readings alone are reads, read
// alone to what their whole content reads to (see [composeParts]).
func readAlone(ctx context.Context, parts []*pagePart, reads []partContent) bool {
	for i, p := range parts {
		r := reads[i]
		if r.err != nil || r.inline || (len(r.ops) == 0 && !blankContent(p.data)) {
			return false
		}
		if i < len(parts)-1 && !p.endsBetweenOperations(ctx, len(r.ops)) {
			return false
		}
	}
	return ctx.Err() == nil
}

// joinParts returns the whole content parts make, as [readPageContentBytes]
// reads it.
func joinParts(parts []*pagePart) []byte {
	n := 0
	for _, p := range parts {
		n += len(p.data)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p.data...)
	}
	return out
}

// composedReading returns what the composed page whose parts are parts and
// whose /Contents is contents reads to ([composeParts]), from the run's
// [pageReadings] when it keeps it.
func composedReading(ctx context.Context, doc *document.Document, contents ast.PdfObject, parts []*pagePart) partContent {
	set, _ := ctx.Value(sharedPageContentsKey{}).(*sharedPageContents)
	key, ok := pageContentKey(contents)
	if set == nil || !ok {
		return composeParts(ctx, readParts(ctx, doc, parts))
	}
	return set.readings.reading(ctx, key, func([]byte) partContent { return composeParts(ctx, readParts(ctx, doc, parts)) })
}
