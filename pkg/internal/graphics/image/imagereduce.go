package image

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/filter/dct"
	"github.com/gotenberg/litho/pkg/internal/graphics"
)

// ReduceImageAt returns stream as it is, and false, while its Width x Height
// fits maxPixels, at most the document's image budget,
// models.Limits.MaxImagePixels.
//
// Past maxPixels it reads the samples row by row and returns, and true, an
// unfiltered image of at most cols x rows pixels in the same colour space,
// each pixel the mean of the box of source pixels it stands for, as
// [DecodeMaskAt] reduces a mask: the resolution the caller draws the image
// at, within maxPixels. An image fills the unit square whatever its pixels
// (ISO 32000-1, 8.9.5), so the reduced image draws the same picture,
// coarser. The samples are stretched to 8 bits as the decoder stretches them
// and averaged as numbers of the colour space (8.9.5.1), but for an Indexed
// image, whose numbers are table entries, which keeps the first sample of
// each box. Its /SMask and /Mask stream are read at the size they are drawn
// at, by [DecodeMaskAt].
//
// It refuses with [ErrImageTooLarge] what it cannot reduce so: a JPEG 2000
// image and a JPEG one that does not code its rows in order
// ([dct.NewRowDecoder]), whose codecs hold the whole image; a JPEG image
// within the image budget; an image with a colour key /Mask or a soft mask with a
// /Matte, read against the image's own samples; a colour space litho cannot
// describe; rows past the stream budget. Short data reads as the decoder
// reads it: a sample it lacks is zero.
func ReduceImageAt(ctx context.Context, doc *document.Document, name ast.PdfName, stream ast.PdfStream, cols, rows int, maxPixels int64) (ast.PdfStream, bool, error) {
	dict := stream.Dict
	width, err := resolveInt(ctx, doc, dict, "Width")
	if err != nil {
		return stream, false, err
	}
	height, err := resolveInt(ctx, doc, dict, "Height")
	if err != nil {
		return stream, false, err
	}
	lim := doc.Limits()
	err = validateImageDimensions(width, height, maxPixels)
	if !errors.Is(err, ErrImageTooLarge) {
		return stream, false, err
	}
	refuse := func(why string) (ast.PdfStream, bool, error) {
		return stream, false, fmt.Errorf("%w: image %q of %dx%d %s", ErrImageTooLarge, string(name), width, height, why)
	}
	codec := imageFilterName(ctx, doc, dict)
	if codec == "JPXDecode" || codec == "DCTDecode" && int64(width)*int64(height) <= lim.MaxImagePixels {
		return refuse("is a " + codec + " image")
	}
	if key, err := document.ResolveObject(ctx, doc, dict["Mask"]); err == nil {
		if _, ok := key.(ast.PdfArray); ok {
			return refuse("has a colour key mask")
		}
	}
	if sm, err := document.ResolveStream(ctx, doc, dict["SMask"]); err == nil && sm.Dict != nil {
		if _, ok := sm.Dict["Matte"]; ok {
			return refuse("has a soft mask with a /Matte")
		}
	}
	space, err := graphics.DescribeColorSpace(ctx, doc, dict["ColorSpace"])
	if err != nil || space.Components < 1 || space.Family == "Pattern" {
		return refuse("is in a colour space that cannot be read")
	}
	n := space.Components
	indexed := space.Family == "Indexed"
	bpc := statedBitsPerComponent(ctx, doc, dict)
	var jpegRows *dct.RowDecoder
	if codec == "DCTDecode" {
		if jpegRows, err = doc.DCTRows(ctx, stream); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return stream, false, ctxErr
			}
			return refuse("cannot be read by rows: " + err.Error())
		}
		if jpegRows.Components != n {
			return refuse(fmt.Sprintf("holds %d components a pixel for a space of %d", jpegRows.Components, n))
		}
		// The codestream, not the dictionary, shapes the samples.
		width, height, bpc = jpegRows.Width, jpegRows.Height, 8
	}
	switch {
	case bpc == 16 && !indexed, bpc == 1, bpc == 2, bpc == 4, bpc == 8:
	default:
		// ISO 32000-1, 8.9.5.1, Table 89 permits these depths only, and
		// 8.6.6.3 no 16-bit Indexed image.
		return refuse(fmt.Sprintf("has %d bits a component", bpc))
	}
	rowBytes := (int64(width)*int64(n)*int64(bpc) + 7) / 8
	// The stream budget bounds what one row may hold: a row past it cannot
	// be decoded whole.
	if rowBytes > lim.MaxStreamBytes {
		return refuse(fmt.Sprintf("has rows of %d bytes", rowBytes))
	}
	// The reduced samples stay within the stream budget too, as the samples
	// of an image within the image budget do.
	kx, ky := maskGrid(width, height, cols, rows, min(maxPixels, lim.MaxStreamBytes/int64(n)))
	rw, rh := ceilDiv(width, kx), ceilDiv(height, ky)

	out := make([]byte, rw*rh*n) // fits int: at most MaxStreamBytes, by the grid
	sums := make([]uint64, rw*n) // fits int: at most rw*rh*n
	flush := func(ry int) {
		bh := min(ky, height-ry*ky) // ry < ceil(height/ky), so 1 to ky rows (fits int: ry = y/ky, so ry*ky <= y < height)
		for rx := range rw {
			cn := uint64(min(kx, width-rx*kx) * bh) //nolint:gosec // at most kx x ky, positive
			for k := range n {
				i := rx*n + k
				if !indexed {
					out[(ry*rw+rx)*n+k] = byte((sums[i] + cn/2) / cn) //nolint:gosec // a mean of bytes
				}
				sums[i] = 0
			}
		}
	}
	add := func(y int, row []byte) {
		if indexed {
			if y%ky == 0 {
				// The first sample of each box, its index as it stands.
				for rx := range rw {
					out[(y/ky*rw+rx)*n] = filter.BitSample(row, rx*kx, bpc, byte(1<<bpc-1))
				}
			}
		} else {
			accumulateImageRow(sums, row, width, n, bpc, kx)
		}
		if (y+1)%ky == 0 || y+1 == height {
			flush(y / ky)
		}
	}
	if jpegRows != nil {
		err = jpegRows.Decode(ctx, func(y int, row []byte) error {
			add(y, row)
			return nil
		})
	} else {
		err = eachImageRow(ctx, doc, name, stream, rowBytes, height, add, func(rows int) {
			// The rows the data lacks are zero samples, which add nothing
			// to a mean and leave the reduced rows below zero: the band
			// under way is the last to write.
			if rows%ky != 0 {
				flush(rows / ky)
			}
		})
	}
	if err != nil {
		return stream, false, err
	}
	reduced := ast.PdfDict{}
	for k, v := range dict {
		switch k {
		case "Filter", "DecodeParms", "Length", "DL", "F", "FFilter", "FDecodeParms":
		default:
			reduced[k] = v
		}
	}
	reduced["Width"], reduced["Height"], reduced["BitsPerComponent"] = ast.PdfInt(rw), ast.PdfInt(rh), ast.PdfInt(8)
	if indexed && bpc < 8 {
		// A sample v of bpc bits reads as Dmin + v x (Dmax - Dmin) / (2^bpc - 1)
		// (8.9.5.2); as an 8-bit sample it keeps that value with Dmax
		// stretched by 255 / (2^bpc - 1).
		if d := resolveDecodeArray(ctx, doc, dict, 1); d != nil {
			scale := 255 / float64(int(1)<<bpc-1)
			reduced["Decode"] = ast.PdfArray{ast.PdfReal(d[0]), ast.PdfReal(d[0] + float64((d[1]-d[0])*scale))}
		}
	}
	doc.Logger.Debug("image past the image budget read reduced",
		slog.String("image", string(name)), slog.Int("width", width), slog.Int("height", height),
		slog.Int("reducedWidth", rw), slog.Int("reducedHeight", rh))
	return ast.NewStream(reduced, out), true, nil
}

