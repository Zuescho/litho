package cff

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// Top DICT operators [SubsetInPlace] refuses: a synthetic font draws its
// glyphs from another font of the FontSet, and Chameleon fonts carry no
// charstrings at all (Adobe Technical Note #5176, Table 9 and section 18).
const (
	opSyntheticBase = 1220
)

// CFF 1.0 format bounds enforced when reading a program for rewriting.
const (
	// isoAdobeCharsetLen is the glyph count of the ISOAdobe predefined
	// charset, SIDs 0 to 228 (Adobe Technical Note #5176, section 13 and
	// Appendix C).
	isoAdobeCharsetLen = 229
	// maxSID is the highest String ID CFF 1.0 defines (Adobe Technical Note
	// #5176, section 10).
	maxSID = 64999
)

// maxFDArray caps the Font DICTs of a CID-keyed CFF program's FDArray: 256.
// Anti-DoS guard, not spec-mandated: an INDEX count is a Card16, while a
// CFF 1.0 FDSelect stores each Font DICT index in a Card8 (Adobe Technical
// Note #5176, section 19), so no glyph selects past 256 Font DICTs.
const maxFDArray = math.MaxUint8 + 1

// maxPrivateSpanFactor bounds the cumulative byte span of distinct Private
// DICTs and their local Subrs INDEXes across a CID-keyed program's FDArray, as
// a multiple of len(data). Anti-DoS guard, not spec-mandated: Font DICTs that
// share one (size, offset) Private DICT are deduplicated, while crafted Font
// DICTs naming distinct overlapping slices or one large local Subrs INDEX
// would otherwise amplify memory and output size up to [maxFDArray] times.
// Non-overlapping Privates and Subrs fit within 1x len(data), and 4x leaves
// headroom for five-byte offset re-encoding and a few FDs sharing one Subrs
// INDEX.
const maxPrivateSpanFactor = 4

