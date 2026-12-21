package metafile

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"

	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// errBitmap reports a device-independent bitmap that does not decode.
var errBitmap = errors.New("bitmap does not decode")

// The bitmap compressions ([MS-WMF] 2.1.1.7).
const (
	biRGB       = 0
	biRLE8      = 1
	biRLE4      = 2
	biBitfields = 3
	biJPEG      = 4
	biPNG       = 5
)

// dibUsagePalette is the colour usage whose palette holds indexes into a
// logical palette rather than colours ([MS-WMF] 2.1.1.3, DIB_PAL_COLORS).
const dibUsagePalette = 1

// maxPalette is the most colours a bitmap's table holds: 2^8 for the
// deepest paletted bitmap ([MS-WMF] 2.2.2.3).
const maxPalette = 256

// dib is a device-independent bitmap's header ([MS-WMF] 2.2.2.3
// BitmapInfoHeader, 2.2.2.2 BitmapCoreHeader).
type dib struct {
	w, h     int
	topDown  bool
	bpp      int
	compress uint32
	palette  []color.NRGBA
	masks    [4]uint32
	// bits are the pixel data, or the JPEG or PNG file.
	bits []byte
}

// parseDIB reads a bitmap's header and colour table from bmi and its
// pixels from bits; bits nil takes them from the bytes after the table, as
// a WMF stores a bitmap in one piece.
func parseDIB(bmi, bits []byte, usage uint32) (*dib, error) {
	r := &rec{b: bmi}
	size := r.u32(0)
	d := &dib{}
	var off int
	switch {
	case size == 12:
		d.w, d.h = int(r.u16(4)), int(r.u16(6))
		d.bpp = int(r.u16(10))
		off = 12
	case size >= 40 && size <= 124:
		w, h := r.i32(4), r.i32(8)
		d.bpp = int(r.u16(14))
		d.compress = r.u32(16)
		if h < 0 {
			d.topDown = true
			if h == -1<<31 {
				return nil, fmt.Errorf("%w: a height of -2^31", errBitmap)
			}
			h = -h
		}
		d.w, d.h = int(w), int(h)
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
			if usage == dibUsagePalette {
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
		return nil, fmt.Errorf("%w: a header of %d bytes", errBitmap, size)
	}
	if size == 12 && (d.bpp == 1 || d.bpp == 4 || d.bpp == 8) {
		for i := range 1 << d.bpp {
			o := off + i*3
			d.palette = append(d.palette, color.NRGBA{R: r.u8(o + 2), G: r.u8(o + 1), B: r.u8(o), A: 255})
		}
		off += 3 << d.bpp
	}
	if r.bad || d.w <= 0 || d.h <= 0 {
		return nil, fmt.Errorf("%w: a header that does not read", errBitmap)
	}
	switch d.bpp {
	case 1, 4, 8, 16, 24, 32:
	case 0:
		if d.compress != biJPEG && d.compress != biPNG {
			return nil, fmt.Errorf("%w: %d bits a pixel", errBitmap, d.bpp)
		}
	default:
		return nil, fmt.Errorf("%w: %d bits a pixel", errBitmap, d.bpp)
	}
	if bits == nil {
		if off > len(bmi) {
			return nil, fmt.Errorf("%w: its colour table is cut", errBitmap)
		}
		bits = bmi[off:]
	}
	d.bits = bits
	return d, nil
}

// stride returns the bytes of one uncompressed row, rows padded to four
// bytes ([MS-WMF] 2.2.2.9), in 64 bits: a row of a wide bitmap passes a
// 32-bit int before its pixels are checked against the bytes.
func (d *dib) stride() int64 {
	return (int64(d.w)*int64(d.bpp) + 31) / 32 * 4
}

// decode returns the bitmap's pixels, top row first. Its caller has
// charged ctx's budget for them; an embedded JPEG or PNG picture is
// charged while it decodes and is copied.
func (d *dib) decode(ctx context.Context, alpha bool) (*image.NRGBA, error) {
	switch d.compress {
	case biJPEG, biPNG:
		cfg, _, err := imagefile.DecodeConfig(d.bits)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errBitmap, err)
		}
		if cfg.Width != d.w || cfg.Height != d.h {
			return nil, fmt.Errorf("%w: an embedded picture of another size than its header", errBitmap)
		}
		img, err := imagefile.Decode(ctx, d.bits)
		if err != nil {
			if limits.Stops(err) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %w", errBitmap, err)
		}
		defer typeset.ReleaseImage(ctx, img)
		b := img.Bounds()
		if b.Dx() != d.w || b.Dy() != d.h {
			return nil, fmt.Errorf("%w: an embedded picture of another size than its header", errBitmap)
		}
		out := image.NewNRGBA(image.Rect(0, 0, d.w, d.h))
		for y := range d.h {
			for x := range d.w {
				out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return out, nil
	case biRLE8, biRLE4:
		return d.decodeRLE()
	case biRGB, biBitfields:
	default:
		return nil, fmt.Errorf("%w: compression %d", errBitmap, d.compress)
	}
	st64 := d.stride()
	if st64 <= 0 || int64(len(d.bits))/st64 < int64(d.h) {
		return nil, fmt.Errorf("%w: %d rows of %d bytes need more than its %d bytes", errBitmap, d.h, st64, len(d.bits))
	}
	st := int(st64) // fits int: at most len(d.bits), checked above
	out := image.NewNRGBA(image.Rect(0, 0, d.w, d.h))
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
	for y := range d.h {
		row := d.bits[y*st : (y+1)*st]
		oy := d.h - 1 - y
		if d.topDown {
			oy = y
		}
		o := out.Pix[oy*out.Stride:] // fits int: oy < d.h: oy*Stride < len(out.Pix) of the allocated image
		for x := range d.w {
			var c color.NRGBA
			switch d.bpp {
			case 1, 4, 8:
				// By whole bytes of eight pixels: x*bpp passes a 32-bit
				// int on a row of more than 2^28 pixels of 8 bits.
				bit := x % 8 * d.bpp
				v := int(row[x/8*d.bpp+bit/8]>>(8-d.bpp-bit%8)) & (1<<d.bpp - 1)
				c = d.color(v)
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

// unpremultiply returns the straight value of the premultiplied v at
// alpha a.
func unpremultiply(v, a uint8) uint8 {
	return uint8(min(255, (int(v)*255+int(a)/2)/int(a))) //nolint:gosec // at most 255
}

// color returns palette entry v, black past the table.
func (d *dib) color(v int) color.NRGBA {
	if v < len(d.palette) {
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
	shift := 0
	for m&1 == 0 {
		m >>= 1
		v >>= 1
		shift++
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

// decodeRLE decodes a run-length encoded bitmap ([MS-WMF] 3.1.6), bottom
// row first; pixels it does not set are transparent.
func (d *dib) decodeRLE() (*image.NRGBA, error) {
	if (d.compress == biRLE8) != (d.bpp == 8) || (d.compress == biRLE4) != (d.bpp == 4) {
		return nil, fmt.Errorf("%w: run-length coding at %d bits a pixel", errBitmap, d.bpp)
	}
	out := image.NewNRGBA(image.Rect(0, 0, d.w, d.h))
	x, y := 0, 0
	set := func(v int) {
		if x < d.w && y < d.h {
			c := d.color(v)
			o := out.PixOffset(x, d.h-1-y)
			out.Pix[o], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = c.R, c.G, c.B, c.A
		}
		x++
	}
	b := d.bits
	four := d.compress == biRLE4
	for i := 0; i+1 < len(b) && y < d.h; {
		n, v := int(b[i]), b[i+1]
		i += 2
		if n > 0 {
			for k := range n {
				if four {
					if k%2 == 0 {
						set(int(v >> 4))
					} else {
						set(int(v & 0xF))
					}
				} else {
					set(int(v))
				}
			}
			continue
		}
		switch v {
		case 0:
			x, y = 0, y+1
		case 1:
			return out, nil
		case 2:
			if i+1 >= len(b) {
				return out, nil
			}
			x, y = x+int(b[i]), y+int(b[i+1])
			i += 2
		default:
			cnt := int(v)
			nb := cnt
			if four {
				nb = (cnt + 1) / 2
			}
			if i+nb > len(b) {
				return out, nil
			}
			for k := range cnt {
				if four {
					bt := b[i+k/2]
					if k%2 == 0 {
						set(int(bt >> 4))
					} else {
						set(int(bt & 0xF))
					}
				} else {
					set(int(b[i+k]))
				}
			}
			i += nb + nb%2
		}
	}
	return out, nil
}

// pixelOps are what a record changes in a bitmap's pixels: invert inverts
// the colours, for the NOTSRCCOPY raster operation; alpha reads the fourth
// byte of 32-bit pixels as a premultiplied alpha; key, when set, is a
// ColorRef whose pixels draw nothing.
type pixelOps struct {
	invert, alpha bool
	key           *uint32
}

// bitmap decodes the bitmap of a record and encodes the part of it the
// source rectangle src selects (whole when src is nil), its pixels charged
// to the conversion's budget and checked against its picture cap, nil
// when src selects nothing.
func (p *player) bitmap(bmi, bits []byte, usage uint32, src *image.Rectangle, ops pixelOps) (*typeset.ImageSource, error) {
	d, err := parseDIB(bmi, bits, usage)
	if err != nil {
		return nil, err
	}
	mem := limits.BudgetFrom(p.ctx)
	charged, err := mem.ChargePicture(d.w, d.h, color.NRGBAModel)
	if err != nil {
		return nil, err
	}
	img, err := d.decode(p.ctx, ops.alpha)
	if err != nil {
		mem.Release(charged)
		return nil, err
	}
	var sub image.Image = img
	if src != nil {
		r := src.Intersect(img.Bounds())
		if r.Empty() {
			mem.Release(charged)
			return nil, nil
		}
		if r != img.Bounds() {
			s, ok := img.SubImage(r).(*image.NRGBA)
			if ok {
				sub = s
				mem.Release(charged - int64(r.Dx())*int64(r.Dy())*limits.PixelCost(color.NRGBAModel))
			}
		}
	}
	if ops.invert || ops.key != nil {
		s := sub.(*image.NRGBA) //nolint:forcetypeassert // decode and SubImage of an *image.NRGBA return one
		b := s.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := s.Pix[s.PixOffset(b.Min.X, y) : s.PixOffset(b.Max.X-1, y)+4]
			for i := 0; i < len(row); i += 4 {
				if ops.key != nil && uint32(row[i])|uint32(row[i+1])<<8|uint32(row[i+2])<<16 == *ops.key {
					row[i+3] = 0
				}
				if ops.invert {
					row[i], row[i+1], row[i+2] = 255-row[i], 255-row[i+1], 255-row[i+2]
				}
			}
		}
	}
	return typeset.EncodeImage(p.ctx, sub)
}
