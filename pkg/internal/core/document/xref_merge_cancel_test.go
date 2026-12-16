package document

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/xref"
)

// checksAfterContext reports no error for its first after checks of Err, then
// context.Canceled, so a test can end a run at a chosen checkpoint.
type checksAfterContext struct {
	context.Context
	checks, after int
}

func (c *checksAfterContext) Err() error {
	c.checks++
	if c.checks > c.after {
		return context.Canceled
	}
	return nil
}

// TestMergeSection_StopsOnceDone pins that writing a cross-reference
// section into the index looks at the context every mergeCheckInterval
// entries and returns its error: a section lists every object of a file, and
// writing a million of them held an open a cancel had ended for up to
// 160 ms.
func TestMergeSection_StopsOnceDone(t *testing.T) {
	t.Parallel()
	section := make(map[int]xref.XRefEntry)
	for i := range 2*mergeCheckInterval + 1 {
		section[i+1] = xref.XRefEntry{Type: xref.XRefTypeNormal, Offset: int64(10 * (i + 1))}
	}

	live := &Document{xrefEntries: make(map[int]xref.XRefEntry)}
	if err := live.mergeSection(context.Background(), section); err != nil || len(live.xrefEntries) != len(section) {
		t.Fatalf("live context: %d entries merged, err %v, want %d", len(live.xrefEntries), err, len(section))
	}

	ctx := &checksAfterContext{Context: context.Background(), after: 1}
	cut := &Document{xrefEntries: make(map[int]xref.XRefEntry)}
	if err := cut.mergeSection(ctx, section); !errors.Is(err, context.Canceled) {
		t.Fatalf("context ended at the second check: %v, want context.Canceled", err)
	}
	if len(cut.xrefEntries) != mergeCheckInterval {
		t.Fatalf("context ended at the second check: %d entries merged, want %d", len(cut.xrefEntries), mergeCheckInterval)
	}
}
