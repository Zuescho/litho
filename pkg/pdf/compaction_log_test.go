package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// compactionReportPDF holds a JPEG past a 10,000-pixel image budget, which
// neither image reduction nor recompression reads, and an XFA form, for
// which font subsetting subsets nothing.
var compactionReportPDF = buildPDF([]string{
	"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [] /XFA [] >> >>",
	"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
	"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /XObject << /Im 5 0 R >> >> >>",
	"<< /Length 30 >>\nstream\nq 100 0 0 100 0 0 cm /Im Do Q\nendstream",
	"<< /Type /XObject /Subtype /Image /Width 400 /Height 400 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode /Length 4 >>\nstream\n\xff\xd8\xff\xd9\nendstream",
})

// writeCompacted writes data through a Writer under a 10,000-pixel image
// budget with opts, and returns the output.
func writeCompacted(t *testing.T, data []byte, opts ...WriteOption) []byte {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithLimits(models.Limits{MaxImagePixels: 10_000}))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	var out bytes.Buffer
	if err := NewWriter(r).WriteTo(ctx, &out, opts...); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	return out.Bytes()
}

// TestWithCompactionReport_SaysWhatWasKept pins the report of the compaction
// passes: the JPEG past the image budget is counted by image reduction and
// by recompression, font subsetting says why it subset nothing, and the
// output is the one written without the report.
func TestWithCompactionReport_SaysWhatWasKept(t *testing.T) {
	t.Parallel()
	opts := []WriteOption{WithFullRewrite(), WithImageRecompression(), WithMaxImageDPI(72), WithFontSubsetting()}
	var rep models.CompactionReport
	reported := writeCompacted(t, compactionReportPDF, append(opts, WithCompactionReport(&rep))...)
	if !bytes.Equal(reported, writeCompacted(t, compactionReportPDF, opts...)) {
		t.Error("the report changed the output")
	}
	if rep.RecompressionKept["a JPEG past MaxImagePixels"] != 1 || len(rep.RecompressionKept) != 1 {
		t.Errorf("recompression kept %v, want the JPEG past the image budget", rep.RecompressionKept)
	}
	if len(rep.ImagesKept) != 1 {
		t.Errorf("image reduction kept %v, want the JPEG", rep.ImagesKept)
	}
	if rep.FontsNotSubset != "an XFA form" {
		t.Errorf("font subsetting gave %q as the reason it subset nothing, want the XFA form", rep.FontsNotSubset)
	}
	again := models.CompactionReport{FontsNotSubset: "stale"}
	writeCompacted(t, compactionReportPDF, append(opts, WithCompactionReport(&again))...)
	first, _ := json.Marshal(rep)
	second, _ := json.Marshal(again)
	if !bytes.Equal(first, second) {
		t.Errorf("a second write reported\n%s\nagainst\n%s", second, first)
	}
}

// TestWithCompactionReport_EmptyWhenNothingIsKept pins that a write whose
// passes leave nothing for a reason, and one that compacts nothing, report
// an empty report.
func TestWithCompactionReport_EmptyWhenNothingIsKept(t *testing.T) {
	t.Parallel()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	})
	for _, opts := range [][]WriteOption{
		{WithFullRewrite(), WithImageRecompression(), WithMaxImageDPI(72), WithFontSubsetting()},
		nil,
	} {
		rep := models.CompactionReport{FontsNotSubset: "stale"}
		writeCompacted(t, data, append(opts, WithCompactionReport(&rep))...)
		got, _ := json.Marshal(rep)
		if want := `{"imagesKept":null,"recompressionKept":null,"fontsLeftWhole":null,"fontsNotSubset":""}`; string(got) != want {
			t.Errorf("report %s, want %s", got, want)
		}
	}
}
