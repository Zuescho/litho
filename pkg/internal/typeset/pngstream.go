package typeset

import (
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// pngSignature opens every PNG file (PNG 3rd edition, 5.2).
const pngSignature = "\x89PNG\r\n\x1a\n"

// maxPNGChunk is the largest chunk length a PNG file states (PNG 3rd
// edition, 5.3: a length is at most 2^31 - 1).
const maxPNGChunk = 1<<31 - 1

// PNGImage returns the picture of the PNG file data as an [ImageSource]
// whose samples are the file's own compressed scanlines, written as a
// FlateDecode stream under the PNG predictors (ISO 32000-1, 7.4.4.4,
// Table 8: /Predictor 15 reads each row's filter type from its first
// byte, the PNG filters of PNG 3rd edition, 9). Nothing is decoded or
// compressed again, so the picture costs the PDF the bytes of its IDAT
// chunks.
//
// It takes a non-interlaced picture with no tRNS chunk, 8-bit grey or RGB,
// or indexed at 1, 2, 4 or 8 bits: the samples are those image/png decodes
// it to, read as DeviceGray or DeviceRGB, or as indices into an Indexed
// colour space over DeviceRGB (8.6.6.3) whose palette is the PLTE chunk's,
// padded with opaque black, the colour image/png gives an index past the
// palette, up to the highest index the scanlines hold. Its other chunks (gAMA, cHRM,
// sRGB, iCCP, eXIf) are left aside as a converter that decodes it with
// image/png leaves them. icc, when set, is the ICC profile the colours are
// read through, of the picture's components or, for an indexed picture,
// of RGB: an ICCBased colour space (8.6.5.5), the source then carrying an
// [ImageLayout]; it is at most [MaxICCBytes].
// It reports false, with a nil error, for any other file, for a picture
// past the pixel cap of ctx's budget, and for a file
// image/png might not read as it reads its header: a chunk out of order or
// failing its CRC, scanlines that inflate to more or fewer bytes than the
// header gives the picture, a filter type past 4, a zlib checksum that does
// not match, bytes past the end of the zlib stream. The caller then decodes
// the file as it would without this, and meets the error image/png
// returns. It also reports false for a stream that saves less than an
// eighth of the scanlines it holds ([minPNGSaving]), which is compressed
// again.
//
// Proving the stream whole inflates it once through a buffer of at most
// [pngCheckBuffer] bytes, bounded by the size the header states, and checks
// ctx at each buffer; an indexed picture also needs two rows to undo the
// filters and read its indices, charged to ctx's budget while they live,
// and a picture whose rows the budget refuses is left to the decoder. The
// IDAT data is copied once the stream is proved. The bytes it keeps are
// charged and counted as [EncodeImage] counts the ones it compresses;
// it returns the budget's or ctx's error, and an error wrapping
// [ErrLimitExceeded] for a picture past the pixels a source may hold.
func PNGImage(ctx context.Context, data, icc []byte) (*ImageSource, bool, error) {
	return pngImage(ctx, data, icc, false)
}

// PNGImageAtFewestBits is [PNGImage] for a writer that stores an indexed
// picture at the fewest bits its palette needs: it reports false for an
// indexed file whose samples are deeper than the palette, padded to the
// highest index they hold, needs (1, 2, 4 or 8 bits for up to 2, 4, 16 or
// 256 entries), which that writer stores in fewer bytes.
func PNGImageAtFewestBits(ctx context.Context, data, icc []byte) (*ImageSource, bool, error) {
	return pngImage(ctx, data, icc, true)
}

// pngImage is [PNGImage], and with fewest [PNGImageAtFewestBits].
func pngImage(ctx context.Context, data, icc []byte, fewest bool) (*ImageSource, bool, error) {
	f, ok := readPNGStream(data)
	if !ok || limits.BudgetFrom(ctx).CheckPicture(f.width, f.height) != nil {
		return nil, false, nil //nolint:nilerr // a picture past the budget's pixel cap is the decoder's to refuse, as it refuses it today
	}
	if err := checkPixels(f.width, f.height); err != nil {
		return nil, false, err
	}
	l := ImageLayout{BitsPerComponent: f.depth, Components: f.channels}
	// checkPixels bounds width x height by maxImagePixels, 2^30, so a row
	// holds at most 3 x 2^30 bytes and the scanlines, with a filter byte a
	// row, at most 2^32 + 2^30: far inside an int64, as is the product
	// with minPNGSaving below.
	stride := l.rowBytes(f.width)
	inflated := int64(f.height) * (stride + 1)
	if f.compressed*minPNGSaving > inflated*(minPNGSaving-1) {
		return nil, false, nil
	}
	bits := 0
	if f.palette != nil {
		bits = f.depth
	}
	top, ok, err := checkScanlines(ctx, &chunkReader{chunks: slices.Clone(f.chunks)}, f.width, f.height, stride, bits)
	if err != nil || !ok {
		return nil, false, err
	}
	if fewest && f.palette != nil {
		n := max(len(f.palette)/3, top+1)
		bits := 1
		for 1<<bits < n {
			bits *= 2
		}
		if bits < f.depth {
			return nil, false, nil
		}
	}
	src := &ImageSource{Width: f.width, Height: f.height, Gray: f.channels == 1 && f.palette == nil, Samples: f.idat(), predicted: true}
	if f.palette != nil {
		palette := make([]byte, max(len(f.palette), 3*(top+1)))
		copy(palette, f.palette)
		l.Palette = palette
	}
	if f.palette != nil || icc != nil {
		l.ICC = icc
		if err := l.check(true); err != nil {
			return nil, false, err
		}
		src.Layout, src.Gray = &l, false
	}
	if err := keep(ctx, src); err != nil {
		return nil, false, fmt.Errorf("keeping the PNG picture: %w", err)
	}
	return src, true, nil
}

// minPNGSaving is the share, one part in minPNGSaving, of its inflated
// scanlines a PNG's zlib stream must save to be written as it is: a
// stream that saves less is about as long as its samples (a writer that
// stores its blocks, as at zlib level 0), and compressing the samples
// again writes them smaller.
//
// # Corpus evidence
//
//   - wpt: css/css-grid/grid-items/support/200x200-green.png stores its
//     scanlines, 120,226 bytes of IDAT for 120,200 of scanlines, which litho
//     compresses to 208 bytes; every other 8-bit grey or RGB picture of the
//     corpora that holds more than 100 bytes of IDAT saves at least 27 %.
const minPNGSaving = 8

// pngStream is what [readPNGStream] reads of a PNG file.
type pngStream struct {
	width, height int
	// depth is the bits of a sample and channels the samples of a pixel.
	depth, channels int
	// palette is the PLTE chunk's data of an indexed picture, nil for
	// another.
	palette []byte
	// chunks are the data of the IDAT chunks, in order; compressed is the
	// sum of their lengths.
	chunks     [][]byte
	compressed int64
}

// idat returns the IDAT chunks' data joined, a slice of its own.
func (f *pngStream) idat() []byte {
	out := make([]byte, 0, f.compressed)
	for _, c := range f.chunks {
		out = append(out, c...)
	}
	return out
}

// readPNGStream walks the chunks of the PNG file data (PNG 3rd edition,
// 5.3 and 5.6) to its IEND chunk and reports whether it is a picture
// [PNGImage] writes as it is, at least as strict as image/png is with
// every chunk: IHDR first and once, its compression, filter and interlace
// methods 0, its colour type 0 or 2 at depth 8, or 3 at depth 1, 2, 4 or
// 8; the CRC of every chunk; for colour type 3 one PLTE chunk, before the
// IDAT chunks, of 1 to 2^depth entries of 3 bytes, and for the others
// none; one run of IDAT chunks, after IHDR, none after; IEND empty, after
// the IDAT run; no tRNS. Data past IEND is not read, as image/png does
// not read it.
func readPNGStream(data []byte) (pngStream, bool) {
	var f pngStream
	if len(data) < len(pngSignature) || string(data[:len(pngSignature)]) != pngSignature {
		return f, false
	}
	n := int64(len(data))
	header, indexed, idatDone := false, false, false
	for i := int64(len(pngSignature)); ; {
		if i+12 > n {
			return f, false
		}
		length := int64(binary.BigEndian.Uint32(data[i:]))
		if length > maxPNGChunk || i+12+length > n {
			return f, false
		}
		typ := string(data[i+4 : i+8])
		body := data[i+8 : i+8+length]
		if crc32.ChecksumIEEE(data[i+4:i+8+length]) != binary.BigEndian.Uint32(data[i+8+length:]) {
			return f, false
		}
		i += 12 + length
		if !header && typ != "IHDR" {
			return f, false
		}
		if typ != "IDAT" && len(f.chunks) > 0 {
			idatDone = true
		}
		switch typ {
		case "IHDR":
			if header || length != 13 {
				return f, false
			}
			header = true
			w, h := int32(binary.BigEndian.Uint32(body)), int32(binary.BigEndian.Uint32(body[4:])) //nolint:gosec // G115: a 31-bit field (PNG 3rd edition, 11.2.1); a larger value reads negative and is refused
			depth, colorType := body[8], body[9]
			if w <= 0 || h <= 0 || body[10] != 0 || body[11] != 0 || body[12] != 0 {
				return f, false
			}
			switch {
			case colorType == 0 && depth == 8:
				f.channels = 1
			case colorType == 2 && depth == 8:
				f.channels = 3
			case colorType == 3 && (depth == 1 || depth == 2 || depth == 4 || depth == 8):
				f.channels = 1
				indexed = true
			default:
				return f, false
			}
			f.width, f.height, f.depth = int(w), int(h), int(depth)
		case "PLTE":
			if !indexed || f.palette != nil || len(f.chunks) > 0 || length == 0 || length%3 != 0 || length/3 > 1<<f.depth {
				return f, false
			}
			f.palette = body
		case "IDAT":
			if idatDone || indexed && f.palette == nil {
				return f, false
			}
			f.chunks = append(f.chunks, body)
			f.compressed += length
		case "IEND":
			if length != 0 || len(f.chunks) == 0 {
				return f, false
			}
			return f, true
		case "tRNS":
			return f, false
		}
	}
}

// pngCheckBuffer is the most bytes [checkScanlines] inflates into at
// once for a grey or RGB picture, whatever its rows hold.
const pngCheckBuffer = 32 << 10

// checkScanlines reports whether the zlib stream z inflates to rows
// scanlines of a filter-type byte, at most 4, and stride bytes each, its
// checksum matching and no byte past its end. Without bits, it reads them
// through one buffer of at most [pngCheckBuffer] bytes. With bits set, the
// samples are indices of that many bits, width a row, and it returns the
// highest one, undoing the filters to read them in two rows charged to
// ctx's budget; it reports false when the budget refuses them, the
// decoder's to refuse in turn, as it charges the picture's every pixel. It
// returns ctx's error when ctx ends first.
func checkScanlines(ctx context.Context, z *chunkReader, width, rows int, stride int64, bits int) (top int, ok bool, err error) {
	r, err := zlib.NewReader(z)
	if err != nil {
		return 0, false, nil //nolint:nilerr // a stream that does not open is the decoder's to refuse
	}
	defer r.Close() // Close reports nothing a read did not
	if bits == 0 {
		ok, err = skipRows(ctx, r, rows, stride)
	} else {
		top, ok, err = readIndices(ctx, r, width, rows, stride, bits)
	}
	if err != nil || !ok {
		return 0, false, err
	}
	var one [1]byte
	if k, err := r.Read(one[:]); k > 0 || !errors.Is(err, io.EOF) {
		return 0, false, nil //nolint:nilerr // a byte past the rows, or a checksum that fails, is the decoder's to refuse
	}
	return top, z.Len() == 0, nil
}

// skipRows reads rows scanlines of a filter-type byte and stride bytes from
// r through one buffer of at most [pngCheckBuffer] bytes, reporting false
// for a short stream or a filter type past 4.
func skipRows(ctx context.Context, r io.Reader, rows int, stride int64) (bool, error) {
	buf := make([]byte, min(stride+1, pngCheckBuffer))
	for range rows {
		for left := stride + 1; left > 0; {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			k := min(left, int64(len(buf)))
			if _, err := io.ReadFull(r, buf[:k]); err != nil {
				return false, nil //nolint:nilerr // a short or damaged stream is the decoder's to refuse
			}
			if left == stride+1 && buf[0] > 4 {
				return false, nil
			}
			left -= k
		}
	}
	return true, nil
}

// readIndices reads rows scanlines of a filter-type byte and stride bytes
// of indices of bits bits, width a row, from r, undoing the filters in two
// rows charged to ctx's budget, and returns the highest index. It reports
// false for a short stream, a filter type past 4 or rows the budget
// refuses.
func readIndices(ctx context.Context, r io.Reader, width, rows int, stride int64, bits int) (top int, ok bool, err error) {
	held := 2 * (stride + 1)
	mem := limits.BudgetFrom(ctx)
	if mem.ChargeUnits(held, 1, "decoded pictures") != nil {
		return 0, false, nil // the decoder charges every pixel, at least these rows, and refuses the picture with its own error
	}
	defer mem.Release(held)
	row, prev := make([]byte, stride+1), make([]byte, stride+1)
	for range rows {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		if _, err := io.ReadFull(r, row); err != nil || row[0] > 4 {
			return 0, false, nil //nolint:nilerr // a short or damaged stream is the decoder's to refuse
		}
		_ = unfilterRow(row[0], row[1:], prev[1:], 1) // the filter type is checked above
		top = max(top, topIndex(row[1:], width, bits))
		row, prev = prev, row
	}
	return top, true, nil
}

// chunkReader reads the IDAT chunks of a PNG file as one stream, without
// joining them; as an [io.ByteReader] it lets the inflater read no byte
// past the zlib stream, so Len tells what follows it. It advances its own
// slices of the chunks: give it a copy of the list it may not change.
type chunkReader struct {
	chunks [][]byte
}

// Read implements [io.Reader].
func (c *chunkReader) Read(p []byte) (int, error) {
	for len(c.chunks) > 0 && len(c.chunks[0]) == 0 {
		c.chunks = c.chunks[1:]
	}
	if len(c.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.chunks[0])
	c.chunks[0] = c.chunks[0][n:]
	return n, nil
}

// ReadByte implements [io.ByteReader].
func (c *chunkReader) ReadByte() (byte, error) {
	var b [1]byte
	if _, err := c.Read(b[:]); err != nil {
		return 0, err
	}
	return b[0], nil
}

// Len returns the bytes left to read.
func (c *chunkReader) Len() int64 {
	var n int64
	for _, b := range c.chunks {
		n += int64(len(b))
	}
	return n
}

// topIndex returns the highest of the width indices that row holds, each
// of the given number of bits, most significant first (PNG 3rd edition,
// 7.2).
func topIndex(row []byte, width, bits int) int {
	top := 0
	if bits == 8 {
		for _, v := range row[:width] {
			top = max(top, int(v))
		}
		return top
	}
	for x := range width {
		bit := x * bits
		top = max(top, int(row[bit/8]>>(8-bits-bit%8))&(1<<bits-1))
	}
	return top
}

// predictorParms returns the /DecodeParms of samples under the PNG
// predictors, rows of width pixels of colors samples of bpc bits each
// (ISO 32000-1, 7.4.4.4, Table 8).
func predictorParms(width, colors, bpc int) ast.PdfDict {
	return ast.PdfDict{
		"Predictor":        ast.PdfInt(15),
		"Colors":           ast.PdfInt(colors),
		"BitsPerComponent": ast.PdfInt(bpc),
		"Columns":          ast.PdfInt(width),
	}
}

// UnfilterPNG is [unfilter] for a reader of a PNG file's scanlines outside
// this package: it inflates the zlib stream z of rows PNG-filtered
// scanlines of stride bytes and hands each, filters undone, to use, which
// may not keep it.
func UnfilterPNG(z io.Reader, rows, stride, bpp int, use func(y int, row []byte) error) error {
	return unfilter(z, rows, stride, bpp, use)
}

// unfilter inflates the zlib stream z of rows PNG-filtered scanlines of
// stride bytes, bpp bytes a pixel for the filters (PNG 3rd edition, 9.2 to
// 9.4), and hands each row, filters undone, to use, in two rows of its own:
// use may not keep the row. It returns an error wrapping [ErrInvalidImage]
// for a stream that is not that, and use's error.
func unfilter(z io.Reader, rows, stride, bpp int, use func(y int, row []byte) error) error {
	r, err := zlib.NewReader(z)
	if err != nil {
		return fmt.Errorf("%w: samples: %w", ErrInvalidImage, err)
	}
	defer r.Close() // Close reports nothing a read did not
	cur, prev := make([]byte, stride), make([]byte, stride)
	var ft [1]byte
	for y := range rows {
		if _, err := io.ReadFull(r, ft[:]); err != nil {
			return fmt.Errorf("%w: samples: %w", ErrInvalidImage, err)
		}
		if _, err := io.ReadFull(r, cur); err != nil {
			return fmt.Errorf("%w: samples: %w", ErrInvalidImage, err)
		}
		if err := unfilterRow(ft[0], cur, prev, bpp); err != nil {
			return err
		}
		if err := use(y, cur); err != nil {
			return err
		}
		cur, prev = prev, cur
	}
	var one [1]byte
	if n, _ := r.Read(one[:]); n > 0 { // only the count matters: a byte past the rows is the fault
		return fmt.Errorf("%w: samples past %d rows", ErrInvalidImage, rows)
	}
	return nil
}

// unfilterRow undoes the PNG filter ft on cur, whose previous row is prev
// and whose pixels are bpp bytes apart (PNG 3rd edition, 9.2).
func unfilterRow(ft byte, cur, prev []byte, bpp int) error {
	switch ft {
	case 0:
	case 1:
		for i := bpp; i < len(cur); i++ {
			cur[i] += cur[i-bpp]
		}
	case 2:
		for i := range cur {
			cur[i] += prev[i]
		}
	case 3:
		for i := range cur {
			var a int
			if i >= bpp {
				a = int(cur[i-bpp])
			}
			cur[i] += byte((a + int(prev[i])) / 2) //nolint:gosec // G115: the mean of two bytes is a byte
		}
	case 4:
		for i := range cur {
			var a, c byte
			if i >= bpp {
				a, c = cur[i-bpp], prev[i-bpp]
			}
			cur[i] += paeth(a, prev[i], c)
		}
	default:
		return fmt.Errorf("%w: PNG filter type %d", ErrInvalidImage, ft)
	}
	return nil
}

// paeth is the Paeth predictor of PNG 3rd edition, 9.4: of the left, up
// and upper-left bytes, the one nearest their gradient a + b - c, ties to
// a, then b.
func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	}
	return c
}

// abs returns the magnitude of x.
func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
