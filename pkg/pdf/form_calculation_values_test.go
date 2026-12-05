package pdf

import (
	"context"
	"testing"
)

// TestFormFields_CalculatesAfterSetFormField pins the value FormFields reports
// for a calculated field once its inputs are set by SetFormField, which runs
// no calculation: Acrobat's AFSimple_Calculate and AFMakeNumber compute it from
// the new inputs, the decimal comma read, in the order /CO gives, rather than
// the stale value the document stores.
func TestFormFields_CalculatesAfterSetFormField(t *testing.T) {
	t.Parallel()
	widget := func(name, value, script string) string {
		f := hostileField(true, name, value, script)
		return f[:len(f)-2] + " /Subtype /Widget /Rect [0 0 100 20] /DA (/Helv 10 Tf 0 g) >>"
	}
	src := hostileFormPDF("/CO [6 0 R 7 0 R] /DR << /Font << /Helv << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >>", []string{
		widget("qty", "1", ""),
		widget("price", "1", ""),
		widget("line", "1", `AFSimple_Calculate("PRD", new Array ("qty", "price"));`),
		widget("total", "1", `event.value = AFMakeNumber(getField("line").value) * 1.2;`),
	})
	out := writeQueued(t, src, func(w *Writer) {
		w.SetFormField("qty", "3")
		w.SetFormField("price", "2,50")
	})
	r := openBytes(t, out)
	defer r.Close()
	fields, err := r.FormFields(context.Background())
	if err != nil {
		t.Fatalf("FormFields: %v", err)
	}
	got := map[string]string{}
	for _, f := range fields {
		got[f.Name] = f.Value
	}
	want := map[string]string{"qty": "3", "price": "2,50", "line": "7.5", "total": "9"}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %q, want %q", name, got[name], w)
		}
	}
}
