package layout

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// wrapFrame returns a page-anchored box of w by h px at left, top px of
// the page box that the flow wraps around by mode.
func wrapFrame(mode css.FrameWrap, left, top, w, h float64, mods ...func(*css.Style)) *Node {
	return el(sty(append([]func(*css.Style){func(s *css.Style) {
		s.Position = css.Absolute
		s.PageAnchor = true
		s.Left, s.Top = css.Pts(px(left)), css.Pts(px(top))
		s.FrameWrap = mode
	}, width(w), height(h), bg(red)}, mods...)...))
}

// linePlaces returns where the text runs of page n of res start, in px.
func linePlaces(res *Result, n int) string {
	var out string
	for _, r := range texts(res, n) {
		out += fmt.Sprintf("%s@%g,%g ", r.text, r.x/css.Pt, r.y/css.Pt)
	}
	return out
}

// TestFrameWrap wraps the lines of the flow around a page-anchored box by
// its css.Office.FrameWrap, the lines before its anchor included: the
// text keeps to the side the mode names or the one with more room, or
// moves below the box, and runs through it by default.
func TestFrameWrap(t *testing.T) {
	tests := []struct {
		name string
		mode css.FrameWrap
		left float64
		gap  float64
		want string
	}{
		{"through", css.FrameWrapThrough, 0, 0, "a@0,8 b@0,18 c@0,28 d@0,38 "},
		{"none", css.FrameWrapNone, 0, 0, "a@0,8 b@0,43 c@0,53 d@0,63 "},
		{"right", css.FrameWrapRight, 0, 0, "a@0,8 b@50,18 c@50,28 d@50,38 "},
		{"left beside a right box", css.FrameWrapLeft, 50, 0, "a@0,8 b@0,18 c@0,28 d@0,38 "},
		{"largest", css.FrameWrapLargest, 0, 0, "a@0,8 b@50,18 c@50,28 d@50,38 "},
		{"parallel with a gap", css.FrameWrapParallel, 0, 5, "a@0,8 b@55,18 c@55,28 d@55,38 "},
		{"dynamic without room", css.FrameWrapDynamic, 10, 0, "a@0,8 b@0,43 c@0,53 d@0,63 "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gap := func(s *css.Style) { s.WrapGap = [4]float64{px(tt.gap), px(tt.gap), px(tt.gap), px(tt.gap)} }
			frame := wrapFrame(tt.mode, tt.left, 15, 50, 20, gap)
			p := func(s string, kids ...*Node) *Node { return el(sty(), append([]*Node{txt(sty(), s)}, kids...)...) }
			res := run(t, doc(p("a"), p("b"), p("c"), p("d", frame)), page(100, 100))
			if got := linePlaces(res, 1); got != tt.want {
				t.Errorf("lines %s, want %s", got, tt.want)
			}
		})
	}
}

// TestFrameWrap_PassesHoldOneLayoutAtOnce pins the memory of a layout of
// several passes: a flow of 2,000 paragraphs that wraps around a frame
// takes two passes, and holds no more at its peak than the same flow laid
// out once, since a pass drops the boxes of the one before it before it
// builds its own.
func TestFrameWrap_PassesHoldOneLayoutAtOnce(t *testing.T) {
	fonts := ahem(t)
	peak := func(mode css.FrameWrap) int64 {
		var kids []*Node
		for i := range 2000 {
			st := sty()
			var frame []*Node
			if i == 3 {
				frame = append(frame, wrapFrame(mode, 0, 15, 50, 20))
			}
			kids = append(kids, el(st, append([]*Node{txt(st, "a b c")}, frame...)...))
		}
		root := doc(kids...)
		ShareStyles(context.Background(), root, nil)
		ctx, b, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		if _, err := Layout(ctx, root, fonts, Options{Page: page(100, 100)}); err != nil {
			t.Fatal(err)
		}
		return b.Peak()
	}
	once, wrapped := peak(css.FrameWrapThrough), peak(css.FrameWrapRight)
	if wrapped > once*5/4 {
		t.Errorf("the wrapped flow peaks at %d bytes, past 5/4 of the %d of one layout", wrapped, once)
	}
}

