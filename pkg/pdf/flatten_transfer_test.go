package pdf

import (
	"bytes"
	"context"
	"testing"
)

// TestFlattenTransparencyUnderATransferFunction checks a composite drawn where
// a transfer function is in force (ISO 32000-1, 10.5): it holds colours that
// went through the function once, and drawn under it again an inverting
// function would give them back as they were before it. The text drawn over
// the composite, and the vector content left, keep the function.
func TestFlattenTransparencyUnderATransferFunction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := openColorPDF(t, colorFixturePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R " +
			"/Resources << /Font << /F1 5 0 R >> /ExtGState << /Inv << /TR 6 0 R >> /Mul << /BM /Multiply >> >> >> >>",
		colorStream("", "/Inv gs 1 0 0 rg 10 110 80 80 re f BT /F1 24 Tf 20 40 Td (Hidden) Tj ET "+
			"q /Mul gs 0 0 1 rg 10 10 90 80 re f Q q 0 0 1 rg 110 10 80 80 re f Q BT /F1 24 Tf 20 20 Td (Shown) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /FunctionType 2 /Domain [0 1] /C0 [1] /C1 [0] /N 1 >>",
	}))
	w := NewWriter(r)
	t.Cleanup(func() { _ = w.Close() })
	report, err := w.FlattenTransparency(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Pages) != 1 || report.Pages[0].Regions != 1 {
		t.Fatalf("report %+v, want one region on one page", report)
	}
	var buf bytes.Buffer
	if err := w.WriteTo(ctx, &buf); err != nil {
		t.Fatal(err)
	}
	got, want := renderRGBA(t, openColorPDF(t, buf.Bytes()), 72), renderRGBA(t, r, 72)
	if apart := pixelsApart(want, got, 64); apart > 0.02 {
		t.Errorf("%.1f%% of the pixels drew apart from the source", 100*apart)
	}
}
