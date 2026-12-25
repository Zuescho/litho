package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/models"
)

// sizeOCR is an OCR engine that records the size of every image it is
// handed and recognizes it as that size.
type sizeOCR struct {
	mu    sync.Mutex
	sizes []image.Point
}

func (o *sizeOCR) Extract(img image.Image) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	b := img.Bounds()
	o.sizes = append(o.sizes, b.Size())
	return fmt.Sprintf("%dx%d", b.Dx(), b.Dy()), nil
}

// scanPDF builds a page of 200 by 200 points drawing each of images, grey
// images of side pixels, over the whole page.
func scanPDF(images, side int) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"", "",
	}
	var xobjects, content strings.Builder
	for i := range images {
		num := 5 + i
		fmt.Fprintf(&xobjects, "/Im%d %d 0 R ", i, num)
		fmt.Fprintf(&content, "q 200 0 0 200 0 0 cm /Im%d Do Q\n", i)
		data := bytes.Repeat([]byte{byte(40 * (i + 1))}, side*side)
		objs = append(objs, fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n%s\nendstream",
			side, side, len(data), data))
	}
	objs[2] = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << " + xobjects.String() + ">> >> >>"
	objs[3] = fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", content.Len(), content.String())
	return buildPDF(objs)
}

// TestExtractText_OCRHandsOverTheImageOrThePage pins what a scanned page
// hands the OCR engine: its one image within the image budget as it is, and
// the page drawn at 300 dpi when it shows several images or one past the
// budget.
func TestExtractText_OCRHandsOverTheImageOrThePage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		images int
		limits models.Limits
		want   image.Point
	}{
		{"one image", 1, models.Limits{}, image.Pt(40, 40)},
		{"two images over each other", 2, models.Limits{}, image.Pt(834, 834)},
		{"one image past the image budget", 1, models.Limits{MaxImagePixels: 1000}, image.Pt(834, 834)},
		{"two images past the render budget", 2, models.Limits{MaxRenderPixels: 250_000}, image.Pt(500, 500)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			data := scanPDF(tc.images, 40)
			engine := &sizeOCR{}
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithOCREngine(engine), WithLimits(tc.limits))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			text, err := r.ExtractText(ctx, 1)
			if err != nil {
				t.Fatalf("ExtractText: %v", err)
			}
			if len(engine.sizes) != 1 || text != fmt.Sprintf("%dx%d", engine.sizes[0].X, engine.sizes[0].Y) {
				t.Fatalf("text %q from %v, want the text of one image", text, engine.sizes)
			}
			if got := engine.sizes[0]; got.X > tc.want.X || got.Y > tc.want.Y || got.X < tc.want.X-1 || got.Y < tc.want.Y-1 {
				t.Errorf("engine handed %v, want %v", got, tc.want)
			}
		})
	}
}

// TestExtractText_OCRFailsOnAPageMissingAnImage pins that a page drawn for
// the OCR engine without one of its images, a JPEG that does not decode or
// a progressive one past the image budget, fails with ErrOCRFailed rather
// than hand the engine part of the page.
func TestExtractText_OCRFailsOnAPageMissingAnImage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stored := append([]byte("/BitsPerComponent 8 /Length 1600 >>\nstream\n"), bytes.Repeat([]byte{40}, 1600)...)
	progressive := imagetest.JPEG(image.NewGray(image.Rect(0, 0, 40, 40)), imagetest.JPEGOptions{Components: 1, Progressive: true})
	jpeg := func(data []byte) []byte {
		return fmt.Appendf(nil, "/BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n%s", len(data), data)
	}
	for _, tc := range []struct {
		name   string
		image  []byte
		limits models.Limits
		calls  int
	}{
		{"damaged", jpeg(bytes.Repeat([]byte{40}, 1600)), models.Limits{}, 0},
		{"past the image budget", jpeg(progressive), models.Limits{MaxImagePixels: 100}, 0},
		{"within the image budget", jpeg(progressive), models.Limits{}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := bytes.Replace(scanPDF(2, 40), stored, tc.image, 1)
			engine := &sizeOCR{}
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithOCREngine(engine), WithLimits(tc.limits))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			_, err = r.ExtractText(ctx, 1)
			if failed := errors.Is(err, ErrOCRFailed); failed != (tc.calls == 0) || len(engine.sizes) != tc.calls {
				t.Errorf("err %v after %d engine calls, want %d", err, len(engine.sizes), tc.calls)
			}
		})
	}
}
