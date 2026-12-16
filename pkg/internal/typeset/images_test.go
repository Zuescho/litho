package typeset_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"image"
	"image/color"
	"runtime"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// oneShot returns data compressed in one write: the stream a whole decoded
// picture compresses to.
func oneShot(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zlib.NewWriter(&buf)
	if _, err := z.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestEncodeImageMatchesOneShot locks that a picture encoded row by row
// holds the bytes the whole picture compressed at once gives, so the file
// does not depend on when a picture was encoded.
func TestEncodeImageMatchesOneShot(t *testing.T) {
	t.Parallel()
	const w, h = 97, 61
	nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	rgba := image.NewRGBA(image.Rect(3, 5, 3+w, 5+h))
	gray := image.NewGray(image.Rect(0, 0, w, h))
	var rgb, alpha, opaqueRGB, grays []byte
	for y := range h {
		for x := range w {
			c := color.NRGBA{R: uint8(x * 3), G: uint8(y * 5), B: uint8(x ^ y), A: uint8(255 - (x+y)%7)} //nolint:gosec // test values wrap on purpose
			nrgba.SetNRGBA(x, y, c)
			rgb = append(rgb, c.R, c.G, c.B)
			alpha = append(alpha, c.A)
			o := color.RGBA{R: uint8(x), G: uint8(y), B: 7, A: 255} // test values under 256
			rgba.SetRGBA(3+x, 5+y, o)
			opaqueRGB = append(opaqueRGB, o.R, o.G, o.B)
			g := uint8(x + y) // test values under 256
			gray.SetGray(x, y, color.Gray{Y: g})
			grays = append(grays, g)
		}
	}
	for _, tc := range []struct {
		name    string
		img     image.Image
		samples []byte
		alpha   []byte
		gray    bool
	}{
		{"translucent NRGBA", nrgba, rgb, alpha, false},
		{"opaque RGBA off the origin", rgba, opaqueRGB, nil, false},
		{"gray", gray, grays, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src, err := typeset.EncodeImage(context.Background(), tc.img)
			if err != nil {
				t.Fatal(err)
			}
			if src.Width != w || src.Height != h || src.Gray != tc.gray || src.JPEG != nil {
				t.Fatalf("source %d by %d gray %v", src.Width, src.Height, src.Gray)
			}
			if !bytes.Equal(src.Samples, oneShot(t, tc.samples)) {
				t.Error("samples differ from the one-shot compression")
			}
			switch {
			case tc.alpha == nil && src.Alpha != nil:
				t.Error("an opaque picture carries an alpha")
			case tc.alpha != nil && !bytes.Equal(src.Alpha, oneShot(t, tc.alpha)):
				t.Error("alpha differs from the one-shot compression")
			}
		})
	}
}

// TestEncodeImageOpaqueByPixels locks that a picture whose type cannot
// say it is opaque, but whose pixels all are, carries no alpha.
func TestEncodeImageOpaqueByPixels(t *testing.T) {
	t.Parallel()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = 0xFF
	}
	src, err := typeset.EncodeImage(context.Background(), struct{ image.Image }{img})
	if err != nil {
		t.Fatal(err)
	}
	if src.Alpha != nil {
		t.Error("an opaque picture carries an alpha")
	}
}

func TestImageSourceDecodeRoundTrip(t *testing.T) {
	t.Parallel()
	img := image.NewNRGBA(image.Rect(0, 0, 5, 3))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 17) // test values wrap on purpose
	}
	src, err := typeset.EncodeImage(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	got, err := src.Decode(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	n, ok := got.(*image.NRGBA)
	if !ok || !bytes.Equal(n.Pix, img.Pix) || n.Rect != img.Rect {
		t.Errorf("decoded %T %v, want the pixels encoded", got, got.Bounds())
	}

	gray := image.NewGray(image.Rect(0, 0, 3, 2))
	copy(gray.Pix, []byte{1, 2, 3, 4, 5, 6})
	src, err = typeset.EncodeImage(context.Background(), gray)
	if err != nil {
		t.Fatal(err)
	}
	got, err = src.Decode(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if g, ok := got.(*image.Gray); !ok || !bytes.Equal(g.Pix, gray.Pix) {
		t.Errorf("decoded %T, want the gray pixels encoded", got)
	}

	short := &typeset.ImageSource{Width: 9, Height: 9, Samples: oneShot(t, []byte{1, 2, 3})}
	if _, err := short.Decode(context.Background()); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("short samples: %v, want ErrInvalidImage", err)
	}
	long := &typeset.ImageSource{Width: 1, Height: 1, Gray: true, Samples: oneShot(t, []byte{1, 2})}
	if _, err := long.Decode(context.Background()); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("long samples: %v, want ErrInvalidImage", err)
	}
}

