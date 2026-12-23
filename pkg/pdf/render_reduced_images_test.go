package pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRenderPage_DrawsAnImagePastTheImageBudgetReduced renders a page that
// draws a 300 by 300 RGB image one inch square, under the default limits and
// under a MaxImagePixels of 10,000, which the image passes nine times over.
// Under the lowered cap the image is drawn from a reduced reading, counted
// in ReducedImages, and nothing is skipped; under the default limits the
// report counts nothing.
//
// The image changes by at most three quarters of a level a source pixel on
// each channel (x/2 + y/4 on red, x/3 on green, y/3 on blue). The page draws
// it at 150 by 150 device pixels, so the reduced reading keeps the 100 by
// 100 pixels the cap allows, each the mean of a box of 3 by 3 source pixels,
// whose centre sits at most a source pixel and a half from where the whole
// image is sampled: about one level a channel. The comparison takes the
// mean of boxes of 25 by 25 device pixels, which leaves the resampling of
// each pixel out, and allows one level.
func TestRenderPage_DrawsAnImagePastTheImageBudgetReduced(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const side = 300
	samples := make([]byte, 0, side*side*3)
	for y := range side {
		for x := range side {
			samples = append(samples, byte(x/2+y/4), byte(200-x/3), byte(40+y/3))
		}
	}
	data := oneImagePDF(side, side, "", samples)
	// Draw it one inch square at the top left of the page, padded to the
	// length the content stream declares.
	from := fmt.Sprintf("q %d 0 0 %d 0 0 cm", side, side)
	data = bytes.Replace(data, []byte(from), []byte(fmt.Sprintf("%-*s", len(from), "q 72 0 0 72 0 720 cm")), 1)

	whole, wholeRep, err := openRecompressSource(t, data).RenderPageReport(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if wholeRep != (models.RenderReport{}) {
		t.Fatalf("default limits: report %+v, want none", wholeRep)
	}
	reduced, rep, err := openRecompressSource(t, data, WithLimits(models.Limits{MaxImagePixels: 100 * 100})).RenderPageReport(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if rep != (models.RenderReport{ReducedImages: 1}) {
		t.Fatalf("lowered cap: report %+v, want one reduced image and nothing skipped", rep)
	}
	if whole.Bounds() != reduced.Bounds() {
		t.Fatalf("bounds %v and %v", whole.Bounds(), reduced.Bounds())
	}
	const drawn, box = DefaultRenderDPI, 25
	if r, g, b, _ := whole.At(box/2, box/2).RGBA(); r>>8 > 240 && g>>8 > 240 && b>>8 > 240 {
		t.Fatalf("the image is not drawn at the top left: %d %d %d", r>>8, g>>8, b>>8)
	}
	worst := 0.0
	for by := range drawn / box {
		for bx := range drawn / box {
			var d [3]int
			for y := by * box; y < (by+1)*box; y++ {
				for x := bx * box; x < (bx+1)*box; x++ {
					r1, g1, b1, _ := whole.At(x, y).RGBA()
					r2, g2, b2, _ := reduced.At(x, y).RGBA()
					d[0] += int(r1>>8) - int(r2>>8)
					d[1] += int(g1>>8) - int(g2>>8)
					d[2] += int(b1>>8) - int(b2>>8)
				}
			}
			for _, v := range d {
				worst = max(worst, math.Abs(float64(v))/(box*box))
			}
		}
	}
	if worst > 1 {
		t.Errorf("a box of the reduced image is %.2f levels from the whole one", worst)
	}
}

// TestRenderPage_DrawsAJPEGPastTheImageBudgetReduced renders a
// JPEG past a lowered MaxImagePixels. A baseline one is read by rows and looks
// as it does under the default limits, counted in ReducedImages. A
// progressive one, which codes no row whole, is left out and counted in
// ImagesOverBudget.
func TestRenderPage_DrawsAJPEGPastTheImageBudgetReduced(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const side = 800
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x / 4), G: uint8(200 - y/5), B: uint8(40 + (x+y)/10), A: 255})
		}
	}
	for _, tc := range []struct {
		name       string
		components int
		space      string
		points     int
		prog       bool
		reduced    int
	}{
		{"RGB", 3, "/DeviceRGB", 48, false, 1},
		{"grey", 1, "/DeviceGray", 48, false, 1},
		{"CMYK stored inverted", 4, "/DeviceCMYK /Decode [1 0 1 0 1 0 1 0]", 48, false, 1},
		{"a pixel for a device pixel", 3, "/DeviceRGB", 384, false, 1},
		{"progressive", 3, "/DeviceRGB", 48, true, 0},
		{"another component count", 1, "/DeviceRGB", 48, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := limitsPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 400] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>",
				streamObj(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /Filter /DCTDecode /ColorSpace %s", side, side, tc.space),
					imagetest.JPEG(img, imagetest.JPEGOptions{Components: tc.components, Progressive: tc.prog})),
				streamObj("", fmt.Appendf(nil, "q %d 0 0 %d 0 0 cm /Im0 Do Q", tc.points, tc.points)),
			)
			whole, _, err := openLimited(t, data, models.Limits{}).RenderPageReport(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			got, rep, err := openLimited(t, data, models.Limits{MaxImagePixels: side * side / 4}).RenderPageReport(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			if want := (models.RenderReport{ReducedImages: tc.reduced, ImagesOverBudget: 1 - tc.reduced}); rep != want {
				t.Fatalf("report %+v, want %+v", rep, want)
			}
			if tc.reduced == 0 {
				return
			}
			b := whole.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					r1, g1, b1, _ := whole.At(x, y).RGBA()
					r2, g2, b2, _ := got.At(x, y).RGBA()
					for _, d := range []int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8)} {
						if d < -4 || d > 4 {
							t.Fatalf("pixel %d,%d is %d levels from the whole image's", x, y, d)
						}
					}
				}
			}
		})
	}
}

