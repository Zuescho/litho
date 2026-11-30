package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestInline_DecorationStyles locks how a run's underline style, heavy
// underline and double strike reach the layout's decoration (ECMA-376
// Part 1, 20.1.10.82 ST_TextUnderlineType, 20.1.10.79 ST_TextStrikeType).
func TestInline_DecorationStyles(t *testing.T) {
	t.Parallel()
	b := &builder{}
	ps := css.Initial()
	for _, tc := range []struct {
		name  string
		rs    RunStyle
		lines css.TextDecoration
		style css.DecorationStyle
		thick css.Dimension
	}{
		{"single", RunStyle{Size: 10, Underline: true}, css.Underline, css.DecorationSolid, css.Initial().TextDecorationThickness},
		{"heavy dotted", RunStyle{Size: 10, Underline: true, UnderlineStyle: css.DecorationDotted, UnderlineHeavy: true}, css.Underline, css.DecorationDotted, css.Pts(1)},
		{"double", RunStyle{Size: 10, Underline: true, UnderlineStyle: css.DecorationDouble}, css.Underline, css.DecorationDouble, css.Pts(0.4)},
		{"double strike", RunStyle{Size: 10, Strike: true, DoubleStrike: true}, css.LineThrough, css.DecorationDouble, css.Initial().TextDecorationThickness},
		{"underline with a line around it", RunStyle{Size: 30, Underline: true, UnderlineWidth: 3}, css.Underline, css.DecorationSolid, css.Pts(5)},
		{"heavy underline with a line around it", RunStyle{Size: 30, Underline: true, UnderlineHeavy: true, UnderlineWidth: 1}, css.Underline, css.DecorationSolid, css.Pts(4)},
		{"double strike under a wavy underline", RunStyle{Size: 10, Underline: true, UnderlineStyle: css.DecorationWavy, Strike: true, DoubleStrike: true}, css.Underline | css.LineThrough, css.DecorationWavy, css.Initial().TextDecorationThickness},
	} {
		st := b.inline(ps, &tc.rs, 1)
		if tc.rs.UnderlineWidth > 0 {
			// The line shows its colour once it covers the fill.
			rs := tc.rs
			fill, line := css.Color{B: 1, A: 1}, css.Color{G: 1, A: 1}
			rs.UnderlineColor, rs.UnderlineLineColor = fill, line
			want := line
			if rs.UnderlineHeavy {
				want = fill
			}
			if got := b.inline(ps, &rs, 1).TextDecorationColor; got != want {
				t.Errorf("%s: decoration colour %+v, want %+v", tc.name, got, want)
			}
		}
		if st.TextDecoration != tc.lines || st.TextDecorationStyle != tc.style || st.TextDecorationThickness != tc.thick {
			t.Errorf("%s: lines %v style %v thickness %+v, want %v %v %+v", tc.name, st.TextDecoration, st.TextDecorationStyle, st.TextDecorationThickness, tc.lines, tc.style, tc.thick)
		}
	}
}
