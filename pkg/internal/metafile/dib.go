package metafile

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"

	"github.com/gotenberg/litho/pkg/internal/dib"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// errBitmap reports a device-independent bitmap that does not decode.
var errBitmap = errors.New("bitmap does not decode")

// decodeDIB returns the pixels of d as [dib.Bitmap.Decode] does, and those
// of the JPEG or PNG picture it embeds. Its caller has charged ctx's budget
// for the bitmap's pixels; an embedded picture is charged while it decodes
// and is copied.
func decodeDIB(ctx context.Context, d *dib.Bitmap, alpha bool) (*image.NRGBA, error) {
	data := d.Embedded()
	if data == nil {
		return d.Decode(ctx, alpha)
	}
	cfg, _, err := imagefile.DecodeConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errBitmap, err)
	}
	if cfg.Width != d.Width || cfg.Height != d.Height {
		return nil, fmt.Errorf("%w: an embedded picture of another size than its header", errBitmap)
	}
	img, err := imagefile.Decode(ctx, data)
	if err != nil {
		if limits.Stops(err) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", errBitmap, err)
	}
	defer typeset.ReleaseImage(ctx, img)
	b := img.Bounds()
	if b.Dx() != d.Width || b.Dy() != d.Height {
		return nil, fmt.Errorf("%w: an embedded picture of another size than its header", errBitmap)
	}
	out := image.NewNRGBA(image.Rect(0, 0, d.Width, d.Height))
	for y := range d.Height {
		for x := range d.Width {
			out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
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
	d, err := dib.Parse(bmi, bits, usage)
	if err != nil {
		return nil, err
	}
	mem := limits.BudgetFrom(p.ctx)
	charged, err := mem.ChargePicture(d.Width, d.Height, color.NRGBAModel)
	if err != nil {
		return nil, err
	}
	img, err := decodeDIB(p.ctx, d, ops.alpha)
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
