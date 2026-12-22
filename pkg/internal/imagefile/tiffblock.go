package imagefile

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math/bits"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/filter/ccitt"
	"github.com/gotenberg/litho/pkg/internal/filter/dct"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// The TIFF compressions (TIFF 6.0, sections 3, 9 to 11, 13 and 22; TIFF
// Technical Note 2 for the JPEG of tag 7 and for Deflate).
const (
	tiffNone       = 1
	tiffHuffman    = 2
	tiffFax3       = 3
	tiffFax4       = 4
	tiffLZW        = 5
	tiffOldJPEG    = 6
	tiffJPEG       = 7
	tiffDeflate    = 8
	tiffPackBits   = 32773
	tiffDeflateOld = 32946
)

// tiffCompressionNames names the compressions registered past TIFF 6.0
// that this package does not decode.
var tiffCompressionNames = map[uint32]string{
	9:     "JBIG",
	10:    "JBIG",
	32766: "NeXT",
	32809: "ThunderScan",
	34661: "JBIG",
	34676: "SGI LogLuv",
	34677: "SGI LogLuv",
	34712: "JPEG 2000",
	34887: "LERC",
	34925: "LZMA",
	50000: "Zstandard",
	50001: "WebP",
	50002: "JPEG XL",
}

// The photometric interpretations read (TIFF 6.0, section 8 and Part 2).
const (
	photoWhiteIsZero = 0
	photoBlackIsZero = 1
	photoRGB         = 2
	photoPalette     = 3
	photoSeparated   = 5
	photoYCbCr       = 6
)

// tiffPhotometricNames names the other interpretations.
var tiffPhotometricNames = map[uint32]string{
	4:     "a transparency mask",
	8:     "CIE L*a*b*",
	9:     "ICC L*a*b*",
	10:    "ITU L*a*b*",
	32803: "colour filter array",
	32844: "SGI LogL",
	32845: "SGI LogLuv",
	34892: "linear raw",
}

// maxTileSide is the longest side of a tile past its page's own, padded to
// a multiple of 16, that is read. Anti-DoS guard, not spec-mandated: TIFF
// 6.0, section 15 bounds no tile by its page, and writers of tiled files
// use one size, 256 or 512 pixels, for pages of any.
const maxTileSide = 1024

// The pixels of a page's tiles, those outside the page included, are at
// most maxTilePadding times the page's and one tile of [maxTileSide].
// Anti-DoS guard, not spec-mandated: a page one pixel wide in the widest
// tiles would decode a thousand times its own pixels.
const maxTilePadding = 16

// maxTIFFOverlap is how many times the file's bytes its blocks may read in
// all. Anti-DoS guard, not spec-mandated: blocks do not overlap, but for a
// writer that stores alike tiles once, and coded data may hold bytes that
// give no pixel.
const maxTIFFOverlap = 16

// maxTIFFSamples caps the samples of a pixel. Anti-DoS guard, not
// spec-mandated: TIFF 6.0, section 8 bounds SamplesPerPixel by nothing, and
// every sample is decoded; a picture has its colours and an alpha, and few
// writers add more than a mask or two.
const maxTIFFSamples = 16

// minTileSide is the shortest side of a tile that is read, as
// golang.org/x/image/tiff bounds it: TIFF 6.0, section 15 has it a multiple
// of 16. Anti-DoS guard: each tile costs a decoder of its own.
const minTileSide = 8

// tiffLayout is how the samples of a TIFF page are stored (TIFF 6.0,
// section 8 and Part 2), checked to be a layout [tiffData.blocks] decodes.
type tiffLayout struct {
	// w and h are the page's size, bits the depth of a sample, spp the
	// samples of a pixel and colors those that are its colour.
	w, h, bits, spp, colors  int
	compression, photometric uint32
	predictor, options       uint32
	planar, reversed         bool
	bw, bh, across, down     int
	offsets, counts          []int64
	subH, subV               int
	palette                  color.Palette
	ycc                      *yccTables
	// alpha is the sample that is the pixel's alpha, 0 for none, its
	// colours multiplied by it when associated. dropped reports other
	// samples past the colours, which are not read.
	alpha               int
	associated, dropped bool
	// tables holds the JPEG tables the blocks share (TIFF Technical Note 2).
	tables []byte
}

// unsupportedTIFF returns the error of a page whose feature what is not
// read.
func unsupportedTIFF(what string, args ...any) error {
	return fmt.Errorf("%w: a TIFF page %s", ErrUnsupported, fmt.Sprintf(what, args...))
}

