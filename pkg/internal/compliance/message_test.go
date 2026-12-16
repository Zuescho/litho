package compliance

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// profileMessage is one rule's error message as a committed veraPDF profile
// states it.
type profileMessage struct {
	message   string
	arguments int
}

// readProfileMessages returns the error message of every rule of the
// committed veraPDF profiles, keyed by specification, clause and test
// number, and the keys two profiles give different messages.
func readProfileMessages(t *testing.T) (map[[3]string]profileMessage, map[[3]string]bool) {
	t.Helper()
	type xmlProfile struct {
		Rules []struct {
			ID struct {
				Specification string `xml:"specification,attr"`
				Clause        string `xml:"clause,attr"`
				TestNumber    string `xml:"testNumber,attr"`
			} `xml:"id"`
			Message   string   `xml:"error>message"`
			Arguments []string `xml:"error>arguments>argument"`
		} `xml:"rules>rule"`
	}
	files, err := filepath.Glob(filepath.Join("profiles", "PDF_*", "*.xml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no profiles found: %v", err)
	}
	messages := make(map[[3]string]profileMessage)
	conflicts := make(map[[3]string]bool)
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // A committed profile of the package.
		if err != nil {
			t.Fatal(err)
		}
		var p xmlProfile
		if err := xml.Unmarshal(data, &p); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, r := range p.Rules {
			key := [3]string{r.ID.Specification, r.ID.Clause, r.ID.TestNumber}
			m := profileMessage{message: strings.Join(strings.Fields(r.Message), " "), arguments: len(r.Arguments)}
			if prev, ok := messages[key]; ok && prev != m {
				conflicts[key] = true
			}
			messages[key] = m
		}
	}
	return messages, conflicts
}

// generatedRules returns every rule cmd/gen-rules generates: those of the
// PDF/A and PDF/UA profiles and the ISO/TS 32005 Table 5 entries.
func generatedRules() []Rule {
	var rules []Rule
	for _, set := range [][]Rule{
		PDFA1aRules(), PDFA1bRules(), PDFA2aRules(), PDFA2bRules(), PDFA2uRules(),
		PDFA3aRules(), PDFA3bRules(), PDFA3uRules(), PDFA4Rules(), PDFA4eRules(),
		PDFA4fRules(), PDFUA1Rules(), PDFUA2Rules(),
	} {
		rules = append(rules, set...)
	}
	for _, e := range iso32005Entries {
		rules = append(rules, e.Rule)
	}
	return rules
}

// TestViolationCarriesTheProfileMessage pins that a violation of every
// generated rule whose message takes no argument carries, as its message,
// the message of the veraPDF profile the rule comes from, whatever its
// check states; and that a violation of a rule whose message takes
// arguments, or whose profiles disagree on its message, carries none
// unless its check gives the values.
func TestViolationCarriesTheProfileMessage(t *testing.T) {
	messages, conflicts := readProfileMessages(t)
	plain, withArgs := 0, 0
	for _, r := range generatedRules() {
		key := [3]string{r.Specification, r.Clause, strconv.Itoa(r.TestNumber)}
		want, ok := messages[key]
		if !ok {
			t.Errorf("%s %s t%d: no profile states it", r.Specification, r.Clause, r.TestNumber)
			continue
		}
		got := Violation{Rule: r, Context: "anywhere"}.Structured().Message
		switch {
		case conflicts[key]:
			if got != "" {
				t.Errorf("%s %s t%d: profiles disagree, message %q", r.Specification, r.Clause, r.TestNumber, got)
			}
		case want.arguments == 0:
			plain++
			if got != want.message {
				t.Errorf("%s %s t%d: message %q, want %q", r.Specification, r.Clause, r.TestNumber, got, want.message)
			}
		default:
			withArgs++
			if got != "" {
				t.Errorf("%s %s t%d: message %q without values", r.Specification, r.Clause, r.TestNumber, got)
			}
		}
	}
	if plain == 0 || withArgs == 0 {
		t.Errorf("checked %d rules without arguments and %d with", plain, withArgs)
	}
}

// TestExtraRulesCarryNoMessage pins that the rules no veraPDF profile
// states carry no message: litho writes none of its own.
func TestExtraRulesCarryNoMessage(t *testing.T) {
	for _, r := range []Rule{
		Rule_invoice_AFArrayPresent, Rule_invoice_PDFA3Base, Rule_cii_WellFormed,
		Rule_cii_sch_Warning, Rule_invoice_VersionNonSpec,
	} {
		if got := (Violation{Rule: r}).Structured().Message; got != "" {
			t.Errorf("%s %s t%d: message %q", r.Specification, r.Clause, r.TestNumber, got)
		}
	}
}

