package pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// glyphSide is the side, in pixels, of the images the Type 3 glyphs of
// [glyphImagePDF] draw.
const glyphSide = 40

// discLevels is a soft mask of [glyphSide] pixels a side: a disc of level in,
// its edge smoothed over a pixel, on a clear ground.
func discLevels(in float64) []byte {
	out := make([]byte, 0, glyphSide*glyphSide)
	for y := range glyphSide {
		for x := range glyphSide {
			d := math.Hypot(float64(x)+0.5-glyphSide/2, float64(y)+0.5-glyphSide/2)
			out = append(out, byte(in*min(max(15.5-d, 0), 1)))
		}
	}
	return out
}

// discSamples returns the samples of an image that is colour where mask is
// not clear and zero elsewhere, as emoji are stored, on which a dropped soft
// mask shows a box.
func discSamples(mask []byte, colour ...byte) string {
	var b strings.Builder
	for _, a := range mask {
		for _, c := range colour {
			if a == 0 {
				c = 0
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}

// glyphImage is an image of [glyphImagePDF]: the entries of its dictionary
// beside its size, its samples, and those of its soft mask.
type glyphImage struct {
	entries, samples  string
	matte, softSample string
}

// glyphImagePDF is a page of 200 points a side for each content of pages. Each
// names the Type 3 font /T3, whose glyphs a and b, 1 em a side, draw the images
// first and second, and the image /Im, which is first. The two images share
// one soft mask, that of first.
func glyphImagePDF(first, second glyphImage, pages ...string) []byte {
	img := func(g glyphImage) string {
		return colorStream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /SMask 7 0 R %s", glyphSide, glyphSide, g.entries), g.samples)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] " +
			"/CharProcs << /a 4 0 R /b 5 0 R >> /Encoding << /Type /Encoding /Differences [97 /a /b] >> /FirstChar 97 /LastChar 98 /Widths [1000 1000] " +
			"/Resources << /XObject << /A 6 0 R /B 8 0 R >> >> /ToUnicode 9 0 R >>",
		colorStream("", "1000 0 d0 q 1000 0 0 1000 0 0 cm /A Do Q"),
		colorStream("", "1000 0 d0 q 1000 0 0 1000 0 0 cm /B Do Q"),
		img(first),
		colorStream(fmt.Sprintf("/Type /XObject /Subtype /Image /ColorSpace /DeviceGray /BitsPerComponent 8 /Width %d /Height %d %s", glyphSide, glyphSide, first.matte), first.softSample),
		img(second),
		colorStream("", "/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CMapName /X def /CMapType 2 def\n"+
			"1 begincodespacerange <00> <FF> endcodespacerange 2 beginbfchar <61> <D83DDE00> <62> <D83DDE80> endbfchar\n"+
			"endcmap CMapName currentdict /CMap defineresource pop end end"),
	}
	var kids strings.Builder
	for _, c := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", len(objs)+1)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents %d 0 R "+
				"/Resources << /Font << /T3 3 0 R >> /XObject << /Im 6 0 R >> >> >>", len(objs)+2),
			colorStream("", c))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), len(pages))
	return colorFixturePDF(objs)
}

const (
	glyphsOnBlue  = "0 0 1 rg 0 0 200 200 re f BT /T3 80 Tf 10 60 Td (ab) Tj ET"
	glyphsOnPaper = "BT /T3 80 Tf 10 60 Td (ab) Tj ET"
)

// rgbGlyph is a yellow disc of opacity level in.
func rgbGlyph(in float64) glyphImage {
	mask := discLevels(in)
	return glyphImage{entries: "/ColorSpace /DeviceRGB /BitsPerComponent 8", samples: discSamples(mask, 250, 200, 20), softSample: string(mask)}
}

// left64 counts the violations of ISO 19005-1, 6.4 a report leaves.
func left64(r *models.RemediationReport) int {
	n := 0
	for _, v := range r.ResidualViolations() {
		if v.Clause == "6.4" {
			n++
		}
	}
	return n
}