// layout reads how the page of w by h pixels whose IFD holds entries is
// stored. A feature that [tiffData.blocks] does not decode fails with
// [ErrUnsupported], named, and entries that contradict each other with
// [ErrMalformed].
func (t *tiffData) layout(entries []ifdEntry, w, h int) (*tiffLayout, error) {
	if int64(w) > 1<<31-1 || int64(h) > 1<<31-1 {
		return nil, malformed("TIFF", fmt.Errorf("a page of %d by %d pixels", w, h))
	}
	l := &tiffLayout{
		w: w, h: h, bits: 1,
		spp:         int(min(t.value(entries, tagSamplesPerPixel, 1), 1<<16)), // fits int: at most 2^16
		compression: t.value(entries, tagCompression, tiffNone),
		photometric: t.value(entries, tagPhotometric, photoBlackIsZero),
		predictor:   1,
		subH:        1, subV: 1,
	}
	if l.compression == 0 { // golang.org/x/image/tiff reads it so
		l.compression = tiffNone
	}
	l.planar = l.spp > 1 && t.value(entries, tagPlanarConfiguration, 1) == 2
	l.reversed = t.value(entries, tagFillOrder, 1) == 2
	if err := l.checkCoding(t, entries); err != nil {
		return nil, err
	}
	if err := l.readSamples(t, entries); err != nil {
		return nil, err
	}
	if l.photometric == photoYCbCr {
		if err := l.readYCbCr(t, entries); err != nil {
			return nil, err
		}
	}
	switch l.predictor {
	case 1:
	case 2:
		if l.bits < 8 || l.subH > 1 || l.subV > 1 {
			return nil, unsupportedTIFF("of %d bits a sample or subsampled colours with a predictor", l.bits)
		}
	default:
		return nil, unsupportedTIFF("of predictor %d", l.predictor)
	}
	return l, l.readBlocks(t, entries)
}

// checkCoding refuses a compression or a photometric interpretation that is
// not read, and reads the options of the CCITT and JPEG ones.
func (l *tiffLayout) checkCoding(t *tiffData, entries []ifdEntry) error {
	switch l.compression {
	case tiffLZW, tiffDeflate, tiffDeflateOld:
		// TIFF 6.0, section 14 defines the predictor for LZW, which Deflate
		// shares; other codings have none.
		l.predictor = t.value(entries, tagPredictor, 1)
	case tiffNone, tiffPackBits, tiffHuffman, tiffFax4, tiffOldJPEG:
	case tiffFax3:
		l.options = t.value(entries, tagT4Options, 0)
	case tiffJPEG:
		if e, ok := find(entries, tagJPEGTables); ok {
			l.tables = e.values
		}
	default:
		if name := tiffCompressionNames[l.compression]; name != "" {
			return unsupportedTIFF("of %s compression (%d)", name, l.compression)
		}
		return unsupportedTIFF("of compression %d", l.compression)
	}
	switch l.photometric {
	case photoWhiteIsZero, photoBlackIsZero, photoPalette:
		l.colors = 1
	case photoRGB, photoYCbCr:
		l.colors = 3
	case photoSeparated:
		l.colors = 4
		if ink := t.value(entries, tagInkSet, 1); ink != 1 {
			return unsupportedTIFF("of separations other than CMYK")
		}
	default:
		if name := tiffPhotometricNames[l.photometric]; name != "" {
			return unsupportedTIFF("of %s samples", name)
		}
		return unsupportedTIFF("of photometric interpretation %d", l.photometric)
	}
	return nil
}

