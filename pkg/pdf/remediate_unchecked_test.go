package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// remediatedUnchecked remediates data to PDF/A-2b under lim, and returns
// the report's Unchecked and what [WithUncheckedReport] reports for a
// validation of the written output under the same limits.
func remediatedUnchecked(t *testing.T, data []byte, lim models.Limits) (reported, validated []models.Unchecked) {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithLimits(lim))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	w := NewWriter(r)
	defer w.Close()
	report, err := w.RemediatePDFA(ctx, models.PDFA2b)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	written, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()), WithLimits(lim))
	if err != nil {
		t.Fatalf("Open output: %v", err)
	}
	defer written.Close()
	if _, err := written.ValidatePDFAReport(ctx, models.PDFA2b, WithUncheckedReport(&validated)); err != nil {
		t.Fatalf("ValidatePDFAReport: %v", err)
	}
	return report.Unchecked, validated
}

// TestRemediatePDFA_UncheckedIsThatOfTheOutput pins that a remediation's
// Unchecked is what a validation of the written output reports unchecked:
// forms nested past a lowered MaxFormDepth stay past it after remediation,
// and a document within every limit reports an empty list.
func TestRemediatePDFA_UncheckedIsThatOfTheOutput(t *testing.T) {
	t.Parallel()
	nested := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Resources << /XObject << /F0 5 0 R >> >> /Contents 4 0 R >>",
		"<< /Length 7 >>\nstream\n/F0 Do\n\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 200 100] /Resources << /XObject << /F1 6 0 R >> >> /Length 7 >>\nstream\n/F1 Do\n\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 200 100] /Resources << >> /Length 22 >>\nstream\n1 0 0 rg 0 0 5 5 re f\n\nendstream",
	})
	for _, tc := range []struct {
		name     string
		lim      models.Limits
		nonEmpty bool
	}{
		{"forms past MaxFormDepth", models.Limits{MaxFormDepth: 1}, true},
		{"within every limit", models.Limits{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reported, validated := remediatedUnchecked(t, nested, tc.lim)
			got, _ := json.Marshal(reported)
			want, _ := json.Marshal(validated)
			if !bytes.Equal(got, want) {
				t.Errorf("report Unchecked %s, want the output's %s", got, want)
			}
			if reported == nil || (len(reported) > 0) != tc.nonEmpty {
				t.Errorf("report Unchecked %s, want non-empty %v", got, tc.nonEmpty)
			}
		})
	}
}
