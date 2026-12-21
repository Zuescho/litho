package filter

import (
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// codecFrame is an image a codec decoded: rows of width pixels of comps
// bytes each, at the size its codestream declares.
type codecFrame struct {
	samples              []byte
	width, height, comps int
}

// fit returns the samples of f at the Width x Height of the image dictionary
// dict, each pixel the one of f its centre falls on. ISO 32000-1, Table 89
// has an image's dictionary state its size and every consumer lays the
// samples out by it, so samples of another width would shear from row to row,
// while an image fills the unit square whatever its pixels (8.9.5): the
// resampled picture is the picture, where PDF.js draws it so too.
//
// The samples are returned as they are when the sizes agree, when dict states
// none, and when the stated one passes maxSamples.
//
// # Corpus evidence
//
//   - pdfjs issue9650.pdf: two 3307x4676 JPEG 2000 images stated 2480x3507,
//     which read as sheared stripes.
//   - pdfjs xobject-image.pdf, issue6413.pdf: a 1x1 JPEG stated 200x100 and a
//     213x5 one stated 1x1, which PDF.js draws and litho refused.
func (f codecFrame) fit(dict ast.PdfDict, maxSamples int64) []byte {
	w, h := pdfIntOr(dict["Width"], 0), pdfIntOr(dict["Height"], 0)
	if w <= 0 || h <= 0 || (w == f.width && h == f.height) || f.width <= 0 || f.height <= 0 {
		return f.samples
	}
	size, ok := intconv.Mul(w, h, f.comps)
	if !ok || int64(size) > maxSamples {
		return f.samples
	}
	out := make([]byte, 0, size)
	for y := range h {
		row := centre(y, h, f.height) * f.width * f.comps // fits int: an offset into f.samples
		for x := range w {
			at := row + centre(x, w, f.width)*f.comps
			out = append(out, f.samples[at:at+f.comps]...)
		}
	}
	return out
}

// centre returns which of from samples along a side the centre of sample i
// of to along the same side falls on.
func centre(i, to, from int) int {
	return int((2*int64(i) + 1) * int64(from) / (2 * int64(to))) // fits int: below from
}
