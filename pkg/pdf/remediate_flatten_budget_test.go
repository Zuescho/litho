package pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/models"
)

// remediateA1bUnder remediates data to PDF/A-1b under lim, with opts, and
// returns the output and its report.
func remediateA1bUnder(t *testing.T, data []byte, lim models.Limits, opts ...RemediateOption) ([]byte, *models.RemediationReport) {
	t.Helper()
	ctx := context.Background()
	w := NewWriter(openColorPDF(t, data, WithLimits(lim)))
	defer func() { _ = w.Close() }()
	report, err := w.RemediatePDFA(ctx, models.PDFA1b, opts...)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	var buf bytes.Buffer
	if err := w.WriteTo(ctx, &buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	return buf.Bytes(), report
}

// alphaPDF draws a 200-point page whose text a half-transparent red band
// drawn after it covers, over a blue backdrop, with text above it all: its
// transparency is a constant alpha alone, which draws in no raster but the
// page's.
func alphaPDF() []byte {
	return colorFixturePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R " +
			"/Group << /S /Transparency /CS /DeviceRGB >> " +
			"/Resources << /Font << /F1 5 0 R >> /ExtGState << /Half 6 0 R >> >> >>",
		colorStream("", "0 0 1 rg 0 0 200 100 re f BT /F1 24 Tf 0 g 10 110 Td (Under the red) Tj ET "+
			"q /Half gs 1 0 0 rg 0 60 200 100 re f Q BT /F1 14 Tf 0 g 20 170 Td (Above everything) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /ExtGState /ca 0.5 /CA 0.5 >>",
	})
}

// TestRemediatePDFA1FlattensWithinTheRenderBudget pins the steps a PDF/A-1
// remediation's flattening takes past the render pixel budget. The page of
// [alphaPDF] is 834 pixels a side at 300 dpi, 695,556 pixels, and its
// flattening draws it composited and whole. Under 1,000,000 the page fits
// but its two renderings do not: it is drawn in bands at 300 dpi, draws as
// the page flattened under the default budget does, and nothing more is
// reported. Under 400,000 the page does not fit: it is composited at the
// resolution that does, which the report names.
func TestRemediatePDFA1FlattensWithinTheRenderBudget(t *testing.T) {
	t.Parallel()
	takeHeavySlot(t)
	in := alphaPDF()
	whole, wholeReport := remediateA1bUnder(t, in, models.Limits{})
	banded, bandedReport := remediateA1bUnder(t, in, models.Limits{MaxRenderPixels: 1_000_000})
	for name, r := range map[string]*models.RemediationReport{"default": wholeReport, "bands": bandedReport} {
		if !slicesContainPrefix(r.Fixed, "flattened transparency on 1 page(s): 1 region(s) composited into images at 300 dpi") {
			t.Errorf("%s budget: flattening reported %q", name, r.Fixed)
		}
		if slicesContainPrefix(r.Fixed, "flattening composited 1 page(s) below") {
			t.Errorf("%s budget: a lower resolution reported: %q", name, r.Fixed)
		}
	}
	if d := pixelsApart(renderRGBA(t, openColorPDF(t, whole), 150), renderRGBA(t, openColorPDF(t, banded), 150), 2); d > 0 {
		t.Errorf("drawn in bands, %.3f%% of the pixels differ from the page flattened whole", 100*d)
	}

	low, lowReport := remediateA1bUnder(t, in, models.Limits{MaxRenderPixels: 400_000})
	if !slicesContainPrefix(lowReport.Fixed, "flattening composited 1 page(s) below 300 dpi, down to 227 dpi, past the render pixel budget") {
		t.Errorf("under 400,000 pixels: report %q, want the lower resolution named", lowReport.Fixed)
	}
	if d := pixelsApart(renderRGBA(t, openColorPDF(t, whole), 72), renderRGBA(t, openColorPDF(t, low), 72), 16); d > 0.01 {
		t.Errorf("at the lower resolution %.2f%% of the pixels differ from the page flattened at 300 dpi", 100*d)
	}
}

