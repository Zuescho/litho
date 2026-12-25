package tagging

import (
	"context"
	"crypto/sha256"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
)

// contentPart is one stream of a page's content.
type contentPart struct {
	// num is its object number, 0 when it has none.
	num int
	// end is where it ends in the content, the newline after it included.
	end int
}

// markedPart is a piece of a page's marked content, a stream of its own.
type markedPart struct {
	stream ast.PdfStream
	// shared names the piece among those pages may have in common, the zero
	// key when no other page has it.
	shared sharedKey
}

// sharedKey names a content stream as one or several pages mark it.
type sharedKey struct {
	num    int
	marked [sha256.Size]byte
}

// sharedContents holds the content streams several pages name, such as a
// letterhead beside the text of each letter, or one stream all the pages draw.
//
// A page's marked content is one stream, which holds a copy of all the page
// draws. A stream many pages name would then be copied as many times: 1,000
// letters under a letterhead of 40 KB grow by 40 MB. So the pages that mark
// such a stream alike name one marked copy of it. Each page's MCIDs resolve
// through its own /StructParents (ISO 32000-1, 14.7.4.4), so one copy serves
// them all.
//
// A form the shared content draws keeps the single reference the shared stream
// made as well: veraPDF parses a content stream once for the document, which
// ISO 14289-1, 7.20 t2 counts, so a stream of its own for each page gave every
// marked form it draws a second reference.
type sharedContents struct {
	// pages counts the pages that name a stream, by its object number.
	pages map[int]int
	// streams holds the marked copies planned, refs those queued.
	streams map[sharedKey]ast.PdfStream
	refs    map[sharedKey]ast.PdfIndirectRef
}

// readSharedContents returns the content streams pages share, as alloc stages
// them.
func readSharedContents(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, pages []*document.Page) *sharedContents {
	s := &sharedContents{
		pages:   make(map[int]int),
		streams: make(map[sharedKey]ast.PdfStream),
		refs:    make(map[sharedKey]ast.PdfIndirectRef),
	}
	seen := make(map[int]bool, len(pages))
	for _, page := range pages {
		if ctx.Err() != nil {
			break // the caller's next check of ctx ends the tagging run
		}
		// A page the tree names twice shares nothing with itself.
		if num := page.Ref.ObjectNum; num > 0 {
			if seen[num] {
				continue
			}
			seen[num] = true
		}
		counted := make(map[int]bool)
		for _, num := range contentNumbers(ctx, alloc, doc, page)[1:] {
			if num > 0 && !counted[num] {
				counted[num] = true
				s.pages[num]++
			}
		}
	}
	return s
}

// shares reports whether several pages name the stream num.
func (s *sharedContents) shares(num int) bool { return num > 0 && s.pages[num] > 1 }

// contentCut is a place that cuts a page's content in two.
type contentCut struct {
	at int
	// parts is how many streams of the content lie before it.
	parts int
}

// cuts returns the places, in order, where the content reading holds is cut so
// that a stream other pages name is marked apart from the streams beside it.
// The marked content can be cut there between two operations, outside any text
// object and outside the spans of leaves: a marked-content sequence then lies
// whole in one stream. end is where the marks stop.
func (s *sharedContents) cuts(ctx context.Context, reading *pageReading, leaves []leafEntry, end int) []contentCut {
	var at []contentCut
	for i := 1; i < len(reading.parts); i++ {
		before, after := reading.parts[i-1], reading.parts[i]
		if (s.shares(before.num) || s.shares(after.num)) && before.end < end {
			at = append(at, contentCut{at: before.end, parts: i})
		}
	}
	if len(at) == 0 {
		return nil
	}
	ops, ranges, err := reading.parse(ctx)
	if err != nil {
		return nil
	}
	cuts := at[:0]
	op, leaf, inText := 0, 0, false
	for _, cut := range at {
		for ; op < len(ops) && ranges[op].End <= cut.at; op++ {
			switch ops[op].Operator {
			case "BT":
				inText = true
			case "ET":
				inText = false
			}
		}
		// The range of an operation starts with the white space before it, the
		// end of the stream before included.
		if op < len(ops) && ranges[op].Start < cut.at && isBlank(reading.data[ranges[op].Start:cut.at]) {
			cut.at = ranges[op].Start
		}
		for leaf < len(leaves) && leaves[leaf].span.end <= cut.at {
			leaf++
		}
		if inText || op < len(ops) && ranges[op].Start < cut.at || leaf < len(leaves) && leaves[leaf].span.start < cut.at {
			continue
		}
		cuts = append(cuts, cut)
	}
	return cuts
}

// cutArtifacts cuts the artifacts of spans, which are in order, at cuts.
func cutArtifacts(data []byte, spans []markSpan, cuts []contentCut) []markSpan {
	if len(cuts) == 0 {
		return spans
	}
	out := make([]markSpan, 0, len(spans)+len(cuts))
	next := 0
	for _, span := range spans {
		for next < len(cuts) && cuts[next].at <= span.start {
			next++
		}
		for ; next < len(cuts) && cuts[next].at < span.end; next++ {
			if before := span; !isBlank(data[span.start:cuts[next].at]) {
				before.end = cuts[next].at
				out = append(out, before)
			}
			span.start = cuts[next].at
		}
		if !isBlank(data[span.start:span.end]) {
			out = append(out, span)
		}
	}
	return out
}

// mark returns the content reading holds with spans marked, in the pieces cuts
// parts it in, spans being in order and none reaching over a cut.
func (s *sharedContents) mark(reading *pageReading, spans []markSpan, cuts []contentCut) ([]markedPart, error) {
	var out []markedPart
	var from contentCut
	for i := 0; i <= len(cuts); i++ {
		to := contentCut{at: len(reading.data), parts: len(reading.parts)}
		if i < len(cuts) {
			to = cuts[i]
		}
		var inside []markSpan
		for len(spans) > 0 && (spans[0].start < to.at || i == len(cuts)) {
			span := spans[0]
			span.start, span.end = span.start-from.at, span.end-from.at
			inside = append(inside, span)
			spans = spans[1:]
		}
		marked, err := injectMarks(reading.data[from.at:to.at], inside)
		if err != nil {
			return nil, err
		}
		num := 0
		if len(cuts) == 0 && s.shares(reading.num) {
			num = reading.num
		} else if to.parts-from.parts == 1 {
			num = reading.parts[from.parts].num
		}
		out = append(out, s.stream(num, marked))
		from = to
	}
	return out, nil
}

// stream returns marked, the marked copy of the content stream num, 0 for one
// no other page has, as a piece of a page.
func (s *sharedContents) stream(num int, marked []byte) markedPart {
	if !s.shares(num) {
		return markedPart{stream: filter.FlateStream(nil, marked)}
	}
	key := sharedKey{num: num, marked: sha256.Sum256(marked)}
	stream, done := s.streams[key]
	if !done {
		stream = filter.FlateStream(nil, marked)
		s.streams[key] = stream
	}
	return markedPart{stream: stream, shared: key}
}
