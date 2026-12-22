package dib

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
)

// Errors a bitmap fails with.
var (
	// ErrMalformed is returned, wrapped, for a bitmap whose bytes do not
	// read as one.
	ErrMalformed = errors.New("bitmap does not decode")
	// ErrUnsupported is returned, wrapped, for a bitmap of a header, a
	// depth or a compression this package does not read.
	ErrUnsupported = errors.New("unsupported bitmap")
)

// ctxRows is how many rows are decoded between checks of the context.
const ctxRows = 256

// The bitmap compressions ([MS-WMF] 2.1.1.7).
const (
	biRGB       = 0
	biRLE8      = 1
	biRLE4      = 2
	biBitfields = 3
	biJPEG      = 4
	biPNG       = 5
)

// UsagePalette is the colour usage whose palette holds indexes into a
// logical palette rather than colours ([MS-WMF] 2.1.1.3, DIB_PAL_COLORS).
const UsagePalette = 1

// maxPalette is the most colours a bitmap's table holds: 2^8 for the
// deepest paletted bitmap ([MS-WMF] 2.2.2.3).
const maxPalette = 256

// os2HeaderBytes is the size of the bitmap header of OS/2 2.x, which
// holds other fields past its first 40 bytes than a Windows header and
// numbers its compressions past RLE4 otherwise.
const os2HeaderBytes = 64

// Bitmap is a device-independent bitmap's header ([MS-WMF] 2.2.2.3
// BitmapInfoHeader, 2.2.2.2 BitmapCoreHeader), its colour table and its
// pixel data, which it does not copy.
type Bitmap struct {
	// Width and Height are the size in pixels, both positive.
	Width, Height int
	// TopDown reports that the top row is stored first.
	TopDown bool

	bpp      int
	compress uint32
	palette  []color.NRGBA
	masks    [4]uint32
	bits     []byte
}

// fields reads the little-endian fields of a header. A read past its bytes
// returns zero and marks it bad.
type fields struct {
	b   []byte
	bad bool
}

func (f *fields) at(off, n int) []byte {
	if off < 0 || off > len(f.b)-n {
		f.bad = true
		return make([]byte, n)
	}
	return f.b[off:]
}

func (f *fields) u8(off int) uint8   { return f.at(off, 1)[0] }
func (f *fields) u16(off int) uint16 { return binary.LittleEndian.Uint16(f.at(off, 2)) }
func (f *fields) u32(off int) uint32 { return binary.LittleEndian.Uint32(f.at(off, 4)) }
func (f *fields) i32(off int) int32  { return int32(f.u32(off)) } //nolint:gosec // a two's complement field read as signed

