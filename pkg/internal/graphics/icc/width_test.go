package icc

import (
	"errors"
	"testing"
)

// TestLutABOffsetsNearIntFail pins that a lutAtoBType or lutBtoAType tag
// whose matrix or CLUT offset lies just below 2^31 is malformed where int
// is 32 bits as where it is 64: offset plus the 48 bytes of a matrix, or
// the 20 of a CLUT header, wraps a 32-bit int to a negative end that
// passes the bounds check.
func TestLutABOffsetsNearIntFail(t *testing.T) {
	t.Parallel()

	b := make([]byte, 64)
	if _, err := readABMatrix(b, 0x7FFFFFF0, "lutAtoBType"); !errors.Is(err, ErrMalformed) {
		t.Errorf("readABMatrix = %v, want ErrMalformed", err)
	}
	if _, err := readABCLUT(b, 0x7FFFFFF0, 3, 3); !errors.Is(err, ErrMalformed) {
		t.Errorf("readABCLUT = %v, want ErrMalformed", err)
	}
}
