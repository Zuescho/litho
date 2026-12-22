package cff

import (
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// EmptyCIDGlyph names a CID to add to a CID-keyed CFF program as an empty
// (endchar-only) glyph, with an optional advance width in font design units.
type EmptyCIDGlyph struct {
	// CID is the character identifier to synthesize. CID 0 (.notdef) is ignored.
	CID uint16
	// Width is the glyph's advance width in font design units. Nil omits the
	// width operand so the glyph takes FD 0's defaultWidthX.
	Width *float64
}

// AddEmptyCIDGlyphs appends empty (endchar-only) glyphs to a CID-keyed CFF
// version 1.0 program for every non-zero CID in glyphs absent from its
// charset. It preserves existing glyph IDs, charstrings, charset entries,
// subroutines, and Font DICTs verbatim, appends new glyphs in ascending CID
// order, and assigns them to FD 0.
//
// Each new glyph's charstring carries a Type 2 width operand relative to FD 0's
// nominalWidthX when Width is non-nil, finite, differs from FD 0's
// defaultWidthX, and encodes within the Type 2 16.16 fixed range
// ([-32768, 32767.99998]); otherwise it emits a bare endchar that takes FD 0's
// defaultWidthX (Adobe Technical Note #5177, sections 3.1 and 3.2). The
// reassembled program writes a custom charset (format 0 or 2, whichever is
// smaller), expands FDSelect (format 0 or 3, whichever is smaller), raises
// CIDCount when the highest CID reaches or exceeds it (Adobe Technical Note
// #5176, Table 10), and drops UniqueID and XUID (Table 9).
//
// AddEmptyCIDGlyphs ignores CID 0 (.notdef) and CIDs already present in the
// charset. It never mutates data and returns (data, false, nil) directly when
// no CID requires synthesis.
//
// It fails with [ErrUnsupported] on a name-keyed program, a FontSet of more
// than one font, a synthetic font, charstrings that are not Type 2, or when
// adding the missing glyphs would exceed the Card16 glyph limit (65535). It
// fails with [ErrInvalidCFF] or [ErrTruncated] on a program it cannot read or
// whose header is not CFF version 1.0.
func AddEmptyCIDGlyphs(ctx context.Context, data []byte, glyphs []EmptyCIDGlyph) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if len(data) < 4 || data[0] != 1 || data[1] != 0 {
		return nil, false, fmt.Errorf("%w: not a CFF version 1.0 header", ErrInvalidCFF)
	}
	src, err := readInPlaceSource(ctx, data, ErrUnsupported)
	if err != nil {
		return nil, false, err
	}
	if src.fdSelect == nil {
		return nil, false, fmt.Errorf("%w: program is not CID-keyed", ErrUnsupported)
	}
	fds, err := decodeFDSelect(src.fdSelect, len(src.charStrings), len(src.fds))
	if err != nil {
		return nil, false, err
	}

	existing := make(map[uint16]bool, len(src.charset))
	maxCID := 0
	for gid, cid := range src.charset {
		if gid%500 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
		}
		if cid < 0 || cid > math.MaxUint16 {
			return nil, false, fmt.Errorf("%w: charset CID %d out of Card16 range", ErrInvalidCFF, cid)
		}
		if gid > 0 && cid == 0 {
			return nil, false, fmt.Errorf("%w: glyph %d maps to CID 0 (.notdef)", ErrInvalidCFF, gid)
		}
		existing[uint16(cid)] = true //nolint:gosec // G115: cid is bounded to [0, math.MaxUint16] above.
		if cid > maxCID {
			maxCID = cid
		}
	}

	byCID := make(map[uint16]EmptyCIDGlyph, len(glyphs))
	for i, g := range glyphs {
		if i%500 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
		}
		if g.CID == 0 || existing[g.CID] {
			continue
		}
		if _, seen := byCID[g.CID]; !seen {
			byCID[g.CID] = g
		}
	}
	if len(byCID) == 0 {
		return data, false, nil
	}

	missing := make([]EmptyCIDGlyph, 0, len(byCID))
	for _, g := range byCID {
		missing = append(missing, g)
	}
	slices.SortFunc(missing, func(a, b EmptyCIDGlyph) int {
		return cmp.Compare(a.CID, b.CID)
	})

	if len(src.charStrings)+len(missing) > math.MaxUint16 {
		return nil, false, fmt.Errorf("%w: adding %d glyphs to %d exceeds Card16 limit", ErrUnsupported, len(missing), len(src.charStrings))
	}

	defaultWidthX, nominalWidthX := fd0Widths(src.fds[0].private.entries)
	src.charStrings = slices.Grow(src.charStrings, len(missing))
	src.charset = slices.Grow(src.charset, len(missing))
	fds = slices.Grow(fds, len(missing))
	for i, g := range missing {
		if i%500 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
		}
		src.charStrings = append(src.charStrings, emptyCharstring(g.Width, defaultWidthX, nominalWidthX))
		src.charset = append(src.charset, int(g.CID))
		fds = append(fds, 0)
		if int(g.CID) > maxCID {
			maxCID = int(g.CID)
		}
	}

	src.fdSelect = encodeFDSelect(fds)
	src.forceCustomCharset = true
	src.cidCount = computeCIDCount(src.top, maxCID)
	return src.assemble(), true, nil
}

