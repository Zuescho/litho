package imagefile

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math/bits"

	"golang.org/x/image/tiff"
	"golang.org/x/image/tiff/lzw"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// maxTIFFDirectories caps the IFDs a TIFF file's chain is walked through,
// pages and reduced-resolution images alike. Anti-DoS guard, not
// spec-mandated: TIFF 6.0, section 2 sets no count, and a chain that
// loops is stopped by the offsets already visited; a scan of a few
// hundred pages holds a few hundred IFDs.
const maxTIFFDirectories = 1 << 16

// The TIFF tags read to choose and check a page (TIFF 6.0, section 8).
const (
	tagNewSubfileType = 254
	tagSubfileType    = 255
)

// tiffBlockCost is the bytes a pixel of one strip or tile golang.org/x/image/tiff
// inflates a Deflate or LZW block to at most: eight, an RGBA64 pixel.
const tiffBlockCost = 8

// readTIFF reads every page of a TIFF or BigTIFF file (TIFF 6.0): each IFD of its
// chain whose NewSubfileType does not mark a reduced-resolution image
// (section 8), in the chain's order, decoded as [tiffData.decoder] says.
// Each page's resolution, orientation and ICC profile are its IFD's; the
// title is the first page's ImageDescription. A page of a layout that is
// not read fails with [ErrUnsupported]. A chain that loops ends at the IFD
// it meets
// again.
func readTIFF(ctx context.Context, data []byte, o *Options, fn func(*Picture) error) (Info, error) {
	t, err := readTIFFHeader(data)
	if err != nil {
		return Info{}, malformed("TIFF header", err)
	}
	var info Info
	seen := map[int64]bool{}
	pages := 0
	for off, n := t.first, 0; off != 0; n++ {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		if seen[off] || n >= maxTIFFDirectories {
			break
		}
		seen[off] = true
		entries, next, err := t.ifd(off)
		if err != nil {
			if pages == 0 {
				return info, malformed("TIFF", err)
			}
			// A broken link past the first page ends the chain: the
			// pages read stand.
			o.omit("the TIFF file's chain of pages breaks after its last readable page; the pages past it are left out")
			break
		}
		if t.reduced(entries) {
			off = next
			continue
		}
		pages++
		if o.MaxPictures > 0 && pages > o.MaxPictures {
			return info, fmt.Errorf("%w: a TIFF file of more than %d pages", limits.ErrTooManyPages, o.MaxPictures)
		}
		if pages == 1 {
			if e, ok := find(entries, tagImageDescription); ok {
				info.Title = t.text(e)
			}
		}
		pic, err := t.page(ctx, off, entries, o)
		if err != nil {
			return info, fmt.Errorf("page %d: %w", pages, err)
		}
		if e, ok := find(entries, tagImageDescription); ok {
			pic.Title = t.text(e)
		}
		if err := fn(pic); err != nil {
			return info, err
		}
		off = next
	}
	if pages == 0 {
		return info, malformed("TIFF", errors.New("no page"))
	}
	return info, nil
}

// reduced reports an IFD that holds a reduced-resolution version of
// another image: bit 0 of its NewSubfileType, or a SubfileType of 2
// (TIFF 6.0, section 8).
func (t *tiffData) reduced(entries []ifdEntry) bool {
	if e, ok := find(entries, tagNewSubfileType); ok {
		if v, ok := t.uint(e); ok && v&1 != 0 {
			return true
		}
	}
	if e, ok := find(entries, tagSubfileType); ok {
		if v, ok := t.uint(e); ok && v == 2 {
			return true
		}
	}
	return false
}

// value returns the first value of tag's entry, def when it is absent.
func (t *tiffData) value(entries []ifdEntry, tag uint16, def uint32) uint32 {
	if e, ok := find(entries, tag); ok {
		if v, ok := t.uint(e); ok {
			return v
		}
	}
	return def
}

// page decodes the page whose IFD lies at off.
func (t *tiffData) page(ctx context.Context, off int64, entries []ifdEntry, o *Options) (*Picture, error) {
	w, h := int(t.value(entries, tagImageWidth, 0)), int(t.value(entries, tagImageLength, 0)) // fits int: 32-bit values, compared with the pixel cap next
	if w <= 0 || h <= 0 {
		return nil, malformed("TIFF", fmt.Errorf("a page of %d by %d pixels", w, h))
	}
	if err := checkSize(ctx, w, h); err != nil {
		return nil, err
	}
	d, err := t.decoder(off, entries, w, h)
	if err != nil {
		return nil, err
	}
	var icc *profile
	if data := iccEntry(entries); data != nil {
		var reason string
		icc, reason = readProfile(data, o.PDF14)
		o.warn(reason)
	}
	if d.layout != nil && d.layout.dropped {
		o.omit("a TIFF page's samples past its colours and its alpha are left out")
	}
	src, err := decoded(ctx, w, h, d.model, func() (image.Image, error) { return d.decode(ctx) }, encodeOptions{no16: o.PDF14, icc: icc})
	if err != nil {
		return nil, err
	}
	x := t.readIFD0(entries)
	return &Picture{Source: src, Width: w, Height: h, XDPI: x.XDPI, YDPI: x.YDPI, Orientation: x.Orientation}, nil
}

