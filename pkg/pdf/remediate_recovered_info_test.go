package pdf

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// infoPDF is a one-page document holding the Info dictionary
// << /Author (Recovered author) /Producer (Recovered producer) >> as object
// 4, with trailerInfo appended to its trailer. The page draws a form
// XObject that names the dictionary as its /PTEX.InfoDict, as pdfTeX does
// for an included PDF, so every rewrite keeps it.
//
// # Corpus evidence
//
//   - libreoffice/odp sd/embedded-pdf.odp, libreoffice/odt
//     odfexport/embedded-pdf.odt: the embedded picture is a pdfTeX PDF whose
//     figure carries /PTEX.InfoDict, which the conversion keeps.
func infoPDF(trailerInfo string) []byte {
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Fm 5 0 R >> >> /Contents 6 0 R >>",
		"<< /Author (Recovered author) /Producer (Recovered producer) >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /PTEX.InfoDict 4 0 R /Length 0 >>\nstream\n\nendstream",
		"<< /Length 7 >>\nstream\n/Fm Do\n\nendstream",
	})
	return bytes.Replace(data, []byte("/Root 1 0 R >>"), []byte("/Root 1 0 R"+trailerInfo+" >>"), 1)
}

// remediateInfo remediates data to profile and writes it.
func remediateInfo(t *testing.T, data []byte, profile models.PDFAProfile) ([]byte, *models.RemediationReport) {
	t.Helper()
	ctx := context.Background()
	r := openDeclaration(t, data, false)
	defer r.Close()
	w := NewWriter(r)
	defer w.Close()
	report, err := w.RemediatePDFA(ctx, profile)
	if err != nil {
		t.Fatalf("RemediatePDFA(%s): %v", profile, err)
	}
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	return out.Bytes(), report
}

// rewrite writes data in full, unchanged.
func rewrite(t *testing.T, data []byte) []byte {
	t.Helper()
	r := openDeclaration(t, data, false)
	defer r.Close()
	w := NewWriter(r)
	defer w.Close()
	var out bytes.Buffer
	if err := w.WriteTo(context.Background(), &out, WithFullRewrite()); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	return out.Bytes()
}

// infoViolations lists the violations of profile data shows in clause.
func infoViolations(t *testing.T, data []byte, profile models.PDFAProfile, clause string) []string {
	t.Helper()
	r := openDeclaration(t, data, false)
	defer r.Close()
	violations, err := r.ValidatePDFAReport(context.Background(), profile)
	if err != nil {
		t.Fatalf("ValidatePDFAReport(%s): %v", profile, err)
	}
	var found []string
	for _, v := range violations {
		if v.Clause == clause {
			found = append(found, v.Error())
		}
	}
	return found
}

// TestRemediatePDFA4_RecoveredInfoStaysOut checks that a PDF/A-4 remediation
// that removed the trailer's /Info (ISO 19005-4, 6.1.3, tests 4 and 5: no
// /Info without /PieceInfo in the catalog) is not undone by an Info
// dictionary rebuilt from the values left in the file's bytes, neither in the
// remediation's output nor when that output is written again.
func TestRemediatePDFA4_RecoveredInfoStaysOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, trailerInfo string
		again             bool
	}{
		{"a stated /Info", " /Info 4 0 R", false},
		{"an /Info naming a missing object", " /Info 9 0 R", false},
		{"no /Info", "", false},
		{"a stated /Info, the output written again", " /Info 4 0 R", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, report := remediateInfo(t, infoPDF(tc.trailerInfo), models.PDFA4)
			if tc.again {
				out = rewrite(t, out)
			}
			for _, v := range report.ResidualViolations() {
				if v.Clause == "6.1.3" {
					t.Errorf("residual violation %s", v.Error())
				}
			}
			if found := infoViolations(t, out, models.PDFA4, "6.1.3"); len(found) > 0 {
				t.Errorf("the output fails ISO 19005-4, 6.1.3:\n%s", strings.Join(found, "\n"))
			}
			if bytes.Contains(out[bytes.LastIndex(out, []byte("trailer")):], []byte("/Info")) {
				t.Errorf("the output trailer names /Info")
			}
		})
	}
}

// TestRemediatePDFA2b_RecoveredInfoMatchesXMP checks that a PDF/A-2b
// remediation of a file whose trailer /Info names a missing object writes an
// Info dictionary in step with the XMP packet (ISO 19005-2, 6.6.2.3.1), the
// values the reader recovered from the file's bytes included.
func TestRemediatePDFA2b_RecoveredInfoMatchesXMP(t *testing.T) {
	t.Parallel()
	out, _ := remediateInfo(t, infoPDF(" /Info 9 0 R"), models.PDFA2b)
	if found := infoViolations(t, out, models.PDFA2b, "6.6.2.3.1"); len(found) > 0 {
		t.Errorf("the output's Info and XMP disagree:\n%s", strings.Join(found, "\n"))
	}
	r := openDeclaration(t, out, false)
	defer r.Close()
	meta, err := r.Metadata(context.Background())
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if meta["Author"] != "Recovered author" {
		t.Errorf("output Author %q, want the recovered %q", meta["Author"], "Recovered author")
	}
}
