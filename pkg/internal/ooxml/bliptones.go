package ooxml

import (
	"context"
	"fmt"
	"image"
	imgcolor "image/color"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// BlipTones returns the raster picture pic with the colour effects of its
// blip applied as Excel and Word print them, in the order the blip lists
// them (ECMA-376 Part 1, 20.1.8.34 grayscl, 20.1.8.42 lum, 20.1.8.23
// duotone, 20.1.8.11 biLevel), every pixel's alpha kept; lum is left to
// the caller unless lum is set, and color resolves the colours a duotone
// holds. Each reads a pixel's
// luma, 0.2126 R + 0.7152 G + 0.0722 B of its sRGB channels, rounded:
// grayscl paints it grey at its luma; duotone blends the first colour
// into the second by it; biLevel paints it white at a luma of thresh or
// more, black below; lum scales each channel about its middle by the
// contrast's factor k (1 / (1 - contrast) above 0, 1 + contrast below)
// and adds the brightness times (1 + k) / 2, the result held to [0, 1]
// and truncated to a level. It returns pic itself when the blip asks for
// none of them, pic is a vector, or pic does not decode, or the recoloured
// pictures of the conversion reach their pixels ([BlipMemo.TakePixels]);
// a picture memo has toned under the same effects before is not toned
// again.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel for the web prints eight bands (black, white,
//     grey 128, red, green 160, blue, FFC800, 40B4DC) under grayscl as
//     00, FF, 80, 36, 72, 12, C5 and 9E; under duotone from black to
//     FF8000 as 000000, FF8000, 804000, 361B00, 723900, 120900, C56300,
//     9E4F00; under biLevel at 50 per cent the black, red, green and blue
//     bands black and the four others white, and at 25 per cent the green
//     band white too; under lum bright 30 per cent the black band 4C4C4C and grey
//     CCCCCC; under lum contrast 50 per cent green 160 as C0 and 40B4DC as
//     00E8FF; under lum bright 70 and contrast -70 per cent (Washout)
//     black as CDCDCD, grey F3F3F3, green CDFDCD and 40B4DC as E0FFFF.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/Recolor_Graphics_mode_-O12-XL-
//     PictureProperties.xlsx holds a photograph under grayscl, a duotone,
//     Washout and biLevel.
//   - litho/docx images-crop-transform: Word embeds its picture under
//     grayscl with every pixel at that luma (blue 21, 32, 234 as 44; red
//     as 54; cyan 21, 224, 234 as 181), under a duotone from black to
//     4472C4 tinted 45 per cent and saturated 400 per cent (99B7FF) with
//     each pixel that colour times its luma (blue as 1A202C, white as
//     99B7FF), and under biLevel at 50 per cent the pixels of luma 44 to
//     74 black and those of 181 and over white.
//   - openxmlsdk/docx O12_templates/Framework_for_KPIs_TP10203699.dotx:
//     Word prints its header and footer art, a PNG under a duotone of
//     accent1 shaded to white, mid blue.
func BlipTones(ctx context.Context, memo *BlipMemo, pic *layout.Picture, blip *Element, color func(*Element) (css.Color, bool), lum bool) *layout.Picture {
	if pic == nil || pic.Source == nil || blip == nil {
		return pic
	}
	// changes names the effects apart from the colour changes BlipColors
	// keeps in the same memo.
	changes := strings.Builder{}
	changes.WriteString("tones;")
	var steps []func(c imgcolor.NRGBA) imgcolor.NRGBA
	for _, k := range blip.Kids() {
		if k.Space != NSA {
			continue
		}
		switch k.Local {
		case "grayscl":
			changes.WriteString("g;")
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				l := luma(c)
				return imgcolor.NRGBA{R: l, G: l, B: l, A: c.A}
			})
		case "biLevel":
			thresh := max(0, min(percentAttr(k, "thresh", 0), 1))
			fmt.Fprintf(&changes, "b%v;", thresh)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				if float64(luma(c))/255 >= thresh {
					return imgcolor.NRGBA{R: 255, G: 255, B: 255, A: c.A}
				}
				return imgcolor.NRGBA{A: c.A}
			})
		case "duotone":
			var duo []css.Color
			for _, kid := range k.Kids() {
				// SchemeColor reads the colour a container holds: each of
				// the duotone's two colours is one.
				if col, ok := color(&Element{Children: []*Element{kid}}); ok && len(duo) < 2 {
					duo = append(duo, col)
				}
			}
			if len(duo) != 2 {
				continue
			}
			from, to := duo[0], duo[1]
			fmt.Fprintf(&changes, "d%v%v;", from, to)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				t := float64(luma(c)) / 255
				mix := func(a, b float64) uint8 {
					return uint8(math.Round(max(0, min(a+float64((b-a)*t), 1)) * 255)) // at most 255: held to [0, 1]
				}
				return imgcolor.NRGBA{R: mix(from.R, to.R), G: mix(from.G, to.G), B: mix(from.B, to.B), A: c.A}
			})
		case "lum":
			if !lum {
				continue
			}
			bright := max(-1, min(percentAttr(k, "bright", 0), 1))
			contrast := max(-1, min(percentAttr(k, "contrast", 0), 1))
			if bright == 0 && contrast == 0 {
				continue
			}
			scale := 1 + contrast
			if contrast > 0 {
				scale = 1 / max(1-contrast, 1e-6)
			}
			shift := 0.5 + float64(bright*(1+scale)/2)
			fmt.Fprintf(&changes, "l%v,%v;", bright, contrast)
			level := func(v uint8) uint8 {
				x := float64(scale*(float64(v)/255-0.5)) + shift
				return uint8(math.Floor(float64(max(0, min(x, 1))*255) + 1e-9)) // at most 255: held to [0, 1]
			}
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				return imgcolor.NRGBA{R: level(c.R), G: level(c.G), B: level(c.B), A: c.A}
			})
		}
	}
	if len(steps) == 0 {
		return pic
	}
	key := blipKey{src: pic.Source, changes: changes.String()}
	if enc := memo.get(key); enc != nil {
		return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: pic.NoRatio, Source: enc}
	}
	if !memo.TakePixels(ctx, pic.Source) {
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
	memo.put(key, enc)
	return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: pic.NoRatio, Source: enc}
}

// luma returns the Rec. 709 luma of c's sRGB channels, rounded to a
// level, as Excel reads a pixel's brightness for its colour effects.
func luma(c imgcolor.NRGBA) uint8 {
	l := float64(0.2126*float64(c.R)) + float64(0.7152*float64(c.G)) + float64(0.0722*float64(c.B))
	return uint8(math.Round(max(0, min(l, 255)))) // at most 255: held to [0, 255]
}

// percentAttr returns the ST_PositiveFixedPercentage or ST_FixedPercentage
// attribute local of e as a fraction (thousandths of a per cent, 100000
// for 1), def when e does not state it or it does not parse.
func percentAttr(e *Element, local string, def float64) float64 {
	v, ok := e.Attr(local)
	if !ok {
		return def
	}
	n, ok := Int(v)
	if !ok {
		return def
	}
	return float64(n) / 100000
}
