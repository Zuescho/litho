package ooxml

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"  // registers GIF with image.Decode
	_ "image/jpeg" // registers JPEG with image.Decode
	_ "image/png"  // registers PNG with image.Decode

	_ "golang.org/x/image/bmp"  // registers BMP with image.Decode
	_ "golang.org/x/image/tiff" // registers TIFF with image.Decode

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/metafile"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// minPictureSide is the smallest side a picture takes, in points: the
// layout refuses a picture without a positive size.
const minPictureSide = 1e-3

// PictureFormat names the format of picture data from its signature:
// "png", "jpeg", "gif", "bmp", "tiff", "ico", "jpeg 2000", "svg", "emf",
// "wmf", or "" when unknown.
func PictureFormat(data []byte) string {
	switch imagefile.Sniff(data) {
	case imagefile.ICO:
		return "ico"
	case imagefile.JPEG2000:
		return "jpeg 2000"
	case imagefile.Unknown, imagefile.PNG, imagefile.JPEG, imagefile.GIF, imagefile.WebP, imagefile.BMP, imagefile.TIFF, imagefile.SVG:
	}
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG")):
		return "png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8}):
		return "jpeg"
	case bytes.HasPrefix(data, []byte("GIF8")):
		return "gif"
	case bytes.HasPrefix(data, []byte("BM")):
		return "bmp"
	case bytes.HasPrefix(data, []byte("II*\x00")), bytes.HasPrefix(data, []byte("MM\x00*")):
		return "tiff"
	case len(data) >= 44 && binary.LittleEndian.Uint32(data) == 1 && string(data[40:44]) == " EMF":
		return "emf"
	case bytes.HasPrefix(data, []byte{0xD7, 0xCD, 0xC6, 0x9A}), bytes.HasPrefix(data, []byte{1, 0, 9, 0}), bytes.HasPrefix(data, []byte{2, 0, 9, 0}):
		return "wmf"
	}
	head := bytes.TrimSpace(data[:min(len(data), 1024)])
	head = bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	if bytes.HasPrefix(head, []byte("<?xml")) || bytes.HasPrefix(head, []byte("<svg")) || bytes.Contains(head, []byte("<svg")) {
		return "svg"
	}
	return ""
}

// DecodePicture decodes picture data into a layout picture at its natural
// size (96 pixels an inch for a raster picture, as Word and LibreOffice
// size one without a resolution). JPEG pictures keep their bytes, a PNG
// picture its compressed scanlines where [typeset.PNGImage] writes them as
// they are, other raster pictures are encoded as they decode and keep no
// decoded pixels,
// an ICO file draws its largest image (see [iconPicture]), SVG, EMF
// and WMF draw as vectors with fonts, their drawing added to the
// conversion's collector of picture warnings (see svg.Collect) under the
// part name name. Any other format fails with [ErrUnsupportedPicture].
// The decoded pixels are charged to the conversion's memory budget before
// they are decoded, and a refused charge fails with the budget's error.
//
// A PNG or JPEG picture past the conversion's Limits.MaxImagePixels, or
// whose decoded pixels would not fit Limits.MaxConvertMemoryBytes by
// themselves, is read reduced ([imagefile.ReducedPicture]) at its natural
// size, and note says so for the caller's warning; note is "" otherwise.
// A picture past the pixel cap that cannot be read reduced fails with
// [ErrUnsupportedPicture], the error saying why. Under strict limits
// ([limits.Budget.HoldPictures]) a picture past the pixel cap fails with
// the budget's error, which stops the conversion, and one the budget
// cannot hold is decoded whole, so the budget refuses it.
func DecodePicture(ctx context.Context, data []byte, fonts *text.Fonts, name string) (pic *layout.Picture, note string, err error) {
	switch f := PictureFormat(data); f {
	case "svg":
		doc, err := svg.Parse(ctx, data, svg.Options{Fonts: fonts})
		if err != nil {
			return nil, "", fmt.Errorf("parsing the SVG picture: %w", err)
		}
		svg.Collect(ctx, doc, svg.PictureLabel(name))
		return vectorPicture(doc), "", nil
	case "emf", "wmf":
		mf, err := metafile.Parse(ctx, data, metafile.Options{Fonts: fonts})
		if err != nil {
			return nil, "", fmt.Errorf("drawing the %s picture: %w", metafile.Format(data), err)
		}
		svg.Collect(ctx, mf, metafile.Label(data, name))
		return &layout.Picture{Width: max(mf.Width, minPictureSide), Height: max(mf.Height, minPictureSide), Vector: mf.Draw, Held: &mf.Held}, "", nil
	case "ico":
		pic, err := iconPicture(ctx, data)
		if limits.Stops(err) {
			return nil, "", fmt.Errorf("%s: %w", name, err)
		}
		if errors.Is(err, limits.ErrPictureTooLarge) || errors.Is(err, imagefile.ErrUnsupported) {
			return nil, "", fmt.Errorf("%w: %w", ErrUnsupportedPicture, err)
		}
		return pic, "", err
	case "jpeg 2000":
		// LibreOffice and Chromium draw none.
		return nil, "", fmt.Errorf("%w: JPEG 2000", ErrUnsupportedPicture)
	case "":
		return nil, "", fmt.Errorf("%w: unknown", ErrUnsupportedPicture)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("decoding the picture header: %w", err)
	}
	mem := limits.BudgetFrom(ctx)
	pic = &layout.Picture{Width: float64(cfg.Width) * css.Pt, Height: float64(cfg.Height) * css.Pt}
	err = mem.CheckPicture(cfg.Width, cfg.Height)
	switch {
	case limits.Stops(err):
		// Strict limits: the picture is not read reduced.
		return nil, "", fmt.Errorf("%s: %w", name, err)
	case errors.Is(err, limits.ErrPictureTooLarge):
		src, note, rerr := imagefile.ReducedPicture(ctx, data, true)
		switch {
		case limits.Stops(rerr):
			return nil, "", rerr
		case rerr != nil:
			return nil, "", fmt.Errorf("%w: %w: %w", ErrUnsupportedPicture, err, rerr)
		}
		pic.Source = src
		return pic, note, nil
	case err != nil:
		return nil, "", err
	}
	if format == "jpeg" && (cfg.ColorModel == color.GrayModel || cfg.ColorModel == color.YCbCrModel || cfg.ColorModel == color.CMYKModel) {
		src, err := typeset.JPEGImage(ctx, data)
		if err != nil {
			return nil, "", fmt.Errorf("reading the JPEG picture: %w", err)
		}
		pic.Source = src
		return pic, "", nil
	}
	if format == "png" {
		src, ok, err := typeset.PNGImage(ctx, data, nil)
		if err != nil {
			return nil, "", fmt.Errorf("reading the PNG picture: %w", err)
		}
		if ok {
			pic.Source = src
			return pic, "", nil
		}
	}
	if !imagefile.DecodeFits(ctx, data, cfg) {
		// A picture the budget cannot hold decoded is read reduced; one
		// that cannot be is decoded as before, and the budget refuses it.
		src, note, rerr := imagefile.ReducedPicture(ctx, data, false)
		if !errors.Is(rerr, imagefile.ErrUnreducible) {
			if rerr != nil {
				return nil, "", fmt.Errorf("reading the %s picture reduced: %w", format, rerr)
			}
			pic.Source = src
			return pic, note, nil
		}
	}
	img, err := imagefile.Decode(ctx, data)
	if err != nil {
		if limits.Stops(err) {
			return nil, "", err
		}
		return nil, "", fmt.Errorf("decoding the %s picture: %w", format, err)
	}
	src, err := typeset.EncodeImage(ctx, img)
	if err != nil {
		return nil, "", fmt.Errorf("encoding the %s picture: %w", format, err)
	}
	pic.Source = src
	return pic, "", nil
}

