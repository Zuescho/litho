package imagefile

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"

	"github.com/gotenberg/litho/pkg/internal/filter/dct"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// ErrUnreducible is returned, wrapped in the reason, for a picture that
// cannot be read reduced: a format that is neither read by rows nor scaled
// by its decoder, or a variant of one.
var ErrUnreducible = errors.New("picture cannot be read reduced")

// maxDeflateRatio is the most bytes one byte of a zlib stream inflates to:
// a deflate block codes a 258-byte match in as little as two bits (RFC
// 1951, 3.2.5), which zlib's documentation states as a ratio of 1032 to 1.
// A PNG whose IDAT data could not inflate to the rows its header states is
// refused before a row is allocated by the width it declares. Anti-DoS
// guard, not spec-mandated.
const maxDeflateRatio = 1032

// reduceRowsPerCheck is how many source rows a reduced read takes between
// two checks of its context: a row of a picture past the pixel cap holds
// tens of thousands of samples.
const reduceRowsPerCheck = 64

// Reduction is how a picture was read reduced: its size in the file and
// the size it was read at.
type Reduction struct {
	Width, Height               int
	ReducedWidth, ReducedHeight int
}

// Reduced reports whether the picture was read reduced.
func (r Reduction) Reduced() bool {
	return r.ReducedWidth > 0
}

// String says what the reduction did, as a converter's warning words it.
func (r Reduction) String() string {
	return fmt.Sprintf("a picture of %d by %d pixels is drawn at %d by %d pixels", r.Width, r.Height, r.ReducedWidth, r.ReducedHeight)
}

// reducedFactor returns the smallest k for which a w by h picture
// averaged over k by k boxes, ceil(w / k) by ceil(h / k), holds at most
// target pixels. One factor on both sides keeps the picture's shape.
func reducedFactor(w, h int, target int64) int {
	k := 1
	if n := int64(w) * int64(h); n > target {
		// No k under the square root of n / target fits: a box grid holds
		// at least n / k^2 pixels.
		k = max(int(math.Sqrt(float64(n)/float64(target))), 1) // fits int: at most the square root of 2^62
	}
	for int64(ceilDiv(w, k))*int64(ceilDiv(h, k)) > target {
		k++
	}
	return k
}

// ceilDiv returns a/b rounded up, for a >= 0 and b > 0. It forms no a+b,
// which passes int for a width near 2^31 where int is 32 bits.
func ceilDiv(a, b int) int {
	q := a / b
	if a%b != 0 {
		q++
	}
	return q
}

// DecodeFits reports whether ctx's memory budget lets the picture data, of
// header cfg, be decoded whole: its pixels at the cost of their colour
// model and what the decoder holds beside them
// ([typeset.DecoderScratch]) fit the budget by themselves
// ([limits.Budget.PictureDecodeFits]). A picture that does not is read
// reduced ([Reduce]); the answer depends on the file and the limits alone.
func DecodeFits(ctx context.Context, data []byte, cfg image.Config) bool {
	px := int64(cfg.Width) * int64(cfg.Height)
	cost := limits.PixelCost(cfg.ColorModel)
	if cfg.Width <= 0 || cfg.Height <= 0 || px > math.MaxInt64/cost {
		return true // the decoder refuses it with its own error
	}
	scratch := typeset.DecoderScratch(data, cfg.Width, cfg.Height, cfg.ColorModel)
	return scratch <= math.MaxInt64-px*cost && limits.BudgetFrom(ctx).PictureDecodeFits(px*cost+scratch)
}

// Reduce reads the PNG or JPEG file data reduced ([ReadReduced]) and
// writes it losslessly as [typeset.EncodeImage] does, which gives back
// what the reduced picture was charged. It fails as ReadReduced and
// EncodeImage do.
func Reduce(ctx context.Context, data []byte) (*typeset.ImageSource, Reduction, error) {
	img, red, _, err := ReadReduced(ctx, data)
	if err != nil {
		return nil, Reduction{}, err
	}
	src, err := typeset.EncodeImage(ctx, img)
	if err != nil {
		return nil, Reduction{}, err
	}
	return src, red, nil
}

