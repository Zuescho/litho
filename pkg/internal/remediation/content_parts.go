package remediation

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// contentParts lets one [walkContentStreams] run repair the streams of the
// pages' direct /Contents arrays one by one, so that a stream every page lists
// in its array, a letterhead, a watermark or a background, is read, repaired
// and written once for the document, and each page's own streams once for the
// page. Repairing each page's array whole, as one content, would read and
// repair the shared stream once a page and give every page a repaired copy of
// it, in time, memory and output the pages times the stream.
//
// ISO 32000-1, 7.8.2 makes the streams of an array one content cut between
// tokens, so a stream's operations are its own only when the cut before it and
// the cut after it fall between two operations. A [contentRepair] of
// [walkContentStreams] reads each operation alone, under no state an earlier
// operation leaves: the undefined operators it drops with their operands, the
// malformed numbers and hex strings it respells, the inline image entries and
// the marked-content languages it rewrites. Such a repair of a content cut
// between operations is the repairs of its streams end to end, and so are
// what it counts. A stream is therefore repaired alone, and written in place
// at its own number, when every page that names it names it in a direct array
// all of whose streams end between two operations ([probePart]), whose shared
// streams hold at least [minSharedPartBytes], and that every other page naming
// one of those streams does too; every page naming it then draws the stream's
// repair where it drew the stream, which is what its whole repair would draw.
// Any other page is repaired whole and keeps a stream of its own when it
// shares one.
//
// The repair's tally runs once for each stream of each page, as the page's
// whole repair would count it, and a page whose content changed counts once
// among the streams rewritten, so the report counts what the whole repairs
// count.
//
// # Corpus evidence
//
//   - probe, pdf: 30 pages whose arrays list one letterhead of 1 MB holding
//     undefined operators before a stream of their own came out of a PDF/A-2b
//     remediation as 31 MB, the repaired letterhead once a page, and come out
//     as 1 MB, the letterhead once, which veraPDF 1.30 passes at PDF/A-2b as
//     it passed the copies; the letterhead last, between two streams of the
//     page's own, or two letterheads give the same.
type contentParts struct {
	// pages holds, by page number from 1, whether the page's streams are
	// repaired one by one.
	pages map[int]bool
	// done holds the repair of each stream already repaired, by object
	// number.
	done map[int]partRepair
}

// partRepair is the repair of one stream of a page's array: the function that
// records it, nil when it left the stream as it was.
type partRepair struct {
	landed func()
}

// newContentParts finds the pages of entries whose direct /Contents arrays
// are repaired one stream at a time (see [contentParts]), reading each page
// and stream through the allocator. sharing counts how pages name each stream.
func newContentParts(ctx context.Context, w *contentStreamWalk, entries []annotPageEntry) *contentParts {
	sharing := w.sharing
	if sharing.users == nil {
		sharing.build(ctx, w.alloc, w.doc)
	}
	arrays := make(map[int]ast.PdfArray)
	// byStream lists, by object number, the pages naming the stream in a
	// direct array.
	byStream := make(map[int][]int)
	shares := false
	for i, pe := range entries {
		arr, ok := liveTreeNode(ctx, w.alloc, w.doc, pe)["Contents"].(ast.PdfArray)
		if !ok {
			continue
		}
		arrays[i+1] = arr
		for _, elem := range arr {
			if ref, isRef := elem.(ast.PdfIndirectRef); isRef {
				byStream[ref.ObjectNum] = append(byStream[ref.ObjectNum], i+1)
				shares = shares || sharing.named[ref.ObjectNum] > 1
			}
		}
	}
	if !shares {
		return nil
	}

	// A page is repaired by its streams when each of them is named in direct
	// arrays alone, it shares one with another page, and its cuts fall
	// between operations; then while one of the pages naming one of its
	// streams is not, it is not either.
	probes := make(map[int]partProbe)
	ok := make(map[int]bool)
	for pageNum, arr := range arrays {
		ok[pageNum] = partsCandidate(ctx, w, arr, byStream, probes)
	}
	for changed := true; changed; {
		changed = false
		for pageNum, arr := range arrays {
			if !ok[pageNum] {
				continue
			}
			for _, elem := range arr {
				ref, _ := elem.(ast.PdfIndirectRef)
				for _, other := range byStream[ref.ObjectNum] {
					if !ok[other] {
						ok[pageNum] = false
						changed = true
						break
					}
				}
				if !ok[pageNum] {
					break
				}
			}
		}
	}
	p := &contentParts{pages: make(map[int]bool), done: make(map[int]partRepair)}
	for pageNum, yes := range ok {
		if yes {
			p.pages[pageNum] = true
		}
	}
	return p
}

