package imagefile

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// tiffTags are the values of a TIFF page's entries, by tag.
type tiffTags map[uint16][]int

// byteOrder is a byte order that also appends.
type byteOrder interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

// tiffOf returns a TIFF file of one page of blocks: the entries of tags,
// each written as LONG values, a RATIONAL one from pairs, JPEG tables from
// bytes, with the offsets and the byte counts of the blocks.
func tiffOf(bo byteOrder, tags tiffTags, blocks ...[]byte) []byte {
	out := []byte("II*\x00\x00\x00\x00\x00")
	if bo.Uint16([]byte{0, 1}) == 1 {
		out = []byte("MM\x00*\x00\x00\x00\x00")
	}
	tags = maps.Clone(tags)
	offsets, counts := uint16(tagStripOffsets), uint16(tagStripByteCounts)
	if len(tags[tagTileWidth]) > 0 {
		offsets, counts = tagTileOffsets, tagTileByteCounts
	}
	for _, b := range blocks {
		tags[offsets] = append(tags[offsets], len(out))
		tags[counts] = append(tags[counts], len(b))
		out = append(out, b...)
	}
	ifd := bo.AppendUint16(nil, uint16(len(tags)))
	keys := slices.Sorted(maps.Keys(tags))
	at := len(out) + 2 + 12*len(keys) + 4
	var tail []byte
	for _, k := range keys {
		typ, n := uint16(typeLong), len(tags[k])
		var v []byte
		for _, x := range tags[k] {
			if k == tagJPEGTables || k == tagICCProfile {
				typ, v = typeUndefined, append(v, byte(x))
				continue
			}
			v = bo.AppendUint32(v, uint32(x))
		}
		if k == tagYCbCrCoefficients || k == tagReferenceBlackWhite {
			typ, n = typeRational, n/2
		}
		ifd = bo.AppendUint16(bo.AppendUint16(ifd, k), typ)
		ifd = bo.AppendUint32(ifd, uint32(n))
		if len(v) <= 4 {
			ifd = append(ifd, append(v, make([]byte, 4-len(v))...)...)
			continue
		}
		ifd = bo.AppendUint32(ifd, uint32(at+len(tail)))
		tail = append(tail, v...)
	}
	bo.PutUint32(out[4:], uint32(len(out)))
	return append(append(append(out, ifd...), 0, 0, 0, 0), tail...)
}

// deflated returns b as the zlib stream of TIFF's Deflate compression.
func deflated(b ...byte) []byte {
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	_, _ = w.Write(b) // a bytes.Buffer takes every write
	_ = w.Close()     // as above
	return out.Bytes()
}