func TestViolationMessageFillsValues(t *testing.T) {
	header := Rule_19005_2_6_1_2_t01
	tests := []struct {
		name   string
		values []any
		want   string
	}{
		{"header and offset", []any{"%PDF-2.0", 0}, "File header %PDF-2.0 (offset = 0) starts at non-zero offset or does not match the pattern %PDF-1.n, where 'n' is a single digit number between 0 and 7"},
		{"no values", nil, ""},
		{"too few values", []any{"%PDF-2.0"}, ""},
		{"too many values", []any{"%PDF-2.0", 0, 1}, ""},
		{"a value veraPDF would not print so", []any{"%PDF-2.0", 1e30}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := Violation{Rule: header, values: tc.values}
			if got := v.Structured().Message; got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestArgumentText pins the writing of argument values against veraPDF's
// reports.
//
// # Corpus evidence
//
//   - verapdf: "(ViewerPreferences = null, DisplayDocTitle = null)",
//     "Differences = false", "Real value 60000 out of range", "Real value
//     60000.1 out of range", "with value 0.399994 other than 1.0", "Glyph
//     width 277.83203125", "Info /Keywords = \"\"", "Annotation type
//     FREETEXT".
func TestArgumentText(t *testing.T) {
	tests := []struct {
		in   any
		want string
		ok   bool
	}{
		{nil, "null", true},
		{false, "false", true},
		{true, "true", true},
		{60000, "60000", true},
		{int64(-3), "-3", true},
		{60000.0, "60000", true},
		{60000.1, "60000.1", true},
		{0.399994, "0.399994", true},
		{277.83203125, "277.83203125", true},
		{-0.0, "0", true},
		{1e-7, "", false},
		{1e21, "", false},
		{"", `""`, true},
		{"Info", "Info", true},
		{"\xff", "", false},
		{ast.PdfName("FREETEXT"), "FREETEXT", true},
		{[]int{1}, "", false},
	}
	for _, tc := range tests {
		got, ok := argumentText(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("argumentText(%#v) = %q, %v, want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFillMessage(t *testing.T) {
	if got, want := fillMessage("a %1 b %2 %PDF %3 %1", []string{"x", "y"}), "a x b y %PDF %3 x"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := fillMessage("value %1", []string{"%2"}), "value %2"; got != want {
		t.Errorf("a value is not read again: got %q, want %q", got, want)
	}
}

// TestFlavourMessagesFollowTheirProfile pins that a violation of a rule
// whose profiles word its message differently carries the message of the
// profile its run validated against, and that every such rule has the
// message of each profile that states it.
func TestFlavourMessagesFollowTheirProfile(t *testing.T) {
	_, conflicts := readProfileMessages(t)
	files, err := filepath.Glob(filepath.Join("profiles", "PDF_*", "*.xml"))
	if err != nil {
		t.Fatal(err)
	}
	byKey := make(map[[3]string]Rule)
	for _, r := range generatedRules() {
		byKey[[3]string{r.Specification, r.Clause, strconv.Itoa(r.TestNumber)}] = r
	}
	checked := 0
	for _, f := range files {
		// PDFA-2B.xml names PDF/A-2b, PDFUA-1.xml PDF/UA-1.
		base := strings.TrimSuffix(filepath.Base(f), ".xml")
		if strings.HasPrefix(base, "ISO-") {
			continue
		}
		family, level, _ := strings.Cut(base, "-")
		flavour := "PDF/" + strings.TrimPrefix(family, "PDF") + "-" + level[:1] + strings.ToLower(level[1:])
		data, err := os.ReadFile(f) //nolint:gosec // A committed profile of the package.
		if err != nil {
			t.Fatal(err)
		}
		var p struct {
			Rules []struct {
				ID struct {
					Specification string `xml:"specification,attr"`
					Clause        string `xml:"clause,attr"`
					TestNumber    string `xml:"testNumber,attr"`
				} `xml:"id"`
				Message   string   `xml:"error>message"`
				Arguments []string `xml:"error>arguments>argument"`
			} `xml:"rules>rule"`
		}
		if err := xml.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Rules {
			key := [3]string{r.ID.Specification, r.ID.Clause, r.ID.TestNumber}
			if !conflicts[key] {
				continue
			}
			rule, ok := byKey[key]
			if !ok {
				t.Fatalf("%v: not generated", key)
			}
			values, texts := make([]any, len(r.Arguments)), make([]string, len(r.Arguments))
			for i := range values {
				values[i], texts[i] = "X", "X"
			}
			want := fillMessage(strings.Join(strings.Fields(r.Message), " "), texts)
			got := Violation{Rule: rule, flavour: flavour, values: values}.Structured().Message
			if got != want {
				t.Errorf("%v at %s: message %q, want %q", key, flavour, got, want)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Error("no rule whose profiles disagree was checked")
	}
}
