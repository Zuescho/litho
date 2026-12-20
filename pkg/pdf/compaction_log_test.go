package pdf

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/models"
)

// withCompactionLog stores what the write's compaction passes left as they
// were in *log.
func withCompactionLog(log *writer.CompactionLog) WriteOption {
	return func(o *writeOpts) {
		o.compactionLog = log
	}
}

// TestWriteTo_CompactionLogSaysWhatWasKept pins the record of the compaction
// passes: a JPEG past the image budget, which neither image reduction nor
// recompression reads, is counted by both, and font subsetting of a document
// holding an XFA form says why it subset nothing. The output is the one written without
// the record.
func TestWriteTo_CompactionLogSaysWhatWasKept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [] /XFA [] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /XObject << /Im 5 0 R >> >> >>",
		"<< /Length 30 >>\nstream\nq 100 0 0 100 0 0 cm /Im Do Q\nendstream",
		"<< /Type /XObject /Subtype /Image /Width 400 /Height 400 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode /Length 4 >>\nstream\n\xff\xd8\xff\xd9\nendstream",
	})
	write := func(opts ...WriteOption) []byte {
		t.Helper()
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
	opts := []WriteOption{WithFullRewrite(), WithImageRecompression(), WithMaxImageDPI(72), WithFontSubsetting()}
	var log writer.CompactionLog
	logged := write(append(opts, withCompactionLog(&log))...)
	if !bytes.Equal(logged, write(opts...)) {
		t.Error("the record changed the output")
	}
	if log.RecompressionKept["a JPEG past MaxImagePixels"] != 1 {
		t.Errorf("recompression kept %v, want the JPEG past the image budget", log.RecompressionKept)
	}
	if len(log.ImagesKept) == 0 {
		t.Errorf("image reduction kept %v, want the JPEG", log.ImagesKept)
	}
	if log.FontsNotSubset != "an XFA form" {
		t.Errorf("font subsetting gave %q as the reason it subset nothing, want the XFA form", log.FontsNotSubset)
	}
}
