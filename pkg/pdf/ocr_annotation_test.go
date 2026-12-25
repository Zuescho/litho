package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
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

// inkOCR is an OCR engine that recognizes every image as "SCAN" and records
// whether an image it was handed holds a black pixel, which the grey scan
// alone does not.
type inkOCR struct {
	mu    sync.Mutex
	black bool
}

func (o *inkOCR) Extract(img image.Image) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, g, bl, _ := img.At(x, y).RGBA(); r < 0x1000 && g < 0x1000 && bl < 0x1000 {
				o.black = true
				return "SCAN", nil
			}
		}
	}
	return "SCAN", nil
}

// TestExtractText_OCRReadsAScanUnderAField pins that the page's own content
// decides whether a scan goes to the OCR engine: a widget showing text over
// the scan does not keep it from the engine, and its text follows what the
// engine reads. The page drawn for the engine leaves the widget out when its
// text is asked for, so the engine does not read it a second time, and keeps
// it otherwise.
func TestExtractText_OCRReadsAScanUnderAField(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name        string
		limits      models.Limits
		annotations bool
		want        string
		black       bool
	}{
		{"the image, with annotation text", models.Limits{}, true, "SCAN\nAda", false},
		{"the page drawn, with annotation text", models.Limits{MaxImagePixels: 1000}, true, "SCAN\nAda", false},
		{"the page drawn, without annotation text", models.Limits{MaxImagePixels: 1000}, false, "SCAN", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := scanWithFieldPDF("[10 10 90 30]")
			engine := &inkOCR{}
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithOCREngine(engine), WithLimits(tc.limits))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			var opts []ExtractTextOption
			if tc.annotations {
				opts = append(opts, WithAnnotationText())
			}
			text, err := r.ExtractText(ctx, 1, opts...)
			if err != nil || text != tc.want {
				t.Fatalf("ExtractText = %q, %v; want %q", text, err, tc.want)
			}
			if engine.black != tc.black {
				t.Errorf("the engine saw the widget's text: %v, want %v", engine.black, tc.black)
			}
		})
	}
}

// TestExtractMarkdown_OCRReadsAScanUnderAField pins the same for Markdown: the
// recognized text, then the widget's.
func TestExtractMarkdown_OCRReadsAScanUnderAField(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := scanWithFieldPDF("[10 10 90 30]")
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithOCREngine(&inkOCR{}))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	md, err := r.ExtractMarkdown(ctx, nil, WithAnnotationText())
	if err != nil || md != "SCAN\n\nAda\n" {
		t.Errorf("ExtractMarkdown = %q, %v; want the recognized text, then the widget's", md, err)
	}
}

// countingOCR counts the pictures it is given.
type countingOCR struct{ asked atomic.Int64 }

func (o *countingOCR) Extract(image.Image) (string, error) {
	o.asked.Add(1)
	return "SCAN", nil
}

// TestExtractMarkdown_OCRReadsAScanOnce pins that a scan goes to the engine
// once in a document whose structure tree names content no page marks: its
// pages are read again for their layout, and the engine is not asked again.
func TestExtractMarkdown_OCRReadsAScanOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := bytes.Replace(scanWithFieldPDF("[10 10 90 30]"), []byte("/AcroForm << /Fields [6 0 R] >>"),
		[]byte("/StructTreeRoot << /K << /S /P /Pg 3 0 R /K 0 >> >>"), 1)
	engine := &countingOCR{}
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithOCREngine(engine))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	md, err := r.ExtractMarkdown(ctx, nil)
	if err != nil || md != "SCAN\n" {
		t.Errorf("ExtractMarkdown = %q, %v; want the recognized text", md, err)
	}
	if asked := engine.asked.Load(); asked != 1 {
		t.Errorf("the engine was asked %d times, want once", asked)
	}
}
