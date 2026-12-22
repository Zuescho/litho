package imagefile

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"

	"golang.org/x/image/bmp"

	"github.com/gotenberg/litho/pkg/internal/dib"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// readGIF reads the first image of a GIF file (GIF89a, 20 to 22), composed
// on its logical screen as a viewer shows the first frame: the image at
// its position, the rest of the screen transparent, as browsers leave it
// whatever the background colour index (GIF89a, 18, which makes the
// background a hint). A GIF states no resolution; its colours are sRGB,
// written as DeviceRGB.
func readGIF(ctx context.Context, data []byte, fn func(*Picture) error) error {
	cfg, err := gif.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return malformed("GIF header", err)
	}
	w, h := cfg.Width, cfg.Height
	if err := checkSize(ctx, w, h); err != nil {
		return err
	}
	mem := limits.BudgetFrom(ctx)
	var screen int64
	defer func() { mem.Release(screen) }()
	src, err := decoded(ctx, w, h, color.Palette{}, func() (img image.Image, err error) {
		if img, screen, err = gifImage(mem, data, w, h); err != nil {
			return nil, malformed("GIF", err)
		}
		return img, nil
	}, encodeOptions{})
	if err != nil {
		return err
	}
	return fn(&Picture{Source: src, Width: w, Height: h, Orientation: 1})
}

// gifImage decodes the first image of the GIF data on its screen of w by h
// pixels ([composeGIF]). The frame decodes into a picture of its own
// rectangle, a byte a pixel, which the decoder bounds by the screen; a frame
// smaller than the screen is composed on a screen beside it, indexed or, with
// a full palette, in straight colour. gifImage charges mem for that screen
// once the frame says which, and returns the bytes charged, for the caller to
// release.
func gifImage(mem *limits.Budget, data []byte, w, h int) (image.Image, int64, error) {
	frame, err := gif.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	p, ok := frame.(*image.Paletted)
	if !ok {
		return nil, 0, errors.New("the first frame is not indexed")
	}
	if p.Rect == image.Rect(0, 0, w, h) {
		return p, 0, nil
	}
	var cost int64 = 1
	if gifClear(p.Palette) < 0 && len(p.Palette) == 256 {
		cost = limits.PixelCost(color.NRGBAModel)
	}
	if err := mem.ChargeUnits(int64(w)*int64(h), cost, "decoded pictures"); err != nil {
		return nil, 0, err
	}
	return composeGIF(p, w, h), int64(w) * int64(h) * cost, nil
}

// composeGIF places the frame p on a screen of w by h pixels, the rest of
// it transparent: an indexed picture over p's palette with a transparent
// entry, the frame's own when it has one, else one added; a picture of
// straight colour when the palette is full.
func composeGIF(p *image.Paletted, w, h int) image.Image {
	screen := image.Rect(0, 0, w, h)
	if p.Rect == screen {
		return p
	}
	clear := gifClear(p.Palette)
	palette := p.Palette
	if clear < 0 && len(palette) < 256 {
		palette = append(append(color.Palette{}, palette...), color.NRGBA{})
		clear = len(palette) - 1
	}
	if clear < 0 {
		out := image.NewNRGBA(screen)
		draw.Draw(out, p.Rect.Intersect(screen), p, p.Rect.Min, draw.Src)
		return out
	}
	out := image.NewPaletted(screen, palette)
	for i := range out.Pix {
		out.Pix[i] = byte(clear) //nolint:gosec // G115: clear indexes a palette of at most 256 entries
	}
	r := p.Rect.Intersect(screen)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(out.Pix[out.PixOffset(r.Min.X, y):out.PixOffset(r.Max.X, y)], p.Pix[p.PixOffset(r.Min.X, y):p.PixOffset(r.Max.X, y)])
	}
	return out
}

// gifClear returns the index of palette's first transparent entry, -1 for
// none.
func gifClear(palette color.Palette) int {
	for i, c := range palette {
		if _, _, _, a := c.RGBA(); a == 0 {
			return i
		}
	}
	return -1
}

// bmpInfoOffset is where a BMP's DIB header starts, past its 14-byte file
// header.
const bmpInfoOffset = 14

