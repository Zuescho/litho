package remediation

import (
	"context"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestFixLinkContents pins that a Link with no /Contents takes the text
// shown inside its rectangle, or its URI over no text (ISO 14289-1, 7.18.5),
// and that a Link already described, one with nothing to describe it by and
// any PDF/UA-2 run are left alone.
func TestFixLinkContents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	const body = "BT /F1 10 Tf 100 700 Td (Read the docs) Tj ET"
	pdf := buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R"+
			" /Resources << /Font << /F1 5 0 R >> >> /Annots [6 0 R 7 0 R 8 0 R 9 0 R] >>",
		"<< /Length "+strconv.Itoa(len(body))+" >>\nstream\n"+body+"\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Annot /Subtype /Link /Rect [95 695 200 715] /A << /S /URI /URI (https://example.com/docs) >> >>",
		"<< /Type /Annot /Subtype /Link /Rect [300 100 400 120] /A << /S /URI /URI (https://example.com/) >> >>",
		"<< /Type /Annot /Subtype /Link /Rect [300 200 400 220] /Dest [3 0 R /Fit] >>",
		"<< /Type /Annot /Subtype /Link /Rect [95 695 200 715] /Contents (Kept) >>",
	)
	want := map[int]string{6: "Read the docs", 7: "https://example.com/", 8: "", 9: "Kept"}

	doc, alloc := newTestDoc(t, pdf)
	descs, err := fixLinkContents(ctx, alloc, doc, Options{}, nil, "PDF/UA-1")
	if err != nil {
		t.Fatalf("fixLinkContents: %v", err)
	}
	if len(descs) != 1 {
		t.Fatalf("descriptions = %v, want one", descs)
	}
	for objNum, w := range want {
		annot := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: objNum})
		got, _ := annot["Contents"].(ast.PdfString)
		if document.DecodePdfString(got) != w {
			t.Errorf("annotation %d /Contents = %q, want %q", objNum, document.DecodePdfString(got), w)
		}
	}

	doc2, alloc2 := newTestDoc(t, pdf)
	if descs, err := fixLinkContents(ctx, alloc2, doc2, Options{}, nil, "PDF/UA-2"); err != nil || descs != nil {
		t.Errorf("PDF/UA-2: descriptions = %v, err = %v, want none", descs, err)
	}
}
