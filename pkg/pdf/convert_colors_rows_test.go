package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// rgbImagePDF draws one w x h DeviceRGB gradient under FlateDecode.
func rgbImagePDF(t *testing.T, w, h int) []byte {
	t.Helper()
	samples := make([]byte, 0, w*h*3)
	for y := range h {
		for x := range w {
			samples = append(samples, byte(x), byte(y), byte(x^y))
		}
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	if _, err := zw.Write(samples); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return colorFixturePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Contents 4 0 R /Resources << /XObject << /Im0 5 0 R >> >> >>", w, h),
		colorStream("", fmt.Sprintf("q %d 0 0 %d 0 0 cm /Im0 Do Q", w, h)),
		colorStream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode", w, h), z.String()),
	})
}

// TestConvertColors_ConvertsAnImagePastThePixelBudgetByRows pins that an
// image past MaxImagePixels is converted, a row at a time, to the bytes it
// converts to under a larger budget, where it was refused; and that one
// whose converted samples pass MaxStreamBytes is still refused, by an error that
// names the budget to raise.
func TestConvertColors_ConvertsAnImagePastThePixelBudgetByRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const w, h = 300, 200
	src := rgbImagePDF(t, w, h)
	convert := func(lim models.Limits) (*models.ColorReport, []byte, error) {
		writer := NewWriter(openColorPDF(t, src, WithLimits(lim)))
		t.Cleanup(func() { _ = writer.Close() })
		report, err := writer.ConvertColors(ctx, CMYKColorTarget(), WithoutOutputIntent())
		if err != nil {
			return nil, nil, err
		}
		var out bytes.Buffer
		if err := writer.WriteTo(ctx, &out); err != nil {
			t.Fatal(err)
		}
		return report, out.Bytes(), nil
	}
	_, whole, err := convert(models.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	report, rows, err := convert(models.Limits{MaxImagePixels: w * h / 10})
	if err != nil {
		t.Fatalf("past the pixel budget: %v, want converted", err)
	}
	if report.ConvertedImages != 1 || !bytes.Equal(rows, whole) {
		t.Errorf("past the pixel budget: %d images, same bytes %t; want 1, true", report.ConvertedImages, bytes.Equal(rows, whole))
	}
	if _, _, err := convert(models.Limits{MaxImagePixels: w * h / 10, MaxStreamBytes: w*h*4 - 1}); !errors.Is(err, ErrColorConversionRefused) || !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("converted samples past the stream budget: %v, want ErrColorConversionRefused and ErrImageTooLarge", err)
	}
}
