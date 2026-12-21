package annotation

import (
	"context"
	"testing"
)

// TestExtractFormFieldsListsAKidWithoutParentOnce pins that a widget the
// /Kids of a listed field hold is read as a node of that field, though its
// own dictionary names no /Parent, and that a value the tree gives a node
// with child fields is no field of its own.
//
// The pages were read for fields /Fields does not list, and such a widget,
// the root of its own /Parent chain, was read again as a field of its own
// under its partial name; the group's /V then stood as a second entry.
//
// # Corpus evidence
//
//   - pdfjs issue15096.pdf: the radio group Group1 lists two kids, each
//     /T (Group1) with no /Parent, and the group was listed as
//     "Group1.Group1" and as "Group1".
//   - pdfjs bug1844572.pdf, annotation-choice-widget.pdf: a root node with
//     child fields and an empty /V was listed as a field of the XFA type.
func TestExtractFormFieldsListsAKidWithoutParentOnce(t *testing.T) {
	t.Parallel()

	doc := objectsPDF(t, map[int]string{
		1: "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>",
		2: "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		3: "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [5 0 R 6 0 R] >>",
		4: "<< /FT /Btn /Ff 49152 /T (Group) /V /B /Kids [5 0 R 6 0 R] >>",
		5: "<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 49152 /T (Group) /AS /B /V /B /Rect [0 0 10 10] /AP << /N << /B 7 0 R /Off 7 0 R >> >> >>",
		6: "<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 49152 /T (Group) /AS /Off /Rect [20 0 30 10] /AP << /N << /A 7 0 R /Off 7 0 R >> >> >>",
		7: "<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length 0 >>\nstream\n\nendstream",
	})
	fields, err := ExtractFormFields(context.Background(), doc)
	if err != nil {
		t.Fatalf("ExtractFormFields: %v", err)
	}
	if len(fields) != 1 || fields[0].Name != "Group.Group" || len(fields[0].Widgets) != 2 {
		t.Fatalf("listed %+v, want the one field Group.Group with its two widgets", fields)
	}
}
