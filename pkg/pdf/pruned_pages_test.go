package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestReader_UnreadablePagesListsTheKidsLeftOut pins the report of a page
// tree whose walk leaves kids out: a kid that is no dictionary, one naming an
// object the file lacks, one that is its own ancestor, and a branch nested
// past the depth limit are listed in the order the tree lists them, each with
// a stable reason, while the one page that reads is the document's page.
func TestReader_UnreadablePagesListsTheKidsLeftOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 9999 0 R 5 0 R 6 0 R] /Count 4 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"(not a page)",
		"<< /Type /Pages /Parent 2 0 R /Kids [5 0 R] /Count 1 >>",
	}
	// Object 6 opens a chain of nodes of pages deeper than the limit.
	const deep = 260
	for i := range deep {
		objs = append(objs, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", 7+i))
	}
	objs = append(objs, "<< /Type /Page /MediaBox [0 0 100 100] >>")
	data := buildPDF(objs)
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	if n, err := r.PageCount(ctx); err != nil || n != 1 {
		t.Fatalf("PageCount = %d, %v; want 1", n, err)
	}
	got, err := r.UnreadablePages(ctx)
	if err != nil {
		t.Fatalf("UnreadablePages: %v", err)
	}
	want := []models.UnreadablePage{
		{ObjectNum: 4, Reason: "page tree kid is not a dictionary"},
		{ObjectNum: 9999, Reason: "object not found in xref"},
		{ObjectNum: 5, Reason: "page tree kid is its own ancestor"},
		{ObjectNum: 6 + 256, Reason: "page tree nested deeper than 256 levels"},
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("UnreadablePages:\n got  %s\n want %s", gotJSON, wantJSON)
	}
}

// TestReader_UnreadablePagesEmptyForASoundTree pins that a page tree that
// reads whole reports nothing left out, as an empty list.
func TestReader_UnreadablePagesEmptyForASoundTree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	})
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	got, err := r.UnreadablePages(ctx)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("UnreadablePages = %#v, %v; want an empty list", got, err)
	}
}
