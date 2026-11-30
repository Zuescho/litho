package page

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// tilePattern writes a tiling pattern stream with extra dictionary entries.
func tilePattern(dict, data string) string {
	return stream("/PatternType 1 /TilingType 1 "+dict, data)
}

// patternPopplerFixtures join popplerFixtures: tiling patterns of both paint
// types, negative steps, nesting, a stroke, a pattern in a form, and an image
// mask painted with a pattern.
var patternPopplerFixtures = map[string]fixture{
	"tiling_coloured": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 50 re f /Pattern CS /P SCN 8 w 10 70 m 90 90 l S",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>",
			"1 0 0 rg 0 0 5 5 re f 0 0 1 rg 5 5 5 5 re f")},
	},
	"tiling_uncoloured": {
		page:    "/Resources << /Pattern << /P 5 0 R >> /ColorSpace << /CS0 [/Pattern /DeviceRGB] >> >>",
		content: "/CS0 cs 0 0 1 /P scn 0 0 50 100 re f 1 0 0 /P scn 50 0 50 100 re f",
		objs: []string{tilePattern("/PaintType 2 /BBox [0 0 8 8] /XStep 8 /YStep 8 /Resources << >>",
			"0 1 0 rg 1 1 m 7 1 l 4 7 l h f")},
	},
	"tiling_negative": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 5 5 90 90 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 12 6] /XStep -15 /YStep -9 /Matrix [1 0 0 1 3 2] /Resources << >>",
			"0 0.5 0 rg 0 0 12 6 re f")},
	},

	"tiling_nested": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{
			tilePattern("/PaintType 1 /BBox [0 0 40 40] /XStep 50 /YStep 50 /Resources << /Pattern << /Q 6 0 R >> >>",
				"/Pattern cs /Q scn 0 0 40 40 re f"),
			tilePattern("/PaintType 1 /BBox [0 0 4 4] /XStep 4 /YStep 4 /Resources << >>", "1 0 0 rg 0 0 2 2 re f"),
		},
	},
	"tiling_form": {
		page:    "/Resources << /XObject << /Fm 5 0 R >> >>",
		content: "q 1 0 0 1 10 10 cm /Fm Do Q",
		objs: []string{
			stream("/Type /XObject /Subtype /Form /BBox [0 0 40 40] /Matrix [2 0 0 2 0 0] /Resources << /Pattern << /P 6 0 R >> >>",
				"/Pattern cs /P scn 0 0 40 40 re f"),
			tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>", "0 0 1 rg 0 0 5 5 re f"),
		},
	},
	"tiling_imagemask": {
		page:    "/Resources << /Pattern << /P 5 0 R >> /XObject << /Mk 6 0 R >> >>",
		content: "/Pattern cs /P scn q 80 0 0 80 10 10 cm /Mk Do Q",
		objs: []string{
			tilePattern("/PaintType 1 /BBox [0 0 6 6] /XStep 6 /YStep 6 /Resources << >>", "1 0 0 rg 0 0 3 6 re f 0 0 1 rg 3 0 3 6 re f"),
			stream("/Type /XObject /Subtype /Image /Width 8 /Height 8 /ImageMask true", "\x0f\x0f\x0f\x0f\xf0\xf0\xf0\xf0"),
		},
	},
}

// latticeFixtures are drawn by litho alone: poppler 26.09.0 tiles a turned
// lattice with periods rounded to whole pixels (11.5 pixels apart draw 12
// apart) and a fractional step without scaling the cell (a 7.5 by 7.5 cell
// leaves a seam every 8 pixels), where these tests pin the exact spacing,
// the scaled cell of /TilingType 1 and the true-size cell of /TilingType 2
// [renderer.tilingFill] draws.
var latticeFixtures = map[string]fixture{
	"tiling_rotated": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Matrix [0.866 0.5 -0.5 0.866 50 50] /Resources << >>",
			"0 0 1 rg 0 0 5 10 re f")},
	},
	"tiling_fractional": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 7.5 7.5] /XStep 7.5 /YStep 7.5 /Resources << >>",
			"0 g 0 0 3 7.5 re f")},
	},
	"tiling_fractional_undistorted": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{stream("/PatternType 1 /TilingType 2 /PaintType 1 /BBox [0 0 7.5 7.5] /XStep 7.5 /YStep 7.5 /Resources << >>",
			"0 g 0 0 3 7.5 re f")},
	},
}

