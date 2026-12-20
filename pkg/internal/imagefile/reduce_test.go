package imagefile

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// refStraight8 returns the straight colour of pixel (x, y) of img at 8 bits,
// a 16-bit sample rounded as the reduced read rounds it.
func refStraight8(img image.Image, x, y int) [4]uint64 {
	to8 := func(v uint16) uint64 { return (uint64(v)*255 + 32767) / 65535 }
	switch m := img.(type) {
	case *image.Gray16:
		v := to8(m.Gray16At(x, y).Y)
		return [4]uint64{v, v, v, 255}
	case *image.NRGBA64:
		c := m.NRGBA64At(x, y)
		return [4]uint64{to8(c.R), to8(c.G), to8(c.B), to8(c.A)}
	case *image.RGBA64:
		c := m.RGBA64At(x, y) // opaque: straight and premultiplied agree
		return [4]uint64{to8(c.R), to8(c.G), to8(c.B), to8(c.A)}
	}
	c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	return [4]uint64{uint64(c.R), uint64(c.G), uint64(c.B), uint64(c.A)}
}

// boxMeansNRGBA averages img over k by k boxes, colours weighted by alpha.
func boxMeansNRGBA(img image.Image, k int) *image.NRGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rw, rh := ceilDiv(w, k), ceilDiv(h, k)
	out := image.NewNRGBA(image.Rect(0, 0, rw, rh))
	for ry := range rh {
		for rx := range rw {
			var s [4]uint64
			var n uint64
			for y := ry * k; y < min(ry*k+k, h); y++ {
				for x := rx * k; x < min(rx*k+k, w); x++ {
					c := refStraight8(img, x, y)
					s[0] += c[0] * c[3]
					s[1] += c[1] * c[3]
					s[2] += c[2] * c[3]
					s[3] += c[3]
					n++
				}
			}
			putNRGBA(out.Pix[ry*out.Stride+4*rx:], s[:], n)
		}
	}
	return out
}

func budgetOf(l models.Limits) (context.Context, *limits.Budget, func()) {
	return limits.WithBudget(context.Background(), l)
}

func TestReadReduced_AveragesAPNGOverBoxes(t *testing.T) {
	const w, h = 301, 203
	pal := color.Palette{color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 128}, color.NRGBA{0, 255, 0, 0}, color.NRGBA{9, 9, 9, 255}, color.NRGBA{200, 100, 50, 255}}
	pictures := map[string]image.Image{}
	gray, gray16 := image.NewGray(image.Rect(0, 0, w, h)), image.NewGray16(image.Rect(0, 0, w, h))
	rgba, rgba64 := image.NewNRGBA(image.Rect(0, 0, w, h)), image.NewNRGBA64(image.Rect(0, 0, w, h))
	opaque64 := image.NewRGBA64(image.Rect(0, 0, w, h))
	paletted, bilevel := image.NewPaletted(image.Rect(0, 0, w, h), pal), image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			gray.SetGray(x, y, color.Gray{Y: uint8(x + 3*y)})
			gray16.SetGray16(x, y, color.Gray16{Y: uint16(x*211 + y*97)})
			rgba.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(x ^ y), uint8(x * y)})
			rgba64.SetNRGBA64(x, y, color.NRGBA64{uint16(x * 200), uint16(y * 300), 7777, uint16(x*y*13 + 1)})
			opaque64.SetRGBA64(x, y, color.RGBA64{uint16(x * 200), uint16(y * 300), 7777, 0xFFFF})
			paletted.SetColorIndex(x, y, uint8((x/7+y/5)%len(pal)))
			bilevel.SetGray(x, y, color.Gray{Y: uint8(255 * ((x + y) % 2))})
		}
	}
	pictures["grey 8"], pictures["grey 16"], pictures["grey 1"] = gray, gray16, bilevel
	pictures["RGBA 8"], pictures["RGBA 16"], pictures["RGB 16"] = rgba, rgba64, opaque64
	pictures["indexed, tRNS"] = paletted
	for name, img := range pictures {
		t.Run(name, func(t *testing.T) {
			data := pngOf(t, img)
			ctx, mem, end := budgetOf(models.Limits{MaxImagePixels: 10_000})
			defer end()
			got, red, charged, err := ReadReduced(ctx, data)
			if err != nil {
				t.Fatal(err)
			}
			// ceil(301/3) x ceil(203/3) = 101 x 68 = 6,868, and k = 2 gives
			// 151 x 102, past 10,000.
			if red != (Reduction{Width: w, Height: h, ReducedWidth: 101, ReducedHeight: 68}) {
				t.Fatalf("reduction %+v", red)
			}
			if mem.Held() != charged {
				t.Errorf("the budget holds %d bytes, the reduced picture was charged %d", mem.Held(), charged)
			}
			want := boxMeansNRGBA(img, 3)
			for y := range 68 {
				for x := range 101 {
					g := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
					if g != want.NRGBAAt(x, y) {
						t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, g, want.NRGBAAt(x, y))
					}
				}
			}
			if _, isGray := got.(*image.Gray); isGray != (name == "grey 8" || name == "grey 16" || name == "grey 1") {
				t.Errorf("read as %T", got)
			}
		})
	}
}

