package remediation

import (
	"bytes"
	"context"
	"fmt"
	"testing"
)

// hazardPDF builds a page over DeviceRGB content, signed when signed is set,
// and one more object numbered last. A last of 0 adds none.
func hazardPDF(signed bool, last int) []byte {
	const content = "1 0 0 rg 10 10 50 50 re f\n"
	catalog := "<< /Type /Catalog /Pages 2 0 R >>"
	if signed {
		catalog = "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [6 0 R] /SigFlags 3 >> >>"
	}
	bodies := []string{
		catalog,
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Sig /ByteRange [0 1 2 3] /Contents <00> >>",
		"<< /T (s) /FT /Sig /V 5 0 R >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(bodies)+1)
	for i, body := range bodies {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	lastOffset := buf.Len()
	if last > 0 {
		fmt.Fprintf(&buf, "%d 0 obj\n0\nendobj\n", last)
	}
	xrefStart := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(bodies)+1)
	for i := 1; i <= len(bodies); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offsets[i])
	}
	size := len(bodies) + 1
	if last > 0 {
		fmt.Fprintf(&buf, "%d 1\n%010d 00000 n\r\n", last, lastOffset)
		size = last + 1
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", size, xrefStart)
	return buf.Bytes()
}

// TestOutputIntentHazard_OnlyUnderAnIncrementalUpdate pins where
// fixOutputIntent adds no object: a number past ISO 32000-1, Table C.1's
// 8,388,607 objects stops it only when the remediation appends an update to
// a signed file, and a large number alone never does.
func TestOutputIntentHazard_OnlyUnderAnIncrementalUpdate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		signed bool
		last   int
		hazard bool
	}{
		{"unsigned, small", false, 0, false},
		{"unsigned, past a hundred thousand", false, 100_001, false},
		{"unsigned, past the object limit", false, 8_388_608, false},
		{"signed, past a hundred thousand", true, 100_001, false},
		{"signed, past the object limit", true, 8_388_608, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, hazardPDF(tc.signed, tc.last))
			if doc.Rebuilt {
				t.Fatal("control: the fixture parsed through a rebuild")
			}
			hazard := outputIntentHazard(context.Background(), doc)
			if (hazard != "") != tc.hazard {
				t.Fatalf("hazard %q, want one: %v", hazard, tc.hazard)
			}
			fixes, err := fixOutputIntent(context.Background(), alloc, doc, Options{}, nil, "PDF/A-2b")
			if err != nil {
				t.Fatalf("fixOutputIntent: %v", err)
			}
			if added := len(fixes) > 0; added == tc.hazard {
				t.Errorf("fixes %v with hazard %q", fixes, hazard)
			}
		})
	}
}
