package annotation

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// formPDF builds a one-page document whose interactive form is acroForm, the
// body of its dictionary, over the field objects fields, numbered from 4 on.
func formPDF(t *testing.T, acroForm string, fields ...string) *document.Document {
	t.Helper()

	objs := append([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << " + acroForm + " >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	}, fields...)
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	data := buf.Bytes()
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// textField is the body of a text field named name storing value, whose
// calculate action runs script when script is not empty.
func textField(name, value, script string) string {
	s := "<< /FT /Tx /T (" + name + ") /V (" + value + ")"
	if script != "" {
		s += " /AA << /C << /S /JavaScript /JS (" + script + ") >> >>"
	}
	return s + " >>"
}

// formValues returns the values ExtractFormFields reports, by name.
func formValues(t *testing.T, doc *document.Document) map[string]string {
	t.Helper()
	fields, err := ExtractFormFields(context.Background(), doc)
	if err != nil {
		t.Fatalf("ExtractFormFields: %v", err)
	}
	got := map[string]string{}
	for _, f := range fields {
		got[f.Name] = f.Value
	}
	return got
}

// TestCalculationsRunInTheCalculationOrder pins that a form's /CO decides
// which calculate actions run and in what order (ISO 32000-1, 12.7.2, Table
// 218): each field it lists runs once, in its order, on the values the pass
// has reached, and a field it does not list keeps its stored value.
func TestCalculationsRunInTheCalculationOrder(t *testing.T) {
	t.Parallel()

	add := func(from string) string {
		return `event.value = AFMakeNumber\(getField\("` + from + `"\).value\) + 1;`
	}
	tests := []struct {
		name string
		co   string
		want map[string]string
	}{
		// total reads sub, which runs first and reads n.
		{"listed order", "[5 0 R 6 0 R]", map[string]string{"sub": "11", "total": "12", "unlisted": "0"}},
		// total runs on the stored sub, then sub computes.
		{"reversed", "[6 0 R 5 0 R]", map[string]string{"sub": "11", "total": "2", "unlisted": "0"}},
		// A field listed three times runs once.
		{"repeated", "[5 0 R 5 0 R 5 0 R]", map[string]string{"sub": "11", "total": "0", "unlisted": "0"}},
		// Entries that name no field with a calculation are skipped.
		{"strays", "[4 0 R 99 0 R << /T (x) >> 5 0 R]", map[string]string{"sub": "11", "total": "0", "unlisted": "0"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := formPDF(t, "/Fields [4 0 R 5 0 R 6 0 R 7 0 R] /CO "+tc.co,
				textField("n", "10", ""),
				textField("sub", "1", add("n")),
				textField("total", "0", add("sub")),
				textField("unlisted", "0", add("n")),
			)
			got := formValues(t, doc)
			for name, want := range tc.want {
				if got[name] != want {
					t.Errorf("%s = %q, want %q (all: %v)", name, got[name], want, got)
				}
			}
		})
	}
}

// TestCalculationsWithoutAnOrderRunInDocumentOrder pins the leniency for a
// form with calculate actions and no /CO: every one runs, in document order.
func TestCalculationsWithoutAnOrderRunInDocumentOrder(t *testing.T) {
	t.Parallel()

	doc := formPDF(t, "/Fields [4 0 R 5 0 R 6 0 R]",
		textField("n", "10", ""),
		textField("sub", "1", `event.value = AFMakeNumber\(getField\("n"\).value\) * 2;`),
		textField("total", "0", `AFSimple_Calculate\("SUM", "n, sub"\);`),
	)
	got := formValues(t, doc)
	if got["sub"] != "20" || got["total"] != "30" {
		t.Errorf("sub, total = %q, %q, want 20, 30", got["sub"], got["total"])
	}
}

// TestCalculationsFeedingEachOtherRunOnce pins that fields whose calculations
// read each other run one pass, as a viewer runs one after a change, rather
// than until they settle, which they never would.
func TestCalculationsFeedingEachOtherRunOnce(t *testing.T) {
	t.Parallel()

	doc := formPDF(t, "/Fields [4 0 R 5 0 R] /CO [4 0 R 5 0 R 4 0 R 5 0 R]",
		textField("a", "1", `event.value = AFMakeNumber\(getField\("b"\).value\) + 1;`),
		textField("b", "1", `event.value = AFMakeNumber\(getField\("a"\).value\) + 1;`),
	)
	got := formValues(t, doc)
	if got["a"] != "2" || got["b"] != "3" {
		t.Errorf("a, b = %q, %q, want 2, 3", got["a"], got["b"])
	}
}

// TestCalculationsSumAParentsFields pins that a name designating a
// non-terminal field stands for its terminal descendants in
// AFSimple_Calculate, and that a script assigning another field's value sets
// it, as Acrobat does.
func TestCalculationsSumAParentsFields(t *testing.T) {
	t.Parallel()

	doc := formPDF(t, "/Fields [4 0 R 7 0 R 8 0 R] /CO [7 0 R 8 0 R]",
		"<< /T (row) /Kids [5 0 R 6 0 R] >>",
		"<< /FT /Tx /T (a) /V (1,5) /Parent 4 0 R >>",
		"<< /FT /Tx /T (b) /V (2) /Parent 4 0 R >>",
		textField("total", "0", `AFSimple_Calculate\("SUM", new Array \("row"\)\);`),
		textField("copy", "", `getField\("row.b"\).value = 7; event.target.value = getField\("total"\).value;`),
	)
	got := formValues(t, doc)
	want := map[string]string{"row.a": "1,5", "row.b": "7", "total": "3.5", "copy": "3.5"}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %q, want %q (all: %v)", name, got[name], w, got)
		}
	}
	if strings.Contains(fmt.Sprint(got), "row:") {
		t.Errorf("the parent is reported as a field: %v", got)
	}
}

// TestCalculationOfNullKeepsTheValue pins that a calculation leaving
// event.value null, which AFMakeNumber returns for an empty field, keeps the
// field's value rather than reporting the text "null".
func TestCalculationOfNullKeepsTheValue(t *testing.T) {
	t.Parallel()

	doc := formPDF(t, "/Fields [4 0 R 5 0 R] /CO [5 0 R]",
		textField("empty", "", ""),
		textField("total", "5", `event.value = AFMakeNumber\(getField\("empty"\).value\);`),
	)
	if got := formValues(t, doc)["total"]; got != "5" {
		t.Errorf("total = %q, want the stored 5", got)
	}
}
