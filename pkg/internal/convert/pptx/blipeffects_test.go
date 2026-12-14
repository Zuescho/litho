package pptx

import (
	"context"
	"image"
	imgcolor "image/color"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestBlipEffects(t *testing.T) {
	t.Parallel()
	im := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	im.SetNRGBA(0, 0, imgcolor.NRGBA{R: 200, G: 40, B: 40, A: 255})
	pic := &layout.Picture{Width: 1, Height: 1, Source: source(t, im)}
	fc := &fillCtx{}
	tests := []struct {
		name, effects string
		want          imgcolor.NRGBA
	}{
		{"grey", `<a:grayscl/>`, imgcolor.NRGBA{R: 87, G: 87, B: 87, A: 255}},
		{"black at a low threshold's other side", `<a:biLevel thresh="50000"/>`, imgcolor.NRGBA{A: 255}},
		{"white past a low threshold", `<a:biLevel thresh="25000"/>`, imgcolor.NRGBA{R: 255, G: 255, B: 255, A: 255}},
		// Luminance 87 of 255 blends black into white.
		{"duotone", `<a:duotone><a:srgbClr val="000000"/><a:srgbClr val="FFFFFF"/></a:duotone>`, imgcolor.NRGBA{R: 87, G: 87, B: 87, A: 255}},
		{"brighter", `<a:lum bright="10000"/>`, imgcolor.NRGBA{R: 226, G: 66, B: 66, A: 255}},
		// 40 per cent of 255.
		{"faded", `<a:alphaModFix amt="40000"/>`, imgcolor.NRGBA{R: 200, G: 40, B: 40, A: 102}},
		{"faded out", `<a:alphaModFix amt="0"/>`, imgcolor.NRGBA{R: 200, G: 40, B: 40}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			blip, err := ooxml.Parse(context.Background(), []byte(`<a:blip xmlns:a="`+ooxml.NSA+`">`+tt.effects+`</a:blip>`), nil)
			if err != nil {
				t.Fatal(err)
			}
			got := blipEffects(context.Background(), nil, pic, blip, fc.colorChoice)
			if got == pic {
				t.Fatal("not redrawn")
			}
			out := decoded(t, got.Source)
			if c := out.NRGBAAt(0, 0); c != tt.want {
				t.Errorf("pixel %+v, want %+v", c, tt.want)
			}
		})
	}
	blip, _ := ooxml.Parse(context.Background(), []byte(`<a:blip xmlns:a="`+ooxml.NSA+`"/>`), nil)
	if blipEffects(context.Background(), nil, pic, blip, fc.colorChoice) != pic {
		t.Error("a blip of no effect redraws its picture")
	}
}