func TestReadReduced_ReadsAJPEGFromItsDCTerms(t *testing.T) {
	g := image.NewGray(image.Rect(0, 0, 400, 200))
	for y := range 200 {
		for x := range 400 {
			g.SetGray(x, y, color.Gray{Y: uint8(30 + x/3 + y/4)})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, g, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	ctx, _, end := budgetOf(models.Limits{MaxImagePixels: 1000})
	defer end()
	got, red, _, err := ReadReduced(ctx, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	// An eighth is 50 x 25, 1,250 pixels; a box of two more gives 25 x 13.
	if red != (Reduction{Width: 400, Height: 200, ReducedWidth: 25, ReducedHeight: 13}) {
		t.Fatalf("reduction %+v", red)
	}
	want := boxMeansNRGBA(g, 16)
	for y := range 12 {
		for x := range 25 {
			v := got.(*image.Gray).GrayAt(x, y).Y
			if d := int(v) - int(want.NRGBAAt(x, y).R); d < -3 || d > 3 {
				t.Fatalf("pixel (%d, %d) is %d, the box's mean %d", x, y, v, want.NRGBAAt(x, y).R)
			}
		}
	}
}

func TestReadReduced_SaysWhatItCannotReduce(t *testing.T) {
	var interlaced bytes.Buffer
	interlaced.Write(pngOf(t, ramp(8, 8)))
	data := interlaced.Bytes()
	data[8+8+12] = 1 // IHDR's interlace method
	binary.BigEndian.PutUint32(data[8+8+13:], crc32.ChecksumIEEE(data[8+4:8+8+13]))
	var gifData bytes.Buffer
	if err := gif.Encode(&gifData, ramp(8, 8), nil); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"interlaced PNG": data, "GIF": gifData.Bytes()} {
		ctx, _, end := budgetOf(models.Limits{})
		_, _, _, err := ReadReduced(ctx, data)
		end()
		if !errors.Is(err, ErrUnreducible) {
			t.Errorf("%s: %v, want ErrUnreducible", name, err)
		}
	}
}

func TestReadReduced_DoesNotAllocateByTheDeclaredWidth(t *testing.T) {
	// A header of 2^30 by 2^30 pixels over an IDAT of a few bytes: no row
	// of 2^30 bytes is taken before the data could hold it.
	data := pngOf(t, image.NewGray(image.Rect(0, 0, 4, 4)))
	binary.BigEndian.PutUint32(data[16:], 1<<30)
	binary.BigEndian.PutUint32(data[20:], 1<<30)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	ctx, mem, end := budgetOf(models.Limits{})
	defer end()
	_, _, _, err := ReadReduced(ctx, data)
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("%v, want ErrMalformed", err)
	}
	if mem.Peak() != 0 {
		t.Errorf("the budget peaked at %d bytes", mem.Peak())
	}
}

func TestDecodeFits_IsTheBudgetAlone(t *testing.T) {
	data := pngOf(t, ramp(100, 100))
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// 100 x 100 NRGBA pixels are 40,000 bytes.
	for budget, want := range map[int64]bool{40_000: true, 39_999: false} {
		ctx, mem, end := budgetOf(models.Limits{MaxConvertMemoryBytes: budget})
		// What the account holds at the moment does not move the answer.
		if err := mem.Charge(budget/2, "test"); err != nil {
			t.Fatal(err)
		}
		if got := DecodeFits(ctx, data, cfg); got != want {
			t.Errorf("a budget of %d: %v, want %v", budget, got, want)
		}
		end()
	}
}