// readSamples reads the depth and the meaning of a pixel's samples.
func (l *tiffLayout) readSamples(t *tiffData, entries []ifdEntry) error {
	if l.spp > maxTIFFSamples {
		return unsupportedTIFF("of %d samples a pixel", l.spp)
	}
	if l.spp < l.colors {
		return malformed("TIFF", fmt.Errorf("%d samples a pixel of %d colours", l.spp, l.colors))
	}
	depths := t.values(entries, tagBitsPerSample, int64(l.spp))
	for i, b := range depths {
		if i > 0 && b != depths[0] {
			return unsupportedTIFF("of samples of different depths")
		}
		l.bits = int(b) // fits int: a value of at most 32 bits, checked below
	}
	switch l.bits {
	case 1, 2, 4, 8, 16:
	default:
		return unsupportedTIFF("of %d bits a sample", l.bits)
	}
	for _, f := range t.values(entries, tagSampleFormat, int64(l.spp)) {
		switch f {
		case 1, 4: // unsigned, and undefined, read as unsigned
		case 2:
			return unsupportedTIFF("of signed samples")
		case 3:
			return unsupportedTIFF("of floating-point samples")
		default:
			return unsupportedTIFF("of sample format %d", f)
		}
	}
	fax := l.compression == tiffHuffman || l.compression == tiffFax3 || l.compression == tiffFax4
	jpeg := l.compression == tiffJPEG || l.compression == tiffOldJPEG
	switch {
	case fax && (l.bits != 1 || l.spp > 1 && !l.planar):
		return malformed("TIFF", errors.New("CCITT compression of samples that are not one bit a pixel"))
	case jpeg && l.spp > 4:
		return unsupportedTIFF("of JPEG compression of %d samples a pixel", l.spp)
	case jpeg && l.bits != 8:
		return unsupportedTIFF("of JPEG compression at %d bits a sample", l.bits)
	case l.compression == tiffOldJPEG && l.planar:
		return unsupportedTIFF("of old-style JPEG compression in planes")
	}
	if extra := l.spp - l.colors; extra > 0 {
		for i, v := range t.values(entries, tagExtraSamples, int64(extra)) {
			if (v == 1 || v == 2) && l.colors < 4 && l.alpha == 0 {
				l.alpha, l.associated = l.colors+i, v == 1
			}
		}
		l.dropped = extra > 1 || l.alpha == 0
	}
	if l.photometric != photoPalette {
		return nil
	}
	if l.bits > 8 {
		return unsupportedTIFF("of a palette of %d bits a sample", l.bits)
	}
	if l.alpha > 0 {
		return unsupportedTIFF("of a palette with an alpha sample")
	}
	n := 1 << l.bits
	levels := t.values(entries, tagColorMap, int64(3*n))
	if len(levels) < 3*n {
		return malformed("TIFF", fmt.Errorf("a colour map of %d values for %d colours", len(levels), n))
	}
	// The map holds 16-bit levels (TIFF 6.0, section 5). Writers that put
	// 8-bit ones there leave every high byte 0, and libtiff reads them so.
	shift := 0
	for _, v := range levels {
		if v > 0xFF {
			shift = 8
		}
	}
	l.palette = make(color.Palette, n)
	for i := range l.palette {
		l.palette[i] = color.NRGBA{R: uint8(levels[i] >> shift), G: uint8(levels[n+i] >> shift), B: uint8(levels[2*n+i] >> shift), A: 0xFF} //nolint:gosec // G115: a 16-bit level's high byte, or an 8-bit one
	}
	return nil
}

// readYCbCr reads how a YCbCr page's colours are subsampled and converted
// (TIFF 6.0, section 21). A JPEG block states both itself.
func (l *tiffLayout) readYCbCr(t *tiffData, entries []ifdEntry) error {
	if l.bits != 8 {
		return unsupportedTIFF("of YCbCr samples of %d bits", l.bits)
	}
	if l.compression == tiffOldJPEG || l.compression == tiffJPEG && !l.planar {
		return nil
	}
	l.subH, l.subV = 2, 2
	if v := t.values(entries, tagYCbCrSubSampling, 2); len(v) == 2 {
		l.subH, l.subV = int(v[0]), int(v[1]) // fits int: 32-bit values, checked next
	}
	for _, s := range []int{l.subH, l.subV} {
		if s != 1 && s != 2 && s != 4 {
			return malformed("TIFF", fmt.Errorf("a YCbCr subsampling of %d by %d", l.subH, l.subV))
		}
	}
	if subsampled := l.subH > 1 || l.subV > 1; subsampled && (l.planar || l.spp > 3) {
		return unsupportedTIFF("of subsampled YCbCr samples in planes or with an extra sample")
	}
	luma := []float64{0.299, 0.587, 0.114}
	reference := []float64{0, 255, 128, 255, 128, 255}
	t.rationals(entries, tagYCbCrCoefficients, luma)
	t.rationals(entries, tagReferenceBlackWhite, reference)
	var err error
	l.ycc, err = newYCCTables(luma, reference)
	return err
}