// SubsetInPlace returns a CFF program in which every glyph but glyph 0
// (.notdef), the glyphs of keep and the base and accent glyphs a kept glyph's
// seac endchar draws has a charstring of its width operand, if it has one, and
// endchar, drawing nothing at the advance it had, and every glyph keeps
// its glyph ID, its name or CID in the charset, its codes in the encoding and
// its Font DICT. It is [Subset] for a program a document already references:
// a CIDFontType0 font selects a glyph by its CID through the charset, or by a
// glyph ID a CIDToGIDMap names, and a Type 1 font by the name its encoding
// gives a code, and keeping every glyph ID keeps each of those routes on the
// glyph it reached. A glyph whose width a scan of its charstring cannot
// settle is kept whole.
//
// It reads name-keyed and CID-keyed programs. The Top DICT keeps every
// operator but UniqueID and XUID, which identify the whole font (Adobe
// Technical Note #5176, Table 9), and its offsets are rewritten for the new
// layout. The charset is written in format 0 or 2, whichever is smaller, with
// the same glyph names or CIDs; a predefined charset, a custom encoding, the
// FDSelect and every Private DICT are kept as the source has them. In a
// name-keyed program a subroutine no kept glyph calls is emptied to a lone
// return, unless a walk of the kept glyphs could not follow every call, as
// Subset does; a CID-keyed program keeps every subroutine.
//
// It fails with [ErrSubsetUnsupported] on a FontSet of more than one font, a
// synthetic font, or charstrings that are not Type 2, and with
// [ErrInvalidCFF] or [ErrTruncated] on a program it cannot read or a glyph ID
// of keep past the program's glyph count.
//
// # Corpus evidence
//
//   - verapdf PDF_A-1b__veraPDF_test_suite_6-1-12-t10-fail-a.pdf and its
//     PDF/A-2b twin: a glyph emptied to a lone endchar took defaultWidthX,
//     and the width litho reads for its CID no longer matched /W (ISO
//     19005-1, 6.3.6; ISO 19005-2, 6.2.11.5). Hence the width operand.
func SubsetInPlace(ctx context.Context, data []byte, keep []uint16) ([]byte, error) {
	src, err := readInPlaceSourceCtx(ctx, data)
	if err != nil {
		return nil, err
	}
	n := len(src.charStrings)
	for i, gid := range keep {
		if i%500 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if int(gid) >= n {
			return nil, fmt.Errorf("%w: glyph %d past the program's %d glyphs", ErrInvalidCFF, gid, n)
		}
	}
	keep = slices.Clip(keep)
	// An emptied glyph keeps its advance: its charstring is the width
	// operand its source charstring gives, if any, and endchar (Adobe
	// Technical Note #5177, 3.1), so /Widths and /W stay consistent with the
	// program. A glyph whose width the scan cannot settle is kept whole.
	emptied := make([][]byte, n)
	for gid, cs := range src.charStrings {
		if gid%500 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		width, settled := charstringWidth(cs, src.localSubrs(gid), src.globalSubrs)
		switch {
		case !settled:
			keep = append(keep, uint16(gid)) //nolint:gosec // G115: gid indexes a Card16-counted CharStrings INDEX.
		case width == nil:
			emptied[gid] = []byte{csEndchar}
		default:
			emptied[gid] = append(appendCharstringNumber(nil, *width), csEndchar)
		}
	}
	var kept []bool
	if src.fdSelect == nil {
		// A name-keyed program: walk its seac and subroutine calls.
		named := subsetSource{
			globalSubrs: src.globalSubrs,
			charStrings: src.charStrings,
			sids:        src.charset,
			localSubrs:  src.private.subrs,
			strs:        &stringTable{custom: src.strings},
		}
		var usage *subrUsage
		if kept, usage, err = named.keptGlyphs(ctx, keep); err != nil {
			return nil, err
		}
		if !usage.lost {
			if len(src.globalSubrs) > 0 {
				src.globalSubrs = pruneSubrs(src.globalSubrs, usage.global)
			}
			if len(src.private.subrs) > 0 {
				src.private.subrs = pruneSubrs(src.private.subrs, usage.local)
			}
		}
	} else {
		kept = make([]bool, n)
		kept[0] = true
		for _, gid := range keep {
			kept[gid] = true
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	charStrings := make([][]byte, n)
	for gid, cs := range src.charStrings {
		if kept[gid] {
			charStrings[gid] = cs
		} else {
			charStrings[gid] = emptied[gid]
		}
	}
	src.charStrings = charStrings
	return src.assemble(), nil
}

// charstringFixed converts v to a Type 2 16.16 fixed-point value (Adobe
// Technical Note #5177, 3.2), returning false when v is not finite or rounds
// outside the signed 32-bit fixed-point range.
func charstringFixed(v float64) (int32, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	scaled := math.Round(v * fixed1616Scale)
	if scaled < math.MinInt32 || scaled > math.MaxInt32 {
		return 0, false
	}
	return int32(scaled), true
}

// appendCharstringNumber appends v as a Type 2 charstring operand, in the
// shortest form that holds its 16.16 value (Adobe Technical Note #5177, 3.2):
// one or two bytes for an integer in [-1131, 1131], three for one in the int16
// range, and the 16.16 fixed form otherwise. Out-of-range values saturate to
// the 16.16 limits, and NaN encodes as 0.
func appendCharstringNumber(out []byte, v float64) []byte {
	fixed, ok := charstringFixed(v)
	if !ok {
		switch {
		case math.IsNaN(v):
			fixed = 0
		case v < 0:
			fixed = math.MinInt32
		default:
			fixed = math.MaxInt32
		}
	}
	if fixed&0xFFFF != 0 {
		return binary.BigEndian.AppendUint32(append(out, csFixed), uint32(fixed)) //nolint:gosec // G115: Type 2 16.16 fixed-point two's-complement bits.
	}
	switch i := int(fixed >> 16); {
	case i >= -107 && i <= 107:
		return append(out, byte(i+139)) //nolint:gosec // G115: i+139 is in [32, 246].
	case i >= 108 && i <= 1131:
		i -= 108
		return append(out, byte(i/256+247), byte(i%256)) //nolint:gosec // G115: i/256+247 is in [247, 250].
	case i >= -1131 && i <= -108:
		i = -i - 108
		return append(out, byte(i/256+251), byte(i%256)) //nolint:gosec // G115: i/256+251 is in [251, 254].
	default:
		return binary.BigEndian.AppendUint16(append(out, csShortInt), uint16(int16(i))) //nolint:gosec // G115: fixed>>16 is in the int16 range.
	}
}

// localSubrs returns the local subroutines glyph gid calls into: the Private
// DICT's of a name-keyed program, or those of the Font DICT the FDSelect of a
// CID-keyed program gives the glyph (Adobe Technical Note #5176, section 19).
func (s *inPlaceSource) localSubrs(gid int) [][]byte {
	if s.fdSelect == nil {
		return s.private.subrs
	}
	if gid < 0 || gid >= len(s.fdForGID) {
		return nil
	}
	return s.fds[s.fdForGID[gid]].private.subrs
}

// inPlaceSource is a CFF program as [SubsetInPlace] reads and rewrites it:
// each structure the Top DICT reaches by offset, held apart so it can be laid
// out again.
type inPlaceSource struct {
	name        []byte
	top         []dictEntry
	strings     [][]byte
	globalSubrs [][]byte
	charStrings [][]byte
	// charsetOffset is the Top DICT charset operand: 0 to 2 for a predefined
	// charset, an offset for a custom one, whose glyph names or CIDs are
	// charset.
	charsetOffset int
	charset       []int
	// encoding is a custom encoding's bytes, nil for a predefined one or none.
	encoding []byte
	// fdSelect is a CID-keyed program's FDSelect bytes, nil for a name-keyed
	// program, and fdForGID maps each glyph to its Font DICT index.
	fdSelect []byte
	fdForGID []byte
	// private is a name-keyed program's Private DICT, fds a CID-keyed
	// program's Font DICTs.
	private *privateBlock
	fds     []fontDict
}

// privateBlock is a Private DICT and the local subroutines its Subrs operator
// reaches, nil when it names none.
type privateBlock struct {
	entries []dictEntry
	subrs   [][]byte
}

// fontDict is a Font DICT of a CID-keyed program's FDArray and its Private
// DICT.
type fontDict struct {
	entries []dictEntry
	private *privateBlock
}

// exactDictInt converts v to an int in [0, limit] when v is a finite integer
// in that range. limit must not exceed [math.MaxInt32], so float64(limit) is
// exact on 32-bit and 64-bit platforms alike.
func exactDictInt(v float64, limit int) (int, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > float64(limit) || v != math.Trunc(v) {
		return 0, false
	}
	return int(v), true
}

// singleIntOperand returns e's sole operand as an integer in [0, math.MaxInt32].
func singleIntOperand(e dictEntry) (int, bool) {
	if len(e.values) != 1 {
		return 0, false
	}
	return exactDictInt(e.values[0], math.MaxInt32)
}

// privateOperands returns the size and offset operands of a Private DICT
// operator (Adobe Technical Note #5176, Table 9).
func privateOperands(e dictEntry) (int, int, bool) {
	if len(e.values) != 2 {
		return 0, 0, false
	}
	size, ok1 := exactDictInt(e.values[0], math.MaxInt32)
	offset, ok2 := exactDictInt(e.values[1], math.MaxInt32)
	return size, offset, ok1 && ok2
}

// validROSOperands reports whether e carries the Registry SID, Ordering SID
// and Supplement operands of a CID-keyed Top DICT's ROS operator within
// maxFontSID (Adobe Technical Note #5176, section 18, Table 10).
func validROSOperands(e dictEntry, maxFontSID int) bool {
	if len(e.values) != 3 {
		return false
	}
	_, okReg := exactDictInt(e.values[0], maxFontSID)
	_, okOrd := exactDictInt(e.values[1], maxFontSID)
	_, okSup := exactDictInt(e.values[2], math.MaxInt32)
	return okReg && okOrd && okSup
}

// readInPlaceSource reads a CFF FontSet of one font.
func readInPlaceSource(data []byte) (*inPlaceSource, error) {
	return readInPlaceSourceCtx(context.Background(), data)
}

// readInPlaceSourceCtx reads a CFF FontSet of one font, honoring ctx.
func readInPlaceSourceCtx(ctx context.Context, data []byte) (*inPlaceSource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) < 4 || data[0] != 1 {
		return nil, fmt.Errorf("%w: not a CFF version 1 header", ErrInvalidCFF)
	}
	hdrSize := max(int(data[2]), 4)
	nameEnd, names, err := parseINDEX(data, hdrSize)
	if err != nil {
		return nil, fmt.Errorf("reading the Name INDEX: %w", err)
	}
	if hasNilEntry(names) || nameEnd > len(data) {
		return nil, fmt.Errorf("%w: an INDEX entry out of bounds", ErrInvalidCFF)
	}
	topEnd, tops, err := parseINDEX(data, nameEnd)
	if err != nil {
		return nil, fmt.Errorf("reading the Top DICT INDEX: %w", err)
	}
	if len(names) != 1 || len(tops) != 1 {
		return nil, fmt.Errorf("%w: a FontSet of %d fonts", ErrSubsetUnsupported, len(tops))
	}
	if tops[0] == nil || topEnd > len(data) {
		return nil, fmt.Errorf("%w: an INDEX entry out of bounds", ErrInvalidCFF)
	}
	stringEnd, strs, err := parseINDEX(data, topEnd)
	if err != nil {
		return nil, fmt.Errorf("reading the String INDEX: %w", err)
	}
	if hasNilEntry(strs) || stringEnd > len(data) {
		return nil, fmt.Errorf("%w: an INDEX entry out of bounds", ErrInvalidCFF)
	}
	_, gsubrs, err := parseINDEX(data, stringEnd)
	if err != nil {
		return nil, fmt.Errorf("reading the Global Subr INDEX: %w", err)
	}
	if hasNilEntry(gsubrs) {
		return nil, fmt.Errorf("%w: an INDEX entry out of bounds", ErrInvalidCFF)
	}
	src := &inPlaceSource{name: names[0], strings: strs, globalSubrs: gsubrs}
	if src.top, err = dictEntries(tops[0]); err != nil {
		return nil, err
	}
	maxFontSID := min(maxSID, len(cffStandardStrings)+len(strs)-1)
	var charStringsOffset, encodingOffset, fdArrayOffset, fdSelectOffset int
	var privateSize, privateOffset int
	var cidKeyed, hasEncoding, hasPrivate, hasFDArray, hasFDSelect bool
	for i, e := range src.top {
		switch e.op {
		case opROS:
			if i != 0 || !validROSOperands(e, maxFontSID) {
				return nil, fmt.Errorf("%w: malformed ROS operator", ErrInvalidCFF)
			}
			cidKeyed = true
		case opSyntheticBase:
			return nil, fmt.Errorf("%w: a synthetic font", ErrSubsetUnsupported)
		case opCharstringType:
			if len(e.values) != 1 || e.values[0] != 2 {
				return nil, fmt.Errorf("%w: charstrings of a type other than 2", ErrSubsetUnsupported)
			}
		case opCharset:
			var ok bool
			if src.charsetOffset, ok = singleIntOperand(e); !ok {
				return nil, fmt.Errorf("%w: charset offset out of bounds", ErrInvalidCFF)
			}
		case opEncoding:
			var ok bool
			if encodingOffset, ok = singleIntOperand(e); !ok {
				return nil, fmt.Errorf("%w: Encoding offset out of bounds", ErrInvalidCFF)
			}
			hasEncoding = true
		case opCharStrings:
			var ok bool
			if charStringsOffset, ok = singleIntOperand(e); !ok {
				return nil, fmt.Errorf("%w: no CharStrings INDEX", ErrInvalidCFF)
			}
		case opPrivate:
			var ok bool
			if privateSize, privateOffset, ok = privateOperands(e); !ok {
				return nil, fmt.Errorf("%w: invalid Private DICT operands", ErrInvalidCFF)
			}
			hasPrivate = true
		case opFDArray:
			var ok bool
			if fdArrayOffset, ok = singleIntOperand(e); !ok {
				return nil, fmt.Errorf("%w: invalid FDArray offset", ErrInvalidCFF)
			}
			hasFDArray = true
		case opFDSelect:
			var ok bool
			if fdSelectOffset, ok = singleIntOperand(e); !ok {
				return nil, fmt.Errorf("%w: invalid FDSelect offset", ErrInvalidCFF)
			}
			hasFDSelect = true
		}
	}
	if charStringsOffset < hdrSize || charStringsOffset >= len(data) {
		return nil, fmt.Errorf("%w: no CharStrings INDEX", ErrInvalidCFF)
	}
	if _, src.charStrings, err = parseINDEX(data, charStringsOffset); err != nil {
		return nil, fmt.Errorf("reading the CharStrings INDEX: %w", err)
	}
	n := len(src.charStrings)
	if n == 0 || hasNilEntry(src.charStrings) {
		return nil, fmt.Errorf("%w: an empty or malformed CharStrings INDEX", ErrInvalidCFF)
	}
	if src.charset, err = readCharset(data, hdrSize, src.charsetOffset, n, cidKeyed); err != nil {
		return nil, err
	}
	if cidKeyed {
		if hasPrivate || hasEncoding {
			// Each Font DICT names its own Private DICT, and a CID-keyed
			// program has no encoding (Adobe Technical Note #5176, section 18).
			return nil, fmt.Errorf("%w: a CID-keyed Top DICT naming a Private DICT or an encoding", ErrSubsetUnsupported)
		}
		if err := src.readCIDKeyed(ctx, data, hdrSize, fdArrayOffset, fdSelectOffset); err != nil {
			return nil, err
		}
		return src, nil
	}
	if hasFDArray || hasFDSelect {
		return nil, fmt.Errorf("%w: an FDArray in a name-keyed program", ErrInvalidCFF)
	}
	if !hasPrivate {
		return nil, fmt.Errorf("%w: no Private DICT", ErrInvalidCFF)
	}
	if src.private, err = readPrivateBlock(data, privateSize, privateOffset); err != nil {
		return nil, err
	}
	if encodingOffset > 1 {
		end, err := encodingEnd(data, hdrSize, encodingOffset)
		if err != nil {
			return nil, err
		}
		src.encoding = data[encodingOffset:end]
	}
	return src, nil
}

// readCharset reads a predefined or custom charset of numGlyphs entries
// strictly, failing on a predefined charset in a CID-keyed program (aside from
// a one-glyph font omitting charset, since GID 0 is always .notdef), a
// predefined charset shorter than numGlyphs, a custom charset cut short, or a
// range overflowing Card16 (Adobe Technical Note #5176, sections 13 and 18).
func readCharset(data []byte, hdrSize, offset, numGlyphs int, cidKeyed bool) ([]int, error) {
	if offset <= 2 {
		if cidKeyed && (offset > 0 || numGlyphs > 1) {
			return nil, fmt.Errorf("%w: predefined charset in a CID-keyed program", ErrInvalidCFF)
		}
		switch offset {
		case 0:
			if numGlyphs > isoAdobeCharsetLen {
				return nil, fmt.Errorf("%w: %d glyphs exceed ISOAdobe charset's %d", ErrInvalidCFF, numGlyphs, isoAdobeCharsetLen)
			}
			return predefinedCharsetSIDs(nil, numGlyphs), nil
		case 1:
			if numGlyphs > len(expertCharsetSIDs) {
				return nil, fmt.Errorf("%w: %d glyphs exceed Expert charset's %d", ErrInvalidCFF, numGlyphs, len(expertCharsetSIDs))
			}
			return predefinedCharsetSIDs(expertCharsetSIDs[:], numGlyphs), nil
		default:
			if numGlyphs > len(expertSubsetCharsetSIDs) {
				return nil, fmt.Errorf("%w: %d glyphs exceed ExpertSubset charset's %d", ErrInvalidCFF, numGlyphs, len(expertSubsetCharsetSIDs))
			}
			return predefinedCharsetSIDs(expertSubsetCharsetSIDs[:], numGlyphs), nil
		}
	}
	if offset < hdrSize || offset >= len(data) {
		return nil, fmt.Errorf("%w: charset offset out of bounds", ErrInvalidCFF)
	}
	sids := make([]int, numGlyphs)
	pos := offset + 1
	switch format := data[offset]; format {
	case 0:
		if len(data)-pos < 2*(numGlyphs-1) {
			return nil, ErrTruncated
		}
		for gid := 1; gid < numGlyphs; gid++ {
			sids[gid] = int(binary.BigEndian.Uint16(data[pos:]))
			pos += 2
		}
	case 1, 2:
		step := 2 + int(format)
		for gid := 1; gid < numGlyphs; {
			if len(data)-pos < step {
				return nil, ErrTruncated
			}
			first := int(binary.BigEndian.Uint16(data[pos:]))
			nLeft := int(data[pos+2])
			if format == 2 {
				nLeft = int(binary.BigEndian.Uint16(data[pos+2:]))
			}
			if first+nLeft > math.MaxUint16 {
				return nil, fmt.Errorf("%w: charset range overflows Card16", ErrInvalidCFF)
			}
			pos += step
			for i := 0; i <= nLeft && gid < numGlyphs; i++ {
				sids[gid] = first + i
				gid++
			}
		}
	default:
		return nil, fmt.Errorf("%w: unknown charset format %d", ErrInvalidCFF, format)
	}
	return sids, nil
}

// readCIDKeyed reads the FDArray and FDSelect of a CID-keyed program.
func (s *inPlaceSource) readCIDKeyed(ctx context.Context, data []byte, hdrSize, fdArrayOffset, fdSelectOffset int) error {
	if fdArrayOffset < hdrSize || fdArrayOffset >= len(data) || fdSelectOffset < hdrSize || fdSelectOffset >= len(data) {
		return fmt.Errorf("%w: a CID-keyed program without FDArray or FDSelect", ErrInvalidCFF)
	}
	_, fds, err := parseINDEX(data, fdArrayOffset)
	if err != nil {
		return fmt.Errorf("reading the FDArray: %w", err)
	}
	if len(fds) == 0 || hasNilEntry(fds) {
		return fmt.Errorf("%w: an empty or malformed FDArray", ErrInvalidCFF)
	}
	if len(fds) > maxFDArray {
		return fmt.Errorf("%w: FDArray of %d Font DICTs exceeds %d", ErrInvalidCFF, len(fds), maxFDArray)
	}
	s.fds = make([]fontDict, 0, len(fds))
	seen := make(map[[2]int]*privateBlock, len(fds))
	var privateSpan int64
	maxSpan := int64(len(data)) * maxPrivateSpanFactor
	for _, fd := range fds {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := dictEntries(fd)
		if err != nil {
			return err
		}
		size, offset, hasPrivate := 0, 0, false
		for _, e := range entries {
			if e.op != opPrivate {
				continue
			}
			var ok bool
			if size, offset, ok = privateOperands(e); !ok {
				return fmt.Errorf("%w: invalid Private DICT operands", ErrInvalidCFF)
			}
			hasPrivate = true
		}
		if !hasPrivate || offset > len(data) {
			return fmt.Errorf("%w: Font DICT without Private DICT", ErrInvalidCFF)
		}
		key := [2]int{size, offset}
		if size == 0 {
			key[1] = 0
		}
		private, ok := seen[key]
		if !ok {
			if privateSpan+int64(size) > maxSpan {
				return fmt.Errorf("%w: cumulative Private DICT span exceeds %d", ErrInvalidCFF, maxSpan)
			}
			private, err = readPrivateBlock(data, size, offset)
			if err != nil {
				return err
			}
			privateSpan += privateBlockSpan(private, size)
			if privateSpan > maxSpan {
				return fmt.Errorf("%w: cumulative Private DICT span exceeds %d", ErrInvalidCFF, maxSpan)
			}
			seen[key] = private
		}
		s.fds = append(s.fds, fontDict{entries: entries, private: private})
	}
	s.fdSelect, s.fdForGID, err = readFDSelect(data, hdrSize, fdSelectOffset, len(s.charStrings), len(s.fds))
	return err
}

// privateBlockSpan returns the worst-case serialized byte span a distinct
// Private DICT and its local Subrs INDEX contribute toward
// [maxPrivateSpanFactor].
func privateBlockSpan(p *privateBlock, size int) int64 {
	span := int64(size)
	if p.subrs != nil {
		span += int64(3 + 4*(len(p.subrs)+1))
		for _, subr := range p.subrs {
			span += int64(len(subr))
		}
	}
	return span
}

// readPrivateBlock reads the Private DICT of size bytes at offset and its
// local subroutines. A Private DICT of size 0 holds no entry.
func readPrivateBlock(data []byte, size, offset int) (*privateBlock, error) {
	hdrSize := 4
	if len(data) >= 3 {
		hdrSize = max(int(data[2]), 4)
	}
	if size < 0 || offset < 0 || offset > len(data) || size > len(data)-offset || (size > 0 && offset < hdrSize) {
		return nil, fmt.Errorf("%w: no Private DICT", ErrInvalidCFF)
	}
	entries, err := dictEntries(data[offset : offset+size])
	if err != nil {
		return nil, err
	}
	subrsRel := 0
	for _, e := range entries {
		if e.op != opSubrs {
			continue
		}
		rel, ok := singleIntOperand(e)
		if !ok || rel == 0 {
			return nil, fmt.Errorf("%w: Subrs offset out of bounds", ErrInvalidCFF)
		}
		subrsRel = rel
	}
	block := &privateBlock{entries: entries}
	if subrsRel > 0 {
		if subrsRel >= len(data)-offset {
			return nil, fmt.Errorf("%w: Subrs offset out of bounds", ErrInvalidCFF)
		}
		if _, block.subrs, err = parseINDEX(data, offset+subrsRel); err != nil {
			return nil, fmt.Errorf("reading a local Subrs INDEX: %w", err)
		}
		if hasNilEntry(block.subrs) {
			return nil, fmt.Errorf("%w: a local subroutine out of bounds", ErrInvalidCFF)
		}
	}
	return block, nil
}

// encodingEnd returns where the custom encoding at pos ends: its codes or
// ranges, and its supplements when its format sets the supplement bit (Adobe
// Technical Note #5176, section 12).
func encodingEnd(data []byte, hdrSize, pos int) (int, error) {
	if pos < hdrSize || len(data)-pos < 2 {
		return 0, fmt.Errorf("%w: Encoding offset out of bounds", ErrInvalidCFF)
	}
	format, count := data[pos], int(data[pos+1])
	need := 2
	switch format & 0x7F {
	case 0:
		need += count
	case 1:
		need += 2 * count
	default:
		return 0, fmt.Errorf("%w: encoding format %d", ErrInvalidCFF, format&0x7F)
	}
	if len(data)-pos < need {
		return 0, ErrTruncated
	}
	end := pos + need
	if format&0x80 != 0 {
		if end >= len(data) {
			return 0, ErrTruncated
		}
		supp := 1 + 3*int(data[end])
		if len(data)-end < supp {
			return 0, ErrTruncated
		}
		end += supp
	}
	return end, nil
}

// readFDSelect reads and validates the FDSelect at pos, which assigns one of
// numFDs Font DICTs to each of numGlyphs glyphs: format 0 holds one byte per
// glyph, format 3 a count of sorted non-empty ranges, three bytes each, and a
// sentinel glyph ID (Adobe Technical Note #5176, section 19).
func readFDSelect(data []byte, hdrSize, pos, numGlyphs, numFDs int) ([]byte, []byte, error) {
	if pos < hdrSize || pos >= len(data) || numGlyphs <= 0 {
		return nil, nil, fmt.Errorf("%w: FDSelect offset out of bounds", ErrInvalidCFF)
	}
	switch data[pos] {
	case 0:
		if numGlyphs > len(data)-pos-1 {
			return nil, nil, ErrTruncated
		}
		need := 1 + numGlyphs
		fdForGID := data[pos+1 : pos+need]
		for _, fd := range fdForGID {
			if int(fd) >= numFDs {
				return nil, nil, fmt.Errorf("%w: FDSelect index %d out of range", ErrInvalidCFF, fd)
			}
		}
		return data[pos : pos+need], fdForGID, nil
	case 3:
		if len(data)-pos < 5 {
			return nil, nil, ErrTruncated
		}
		nRanges := int(binary.BigEndian.Uint16(data[pos+1:]))
		need := 5 + 3*nRanges
		if len(data)-pos < need {
			return nil, nil, ErrTruncated
		}
		if nRanges == 0 {
			return nil, nil, fmt.Errorf("%w: empty FDSelect format 3", ErrInvalidCFF)
		}
		fdForGID := make([]byte, numGlyphs)
		prev := 0
		for r := range nRanges {
			at := pos + 3 + 3*r
			first := int(binary.BigEndian.Uint16(data[at:]))
			fd := data[at+2]
			next := int(binary.BigEndian.Uint16(data[at+3:]))
			if first != prev || next <= first || next > numGlyphs || int(fd) >= numFDs {
				return nil, nil, fmt.Errorf("%w: malformed FDSelect format 3", ErrInvalidCFF)
			}
			for gid := first; gid < next; gid++ {
				fdForGID[gid] = fd
			}
			prev = next
		}
		if prev != numGlyphs {
			return nil, nil, fmt.Errorf("%w: FDSelect sentinel %d for %d glyphs", ErrInvalidCFF, prev, numGlyphs)
		}
		return data[pos : pos+need], fdForGID, nil
	default:
		return nil, nil, fmt.Errorf("%w: FDSelect format %d", ErrInvalidCFF, data[pos])
	}
}

// charsetBytes returns the custom charset of the program's glyph names or
// CIDs: format 2 when its ranges are smaller than format 0's one entry per
// glyph, format 0 otherwise. Both name the same glyphs (Adobe Technical Note
// #5176, section 13).
func (s *inPlaceSource) charsetBytes() []byte {
	format0 := make([]byte, 1, 1+2*(len(s.charset)-1))
	format2 := []byte{2}
	for gid := 1; gid < len(s.charset); {
		first := s.charset[gid]
		left := 0
		for gid+left+1 < len(s.charset) && s.charset[gid+left+1] == first+left+1 && left < math.MaxUint16 {
			left++
		}
		format2 = binary.BigEndian.AppendUint16(format2, uint16(first)) //nolint:gosec // G115: charset entries are Card16 SIDs or CIDs.
		format2 = binary.BigEndian.AppendUint16(format2, uint16(left))  //nolint:gosec // G115: left <= MaxUint16, the loop bound.
		gid += left + 1
	}
	for _, sid := range s.charset[1:] {
		format0 = binary.BigEndian.AppendUint16(format0, uint16(sid)) //nolint:gosec // G115: charset entries are Card16 SIDs or CIDs.
	}
	if len(format2) < len(format0) {
		return format2
	}
	return format0
}

// privateEntry holds a serialized Private DICT, its serialized local Subrs
// INDEX, and where [inPlaceSource.assemble] places it.
type privateEntry struct {
	dict   []byte
	subrs  []byte
	offset int
}

// assemble lays the program out as header, Name, Top DICT, String and Global
// Subr INDEXes, charset, encoding, FDSelect, CharStrings INDEX, FDArray, and
// each distinct non-empty Private DICT followed by its local Subrs INDEX.
// Every offset a DICT holds is written in the five-byte integer form, so the
// length of each DICT does not depend on the offsets it holds and one pass
// lays the program out.
func (s *inPlaceSource) assemble() []byte {
	var charset []byte
	if s.charsetOffset > 2 {
		charset = s.charsetBytes()
	}
	var privates []privateEntry
	var fdPrivate []int
	if s.fdSelect == nil {
		var subrs []byte
		if s.private.subrs != nil {
			subrs = writeIndex(s.private.subrs)
		}
		privates = []privateEntry{{dict: s.private.dict(), subrs: subrs}}
	} else {
		privates = make([]privateEntry, 0, len(s.fds))
		fdPrivate = make([]int, len(s.fds))
		indexOf := make(map[*privateBlock]int, len(s.fds))
		for i, fd := range s.fds {
			idx, ok := indexOf[fd.private]
			if !ok {
				var subrs []byte
				if fd.private.subrs != nil {
					subrs = writeIndex(fd.private.subrs)
				}
				idx = len(privates)
				privates = append(privates, privateEntry{dict: fd.private.dict(), subrs: subrs})
				indexOf[fd.private] = idx
			}
			fdPrivate[i] = idx
		}
	}

	header := []byte{1, 0, 4, 4}
	nameIndex := writeIndex([][]byte{s.name})
	stringIndex := writeIndex(s.strings)
	gsubrIndex := writeIndex(s.globalSubrs)
	charStringsIndex := writeIndex(s.charStrings)
	var l inPlaceLayout
	fdArray := func() []byte {
		if s.fdSelect == nil {
			return nil
		}
		dicts := make([][]byte, len(s.fds))
		for i, fd := range s.fds {
			p := privates[fdPrivate[i]]
			dicts[i] = rewriteOffsets(fd.entries, func(e dictEntry) []byte {
				if e.op != opPrivate {
					return nil
				}
				return slices.Concat(fiveByteInt(len(p.dict)), fiveByteInt(p.offset))
			})
		}
		return writeIndex(dicts)
	}
	top := func() []byte {
		privateLen, privateOff := 0, 0
		if s.fdSelect == nil {
			privateLen, privateOff = len(privates[0].dict), privates[0].offset
		}
		return writeIndex([][]byte{s.topDict(l, privateLen, privateOff)})
	}

	// The lengths do not depend on the offsets, so a layout of zero offsets
	// sizes every structure, and the offsets follow.
	at := len(header) + len(nameIndex) + len(top()) + len(stringIndex) + len(gsubrIndex)
	l.charset, at = at, at+len(charset)
	l.encoding, at = at, at+len(s.encoding)
	l.fdSelect, at = at, at+len(s.fdSelect)
	l.charStrings, at = at, at+len(charStringsIndex)
	l.fdArray, at = at, at+len(fdArray())
	for i := range privates {
		if len(privates[i].dict) == 0 {
			privates[i].offset = 0
			continue
		}
		privates[i].offset = at
		at += len(privates[i].dict) + len(privates[i].subrs)
	}

	out := make([]byte, 0, at)
	out = append(out, header...)
	out = append(out, nameIndex...)
	out = append(out, top()...)
	out = append(out, stringIndex...)
	out = append(out, gsubrIndex...)
	out = append(out, charset...)
	out = append(out, s.encoding...)
	out = append(out, s.fdSelect...)
	out = append(out, charStringsIndex...)
	out = append(out, fdArray()...)
	for _, p := range privates {
		out = append(out, p.dict...)
		out = append(out, p.subrs...)
	}
	return out
}

// inPlaceLayout holds where [inPlaceSource.assemble] places each structure.
type inPlaceLayout struct {
	charset, encoding, fdSelect, charStrings, fdArray int
}

// topDict returns the Top DICT with the offsets of layout l, UniqueID and
// XUID dropped. A predefined charset or encoding keeps its operand.
func (s *inPlaceSource) topDict(l inPlaceLayout, privateLen, privateOff int) []byte {
	return rewriteOffsets(s.top, func(e dictEntry) []byte {
		switch e.op {
		case opCharset:
			if s.charsetOffset > 2 {
				return fiveByteInt(l.charset)
			}
		case opEncoding:
			if s.encoding != nil {
				return fiveByteInt(l.encoding)
			}
		case opCharStrings:
			return fiveByteInt(l.charStrings)
		case opPrivate:
			if s.fdSelect == nil {
				return slices.Concat(fiveByteInt(privateLen), fiveByteInt(privateOff))
			}
		case opFDArray:
			return fiveByteInt(l.fdArray)
		case opFDSelect:
			return fiveByteInt(l.fdSelect)
		}
		return nil
	})
}

// rewriteOffsets returns entries as a DICT, the operands of each entry
// replaced by what operands returns for it when that is not nil, and UniqueID
// and XUID dropped.
func rewriteOffsets(entries []dictEntry, operands func(dictEntry) []byte) []byte {
	var out []byte
	for _, e := range entries {
		if e.op == opUniqueID || e.op == opXUID {
			continue
		}
		if v := operands(e); v != nil {
			out = append(out, v...)
		} else {
			out = append(out, e.raw...)
		}
		out = append(out, e.opBytes()...)
	}
	return out
}

// dict returns the Private DICT with its Subrs offset pointing right after
// it, where [inPlaceSource.assemble] writes the local Subrs INDEX.
func (p *privateBlock) dict() []byte {
	var out []byte
	for _, e := range p.entries {
		if e.op == opSubrs {
			continue
		}
		out = append(out, e.raw...)
		out = append(out, e.opBytes()...)
	}
	if p.subrs != nil {
		// The Subrs operand is the five-byte form and its operator one byte.
		out = append(out, fiveByteInt(len(out)+6)...)
		out = append(out, opSubrs)
	}
	return out
}

// Charset returns the charset of a program [SubsetInPlace] reads: the SID of
// each glyph's name in a name-keyed program, or the CID of each glyph in a
// CID-keyed one, indexed by glyph ID, and whether the program is CID-keyed.
// It fails where SubsetInPlace does.
func Charset(data []byte) (entries []int, cidKeyed bool, err error) {
	src, err := readInPlaceSource(data)
	if err != nil {
		return nil, false, err
	}
	return src.charset, src.fdSelect != nil, nil
}