func init() {
	maps.Copy(popplerFixtures, patternPopplerFixtures)
}

func TestTilingColoured(t *testing.T) {
	t.Parallel()
	img, report := draw(t, patternPopplerFixtures["tiling_coloured"])
	if len(report.Unsupported) != 0 {
		t.Errorf("report %v, want nothing left out", report.Unsupported)
	}
	// User (2, 2) is device (2, 97); (7, 7) is (7, 92).
	expect(t, img, 8, map[[2]int]rgb{
		{2, 97}: red, {7, 92}: blue, {7, 97}: paper, {12, 97}: red, {47, 52}: blue, {50, 40}: paper,
	})
}

func TestTilingUncoloured(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, patternPopplerFixtures["tiling_uncoloured"])
	// The cell's own green is ignored (ISO 32000-1, 8.7.3.3): each half
	// paints the colour scn gave.
	expect(t, img, 8, map[[2]int]rgb{{4, 96}: blue, {52, 96}: red, {1, 92}: paper})
}

func TestTilingNegativeSteps(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, patternPopplerFixtures["tiling_negative"])
	green := rgb{0, 128, 0}
	// Cells sit at x = 3 + 15i, y = 2 + 9j, each 12 by 6.
	expect(t, img, 8, map[[2]int]rgb{
		{10, 93}: green, {16, 93}: paper, {20, 93}: green, {10, 91}: paper, {10, 87}: green,
	})
}

func TestTilingRotated(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, latticeFixtures["tiling_rotated"])
	// Pattern x = 0.866 (ux - 50) + 0.5 (uy - 50) for user (ux, uy): blue
	// where it lies in [0, 5] modulo 10.
	checked := 0
	for y := 0; y < 100; y += 3 {
		for x := 0; x < 100; x += 3 {
			ux, uy := float64(x)+0.5, 100-float64(y)-0.5
			px := math.Mod(0.866*(ux-50)+0.5*(uy-50), 10)
			if px < 0 {
				px += 10
			}
			switch {
			case px > 1 && px < 4:
				expect(t, img, 8, map[[2]int]rgb{{x, y}: blue})
			case px > 6 && px < 9:
				expect(t, img, 8, map[[2]int]rgb{{x, y}: paper})
			default:
				continue
			}
			checked++
		}
	}
	if checked < 500 {
		t.Fatalf("checked %d pixels", checked)
	}
}

func TestTilingFractionalStep(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, latticeFixtures["tiling_fractional"])
	// A step of 7.5 pixels rounds to 8, the bar of 3 scaled to 3.2 (Table
	// 75, /TilingType 1: constant spacing).
	want := map[[2]int]rgb{}
	for i := range 12 {
		want[[2]int{8*i + 1, 50}] = black
		want[[2]int{8*i + 2, 3}] = black
		want[[2]int{8*i + 5, 50}] = paper
	}
	expect(t, img, 8, want)
}

