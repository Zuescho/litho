package document

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestScanObjects_OrdersNothingOnceDone pins that the catalog scan started on
// an ended context returns before it ranges the index, which copies and
// orders every entry first. A lookup of the trailer's /Root that a cancel made
// fail brings each catalog lookup of a cancelled run here. It counts
// allocations, not time, and so runs alone.
func TestScanObjects_OrdersNothingOnceDone(t *testing.T) {
	data := listedAndUnlistedPDF(1000)
	doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.AugmentXRef(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	never := func(ast.PdfDict) bool { return false }
	allocs := testing.AllocsPerRun(5, func() {
		if ref, dict := scanObjects(ctx, doc, never); dict != nil || ref.ObjectNum != 0 {
			t.Fatalf("scanObjects on an ended context = %v, %v, want nothing", ref, dict)
		}
	})
	if allocs != 0 {
		t.Fatalf("scanObjects on an ended context allocated %.0f times a run, want 0", allocs)
	}
}
