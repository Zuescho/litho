package layout

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestPaint_StopsSoonAfterCancel checks that painting a block of many
// boxes stops within a charge step of the display list once the context
// ends, rather than paint the rest of the flow: the context is cancelled
// while the first of 4,000 vector pictures is drawn, and fewer than a
// quarter of them are drawn.
//
// # Corpus evidence
//
//   - litho/stress html-bordered-spans: a cancel came back after up to
//     1,429 ms, most answered as a budget refusal; 26 ms at most after.
//   - litho/docx hostile-check-boxes: 114 ms at most before, 4.2 ms after.
func TestPaint_StopsSoonAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const n = 4000
	drawn := 0
	pic := &Picture{Width: px(4), Height: px(2), Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		drawn++
		cancel()
		return []typeset.Fragment{&typeset.Path{Ops: rectOps(r), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}}
	}}
	kids := make([]*Node, n)
	for i := range kids {
		kids[i] = &Node{Kind: Replaced, Style: sty(), Picture: pic}
	}
	_, err := Layout(ctx, doc(kids...), ahem(t), Options{Page: page(100, 10000)})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Layout: %v, want context.Canceled", err)
	}
	if drawn == 0 || drawn > n/4 {
		t.Errorf("%d of %d pictures drawn after the cancel, want under %d", drawn, n, n/4)
	}
}

// TestAssemble_StopsAtTheNextPage checks that assembling the pages stops at
// the page after the one the context ended on: the margin content of a
// page, which a word processor lays out anew on every page, is asked of
// one page of fifty.
//
// # Corpus evidence
//
//   - litho/docx hostile-styleref-flood: a cancel came back after up to
//     129 ms before, 3.4 ms at most after.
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