// TestDecode_ReadsTheTIFFLayoutsOfScannersAndPress decodes a page of 3 by 2
// pixels stored in each layout and compares its pixels.
func TestDecode_ReadsTheTIFFLayoutsOfScannersAndPress(t *testing.T) {
	t.Parallel()
	le, be := binary.LittleEndian, binary.BigEndian
	gray := func(v ...uint8) []color.Color {
		var out []color.Color
		for _, g := range v {
			out = append(out, color.Gray{Y: g})
		}
		return out
	}
	page := func(more tiffTags) tiffTags {
		tags := tiffTags{tagImageWidth: {3}, tagImageLength: {2}, tagBitsPerSample: {8}}
		maps.Copy(tags, more)
		return tags
	}
	rgb := func(v ...uint8) []color.Color {
		var out []color.Color
		for i := 0; i < len(v); i += 3 {
			out = append(out, color.NRGBA{R: v[i], G: v[i+1], B: v[i+2], A: 255})
		}
		return out
	}
	tile := make([]byte, 16*16)
	copy(tile, []byte{1, 2, 3})
	copy(tile[16:], []byte{4, 5, 6})
	tile[3], tile[16+5] = 99, 99 // padding, which no pixel shows
	studio := []int{16, 1, 235, 1, 128, 1, 240, 1, 128, 1, 240, 1}
	for _, tc := range []struct {
		name string
		data []byte
		want []color.Color
	}{
		{"gray of 2 bits", tiffOf(le, page(tiffTags{tagBitsPerSample: {2}, tagPhotometric: {1}}), []byte{0b00011011, 0b11100100}), gray(0, 85, 170, 255, 170, 85)},
		{"gray of 4 bits, white first, a FillOrder of 2", tiffOf(le, page(tiffTags{tagBitsPerSample: {4}, tagPhotometric: {0}, tagFillOrder: {2}}), []byte{0b10000000, 0b00000100, 0b11001111, 0}), gray(255, 238, 221, 0, 204, 255)},
		{"a palette of 2 bits, 8-bit levels", tiffOf(le, page(tiffTags{tagBitsPerSample: {2}, tagPhotometric: {3}, tagColorMap: {10, 20, 30, 40, 50, 60, 70, 80, 90, 100, 110, 120}}), []byte{0b00011011, 0b11100100}), rgb(10, 50, 90, 20, 60, 100, 30, 70, 110, 40, 80, 120, 30, 70, 110, 20, 60, 100)},
		{"gray with an unassociated alpha", tiffOf(le, page(tiffTags{tagBitsPerSample: {8, 8}, tagSamplesPerPixel: {2}, tagPhotometric: {1}, tagExtraSamples: {2}}), []byte{10, 255, 20, 0, 30, 128, 40, 255, 50, 255, 60, 255}),
			[]color.Color{color.NRGBA{R: 10, G: 10, B: 10, A: 255}, color.NRGBA{R: 20, G: 20, B: 20}, color.NRGBA{R: 30, G: 30, B: 30, A: 128}, color.NRGBA{R: 40, G: 40, B: 40, A: 255}, color.NRGBA{R: 50, G: 50, B: 50, A: 255}, color.NRGBA{R: 60, G: 60, B: 60, A: 255}}},
		{"16-bit gray with an associated alpha", tiffOf(be, page(tiffTags{tagImageWidth: {1}, tagBitsPerSample: {16, 16}, tagSamplesPerPixel: {2}, tagPhotometric: {1}, tagExtraSamples: {1}}), []byte{0x20, 0, 0x80, 0, 0x12, 0x34, 0xFF, 0xFF}),
			[]color.Color{color.NRGBA64{R: 0x4000, G: 0x4000, B: 0x4000, A: 0x8000}, color.NRGBA64{R: 0x1234, G: 0x1234, B: 0x1234, A: 0xFFFF}}},
		{"RGB in planes, Deflate with a predictor", tiffOf(le, page(tiffTags{tagBitsPerSample: {8, 8, 8}, tagSamplesPerPixel: {3}, tagPhotometric: {2}, tagPlanarConfiguration: {2}, tagCompression: {8}, tagPredictor: {2}, tagRowsPerStrip: {1}}),
			deflated(10, 1, 1), deflated(200, 255, 255), deflated(20, 1, 1), deflated(100, 0, 0), deflated(30, 1, 1), deflated(0, 0, 5)),
			rgb(10, 20, 30, 11, 21, 31, 12, 22, 32, 200, 100, 0, 199, 100, 0, 198, 100, 5)},
		{"16-bit RGB in planes, a predictor, most significant byte first", tiffOf(be, page(tiffTags{tagImageLength: {1}, tagBitsPerSample: {16, 16, 16}, tagSamplesPerPixel: {3}, tagPhotometric: {2}, tagPlanarConfiguration: {2}, tagCompression: {32946}, tagPredictor: {2}}),
			deflated(0x10, 0xFF, 0, 1, 0, 1), deflated(0, 1, 0, 0, 0, 0), deflated(0xFF, 0xFF, 0, 1, 0, 0)),
			[]color.Color{color.NRGBA64{R: 0x10FF, G: 1, B: 0xFFFF, A: 0xFFFF}, color.NRGBA64{R: 0x1100, G: 1, A: 0xFFFF}, color.NRGBA64{R: 0x1101, G: 1, A: 0xFFFF}}},
		{"RGB with a sample of no stated meaning", tiffOf(le, page(tiffTags{tagImageWidth: {1}, tagBitsPerSample: {8, 8, 8, 8}, tagSamplesPerPixel: {4}, tagPhotometric: {2}, tagExtraSamples: {0}}), []byte{1, 2, 3, 0, 4, 5, 6, 0}), rgb(1, 2, 3, 4, 5, 6)},
		{"CMYK, PackBits in planes", tiffOf(le, page(tiffTags{tagBitsPerSample: {8, 8, 8, 8}, tagSamplesPerPixel: {4}, tagPhotometric: {5}, tagPlanarConfiguration: {2}, tagCompression: {32773}}),
			[]byte{0xFB, 1}, []byte{5, 1, 2, 3, 4, 5, 6}, []byte{0x80, 0xFB, 3}, []byte{2, 7, 8, 9, 0xFE, 4}),
			[]color.Color{color.CMYK{C: 1, M: 1, Y: 3, K: 7}, color.CMYK{C: 1, M: 2, Y: 3, K: 8}, color.CMYK{C: 1, M: 3, Y: 3, K: 9}, color.CMYK{C: 1, M: 4, Y: 3, K: 4}, color.CMYK{C: 1, M: 5, Y: 3, K: 4}, color.CMYK{C: 1, M: 6, Y: 3, K: 4}}},
		{"16-bit CMYK", tiffOf(le, page(tiffTags{tagImageWidth: {1}, tagImageLength: {1}, tagBitsPerSample: {16, 16, 16, 16}, tagSamplesPerPixel: {4}, tagPhotometric: {5}}), []byte{9, 1, 9, 2, 9, 3, 9, 4}), []color.Color{color.CMYK{C: 1, M: 2, Y: 3, K: 4}}},
		{"YCbCr, one colour for two by two pixels", tiffOf(le, page(tiffTags{tagBitsPerSample: {8, 8, 8}, tagSamplesPerPixel: {3}, tagPhotometric: {6}}), []byte{10, 20, 30, 40, 128, 128, 50, 0, 60, 0, 128, 128}), rgb(10, 10, 10, 20, 20, 20, 50, 50, 50, 30, 30, 30, 40, 40, 40, 60, 60, 60)},
		{"YCbCr in the studio range", tiffOf(le, page(tiffTags{tagImageLength: {1}, tagBitsPerSample: {8, 8, 8}, tagSamplesPerPixel: {3}, tagPhotometric: {6}, tagYCbCrSubSampling: {1, 1}, tagReferenceBlackWhite: studio}), []byte{16, 128, 128, 235, 128, 128, 81, 90, 240}), rgb(0, 0, 0, 255, 255, 255, 254, 0, 0)},
		{"tiles past the page's right edge", tiffOf(le, page(tiffTags{tagPhotometric: {1}, tagTileWidth: {16}, tagTileLength: {16}}), tile), gray(1, 2, 3, 4, 5, 6)},
		{"CCITT's modified Huffman, rows on bytes", tiffOf(le, page(tiffTags{tagImageWidth: {4}, tagBitsPerSample: {1}, tagCompression: {2}, tagPhotometric: {0}}), []byte{0b10110000, 0b00110101, 0b01100000}), gray(255, 255, 255, 255, 0, 0, 0, 0)},
	} {
		cfg, format, err := DecodeConfig(tc.data)
		if err != nil || format != "tiff" {
			t.Errorf("%s: DecodeConfig: %q, %v", tc.name, format, err)
			continue
		}
		img, err := Decode(t.Context(), tc.data)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if _, _, err := readAll(t, tc.data, Options{}); err != nil {
			t.Errorf("%s: Read: %v", tc.name, err)
		}
		if b := img.Bounds(); b.Dx() != cfg.Width || b.Dx()*b.Dy() != len(tc.want) {
			t.Errorf("%s: a picture of %v", tc.name, b)
			continue
		}
		for i, want := range tc.want {
			if got := img.At(i%cfg.Width, i/cfg.Width); got != want {
				t.Errorf("%s: pixel %d is %+v, want %+v", tc.name, i, got, want)
			}
		}
	}
}

