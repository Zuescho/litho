package signature

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// maxAppendedReads bounds how many times over the bytes after the signed ones
// the parses of the objects found there may read them. It is an anti-DoS
// guard, not spec-mandated: the scan parses from every "N G obj" it finds,
// those inside strings, comments and stream data included, and each parse
// reads on to wherever its object ends. Objects one after the other read
// their bytes once, but headers written inside an array, each opening a
// string the next one closes, make every parse read the rest of the array,
// which costs the square of its length. Four readings leave room for the
// stream data an object stream or an embedded file holds being read again by
// the headers inside it.
//
// # Corpus evidence
//
//   - All corpora: no signature's appended bytes are read more than once
//     over.
const maxAppendedReads = 4

// maxAppendedObjects bounds how many headers the scan of the bytes after the
// signed ones parses and how many objects it describes, those an appended
// object stream holds included. It is an anti-DoS guard, not spec-mandated:
// each description outlives its parse until every signature of the
// verification is checked, and an object stream decoded to the stream budget
// can list tens of millions of objects. Twice the largest cross-reference
// index of all corpora lets an update rewrite every object of the largest
// document twice over; the updates after a real signature fill in a form or
// add validation data and write a few dozen.
//
// # Corpus evidence
//
//   - All corpora: the most objects the bytes after a signature define is 27,
//     in 27 headers.
//   - pdfjs bug1978317.pdf: the largest cross-reference index, 65,564
//     objects.
const maxAppendedObjects = 1 << 17

// errAppendedObjects reports that the bytes after the signed ones hold more
// than [maxAppendedObjects] headers or objects.
var errAppendedObjects = fmt.Errorf("the updates after the signed bytes define more than %d objects", maxAppendedObjects)

// errAppendedReads reports that the parses of the appended objects read the
// appended bytes more than [maxAppendedReads] times over.
var errAppendedReads = fmt.Errorf("the objects after the signed bytes read them more than %d times over", maxAppendedReads)

// objectHeaderRe matches "N G obj" headers in the appended data.
var objectHeaderRe = regexp.MustCompile(`(\d+)\s+\d+\s+obj\b`)

// appendedUpdates reads what the incremental updates after the signed bytes
// of the signatures of one verification define. The bytes after a signature
// that ends later are a part of those after one that ends earlier, so they
// are read once, from the earliest end, and each signature takes the objects
// at or after its own. It is used by one verification on one goroutine.
type appendedUpdates struct {
	doc   *document.Document
	start int64

	tail *appendedTail
}

// newAppendedUpdates returns the reader of what is appended after the signed
// bytes of sigs, not yet read. Its shared read starts at the earliest signed
// end of a signature [evaluateMDP] reads the appended bytes of.
func newAppendedUpdates(doc *document.Document, sigs []models.Signature) *appendedUpdates {
	u := &appendedUpdates{doc: doc, start: -1}
	if doc == nil {
		return u
	}
	size := doc.FileSize()
	for _, sig := range sigs {
		if sig.MDPPolicy == 0 || !byteRangeReadable(sig.ByteRange, size) {
			continue
		}
		if end := sig.ByteRange[2] + sig.ByteRange[3]; end < size && (u.start < 0 || end < u.start) {
			u.start = end
		}
	}
	return u
}

// after returns the objects the bytes from signedEnd to the end of the file
// define, and the file offset just past each end-of-file marker there, in
// ascending order: where each incremental update ends. They are those of the
// shared read at or after signedEnd, which are those reading from signedEnd
// finds ([appendedTail.from]).
func (u *appendedUpdates) after(ctx context.Context, signedEnd int64) ([]appendedObject, []int64, error) {
	fileEnd := u.doc.FileSize()
	if u.start < 0 || signedEnd < u.start {
		return readAppended(ctx, u.doc, signedEnd, fileEnd).from(signedEnd)
	}
	if u.tail == nil {
		u.tail = readAppended(ctx, u.doc, u.start, fileEnd)
	}
	return u.tail.from(signedEnd)
}

// appendedTail is what the bytes from start to the end of the file define.
type appendedTail struct {
	// objects are the objects found, in the order of their headers.
	objects []appendedObject

	// headers are the spans of the headers found, in file order, and
	// markers the offsets just past each end-of-file marker.
	headers [][2]int64
	markers []int64

	// refused are the objects whose parse would hold past the object bound,
	// in file order.
	refused []refusedObject

	// err stops the read: every signature whose appended bytes it holds
	// reports it.
	err error
}

