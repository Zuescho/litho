package pptx

import (
	"context"
	"fmt"
	"image"
	imgcolor "image/color"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// blipEffects returns the raster picture pic with the colour effects of
// its blip applied (ECMA-376 Part 1, 20.1.8.34 grayscl, 20.1.8.42 lum
// with its bright and contrast, 20.1.8.11 biLevel with its thresh,
// 20.1.8.23 duotone with its two colours, which color resolves), as
// Impress imports them: grey, or black and white at the threshold's
// luminance, or the duotone's first colour blended into its second by
// luminance (vcl's BitmapDuoToneFilter), then every channel shifted by
// the brightness and scaled by the contrast (vcl's Bitmap::Convert and
// Bitmap::Adjust); pic itself when the blip asks for none. A vector
// picture, an SVG blip, has the flat colours of its paths and text mapped
// as pixels of those colours, as PowerPoint prints it under the effect
// ([tonedVector]). The blip's alphaModFix (20.1.8.4, amt a percentage, 100 when
// absent) then scales every pixel's alpha, as PowerPoint fades a picture
// or a picture fill.
//
// The effects fold into one pass over the picture's pixels, however many
// the blip lists: a later effect of a kind replaces the earlier one. memo
// remembers the pictures changed so far, so a picture a deck places many
// times under the same effects takes one pass; a nil memo remembers
// nothing. The pass stops, pic returned, when ctx ends.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf112209's picture fill of grayscl prints grey;
//     sd/tdf123684's background picture of duotone, phClr shaded to 69%
//     then tinted, prints dark teal.
//   - poi/pptx: slideshow/picture-transparency.pptx prints a black picture
//     under alphaModFix 100, 80, 40 and 0 per cent on white as grey levels
//     0, 51 and 153 and as nothing.
//   - libreoffice/pptx: sd/page_transparent_bitmap.pptx prints its slide
//     background's brick tile, alphaModFix 51 per cent, pale.
//   - litho/pptx: picture-svg's SVG blip under a duotone from black to
//     C00000 prints its blue ellipse dark red and its white check mark
//     C00000, where litho drew the SVG in its own blue.
func blipEffects(ctx context.Context, memo *ooxml.BlipMemo, pic *layout.Picture, blip *ooxml.Element, color func(*ooxml.Element) (css.Color, bool)) *layout.Picture {
	if pic == nil || (pic.Source == nil && pic.Vector == nil) || blip == nil {
		return pic
	}
	grey, threshold := false, -1
	var lum, con float64
	alpha := 1.0
	var duo []css.Color
	for _, k := range blip.Kids() {
		if k.Space != ooxml.NSA {
			continue
		}
		switch k.Local {
		case "grayscl":
			grey = true
		case "biLevel":
			n, _ := intAttr(k, "thresh")
			threshold = int(math.Round(max(0, min(float64(n)/100000, 1)) * 255))
		case "duotone":
			duo = duo[:0]
			for _, c := range k.Kids() {
				if col, ok := color(c); ok && len(duo) < 2 {
					duo = append(duo, col)
				}
			}
			if len(duo) != 2 {
				duo = nil
			}
		case "alphaModFix":
			alpha = 1
			if n, ok := intAttr(k, "amt"); ok {
				alpha = max(0, min(float64(n)/100000, 1))
			}
		case "lum":
			b, _ := intAttr(k, "bright")
			c, _ := intAttr(k, "contrast")
			lum, con = max(-100, min(float64(b)/1000, 100)), max(-100, min(float64(c)/1000, 100))
		}
	}
	if !grey && threshold < 0 && duo == nil && lum == 0 && con == 0 && alpha == 1 {
		return pic
	}
	scale := 1.0
	if con < 0 {
		scale = (128 + float64(1.28*con)) / 128
	} else if con > 0 {
		scale = 128 / (128 - float64(1.27*con))
	}
	offset := float64(lum*2.55) + 128 - float64(scale*128)
	var table [256]uint8
	for v := range table {
		table[v] = uint8(math.Round(max(0, min(255, float64(float64(v)*scale)+offset))))
	}
	tone := func(c imgcolor.NRGBA) imgcolor.NRGBA {
		switch {
		case duo != nil:
			l := float64((uint32(c.R)*76 + uint32(c.G)*151 + uint32(c.B)*29) >> 8)
			mix := func(a, b float64) uint8 {
				return uint8(math.Floor(math.Round(a*255)*(255-l)/255) + math.Floor(math.Round(b*255)*l/255))
			}
			c.R, c.G, c.B = mix(duo[0].R, duo[1].R), mix(duo[0].G, duo[1].G), mix(duo[0].B, duo[1].B)
		case grey || threshold >= 0:
			// vcl's luminance: (76 R + 151 G + 29 B) / 256.
			l := uint8((uint32(c.R)*76 + uint32(c.G)*151 + uint32(c.B)*29) >> 8) //nolint:gosec // at most 255: the weights sum to 256
			switch {
			case threshold >= 0 && int(l) >= threshold:
				l = 255
			case threshold >= 0:
				l = 0
			}
			c.R, c.G, c.B = l, l, l
		}
		c.R, c.G, c.B = table[c.R], table[c.G], table[c.B]
		if alpha != 1 {
			c.A = uint8(math.Round(float64(c.A) * alpha)) // at most 255: alpha lies in [0, 1)
		}
		return c
	}
	if pic.Source == nil {
		return tonedVector(pic, tone)
	}
	// The effects are named apart from the colour changes BlipColors keeps
	// in the same memo.
	key := fmt.Sprintf("effects %v %d %v %v %v %v", grey, threshold, lum, con, alpha, duo)
	if enc := memo.Changed(pic.Source, key); enc != nil {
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
		if ctx.Err() != nil {
			typeset.ReleaseImage(ctx, src)
			return pic
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			c := tone(imgcolor.NRGBAModel.Convert(src.At(x, y)).(imgcolor.NRGBA))
			out.SetNRGBA(x-b.Min.X, y-b.Min.Y, c)
		}
	}
	enc, err := typeset.EncodeImage(ctx, out)
	typeset.ReleaseImage(ctx, src)
	if err != nil {
		return pic
	}
	memo.Keep(pic.Source, key, enc)
	return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: pic.NoRatio, Source: enc}
}

