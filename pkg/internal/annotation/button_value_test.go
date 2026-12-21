package annotation

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// buttonFields lists the values ExtractFormFields reads in the form objs
// assembles, by field name.
func buttonFields(t *testing.T, objs []string) map[string]string {
	t.Helper()
	data := assembleFormPDF(objs)
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	fields, err := ExtractFormFields(context.Background(), doc)
	if err != nil {
		t.Fatalf("ExtractFormFields: %v", err)
	}
	got := make(map[string]string, len(fields))
	for _, f := range fields {
		got[f.Name] = f.Value
	}
	return got
}

// TestNamelessKidValueYieldsToItsField pins that a /V on a kid with no /T,
// a widget of its field, does not override the field's own /V, and stands
// only where the field states none.
//
// # Corpus evidence
//
//   - pdfjs bug1722036.pdf: field "1" holds /No, its widget a stale /Off, and
//     the reader reported Off, as it still did once the field was set.
func TestNamelessKidValueYieldsToItsField(t *testing.T) {
	t.Parallel()

	got := buttonFields(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 6 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [5 0 R 7 0 R] >>",
		"<< /FT /Btn /Ff 49152 /T (stated) /V /No /Kids [5 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /Parent 4 0 R /V /Off /AS /No /Rect [0 0 10 10] /AP << /N << /No 8 0 R /Off 8 0 R >> >> >>",
		"<< /FT /Btn /T (unstated) /Kids [7 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /Parent 6 0 R /V /Yes /AS /Yes /Rect [0 0 10 10] /AP << /N << /Yes 8 0 R /Off 8 0 R >> >> >>",
		"<< /Length 0 >>\nstream\n\nendstream",
	})
	if got["stated"] != "No" {
		t.Errorf("stated = %q, want its field's No", got["stated"])
	}
	if got["unstated"] != "Yes" {
		t.Errorf("unstated = %q, want its widget's Yes", got["unstated"])
	}
}

// TestEmptyNameButtonValueReadsOff pins that a check box whose /V is the
// empty name, which names no state a widget shows (ISO 32000-1, 12.7.4.2.3),
// reports Off.
//
// # Corpus evidence
//
//   - pdfjs bug1720411.pdf, bug1778692.pdf, issue14021.pdf: carry check boxes
//     whose /V is the empty name and whose widgets show Off; the reader
//     reported "".
func TestEmptyNameButtonValueReadsOff(t *testing.T) {
	t.Parallel()

	got := buttonFields(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /FT /Btn /T (box) /V / /AS /Off /Rect [0 0 10 10] /AP << /N << /Yes 5 0 R /Off 5 0 R >> >> >>",
		"<< /Length 0 >>\nstream\n\nendstream",
	})
	if got["box"] != "Off" {
		t.Errorf("box = %q, want Off", got["box"])
	}
}
