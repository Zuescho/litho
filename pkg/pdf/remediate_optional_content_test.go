package pdf

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// optionalContentPDF draws, on two pages, content its default optional
// content configuration hides and content it shows. The configuration turns
// every group off (/BaseState /OFF) but B, named in /ON (ISO 32000-1,
// 8.11.4.3). On page 1:
//
//   - a red square under A, with a green one in a /Span sequence inside;
//   - a blue square under B, shown;
//   - a magenta square under a membership dictionary whose visibility
//     expression is "not B", hidden, and a cyan one under "A or B", shown;
//   - the word "Hidden" under A, with the word "Shown" after it on its line;
//   - a form XObject whose /OC is C, off, drawing a black band;
//   - a form whose own content marks a black square with C, drawn on both
//     pages, and draws a dark green one shown;
//   - a Square annotation whose /OC is C, and one whose appearance's is A;
//   - under "not C", shown while C is off, a dark red square, a form drawing
//     a dark blue one and a Square annotation;
//   - a black fill of the page under A, a sequence the stream never ends.
func optionalContentPDF() []byte {
	return colorFixturePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /OCProperties << /OCGs [6 0 R 7 0 R 8 0 R]" +
			" /D << /BaseState /OFF /ON [7 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 400] /Contents 5 0 R" +
			" /Resources << /Font << /F1 9 0 R >> /Properties << /A 6 0 R /B 7 0 R /V 10 0 R /W 11 0 R /N 19 0 R >>" +
			" /XObject << /Fx 12 0 R /Fy 13 0 R /Fz 20 0 R >> >> /Annots [14 0 R 15 0 R 21 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 400] /Contents 16 0 R" +
			" /Resources << /XObject << /Fy 13 0 R >> >> >>",
		colorStream("", "/OC /A BDC 1 0 0 rg 20 20 60 60 re f /Span BMC 0 1 0 rg 30 30 20 20 re f EMC EMC"+
			" /OC /B BDC 0 0 1 rg 100 20 60 60 re f EMC"+
			" /OC /V BDC 1 0 1 rg 180 20 60 60 re f EMC"+
			" /OC /W BDC 0 1 1 rg 260 20 60 60 re f EMC"+
			" 0 g BT /F1 24 Tf 40 300 Td /OC /A BDC (Hidden) Tj EMC (Shown) Tj ET"+
			" /Fx Do /Fy Do /Fz Do /OC /N BDC 0.5 0 0 rg 330 20 40 40 re f EMC"+
			" /OC /A BDC 0 0 0 rg 0 0 400 400 re f"),
		"<< /Type /OCG /Name (A) >>",
		"<< /Type /OCG /Name (B) >>",
		"<< /Type /OCG /Name (C) >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /OCMD /VE [/Not 7 0 R] >>",
		"<< /Type /OCMD /VE [/Or 6 0 R 7 0 R] >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [0 0 400 400] /OC 8 0 R", "0 0 0 rg 0 200 400 50 re f"),
		colorStream("/Type /XObject /Subtype /Form /BBox [0 0 400 400] /Resources << /Properties << /C 8 0 R >> >>",
			"/OC /C BDC 0 0 0 rg 300 300 50 50 re f EMC 0 0.5 0 rg 340 350 40 40 re f"),
		"<< /Type /Annot /Subtype /Square /Rect [20 100 120 200] /F 4 /OC 8 0 R /AP << /N 17 0 R >> >>",
		"<< /Type /Annot /Subtype /Square /Rect [140 100 240 200] /F 4 /AP << /N 18 0 R >> >>",
		colorStream("", "/Fy Do"),
		colorStream("/Type /XObject /Subtype /Form /BBox [20 100 120 200]", "1 0 0 rg 20 100 100 100 re f"),
		colorStream("/Type /XObject /Subtype /Form /BBox [140 100 240 200] /OC 6 0 R", "0 0 1 rg 140 100 100 100 re f"),
		"<< /Type /OCMD /VE [/Not 8 0 R] >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [0 0 400 400] /OC 19 0 R", "0 0 0.5 rg 330 100 40 40 re f"),
		"<< /Type /Annot /Subtype /Square /Rect [260 100 310 150] /F 4 /OC 19 0 R /AP << /N 22 0 R >> >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [260 100 310 150] /OC 19 0 R", "0 0.5 0 rg 260 100 50 50 re f"),
	})
}

