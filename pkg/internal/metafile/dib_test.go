package metafile

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/dib"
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
	header := le(uint32(40), int32(w), int32(h), uint16(1), uint16(0), uint32(5), uint32(0), int32(0), int32(0), uint32(0), uint32(0)) // BI_PNG
	d, err := dib.Parse(header, buf.Bytes(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		budget int64
		fits   bool
	}{{w*h*4 + 1<<10, false}, {2*w*h*4 + 1<<10, true}} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: tc.budget})
		if err := mem.Charge(w*h*4, "bitmap"); err != nil {
			t.Fatal(err)
		}
		_, err := decodeDIB(ctx, d, false)
		if tc.fits != (err == nil) || !tc.fits && !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("budget %d: %v", tc.budget, err)
		}
		if tc.fits && mem.Held() != w*h*4 {
			t.Errorf("budget %d: %d bytes held", tc.budget, mem.Held())
		}
		done()
	}
}