// decodeFDSelect decodes and strictly validates an FDSelect structure (format
// 0 or 3, Adobe Technical Note #5176, section 19) for numGlyphs glyphs over an
// FDArray of numFDs Font DICTs.
func decodeFDSelect(fdSelect []byte, numGlyphs, numFDs int) ([]byte, error) {
	if len(fdSelect) == 0 {
		return nil, fmt.Errorf("%w: empty FDSelect", ErrInvalidCFF)
	}
	switch fdSelect[0] {
	case 0:
		if len(fdSelect) != 1+numGlyphs {
			return nil, fmt.Errorf("%w: FDSelect format 0 length %d, want %d", ErrInvalidCFF, len(fdSelect), 1+numGlyphs)
		}
		out := make([]byte, numGlyphs)
		for gid := range numGlyphs {
			fd := fdSelect[1+gid]
			if int(fd) >= numFDs {
				return nil, fmt.Errorf("%w: FDSelect index %d out of range [0, %d)", ErrInvalidCFF, fd, numFDs)
			}
			out[gid] = fd
		}
		return out, nil
	case 3:
		if len(fdSelect) < 5 {
			return nil, ErrTruncated
		}
		nRanges := int(binary.BigEndian.Uint16(fdSelect[1:3]))
		if nRanges == 0 {
			return nil, fmt.Errorf("%w: FDSelect format 3 has zero ranges", ErrInvalidCFF)
		}
		wantLen := 3 + 3*nRanges + 2
		if len(fdSelect) != wantLen {
			return nil, fmt.Errorf("%w: FDSelect format 3 length %d, want %d", ErrInvalidCFF, len(fdSelect), wantLen)
		}
		sentinel := int(binary.BigEndian.Uint16(fdSelect[3+3*nRanges : 3+3*nRanges+2]))
		if sentinel != numGlyphs {
			return nil, fmt.Errorf("%w: FDSelect format 3 sentinel %d, want %d", ErrInvalidCFF, sentinel, numGlyphs)
		}
		out := make([]byte, numGlyphs)
		for r := range nRanges {
			at := 3 + 3*r
			first := int(binary.BigEndian.Uint16(fdSelect[at : at+2]))
			fd := fdSelect[at+2]
			next := int(binary.BigEndian.Uint16(fdSelect[at+3 : at+5]))
			if r == 0 && first != 0 {
				return nil, fmt.Errorf("%w: FDSelect format 3 first range starts at %d, want 0", ErrInvalidCFF, first)
			}
			if first >= next || next > numGlyphs {
				return nil, fmt.Errorf("%w: FDSelect format 3 range [%d, %d) out of bounds", ErrInvalidCFF, first, next)
			}
			if int(fd) >= numFDs {
				return nil, fmt.Errorf("%w: FDSelect index %d out of range [0, %d)", ErrInvalidCFF, fd, numFDs)
			}
			for gid := first; gid < next; gid++ {
				out[gid] = fd
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: FDSelect format %d", ErrInvalidCFF, fdSelect[0])
	}
}

// encodeFDSelect encodes per-glyph Font DICT indices in format 0 or format 3,
// whichever is smaller (Adobe Technical Note #5176, section 19). fds must have
// length in [1, math.MaxUint16].
func encodeFDSelect(fds []byte) []byte {
	format3 := make([]byte, 3, 8)
	format3[0] = 3
	nRanges := 0
	for i := 0; i < len(fds); {
		fd := fds[i]
		format3 = binary.BigEndian.AppendUint16(format3, uint16(i)) //nolint:gosec // G115: i < len(fds) <= math.MaxUint16.
		format3 = append(format3, fd)
		nRanges++
		for i++; i < len(fds) && fds[i] == fd; i++ {
		}
	}
	binary.BigEndian.PutUint16(format3[1:3], uint16(nRanges))          //nolint:gosec // G115: nRanges <= len(fds) <= math.MaxUint16.
	format3 = binary.BigEndian.AppendUint16(format3, uint16(len(fds))) //nolint:gosec // G115: len(fds) <= math.MaxUint16.
	if 1+len(fds) <= len(format3) {
		format0 := make([]byte, 1+len(fds))
		format0[0] = 0
		copy(format0[1:], fds)
		return format0
	}
	return format3
}

// fd0Widths reads defaultWidthX (op 20) and nominalWidthX (op 21) from a
// Private DICT's parsed entries; both default to 0 (Adobe Technical Note
// #5176, Table 23).
func fd0Widths(entries []dictEntry) (defaultWidthX, nominalWidthX float64) {
	for _, e := range entries {
		if len(e.values) == 0 {
			continue
		}
		switch e.op {
		case opDefaultWidthX:
			defaultWidthX = e.values[len(e.values)-1]
		case opNominalWidthX:
			nominalWidthX = e.values[len(e.values)-1]
		}
	}
	return defaultWidthX, nominalWidthX
}

// emptyCharstring builds a Type 2 charstring that draws no outline and
// advances by width (in font design units) under FD 0's Private DICT widths.
// When width is nil, equals defaultWidthX, or cannot be encoded as a Type 2
// operand relative to nominalWidthX, it emits a bare endchar.
func emptyCharstring(width *float64, defaultWidthX, nominalWidthX float64) []byte {
	if width == nil || math.IsNaN(*width) || math.IsInf(*width, 0) {
		return []byte{csEndchar}
	}
	if math.Abs(*width-defaultWidthX) <= 1e-9 {
		return []byte{csEndchar}
	}
	delta := *width - nominalWidthX
	if math.IsNaN(delta) || math.IsInf(delta, 0) {
		return []byte{csEndchar}
	}
	scaled := math.Round(delta * fixed1616Scale)
	if scaled < math.MinInt32 || scaled > math.MaxInt32 {
		return []byte{csEndchar}
	}
	return append(appendCharstringNumber(nil, delta), csEndchar)
}

// computeCIDCount returns the CIDCount for a CID-keyed Top DICT covering all
// CIDs up to maxCID. When CIDCount is present in top, the result never shrinks
// below it; when absent, the CFF default [defaultCIDCount] applies.
func computeCIDCount(top []dictEntry, maxCID int) int {
	existing := defaultCIDCount
	for _, e := range top {
		if e.op == opCIDCount {
			if v := e.intOperand(); v >= 0 {
				existing = v
			} else {
				existing = 0
			}
		}
	}
	return max(existing, maxCID+1)
}

// FD0UnitsPerEm returns the effective horizontal units-per-em of Font DICT 0
// in a CID-keyed CFF version 1.0 program, composing Top DICT and FDArray[0]
// FontMatrices as FreeType and PDF.js do (Adobe Technical Note #5176, Table 9
// and section 18). Returns (0, false) when data is not a CID-keyed CFF version
// 1.0 program, when FDArray[0] cannot be read, when a FontMatrix operator is
// malformed or singular, or when the effective scale is non-finite or outside
// [1, math.MaxUint16].
func FD0UnitsPerEm(data []byte) (uint16, bool) {
	if len(data) < 4 || data[0] != 1 || data[1] != 0 {
		return 0, false
	}
	nameEnd, err := skipINDEX(data, max(int(data[2]), 4))
	if err != nil {
		return 0, false
	}
	_, tops, err := parseINDEX(data, nameEnd)
	if err != nil || len(tops) != 1 || tops[0] == nil {
		return 0, false
	}
	info := parseTopDict(tops[0])
	if !info.isCID || info.fdArrayOffset <= 0 || int(info.fdArrayOffset) >= len(data) {
		return 0, false
	}
	_, fds, err := parseINDEX(data, int(info.fdArrayOffset))
	if err != nil || len(fds) == 0 || fds[0] == nil {
		return 0, false
	}
	topMat, hasTop, ok := parseDictFontMatrix(tops[0])
	if !ok {
		return 0, false
	}
	fdMat, hasFD, ok := parseDictFontMatrix(fds[0])
	if !ok {
		return 0, false
	}
	m := cidFontMatrix(topMat, hasTop, fdMat, hasFD)
	scale := detmath.Hypot(m[0], m[1])
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return 0, false
	}
	inv := math.Round(1.0 / scale)
	if math.IsNaN(inv) || math.IsInf(inv, 0) || inv < 1 || inv > math.MaxUint16 {
		return 0, false
	}
	return uint16(inv), true //nolint:gosec // G115: inv is bounded to [1, math.MaxUint16] above.
}

// parseDictFontMatrix extracts the FontMatrix operator (12 7) from a CFF DICT.
// It reports ok=false when an explicit FontMatrix operator is malformed or
// singular, and has=false, ok=true when the operator is absent.
func parseDictFontMatrix(dictData []byte) (m geom.Matrix, has, ok bool) {
	ok = true
	scanDict(dictData, func(op int, operands []float64) {
		if op != opFontMatrix {
			return
		}
		parsed, valid := dictMatrix(operands)
		if !valid {
			ok = false
			return
		}
		m, has, ok = parsed, true, true
	})
	return m, has, ok
}