// TestRemediatePDFA1LeavesOutHiddenOptionalContent pins that a PDF/A-1b
// remediation, which removes /OCProperties (ISO 19005-1, 6.1.13) and so turns
// every optional content group on, first leaves out what the default
// configuration hid: rendered, both pages show not one pixel apart from the
// source, the text shown is still extracted, and the annotations are kept.
func TestRemediatePDFA1LeavesOutHiddenOptionalContent(t *testing.T) {
	t.Parallel()
	takeHeavySlot(t)
	ctx := context.Background()
	src := openColorPDF(t, optionalContentPDF())
	w := NewWriter(src)
	t.Cleanup(func() { _ = w.Close() })
	report, err := w.RemediatePDFA(ctx, models.PDFA1b)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if !slicesContainPrefix(report.Fixed, "removed /OCProperties") {
		t.Fatalf("Fixed = %q, want /OCProperties removed", report.Fixed)
	}
	if !slicesContainPrefix(report.Fixed, "removed the appearance of 2 annotation(s) that optional content hid") {
		t.Errorf("Fixed = %q, want the two hidden annotations emptied", report.Fixed)
	}
	var buf bytes.Buffer
	if err := w.WriteTo(ctx, &buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	out := openColorPDF(t, buf.Bytes())
	if strings.Contains(string(buf.Bytes()), "/OCProperties") {
		t.Error("the output keeps /OCProperties")
	}
	for page := 1; page <= 2; page++ {
		before, err := src.RenderPage(ctx, page, WithRenderDPI(72))
		if err != nil {
			t.Fatalf("RenderPage source %d: %v", page, err)
		}
		after, err := out.RenderPage(ctx, page, WithRenderDPI(72))
		if err != nil {
			t.Fatalf("RenderPage output %d: %v", page, err)
		}
		if d := pixelsApart(before, after, 0); d != 0 {
			t.Errorf("page %d: %.3f%% of the pixels differ", page, 100*d)
		}
	}
	text, err := out.ExtractText(ctx, 1)
	if err != nil || !strings.Contains(text, "Shown") || strings.Contains(text, "Hidden") {
		t.Errorf("ExtractText = %q, %v; want the shown word alone", text, err)
	}
	annots, err := out.ExtractAnnotations(ctx, 1)
	if err != nil || len(annots) != 3 {
		t.Errorf("ExtractAnnotations = %d, %v; want the three annotations kept", len(annots), err)
	}
}

// TestRemediatePDFA1KeepsOptionalContentItCannotLeaveOut pins the residual: a
// form whose hidden word places a shown one, in a rendering mode the form
// inherits, cannot lose the word nor have it drawn invisible faithfully, so
// the remediation keeps /OCProperties, and with it what the page shows,
// rather than show the word.
func TestRemediatePDFA1KeepsOptionalContentItCannotLeaveOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src := openColorPDF(t, colorFixturePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /OCProperties << /OCGs [5 0 R] /D << /OFF [5 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 400] /Contents 4 0 R /Resources << /XObject << /Fm 6 0 R >> >> >>",
		colorStream("", "/Fm Do"),
		"<< /Type /OCG /Name (A) >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [0 0 400 400] /Resources << /Font << /F1 7 0 R >> /Properties << /A 5 0 R >> >>",
			"BT /F1 24 Tf 40 300 Td /OC /A BDC (Hidden) Tj EMC (Shown) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}))
	w := NewWriter(src)
	t.Cleanup(func() { _ = w.Close() })
	report, err := w.RemediatePDFA(ctx, models.PDFA1b)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if slicesContainPrefix(report.Fixed, "removed /OCProperties") {
		t.Errorf("Fixed = %q, want /OCProperties kept", report.Fixed)
	}
	var buf bytes.Buffer
	if err := w.WriteTo(ctx, &buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if d := pixelsApart(renderRGBA(t, src, 72), renderRGBA(t, openColorPDF(t, buf.Bytes()), 72), 0); d != 0 {
		t.Errorf("%.3f%% of the pixels differ", 100*d)
	}
}
