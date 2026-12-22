package schematron

import (
	"context"
	"slices"
	"testing"
	"testing/fstest"
)

// firedRules validates payload against the schema text sch and returns the ids
// of the assertions that fired, in document order.
func firedRules(t *testing.T, sch, payload string) []string {
	t.Helper()
	ctx := context.Background()
	schema, err := Load(ctx, fstest.MapFS{"s.sch": {Data: []byte(sch)}}, "s.sch")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	violations, skipped, err := Validate(ctx, schema, []byte(payload))
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(skipped) > 0 {
		t.Fatalf("skipped %v, want every rule evaluated", skipped)
	}
	var ids []string
	for _, v := range violations {
		ids = append(ids, v.RuleID)
	}
	return ids
}

// TestValidate_RootLetsReadFromTheDocumentRoot pins that the relative path of
// a let declared outside a rule starts at the document root (ISO/IEC
// 19757-3:2016, 5.4.6), also where the variable stands in a predicate.
func TestValidate_RootLetsReadFromTheDocumentRoot(t *testing.T) {
	t.Parallel()

	const schema = `<schema xmlns="http://purl.oclc.org/dsdl/schematron" queryBinding="xslt2">
  <let name="country" value="invoice/seller/country"/>
  <pattern>
    <let name="isSpecial" value="invoice/kind/text() = 'special'"/>
    <rule context="invoice[$country = 'DK']"><assert id="schema-let" test="legal">m</assert></rule>
    <rule context="/invoice[$isSpecial]/seller"><assert id="pattern-let" test="contract">m</assert></rule>
    <rule context="line"><let name="own" value="price"/><assert id="rule-let" test="$own = '2'">m</assert></rule>
  </pattern>
</schema>`
	tests := []struct {
		name, payload string
		want          []string
	}{
		{
			name:    "both conditions hold",
			payload: `<invoice><kind>special</kind><seller><country>DK</country></seller></invoice>`,
			want:    []string{"schema-let", "pattern-let"},
		},
		{
			name:    "neither holds",
			payload: `<invoice><kind>plain</kind><seller><country>FR</country></seller></invoice>`,
		},
		{
			name:    "a let of a rule reads from the node matched",
			payload: `<invoice><line><price>2</price></line><line><price>3</price></line></invoice>`,
			want:    []string{"rule-let"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := firedRules(t, schema, tt.payload); !slices.Equal(got, tt.want) {
				t.Errorf("fired %v, want %v", got, tt.want)
			}
		})
	}
}

// TestValidate_FunctionsWithoutArgumentReadTheContextNode pins that a function
// called with no argument reads the node the rule matched, not the document.
func TestValidate_FunctionsWithoutArgumentReadTheContextNode(t *testing.T) {
	t.Parallel()

	const schema = `<schema xmlns="http://purl.oclc.org/dsdl/schematron" queryBinding="xslt2">
  <pattern>
    <rule context="id">
      <assert id="matches" test="matches(normalize-space(), '^[0-9]{8}$')">m</assert>
      <assert id="string" test="string( ) = '12345678'">m</assert>
      <assert id="length" test="string-length() = 8">m</assert>
      <assert id="number" test="number() = 12345678">m</assert>
      <assert id="name" test="local-name() = 'id'">m</assert>
    </rule>
  </pattern>
</schema>`
	if got := firedRules(t, schema, `<invoice><note>other text</note><id>12345678</id></invoice>`); got != nil {
		t.Errorf("a right value fired %v", got)
	}
	want := []string{"matches", "string", "length", "number"}
	if got := firedRules(t, schema, `<invoice><note>other text</note><id>12</id></invoice>`); !slices.Equal(got, want) {
		t.Errorf("a wrong value fired %v, want %v", got, want)
	}
}

// TestValidate_UpperCaseMapsTheLettersOfTheRule pins that upper-case() maps a
// non-ASCII letter to the capital the rule compares it with.
func TestValidate_UpperCaseMapsTheLettersOfTheRule(t *testing.T) {
	t.Parallel()

	const schema = `<schema xmlns="http://purl.oclc.org/dsdl/schematron" queryBinding="xslt2">
  <pattern>
    <rule context="id"><assert id="upper" test="normalize-space(upper-case(.)) = 'GODKÄND FÖR F-SKATT'">m</assert></rule>
  </pattern>
</schema>`
	for payload, want := range map[string][]string{
		`<a><id>Godkänd för F-skatt</id></a>`: nil,
		`<a><id>GODKÄND FÖR F-SKATT</id></a>`: nil,
		`<a><id>Godkand for F-skatt</id></a>`: {"upper"},
	} {
		if got := firedRules(t, schema, payload); !slices.Equal(got, want) {
			t.Errorf("%s: fired %v, want %v", payload, got, want)
		}
	}
}
