package typeset

import (
	"testing"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// glyphSize is the size of a [Glyph], in bytes. Every glyph of every line
// holds one: a glyph of 24 bytes makes the glyphs of a document half as
// large again.
const glyphSize = 16

// TestGlyph_FitsItsSize locks a glyph within [glyphSize] bytes, and a
// run within the [limits.RunCost] the budget charges it, a size class of
// the allocator whose next class is 224.
func TestGlyph_FitsItsSize(t *testing.T) {
	t.Parallel()
	if size := unsafe.Sizeof(Glyph{}); size > glyphSize {
		t.Errorf("Glyph is %d bytes, past %d: what few glyphs need goes into their run", size, glyphSize)
	}
	if size := unsafe.Sizeof(Text{}); size > limits.RunCost {
		t.Errorf("Text is %d bytes, past its cost of %d", size, limits.RunCost)
	}
}
