package layout

import (
	"context"
	"image"
	"image/color"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maskBorderLoader serves two 3 by 3 px images: a.png, black, opaque but
// for its top middle pixel; l.png, opaque, white but for its black top
// middle and centre pixels.
func maskBorderLoader() func(context.Context, string) (*Picture, error) {
	a := image.NewNRGBA(image.Rect(0, 0, 3, 3))
	l := image.NewNRGBA(image.Rect(0, 0, 3, 3))
	for y := range 3 {
		for x := range 3 {
			a.Set(x, y, color.NRGBA{A: 255})
			l.Set(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	a.Set(1, 0, color.NRGBA{})
	l.Set(1, 0, color.NRGBA{A: 255})
	l.Set(1, 1, color.NRGBA{A: 255})
	pics := map[string]*Picture{
		"a.png": {Source: source(a), Width: px(3), Height: px(3)},
		"l.png": {Source: source(l), Width: px(3), Height: px(3)},
	}
	return func(_ context.Context, u string) (*Picture, error) { return pics[u], nil }
}

// A mask border masks the element by the nine pieces of its image over
// the border box (CSS Masking 1, 7): the middle piece only under fill,
// what no piece covers masked out, by alpha or by luminance as
// mask-border-mode says, and adding to the mask layers beside it.
func TestMaskBorder_Draw(t *testing.T) {
	slice1 := [4]css.Dimension{{Kind: css.Number, Value: 1}, {Kind: css.Number, Value: 1}, {Kind: css.Number, Value: 1}, {Kind: css.Number, Value: 1}}
	auto := [4]css.Dimension{{Kind: css.Auto}, {Kind: css.Auto}, {Kind: css.Auto}, {Kind: css.Auto}}
	tests := []struct {
		name string
		mb   css.BorderImage
		mods func(*css.Style)
		want string
	}{
		{"alpha", css.BorderImage{Source: "a.png", Slice: slice1, Width: auto}, nil, `
			______
			_G__G_
			_G__G_
			_GGGG_
			______`},
		{"fill", css.BorderImage{Source: "a.png", Slice: slice1, Width: auto, Fill: true}, nil, `
			______
			_G__G_
			_GGGG_
			_GGGG_
			______`},
		{"luminance", css.BorderImage{Source: "l.png", Slice: slice1, Width: auto, Fill: true, Mode: css.MaskBorderLuminance}, nil, `
			______
			_G__G_
			_G__G_
			_GGGG_
			______`},
		{"alpha of an opaque image", css.BorderImage{Source: "l.png", Slice: slice1, Width: auto, Fill: true}, nil, `
			______
			_GGGG_
			_GGGG_
			_GGGG_
			______`},
		{"adds to a mask layer", css.BorderImage{Source: "a.png", Slice: slice1, Width: auto}, func(s *css.Style) {
			s.Mask.Images = []css.MaskImage{{URL: "l.png"}}
		}, `
			______
			_GGGG_
			_GGGG_
			_GGGG_
			______`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := doc(el(sty(width(4), height(3), margin(1), bg(css.Color{G: 1, A: 1}), func(s *css.Style) {
				s.MaskBorder = tt.mb
				if tt.mods != nil {
					tt.mods(s)
				}
			})))
			res, err := Layout(context.Background(), root, ahem(t), Options{Page: page(6, 5), Image: maskBorderLoader()})
			if err != nil {
				t.Fatal(err)
			}
			assertPixels(t, res, 1, tt.want)
			if len(res.Warnings) > 0 {
				t.Errorf("warnings %v", res.Warnings)
			}
		})
	}
}

// A mask border whose image cannot be read leaves the element unmasked,
// with a warning; one on an inline box is not drawn, with a warning.
func TestMaskBorder_NotApplied(t *testing.T) {
	slice1 := [4]css.Dimension{{Kind: css.Number, Value: 1}, {Kind: css.Number, Value: 1}, {Kind: css.Number, Value: 1}, {Kind: css.Number, Value: 1}}
	root := doc(el(sty(width(4), height(3), margin(1), bg(css.Color{G: 1, A: 1}), func(s *css.Style) {
		s.MaskBorder = css.BorderImage{Source: "missing.png", Slice: slice1}
	})))
	res, err := Layout(context.Background(), root, ahem(t), Options{Page: page(6, 5), Image: maskBorderLoader()})
	if err != nil {
		t.Fatal(err)
	}
	assertPixels(t, res, 1, `
		______
		_GGGG_
		_GGGG_
		_GGGG_
		______`)
	if !hasWarning(res, warn.ContentUnsupported, "mask border") {
		t.Errorf("warnings %v, want the mask border's", res.Warnings)
	}
	inline := doc(el(sty(), &Node{Kind: Element, Style: sty(func(s *css.Style) {
		s.Display = css.Inline
		s.MaskBorder = css.BorderImage{Source: "a.png", Slice: slice1}
	}), Children: []*Node{{Kind: Text, Style: sty(), Text: "x"}}}))
	res, err = Layout(context.Background(), inline, ahem(t), Options{Page: page(6, 5), Image: maskBorderLoader()})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Code != warn.ContentUnsupported {
		t.Errorf("warnings %v, want one", res.Warnings)
	}
}
