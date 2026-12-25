package bookmarks

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// TestGenerate_EndedContextIsNoOutline pins that a generation whose context
// ended returns the context's error, not the outline of the pages extracted
// before it ended: the callers leave out each page the ended context failed,
// and the sources stop where it ends.
func TestGenerate_EndedContextIsNoOutline(t *testing.T) {
	t.Parallel()
	input := Input{Pages: slices.Values(tiedSizePages())}
	live, err := Generate(context.Background(), input, Options{})
	if err != nil || len(live) == 0 {
		t.Fatalf("live context: %d bookmarks, err %v, want an outline", len(live), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := Generate(ctx, input, Options{}); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("ended context: %d bookmarks, err %v, want none and context.Canceled", len(got), err)
	}
}
