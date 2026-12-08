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
)

// maxAppendedObjects bounds how many headers the scan of the bytes after the
// signed ones parses and how many objects it describes, those an appended
// object stream holds included. It is an anti-DoS guard, not spec-mandated:
// each description outlives its parse until the signature is checked, and an
// object stream decoded to the stream budget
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

// objectHeaderRe matches "N G obj" headers in the appended data.
var objectHeaderRe = regexp.MustCompile(`(\d+)\s+\d+\s+obj\b`)

// parseAppendedObjects scans the bytes between signedEnd and fileEnd for
// indirect object definitions and records the entries classifyModifications
// reads. It also returns the file offset just past each end-of-file marker in
// those bytes, in ascending order: where each incremental update ends
// ([updateEndOffsets]).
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
// An object past the bound is one the checks cannot read, so it fails the
// read, and so do more headers or objects than [maxAppendedObjects]: what
// lies past them goes unchecked.
func parseAppendedObjects(ctx context.Context, doc *document.Document, signedEnd, fileEnd int64) ([]appendedObject, []int64, error) {
	data, err := doc.ReadFileBytes(ctx, signedEnd, fileEnd-signedEnd)
	if err != nil {
		return nil, nil, err
	}
	updateEnds := updateEndOffsets(data, signedEnd)

	objectLimit := limits.MaxObjectBytes(doc.Limits())
	var objects []appendedObject
	keep := func(ao appendedObject) error {
		if len(objects) >= maxAppendedObjects {
			return errAppendedObjects
		}
		objects = append(objects, ao)
		return nil
	}

	// The headers are found one at a time from where the last one ends, as
	// successive non-overlapping matches are, so none is held past its parse.
	for at, headers := 0, 0; ; headers++ {
		loc := objectHeaderRe.FindIndex(data[at:])
		if loc == nil {
			return objects, updateEnds, nil
		}
		loc[0], loc[1] = loc[0]+at, loc[1]+at
		at = loc[1]
		if headers >= maxAppendedObjects {
			return nil, nil, errAppendedObjects
		}
		if headers%100 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}

		// Parse the object starting at the header position.
		offset := signedEnd + int64(loc[0])
		lex := lexer.NewLexer(ioat.NewReader(doc.RawReader(), fileEnd, offset))
		obj, err := parser.NewParser(lex).WithObjectLimit(objectLimit).ParseObject(ctx)

		// Extract the object and generation numbers from the match, at
		// the 32 bits ISO 32000-1, Annex C, Table C.1 holds them to.
		var objNum, genNum int32
		if _, serr := fmt.Sscanf(string(data[loc[0]:loc[1]]), "%d %d", &objNum, &genNum); serr != nil {
			doc.Logger.Debug("reading appended object header", slog.Any("err", serr))
		}
		if errors.Is(err, parser.ErrObjectTooLarge) {
			return nil, nil, fmt.Errorf("object %d at byte %d: %w", objNum, offset, err)
		}
		if err != nil {
			continue
		}

		end := updateEnd(updateEnds, offset)
		describe := func(ao appendedObject) error {
			ao.UpdateEnd = end
			return keep(ao)
		}
		if stream, ok := obj.(ast.PdfStream); ok && dictName(stream.Dict, "Type") == "ObjStm" {
			err = appendedObjectStream(ctx, doc, stream, offset, fileEnd, objectLimit, int(objNum), int(genNum), describe)
		} else {
			err = describe(describeAppended(int(objNum), obj))
		}
		if err != nil {
			return nil, nil, err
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
