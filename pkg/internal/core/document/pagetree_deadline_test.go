package document

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

// expiringContext reports no error for its first checks of Err, then
// context.DeadlineExceeded, so a test can stop a walk at each of its steps.
type expiringContext struct {
	context.Context
	checks atomic.Int64
	after  int64
}

func (c *expiringContext) Err() error {
	if c.checks.Add(1) > c.after {
		return context.DeadlineExceeded
	}
	return nil
}

// buildFlatPageTreePDF builds a root /Pages node listing n pages.
func buildFlatPageTreePDF(n int) []byte {
	kids := make([]string, n)
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	for i := range n {
		kids[i] = fmt.Sprintf("%d 0 R", i+3)
		objs = append(objs, "<< /Type /Page /Parent 2 0 R >>")
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 595 842] >>", strings.Join(kids, " "), n)

	var body strings.Builder
	body.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = body.Len()
		fmt.Fprintf(&body, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xrefOffset := body.Len()
	fmt.Fprintf(&body, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&body, "%010d 00000 n\r\n", off)
	}
	fmt.Fprintf(&body, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefOffset)
	return []byte(body.String())
}

// TestResolvePages_DeadlineIsNoDamagedBranch pins that a deadline reached
// while a kid resolves fails the walk: pruning that kid as a damaged branch
// returned the pages before it with no error, so a split of the last pages
// of a 12-page document failed as out of bounds instead of as late.
func TestResolvePages_DeadlineIsNoDamagedBranch(t *testing.T) {
	t.Parallel()
	const pageCount = 12
	pdf := buildFlatPageTreePDF(pageCount)
	for after := int64(0); ; after++ {
		doc, err := NewDocument(context.Background(), bytes.NewReader(pdf), int64(len(pdf)), nil)
		if err != nil {
			t.Fatal(err)
		}
		catalog, err := ResolveCatalog(context.Background(), doc)
		if err != nil {
			t.Fatal(err)
		}
		ctx := &expiringContext{Context: context.Background(), after: after}
		pages, err := ResolvePages(ctx, doc, catalog)
		if err == nil && len(pages) == pageCount {
			if after == 0 {
				t.Fatal("the walk never checked its context")
			}
			return
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expiring after %d checks: %d pages, error %v, want %d pages or context.DeadlineExceeded", after, len(pages), err, pageCount)
		}
	}
}
