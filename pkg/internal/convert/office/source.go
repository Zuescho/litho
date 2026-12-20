package office

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// Source is the source of a package conversion, read once: its first
// bytes up to a hold in memory, and the whole of it in a temp file when it
// passes the hold. A zip package is read where it lies through
// [Source.ReadAt]: its parts inflate on demand, so a source of pictures
// costs the conversion what it parses, not its size. The bytes read are
// the same wherever they lie, so the output is too.
//
// A Source belongs to one conversion. Its reads are safe for concurrent
// use until [Source.Close], which removes its file and gives back its
// charge.
type Source struct {
	// data is the source when it is held in memory, nil when it lies in
	// file.
	data []byte
	file *os.File
	// at reads data or file.
	at   io.ReaderAt
	size int64
	// mem and charged are the budget the held bytes are charged to and
	// what they cost.
	mem     *limits.Budget
	charged int64
}

// SourceOptions say how [ReadSource] reads a source.
type SourceOptions struct {
	// MaxBytes caps the source, [DefaultMaxInputBytes] when zero.
	MaxBytes int64
	// Hold is the most bytes the source keeps in memory; past it the
	// source goes to a temp file. Zero or less holds every byte.
	Hold int64
	// Dir is the temp file's directory, the operating system's
	// temporary directory when empty.
	Dir string
}

// sourceByteCost is what one byte of a source held in memory costs the
// conversion's budget: the byte itself.
const sourceByteCost = 1

// NewSource returns the source data holds, charged to nothing.
func NewSource(data []byte) *Source {
	return &Source{data: data, size: int64(len(data)), at: bytes.NewReader(data)}
}

// ReadSource reads src to its end, at most o.MaxBytes bytes, failing with
// [limits.ErrInputTooLarge] past them. The bytes it keeps in memory are
// charged to ctx's budget as "the source", one budget byte a byte, as they
// are read; past o.Hold, it writes them all to a temp file in o.Dir and
// gives their charge back. It returns ctx's error when ctx ends first, and
// the error of a temp file that does not write. The caller closes the
// source on every path once the conversion no longer reads it.
func ReadSource(ctx context.Context, src io.Reader, o SourceOptions) (_ *Source, err error) {
	maxBytes := o.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxInputBytes
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := &Source{mem: limits.BudgetFrom(ctx)}
	defer func() {
		if err != nil {
			_ = s.Close() // the read failed: what the source made goes with it, and its error is the one to report
		}
	}()
	hold := maxBytes
	if o.Hold > 0 {
		hold = min(o.Hold, maxBytes)
	}
	in := io.LimitReader(src, maxBytes+1)
	// One growing buffer, as [ReadAll] reads: a copy through a second
	// buffer would allocate the source twice.
	head, err := io.ReadAll(&chargingReader{r: io.LimitReader(in, hold+1), s: s})
	if err != nil {
		return nil, readError(err)
	}
	if int64(len(head)) <= hold || hold == maxBytes {
		s.data, s.size = head, int64(len(head))
		s.at = bytes.NewReader(s.data)
		return s, s.checkSize(maxBytes)
	}
	// The source passes the hold: it goes to a temp file whole, and only
	// the copy's buffer stays in memory.
	f, err := os.CreateTemp(o.Dir, "litho-source-*")
	if err != nil {
		return nil, fmt.Errorf("creating the source's temp file: %w", err)
	}
	s.file, s.at = f, f
	n, err := f.Write(head)
	if err != nil {
		return nil, fmt.Errorf("writing the source's temp file: %w", err)
	}
	head = nil
	s.mem.Release(s.charged)
	s.charged = 0
	m, err := io.Copy(f, ctxReader{ctx: ctx, r: in})
	if err != nil {
		if errors.Is(err, errSourceRead) {
			return nil, readError(err)
		}
		return nil, fmt.Errorf("writing the source's temp file: %w", err)
	}
	s.size = int64(n) + m
	return s, s.checkSize(maxBytes)
}

// checkSize fails with [limits.ErrInputTooLarge] when the source passes
// maxBytes.
func (s *Source) checkSize(maxBytes int64) error {
	if s.size > maxBytes {
		return fmt.Errorf("%w: source exceeds %d bytes", limits.ErrInputTooLarge, maxBytes)
	}
	return nil
}

// errSourceRead marks an error of the source's reader, told apart from
// one of the temp file it is copied to.
var errSourceRead = errors.New("reading the source")

// readError wraps an error met reading the source as [ReadAll] does.
func readError(err error) error {
	if errors.Is(err, errSourceRead) {
		return err
	}
	return fmt.Errorf("%w: %w", errSourceRead, err)
}

// chargingReader reads r, charging s's budget for each byte read.
type chargingReader struct {
	r io.Reader
	s *Source
}

func (c *chargingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		if cerr := c.s.mem.ChargeUnits(int64(n), sourceByteCost, "the source"); cerr != nil {
			return 0, cerr
		}
		c.s.charged += int64(n) * sourceByteCost
	}
	return n, err
}

// ctxReader reads r until ctx ends, marking r's errors with
// [errSourceRead].
type ctxReader struct {
	ctx context.Context //nolint:containedctx // lives for one ReadSource call
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, fmt.Errorf("%w: %w", errSourceRead, err)
	}
	return n, err
}

// Size returns the source's bytes.
func (s *Source) Size() int64 { return s.size }

// InMemory reports whether the source is held in memory.
func (s *Source) InMemory() bool { return s.file == nil }

// ReadAt reads the source at off, as [io.ReaderAt].
func (s *Source) ReadAt(p []byte, off int64) (int, error) {
	if s.at == nil {
		return 0, io.EOF
	}
	return s.at.ReadAt(p, off)
}

// Head returns the first n bytes of the source, fewer for a shorter
// one.
func (s *Source) Head(n int) []byte {
	if s.file == nil {
		return s.data[:min(n, len(s.data))]
	}
	head := make([]byte, min(int64(n), s.size))
	m, _ := s.ReadAt(head, 0) // a short read leaves the head short: no signature matches it
	return head[:m]
}

// Bytes returns the whole source, for a reader that needs it in one
// piece: a compound file, a flat XML document. A source in a temp file is
// read back, charged to ctx's budget as "the source" until
// [Source.Close]; one in memory is returned as it is.
func (s *Source) Bytes(ctx context.Context) ([]byte, error) {
	if s.file == nil {
		return s.data, nil
	}
	if err := s.mem.ChargeUnits(s.size, sourceByteCost, "the source"); err != nil {
		return nil, err
	}
	s.charged += s.size * sourceByteCost
	data := make([]byte, s.size)
	if _, err := s.file.ReadAt(data, 0); err != nil {
		return nil, fmt.Errorf("reading the source's temp file: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// Close removes the source's temp file, if it made one, and gives its
// charge back. It may be called more than once.
func (s *Source) Close() error {
	if s == nil {
		return nil
	}
	s.mem.Release(s.charged)
	s.charged = 0
	s.data, s.at = nil, nil
	f := s.file
	if f == nil {
		return nil
	}
	s.file = nil
	cerr := f.Close()
	if err := os.Remove(f.Name()); err != nil {
		return fmt.Errorf("removing the source's temp file: %w", err)
	}
	if cerr != nil {
		return fmt.Errorf("closing the source's temp file: %w", cerr)
	}
	return nil
}