// TestTilingCellUnadjusted pins that a tiling cell paints without stroke
// adjustment, from the initial /SA false, where the page's own hairline
// snaps to one row: sharednested_2b strokes a 5 by 5 square in a 10 by 10
// cell at the default width of one pixel, which poppler 26.09.0 and PDFium
// draw at half strength across two rows, its bottom edge on the cell's /BBox
// clipped to the half inside.
func TestTilingCellUnadjusted(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "q /Pattern cs /P scn 0 0 100 100 re f Q 0 G 20 50 m 80 50 l S",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>",
			"0 G 0 0 5 5 re S 0 g 7.25 7.25 0.5 0.5 re f")},
	})
	grey, faint := rgb{128, 128, 128}, rgb{191, 191, 191}
	// The cell at the origin spans device rows 90 to 99. Its square's top
	// edge (user y 5, device 95) covers half of rows 94 and 95, its bottom
	// edge (device 100) and left edge (device x 0) the half of row 99 and
	// column 0 inside the /BBox, and the quarter-pixel square a quarter of
	// pixel (7, 92).
	expect(t, img, 8, map[[2]int]rgb{
		{2, 94}: grey, {2, 95}: grey, {2, 99}: grey, {0, 97}: grey, {2, 97}: paper, {7, 92}: faint,
	})
	// The page's hairline at device y 50 snaps to one solid row.
	if a, b := at(t, img, 50, 49), at(t, img, 50, 50); !close8(a, black, 8) && !close8(b, black, 8) {
		t.Errorf("page hairline rows 49, 50 = %v, %v, want one black", a, b)
	}
}

func TestTilingNested(t *testing.T) {
	t.Parallel()
	img, report := draw(t, patternPopplerFixtures["tiling_nested"])
	if report.Unsupported[Skipped] != 0 {
		t.Errorf("report %v, want no skip", report.Unsupported)
	}
	expect(t, img, 8, map[[2]int]rgb{{1, 98}: red, {3, 98}: paper, {45, 98}: paper, {51, 98}: red})
}

func TestTilingInForm(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, patternPopplerFixtures["tiling_form"])
	// The pattern maps into the form's space (ISO 32000-1, 8.7.2), scaled
	// by its /Matrix: cells of 20 device pixels from (10, 10).
	expect(t, img, 8, map[[2]int]rgb{{15, 85}: blue, {25, 85}: paper, {35, 85}: blue, {15, 75}: paper})
}

func TestTilingImageMask(t *testing.T) {
	t.Parallel()
	img, report := draw(t, patternPopplerFixtures["tiling_imagemask"])
	if len(report.Unsupported) != 0 {
		t.Errorf("report %v, want nothing left out", report.Unsupported)
	}
	// The mask's top half paints its left columns (sample 0 paints), the
	// pattern showing through: stripes of 3 units from x = 0.
	expect(t, img, 8, map[[2]int]rgb{{14, 15}: red, {16, 15}: blue, {70, 15}: paper, {80, 80}: red})
}

func TestTilingSelfReference(t *testing.T) {
	t.Parallel()
	_, report := draw(t, fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << /Pattern << /P 5 0 R >> >>",
			"/Pattern cs /P scn 0 0 10 10 re f")},
	})
	if report.Unsupported[Skipped] == 0 {
		t.Errorf("report %v, want the self-reference skipped", report.Unsupported)
	}
}

func TestTilingCellCap(t *testing.T) {
	t.Parallel()
	// A cell a thousand times its step overlaps a million cells of a tile:
	// past maxPatternCells it is skipped, not drawn.
	_, report := draw(t, fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs:    []string{tilePattern("/PaintType 1 /BBox [0 0 100 100] /XStep 0.1 /YStep 0.1 /Resources << >>", "0 g 0 0 1 1 re f")},
	})
	if report.Unsupported[Skipped] != 1 {
		t.Errorf("report %v, want one skip", report.Unsupported)
	}
}

func TestTilingBadPatterns(t *testing.T) {
	t.Parallel()
	for name, dict := range map[string]string{
		"zero step":   "/PaintType 1 /BBox [0 0 10 10] /XStep 0 /YStep 10",
		"paint type":  "/PaintType 3 /BBox [0 0 10 10] /XStep 10 /YStep 10",
		"no bbox":     "/PaintType 1 /XStep 10 /YStep 10",
		"uncoloured":  "/PaintType 2 /BBox [0 0 10 10] /XStep 10 /YStep 10",
		"nan matrix":  "/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Matrix [0 0 0 0 0 0]",
		"short array": "/PaintType 1 /BBox [0 0 10] /XStep 10 /YStep 10",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img, _ := draw(t, fixture{
				page:    "/Resources << /Pattern << /P 5 0 R >> >>",
				content: "/Pattern cs /P scn 0 0 100 100 re f",
				objs:    []string{tilePattern(dict, "0 g 0 0 10 10 re f")},
			})
			expect(t, img, 0, map[[2]int]rgb{{50, 50}: paper})
		})
	}
}

