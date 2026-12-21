package pdf

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/models"
)

// TestDecodeImage_CodestreamOfAnotherSize pins that a JPEG or JPEG 2000 image
// whose codestream is not of the size its dictionary states decodes to the
// whole picture at the stated size: the left half dark and the right half
// light in every row, whatever the two sizes, where reading the samples at
// the stated width shears them. The 64x16 grey picture stated 16x16 holds
// four bytes a stated pixel, which read as CMYK.
func TestDecodeImage_CodestreamOfAnotherSize(t *testing.T) {
	t.Parallel()

	picture := func(w, h int) image.Image {
		img := image.NewGray(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				v := uint8(20)
				if x >= w/2 {
					v = 230
				}
				img.SetGray(x, y, color.Gray{Y: v})
			}
		}
		return img
	}
	encoders := map[string]func(image.Image) []byte{
		"/BitsPerComponent 8 /Filter /DCTDecode": func(img image.Image) []byte {
			return imagetest.JPEG(img, imagetest.JPEGOptions{Components: 1})
		},
		"/Filter /JPXDecode": func(img image.Image) []byte { return imagetest.JPX(img, imagetest.JPXOptions{}) },
	}
	for dict, encode := range encoders {
		for _, size := range [][4]int{
			{64, 16, 16, 16}, {48, 32, 32, 24}, {16, 16, 40, 24}, {32, 16, 32, 8}, {32, 16, 16, 32}, {16, 16, 16, 16},
		} {
			cw, ch, w, h := size[0], size[1], size[2], size[3]
			t.Run(fmt.Sprintf("%s %dx%d stated %dx%d", dict, cw, ch, w, h), func(t *testing.T) {
				t.Parallel()

				r := openLimited(t, limitsPDF(
					"<< /Type /Catalog /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>",
					streamObj("/Type /XObject /Subtype /Image /Width 6 0 R /Height 7 0 R /ColorSpace /DeviceGray "+dict, encode(picture(cw, ch))),
					streamObj("", []byte("q 100 0 0 100 0 0 cm /Im0 Do Q")),
					fmt.Sprint(w), fmt.Sprint(h),
				), models.Limits{})
				defer r.Close()
				img, err := r.DecodeImage(context.Background(), 1, "Im0")
				if err != nil {
					t.Fatalf("DecodeImage: %v", err)
				}
				if b := img.Bounds(); b.Dx() != w || b.Dy() != h {
					t.Fatalf("decoded to %v, want %dx%d", b, w, h)
				}
				for y := range h {
					for x := range w {
						v, _, _, _ := img.At(x, y).RGBA()
						if dark := v>>8 < 125; dark != (x < w/2) {
							t.Fatalf("pixel %d,%d reads %d", x, y, v>>8)
						}
					}
				}
			})
		}
	}
}
