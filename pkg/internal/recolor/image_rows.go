package recolor

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/render/imgpaint"
)

// convertPixelsByRows is [Images.convertPixels] for an image of width x
// height pixels past the document's pixel budget, which it never holds
// whole: its samples are read a row at a time, each row is converted by the
// same [pixelConverter] step, and the converted rows are compressed as they
// come. It reads the samples twice, once for the plain Flate encoding and
// once for the predicted one, as [filter.EncodeFlateSamplesFrom] weighs
// them, and once more for the stencil of a colour-key /Mask. The output is
// the bytes the whole conversion writes under a larger budget.
//
// Refused past the budget, as before it: a DCTDecode, JPXDecode,
// JBIG2Decode or CCITTFaxDecode image, whose codec decodes the whole image; an image whose soft mask has a
// /Matte, whose undoing needs the mask's opacity at every pixel; and an
// image whose converted samples, or one row of its source's, pass the
// stream budget, models.Limits.MaxStreamBytes, which a reader of the
// output applies to them.
func (im *Images) convertPixelsByRows(ctx context.Context, label ast.PdfName, stream ast.PdfStream, sp imageSpace, resources, page ast.PdfDict, inline bool, w64, h64 int64) (ast.PdfStream, ImageOutcome, error) {
	dict := stream.Dict
	filterName := lastFilter(ctx, im.doc, dict)
	switch filterName {
	case "DCTDecode", "DCT", "JPXDecode", "JBIG2Decode", "CCITTFaxDecode", "CCF":
		// Their codecs decode the whole image, so the pixel budget bounds
		// them as it does today: a hard cap.
		return stream, ImageUnchanged, im.pastBudget(w64, h64, "")
	}
	v, err := document.ResolveInt(ctx, im.doc, dict["BitsPerComponent"])
	if err != nil {
		return stream, ImageUnchanged, fmt.Errorf("%w: /BitsPerComponent: %w", ErrImageNotConverted, err)
	}
	bpc := intconv.Clamp(v)
	switch bpc {
	case 1, 2, 4, 8, 16:
	default:
		// ISO 32000-1, 8.9.5.1, Table 89 permits these depths only.
		return stream, ImageUnchanged, fmt.Errorf("%w: %d bits per component", ErrImageNotConverted, bpc)
	}
	maxStream := im.doc.Limits().MaxStreamBytes
	// A source row is at most 512 bits a pixel, 32 components of 16 bits.
	if w64 > maxStream/64 || (w64*int64(sp.comps*bpc)+7)/8 > maxStream { // fits int: comps <= 32 (maxImageComponents), bpc <= 16, checked above
		return stream, ImageUnchanged, im.pastBudget(w64, h64, fmt.Sprintf("in rows past the stream budget of %d bytes", maxStream))
	}
	width, height := intconv.Clamp(w64), intconv.Clamp(h64)
	readable := func() error {
		return readRows(ctx, im.doc, stream, w64, h64, 1, bpc, nil)
	}
	if out, ok, err := im.convertToIndexed(ctx, stream, sp, resources, page, inline, filterName, bpc, readable); err != nil {
		return stream, ImageUnchanged, err
	} else if ok {
		return out, ImageConverted, nil
	}
	if sm, err := document.ResolveStream(ctx, im.doc, dict["SMask"]); err == nil && sm.Dict != nil {
		if _, matted := sm.Dict["Matte"]; matted {
			return stream, ImageUnchanged, im.pastBudget(w64, h64, "with a matted soft mask")
		}
	}
	outBPC := 8
	if bpc == 16 {
		outBPC = 16
	}
	tc := im.cfg.Components
	outRow := w64 * int64(tc*outBPC/8) // fits int: tc <= 32 (NewImages), outBPC <= 16
	if h64 > maxStream/outRow {
		return stream, ImageUnchanged, im.pastBudget(w64, h64, fmt.Sprintf("converting to more than the stream budget of %d bytes", maxStream))
	}

	dec := imageDecode(ctx, im.doc, dict, sp.comps, sp.decodeDefault(bpc))
	conv, err := im.cfg.Colors.Converter(ctx, sp.obj, resources, page, im.imageIntent(ctx, dict))
	if err != nil {
		return stream, ImageUnchanged, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	raw := rawSamples{width: width, height: height, comps: sp.comps, bpc: bpc, rows: height}
	px := pixelConverter{conv: conv, raw: raw, dec: dec, maps: decodeMaps(dec, raw.comps, raw.bpc), tc: tc, outBytes: outBPC / 8}
	px.start()
	out := make([]byte, outRow) // fits int: at most MaxStreamBytes, checked above.
	write := func(w io.Writer) error {
		return readRows(ctx, im.doc, stream, w64, h64, sp.comps, bpc, func(y int, row []byte) error {
			px.convertRow(out, row, y)
			_, err := w.Write(out)
			return err
		})
	}
	predict := func(w io.Writer) error {
		pw, err := filter.NewPNGPredictorWriter(w, tc, outBPC, width)
		if err != nil {
			return err
		}
		if err := write(pw); err != nil {
			return err
		}
		return pw.Close()
	}
	// The arguments of [encodeSamples] for a source that is not a codec's,
	// with no JPEG to weigh against.
	encoded, parms, _, err := filter.EncodeFlateSamplesFrom(write, predict, width, tc, outBPC, -1, 0, false)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return stream, ImageUnchanged, ctxErr
		}
		return stream, ImageUnchanged, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	newDict := im.convertedDict(dict, inline, outBPC, "FlateDecode", parms)
	if err := im.rewriteMasks(ctx, newDict, nil, nil, im.colourKeyByRows(ctx, label, stream, raw)); err != nil {
		return stream, ImageUnchanged, err
	}
	im.recordSize(ctx, stream, filterName, len(encoded))
	return ast.NewStream(newDict, encoded), ImageConverted, nil
}