// TestFrameWrap_FullPage moves the flow past a wrapped box that covers its
// page's area, on a page AnchorPage names: the page holds the box alone.
func TestFrameWrap_FullPage(t *testing.T) {
	frame := wrapFrame(css.FrameWrapDynamic, 0, 0, 100, 100, func(s *css.Style) { s.AnchorPage = 2 })
	var kids []*Node
	for i := range 15 {
		kids = append(kids, el(sty(), txt(sty(), string(rune('a'+i)))))
	}
	kids[0].Children = append(kids[0].Children, frame)
	res := run(t, doc(kids...), page(100, 100))
	if len(res.Pages) != 3 {
		t.Fatalf("%d pages, want 3", len(res.Pages))
	}
	if got := linePlaces(res, 2); got != "" {
		t.Errorf("page 2 lines %s, want none", got)
	}
	if got := texts(res, 3); len(got) != 5 || got[0].text != "k" {
		t.Errorf("page 3 lines %s, want k to o", linePlaces(res, 3))
	}
}

// TestPageTop starts a table no higher than its distance from its page's
// top edge, and leaves it where the flow puts it when that is lower.
func TestPageTop(t *testing.T) {
	tests := []struct {
		name   string
		before int
		want   string
	}{
		{"moved down", 1, "a@0,18 b@0,48 "},
		{"flow lower", 5, "a@0,18 a@0,28 a@0,38 a@0,48 a@0,58 b@0,68 "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var kids []*Node
			for range tt.before {
				kids = append(kids, el(sty(), txt(sty(), "a")))
			}
			tb := table(mods(func(s *css.Style) { s.PageTop = px(40) }), tr(nil, td(nil, "b")))
			kids = append(kids, tb)
			res := run(t, doc(kids...), PageBox{Width: px(100), Height: px(200), Margin: [4]float64{px(10), 0, px(10), 0}})
			if got := linePlaces(res, 1); got != tt.want {
				t.Errorf("lines %s, want %s", got, tt.want)
			}
		})
	}
}

// TestFrameWrap_PageExclusions keeps the lines of the page area clear of
// the areas of PageBox.Exclusions on every page: beside one on the side
// its wrap takes, below one as wide as the area, the next page's lines
// clear of its own.
func TestFrameWrap_PageExclusions(t *testing.T) {
	pb := page(100, 60)
	pb.Margin = [4]float64{px(10), 0, 0, px(10)}
	pb.Exclusions = &[]PageExclusion{
		{X: px(10), Y: px(20), Width: px(40), Height: px(10), Wrap: css.FrameWrapBoth},
		{X: 0, Y: px(40), Width: px(100), Height: px(10), Wrap: css.FrameWrapBoth},
	}
	paras := make([]*Node, 0, 6)
	for _, s := range []string{"a", "b", "c", "d", "e", "f"} {
		paras = append(paras, wpara(s))
	}
	res := run(t, doc(paras...), pb)
	for n, want := range map[int]string{1: "a@10,18 b@50,28 c@10,38 d@10,58 ", 2: "e@10,18 f@50,28 "} {
		if got := linePlaces(res, n); got != want {
			t.Errorf("page %d lines %s, want %s", n, got, want)
		}
	}
}

// TestFrameWrap_WriterExclusion measures a line against an area of
// PageBox.Exclusions of PageExclusion.Writer over the line's whole height,
// as Writer measures a line against a frame: an area whose top lies half
// a pixel above the line's bottom wraps the line, where Word's measure,
// the line less three quarters of a point, leaves it whole.
func TestFrameWrap_WriterExclusion(t *testing.T) {
	for _, tc := range []struct {
		name   string
		writer bool
		want   string
	}{
		{"word", false, "a@10,18 b@50,28 "},
		{"writer", true, "a@50,18 b@50,28 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pb := page(100, 60)
			pb.Margin = [4]float64{px(10), 0, 0, px(10)}
			pb.Exclusions = &[]PageExclusion{{X: px(10), Y: px(19.5), Width: px(40), Height: px(15), Wrap: css.FrameWrapRight, Writer: tc.writer}}
			res := run(t, doc(wpara("a"), wpara("b")), pb)
			if got := linePlaces(res, 1); got != tc.want {
				t.Errorf("lines %s, want %s", got, tc.want)
			}
		})
	}
}

