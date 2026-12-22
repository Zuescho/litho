package filter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/filter/dct"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// probeDCT is the probe of DCTDecode (see codecProbes): the lenient decoder's
// marker segments up to the first scan, read by [dct.Check]. A JPEG that
// decodes past its headers is decoded by image/jpeg or the lenient decoder,
// and both refuse every coding the lenient decoder lacks, so the headers
// answer for decodeDCT.
func probeDCT(ctx context.Context, data []byte, _, dict ast.PdfDict, lim models.Limits) error {
	if len(data) == 0 {
		return errors.New("dct decode: empty input")
	}
	settled, err := dct.Check(ctx, data, dctStatedHeight(dict), limits.ScaleImageCap(lim, dct.DefaultMaxSamples))
	switch {
	case errors.Is(err, dct.ErrUnsupported):
		return fmt.Errorf("%w: DCTDecode: %w", ErrUnsupportedFilter, err)
	case err != nil:
		return fmt.Errorf("dct decode: %w", err)
	case !settled:
		return errUnsettled
	}
	return nil
}

// dctStatedHeight returns the /Height of the image dictionary dict, which
// bounds a frame that declares more lines than the image has, or 0 when it
// states none.
func dctStatedHeight(dict ast.PdfDict) int {
	return pdfIntOr(dict["Height"], 0)
}

// dctColorTransform returns the /ColorTransform of parms (ISO 32000-1, Table
// 13), or -1 when it states none.
func dctColorTransform(parms ast.PdfDict) int {
	return pdfIntOr(parms["ColorTransform"], -1)
}

// decodeDCT implements the DCTDecode filter (ISO 32000-1, 7.4.8).
// It decodes JPEG data and returns raw pixel bytes:
//   - Gray:        1 byte per pixel
//   - RGB/YCbCr:   3 bytes per pixel (R, G, B order)
//   - CMYK:        4 bytes per pixel
//
// dict is the image dictionary, whose /Height bounds a frame that declares
// more lines than the image has, and whose size the samples are handed on at
// ([codecFrame.fit]). maxSamples caps the frame, scaled from the
// image budget: one past it fails with [ErrImageTooLarge].
//
// A coding the decoders lack, lossless, arithmetic or hierarchical coding
// (ITU-T T.81, Table B.1), samples other than 8 bits (B.2.2), or a count of
// components other than 1, 3 or 4, is refused with [ErrUnsupportedFilter], as
// every other codec refuses a feature it lacks, so the chain skips the filter
// and the diagnostics list it rather than report the data malformed.
//
// # Corpus evidence
//
//   - All corpora: the lenient decoder decodes 15 of the 16 JPEGs
//     image/jpeg refuses, the 16th holding no JPEG data at all, and agrees
//     with image/jpeg, to within 4 levels, on all 6,181 it reads.
//   - All corpora: reading CMYK samples inverted rendered 670 images, 639
//     of them govdocs, as their negatives against PDF.js: white paper came
//     out black.
//   - All corpora: none of the 7,557 DCTDecode streams uses a coding the
//     decoders lack, so none is refused.
func decodeDCT(ctx context.Context, data []byte, parms, dict ast.PdfDict, maxSamples int64) ([]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("dct decode: empty input")
	}
	frame, err := decodeDCTFrame(ctx, data, parms, dict, maxSamples)
	if err != nil {
		return nil, err
	}
	return frame.fit(dict, maxSamples), nil
}

