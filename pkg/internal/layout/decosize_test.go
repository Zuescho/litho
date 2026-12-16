package layout

import (
	"testing"
	"unsafe"
)

// TestDecoStaysInItsSizeClass holds a [deco], allocated in slices per
// decorating box, to the 112-byte size class of the allocator, and a
// [decoLine], built per line drawn, to 152 bytes: a field that crosses
// either costs every decorated document, a new field belongs in their
// padding.
func TestDecoStaysInItsSizeClass(t *testing.T) {
	if n := unsafe.Sizeof(deco{}); n > 112 {
		t.Errorf("a deco is %d bytes, past its 112-byte size class", n)
	}
	if n := unsafe.Sizeof(decoLine{}); n > 152 {
		t.Errorf("a decoLine is %d bytes, past 152", n)
	}
}
