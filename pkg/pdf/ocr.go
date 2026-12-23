package pdf

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	pdfimage "github.com/gotenberg/litho/pkg/internal/graphics/image"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/annot"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/models"
)

// ocrDPI is the resolution a scanned page is drawn at for the OCR engine when
// it is not handed one image: 300 dpi, the resolution OCR engines are tuned
// for (Tesseract's documentation asks for at least 300 dpi), lowered to fit
// [models.Limits.MaxRenderPixels].
const ocrDPI = 300

// drawnPictures returns where the content of pg, parsed as ops, draws its
// images: XObjects, inline images, and those of the form XObjects it draws.
// An annotation's are left out, as its text is ([showsOwnText]). It walks the
// operations again, so a caller asks only of a page that shows no text.
func (r *Reader) drawnPictures(ctx context.Context, pg *document.Page, ops []content.Operation) ([]graphics.ImageBox, error) {
	machine := graphics.NewMachine(boxToRect(pg.ViewedBox()))
	machine.IgnoreTextOps = true
	machine.RecordImageBoxes = true
	if _, err := typography.ExtractElements(ctx, r.doc, machine, pg, ops); err != nil {
		return nil, fmt.Errorf("placing the page's images: %w", err)
	}
	return machine.ImageBoxes(), nil
}

// shownPictures returns the pictures that paint within crop, the crop box a
// viewer shows.
func shownPictures(pictures []graphics.ImageBox, crop [4]float64) []graphics.ImageBox {
	x0, x1 := math.Min(crop[0], crop[2]), math.Max(crop[0], crop[2])
	y0, y1 := math.Min(crop[1], crop[3]), math.Max(crop[1], crop[3])
	var shown []graphics.ImageBox
	for _, p := range pictures {
		if !p.Hidden &&
			math.Max(p.MinX, math.Max(p.Clip.MinX, x0)) < math.Min(p.MaxX, math.Min(p.Clip.MaxX, x1)) &&
			math.Max(p.MinY, math.Max(p.Clip.MinY, y0)) < math.Min(p.MaxY, math.Min(p.Clip.MaxY, y1)) {
			shown = append(shown, p)
		}
	}
	return shown
}

// ocrUprightSkew is the slope, against the page's edges as a reader sees them,
// up to which a picture's sides still count as upright: a tenth, about six
// degrees. Not spec-mandated: a deskewed scan is set a degree or two askew, and
// a quarter turn or a mirror is far past it.
const ocrUprightSkew = 0.1

// upright reports whether an image ctm places on a page turned clockwise by
// rotate degrees shows as its samples are stored: unturned and unmirrored, its
// first row at the top. An image's first row lies along the top of the unit
// square (ISO 32000-1, 8.9.5.2), so both diagonal terms are positive once the
// page is turned (7.7.3.3, Table 30). ctm is the whole matrix in force: a
// negative height inside a content stream that flips the page's y axis is
// upright, and one on its own shows the image upside down.
func upright(ctm [6]float64, rotate int) bool {
	// The image's width and height as vectors on the page.
	wx, wy, hx, hy := ctm[0], ctm[1], ctm[2], ctm[3]
	for range (rotate%360 + 360) % 360 / 90 {
		wx, wy, hx, hy = wy, -wx, hy, -hx
	}
	return wx > 0 && hy > 0 && math.Abs(wy) <= ocrUprightSkew*wx && math.Abs(hx) <= ocrUprightSkew*hy
}

// runOCR hands the OCR engine what a scanned page shows. A page that draws
// one image, [upright], within [models.Limits.MaxImagePixels] hands over that
// image, decoded. A page of several images, of one turned or mirrored, strips or tiles of one scan, of an
// image past the budget, or of one the page's own /XObject resources do not
// name, an inline image or a form's, hands over the page drawn whole at
// [ocrDPI] (see [Reader.ocrRender]), every image placed by its transform and
// masked. pictures are what [Reader.drawnPictures] returned.
// withoutAnnotations leaves the annotations out of that drawing: a caller that
// reads their text from their appearances adds it to the result itself, and
// the engine would read it a second time.
func (r *Reader) runOCR(ctx context.Context, pg *document.Page, pictures []graphics.ImageBox, withoutAnnotations bool) (string, error) {
	name := ""
	if shown := shownPictures(pictures, boxToRect(pg.ViewedBox())); len(shown) == 1 && shown[0].FormDepth == 0 && shown[0].Name != graphics.InlineImageName && upright(shown[0].CTM, pg.Rotate) {
		budget := limits.WithDefaults(r.doc.Limits()).MaxImagePixels
		for _, listed := range pdfimage.ExtractImages(ctx, r.doc, pg) {
			if area := int64(listed.Width) * int64(listed.Height); listed.Filename == shown[0].Name && area > 0 && area <= budget {
				name = listed.Filename
			}
		}
	}

	var img image.Image
	if name != "" {
		decoded, err := pdfimage.DecodeImage(ctx, r.doc, pg, ast.PdfName(name))
		if err != nil {
			return "", fmt.Errorf("%w: image decode failed: %v", ErrOCRFailed, err)
		}
		img = decoded
	} else {
		drawn, err := r.ocrRender(ctx, pg, withoutAnnotations)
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
// withoutAnnotations draws the page without its annotations.
func (r *Reader) ocrRender(ctx context.Context, pg *document.Page, withoutAnnotations bool) (image.Image, error) {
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
	opts := page.Options{
		DPI:         dpi,
		Background:  [4]float32{1, 1, 1, 1},
		Annotations: annot.View,
	}
	if withoutAnnotations {
		opts.Omit = models.RenderAnnotations
	}
	var img image.Image
	report, err := renderImage(ctx, r.doc, pg, models.RenderRGB, opts, func(drawn image.Image) error {
		img = drawn
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("drawing the page at %v dpi: %w", dpi, err)
	}
	if n := report.Unsupported[page.Skipped] + report.Unsupported[page.ImageOverBudget]; n > 0 {
		return nil, fmt.Errorf("drawing the page at %v dpi left %d part(s) out", dpi, n)
	}
	return img, nil
}

// showsOwnText reports whether the page's own content drew a glyph with text
// among the glyphs shown keeps: a glyph an annotation's appearance drew
// ([typography.OriginUnattributable] in its PageOps) does not count. Whether a
// page is a scan that needs OCR is a question about its content; the text a
// widget shows over it does not answer it.
func showsOwnText(shown typography.ShownText) bool {
	for i, el := range shown.Elements {
		if i < len(shown.PageOps) && shown.PageOps[i] == typography.OriginUnattributable {
			continue
		}
		if strings.TrimSpace(el.Text) != "" {
			return true
		}
	}
	return false
}