// partsCandidate reports whether the direct /Contents array arr names only
// streams pages name in direct arrays alone, those another page names too
// holding at least [minSharedPartBytes], each of which decodes and holds no
// inline image, all but the last ending between two operations
// ([probePart]). probes holds what each stream's probe found, by object
// number.
func partsCandidate(ctx context.Context, w *contentStreamWalk, arr ast.PdfArray, byStream map[int][]int, probes map[int]partProbe) bool {
	shared := 0
	for i, elem := range arr {
		ref, isRef := elem.(ast.PdfIndirectRef)
		if !isRef || ref.ObjectNum <= 0 {
			return false
		}
		named := w.sharing.named[ref.ObjectNum]
		if w.sharing.whole[ref.ObjectNum] > 0 || named != len(byStream[ref.ObjectNum]) {
			return false
		}
		probe, probed := probes[ref.ObjectNum]
		if !probed {
			probe = probePart(ctx, w.alloc, w.doc, ref, true)
			probes[ref.ObjectNum] = probe
		}
		if named > 1 {
			shared += probe.size
		}
		// The last stream may end anywhere: no stream of the page follows
		// it. Every one must still be read alone as it is read in the array.
		if !probe.clean && (i < len(arr)-1 || !partReadsAlone(ctx, w.alloc, w.doc, ref)) {
			return false
		}
	}
	return shared >= minSharedPartBytes
}

// minSharedPartBytes is how many decoded bytes the streams a page's array
// shares with other pages hold at least for the page's content to be repaired
// stream by stream ([contentParts]). Not
// spec-mandated: a page repaired stream by stream keeps each of its streams an
// object of its own, a few dozen bytes of header and cross-reference entry
// each, where its whole repair writes one stream holding a copy of the shared
// ones; below 1 KiB the copies cost the output less than the objects, and a
// letterhead, a watermark or a background holds more.
const minSharedPartBytes = 1 << 10

// partProbe is what [probePart] found of one stream of a page's array.
type partProbe struct {
	// probedClean is true when the probe read the stream's operations, which
	// clean needs.
	probedClean bool
	// clean is true when the stream decodes, holds no inline image and ends
	// between two operations.
	clean bool
	// faithful is true when the stream decodes whole and sound, through no
	// filter or filters every reader decodes alike ([plainFilters]).
	faithful bool
	// last is true when the stream decodes and holds white space alone after
	// its last terminated token ([content.TerminatedEnd]): it may end an
	// array whose content is cut where that token ends.
	last bool
	// size is its decoded size, 0 when it does not decode.
	size int
}

// probePart probes the stream ref names: whether it decodes, whether every
// reader decodes it alike and whether it may end an array (see [partProbe]),
// and its decoded size; with clean, also whether it holds no inline image and
// ends between two operations, every byte after its last operator, an
// operator ISO 32000-1, Annex A defines, which every reading of the stream
// reads as one, being white space ([content.ParseStreamDataWithOffsets]).
// Only clean reads the stream's operations.
func probePart(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, ref ast.PdfIndirectRef, clean bool) partProbe {
	stream, ok := liveStream(ctx, alloc, doc, ref)
	if !ok {
		return partProbe{probedClean: clean}
	}
	data, report, err := doc.DecodeStreamReport(ctx, stream)
	if err != nil {
		return partProbe{probedClean: clean}
	}
	probe := partProbe{
		probedClean: clean,
		faithful:    report.Clean() && plainFilters(stream.Dict),
		last:        blankBytes(data[content.TerminatedEnd(ctx, data):]),
		size:        len(data),
	}
	if !clean {
		return probe
	}
	ops, ranges, err := content.ParseStreamDataWithOffsets(ctx, data)
	if err != nil || len(ops) != len(ranges) || holdsInlineImage(ops) {
		return probe
	}
	if len(ops) == 0 {
		probe.clean = blankBytes(data)
		return probe
	}
	last := ops[len(ops)-1]
	end := ranges[len(ranges)-1].End
	probe.clean = !content.IsUndefined(last.Operator) && end <= len(data) && blankBytes(data[end:])
	return probe
}

// partReadsAlone reports whether the stream ref names, the last of an array,
// decodes, holds no inline image and reads to some operation when it holds
// any byte that is no white space.
func partReadsAlone(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, ref ast.PdfIndirectRef) bool {
	data, ok := partData(ctx, alloc, doc, ref)
	if !ok {
		return false
	}
	ops, err := content.ParseStreamData(ctx, data)
	return err == nil && !holdsInlineImage(ops) && (len(ops) > 0 || blankBytes(data))
}

