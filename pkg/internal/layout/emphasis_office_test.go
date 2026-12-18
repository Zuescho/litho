package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestWordMarkOf draws Word's emphasis marks under Word's rules alone, by
// mark and side ([wordMarkOf]).
func TestWordMarkOf(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mark  string
		pos   css.EmphasisPosition
		rules int
		want  *wordMark
	}{
		{"．", css.EmphasisOver, 15, &wordDot},
		{"、", css.EmphasisOver, 15, &wordComma},
		{"˚", css.EmphasisOver, 15, &wordCircle},
		{"．", css.EmphasisUnder, 15, &wordUnderDot},
		{"•", css.EmphasisOver, 15, nil},
		{"．", css.EmphasisOver, 0, nil},
		{"", css.EmphasisOver, 15, nil},
	} {
		st := css.Style{TextEmphasisMark: tc.mark, TextEmphasisPosition: tc.pos, WordRules: tc.rules}
		if got := wordMarkOf(&st); got != tc.want {
			t.Errorf("%q %v rules %d: %+v, want %+v", tc.mark, tc.pos, tc.rules, got, tc.want)
		}
	}
	if got := wordUnderDot.rise(11); got != -4.375 {
		t.Errorf("underDot rise at 11: %v, want -4.375", got)
	}
	if got := wordDot.rise(20); got != 20.25 {
		t.Errorf("dot rise at 20: %v, want 20.25", got)
	}
}

// TestWordMarks_OverPunctuation sets Word's marks over every character
// but the spaces, the full stop included, where CSS's rules skip
// punctuation ([takesMark]).
func TestWordMarks_OverPunctuation(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		rules int
		want  string
	}{
		{"word", 15, "．．．．"},
		{"css", 0, "．．．"},
	} {
		block := sty(func(s *css.Style) {
			s.FontSize = px(40)
			s.WordRules = c.rules
			s.TextEmphasisMark, s.TextEmphasisPosition = "．", css.EmphasisOver
		})
		res := run(t, el(sty(), el(block, txt(block, "XX X."))), page(600, 300))
		found := false
		for _, p := range texts(res, 1) {
			if p.text == c.want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no mark run %q in %v", c.name, c.want, texts(res, 1))
		}
	}
}