// ReducedPicture reads the PNG or JPEG file data reduced, as [Reduce]
// does, for a converter that would otherwise leave it out: pastCap for a
// picture past the pixel cap of ctx's budget, else one whose decode does
// not fit the budget ([DecodeFits]). It returns the picture and the
// warning that reports it, which names both sizes and the limit, or
// Reduce's error.
func ReducedPicture(ctx context.Context, data []byte, pastCap bool) (*typeset.ImageSource, string, error) {
	src, red, err := Reduce(ctx, data)
	if err != nil {
		return nil, "", err
	}
	return src, red.Note(ctx, pastCap), nil
}

// Note words the reduction as a converter's warning: both sizes, and the
// limit of ctx's budget the picture passed, the pixel cap for pastCap,
// else the memory budget.
func (r Reduction) Note(ctx context.Context, pastCap bool) string {
	l := limits.BudgetFrom(ctx).Limits()
	if pastCap {
		return fmt.Sprintf("%s, past the limit of %d pixels", r, l.MaxImagePixels)
	}
	return fmt.Sprintf("%s, its decoded pixels past the memory budget of %d bytes", r, l.MaxConvertMemoryBytes)
}

// ReadReduced reads the picture of the PNG or JPEG file data averaged over
// k by k boxes of pixels, k the smallest factor that leaves at most the
// pixels ctx's budget lets a reduced picture keep
// ([limits.Budget.ReducedPicturePixels]): a function of the picture's size
// and the limits alone. The picture is never decoded whole:
//
//   - a PNG that is not interlaced is read row by row, the rows of one band
//     of boxes at a time, each pixel weighted by its alpha (PNG 3rd edition,
//     12.8: colours are not premultiplied), every colour type and depth,
//     its tRNS chunk applied; samples are read at 8 bits;
//   - a JPEG, baseline or progressive Huffman-coded, is read from the DC
//     term of each block, the mean of its 8 by 8 pixels ([dct.DecodeDC]),
//     then averaged further when an eighth is still too large; an Adobe
//     CMYK file's inverted samples are inverted back.
//
// It returns a [*image.Gray] for a grey picture without transparency, an
// [*image.CMYK] for a CMYK JPEG, an [*image.NRGBA] otherwise, charged to
// ctx's budget at the cost of its colour model before it is allocated, the
// charge returned for the caller to give back once it drops the picture,
// as [typeset.EncodeImage] does. What the read holds beside it, rows or DC
// planes, is charged while it lives.
//
// It fails with an error wrapping [ErrUnreducible] for an interlaced PNG,
// a JPEG of a coding the DC decode lacks, any other format, or a picture
// whose rows or planes alone would not fit the budget; [ErrMalformed] for
// bytes that do not read, IDAT data that could not inflate to the rows the
// header states ([maxDeflateRatio]), or a JPEG frame that declares more
// blocks than its data codes; the budget's refusal; and ctx's error.
// Under [limits.Budget.HoldPictures] it reads nothing and fails with the
// budget's refusal, or an error wrapping [limits.ErrPictureLimit].
func ReadReduced(ctx context.Context, data []byte) (image.Image, Reduction, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, Reduction{}, 0, err
	}
	if mem := limits.BudgetFrom(ctx); mem.HoldsPictures() {
		if err := mem.Err(); err != nil {
			return nil, Reduction{}, 0, err
		}
		return nil, Reduction{}, 0, fmt.Errorf("%w: a picture is not read reduced", limits.ErrPictureLimit)
	}
	f := Sniff(data)
	if f == PNG {
		return reducePNG(ctx, data)
	}
	if f == JPEG {
		return reduceJPEG(ctx, data)
	}
	return nil, Reduction{}, 0, fmt.Errorf("%w: a %s picture is neither read by rows nor scaled by its decoder", ErrUnreducible, f)
}

// pngLayout is what [readPNGLayout] reads of a PNG file to read its rows.
type pngLayout struct {
	width, height    int
	depth, colorType int
	channels         int
	palette, trns    []byte
	idat             [][]byte
	compressed       int64
}

