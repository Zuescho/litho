package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// afRelTestPDF builds a minimal PDF with one embedded file specification whose
// dictionary carries afRelEntry (for example "/AFRelationship /C2PA_Manifest").
func afRelTestPDF(afRelEntry string) []byte {
	var body bytes.Buffer
	body.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AF [4 0 R] /Names << /EmbeddedFiles << /Names [(a.txt) 4 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		fmt.Sprintf("<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> %s >>", afRelEntry),
		"<< /Type /EmbeddedFile /Subtype /text#2Fplain /Length 4 >>\nstream\ntest\nendstream",
	}

	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = body.Len()
		fmt.Fprintf(&body, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}

	xrefPos := body.Len()
	fmt.Fprintf(&body, "xref\n0 %d\n", len(objs)+1)
	body.WriteString("0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&body, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&body, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefPos)
	return body.Bytes()
}

func hasAFRelViolation(viols []models.Violation, spec, clause string, testNum int) bool {
	for _, v := range viols {
		if v.Specification == spec && v.Clause == clause && v.TestNumber == testNum {
			return true
		}
	}
	return false
}

// TestValidatePDFAReport_AFRelationship verifies public PDF/A-3b and PDF/A-4
// validation of file specification /AFRelationship entries: second-class and
// empty names pass while absent, null, and non-name entries fail.
func TestValidatePDFAReport_AFRelationship(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	profiles := []struct {
		name    string
		profile models.PDFAProfile
		spec    string
		clause  string
		testNum int
	}{
		{"PDFA3b", models.PDFA3b, "ISO_19005_3", "6.8", 3},
		{"PDFA4", models.PDFA4, "ISO_19005_4", "6.9", 4},
	}

	cases := []struct {
		name     string
		entry    string
		wantFail bool
	}{
		{"second-class C2PA_Manifest", "/AFRelationship /C2PA_Manifest", false},
		{"second-class ADBE_Contact_Private", "/AFRelationship /ADBE_Contact_Private", false},
		{"empty name", "/AFRelationship /", false},
		{"absent", "", true},
		{"null", "/AFRelationship null", true},
		{"string", "/AFRelationship (Data)", true},
	}

	for _, p := range profiles {
		for _, tc := range cases {
			t.Run(p.name+" "+tc.name, func(t *testing.T) {
				t.Parallel()
				data := afRelTestPDF(tc.entry)
				r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				t.Cleanup(func() {
					if closeErr := r.Close(); closeErr != nil {
						t.Errorf("Close: %v", closeErr)
					}
				})
				report, err := r.ValidatePDFAReport(ctx, p.profile)
				if err != nil {
					t.Fatalf("ValidatePDFAReport(%s): %v", p.profile, err)
				}
				gotFail := hasAFRelViolation(report, p.spec, p.clause, p.testNum)
				if gotFail != tc.wantFail {
					t.Errorf("%s (%s): %s %s t%d fired=%v, want %v (report=%v)",
						p.name, tc.name, p.spec, p.clause, p.testNum, gotFail, tc.wantFail, report)
				}
			})
		}
	}
}
