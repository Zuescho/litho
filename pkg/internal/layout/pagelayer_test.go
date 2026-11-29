package layout

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestPageBackground_VectorPicture paints a page box background of a
// vector picture by the fragments the picture draws, stretched over the
// area its layer is positioned in.
func TestPageBackground_VectorPicture(t *testing.T) {
	bgSt := css.Initial()
	bgSt.BackgroundImage = "v"
	bgSt.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
	bgSt.BackgroundSize = css.BackgroundSize{Kind: css.SizeExplicit, Width: css.Dimension{Kind: css.Percent, Value: 1}, Height: css.Dimension{Kind: css.Percent, Value: 1}}
	inset := [4]float64{px(1), px(2), px(3), px(4)}
	pb := PageBox{Width: px(8), Height: px(6), Margin: [4]float64{px(2), px(2), px(2), px(2)}, Background: bgSt, BackgroundInset: &inset}
	pic := &Picture{Width: 1, Height: 1, NoNaturalWidth: true, NoNaturalHeight: true, NoRatio: true,
		Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Path{Ops: rectOps(r), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}}
		}}
	res, err := Layout(context.Background(), doc(el(sty(height(1)))), ahem(t), Options{Page: pb, Image: func(context.Context, string) (*Picture, error) {
		return pic, nil
	}})
	if err != nil {
		t.Fatalf("Layout: %v", err)
	}
	assertPixels(t, res, 1, `
		________
		____RR__
		____RR__
		________
		________
		________`)
}
