package dib

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"slices"
	"testing"
)

// info returns a BITMAPINFOHEADER of size bytes, its fields past the
// fortieth byte rest.
func info(size, w, h, bpp, compression, used int, rest ...uint32) []byte {
	b := make([]byte, size)
	binary.LittleEndian.PutUint32(b, uint32(size))
	binary.LittleEndian.PutUint32(b[4:], uint32(int32(w)))
	binary.LittleEndian.PutUint32(b[8:], uint32(int32(h)))
	binary.LittleEndian.PutUint16(b[12:], 1)
	binary.LittleEndian.PutUint16(b[14:], uint16(bpp))
	binary.LittleEndian.PutUint32(b[16:], uint32(compression))
	binary.LittleEndian.PutUint32(b[32:], uint32(used))
	for i, v := range rest {
		if 40+4*i < size {
			binary.LittleEndian.PutUint32(b[40+4*i:], v)
		} else {
			b = binary.LittleEndian.AppendUint32(b, v)
		}
	}
	return b
}

// core returns a BITMAPCOREHEADER.
func core(w, h, bpp int) []byte {
	b := binary.LittleEndian.AppendUint32(nil, 12)
	for _, v := range []int{w, h, 1, bpp} {
		b = binary.LittleEndian.AppendUint16(b, uint16(v))
	}
	return b
}

// table returns n colours, entry i of red 16*i and blue 255-i, each of
// entry bytes.
func table(n, entry int) []byte {
	var b []byte
	for i := range n {
		b = append(b, append([]byte{uint8(255 - i), 0, uint8(16 * i)}, make([]byte, entry-3)...)...)
	}
	return b
}