// readPNGLayout walks the chunks of the PNG file data (PNG 3rd edition, 5.3
// and 5.6) to its IEND, each CRC checked as image/png checks it.
func readPNGLayout(data []byte) (pngLayout, error) {
	var f pngLayout
	n := int64(len(data))
	header := false
	for i := int64(8); ; {
		if i+12 > n {
			return f, fmt.Errorf("%w: PNG: no IEND chunk", ErrMalformed)
		}
		length := int64(binary.BigEndian.Uint32(data[i:]))
		if i+12+length > n {
			return f, fmt.Errorf("%w: PNG: a chunk of %d bytes past the end", ErrMalformed, length)
		}
		typ := string(data[i+4 : i+8])
		body := data[i+8 : i+8+length]
		if crc32.ChecksumIEEE(data[i+4:i+8+length]) != binary.BigEndian.Uint32(data[i+8+length:]) {
			return f, fmt.Errorf("%w: PNG: chunk %q fails its CRC", ErrMalformed, typ)
		}
		i += 12 + length
		if !header && typ != "IHDR" {
			return f, fmt.Errorf("%w: PNG: chunk %q before IHDR", ErrMalformed, typ)
		}
		switch typ {
		case "IHDR":
			if header || length != 13 {
				return f, fmt.Errorf("%w: PNG: IHDR", ErrMalformed)
			}
			header = true
			w, h := int32(binary.BigEndian.Uint32(body)), int32(binary.BigEndian.Uint32(body[4:])) //nolint:gosec // G115: a 31-bit field (PNG 3rd edition, 11.2.1); a larger value reads negative and is refused
			if w <= 0 || h <= 0 || body[10] != 0 || body[11] != 0 || body[12] > 1 {
				return f, fmt.Errorf("%w: PNG: IHDR", ErrMalformed)
			}
			if body[12] == 1 {
				return f, fmt.Errorf("%w: an interlaced PNG cannot be read by rows", ErrUnreducible)
			}
			f.width, f.height, f.depth, f.colorType = int(w), int(h), int(body[8]), int(body[9])
			ok := false
			switch f.colorType {
			case 0:
				f.channels, ok = 1, f.depth == 1 || f.depth == 2 || f.depth == 4 || f.depth == 8 || f.depth == 16
			case 2:
				f.channels, ok = 3, f.depth == 8 || f.depth == 16
			case 3:
				f.channels, ok = 1, f.depth == 1 || f.depth == 2 || f.depth == 4 || f.depth == 8
			case 4:
				f.channels, ok = 2, f.depth == 8 || f.depth == 16
			case 6:
				f.channels, ok = 4, f.depth == 8 || f.depth == 16
			}
			if !ok {
				return f, fmt.Errorf("%w: PNG: colour type %d at %d bits", ErrMalformed, f.colorType, f.depth)
			}
		case "PLTE":
			f.palette = body
		case "tRNS":
			f.trns = body
		case "IDAT":
			f.idat = append(f.idat, body)
			f.compressed += length
		case "IEND":
			if len(f.idat) == 0 || f.colorType == 3 && len(f.palette) < 3 {
				return f, fmt.Errorf("%w: PNG: no image data", ErrMalformed)
			}
			return f, nil
		}
	}
}

