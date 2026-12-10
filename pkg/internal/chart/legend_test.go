package chart

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
)

// sizedEntries returns legend entries of the given line counts, lineH
// points a line.
func sizedEntries(lineH float64, lines ...int) []legendEntry {
	out := make([]legendEntry, len(lines))
	for i, n := range lines {
		out[i] = legendEntry{label: &block{h: float64(n) * lineH, lines: make([]text.Line, n)}}
	}
	return out
}

// TestOfficeSizedRows_TallestOfAll locks the bands of a sized Office
// legend to the tallest entry of the legend, kept or not.
//
// # Corpus evidence
//
//   - probe, pptx: nine 14 pt Arial entries, the fourth on two lines, keep
//     one in 46.8 pt and two in 57.8 and 79.9 pt; with the ninth on two
//     lines, one in 46.8 pt and two in 68.9 pt.
func TestOfficeSizedRows_TallestOfAll(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []int
		h     float64
		want  int
	}{
		{"the fourth on two lines in 46.8 pt", []int{1, 1, 1, 2, 1, 1, 1, 1, 1}, 46.79, 1},
		{"the fourth on two lines in 57.8 pt", []int{1, 1, 1, 2, 1, 1, 1, 1, 1}, 57.8, 2},
		{"the fourth on two lines in 79.9 pt", []int{1, 1, 1, 2, 1, 1, 1, 1, 1}, 79.82, 2},
		{"the ninth on two lines in 46.8 pt", []int{1, 1, 1, 1, 1, 1, 1, 1, 2}, 46.79, 1},
		{"the ninth on two lines in 68.9 pt", []int{1, 1, 1, 1, 1, 1, 1, 1, 2}, 68.81, 2},
	} {
		if got := officeSizedRows(sizedEntries(16.1, tc.lines...), tc.h, 14); got != tc.want {
			t.Errorf("%s: kept %d, want %d", tc.name, got, tc.want)
		}
	}
}
