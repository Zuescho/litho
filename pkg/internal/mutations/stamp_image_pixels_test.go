package mutations

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	pdfimage "github.com/gotenberg/litho/pkg/internal/graphics/image"
	"github.com/gotenberg/litho/pkg/models"
)

// TestStampImage_RefusesAPNGPastThePixelCapUndecoded pins that a stamp PNG
// whose header states more pixels than the document's image pixel cap is
// refused before it is decoded: a 2,048 by 2,048 gray PNG of 4 KiB under a
// cap of 2^20 pixels cost about 48 MiB to decode and re-encode, and one of
// 100,000 by 100,000 more than 100 GiB.
//
// Not parallel, so no other test allocates while the heap is measured.
func TestStampImage_RefusesAPNGPastThePixelCapUndecoded(t *testing.T) {
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewGray(image.Rect(0, 0, 2048, 2048))); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	data := attachPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R >>",
		"<< /Length 0 >>\nstream\n\nendstream",
	)
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(models.Limits{MaxImagePixels: 1 << 20}))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		t.Fatalf("ResolvePages: %v", err)
	}
	alloc := writer.NewObjAllocator(doc.HighestObjectNumber(ctx))

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err = StampImage(ctx, alloc, doc, pages, ImageStampOptions{Data: file.Bytes(), MimeType: "image/png", Width: 20, Height: 20}, nil)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrInvalidImage) || !errors.Is(err, pdfimage.ErrImageTooLarge) {
		t.Errorf("a 2048x2048 stamp under a cap of 2^20 pixels: %v, want ErrInvalidImage and ErrImageTooLarge", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("refusing it allocated %d bytes", n)
	}
}