// Parse reads a bitmap's header and colour table from bmi and its pixels
// from bits; bits nil takes them from the bytes after the table, as a WMF
// stores a bitmap in one piece. usage is [UsagePalette] for a table of
// palette indexes. The bitmap keeps bmi and bits. It returns an error
// wrapping [ErrMalformed] or [ErrUnsupported].
func Parse(bmi, bits []byte, usage uint32) (*Bitmap, error) {
	r := &fields{b: bmi}
	size := r.u32(0)
	d := &Bitmap{}
	var off int
	switch {
	case size == 12:
		d.Width, d.Height = int(r.u16(4)), int(r.u16(6))
		d.bpp = int(r.u16(10))
		off = 12
	case size >= 40 && size <= 124:
		w, h := r.i32(4), r.i32(8)
		d.bpp = int(r.u16(14))
		d.compress = r.u32(16)
		if size == os2HeaderBytes && d.compress > biRLE4 {
			return nil, fmt.Errorf("%w: compression %d of OS/2", ErrUnsupported, d.compress)
		}
		if h < 0 {
			d.TopDown = true
			if h == -1<<31 {
				return nil, fmt.Errorf("%w: a height of -2^31", ErrMalformed)
			}
			h = -h
		}
		d.Width, d.Height = int(w), int(h)
		used := r.u32(32)
		off = int(size) // fits int: at most 124, checked above
		if d.compress == biBitfields && size == 40 {
			d.masks = [4]uint32{r.u32(40), r.u32(44), r.u32(48), 0}
			off += 12
		} else if size >= 52 {
			d.masks = [4]uint32{r.u32(40), r.u32(44), r.u32(48), 0}
			if size >= 56 {
				d.masks[3] = r.u32(52)
			}
		}
		if used > maxPalette {
			used = maxPalette
		}
		if d.bpp == 1 || d.bpp == 4 || d.bpp == 8 {
			n := 1 << d.bpp
			if used > 0 {
				n = int(used) // fits int: at most maxPalette
			}
			entry := 4
			if usage == UsagePalette {
				entry = 2
			}
			for i := range n {
				o := off + i*entry
				if entry == 2 {
					v := uint8(r.u16(o)) //nolint:gosec // a palette index read as a grey level, its low byte
					d.palette = append(d.palette, color.NRGBA{R: v, G: v, B: v, A: 255})
					continue
				}
				d.palette = append(d.palette, color.NRGBA{R: r.u8(o + 2), G: r.u8(o + 1), B: r.u8(o), A: 255})
			}
			off += n * entry // fits int: n <= maxPalette (256) entries of <= 4 bytes
		}
	default:
		return nil, fmt.Errorf("%w: a header of %d bytes", ErrUnsupported, size)
	}
	if size == 12 && (d.bpp == 1 || d.bpp == 4 || d.bpp == 8) {
		for i := range 1 << d.bpp {
			o := off + i*3
			d.palette = append(d.palette, color.NRGBA{R: r.u8(o + 2), G: r.u8(o + 1), B: r.u8(o), A: 255})
		}
		off += 3 << d.bpp
	}
	if r.bad || d.Width <= 0 || d.Height <= 0 {
		return nil, fmt.Errorf("%w: a header that does not read", ErrMalformed)
	}
	switch d.bpp {
	case 1, 4, 8, 16, 24, 32:
	case 0:
		if d.compress != biJPEG && d.compress != biPNG {
			return nil, fmt.Errorf("%w: %d bits a pixel", ErrMalformed, d.bpp)
		}
	default:
		return nil, fmt.Errorf("%w: %d bits a pixel", ErrUnsupported, d.bpp)
	}
	if bits == nil {
		if off > len(bmi) {
			return nil, fmt.Errorf("%w: its colour table is cut", ErrMalformed)
		}
		bits = bmi[off:]
	}
	d.bits = bits
	return d, nil
}

// Embedded returns the JPEG or PNG file the bitmap holds in place of
// pixels (BI_JPEG and BI_PNG), nil for any other bitmap. The caller decodes
// it: [Bitmap.Decode] refuses it.
func (d *Bitmap) Embedded() []byte {
	if d.compress == biJPEG || d.compress == biPNG {
		return d.bits
	}
	return nil
}

// Model returns the colour model of the picture [Bitmap.DecodeIndexed]
// returns.
func (d *Bitmap) Model() color.Model {
	if d.indexed() {
		return d.fullPalette()
	}
	return color.NRGBAModel
}

// indexed reports pixels that index the colour table.
func (d *Bitmap) indexed() bool { return d.bpp == 1 || d.bpp == 4 || d.bpp == 8 }

// check refuses, before anything is allocated, the coding and the pixel
// data [Bitmap.Decode] cannot read.
func (d *Bitmap) check() error {
	switch d.compress {
	case biRLE8, biRLE4:
		if (d.compress == biRLE8) != (d.bpp == 8) || (d.compress == biRLE4) != (d.bpp == 4) {
			return fmt.Errorf("%w: run-length coding at %d bits a pixel", ErrMalformed, d.bpp)
		}
		return nil
	case biRGB, biBitfields:
	default:
		return fmt.Errorf("%w: compression %d", ErrUnsupported, d.compress)
	}
	if st := d.stride(); st <= 0 || int64(len(d.bits))/st < int64(d.Height) {
		return fmt.Errorf("%w: %d rows of %d bytes need more than its %d bytes", ErrMalformed, d.Height, st, len(d.bits))
	}
	return nil
}

// stride returns the bytes of one uncompressed row, rows padded to four
// bytes ([MS-WMF] 2.2.2.9), in 64 bits: a row of a wide bitmap passes a
// 32-bit int before its pixels are checked against the bytes.
func (d *Bitmap) stride() int64 {
	return (int64(d.Width)*int64(d.bpp) + 31) / 32 * 4
}