// readBlocks reads where the strips or tiles lie.
func (l *tiffLayout) readBlocks(t *tiffData, entries []ifdEntry) error {
	if l.compression == tiffOldJPEG {
		return l.readInterchange(t, entries)
	}
	l.bw, l.bh = l.w, l.h
	offsets, counts := uint16(tagStripOffsets), uint16(tagStripByteCounts)
	if tw := t.value(entries, tagTileWidth, 0); tw > 0 {
		th := t.value(entries, tagTileLength, 0)
		if int64(tw) > max(int64(l.w)+15, maxTileSide) || int64(th) > max(int64(l.h)+15, maxTileSide) || tw < minTileSide || th < minTileSide {
			return malformed("TIFF", fmt.Errorf("tiles of %d by %d pixels on a page of %d by %d", tw, th, l.w, l.h))
		}
		l.bw, l.bh = int(tw), int(th) // fits int: at most the page's side and 15, or maxTileSide
		offsets, counts = tagTileOffsets, tagTileByteCounts
	} else if rows := t.value(entries, tagRowsPerStrip, 0); rows > 0 {
		l.bh = int(min(int64(rows), int64(l.h))) // fits int: at most h
	}
	l.across, l.down = (l.w-1)/l.bw+1, (l.h-1)/l.bh+1
	planes := 1
	if l.planar {
		planes = l.spp
	}
	n, ok := intconv.Mul(l.across, l.down, planes)
	if !ok {
		return malformed("TIFF", errors.New("more blocks than a file holds"))
	}
	l.offsets, l.counts = t.values(entries, offsets, int64(n)), t.values(entries, counts, int64(n))
	if len(l.offsets) < n || len(l.counts) < n {
		return malformed("TIFF", fmt.Errorf("%d offsets and %d byte counts of %d blocks", len(l.offsets), len(l.counts), n))
	}
	// The blocks reach at most one block past each side, both 31-bit
	// values: the product fits int64.
	stored := int64(l.across) * int64(l.bw) * (int64(l.down) * int64(l.bh))
	if stored/maxTilePadding > int64(l.w)*int64(l.h)+maxTileSide*maxTileSide/maxTilePadding {
		return malformed("TIFF", fmt.Errorf("tiles of %d by %d pixels on a page of %d by %d", l.bw, l.bh, l.w, l.h))
	}
	size := int64(len(t.data))
	var read int64
	for i, off := range l.offsets {
		read += max(0, min(l.counts[i], size-off)) + int64(len(l.tables))
		if read > maxTIFFOverlap*size {
			return malformed("TIFF", errors.New("blocks that overlap"))
		}
	}
	return nil
}

// readInterchange reads the one block of an old-style JPEG page (TIFF 6.0,
// section 22) that stores a whole JPEG file. One that stores the file's
// tables and scans apart is not read.
func (l *tiffLayout) readInterchange(t *tiffData, entries []ifdEntry) error {
	off := int64(t.value(entries, tagJPEGInterchangeFormat, 0))
	n := int64(t.value(entries, tagJPEGInterchangeLength, 0))
	size := int64(len(t.data))
	if off < 8 || off+2 > size || t.data[off] != 0xFF || t.data[off+1] != 0xD8 {
		return unsupportedTIFF("of old-style JPEG compression (6) without a whole JPEG file")
	}
	if n == 0 {
		n = size - off
	}
	l.bw, l.bh, l.across, l.down = l.w, l.h, 1, 1
	l.offsets, l.counts = []int64{off}, []int64{n}
	return nil
}

// rationals reads the RATIONAL values of tag over v, which keeps its own
// where the entry is absent or holds fewer.
func (t *tiffData) rationals(entries []ifdEntry, tag uint16, v []float64) {
	e, ok := find(entries, tag)
	if !ok || e.typ != typeRational || e.count < int64(len(v)) {
		return
	}
	for i := range v {
		num, den := t.bo.Uint32(e.values[8*i:]), t.bo.Uint32(e.values[8*i+4:])
		if den == 0 {
			v[i] = 0
			continue
		}
		v[i] = float64(num) / float64(den)
	}
}

// channels returns the values a pixel of the decoded picture holds: 1 for a
// gray or an indexed one, 4 for CMYK and for RGB with an alpha.
func (l *tiffLayout) channels() int {
	if l.colors == 1 && l.alpha == 0 {
		return 1
	}
	return 4
}

// model returns the colour model of the picture [tiffData.blocks] returns.
func (l *tiffLayout) model() color.Model {
	switch {
	case l.palette != nil:
		return l.palette
	case l.photometric == photoSeparated:
		return color.CMYKModel
	case l.channels() == 1 && l.bits == 16:
		return color.Gray16Model
	case l.channels() == 1:
		return color.GrayModel
	case l.bits == 16:
		return color.NRGBA64Model
	}
	return color.NRGBAModel
}

// tiffPicture is the picture a page's blocks are decoded into: its rows of
// stride bytes, each value of a pixel's channels in depth bytes.
type tiffPicture struct {
	img             image.Image
	pix             []byte
	stride          int
	channels, depth int
}

