package main

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// The LZX decoder of the Microsoft cabinet format ([MS-CAB] 2.1, and the
// base LZX format the LZX DELTA specification describes): a sliding window
// of 2^15 to 2^21 bytes, three kinds of block (verbatim, aligned offset,
// uncompressed), canonical Huffman trees whose code lengths each block
// sends as differences from the previous block's, and Intel E8 call
// translation. It decodes only what the rig's fixture fonts need, a folder
// held in memory, and reports a malformed stream as an error.

// errLZX reports a malformed LZX stream.
var errLZX = errors.New("malformed LZX stream")

const (
	// lzxFrame is the uncompressed size of one frame: the input realigns
	// to 16 bits after each, and Intel E8 translation works a frame at a
	// time.
	lzxFrame = 32768
	// lzxMinMatch is the shortest match; a match length is its main
	// element's low three bits, or the length tree's symbol plus 7,
	// plus this.
	lzxMinMatch = 2
	// lzxLengthElements is the size of the length tree.
	lzxLengthElements = 249
	// lzxPretreeElements is the size of the pretree that codes the other
	// trees' lengths.
	lzxPretreeElements = 20
	// lzxAlignedElements is the size of the aligned offset tree.
	lzxAlignedElements = 8
	// lzxMaxCodeLength is the longest Huffman code the format allows.
	lzxMaxCodeLength = 16
)

// lzxPositionSlots is the number of position slots of each window size,
// 2^15 to 2^21 ([MS-CAB] 2.1, the LZX window sizes).
var lzxPositionSlots = map[uint]int{15: 30, 16: 32, 17: 34, 18: 36, 19: 38, 20: 42, 21: 50}

// lzxExtraBits and lzxPositionBase give each position slot its count of
// footer bits and its first offset (plus 2, the three repeated offsets
// taking slots 0 to 2).
var lzxExtraBits, lzxPositionBase = func() ([51]uint, [51]uint32) {
	var extra [51]uint
	var base [51]uint32
	j := uint(0)
	for i := 0; i < 51; i += 2 {
		extra[i] = j
		if i+1 < 51 {
			extra[i+1] = j
		}
		if i != 0 && j < 17 {
			j++
		}
	}
	for i := 1; i < 51; i++ {
		base[i] = base[i-1] + 1<<extra[i-1]
	}
	return extra, base
}()

// lzxBits reads an LZX bitstream: 16-bit little-endian words, each read
// from its most significant bit.
type lzxBits struct {
	data []byte
	pos  int
	cur  uint16
	left uint // bits of cur not yet read
}

func (b *lzxBits) bit() (uint32, error) {
	if b.left == 0 {
		if b.pos+2 > len(b.data) {
			return 0, fmt.Errorf("%w: input ends inside the bitstream", errLZX)
		}
		b.cur = binary.LittleEndian.Uint16(b.data[b.pos:])
		b.pos += 2
		b.left = 16
	}
	b.left--
	return uint32(b.cur>>b.left) & 1, nil
}

func (b *lzxBits) bits(n uint) (uint32, error) {
	var v uint32
	for range n {
		x, err := b.bit()
		if err != nil {
			return 0, err
		}
		v = v<<1 | x
	}
	return v, nil
}

// align drops the rest of the current 16-bit word.
func (b *lzxBits) align() { b.left = 0 }

// lzxTree is a canonical Huffman code, decoded a bit at a time: counts of
// each code length and the symbols in code order.
type lzxTree struct {
	count   [lzxMaxCodeLength + 1]uint16
	symbols []uint16
}