// levelsAt returns the 8-bit colour of img at (x, y) points from the lower
// left corner of a page of 200 points, img drawn at 144 dpi.
func levelsAt(img image.Image, x, y int) [3]int {
	r, g, b, _ := img.At(2*x, 400-2*y).RGBA()
	return [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
}

// TestRemediatePDFA1MasksTheSilhouettesOfGlyphImages pins what becomes of an
// image with a soft mask a Type 3 glyph draws, a colour emoji, at PDF/A-1,
// which forbids soft masks (ISO 19005-1, 6.4): when the mask is a silhouette
// the image takes an explicit mask of its shape, in both modes, so the file
// conforms, the glyphs draw as before over a colour, with no box around them,
// and they stay the text they were. It holds for the samples of each colour
// space, depth and /Decode, and for samples preblended with a /Matte.
func TestRemediatePDFA1MasksTheSilhouettesOfGlyphImages(t *testing.T) {
	t.Parallel()
	takeHeavySlot(t)
	mask := discLevels(255)
	with := func(entries, samples string) glyphImage {
		return glyphImage{entries: entries, samples: samples, softSample: string(mask)}
	}
	packed := make([]byte, 0, len(mask)/2)
	for i := 0; i < len(mask); i += 2 {
		packed = append(packed, min(mask[i], 1)<<4|min(mask[i+1], 1))
	}
	matted := rgbGlyph(255)
	matted.matte = "/Matte [0 0 0]"
	pre := []byte(matted.samples)
	for i, a := range mask {
		for k := range 3 {
			pre[3*i+k] = byte(int(pre[3*i+k]) * int(a) / 255)
		}
	}
	matted.samples = string(pre)
	deep := discSamples(mask, 250, 0, 200, 0, 20, 0)
	inverted := []byte(discSamples(mask, 250, 200, 20))
	for i := range inverted {
		inverted[i] = 255 - inverted[i]
	}
	for name, img := range map[string]glyphImage{
		"RGB":             rgbGlyph(255),
		"RGB, decoded":    with("/ColorSpace /DeviceRGB /BitsPerComponent 8 /Decode [1 0 1 0 1 0]", string(inverted)),
		"RGB, 16 bits":    with("/ColorSpace /DeviceRGB /BitsPerComponent 16", deep),
		"RGB, matted":     matted,
		"gray":            with("/ColorSpace /DeviceGray /BitsPerComponent 8", discSamples(mask, 220)),
		"CMYK":            with("/ColorSpace /DeviceCMYK /BitsPerComponent 8", discSamples(mask, 0, 40, 240, 0)),
		"Indexed":         with("/ColorSpace [/Indexed /DeviceRGB 1 <000000FAC814>] /BitsPerComponent 8", discSamples(mask, 1)),
		"Indexed, 4 bits": with("/ColorSpace [/Indexed /DeviceRGB 1 <000000FAC814>] /BitsPerComponent 4", string(packed)),
	} {
		in := glyphImagePDF(img, rgbGlyph(255), glyphsOnBlue)
		if name == "RGB, matted" {
			in = glyphImagePDF(img, img, glyphsOnBlue)
		}
		before := renderRGBA(t, openColorPDF(t, in), 144)
		for mode, opts := range map[string][]RemediateOption{"default": nil, "aggressive": {WithAggressiveFixes()}} {
			out, report := remediateA1bUnder(t, in, models.Limits{}, opts...)
			if !slices.Contains(report.Fixed, "replaced the soft mask of 2 image(s) of Type 3 glyphs by an explicit mask of the same shape") || left64(report) > 0 {
				t.Errorf("%s, %s: report %q, residual %v", name, mode, report.Fixed, report.Residual)
			}
			r := openColorPDF(t, out)
			after := renderRGBA(t, r, 144)
			// The disc draws at 4 pixels a sample: its edge alone moves.
			if d := pixelsApart(before, after, 16); d > 0.02 {
				t.Errorf("%s, %s: %.2f%% of the pixels differ from the source", name, mode, 100*d)
			}
			if got := levelsAt(after, 13, 63); got != levelsAt(before, 13, 63) {
				t.Errorf("%s, %s: the corner of the glyph's box draws %v, want the page's %v", name, mode, got, levelsAt(before, 13, 63))
			}
			if text, err := r.ExtractText(context.Background(), 1); err != nil || !strings.Contains(text, "\U0001F600\U0001F680") {
				t.Errorf("%s, %s: text %q, err %v", name, mode, text, err)
			}
			if n := bytes.Count(out, []byte("/ImageMask true")); n != 1 {
				t.Errorf("%s, %s: %d explicit masks, want the one the two images share", name, mode, n)
			}
		}
	}
}

// TestRemediatePDFA1CompositesTranslucentGlyphImages pins what becomes of the
// images of Type 3 glyphs whose soft mask is no silhouette, a glass or a
// shadow. Over white paper they are composited over white and draw as before,
// in both modes. Over a colour that would show: by default they keep their
// soft mask, reported, and given [WithAggressiveFixes] they are composited all
// the same, white tinted, with no box around them.
func TestRemediatePDFA1CompositesTranslucentGlyphImages(t *testing.T) {
	t.Parallel()
	takeHeavySlot(t)
	const line = "composited 2 translucent image(s) of Type 3 glyphs over white"
	glass := rgbGlyph(120)
	indexed := glyphImage{entries: "/ColorSpace [/Indexed /DeviceRGB 1 <000000FAC814>] /BitsPerComponent 8", samples: discSamples(discLevels(120), 1)}
	for _, tc := range []struct {
		name, page string
		opts       []RemediateOption
		done       bool
	}{
		{"paper", glyphsOnPaper, nil, true},
		{"paper, aggressive", glyphsOnPaper, []RemediateOption{WithAggressiveFixes()}, true},
		{"blue", glyphsOnBlue, nil, false},
		{"blue, aggressive", glyphsOnBlue, []RemediateOption{WithAggressiveFixes()}, true},
	} {
		in := glyphImagePDF(glass, indexed, tc.page)
		out, report := remediateA1bUnder(t, in, models.Limits{}, tc.opts...)
		if slices.Contains(report.Fixed, line) != tc.done || left64(report) > 0 == tc.done {
			t.Errorf("%s: report %q, residual %v", tc.name, report.Fixed, report.Residual)
		}
		before, after := renderRGBA(t, openColorPDF(t, in), 144), renderRGBA(t, openColorPDF(t, out), 144)
		if tc.name != "blue, aggressive" {
			if d := pixelsApart(before, after, 6); d > 0 {
				t.Errorf("%s: %.2f%% of the pixels differ from the source", tc.name, 100*d)
			}
			continue
		}
		for _, x := range []int{13, 93} {
			if got := levelsAt(after, x, 63); got != [3]int{0, 0, 255} {
				t.Errorf("%s: the corner of a glyph's box draws %v, want blue", tc.name, got)
			}
		}
		// 120/255 of (250, 200, 20) over white.
		for _, x := range []int{50, 130} {
			if got := levelsAt(after, x, 100); absInt(got[0]-253) > 2 || absInt(got[1]-229) > 2 || absInt(got[2]-144) > 2 {
				t.Errorf("%s: a glass draws %v, want it tinted white", tc.name, got)
			}
		}
	}
}

func absInt(v int) int { return max(v, -v) }

// TestRemediatePDFA1MasksGlyphImagesThePageDraws pins that an image both a
// glyph and the page's content draw is composited in the page as it was, by
// flattening, and masked in the glyph.
func TestRemediatePDFA1MasksGlyphImagesThePageDraws(t *testing.T) {
	t.Parallel()
	takeHeavySlot(t)
	in := glyphImagePDF(rgbGlyph(255), rgbGlyph(255), glyphsOnBlue+" q 50 0 0 50 140 145 cm /Im Do Q")
	out, report := remediateA1bUnder(t, in, models.Limits{})
	if !slicesContainPrefix(report.Fixed, "flattened transparency on 1 page(s)") || !slicesContainPrefix(report.Fixed, "replaced the soft mask of 2 image(s)") || left64(report) > 0 {
		t.Errorf("report %q, residual %v", report.Fixed, report.Residual)
	}
	before, after := renderRGBA(t, openColorPDF(t, in), 144), renderRGBA(t, openColorPDF(t, out), 144)
	drawn := image.Rect(280, 10, 380, 110)
	sub := func(img image.Image) image.Image {
		s, ok := img.(interface {
			SubImage(r image.Rectangle) image.Image
		})
		if !ok {
			t.Fatalf("%T has no part", img)
		}
		return s.SubImage(drawn)
	}
	// The composite, at 300 dpi, smooths the edges of the image's samples.
	if d := pixelsApart(sub(before), sub(after), 32); d > 0.03 {
		t.Errorf("%.2f%% of the pixels of the image the page draws differ from the source", 100*d)
	}
	if d := pixelsApart(before, after, 16); d > 0.02 {
		t.Errorf("%.2f%% of the pixels differ from the source", 100*d)
	}
}

// TestRemediatePDFA1GlyphMasksFitTheImageBudget pins the steps the explicit
// mask of a glyph's image takes under [models.Limits.MaxImagePixels]: 4
// samples a side for each of the soft mask, 2 where 4 do not fit, then 1. The
// output is the same whatever the number of threads.
func TestRemediatePDFA1GlyphMasksFitTheImageBudget(t *testing.T) {
	takeHeavySlot(t)
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)
	in := glyphImagePDF(rgbGlyph(255), rgbGlyph(255), glyphsOnBlue)
	for budget, side := range map[int64]int{0: 160, 6400: 80, 1600: 40} {
		lim := models.Limits{MaxImagePixels: budget}
		out, report := remediateA1bUnder(t, in, lim)
		if left64(report) > 0 || !bytes.Contains(out, fmt.Appendf(nil, "/Width %d", side)) {
			t.Errorf("under %d pixels: no mask of %d samples a side; residual %v", budget, side, report.Residual)
		}
		runtime.GOMAXPROCS(8)
		if eight, _ := remediateA1bUnder(t, in, lim); !bytes.Equal(out, eight) {
			t.Errorf("under %d pixels: the output differs between thread counts", budget)
		}
		runtime.GOMAXPROCS(1)
	}
}
