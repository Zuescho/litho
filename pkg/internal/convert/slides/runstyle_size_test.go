package slides

import (
	"testing"
	"unsafe"
)

// TestRunStyleStaysInItsSizeClass holds a [RunStyle], copied per run and
// per paragraph's runs, to the 256-byte size class of the allocator: a
// new field belongs in its padding.
func TestRunStyleStaysInItsSizeClass(t *testing.T) {
	if n := unsafe.Sizeof(RunStyle{}); n > 256 {
		t.Errorf("a RunStyle is %d bytes, past its 256-byte size class", n)
	}
}
