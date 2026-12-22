package imagefile

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// bombTIFF returns a 100 by 100 gray TIFF whose one Deflate strip declares
// rows rows a strip and inflates to n zero bytes.
func bombTIFF(t *testing.T, rows uint32, n int) []byte {
	t.Helper()
	var z bytes.Buffer
	zw, err := zlib.NewWriterLevel(&z, zlib.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	zero := make([]byte, 1<<16)
	for written := 0; written < n; written += len(zero) {
		if _, err := zw.Write(zero); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return stripTIFF(rows, 8, z.Bytes())
}

// stripTIFF returns a 100 by 100 gray TIFF whose one strip, of rows rows
// in compression c, holds the bytes strip.
func stripTIFF(rows, c uint32, strip []byte) []byte {
	le := binary.LittleEndian
	entries := [][3]uint32{{256, 4, 100}, {257, 4, 100}, {258, 3, 8}, {259, 3, c}, {262, 3, 1}, {273, 4, 0}, {277, 3, 1}, {278, 4, rows}, {279, 4, uint32(len(strip))}} //nolint:gosec // a test file
	ifd := 8
	data := le.AppendUint32([]byte("II*\x00"), uint32(ifd))
	data = le.AppendUint16(data, uint16(len(entries)))
	at := ifd + 2 + 12*len(entries) + 4
	for _, e := range entries {
		v := e[2]
		if e[0] == 273 {
			v = uint32(at)
		}
		data = le.AppendUint16(data, uint16(e[0]))
		data = le.AppendUint16(data, uint16(e[1]))
		data = le.AppendUint32(data, 1)
		if e[1] == 3 {
			data = le.AppendUint32(data, v&0xFFFF)
		} else {
			data = le.AppendUint32(data, v)
		}
	}
	data = append(data, 0, 0, 0, 0)
	return append(data, strip...)
}

// TestDecode_BoundsATIFFStripByItsPage checks that a strip whose
// RowsPerStrip passes the page's rows inflates no further than the page:
// golang.org/x/image/tiff bounds a strip's inflated bytes by RowsPerStrip,
// so a strip of 2^31 rows over a page of 100 would inflate its 64 MiB.
func TestDecode_BoundsATIFFStripByItsPage(t *testing.T) {
	data := bombTIFF(t, 1<<31-1, 64<<20)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	img, err := Decode(context.Background(), data)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b != image.Rect(0, 0, 100, 100) {
		t.Fatalf("decoded %v", b)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 8<<20 {
		t.Errorf("decoding allocated %d bytes", grew)
	}
}

// TestDecode_ChargesThePictureItReturns locks that a decoded picture stays
// charged at the layout of its own colour model, the bytes ReleaseImage
// gives back, and that a picture that does not decode leaves nothing
// charged.
func TestDecode_ChargesThePictureItReturns(t *testing.T) {
	t.Parallel()
	var rgba, frame bytes.Buffer
	if err := png.Encode(&rgba, image.NewNRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	// A GIF without a global colour table: its header names no colour
	// model, its frame a palette of one byte a pixel.
	p := image.NewPaletted(image.Rect(0, 0, 40, 30), color.Palette{color.Black, color.White})
	if err := gif.EncodeAll(&frame, &gif.GIF{Image: []*image.Paletted{p}, Delay: []int{0}}); err != nil {
		t.Fatal(err)
	}
	noTable := frame.Bytes()
	if noTable[10]&0x80 != 0 {
		t.Fatal("the GIF has a global colour table")
	}
	for _, tc := range []struct {
		name string
		data []byte
		held int64
	}{
		{"NRGBA PNG", rgba.Bytes(), 40 * 30 * 4},
		{"GIF frame", noTable, 40 * 30},
		{"truncated PNG", rgba.Bytes()[:60], 0},
	} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		img, err := Decode(ctx, tc.data)
		if (err != nil) != (tc.held == 0) {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := mem.Held(); got != tc.held {
			t.Errorf("%s: %d bytes held, want %d", tc.name, got, tc.held)
		}
		typeset.ReleaseImage(ctx, img)
		if got := mem.Held(); got != 0 {
			t.Errorf("%s: %d bytes held once released", tc.name, got)
		}
		done()
	}
}

// interlacedPNG returns a w by h 8-bit RGBA Adam7 PNG of zero samples.
func interlacedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var raw bytes.Buffer
	for _, p := range [7][4]int{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}} {
		pw, ph := (w-p[0]+p[2]-1)/p[2], (h-p[1]+p[3]-1)/p[3]
		if pw <= 0 || ph <= 0 {
			continue
		}
		raw.Write(make([]byte, ph*(1+4*pw)))
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	chunk := func(out []byte, typ string, body []byte) []byte {
		out = binary.BigEndian.AppendUint32(out, uint32(len(body))) //nolint:gosec // a test picture
		start := len(out)
		out = append(append(out, typ...), body...)
		return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[start:]))
	}
	ihdr := binary.BigEndian.AppendUint32(nil, uint32(w)) //nolint:gosec // a test picture
	ihdr = binary.BigEndian.AppendUint32(ihdr, uint32(h)) //nolint:gosec // a test picture
	ihdr = append(ihdr, 8, 6, 0, 0, 1)
	out := chunk([]byte("\x89PNG\r\n\x1a\n"), "IHDR", ihdr)
	out = chunk(out, "IDAT", z.Bytes())
	return chunk(out, "IEND", nil)
}

// TestDecode_ChargesWhatTheDecoderHoldsBesideThePicture locks that an
// interlaced PNG's largest pass and a progressive JPEG's coefficients are
// charged while they decode: under a budget that holds the picture but
// not them, the picture is refused, and a picture that fits leaves only
// itself charged.
func TestDecode_ChargesWhatTheDecoderHoldsBesideThePicture(t *testing.T) {
	t.Parallel()
	png := interlacedPNG(t, 512, 512)
	for _, tc := range []struct {
		name   string
		data   []byte
		budget int64
		held   int64
	}{
		// 1 MiB of pixels and half of it for the seventh pass.
		{"interlaced PNG within", png, 2 << 20, 512 * 512 * 4},
		{"interlaced PNG past", png, 1<<20 + 1<<19 - 1, 0},
	} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: tc.budget})
		img, err := Decode(ctx, tc.data)
		if tc.held == 0 != errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if got := mem.Held(); got != tc.held {
			t.Errorf("%s: %d bytes held, want %d", tc.name, got, tc.held)
		}
		typeset.ReleaseImage(ctx, img)
		done()
		// Read, through which a PNG file becomes a picture of its own,
		// charges the same.
		ctx, _, done = limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: tc.budget})
		_, err = Read(ctx, tc.data, PNG, Options{}, func(*Picture) error { return nil })
		if tc.held == 0 != errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("%s: reading: %v", tc.name, err)
		}
		done()
	}
}

