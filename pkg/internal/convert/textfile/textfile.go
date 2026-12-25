package textfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// pieceBytes is how much of a text a pass over it holds at once.
const pieceBytes = 64 << 10

// The byte order marks, U+FEFF in each encoding.
var (
	utf8Mark    = []byte{0xEF, 0xBB, 0xBF}
	utf16LEMark = []byte{0xFF, 0xFE}
	utf16BEMark = []byte{0xFE, 0xFF}
)

// Text is a text file whose encoding is known.
type Text struct {
	// Warnings reports an encoding nothing in the file names.
	Warnings []typeset.Warning

	r    io.Reader
	size int64
	// page is the encoding the text is read in, its zero value UTF-8.
	page page
	// spool is what holds a source that does not seek, nil for another.
	spool *office.Source
}

// Open reads the encoding of the text src holds from where it stands, for a
// file of locale, and returns the text, which reads as UTF-8 without a byte
// order mark. It goes over the whole text before the caller reads any of it:
// it seeks src back, or keeps what it read as o says when src does not seek
// ([office.ReadSource]). It holds 64 KiB of the text at once beside that.
//
// It fails with [limits.ErrInputTooLarge] past o.MaxBytes, and with ctx's
// error when ctx ends first. The caller closes the text; src is never closed.
func Open(ctx context.Context, src io.Reader, locale models.Locale, o office.SourceOptions) (_ *Text, err error) {
	if o.MaxBytes <= 0 {
		o.MaxBytes = office.DefaultMaxInputBytes
	}
	t := &Text{}
	defer func() {
		if err != nil {
			_ = t.Close() // the error that ended the read is the one to report
		}
	}()
	rewind := rewinder(src)
	if rewind == nil {
		if t.spool, err = office.ReadSource(ctx, src, o); err != nil {
			return nil, err
		}
		rewind = rewinder(io.NewSectionReader(t.spool, 0, t.spool.Size()))
	}
	pass := func(read func(piece []byte)) error {
		r, err := rewind()
		if err != nil {
			return fmt.Errorf("reading the source: %w", err)
		}
		t.size, err = scan(ctx, r, o.MaxBytes, read)
		return err
	}
	if t.page, t.Warnings, err = detect(string(locale), pass); err != nil {
		return nil, err
	}
	r, err := rewind()
	if err != nil {
		return nil, fmt.Errorf("reading the source: %w", err)
	}
	// A file that grew since the passes over it gives what they read.
	t.r = decoded(io.LimitReader(r, t.size), t.page)
	return t, nil
}

// rewinder returns the function that takes src back to where it stands, nil
// for a source that does not seek, such as a pipe.
func rewinder(src io.Reader) func() (io.Reader, error) {
	s, ok := src.(io.Seeker)
	if !ok {
		return nil
	}
	at, err := s.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil
	}
	return func() (io.Reader, error) {
		_, err := s.Seek(at, io.SeekStart)
		return src, err
	}
}

// Read reads the text as UTF-8.
func (t *Text) Read(p []byte) (int, error) { return t.r.Read(p) }

// Close removes what the text keeps of its source.
func (t *Text) Close() error { return t.spool.Close() }

// Decode returns the text data holds, of a file of locale, as UTF-8 without a
// byte order mark, every byte that is not valid replaced by U+FFFD, with the
// warning for an encoding nothing in the file names. The text of a file that
// is not UTF-8 is charged to ctx's budget while it is decoded.
func Decode(ctx context.Context, data []byte, locale models.Locale) (string, []typeset.Warning, error) {
	p, warnings, err := detect(string(locale), func(read func(piece []byte)) error {
		_, err := scan(ctx, bytes.NewReader(data), int64(len(data)), read)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	if p.enc == nil {
		data = bytes.TrimPrefix(data, utf8Mark)
		if !utf8.Valid(data) {
			data = bytes.ToValidUTF8(data, []byte("\uFFFD"))
		}
		return string(data), warnings, nil
	}
	mem := limits.BudgetFrom(ctx)
	if err := mem.ChargeUnits(int64(len(data)), utf8.UTFMax-1, "the source"); err != nil {
		return "", nil, err
	}
	defer mem.Release(int64(len(data)) * (utf8.UTFMax - 1))
	text, err := io.ReadAll(decoded(bytes.NewReader(data), p))
	if err != nil {
		return "", nil, fmt.Errorf("decoding the source: %w", err)
	}
	return string(text), warnings, nil
}

// decoded returns r, a text of the encoding p, as UTF-8 without a byte order
// mark.
func decoded(r io.Reader, p page) io.Reader {
	if p.enc != nil {
		return p.enc.NewDecoder().Reader(r)
	}
	head := make([]byte, len(utf8Mark))
	n, err := io.ReadFull(r, head)
	head = bytes.TrimPrefix(head[:n], utf8Mark)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return io.MultiReader(bytes.NewReader(head), failedReader{err})
	}
	return io.MultiReader(bytes.NewReader(head), r)
}

// failedReader fails every read with err.
type failedReader struct{ err error }

func (f failedReader) Read([]byte) (int, error) { return 0, f.err }

// scan gives r to read in pieces, failing with [limits.ErrInputTooLarge] once
// it holds more than maxBytes, and returns its size.
func scan(ctx context.Context, r io.Reader, maxBytes int64, read func(piece []byte)) (int64, error) {
	mem := limits.BudgetFrom(ctx)
	if err := mem.ChargeUnits(1, pieceBytes, "the source"); err != nil {
		return 0, err
	}
	defer mem.Release(pieceBytes)
	buf := make([]byte, pieceBytes)
	size := int64(0)
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := r.Read(buf)
		size += int64(n)
		if size > maxBytes {
			return 0, fmt.Errorf("%w: source exceeds %d bytes", limits.ErrInputTooLarge, maxBytes)
		}
		read(buf[:n])
		if errors.Is(err, io.EOF) {
			return size, nil
		}
		if err != nil {
			return 0, fmt.Errorf("reading the source: %w", err)
		}
	}
}

// detect returns the encoding of a text of locale, its zero value UTF-8, and
// the warning for one nothing in the text names. pass goes over the text once.
func detect(locale string, pass func(read func(piece []byte)) error) (page, []typeset.Warning, error) {
	var s survey
	if err := pass(s.read); err != nil {
		return page{}, nil, err
	}
	if p, ok := s.marked(); ok {
		return p, nil, nil
	}
	if s.valid() {
		return page{}, nil, nil
	}
	p := pageOf(locale)
	if p != windows1252 && !p.wide {
		return p, nil, nil
	}
	refused := ""
	if p.wide {
		c := check{t: p.enc.NewDecoder()}
		if err := pass(c.read); err != nil {
			return page{}, nil, err
		}
		if c.valid() {
			return p, nil, nil
		}
		refused = fmt.Sprintf(" nor %s, the code page of the locale %s", p.name, warn.Shown(locale))
	}
	msg := fmt.Sprintf("the text is not UTF-8%s, and is read as Windows-1252", refused)
	if s.high > s.letters {
		msg += "; most of its letters lie outside ASCII, so it is probably not in a Western language: write the file as UTF-8, or give the locale of its language"
	} else {
		msg += "; write the file as UTF-8 if some characters are wrong"
	}
	return windows1252, []typeset.Warning{{Code: warn.EncodingGuessed, Effect: warn.Approximated, Message: msg}}, nil
}
