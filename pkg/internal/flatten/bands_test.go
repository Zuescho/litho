package flatten

import (
	"bytes"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// bandsPage is a 100-point page whose text a transparent square drawn after
// it covers in part, so flattening draws the page three times: composited,
// whole and its text alone. At 300 dpi it is 417 pixels a side, 173,889.
var bandsPage = fixture{
	page: "/Group << /S /Transparency /CS /DeviceRGB >>",
	content: "0 0 1 rg 0 0 100 100 re f BT /F1 24 Tf 5 40 Td (Hidden) Tj ET " +
		"q /GS1 gs 1 0 0 rg 0 30 100 70 re f Q BT /F1 12 Tf 10 10 Td (Shown) Tj ET",
}

// TestFlattenDrawsPastTheBudgetInBands checks that a page whose renderings
// pass the render pixel budget together, though one fits, is composited in
// bands of rows at the resolution asked for, and draws as the page
// composited whole does.
func TestFlattenDrawsPastTheBudgetInBands(t *testing.T) {
	t.Parallel()
	data := bandsPage.bytes()
	whole, wholeReport := flattenBytes(t, data, Options{})
	// The page fits; it and the page drawn whole, 347,778 pixels, do not.
	banded, report := flattenBytesUnder(t, data, Options{}, models.Limits{MaxRenderPixels: 300_000})
	if len(report.Pages) != 1 || len(wholeReport.Pages) != 1 {
		t.Fatalf("reports %+v, %+v", report.Pages, wholeReport.Pages)
	}
	pr, wr := report.Pages[0], wholeReport.Pages[0]
	if wr.Bands != 0 {
		t.Errorf("under the default budget the page is drawn in %d bands, want whole", wr.Bands)
	}
	// 300,000 / (2 × 417) = 359 rows a band at most, of 417.
	if pr.Bands != 2 || pr.DPI != DefaultDPI {
		t.Errorf("page drawn in %d bands at %v dpi, want 2 at %v", pr.Bands, pr.DPI, DefaultDPI)
	}
	if pr.TextUnderTransparency != wr.TextUnderTransparency || pr.Composites != wr.Composites {
		t.Errorf("banded report %+v, whole %+v", pr, wr)
	}
	for _, dpi := range []float64{72, 150} {
		if d := differing(renderAt(t, whole, dpi), renderAt(t, banded, dpi), 2); d > 0 {
			t.Errorf("at %v dpi %.3f%% of the pixels differ from the page composited whole", dpi, 100*d)
		}
	}
	if a, b := pageText(t, data), pageText(t, banded); a != b {
		t.Errorf("text %q, want %q", b, a)
	}
	assertOpaque(t, banded)
}

// TestFlattenDrawsLargePagesInBands checks that a page past the size of a band
// is composited in bands under the default budget too, and draws as its source
// does.
func TestFlattenDrawsLargePagesInBands(t *testing.T) {
	t.Parallel()
	// 1,800 pixels a side at 300 dpi, 3.2 million, past the 2.6 a band holds.
	data := pagePDF(432, "/ExtGState << /H << /ca 0.5 >> >>",
		"0 0 1 rg 48 48 288 288 re f /H gs 1 0 0 rg 96 24 72 336 re f 0 1 0 rg 24 144 336 96 re f")
	out, report := flattenBytes(t, data, Options{})
	if len(report.Pages) != 1 {
		t.Fatalf("report %+v", report.Pages)
	}
	if pr := report.Pages[0]; pr.Bands != 2 || pr.DPI != DefaultDPI {
		t.Errorf("page drawn in %d bands at %v dpi, want 2 at %v", pr.Bands, pr.DPI, DefaultDPI)
	}
	// Every edge falls between two pixels at 75 dpi.
	if d := differing(renderAt(t, data, 75), renderAt(t, out, 75), 8); d > 0 {
		t.Errorf("%.3f%% of the pixels differ from the source", 100*d)
	}
	assertOpaque(t, out)
}

// TestFlattenBandsAreDeterministic checks that a page drawn in bands gives
// the same bytes on every run.
func TestFlattenBandsAreDeterministic(t *testing.T) {
	t.Parallel()
	data := bandsPage.bytes()
	lim := models.Limits{MaxRenderPixels: 300_000}
	first, _ := flattenBytesUnder(t, data, Options{}, lim)
	for range 3 {
		if again, _ := flattenBytesUnder(t, data, Options{}, lim); !bytes.Equal(first, again) {
			t.Fatal("flattening in bands gave different bytes")
		}
	}
}

// TestFlattenLowersTheResolutionPastTheBudget checks that a page whose
// renderings do not fit a row of it at the resolution asked for is
// composited at a lower one, which its report gives.
func TestFlattenLowersTheResolutionPastTheBudget(t *testing.T) {
	t.Parallel()
	data := bandsPage.bytes()
	// The page at 300 dpi, 173,889 pixels, passes 100,000: it is scaled to
	// the budget, about 227 dpi, and drawn in bands there.
	out, report := flattenBytesUnder(t, data, Options{}, models.Limits{MaxRenderPixels: 100_000})
	if len(report.Pages) != 1 {
		t.Fatalf("report %+v", report.Pages)
	}
	if pr := report.Pages[0]; pr.DPI >= DefaultDPI || pr.DPI < minRetryDPI || pr.Bands == 0 {
		t.Errorf("page composited at %v dpi in %d bands, want below %v, at least %v, in bands", pr.DPI, pr.Bands, DefaultDPI, minRetryDPI)
	}
	if d := differing(renderAt(t, data, 72), renderAt(t, out, 72), 8); d > 0.01 {
		t.Errorf("%.2f%% of the pixels differ at 72 dpi", 100*d)
	}
	assertOpaque(t, out)
}