// jpegPage returns a TIFF page of w by h pixels, one JPEG block of
// components components, whose IFD holds more.
func jpegPage(t *testing.T, pic *image.NRGBA, components, photometric int, more tiffTags) []byte {
	t.Helper()
	data := imagetest.JPEG(pic, imagetest.JPEGOptions{Components: components})
	b := pic.Bounds()
	tags := tiffTags{tagImageWidth: {b.Dx()}, tagImageLength: {b.Dy()}, tagBitsPerSample: slices.Repeat([]int{8}, components), tagSamplesPerPixel: {components}, tagCompression: {7}, tagPhotometric: {photometric}}
	maps.Copy(tags, more)
	return tiffOf(binary.LittleEndian, tags, data)
}

// TestDecode_ReadsAJPEGBlockByItsPhotometric checks that the page's
// photometric interpretation, not the block, says how its samples read, and
// that a page of the old JPEG compression is read when it holds a file.
func TestDecode_ReadsAJPEGBlockByItsPhotometric(t *testing.T) {
	t.Parallel()
	flat := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := range flat.Pix {
		flat.Pix[i] = []uint8{200, 60, 90, 255}[i%4]
	}
	near := func(name string, got color.Color, want color.NRGBA) {
		c := color.NRGBAModel.Convert(got).(color.NRGBA)
		for i, d := range []int{int(c.R) - int(want.R), int(c.G) - int(want.G), int(c.B) - int(want.B)} {
			if d < -3 || d > 3 {
				t.Errorf("%s: channel %d of %v, want %v", name, i, c, want)
			}
		}
	}
	colour := jpegPage(t, flat, 3, 6, nil)
	img, err := Decode(t.Context(), colour)
	if err != nil {
		t.Fatal(err)
	}
	near("YCbCr", img.At(5, 5), color.NRGBA{R: 200, G: 60, B: 90})
	raw, err := Decode(t.Context(), jpegPage(t, flat, 3, 2, nil))
	if err != nil {
		t.Fatal(err)
	}
	y, cb, cr := color.RGBToYCbCr(200, 60, 90)
	near("the same samples stated as RGB", raw.At(5, 5), color.NRGBA{R: y, G: cb, B: cr})

	file := imagetest.JPEG(flat, imagetest.JPEGOptions{Components: 3})
	old := tiffTags{tagCompression: {6}, tagJPEGInterchangeFormat: {8}, tagJPEGInterchangeLength: {len(file)}}
	img, err = Decode(t.Context(), jpegPage(t, flat, 3, 6, old))
	if err != nil {
		t.Fatal(err)
	}
	near("old-style", img.At(5, 5), color.NRGBA{R: 200, G: 60, B: 90})

	if _, err := Decode(t.Context(), jpegPage(t, flat, 3, 6, tiffTags{tagImageWidth: {17}})); !errors.Is(err, ErrMalformed) {
		t.Errorf("a block narrower than the page: %v", err)
	}
}

