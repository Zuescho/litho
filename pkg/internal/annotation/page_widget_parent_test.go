package annotation

import (
	"context"
	"reflect"
	"testing"
)

// TestPageWidgetsAreFieldsAsPdfjsReadsThem pins that a widget a page lists,
// which no walk from a root of the form reaches, is a field when it or an
// ancestor on its /Parent chain states /FT, named from the /T entries of the
// chain and typed by the nearest /FT, as pdf.js reads it: whatever its
// /Parent points at above, a font, the page tree, or another widget whose
// /Kids do not list it. A widget that states no /FT up its chain is
// decoration and is not listed.
func TestPageWidgetsAreFieldsAsPdfjsReadsThem(t *testing.T) {
	t.Parallel()

	ctx, doc := widgetDoc(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R 6 0 R 7 0 R 8 0 R 9 0 R] >>",
		// 4: a font a producer pointed /Parent at.
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		// 5: a text widget whose /Parent is the font.
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 4 0 R /T (a) /FT /Tx /V (1) >>",
		// 6: a widget with no name or type whose /Parent is the page tree.
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 2 0 R >>",
		// 7: a named text widget whose /Parent is 6.
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 6 0 R /T (b) /FT /Tx >>",
		// 8: a widget naming 7 as its parent, which 7's absent /Kids does
		// not list, typed by 7.
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 7 0 R /T (c) >>",
		// 9: decoration: no /FT on it or above it.
		"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 6 0 R /T (d) >>",
	})
	fields, err := ExtractFormFields(ctx, doc)
	if err != nil {
		t.Fatalf("ExtractFormFields: %v", err)
	}
	got := map[string]string{}
	for _, f := range fields {
		got[f.Name] = string(f.Type) + ":" + f.Value
		if len(f.Widgets) != 1 {
			t.Errorf("%s shows %d widgets, want 1", f.Name, len(f.Widgets))
		}
	}
	want := map[string]string{"a": "text:1", "b": "text:", "b.c": "text:"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("listing = %v, want %v", got, want)
	}
	data, err := ExtractFormData(context.Background(), doc)
	if err != nil || len(data) != 1 || data[0].Name != "a" || data[0].Value != "1" {
		t.Errorf("ExtractFormData = %+v, %v; want a=1", data, err)
	}
}
