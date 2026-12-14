package layout

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// frameOf returns a page frame inset by in px with a solid border w px
// wide in colour c.
func frameOf(in, w float64, c css.Color) *PageFrame {
	st := css.Initial()
	for i := range st.Border {
		st.Border[i] = css.Border{Width: px(w), Style: css.Solid, Color: c}
	}
	return &PageFrame{Inset: [4]float64{px(in), px(in), px(in), px(in)}, Style: st}
}

// TestPageFrame_Draws paints the page frame over the page background and
// under the margin content and the page area's content, on the pages
// whose box has one.
func TestPageFrame_Draws(t *testing.T) {
	bgSt := css.Initial()
	bgSt.BackgroundColor = blue
	pb := PageBox{Width: px(10), Height: px(10), Margin: [4]float64{px(4), px(4), px(4), px(4)}, Background: bgSt}
	framed := pb
	framed.Frame = frameOf(1, 2, red)
	opts := Options{
		Page: pb,
		PageFor: func(info PageInfo) PageBox {
			if info.Index == 0 {
				return framed
			}
			return pb
		},
		MarginContent: func(info PageInfo, _ int) []typeset.Fragment {
			// A lime square over the frame's top right corner.
			return []typeset.Fragment{&typeset.Path{Ops: rectOps(typeset.Rect{X: px(7), Y: 0, Width: px(3), Height: px(3)}), Fill: &typeset.Fill{Color: typeset.Color{G: 1, A: 1}}}}
		},
	}
	// The page area content, black, overlaps the frame's inner edge.
	content := el(sty(bg(black), width(2), height(2), margin(0, 0, 0, -3)))
	brk := el(sty(func(s *css.Style) { s.BreakBefore = css.Page }, height(1)))
	res, err := Layout(context.Background(), doc(content, brk), ahem(t), opts)
	if err != nil {
		t.Fatalf("Layout: %v", err)
	}
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		BBBBBBBGGG
		BRRRRRRGGG
		BRRRRRRGGG
		BRRBBBBRRB
		BKKBBBBRRB
		BKKBBBBRRB
		BRRBBBBRRB
		BRRRRRRRRB
		BRRRRRRRRB
		BBBBBBBBBB`)
	assertPixels(t, res, 2, `
		BBBBBBBGGG
		BBBBBBBGGG
		BBBBBBBGGG
		BBBBBBBBBB
		BBBBBBBBBB
		BBBBBBBBBB
		BBBBBBBBBB
		BBBBBBBBBB
		BBBBBBBBBB
		BBBBBBBBBB`)
}

// TestPageFrame_StyleAndBleed draws each side of the frame in its own
// style and colour, the corners where two colours meet split along the
// diagonal, and places it in the page box when the sheet bleeds.
func TestPageFrame_StyleAndBleed(t *testing.T) {
	f := frameOf(2, 1, red)
	f.Style.Border[css.Top].Style = css.BorderNone
	f.Style.Border[css.Left].Color = blue
	pb := PageBox{Width: px(8), Height: px(8), Margin: [4]float64{px(3), px(3), px(3), px(3)}, Bleed: px(1), Frame: f}
	res, err := Layout(context.Background(), doc(), ahem(t), Options{Page: pb})
	if err != nil {
		t.Fatalf("Layout: %v", err)
	}
	assertPixels(t, res, 1, `
		__________
		__________
		__________
		___B__R___
		___B__R___
		___B__R___
		___?RR?___
		__________
		__________
		__________`)
}

// TestPageFrame_Invalid refuses a frame whose insets leave no box or are
// not finite.
func TestPageFrame_Invalid(t *testing.T) {
	for _, in := range [][4]float64{{-1, 0, 0, 0}, {0, 0, 0, math.NaN()}, {0, 50, 0, 50}} {
		pb := page(100, 100)
		pb.Frame = &PageFrame{Inset: in, Style: css.Initial()}
		if _, err := Layout(context.Background(), doc(), ahem(t), Options{Page: pb}); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("insets %v: %v, want ErrInvalidOptions", in, err)
		}
	}
}

// TestPageBackground_Inset paints the page background inside the insets
// a page box gives it, as Writer paints a page fill inside the margins,
// the margins left blank, and over the page box with zero insets.
func TestPageBackground_Inset(t *testing.T) {
	bgSt := css.Initial()
	bgSt.BackgroundColor = blue
	inset := [4]float64{px(1), px(2), px(3), px(4)}
	pb := PageBox{Width: px(8), Height: px(6), Margin: [4]float64{px(2), px(2), px(2), px(2)}, Background: bgSt, BackgroundInset: &inset}
	res, err := Layout(context.Background(), doc(el(sty(height(1)))), ahem(t), Options{Page: pb})
	if err != nil {
		t.Fatalf("Layout: %v", err)
	}
	assertPixels(t, res, 1, `
		________
		____BB__
		____BB__
		________
		________
		________`)
}

// TestPageFrame_Shadow paints the outer shadow of the frame's style under
// its border, outside its border box, as Word draws a page border's
// shadow (ECMA-376 Part 1, 17.3.4).
func TestPageFrame_Shadow(t *testing.T) {
	bgSt := css.Initial()
	bgSt.BackgroundColor = blue
	f := frameOf(1, 1, red)
	f.Inset = [4]float64{px(1), px(3), px(3), px(1)}
	f.Style.BoxShadow = []css.Shadow{{X: px(1), Y: px(1), Color: css.Color{A: 1}}}
	pb := PageBox{Width: px(10), Height: px(10), Margin: [4]float64{px(4), px(4), px(4), px(4)}, Background: bgSt, Frame: f}
	res, err := Layout(context.Background(), doc(), ahem(t), Options{Page: pb})
	if err != nil {
		t.Fatalf("Layout: %v", err)
	}
	assertPixels(t, res, 1, `
		BBBBBBBBBB
		BRRRRRRBBB
		BRBBBBRKBB
		BRBBBBRKBB
		BRBBBBRKBB
		BRBBBBRKBB
		BRRRRRRKBB
		BBKKKKKKBB
		BBBBBBBBBB
		BBBBBBBBBB`)
}

// TestMarginFront_OverContent paints MarginContent under the page area's
// content and MarginFront over it.
func TestMarginFront_OverContent(t *testing.T) {
	square := func(x, y float64, c typeset.Color) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Path{Ops: rectOps(typeset.Rect{X: px(x), Y: px(y), Width: px(4), Height: px(4)}), Fill: &typeset.Fill{Color: c}}}
	}
	opts := Options{
		Page: PageBox{Width: px(10), Height: px(10), Margin: [4]float64{px(2), px(2), px(2), px(2)}},
		MarginContent: func(PageInfo, int) []typeset.Fragment {
			return square(0, 0, typeset.Color{R: 1, A: 1})
		},
		MarginFront: func(PageInfo) []typeset.Fragment {
			return square(6, 6, typeset.Color{G: 1, A: 1})
		},
	}
	res, err := Layout(context.Background(), doc(el(sty(bg(black), width(6), height(6)))), ahem(t), opts)
	if err != nil {
		t.Fatalf("Layout: %v", err)
	}
	assertPixels(t, res, 1, `
		RRRR______
		RRRR______
		RRKKKKKK__
		RRKKKKKK__
		__KKKKKK__
		__KKKKKK__
		__KKKKGGGG
		__KKKKGGGG
		______GGGG
		______GGGG`)
}
