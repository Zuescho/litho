package mutations

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// TestStructOutputSettle_StopsBeforeListingTheCopiedObjects pins that
// settling a source looks at the context before each listing of the objects
// copied for it, which orders every one of them, and returns the context's
// error: the objects of a source whose copied content names no structure key
// were listed twice with no look at the context, and settled under a context
// that had ended.
func TestStructOutputSettle_StopsBeforeListingTheCopiedObjects(t *testing.T) {
	t.Parallel()
	alloc := writer.NewObjAllocator(0)
	pages := make([]ast.PdfIndirectRef, 2048)
	for i := range pages {
		pages[i] = ast.PdfIndirectRef{ObjectNum: i + 1}
	}
	newSource := func() *structSource {
		return &structSource{copier: writer.NewCopier(nil, alloc), pageRefs: pages}
	}
	out := &structOutput{alloc: alloc, ids: map[string]ast.PdfObject{}, parentTree: map[int]ast.PdfObject{}}
	if err := out.settle(context.Background(), newSource()); err != nil {
		t.Fatalf("live context: %v", err)
	}
	// The first check is the round's, the second the renumbering's.
	for after := range int64(2) {
		ctx := &endingContext{Context: context.Background(), after: after}
		if err := out.settle(ctx, newSource()); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("ending after %d checks: %v, want the context's error", after, err)
		}
	}
}
