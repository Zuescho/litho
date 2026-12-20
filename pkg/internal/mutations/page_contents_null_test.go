package mutations

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// nullContentsPDF builds a one-page document whose page writes /Contents as
// contents. Object 9 is never defined.
func nullContentsPDF(t *testing.T, contents string) []byte {
	t.Helper()

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents " + contents + " >>",
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// TestPageContents_NullContentsIsAnEmptyPage pins that a /Contents that is
// null, or that names an object the file does not define, reads as a page
// with no content.
//
// A reference to an undefined object is the null object (ISO 32000-1,
// 7.3.10), and a null value is the entry's absence (7.3.7). Rendering and text
// extraction read such a page as empty, as pdf.js and poppler do; stamping,
// composing and redaction refused it.
//
// # Corpus evidence
//
//   - pdfjs issue15803.pdf: its page's /Contents is null; StampPDF and Compose
//     refused it as a source page while rendering and text read it.
func TestPageContents_NullContentsIsAnEmptyPage(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		contents string
	}{
		{"null", "null"},
		{"undefined object", "9 0 R"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			data := nullContentsPDF(t, tc.contents)
			doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
			if err != nil {
				t.Fatalf("NewDocument: %v", err)
			}
			catalog, err := document.ResolveCatalog(ctx, doc)
			if err != nil {
				t.Fatalf("ResolveCatalog: %v", err)
			}
			pages, err := document.ResolvePages(ctx, doc, catalog)
			if err != nil || len(pages) == 0 {
				t.Fatalf("ResolvePages: %v (%d pages)", err, len(pages))
			}

			got, err := writer.PageContents(ctx, nil, doc, pages[0].Dict)
			if err != nil {
				t.Fatalf("PageContents: %v", err)
			}
			if len(got) != 0 {
				t.Errorf("PageContents = %q, want no content", got)
			}

			form, err := writer.PageFormContent(ctx, doc, pages[0].Dict, ast.PdfDict{})
			if err != nil {
				t.Fatalf("PageFormContent: %v", err)
			}
			formData, err := form.Bytes(ctx)
			if err != nil {
				t.Fatalf("form bytes: %v", err)
			}
			if len(formData) != 0 {
				t.Errorf("PageFormContent = %q, want no content", formData)
			}

			if _, _, err := pageContentStreams(ctx, nil, doc, pages[0].Dict); err != nil {
				t.Errorf("pageContentStreams: %v", err)
			}
		})
	}
}
