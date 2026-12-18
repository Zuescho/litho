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