// tiffDecoder decodes one page of a TIFF file, by golang.org/x/image/tiff
// or by [tiffData.blocks].
type tiffDecoder struct {
	t       *tiffData
	entries []ifdEntry
	model   color.Model
	// view is the page as golang.org/x/image/tiff reads it, held the bytes
	// its decoder holds at most ([tiffData.blockView]); nil for a page it
	// does not read.
	view *io.SectionReader
	held int64
	// layout is the page's for [tiffData.blocks], nil while view is tried.
	layout *tiffLayout
	w, h   int
}

// decoder returns the decoder of the page of w by h pixels whose IFD lies
// at off. golang.org/x/image/tiff reads bilevel, gray, palette and RGB
// samples of 1, 8 and 16 bits, an RGB one with an alpha or not, in strips
// or tiles, uncompressed, LZW, Deflate, PackBits or CCITT T.4 in one
// dimension and T.6. [tiffData.layout] reads what it refuses or misreads.
func (t *tiffData) decoder(off int64, entries []ifdEntry, w, h int) (*tiffDecoder, error) {
	d := &tiffDecoder{t: t, entries: entries, w: w, h: h}
	if !t.misread(entries, w) {
		view, held, err := t.blockView(off, entries, w, h)
		if err == nil {
			cfg, cerr := tiff.DecodeConfig(view)
			if cerr == nil && cfg.Width == w && cfg.Height == h {
				d.view, d.held, d.model = view, held, cfg.ColorModel
				if d.model == nil {
					d.model = color.NRGBAModel
				}
				return d, nil
			}
		}
	}
	return d, d.lay()
}

// lay has [tiffData.blocks] decode the page.
func (d *tiffDecoder) lay() error {
	l, err := d.t.layout(d.entries, d.w, d.h)
	if err != nil {
		return err
	}
	d.view, d.layout, d.model = nil, l, l.model()
	return nil
}

// misread reports a page golang.org/x/image/tiff decodes to the wrong
// picture, or opens and then fails on, and one of a BigTIFF file: planes read as pixels, T.4 rows
// coded in two dimensions, a JPEG block, and tiles past the page's right
// edge, whose padding it reads as pixels unless they are of 8-bit RGB.
func (t *tiffData) misread(entries []ifdEntry, w int) bool {
	photometric := t.value(entries, tagPhotometric, photoBlackIsZero)
	tile := t.value(entries, tagTileWidth, 0)
	return t.big || t.value(entries, tagSamplesPerPixel, 1) > 1 && t.value(entries, tagPlanarConfiguration, 1) == 2 ||
		t.value(entries, tagCompression, tiffNone) == tiffFax3 && t.value(entries, tagT4Options, 0)&1 != 0 ||
		t.value(entries, tagCompression, tiffNone) == tiffJPEG ||
		tile > 0 && int64(w)%int64(tile) != 0 && (photometric != photoRGB || t.value(entries, tagBitsPerSample, 1) != 8)
}

// decode decodes the page, whose picture the caller has charged to ctx's
// budget. A page golang.org/x/image/tiff fails on is read by
// [tiffData.blocks], whose error is then the page's.
func (d *tiffDecoder) decode(ctx context.Context) (image.Image, error) {
	if d.view != nil {
		mem := limits.BudgetFrom(ctx)
		if err := mem.Charge(d.held, "TIFF blocks"); err != nil {
			return nil, err
		}
		_, err := d.view.Seek(0, io.SeekStart)
		var img image.Image
		if err == nil {
			img, err = d.t.image(d.view, d.entries)
		}
		mem.Release(d.held)
		if err == nil {
			return img, nil
		}
		if err := d.lay(); err != nil {
			return nil, err
		}
	}
	return d.t.blocks(ctx, d.layout)
}

