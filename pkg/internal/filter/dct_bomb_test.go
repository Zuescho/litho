package filter

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/filter/dct"
)

// TestDecodeDCT_RefusesAFramePastItsSamplesUnread pins that a JPEG frame
// past the sample cap is refused from its header, before image/jpeg
// allocates it: a 4,096 by 4,096 gray frame whose scan ends at once cost 16
// MiB before image/jpeg failed on it, and a 65,535 by 65,535 one 4 GiB.
//
// Not parallel, so no other test allocates while the heap is measured.
func TestDecodeDCT_RefusesAFramePastItsSamplesUnread(t *testing.T) {
	data := imagetest.JPEGBomb()
	sof := bytes.Index(data, []byte{0xFF, 0xC0})
	// Lf, then P before Y and X (ITU-T T.81, B.2.2).
	copy(data[sof+5:], []byte{0x10, 0x00, 0x10, 0x00})

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := decodeDCT(context.Background(), data, nil, nil, 1<<20)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, dct.ErrLimit) {
		t.Errorf("a 4096x4096 frame under a cap of 2^20 samples: %v, want dct.ErrLimit", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("refusing it allocated %d bytes", n)
	}
}
