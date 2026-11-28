package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// lzxWriter writes an LZX bitstream as the decoder reads it: 16-bit
// little-endian words, each from its most significant bit.
type lzxWriter struct {
	out []byte
	cur uint16
	n   uint
}

func (w *lzxWriter) put(v uint32, n uint) {
	for i := n; i > 0; i-- {
		w.cur = w.cur<<1 | uint16(v>>(i-1)&1)
		if w.n++; w.n == 16 {
			w.out = binary.LittleEndian.AppendUint16(w.out, w.cur)
			w.cur, w.n = 0, 0
		}
	}
}

func (w *lzxWriter) align() {
	if w.n > 0 {
		w.put(0, 16-w.n)
	}
}

// lzxTestStream is a test encoder over trees of uniform code lengths, whose
// canonical codes are then the symbols themselves: a pretree of 5 bits,
// a main tree of 9 (the last four elements unused), a length tree of 8
// and an aligned tree of 3. It keeps the output the decoder must give and
// the three repeated offsets.
type lzxTestStream struct {
	w      lzxWriter
	want   []byte
	r      [3]uint32
	frames int
	kind   uint32
}

// lzxTestWindowBits is a window of two frames, so that a match may run past
// the first.
const lzxTestWindowBits = 16

func newLZXTestStream() *lzxTestStream {
	s := &lzxTestStream{r: [3]uint32{1, 1, 1}}
	s.w.put(0, 1) // no E8 translation
	return s
}

// lengths sends n code lengths of want over a previous length of prev,
// as runs of the pretree's code 19 where it can, then zeros of the code
// 17 for the last zeros.
func (s *lzxTestStream) lengths(n int, prev, want uint32, zeros int) {
	for range lzxPretreeElements {
		s.w.put(5, 4)
	}
	z := (prev + 17 - want) % 17
	for n >= 5 {
		s.w.put(19, 5)
		s.w.put(1, 1)
		s.w.put(z, 5)
		n -= 5
	}
	for ; n > 0; n-- {
		s.w.put(z, 5)
	}
	if zeros > 0 {
		s.w.put(17, 5)
		s.w.put(uint32(zeros-4), 4) //nolint:gosec // a test's small count
	}
}

// block starts a verbatim (1) or aligned offset (2) block of size bytes;
// first says whether it is the stream's first tree-coded block.
func (s *lzxTestStream) block(kind uint32, size int, first bool) {
	s.kind = kind
	s.w.put(kind, 3)
	s.w.put(uint32(size), 24) //nolint:gosec // a test's small size
	if kind == 2 {
		for range lzxAlignedElements {
			s.w.put(3, 3)
		}
	}
	prevMain, prevLength := uint32(9), uint32(8)
	if first {
		prevMain, prevLength = 0, 0
	}
	slots := lzxPositionSlots[lzxTestWindowBits]
	s.lengths(256, prevMain, 9, 0)
	s.lengths(slots*8-4, prevMain, 9, 4)
	s.lengths(lzxLengthElements, prevLength, 8, 0)
}

// endSymbol aligns the stream at each frame's end, as the decoder reads it.
func (s *lzxTestStream) endSymbol() {
	if len(s.want) >= (s.frames+1)*lzxFrame {
		s.frames++
		s.w.align()
	}
}

func (s *lzxTestStream) literal(b byte) {
	s.w.put(uint32(b), 9)
	s.want = append(s.want, b)
	s.endSymbol()
}