// boundsOnly reports bounds without holding pixels.
type boundsOnly image.Rectangle

func (boundsOnly) ColorModel() color.Model   { return color.RGBAModel }
func (b boundsOnly) Bounds() image.Rectangle { return image.Rectangle(b) }
func (boundsOnly) At(int, int) color.Color   { return color.Black }

func TestEncodeImageRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := typeset.EncodeImage(ctx, nil); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("nil: %v", err)
	}
	if _, err := typeset.EncodeImage(ctx, boundsOnly(image.Rect(0, 0, 0, 4))); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("empty: %v", err)
	}
	if _, err := typeset.EncodeImage(ctx, boundsOnly(image.Rect(0, 0, 1<<16, 1<<15))); !errors.Is(err, typeset.ErrLimitExceeded) {
		t.Errorf("huge: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := typeset.EncodeImage(canceled, image.NewNRGBA(image.Rect(0, 0, 2, 2))); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}

// TestEncodeImageBudget pins the picture's two charges: its decoded pixels,
// released once it is encoded, then its compressed samples, held.
func TestEncodeImageBudget(t *testing.T) {
	t.Parallel()
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if err := typeset.ChargeImage(ctx, 100, 100, color.NRGBAModel); err != nil || mem.Held() != 40_000 {
		t.Fatalf("charge: %v, held %d", err, mem.Held())
	}
	src, err := typeset.EncodeImage(ctx, image.NewNRGBA(image.Rect(0, 0, 100, 100)))
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(len(src.Samples) + len(src.Alpha)); mem.Held() != want {
		t.Errorf("held %d after encoding, want the %d compressed bytes", mem.Held(), want)
	}
	img, err := src.Decode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	typeset.ReleaseImage(ctx, img)
	if want := int64(len(src.Samples) + len(src.Alpha)); mem.Held() != want {
		t.Errorf("held %d after a decode released, want %d", mem.Held(), want)
	}
	small, _, done2 := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1000})
	defer done2()
	if _, err := src.Decode(small); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("decode past the budget: %v", err)
	}
}

// TestEncodeImage_ReadsPixelsWithoutBoxingThem locks that encoding a
// picture allocates a bounded number of values, not one a pixel: a 16-bit
// picture read through At boxes each colour, which for a picture at the
// pixel cap is gigabytes of garbage beside the charged picture.
func TestEncodeImage_ReadsPixelsWithoutBoxingThem(t *testing.T) {
	const side = 128
	deep := image.NewRGBA64(image.Rect(0, 0, side, side))
	for i := range deep.Pix {
		deep.Pix[i] = uint8(i * 7) // test values wrap on purpose
	}
	for i := 6; i < len(deep.Pix); i += 8 {
		deep.Pix[i], deep.Pix[i+1] = 0xFF, 0xFF
	}
	allocs := testing.AllocsPerRun(3, func() {
		if _, err := typeset.EncodeImage(context.Background(), deep); err != nil {
			t.Fatal(err)
		}
	})
	if allocs > side*side/16 {
		t.Errorf("encoding a %d-pixel picture allocates %.0f values", side*side, allocs)
	}
}

