package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/models"
)

func TestCellValueText_WriterShowsValues(t *testing.T) {
	t.Parallel()
	auto := `<number:number-style style:name="N1" number:language="fr" number:country="FR"><number:number number:decimal-places="2" number:min-integer-digits="1" number:grouping="true"/></number:number-style>` +
		`<number:date-style style:name="N2" number:language="fr" number:country="LU" number:format-source="language"><number:day/><number:text>/</number:text><number:month/><number:text>/</number:text><number:year/></number:date-style>` +
		`<style:style style:name="ce1" style:family="table-cell" style:data-style-name="N1"/>` +
		`<style:style style:name="ce2" style:family="table-cell" style:data-style-name="N2"/>` +
		`<number:number-style style:name="N3"><number:number number:min-integer-digits="1"/></number:number-style>` +
		`<style:style style:name="ce3" style:family="table-cell" style:data-style-name="N3"/>`
	cell := func(attrs, text string) string {
		return `<table:table-cell ` + attrs + `><text:p>` + text + `</text:p></table:table-cell>`
	}
	body := `<table:table><table:table-column table:number-columns-repeated="13"/><table:table-row>` +
		cell(`table:style-name="ce1" office:value-type="float" office:value="500000"`, "") +
		cell(`table:style-name="ce2" office:value-type="date" office:date-value="2012-02-18T00:00:00.0Z"`, "") +
		cell(`office:value-type="string" office:string-value="USD"`, "hidden") +
		cell(`office:value-type="float" office:value="7"`, "kept") +
		cell(`table:style-name="ce1" office:value-type="float" office:value="0"`, "Banana") +
		cell(`table:style-name="ce3" office:value-type="float" office:value="0"`, "Banana") +
		cell(`table:style-name="ce3" office:value-type="float" office:value="1234.5"`, "abc") +
		cell(`table:style-name="ce1" office:value-type="float" office:value="1234.5"`, "1234.5 kg") +
		`<table:table-cell table:style-name="ce1" office:value-type="float" office:value="5"><text:p>a</text:p><text:p/></table:table-cell>` +
		cell(``, "plain") +
		cell(`table:formula="ooow:&lt;?&gt;+&lt;D2&gt;" office:value-type="float" office:value="5"`, "5") +
		cell(`table:formula="ooow:&lt;A1&gt;+1" office:value-type="float" office:value="8"`, "8") +
		`</table:table-row></table:table>`
	b := newTestBuilder(t, doc{contentAuto: auto, body: body})
	root, _ := b.document(odfBody(b))
	var got []string
	walkNodes(root, func(n *layout.Node) {
		if n.Role == "TD" {
			got = append(got, nodeText(n))
		}
	})
	want := "500 000,00|18/02/2012|USD|kept|0,00|Banana|1234.5|1 234,50|a|plain|** Expression is faulty **|500001"
	if strings.Join(got, "|") != want {
		t.Errorf("cells %q, want %q", strings.Join(got, "|"), want)
	}
}

// nodeText joins the text of n's descendants.
func nodeText(n *layout.Node) string {
	var b strings.Builder
	walkNodes(n, func(k *layout.Node) {
		if k.Kind == layout.Text {
			b.WriteString(k.Text)
		}
	})
	return b.String()
}

// TestCellValueText_LocaleWhateverTheTextLanguage locks a table value of
// a data style of no language, formatted in the conversion's locale
// whatever language the document's text states.
//
// # Corpus evidence
//
//   - probe, odt: gotenberg/gotenberg:9.10.3 prints 1234.5 in a style of
//     grouping and two decimals 1,234.50 in a document stating de-DE,
//     1.234,50 under the locale de-DE in a document stating en-US, and
//     1 234,50 (a no-break space) under fr-FR in a document stating de-DE.
func TestCellValueText_LocaleWhateverTheTextLanguage(t *testing.T) {
	t.Parallel()
	auto := `<number:number-style style:name="N1"><number:number number:decimal-places="2" number:min-integer-digits="1" number:grouping="true"/></number:number-style>` +
		`<style:style style:name="ce1" style:family="table-cell" style:data-style-name="N1"/>`
	body := `<table:table><table:table-column/><table:table-row><table:table-cell table:style-name="ce1" office:value-type="float" office:value="1234.5"><text:p/></table:table-cell></table:table-row></table:table>`
	for _, tc := range []struct {
		lang   string
		locale models.Locale
		want   string
	}{
		{`fo:language="de" fo:country="DE"`, "", "1,234.50"},
		{`fo:language="en" fo:country="US"`, models.LocaleDeDE, "1.234,50"},
		{`fo:language="de" fo:country="DE"`, models.LocaleFrFR, "1\u00a0234,50"},
	} {
		d := doc{styles: `<style:default-style style:family="paragraph"><style:text-properties ` + tc.lang + `/></style:default-style>`, contentAuto: auto, body: body}
		b := newTestBuilder(t, d)
		b.locale = tc.locale
		root, _ := b.document(odfBody(b))
		var got []string
		walkNodes(root, func(n *layout.Node) {
			if n.Role == "TD" {
				got = append(got, nodeText(n))
			}
		})
		if strings.Join(got, "|") != tc.want {
			t.Errorf("%s under %q: cells %q, want %q", tc.lang, tc.locale, got, tc.want)
		}
	}
}

// TestWriterGeneral locks Writer's standard format of a table number: two
// decimals at most, halves away from zero as the decimal digits read, and
// scientific notation from 1e16.
func TestWriterGeneral(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		x    float64
		dec  string
		want string
	}{
		{1.0 / 3, ".", "0.33"},
		{0.125, ".", "0.13"},
		{2.675, ".", "2.68"},
		{1.005, ".", "1.01"},
		{-2.5, ".", "-2.5"},
		{0.001, ".", "0"},
		{-0.004, ".", "0"},
		{1234.5678, ",", "1234,57"},
		{1e15, ".", "1000000000000000"},
		{1e16, ".", "1.00E+16"},
		{-1e16, ".", "-1.00E+16"},
		{1.5e20, ",", "1,50E+20"},
		{123456789012.345, ".", "123456789012.35"},
	} {
		if got := writerGeneral(tc.x, tc.dec); got != tc.want {
			t.Errorf("writerGeneral(%v, %q) = %q, want %q", tc.x, tc.dec, got, tc.want)
		}
	}
}

// TestCellValueText_GeneralTwoDecimals locks a value cell in the General
// format, shown to two decimals as Writer shows it.
func TestCellValueText_GeneralTwoDecimals(t *testing.T) {
	t.Parallel()
	auto := `<number:number-style style:name="N0"><number:number number:min-integer-digits="1"/></number:number-style>` +
		`<style:style style:name="ce0" style:family="table-cell" style:data-style-name="N0"/>`
	cell := func(v string) string {
		return `<table:table-cell table:style-name="ce0" office:value-type="float" office:value="` + v + `"><text:p>` + v + `</text:p></table:table-cell>`
	}
	body := `<table:table><table:table-column table:number-columns-repeated="3"/><table:table-row>` +
		cell("0.125") + cell("1234.5678") + cell("2") + `</table:table-row></table:table>`
	b := newTestBuilder(t, doc{contentAuto: auto, body: body})
	root, _ := b.document(odfBody(b))
	var got []string
	walkNodes(root, func(n *layout.Node) {
		if n.Role == "TD" {
			got = append(got, nodeText(n))
		}
	})
	if want := "0.13|1234.57|2"; strings.Join(got, "|") != want {
		t.Errorf("cells %q, want %q", strings.Join(got, "|"), want)
	}
}
