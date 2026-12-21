package ber

import (
	"bytes"
	"encoding/asn1"
	"testing"
)

// FuzzToDER feeds arbitrary bytes to [ToDER] and asserts it never panics, that
// its output is a fixed point encoding/asn1 reads as one value, and that what
// it leaves unread is the end of its input.
func FuzzToDER(f *testing.F) {
	f.Add([]byte{0x30, 0x80, 0x24, 0x80, 0x04, 0x01, 0xAA, 0x04, 0x01, 0xBB, 0x00, 0x00, 0x00, 0x00})
	f.Add([]byte{0x30, 0x80, 0x24, 0x80, 0x04, 0x01, 0xAA})
	f.Add([]byte{0x30, 0x03, 0x02, 0x01, 0x05, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, data []byte) {
		der, rest, err := ToDER(data)
		if err != nil {
			return
		}
		if !bytes.HasSuffix(data, rest) {
			t.Fatalf("ToDER leaves % x of % x", rest, data)
		}
		again, tail, err := ToDER(der)
		if err != nil || len(tail) != 0 || !bytes.Equal(again, der) {
			t.Fatalf("ToDER is not idempotent: % x, then % x, % x, %v", der, again, tail, err)
		}
		// encoding/asn1 reads fewer tag numbers than BER writes.
		var v asn1.RawValue
		if tail, err := asn1.Unmarshal(der, &v); data[0]&0x1f != 0x1f && (err != nil || len(tail) != 0) {
			t.Fatalf("encoding/asn1 on % x: %v, % x left", der, err, tail)
		}
	})
}