// TestRead_NamesTheTIFFFeatureItLacks checks that a page of a feature that
// is not read fails as unsupported and names it, and that one whose
// entries or data fall short fails as malformed.
func TestRead_NamesTheTIFFFeatureItLacks(t *testing.T) {
	t.Parallel()
	page := func(more tiffTags, blocks ...[]byte) []byte {
		tags := tiffTags{tagImageWidth: {4}, tagImageLength: {4}, tagBitsPerSample: {8}, tagPhotometric: {1}}
		maps.Copy(tags, more)
		if blocks == nil {
			blocks = [][]byte{make([]byte, 64)}
		}
		return tiffOf(binary.LittleEndian, tags, blocks...)
	}
	three := []int{8, 8, 8}
	for _, tc := range []struct {
		data []byte
		want error
		says string
	}{
		{page(tiffTags{tagCompression: {50000}}), ErrUnsupported, "Zstandard compression (50000)"},
		{page(tiffTags{tagCompression: {4711}}), ErrUnsupported, "compression 4711"},
		{page(tiffTags{tagCompression: {6}}), ErrUnsupported, "old-style JPEG"},
		{page(tiffTags{tagPhotometric: {8}, tagBitsPerSample: three, tagSamplesPerPixel: {3}}), ErrUnsupported, "CIE L*a*b* samples"},
		{page(tiffTags{tagBitsPerSample: {12}}), ErrUnsupported, "12 bits a sample"},
		{page(tiffTags{tagBitsPerSample: {16, 16}, tagSamplesPerPixel: {2}, tagSampleFormat: {3}}), ErrUnsupported, "floating-point samples"},
		{page(tiffTags{tagPhotometric: {5}, tagInkSet: {2}, tagBitsPerSample: {8, 8, 8, 8}, tagSamplesPerPixel: {4}}), ErrUnsupported, "separations other than CMYK"},
		{page(tiffTags{tagPhotometric: {6}, tagBitsPerSample: three, tagSamplesPerPixel: {3}, tagPlanarConfiguration: {2}}), ErrUnsupported, "subsampled YCbCr"},
		{page(tiffTags{tagBitsPerSample: {4}, tagCompression: {8}, tagPredictor: {2}}), ErrUnsupported, "predictor"},
		{page(tiffTags{tagBitsPerSample: {8, 8}, tagSamplesPerPixel: {1000}}), ErrUnsupported, "1000 samples a pixel"},
		{page(tiffTags{tagPhotometric: {2}}), ErrMalformed, "1 samples a pixel of 3 colours"},
		{page(tiffTags{tagBitsPerSample: {4}, tagPhotometric: {3}}), ErrMalformed, "colour map"},
		{page(tiffTags{tagBitsPerSample: {4}}, []byte{1, 2, 3}), ErrMalformed, "a block of 3 bytes"},
		{page(tiffTags{tagBitsPerSample: {4}, tagCompression: {8}}, deflated(1, 2, 3)), ErrMalformed, "ends before its last row"},
		{page(tiffTags{tagBitsPerSample: {4}, tagRowsPerStrip: {1}}), ErrMalformed, "of 4 blocks"},
		{page(tiffTags{tagTileWidth: {5000}, tagTileLength: {16}}), ErrMalformed, "tiles of 5000 by 16"},
		{page(tiffTags{tagImageWidth: {1}, tagImageLength: {60000}, tagTileWidth: {1024}, tagTileLength: {1024}}, slices.Repeat([][]byte{nil}, 59)...), ErrMalformed, "tiles of 1024 by 1024"},
	} {
		_, _, err := readAll(t, tc.data, Options{})
		if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%v, want %v naming %q", err, tc.want, tc.says)
		}
	}
}

