package pdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestRemediatePDFUA_TagsUntaggedTextOfTaggedPages pins that PDF/UA
// remediation of a page whose author tagged one paragraph gives a reader the
// rest of its text through the structure tree, and keeps a running footer
// apart as a pagination artifact: the text extraction that leaves artifacts
// out, which reads what assistive technology reads, keeps the body.
func TestRemediatePDFUA_TagsUntaggedTextOfTaggedPages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	page := func(n int) string {
		return "/P <</MCID 0>> BDC BT /F1 12 Tf 72 700 Td (Invoice) Tj ET EMC\n" +
			"BT /F1 12 Tf 72 600 Td (Amount due 120 EUR) Tj ET\n" +
			fmt.Sprintf("BT /F1 9 Tf 300 30 Td (Page %d) Tj ET\n", n)
	}
	var objs []string
	objs = append(objs,
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Lang (en) >>",
		"<< /Type /Pages /Kids [7 0 R 8 0 R] /Count 2 >>",
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [5 0 R] 1 [6 0 R]] >> /ParentTreeNextKey 2 >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [5 0 R 6 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 7 0 R /K 0 >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 8 0 R /K 0 >>",
	)
	for i := range 2 {
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R"+
			" /Resources << /Font << /F1 11 0 R >> >> /StructParents %d >>", 9+i, i))
	}
	for i := range 2 {
		c := page(i + 1)
		objs = append(objs, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(c), c))
	}
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	data := buildPDF(objs)

	for _, profile := range []models.PDFUAProfile{models.PDFUA1, models.PDFUA2} {
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		w := NewWriter(r)
		if _, err := w.RemediatePDFUA(ctx, profile, WithLanguage("en")); err != nil {
			t.Fatalf("%s: RemediatePDFUA: %v", profile, err)
		}
		var out bytes.Buffer
		if err := w.WriteTo(ctx, &out); err != nil {
			t.Fatalf("%s: WriteTo: %v", profile, err)
		}
		r.Close()
		got, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
		if err != nil {
			t.Fatalf("%s: reopen: %v", profile, err)
		}
		for p := 1; p <= 2; p++ {
			text, err := got.ExtractText(ctx, p)
			if err != nil {
				t.Fatalf("%s: page %d: %v", profile, p, err)
			}
			if !strings.Contains(text, "Amount due") {
				t.Errorf("%s: page %d reads %q without artifacts, want the untagged body", profile, p, text)
			}
			if strings.Contains(text, "Page") {
				t.Errorf("%s: page %d reads %q without artifacts, want the page number as furniture", profile, p, text)
			}
		}
		got.Close()
	}
}
