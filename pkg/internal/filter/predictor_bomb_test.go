package filter

import (
	"bytes"
	"runtime"
	"testing"
)

// TestPNGPredictor_HoldsNoMoreThanItsData pins that data shorter than the
// row its /Columns state is reversed within its own bytes: ten bytes under
// /Columns 2^24 once allocated three rows of 16 MiB, and /Columns 2^30
// three of 1 GiB. Its samples come out as over the whole row.
//
// Not parallel, so no other test allocates while the heap is measured.
func TestPNGPredictor_HoldsNoMoreThanItsData(t *testing.T) {
	data := []byte{1, 10, 20, 30, 40, 50, 60, 70, 80, 90} // Sub
	want := []byte{10, 30, 60, 100, 150, 210, 24, 104, 194}
	narrow, err := applyPNGPredictor(data, &predictorParams{Predictor: 15, Columns: 9, Colors: 1, BitsPerComponent: 8})
	if err != nil || !bytes.Equal(narrow, want) {
		t.Fatalf("one row of 9 columns = %v, %v; want %v", narrow, err, want)
	}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := applyPNGPredictor(data, &predictorParams{Predictor: 15, Columns: 1 << 24, Colors: 1, BitsPerComponent: 8})
	runtime.ReadMemStats(&after)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("a partial row of 2^24 columns = %v, %v; want %v", got, err, want)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
		t.Errorf("reversing %d bytes allocated %d bytes", len(data), n)
	}
}
