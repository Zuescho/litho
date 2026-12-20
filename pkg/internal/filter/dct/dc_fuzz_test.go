package dct

import (
	"context"
	"errors"
	"os"
	"testing"
)

// FuzzDecodeDC feeds arbitrary data to the DC-only decoder. The contract is
// crash-freedom: every input either decodes to one sample a component for
// each 8 x 8 box of the frame, the blocks within the cap, or returns an
// error carrying a sentinel.
func FuzzDecodeDC(f *testing.F) {
	for _, name := range []string{"progressive", "restart", "cmyk_adobe"} {
		data, err := os.ReadFile("testdata/" + name + ".jpg")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
		f.Add(data[:len(data)/2])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		dc, err := DecodeDC(context.Background(), data, -1, fuzzSmallSamples)
		if err != nil {
			if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrLimit) {
				t.Fatalf("error without a sentinel: %v", err)
			}
			return
		}
		if dc.Width != ceilDiv(dc.FullWidth, 8) || dc.Height != ceilDiv(dc.FullHeight, 8) || len(dc.Samples) != dc.Width*dc.Height*dc.Components {
			t.Fatalf("%d samples for %d components of %dx%d, the eighth of %dx%d", len(dc.Samples), dc.Components, dc.Width, dc.Height, dc.FullWidth, dc.FullHeight)
		}
		if int64(dc.Width)*int64(dc.Height) > fuzzSmallSamples {
			t.Fatalf("%dx%d reduced pixels under a %d-block cap", dc.Width, dc.Height, int64(fuzzSmallSamples))
		}
	})
}