// type3AlphaPDF draws a blue page and a Type 3 glyph whose description fills
// a red square at a constant alpha of 0.5 over it: flattening keeps the glyph
// as text, so its transparency is what it leaves.
func type3AlphaPDF() []byte {
	return colorFixturePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /T3 5 0 R >> >> >>",
		colorStream("", "0 0 1 rg 0 0 200 200 re f BT /T3 100 Tf 20 20 Td (a) Tj ET"),
		"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] " +
			"/CharProcs << /a 6 0 R >> /Encoding << /Type /Encoding /Differences [97 /a] >> /FirstChar 97 /LastChar 97 /Widths [1000] " +
			"/Resources << /ExtGState << /H << /ca 0.5 >> >> >> >>",
		colorStream("", "1000 0 d0 /H gs 1 0 0 rg 0 0 800 800 re f"),
	})
}

// TestRemediatePDFA1KeepsTransparencyFlatteningLeaves pins what a PDF/A-1
// remediation does with the transparency flattening leaves, here a Type 3
// glyph's. By default it stays, as setting it opaque would change how the
// glyph draws, and its violation of ISO 19005-1, 6.4 stays in the residual
// in veraPDF's words. Given [WithAggressiveFixes], it is set opaque, as the
// report says, and none is left.
func TestRemediatePDFA1KeepsTransparencyFlatteningLeaves(t *testing.T) {
	t.Parallel()
	takeHeavySlot(t)
	in := type3AlphaPDF()
	has64 := func(r *models.RemediationReport) bool {
		return slices.ContainsFunc(r.ResidualViolations(), func(v models.Violation) bool { return v.Clause == "6.4" })
	}

	out, kept := remediateA1bUnder(t, in, models.Limits{})
	if slicesContainPrefix(kept.Fixed, "normalized") {
		t.Errorf("default mode: report %q, want the transparency kept", kept.Fixed)
	}
	if !slices.ContainsFunc(kept.Residual, func(err error) bool {
		return err.Error() == "clause 6.4 test 6: An ExtGState dictionary contains the ca key (fill alpha) with value 0.5 other than 1.0 [page 1, ExtGState H]"
	}) || !has64(kept) {
		t.Errorf("default mode: residual %q, want the fill alpha of 0.5", kept.Residual)
	}
	if d := pixelsApart(renderRGBA(t, openColorPDF(t, in), 72), renderRGBA(t, openColorPDF(t, out), 72), 2); d > 0 {
		t.Errorf("default mode: %.2f%% of the pixels differ from the source", 100*d)
	}

	_, opaque := remediateA1bUnder(t, in, models.Limits{}, WithAggressiveFixes())
	if !slicesContainPrefix(opaque.Fixed, "normalized 1 transparency properties to opaque") {
		t.Errorf("aggressive mode: report %q, want the transparency set opaque", opaque.Fixed)
	}
	if has64(opaque) {
		t.Errorf("aggressive mode: transparency left: %v", opaque.ResidualViolations())
	}
}

// unseenAlphaPDF is a page for each content of pages, 200 points a side, each
// drawing with the one Type 3 font whose glyph paints white at half opacity:
// over the white paper it draws the same opaque, over a colour it does not.
// The font declares the graphics state /Spare, of a fill alpha of 0.5, which
// no content applies. The pages may draw /Big, a progressive JPEG of 160,000
// pixels.
func unseenAlphaPDF(pages ...string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] " +
			"/CharProcs << /a 4 0 R >> /Encoding << /Type /Encoding /Differences [97 /a] >> /FirstChar 97 /LastChar 97 /Widths [1000] " +
			"/Resources << /ExtGState << /H << /ca 0.5 >> /Spare << /ca 0.5 >> >> >> >>",
		colorStream("", "1000 0 d0 /H gs 1 g 0 0 800 800 re f"),
		colorStream("/Type /XObject /Subtype /Image /Width 400 /Height 400 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode",
			string(imagetest.JPEG(image.NewGray(image.Rect(0, 0, 400, 400)), imagetest.JPEGOptions{Components: 1, Progressive: true}))),
	}
	var kids strings.Builder
	for _, c := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", len(objs)+1)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents %d 0 R /Resources << /Font << /T3 3 0 R >> /XObject << /Big 5 0 R >> >> >>", len(objs)+2),
			colorStream("", c))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), len(pages))
	return colorFixturePDF(objs)
}

