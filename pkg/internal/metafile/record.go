package metafile

import (
	"encoding/binary"
	"math"
)

// rec reads the little-endian fields of one record ([MS-EMF] 1.3.2,
// [MS-WMF] 1.3.4). A read past the record's bytes returns zero and marks
// the record bad, so a handler reads every field it needs and checks bad
// once before it acts.
type rec struct {
	b   []byte
	bad bool
}

// has reports whether n bytes from off lie in the record, marking it bad
// when they do not.
func (r *rec) has(off, n int) bool {
	if off < 0 || n < 0 || off > len(r.b) || n > len(r.b)-off {
		r.bad = true
		return false
	}
	return true
}

func (r *rec) u8(off int) uint8 {
	if !r.has(off, 1) {
		return 0
	}
	return r.b[off]
}

func (r *rec) u16(off int) uint16 {
	if !r.has(off, 2) {
		return 0
	}
	return binary.LittleEndian.Uint16(r.b[off:])
}

func (r *rec) i16(off int) int16 { return int16(r.u16(off)) } //nolint:gosec // a two's complement field read as signed

func (r *rec) u32(off int) uint32 {
	if !r.has(off, 4) {
		return 0
	}
	return binary.LittleEndian.Uint32(r.b[off:])
}

func (r *rec) i32(off int) int32 { return int32(r.u32(off)) } //nolint:gosec // a two's complement field read as signed

// f32 reads an IEEE 754 single, 0 for one that is not finite.
func (r *rec) f32(off int) float64 {
	v := float64(math.Float32frombits(r.u32(off)))
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// bytes returns the n bytes from off, nil and the record marked bad when
// they are not all there.
func (r *rec) bytes(off, n int) []byte {
	if !r.has(off, n) {
		return nil
	}
	return r.b[off : off+n]
}

// span returns the n bytes at the offset and of the length a record states
// as unsigned fields, nil and the record marked bad when they are not all
// there.
func (r *rec) span(off, n uint32) []byte {
	if uint64(off)+uint64(n) > uint64(len(r.b)) {
		r.bad = true
		return nil
	}
	return r.b[off : off+n]
}