func BenchmarkTilingFill(b *testing.B) {
	data := patternPopplerFixtures["tiling_coloured"].bytes()
	doc, pg := open(b, data, models.Limits{})
	for b.Loop() {
		if _, _, err := Render(context.Background(), doc, pg, Options{DPI: 300}); err != nil {
			b.Fatal(err)
		}
	}
}

// TestTilingFractionalOriginHasNoSeams pins that cells which fill their
// /BBox meet without a seam when the pattern's origin falls between device
// pixels: the tile is laid on whole pixels, as its period is, so no two
// cells share an edge pixel each covers in part. poppler 26.09.0 draws
// such a pattern seamless; a seam lets the paper show through every cell
// edge.
func TestTilingFractionalOriginHasNoSeams(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Matrix [1 0 0 1 0.4 0.3] /Resources << >>",
			"0 0 1 rg 0 0 10 10 re f")},
	})
	want := map[[2]int]rgb{}
	for i := 1; i < 9; i++ {
		want[[2]int{10 * i, 50}] = blue
		want[[2]int{50, 10 * i}] = blue
		want[[2]int{10*i + 1, 10*i - 1}] = blue
	}
	expect(t, img, 8, want)
}

// TestTilingCellStartsAtDefaultTransparency fills a purple square with a
// green pattern under /BM /Multiply and /ca 0.5. ISO 32000-1, 11.6.7
// encloses the pattern definition in an implicit transparency group whose
// "parameters related to transparency (blend mode, soft mask, and alpha
// constant) shall be initialized to their standard default values", and
// the state in force at the fill composites the cell's result. A cell that
// sets /BM /Normal and full alpha at its head therefore draws what one
// that sets nothing draws, with one cell over the fill and with many: the
// green multiplied over the purple, at half opacity.
func TestTilingCellStartsAtDefaultTransparency(t *testing.T) {
	t.Parallel()
	fill := func(cell float64, reset bool) fixture {
		data := fmt.Sprintf("0 1 0 rg 0 0 %g %g re f", cell, cell)
		res := "<< >>"
		if reset {
			data = "/GN gs " + data
			res = "<< /ExtGState << /GN << /Type /ExtGState /BM /Normal /ca 1 /CA 1 >> >> >>"
		}
		return fixture{
			page:    "/Resources << /Pattern << /P 5 0 R >> /ExtGState << /GM << /Type /ExtGState /BM /Multiply /ca 0.5 >> >> >>",
			content: "0.5 0.2 0.9 rg 0 0 100 100 re f /GM gs /Pattern cs /P scn 0 0 100 100 re f",
			objs:    []string{tilePattern(fmt.Sprintf("/PaintType 1 /BBox [0 0 %g %g] /XStep %g /YStep %g /Resources %s", cell, cell, cell, cell, res), data)},
		}
	}
	// Purple (128, 51, 230) times green, half over purple: (64, 51, 115).
	want := rgb{64, 51, 115}
	for _, cell := range []float64{200, 10} {
		plain, _ := draw(t, fill(cell, false))
		reset, _ := draw(t, fill(cell, true))
		expect(t, plain, 2, map[[2]int]rgb{{50, 50}: want})
		if !bytes.Equal(plain.Pix, reset.Pix) {
			t.Errorf("cell of %g: the written reset changes the drawing", cell)
		}
	}
}