// TestDecode_ChargesWhatATIFFStripUnpacksTo locks that the bytes a TIFF
// strip decompresses to are charged before golang.org/x/image/tiff holds
// them: a PackBits strip of 2 MiB, every two bytes repeating a byte 128
// times, unpacks to 128 MiB, which golang.org/x/image/tiff appends into
// one buffer whatever the page needs. Under a budget of 64 MiB the page is
// refused, by Decode and by Read, having allocated little.
func TestDecode_ChargesWhatATIFFStripUnpacksTo(t *testing.T) {
	data := stripTIFF(100, 32773, bytes.Repeat([]byte{0x81, 0}, 1<<20))
	for _, route := range []string{"Decode", "Read"} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		var err error
		if route == "Decode" {
			_, err = Decode(ctx, data)
		} else {
			_, err = Read(ctx, data, TIFF, Options{}, func(*Picture) error { return nil })
		}
		runtime.ReadMemStats(&after)
		if !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("%s: %v, want the budget's refusal", route, err)
		}
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 16<<20 {
			t.Errorf("%s allocated %d bytes", route, grew)
		}
		if held := mem.Held(); held != 0 {
			t.Errorf("%s: %d bytes held", route, held)
		}
		done()
	}
}

// TestRead_ChargesAGIFByWhatItsFrameAndScreenHold locks the charge of a
// GIF's first frame, a byte a pixel, and of the screen it is composed on
// when smaller than it: a byte a pixel more over a palette with room for a
// transparent entry, four over a full one of opaque colours.
func TestRead_ChargesAGIFByWhatItsFrameAndScreenHold(t *testing.T) {
	t.Parallel()
	const w, h = 256, 256
	full := make(color.Palette, 256)
	for i := range full {
		full[i] = color.NRGBA{R: uint8(i), A: 0xFF} //nolint:gosec // i < 256
	}
	encode := func(r image.Rectangle, p color.Palette) []byte {
		var b bytes.Buffer
		frame := image.NewPaletted(r, p)
		if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{frame}, Delay: []int{0}, Config: image.Config{Width: w, Height: h, ColorModel: p}}); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	for _, tc := range []struct {
		name     string
		data     []byte
		min, max int64
	}{
		{"whole screen", encode(image.Rect(0, 0, w, h), full), w * h, 2 * w * h},
		{"smaller, room in the palette", encode(image.Rect(8, 8, w, h), full[:16]), 2 * w * h, 3 * w * h},
		{"smaller, a full palette", encode(image.Rect(8, 8, w, h), full), 5 * w * h, 6 * w * h},
	} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		if _, err := Read(ctx, tc.data, GIF, Options{}, func(*Picture) error { return nil }); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if peak := mem.Peak(); peak < tc.min || peak >= tc.max {
			t.Errorf("%s: peak of %d bytes charged, want from %d to %d", tc.name, peak, tc.min, tc.max)
		}
		done()
	}
}

