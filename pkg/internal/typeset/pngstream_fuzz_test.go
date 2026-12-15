package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"image/png"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// FuzzPNGImage feeds arbitrary bytes to PNGImage: a file it keeps is one
// image/png decodes, to the pixels the kept source decodes to; any other
// is left to the decoder with no error.
func FuzzPNGImage(f *testing.F) {
	valid := gradientPNG(f, 9, 7, color.RGBAModel)
	f.Add(valid)
	f.Add(valid[:len(valid)/2])
	f.Add(gradientPNG(f, 5, 3, color.GrayModel))
	f.Add(gradientPNG(f, 21, 4, paletteOf(5)))
	f.Fuzz(func(t *testing.T, data []byte) {
		src, ok, err := typeset.PNGImage(context.Background(), data, nil)
		if err != nil {
			if !errors.Is(err, typeset.ErrLimitExceeded) {
				t.Fatalf("error %v", err)
			}
			return
		}
		if !ok {
			return
		}
		want, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("kept a file image/png refuses: %v", err)
		}
		got, err := src.Decode(context.Background())
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		equalPixels(t, got, want)
	})
}
