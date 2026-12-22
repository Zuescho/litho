package jbig2

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// Segment types, ITU-T T.88, 7.3.
const (
	typeSymbolDictionary         = 0
	typeIntermediateText         = 4
	typeImmediateText            = 6
	typeImmediateLosslessText    = 7
	typePatternDictionary        = 16
	typeIntermediateHalftone     = 20
	typeImmediateHalftone        = 22
	typeImmediateLosslessHalf    = 23
	typeIntermediateGeneric      = 36
	typeImmediateGeneric         = 38
	typeImmediateLosslessGeneric = 39
	typeIntermediateRefinement   = 40
	typeImmediateRefinement      = 42
	typeImmediateLosslessRefine  = 43
	typePageInformation          = 48
	typeEndOfPage                = 49
	typeEndOfStripe              = 50
	typeEndOfFile                = 51
	typeProfiles                 = 52
	typeTables                   = 53
	typeExtension                = 62
)

// unknownDataLength is the segment data length an immediate generic region
// may carry when its length was not known as the header was written (T.88,
// 7.2.7).
const unknownDataLength = 0xFFFFFFFF

// segment is one parsed JBIG2 segment: the header fields of ITU-T T.88, 7.2
// that decoding uses, and the segment's data part.
type segment struct {
	number   uint32
	kind     int
	page     uint32
	referred []uint32
	data     []byte
	// rows is the row count an immediate generic region of unknown length
	// ends with (7.4.6.4), and -1 for every other segment.
	rows int64
}

// cursor reads big-endian fields from a byte slice (T.88, 5.4.2) and
// remembers the first read that ran past the end.
type cursor struct {
	b   []byte
	off int
	err error
}

func (c *cursor) take(n int) []byte {
	if c.err != nil {
		return nil
	}
	if n < 0 || n > len(c.b)-c.off {
		c.err = fmt.Errorf("%w: field of %d bytes at offset %d runs past the %d available", ErrMalformed, n, c.off, len(c.b))
		return nil
	}
	v := c.b[c.off : c.off+n]
	c.off += n
	return v
}

func (c *cursor) u8() uint8 {
	if v := c.take(1); v != nil {
		return v[0]
	}
	return 0
}

// s8 reads a one-byte signed value, which T.88, 5.4.4 stores in two's
// complement.
func (c *cursor) s8() int {
	v := int(c.u8())
	if v >= 0x80 {
		v -= 0x100
	}
	return v
}

// s32 reads a four-byte signed value, in two's complement (T.88, 5.4.4).
func (c *cursor) s32() int64 {
	v := int64(c.u32())
	if v >= 1<<31 {
		v -= 1 << 32
	}
	return v
}

func (c *cursor) u16() uint16 {
	if v := c.take(2); v != nil {
		return binary.BigEndian.Uint16(v)
	}
	return 0
}

func (c *cursor) u32() uint32 {
	if v := c.take(4); v != nil {
		return binary.BigEndian.Uint32(v)
	}
	return 0
}

// fileID opens the header of a standalone JBIG2 file (T.88, D.4.1).
var fileID = []byte{0x97, 'J', 'B', '2', 0x0D, 0x0A, 0x1A, 0x0A}

// The bits of a file header's flags byte (T.88, D.4.2): the segments are in
// the sequential organisation, not the random-access one, and the header
// leaves out the number of pages.
const (
	fileSequential   = 1 << 0
	fileUnknownPages = 1 << 1
)

// parseSegments splits data into segments: those of the embedded
// organisation of T.88, Annex D, where each segment header is immediately
// followed by its data part, or those of a standalone file.
//
// Deliberate leniency: ISO 32000-1, 7.4.7 has a JBIG2Decode stream hold the
// embedded organisation, with no file header and no end-of-page or
// end-of-file segment, but producers put a whole .jb2 file in the stream, and
// PDF.js reads one. The header's first byte would make the number of a first
// segment above 2.5 billion, so no embedded stream is taken for a file.
//
// The loops are bounded by len(data): every header is at least 11 bytes and
// each iteration consumes one.
//
// # Corpus evidence
//
//   - pdfjs jbig2_file_header.pdf: a page of 128 x 96 pixels as a sequential
//     file. Poppler does not draw it.
func parseSegments(data []byte) ([]segment, error) {
	base, file, random := 0, false, false
	if bytes.HasPrefix(data, fileID) {
		c := &cursor{b: data, off: len(fileID)}
		flags := c.u8()
		if flags&fileUnknownPages == 0 {
			c.u32() // the number of pages, which the segments show
		}
		if c.err != nil {
			return nil, fmt.Errorf("file header: %w", c.err)
		}
		base, file, random = c.off, true, flags&fileSequential == 0
	}
	if random {
		return parseRandomAccess(data, base)
	}
	var segs []segment
	for off := base; off < len(data); {
		seg, n, err := parseSegment(data[off:])
		if err != nil {
			return nil, fmt.Errorf("segment at offset %d: %w", off, err)
		}
		segs = append(segs, seg)
		off += n
		if file && seg.kind == typeEndOfFile {
			break
		}
	}
	return segs, nil
}

// parseRandomAccess splits a file in the random-access organisation (T.88,
// D.2) into segments: every segment header from off on, the end-of-file
// segment's last, then their data parts in the same order.
func parseRandomAccess(data []byte, off int) ([]segment, error) {
	type header struct {
		seg    segment
		length uint32
		at     int
	}
	var headers []header
	for ended := false; !ended; {
		seg, length, n, err := parseHeader(data[off:])
		if err != nil {
			return nil, fmt.Errorf("segment at offset %d: %w", off, err)
		}
		headers = append(headers, header{seg: seg, length: length, at: off})
		off += n
		ended = seg.kind == typeEndOfFile
	}
	segs := make([]segment, 0, len(headers))
	for _, h := range headers {
		seg, n, err := parseData(h.seg, h.length, data, off)
		if err != nil {
			return nil, fmt.Errorf("segment at offset %d: %w", h.at, err)
		}
		segs = append(segs, seg)
		off = n
	}
	return segs, nil
}