// TestDecode_ReadsWhatOtherWritersStore decodes the files of
// [imagetest.ForeignFiles], as the picture of an HTML or an Office document
// is decoded, to what each shows.
func TestDecode_ReadsWhatOtherWritersStore(t *testing.T) {
	t.Parallel()
	for _, f := range imagetest.ForeignFiles() {
		img, err := Decode(context.Background(), f.Data)
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		b := img.Bounds()
		if b != f.Want.Bounds() {
			t.Fatalf("%s: %v, want %v", f.Name, b, f.Want.Bounds())
		}
		for y := range b.Dy() {
			for x := range b.Dx() {
				got, want := straight8(img, x, y), straight8(f.Want, x, y)
				for _, d := range []int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B), int(got.A) - int(want.A)} {
					// The chroma of a lossy WebP is halved: a pixel by a
					// change of colour mixes both sides.
					if edge := f.Tolerance > 0 && (x/2 == 10 || x/2 == 21); !edge && (d < -f.Tolerance || d > f.Tolerance) {
						t.Fatalf("%s: pixel %d,%d is %v, want %v", f.Name, x, y, got, want)
					}
				}
			}
		}
	}
}

// TestDecode_GrowsAGIFScreenToItsFrame decodes GIFs whose first frame
// passes their screen: the picture reaches from the screen's origin to the
// frame's far corner, the frame whole at its place.
func TestDecode_GrowsAGIFScreenToItsFrame(t *testing.T) {
	t.Parallel()
	palette := color.Palette{color.NRGBA{R: 200, A: 255}, color.NRGBA{B: 200, A: 255}}
	for _, tc := range []struct {
		screen, frame image.Rectangle
		want          image.Point
	}{
		{image.Rect(0, 0, 10, 10), image.Rect(0, 0, 24, 20), image.Pt(24, 20)},
		{image.Rect(0, 0, 10, 10), image.Rect(6, 5, 30, 25), image.Pt(30, 25)},
		{image.Rect(0, 0, 30, 30), image.Rect(4, 6, 44, 18), image.Pt(44, 30)},
		{image.Rect(0, 0, 0, 0), image.Rect(3, 2, 9, 9), image.Pt(9, 9)},
	} {
		frame := image.NewPaletted(tc.frame, palette)
		frame.SetColorIndex(tc.frame.Max.X-1, tc.frame.Max.Y-1, 1)
		var data bytes.Buffer
		if err := gif.EncodeAll(&data, &gif.GIF{Image: []*image.Paletted{frame}, Delay: []int{0}, Config: image.Config{Width: tc.frame.Max.X, Height: tc.frame.Max.Y}}); err != nil {
			t.Fatal(err)
		}
		file := data.Bytes()
		binary.LittleEndian.PutUint16(file[6:], uint16(tc.screen.Dx()))
		binary.LittleEndian.PutUint16(file[8:], uint16(tc.screen.Dy()))
		cfg, _, err := DecodeConfig(file)
		if err != nil || image.Pt(cfg.Width, cfg.Height) != tc.want {
			t.Errorf("%v on %v: %d by %d, %v, want %v", tc.frame, tc.screen, cfg.Width, cfg.Height, err, tc.want)
			continue
		}
		img, err := Decode(t.Context(), file)
		if err != nil {
			t.Errorf("%v on %v: %v", tc.frame, tc.screen, err)
			continue
		}
		last := tc.want.Sub(image.Pt(1, 1))
		if a, z := straight8(img, tc.frame.Min.X, tc.frame.Min.Y), straight8(img, tc.frame.Max.X-1, tc.frame.Max.Y-1); a.R != 200 || z.B != 200 {
			t.Errorf("%v on %v: the frame's corners are %v and %v", tc.frame, tc.screen, a, z)
		}
		if c := straight8(img, 0, last.Y); (c.A == 0) != !image.Pt(0, last.Y).In(tc.frame) {
			t.Errorf("%v on %v: the bottom left is %v", tc.frame, tc.screen, c)
		}
		if p := readOne(t, file, Options{}); image.Pt(p.Width, p.Height) != tc.want {
			t.Errorf("%v on %v: Read gives %d by %d", tc.frame, tc.screen, p.Width, p.Height)
		}
	}
}