// reducePNG is the reduced reading of a PNG file.
func reducePNG(ctx context.Context, data []byte) (image.Image, Reduction, int64, error) {
	f, err := readPNGLayout(data)
	if err != nil {
		return nil, Reduction{}, 0, err
	}
	bitsPerPixel := int64(f.channels * f.depth) // fits int: channels <= 4, depth <= 16
	stride := (int64(f.width)*bitsPerPixel + 7) / 8
	// Each row is a filter byte and stride bytes of the inflated stream,
	// which holds at most maxDeflateRatio bytes for each compressed one.
	if stride+1 > f.compressed*maxDeflateRatio/int64(f.height) {
		return nil, Reduction{}, 0, fmt.Errorf("%w: PNG: %d bytes of image data cannot hold %d rows of %d bytes", ErrMalformed, f.compressed, f.height, stride+1)
	}
	mem := limits.BudgetFrom(ctx)
	k := reducedFactor(f.width, f.height, mem.ReducedPicturePixels())
	rw, rh := ceilDiv(f.width, k), ceilDiv(f.height, k)
	gray := f.colorType == 0 && f.trns == nil
	model, sumsPerBox := color.NRGBAModel, int64(4)
	if gray {
		model, sumsPerBox = color.GrayModel, 1
	}
	// Two rows for the filters and a sum a box and a channel for one band.
	held := 2*stride + 8*sumsPerBox*int64(rw)
	if stride > math.MaxInt/4 || !mem.PictureDecodeFits(held+int64(rw)*int64(rh)*limits.PixelCost(model)) {
		return nil, Reduction{}, 0, fmt.Errorf("%w: a PNG of %d by %d pixels holds rows of %d bytes", ErrUnreducible, f.width, f.height, stride)
	}
	if err := mem.Charge(held, "picture decoders"); err != nil {
		return nil, Reduction{}, 0, err
	}
	defer mem.Release(held)
	charged := int64(rw) * int64(rh) * limits.PixelCost(model)
	if err := mem.ChargeUnits(int64(rw)*int64(rh), limits.PixelCost(model), "decoded pictures"); err != nil {
		return nil, Reduction{}, 0, err
	}
	px := newPNGPixels(f)
	sums := make([]uint64, int64(rw)*sumsPerBox)
	var out image.Image
	var put func(ry int)
	if gray {
		g := image.NewGray(image.Rect(0, 0, rw, rh))
		out = g
		put = func(ry int) {
			n := uint64(min(k, f.height-ry*k)) //nolint:gosec // ry < ceil(height / k): 1 to k rows (fits int: ry = y/k, so ry*k <= y < f.height)
			for rx := range rw {
				cn := uint64(min(k, f.width-rx*k)) * n                //nolint:gosec // rx < ceil(width / k): 1 to k columns
				g.Pix[ry*g.Stride+rx] = uint8((sums[rx] + cn/2) / cn) //nolint:gosec // a mean of 8-bit samples
				sums[rx] = 0
			}
		}
	} else {
		c := image.NewNRGBA(image.Rect(0, 0, rw, rh))
		out = c
		put = func(ry int) {
			n := uint64(min(k, f.height-ry*k)) //nolint:gosec // as above (fits int: ry = y/k, so ry*k <= y < f.height)
			for rx := range rw {
				cn := uint64(min(k, f.width-rx*k)) * n                    //nolint:gosec // as above
				putNRGBA(c.Pix[ry*c.Stride+4*rx:], sums[4*rx:4*rx+4], cn) // fits int: ry < rh, inside c.Pix
				clear(sums[4*rx : 4*rx+4])
			}
		}
	}
	bpp := max(int(bitsPerPixel/8), 1) // fits int: at most 4 channels of 16 bits
	z := io.MultiReader(chunkReaders(f.idat)...)
	err = typeset.UnfilterPNG(z, f.height, int(stride), bpp, func(y int, row []byte) error { // fits int: at most MaxInt / 4, checked above
		if y%reduceRowsPerCheck == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if gray {
			px.addGray(sums, row, k)
		} else {
			px.addNRGBA(sums, row, k)
		}
		if (y+1)%k == 0 || y+1 == f.height {
			put(y / k)
		}
		return nil
	})
	if err != nil {
		mem.Release(charged)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, Reduction{}, 0, ctxErr
		}
		return nil, Reduction{}, 0, malformed("PNG", err)
	}
	return out, Reduction{Width: f.width, Height: f.height, ReducedWidth: rw, ReducedHeight: rh}, charged, nil
}

// chunkReaders returns a reader of each chunk.
func chunkReaders(chunks [][]byte) []io.Reader {
	rs := make([]io.Reader, len(chunks))
	for i, c := range chunks {
		rs[i] = bytes.NewReader(c)
	}
	return rs
}

// putNRGBA writes the mean of a box of cn pixels, sums its colours
// weighted by alpha and its alpha, as one straight colour at the start of
// pix.
func putNRGBA(pix []byte, sums []uint64, cn uint64) {
	a := sums[3]
	if a == 0 {
		pix[0], pix[1], pix[2], pix[3] = 0, 0, 0, 0
		return
	}
	for i := range 3 {
		pix[i] = uint8((sums[i] + a/2) / a) //nolint:gosec // a mean of 8-bit samples
	}
	pix[3] = uint8((a + cn/2) / cn) //nolint:gosec // a mean of 8-bit samples
}

// pngPixels reads the pixels of a PNG's unfiltered rows at 8 bits, as
// image/png decodes them: lower depths scaled to the full range, 16-bit
// samples rounded, palette indices past the palette opaque black, the tRNS
// chunk applied (PNG 3rd edition, 11.3.2.1).
type pngPixels struct {
	f        pngLayout
	maxValue int
	// key is the tRNS chunk's grey or RGB sample, at the picture's depth,
	// valid when hasKey.
	key    [3]int
	hasKey bool
}