// TestTilingNoDistortion pins /TilingType 2 (ISO 32000-1, 8.7.3.1, Table
// 75: no distortion, the spacing varying by up to one device pixel): a step
// of 7.5 pixels keeps its bar of 3 pixels, each cell at round(7.5 i), 7 or 8
// pixels after the one before, where type 1 scales the bar to 3.2 on a
// constant 8.
func TestTilingNoDistortion(t *testing.T) {
	t.Parallel()
	img, report := draw(t, latticeFixtures["tiling_fractional_undistorted"])
	if len(report.Unsupported) != 0 {
		t.Errorf("report %v, want nothing left out", report.Unsupported)
	}
	want := map[[2]int]rgb{}
	for i := range 13 {
		x := int(math.Round(7.5 * float64(i)))
		want[[2]int{x, 50}] = black
		want[[2]int{x + 2, 50}] = black
		want[[2]int{x + 3, 50}] = paper
		want[[2]int{x + 6, 50}] = paper
	}
	expect(t, img, 0, want)
}

// undistorted returns f with its first object, a tiling pattern, of
// /TilingType 2.
func undistorted(f fixture) fixture {
	f.objs = slices.Clone(f.objs)
	f.objs[0] = strings.Replace(f.objs[0], "/TilingType 1", "/TilingType 2", 1)
	return f
}

// TestTilingNoDistortionOnWholePixels pins that /TilingType 2 draws what
// type 1 draws, byte for byte, where the steps are whole device pixels and
// the origin lies on a pixel corner: no cell moves and none is scaled. The
// cells of the overlapping pattern, a /BBox twice its step, composite over
// one another in the order a tile draws them.
func TestTilingNoDistortionOnWholePixels(t *testing.T) {
	t.Parallel()
	for name, f := range map[string]fixture{
		"coloured": patternPopplerFixtures["tiling_coloured"],
		"negative": patternPopplerFixtures["tiling_negative"],
		"overlap": {
			page:    "/Resources << /Pattern << /P 5 0 R >> >>",
			content: "/Pattern cs /P scn 0 0 100 100 re f",
			objs: []string{tilePattern("/PaintType 1 /BBox [0 0 20 20] /XStep 10 /YStep 10 /Resources << >>",
				"1 0 0 rg 0 0 14 6 re f 0 0 1 rg 4 2 6 16 re f")},
		},
		"quarter turn": {
			page:    "/Resources << /Pattern << /P 5 0 R >> >>",
			content: "/Pattern cs /P scn 0 0 100 100 re f",
			objs: []string{tilePattern("/PaintType 1 /BBox [0 0 12 6] /XStep 12 /YStep 9 /Matrix [0 1 -1 0 50 0] /Resources << >>",
				"1 0 0 rg 0 0 8 6 re f 0 0 1 rg 8 0 6 6 re f")},
		},
		"uncoloured": patternPopplerFixtures["tiling_uncoloured"],
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			one, _ := draw(t, f)
			two, report := draw(t, undistorted(f))
			if len(report.Unsupported) != 0 {
				t.Errorf("report %v, want nothing left out", report.Unsupported)
			}
			if !bytes.Equal(one.Pix, two.Pix) {
				t.Error("type 2 draws apart from type 1 on whole pixels")
			}
		})
	}
}