// refusedObject is an appended object whose parse was refused.
type refusedObject struct {
	offset int64
	err    error
}

// headerAcross returns the start of the header t found that starts before end
// and ends after it, and false when none does.
func (t *appendedTail) headerAcross(end int64) (int64, bool) {
	i, _ := slices.BinarySearchFunc(t.headers, end, func(h [2]int64, end int64) int {
		if h[1] <= end {
			return -1
		}
		return 1
	})
	if i < len(t.headers) && t.headers[i][0] < end {
		return t.headers[i][0], true
	}
	return 0, false
}

// from returns the objects of t at or after offset end, the end-of-file
// markers past it, and the error of t that concerns them.
//
// They are what scanning the bytes from end alone finds, since a header holds
// no byte of another and nothing before a header decides where it starts. A
// header of t across end is the one exception: scanning from end would read
// its tail, or a part of its object number, as an object of its own, or miss
// its object. The signed bytes then end inside an object's header, which a
// signature that covers whole revisions never does, so the bytes after it are
// reported as not read rather than judged by a guess. An end-of-file marker
// across end is left out, as scanning from end leaves it out, and no object
// starts inside one.
func (t *appendedTail) from(end int64) ([]appendedObject, []int64, error) {
	if t.err != nil {
		return nil, nil, t.err
	}
	if at, ok := t.headerAcross(end); ok {
		return nil, nil, fmt.Errorf("the signed bytes end inside the object header at byte %d", at)
	}
	for _, r := range t.refused {
		if r.offset >= end {
			return nil, nil, r.err
		}
	}
	i, _ := slices.BinarySearchFunc(t.objects, end, func(o appendedObject, end int64) int {
		if o.Offset < end {
			return -1
		}
		return 1
	})
	j, _ := slices.BinarySearch(t.markers, end+int64(len(eofMarker)))
	return t.objects[i:], t.markers[j:], nil
}

// readAppended scans the bytes between start and fileEnd for indirect object
// definitions and records the entries classifyModifications reads.
//
// An object stream is not recorded itself: the objects it holds are, each
// described exactly as an object written outside a stream would be. ISO
// 32000-1, 7.5.7 lets a writer store any object other than a stream in one, so
// an incremental update that compresses its objects (7.5.8 introduced both
// together) changes the document through the objects inside and never through
// the container.
//
// Each object is parsed within the document's object bound
// ([limits.MaxObjectBytes]), and nothing parsed is kept past its description.
// An object past the bound is one the checks cannot read, so the signatures
// whose appended bytes hold it report it. So do they more headers or objects
// than [maxAppendedObjects] and parses that read the bytes more than
// [maxAppendedReads] times over: what lies past them goes unchecked.
func readAppended(ctx context.Context, doc *document.Document, start, fileEnd int64) *appendedTail {
	t := &appendedTail{}
	data, err := doc.ReadFileBytes(ctx, start, fileEnd-start)
	if err != nil {
		t.err = err
		return t
	}
	t.markers = updateEndOffsets(data, start)

	objectLimit := limits.MaxObjectBytes(doc.Limits())
	readBudget := maxAppendedReads * (fileEnd - start)
	keep := func(ao appendedObject) error {
		if len(t.objects) >= maxAppendedObjects {
			return errAppendedObjects
		}
		t.objects = append(t.objects, ao)
		return nil
	}

	// The headers are found one at a time from where the last one ends, as
	// successive non-overlapping matches are, so their spans are only held
	// within the bound.
	for at := 0; ; {
		loc := objectHeaderRe.FindIndex(data[at:])
		if loc == nil {
			return t
		}
		loc[0], loc[1] = loc[0]+at, loc[1]+at
		at = loc[1]
		if len(t.headers) >= maxAppendedObjects {
			t.err = errAppendedObjects
			return t
		}
		if len(t.headers)%100 == 0 {
			if err := ctx.Err(); err != nil {
				t.err = err
				return t
			}
		}
		offset := start + int64(loc[0])
		t.headers = append(t.headers, [2]int64{offset, start + int64(loc[1])})

		// Parse the object starting at the header position.
		r := ioat.NewReader(doc.RawReader(), fileEnd, offset)
		obj, err := parser.NewParser(lexer.NewLexer(r)).WithObjectLimit(objectLimit).ParseObject(ctx)
		readBudget -= r.Position() - offset
		if readBudget < 0 {
			t.err = errAppendedReads
			return t
		}

		// Extract the object and generation numbers from the match, at
		// the 32 bits ISO 32000-1, Annex C, Table C.1 holds them to.
		var objNum, genNum int32
		if _, serr := fmt.Sscanf(string(data[loc[0]:loc[1]]), "%d %d", &objNum, &genNum); serr != nil {
			doc.Logger.Debug("reading appended object header", slog.Any("err", serr))
		}
		if errors.Is(err, parser.ErrObjectTooLarge) {
			t.refused = append(t.refused, refusedObject{offset, fmt.Errorf("object %d at byte %d: %w", objNum, offset, err)})
			continue
		}
		if err != nil {
			continue
		}

		end := updateEnd(t.markers, offset)
		describe := func(ao appendedObject) error {
			ao.UpdateEnd, ao.Offset = end, offset
			return keep(ao)
		}
		if stream, ok := obj.(ast.PdfStream); ok && dictName(stream.Dict, "Type") == "ObjStm" {
			err = appendedObjectStream(ctx, doc, stream, offset, fileEnd, objectLimit, int(objNum), int(genNum), describe)
		} else {
			err = describe(describeAppended(int(objNum), obj))
		}
		if err != nil {
			t.err = err
			return t
		}
	}
}

