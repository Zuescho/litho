package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestLineRuleMultiple_SlackAtPageEnd lets the room a proportional line
// spacing adds below the glyphs of a page's last line hang past the page
// cut, as Writer does: the line stays on the page when its glyphs fit,
// and the next line starts at the next page's top. A CSS line height, or
// glyphs that do not fit, move the line down.
func TestLineRuleMultiple_SlackAtPageEnd(t *testing.T) {
	tests := []struct {
		name  string
		rule  css.LineRule
		pageH float64
		page1 []string
		page2 float64
	}{
		{"office", css.LineRuleMultiple, 50, []string{"a", "b", "c"}, 0},
		{"glyphs past the cut", css.LineRuleMultiple, 45, []string{"a", "b"}, 0},
		{"css", css.LineRuleCSS, 50, []string{"a", "b"}, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := func(s *css.Style) {
				s.LineRule = tt.rule
				s.LineHeight = css.Dimension{Kind: css.Number, Value: 2}
				s.Widows, s.Orphans = 1, 1
			}
			res := run(t, doc(el(sty(m, width(10)), txt(sty(m), "a b c d"))), page(20, tt.pageH))
			got, _ := lineTexts(res, 1)
			if len(got) != len(tt.page1) {
				t.Fatalf("page 1 lines %q, want %q", got, tt.page1)
			}
			for i := range got {
				if trimSpaces(got[i]) != tt.page1[i] {
					t.Fatalf("page 1 lines %q, want %q", got, tt.page1)
				}
			}
			_, pos := lineTexts(res, 2)
			// The glyphs of the first line of page 2 sit at the line's
			// top, plus the half-leading under the CSS rule.
			if len(pos) == 0 || !near(pos[0][1], tt.page2+8) {
				t.Errorf("page 2 lines at %v, want the first baseline at %v", pos, tt.page2+8)
			}
		})
	}
}

// TestLayout_TrailingSlack reports the room a proportional line spacing
// adds under the glyphs of a box's last line when that line ends the
// box, through its last paragraph: none under a CSS line height, nor
// when padding lies under the line.
func TestLayout_TrailingSlack(t *testing.T) {
	tests := []struct {
		name string
		rule css.LineRule
		pad  float64
		want float64
	}{
		{"office", css.LineRuleMultiple, 0, 1},
		{"css", css.LineRuleCSS, 0, 0},
		{"padding under the line", css.LineRuleMultiple, 2, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := func(s *css.Style) {
				s.LineRule = tt.rule
				s.LineHeight = css.Dimension{Kind: css.Number, Value: 2}
			}
			p := func(s *css.Style) { s.Padding[css.Bottom] = css.Pts(tt.pad) }
			b := el(sty(width(10)), el(sty(m), txt(sty(m), "a")), el(sty(m, p), txt(sty(m), "b")))
			b.ID = "b"
			res := run(t, doc(b), page(20, 100))
			r := res.Extents["b"]
			got := res.TrailingSlack["b"]
			// The slack of a line at twice its text's height is that height:
			// half of each line.
			want := tt.want * r.Height / 4
			if tt.pad > 0 || tt.rule == css.LineRuleCSS {
				want = 0
			}
			if !near(got, want) {
				t.Errorf("trailing slack %v, want %v (box %+v)", got, want, r)
			}
		})
	}
}

// TestTableCell_WriterLeavesOutTrailingSlack sizes a cell whose last line
// is a Writer paragraph's at a proportional spacing without the room the
// spacing adds under that line under Options.CellSlackOut, and keeps it
// otherwise and for a paragraph laid out by CSS's rules.
func TestTableCell_WriterLeavesOutTrailingSlack(t *testing.T) {
	cellH := func(writer, out bool, lines string) float64 {
		m := func(s *css.Style) {
			s.LineRule = css.LineRuleMultiple
			s.LineHeight = css.Dimension{Kind: css.Number, Value: 2}
			s.WriterLines = writer
		}
		c := part(css.TableCell, nil, el(sty(m, width(4)), txt(sty(m), lines)))
		c.ID = "c"
		res := runWith(t, doc(table(nil, tr(nil, c))), Options{Page: page(40, 100), CellSlackOut: out})
		return res.Extents["c"].Height
	}
	one, two := cellH(true, true, "a"), cellH(true, true, "a a a a")
	css1, css2 := cellH(false, true, "a"), cellH(false, true, "a a a a")
	kept := cellH(true, false, "a")
	// A line at twice its text's height: a Writer cell of one line is
	// that text's height, one of several lines its last line's half
	// less than CSS's.
	if !near(one, css1/2) || !near(two, css2-css1/2) || css2 <= css1 || !near(kept, css1) {
		t.Errorf("Writer cells %v and %v (%v without the option), CSS cells %v and %v", one, two, kept, css1, css2)
	}
}
