package annotation

import (
	"fmt"
	"reflect"
	"testing"
)

// TestWidgetOnAParentCycleIsListedOnce pins that the climb from a page widget
// counts the widget itself on its /Parent chain: a chain that leads back to
// the widget stops on the field above it, so the widget is listed once, under
// the name its partial names give from that field down, as pdf.js names it.
// Climbing until the widget's own parent was met again stopped on the widget,
// and listed it a second time under its own partial name, or alone under it.
func TestWidgetOnAParentCycleIsListedOnce(t *testing.T) {
	t.Parallel()

	head := []string{
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [%s] >>",
	}
	page := func(catalog, annots string, objs ...string) []string {
		return append([]string{catalog, head[0], fmtAnnots(head[1], annots)}, objs...)
	}
	cases := map[string]struct {
		objs []string
		want []string
	}{
		"a field whose /Parent is its widget, in /Fields": {page(
			"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>", "5 0 R",
			"<< /T (p) /Parent 5 0 R /Kids [4 0 R 5 0 R] >>",
			"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 4 0 R /T (k) /FT /Tx /V (1) >>",
		), []string{"p.k"}},
		"a two-field loop through the widget, page only": {page(
			"<< /Type /Catalog /Pages 2 0 R >>", "5 0 R",
			"<< /T (p) /FT /Tx /Parent 5 0 R /Kids [5 0 R] >>",
			"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 4 0 R /T (k) /V (1) >>",
		), []string{"p.k"}},
		"a three-field loop through the widget, page only": {page(
			"<< /Type /Catalog /Pages 2 0 R >>", "6 0 R",
			"<< /T (a) /FT /Tx /Parent 6 0 R /Kids [5 0 R] >>",
			"<< /T (b) /Parent 4 0 R /Kids [6 0 R] >>",
			"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent 5 0 R /T (k) /V (1) >>",
		), []string{"a.b.k"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, doc := widgetDoc(t, tc.objs)
			fields, err := ExtractFormFields(ctx, doc)
			if err != nil {
				t.Fatalf("ExtractFormFields: %v", err)
			}
			var got []string
			for _, f := range fields {
				got = append(got, f.Name)
				if len(f.Widgets) != 1 {
					t.Errorf("%s shows %d widgets, want 1", f.Name, len(f.Widgets))
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("listing = %q, want %q", got, tc.want)
			}
		})
	}
}

// fmtAnnots fills the page template with its /Annots entries.
func fmtAnnots(template, annots string) string {
	return fmt.Sprintf(template, annots)
}