// picture allocates the page's picture, which the caller has charged.
func (l *tiffLayout) picture() *tiffPicture {
	r := image.Rect(0, 0, l.w, l.h)
	p := &tiffPicture{channels: l.channels(), depth: 1}
	if l.palette != nil { // a palette is a model no switch compares
		img := image.NewPaletted(r, l.palette)
		p.img, p.pix, p.stride = img, img.Pix, img.Stride
		return p
	}
	switch l.model() {
	case color.CMYKModel:
		img := image.NewCMYK(r)
		p.img, p.pix, p.stride = img, img.Pix, img.Stride
	case color.Gray16Model:
		img := image.NewGray16(r)
		p.img, p.pix, p.stride, p.depth = img, img.Pix, img.Stride, 2
	case color.GrayModel:
		img := image.NewGray(r)
		p.img, p.pix, p.stride = img, img.Pix, img.Stride
	case color.NRGBA64Model:
		img := image.NewNRGBA64(r)
		p.img, p.pix, p.stride, p.depth = img, img.Pix, img.Stride, 2
	default:
		img := image.NewNRGBA(r)
		p.img, p.pix, p.stride = img, img.Pix, img.Stride
	}
	return p
}

// blocks decodes the strips or tiles of the page l lays out, one after
// another, each to the rows the page shows of it. It charges ctx's budget
// for what it holds beside the picture before it reads a block, and
// decodes no more than the page's own pixels and its tiles' padding.
func (t *tiffData) blocks(ctx context.Context, l *tiffLayout) (image.Image, error) {
	per := l.spp
	planes := 1
	if l.planar {
		per, planes = 1, l.spp
	}
	r := &blockReader{t: t, l: l, per: per}
	mem := limits.BudgetFrom(ctx)
	held, err := r.size()
	if err != nil {
		return nil, err
	}
	if err := mem.Charge(held, "TIFF blocks"); err != nil {
		return nil, err
	}
	defer mem.Release(held)
	p := l.picture()
	i := 0
	for plane := range planes {
		for y := 0; y < l.h; y += l.bh {
			for x := 0; x < l.w; x += l.bw {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				rows := min(l.bh, l.h-y)
				if err := r.read(ctx, i, rows); err != nil {
					return nil, err
				}
				for k := range rows {
					at := (y+k)*p.stride + x*p.channels*p.depth // fits int: below len(p.pix) of the allocated picture
					l.put(p, p.pix[at:], r, k, plane, min(l.bw, l.w-x))
				}
				i++
			}
		}
	}
	for y := range l.h {
		l.finish(p, p.pix[y*p.stride:(y+1)*p.stride]) // fits int: at most len(p.pix) of the allocated picture
	}
	return p.img, nil
}

// put writes row k of the block r holds, the plane's samples of n pixels,
// at the start of dst.
func (l *tiffLayout) put(p *tiffPicture, dst []byte, r *blockReader, k, plane, n int) {
	if r.units {
		l.putUnits(dst, r, k, n)
		return
	}
	row := r.samples[k*r.stride:] // fits int: below len(r.samples), whose rows blockReader.read checked
	for s := range r.per {
		c := plane + s
		switch {
		case c < l.colors:
		case c == l.alpha && l.alpha > 0:
			c = 3
		default:
			continue
		}
		var invert byte
		if l.photometric == photoWhiteIsZero && c == 0 {
			invert = 0xFF
		}
		step := p.channels * p.depth
		out := dst[c*p.depth:] // fits int: at most 3 channels of 2 bytes
		switch l.bits {
		case 16:
			hi := 0
			if r.t.bo == binary.LittleEndian {
				hi = 1
			}
			for x := range n {
				v := row[2*(x*r.per+s):]
				out[x*step] = v[hi] ^ invert
				if p.depth == 2 {
					out[x*step+1] = v[1-hi] ^ invert
				}
			}
		case 8:
			for x := range n {
				out[x*step] = row[x*r.per+s] ^ invert
			}
		default:
			top := byte(1<<l.bits - 1)
			scale := 255 / top
			if l.palette != nil {
				scale = 1
			}
			for x := range n {
				bit := (x*r.per + s) * l.bits
				out[x*step] = (row[bit/8]>>(8-l.bits-bit%8)&top)*scale ^ invert
			}
		}
	}
}

// putUnits writes row k of a block of subsampled YCbCr data units, each the
// luma of subH by subV pixels then their one Cb and one Cr (TIFF 6.0,
// section 21), a pixel taking the colour of the unit that covers it.
func (l *tiffLayout) putUnits(dst []byte, r *blockReader, k, n int) {
	row := r.samples[k/l.subV*r.stride:] // fits int: below len(r.samples), as in put
	luma := l.subH * l.subV              // fits int: at most 4 by 4
	for x := range n {
		unit := row[x/l.subH*(luma+2):]
		dst[4*x], dst[4*x+1], dst[4*x+2] = unit[k%l.subV*l.subH+x%l.subH], unit[luma], unit[luma+1]
	}
}