// build makes the code of lengths, refusing an oversubscribed one. An
// incomplete code is accepted (a tree that codes nothing is all zeros);
// decoding a code it lacks fails.
func (t *lzxTree) build(lengths []uint8) error {
	t.count = [lzxMaxCodeLength + 1]uint16{}
	for _, l := range lengths {
		if l > lzxMaxCodeLength {
			return fmt.Errorf("%w: code length %d", errLZX, l)
		}
		t.count[l]++
	}
	t.count[0] = 0
	room := 1
	for l := 1; l <= lzxMaxCodeLength; l++ {
		room = room<<1 - int(t.count[l])
		if room < 0 {
			return fmt.Errorf("%w: oversubscribed code", errLZX)
		}
	}
	var offs [lzxMaxCodeLength + 2]uint16
	for l := 1; l <= lzxMaxCodeLength; l++ {
		offs[l+1] = offs[l] + t.count[l]
	}
	t.symbols = make([]uint16, offs[lzxMaxCodeLength+1])
	for s, l := range lengths {
		if l != 0 {
			t.symbols[offs[l]] = uint16(s) //nolint:gosec // fits uint16: a tree has at most 256 + 50*8 elements
			offs[l]++
		}
	}
	return nil
}

func (t *lzxTree) decode(b *lzxBits) (int, error) {
	code, first, index := 0, 0, 0
	for l := 1; l <= lzxMaxCodeLength; l++ {
		x, err := b.bit()
		if err != nil {
			return 0, err
		}
		code |= int(x)
		count := int(t.count[l])
		if code-first < count {
			return int(t.symbols[index+code-first]), nil
		}
		index += count
		first = (first + count) << 1
		code <<= 1
	}
	return 0, fmt.Errorf("%w: a code no tree element has", errLZX)
}

// lzxDecoder holds the state LZX carries from block to block in a folder.
type lzxDecoder struct {
	in     lzxBits
	window []byte
	wpos   int
	// fpos is where the frame being decoded starts in the window: a match
	// that ran past the previous frame's end left wpos ahead of it.
	fpos       int
	slots      int
	r          [3]uint32
	mainLens   []uint8
	lengthLens [lzxLengthElements]uint8
	main       lzxTree
	length     lzxTree
	aligned    lzxTree
	// kind and remaining describe the block being decoded: 1 verbatim,
	// 2 aligned offset, 3 uncompressed; 0 before the first.
	kind      uint32
	remaining int
	e8        bool
	e8Size    int32
}

// decodeLZX decodes an LZX stream of a window of 2^windowBits bytes into
// exactly size bytes.
func decodeLZX(data []byte, windowBits uint, size int) ([]byte, error) {
	slots, ok := lzxPositionSlots[windowBits]
	if !ok {
		return nil, fmt.Errorf("%w: window of 2^%d bytes", errLZX, windowBits)
	}
	if size < 0 || size > maxCabinetFolderBytes {
		return nil, fmt.Errorf("%w: %d bytes uncompressed, more than %d", errLZX, size, maxCabinetFolderBytes)
	}
	d := &lzxDecoder{
		in:       lzxBits{data: data},
		window:   make([]byte, 1<<windowBits),
		slots:    slots,
		r:        [3]uint32{1, 1, 1},
		mainLens: make([]uint8, 256+slots*8),
	}
	e8, err := d.in.bit()
	if err != nil {
		return nil, err
	}
	if e8 == 1 {
		v, err := d.in.bits(32)
		if err != nil {
			return nil, err
		}
		d.e8, d.e8Size = true, int32(v) //nolint:gosec // a 32-bit field of the format, signed as the translation compares it
	}
	out := make([]byte, 0, size)
	for len(out) < size {
		n := min(lzxFrame, size-len(out))
		if err := d.frame(n); err != nil {
			return nil, fmt.Errorf("frame at byte %d: %w", len(out), err)
		}
		frame := d.window[d.fpos : d.fpos+n]
		if d.e8 && len(out) < 1<<30 && n > 10 {
			frame = append([]byte(nil), frame...)
			d.translate(frame, len(out))
		}
		out = append(out, frame...)
		if d.fpos += n; d.fpos == len(d.window) {
			d.fpos, d.wpos = 0, 0
		}
		d.in.align()
	}
	return out, nil
}

