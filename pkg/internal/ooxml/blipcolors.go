package ooxml

import (
	"context"
	"fmt"
	"image"
	imgcolor "image/color"
	"math"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// BlipColors returns the raster picture pic with the colour changes of
// its blip applied, in the order the blip lists them: a colour change
// (ECMA-376 Part 1, 20.1.8.16 clrChange) paints every pixel of the
// clrFrom colour in the clrTo colour, its alpha included, a pixel
// matching by its red, green and blue alone unless useA asks for its
// alpha too; a colour replacement (20.1.8.18 clrRepl) paints every pixel
// in its colour, the pixel's alpha kept; a tint (20.1.8.60 tint) moves
// each pixel's hue amt of the way toward hue, the short way round the
// circle, its saturation and lightness kept. color resolves the colour a
// container element holds. It returns pic itself when the blip asks for
// neither, pic is a vector, or pic does not decode, or the budget
// refuses the bitmap, which stops the conversion, or the recoloured
// pictures of the conversion reach their pixels ([BlipMemo.TakePixels]).
// Past maxBlipColorChanges changes the rest are left out; a picture memo
// has recoloured under the same changes before is not recoloured again,
// and the conversion's end leaves the rest uncoloured.
//
// # Corpus evidence
//
//   - litho/pptx: picture-color-effects prints in PowerPoint its picture
//     of a red, a green and a blue band under a clrChange from DC2828 to
//     DC2828 at alpha 0 with the red band gone, the slide showing
//     through; its picture under a clrRepl of C00000 as the picture's
//     shape, every opaque pixel C00000; its picture under a tint of hue
//     60 degrees and amt 60% with its blue sky green and its green grass
//     olive, each hue 60% of the way to yellow.
//   - openxmlsdk/xlsx O15Conformance/XL/WebExtension/Bing.xlsx and
//     Youtube.xlsx: the fallback picture of a web extension, a logo on
//     black under a clrChange from black to black of alpha 0, prints on
//     the sheet's white.
func BlipColors(ctx context.Context, memo *BlipMemo, pic *layout.Picture, blip *Element, color func(*Element) (css.Color, bool)) *layout.Picture {
	if pic == nil || pic.Source == nil || blip == nil {
		return pic
	}
	var changes strings.Builder
	level := func(v float64) uint8 { return uint8(math.Round(max(0, min(v, 1)) * 255)) } // at most 255: v is held to [0, 1]
	toNRGBA := func(c css.Color) imgcolor.NRGBA {
		return imgcolor.NRGBA{R: level(c.R), G: level(c.G), B: level(c.B), A: level(c.A)}
	}
	var steps []func(imgcolor.NRGBA) imgcolor.NRGBA
	for _, k := range blip.Kids() {
		if k.Space != NSA || len(steps) >= maxBlipColorChanges {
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
			fmt.Fprintf(&changes, "c%v%v%v;", want, put, useA)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				if c.R == want.R && c.G == want.G && c.B == want.B && (!useA || c.A == want.A) {
					return put
				}
				return c
			})
		case "tint":
			hue, okH := Int(attrOr(k, "hue"))
			amt, okA := Int(attrOr(k, "amt"))
			if !okH || !okA || amt == 0 {
				continue
			}
			to := math.Mod(float64(hue)/21600000, 1)
			if to < 0 {
				to++
			}
			share := max(-1, min(float64(amt)/100000, 1))
			fmt.Fprintf(&changes, "t%v,%v;", to, share)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				return tinted(c, to, share)
			})
		case "clrRepl":
			to, ok := color(k)
			if !ok {
				continue
			}
			put := toNRGBA(to)
			fmt.Fprintf(&changes, "r%v;", put)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				return imgcolor.NRGBA{R: put.R, G: put.G, B: put.B, A: c.A}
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
		if ctx.Err() != nil {
			typeset.ReleaseImage(ctx, src)
			return pic
		}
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

// maxBlipColorChanges caps the colour changes of one blip [BlipColors]
// applies: 8. Anti-DoS guard, not spec-mandated: ECMA-376 Part 1,
// 20.1.8.13 blip lists its effects without a bound, each is a pass over
// every pixel of a picture of up to 100 million, and Office's dialogs set
// one recolouring a picture.
const maxBlipColorChanges = 8