// finish turns the channels of row, a row of the picture as [tiffLayout.put]
// filled it, into the colours its model holds: a gray with an alpha in
// every channel, YCbCr converted, an associated alpha divided out, and a
// picture without an alpha opaque.
func (l *tiffLayout) finish(p *tiffPicture, row []byte) {
	if p.channels == 1 || l.photometric == photoSeparated {
		return
	}
	step := p.channels * p.depth // fits int: at most 8
	for x := 0; x+step <= len(row); x += step {
		c := row[x : x+step]
		if l.colors == 1 {
			copy(c[p.depth:3*p.depth], c[:p.depth])
			copy(c[2*p.depth:3*p.depth], c[:p.depth])
		}
		if l.ycc != nil {
			c[0], c[1], c[2] = l.ycc.rgb(c[0], c[1], c[2])
		}
		switch {
		case l.alpha == 0:
			for i := 3 * p.depth; i < step; i++ {
				c[i] = 0xFF
			}
		case !l.associated:
		case p.depth == 1:
			if a := uint32(c[3]); a > 0 {
				for i := range 3 {
					c[i] = uint8(min(255, (uint32(c[i])*255+a/2)/a)) //nolint:gosec // G115: at most 255
				}
			}
		default:
			if a := uint64(binary.BigEndian.Uint16(c[6:])); a > 0 {
				for i := 0; i < 6; i += 2 {
					v := uint64(binary.BigEndian.Uint16(c[i:]))
					put16(c[i:], uint16(min(0xFFFF, (v*0xFFFF+a/2)/a))) //nolint:gosec // G115: at most 0xFFFF
				}
			}
		}
	}
}

// blockReader decodes the blocks of a page into samples, one at a time.
type blockReader struct {
	t *tiffData
	l *tiffLayout
	// per is the samples of a pixel a block holds.
	per int
	// samples holds the block's rows of stride bytes; units reports rows
	// of YCbCr data units (see [tiffLayout.putUnits]).
	samples []byte
	stride  int
	units   bool
	// buf holds the samples of a block decoded in place, raw a block's
	// bytes in the bit order its decoder reads.
	buf, raw []byte
	// block is the most bytes the samples of a block take.
	block int
}

// size works out the bytes of a block's row and returns the most the reader
// holds at once.
func (r *blockReader) size() (int64, error) {
	l := r.l
	bitsRow, ok := intconv.Mul(l.bw, r.per, l.bits)
	if !ok {
		return 0, malformed("TIFF", errors.New("a row past the bytes a file holds"))
	}
	r.stride = (bitsRow-1)/8 + 1
	rows := l.bh
	if l.subH > 1 || l.subV > 1 {
		r.units = true
		r.stride, rows = ((l.bw-1)/l.subH+1)*(l.subH*l.subV+2), (l.bh-1)/l.subV+1 // fits int: at most 18 bytes for every pixel of a row within the pixel cap
	}
	n, ok := intconv.Mul(r.stride, rows)
	if !ok {
		return 0, malformed("TIFF", errors.New("a block past the bytes a file holds"))
	}
	r.block = n
	held := int64(n)
	var most int64
	for i, off := range l.offsets {
		most = max(most, min(l.counts[i], int64(len(r.t.data))-off))
	}
	switch l.compression {
	case tiffJPEG, tiffOldJPEG:
		// The decoder's coefficients, two bytes a sample of blocks padded
		// to its largest unit of 32 pixels, its planes and its samples; and
		// the block with its tables.
		held = 4*int64(r.per)*(int64(l.bw)+31)*(int64(l.bh)+31) + most + int64(len(l.tables))
	case tiffHuffman, tiffFax3, tiffFax4:
		held *= 3 // the decoder's rows, in a buffer that doubles as it grows
	}
	if l.reversed {
		held += most
	}
	return held, nil
}