// TestDecode_PlacesAGIFFrameOnItsScreen decodes a GIF whose first frame
// covers part of its screen: the picture is the screen, the frame at its
// place and the rest clear, with a palette that has room for a clear entry
// and with a full one.
func TestDecode_PlacesAGIFFrameOnItsScreen(t *testing.T) {
	t.Parallel()
	for _, colours := range []int{4, 256} {
		palette := make(color.Palette, colours)
		for i := range palette {
			palette[i] = color.NRGBA{R: uint8(i), G: 100, B: 200, A: 255} //nolint:gosec // G115: below 256
		}
		frame := image.NewPaletted(image.Rect(10, 8, 22, 14), palette)
		for i := range frame.Pix {
			frame.Pix[i] = 3
		}
		var data bytes.Buffer
		if err := gif.EncodeAll(&data, &gif.GIF{Image: []*image.Paletted{frame}, Delay: []int{0}, Config: image.Config{Width: 40, Height: 30}}); err != nil {
			t.Fatal(err)
		}
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
		img, err := Decode(ctx, data.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b != image.Rect(0, 0, 40, 30) {
			t.Fatalf("%d colours: decoded %v, want the screen", colours, b)
		}
		for _, p := range []struct {
			x, y int
			want color.NRGBA
		}{{9, 8, color.NRGBA{}}, {10, 8, color.NRGBA{R: 3, G: 100, B: 200, A: 255}}, {21, 13, color.NRGBA{R: 3, G: 100, B: 200, A: 255}}, {22, 13, color.NRGBA{}}} {
			if got := straight8(img, p.x, p.y); got != p.want && (got.A != 0 || p.want.A != 0) {
				t.Errorf("%d colours: pixel %d,%d is %v, want %v", colours, p.x, p.y, got, p.want)
			}
		}
		if held, want := mem.Held(), 40*30*limits.PixelCost(img.ColorModel()); held != want {
			t.Errorf("%d colours: %d bytes stay charged, want the picture's %d", colours, held, want)
		}
		done()
	}
}
