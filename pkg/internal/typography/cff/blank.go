package cff

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"slices"
)

// AddBlankGlyphs returns the CID-keyed program data with a blank glyph for
// each CID of widths, which holds its advance in glyph space units. It takes
// only a program of one glyph, .notdef, that draws nothing: text shown with it
// then looks the same whether a CID selects .notdef or its own blank glyph. It
// fails with [ErrSubsetUnsupported] on any other program, on CID 0, or on an
// advance Type 2 charstrings cannot represent.
func AddBlankGlyphs(data []byte, widths map[uint16]float64) ([]byte, error) {
	src, err := readInPlaceSource(data)
	if err != nil {
		return nil, err
	}
	if src.fdSelect == nil || len(src.fds) != 1 || src.charsetOffset <= 2 || len(src.charStrings) != 1 || !drawsNothing(src.charStrings[0]) {
		return nil, fmt.Errorf("%w: not a CID-keyed program of one blank glyph", ErrSubsetUnsupported)
	}
	if len(widths) == 0 || len(widths) >= math.MaxUint16 {
		return nil, fmt.Errorf("%w: %d glyphs to add", ErrSubsetUnsupported, len(widths))
	}
	nominal := 0.0
	for _, e := range src.fds[0].private.entries {
		if e.op == opNominalWidthX && len(e.values) > 0 {
			nominal = e.values[len(e.values)-1]
		}
	}
	if math.IsNaN(nominal) || math.IsInf(nominal, 0) {
		return nil, fmt.Errorf("%w: non-finite nominalWidthX", ErrInvalidCFF)
	}
	cids := slices.Sorted(maps.Keys(widths))
	if cids[0] == 0 {
		return nil, fmt.Errorf("%w: CID 0 is .notdef", ErrSubsetUnsupported)
	}
	for _, cid := range cids {
		w := widths[cid]
		delta := w - nominal
		if _, ok := charstringFixed(delta); !ok {
			return nil, fmt.Errorf("%w: advance %v for CID %d out of Type 2 range", ErrSubsetUnsupported, w, cid)
		}
		src.charStrings = append(src.charStrings, append(appendCharstringNumber(nil, delta), csEndchar))
		src.charset = append(src.charset, int(cid))
	}
	n := len(src.charStrings)
	// One range giving every glyph the program's only Font DICT (Adobe
	// Technical Note #5176, section 19).
	src.fdSelect = []byte{3, 0, 1, 0, 0, 0, byte(n >> 8), byte(n)} //nolint:gosec // G115: n <= MaxUint16, bounded above.
	src.top = slices.DeleteFunc(src.top, func(e dictEntry) bool { return e.op == opCIDCount })
	src.top = append(src.top, dictEntry{op: opCIDCount, raw: fiveByteInt(int(cids[len(cids)-1]) + 1)})
	return src.assemble(), nil
}

// drawsNothing reports whether the charstring cs is endchar, alone or after
// the operand that gives its width (Adobe Technical Note #5177, 3.1).
func drawsNothing(cs []byte) bool {
	width, settled := charstringWidth(cs, nil, nil)
	if !settled {
		return false
	}
	var number []byte
	if width != nil {
		number = appendCharstringNumber(nil, *width)
	}
	return bytes.Equal(cs, append(number, csEndchar))
}