// read decodes block i, of which the page shows the first rows, into
// r.samples. A block that holds fewer fails with [ErrMalformed].
func (r *blockReader) read(ctx context.Context, i, rows int) error {
	l := r.l
	size := int64(len(r.t.data))
	off := min(l.offsets[i], size)
	raw := r.t.data[off:min(off+l.counts[i], size)]
	jpeg := l.compression == tiffJPEG || l.compression == tiffOldJPEG
	if l.reversed && !jpeg {
		// FillOrder 2 has a byte hold its first bit lowest (TIFF 6.0,
		// section 8), which a JPEG's bytes do not follow.
		r.raw = append(r.raw[:0], raw...)
		for k, b := range r.raw {
			r.raw[k] = bits.Reverse8(b)
		}
		raw = r.raw
	}
	if jpeg {
		return r.jpeg(ctx, raw, rows)
	}
	if r.units {
		rows = (rows-1)/l.subV + 1
	}
	need := r.stride * rows // fits int: at most the block's bytes, checked in size
	var err error
	switch l.compression {
	case tiffHuffman, tiffFax3, tiffFax4:
		r.samples, err = r.fax(ctx, raw, rows, need)
	case tiffNone:
		r.samples = raw
	default:
		if r.buf == nil {
			r.buf = make([]byte, r.block)
		}
		r.samples = r.buf[:need]
		if l.compression == tiffPackBits {
			r.samples = r.samples[:unpackBits(r.samples, raw)]
		} else {
			err = inflate(ctx, r.samples, raw, l.compression == tiffLZW)
		}
	}
	if err != nil {
		return err
	}
	if len(r.samples) < need {
		return malformed("TIFF", fmt.Errorf("a block of %d bytes for rows of %d", len(r.samples), need))
	}
	if l.predictor == 2 {
		r.undoPredictor(rows)
	}
	return nil
}

// undoPredictor turns the differences between neighbouring pixels into
// their samples (TIFF 6.0, section 14).
func (r *blockReader) undoPredictor(rows int) {
	bo := r.t.bo
	for y := range rows {
		row := r.samples[y*r.stride : (y+1)*r.stride] // fits int: at most len(r.samples), checked in read
		if r.l.bits == 8 {
			for i := r.per; i < len(row); i++ {
				row[i] += row[i-r.per]
			}
			continue
		}
		for i := 2 * r.per; i+1 < len(row); i += 2 {
			bo.PutUint16(row[i:], bo.Uint16(row[i:])+bo.Uint16(row[i-2*r.per:]))
		}
	}
}

// inflate fills dst with the start of what the LZW or Deflate data raw
// decodes to.
func inflate(ctx context.Context, dst, raw []byte, lzw bool) error {
	name := ast.PdfName("FlateDecode")
	if lzw {
		name = "LZWDecode"
	}
	s, err := filter.NewStreamReader(ctx, ast.NewStream(ast.PdfDict{"Filter": name}, raw))
	if err != nil {
		return malformed("TIFF", err)
	}
	_, err = io.ReadFull(s, dst)
	_ = s.Close() // the block is read
	if err != nil {
		return malformed("TIFF", fmt.Errorf("a block that ends before its last row: %w", err))
	}
	return nil
}

// unpackBits fills dst with what the PackBits data raw unpacks to (TIFF
// 6.0, section 9; see [unpackedBits]) and returns how many bytes it wrote.
func unpackBits(dst, raw []byte) int {
	n := 0
	for i := 0; i < len(raw) && n < len(dst); {
		code := int(int8(raw[i])) //nolint:gosec // G115: a PackBits header is a signed byte
		i++
		switch {
		case code >= 0:
			k := copy(dst[n:], raw[i:min(i+code+1, len(raw))])
			n += k
			i += k
		case code != -128 && i < len(raw):
			for k := 0; k < 1-code && n < len(dst); k++ {
				dst[n] = raw[i]
				n++
			}
			i++
		}
	}
	return n
}

// fax decodes a CCITT block (TIFF 6.0, sections 10 and 11), a white pixel 0
// as TIFF stores it: compression 2 is one-dimensional rows that each start
// on a byte, 3 is T.4, two-dimensional where bit 0 of its options says so,
// and 4 is T.6.
func (r *blockReader) fax(ctx context.Context, raw []byte, rows, need int) ([]byte, error) {
	p := ccitt.Params{Columns: r.l.bw, Rows: rows, BlackIs1: true, MaxOutput: int64(need)}
	switch r.l.compression {
	case tiffHuffman:
		p.EncodedByteAlign = true
	case tiffFax3:
		p.EndOfLine = true
		if r.l.options&1 != 0 {
			p.K = 1
		}
	default:
		p.K = -1
	}
	out, err := ccitt.Decode(ctx, raw, p)
	if errors.Is(err, ccitt.ErrUnsupported) || errors.Is(err, ccitt.ErrPartial) {
		return nil, fmt.Errorf("%w: a CCITT-compressed TIFF page: %w", ErrUnsupported, err)
	}
	if err != nil {
		return nil, malformed("TIFF", err)
	}
	return out, nil
}

