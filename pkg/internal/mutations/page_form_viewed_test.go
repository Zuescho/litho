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

// damagedPartsPDF builds a one-page document whose /Contents lists a sound
// stream, a FlateDecode stream whose data is no zlib stream, an object the
// file does not define, and a dictionary.
func damagedPartsPDF(t *testing.T) []byte {
	t.Helper()

	sound := "BT /F1 12 Tf 10 10 Td (SOUND) Tj ET"
	broken := "this is not zlib data"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents [4 0 R 5 0 R 9 0 R 6 0 R] >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(sound), sound),
		fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", len(broken), broken),
		"<< /Not /AStream >>",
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

// TestPageFormContent_LeavesOutPartsAViewerLeavesOut pins that the form a
// stamp or a composition draws a source page through holds what rendering and
// text extraction read of the page: the sound streams, decoded, without the
// parts a viewer leaves out.
//
// ISO 32000-1, 7.8.2 joins the streams of a /Contents array into the page's
// content. A part that does not decode, does not resolve or is no stream draws
// nothing in a viewer, and [content.ParsePageContent] leaves it out the same
// way. Stamping or composing such a page refused the whole write.
//
// # Corpus evidence
//
//   - pdfjs issue17190_1.pdf: 37 of the 77 streams of page 1 do not decode
//     ("unexpected EOF"); text and rendering read the other 40.
//   - pdfjs PDFBOX-4352-0.pdf, poppler-395-0-fuzzed.pdf: the one content
//     stream of page 1 is no zlib stream.
func TestPageFormContent_LeavesOutPartsAViewerLeavesOut(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := damagedPartsPDF(t)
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

	form, err := writer.PageFormContent(ctx, doc, pages[0].Dict, ast.PdfDict{})
	if err != nil {
		t.Fatalf("PageFormContent refused a page a viewer draws: %v", err)
	}
	if _, hasFilter := form.Dict["Filter"]; hasFilter {
		t.Errorf("form /Filter = %v, want none: the data is decoded", form.Dict["Filter"])
	}
	got, err := form.Bytes(ctx)
	if err != nil {
		t.Fatalf("form bytes: %v", err)
	}
	if want := "BT /F1 12 Tf 10 10 Td (SOUND) Tj ET"; string(bytes.TrimSpace(got)) != want {
		t.Errorf("form content = %q, want the sound stream alone, %q", got, want)
	}

	// The page edits read the page whole or not at all.
	if _, err := writer.PageContents(ctx, nil, doc, pages[0].Dict); err == nil {
		t.Error("PageContents read a page with a part that does not decode: the edits that rewrite a page must see it whole")
	}
}
