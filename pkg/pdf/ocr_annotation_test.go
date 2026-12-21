package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
)

// scanWithFieldPDF builds a page of 200 by 200 points that a grey image of
// 40 pixels covers, with a text field whose widget, at rect, shows "Ada".
func scanWithFieldPDF(rect string) []byte {
	img := bytes.Repeat([]byte{40}, 40*40)
	const draw = "q 200 0 0 200 0 0 cm /Im0 Do Q\n"
	const ap = "BT /Helv 9 Tf 2 6 Td (Ada) Tj ET"
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [6 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /Im0 5 0 R >> >> /Annots [6 0 R] >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(draw), draw),
		fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width 40 /Height 40 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n%s\nendstream", len(img), img),
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (Ada) /F 4 /Rect " + rect + " /AP << /N 7 0 R >> >>",
		fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 80 20] /Resources << /Font << /Helv << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> >> /Length %d >>\nstream\n%s\nendstream", len(ap), ap),
	})
}

// TestExtractText_AnnotationTextOverAScan pins what ExtractText with
// annotation text returns for a scanned page whose content holds no text: the
// text a widget shows on the page, and no request for OCR. A widget outside
// the page's CropBox shows nothing, so the page shows a scan alone and
// ErrRequiresOCR stands.
//
// # Corpus evidence
//
//   - pdfjs issue18973.pdf: page 1 is a scan whose two widgets lie at y 10
//     to 80 below a CropBox that starts at y 382; WithHiddenText reads
//     their text.
func TestExtractText_AnnotationTextOverAScan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name, rect, want string
		ocr              bool
	}{
		{"on the page", "[10 10 90 30]", "Ada", false},
		{"off the CropBox", "[10 -100 90 -80]", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := scanWithFieldPDF(tc.rect)
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			text, err := r.ExtractText(ctx, 1, WithAnnotationText())
			if text != tc.want || errors.Is(err, ErrRequiresOCR) != tc.ocr || (err != nil && !tc.ocr) {
				t.Errorf("ExtractText = %q, %v; want %q, asking for OCR %v", text, err, tc.want, tc.ocr)
			}
		})
	}
}
