package fontbuild

import (
	"encoding/binary"
	"slices"
)

// CIDStub builds a CID-keyed CFF program of one glyph, .notdef, whose
// charstring is notdef: the shape of the HiddenHorzOCR font Acrobat writes the
// text layer of a scan with. Its default advance is 1000.
func CIDStub(notdef []byte) []byte {
	number := func(v int) []byte {
		return binary.BigEndian.AppendUint32([]byte{29}, uint32(v)) //nolint:gosec // G115: offsets of a program of a few hundred bytes.
	}
	index := func(entries ...[]byte) []byte {
		if len(entries) == 0 {
			return []byte{0, 0}
		}
		out := []byte{0, byte(len(entries)), 4} //nolint:gosec // G115: at most two entries.
		at := uint32(1)
		out = binary.BigEndian.AppendUint32(out, at)
		for _, e := range entries {
			at += uint32(len(e)) //nolint:gosec // G115: entries of a few bytes.
			out = binary.BigEndian.AppendUint32(out, at)
		}
		return append(out, slices.Concat(entries...)...)
	}

	head := slices.Concat([]byte{1, 0, 4, 4}, index([]byte("HiddenHorzOCR")))
	names := slices.Concat(index([]byte("Adobe"), []byte("Identity")), index())
	charset := []byte{0}
	fdSelect := []byte{0, 0}
	charStrings := index(notdef)
	private := append(number(1000), 20) // defaultWidthX.

	top := func(charsetAt, fdSelectAt, charStringsAt, fdArrayAt int) []byte {
		return index(slices.Concat(
			number(391), number(392), number(0), []byte{12, 30}, // ROS.
			number(1), []byte{12, 34}, // CIDCount.
			number(charsetAt), []byte{15},
			number(fdSelectAt), []byte{12, 37},
			number(charStringsAt), []byte{17},
			number(fdArrayAt), []byte{12, 36},
		))
	}
	fdArray := func(privateAt int) []byte {
		return index(slices.Concat(number(len(private)), number(privateAt), []byte{18}))
	}

	charsetAt := len(head) + len(top(0, 0, 0, 0)) + len(names)
	fdSelectAt := charsetAt + len(charset)
	charStringsAt := fdSelectAt + len(fdSelect)
	fdArrayAt := charStringsAt + len(charStrings)
	privateAt := fdArrayAt + len(fdArray(0))

	return slices.Concat(head, top(charsetAt, fdSelectAt, charStringsAt, fdArrayAt), names,
		charset, fdSelect, charStrings, fdArray(privateAt), private)
}
