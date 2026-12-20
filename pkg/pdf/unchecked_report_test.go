package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// validateWithUnchecked runs one of the six validations that take a
// [ValidateOption] and returns its violations as text, for comparison.
type validateWithUnchecked func(ctx context.Context, r *Reader, opts ...ValidateOption) (string, error)

var uncheckedValidations = map[string]validateWithUnchecked{
	"ValidatePDFA": func(ctx context.Context, r *Reader, opts ...ValidateOption) (string, error) {
		v, err := r.ValidatePDFA(ctx, models.PDFA2b, opts...)
		return fmt.Sprint(v), err
	},
	"ValidatePDFAReport": func(ctx context.Context, r *Reader, opts ...ValidateOption) (string, error) {
		v, err := r.ValidatePDFAReport(ctx, models.PDFA2b, opts...)
		return fmt.Sprint(v), err
	},
	"ValidatePDFUA": func(ctx context.Context, r *Reader, opts ...ValidateOption) (string, error) {
		v, err := r.ValidatePDFUA(ctx, models.PDFUA1, opts...)
		return fmt.Sprint(v), err
	},
	"ValidatePDFUAReport": func(ctx context.Context, r *Reader, opts ...ValidateOption) (string, error) {
		v, err := r.ValidatePDFUAReport(ctx, models.PDFUA1, opts...)
		return fmt.Sprint(v), err
	},
	"ValidateWTPDF": func(ctx context.Context, r *Reader, opts ...ValidateOption) (string, error) {
		v, err := r.ValidateWTPDF(ctx, models.WTPDF1Accessibility, opts...)
		return fmt.Sprint(v), err
	},
	"ValidateWTPDFReport": func(ctx context.Context, r *Reader, opts ...ValidateOption) (string, error) {
		v, err := r.ValidateWTPDFReport(ctx, models.WTPDF1Accessibility, opts...)
		return fmt.Sprint(v), err
	},
}

// TestWithUncheckedReport_NamesWhatALimitStopped pins that each validation
// taking [WithUncheckedReport] reports forms nested past a lowered
// MaxFormDepth, and that asking for the report changes no violation.
func TestWithUncheckedReport_NamesWhatALimitStopped(t *testing.T) {
	t.Parallel()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Resources << /XObject << /F0 5 0 R >> >> /Contents 4 0 R >>",
		"<< /Length 7 >>\nstream\n/F0 Do\n\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 200 100] /Resources << /XObject << /F1 6 0 R >> >> /Length 7 >>\nstream\n/F1 Do\n\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 200 100] /Resources << >> /Length 22 >>\nstream\n1 0 0 rg 0 0 5 5 re f\n\nendstream",
	})
	for name, validate := range uncheckedValidations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithLimits(models.Limits{MaxFormDepth: 1}))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			plain, err := validate(ctx, r)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			var unchecked []models.Unchecked
			reported, err := validate(ctx, r, WithUncheckedReport(&unchecked))
			if err != nil {
				t.Fatalf("%s with the report: %v", name, err)
			}
			if plain != reported {
				t.Errorf("the report moved the violations:\n%s\nagainst\n%s", reported, plain)
			}
			found := false
			for _, u := range unchecked {
				found = found || (u.What == "forms nested deeper than MaxFormDepth (1) not checked" && u.Count > 0)
			}
			if !found {
				got, _ := json.Marshal(unchecked)
				t.Errorf("unchecked %s, want the forms past MaxFormDepth", got)
			}
		})
	}
}

// TestWithUncheckedReport_EmptyWithinEveryLimit pins that a document every
// limit lets the validation check whole reports nothing unchecked, as an
// empty list.
func TestWithUncheckedReport_EmptyWithinEveryLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] >>",
	})
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	var unchecked []models.Unchecked
	if _, err := r.ValidatePDFAReport(ctx, models.PDFA2b, WithUncheckedReport(&unchecked)); err != nil {
		t.Fatalf("ValidatePDFAReport: %v", err)
	}
	if unchecked == nil || len(unchecked) != 0 {
		t.Errorf("unchecked %#v, want an empty list", unchecked)
	}
}
