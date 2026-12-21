package pdf

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// remediateA1bUnder remediates data to PDF/A-1b under lim and returns the
// output and its report.
func remediateA1bUnder(t *testing.T, data []byte, lim models.Limits) ([]byte, *models.RemediationReport) {
	t.Helper()
	ctx := context.Background()
	w := NewWriter(openColorPDF(t, data, WithLimits(lim)))
	defer func() { _ = w.Close() }()
	report, err := w.RemediatePDFA(ctx, models.PDFA1b)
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
// resolution that does, which the report names. The knockout group of
// [transparentPDF] does not fit 400,000 pixels at any resolution tried: its
// transparency is set opaque, as the report says.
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

	_, refused := remediateA1bUnder(t, transparentPDF(), models.Limits{MaxRenderPixels: 400_000})
	if slicesContainPrefix(refused.Fixed, "flattened transparency") || !slicesContainPrefix(refused.Fixed, "normalized 5 transparency properties to opaque") {
		t.Errorf("a page past the budget at every resolution: report %q, want its transparency set opaque", refused.Fixed)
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
