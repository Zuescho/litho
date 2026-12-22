package page

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestShadingPatternCostsItsPixels fills small squares through a shading
// pattern (ISO 32000-1, 8.7.4.2) on a large page: each allocates for its own
// pixels, not a coverage of the page. Not parallel: it reads the process's
// allocation count.
func TestShadingPatternCostsItsPixels(t *testing.T) {
	f := fixture{
		page:    "/MediaBox [0 0 1000 1000] /Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn " + strings.Repeat("500 500 8 8 re f ", 50),
		objs: []string{"<< /PatternType 2 /Shading << /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 1000 0] " +
			"/Function << /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [1 0 0] /N 1 >> >> >>"},
	}
	doc, pg := open(t, f.bytes(), models.Limits{})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	c, _, err := Render(context.Background(), doc, pg, f.options())
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, c.Image(), 0, map[[2]int]rgb{{503, 495}: red, {510, 495}: paper})
	// The page's own rasters take 16 and 4 MB; a coverage of the page for
	// each square, 200 MB more.
	if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
		t.Errorf("50 squares of 8 x 8 pixels allocated %d MB", n>>20)
	}
}