// TestDecodeIndexed_ReadsEveryDepthAndCoding decodes a bitmap of 4 by 2
// pixels in each layout and compares its indexes, or its colours.
func TestDecodeIndexed_ReadsEveryDepthAndCoding(t *testing.T) {
	t.Parallel()
	red, green, blue := color.NRGBA{R: 255, A: 255}, color.NRGBA{G: 255, A: 255}, color.NRGBA{B: 255, A: 255}
	flags := []color.NRGBA{red, green, blue, red, blue, blue, green, green}
	for _, tc := range []struct {
		name    string
		data    []byte
		indexes []uint8
		colors  []color.NRGBA
	}{
		{"1 bit", slices.Concat(info(40, 4, 2, 1, 0, 0), table(2, 4), []byte{0x30, 0, 0, 0, 0xA0, 0, 0, 0}), []uint8{1, 0, 1, 0, 0, 0, 1, 1}, nil},
		{"1 bit, OS/2 1.x", slices.Concat(core(4, 2, 1), table(2, 3), []byte{0x30, 0, 0, 0, 0xA0, 0, 0, 0}), []uint8{1, 0, 1, 0, 0, 0, 1, 1}, nil},
		{"4 bits", slices.Concat(info(40, 4, 2, 4, 0, 0), table(16, 4), []byte{0x56, 0x78, 0, 0, 0x12, 0x34, 0, 0}), []uint8{1, 2, 3, 4, 5, 6, 7, 8}, nil},
		{"4 bits, OS/2 2.x", slices.Concat(info(64, 4, 2, 4, 0, 0), table(16, 4), []byte{0x56, 0x78, 0, 0, 0x12, 0x34, 0, 0}), []uint8{1, 2, 3, 4, 5, 6, 7, 8}, nil},
		{"4 bits, top row first, 9 colours", slices.Concat(info(40, 4, -2, 4, 0, 9), table(9, 4), []byte{0x12, 0x34, 0, 0, 0x56, 0x78, 0, 0}), []uint8{1, 2, 3, 4, 5, 6, 7, 8}, nil},
		{"8 bits", slices.Concat(info(40, 4, 2, 8, 0, 9), table(9, 4), []byte{5, 6, 7, 8, 1, 2, 3, 4}), []uint8{1, 2, 3, 4, 5, 6, 7, 8}, nil},
		{"RLE8: a run, literals, an end of line", slices.Concat(info(40, 4, 2, 8, 1, 9), table(9, 4), []byte{4, 7, 0, 0, 0, 3, 1, 2, 3, 0, 1, 4, 0, 1}), []uint8{1, 2, 3, 4, 7, 7, 7, 7}, nil},
		{"RLE8: a move, an end before the last pixel", slices.Concat(info(40, 4, 2, 8, 1, 9), table(9, 4), []byte{1, 7, 0, 2, 1, 1, 1, 5, 0, 1}), []uint8{0, 0, 5, 0, 7, 0, 0, 0}, nil},
		{"RLE4", slices.Concat(info(40, 4, 2, 4, 2, 0), table(16, 4), []byte{4, 0x56, 0, 0, 0, 3, 0x12, 0x30, 1, 0x40, 0, 1}), []uint8{1, 2, 3, 4, 5, 6, 5, 6}, nil},
		{"RLE8 past the row", slices.Concat(info(40, 4, 2, 8, 1, 9), table(9, 4), []byte{200, 7, 0, 0, 200, 1}), []uint8{1, 1, 1, 1, 7, 7, 7, 7}, nil},
		{"16 bits", slices.Concat(info(40, 4, 2, 16, 0, 0), words(0x1F, 0x1F, 0x3E0, 0x3E0, 0x7C00, 0x3E0, 0x1F, 0x7C00)), nil, flags},
		{"16 bits, masks after the header", slices.Concat(info(40, 4, 2, 16, 3, 0, 0xF800, 0x7E0, 0x1F), words(0x1F, 0x1F, 0x7E0, 0x7E0, 0xF800, 0x7E0, 0x1F, 0xF800)), nil, flags},
		{"16 bits, masks in the header", slices.Concat(info(108, 4, 2, 16, 3, 0, 0xF800, 0x7E0, 0x1F, 0), words(0x1F, 0x1F, 0x7E0, 0x7E0, 0xF800, 0x7E0, 0x1F, 0xF800)), nil, flags},
		{"24 bits, OS/2 1.x", slices.Concat(core(4, 2, 24), []byte{255, 0, 0, 255, 0, 0, 0, 255, 0, 0, 255, 0, 0, 0, 255, 0, 255, 0, 255, 0, 0, 0, 0, 255}), nil, flags},
	} {
		b, err := Parse(tc.data, nil, 0)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		img, err := b.DecodeIndexed(t.Context())
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if tc.indexes == nil {
			n, ok := img.(*image.NRGBA)
			for i, want := range tc.colors {
				if !ok || n.NRGBAAt(i%4, i/4) != want {
					t.Errorf("%s: pixel %d is %v, want %v", tc.name, i, img.At(i%4, i/4), want)
				}
			}
			continue
		}
		p, ok := img.(*image.Paletted)
		if !ok || !slices.Equal(p.Pix, tc.indexes) || len(p.Palette) != 1<<b.bpp {
			t.Errorf("%s: %+v, want indexes %v", tc.name, img, tc.indexes)
			continue
		}
		if got, want := p.At(0, 0), (color.NRGBA{R: 16 * p.Pix[0], B: 255 - p.Pix[0], A: 255}); got != want {
			t.Errorf("%s: the first pixel is %v, want %v", tc.name, got, want)
		}
	}
}

func words(v ...uint16) []byte {
	var b []byte
	for _, w := range v {
		b = binary.LittleEndian.AppendUint16(b, w)
	}
	return b
}

