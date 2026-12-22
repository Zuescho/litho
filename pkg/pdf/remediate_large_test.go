package pdf

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// deviceRGBPDF builds a page painting in DeviceRGB, which PDF/A covers only
// under an output intent (ISO 19005-2, 6.2.4.3), and filler objects numbered
// 5 to 4 + filler, which an array of the catalog lists, so that every
// rewrite of the file keeps them.
func deviceRGBPDF(filler int) []byte {
	const content = "1 0 0 rg 10 10 50 50 re f\n"
	var refs strings.Builder
	for i := range filler {
		fmt.Fprintf(&refs, "%d 0 R ", 5+i)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Filler [" + refs.String() + "] >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
	}
	for range filler {
		objs = append(objs, "0")
	}
	return buildPDF(objs)
}

// TestRemediatePDFA_OutputIntentPastAHundredThousandObjects pins that a file
// numbering more than 100,000 objects, every one of which its rewrite keeps,
// gets the output intent its DeviceRGB content needs, as a small one does:
// the remediation rewrites the file whole, renumbering every object.
func TestRemediatePDFA_OutputIntentPastAHundredThousandObjects(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	residual := func(data []byte) []string {
		t.Helper()
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer r.Close()
		w := NewWriter(r)
		defer w.Close()
		rep, err := w.RemediatePDFA(ctx, models.PDFA2b)
		if err != nil {
			t.Fatalf("RemediatePDFA: %v", err)
		}
		var rules []string
		for _, v := range rep.ResidualViolations() {
			rules = append(rules, fmt.Sprintf("%s %s t%d", v.Specification, v.Clause, v.TestNumber))
		}
		slices.Sort(rules)
		return rules
	}
	small := residual(deviceRGBPDF(0))
	large := residual(deviceRGBPDF(100_001))
	if !slices.Equal(small, large) {
		t.Errorf("residual of the large file %v, of the small one %v", large, small)
	}
	if slices.ContainsFunc(large, func(rule string) bool { return strings.Contains(rule, " 6.2.4.3 ") }) {
		t.Errorf("the large file still paints DeviceRGB without an output intent: %v", large)
	}
}
