package mutations

import (
	"bytes"
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/models"
)

// TestPageDrawWalk_SameResultInEveryMapOrder pins a form reached by two
// routes when the depth budget lets only the shorter one walk below it. The
// page names forms /A and /B; /A draws /B one form deeper, and /B draws a
// third form. Walked from /A first, the third form lies past a budget of two
// forms and the walk is truncated; from /B first it is not. Resource names
// are walked in byte order, so the walk gives one answer.
func TestPageDrawWalk_SameResultInEveryMapOrder(t *testing.T) {
	ctx := context.Background()
	data := attachPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /XObject << /A 4 0 R /B 5 0 R >> >> >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Y 5 0 R >> >> /Length 0 >>\nstream\n\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Z 6 0 R >> >> /Length 0 >>\nstream\n\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length 0 >>\nstream\n\nendstream",
		"<< /Length 0 >>\nstream\n\nendstream",
	)
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(models.Limits{MaxFormDepth: 2}))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		t.Fatalf("ResolvePages: %v", err)
	}
	alloc := writer.NewObjAllocator(doc.HighestObjectNumber(ctx))
	for range 50 {
		w := newPageDrawWalk(alloc, doc)
		w.page(ctx, pages[0])
		if got := slices.Sorted(maps.Keys(w.streams)); !w.truncated || !slices.Equal(got, []int{4, 5, 7}) {
			t.Fatalf("walk drew %v, truncated %v; want [4 5 7], truncated", got, w.truncated)
		}
	}
}
