package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestRemediateNumbersASynthesisedCatalog pins that a remediation of a file
// whose trailer /Root names an object its table marks free writes the catalog
// the reader recovers over the page tree's root as an object of its own, so
// the catalog repairs land. It used to fail resolving the catalog.
func TestRemediateNumbersASynthesisedCatalog(t *testing.T) {
	t.Parallel()
	const content = "BT /F1 12 Tf 20 700 Td (page) Tj ET\n"
	// Object 1, the /Root, is marked free in the table, so it reads as null
	// (ISO 32000-1, 7.3.10).
	data := bytes.Replace(buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R" +
			" /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}), []byte(" 00000 n\r\n"), []byte(" 00000 f\r\n"), 1)
	for _, profile := range []models.PDFAProfile{models.PDFA1b, models.PDFA2b} {
		t.Run(string(profile), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			w := NewWriter(openColorPDF(t, data))
			t.Cleanup(func() { _ = w.Close() })
			if _, err := w.RemediatePDFA(ctx, profile); err != nil {
				t.Fatalf("RemediatePDFA: %v", err)
			}
			var buf bytes.Buffer
			if err := w.WriteTo(ctx, &buf); err != nil {
				t.Fatalf("WriteTo: %v", err)
			}
			out := openColorPDF(t, buf.Bytes())
			if n, err := out.PageCount(ctx); err != nil || n != 1 {
				t.Fatalf("PageCount = %d, %v; want 1", n, err)
			}
			xmp, err := out.XMPMetadata(ctx)
			if err != nil || xmp == nil {
				t.Fatalf("XMPMetadata: nil packet, %v; want the one the remediation wrote", err)
			}
			violations, err := out.ValidatePDFAReport(ctx, profile)
			if err != nil {
				t.Fatalf("ValidatePDFAReport: %v", err)
			}
			for _, v := range violations {
				if v.Clause == "6.7.2" || v.Clause == "6.6.2.1" || v.Clause == "6.7.11" {
					t.Errorf("catalog metadata left unrepaired: %v", v)
				}
			}
		})
	}
}
