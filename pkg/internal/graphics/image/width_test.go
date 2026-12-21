package image

import "testing"

// TestPackedRowsReadTheSameOnEveryWidth pins that a row whose bits pass
// 2^31 - 1 while its bytes do not, 50,000,000 pixels of 12 colorants at 4
// bits, is measured in bytes where int is 32 bits as where it is 64: the
// bits formed in a 32-bit int wrap to a negative row, which passed the
// length check and sliced the data out of range.
func TestPackedRowsReadTheSameOnEveryWidth(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ width, spp, bpc int }{
		{50_000_000, 12, 4},
		{1 << 28, 1, 8},
		{1<<28 + 3, 3, 2},
		{7, 3, 1},
		{0, 4, 16},
	} {
		perRow, rowBytes, ok := packedRow(tc.width, tc.spp, tc.bpc)
		want := (int64(tc.width)*int64(tc.spp)*int64(tc.bpc) + 7) / 8
		if !ok || int64(perRow) != int64(tc.width)*int64(tc.spp) || int64(rowBytes) != want {
			t.Errorf("packedRow(%d, %d, %d) = %d, %d, %t; want %d bytes", tc.width, tc.spp, tc.bpc, perRow, rowBytes, ok, want)
		}
	}
	if _, err := unpackSamples([]byte{0}, 50_000_000, 1, 12, 4, true); err == nil {
		t.Error("unpackSamples read one byte as a row of 300,000,000")
	}
}
