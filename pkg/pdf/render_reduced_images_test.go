package pdf

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"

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
