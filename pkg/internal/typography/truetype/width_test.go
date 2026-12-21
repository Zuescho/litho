package truetype

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// TestCmapFormat12GroupsPastAnIntFail pins that a format 12 subtable whose
// group count times 12 bytes passes 2^31 - 1 fails as a truncated one where
// int is 32 bits as where it is 64: 2^29 groups make 2^31 bytes, which a
// 32-bit int wraps to a negative size that passes the length check.
func TestCmapFormat12GroupsPastAnIntFail(t *testing.T) {
	t.Parallel()

	data := make([]byte, 16)
	binary.BigEndian.PutUint16(data, 12)
	binary.BigEndian.PutUint32(data[12:], 1<<29)
	if _, err := parseCmapFormat12(context.Background(), data); !errors.Is(err, ErrInvalidFont) {
		t.Fatalf("parseCmapFormat12 = %v, want ErrInvalidFont", err)
	}
}