// tonedVector returns the vector picture pic with the flat colours of its
// paths and text, their alpha included, mapped by tone, as the pixels of
// a raster picture are: a flat colour is mapped as a pixel of that colour
// would be. Shadings, tiling patterns and embedded images are kept.
func tonedVector(pic *layout.Picture, tone func(imgcolor.NRGBA) imgcolor.NRGBA) *layout.Picture {
	col := func(c typeset.Color) typeset.Color {
		level := func(v float64) uint8 { return uint8(math.Round(max(0, min(1, v)) * 255)) } // at most 255: v is held to [0, 1]
		t := tone(imgcolor.NRGBA{R: level(c.R), G: level(c.G), B: level(c.B), A: level(c.A)})
		return typeset.Color{R: float64(t.R) / 255, G: float64(t.G) / 255, B: float64(t.B) / 255, A: float64(t.A) / 255}
	}
	draw := pic.Vector
	out := *pic
	out.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		return tonedFragments(draw(ctx, r), col, 0)
	}
	return &out
}

// tonedFragments returns copies of frags whose flat fill, stroke and text
// colours go through col, groups followed to [layout.MaxVectorDepth].
func tonedFragments(frags []typeset.Fragment, col func(typeset.Color) typeset.Color, depth int) []typeset.Fragment {
	out := make([]typeset.Fragment, len(frags))
	for i, f := range frags {
		switch v := f.(type) {
		case *typeset.Path:
			p := *v
			if v.Fill != nil && v.Fill.Shading == nil && v.Fill.Tiling == nil {
				fl := *v.Fill
				fl.Color = col(fl.Color)
				p.Fill = &fl
			}
			if v.Stroke != nil {
				st := *v.Stroke
				st.Color = col(st.Color)
				p.Stroke = &st
			}
			out[i] = &p
		case *typeset.Text:
			t := *v
			t.Color = col(t.Color)
			out[i] = &t
		case *typeset.Group:
			g := *v
			if depth < layout.MaxVectorDepth {
				g.Content = tonedFragments(v.Content, col, depth+1)
			}
			out[i] = &g
		default:
			out[i] = f
		}
	}
	return out
}
