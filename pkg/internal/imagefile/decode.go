package imagefile

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"  // registers GIF with image.Decode
	_ "image/jpeg" // registers JPEG with image.Decode
	_ "image/png"  // registers PNG with image.Decode

	_ "golang.org/x/image/bmp"  // registers BMP with image.Decode
	_ "golang.org/x/image/tiff" // registers TIFF with image.Decode
	_ "golang.org/x/image/webp" // registers WebP with image.Decode

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// DecodeConfig returns the colour model and size of the picture data and
// its format's name, as image.DecodeConfig does for the PNG, JPEG, GIF,
// BMP, TIFF and WebP decoders it registers. A BMP those refuse is read by
// [bmpConfig] and a TIFF by [tiffData.layout], and fails with its error. A GIF's
// size is the one its first frame needs ([gifConfig]).
//
// A PNG header whose size image/png refuses as a dimension overflow where
// int is 32 bits returns the size it states and an NRGBA colour model
// ([pngConfig]), so that the caller's pixel cap, which refuses it, speaks
// first on every platform.
func DecodeConfig(data []byte) (image.Config, string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil && Sniff(data) == PNG {
		if c, pastInt, _ := pngConfig(data); pastInt { // its error is image.DecodeConfig's, returned below
			return c, "png", nil
		}
	}
	if err == nil && format == "gif" {
		cfg, err = gifConfig(data)
		return cfg, format, err
	}
	if err != nil && Sniff(data) == BMP {
		cfg, _, err = bmpConfig(data)
		return cfg, "bmp", err
	}
	if err != nil && Sniff(data) == TIFF {
		d, err := firstPage(data)
		if err != nil {
			return image.Config{}, "tiff", err
		}
		return image.Config{ColorModel: d.model, Width: d.w, Height: d.h}, "tiff", nil
	}
	return cfg, format, err
}

// Decode decodes the picture data as image.Decode does, through the
// decoders [DecodeConfig] names, charging ctx's memory budget for it, and
// for what the decoder holds beside it while it decodes, before a byte of
// it is decoded. The picture returned stays charged, by
// the layout of its colour model ([limits.PixelCost]), for the caller to
// give back with typeset.EncodeImage or typeset.ReleaseImage once it drops
// it; on an error nothing stays charged. It returns the budget's refusal
// as it is and a decoder's error as the decoder words it.
//
// A GIF is its first frame on the file's screen ([gifImage]), as a viewer
// shows it.
//
// A TIFF file's first page is decoded through the guard of its blocks
// ([tiffData.blockView]), charged for what its decoder holds: a strip of
// more rows than the page is read as the page's rows, which TIFF 6.0,
// section 8 makes the same image, so that golang.org/x/image/tiff bounds
// what one strip inflates to by the page's pixels; a tile far larger than
// the page is refused.
func Decode(ctx context.Context, data []byte) (image.Image, error) {
	cfg, _, err := DecodeConfig(data)
	if err != nil {
		return nil, err
	}
	mem := limits.BudgetFrom(ctx)
	charged, err := mem.ChargePicture(cfg.Width, cfg.Height, cfg.ColorModel)
	if err != nil {
		return nil, err
	}
	// What the decoder holds beside the picture while it decodes
	// (typeset.DecoderScratch) is charged for that while.
	scratch := typeset.DecoderScratch(data, cfg.Width, cfg.Height, cfg.ColorModel)
	if err := mem.Charge(scratch, "picture decoders"); err != nil {
		mem.Release(charged)
		return nil, err
	}
	img, err := decode(ctx, data, cfg.Width, cfg.Height)
	mem.Release(scratch)
	if err != nil {
		mem.Release(charged)
		return nil, err
	}
	// The charge stays at what the picture's own layout costs, the bytes
	// ReleaseImage gives back: a frame's palette, not the file's, says
	// what a GIF picture holds.
	b := img.Bounds()
	held := int64(b.Dx()) * int64(b.Dy()) * limits.PixelCost(img.ColorModel())
	switch {
	case held < charged:
		mem.Release(charged - held)
	case held > charged:
		if err := mem.Charge(held-charged, "decoded pictures"); err != nil {
			mem.Release(charged)
			return nil, err
		}
	}
	return img, nil
}

// decode is [Decode] without the picture's charge: ctx's budget is charged only
// for the blocks a TIFF file's decoder holds while it decodes
// ([blockBuffer]) and the screen a GIF's first frame is composed on. w and h
// are the size its header states.
func decode(ctx context.Context, data []byte, w, h int) (image.Image, error) {
	mem := limits.BudgetFrom(ctx)
	switch Sniff(data) {
	case TIFF:
	case GIF:
		img, screen, err := gifImage(mem, data, w, h)
		mem.Release(screen)
		return img, err
	case BMP:
		_, b, err := bmpConfig(data)
		if err != nil {
			return nil, err
		}
		return bmpImage(ctx, data, b)
	case WebP:
		return webpImage(data)
	case Unknown, PNG, JPEG, SVG, JPEG2000, ICO:
		img, _, err := image.Decode(bytes.NewReader(data))
		return img, err
	}
	d, err := firstPage(data)
	if err != nil {
		return nil, err
	}
	return d.decode(ctx)
}

// firstPage returns the decoder of the first page of the TIFF file data.
func firstPage(data []byte) (*tiffDecoder, error) {
	t, err := readTIFFHeader(data)
	if err != nil {
		return nil, malformed("TIFF header", err)
	}
	entries, _, err := t.ifd(t.first)
	if err != nil {
		return nil, malformed("TIFF", err)
	}
	w, h := int(t.value(entries, tagImageWidth, 0)), int(t.value(entries, tagImageLength, 0)) // fits int: 32-bit values, checked positive next
	if w <= 0 || h <= 0 {
		return nil, malformed("TIFF", fmt.Errorf("a page of %d by %d pixels", w, h))
	}
	return t.decoder(t.first, entries, w, h)
}
