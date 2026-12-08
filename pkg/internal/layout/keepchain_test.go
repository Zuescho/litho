package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestBreakAvoid_ChainFromPageTop leaves the break where it falls when the
// run of boxes avoiding a break after one another starts its page, as
// Writer ignores a keep-with-next chain that fills its page; a run that
// starts below other content moves to the next page whole.
func TestBreakAvoid_ChainFromPageTop(t *testing.T) {
	keep := func(s *css.Style) { s.BreakAfter = css.BreakAvoidPage }
	whole := func(s *css.Style) { s.BreakInside = css.InsideAvoid }
	blk := func(h float64, c css.Color, m ...func(*css.Style)) *Node {
		return el(sty(append([]func(*css.Style){height(h), width(2), bg(c)}, m...)...))
	}
	tests := []struct {
		name         string
		kids         []*Node
		page1, page2 string
	}{
		{"chain from the top", []*Node{blk(1, red, keep), blk(1, blue, keep), blk(1, lime, keep), blk(2, red, whole)}, `
			RR__
			BB__
			GG__
			____`, `
			RR__
			RR__
			____
			____`},
		{"chain below content", []*Node{blk(2, red), blk(1, blue, keep), blk(2, lime, whole)}, `
			RR__
			RR__
			____
			____`, `
			BB__
			GG__
			GG__
			____`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(tt.kids...), page(4, 4))
			if len(res.Pages) != 2 {
				t.Fatalf("%d pages, want 2", len(res.Pages))
			}
			assertPixels(t, res, 1, tt.page1)
			assertPixels(t, res, 2, tt.page2)
		})
	}
}

// TestBreakAvoid_WordChainMovesWhole moves a run of boxes kept with the
// next to the next page whole with the box that ends it under Word's
// rules (see engine.keepChain), where CSS's rules move the last box
// of the run alone.
func TestBreakAvoid_WordChainMovesWhole(t *testing.T) {
	for _, tt := range []struct {
		name  string
		word  int
		page1 string
	}{
		{"word rules", 15, `
			RR__
			____
			____
			____`},
		{"css rules", 0, `
			RR__
			BB__
			____
			____`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mods := func(c css.Color, h float64, m ...func(*css.Style)) *Node {
				return el(sty(append([]func(*css.Style){height(h), width(2), bg(c), func(s *css.Style) { s.WordRules = tt.word }}, m...)...))
			}
			keep := func(s *css.Style) { s.BreakAfter = css.BreakAvoidPage }
			whole := func(s *css.Style) { s.BreakInside = css.InsideAvoid }
			res := run(t, doc(mods(red, 1), mods(blue, 1, keep), mods(lime, 1, keep), mods(red, 2, whole)), page(4, 4))
			if len(res.Pages) != 2 {
				t.Fatalf("%d pages, want 2", len(res.Pages))
			}
			assertPixels(t, res, 1, tt.page1)
		})
	}
}

// TestBreakAvoid_WriterChainMovesWhole moves a run of boxes kept with the
// next that starts below other content to the next page whole under
// Writer's rules (see engine.keepChain), even when the run and the box
// that ends it do not fit a page: the run then breaks where it falls on
// that page. Word's rules and CSS's move the last box of the run alone.
func TestBreakAvoid_WriterChainMovesWhole(t *testing.T) {
	for _, tt := range []struct {
		name   string
		writer bool
		word   int
		page1  string
	}{
		{"writer rules", true, 0, `
			RR__
			____
			____
			____`},
		{"word rules", false, 15, `
			RR__
			BB__
			GG__
			____`},
		{"css rules", false, 0, `
			RR__
			BB__
			GG__
			____`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mods := func(c css.Color, h float64, m ...func(*css.Style)) *Node {
				return el(sty(append([]func(*css.Style){height(h), width(2), bg(c), func(s *css.Style) {
					s.WordRules = tt.word
					s.WriterLines = tt.writer
				}}, m...)...))
			}
			keep := func(s *css.Style) { s.BreakAfter = css.BreakAvoidPage }
			res := run(t, doc(mods(red, 1), mods(blue, 1, keep), mods(lime, 1, keep), mods(blue, 1, keep), mods(lime, 2, keep), mods(red, 1)), page(4, 4))
			assertPixels(t, res, 1, tt.page1)
		})
	}
}