// appendedObjectStream describes the objects an appended object stream holds,
// handing each to describe. When they cannot be read, it describes the stream
// alone, marked Unread, so the classifier reports objects it could not check
// rather than passing them. An object past the object bound makes the stream
// unread too. An error from describe stops it and is returned.
func appendedObjectStream(ctx context.Context, doc *document.Document, stream ast.PdfStream, offset, fileEnd, objectLimit int64, objNum, genNum int, describe func(appendedObject) error) error {
	if doc.Crypto != nil {
		// ISO 32000-1, 7.5.7: in an encrypted file the object stream is
		// encrypted as a whole, under its own object's key (7.6.2), and the
		// strings inside it are not encrypted again. Only the stream bytes
		// need the key, so the object is parsed again with it.
		lex := lexer.NewLexer(ioat.NewReader(doc.RawReader(), fileEnd, offset))
		p := parser.NewParser(lex).WithObjectLimit(objectLimit).WithDecryption(doc.Crypto.DecryptFunc(objNum, genNum))
		obj, err := p.ParseObject(ctx)
		if s, ok := obj.(ast.PdfStream); err == nil && ok {
			stream = s
		}
	}

	// The objects are described as they are parsed, so what the stream
	// holds is never kept whole: decoded to the stream budget, it can parse
	// to many times that.
	// An object that does not parse is left out, as
	// document.DecodeObjectStream leaves it, and one past the object bound
	// makes the stream unread.
	type described struct {
		ao       appendedObject
		parsed   bool
		tooLarge error
	}
	var held []appendedObject
	var refused error
	err := document.DescribeObjectStream(ctx, doc, objNum, stream,
		func(obj ast.PdfObject, err error) described {
			switch {
			case errors.Is(err, parser.ErrObjectTooLarge):
				return described{tooLarge: err}
			case err != nil:
				return described{}
			}
			return described{ao: describeAppended(0, obj), parsed: true}
		},
		func(num int, d described) error {
			if d.tooLarge != nil {
				refused = fmt.Errorf("object %d: %w", num, d.tooLarge)
				return refused
			}
			if !d.parsed {
				return nil
			}
			if len(held) >= maxAppendedObjects {
				return errAppendedObjects
			}
			d.ao.ObjNum = num
			held = append(held, d.ao)
			return nil
		})
	if refused != nil {
		err = refused
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return describe(appendedObject{ObjNum: objNum, Type: "ObjStm", Unread: err.Error()})
	}
	for _, ao := range held {
		if err := describe(ao); err != nil {
			return err
		}
	}
	return nil
}

// eofMarker ends each incremental update (ISO 32000-1, 7.5.5, 7.5.6).
var eofMarker = []byte("%%EOF")

// updateEndOffsets returns the file offset just past each end-of-file marker
// in data, the bytes that start at file offset start, in ascending order.
func updateEndOffsets(data []byte, start int64) []int64 {
	var ends []int64
	for at := 0; ; {
		i := bytes.Index(data[at:], eofMarker)
		if i < 0 {
			return ends
		}
		at += i + len(eofMarker)
		ends = append(ends, start+int64(at))
	}
}

// updateEnd returns the first of ends past offset: where the incremental
// update that holds an object at offset ends. It returns 0 when no marker
// follows the object.
func updateEnd(ends []int64, offset int64) int64 {
	i, _ := slices.BinarySearch(ends, offset+1)
	if i == len(ends) {
		return 0
	}
	return ends[i]
}