// image decodes the page view shows ([tiffData.view]), whose IFD holds
// entries. golang.org/x/image/tiff reads the white runs of a CCITT page as
// white whatever its photometric interpretation: TIFF 6.0, section 10 has
// them stand for zeroes, black where BlackIsZero says so and the first
// colour of a palette.
func (t *tiffData) image(view io.Reader, entries []ifdEntry) (image.Image, error) {
	img, err := tiff.Decode(view)
	if err != nil {
		return nil, err
	}
	if c := t.value(entries, tagCompression, 1); c != 3 && c != 4 {
		return img, nil
	}
	switch p := img.(type) {
	case *image.Gray:
		if t.value(entries, tagPhotometric, 0) != 0 {
			for i, v := range p.Pix {
				p.Pix[i] = 0xFF - v
			}
		}
	case *image.Paletted:
		if len(p.Palette) != 2 {
			break
		}
		for i, v := range p.Pix {
			p.Pix[i] = v ^ 1
		}
	}
	return img, nil
}

// blockView returns the file as golang.org/x/image/tiff reads the page of w
// by h pixels whose IFD lies at off, and the bytes the decoder holds at
// most for the compressed blocks it reads ([blockBuffer]). A
// block past the page is bounded to it: a strip of RowsPerStrip past the
// page's rows is rewritten to the page's rows, which TIFF 6.0, section 8
// makes the same image, and a tile wider or taller than the page and its
// padding to a multiple of 16 holds nothing of it and is refused.
func (t *tiffData) blockView(off int64, entries []ifdEntry, w, h int) (*io.SectionReader, int64, error) {
	bw, bh := int64(w), min(int64(t.value(entries, tagRowsPerStrip, uint32(h))), int64(h)) //nolint:gosec // G115: h is positive
	offsets, counts := uint16(tagStripOffsets), uint16(tagStripByteCounts)
	if tw := int64(t.value(entries, tagTileWidth, 0)); tw > 0 {
		th := int64(t.value(entries, tagTileLength, 0))
		if tw > int64(w)+15 || th > int64(h)+15 {
			return nil, 0, malformed("TIFF", fmt.Errorf("tiles of %d by %d pixels on a page of %d by %d", tw, th, w, h))
		}
		bw, bh = tw, th
		offsets, counts = tagTileOffsets, tagTileByteCounts
	}
	bh = max(bh, 1)
	blocks := ((int64(w) + bw - 1) / bw) * ((int64(h) + bh - 1) / bh)
	at, sizes := t.values(entries, offsets, blocks), t.values(entries, counts, blocks)
	c := t.value(entries, tagCompression, 1)
	data, copied := t.data, int64(0)
	if c != 3 && c != 4 && t.value(entries, tagFillOrder, 1) == 2 {
		data, copied = reversedBlocks(data, at, sizes), int64(len(data))
	}
	view, err := t.view(off, uint32(bh), data) //nolint:gosec // G115: bh is at most the page's rows, a 32-bit value
	if err != nil {
		return nil, 0, malformed("TIFF", err)
	}
	return view, copied + blockBuffer(data, c, at, sizes, bw, bh), nil
}

// reversedBlocks returns data with the bits of each byte of the blocks of
// counts bytes at offsets reversed: FillOrder 2 has a byte hold its first
// pixel in its lowest bit (TIFF 6.0, section 8), which
// golang.org/x/image/tiff reads for CCITT data alone.
func reversedBlocks(data []byte, offsets, counts []int64) []byte {
	out := bytes.Clone(data)
	for i := range min(len(offsets), len(counts)) {
		from := min(offsets[i], int64(len(data)))
		to := min(from+counts[i], int64(len(data)))
		for k := from; k < to; k++ {
			out[k] = bits.Reverse8(data[k])
		}
	}
	return out
}

// blockBuffer returns the bytes golang.org/x/image/tiff holds at most for
// the blocks of data of bw by bh pixels at offsets, of the byte counts counts,
// in compression c, while it reads them one after another: three times
// those of the block that decompresses to the most bytes, which it reads
// into a buffer that doubles as it grows, the bytes it held and the bytes
// it grows into both live while it copies. It reads a Deflate, LZW or
// PackBits block's bytes to count them, a Deflate or LZW one only up to
// the decoder's bound of [tiffBlockCost] bytes a pixel of the block,
// PackBits holding none (TIFF 6.0, section 9: one header byte may repeat
// the next byte 128 times); a CCITT block holds a bit a pixel, and an
// uncompressed one the bytes its count names, read at once up to 10 MiB,
// past that in chunks of the file's own bytes.
func blockBuffer(data []byte, c uint32, offsets, counts []int64, bw, bh int64) int64 {
	limit := bw * bh * tiffBlockCost
	var most int64
	for i := range min(len(offsets), len(counts)) {
		at, n := offsets[i], counts[i]
		raw := data[min(at, int64(len(data))):]
		raw = raw[:min(n, int64(len(raw)))]
		var held int64
		switch c {
		case 1:
			held = n
			if n >= tiffChunk {
				held = 3 * int64(len(raw))
			}
		case 3, 4:
			held = 3 * (bw + 7) / 8 * bh
		case 5:
			r := lzw.NewReader(bytes.NewReader(raw), lzw.MSB, 8)
			got, _ := io.Copy(io.Discard, io.LimitReader(r, limit)) // a block that stops short holds what it gave
			_ = r.Close()
			held = 3 * got
		case 8, 32946:
			if r, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
				got, _ := io.Copy(io.Discard, io.LimitReader(r, limit)) // as LZW
				_ = r.Close()
				held = 3 * got
			}
		case 32773:
			held = 3 * unpackedBits(raw)
		}
		most = max(most, held)
	}
	return most
}