func newPNGPixels(f pngLayout) *pngPixels {
	p := &pngPixels{f: f, maxValue: 1<<f.depth - 1}
	switch {
	case f.colorType == 0 && len(f.trns) >= 2:
		p.key[0], p.hasKey = int(binary.BigEndian.Uint16(f.trns)), true
	case f.colorType == 2 && len(f.trns) >= 6:
		for i := range 3 {
			p.key[i] = int(binary.BigEndian.Uint16(f.trns[2*i:]))
		}
		p.hasKey = true
	}
	return p
}

// sample returns the raw sample c of pixel x of row, at the picture's
// depth.
func (p *pngPixels) sample(row []byte, x, c int) int {
	i := x*p.f.channels + c // fits int: x*channels < stride <= MaxInt/4 (channels > 1 only at 8/16 bits)
	switch p.f.depth {
	case 8:
		return int(row[i])
	case 16:
		return int(binary.BigEndian.Uint16(row[2*i:]))
	}
	// By whole bytes of eight samples: i*depth passes a 32-bit int on a
	// row of more than 2^29 samples of 4 bits.
	bit := i % 8 * p.f.depth
	return int(row[i/8*p.f.depth+bit/8]>>(8-p.f.depth-bit%8)) & p.maxValue
}

// to8 returns a raw sample at 8 bits.
func (p *pngPixels) to8(v int) uint64 {
	if p.f.depth == 16 {
		return uint64((v*255 + 32767) / 65535) //nolint:gosec // a 16-bit sample scaled to 8 bits
	}
	return uint64(v * 255 / p.maxValue) //nolint:gosec // a sample of at most 8 bits scaled to 8 bits
}

// addGray adds the grey samples of row to sums, one entry a box of k
// columns.
func (p *pngPixels) addGray(sums []uint64, row []byte, k int) {
	for x := range p.f.width {
		sums[x/k] += p.to8(p.sample(row, x, 0))
	}
}

// addNRGBA adds the pixels of row to sums, four entries a box of k
// columns: red, green and blue weighted by alpha, and alpha.
func (p *pngPixels) addNRGBA(sums []uint64, row []byte, k int) {
	for x := range p.f.width {
		var r, g, b, a uint64
		switch p.f.colorType {
		case 0:
			v := p.sample(row, x, 0)
			r, a = p.to8(v), 255
			if p.hasKey && v == p.key[0] {
				a = 0
			}
			g, b = r, r
		case 2:
			v0, v1, v2 := p.sample(row, x, 0), p.sample(row, x, 1), p.sample(row, x, 2)
			r, g, b, a = p.to8(v0), p.to8(v1), p.to8(v2), 255
			if p.hasKey && v0 == p.key[0] && v1 == p.key[1] && v2 == p.key[2] {
				a = 0
			}
		case 3:
			i := p.sample(row, x, 0)
			a = 255
			if 3*i+2 < len(p.f.palette) {
				r, g, b = uint64(p.f.palette[3*i]), uint64(p.f.palette[3*i+1]), uint64(p.f.palette[3*i+2])
			}
			if i < len(p.f.trns) {
				a = uint64(p.f.trns[i])
			}
		case 4:
			r, a = p.to8(p.sample(row, x, 0)), p.to8(p.sample(row, x, 1))
			g, b = r, r
		default:
			r, g, b, a = p.to8(p.sample(row, x, 0)), p.to8(p.sample(row, x, 1)), p.to8(p.sample(row, x, 2)), p.to8(p.sample(row, x, 3))
		}
		s := sums[4*(x/k):]
		s[0] += r * a
		s[1] += g * a
		s[2] += b * a
		s[3] += a
	}
}

