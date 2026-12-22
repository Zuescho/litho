package page

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// patternMaskFixture paints an 8 x 8 checkered image mask over 31 x 29 units
// of the page through the pattern in objs[0], under a clip that is no
// rectangle.
func patternMaskFixture(pattern string) fixture {
	return fixture{
		page: "/Resources << /Pattern << /P 5 0 R >> /XObject << /M 6 0 R >> >>",
		content: "0 0 m 100 0 l 100 60 l 0 70 l W n /Pattern cs /P scn " +
			"q 28 4 -4 28 40.3 40.6 cm /M Do Q",
		objs: []string{pattern, stream("/Type /XObject /Subtype /Image /Width 8 /Height 8 /ImageMask true", "\x0f\x0f\x0f\x0f\xf0\xf0\xf0\xf0")},
	}
}

// TestPatternStencilCostsItsPixels paints an image mask through a pattern
// (ISO 32000-1, 8.9.6.2) under a render pixel budget that leaves, beside the
// page, room for rasters of the mask's own size and not for another of the
// page: the mask is painted, with the pixels an ample budget gives.
func TestPatternStencilCostsItsPixels(t *testing.T) {
	t.Parallel()
	f := patternMaskFixture(tilePattern("/PaintType 1 /BBox [0 0 100 100] /XStep 100 /YStep 100 /Resources << >>",
		"1 0 0 rg 0 0 100 55 re f 0 0 1 rg 0 55 100 45 re f"))
	want, report := draw(t, f)
	if len(report.Unsupported) != 0 {
		t.Fatalf("report %v, want nothing left out", report.Unsupported)
	}
	expect(t, want, 0, map[[2]int]rgb{{45, 35}: blue, {62, 53}: red, {45, 55}: paper, {62, 35}: paper})

	doc, pg := open(t, f.bytes(), models.Limits{MaxRenderPixels: 10_500})
	c, _, err := Render(context.Background(), doc, pg, f.options())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.Image().Pix, want.Pix) {
		t.Error("the page differs from its rendering under the default budget")
	}
}