// TestFrameWrap_EmptyLineBelowExclusion moves an empty line that an area
// of PageBox.Exclusions leaves no room below the area, as a line of text
// goes, so the paragraphs after it start that much lower.
func TestFrameWrap_EmptyLineBelowExclusion(t *testing.T) {
	pb := page(100, 100)
	pb.Margin = [4]float64{px(10), 0, 0, 0}
	pb.Exclusions = &[]PageExclusion{{X: 0, Y: px(10), Width: px(100), Height: px(20), Wrap: css.FrameWrapBoth}}
	res := run(t, doc(el(sty(), br(sty())), wpara("b")), pb)
	if got, want := linePlaces(res, 1), "b@0,48 "; got != want {
		t.Errorf("lines %s, want %s", got, want)
	}
}

// TestFrameWrap_PushedLine sets a line that an area of PageBox.Exclusions
// leaves no room below the area, and then, under Word's rules, below an
// area that cuts its start edge too, with its paragraph's space before,
// or, before Word 2013's compatibility mode, one that starts below its
// top, whichever edge it cuts; beside one that covers its top and cuts
// its end alone it stays, as it does in mode 15 beside one starting
// below its top, and under CSS's rules it goes beside either.
func TestFrameWrap_PushedLine(t *testing.T) {
	word := func(s *css.Style) { s.WordRules = 15 }
	word14 := func(s *css.Style) { s.WordRules = 14 }
	before := func(s *css.Style) { s.Margin[css.Top] = css.Pts(px(5)) }
	for _, tc := range []struct {
		name string
		x, y float64
		mods []func(*css.Style)
		want string
	}{
		{"start cut", 0, 30, []func(*css.Style){word}, "a@0,18 b@0,53 "},
		{"end cut", 60, 30, []func(*css.Style){word}, "a@0,18 b@0,38 "},
		{"end cut starting in the line", 60, 33, []func(*css.Style){word14}, "a@0,18 b@0,56 "},
		{"end cut starting in the line, mode 15", 60, 33, []func(*css.Style){word}, "a@0,18 b@0,38 "},
		{"space before", 60, 30, []func(*css.Style){word, before}, "a@0,18 b@0,43 "},
		{"css rules", 0, 30, nil, "a@0,18 b@40,38 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pb := page(100, 100)
			pb.Margin = [4]float64{px(10), 0, 0, 0}
			pb.Exclusions = &[]PageExclusion{
				{X: 0, Y: px(20), Width: px(100), Height: px(10), Wrap: css.FrameWrapBoth},
				{X: px(tc.x), Y: px(tc.y), Width: px(40), Height: px(15), Wrap: css.FrameWrapBoth},
			}
			a := el(sty(tc.mods[:min(len(tc.mods), 1)]...), txt(sty(), "a"))
			b := el(sty(tc.mods...), txt(sty(), "b"))
			res := run(t, doc(a, b), pb)
			if got := linePlaces(res, 1); got != tc.want {
				t.Errorf("lines %s, want %s", got, tc.want)
			}
		})
	}
}

// TestFrameWrap_PushedEmptyLineFloat moves a Word float anchored in an
// empty paragraph to its offset from where an area of PageBox.Exclusions
// pushed the paragraph's line, when the line then goes below the float's
// first place, before Word 2013's compatibility mode: pushed from 20 to
// 30, the line goes below the float at 33 to 43, which moves to 43. In
// mode 15 the line
// stays beside the float, which stays; one that starts above the pushed
// line keeps the line beside it and stays too.
func TestFrameWrap_PushedEmptyLineFloat(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode int
		y    float64
		want string
	}{
		{"below", 14, 13, "X@60,51 a@0,18 b@0,61 "},
		{"mode 15", 15, 13, "X@60,41 a@0,18 b@0,48 "},
		{"starting above", 14, 7, "X@60,35 a@0,18 b@0,48 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			word := func(s *css.Style) { s.WordRules = tc.mode }
			pb := page(100, 100)
			pb.Margin = [4]float64{px(10), 0, 0, 0}
			pb.Exclusions = &[]PageExclusion{{X: 0, Y: px(20), Width: px(100), Height: px(10), Wrap: css.FrameWrapBoth}}
			empty := el(sty(word), wordFloat(css.FrameWrapBoth, 60, tc.y, 40, 10), br(sty()))
			res := run(t, doc(el(sty(word), txt(sty(), "a")), empty, el(sty(word), txt(sty(), "b"))), pb)
			if got := linePlaces(res, 1); got != tc.want {
				t.Errorf("lines %s, want %s", got, tc.want)
			}
		})
	}
}