// readBMPFile reads the picture of a BMP file ([bmpConfig]). Its resolution
// is biXPelsPerMeter and biYPelsPerMeter, which the 12-byte header of OS/2
// 1.x does not hold. Its colours are read as sRGB, written as DeviceRGB; a
// profile a BITMAPV5HEADER links or embeds is not read.
func readBMPFile(ctx context.Context, data []byte, fn func(*Picture) error) error {
	pic, err := readBMP(ctx, data, nil)
	if err != nil {
		return err
	}
	if len(data) >= bmpInfoOffset+dibHeaderBytes && binary.LittleEndian.Uint32(data[bmpInfoOffset:]) >= dibHeaderBytes {
		ppm := func(off int) float64 {
			return float64(int32(binary.LittleEndian.Uint32(data[off:]))) //nolint:gosec // G115: the field is a signed 32-bit LONG
		}
		pic.XDPI, pic.YDPI = Resolution(ppm(bmpInfoOffset+24)*0.0254, ppm(bmpInfoOffset+28)*0.0254)
	}
	return fn(pic)
}

// bmpAlphaMask is where a BITMAPV4HEADER or BITMAPV5HEADER holds
// bV4AlphaMask, past the file header.
const bmpAlphaMask = bmpInfoOffset + 52

// bmpConfig returns the size of the BMP data and the colour model it
// decodes to. golang.org/x/image/bmp reads an uncompressed bitmap of 8, 24
// or 32 bits a pixel under a BITMAPINFOHEADER, BITMAPV4HEADER or
// BITMAPV5HEADER whose pixels follow its header; the bitmap is then nil.
// [dib.Parse] reads any other: 1, 4 and 16 bits a pixel, run-length
// encoding, channel masks, and the headers of OS/2.
func bmpConfig(data []byte) (image.Config, *dib.Bitmap, error) {
	if cfg, err := bmp.DecodeConfig(bytes.NewReader(data)); err == nil {
		return cfg, nil, nil
	}
	if len(data) < bmpInfoOffset+4 {
		return image.Config{}, nil, malformed("BMP header", errors.New("the file ends inside it"))
	}
	var bits []byte
	header := int64(binary.LittleEndian.Uint32(data[bmpInfoOffset:]))
	if at := int64(binary.LittleEndian.Uint32(data[bmpPixelOffset:])); at >= bmpInfoOffset+header && at <= int64(len(data)) {
		bits = data[at:]
	}
	b, err := dib.Parse(data[bmpInfoOffset:], bits, 0)
	if err != nil {
		return image.Config{}, nil, bmpError(err)
	}
	return image.Config{ColorModel: b.Model(), Width: b.Width, Height: b.Height}, b, nil
}

// bmpPixelOffset is where a BMP's file header holds bfOffBits, the offset
// of its pixels.
const bmpPixelOffset = 10

// bmpError wraps err, a [dib.Bitmap]'s, in the error [Read] documents for
// it.
func bmpError(err error) error {
	if errors.Is(err, dib.ErrUnsupported) {
		return fmt.Errorf("%w: BMP: %w", ErrUnsupported, err)
	}
	return malformed("BMP", err)
}

// bmpImage decodes the BMP data, whose header [bmpConfig] read as b.
// golang.org/x/image/bmp reads the fourth byte of a 32-bit pixel as its
// alpha under any BITMAPV4HEADER or BITMAPV5HEADER; where the header's
// alpha mask is 0 the byte is not used, writers leave it 0, and browsers
// draw the picture opaque, as bmpImage returns it.
func bmpImage(ctx context.Context, data []byte, b *dib.Bitmap) (image.Image, error) {
	if b != nil {
		img, err := b.DecodeIndexed(ctx)
		if err != nil {
			return nil, bmpError(err)
		}
		return img, nil
	}
	img, err := bmp.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, malformed("BMP", err)
	}
	p, ok := img.(*image.NRGBA)
	if ok && len(data) >= bmpAlphaMask+4 && binary.LittleEndian.Uint32(data[bmpAlphaMask:]) == 0 {
		for i := 3; i < len(p.Pix); i += 4 {
			p.Pix[i] = 0xFF
		}
	}
	return img, nil
}

// readBMP decodes the BMP data, its alpha, when mask is set, taken from
// mask as an icon's AND mask gives it.
func readBMP(ctx context.Context, data []byte, mask func(image.Image) image.Image) (*Picture, error) {
	cfg, b, err := bmpConfig(data)
	if err != nil {
		return nil, err
	}
	if err := checkSize(ctx, cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	src, err := decoded(ctx, cfg.Width, cfg.Height, cfg.ColorModel, func() (image.Image, error) {
		if mask == nil || b != nil {
			img, err := bmpImage(ctx, data, b)
			if err != nil || mask == nil {
				return img, err
			}
			return mask(img), nil
		}
		img, err := bmp.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, malformed("BMP", err)
		}
		return mask(img), nil
	}, encodeOptions{})
	if err != nil {
		return nil, err
	}
	return &Picture{Source: src, Width: cfg.Width, Height: cfg.Height, Orientation: 1}, nil
}
