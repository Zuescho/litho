package ber

import (
	"bytes"
	"errors"
	"testing"
)

// TestToDER pins the re-encoding: indefinite and long lengths become the
// minimal definite ones, the chunks of an OCTET STRING are joined, a DER value
// comes back unchanged, and what follows the value is returned unread.
func TestToDER(t *testing.T) {
	t.Parallel()
	long := bytes.Repeat([]byte{0xAA}, 200)
	for _, tt := range []struct {
		name          string
		in, out, rest []byte
		err           error
	}{
		{name: "an indefinite sequence", in: []byte{0x30, 0x80, 0x02, 0x01, 0x05, 0x00, 0x00}, out: []byte{0x30, 0x03, 0x02, 0x01, 0x05}},
		{name: "nested indefinite values", in: []byte{0x30, 0x80, 0x31, 0x80, 0x05, 0x00, 0x00, 0x00, 0x00, 0x00}, out: []byte{0x30, 0x04, 0x31, 0x02, 0x05, 0x00}},
		{name: "an indefinite value in a definite one", in: []byte{0x30, 0x04, 0x31, 0x80, 0x00, 0x00, 0x02, 0x00}, out: []byte{0x30, 0x02, 0x31, 0x00}, rest: []byte{0x02, 0x00}},
		{name: "a length longer than it need be", in: []byte{0x04, 0x81, 0x01, 0xAA}, out: []byte{0x04, 0x01, 0xAA}},
		{name: "a length of two octets", in: append([]byte{0x30, 0x80, 0x04, 0x81, 200}, append(bytes.Clone(long), 0, 0)...), out: append([]byte{0x30, 0x81, 203, 0x04, 0x81, 200}, long...)},
		{name: "DER", in: []byte{0x30, 0x03, 0x02, 0x01, 0x05}, out: []byte{0x30, 0x03, 0x02, 0x01, 0x05}},
		{name: "a high tag number", in: []byte{0x7f, 0x81, 0x01, 0x80, 0x05, 0x00, 0x00, 0x00}, out: []byte{0x7f, 0x81, 0x01, 0x02, 0x05, 0x00}},
		{name: "padding after the value", in: []byte{0x30, 0x80, 0x00, 0x00, 0x00, 0x00}, out: []byte{0x30, 0x00}, rest: []byte{0x00, 0x00}},
		{name: "a chunked string", in: []byte{0x24, 0x80, 0x04, 0x01, 0xAA, 0x04, 0x02, 0xBB, 0xCC, 0x00, 0x00}, out: []byte{0x04, 0x03, 0xAA, 0xBB, 0xCC}},
		{name: "chunks of chunks", in: []byte{0x24, 0x08, 0x24, 0x03, 0x04, 0x01, 0xAA, 0x04, 0x01, 0xBB}, out: []byte{0x04, 0x02, 0xAA, 0xBB}},
		{name: "a long chunk", in: append([]byte{0x24, 0x80, 0x04, 0x81, 200}, append(bytes.Clone(long), 0, 0)...), out: append([]byte{0x04, 0x81, 200}, long...)},
		{name: "a chunked string of no chunk", in: []byte{0x24, 0x80, 0x00, 0x00}, out: []byte{0x04, 0x00}},
		{name: "a tagged constructed string", in: []byte{0xA0, 0x80, 0x04, 0x01, 0xAA, 0x00, 0x00}, out: []byte{0xA0, 0x03, 0x04, 0x01, 0xAA}},
		{name: "a chunk of another type", in: []byte{0x24, 0x80, 0x02, 0x01, 0x05, 0x00, 0x00}, err: ErrMalformed},
		{name: "nothing", err: ErrMalformed},
		{name: "no end of contents", in: []byte{0x30, 0x80, 0x02, 0x01, 0x05}, err: ErrMalformed},
		{name: "a truncated value", in: []byte{0x30, 0x80, 0x02, 0x01}, err: ErrMalformed},
		{name: "a primitive indefinite value", in: []byte{0x04, 0x80, 0x00, 0x00}, err: ErrMalformed},
		{name: "a length past the input", in: []byte{0x04, 0x05, 0xAA}, err: ErrMalformed},
		{name: "a length of 4 GiB", in: []byte{0x04, 0x84, 0xFF, 0xFF, 0xFF, 0xFF, 0xAA}, err: ErrMalformed},
		{name: "a length of five octets", in: []byte{0x04, 0x85, 0, 0, 0, 0, 1, 0xAA}, err: ErrMalformed},
		{name: "a long tag number", in: []byte{0x1f, 0x81, 0x81, 0x81, 0x81, 0x01, 0x00}, err: ErrLimit},
		{name: "a nesting at the cap", in: nested(MaxDepth), out: nestedDER(MaxDepth)},
		{name: "a nesting over the cap", in: nested(MaxDepth + 1), err: ErrLimit},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rest, err := ToDER(tt.in)
			if !errors.Is(err, tt.err) {
				t.Fatalf("ToDER: err = %v, want %v", err, tt.err)
			}
			if err != nil {
				return
			}
			if !bytes.Equal(got, tt.out) || !bytes.Equal(rest, tt.rest) {
				t.Errorf("ToDER = % x, % x; want % x, % x", got, rest, tt.out, tt.rest)
			}
		})
	}
}

// nested returns depth indefinite sequences around an empty one.
func nested(depth int) []byte {
	return append(bytes.Repeat([]byte{0x30, 0x80}, depth+1), make([]byte, 2*(depth+1))...)
}

// nestedDER is the DER encoding of nested(depth).
func nestedDER(depth int) []byte {
	der := []byte{0x30, 0x00}
	for range depth {
		der = insertLength(append([]byte{0x30}, der...), 1)
	}
	return der
}
