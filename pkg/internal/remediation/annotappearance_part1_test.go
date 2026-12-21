package remediation

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestFixAnnotAppearanceLeavesMarkupAloneUnderPart1 pins that a PDF/A-1
// remediation gives an appearance to the widget that needs one and leaves a
// markup annotation beside it as it is.
//
// ISO 19005-1 requires an appearance of a widget alone (6.9 t2); its 6.5.3
// tests constrain an /AP that is present. The fixer runs for the widget, and a
// blank form given to the PolyLine on the way erased the line viewers draw
// from its /Vertices (ISO 32000-1, 12.5.6.9), with no rule asking for it.
func TestFixAnnotAppearanceLeavesMarkupAloneUnderPart1(t *testing.T) {
	t.Parallel()

	pdf := buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [5 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R 5 0 R] >>",
		"<< /Type /Annot /Subtype /PolyLine /Rect [10 10 200 60] /Vertices [20 20 60 40 100 20] /F 4 >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [10 700 200 720] /F 4 >>",
	)
	doc, alloc := newTestDoc(t, pdf)
	if _, err := fixAnnotAppearance(context.Background(), alloc, doc, Options{}, nil, "PDF/A-1b"); err != nil {
		t.Fatalf("fixAnnotAppearance: %v", err)
	}
	if queued, ok := alloc.Pending()[4].(ast.PdfDict); ok {
		if _, gained := queued["AP"]; gained {
			t.Error("the PolyLine was given an appearance PDF/A-1 does not ask for")
		}
	}
	queued, ok := alloc.Pending()[5].(ast.PdfDict)
	if !ok {
		t.Fatal("the widget was not rewritten")
	}
	if _, gained := queued["AP"]; !gained {
		t.Error("the widget gained no appearance; ISO 19005-1, 6.9 t2 requires one")
	}
}
