package ast

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
)

// PdfObject is the base interface for all PDF object types.
type PdfObject interface {
	IsPdfObject()
	String() string
}

// PdfNull represents the PDF null object.
type PdfNull struct{}

// IsPdfObject marks PdfNull as a PDF object.
func (PdfNull) IsPdfObject() {}

// String returns the string representation of PdfNull.
func (PdfNull) String() string {
	return "null"
}

// PdfBool represents a PDF boolean object.
type PdfBool bool

// IsPdfObject marks PdfBool as a PDF object.
func (PdfBool) IsPdfObject() {}

// String returns the string representation of PdfBool.
func (b PdfBool) String() string {
	if b {
		return "true"
	}
	return "false"
}

// PdfInt represents a PDF integer object.
type PdfInt int64

// IsPdfObject marks PdfInt as a PDF object.
func (PdfInt) IsPdfObject() {}

// String returns the string representation of PdfInt.
func (i PdfInt) String() string {
	return fmt.Sprintf("%d", i)
}

// PdfReal represents a PDF real number object.
type PdfReal float64

// IsPdfObject marks PdfReal as a PDF object.
func (PdfReal) IsPdfObject() {}

// String returns the string representation of PdfReal.
func (r PdfReal) String() string {
	return fmt.Sprintf("%g", r)
}

// PdfName represents a PDF name object, which starts with a slash in PDF files.
type PdfName string

// IsPdfObject marks PdfName as a PDF object.
func (PdfName) IsPdfObject() {}

// String returns the string representation of PdfName.
func (n PdfName) String() string {
	return fmt.Sprintf("/%s", string(n))
}

// PdfString represents a PDF string object (literal or hexadecimal).
type PdfString string

// IsPdfObject marks PdfString as a PDF object.
func (PdfString) IsPdfObject() {}

// String returns the string representation of PdfString.
func (s PdfString) String() string {
	return fmt.Sprintf("(%s)", string(s))
}

// PdfArray represents a PDF array object.
type PdfArray []PdfObject

// IsPdfObject marks PdfArray as a PDF object.
func (PdfArray) IsPdfObject() {}

// String returns the string representation of PdfArray.
func (a PdfArray) String() string {
	parts := make([]string, 0, len(a))
	for _, obj := range a {
		if obj == nil {
			parts = append(parts, "null")
		} else {
			parts = append(parts, obj.String())
		}
	}
	return fmt.Sprintf("[%s]", strings.Join(parts, " "))
}

// PdfDict represents a PDF dictionary object.
type PdfDict map[PdfName]PdfObject

// IsPdfObject marks PdfDict as a PDF object.
func (PdfDict) IsPdfObject() {}

// String returns the string representation of PdfDict with sorted keys
// for deterministic output.
func (d PdfDict) String() string {
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, string(k))
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(d))
	for _, k := range keys {
		v := d[PdfName(k)]
		var valStr string
		if v == nil {
			valStr = "null"
		} else {
			valStr = v.String()
		}
		parts = append(parts, fmt.Sprintf("/%s %s", k, valStr))
	}
	return fmt.Sprintf("<<%s>>", strings.Join(parts, " "))
}

// PdfIndirectRef represents a PDF indirect reference object.
type PdfIndirectRef struct {
	ObjectNum int
	GenNum    int
}

// IsPdfObject marks PdfIndirectRef as a PDF object.
func (PdfIndirectRef) IsPdfObject() {}

// String returns the string representation of PdfIndirectRef.
func (r PdfIndirectRef) String() string {
	return fmt.Sprintf("%d %d R", r.ObjectNum, r.GenNum)
}

// PdfStream represents a PDF stream object. Stream data is loaded lazily:
// the raw bytes are read through the stream's loader when [PdfStream.Bytes]
// is called. Caching belongs to the loader, as [NewLazyStream] documents.
//
// PdfStream is a value type, but it is safe to copy: all copies share the same
// loader closure, so a loader that memoises through captured variables shares
// its cache across every copy.
type PdfStream struct {
	Dict PdfDict
	open func(context.Context) ([]byte, error) // lazy loader, returns raw (possibly encrypted) stream bytes
	size int64                                 // raw bytes the loader returns, see [PdfStream.DataSize]
	// more holds the other ways of reading the bytes, nil for most streams:
	// a stream is boxed in every object that holds it, and stays a word
	// smaller without them.
	more *streamReads
}

// streamReads holds a stream's other ways of reading its bytes.
type streamReads struct {
	// unkept returns what open returns and keeps nothing new, nil when open
	// keeps nothing itself; see [PdfStream.UnkeptLoader].
	unkept func(context.Context) ([]byte, error)
	// kept reports whether open keeps the bytes by now, nil with unkept.
	kept func() bool
	// reader returns a reader of the size bytes open returns, nil for a
	// stream read whole; see [PdfStream.Reader].
	reader func() io.Reader
}

