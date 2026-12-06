package pdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// formatRecordPDF builds a one-page document of objs, numbered from 1, the
// catalog first, behind a classic cross-reference table whose trailer names
// info as /Info when it is not 0.
func formatRecordPDF(info int, objs ...string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offs := make([]int, len(objs))
	for i, body := range objs {
		offs[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offs {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	trailer := fmt.Sprintf("/Size %d /Root 1 0 R", len(objs)+1)
	if info != 0 {
		trailer += fmt.Sprintf(" /Info %d 0 R", info)
	}
	fmt.Fprintf(&buf, "trailer\n<< %s >>\nstartxref\n%d\n%%%%EOF\n", trailer, xref)
	return buf.Bytes()
}

// TestFormatRecordCountsWhatItLeavesOut pins that a validation counts every
// hex string finding the record of format violations leaves out, those the
// checks read again where a string lies included: 150 odd hex strings in
// object 4 fill the record's bound for their class, so the findings of a
// later object are only counted there, and the checks that state a finding
// again for the entry holding it, a document information entry or a property
// list a BDC operator names, read that object again to find them.
func TestFormatRecordCountsWhatItLeavesOut(t *testing.T) {
	t.Parallel()
	odd := "[" + strings.Repeat("<0>", 150) + "]"
	pages := "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"
	cases := []struct {
		name string
		data []byte
		want int
	}{
		{
			// Each /Info string fails once as an object's and once as the
			// text string veraPDF's document information reads again.
			"document information",
			formatRecordPDF(5, "<< /Type /Catalog /Pages 2 0 R /Extra 4 0 R >>", pages,
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>", odd,
				"<< /Title <0> /Author <0> >>"),
			154,
		},
		{
			// The /ActualText fails as the object's, as the property list
			// the operator names, and as its /ActualText read again.
			"property list",
			formatRecordPDF(0, "<< /Type /Catalog /Pages 2 0 R /Extra 4 0 R >>", pages,
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Properties << /P0 5 0 R >> >> /Contents 6 0 R >>", odd,
				"<< /ActualText <414> >>", "<< /Length 17 >>\nstream\n/Span /P0 BDC EMC\nendstream"),
			153,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			r, err := Open(ctx, bytes.NewReader(tc.data), int64(len(tc.data)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			report, err := r.ValidatePDFAReport(ctx, models.PDFA2b)
			if err != nil {
				t.Fatalf("ValidatePDFAReport: %v", err)
			}
			found := 0
			for _, v := range report {
				if v.Specification == "ISO_19005_2" && v.Clause == "6.1.6" && v.TestNumber == 1 {
					found += 1 + v.Omitted
				}
			}
			if found != tc.want {
				t.Errorf("found %d odd hex strings, want %d", found, tc.want)
			}
		})
	}
}