// TestTilingNoDistortionCaps attacks /TilingType 2: what its cell lattice
// cannot draw within maxCellOverlap or maxLatticeOrigin draws as type 1,
// byte for byte; a step of about a pixel lays a million cells over a page
// from one drawing of the cell, under maxPatternCells; a cell larger than the page is drawn
// in place; a singular matrix paints nothing.
func TestTilingNoDistortionCaps(t *testing.T) {
	t.Parallel()
	page := "/Resources << /Pattern << /P 5 0 R >> >>"
	fill := "/Pattern cs /P scn 0 0 100 100 re f"
	asType1 := map[string]fixture{
		"step under a pixel":   {page: page, content: fill, objs: []string{tilePattern("/PaintType 1 /BBox [0 0 0.75 0.75] /XStep 0.75 /YStep 0.75 /Resources << >>", "0 g 0 0 0.25 0.75 re f")}},
		"overlap past the cap": {page: page, content: fill, objs: []string{tilePattern("/PaintType 1 /BBox [0 0 50 50] /XStep 5.5 /YStep 5.5 /Resources << >>", "0 g 0 0 1 1 re f")}},
		"far origin":           {page: page, content: fill, objs: []string{tilePattern("/PaintType 1 /BBox [0 0 7.5 7.5] /XStep 7.5 /YStep 7.5 /Matrix [1 0 0 1 1000000000.25 0] /Resources << >>", "0 g 0 0 3 7.5 re f")}},
	}
	for name, f := range asType1 {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			one, _ := draw(t, f)
			two, _ := draw(t, undistorted(f))
			if !bytes.Equal(one.Pix, two.Pix) {
				t.Error("type 2 past its caps draws apart from type 1")
			}
		})
	}
	t.Run("cells by the million", func(t *testing.T) {
		t.Parallel()
		f := undistorted(fixture{
			page:    "/MediaBox [0 0 1200 1000] " + page,
			content: "/Pattern cs /P scn 0 0 1200 1000 re f",
			objs:    []string{tilePattern("/PaintType 1 /BBox [0 0 1.2 1] /XStep 1.2 /YStep 1 /Resources << >>", "0 g 0 0 0.6 1 re f")},
		})
		img, report := draw(t, f)
		if len(report.Unsupported) != 0 {
			t.Errorf("report %v, want nothing left out", report.Unsupported)
		}
		// Cell 5 sits at round(6) = 6, cell 7 at round(8.4) = 8: each
		// paints the first 0.6 of its pixel, a 60 % grey.
		grey := rgb{102, 102, 102}
		expect(t, img, 2, map[[2]int]rgb{{6, 150}: grey, {8, 150}: grey, {7, 150}: grey, {1199, 999}: grey})
	})
	t.Run("cell larger than the page", func(t *testing.T) {
		t.Parallel()
		img, _ := draw(t, undistorted(fixture{
			page: page, content: fill,
			objs: []string{tilePattern("/PaintType 1 /BBox [0 0 300 300] /XStep 300 /YStep 300 /Matrix [1 0 0 1 10.4 0] /Resources << >>", "0 g 0 0 5 300 re f")},
		}))
		// The origin at 10.4 rounds to 10: the bar covers columns 10 to 14
		// whole.
		expect(t, img, 0, map[[2]int]rgb{{9, 50}: paper, {10, 50}: black, {14, 50}: black, {15, 50}: paper})
	})
	t.Run("singular matrix", func(t *testing.T) {
		t.Parallel()
		img, _ := draw(t, undistorted(fixture{
			page: page, content: fill,
			objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Matrix [1 2 2 4 0 0] /Resources << >>", "0 g 0 0 10 10 re f")},
		}))
		expect(t, img, 0, map[[2]int]rgb{{50, 50}: paper})
	})
}

// TestCellPlacesBound pins the bound [renderer.cellSource] checks against
// maxCellOverlap: on any line, no more than floor((extent + 1) / |step|) + 1
// cells of extent pixels, laid at round(o + k step), cover a pixel.
func TestCellPlacesBound(t *testing.T) {
	t.Parallel()
	r := &renderer{budget: 1 << 30, offscreen: &offscreen{}}
	for _, step := range []float64{1, 1.2, 1.5, 1.9, 2.5, 7.5, -1, -3.3, -7.5} {
		for extent := 1; extent <= 12; extent++ {
			for _, o := range []float64{0, 0.5, -0.5, 0.25, 3.7, -12.49} {
				per := int(math.Floor(float64(extent+1)/math.Abs(step))) + 1
				places, release, err := r.places(-20, 60, o, step, -1, extent, per)
				if err != nil {
					t.Fatal(err)
				}
				for k := range 60 {
					if n := len(places.line(k)); n > per {
						t.Errorf("step %g extent %d origin %g: line %d under %d cells, bound %d", step, extent, o, k, n, per)
					}
				}
				release()
			}
		}
	}
}
