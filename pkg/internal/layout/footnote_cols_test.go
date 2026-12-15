package layout

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestFootnote_BalancedColumnsKeepBodiesOnTheirPage puts the bodies of the
// calls of every column of a balanced column set on the calls' page, at
// the bottom of the page across the columns, when the page has the room.
func TestFootnote_BalancedColumnsKeepBodiesOnTheirPage(t *testing.T) {
	t.Parallel()
	mc := sty(func(s *css.Style) { s.Columns.Count, s.ColumnGap = 3, css.Pts(px(10)) })
	var paras []*Node
	for i := range 7 {
		paras = append(paras, el(sty(), txt(sty(), "x"), call("c", fmt.Sprintf("n%d", i))))
	}
	for _, n := range []int{1, 3} {
		t.Run(fmt.Sprintf("%d sets", n), func(t *testing.T) {
			t.Parallel()
			var sets []*Node
			for range n {
				sets = append(sets, el(mc, paras...))
			}
			res := run(t, doc(sets...), page(200, 400))
			var bodies []string
			for _, r := range texts(res, 1) {
				if strings.HasPrefix(r.text, "n") {
					bodies = append(bodies, r.text)
				}
			}
			if len(res.Pages) != 1 || len(bodies) != 7*n {
				t.Errorf("%d pages, page 1 bodies %v, want 1 page and %d bodies", len(res.Pages), bodies, 7*n)
			}
		})
	}
}

// TestFootnote_AreaInTheCallsColumns sets a page's footnote area in the
// columns of the column set that calls its first body under
// [FootnoteRule.Columns], balanced, right to left when the set is, and in
// one column without it or when the first call lies in no column set.
func TestFootnote_AreaInTheCallsColumns(t *testing.T) {
	t.Parallel()
	cols := func(dir css.Direction) *css.Style {
		return sty(func(s *css.Style) { s.Columns.Count, s.ColumnGap, s.Direction = 3, css.Pts(px(10)), dir })
	}
	body := func(n int) []*Node {
		var paras []*Node
		for i := range n {
			paras = append(paras, el(sty(), txt(sty(), "x"), call("c", fmt.Sprintf("n%d", i))))
		}
		return paras
	}
	tests := []struct {
		name    string
		root    *Node
		columns bool
		want    string
	}{
		{"three columns 4 4 2", doc(el(cols(css.LTR), body(10)...)), true, "n0 0 n1 0 n2 0 n3 0 n4 1 n5 1 n6 1 n7 1 n8 2 n9 2"},
		{"right to left", doc(el(cols(css.RTL), body(5)...)), true, "n0 2 n1 2 n2 1 n3 1 n4 0"},
		{"no columns asked", doc(el(cols(css.LTR), body(4)...)), false, "n0 0 n1 0 n2 0 n3 0"},
		{"first call outside the columns", doc(el(sty(), txt(sty(), "x"), call("c", "n0")), el(cols(css.LTR), body(3)[1:]...)), true, "n0 0 n1 0 n2 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pb := page(300, 400)
			pb.FootnoteRule = &FootnoteRule{Columns: tt.columns}
			res := run(t, tt.root, pb)
			var got []string
			for _, r := range texts(res, 1) {
				if strings.HasPrefix(r.text, "n") {
					// Columns start every 103.33 px.
					got = append(got, fmt.Sprintf("%s %d", r.text, int((r.x+px(5))/px(103.33))))
				}
			}
			if s := strings.Join(got, " "); len(res.Pages) != 1 || s != tt.want {
				t.Errorf("%d pages, bodies by column %q, want 1 page and %q", len(res.Pages), s, tt.want)
			}
		})
	}
}

