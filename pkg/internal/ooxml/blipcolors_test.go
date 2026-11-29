package ooxml

import (
	"context"
	"image"
	"image/color"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestBlipColors checks a blip's colour change and colour replacement:
// the red pixel of a clrChange's clrFrom takes its transparent clrTo,
// the others keep their colour; a clrRepl paints every pixel in its
// colour, each keeping its alpha; and a blip asking for neither returns
// the picture itself.
func TestBlipColors(t *testing.T) {
	ctx := context.Background()
	img := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 0xDC, G: 0x28, B: 0x28, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{G: 255, A: 255})
	img.SetNRGBA(2, 0, color.NRGBA{B: 255, A: 128})
	src, err := typeset.EncodeImage(ctx, img)
	if err != nil {
		t.Fatal(err)
	}
	pic := &layout.Picture{Width: 3, Height: 1, Source: src}
	held := func(e *Element) (css.Color, bool) { return SchemeColor(e, nil) }
	blipOf := func(body string) *Element {
		root, err := Parse(ctx, []byte(`<a:blip xmlns:a="`+NSA+`">`+body+`</a:blip>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !root.Is(NSA, "blip") {
			root = root.Child(NSA, "blip")
		}
		return root
	}
	pixels := func(p *layout.Picture) []color.NRGBA {
		got, err := p.Source.Decode(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []color.NRGBA
		for x := range 3 {
			out = append(out, color.NRGBAModel.Convert(got.At(x, 0)).(color.NRGBA))
		}
		return out
	}
	change := BlipColors(ctx, pic, blipOf(`<a:clrChange><a:clrFrom><a:srgbClr val="DC2828"/></a:clrFrom><a:clrTo><a:srgbClr val="DC2828"><a:alpha val="0"/></a:srgbClr></a:clrTo></a:clrChange>`), held)
	if got := pixels(change); got[0].A != 0 || got[1] != (color.NRGBA{G: 255, A: 255}) || got[2].A != 128 {
		t.Errorf("colour change %v, want the red pixel transparent, the others kept", got)
	}
	repl := BlipColors(ctx, pic, blipOf(`<a:clrRepl><a:srgbClr val="C00000"/></a:clrRepl>`), held)
	want := []color.NRGBA{{R: 0xC0, A: 255}, {R: 0xC0, A: 255}, {R: 0xC0, A: 128}}
	if got := pixels(repl); got[0] != want[0] || got[1] != want[1] || got[2].R != 0xC0 || got[2].A != 128 {
		t.Errorf("colour replacement %v, want %v", got, want)
	}
	if got := BlipColors(ctx, pic, blipOf(`<a:grayscl/>`), held); got != pic {
		t.Errorf("a blip without colour changes gave %p, want the picture itself", got)
	}
}
