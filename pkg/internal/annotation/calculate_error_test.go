package annotation

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// pdfText escapes script for a PDF literal string (ISO 32000-1, 7.3.4.2).
func pdfText(script string) string {
	return strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(script)
}

// formFields returns the fields ExtractFormFields reports, by name.
func formFields(t *testing.T, doc *document.Document) map[string]models.FormField {
	t.Helper()
	fields, err := ExtractFormFields(context.Background(), doc)
	if err != nil {
		t.Fatalf("ExtractFormFields: %v", err)
	}
	out := make(map[string]models.FormField, len(fields))
	for _, f := range fields {
		out[f.Name] = f
	}
	return out
}

// TestCalculationErrorSaysWhy pins the reason a field reports for each kind
// of calculation that gives no value, and that the field keeps the value the
// document stores; and that a calculation that runs, or leaves its value
// empty, reports none.
func TestCalculationErrorSaysWhy(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, script string
		value        string
		// want is a text the reason holds, "" for no reason.
		want string
	}{
		{"ran", `event.value = this.getField("a").value + "!";`, "stored!", ""},
		{"left null", `event.value = null;`, "kept", ""},
		{"left undefined", `event.value = undefined;`, "kept", ""},
		{"left empty", `var x = 1;`, "kept", ""},
		{"threw", `throw new Error("the total is negative");`, "kept", "script threw Error: the total is negative"},
		{"threw a text", `throw "no total";`, "kept", "script threw no total"},
		{"a global not provided", `event.value = util.printd("mm/dd/yy", 0);`, "kept", "util is not defined"},
		{"a viewer method not provided", `this.resetForm(); event.value = 1;`, "kept", "resetForm is not a function"},
		{"Date", `event.value = new Date().getFullYear();`, "kept", "Date is not defined"},
		{"a name of no field", `event.value = this.getField("nope").value;`, "kept", `the form holds no field "nope"`},
		{"a sum naming no field", `AFSimple_Calculate("SUM", ["a", "nope"]);`, "kept", `AFSimple_Calculate: no field "nope"`},
		{"a regular expression", `event.value = /a+/.test("aa");`, "kept", "unsupported construct: regular expression"},
		{"a syntax error", `event.value = (1;`, "kept", "SyntaxError"},
		{"too long", "event.value = 1" + strings.Repeat(",1", 40000) + ";", "kept", "a script of 80016 bytes, past 65536"},
		{"an event value that throws", `event.value = {toString: function () { throw "no text"; }};`, "kept", "script threw no text"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := formFields(t, calculationPDF(t, pdfText(tc.script)))["b"]
			if f.Value != tc.value {
				t.Errorf("b = %q, want %q", f.Value, tc.value)
			}
			switch {
			case tc.want == "" && f.CalculationError != "":
				t.Errorf("CalculationError = %q, want none", f.CalculationError)
			case !strings.Contains(f.CalculationError, tc.want):
				t.Errorf("CalculationError = %q, want it to hold %q", f.CalculationError, tc.want)
			}
		})
	}
}

// TestCalculationErrorOnlyOnCalculatedFields pins that a field with no
// calculate action, and one whose calculate action the calculation order does
// not list, report no reason: neither was due to run.
func TestCalculationErrorOnlyOnCalculatedFields(t *testing.T) {
	t.Parallel()

	doc := formPDF(t, "/Fields [4 0 R 5 0 R 6 0 R] /CO [5 0 R]",
		textField("plain", "1", ""),
		textField("listed", "2", pdfText(`throw "listed";`)),
		textField("unlisted", "3", pdfText(`throw "unlisted";`)),
	)
	fields := formFields(t, doc)
	if got := fields["listed"].CalculationError; got != "script threw listed" {
		t.Errorf("listed: CalculationError = %q, want %q", got, "script threw listed")
	}
	for _, name := range []string{"plain", "unlisted"} {
		if got := fields[name].CalculationError; got != "" {
			t.Errorf("%s: CalculationError = %q, want none", name, got)
		}
	}
}

// TestCalculationErrorOfASumNamingNoField pins the reason of a sum over a
// name the form does not hold: the field keeps the value the document stores
// and its reason names the missing field.
//
// # Corpus evidence
//
//   - pdfjs issue12716.pdf: t_charge sums the fields 134, 156 and four
//     more, and the form holds 135, 157 and so on; it reports
//     `script threw TypeError: AFSimple_Calculate: no field "134"`.
func TestCalculationErrorOfASumNamingNoField(t *testing.T) {
	t.Parallel()

	doc := formPDF(t, "/Fields [4 0 R 5 0 R 6 0 R] /CO [6 0 R]",
		textField("135", "10", ""),
		textField("157", "20", ""),
		textField("t_charge", "", pdfText(`AFSimple_Calculate("SUM", new Array ("134", "156"));`)),
	)
	f := formFields(t, doc)["t_charge"]
	if f.Value != "" {
		t.Errorf("t_charge = %q, want the stored empty value", f.Value)
	}
	if want := `script threw TypeError: AFSimple_Calculate: no field "134"`; f.CalculationError != want {
		t.Errorf("CalculationError = %q, want %q", f.CalculationError, want)
	}
}

