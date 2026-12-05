package pdf

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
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

// TestFormFields_SaysWhyACalculationGaveNoValue pins that FormFields tells a
// computed value from a stored one: a field whose calculation fails keeps its
// stored value and says why, a field whose calculation runs says nothing, and
// FormData reports the same values without the reasons.
func TestFormFields_SaysWhyACalculationGaveNoValue(t *testing.T) {
	t.Parallel()
	src := hostileFormPDF("/CO [5 0 R 6 0 R]", []string{
		hostileField(true, "135", "10", ""),
		hostileField(true, "t_charge", "7", `AFSimple_Calculate("SUM", new Array ("134", "135"));`),
		hostileField(true, "total", "1", `AFSimple_Calculate("SUM", new Array ("135"));`),
	})
	r := openBytes(t, src)
	defer r.Close()
	fields, err := r.FormFields(context.Background())
	if err != nil {
		t.Fatalf("FormFields: %v", err)
	}
	got := map[string]models.FormField{}
	for _, f := range fields {
		got[f.Name] = f
	}
	if f := got["t_charge"]; f.Value != "7" || f.CalculationError != `script threw TypeError: AFSimple_Calculate: no field "134"` {
		t.Errorf("t_charge = %q, reason %q; want the stored 7 and the missing field named", f.Value, f.CalculationError)
	}
	if f := got["total"]; f.Value != "10" || f.CalculationError != "" {
		t.Errorf("total = %q, reason %q; want 10 and no reason", f.Value, f.CalculationError)
	}
	data, err := r.FormData(context.Background())
	if err != nil {
		t.Fatalf("FormData: %v", err)
	}
	if data["t_charge"] != "7" || data["total"] != "10" {
		t.Errorf("FormData = %v, want t_charge 7 and total 10", data)
	}
}
