package recolor

import "testing"

// TestRawRowBytesReadTheSameOnEveryWidth pins that a row of 100,000,000
// RGB pixels at 8 bits takes its 300,000,000 bytes where int is 32 bits as
// where it is 64: its 2.4 billion bits, formed in a 32-bit int, wrapped to
// a negative row, and the conversion sliced its samples out of range.
func TestRawRowBytesReadTheSameOnEveryWidth(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ width, comps, bpc int }{
		{100_000_000, 3, 8},
		{33_554_432, 4, 16},
		{1<<29 + 5, 1, 1},
		{9, 3, 2},
	} {
		r := rawSamples{width: tc.width, comps: tc.comps, bpc: tc.bpc}
		want := (int64(tc.width)*int64(tc.comps)*int64(tc.bpc) + 7) / 8
		if got := r.rowBytes(); int64(got) != want {
			t.Errorf("rowBytes of %d x %d at %d bits = %d, want %d", tc.width, tc.comps, tc.bpc, got, want)
		}
	}
}
