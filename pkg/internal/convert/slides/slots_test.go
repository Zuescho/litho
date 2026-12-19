package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestSlotNodes_EastAsianFace sets a run's East Asian characters in its
// a:ea typeface and the rest, spaces between ideographs included, in its
// a:latin one, the curly quotation marks East Asian in Chinese and
// Japanese text alone (see eastAsianChar).
func TestSlotNodes_EastAsianFace(t *testing.T) {
	rs := &RunStyle{Families: []string{"Courier New", "MS Gothic", "Comic Sans MS"}, EastAsian: 2, ComplexScript: 3}
	st := &css.Style{FontFamilies: families(rs.Families)}
	tests := []struct {
		text, lang string
		want       []string
		ea         []bool
	}{
		{"中 文", "en-US", []string{"中", " ", "文"}, []bool{true, false, true}},
		{"中123§°", "en-US", []string{"中", "123", "§°"}, []bool{true, false, true}},
		{"中…→①●", "en-US", []string{"中", "…→", "①●"}, []bool{true, false, true}},
		{"中“文”", "en-US", []string{"中", "“", "文", "”"}, []bool{true, false, true, false}},
		{"中“文”", "zh-CN", []string{"中“文”"}, []bool{true}},
	}
	for _, tt := range tests {
		nodes := slotNodes(st, tt.text, rs, tt.lang)
		if len(nodes) != len(tt.want) {
			t.Errorf("%q %s: %d nodes, want %d", tt.text, tt.lang, len(nodes), len(tt.want))
			continue
		}
		for i, n := range nodes {
			ea := n.Style.FontFamilies[0] == "MS Gothic"
			if n.Text != tt.want[i] || ea != tt.ea[i] {
				t.Errorf("%q %s: node %d %q East Asian %v, want %q %v", tt.text, tt.lang, i, n.Text, ea, tt.want[i], tt.ea[i])
			}
		}
	}
}

// TestSlotNodes_OneSlotAllocatesNothing returns no nodes, allocating
// nothing, for a run whose characters all take its Latin typeface or that
// names no East Asian typeface of its own.
func TestSlotNodes_OneSlotAllocatesNothing(t *testing.T) {
	st := &css.Style{}
	split := &RunStyle{Families: []string{"Calibri", "MS Gothic"}, EastAsian: 2}
	same := &RunStyle{Families: []string{"MS Gothic"}, EastAsian: 1}
	for _, tc := range []struct {
		rs   *RunStyle
		text string
	}{
		{split, "Quarterly results, 2026 – “final” draft…"},
		{same, "中文の見出し"},
	} {
		if n := slotNodes(st, tc.text, tc.rs, "en-US"); n != nil {
			t.Errorf("%q: %d nodes, want none", tc.text, len(n))
		}
		if a := testing.AllocsPerRun(100, func() { slotNodes(st, tc.text, tc.rs, "en-US") }); a != 0 {
			t.Errorf("%q: %v allocations, want 0", tc.text, a)
		}
	}
}
