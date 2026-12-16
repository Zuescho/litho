package metafile

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestDIBDecode_ChargesAnEmbeddedPicture locks that the PNG picture a
// BI_PNG bitmap embeds is charged while it decodes, beside the bitmap's
// pixels its caller charged: under a budget that holds the pixels alone
// the bitmap is refused, and one that holds both leaves only the pixels
// charged.
func TestDIBDecode_ChargesAnEmbeddedPicture(t *testing.T) {
	t.Parallel()
	const w, h = 256, 256
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	d := &dib{w: w, h: h, compress: biPNG, bits: buf.Bytes()}
	for _, tc := range []struct {
		budget int64
		fits   bool
	}{{w*h*4 + 1<<10, false}, {2*w*h*4 + 1<<10, true}} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: tc.budget})
		if err := mem.Charge(w*h*4, "bitmap"); err != nil {
			t.Fatal(err)
		}
		_, err := d.decode(ctx, false)
		if tc.fits != (err == nil) || !tc.fits && !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("budget %d: %v", tc.budget, err)
		}
		if tc.fits && mem.Held() != w*h*4 {
			t.Errorf("budget %d: %d bytes held", tc.budget, mem.Held())
		}
		done()
	}
}