// TestRead_BoundsABigTIFF checks that the 8-byte offsets and counts of a
// BigTIFF file are read within the file.
func TestRead_BoundsABigTIFF(t *testing.T) {
	t.Parallel()
	header := []byte("II+\x00\x08\x00\x00\x00")
	past := binary.LittleEndian.AppendUint64(slices.Clone(header), 1<<64-1)
	many := binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(slices.Clone(header), 16), 1<<64-1)
	for name, data := range map[string][]byte{"cut": header, "an offset past the file": past, "more entries than bytes": many} {
		if _, _, err := readAll(t, data, Options{}); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestDecode_ChargesTheBlocksOfATIFFPage checks that the reader of a page's
// blocks charges its buffers, gives them back, and refuses a page whose
// buffers pass the budget.
func TestDecode_ChargesTheBlocksOfATIFFPage(t *testing.T) {
	t.Parallel()
	const side = 1024
	data := tiffOf(binary.LittleEndian, tiffTags{tagImageWidth: {side}, tagImageLength: {side}, tagBitsPerSample: {8, 8, 8, 8}, tagSamplesPerPixel: {4}, tagPhotometric: {5}, tagCompression: {8}},
		deflated(make([]byte, 4*side*side)...))
	for _, tc := range []struct {
		budget int64
		fits   bool
	}{{16 << 20, true}, {7 << 20, false}} {
		ctx, _, end := limits.WithBudget(t.Context(), limits.WithDefaults(models.Limits{MaxConvertMemoryBytes: tc.budget}))
		_, err := Decode(ctx, data)
		if (err == nil) != tc.fits || err != nil && !limits.Stops(err) {
			t.Errorf("under %d bytes: %v", tc.budget, err)
		}
		end()
	}
}

// FuzzTIFFBlocks reads attacker-controlled bytes as a TIFF file's first
// page by this package's own decoder: no panic, no error but the ones it
// documents.
func FuzzTIFFBlocks(f *testing.F) {
	le := binary.LittleEndian
	for _, data := range [][]byte{
		tiffOf(le, tiffTags{tagImageWidth: {5}, tagImageLength: {3}, tagBitsPerSample: {8, 8, 8, 8}, tagSamplesPerPixel: {4}, tagPhotometric: {2}, tagExtraSamples: {1}, tagPlanarConfiguration: {2}, tagCompression: {8}, tagPredictor: {2}},
			deflated(make([]byte, 15)...), deflated(make([]byte, 15)...), deflated(make([]byte, 15)...), deflated(make([]byte, 15)...)),
		tiffOf(le, tiffTags{tagImageWidth: {5}, tagImageLength: {3}, tagBitsPerSample: {8, 8, 8}, tagSamplesPerPixel: {3}, tagPhotometric: {6}, tagYCbCrSubSampling: {4, 2}}, make([]byte, 40)),
		tiffOf(le, tiffTags{tagImageWidth: {5}, tagImageLength: {3}, tagBitsPerSample: {1}, tagCompression: {3}, tagT4Options: {1}, tagTileWidth: {16}, tagTileLength: {16}}, []byte{0, 0x1C, 0x81, 0xAC}),
		tiffOf(le, tiffTags{tagImageWidth: {5}, tagImageLength: {3}, tagBitsPerSample: {4}, tagPhotometric: {3}, tagCompression: {5}, tagColorMap: make([]int, 48)}, []byte{0x80, 0, 0, 0}),
		tiffOf(le, tiffTags{tagImageWidth: {8}, tagImageLength: {8}, tagBitsPerSample: {8}, tagPhotometric: {1}, tagCompression: {7}}, imagetest.JPEG(ramp(8, 8), imagetest.JPEGOptions{Components: 1})),
	} {
		f.Add(data)
		f.Add(data[:len(data)/2])
	}
	for _, file := range imagetest.ForeignFiles() {
		if Sniff(file.Data) == TIFF {
			f.Add(file.Data)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, _, end := limits.WithBudget(t.Context(), limits.WithDefaults(models.Limits{MaxImagePixels: 1 << 16, MaxConvertMemoryBytes: 64 << 20}))
		defer end()
		d, err := firstPage(data)
		if err == nil {
			err = d.lay()
		}
		if err == nil {
			if checkSize(ctx, d.w, d.h) != nil {
				return
			}
			_, err = d.decode(ctx)
		}
		if err != nil && !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) && !limits.Stops(err) {
			t.Fatalf("undocumented error: %v", err)
		}
	})
}
