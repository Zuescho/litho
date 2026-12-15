package document

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// TestNewDocument_ACancelledOpenIsNotADamagedFile pins that an open the
// context ends reports the context's error, not a damaged cross-reference
// table: the file was never judged. A caller that answers a damaged file as
// the client's mistake would otherwise blame the client for its own timeout.
func TestNewDocument_ACancelledOpenIsNotADamagedFile(t *testing.T) {
	t.Parallel()

	data := unlistedObjectsPDF(0, 0)
	if _, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil); err != nil {
		t.Fatalf("the fixture does not open: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("NewDocument with a cancelled context: %v, want context.Canceled", err)
	}
	if errors.Is(err, ErrDamagedXRef) {
		t.Errorf("a cancelled open reports a damaged cross-reference table: %v", err)
	}
}

// TestNewDocument_CancelIsNoDamagedTable pins that an open whose context
// ends reports the context's error, not a damaged cross-reference table: the
// parse the ended context failed sent the open to the rebuild, which failed on
// the same context, and a file with an intact table was reported damaged.
func TestNewDocument_CancelIsNoDamagedTable(t *testing.T) {
	t.Parallel()
	data := listedAndUnlistedPDF(10)
	if _, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil); err != nil {
		t.Fatalf("live context: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrDamagedXRef) {
		t.Fatalf("ended context: err = %v, want context.Canceled and no ErrDamagedXRef", err)
	}
}

// cancelAtReader cancels its context at its read number at, counted from 1,
// and serves every read from r.
type cancelAtReader struct {
	r      *bytes.Reader
	at     int
	reads  int
	cancel context.CancelFunc
}

func (c *cancelAtReader) ReadAt(p []byte, off int64) (int, error) {
	c.reads++
	if c.reads == c.at {
		c.cancel()
	}
	return c.r.ReadAt(p, off)
}

// TestNewDocument_CancelAtAnyReadReportsTheCancel pins that an open whose
// context ends at any of its reads returns the context's error and no
// Document: the steps after the table's parse read the optional content and
// the catalog version through lookups an ended context fails, and each reads a
// failure as an entry the file lacks, so an open that went on returned a
// Document without them.
func TestNewDocument_CancelAtAnyReadReportsTheCancel(t *testing.T) {
	t.Parallel()
	data := listedAndUnlistedPDF(10)
	counted := &cancelAtReader{r: bytes.NewReader(data), cancel: func() {}}
	if _, err := NewDocument(context.Background(), counted, int64(len(data)), nil); err != nil {
		t.Fatalf("live context: %v", err)
	}
	for at := 1; at <= counted.reads; at++ {
		ctx, cancel := context.WithCancel(context.Background())
		r := &cancelAtReader{r: bytes.NewReader(data), at: at, cancel: cancel}
		doc, err := NewDocument(ctx, r, int64(len(data)), nil)
		cancel()
		if doc != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel at read %d of %d: doc = %v, err = %v, want no Document and context.Canceled", at, counted.reads, doc != nil, err)
		}
	}
}
