package pdf

import (
	"context"
	"fmt"
	"image"
	"math"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	pdfimage "github.com/gotenberg/litho/pkg/internal/graphics/image"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/annot"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/models"
)

// ocrDPI is the resolution a scanned page is drawn at for the OCR engine when
// it is not handed one image: 300 dpi, the resolution OCR engines are tuned
// for (Tesseract's documentation asks for at least 300 dpi), lowered to fit
// [models.Limits.MaxRenderPixels].
const ocrDPI = 300

// runOCR hands the OCR engine what a scanned page shows. A page that lists
// one image within [models.Limits.MaxImagePixels] hands over that image,
// decoded. A page of several images, strips or tiles of one scan, or of an
// image past the budget, hands over the page drawn whole at [ocrDPI] (see
// [Reader.ocrRender]), every image placed by its transform and masked.
func (r *Reader) runOCR(ctx context.Context, pg *document.Page, images []models.ImageMeta) (string, error) {
	bestArea := int64(0)
	bestName := ""
	for _, img := range images {
		area := int64(img.Width) * int64(img.Height)
		if area > bestArea {
			bestArea = area
			bestName = img.Filename
		}
	}
	if bestName == "" {
		return "", ErrRequiresOCR
	}

	var img image.Image
	if len(images) == 1 && bestArea <= limits.WithDefaults(r.doc.Limits()).MaxImagePixels {
		decoded, err := pdfimage.DecodeImage(ctx, r.doc, pg, ast.PdfName(bestName))
		if err != nil {
			return "", fmt.Errorf("%w: image decode failed: %v", ErrOCRFailed, err)
		}
		img = decoded
	} else {
		drawn, err := r.ocrRender(ctx, pg)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrOCRFailed, err)
		}
		img = drawn
	}

	text, err := r.ocr.Extract(img)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrOCRFailed, err)
	}
	return text, nil
}

// ocrRender draws pg for the OCR engine: over white paper, as a viewer shows
// it, at [ocrDPI], or at the resolution that fits the page within
// [models.Limits.MaxRenderPixels] when 300 dpi does not. An image past
// [models.Limits.MaxImagePixels] is drawn from a reduced reading, as
// [Reader.RenderPage] draws it. A page the drawing leaves an image out of
// fails rather than hand the engine a page missing part of its text.
func (r *Reader) ocrRender(ctx context.Context, pg *document.Page) (image.Image, error) {
	dpi := float64(ocrDPI)
	budget := limits.WithDefaults(r.doc.Limits()).MaxRenderPixels
	for {
		g, err := page.PageGeometry(pg, dpi)
		if err != nil {
			return nil, fmt.Errorf("drawing the page at %v dpi: %w", dpi, err)
		}
		px := int64(g.Width) * int64(g.Height)
		if px <= budget {
			break
		}
		// Each side rounds up to whole pixels, so the scale lands just
		// under the budget and the loop ends in a step or two.
		dpi *= math.Sqrt(float64(budget)/float64(px)) * 0.999
	}
	img, report, err := renderImage(ctx, r.doc, pg, models.RenderRGB, page.Options{
		DPI:         dpi,
		Background:  [4]float32{1, 1, 1, 1},
		Annotations: annot.View,
	})
	if err != nil {
		return nil, fmt.Errorf("drawing the page at %v dpi: %w", dpi, err)
	}
	if n := report.Unsupported[page.Skipped]; n > 0 {
		return nil, fmt.Errorf("drawing the page at %v dpi left %d part(s) out", dpi, n)
	}
	return img, nil
}
