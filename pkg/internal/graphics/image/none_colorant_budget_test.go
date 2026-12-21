package image

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

// TestDecodeImageNative_NoneColorantsHoldToTheSampleCap pins that a native
// read of an image over twelve None colorants at 16 bits, 24 bytes a
// pixel, is refused past the cap on the decoded samples of every image,
// four bytes a pixel of the pixel budget, before its short data is padded:
// a 512 by 512 image of one byte under a budget of 2^18 pixels once held
// 12 MiB, and one at the default budget of 100 million pixels 4.8 GB.
//
// Not parallel, so no other test allocates while the heap is measured.
func TestDecodeImageNative_NoneColorantsHoldToTheSampleCap(t *testing.T) {
	none := strings.Repeat("/None ", 12)
	dict := "/Type /XObject /Subtype /Image /Width 512 /Height 512 /BitsPerComponent 16" +
		" /ColorSpace [/DeviceN [" + none + "] /DeviceGray << /FunctionType 2 /Domain [0 1] /Range [0 1] /C0 [1] /C1 [0] /N 1 >>]"
	ctx, doc, stream := maskDoc(t, dict, []byte{0}, 1<<18)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := decodeImageInto(ctx, doc, "Im0", stream, colorContext{}, &NativeSamples{})
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("12 None colorants of 512x512 under a budget of 2^18 pixels: %v, want ErrImageTooLarge", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("refusing it allocated %d bytes", n)
	}
}
