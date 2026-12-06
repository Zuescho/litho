package mutations

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestSetFormFieldRegistersTheFieldRootNotWhatParentNames pins that a field
// found only through its page widget is registered in /Fields by the
// outermost node of the field tree on its /Parent chain: the widget itself
// when its /Parent is a font, and the named field above it when the node
// above that is a widget that names no field, never the font or the page
// tree a producer pointed /Parent at (ISO 32000-1, 12.7.2).
func TestSetFormFieldRegistersTheFieldRootNotWhatParentNames(t *testing.T) {
	t.Parallel()

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R 6 0 R 7 0 R 8 0 R] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 4 0 R /T (a) /FT /Tx /V (1) >>",
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 2 0 R >>",
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 6 0 R /T (b) /FT /Tx >>",
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 7 0 R /T (c) >>",
	}
	for name, want := range map[string]int{"a": 5, "b.c": 7} {
		ctx, doc, alloc := setFormDoc(t, objs)
		if err := SetFormField(ctx, alloc, doc, name, "2", FieldOptions{}); err != nil {
			t.Fatalf("SetFormField(%s): %v", name, err)
		}
		fields, _ := pendingAcroForm(t, ctx, doc, alloc)["Fields"].(ast.PdfArray)
		if len(fields) != 1 || fields[0] != (ast.PdfIndirectRef{ObjectNum: want}) {
			t.Errorf("SetFormField(%s) registered %v, want [%d 0 R]", name, fields, want)
		}
	}
}
