package typeset_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// pngChunk returns a PNG chunk of type typ holding body, its CRC computed.
func pngChunk(typ string, body []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(body))) //nolint:gosec // G115: test bodies are small
	out = append(out, typ...)
	out = append(out, body...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(append([]byte(typ), body...)))
}

// rawPNG returns a PNG file of w by h pixels of the given depth and colour
// type whose IDAT chunks hold idat, with the chunks extra between IHDR and
// IDAT.
func rawPNG(w, h uint32, depth, colorType, interlace byte, idat []byte, extra ...[]byte) []byte {
	ihdr := binary.BigEndian.AppendUint32(nil, w)
	ihdr = binary.BigEndian.AppendUint32(ihdr, h)
	ihdr = append(ihdr, depth, colorType, 0, 0, interlace)
	out := append([]byte("\x89PNG\r\n\x1a\n"), pngChunk("IHDR", ihdr)...)
	for _, c := range extra {
		out = append(out, c...)
	}
	out = append(out, pngChunk("IDAT", idat)...)
	return append(out, pngChunk("IEND", nil)...)
}

// zlibOf returns data compressed at level.
func zlibOf(t testing.TB, data []byte, level int) []byte {
	t.Helper()
	var buf bytes.Buffer
	z, err := zlib.NewWriterLevel(&buf, level)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := z.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// gradientPNG returns a PNG file of a smooth w by h picture of model m, as
// image/png encodes it, a filter chosen per row.
func gradientPNG(t testing.TB, w, h int, m color.Model) []byte {
	t.Helper()
	var img image.Image
	switch m {
	case color.GrayModel:
		g := image.NewGray(image.Rect(0, 0, w, h))
		for i := range g.Pix {
			g.Pix[i] = byte(i*7 + i/w)
		}
		img = g
	case color.RGBAModel:
		c := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				c.SetRGBA(x, y, color.RGBA{R: byte(x * 255 / w), G: byte(y * 255 / h), B: byte(x ^ y), A: 0xFF})
			}
		}
		img = c
	default:
		p := image.NewPaletted(image.Rect(0, 0, w, h), m.(color.Palette)) //nolint:forcetypeassert // the other models are palettes
		for i := range p.Pix {
			p.Pix[i] = byte((i/3 + i/w) % len(p.Palette))
		}
		img = p
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestPNGImage_KeepsTheScanlines pins that an 8-bit grey or RGB PNG is
// written as its own IDAT data, under the PNG predictors, and that the
// image the PDF holds decodes to the samples image/png decodes the file
// to, as [typeset.ImageSource.Decode] does.
func TestPNGImage_KeepsTheScanlines(t *testing.T) {
	t.Parallel()
	for name, m := range map[string]color.Model{"gray": color.GrayModel, "rgb": color.RGBAModel, "palette of 2": paletteOf(2), "palette of 9": paletteOf(9), "palette of 200": paletteOf(200)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := gradientPNG(t, 61, 37, m)
			src, ok, err := typeset.PNGImage(context.Background(), data, nil)
			if err != nil || !ok {
				t.Fatalf("PNGImage: %v, %t", err, ok)
			}
			want, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if src.Width != 61 || src.Height != 37 || src.Gray != (m == color.GrayModel) || src.Alpha != nil || (src.Layout != nil) != isPalette(m) {
				t.Fatalf("source %d by %d, gray %t", src.Width, src.Height, src.Gray)
			}
			if p, ok := m.(color.Palette); ok && len(src.Layout.Palette) != 3*len(p) {
				t.Errorf("palette of %d bytes, want the %d colours of the PLTE chunk", len(src.Layout.Palette), len(p))
			}
			got, err := src.Decode(context.Background())
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			equalPixels(t, got, want)
			out := write(t, &typeset.Document{Pages: []*typeset.Page{letter(&typeset.Image{Rect: typeset.Rect{X: 10, Y: 10, Width: 61, Height: 37}, Source: src})}})
			if !bytes.Contains(objects(t, out), []byte("/Predictor 15")) {
				t.Error("the image names no PNG predictor")
			}
			images, err := open(t, out).ExtractImages(context.Background(), 1)
			if err != nil || len(images) != 1 {
				t.Fatalf("ExtractImages: %d, %v", len(images), err)
			}
			pixels, err := images[0].Decode(context.Background())
			if err != nil {
				t.Fatalf("decoding the written image: %v", err)
			}
			equalPixels(t, pixels, want)
		})
	}
}