// match sends a match of length bytes at a position slot, with the footer
// bits verbatim (and the aligned symbol of an aligned block's slot with 3
// or more), and appends what it copies.
func (s *lzxTestStream) match(slot int, length int, footer, aligned uint32) {
	l := min(length-lzxMinMatch, 7)
	s.w.put(uint32(256+slot*8+l), 9) //nolint:gosec // a test's small element
	if l == 7 {
		s.w.put(uint32(length-lzxMinMatch-7), 8) //nolint:gosec // a test's small length
	}
	var offset uint32
	switch slot {
	case 0:
		offset = s.r[0]
	case 1:
		s.r[0], s.r[1] = s.r[1], s.r[0]
		offset = s.r[0]
	case 2:
		s.r[0], s.r[2] = s.r[2], s.r[0]
		offset = s.r[0]
	default:
		extra := lzxExtraBits[slot]
		offset = lzxPositionBase[slot] - 2
		if s.kind == 2 && extra >= 3 {
			s.w.put(footer, extra-3)
			s.w.put(aligned, 3)
			offset += footer<<3 + aligned
		} else {
			s.w.put(footer, extra)
			offset += footer
		}
		s.r[2], s.r[1], s.r[0] = s.r[1], s.r[0], offset
	}
	for range length {
		s.want = append(s.want, s.want[len(s.want)-int(offset)])
	}
	s.endSymbol()
}

// uncompressed writes an uncompressed block of data.
func (s *lzxTestStream) uncompressed(data []byte) {
	s.w.put(3, 3)
	s.w.put(uint32(len(data)), 24) //nolint:gosec // a test's small size
	if s.w.n == 0 {
		s.w.put(0, 16)
	}
	s.w.align()
	s.r = [3]uint32{7, 8, 9}
	for _, r := range s.r {
		s.w.out = binary.LittleEndian.AppendUint32(s.w.out, r)
	}
	s.w.out = append(s.w.out, data...)
	if len(data)%2 == 1 {
		s.w.out = append(s.w.out, 0)
	}
	s.want = append(s.want, data...)
}

// testLZXStream returns an LZX stream of three blocks, a verbatim one that
// crosses a frame with a match running past it, an uncompressed one of odd
// length and an aligned offset one, and the bytes it decodes to.
func testLZXStream() (packed, want []byte) {
	s := newLZXTestStream()
	s.block(1, 40000, true)
	text := []byte("The quick brown fox jumps over the lazy dog. ")
	for len(s.want) < 40000-1000 {
		for _, b := range text {
			s.literal(b)
		}
		s.match(10, 20, 13, 0) // offset 32 + 13: 45 back, the text's length
		s.match(0, 9, 0, 0)    // the same offset again
		s.literal('!')
		s.match(4, 2, 1, 0)                               // offset 3
		s.match(1, 257, 0, 0)                             // swap back to 45, the longest match
		s.match(2, 3, 0, 0)                               // the third offset, 1
		s.match(3, min(40000-len(s.want)-300, 120), 0, 0) // offset 1 again
	}
	for len(s.want) < 40000 {
		s.literal(byte(len(s.want)))
	}
	s.uncompressed([]byte("an uncompressed block of odd length"))
	s.block(2, 2000, false)
	start := len(s.want)
	for i := range 40 {
		s.literal(byte('a' + i%26))
	}
	for len(s.want) < start+2000-20 {
		s.match(8, 5, 0, 5)  // offset 14 + 5
		s.match(10, 6, 1, 2) // offset 32 + 8 + 2
	}
	for len(s.want) < start+2000 {
		s.literal('z')
	}
	s.w.align()
	return s.w.out, s.want
}