// row returns the bytes of row y of an uncompressed bitmap, counted from
// the top of the picture. [Bitmap.check] has checked that they are there.
func (d *Bitmap) row(y int) []byte {
	st := int(d.stride()) // fits int: at most len(d.bits), checked in check
	if !d.TopDown {
		y = d.Height - 1 - y
	}
	return d.bits[y*st : (y+1)*st] // fits int: at most len(d.bits), checked in check
}

// index returns the index pixel x of row holds. It counts whole bytes of
// eight pixels: x*bpp passes a 32-bit int on a row of more than 2^28 pixels
// of 8 bits.
func (d *Bitmap) index(row []byte, x int) uint8 {
	bit := x % 8 * d.bpp
	return row[x/8*d.bpp+bit/8] >> (8 - d.bpp - bit%8) & (1<<d.bpp - 1)
}

// Decode returns the bitmap's pixels, top row first, those a run-length
// encoded bitmap does not set transparent. Its caller has checked the size
// against its pixel cap and charged its budget for the picture. alpha reads
// the fourth byte of a 32-bit pixel as an alpha its colours are multiplied
// by, as a metafile's EMR_ALPHABLEND does; otherwise only a header's alpha
// mask gives an alpha, straight. It returns an error wrapping
// [ErrMalformed] or [ErrUnsupported], or ctx's.
func (d *Bitmap) Decode(ctx context.Context, alpha bool) (*image.NRGBA, error) {
	if err := d.check(); err != nil {
		return nil, err
	}
	out := image.NewNRGBA(image.Rect(0, 0, d.Width, d.Height))
	if d.compress == biRLE8 || d.compress == biRLE4 {
		err := d.runs(ctx, func(x, y int, v uint8) {
			c := d.color(v)
			o := out.PixOffset(x, y)
			out.Pix[o], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = c.R, c.G, c.B, c.A
		})
		if err != nil {
			return nil, err
		}
		return out, nil
	}
	masks := d.masks
	if d.compress != biBitfields || masks[0]|masks[1]|masks[2] == 0 {
		switch d.bpp {
		case 16:
			masks = [4]uint32{0x7C00, 0x03E0, 0x001F, 0}
		case 32:
			masks = [4]uint32{0xFF0000, 0xFF00, 0xFF, 0}
			if alpha {
				masks[3] = 0xFF000000
			}
		}
	}
	for y := range d.Height {
		if y%ctxRows == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		row := d.row(y)
		o := out.Pix[y*out.Stride:] // fits int: y < Height: y*Stride < len(out.Pix) of the allocated image
		for x := range d.Width {
			var c color.NRGBA
			switch d.bpp {
			case 1, 4, 8:
				c = d.color(d.index(row, x))
			case 16:
				c = fromMasks(uint32(row[2*x])|uint32(row[2*x+1])<<8, masks)
			case 24:
				c = color.NRGBA{R: row[3*x+2], G: row[3*x+1], B: row[3*x], A: 255}
			case 32:
				v := uint32(row[4*x]) | uint32(row[4*x+1])<<8 | uint32(row[4*x+2])<<16 | uint32(row[4*x+3])<<24
				c = fromMasks(v, masks)
				if alpha && c.A > 0 && c.A < 255 {
					// An alpha-blended bitmap's colours are premultiplied
					// ([MS-EMF] 2.3.1.1 EMR_ALPHABLEND).
					c.R = unpremultiply(c.R, c.A)
					c.G = unpremultiply(c.G, c.A)
					c.B = unpremultiply(c.B, c.A)
				}
			}
			o[4*x], o[4*x+1], o[4*x+2], o[4*x+3] = c.R, c.G, c.B, c.A
		}
	}
	return out, nil
}

