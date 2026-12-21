package varfont

import (
	"encoding/binary"
	"errors"
	"testing"
)

// TestRecordArraysPastAnIntFail pins that a table whose record count times
// record size passes 2^31 - 1, which uint16 fields allow, fails as a table
// whose records do not fit, where int is 32 bits as where it is 64: the
// product formed in a 32-bit int wraps to a small or negative size that
// passes the bounds check, and the records are then read past the table.
func TestRecordArraysPastAnIntFail(t *testing.T) {
	t.Parallel()

	be := binary.BigEndian
	t.Run("fvar instances", func(t *testing.T) {
		t.Parallel()
		data := make([]byte, fvarHeaderSize+fvarAxisRecordSize)
		be.PutUint16(data[0:], 1)
		be.PutUint16(data[4:], fvarHeaderSize)
		be.PutUint16(data[8:], 1)
		be.PutUint16(data[10:], fvarAxisRecordSize)
		be.PutUint16(data[12:], 0xFFFF)
		be.PutUint16(data[14:], 0xFFFF)
		copy(data[fvarHeaderSize:], "wght")
		if _, err := ParseFvar(data); !errors.Is(err, ErrInvalid) {
			t.Fatalf("ParseFvar = %v, want ErrInvalid", err)
		}
	})
	t.Run("MVAR records", func(t *testing.T) {
		t.Parallel()
		data := make([]byte, 64)
		be.PutUint16(data[0:], 1)
		be.PutUint16(data[6:], 0xFFFF)
		be.PutUint16(data[8:], 0xFFFF)
		be.PutUint16(data[10:], 32)
		// An empty item variation store at 32, its region list at 40.
		be.PutUint16(data[32:], 1)
		be.PutUint32(data[34:], itemStoreHeaderSize)
		if _, err := parseMVAR(data, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("parseMVAR = %v, want ErrInvalid", err)
		}
	})
	t.Run("variation regions", func(t *testing.T) {
		t.Parallel()
		data := make([]byte, 64)
		be.PutUint16(data[0:], 1)
		be.PutUint32(data[2:], itemStoreHeaderSize)
		be.PutUint16(data[itemStoreHeaderSize:], 0xFFFF)
		be.PutUint16(data[itemStoreHeaderSize+2:], 0xFFFF)
		if _, err := parseItemStore(data, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("parseItemStore = %v, want ErrInvalid", err)
		}
	})
	t.Run("delta sets", func(t *testing.T) {
		t.Parallel()
		// 0xFFFF regions, all region 0, of 0x7FFF long words: 196,604
		// bytes a row, 0xFFFF rows.
		const n = 0xFFFF
		data := make([]byte, 8+itemDataHeaderSize+2*n+64)
		at := uint32(8)
		be.PutUint16(data[at:], 0xFFFF)
		be.PutUint16(data[at+2:], longWords|wordCountMask)
		be.PutUint16(data[at+4:], n)
		if _, err := parseItemData(data, at, 1); !errors.Is(err, ErrInvalid) {
			t.Fatalf("parseItemData = %v, want ErrInvalid", err)
		}
	})
}