// jpeg decodes a JPEG block (TIFF Technical Note 2) of rows rows: a JPEG
// file, or one whose tables the page's JPEGTables holds. The photometric
// interpretation says whether it stores YCbCr, whatever an Adobe marker in
// it says, and a CMYK block's samples are not inverted, as libtiff reads
// both.
func (r *blockReader) jpeg(ctx context.Context, raw []byte, rows int) error {
	l := r.l
	transform := 0
	if l.photometric == photoYCbCr && !l.planar {
		transform = 1
	}
	need, ok := intconv.Mul(l.bw, rows, r.per)
	if !ok {
		return malformed("TIFF", errors.New("a block past the bytes a file holds"))
	}
	out, comps, w, h, err := dct.Decode(ctx, joinJPEG(l.tables, raw), transform, rows, int64(need))
	switch {
	case errors.Is(err, dct.ErrUnsupported):
		return fmt.Errorf("%w: a JPEG-compressed TIFF page: %w", ErrUnsupported, err)
	case err != nil:
		return malformed("TIFF", err)
	case comps != r.per || w != l.bw || h < rows:
		return malformed("TIFF", fmt.Errorf("a JPEG block of %d by %d pixels of %d samples for %d by %d of %d", w, h, comps, l.bw, rows, r.per))
	}
	r.samples, r.stride = out, w*comps
	return nil
}

// joinJPEG returns the JPEG file of the block raw and the tables tables,
// each a stream of its own from SOI (ITU-T T.81, B.4), without the
// application segments of either. Bytes that are no stream of segments are
// joined as they are, for the decoder to refuse.
func joinJPEG(tables, raw []byte) []byte {
	out := make([]byte, 0, len(tables)+len(raw))
	out = append(out, 0xFF, 0xD8)
	for _, b := range [][]byte{tables, raw} {
		i := 0
		if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xD8 {
			i = 2
		}
		for i+4 <= len(b) && b[i] == 0xFF {
			m := b[i+1]
			if m == 0xFF { // a fill byte
				i++
				continue
			}
			if m == 0xD9 || m == 0xDA { // EOI; SOS
				break
			}
			end := i + 2 + int(binary.BigEndian.Uint16(b[i+2:]))
			if end > len(b) {
				break
			}
			if m < 0xE0 || m > 0xEF {
				out = append(out, b[i:end]...)
			}
			i = end
		}
		if i+1 < len(b) && b[i+1] == 0xD9 {
			continue
		}
		out = append(out, b[i:]...)
	}
	return out
}

// yccTables converts YCbCr samples to RGB by TIFF 6.0, section 21, in
// 16-bit fixed point: each table holds what a sample adds to a colour.
type yccTables struct {
	y, crR, crG, cbG, cbB [256]int64
}

// newYCCTables returns the tables of the luma coefficients of red, green
// and blue and of the reference black and white of Y, Cb and Cr.
func newYCCTables(luma, reference []float64) (*yccTables, error) {
	for i, v := range luma {
		if v <= 0 || v >= 1 {
			return nil, malformed("TIFF", fmt.Errorf("YCbCr coefficients %v", luma))
		}
		if reference[2*i] == reference[2*i+1] {
			return nil, malformed("TIFF", fmt.Errorf("a reference black and white of %v", reference))
		}
	}
	fixed := func(v float64) int64 { return int64(min(max(v, -1024), 1024) * 65536) }
	t := &yccTables{}
	for i := range 256 {
		v := float64(i)
		y := (v - reference[0]) * 255 / (reference[1] - reference[0])
		cb := (v - reference[2]) * 127 / (reference[3] - reference[2])
		cr := (v - reference[4]) * 127 / (reference[5] - reference[4])
		r, b := cr*(2-float64(2*luma[0])), cb*(2-float64(2*luma[2]))
		// Y is the weighted sum of the colours: green is what red and blue
		// leave of it, and equal to Y where both chromas are 0.
		t.y[i], t.crR[i], t.cbB[i] = fixed(y), fixed(r), fixed(b)
		t.crG[i], t.cbG[i] = fixed(-luma[0]*r/luma[1]), fixed(-luma[2]*b/luma[1])
	}
	return t, nil
}

// rgb converts one pixel.
func (t *yccTables) rgb(y, cb, cr uint8) (uint8, uint8, uint8) {
	level := func(v int64) uint8 { return uint8(min(max((v+1<<15)>>16, 0), 255)) } //nolint:gosec // G115: 0 to 255
	l := t.y[y]
	return level(l + t.crR[cr]), level(l + t.crG[cr] + t.cbG[cb]), level(l + t.cbB[cb])
}