// NewStream creates a [PdfStream] with pre-loaded data. Use this in tests and
// for synthetically constructed streams (e.g., object streams, encoding).
func NewStream(dict PdfDict, data []byte) PdfStream {
	return PdfStream{Dict: dict, open: func(context.Context) ([]byte, error) { return data, nil }, size: int64(len(data))}
}

// NewLazyStream creates a [PdfStream] that reads its raw bytes through loader
// on each call to [PdfStream.Bytes].
//
// Caching is the loader's responsibility, not this constructor's: PdfStream is
// a value type with no place to memoise, so a loader that re-reads is called
// again on every access. The parser's stream loader wraps its read and decrypt
// in a sync.Once for exactly this reason, and any loader doing real I/O should
// do the same.
func NewLazyStream(dict PdfDict, loader func(context.Context) ([]byte, error)) PdfStream {
	return PdfStream{Dict: dict, open: loader}
}

// NewLazyStreamSized is [NewLazyStream] for a loader that returns at most
// size raw bytes, which [PdfStream.DataSize] reports.
func NewLazyStreamSized(dict PdfDict, size int64, loader func(context.Context) ([]byte, error)) PdfStream {
	return PdfStream{Dict: dict, open: loader, size: size}
}

// NewLazyStreamKept is [NewLazyStreamSized] for a loader that keeps the bytes
// it reads, as the parser's does, and unkept, which returns the same bytes
// and keeps none it has not kept already: what [PdfStream.UnkeptLoader]
// returns. kept reports whether loader keeps them by now ([PdfStream.Kept]).
func NewLazyStreamKept(dict PdfDict, size int64, loader, unkept func(context.Context) ([]byte, error), kept func() bool) PdfStream {
	return PdfStream{Dict: dict, open: loader, size: size, more: &streamReads{unkept: unkept, kept: kept}}
}

// NewLazyStreamReader is [NewLazyStreamSized] for bytes that can also be
// read in pieces: reader returns a reader of the size bytes loader returns,
// which [PdfStream.Reader] hands to a caller that copies them without
// holding them whole.
func NewLazyStreamReader(dict PdfDict, size int64, loader func(context.Context) ([]byte, error), reader func() io.Reader) PdfStream {
	return PdfStream{Dict: dict, open: loader, size: size, more: &streamReads{reader: reader}}
}

// Reader returns a reader of the stream's raw bytes, the [PdfStream.DataSize]
// bytes [PdfStream.Bytes] returns, and true for a stream made by
// [NewLazyStreamReader]; false for any other, which is read whole.
func (s PdfStream) Reader() (io.Reader, bool) {
	if s.more == nil || s.more.reader == nil {
		return nil, false
	}
	return s.more.reader(), true
}

// UnkeptLoader returns a loader of the stream's raw bytes, the bytes
// [PdfStream.Bytes] returns, that keeps none of them: for a stream whose
// loader keeps what it reads ([NewLazyStreamKept]), a read of the data for
// each call until the stream has kept it, and the kept bytes after. A copy
// that loads through it holds no more than the copied stream does, however
// long the copy lives.
func (s PdfStream) UnkeptLoader() func(context.Context) ([]byte, error) {
	if s.more != nil && s.more.unkept != nil {
		return s.more.unkept
	}
	return s.Bytes
}

// Kept reports whether the loader of a stream made by [NewLazyStreamKept] keeps
// the stream's raw bytes by now, having read them. It is false for any other.
func (s PdfStream) Kept() bool {
	return s.more != nil && s.more.kept != nil && s.more.kept()
}

// DataSize returns how many raw bytes the stream holds once read: the length
// of a stream made by [NewStream], the size given to [NewLazyStreamSized],
// and 0 for a stream whose loader states none. A loader that memoises keeps
// that many bytes as long as the stream, or a copy of it, is reachable.
func (s PdfStream) DataSize() int64 {
	return s.size
}

// Bytes returns the raw stream bytes (after decryption, before filter
// decoding). A stream built by [NewLazyStream] reads through its loader on
// every call, so whether the work is repeated depends on that loader; one
// built by [NewStream] already holds its data.
func (s PdfStream) Bytes(ctx context.Context) ([]byte, error) {
	if s.open == nil {
		return nil, nil
	}
	return s.open(ctx)
}

// IsPdfObject marks PdfStream as a PDF object.
func (PdfStream) IsPdfObject() {}

// String returns the string representation of PdfStream.
func (s PdfStream) String() string {
	dictStr := s.Dict.String()
	if s.Dict == nil {
		dictStr = "<<>>"
	}
	return fmt.Sprintf("%s\nstream\n<...>\nendstream", dictStr)
}
