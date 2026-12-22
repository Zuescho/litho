package schematron

import (
	"context"
	"errors"
	"slices"
	"strings"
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

// TestValidate_RootLetsTakeTheBranchOfTheDocument pins the conditional value of
// a let declared outside a rule (XPath 2.0, 3.8), a chain included, in a rule
// context and in an assertion, and the substring step PEPPOL writes in one.
func TestValidate_RootLetsTakeTheBranchOfTheDocument(t *testing.T) {
	t.Parallel()

	const schema = `<schema xmlns="http://purl.oclc.org/dsdl/schematron" queryBinding="xslt2">
  <let name="country" value="if (/a/tax[id/@scheme = 'VA']/substring(id, 1, 2)) then upper-case(/a/tax[id/@scheme = 'VA']/substring(id, 1, 2)) else if (/a/country) then (if (/a/country = 'else') then 'YY' else /a/country) else 'XX'"/>
  <pattern>
    <rule context="a[$country = 'NO']"><assert id="norway" test="false()">m</assert></rule>
    <rule context="a"><assert id="known" test="$country != 'XX'">m</assert></rule>
  </pattern>
</schema>`
	for payload, want := range map[string][]string{
		`<a><tax><id scheme="FC">SE1</id></tax><tax><id scheme="VA">no1</id></tax><country>SE</country></a>`: {"norway"},
		`<a><tax><id scheme="FC">NO1</id></tax><country>SE</country></a>`:                                    nil,
		`<a><country>NO</country></a>`: {"norway"},
		`<a/>`:                         {"known"},
	} {
		if got := firedRules(t, schema, payload); !slices.Equal(got, want) {
			t.Errorf("%s: fired %v, want %v", payload, got, want)
		}
	}
}

// TestValidate_CodeListsAreLookedUpWhole pins a code list quantifier: a code
// matches one of the list alone, not a part of one, two of them, or white
// space.
func TestValidate_CodeListsAreLookedUpWhole(t *testing.T) {
	t.Parallel()

	const schema = `<schema xmlns="http://purl.oclc.org/dsdl/schematron" queryBinding="xslt2">
  <let name="codes" value="tokenize('EUR USD XCG', '\s')"/>
  <pattern><rule context="v[@c]"><assert id="attribute" test="some $code in $codes satisfies @c = $code">m</assert></rule></pattern>
  <pattern><rule context="v"><assert id="text" test="some $code in $codes satisfies normalize-space(text()) = $code">m</assert></rule></pattern>
</schema>`
	for payload, want := range map[string][]string{
		`<v c="USD">EUR</v>`:     nil,
		`<v c="US"> XCG </v>`:    {"attribute"},
		`<v c="EUR USD">EUR</v>`: {"attribute"},
		`<v c="">EUR</v>`:        {"attribute"},
		`<v c=" EUR">EURO</v>`:   {"attribute", "text"},
		`<v/>`:                   {"text"},
	} {
		if got := firedRules(t, schema, payload); !slices.Equal(got, want) {
			t.Errorf("%s: fired %v, want %v", payload, got, want)
		}
	}
}

// TestValidate_ReadsAnyPrefix pins that the prefixes of the payload do not
// matter (Namespaces in XML 1.0, 3), a default namespace included.
func TestValidate_ReadsAnyPrefix(t *testing.T) {
	t.Parallel()

	const schema = `<schema xmlns="http://purl.oclc.org/dsdl/schematron" queryBinding="xslt2">
  <ns prefix="x" uri="urn:x"/>
  <pattern>
    <rule context="x:line"><assert id="price" test="x:price &gt; 0">m</assert></rule>
    <rule context="//*[name() = 'x:note']"><assert id="note" test="normalize-space(.)">m</assert></rule>
  </pattern>
</schema>`
	want := []string{"price", "note"}
	for _, payload := range []string{
		`<x:a xmlns:x="urn:x"><x:line><x:price>1</x:price></x:line><x:line><x:price>0</x:price></x:line><x:note/></x:a>`,
		`<ns2:a xmlns:ns2="urn:x"><ns2:line><ns2:price>1</ns2:price></ns2:line><ns2:line><ns2:price>0</ns2:price></ns2:line><ns2:note/></ns2:a>`,
		`<a xmlns="urn:x"><line><price>1</price></line><line><price>0</price></line><note/></a>`,
		`<a xmlns="urn:x" xmlns:y="urn:x"><line><price>1</price></line><y:line><price>0</price></y:line><note/></a>`,
	} {
		if got := firedRules(t, schema, payload); !slices.Equal(got, want) {
			t.Errorf("%s: fired %v, want %v", payload, got, want)
		}
	}
	if got := firedRules(t, schema, `<a xmlns="urn:other"><line><price>0</price></line><note/></a>`); got != nil {
		t.Errorf("another namespace fired %v", got)
	}
}

// TestValidate_RefusesADeepPayload pins MaxPayloadDepth: the last depth it
// allows is evaluated, and the next one is an error rather than a pass.
func TestValidate_RefusesADeepPayload(t *testing.T) {
	t.Parallel()

	const schema = `<schema xmlns="http://purl.oclc.org/dsdl/schematron"><pattern><rule context="a"><assert id="leaf" test="a">m</assert></rule></pattern></schema>`
	nest := func(depth int) string { return strings.Repeat("<a>", depth) + strings.Repeat("</a>", depth) }
	if got := firedRules(t, schema, nest(MaxPayloadDepth)); !slices.Equal(got, []string{"leaf"}) {
		t.Errorf("fired %v at the deepest payload allowed", got)
	}
	loaded, err := Load(t.Context(), fstest.MapFS{"s.sch": {Data: []byte(schema)}}, "s.sch")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Validate(t.Context(), loaded, []byte(nest(MaxPayloadDepth+1))); !errors.Is(err, ErrPayloadTooDeep) {
		t.Errorf("error %v, want ErrPayloadTooDeep", err)
	}
}
