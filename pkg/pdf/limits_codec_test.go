package pdf

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/models"
)

// TestLimits_CodestreamPastTheImageBudget pins that data of an image codec
// that declares an image past the budget fails with [ErrImageTooLarge]
// whatever the codec, though the image dictionary states a size within it,
// and that the Open function does not report it as damaged.
func TestLimits_CodestreamPastTheImageBudget(t *testing.T) {
	t.Parallel()

	gray := image.NewGray(image.Rect(0, 0, 64, 64))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i) //nolint:gosec // a test pattern
	}
	gray.SetGray(0, 0, color.Gray{Y: 200})
	jbig2, err := os.ReadFile("../internal/filter/jbig2/testdata/iso32000_jbig2_page.jb2")
	if err != nil {
		t.Fatal(err)
	}
	globals, err := os.ReadFile("../internal/filter/jbig2/testdata/iso32000_jbig2_globals.jb2")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dict string
		data       []byte
	}{
		{"DCTDecode", "/ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode", imagetest.JPEG(gray, imagetest.JPEGOptions{Components: 1})},
		{"JPXDecode", "/ColorSpace /DeviceGray /Filter /JPXDecode", imagetest.JPX(gray, imagetest.JPXOptions{})},
		{"JBIG2Decode", "/ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /JBIG2Decode /DecodeParms << /JBIG2Globals 5 0 R >>", jbig2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			r := openLimited(t, limitsPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 6 0 R >>",
				streamObj("/Type /XObject /Subtype /Image /Width 4 /Height 64 "+tc.dict, tc.data),
				streamObj("", globals),
				streamObj("", []byte("q 52 0 0 66 0 0 cm /Im0 Do Q")),
			), models.Limits{MaxImagePixels: 400})
			defer r.Close()
			if _, err := r.DecodeImage(ctx, 1, "Im0"); !errors.Is(err, ErrImageTooLarge) || !errors.Is(err, ErrImageNotDecodable) {
				t.Errorf("DecodeImage = %v, want ErrImageTooLarge and ErrImageNotDecodable", err)
			}
			images, err := r.ExtractImages(ctx, 1)
			if err != nil || len(images) != 1 {
				t.Fatalf("ExtractImages = %d images, %v", len(images), err)
			}
			rc, err := images[0].Open(ctx)
			if err == nil {
				rc.Close()
			}
			if !errors.Is(err, ErrImageTooLarge) || errors.Is(err, ErrDamagedStream) {
				t.Errorf("Open = %v, want ErrImageTooLarge and not ErrDamagedStream", err)
			}
		})
	}
}
