package imagefile

import (
	"context"
	"image"
	"image/color"
	"runtime"
	"testing"
)

// TestStraight_ReadsPixelsAsTheColourModelsConvertThem locks that the
// straight colours read from a picture of each layout the Go decoders
// return are the ones color.NRGBAModel and color.NRGBA64Model convert its
// colours, read through At, to; straight8 reads a Y'CbCr picture's own
// samples, which it does not compare.
func TestStraight_ReadsPixelsAsTheColourModelsConvertThem(t *testing.T) {
	t.Parallel()
	r := image.Rect(2, 1, 21, 12)
	pal := color.Palette{color.NRGBA{R: 200, G: 100, B: 50, A: 3}, color.RGBA{R: 9, G: 8, B: 7, A: 255}, color.NRGBA64{R: 0x1234, G: 0xFFFF, B: 0, A: 0x8000}, color.Alpha{A: 77}}
	seed := uint32(7)
	next := func() uint8 { seed = seed*1664525 + 1013904223; return uint8(seed >> 24) } //nolint:gosec // the top byte
	pics := []image.Image{
		image.NewRGBA64(r), image.NewNRGBA64(r), image.NewRGBA(r), image.NewNRGBA(r), image.NewCMYK(r), image.NewGray16(r), image.NewAlpha(r),
		image.NewYCbCr(r, image.YCbCrSubsampleRatio420), image.NewNYCbCrA(r, image.YCbCrSubsampleRatio444), image.NewPaletted(r, pal),
	}
	for _, img := range pics {
		var planes [][]uint8
		switch p := img.(type) {
		case *image.RGBA64:
			planes = [][]uint8{p.Pix}
		case *image.NRGBA64:
			planes = [][]uint8{p.Pix}
		case *image.RGBA:
			planes = [][]uint8{p.Pix}
		case *image.NRGBA:
			planes = [][]uint8{p.Pix}
		case *image.CMYK:
			planes = [][]uint8{p.Pix}
		case *image.Gray16:
			planes = [][]uint8{p.Pix}
		case *image.Alpha:
			planes = [][]uint8{p.Pix}
		case *image.YCbCr:
			planes = [][]uint8{p.Y, p.Cb, p.Cr}
		case *image.NYCbCrA:
			planes = [][]uint8{p.Y, p.Cb, p.Cr, p.A}
		case *image.Paletted:
			for i := range p.Pix {
				p.Pix[i] = next() % uint8(len(pal)) //nolint:gosec // a palette of four
			}
		}
		for _, pl := range planes {
			for i := range pl {
				pl[i] = next()
			}
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				want8 := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA) //nolint:forcetypeassert // NRGBAModel returns color.NRGBA
				_, ycc := img.(*image.YCbCr)
				_, nycc := img.(*image.NYCbCrA)
				if got := straight8(img, x, y); got != want8 && !ycc && !nycc {
					t.Fatalf("%T at %d,%d: straight8 %v, NRGBAModel %v", img, x, y, got, want8)
				}
				want16 := color.NRGBA64Model.Convert(img.At(x, y)).(color.NRGBA64) //nolint:forcetypeassert // NRGBA64Model returns color.NRGBA64
				if got := straight16(img, x, y); got != want16 {
					t.Fatalf("%T at %d,%d: straight16 %v, NRGBA64Model %v", img, x, y, got, want16)
				}
			}
		}
	}
}

// TestEncode_ReadsPixelsWithoutBoxingThem locks that writing a 16-bit or a
// translucent Y'CbCr picture allocates a bounded number of values, not
// one or two a pixel.
func TestEncode_ReadsPixelsWithoutBoxingThem(t *testing.T) {
	const side = 128
	deep := image.NewNRGBA64(image.Rect(0, 0, side, side))
	ycc := image.NewNYCbCrA(image.Rect(0, 0, side, side), image.YCbCrSubsampleRatio420)
	for i := range deep.Pix {
		deep.Pix[i] = uint8(i * 13) // test values wrap on purpose
	}
	deepRGBA := image.NewRGBA64(deep.Rect)
	copy(deepRGBA.Pix, deep.Pix)
	for i := range ycc.A {
		ycc.A[i] = uint8(i) // test values wrap on purpose
	}
	for _, img := range []image.Image{deep, deepRGBA, ycc} {
		allocs := testing.AllocsPerRun(2, func() {
			if _, err := encode(context.Background(), img, encodeOptions{}); err != nil {
				t.Fatal(err)
			}
		})
		if allocs > side*side/16 {
			t.Errorf("%T: writing a %d-pixel picture allocates %.0f values", img, side*side, allocs)
		}
	}
}

// TestEncode_WritesA16BitGrayOfWidenedLevelsInPlace locks that a 16-bit
// gray picture whose samples are 8-bit levels widened is written at 8 bits
// from its own samples, copied into no picture of its own.
func TestEncode_WritesA16BitGrayOfWidenedLevelsInPlace(t *testing.T) {
	const side = 2048
	g := image.NewGray16(image.Rect(0, 0, side, side))
	for i := range g.Pix {
		g.Pix[i] = byte(i / 2 % 251) //nolint:gosec // below 251
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	src, err := encode(context.Background(), g, encodeOptions{})
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if src.Layout == nil || src.Layout.BitsPerComponent != 8 {
		t.Fatalf("layout %+v, want 8 bits", src.Layout)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > side*side/2 {
		t.Errorf("encoding allocated %d bytes beside a picture of %d", grew, side*side*2)
	}
}