// equalPixels fails t unless got and want hold the same colours.
func equalPixels(t *testing.T, got, want image.Image) {
	t.Helper()
	if got.Bounds().Size() != want.Bounds().Size() {
		t.Fatalf("%v pixels, want %v", got.Bounds().Size(), want.Bounds().Size())
	}
	g, w := got.Bounds().Min, want.Bounds().Min
	for y := range want.Bounds().Dy() {
		for x := range want.Bounds().Dx() {
			a := color.NRGBAModel.Convert(got.At(g.X+x, g.Y+y))
			b := color.NRGBAModel.Convert(want.At(w.X+x, w.Y+y))
			if a != b {
				t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, a, b)
			}
		}
	}
}

// TestPNGImage_LeavesTheRestToTheDecoder pins the files PNGImage does not
// write as they are: it reports false with no error, and the caller decodes
// them.
func TestPNGImage_LeavesTheRestToTheDecoder(t *testing.T) {
	t.Parallel()
	row := append([]byte{0}, bytes.Repeat([]byte{9, 8, 7}, 40)...)
	rows := bytes.Repeat(row, 30)
	good := zlibOf(t, rows, zlib.BestCompression)
	valid := rawPNG(40, 30, 8, 2, 0, good)
	if _, ok, err := typeset.PNGImage(context.Background(), valid, nil); err != nil || !ok {
		t.Fatalf("the valid file: %v, %t", err, ok)
	}
	badFilter := append([]byte(nil), rows...)
	badFilter[len(row)] = 5
	crc := append([]byte(nil), valid...)
	crc[len(crc)-20] ^= 1
	for name, data := range map[string][]byte{
		"interlaced":         rawPNG(40, 30, 8, 2, 1, good),
		"16-bit":             rawPNG(20, 30, 16, 2, 0, good),
		"alpha":              rawPNG(30, 30, 8, 6, 0, good),
		"palette and tRNS":   rawPNG(120, 30, 8, 3, 0, good, pngChunk("PLTE", make([]byte, 768)), pngChunk("tRNS", []byte{0})),
		"palette, no PLTE":   rawPNG(120, 30, 8, 3, 0, good),
		"PLTE past 2^depth":  rawPNG(240, 30, 4, 3, 0, good, pngChunk("PLTE", make([]byte, 51))),
		"PLTE in RGB":        rawPNG(40, 30, 8, 2, 0, good, pngChunk("PLTE", make([]byte, 3))),
		"tRNS":               rawPNG(40, 30, 8, 2, 0, good, pngChunk("tRNS", make([]byte, 6))),
		"stored":             rawPNG(40, 30, 8, 2, 0, zlibOf(t, rows, zlib.NoCompression)),
		"too few rows":       rawPNG(40, 31, 8, 2, 0, good),
		"too many rows":      rawPNG(40, 29, 8, 2, 0, good),
		"a filter past 4":    rawPNG(40, 30, 8, 2, 0, zlibOf(t, badFilter, zlib.BestCompression)),
		"a bad checksum":     rawPNG(40, 30, 8, 2, 0, append(good[:len(good)-1:len(good)-1], good[len(good)-1]^1)),
		"bytes past the end": rawPNG(40, 30, 8, 2, 0, append(append([]byte(nil), good...), 0)),
		"a bad CRC":          crc,
		"no IEND":            valid[:len(valid)-12],
		"truncated":          valid[:len(valid)/2],
		"not a PNG":          []byte("GIF89a"),
	} {
		src, ok, err := typeset.PNGImage(context.Background(), data, nil)
		if err != nil || ok || src != nil {
			t.Errorf("%s: %v, %t, want it left to the decoder", name, err, ok)
		}
	}
}

// TestPNGImage_StopsAtTheHeadersSize pins that a stream that inflates far
// past the rows its header states, a deflate bomb, is left to the decoder.
func TestPNGImage_StopsAtTheHeadersSize(t *testing.T) {
	t.Parallel()
	bomb := zlibOf(t, make([]byte, 64<<20), zlib.BestCompression)
	src, ok, err := typeset.PNGImage(context.Background(), rawPNG(4, 4, 8, 0, 0, bomb), nil)
	if err != nil || ok || src != nil {
		t.Fatalf("%v, %t, want the bomb left to the decoder", err, ok)
	}
}

// TestPNGImage_StopsOnCancel pins that a cancelled context stops the
// check of the scanlines with the context's error.
func TestPNGImage_StopsOnCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, ok, err := typeset.PNGImage(ctx, gradientPNG(t, 30, 30, color.RGBAModel), nil)
	if ok || err == nil {
		t.Fatalf("%v, %t, want the context's error", err, ok)
	}
}

// paletteOf returns an opaque palette of n colours.
func paletteOf(n int) color.Palette {
	p := make(color.Palette, n)
	for i := range p {
		p[i] = color.RGBA{R: byte(i * 37), G: byte(255 - i), B: byte(i * i), A: 0xFF}
	}
	return p
}