// eachImageRow calls add for each packed row of rowBytes bytes the filters of
// the image stream decode to, from the top, at most height of them, a row
// cut short padded with zero bytes. When the data ends before the last row it
// calls short with how many rows there were. Data that holds no byte is an
// error.
func eachImageRow(ctx context.Context, doc *document.Document, name ast.PdfName, stream ast.PdfStream, rowBytes int64, height int, add func(y int, row []byte), short func(rows int)) error {
	rc, err := doc.NewStreamReaderChecked(ctx, stream)
	if err != nil {
		if errors.Is(err, filter.ErrUnsupportedFilter) {
			return fmt.Errorf("image %q cannot be decoded: %w", string(name), err)
		}
		return fmt.Errorf("opening image stream: %w", err)
	}
	defer func() {
		if closeErr := rc.Close(); closeErr != nil {
			doc.Logger.Debug("closing image stream reader", slog.Any("err", closeErr))
		}
	}()
	row := make([]byte, rowBytes)
	for y := range height {
		if y%maskReduceRowsPerCheck == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		got, err := io.ReadFull(rc, row)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return fmt.Errorf("reading image %q: %w", string(name), err)
		}
		if got == 0 && y == 0 {
			return fmt.Errorf("decoded data holds no sample of the image %q", string(name))
		}
		if got == 0 {
			short(y)
			doc.Logger.Debug("reading the samples short image data lacks",
				slog.String("image", string(name)), slog.Int("rows", y), slog.Int("height", height))
			return nil
		}
		clear(row[got:])
		add(y, row)
	}
	return nil
}

// accumulateImageRow adds the samples of one packed row of width pixels of
// n components to sums, one entry per component of each box of kx columns.
// Samples are stretched to eight bits as unpackSamples stretches them.
func accumulateImageRow(sums []uint64, row []byte, width, n, bpc, kx int) {
	switch bpc {
	case 8, 16:
		// The high byte alone of a 16-bit sample, as unpackSamples reads it.
		step := bpc / 8
		pixel := n * step // fits int: at most rowBytes
		at := 0
		for x := 0; x < width; x += kx {
			box := sums[:n]
			sums = sums[n:]
			for range min(kx, width-x) {
				samples := row[at : at+pixel]
				at += pixel
				for k := range box {
					box[k] += uint64(samples[k*step])
				}
			}
		}
	default:
		maxVal := byte(1<<bpc - 1)
		mul := byte(255) / maxVal
		for i := range width * n {
			sums[i/n/kx*n+i%n] += uint64(filter.BitSample(row, i, bpc, maxVal) * mul)
		}
	}
}