// tiffChunk is the bytes past which golang.org/x/image/tiff reads an
// uncompressed block in chunks instead of at once.
const tiffChunk = 10 << 20

// unpackedBits returns the bytes the PackBits data raw unpacks to (TIFF
// 6.0, section 9), counted from its header bytes alone: n+1 literal bytes
// for a header n from 0 to 127, 1-n copies of the next byte for one from
// -127 to -1, none for -128. A literal run cut short counts the bytes it
// holds.
func unpackedBits(raw []byte) int64 {
	var n int64
	for i := 0; i < len(raw); {
		code := int64(int8(raw[i])) //nolint:gosec // G115: a PackBits header is a signed byte
		i++
		switch {
		case code >= 0:
			run := min(code+1, int64(len(raw)-i))
			n += run
			i += int(run) // fits int: at most len(raw) - i
		case code != -128 && i < len(raw):
			n += 1 - code
			i++
		}
	}
	return n
}

// values returns the first count values of the BYTE, SHORT, LONG or 8-byte
// entry of tag, as many as it holds.
func (t *tiffData) values(entries []ifdEntry, tag uint16, count int64) []int64 {
	e, ok := find(entries, tag)
	if !ok {
		return nil
	}
	size := typeSize(e.typ)
	switch e.typ {
	case typeByte, typeShort, typeLong, typeLong8, typeIFD8:
	default:
		return nil
	}
	n := min(count, int64(len(e.values))/size)
	out := make([]int64, n)
	for i := range n {
		v := e.values[i*size:]
		switch e.typ {
		case typeByte:
			out[i] = int64(v[0])
		case typeShort:
			out[i] = int64(t.bo.Uint16(v))
		case typeLong8, typeIFD8:
			out[i] = offset8(t.bo.Uint64(v))
		default:
			out[i] = int64(t.bo.Uint32(v))
		}
	}
	return out
}

// view returns the file as golang.org/x/image/tiff reads the page whose IFD
// lies at off: data, the file's bytes or a copy whose blocks are rewritten, its header pointing at a copy of that
// IFD placed past them, which ends the chain and whose RowsPerStrip is
// rows.
func (t *tiffData) view(off int64, rows uint32, data []byte) (*io.SectionReader, error) {
	n := int64(len(t.data))
	count := int64(t.bo.Uint16(t.data[off:]))
	raw := t.data[off : off+2+12*count]
	ifd := make([]byte, 0, len(raw)+4)
	ifd = append(ifd, raw...)
	for i := range count {
		e := ifd[2+12*i:]
		if t.bo.Uint16(e) == tagRowsPerStrip {
			t.bo.PutUint16(e[2:], typeLong)
			t.bo.PutUint32(e[4:], 1)
			t.bo.PutUint32(e[8:], rows)
		}
	}
	ifd = append(ifd, 0, 0, 0, 0)
	at := n + n&1
	if at > 1<<32-1 {
		return nil, errors.New("a file past the offsets TIFF holds")
	}
	head := make([]byte, 8)
	copy(head, t.data[:4])
	t.bo.PutUint32(head[4:], uint32(at)) //nolint:gosec // G115: checked above
	v := &tiffView{data: data, head: head, ifd: ifd, at: at}
	return io.NewSectionReader(v, 0, at+int64(len(ifd))), nil
}

// tiffView reads a TIFF file through a header and an IFD of its own (see
// [tiffData.view]).
type tiffView struct {
	data, head, ifd []byte
	at              int64
}

// ReadAt reads the header over the file's first bytes, the file, a zero
// byte that evens its length, and the IFD.
func (v *tiffView) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	total := v.at + int64(len(v.ifd))
	n := 0
	for n < len(p) {
		pos := off + int64(n)
		if pos >= total {
			return n, io.EOF
		}
		switch {
		case pos < int64(len(v.head)):
			n += copy(p[n:], v.head[pos:])
		case pos < int64(len(v.data)):
			n += copy(p[n:], v.data[pos:])
		case pos < v.at:
			p[n] = 0
			n++
		default:
			n += copy(p[n:], v.ifd[pos-v.at:])
		}
	}
	return n, nil
}
