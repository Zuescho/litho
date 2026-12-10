package chart

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestMeasure_OfficeKeepsJoinedWords breaks chart text under Office's
// rules at spaces and not after a hyphen-minus or a solidus between two
// letters, which LibreOffice's rules break after; a joined word wider than
// the room still breaks.
func TestMeasure_OfficeKeepsJoinedWords(t *testing.T) {
	st := TextStyle{Size: 10, Color: typeset.Black}
	widths := func(rules Rules, s string, maxW float64) []float64 {
		rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: &Chart{Rules: rules}}
		b := rd.measure(s, st, maxW)
		if b == nil {
			t.Fatalf("measure(%q) = nil", s)
		}
		var out []float64
		for _, l := range b.lines {
			out = append(out, math.Round(l.Width))
		}
		return out
	}
	tests := []struct {
		rules Rules
		in    string
		maxW  float64
		want  []float64
	}{
		{OfficeRules, "Investment Banking/Brokerage", 200, []float64{100, 170}},
		{LibreOfficeRules, "Investment Banking/Brokerage", 200, []float64{190, 90}},
		{OfficeRules, "TOTAL YEAR-TO-DATE", 130, []float64{50, 120}},
		{LibreOfficeRules, "TOTAL YEAR-TO-DATE", 130, []float64{110, 70}},
		{OfficeRules, "YEAR-TO-DATE", 90, []float64{80, 40}},
		{OfficeRules, "Weak/\nDissatisfied", 200, []float64{50, 120}},
		{OfficeRules, "Q-3 and Q-4", 200, []float64{110}},
	}
	for _, tc := range tests {
		if got := widths(tc.rules, tc.in, tc.maxW); !slices.Equal(got, tc.want) {
			t.Errorf("rules %d, %q in %g pt: lines %v, want %v", tc.rules, tc.in, tc.maxW, got, tc.want)
		}
	}
}