// decodeDCTFrame decodes data for decodeDCT, at the size of its frame.
func decodeDCTFrame(ctx context.Context, data []byte, parms, dict ast.PdfDict, maxSamples int64) (codecFrame, error) {
	// image/jpeg allocates the frame its header states before it reads a
	// scan, so a frame past maxSamples goes to the lenient decoder alone: it
	// reads no more lines than the image states and refuses a frame still
	// past the cap before it allocates one.
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err == nil {
		n := int64(3)
		switch cfg.ColorModel {
		case color.GrayModel:
			n = 1
		case color.CMYKModel:
			n = 4
		}
		if int64(cfg.Width)*int64(cfg.Height) > maxSamples/n {
			return decodeDCTLenient(ctx, data, parms, dict, maxSamples, nil)
		}
	}

	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		// image/jpeg refuses a whole image over damage other readers render
		// through: scan data that ends early, a component identifier the
		// frame repeats, a height given by a DNL marker. The lenient decoder
		// renders it instead, and only here, so every image image/jpeg reads
		// keeps its reading.
		return decodeDCTLenient(ctx, data, parms, dict, maxSamples, err)
	}

	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	switch m := img.(type) {
	case *image.Gray:
		out := make([]byte, 0, w*h) // fits int: w*h <= len(m.Pix), the *image.Gray image/jpeg allocated (stdlib pixelBufferLength checks overflow)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			off := m.PixOffset(bounds.Min.X, y)
			out = append(out, m.Pix[off:off+w]...)
		}
		return codecFrame{out, w, h, 1}, nil

	case *image.CMYK:
		// image/jpeg follows the convention of a stand-alone Photoshop JPEG
		// file, whose CMYK samples are stored inverted, and undoes it: every
		// channel it returns is 255 minus the sample the data holds. The
		// DCTDecode filter hands on the samples themselves: ISO 32000-1, 7.4.8
		// defers to the rules of Adobe Technical Note #5116, under which the
		// YUVK transform yields CMYK from YUV as 255 minus RGB and passes K
		// through, and applies no inversion otherwise. A PDF producer that
		// embeds an inverted JPEG says so with a /Decode array.
		out := make([]byte, 0, w*h*4) // fits int: w*h*4 <= len(m.Pix), the *image.CMYK image/jpeg allocated
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			off := m.PixOffset(bounds.Min.X, y)
			for _, v := range m.Pix[off : off+w*4] {
				out = append(out, 255-v)
			}
		}
		return codecFrame{out, w, h, 4}, nil

	case *image.YCbCr:
		// Subsampled chroma keeps the frame's own buffer under 3 bytes a
		// pixel, so the RGB samples may pass an int its pixels do not.
		size, ok := intconv.Mul(w, h, 3)
		if !ok {
			return codecFrame{}, fmt.Errorf("%w: DCTDecode: %dx%d RGB samples", ErrDecompressionBomb, w, h)
		}
		out := make([]byte, 0, size)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				r, g, b, _ := m.At(x, y).RGBA()
				out = append(out, uint8(r>>8), uint8(g>>8), uint8(b>>8)) //nolint:gosec // RGBA() returns [0,0xFFFF]; >>8 fits uint8
			}
		}
		return codecFrame{out, w, h, 3}, nil

	default:
		// Generic fallback: convert pixel-by-pixel to RGB.
		out := make([]byte, 0, w*h*3) // fits int: image/jpeg's other type is *image.RGBA: w*h*4 = len(Pix) (Gray, YCbCr, CMYK have their own cases)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				out = append(out, uint8(r>>8), uint8(g>>8), uint8(b>>8)) //nolint:gosec // RGBA() returns [0,0xFFFF]; >>8 fits uint8
			}
		}
		return codecFrame{out, w, h, 3}, nil
	}
}

// decodeDCTLenient decodes data as decodeDCT does, with the lenient decoder
// alone. jpegErr is why image/jpeg refused the data, nil when it was not
// asked. A frame past maxSamples once cut to the height dict states fails
// with [ErrImageTooLarge].
func decodeDCTLenient(ctx context.Context, data []byte, parms, dict ast.PdfDict, maxSamples int64, jpegErr error) (codecFrame, error) {
	out, comps, width, height, err := dct.Decode(ctx, data, dctColorTransform(parms), dctStatedHeight(dict), maxSamples)
	if err == nil {
		return codecFrame{out, width, height, comps}, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return codecFrame{}, ctxErr
	}
	switch {
	case errors.Is(err, dct.ErrUnsupported):
		// image/jpeg refuses every coding the lenient decoder lacks as well,
		// so the lenient decoder's refusal is the stream's.
		return codecFrame{}, fmt.Errorf("%w: DCTDecode: %w", ErrUnsupportedFilter, err)
	case errors.Is(err, dct.ErrLimit):
		return codecFrame{}, fmt.Errorf("%w: dct decode: %w", ErrImageTooLarge, err)
	case jpegErr == nil:
		return codecFrame{}, fmt.Errorf("dct decode: %w", err)
	}
	// Both decoders failed, and each names a different fault: a stream
	// image/jpeg refuses over damage the lenient decoder reads through
	// fails there for a reason of its own, and that reason is the one
	// that says why litho rendered nothing.
	return codecFrame{}, fmt.Errorf("dct decode: %w", errors.Join(
		fmt.Errorf("image/jpeg: %w", jpegErr),
		fmt.Errorf("lenient decoder: %w", err),
	))
}
