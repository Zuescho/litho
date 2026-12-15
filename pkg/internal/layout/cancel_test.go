package layout

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestAssemble_StopsAtTheNextPage checks that assembling the pages stops at
// the page after the one the context ended on: the margin content of a
// page, which a word processor lays out anew on every page, is asked of
// one page of fifty.
func TestAssemble_StopsAtTheNextPage(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	kids := make([]*Node, 50)
	for i := range kids {
		kids[i] = el(sty(height(30)))
	}
	asked := 0
	opts := Options{
		Page: page(20, 30),
		MarginContent: func(PageInfo, int) []typeset.Fragment {
			asked++
			cancel()
			return nil
		},
	}
	_, err := Layout(ctx, doc(kids...), ahem(t), opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Layout: %v, want context.Canceled", err)
	}
	if asked != 1 {
		t.Errorf("margin content asked of %d pages, want 1", asked)
	}
}