// TestBlipEffects_Vector checks that a vector picture, an SVG blip, takes
// its blip's colour effects on its flat colours as a raster picture does
// on its pixels.
//
// # Corpus evidence
//
//   - litho/pptx: picture-svg's SVG of a blue ellipse and a white check
//     mark under a duotone from black to C00000 prints a dark red ellipse
//     and a C00000 check mark.
func TestBlipEffects_Vector(t *testing.T) {
	t.Parallel()
	red := typeset.Color{R: 200.0 / 255, G: 40.0 / 255, B: 40.0 / 255, A: 1}
	pic := &layout.Picture{Width: 1, Height: 1, Vector: func(context.Context, typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Group{Content: []typeset.Fragment{
			&typeset.Path{Fill: &typeset.Fill{Color: red}, Stroke: &typeset.Stroke{Color: typeset.Color{R: 1, G: 1, B: 1, A: 1}, Width: 1}},
		}}}
	}}
	blip, err := ooxml.Parse(context.Background(), []byte(`<a:blip xmlns:a="`+ooxml.NSA+`"><a:duotone><a:srgbClr val="000000"/><a:srgbClr val="C00000"/></a:duotone></a:blip>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := blipEffects(context.Background(), nil, pic, blip, (&fillCtx{}).colorChoice)
	if got == pic || got.Vector == nil {
		t.Fatalf("picture %+v, want its vector toned", got)
	}
	p := got.Vector(context.Background(), typeset.Rect{Width: 1, Height: 1})[0].(*typeset.Group).Content[0].(*typeset.Path)
	// Luminance 87 of 255 blends black into C00000: red 65; white is
	// C00000 itself.
	if c := p.Fill.Color; c.R != 65.0/255 || c.G != 0 || c.B != 0 || c.A != 1 {
		t.Errorf("fill %+v, want 410000", c)
	}
	if c := p.Stroke.Color; c.R != 192.0/255 || c.G != 0 || c.B != 0 {
		t.Errorf("stroke %+v, want C00000", c)
	}
}

// TestBlipEffects_ChangedOnceAndStopped checks that a picture placed again
// under the same effects takes the source the memo kept, one pass for
// both, that other effects or another source take a pass of their own,
// and that a pass stops, the picture left as it is, once its context
// ends.
func TestBlipEffects_ChangedOnceAndStopped(t *testing.T) {
	t.Parallel()
	im := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	pic := &layout.Picture{Width: 4, Height: 4, Source: source(t, im)}
	other := &layout.Picture{Width: 4, Height: 4, Source: source(t, im)}
	fc := &fillCtx{}
	parse := func(effects string) *ooxml.Element {
		blip, err := ooxml.Parse(context.Background(), []byte(`<a:blip xmlns:a="`+ooxml.NSA+`">`+effects+`</a:blip>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		return blip
	}
	grey, faded := parse(`<a:grayscl/><a:lum bright="10000"/>`), parse(`<a:alphaModFix amt="40000"/>`)
	var memo ooxml.BlipMemo
	first := blipEffects(context.Background(), &memo, pic, grey, fc.colorChoice)
	again := blipEffects(context.Background(), &memo, pic, parse(`<a:grayscl/><a:lum bright="10000"/>`), fc.colorChoice)
	if first == pic || again.Source != first.Source {
		t.Errorf("the same picture under the same effects changed twice")
	}
	if got := blipEffects(context.Background(), &memo, pic, faded, fc.colorChoice); got.Source == first.Source {
		t.Error("other effects took the first effects' source")
	}
	if got := blipEffects(context.Background(), &memo, other, grey, fc.colorChoice); got.Source == first.Source {
		t.Error("another picture took the first picture's source")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := blipEffects(ctx, nil, pic, faded, fc.colorChoice); got != pic {
		t.Error("a pass ran past its context's end")
	}
}

// source returns img encoded as an image source, failing t when it does
// not encode.
func source(t testing.TB, img image.Image) *typeset.ImageSource {
	t.Helper()
	src, err := typeset.EncodeImage(context.Background(), img)
	if err != nil {
		t.Fatalf("EncodeImage: %v", err)
	}
	return src
}

// decoded returns the pixels of src as an NRGBA picture, failing t when
// they do not decode to one.
func decoded(t testing.TB, src *typeset.ImageSource) *image.NRGBA {
	t.Helper()
	img, err := src.Decode(context.Background())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	n, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("decoded picture is a %T, want *image.NRGBA", img)
	}
	return n
}

// TestStretched checks that an SVG picture is drawn stretched over its box,
// its own aspect ratio ignored.
func TestStretched(t *testing.T) {
	var drawn typeset.Rect
	pic := &layout.Picture{Width: 10, Height: 10, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		drawn = r
		return []typeset.Fragment{ooxml.RectPath(r)}
	}}
	out := stretched(pic).Vector(context.Background(), typeset.Rect{X: 5, Y: 7, Width: 40, Height: 20})
	g, ok := out[0].(*typeset.Group)
	if len(out) != 1 || !ok {
		t.Fatalf("fragments %v", out)
	}
	if want := (typeset.Matrix{A: 4, D: 2, E: 5, F: 7}); g.Transform != want || drawn != (typeset.Rect{Width: 10, Height: 10}) {
		t.Errorf("transform %+v drawing %+v, want %+v over the natural size", g.Transform, drawn, want)
	}
	if stretched(nil) != nil {
		t.Error("a missing picture stretches to something")
	}
}