// TestEncodeImage_ReadsEveryLayoutAsAtDoes locks that the samples written
// for a picture of each layout the Go decoders return are the ones its
// colours, read through At, give.
func TestEncodeImage_ReadsEveryLayoutAsAtDoes(t *testing.T) {
	t.Parallel()
	r := image.Rect(1, 2, 18, 13)
	pal := color.Palette{color.NRGBA{R: 200, G: 100, B: 50, A: 3}, color.RGBA{R: 9, G: 8, B: 7, A: 255}, color.NRGBA64{R: 0x1234, G: 0xFFFF, B: 0, A: 0x8000}, color.Alpha{A: 77}}
	pics := map[string]image.Image{
		"RGBA64": image.NewRGBA64(r), "NRGBA64": image.NewNRGBA64(r), "RGBA": image.NewRGBA(r), "CMYK": image.NewCMYK(r),
		"YCbCr": image.NewYCbCr(r, image.YCbCrSubsampleRatio420), "NYCbCrA": image.NewNYCbCrA(r, image.YCbCrSubsampleRatio444),
		"Paletted": image.NewPaletted(r, pal), "Gray16": image.NewGray16(r), "Alpha": image.NewAlpha(r),
	}
	for name, img := range pics {
		fillPicture(img)
		var rgb, alpha []byte
		translucent := false
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				c := oldStraight(img.At(x, y))
				rgb = append(rgb, c.R, c.G, c.B)
				alpha = append(alpha, c.A)
				translucent = translucent || c.A != 0xFF
			}
		}
		// A paletted picture is written indexed
		// (TestEncodeImage_WritesAPalettedPictureIndexed): here its pixels
		// are read as RGB samples.
		var in image.Image = img
		if _, ok := img.(*image.Paletted); ok {
			in = hidden{img}
		}
		src, err := typeset.EncodeImage(context.Background(), in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if src.Gray {
			continue
		}
		if !bytes.Equal(src.Samples, oneShot(t, rgb)) {
			t.Errorf("%s: colour samples differ from At's", name)
		}
		if translucent && !bytes.Equal(src.Alpha, oneShot(t, alpha)) {
			t.Errorf("%s: alpha differs from At's", name)
		}
	}
}

// fillPicture fills img with pseudo-random samples, the indices of a
// paletted one within its palette.
func fillPicture(img image.Image) {
	seed := uint32(1)
	next := func() uint8 { seed = seed*1664525 + 1013904223; return uint8(seed >> 24) }
	switch p := img.(type) {
	case *image.YCbCr:
		for i := range p.Y {
			p.Y[i] = next()
		}
		for i := range p.Cb {
			p.Cb[i], p.Cr[i] = next(), next()
		}
	case *image.NYCbCrA:
		for i := range p.Y {
			p.Y[i] = next()
		}
		for i := range p.Cb {
			p.Cb[i], p.Cr[i] = next(), next()
		}
		for i := range p.A {
			p.A[i] = next()
		}
	case *image.Paletted:
		for i := range p.Pix {
			p.Pix[i] = next() % uint8(len(p.Palette)) //nolint:gosec // a palette of a few entries
		}
	default:
		v := reflectPix(img)
		for i := range v {
			v[i] = next()
		}
	}
}