// testCabinet wraps an LZX stream in a cabinet of one folder, behind a stub
// as a self-extracting program has: a file of the first 1000 bytes of
// each name but the last, which takes the rest.
func testCabinet(packed []byte, size int, names ...string) []byte {
	if len(names) == 0 {
		names = []string{"one.txt", "two.bin"}
	}
	var entries []byte
	for i, name := range names {
		n := 1000
		if i == len(names)-1 {
			n = size - 1000*i
		}
		entries = binary.LittleEndian.AppendUint32(entries, uint32(n))      //nolint:gosec // a test's small size
		entries = binary.LittleEndian.AppendUint32(entries, uint32(1000*i)) //nolint:gosec // a test's small size
		entries = append(entries, 0, 0, 0, 0, 0, 0, 0, 0)
		entries = append(entries, name...)
		entries = append(entries, 0)
	}
	dataStart := 36 + 8 + len(entries)
	var blocks []byte
	for rest, i := size, 0; rest > 0; i++ {
		u := min(rest, lzxFrame)
		var chunk []byte
		if i == 0 {
			chunk = packed
		}
		blocks = binary.LittleEndian.AppendUint32(blocks, 0)
		blocks = binary.LittleEndian.AppendUint16(blocks, uint16(len(chunk))) //nolint:gosec // a test's small size
		blocks = binary.LittleEndian.AppendUint16(blocks, uint16(u))          //nolint:gosec // at most a frame
		blocks = append(blocks, chunk...)
		rest -= u
	}
	cab := []byte("MSCF")
	cab = binary.LittleEndian.AppendUint32(cab, 0)
	cab = binary.LittleEndian.AppendUint32(cab, uint32(dataStart+len(blocks))) //nolint:gosec // a test's small size
	cab = binary.LittleEndian.AppendUint32(cab, 0)
	cab = binary.LittleEndian.AppendUint32(cab, 44)
	cab = binary.LittleEndian.AppendUint32(cab, 0)
	cab = append(cab, 3, 1, 1, 0, byte(len(names)), 0, 0, 0, 0, 0, 0, 0)
	cab = binary.LittleEndian.AppendUint32(cab, uint32(dataStart)) //nolint:gosec // a test's small size
	cab = binary.LittleEndian.AppendUint16(cab, uint16((size+lzxFrame-1)/lzxFrame))
	cab = binary.LittleEndian.AppendUint16(cab, 3|lzxTestWindowBits<<8)
	cab = append(cab, entries...)
	cab = append(cab, blocks...)
	return append([]byte("MZ a stub that says MSCF once\x00\x00"), cab...)
}

func TestExtractCabinet_LZXBlocksOfEveryKind(t *testing.T) {
	t.Parallel()
	packed, want := testLZXStream()
	files, err := extractCabinet(testCabinet(packed, len(want)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(files["one.txt"], want[:1000]) || !bytes.Equal(files["two.bin"], want[1000:]) || len(files) != 2 {
		t.Errorf("unpacked %d files; one.txt %q...", len(files), files["one.txt"][:min(40, len(files["one.txt"]))])
	}
}

func TestExtractCabinet_RefusesMalformedInput(t *testing.T) {
	t.Parallel()
	packed, want := testLZXStream()
	good := testCabinet(packed, len(want))
	cabAt := bytes.LastIndex(good, []byte("MSCF"))
	mutate := func(f func(b []byte) []byte) []byte { return f(bytes.Clone(good)) }
	for name, data := range map[string][]byte{
		"no cabinet":        []byte("MZ nothing here"),
		"truncated":         good[:len(good)-100],
		"header only":       good[:cabAt+40],
		"a set of cabinets": mutate(func(b []byte) []byte { b[cabAt+30] = cabNextCabinet; return b }),
		"stored, short": mutate(func(b []byte) []byte {
			b[cabAt+42] = 0
			return b
		}),
		"compression type": mutate(func(b []byte) []byte { b[cabAt+42] = 2; return b }),
		"window":           mutate(func(b []byte) []byte { b[cabAt+43] = 22; return b }),
		"file past its folder": mutate(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[cabAt+44:], 1<<30)
			return b
		}),
		"file in no folder": mutate(func(b []byte) []byte { b[cabAt+44+8] = 5; return b }),
		"cut in its file list": func() []byte {
			b := bytes.Clone(good[:cabAt+44+16+3])
			binary.LittleEndian.PutUint32(b[cabAt+8:], uint32(len(b)-cabAt)) //nolint:gosec // a test's small size
			return b
		}(),
		"block past a frame": mutate(func(b []byte) []byte {
			first := cabAt + int(binary.LittleEndian.Uint32(b[cabAt+36:]))
			binary.LittleEndian.PutUint16(b[first+6:], lzxFrame+1)
			return b
		}),
	} {
		if _, err := extractCabinet(data); !errors.Is(err, errCabinet) && !errors.Is(err, errLZX) {
			t.Errorf("%s: %v, want a malformed cabinet", name, err)
		}
	}

	stream := func(kind, size uint32, pretree uint32) []byte {
		var w lzxWriter
		w.put(0, 1)
		w.put(kind, 3)
		w.put(size, 24)
		for range lzxPretreeElements {
			w.put(pretree, 4)
		}
		w.put(0, 16)
		w.align()
		return w.out
	}
	for name, stream := range map[string][]byte{
		"empty":          nil,
		"truncated":      packed[:len(packed)/2],
		"block type":     stream(7, 10, 5),
		"empty block":    stream(1, 0, 5),
		"oversubscribed": stream(1, 10, 1),
		"no such code":   stream(1, 10, 0),
	} {
		if _, err := decodeLZX(stream, lzxTestWindowBits, len(want)); !errors.Is(err, errLZX) {
			t.Errorf("%s: %v, want a malformed stream", name, err)
		}
	}
	if _, err := decodeLZX(packed, lzxTestWindowBits, maxCabinetFolderBytes+1); !errors.Is(err, errLZX) {
		t.Errorf("a folder past the cap: %v", err)
	}
}