// iconPicture returns the picture an ICO file draws: the largest image of
// its directory, as Chromium draws an icon, at 96 pixels an inch, since an
// icon states no resolution. The image is read by imagefile.Read, checked
// against the pixel cap of ctx's memory budget before it is decoded and
// charged to that budget while it decodes. Its samples are written as for
// PDF 1.4, which every output version reads: 8 bits a sample, a colour
// profile of a major version past 2 left out. It fails with Read's
// errors.
func iconPicture(ctx context.Context, data []byte) (*layout.Picture, error) {
	var pic *layout.Picture
	_, err := imagefile.Read(ctx, data, imagefile.ICO, imagefile.Options{PDF14: true}, func(p *imagefile.Picture) error {
		pic = &layout.Picture{Width: float64(p.Width) * css.Pt, Height: float64(p.Height) * css.Pt, Source: p.Source}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pic, nil
}

// vectorPicture returns the layout picture of an SVG drawing at its
// natural size, 300 by 150 pixels when it has none (CSS Images 3, 4.3).
func vectorPicture(doc *svg.Document) *layout.Picture {
	s := doc.Size()
	w, h := 300*css.Pt, 150*css.Pt
	switch {
	case s.HasWidth && s.HasHeight:
		w, h = s.Width, s.Height
	case s.HasWidth && s.Ratio > 0:
		w = s.Width
		h = w / s.Ratio
	case s.HasHeight && s.Ratio > 0:
		h = s.Height
		w = h * s.Ratio
	case s.Ratio > 0:
		h = w / s.Ratio
	}
	return &layout.Picture{Width: max(w, minPictureSide), Height: max(h, minPictureSide), Vector: doc.Draw}
}

// Cropped returns pic with the fractions crop (indexed by css.Side) cut off
// its sides, as a vector picture that draws the whole picture scaled past
// its box through a clip (ECMA-376 Part 1, 20.1.8.55). pic is returned
// as it is when crop cuts nothing or leaves nothing.
func Cropped(pic *layout.Picture, crop [4]float64) *layout.Picture {
	if crop == [4]float64{} || pic == nil {
		return pic
	}
	fw := 1 - crop[css.Left] - crop[css.Right]
	fh := 1 - crop[css.Top] - crop[css.Bottom]
	if fw <= 0.001 || fh <= 0.001 {
		return pic
	}
	inner := *pic
	out := &layout.Picture{Width: max(pic.Width*fw, minPictureSide), Height: max(pic.Height*fh, minPictureSide)}
	out.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		full := typeset.Rect{
			X: r.X - crop[css.Left]*r.Width/fw, Y: r.Y - crop[css.Top]*r.Height/fh,
			Width: r.Width / fw, Height: r.Height / fh,
		}
		var content []typeset.Fragment
		if inner.Vector != nil {
			content = inner.Vector(ctx, full)
		} else if inner.Source != nil {
			content = []typeset.Fragment{&typeset.Image{Rect: full, Source: inner.Source}}
		}
		return []typeset.Fragment{&typeset.Group{Clip: RectPath(r), Content: content}}
	}
	return out
}

// RectPath returns the closed path of the rectangle r.
func RectPath(r typeset.Rect) *typeset.Path {
	return &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: r.X, Y: r.Y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X + r.Width, Y: r.Y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X + r.Width, Y: r.Y + r.Height}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X, Y: r.Y + r.Height}}},
		{Kind: typeset.ClosePath},
	}}
}