// reduceJPEG is the reduced reading of a JPEG file.
func reduceJPEG(ctx context.Context, data []byte) (image.Image, Reduction, int64, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, Reduction{}, 0, malformed("JPEG header", err)
	}
	comps := 3
	switch cfg.ColorModel {
	case color.GrayModel:
		comps = 1
	case color.CMYKModel:
		comps = 4
	}
	n := int64(comps)
	mem := limits.BudgetFrom(ctx)
	// The DC decode holds two bytes of coefficient and one of plane for
	// each block of each component, a component sampled up to four times
	// over padding its side by at most three blocks, then the eighth.
	dw, dh := int64(ceilDiv(cfg.Width, 8)), int64(ceilDiv(cfg.Height, 8))
	held := 3*n*(dw+3)*(dh+3) + n*dw*dh
	if !mem.PictureDecodeFits(held) {
		return nil, Reduction{}, 0, fmt.Errorf("%w: a JPEG of %d by %d pixels holds %d bytes read at an eighth", ErrUnreducible, cfg.Width, cfg.Height, held)
	}
	if err := mem.Charge(held, "picture decoders"); err != nil {
		return nil, Reduction{}, 0, err
	}
	defer mem.Release(held)
	dc, err := dct.DecodeDC(ctx, data, -1, limits.ScaleImageCap(mem.Limits(), dct.DefaultMaxSamples))
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return nil, Reduction{}, 0, ctx.Err()
	case errors.Is(err, dct.ErrUnsupported):
		return nil, Reduction{}, 0, fmt.Errorf("%w: %w", ErrUnreducible, err)
	default:
		return nil, Reduction{}, 0, malformed("JPEG", err)
	}
	if dc.Components != comps || dc.FullWidth != cfg.Width || dc.FullHeight != cfg.Height {
		return nil, Reduction{}, 0, fmt.Errorf("%w: JPEG: a frame of %d components of %d by %d pixels under a header of %d by %d", ErrMalformed, dc.Components, dc.FullWidth, dc.FullHeight, cfg.Width, cfg.Height)
	}
	k := reducedFactor(dc.Width, dc.Height, mem.ReducedPicturePixels())
	rw, rh := ceilDiv(dc.Width, k), ceilDiv(dc.Height, k)
	model := color.NRGBAModel
	switch n {
	case 1:
		model = color.GrayModel
	case 4:
		model = color.CMYKModel
	}
	charged := int64(rw) * int64(rh) * limits.PixelCost(model)
	if err := mem.ChargeUnits(int64(rw)*int64(rh), limits.PixelCost(model), "decoded pictures"); err != nil {
		return nil, Reduction{}, 0, err
	}
	if n == 4 && dc.Adobe {
		for i, v := range dc.Samples {
			dc.Samples[i] = 255 - v
		}
	}
	reduced := boxReduce(dc.Samples, comps, dc.Width, dc.Height, k)
	var out image.Image
	switch n {
	case 1:
		out = &image.Gray{Pix: reduced, Stride: rw, Rect: image.Rect(0, 0, rw, rh)}
	case 4:
		out = &image.CMYK{Pix: reduced, Stride: 4 * rw, Rect: image.Rect(0, 0, rw, rh)}
	default:
		c := image.NewNRGBA(image.Rect(0, 0, rw, rh))
		for i := range rw * rh {
			copy(c.Pix[4*i:4*i+3], reduced[3*i:3*i+3])
			c.Pix[4*i+3] = 0xFF
		}
		out = c
	}
	return out, Reduction{Width: cfg.Width, Height: cfg.Height, ReducedWidth: rw, ReducedHeight: rh}, charged, nil
}

// boxReduce averages samples, n a pixel in rows of w by h, over k by k
// boxes; k of 1 returns samples as they are.
func boxReduce(samples []byte, n, w, h, k int) []byte {
	if k == 1 {
		return samples
	}
	rw, rh := ceilDiv(w, k), ceilDiv(h, k)
	out := make([]byte, rw*rh*n) // fits int: <= 8192*8192*4: DC plane of a JPEG of <= 65535 px a side
	sums := make([]uint64, rw*n) // fits int: <= 8192*4: DC plane of a JPEG of <= 65535 px a side
	for y := range h {
		row := samples[y*w*n : (y+1)*w*n] // fits int: y < h: <= 8192*8192*4, DC plane of a JPEG of <= 65535 px a side
		for x := range w {
			for c := range n {
				sums[(x/k)*n+c] += uint64(row[x*n+c])
			}
		}
		if (y+1)%k != 0 && y+1 != h {
			continue
		}
		ry := y / k
		bh := uint64(min(k, h-ry*k)) //nolint:gosec // 1 to k rows (fits int: ry = y/k, so ry*k <= y < h)
		for rx := range rw {
			cn := uint64(min(k, w-rx*k)) * bh //nolint:gosec // 1 to k columns
			for c := range n {
				out[(ry*rw+rx)*n+c] = uint8((sums[rx*n+c] + cn/2) / cn) //nolint:gosec // a mean of bytes
				sums[rx*n+c] = 0
			}
		}
	}
	return out
}