// frame decodes the n bytes of the window from fpos. A frame never wraps
// the window, whose size is a multiple of the frame's. A match may run past
// the frame's end into the next: the bytes past it count against the block.
func (d *lzxDecoder) frame(n int) error {
	if d.fpos+n > len(d.window) {
		return fmt.Errorf("%w: frame past the window", errLZX)
	}
	end := d.fpos + n
	for d.wpos < end {
		if d.remaining == 0 {
			if d.kind == 3 && d.in.pos&1 == 1 {
				d.in.pos++ // an uncompressed block of odd length is padded
			}
			if err := d.blockHeader(); err != nil {
				return err
			}
			continue
		}
		if d.kind == 3 {
			k := min(d.remaining, end-d.wpos)
			if d.in.pos+k > len(d.in.data) {
				return fmt.Errorf("%w: uncompressed block past the input", errLZX)
			}
			copy(d.window[d.wpos:], d.in.data[d.in.pos:d.in.pos+k])
			d.in.pos += k
			d.wpos += k
			d.remaining -= k
			continue
		}
		before := d.wpos
		if err := d.symbol(); err != nil {
			return err
		}
		d.remaining -= d.wpos - before
		if d.remaining < 0 {
			return fmt.Errorf("%w: a match runs past its block", errLZX)
		}
	}
	return nil
}

func (d *lzxDecoder) blockHeader() error {
	kind, err := d.in.bits(3)
	if err != nil {
		return err
	}
	size, err := d.in.bits(24)
	if err != nil {
		return err
	}
	if size == 0 {
		return fmt.Errorf("%w: empty block", errLZX)
	}
	d.kind, d.remaining = kind, int(size) // fits int: 24 bits
	switch kind {
	case 2:
		var lens [lzxAlignedElements]uint8
		for i := range lens {
			v, err := d.in.bits(3)
			if err != nil {
				return err
			}
			lens[i] = uint8(v) //nolint:gosec // fits uint8: 3 bits
		}
		if err := d.aligned.build(lens[:]); err != nil {
			return err
		}
		fallthrough
	case 1:
		if err := d.readLengths(d.mainLens, 0, 256); err != nil {
			return err
		}
		if err := d.readLengths(d.mainLens, 256, len(d.mainLens)); err != nil {
			return err
		}
		if err := d.main.build(d.mainLens); err != nil {
			return err
		}
		if err := d.readLengths(d.lengthLens[:], 0, lzxLengthElements); err != nil {
			return err
		}
		return d.length.build(d.lengthLens[:])
	case 3:
		if d.in.left == 0 {
			d.in.pos += 2 // aligned already: a whole word of padding
		}
		d.in.align()
		if d.in.pos+12 > len(d.in.data) {
			return fmt.Errorf("%w: uncompressed block header past the input", errLZX)
		}
		for i := range d.r {
			d.r[i] = binary.LittleEndian.Uint32(d.in.data[d.in.pos+4*i:])
		}
		d.in.pos += 12
		return nil
	}
	return fmt.Errorf("%w: block type %d", errLZX, kind)
}

// readLengths reads lens[first:last] through a pretree, each a difference
// from the length the previous block gave the element, modulo 17.
func (d *lzxDecoder) readLengths(lens []uint8, first, last int) error {
	var pre [lzxPretreeElements]uint8
	for i := range pre {
		v, err := d.in.bits(4)
		if err != nil {
			return err
		}
		pre[i] = uint8(v) //nolint:gosec // fits uint8: 4 bits
	}
	var tree lzxTree
	if err := tree.build(pre[:]); err != nil {
		return err
	}
	for x := first; x < last; {
		z, err := tree.decode(&d.in)
		if err != nil {
			return err
		}
		run := 1
		switch z {
		case 17, 18:
			extra, add := uint(4), 4
			if z == 18 {
				extra, add = 5, 20
			}
			v, err := d.in.bits(extra)
			if err != nil {
				return err
			}
			run, z = add+int(v), -1
		case 19:
			v, err := d.in.bits(1)
			if err != nil {
				return err
			}
			run = 4 + int(v)
			if z, err = tree.decode(&d.in); err != nil {
				return err
			}
			if z > 16 {
				return fmt.Errorf("%w: pretree run of code %d", errLZX, z)
			}
		}
		if x+run > last {
			return fmt.Errorf("%w: code length run past its tree", errLZX)
		}
		// A run of one length takes the first element's previous length
		// for all of them.
		var value uint8
		if z >= 0 {
			value = uint8((int(lens[x]) - z + 17) % 17) //nolint:gosec // fits uint8: under 17
		}
		for range run {
			lens[x] = value
			x++
		}
	}
	return nil
}