// TestNRGBAAt_ReadsAsTheColourModelConverts locks that NRGBAAt reads each
// layout's pixels as color.NRGBAModel converts the colours At returns.
func TestNRGBAAt_ReadsAsTheColourModelConverts(t *testing.T) {
	r := image.Rect(1, 2, 18, 13)
	pal := color.Palette{color.NRGBA{R: 200, G: 100, B: 50, A: 3}, color.RGBA{R: 9, G: 8, B: 7, A: 255}, color.NRGBA64{R: 0x1234, G: 0xFFFF, B: 0, A: 0x8000}, color.Alpha{A: 77}}
	pics := map[string]image.Image{
		"NRGBA": image.NewNRGBA(r), "Gray": image.NewGray(r), "RGBA64": image.NewRGBA64(r), "NRGBA64": image.NewNRGBA64(r),
		"RGBA": image.NewRGBA(r), "CMYK": image.NewCMYK(r), "YCbCr": image.NewYCbCr(r, image.YCbCrSubsampleRatio420),
		"NYCbCrA": image.NewNYCbCrA(r, image.YCbCrSubsampleRatio444), "Paletted": image.NewPaletted(r, pal),
		"Gray16": image.NewGray16(r), "Alpha": image.NewAlpha(r),
	}
	for name, img := range pics {
		fillPicture(img)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if got, want := typeset.NRGBAAt(img, x, y), color.NRGBAModel.Convert(img.At(x, y)); got != want {
					t.Fatalf("%s at %d, %d: %v, want %v", name, x, y, got, want)
				}
			}
		}
	}
	// The pixels are read without a value allocated for each.
	img := pics["NRGBA64"]
	if n := testing.AllocsPerRun(10, func() {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				_ = typeset.NRGBAAt(img, x, y)
			}
		}
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// oldStraight is the straight colour of c as At's colour gives it.
func oldStraight(c color.Color) color.NRGBA {
	r, g, b, a := c.RGBA()
	if a == 0 {
		return color.NRGBA{}
	}
	un := func(v uint32) uint8 { return uint8((v * 0xFFFF / a) >> 8) } //nolint:gosec // v <= a
	return color.NRGBA{R: un(r), G: un(g), B: un(b), A: uint8(a >> 8)} //nolint:gosec // a <= 0xFFFF
}

// reflectPix returns the Pix slice of a picture of one plane.
func reflectPix(img image.Image) []uint8 {
	switch p := img.(type) {
	case *image.NRGBA:
		return p.Pix
	case *image.Gray:
		return p.Pix
	case *image.RGBA64:
		return p.Pix
	case *image.NRGBA64:
		return p.Pix
	case *image.RGBA:
		return p.Pix
	case *image.CMYK:
		return p.Pix
	case *image.Gray16:
		return p.Pix
	case *image.Alpha:
		return p.Pix
	}
	return nil
}

// TestImageSourceDecode_AllocatesThePictureAlone locks that decoding an
// RGB source, its alpha too, allocates the picture it returns, the memory
// its charge covers, and no copy of its samples beside it.
func TestImageSourceDecode_AllocatesThePictureAlone(t *testing.T) {
	const side = 512
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 31) // test values wrap on purpose
	}
	src, err := typeset.EncodeImage(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got, err := src.Decode(context.Background())
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.(*image.NRGBA).Pix, img.Pix) { //nolint:forcetypeassert // Decode returns an NRGBA for colour samples
		t.Fatal("the decoded picture differs from the encoded one")
	}
	picture := uint64(4 * side * side)
	if spent := after.TotalAlloc - before.TotalAlloc; spent > picture+picture/4 {
		t.Errorf("decoding a picture of %d bytes allocates %d", picture, spent)
	}
}

// hidden hides the layout of the picture it holds, which EncodeImage then
// reads pixel by pixel as RGB samples.
type hidden struct{ image.Image }