// parseSegment reads one segment header and its data part from b and returns
// the segment and the number of bytes it occupies.
func parseSegment(b []byte) (segment, int, error) {
	seg, length, n, err := parseHeader(b)
	if err != nil {
		return segment{}, 0, err
	}
	return parseData(seg, length, b, n)
}

// parseHeader reads one segment header from b and returns the segment, its
// data length field and the number of bytes the header occupies.
func parseHeader(b []byte) (segment, uint32, int, error) {
	c := &cursor{b: b}
	seg := segment{rows: -1}
	seg.number = c.u32()
	flags := c.u8()
	seg.kind = int(flags & 0x3F)
	longPage := flags&0x40 != 0

	// 7.2.4: the three high bits of the first byte give the referred-to
	// segment count, or 7 for the long form; 5 and 6 are forbidden.
	var count uint32
	if len(b) > c.off && b[c.off]>>5 == 7 {
		count = c.u32() & 0x1FFFFFFF
		// One retain bit for this segment and one per referred-to segment,
		// rounded up to whole bytes: 4 + (R + 1)/8 bytes in all.
		c.take(intconv.Clamp((uint64(count) + 8) / 8))
	} else {
		count = uint32(c.u8() >> 5)
		if count > 4 {
			return segment{}, 0, 0, fmt.Errorf("%w: referred-to segment count field holds the reserved value %d", ErrMalformed, count)
		}
	}

	// 7.2.5: the width of each referred-to number depends on this segment's
	// own number.
	refSize := 4
	switch {
	case seg.number <= 256:
		refSize = 1
	case seg.number <= 65536:
		refSize = 2
	}
	if c.err == nil && int64(count)*int64(refSize) > int64(len(b)-c.off) {
		return segment{}, 0, 0, fmt.Errorf("%w: segment %d refers to %d segments, more than its %d remaining bytes can hold",
			ErrMalformed, seg.number, count, len(b)-c.off)
	}
	if count > 0 && c.err == nil {
		seg.referred = make([]uint32, count)
		for i := range seg.referred {
			switch refSize {
			case 1:
				seg.referred[i] = uint32(c.u8())
			case 2:
				seg.referred[i] = uint32(c.u16())
			default:
				seg.referred[i] = c.u32()
			}
		}
	}

	if longPage {
		seg.page = c.u32()
	} else {
		seg.page = uint32(c.u8())
	}
	length := c.u32()
	if c.err != nil {
		return segment{}, 0, 0, c.err
	}

	return seg, length, c.off, nil
}

// parseData gives seg its data part, length bytes of b at start, and returns
// it with the offset the data part ends at.
func parseData(seg segment, length uint32, b []byte, start int) (segment, int, error) {
	if length == unknownDataLength {
		return parseUnknownLength(seg, b, start)
	}
	if int64(length) > int64(len(b)-start) {
		return segment{}, 0, fmt.Errorf("%w: segment %d declares %d data bytes, %d remain",
			ErrMalformed, seg.number, length, len(b)-start)
	}
	seg.data = b[start : start+int(length)] // fits int: at most len(b)-start, checked above
	return seg, start + int(length), nil    // fits int: at most len(b)-start, checked above
}

// parseUnknownLength finds the end of an immediate generic region whose data
// length field is 0xFFFFFFFF, by the procedure of T.88, 7.2.7: the data ends
// with a four-byte row count, preceded by 0xFF 0xAC when the region is
// arithmetically coded and by 0x00 0x00 when it is MMR coded. Neither sequence
// can occur earlier in coded data of its kind (7.4.6.4, NOTE).
//
// The search starts after the generic region segment data header, so the
// signed AT offsets it holds cannot be mistaken for the end sequence.
func parseUnknownLength(seg segment, b []byte, start int) (segment, int, error) {
	if seg.kind != typeImmediateGeneric {
		return segment{}, 0, fmt.Errorf("%w: segment %d of type %d has unknown data length, which only an immediate generic region may",
			ErrMalformed, seg.number, seg.kind)
	}
	data := b[start:]
	if len(data) < regionInfoSize+1 {
		return segment{}, 0, fmt.Errorf("%w: generic region segment %d is shorter than its header", ErrMalformed, seg.number)
	}
	flags := data[regionInfoSize]
	mmr := flags&1 != 0
	header := regionInfoSize + 1
	end := []byte{0xFF, 0xAC}
	if mmr {
		end = []byte{0x00, 0x00}
	} else {
		header += genericATBytes(int(flags>>1) & 3)
	}
	if header > len(data) {
		return segment{}, 0, fmt.Errorf("%w: generic region segment %d is shorter than its header", ErrMalformed, seg.number)
	}
	i := bytes.Index(data[header:], end)
	if i < 0 || header+i+len(end)+4 > len(data) {
		return segment{}, 0, fmt.Errorf("%w: generic region segment %d of unknown length has no end sequence", ErrMalformed, seg.number)
	}
	rowsAt := header + i + len(end)
	seg.rows = int64(binary.BigEndian.Uint32(data[rowsAt:]))
	seg.data = data[:rowsAt+4]
	return seg, start + rowsAt + 4, nil
}