// isPalette reports whether m is a palette.
func isPalette(m color.Model) bool {
	_, ok := m.(color.Palette)
	return ok
}

// TestPNGImage_PadsThePalette pins that an index past the PLTE chunk's
// entries reads as opaque black, as image/png decodes it, and that the
// palette is padded only to the highest index the scanlines hold.
func TestPNGImage_PadsThePalette(t *testing.T) {
	t.Parallel()
	// Rows of 64 1-bit pixels, 0 1 0 1 ..., over a palette of one red
	// entry.
	rows := bytes.Repeat(append([]byte{0}, bytes.Repeat([]byte{0x55}, 8)...), 64)
	data := rawPNG(64, 64, 1, 3, 0, zlibOf(t, rows, zlib.BestCompression), pngChunk("PLTE", []byte{0xFF, 0, 0}))
	want, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	src, ok, err := typeset.PNGImage(context.Background(), data, nil)
	if err != nil || !ok {
		t.Fatalf("PNGImage: %v, %t", err, ok)
	}
	if n := len(src.Layout.Palette); n != 6 {
		t.Errorf("palette of %d bytes, want the 2 colours the indices reach", n)
	}
	got, err := src.Decode(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	equalPixels(t, got, want)
	out := write(t, &typeset.Document{Pages: []*typeset.Page{letter(&typeset.Image{Rect: typeset.Rect{X: 10, Y: 10, Width: 64, Height: 64}, Source: src})}})
	images, err := open(t, out).ExtractImages(context.Background(), 1)
	if err != nil || len(images) != 1 {
		t.Fatalf("ExtractImages: %d, %v", len(images), err)
	}
	pixels, err := images[0].Decode(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	equalPixels(t, pixels, want)
}

// TestPNGImage_LeavesAPictureOverThePixelCap pins that a picture past the
// pixel cap of the budget is left to the decoder, which refuses it.
func TestPNGImage_LeavesAPictureOverThePixelCap(t *testing.T) {
	t.Parallel()
	ctx, _, cancel := limits.WithBudget(context.Background(), models.Limits{MaxImagePixels: 61*37 - 1})
	defer cancel()
	src, ok, err := typeset.PNGImage(ctx, gradientPNG(t, 61, 37, color.RGBAModel), nil)
	if src != nil || ok || err != nil {
		t.Fatalf("PNGImage: %v, %t, %v", src, ok, err)
	}
}

// TestPNGImage_ProvesAWideRowInFixedMemory pins that proving the scanlines
// of a grey or an RGB picture one row of 16 Mpx wide allocates no row,
// and that an indexed one charges its two rows to the budget, released
// after, and is left to the decoder when the budget refuses them. It runs
// alone, not in parallel, so that the counter reads its allocations only.
func TestPNGImage_ProvesAWideRowInFixedMemory(t *testing.T) {
	const width = 1 << 24
	for _, tc := range []struct {
		name      string
		colorType byte
		channels  int
	}{{"gray", 0, 1}, {"rgb", 2, 3}} {
		data := rawPNG(width, 1, 8, tc.colorType, 0, zlibOf(t, make([]byte, 1+tc.channels*width), zlib.BestCompression))
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		src, ok, err := typeset.PNGImage(context.Background(), data, nil)
		runtime.ReadMemStats(&after)
		if err != nil || !ok {
			t.Fatalf("%s: PNGImage: %v, %t", tc.name, err, ok)
		}
		runtime.KeepAlive(src)
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
			t.Errorf("%s: proving a row of %d bytes allocates %d bytes", tc.name, tc.channels*width, n)
		}
	}
	data := rawPNG(width, 1, 8, 3, 0, zlibOf(t, make([]byte, 1+width), zlib.BestCompression), pngChunk("PLTE", []byte{0xFF, 0, 0}))
	ctx, budget, cancel := limits.WithBudget(context.Background(), models.Limits{})
	defer cancel()
	if _, ok, err := typeset.PNGImage(ctx, data, nil); err != nil || !ok {
		t.Fatalf("indexed: PNGImage: %v, %t", err, ok)
	}
	if budget.Peak() < 2*(width+1) || budget.Held() > 1<<20 {
		t.Errorf("indexed: budget peak %d, held %d, want the two rows charged then released", budget.Peak(), budget.Held())
	}
	small, budget, cancel := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: width})
	defer cancel()
	if src, ok, err := typeset.PNGImage(small, data, nil); src != nil || ok || err != nil || budget.Held() != 0 {
		t.Errorf("indexed under a small budget: source %t, %t, %v, held %d, want it left to the decoder", src != nil, ok, err, budget.Held())
	}
}