// TestCalculationErrorOfASpentBudget pins that once the calculations of a form
// spend their budget, every field whose calculation was due reports the
// budget, the ones that ran or failed before it included: no computed value is
// kept, and which script ran when the time ran out depends on the machine.
func TestCalculationErrorOfASpentBudget(t *testing.T) {
	t.Parallel()

	for name, spend := range map[string]string{
		"time":   `while (true) {}`,
		"memory": `var s = "ab"; while (true) { s = s + s; }`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			doc := formPDF(t, "/Fields [4 0 R 5 0 R 6 0 R 7 0 R] /CO [4 0 R 5 0 R 6 0 R]",
				textField("ran", "1", pdfText(`event.value = 2;`)),
				textField("threw", "3", pdfText(`throw "before";`)),
				textField("spends", "4", pdfText(spend)),
				textField("plain", "5", ""),
			)
			fields := formFields(t, doc)
			for _, n := range []string{"ran", "threw", "spends"} {
				if got := fields[n].CalculationError; got != reasonBudget {
					t.Errorf("%s: CalculationError = %q, want %q", n, got, reasonBudget)
				}
			}
			if got := fields["plain"].CalculationError; got != "" {
				t.Errorf("plain: CalculationError = %q, want none", got)
			}
			if got := fields["ran"].Value; got != "1" {
				t.Errorf("ran = %q, want the stored %q", got, "1")
			}
		})
	}
}

// TestCalculationErrorOfADocumentScript pins that a document-level script
// that fails is reported nowhere, and that a field script that needs the
// function it was to define reports its own failure.
func TestCalculationErrorOfADocumentScript(t *testing.T) {
	t.Parallel()

	// The document-level script fails before it defines double.
	init := pdfText(`app.alert("hi"); var double = function (x) { return 2 * x; };`)
	doc := formPDF(t, "/Fields [4 0 R] /CO [4 0 R] >> /Names << /JavaScript << /Names [(init) << /S /JavaScript /JS ("+init+") >>] >> >> /PageMode <<",
		textField("total", "1", pdfText(`event.value = double(2);`)),
	)
	f := formFields(t, doc)["total"]
	if f.Value != "1" {
		t.Errorf("total = %q, want the stored %q", f.Value, "1")
	}
	if want := "script threw TypeError: double is not a function"; f.CalculationError != want {
		t.Errorf("CalculationError = %q, want %q", f.CalculationError, want)
	}
}

// TestCalculationErrorIsBounded pins that a reason holds a thrown message and
// a field name cut to warn.MaxShown bytes, of valid UTF-8 with no control
// character, whatever the script throws.
func TestCalculationErrorIsBounded(t *testing.T) {
	t.Parallel()

	for name, script := range map[string]string{
		"a long message":      `throw new Error("é".repeat(4096));`,
		"a long name":         `throw "x".repeat(4096);`,
		"a long field name":   `event.value = this.getField("n".repeat(4096)).value;`,
		"control characters":  `throw "one\nforged line\r\u0000\u001b[31m‮evil end";`,
		"an object thrown":    `throw {toString: function () { while (true) {} }};`,
		"a message not text":  `throw {message: {toString: function () { while (true) {} }}};`,
		"invalid UTF-8 bytes": "throw \"\xff\xfe\";",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := formFields(t, calculationPDF(t, pdfText(script)))["b"]
			r := f.CalculationError
			if r == "" {
				t.Fatal("no reason")
			}
			if len(r) > 3*256 {
				t.Errorf("reason of %d bytes, past three quoted texts of 256", len(r))
			}
			for _, c := range r {
				if c == '�' {
					continue
				}
				if unicode.IsControl(c) || unicode.In(c, unicode.Cf, unicode.Zl, unicode.Zp) {
					t.Errorf("reason %q holds the control character %U", r, c)
				}
			}
			if strings.Contains(r, "one\n") {
				t.Errorf("reason %q passes a line break", r)
			}
		})
	}
}

// TestCalculationErrorTextIsCapped pins that the reasons of one call hold at
// most maxCalculationErrorText bytes, past which every failing field reports
// reasonLeftOut. The scripts are refused before they run and charge nothing,
// so the interpreter's budget does not stop them first.
func TestCalculationErrorTextIsCapped(t *testing.T) {
	t.Parallel()

	const fields = 20000
	scripts := make(map[string]string, fields)
	run := make([]string, 0, fields)
	formData := make(map[string]string, fields)
	for i := range fields {
		name := fmt.Sprintf("f%d", i)
		scripts[name] = strings.Repeat("(", 129+i%64) + "1" + strings.Repeat(")", 129+i%64)
		run = append(run, name)
		formData[name] = "0"
	}
	reasons, err := runCalculations(context.Background(), calculationPDF(t, ""), scripts, run, run, formData)
	if err != nil {
		t.Fatalf("runCalculations: %v", err)
	}
	text, leftOut := 0, 0
	for i, name := range run {
		r := reasons[name]
		switch {
		case r == reasonLeftOut:
			leftOut++
		case r == "":
			t.Fatalf("%s: no reason", name)
		case leftOut > 0:
			t.Fatalf("%s, number %d: a full reason after one left out", name, i)
		default:
			text += len(r)
		}
	}
	if text > maxCalculationErrorText {
		t.Errorf("the reasons hold %d bytes, past %d", text, maxCalculationErrorText)
	}
	if leftOut == 0 {
		t.Errorf("no reason left out over %d bytes", text)
	}
}