// TestDecode_StraightensAPremultipliedAlpha checks the alpha of a 32-bit
// bitmap: read and divided out where asked, left out otherwise.
func TestDecode_StraightensAPremultipliedAlpha(t *testing.T) {
	t.Parallel()
	b, err := Parse(append(info(40, 1, 1, 32, 0, 0), 10, 20, 64, 128), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for alpha, want := range map[bool]color.NRGBA{false: {R: 64, G: 20, B: 10, A: 255}, true: {R: 128, G: 40, B: 20, A: 128}} {
		img, err := b.Decode(t.Context(), alpha)
		if err != nil || img.NRGBAAt(0, 0) != want {
			t.Errorf("alpha %t: %v, %v, want %v", alpha, img.NRGBAAt(0, 0), err, want)
		}
	}
}

// TestParse_NamesWhatItRefuses checks that a layout this package does not
// read is told from bytes that do not read.
func TestParse_NamesWhatItRefuses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"2 bits", append(info(40, 4, 2, 2, 0, 0), make([]byte, 64)...), ErrUnsupported},
		{"a header of 16 bytes", make16(), ErrUnsupported},
		{"the Huffman coding of OS/2", append(info(64, 4, 2, 1, 3, 0), make([]byte, 64)...), ErrUnsupported},
		{"a compression of printers", append(info(40, 4, 2, 32, 11, 0), make([]byte, 64)...), ErrUnsupported},
		{"no pixels", info(40, 4, 2, 24, 0, 0), ErrMalformed},
		{"a cut colour table", info(40, 4, 2, 8, 0, 0), ErrMalformed},
		{"no width", append(info(40, 0, 2, 24, 0, 0), make([]byte, 64)...), ErrMalformed},
		{"a height of -2^31", append(info(40, 1, -1<<31, 24, 0, 0), make([]byte, 64)...), ErrMalformed},
		{"RLE8 at 4 bits", append(info(40, 4, 2, 4, 1, 0), make([]byte, 128)...), ErrMalformed},
		{"a width whose rows pass the bytes", append(info(40, 1<<31-1, 1<<31-1, 32, 0, 0), make([]byte, 64)...), ErrMalformed},
	} {
		b, err := Parse(tc.data, nil, 0)
		if err == nil {
			_, err = b.DecodeIndexed(t.Context())
		}
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
}

func make16() []byte {
	b := info(40, 4, 2, 1, 0, 0)
	b[0] = 16
	return b
}

func TestDecode_HonoursTheContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, data := range [][]byte{
		slices.Concat(info(40, 4, 2, 4, 0, 0), table(16, 4), make([]byte, 8)),
		slices.Concat(info(40, 4, 2, 4, 2, 0), table(16, 4), make([]byte, 8)),
	} {
		b, err := Parse(data, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Decode(ctx, false); !errors.Is(err, context.Canceled) {
			t.Errorf("Decode under a cancelled context: %v", err)
		}
		if _, err := b.DecodeIndexed(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("DecodeIndexed under a cancelled context: %v", err)
		}
	}
}

// FuzzParse parses and decodes attacker-controlled bytes both ways: no
// panic, no error but the ones the package documents.
func FuzzParse(f *testing.F) {
	for _, data := range [][]byte{
		slices.Concat(info(40, 4, 2, 4, 2, 0), table(16, 4), []byte{4, 0x56, 0, 0, 0, 3, 0x12, 0x30, 0, 2, 1, 0, 0, 1}),
		slices.Concat(info(108, 4, 2, 16, 3, 0, 0xF800, 0x7E0, 0x1F, 0), make([]byte, 16)),
		slices.Concat(core(4, 2, 1), table(2, 3), make([]byte, 8)),
	} {
		f.Add(data, 0, uint32(0))
		f.Add(data[:len(data)/2], 40, uint32(UsagePalette))
	}
	f.Fuzz(func(t *testing.T, data []byte, at int, usage uint32) {
		var bits []byte
		if at > 0 && at <= len(data) {
			bits = data[at:]
		}
		b, err := Parse(data, bits, usage)
		if err == nil {
			if b.Width > 1<<16/b.Height {
				return
			}
			_, err = b.Decode(t.Context(), at%2 == 0)
			if _, ierr := b.DecodeIndexed(t.Context()); (ierr == nil) != (err == nil) {
				t.Fatalf("Decode: %v; DecodeIndexed: %v", err, ierr)
			}
		}
		if err != nil && !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) {
			t.Fatalf("undocumented error: %v", err)
		}
	})
}