// TestRenderPageReport_TellsAnImageOverBudgetFromADamagedOne counts an image
// a limit leaves out of the page in ImagesOverBudget and one that does not
// decode in Skipped, so that a caller refuses a sound file its limits are too
// low for and shows a damaged one as a viewer does.
func TestRenderPageReport_TellsAnImageOverBudgetFromADamagedOne(t *testing.T) {
	t.Parallel()
	const side = 400
	progressive := imagetest.JPEG(image.NewGray(image.Rect(0, 0, side, side)), imagetest.JPEGOptions{Components: 1, Progressive: true})
	softMasked := "/Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /SMask 6 0 R"
	jpeg := fmt.Sprintf("/Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode", side, side)
	lossless := strings.Replace(jpeg, "DCTDecode", "FlateDecode", 1)
	for _, tc := range []struct {
		name, dict string
		data       []byte
		mask       []byte
		limits     models.Limits
		want       models.RenderReport
	}{
		{"within the limits", jpeg, progressive, nil, models.Limits{}, models.RenderReport{}},
		{"past the pixels", jpeg, progressive, nil, models.Limits{MaxImagePixels: 1000}, models.RenderReport{ImagesOverBudget: 1}},
		{"lossless within the limits", lossless, deflated(t, make([]byte, side*side)), nil, models.Limits{}, models.RenderReport{}},
		{"lossless past the stream bytes", lossless, deflated(t, make([]byte, side*side)), nil, models.Limits{MaxStreamBytes: side * side / 2}, models.RenderReport{ImagesOverBudget: 1}},
		{"with a mask past the pixels", softMasked, []byte{0}, progressive, models.Limits{MaxImagePixels: 1000}, models.RenderReport{ImagesOverBudget: 1}},
		{"damaged", jpeg, []byte("no JPEG"), nil, models.Limits{}, models.RenderReport{Skipped: 1}},
		{"damaged under low limits", jpeg, []byte("no JPEG"), nil, models.Limits{MaxStreamBytes: side * side / 2}, models.RenderReport{Skipped: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := limitsPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>",
				streamObj("/Type /XObject /Subtype /Image "+tc.dict, tc.data),
				streamObj("", []byte("q 50 0 0 50 0 0 cm /Im0 Do Q")),
				streamObj("/Type /XObject /Subtype /Image "+jpeg, tc.mask),
			)
			_, got, err := openLimited(t, data, tc.limits).RenderPageReport(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("report %+v, want %+v", got, tc.want)
			}
		})
	}
}