// partData returns the decoded bytes of the stream ref names, read through
// the allocator.
func partData(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, ref ast.PdfIndirectRef) ([]byte, bool) {
	stream, ok := liveStream(ctx, alloc, doc, ref)
	if !ok {
		return nil, false
	}
	data, err := doc.DecodeStream(ctx, stream)
	return data, err == nil
}

// plainFilters reports whether a stream of dict reads alike in every reader
// that decodes its filters: it names no external file (ISO 32000-1, 7.3.8.2,
// Table 5, /F, /FFilter, /FDecodeParms), and /Filter names nothing, or, by
// their full names written directly, filters of 7.4.1, Table 6 that apply to
// any stream's data, the abbreviations of 8.9.7, Table 94 being an inline
// image's alone, with /DecodeParms absent, a dictionary for one filter, or an
// array holding a dictionary or null for each filter of an array.
func plainFilters(dict ast.PdfDict) bool {
	for _, key := range []ast.PdfName{"F", "FFilter", "FDecodeParms"} {
		if _, ok := dict[key]; ok {
			return false
		}
	}
	var names ast.PdfArray
	switch f := dict["Filter"].(type) {
	case nil, ast.PdfNull:
	case ast.PdfName:
		names = ast.PdfArray{f}
	case ast.PdfArray:
		names = f
	default:
		return false
	}
	for _, n := range names {
		switch n {
		case ast.PdfName("FlateDecode"), ast.PdfName("LZWDecode"), ast.PdfName("ASCIIHexDecode"),
			ast.PdfName("ASCII85Decode"), ast.PdfName("RunLengthDecode"):
		default:
			return false
		}
	}
	switch p := dict["DecodeParms"].(type) {
	case nil, ast.PdfNull:
		return true
	case ast.PdfDict:
		_, one := dict["Filter"].(ast.PdfName)
		return one
	case ast.PdfArray:
		if _, many := dict["Filter"].(ast.PdfArray); !many || len(p) != len(names) {
			return false
		}
		for _, e := range p {
			switch e.(type) {
			case ast.PdfDict, ast.PdfNull:
			default:
				return false
			}
		}
		return true
	}
	return false
}

// holdsInlineImage reports whether ops hold an inline image, whose data a
// reading ends by where it stands in the content.
func holdsInlineImage(ops []content.Operation) bool {
	for _, op := range ops {
		if op.Operator == "BI" || op.Operator == "ID" {
			return true
		}
	}
	return false
}

// blankBytes reports whether data holds white space alone (ISO 32000-1,
// 7.2.2, Table 1), the null character aside, which a reading may take for a
// token.
func blankBytes(data []byte) bool {
	for _, c := range data {
		switch c {
		case '\t', '\n', '\f', '\r', ' ':
		default:
			return false
		}
	}
	return true
}

// pageParts repairs the streams of the page numbered pageNum, whose /Contents
// is the direct array arr, one by one (see [contentParts]), and reports whether
// it did: false leaves the page to its whole repair.
func (w *contentStreamWalk) pageParts(ctx context.Context, arr ast.PdfArray, pageNum int) bool {
	if w.parts == nil || !w.parts.pages[pageNum] {
		return false
	}
	changed := false
	for _, elem := range arr {
		ref, _ := elem.(ast.PdfIndirectRef)
		r, seen := w.parts.done[ref.ObjectNum]
		if !seen {
			r = w.repairPart(ctx, ref, pageNum)
			w.parts.done[ref.ObjectNum] = r
		}
		if r.landed != nil {
			r.landed()
			changed = true
		}
	}
	if changed {
		w.streams++
	}
	return true
}

// repairPart repairs the stream ref names alone and writes its repair in
// place, read and written through the allocator. A stream that does not
// decode, or whose repair cannot be written, is left as it is.
func (w *contentStreamWalk) repairPart(ctx context.Context, ref ast.PdfIndirectRef, pageNum int) partRepair {
	stream, ok := liveStream(ctx, w.alloc, w.doc, ref)
	if !ok {
		return partRepair{}
	}
	data, err := w.doc.DecodeStream(ctx, stream)
	if err != nil || len(data) == 0 {
		return partRepair{}
	}
	newData, landed := w.repair(ctx, data, false)
	if landed == nil {
		return partRepair{}
	}
	if !replaceDecodedStream(w.alloc, &w.deflate, w.doc, ref, stream.Dict, newData) {
		w.doc.Logger.Debug("remediation: cannot rewrite a stream of a page's content",
			"fixer", w.fixer, "page", pageNum, "obj", ref.ObjectNum)
		return partRepair{}
	}
	return partRepair{landed: landed}
}
