package page

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestRenderGroup_WindowDrawsThePagePixels draws a page holding a
// transparency group under a luminosity soft mask, a shading and a stroke
// whole and as two windows of whole rows, and compares every pixel: a window
// draws the pixels of the page it covers, but for the rounding of the device
// matrix moved by its corner.
func TestRenderGroup_WindowDrawsThePagePixels(t *testing.T) {
	f := fixture{
		page: "/MediaBox [0 0 200 300] /Resources << /ExtGState << /M << /SMask << /S /Luminosity /G 5 0 R >> >> >> " +
			"/XObject << /F 6 0 R >> /Shading << /S 7 0 R >> >>",
		content: "q /M gs 0 0 1 rg 10 10 180 280 re f Q " +
			"q 0.5 0 0 0.5 20 40 cm /F Do Q " +
			"q 40 60 120 160 re W n /S sh Q " +
			"1 0 0 RG 3 w 5 295 m 195 5 l S",
		objs: []string{
			stream("/Type /XObject /Subtype /Form /BBox [0 0 200 300] /Group << /S /Transparency /CS /DeviceRGB >>",
				"0.2 g 0 0 200 300 re f 1 g 50 50 100 200 re f"),
			stream("/Type /XObject /Subtype /Form /BBox [0 0 200 300] /Group << /S /Transparency /I true >> /Resources << /ExtGState << /H << /ca 0.5 /BM /Multiply >> >> >>",
				"0 1 0 rg 0 0 200 300 re f /H gs 1 0 1 rg 100 100 200 200 re f"),
			"<< /ShadingType 2 /ColorSpace /DeviceRGB /Coords [40 60 160 220] /Function << /FunctionType 2 /Domain [0 1] /C0 [1 1 0] /C1 [0 0.5 1] /N 1 >> /Extend [true true] >>",
		},
	}
	doc, pg := open(t, f.bytes(), models.Limits{})
	ctx := context.Background()
	opts := Options{DPI: 150, Background: white, WholePixels: true}
	whole, _, err := RenderGroup(ctx, doc, pg, opts)
	if err != nil {
		t.Fatalf("RenderGroup: %v", err)
	}
	full, err := whole.Canvas(ctx)
	if err != nil {
		t.Fatalf("Canvas: %v", err)
	}
	size := whole.Group.Bounds().Size()
	if r, g, b, _ := full.At(size.X/2, size.Y/2); r == g && g == b {
		t.Fatalf("the page's centre draws grey %v: the fixture paints nothing", r)
	}
	split := 256
	worst := float32(0)
	for _, win := range []image.Rectangle{image.Rect(0, 0, size.X, split), image.Rect(0, split, size.X, size.Y)} {
		o := opts
		o.Window = win
		part, _, err := RenderGroup(ctx, doc, pg, o)
		if err != nil {
			t.Fatalf("RenderGroup %v: %v", win, err)
		}
		if got := part.Group.Bounds().Size(); got != win.Size() {
			t.Fatalf("window %v drew %v pixels", win, got)
		}
		c, err := part.Canvas(ctx)
		if err != nil {
			t.Fatalf("Canvas: %v", err)
		}
		for y := win.Min.Y; y < win.Max.Y; y++ {
			for x := win.Min.X; x < win.Max.X; x++ {
				r0, g0, b0, a0 := full.At(x, y)
				r1, g1, b1, a1 := c.At(x-win.Min.X, y-win.Min.Y)
				worst = max(worst, abs32(r0-r1), abs32(g0-g1), abs32(b0-b1), abs32(a0-a1))
			}
		}
	}
	// A rounding of the matrix moves an edge by far less than a pixel: a
	// hundredth of the range absorbs it.
	if worst > 0.01 {
		t.Errorf("windows draw the page's pixels %v apart, want at most 0.01", worst)
	}

	o := opts
	o.Window = image.Rect(0, 0, size.X+1, 10)
	if _, _, err := RenderGroup(ctx, doc, pg, o); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("a window past the page: err = %v, want ErrInvalidOptions", err)
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// TestRenderGroup_WindowReadsCoarseMasksOnThePageGrid draws a page whose
// luminosity soft mask, a gradient and sharp edges across the page, is drawn
// coarse, whole and as three windows whose edges fall inside the mask's
// squares, at the same coarse scales: every pixel, those along the windows'
// edges included, draws within 8 levels of the whole page's.
func TestRenderGroup_WindowReadsCoarseMasksOnThePageGrid(t *testing.T) {
	f := fixture{
		page:    "/MediaBox [0 0 200 300] /Resources << /ExtGState << /M << /SMask << /S /Luminosity /G 5 0 R >> >> >> >>",
		content: "q /M gs 0 0 1 rg 0 0 200 300 re f Q",
		objs: []string{
			stream("/Type /XObject /Subtype /Form /BBox [0 0 200 300] /Group << /S /Transparency /CS /DeviceRGB >> /Resources << /Shading << /S 6 0 R >> >>",
				"/S sh 0 g 20 97 160 3.3 re f 1 g 30 197.7 140 5 re f 0.5 g 0 140 200 1 re f"),
			"<< /ShadingType 2 /ColorSpace /DeviceGray /Coords [0 0 0 300] /Function << /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [1] /N 1 >> /Extend [true true] >>",
		},
	}
	doc, pg := open(t, f.bytes(), models.Limits{})
	ctx := context.Background()
	opts := Options{DPI: 150, Background: white, WholePixels: true}
	defer func(v int) { minMaskReduction = v }(minMaskReduction)
	for _, scale := range []int{2, 3, 5, 7, 16} {
		minMaskReduction = scale
		whole, report, err := RenderGroup(ctx, doc, pg, opts)
		if err != nil {
			t.Fatalf("scale %d: RenderGroup: %v", scale, err)
		}
		if report.CoarseMasks != 1 {
			t.Fatalf("scale %d: whole page drew %d coarse masks, want 1", scale, report.CoarseMasks)
		}
		full, err := whole.Canvas(ctx)
		if err != nil {
			t.Fatalf("Canvas: %v", err)
		}
		size := whole.Group.Bounds().Size()
		if top, _, _, _ := full.At(size.X/2, 2); top > 0.9 {
			t.Fatalf("scale %d: the mask lets the top through (red %v): the fixture masks nothing", scale, top)
		}
		if _, _, bottom, _ := full.At(size.X/2, size.Y-2); bottom < 0.9 {
			t.Fatalf("scale %d: the mask hides the bottom (blue %v): the fixture paints nothing", scale, bottom)
		}
		rows := (size.Y + 2) / 3
		worst := float32(0)
		for y0 := 0; y0 < size.Y; y0 += rows {
			o := opts
			o.Window = image.Rect(0, y0, size.X, min(size.Y, y0+rows))
			part, report, err := RenderGroup(ctx, doc, pg, o)
			if err != nil {
				t.Fatalf("scale %d: RenderGroup %v: %v", scale, o.Window, err)
			}
			if report.CoarseMasks != 1 {
				t.Fatalf("scale %d: window %v drew %d coarse masks, want 1", scale, o.Window, report.CoarseMasks)
			}
			c, err := part.Canvas(ctx)
			if err != nil {
				t.Fatalf("Canvas: %v", err)
			}
			for y := o.Window.Min.Y; y < o.Window.Max.Y; y++ {
				for x := range size.X {
					r0, g0, b0, _ := full.At(x, y)
					r1, g1, b1, _ := c.At(x, y-y0)
					if d := max(abs32(r0-r1), abs32(g0-g1), abs32(b0-b1)); d > worst {
						worst = d
						if d > 8.0/255 {
							t.Errorf("scale %d: pixel (%d, %d), %d rows from its window's top, draws %v levels apart", scale, x, y, y-y0, d*255)
						}
					}
				}
			}
		}
		t.Logf("scale %d: worst %.2f levels", scale, worst*255)
	}
}

// TestRenderGroup_WindowSamplesImagesOnThePageGrid draws an image whose
// sample rows meet on pixel centres of the page, whole and as three windows:
// which sample a pixel reads is decided on the page's grid, so no row of a
// window reads the sample next to the whole page's, as it did when the
// window's own matrix rounded the boundary the other way.
func TestRenderGroup_WindowSamplesImagesOnThePageGrid(t *testing.T) {
	f := fixture{
		page:    "/MediaBox [0 0 200 300] /Resources << /XObject << /I 5 0 R >> >>",
		content: "q 200 0 0 294.56 0 4.44 cm /I Do Q",
		objs:    []string{stream("/Type /XObject /Subtype /Image /Width 1 /Height 7 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x00\xff\x00\xff\x00\xff\x00")},
	}
	doc, pg := open(t, f.bytes(), models.Limits{})
	ctx := context.Background()
	opts := Options{DPI: 300, Background: white, WholePixels: true}
	whole, _, err := RenderGroup(ctx, doc, pg, opts)
	if err != nil {
		t.Fatalf("RenderGroup: %v", err)
	}
	full, err := whole.Canvas(ctx)
	if err != nil {
		t.Fatalf("Canvas: %v", err)
	}
	size := whole.Group.Bounds().Size()
	cuts := []int{0, size.Y / 3, 2 * size.Y / 3, size.Y}
	for i := range 3 {
		o := opts
		o.Window = image.Rect(0, cuts[i], size.X, cuts[i+1])
		part, _, err := RenderGroup(ctx, doc, pg, o)
		if err != nil {
			t.Fatalf("RenderGroup %v: %v", o.Window, err)
		}
		c, err := part.Canvas(ctx)
		if err != nil {
			t.Fatalf("Canvas: %v", err)
		}
		for y := o.Window.Min.Y; y < o.Window.Max.Y; y++ {
			r0, _, _, _ := full.At(size.X/2, y)
			r1, _, _, _ := c.At(size.X/2, y-cuts[i])
			if r0 != r1 {
				t.Errorf("row %d of window %v draws %v, the whole page %v", y, o.Window, r1, r0)
			}
		}
	}
}
