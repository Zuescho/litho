package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestReader_SkippedPageContentListsThePartsLeftOut pins the report of the
// content parts a page's reads leave out: a /Contents element naming an
// object the file lacks, one that is no stream, and a stream that does not
// decode are listed with their page and a stable reason, while the part
// that reads still gives the page its text.
func TestReader_SkippedPageContentListsThePartsLeftOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const text = "BT /F1 12 Tf 10 10 Td (kept) Tj ET"
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 8 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 7 0 R >> >> /Contents 4 0 R >>",
		"<< /Length 34 >>\nstream\n" + text + "\nendstream",
		"(not a stream)",
		"<< /Filter /FlateDecode /Length 8 >>\nstream\nnot zlib\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 7 0 R >> >> /Contents [4 0 R 99 0 R 5 0 R 6 0 R] >>",
	})
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	if got, err := r.ExtractText(ctx, 2); err != nil || got == "" {
		t.Fatalf("ExtractText = %q, %v; want the kept part's text", got, err)
	}
	got, err := r.SkippedPageContent(ctx)
	if err != nil {
		t.Fatalf("SkippedPageContent: %v", err)
	}
	want := []models.SkippedContent{
		{Page: 2, ObjectNum: 99, Reason: "object not found in xref"},
		{Page: 2, ObjectNum: 5, Reason: "/Contents element is not a stream"},
		{Page: 2, ObjectNum: 6, Reason: "stream data is damaged"},
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("SkippedPageContent:\n got  %s\n want %s", gotJSON, wantJSON)
	}
}

// TestReader_SkippedPageContentEmptyWhenEveryPartReads pins that a page whose
// content reads whole reports nothing left out, as an empty list.
func TestReader_SkippedPageContentEmptyWhenEveryPartReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents [4 0 R 4 0 R] >>",
		"<< /Length 18 >>\nstream\n0 0 10 10 re f\n\nendstream",
	})
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	got, err := r.SkippedPageContent(ctx)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("SkippedPageContent = %#v, %v; want an empty list", got, err)
	}
}
