package pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// checkStrictRefusal converts each document of [reducedPictureConversions]
// under lim and [WithStrictLimits]: each fails with an error wrapping want
// whose message holds about, and nothing is written.
func checkStrictRefusal(t *testing.T, data []byte, lim models.Limits, want error, about string) {
	t.Helper()
	for name, conv := range reducedPictureConversions(t, data, lim, WithStrictLimits()) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			_, err := conv().WriteTo(context.Background(), &out)
			if !errors.Is(err, want) || !errors.Is(err, ErrConvertInputTooLarge) {
				t.Fatalf("error %v, want one wrapping %v", err, want)
			}
			if errors.Is(err, ErrConvertMemoryBudget) && errors.Is(err, ErrImageTooLarge) {
				t.Errorf("error %v names two limits", err)
			}
			if !strings.Contains(err.Error(), about) {
				t.Errorf("error %q does not say %q", err, about)
			}
			if out.Len() != 0 {
				t.Errorf("%d bytes written", out.Len())
			}
		})
	}
}

// TestConvert_StrictLimitsFailAPicturePastThePixelCap converts the PNG and
// the JPEG that [TestConvert_PicturePastThePixelCapIsDrawnReduced] draws
// reduced, under WithStrictLimits: every converter fails instead, naming
// the limit.
func TestConvert_StrictLimitsFailAPicturePastThePixelCap(t *testing.T) {
	t.Parallel()
	var file bytes.Buffer
	if err := png.Encode(&file, testPicture(301, 203)); err != nil {
		t.Fatal(err)
	}
	checkStrictRefusal(t, file.Bytes(), models.Limits{MaxImagePixels: 10_000}, ErrImageTooLarge, "a 301 by 203 picture, past the limit of 10000 pixels")

	gray := image.NewGray(image.Rect(0, 0, 400, 200))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(40 + i%400/3) //nolint:gosec // G115: the value is below 256
	}
	var j bytes.Buffer
	if err := jpeg.Encode(&j, gray, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	t.Run("jpeg", func(t *testing.T) {
		t.Parallel()
		checkStrictRefusal(t, j.Bytes(), models.Limits{MaxImagePixels: 1000}, ErrImageTooLarge, "a 400 by 200 picture, past the limit of 1000 pixels")
	})
}

// TestConvert_StrictLimitsFailAPictureTheBudgetCannotHold converts the PNG
// that [TestConvert_PictureTheBudgetCannotHoldIsDrawnReduced] reads
// reduced, under WithStrictLimits: it is decoded whole, and the budget
// refuses it.
func TestConvert_StrictLimitsFailAPictureTheBudgetCannotHold(t *testing.T) {
	t.Parallel()
	const w, h = 2000, 1500
	pic := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			pic.SetNRGBA(x, y, color.NRGBA{R: uint8(x / 8), G: uint8(y / 6), B: 90, A: 200}) //nolint:gosec // G115: each value is below 256
		}
	}
	var file bytes.Buffer
	if err := png.Encode(&file, pic); err != nil {
		t.Fatal(err)
	}
	checkStrictRefusal(t, file.Bytes(), models.Limits{MaxConvertMemoryBytes: 8 << 20}, ErrConvertMemoryBudget, "the limit of 8388608 bytes")
}

// TestConvert_StrictLimitsFailAnInterlacedPNGPastThePixelCap converts an
// interlaced PNG past a lowered MaxImagePixels, which a conversion leaves
// out by default, under WithStrictLimits: every converter fails.
func TestConvert_StrictLimitsFailAnInterlacedPNGPastThePixelCap(t *testing.T) {
	t.Parallel()
	var file bytes.Buffer
	if err := png.Encode(&file, testPicture(40, 30)); err != nil {
		t.Fatal(err)
	}
	data := file.Bytes()
	data[8+8+12] = 1 // IHDR's interlace method; the IDAT data is not read
	binary.BigEndian.PutUint32(data[8+8+13:], crc32.ChecksumIEEE(data[8+4:8+8+13]))
	checkStrictRefusal(t, data, models.Limits{MaxImagePixels: 100}, ErrImageTooLarge, "past the limit of 100 pixels")
}

// TestConvert_StrictLimitsKeepADocumentWithinTheLimits converts a document
// whose picture fits every limit with and without WithStrictLimits: the
// bytes are the same.
func TestConvert_StrictLimitsKeepADocumentWithinTheLimits(t *testing.T) {
	t.Parallel()
	var file bytes.Buffer
	if err := png.Encode(&file, testPicture(40, 30)); err != nil {
		t.Fatal(err)
	}
	data := file.Bytes()
	plain := reducedPictureConversions(t, data, models.Limits{})
	strict := reducedPictureConversions(t, data, models.Limits{}, WithStrictLimits())
	for name := range plain {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var a, b bytes.Buffer
			repA, err := plain[name]().WriteTo(context.Background(), &a)
			if err != nil {
				t.Fatal(err)
			}
			repB, err := strict[name]().WriteTo(context.Background(), &b)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(a.Bytes(), b.Bytes()) {
				t.Errorf("%d bytes without the option, %d with, not the same", a.Len(), b.Len())
			}
			if len(repA.Warnings) != len(repB.Warnings) {
				t.Errorf("warnings %+v without the option, %+v with", repA.Warnings, repB.Warnings)
			}
		})
	}
}
