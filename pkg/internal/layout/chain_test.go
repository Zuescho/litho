package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// chained returns a link of the chain "c" at index i: a page-anchored box of
// w px wide at left, top px, h px tall when h is positive, holding kids.
func chained(i int, left, top, w, h float64, kids ...*Node) *Node {
	mods := []func(*css.Style){func(s *css.Style) {
		s.Position = css.Absolute
		s.PageAnchor = true
		s.Left, s.Top = css.Pts(px(left)), css.Pts(px(top))
		s.Chain, s.ChainIndex = "c", i
	}, width(w)}
	if h > 0 {
		mods = append(mods, height(h))
	}
	return el(sty(mods...), kids...)
}

// TestChain flows the content of a chain's first link into the next links,
// in index order whatever the tree order, at each link's width, cut at
// each link's height; a later link's own children are ignored, and a link
// without a height takes what is left.
func TestChain(t *testing.T) {
	p := func(s string) *Node { return el(sty(), txt(sty(), s)) }
	tests := []struct {
		name  string
		links []*Node
		want  string
	}{
		{"two links", []*Node{
			chained(0, 0, 0, 50, 20, p("a"), p("b"), p("c"), p("d")),
			chained(1, 0, 50, 50, 20, p("x")),
		}, "a@0,8 b@0,18 c@0,58 d@0,68 "},
		{"tree order reversed", []*Node{
			chained(1, 50, 0, 50, 20),
			chained(0, 0, 0, 50, 20, p("a"), p("b"), p("c")),
		}, "c@50,8 a@0,8 b@0,18 "},
		{"narrower link", []*Node{
			chained(0, 0, 0, 40, 10, p("aa bb cc")),
			chained(1, 0, 50, 20, 30),
		}, "aa @0,8 bb @0,58 cc@0,68 "},
		{"auto last link", []*Node{
			chained(0, 0, 0, 50, 10, p("a"), p("b"), p("c")),
			chained(1, 0, 50, 50, 0),
		}, "a@0,8 b@0,58 c@0,68 "},
		{"inline-block links in flow", []*Node{
			el(sty(), flowLink(0, display(css.InlineBlock), p("a"), p("b")), flowLink(1, display(css.InlineBlock))),
		}, "a@0,8 b@50,8 "},
		{"content past the last link", []*Node{
			chained(0, 0, 0, 50, 10, p("a"), p("b")),
			chained(1, 0, 50, 50, 10),
		}, "a@0,8 b@0,58 "},
		{"Word's last link holds the rest", []*Node{
			chained(0, 0, 0, 50, 10, p("a"), p("b"), p("c"), p("d")),
			wordLink(chained(1, 0, 50, 50, 10)),
		}, "a@0,8 b@0,58 c@0,68 d@0,78 "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(tt.links...), page(100, 100))
			if got := linePlaces(res, 1); got != tt.want {
				t.Errorf("lines %s, want %s", got, tt.want)
			}
		})
	}
}

// wordLink makes the link n one Word lays out ([css.Style.WordRules]), its
// overflow hidden, and returns it.
func wordLink(n *Node) *Node {
	n.Style.WordRules = 15
	n.Style.Overflow = css.OverflowHidden
	return n
}

// flowLink returns an in-flow link of the chain "c" at index i, 50 px wide
// and 10 px tall, changed by mod, holding kids.
func flowLink(i int, mod func(*css.Style), kids ...*Node) *Node {
	return el(sty(width(50), height(10), mod, func(s *css.Style) { s.Chain, s.ChainIndex = "c", i }), kids...)
}

// TestChain_Links keeps the external links of the chain's content, on the
// link that paints them, at their place in it.
func TestChain_Links(t *testing.T) {
	a := el(sty(), txt(sty(), "a"))
	b := el(sty(), txt(sty(), "b"))
	b.Href = "https://example.com/"
	res := run(t, doc(chained(0, 0, 0, 50, 10, a, b), chained(1, 20, 50, 50, 10)), page(100, 100))
	if len(res.Pages[0].Links) != 1 {
		t.Fatalf("%d links, want 1", len(res.Pages[0].Links))
	}
	l := res.Pages[0].Links[0]
	if l.URI != "https://example.com/" || !near(l.Rect.X, px(20)) || !near(l.Rect.Y, px(50)) {
		t.Errorf("link %+v, want the URI at %v, %v", l, px(20), px(50))
	}
}

// TestHiddenText says a cut hides a run whose letters it cuts through
// their middle or above, not one whose foot or descenders alone pass it,
// nor a run of spaces.
func TestHiddenText(t *testing.T) {
	run := func(size float64, s string) *typeset.Text {
		r := &typeset.Text{Size: size}
		for i, c := range s {
			r.AddGlyph(uint16(i+1), float64(i)*size/2, 0, string(c))
		}
		return r
	}
	for _, tc := range []struct {
		name          string
		t             *typeset.Text
		baseline, cut float64
		want          bool
	}{
		{"above the cut", run(12, "date"), 100, 104, false},
		{"descenders past", run(8, "Hardware"), 183.7, 183.4, false},
		{"foot of letters past", run(12, "date"), 37.6, 35.4, false},
		{"cut through the middle", run(12, "these"), 176.8, 172.1, true},
		{"below the cut", run(9, "Story"), 102.1, 91.6, true},
		{"spaces", run(12, "  "), 150, 100, false},
	} {
		if got := hiddenText(tc.t, tc.baseline, tc.cut); got != tc.want {
			t.Errorf("%s: hiddenText = %v, want %v", tc.name, got, tc.want)
		}
	}
}
