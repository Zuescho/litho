package filter

import (
	"bytes"
	"errors"
	"testing"
)

// TestPredictorRowsReadTheSameOnEveryWidth pins that a predictor layout
// whose row bits pass 2^31 - 1 is measured in bytes where int is 32 bits as
// where it is 64. /Columns 2^28 of 8 bits made a 32-bit int wrap to a
// negative row, and the TIFF predictor sliced its data out of range; 2^29
// + 1 columns made a row of one byte, and the stream decoded under it.
func TestPredictorRowsReadTheSameOnEveryWidth(t *testing.T) {
	t.Parallel()

	data := []byte{1, 2, 3, 4}
	got, err := applyTIFFPredictor(data, &predictorParams{Predictor: 2, Columns: 1 << 28, Colors: 1, BitsPerComponent: 8})
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("TIFF predictor over rows of 2^28 bytes = %v, %v; want the data as it is", got, err)
	}
	for _, p := range []predictorParams{
		{Columns: 1<<29 + 1, Colors: 1, BitsPerComponent: 8},
		{Columns: 1 << 28, Colors: 3, BitsPerComponent: 4},
		{Columns: 13, Colors: 3, BitsPerComponent: 2},
		{Columns: -3, Colors: 2, BitsPerComponent: 8},
	} {
		samples, rowBytes, err := predictorRow(&p)
		want := (int64(p.Columns)*int64(p.Colors)*int64(p.BitsPerComponent) + 7) / 8
		if err != nil || int64(samples) != int64(p.Columns)*int64(p.Colors) || int64(rowBytes) != want {
			t.Errorf("predictorRow(%+v) = %d, %d, %v; want %d bytes", p, samples, rowBytes, err, want)
		}
	}
	if _, _, err := predictorRow(&predictorParams{Columns: 1 << 30, Colors: 1 << 30, BitsPerComponent: 8}); !errors.Is(err, ErrUnsupportedPredictor) && int64(^uint(0)>>1) == 1<<31-1 {
		t.Errorf("predictorRow of 2^60 samples = %v, want ErrUnsupportedPredictor", err)
	}
	for _, tc := range []struct{ i, bpc, byteIdx, shift int }{
		{1 << 29, 4, 1 << 28, 4},
		{1<<29 + 1, 4, 1 << 28, 0},
		{1<<30 + 3, 2, 1 << 28, 0},
		{5, 1, 0, 2},
	} {
		if b, s := samplePos(tc.i, tc.bpc); b != tc.byteIdx || s != tc.shift {
			t.Errorf("samplePos(%d, %d) = %d, %d; want %d, %d", tc.i, tc.bpc, b, s, tc.byteIdx, tc.shift)
		}
	}
}