// TestRemediatePDFA1SetsUnseenTransparencyOpaque pins which transparency
// flattening leaves a PDF/A-1 remediation sets opaque by default. Where no
// reader sees the difference, a white glyph at half opacity over white paper,
// all of it: the report says so in the aggressive mode's words, no violation
// of ISO 19005-1, 6.4 is left, and the page draws as its source, in the same
// bytes whatever the number of threads. Where two pages share the glyph and
// one draws it over blue, or where the page does not render whole within the
// pixel budgets, the glyph keeps its alpha and the violation stays, and only the
// graphics state no content applies is set opaque.
func TestRemediatePDFA1SetsUnseenTransparencyOpaque(t *testing.T) {
	takeHeavySlot(t)
	const (
		onPaper = "0 0 1 rg 0 0 200 10 re f BT /T3 100 Tf 20 20 Td (a) Tj ET"
		onBlue  = "0 0 1 rg 0 0 200 200 re f BT /T3 100 Tf 20 20 Td (a) Tj ET"
		// bigImage draws /Big away from the glyph.
		bigImage = " q 20 0 0 20 160 160 cm /Big Do Q"
	)
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)
	for _, tc := range []struct {
		name  string
		pages []string
		lim   models.Limits
		set   string
		left  int
	}{
		{"unseen", []string{onPaper}, models.Limits{}, "normalized 2 transparency properties to opaque", 0},
		{"seen on a page sharing it", []string{onPaper, onBlue}, models.Limits{}, "normalized 1 transparency properties to opaque", 1},
		{"past the render budget", []string{onPaper}, models.Limits{MaxRenderPixels: 30_000}, "normalized 1 transparency properties to opaque", 1},
		{"with an image past the image budget", []string{onPaper + bigImage}, models.Limits{MaxImagePixels: 10_000}, "normalized 1 transparency properties to opaque", 1},
		{"with the same image within it", []string{onPaper + bigImage}, models.Limits{}, "normalized 2 transparency properties to opaque", 0},
	} {
		in := unseenAlphaPDF(tc.pages...)
		out, report := remediateA1bUnder(t, in, tc.lim)
		if !slicesContainPrefix(report.Fixed, tc.set) {
			t.Errorf("%s: report %q, want %q", tc.name, report.Fixed, tc.set)
		}
		if v := slices.DeleteFunc(report.ResidualViolations(), func(v models.Violation) bool { return v.Clause != "6.4" }); len(v) != tc.left {
			t.Errorf("%s: %d violations of 6.4 left, want %d: %v", tc.name, len(v), tc.left, v)
		}
		if d := pixelsApart(renderRGBA(t, openColorPDF(t, in), 72), renderRGBA(t, openColorPDF(t, out), 72), 2); d > 0 {
			t.Errorf("%s: %.2f%% of the pixels differ from the source", tc.name, 100*d)
		}
		runtime.GOMAXPROCS(8)
		if eight, _ := remediateA1bUnder(t, in, tc.lim); !bytes.Equal(out, eight) {
			t.Errorf("%s: the output differs between thread counts", tc.name)
		}
		runtime.GOMAXPROCS(1)
	}
}

// TestRemediatePDFA1FlattensInBandsAlike pins that a flattening drawn in
// bands writes the same bytes whatever the number of threads.
func TestRemediatePDFA1FlattensInBandsAlike(t *testing.T) {
	takeHeavySlot(t)
	in := alphaPDF()
	lim := models.Limits{MaxRenderPixels: 1_000_000}
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)
	one, report := remediateA1bUnder(t, in, lim)
	if !strings.Contains(strings.Join(report.Fixed, "\n"), "flattened transparency") {
		t.Fatalf("no flattening reported: %q", report.Fixed)
	}
	again, _ := remediateA1bUnder(t, in, lim)
	runtime.GOMAXPROCS(8)
	eight, _ := remediateA1bUnder(t, in, lim)
	if !bytes.Equal(one, again) || !bytes.Equal(one, eight) {
		t.Error("the output differs between runs or thread counts")
	}
}
