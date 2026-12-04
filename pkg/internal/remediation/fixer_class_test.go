package remediation

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRemediateRepairsEveryFlaggedPagePastTheCap pins that a remediation
// repairs every page a rule flags, when the rule fails more often than
// validation keeps: group-cs reads the page of each violation of ISO 19005-2,
// 6.2.10 t2 it is given, and validation keeps the first 100 violations of a
// rule. With [fixerClass], validation keeps one violation of each page past
// that cap, so the 150 pages that paint transparency with no blending colour
// space each receive a transparency group.
func TestRemediateRepairsEveryFlaggedPagePastTheCap(t *testing.T) {
	const pages = 150
	bodies := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		"<< /Length 22 >>\nstream\n/G0 gs 0 0 10 10 re f\nendstream",
		"<< /ExtGState << /G0 << /ca 0.5 >> >> >>",
	}
	kids := ""
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", len(bodies)+1+i)
	}
	bodies[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, pages)
	first := len(bodies) + 1
	for range pages {
		bodies = append(bodies, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 3 0 R /Resources 4 0 R >>")
	}
	doc, alloc := newTestDoc(t, buildStructPDF(bodies...))

	report, err := RemediatePDFA(context.Background(), doc, alloc, models.PDFA2b, Options{})
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	flagged := 0
	for _, e := range report.Residual {
		if v, ok := e.(compliance.Violation); ok && v.Rule == compliance.Rule_19005_2_6_2_10_t02 {
			flagged++
		}
	}
	if flagged != 0 {
		t.Errorf("%d violations of 6.2.10 t2 left as residuals, want none", flagged)
	}
	for i := range pages {
		page := pendingDict(t, alloc, first+i)
		group, ok := page["Group"].(ast.PdfDict)
		if !ok || group["CS"] == nil {
			t.Fatalf("page %d: /Group %v, want a transparency group with a blending colour space", i+1, page["Group"])
		}
	}
}