// DecodeIndexed is [Bitmap.Decode] for a picture that keeps its colour
// table: an [*image.Paletted] for a bitmap of indexes, whose palette names
// a colour for every index of the depth, black past the bitmap's own, and
// an [*image.NRGBA] for any other. The pixels a run-length encoded bitmap
// does not set index the table's first colour.
func (d *Bitmap) DecodeIndexed(ctx context.Context) (image.Image, error) {
	if !d.indexed() {
		return d.Decode(ctx, false)
	}
	if err := d.check(); err != nil {
		return nil, err
	}
	out := image.NewPaletted(image.Rect(0, 0, d.Width, d.Height), d.fullPalette())
	if d.compress == biRLE8 || d.compress == biRLE4 {
		if err := d.runs(ctx, func(x, y int, v uint8) { out.Pix[out.PixOffset(x, y)] = v }); err != nil {
			return nil, err
		}
		return out, nil
	}
	for y := range d.Height {
		if y%ctxRows == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		row, o := d.row(y), out.Pix[y*out.Stride:] // fits int: y < Height: y*Stride < len(out.Pix) of the allocated image
		for x := range d.Width {
			o[x] = d.index(row, x)
		}
	}
	return out, nil
}

// fullPalette returns the colour of every index of the bitmap's depth.
func (d *Bitmap) fullPalette() color.Palette {
	p := make(color.Palette, 1<<d.bpp)
	for i := range p {
		p[i] = d.color(uint8(i)) //nolint:gosec // below 1<<bpp, at most maxPalette
	}
	return p
}

// unpremultiply returns the straight value of the premultiplied v at
// alpha a.
func unpremultiply(v, a uint8) uint8 {
	return uint8(min(255, (int(v)*255+int(a)/2)/int(a))) //nolint:gosec // at most 255
}

// color returns palette entry v, black past the table.
func (d *Bitmap) color(v uint8) color.NRGBA {
	if int(v) < len(d.palette) {
		return d.palette[v]
	}
	return color.NRGBA{A: 255}
}

// fromMasks returns the colour v holds under the channel masks, opaque
// when no alpha mask is set.
func fromMasks(v uint32, m [4]uint32) color.NRGBA {
	c := color.NRGBA{R: channel(v, m[0]), G: channel(v, m[1]), B: channel(v, m[2]), A: 255}
	if m[3] != 0 {
		c.A = channel(v, m[3])
	}
	return c
}

// channel returns the bits of v under mask m scaled to 8 bits.
func channel(v, m uint32) uint8 {
	if m == 0 {
		return 0
	}
	for m&1 == 0 {
		m >>= 1
		v >>= 1
	}
	bits := 0
	for mm := m; mm&1 == 1; mm >>= 1 {
		bits++
	}
	x := v & m
	if bits >= 8 {
		return uint8(x >> (bits - 8)) //nolint:gosec // at most 8 bits after the shift
	}
	return uint8(x * 255 / (1<<bits - 1)) //nolint:gosec // at most 255
}

// runs walks the runs of a run-length encoded bitmap ([MS-WMF] 3.1.6),
// stored bottom row first, and hands each pixel they set inside the
// picture to set, its row counted from the top. Data that ends before the
// bitmap does leaves the rest unset. [Bitmap.check] has checked the depth.
func (d *Bitmap) runs(ctx context.Context, set func(x, y int, v uint8)) error {
	x, y := 0, 0
	put := func(v uint8) {
		if x < d.Width {
			set(x, d.Height-1-y, v)
			x++
		}
	}
	b := d.bits
	four := d.compress == biRLE4
	for i, n := 0, 0; i+1 < len(b) && y < d.Height; n++ {
		if n%(ctxRows*ctxRows) == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		count, v := int(b[i]), b[i+1]
		i += 2
		if count > 0 {
			for k := range count {
				switch {
				case !four:
					put(v)
				case k%2 == 0:
					put(v >> 4)
				default:
					put(v & 0xF)
				}
			}
			continue
		}
		switch v {
		case 0:
			x, y = 0, y+1
		case 1:
			return nil
		case 2:
			if i+1 >= len(b) {
				return nil
			}
			x, y = min(x+int(b[i]), d.Width), y+int(b[i+1])
			i += 2
		default:
			held := int(v)
			if four {
				held = (held + 1) / 2
			}
			if i+held > len(b) {
				return nil
			}
			for k := range int(v) {
				switch {
				case !four:
					put(b[i+k])
				case k%2 == 0:
					put(b[i+k/2] >> 4)
				default:
					put(b[i+k/2] & 0xF)
				}
			}
			i += held + held%2
		}
	}
	return nil
}
