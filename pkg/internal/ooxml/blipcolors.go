package ooxml

import (
	"context"
	"image"
	imgcolor "image/color"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// BlipColors returns the raster picture pic with the colour changes of
// its blip applied, in the order the blip lists them: a colour change
// (ECMA-376 Part 1, 20.1.8.16 clrChange) paints every pixel of the
// clrFrom colour in the clrTo colour, its alpha included, a pixel
// matching by its red, green and blue alone unless useA asks for its
// alpha too; a colour replacement (20.1.8.18 clrRepl) paints every pixel
// in its colour, the pixel's alpha kept. color resolves the colour a
// container element holds. It returns pic itself when the blip asks for
// neither, pic is a vector, or pic does not decode, or the budget
// refuses the bitmap, which stops the conversion.
//
// # Corpus evidence
//
//   - litho/pptx: picture-color-effects prints in PowerPoint its picture
//     of a red, a green and a blue band under a clrChange from DC2828 to
//     DC2828 at alpha 0 with the red band gone, the slide showing
//     through; its picture under a clrRepl of C00000 as the picture's
//     shape, every opaque pixel C00000.
//   - openxmlsdk/xlsx O15Conformance/XL/WebExtension/Bing.xlsx and
//     Youtube.xlsx: the fallback picture of a web extension, a logo on
//     black under a clrChange from black to black of alpha 0, prints on
//     the sheet's white.
func BlipColors(ctx context.Context, pic *layout.Picture, blip *Element, color func(*Element) (css.Color, bool)) *layout.Picture {
	if pic == nil || pic.Source == nil || blip == nil {
		return pic
	}
	level := func(v float64) uint8 { return uint8(math.Round(max(0, min(v, 1)) * 255)) } // at most 255: v is held to [0, 1]
	toNRGBA := func(c css.Color) imgcolor.NRGBA {
		return imgcolor.NRGBA{R: level(c.R), G: level(c.G), B: level(c.B), A: level(c.A)}
	}
	var steps []func(imgcolor.NRGBA) imgcolor.NRGBA
	for _, k := range blip.Kids() {
		if k.Space != NSA {
			continue
		}
		switch k.Local {
		case "clrChange":
			from, ok := color(k.Child(NSA, "clrFrom"))
			if !ok {
				continue
			}
			to, ok := color(k.Child(NSA, "clrTo"))
			if !ok {
				continue
			}
			want, put := toNRGBA(from), toNRGBA(to)
			useA := OnOff(attrOr(k, "useA"), false)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				if c.R == want.R && c.G == want.G && c.B == want.B && (!useA || c.A == want.A) {
					return put
				}
				return c
			})
		case "clrRepl":
			to, ok := color(k)
			if !ok {
				continue
			}
			put := toNRGBA(to)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				return imgcolor.NRGBA{R: put.R, G: put.G, B: put.B, A: c.A}
			})
		}
	}
	if len(steps) == 0 {
		return pic
	}
	src, err := pic.Source.Decode(ctx)
	if err != nil {
		return pic
	}
	b := src.Bounds()
	if err := typeset.ChargeImage(ctx, b.Dx(), b.Dy(), imgcolor.NRGBAModel); err != nil {
		// The refusal stops the conversion, which reports it.
		typeset.ReleaseImage(ctx, src)
		return pic
	}
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := imgcolor.NRGBAModel.Convert(src.At(x, y)).(imgcolor.NRGBA)
			for _, step := range steps {
				c = step(c)
			}
			out.SetNRGBA(x-b.Min.X, y-b.Min.Y, c)
		}
	}
	enc, err := typeset.EncodeImage(ctx, out)
	typeset.ReleaseImage(ctx, src)
	if err != nil {
		return pic
	}
	return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: pic.NoRatio, Source: enc}
}