// TestEncodeImage_WritesAPalettedPictureIndexed locks that a paletted
// picture is written as indices into the distinct colours of the entries
// it uses, at the fewest bits that hold them, its transparent entries a
// colour key when every other is opaque, every pixel's colour and alpha
// those of the same picture written as RGB samples.
func TestEncodeImage_WritesAPalettedPictureIndexed(t *testing.T) {
	t.Parallel()
	r := image.Rect(3, 1, 60, 41)
	gifLike := color.Palette{color.RGBA{R: 10, G: 20, B: 30, A: 255}, color.RGBA{R: 255, G: 255, B: 255, A: 255}, color.RGBA{}}
	translucent := color.Palette{color.NRGBA{R: 200, G: 100, B: 50, A: 3}, color.NRGBA{R: 5, A: 0}, color.NRGBA{R: 9, G: 8, B: 7, A: 255}, color.NRGBA64{R: 0x1234, G: 0xFFFF, A: 0x8000}}
	full := make(color.Palette, 256)
	for i := range full {
		full[i] = color.RGBA{R: uint8(i), G: uint8(255 - i), B: uint8(i / 2), A: 255} //nolint:gosec // i < 256
	}
	// sparse is mostly black: its pixels use two colours, at indices 0,
	// 3 (black again), 200 and 255 (white, opaque and half transparent),
	// and 7, past a palette of 4 entries in short.
	sparse := make(color.Palette, 256)
	for i := range sparse {
		sparse[i] = color.Black
	}
	sparse[200], sparse[255] = color.White, color.NRGBA{R: 255, G: 255, B: 255, A: 0x80}
	// keyed holds opaque black and two transparent entries, which read as
	// transparent black.
	keyed := color.Palette{color.NRGBA{R: 1, A: 0}, color.Black, color.NRGBA{G: 9, A: 0}, color.White}
	for _, tc := range []struct {
		name    string
		palette color.Palette
		indices []uint8
		entries int
		bits    int
		alpha   bool
		key     []int
	}{
		{"two of a GIF's entries", gifLike, []uint8{0, 1}, 2, 1, false, nil},
		{"a transparent entry", gifLike, []uint8{0, 1, 2}, 3, 2, true, []int{2, 2}},
		{"transparent entries", keyed, []uint8{0, 1, 2, 3}, 3, 2, true, []int{2, 2}},
		{"translucent entries", translucent, []uint8{0, 1, 2, 3}, 4, 2, true, nil},
		{"five of 256", full, []uint8{0, 1, 2, 3, 4}, 5, 4, false, nil},
		{"256", full, nil, 256, 8, false, nil},
		{"entries of one colour", sparse, []uint8{0, 3, 200, 255}, 2, 1, true, nil},
		{"an index past the palette", sparse[:4], []uint8{0, 7, 2}, 1, 1, false, nil},
	} {
		p := image.NewPaletted(r, tc.palette)
		for i := range p.Pix {
			if tc.indices == nil {
				p.Pix[i] = uint8(i * 7 % 256) //nolint:gosec // below 256
			} else {
				p.Pix[i] = tc.indices[i*7%len(tc.indices)]
			}
		}
		ctx := context.Background()
		src, err := typeset.EncodeImage(ctx, p)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		l := src.Layout
		if l == nil || l.BitsPerComponent != tc.bits || len(l.Palette) != 3*tc.entries || (l.AlphaBits == 8) != tc.alpha || !slices.Equal(l.Transparent, tc.key) {
			t.Fatalf("%s: layout %+v, want %d bits over %d entries, alpha %t, transparent %v", tc.name, l, tc.bits, tc.entries, tc.alpha, tc.key)
		}
		// The reference reads an index past the palette as opaque black,
		// which At, short of an entry, cannot.
		ref := *p
		for len(ref.Palette) < 256 {
			ref.Palette = append(ref.Palette, color.Black)
		}
		rgb, err := typeset.EncodeImage(ctx, hidden{&ref})
		if err != nil {
			t.Fatal(err)
		}
		if tc.alpha && !bytes.Equal(src.Alpha, rgb.Alpha) {
			t.Errorf("%s: the soft mask differs from the RGB picture's", tc.name)
		}
		got, err := src.Decode(ctx)
		if err != nil {
			t.Fatalf("%s: decoding: %v", tc.name, err)
		}
		want, err := rgb.Decode(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.(*image.NRGBA).Pix, want.(*image.NRGBA).Pix) { //nolint:forcetypeassert // Decode returns NRGBA for colour samples
			t.Errorf("%s: pixels differ from the RGB picture's", tc.name)
		}
	}
	// A picture of 32 by 32 pixels or fewer stays RGB: its palette would
	// cost more than the samples it saves.
	small := image.NewPaletted(image.Rect(0, 0, 32, 32), gifLike)
	src, err := typeset.EncodeImage(context.Background(), small)
	if err != nil {
		t.Fatal(err)
	}
	if src.Layout != nil {
		t.Errorf("a picture of 32 by 32 pixels: layout %+v, want RGB samples", src.Layout)
	}
}
