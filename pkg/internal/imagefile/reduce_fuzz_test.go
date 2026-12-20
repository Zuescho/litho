package imagefile

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// FuzzReadReduced feeds arbitrary bytes to the reduced read under a small
// pixel cap. The contract is crash-freedom and the cap: every input either
// reads to a picture of at most the cap's pixels, charged as it says, or
// returns an error carrying a sentinel.
func FuzzReadReduced(f *testing.F) {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	var p, j bytes.Buffer
	if err := png.Encode(&p, img); err != nil {
		f.Fatal(err)
	}
	g := image.NewGray(image.Rect(0, 0, 40, 30))
	for i := range g.Pix {
		g.Pix[i] = byte(i)
	}
	if err := jpeg.Encode(&j, g, nil); err != nil {
		f.Fatal(err)
	}
	for _, data := range [][]byte{p.Bytes(), j.Bytes()} {
		f.Add(data)
		f.Add(data[:len(data)/2])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, mem, end := budgetOf(models.Limits{MaxImagePixels: 64, MaxConvertMemoryBytes: 64 << 20})
		defer end()
		got, _, charged, err := ReadReduced(ctx, data)
		if err != nil {
			if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnreducible) && !errors.Is(err, limits.ErrMemoryBudget) {
				t.Fatalf("error without a sentinel: %v", err)
			}
			if mem.Held() != 0 {
				t.Fatalf("a failed read leaves %d bytes charged", mem.Held())
			}
			return
		}
		b := got.Bounds()
		if b.Dx()*b.Dy() > 64 || b.Dx() < 1 || b.Dy() < 1 {
			t.Fatalf("a %dx%d picture under a 64-pixel cap", b.Dx(), b.Dy())
		}
		if mem.Held() != charged || charged != int64(b.Dx()*b.Dy())*limits.PixelCost(got.ColorModel()) {
			t.Fatalf("%d bytes held, %d charged for a %dx%d %T", mem.Held(), charged, b.Dx(), b.Dy(), got)
		}
		_ = color.NRGBAModel.Convert(got.At(0, 0))
	})
}
