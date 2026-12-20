package pdf

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestWriter_WithImageRecompression_RecompressesAnImagePastThePixelBudget
// pins that an image past MaxImagePixels is recompressed, read a row at a
// time, to the bytes it gets under a larger budget, where it was left as it
// was.
func TestWriter_WithImageRecompression_RecompressesAnImagePastThePixelBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const w, h = 300, 200
	src := rgbImagePDF(t, w, h)
	write := func(lim models.Limits) []byte {
		writer := NewWriter(openColorPDF(t, src, WithLimits(lim)), WithFullRewrite(), WithImageRecompression())
		t.Cleanup(func() { _ = writer.Close() })
		var out bytes.Buffer
		if err := writer.WriteTo(ctx, &out); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	whole := write(models.Limits{})
	rows := write(models.Limits{MaxImagePixels: w * h / 10})
	plain := func() []byte {
		writer := NewWriter(openColorPDF(t, src), WithFullRewrite())
		t.Cleanup(func() { _ = writer.Close() })
		var out bytes.Buffer
		if err := writer.WriteTo(ctx, &out); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}()
	if len(whole) >= len(plain) {
		t.Fatalf("recompressed %d bytes, not smaller than the %d of the plain rewrite", len(whole), len(plain))
	}
	if !bytes.Equal(rows, whole) {
		t.Errorf("past the pixel budget: %d bytes, want the %d bytes written under the default budget", len(rows), len(whole))
	}
}