// BlipMemo remembers the pictures [BlipColors] recoloured in one
// conversion, by their source and their changes, so that a picture a
// document places many times under the same changes is recoloured once.
// The nil *BlipMemo remembers nothing. A BlipMemo is safe for concurrent
// use and lives as long as the conversion.
type BlipMemo struct {
	mu   sync.Mutex
	done map[blipKey]*typeset.ImageSource
	// cut is set once a recolour is left out past the pixels of the
	// conversion ([BlipMemo.TakePixels]), warned is set once [BlipMemo.Cut]
	// said so.
	cut, warned bool
}

// TakePixels counts the pixels of a recoloured copy of the picture src
// against the pixels the effects of the conversion ctx carries may paint
// ([effect.MaxDocumentPixels]) and reports true, or reports false
// without counting them past it: the caller then draws src in its own
// colours, and [BlipMemo.Cut] says so once. Each recolour decodes the
// picture and writes a new one into the PDF, so a document that places
// one large picture under thousands of different changes would otherwise
// take minutes and gigabytes.
func (m *BlipMemo) TakePixels(ctx context.Context, src *typeset.ImageSource) bool {
	if limits.BudgetFrom(ctx).TakeEffectPixels(int64(src.Width)*int64(src.Height), effect.MaxDocumentPixels) {
		return true
	}
	if m != nil {
		m.mu.Lock()
		m.cut = true
		m.mu.Unlock()
	}
	return false
}

// Cut returns the warning that recoloured pictures were drawn in their
// own colours past the pixels of the conversion ([BlipMemo.TakePixels]),
// the first time it is asked after one was, and "" otherwise.
func (m *BlipMemo) Cut() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cut || m.warned {
		return ""
	}
	m.warned = true
	return fmt.Sprintf("pictures recoloured past %d pixels a document are drawn in their own colours", effect.MaxDocumentPixels)
}

// blipKey names a recoloured picture: its source and its changes, written
// out.
type blipKey struct {
	src     *typeset.ImageSource
	changes string
}

// Changed returns the source m keeps for the picture src under the
// changes a caller names by changes, nil when m keeps none. A converter
// that changes pictures by rules of its own remembers them in the same
// memo, its changes named apart from [BlipColors]' ([BlipMemo.Keep]).
func (m *BlipMemo) Changed(src *typeset.ImageSource, changes string) *typeset.ImageSource {
	return m.get(blipKey{src: src, changes: changes})
}

// Keep remembers enc as the picture src under the changes named by changes
// ([BlipMemo.Changed]).
func (m *BlipMemo) Keep(src *typeset.ImageSource, changes string, enc *typeset.ImageSource) {
	m.put(blipKey{src: src, changes: changes}, enc)
}

// get returns the recoloured source of key, nil when m has none.
func (m *BlipMemo) get(key blipKey) *typeset.ImageSource {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.done[key]
}

// put remembers enc as the recoloured source of key.
func (m *BlipMemo) put(key blipKey, enc *typeset.ImageSource) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done == nil {
		m.done = map[blipKey]*typeset.ImageSource{}
	}
	m.done[key] = enc
}

// tinted returns c with its hue moved the share of the way toward the hue
// to, in turns, the short way round, its saturation, lightness and alpha
// kept ([BlipColors]). A grey has no hue and stays.
func tinted(c imgcolor.NRGBA, to, share float64) imgcolor.NRGBA {
	h, s, l := toHSL(css.Color{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255, A: 1})
	if s == 0 {
		return c
	}
	d := to - h
	switch {
	case d > 0.5:
		d--
	case d < -0.5:
		d++
	}
	h = math.Mod(h+float64(d*share)+1, 1)
	o := fromHSL(h, s, l, 1)
	level := func(v float64) uint8 { return uint8(math.Round(max(0, min(v, 1)) * 255)) } // at most 255: v is held to [0, 1]
	return imgcolor.NRGBA{R: level(o.R), G: level(o.G), B: level(o.B), A: c.A}
}
