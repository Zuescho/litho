package content

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestParse_HoldsContent pins that an operation on a document holds memory for
// the largest content it parses, until it ends, and that a parse it has no
// room for ends with its context.
func TestParse_HoldsContent(t *testing.T) {
	t.Parallel()
	large, small := []byte(strings.Repeat("0 0 1 1 re f\n", 20_000)), []byte(strings.Repeat("q Q\n", 50_000))
	pool := limits.NewPool(16<<20, 1, nil)
	ctx, release, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), pool), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, data := range [][]byte{small, large, small, large} {
		if _, err := ParseStreamData(ctx, data); err != nil {
			t.Fatal(err)
		}
	}
	want := int64(len(large)) * contentCost
	if held := pool.Stats().Held; held < want || held > want+1 {
		t.Errorf("%d bytes held, want the %d of the largest content", held, want)
	}

	other, cancel := context.WithCancel(limits.ContextWithPool(t.Context(), pool))
	defer cancel()
	other, end, err := limits.HoldDocuments(other, 12<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	cancel()
	if _, err := ParseStreamData(other, large); !errors.Is(err, context.Canceled) {
		t.Errorf("a parse past the room left: %v, want the error of the context", err)
	}
}
