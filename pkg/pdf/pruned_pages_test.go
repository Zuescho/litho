package pdf

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestReader_PrunedPagesListsTheKidsLeftOut pins the record of a page tree
// walk that leaves kids out: a kid that is no dictionary and one naming an
// object the file lacks are listed, by object number, while the page that
// reads is the document's one page.
func TestReader_PrunedPagesListsTheKidsLeftOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 9 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"(not a page)",
	})
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	if n, err := r.PageCount(ctx); err != nil || n != 1 {
		t.Fatalf("PageCount = %d, %v; want 1", n, err)
	}
	pruned, err := r.prunedPages(ctx)
	if err != nil {
		t.Fatalf("prunedPages: %v", err)
	}
	if len(pruned) != 2 || pruned[0].Object != 4 || pruned[1].Object != 9 {
		t.Fatalf("pruned %+v, want objects 4 and 9", pruned)
	}
	for _, p := range pruned {
		if p.Err == nil {
			t.Errorf("object %d pruned without a reason", p.Object)
		}
	}
	whole := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	})
	r2, err := Open(ctx, bytes.NewReader(whole), int64(len(whole)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r2.Close()
	if pruned, err := r2.prunedPages(ctx); err != nil || len(pruned) != 0 {
		t.Errorf("a sound tree: pruned %+v, %v; want none", pruned, err)
	}
}

// prunedPages returns the kids of the page tree the walk of
// [Reader.resolvePages] left out, each with the pages below it, in the order
// the walk met them. Safe for concurrent use.
func (r *Reader) prunedPages(ctx context.Context) ([]document.PrunedPageKid, error) {
	if _, err := r.resolvePages(ctx); err != nil {
		return nil, err
	}
	return r.pages.Load().pruned, nil
}