// TestFootnote_AreaInUnequalWordColumns balances a footnote area set in
// the unequal columns of a set laid out by Word's rules as Word balances
// the set's own columns: to the least height that holds the bodies, a
// long body down the narrow column and the short ones beside it.
//
// # Corpus evidence
//
//   - probe, docx: n1-docx-footnote-columns page 4, columns 100 and
//     353.55 pt wide: Word prints a 4-line note in the narrow column and
//     five 1-line notes in the wide one, an area 5 lines tall; balancing
//     from an even share of the content set three 4-line notes down the
//     narrow column, an area 12 lines tall.
func TestFootnote_AreaInUnequalWordColumns(t *testing.T) {
	t.Parallel()
	set := sty(func(s *css.Style) {
		s.Columns.Tracks = []css.ColumnTrack{{Width: 1, Gap: px(10)}, {Width: 19}}
		s.WordRules = 15
	})
	var paras []*Node
	for i := range 6 {
		paras = append(paras, el(sty(), txt(sty(), "x"), call("c", fmt.Sprintf("n%d xx xx xx", i))))
	}
	pb := page(110, 400)
	pb.FootnoteRule = &FootnoteRule{Columns: true}
	res := run(t, doc(el(set, paras...)), pb)
	var got []string
	for _, r := range texts(res, 1) {
		if strings.HasPrefix(r.text, "n") {
			got = append(got, fmt.Sprintf("%s %d", strings.Fields(r.text)[0], int(r.x/px(10))))
		}
	}
	want := "n0 0 n1 1 n2 1 n3 1 n4 1 n5 1"
	if s := strings.Join(got, " "); len(res.Pages) != 1 || s != want {
		t.Errorf("%d pages, bodies by column %q, want 1 page and %q", len(res.Pages), s, want)
	}
}

// TestFootnote_AreaRuleOfThePagesFirstSection draws the rule between the
// columns of a page's footnote area as the column set at the page's top
// draws its own, whatever the calling set draws, and none when the page
// starts outside column sets (Word, the n2-docx-footnote-rule print).
func TestFootnote_AreaRuleOfThePagesFirstSection(t *testing.T) {
	t.Parallel()
	cols := func(n int, rule bool, more ...func(*css.Style)) *css.Style {
		return sty(append([]func(*css.Style){func(s *css.Style) {
			s.Columns.Count, s.ColumnGap = n, css.Pts(px(10))
			if rule {
				s.Columns.RuleWidth, s.Columns.RuleStyle, s.Columns.RuleColor = px(1), css.Solid, red
			}
		}}, more...)...)
	}
	newPage := func(s *css.Style) { s.BreakBefore = css.Page }
	calls := func(tag string) []*Node {
		var paras []*Node
		for i := range 3 {
			paras = append(paras, el(sty(), txt(sty(), "x"), call("c", fmt.Sprintf("%s%d", tag, i))))
		}
		return paras
	}
	tests := []struct {
		name string
		root *Node
		want bool
	}{
		{"one column first, calls ruled", doc(el(sty(), txt(sty(), "x")), el(cols(3, true), calls("n")...)), false},
		{"ruled first, calls not", doc(el(cols(2, true), el(sty(), txt(sty(), "x")), el(sty(), txt(sty(), "x"))), el(cols(3, false), calls("n")...)), true},
		{"calls first and ruled", doc(el(cols(3, true, newPage), calls("n")...)), true},
		{"calls first, no rule", doc(el(cols(3, false), calls("n")...)), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pb := page(300, 400)
			pb.FootnoteRule = &FootnoteRule{Columns: true}
			res := run(t, tt.root, pb)
			var noteTop float64
			for _, r := range texts(res, 1) {
				if strings.HasPrefix(r.text, "n") && (noteTop == 0 || r.y < noteTop) {
					noteTop = r.y
				}
			}
			if noteTop == 0 {
				t.Fatal("no footnote body on page 1")
			}
			got := false
			for _, y := range redYs(res, 1) {
				if y > noteTop-px(20) {
					got = true
				}
			}
			if got != tt.want {
				t.Errorf("rule in the footnote area %v, want %v", got, tt.want)
			}
		})
	}
}

// redYs returns the vertical positions, in page coordinates, of the
// points of the paths of page n of res filled or stroked red.
func redYs(res *Result, n int) []float64 {
	isRed := func(c typeset.Color) bool { return c.R > 0.99 && c.G < 0.01 && c.B < 0.01 }
	var out []float64
	var walk func([]typeset.Fragment, typeset.Matrix)
	walk = func(fs []typeset.Fragment, m typeset.Matrix) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Fill != nil && isRed(v.Fill.Color) || v.Stroke != nil && isRed(v.Stroke.Color) {
					for _, op := range v.Ops {
						out = append(out, m.F+op.P[0].Y)
					}
				}
			case *typeset.Group:
				tm := v.Transform
				if tm == (typeset.Matrix{}) {
					tm = typeset.Identity
				}
				walk(v.Content, typeset.Matrix{A: 1, D: 1, E: m.E + tm.E, F: m.F + tm.F})
			}
		}
	}
	walk(res.Pages[n-1].Content, typeset.Identity)
	return out
}