// colourKeyByRows is the [colourKey] of the samples of stream, an image
// described by raw, read a row at a time: the stencil is packed and
// compressed as it comes, to the bytes [colourKeyOf] returns for the same
// samples held whole.
func (im *Images) colourKeyByRows(ctx context.Context, label ast.PdfName, stream ast.PdfStream, raw rawSamples) colourKey {
	return func(keys []int) ([]byte, int, int, bool, error) {
		if err := imgpaint.CheckColorKey(raw.comps, raw.bpc, keys); err != nil {
			return nil, 0, 0, false, fmt.Errorf("%w: %s colour key: %w", ErrImageNotConverted, label, err)
		}
		masked := false
		alpha := make([]uint8, raw.width)
		packed := make([]byte, (raw.width+7)/8)
		compressed, _, err := filter.CompressFlateFrom(func(w io.Writer) error {
			return readRows(ctx, im.doc, stream, int64(raw.width), int64(raw.height), raw.comps, raw.bpc, func(_ int, row []byte) error {
				for x := range alpha {
					alpha[x] = 255
				}
				imgpaint.ColorKeyRow(alpha, row, raw.comps, raw.bpc, keys)
				clear(packed)
				for x, a := range alpha {
					if a == 0 {
						packed[x/8] |= 0x80 >> (x % 8)
						masked = true
					}
				}
				_, err := w.Write(packed)
				return err
			})
		}, -1)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, 0, 0, false, ctxErr
			}
			return nil, 0, 0, false, fmt.Errorf("%w: %s colour key: %w", ErrImageNotConverted, label, err)
		}
		if !masked {
			return nil, 0, 0, false, nil
		}
		return compressed, raw.width, raw.height, true, nil
	}
}

// readRows reads the samples of stream, an image of width x height pixels
// of comps components at bpc bits, as [readRawSamples] reads them, and hands
// each row to each in order, rows top to bottom, through one buffer each
// reuses: a row the data ends inside or lacks is padded with zeros, as
// [rawSamples.padded] pads it. Data that holds no byte fails, as the whole
// read does. Past the rows it reads on to the same bound as readRawSamples,
// so a read that fails there fails here too. A nil each only reads. The
// caller has held a row to the stream budget.
func readRows(ctx context.Context, doc *document.Document, stream ast.PdfStream, width, height int64, comps, bpc int, each func(y int, row []byte) error) error {
	rowBytes := (width*int64(comps*bpc) + 7) / 8 // fits int: comps <= 32 (maxImageComponents), bpc in 1..16, checked by callers
	want := satMul(rowBytes, height)
	limit := max(want, satMul(satMul(width, height), 4))
	rc, err := doc.NewStreamReaderChecked(ctx, stream)
	if err != nil {
		return fmt.Errorf("opening the samples: %w", err)
	}
	defer func() {
		if closeErr := rc.Close(); closeErr != nil {
			doc.Logger.Debug("recolor: closing image samples", slog.Any("err", closeErr))
		}
	}()
	if each == nil {
		n, err := io.CopyN(io.Discard, rc, limit)
		if err != nil && err != io.EOF {
			return fmt.Errorf("reading the samples: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("the samples hold no byte of the %dx%d image", width, height)
		}
		return nil
	}
	row := make([]byte, rowBytes) // fits int: the caller held it to the stream budget.
	ended := false
	for y := range intconv.Clamp(height) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ended {
			clear(row)
		} else {
			n, err := io.ReadFull(rc, row)
			switch {
			case err == io.EOF || err == io.ErrUnexpectedEOF:
				if y == 0 && n == 0 {
					return fmt.Errorf("the samples hold no byte of the %dx%d image", width, height)
				}
				clear(row[n:])
				ended = true
			case err != nil:
				return fmt.Errorf("reading the samples: %w", err)
			}
		}
		if err := each(y, row); err != nil {
			return err
		}
	}
	if !ended {
		if _, err := io.CopyN(io.Discard, rc, limit-want); err != nil && err != io.EOF {
			return fmt.Errorf("reading the samples: %w", err)
		}
	}
	return nil
}

// satMul returns a x b for a and b not negative, or the largest int64 when
// the product would pass it.
func satMul(a, b int64) int64 {
	if a != 0 && b > math.MaxInt64/a {
		return math.MaxInt64
	}
	return a * b
}