// TestExtractCabinet_TheCoreFontsPackages unpacks the two packages the
// corefonts release keeps, as `corpus fetch --corpus=fonts/corefonts`
// installs them, and holds each member to its pin.
func TestExtractCabinet_TheCoreFontsPackages(t *testing.T) {
	t.Parallel()
	pins := pinnedValues(t)
	dir := filepath.Join(fixtureFontsRoot(), coreFontsDir)
	r := coreFontsRelease(func(k string) string { return pins[k] })
	for _, p := range r.packages {
		data, err := os.ReadFile(filepath.Join(dir, p.name)) //nolint:gosec // a fixture font package
		if errors.Is(err, os.ErrNotExist) {
			t.Skipf("no %s (run go run ./test/integration/cmd/corpus fetch --corpus=fonts/%s)", p.name, coreFontsDir)
		}
		if err != nil {
			t.Fatal(err)
		}
		files, err := extractCabinet(data)
		if err != nil {
			t.Fatalf("%s: %v", p.name, err)
		}
		for _, m := range p.members {
			sum := sha256.Sum256(files[m.name])
			if got := hex.EncodeToString(sum[:]); got != pins[m.shaPin] {
				t.Errorf("%s of %s hashes to %s, %s pins %s", m.name, p.name, got, m.shaPin, pins[m.shaPin])
			}
		}
	}
}

// pinnedValues reads the pins of versions.env.
func pinnedValues(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "corpus", versionsFileName))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := parsePins(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	pins := map[string]string{}
	for _, e := range entries {
		pins[e.Key] = e.Value
	}
	return pins
}

// TestDecodeLZX_RefusesARepeatedOffsetPastTheWindow sends an uncompressed
// block whose stored repeated offset is past any window, then a match that
// takes it.
func TestDecodeLZX_RefusesARepeatedOffsetPastTheWindow(t *testing.T) {
	t.Parallel()
	s := newLZXTestStream()
	s.uncompressed([]byte("ab"))
	binary.LittleEndian.PutUint32(s.w.out[len(s.w.out)-14:], 0xfffffff0)
	s.block(1, 5, true)
	s.w.put(256+5-lzxMinMatch, 9) // slot 0, the repeated offset, 5 bytes
	s.w.align()
	if _, err := decodeLZX(s.w.out, lzxTestWindowBits, 7); !errors.Is(err, errLZX) {
		t.Errorf("%v, want a malformed stream", err)
	}
}