// symbol decodes one literal or match into the window.
func (d *lzxDecoder) symbol() error {
	m, err := d.main.decode(&d.in)
	if err != nil {
		return err
	}
	if m < 256 {
		d.window[d.wpos] = byte(m) //nolint:gosec // fits byte: a literal is under 256
		d.wpos++
		return nil
	}
	m -= 256
	length := m & 7
	if length == 7 {
		l, err := d.length.decode(&d.in)
		if err != nil {
			return err
		}
		length += l
	}
	length += lzxMinMatch
	offset, err := d.offset(m >> 3)
	if err != nil {
		return err
	}
	if offset == 0 || int64(offset) > int64(len(d.window)) {
		return fmt.Errorf("%w: match offset %d", errLZX, offset)
	}
	if d.wpos+length > len(d.window) {
		return fmt.Errorf("%w: match past the window's end", errLZX)
	}
	src := d.wpos - int(offset) // fits int: offset is at most the window's size
	if src < 0 {
		src += len(d.window)
	}
	for range length {
		d.window[d.wpos] = d.window[src]
		d.wpos++
		src++
		if src == len(d.window) {
			src = 0
		}
	}
	return nil
}

// offset reads a match's offset for its position slot and updates the
// three repeated offsets.
func (d *lzxDecoder) offset(slot int) (uint32, error) {
	switch slot {
	case 0:
		return d.r[0], nil
	case 1:
		d.r[0], d.r[1] = d.r[1], d.r[0]
		return d.r[0], nil
	case 2:
		d.r[0], d.r[2] = d.r[2], d.r[0]
		return d.r[0], nil
	}
	if slot >= d.slots {
		return 0, fmt.Errorf("%w: position slot %d", errLZX, slot)
	}
	extra := lzxExtraBits[slot]
	offset := lzxPositionBase[slot] - 2
	switch {
	case d.kind == 2 && extra >= 3:
		v, err := d.in.bits(extra - 3)
		if err != nil {
			return 0, err
		}
		a, err := d.aligned.decode(&d.in)
		if err != nil {
			return 0, err
		}
		offset += v<<3 + uint32(a) //nolint:gosec // fits uint32: an aligned symbol is under 8
	default:
		v, err := d.in.bits(extra)
		if err != nil {
			return 0, err
		}
		offset += v
	}
	d.r[2], d.r[1], d.r[0] = d.r[1], d.r[0], offset
	return offset, nil
}

// translate undoes the Intel E8 call translation in a frame that starts at
// byte pos of the output: each E8 byte but in the last 10 is followed by an
// absolute target that the encoder made of a relative one.
func (d *lzxDecoder) translate(frame []byte, pos int) {
	for i := 0; i < len(frame)-10; i++ {
		if frame[i] != 0xE8 {
			continue
		}
		cur := int32(pos + i)                                 //nolint:gosec // fits int32: translation stops at 2^30 bytes
		abs := int32(binary.LittleEndian.Uint32(frame[i+1:])) //nolint:gosec // the format's signed 32-bit target
		if abs >= -cur && abs < d.e8Size {
			rel := abs - cur
			if abs < 0 {
				rel = abs + d.e8Size
			}
			binary.LittleEndian.PutUint32(frame[i+1:], uint32(rel)) //nolint:gosec // the format's signed 32-bit target
		}
		i += 4
	}
}
