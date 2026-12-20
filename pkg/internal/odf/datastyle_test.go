package odf

import (
	"context"
	"encoding/xml"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestDataStyles_Code checks the translation against the codes
// LibreOffice's XLSX export writes for the same data styles.
//
// # Corpus evidence
//
//   - probe, ods: a flat document with these data styles, exported to XLSX by
//     the image's soffice, carries the numFmts #,##0.00; 0.0%;
//     #,##0.00\ [$€-407];[RED]\-#,##0.00\ [$€-407]; dd\.mm\.yy;
//     [hh]:mm:ss.00; h:mm\ AM/PM; 0.000E+00; # ??/??; "TRUE";"TRUE";"FALSE";
//     "Note: "@; 0,\K; #.0##; 0 ?/8; mmm\-yy; 000\-0000.00; General.
//   - probe, ods: G1, G2 and G3 print 1234.5, 0.125 and 1234.5 as 1234.5,
//     12.5% and 1234.5, the General format, in LibreOffice 26.8.2.2
//     (TestDataStyle_CalcLocales in the ODS converter).
//   - libreoffice/ods: sc/tdf136551.ods maps its text style N114 to a date
//     style under value()<=1.79769313486232E+308, the largest double
//     written to 15 digits, and LibreOffice prints the date, 15/7/19.
//   - libreoffice/ods: sc/tdf129410.ods states loext:exponent-interval 3 on
//     a scientific number of no decimals, and LibreOffice prints 0.03 as
//     30E-03.
func TestDataStyles_Code(t *testing.T) {
	tests := []struct {
		name, xml, want string
	}{
		{"N0", `<number:number-style style:name="N0"><number:number number:min-integer-digits="1"/></number:number-style>`, "General"},
		{"G1", `<number:number-style style:name="G1"><number:number number:min-integer-digits="1" number:grouping="true"/></number:number-style>`, "General"},
		{"G2", `<number:percentage-style style:name="G2"><number:number number:min-integer-digits="1"/><number:text>%</number:text></number:percentage-style>`, "General%"},
		{"G3", `<number:number-style style:name="G3"><number:scientific-number number:min-integer-digits="1" number:min-exponent-digits="2"/></number:number-style>`, "General"},
		{"N1", `<number:number-style style:name="N1"><number:number number:decimal-places="2" number:min-decimal-places="2" number:min-integer-digits="1" number:grouping="true"/></number:number-style>`, "#,##0.00"},
		{"N2", `<number:percentage-style style:name="N2"><number:number number:decimal-places="1" number:min-decimal-places="1" number:min-integer-digits="1"/><number:text>%</number:text></number:percentage-style>`, "0.0%"},
		{
			"N3", `<number:currency-style style:name="N3"><style:text-properties fo:color="#ff0000"/><number:text>-</number:text><number:number number:decimal-places="2" number:min-decimal-places="2" number:min-integer-digits="1" number:grouping="true"/><number:text> </number:text><number:currency-symbol number:language="de" number:country="DE">€</number:currency-symbol><style:map style:condition="value()&gt;=0" style:apply-style-name="N3P0"/></number:currency-style>`,
			`#,##0.00\ [$€-407];[RED]\-#,##0.00\ [$€-407]`,
		},
		{"N4", `<number:date-style style:name="N4"><number:day-of-week number:style="long"/><number:text>, </number:text><number:month number:style="long" number:textual="true"/><number:text> </number:text><number:day/><number:text>, </number:text><number:year number:style="long"/></number:date-style>`, `dddd", "mmmm\ d", "yyyy`},
		{"N5", `<number:date-style style:name="N5"><number:day number:style="long"/><number:text>.</number:text><number:month number:style="long"/><number:text>.</number:text><number:year/></number:date-style>`, `dd\.mm\.yy`},
		{"N6", `<number:time-style style:name="N6" number:truncate-on-overflow="false"><number:hours number:style="long"/><number:text>:</number:text><number:minutes number:style="long"/><number:text>:</number:text><number:seconds number:style="long" number:decimal-places="2"/></number:time-style>`, "[hh]:mm:ss.00"},
		{"N7", `<number:time-style style:name="N7"><number:hours/><number:text>:</number:text><number:minutes number:style="long"/><number:text> </number:text><number:am-pm/></number:time-style>`, `h:mm\ AM/PM`},
		{"N8", `<number:number-style style:name="N8"><number:scientific-number number:decimal-places="3" number:min-decimal-places="3" number:min-integer-digits="1" number:min-exponent-digits="2"/></number:number-style>`, "0.000E+00"},
		{"N9", `<number:number-style style:name="N9"><number:fraction number:min-integer-digits="0" number:min-numerator-digits="2" number:min-denominator-digits="2"/></number:number-style>`, "# ??/??"},
		{"N10", `<number:boolean-style style:name="N10"><number:boolean/></number:boolean-style>`, `"TRUE";"TRUE";"FALSE"`},
		{"N11", `<number:text-style style:name="N11"><number:text>Note: </number:text><number:text-content/></number:text-style>`, `"Note: "@`},
		{"N12", `<number:number-style style:name="N12"><number:number number:decimal-places="0" number:min-decimal-places="0" number:min-integer-digits="1" number:display-factor="1000"/><number:text>K</number:text></number:number-style>`, `0,\K`},
		{"N13", `<number:number-style style:name="N13"><number:number number:decimal-places="3" number:min-decimal-places="1" number:min-integer-digits="0"/></number:number-style>`, "#.0##"},
		{"N14", `<number:number-style style:name="N14"><number:fraction number:min-integer-digits="1" number:min-numerator-digits="1" number:denominator-value="8"/></number:number-style>`, "0 ?/8"},
		{"N15", `<number:date-style style:name="N15"><number:month number:textual="true"/><number:text>-</number:text><number:year/></number:date-style>`, `mmm\-yy`},
		{"N16", `<number:number-style style:name="N16"><number:number number:decimal-places="2" number:min-decimal-places="2" number:min-integer-digits="7"><number:embedded-text number:position="4">-</number:embedded-text></number:number></number:number-style>`, `000\-0000.00`},
		{"N17", `<number:number-style style:name="N17"><number:number number:decimal-places="0" number:min-integer-digits="1"/><style:map style:condition="value()&gt;0" style:apply-style-name="N3P0"/><style:map style:condition="value()&lt;0" style:apply-style-name="N1"/></number:number-style>`, `#,##0.00\ [$€-407];#,##0.00;0`},
		{"N18", `<number:number-style style:name="N18"><number:number number:decimal-places="0" number:min-integer-digits="1"/><style:map style:condition="value()=1" style:apply-style-name="N1"/></number:number-style>`, `[=1]#,##0.00;0`},
		{"N20", `<number:date-style style:name="N20" number:automatic-order="true"><number:day number:style="long"/><number:text>.</number:text><number:month number:style="long"/><number:text>.</number:text><number:year/></number:date-style>`, "MM/DD/YY"},
		{"N21", `<number:date-style style:name="N21" number:automatic-order="true" number:language="de"><number:day/><number:text>.</number:text><number:month/><number:text>.</number:text><number:year/></number:date-style>`, `d\.m\.yy`},
		{"N22", `<number:number-style style:name="N22"><number:scientific-number number:decimal-places="2" number:min-integer-digits="1" number:min-exponent-digits="1" loext:forced-exponent-sign="false"/></number:number-style>`, "0.00E-0"},
		{"N23", `<number:text-style style:name="N23"><number:text-content/><style:map style:condition="value()&lt;=1.79769313486232E+308" style:apply-style-name="N5"/></number:text-style>`, `[<=1.79769313486232E+308]dd\.mm\.yy;@`},
		{"N24", `<number:number-style style:name="N24"><number:scientific-number number:decimal-places="0" loext:min-decimal-places="0" number:min-integer-digits="1" number:min-exponent-digits="2" loext:exponent-interval="3" loext:forced-exponent-sign="true"/></number:number-style>`, "##0E+00"},
		{"N19", `<number:currency-style style:name="N19"><number:currency-symbol number:language="xx" number:country="YY">¤</number:currency-symbol><number:number number:decimal-places="0" number:min-integer-digits="1"/></number:currency-style>`, `[$¤]0`},
	}
	var styles string
	for _, tt := range tests {
		styles += tt.xml
	}
	styles += `<number:currency-style style:name="N3P0" style:volatile="true"><number:number number:decimal-places="2" number:min-decimal-places="2" number:min-integer-digits="1" number:grouping="true"/><number:text> </number:text><number:currency-symbol number:language="de" number:country="DE">€</number:currency-symbol></number:currency-style>`
	doc := `<office:document ` + ns + ` xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0" xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"><office:styles>` + styles + `</office:styles></office:document>`
	p, err := Open(context.Background(), []byte(doc), Options{})
	if err != nil {
		t.Fatal(err)
	}
	ds := NewDataStyles(p)
	for _, tt := range tests {
		if got := ds.Code(ScopeContent, tt.name); got != tt.want {
			t.Errorf("%s = %s, want %s", tt.name, got, tt.want)
		}
	}
	if got := ds.Code(ScopeContent, "missing"); got != "" {
		t.Errorf("missing = %q", got)
	}
}

func TestDataStyles_OtherScope(t *testing.T) {
	content := `<office:document-content ` + ns + `><office:body/></office:document-content>`
	styles := `<office:document-styles ` + ns + ` xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"><office:automatic-styles>` +
		`<number:number-style style:name="N2"><number:number number:decimal-places="2" number:min-integer-digits="1"/></number:number-style>` +
		`</office:automatic-styles></office:document-styles>`
	p, err := Open(context.Background(), zipOf(t, "mimetype", MimeSpreadsheet, "content.xml", content, "styles.xml", styles), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := NewDataStyles(p).Code(ScopeContent, "N2"); got != "0.00" {
		t.Errorf("N2 from content = %q", got)
	}
}

// TestNumberCode_ManyEmbeddedTexts writes a number element of many
// number:embedded-text children within the cap: each one copied the code
// written so far, the work and the code growing without bound.
func TestNumberCode_ManyEmbeddedTexts(t *testing.T) {
	t.Parallel()
	num := &Element{Name: xml.Name{Space: NSNumber, Local: "number"}}
	for range 20_000 {
		num.Children = append(num.Children, &Element{
			Name:     xml.Name{Space: NSNumber, Local: "embedded-text"},
			Attr:     []xml.Attr{{Name: xml.Name{Space: NSNumber, Local: "position"}, Value: "1"}},
			Children: []*Element{{Text: "x"}},
		})
	}
	if code := numberCode(num, -1); len(code) > maxFormatCode {
		t.Errorf("code of %d bytes, past %d", len(code), maxFormatCode)
	}
}

// TestDataStyles_LocaleDecides checks what a data style leaves to a
// locale: a date style of automatic order whose parts are those of a
// default date format takes that format of the style's language, else of
// the locale given, en-US without one; a currency style without decimal
// places takes those of the locale's currency; a number style without
// integer digits is the locale's system number format. A style whose
// parts match no default format is written as its elements come.
//
// # Corpus evidence
//
//   - probe, ods: under the system locale de-DE, LibreOffice 26.8.2.2
//     prints 2025-12-09 in these date styles as 09.12.2025, 09.12.25,
//     9.12.25 and 9. Dez 25, and under ja-JP 1234.5 in the currency
//     style as 1,235€ (TestDataStyle_CalcLocales in the ODS converter).
func TestDataStyles_LocaleDecides(t *testing.T) {
	styles := `<number:date-style style:name="L" number:automatic-order="true"><number:day number:style="long"/><number:text>/</number:text><number:month number:style="long"/><number:text>/</number:text><number:year number:style="long"/></number:date-style>` +
		`<number:date-style style:name="S" number:automatic-order="true" number:format-source="language"><number:day/><number:text>/</number:text><number:month/><number:text>/</number:text><number:year/></number:date-style>` +
		`<number:date-style style:name="X" number:automatic-order="true"><number:day/><number:text>.</number:text><number:month/><number:text>.</number:text><number:year/></number:date-style>` +
		`<number:date-style style:name="T" number:automatic-order="true"><number:day/><number:text>.</number:text><number:month number:textual="true"/><number:text>.</number:text><number:year/></number:date-style>` +
		`<number:date-style style:name="E" number:automatic-order="true"><number:era/><number:day number:style="long"/><number:month number:style="long"/><number:year number:style="long"/></number:date-style>` +
		`<number:date-style style:name="J" number:automatic-order="true" number:language="ja" number:country="JP"><number:day number:style="long"/><number:text>.</number:text><number:month number:style="long"/><number:text>.</number:text><number:year number:style="long"/></number:date-style>` +
		`<number:currency-style style:name="C"><number:number number:min-integer-digits="1" number:grouping="true"/><number:currency-symbol>€</number:currency-symbol></number:currency-style>` +
		`<number:number-style style:name="N"><number:number number:decimal-places="3"/></number:number-style>`
	doc := `<office:document ` + ns + ` xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"><office:styles>` + styles + `</office:styles></office:document>`
	p, err := Open(context.Background(), []byte(doc), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		loc  models.Locale
		name string
		want string
	}{
		{"", "L", "MM/DD/YYYY"},
		{models.LocaleDeDE, "L", "DD.MM.YYYY"},
		{models.LocaleDeDE, "S", "DD.MM.YY"},
		{"", "S", "M/D/YY"},
		{models.LocaleDeDE, "X", `d\.m\.yy`},
		{models.LocaleDeDE, "T", "D. MMM YY"},
		{"", "T", "MMM D, YY"},
		{models.LocaleDeDE, "E", "gddmmyyyy"},
		{models.LocaleDeDE, "J", "YYYY/MM/DD"},
		{models.LocaleJaJP, "C", "#,##0[$€]"},
		{models.LocaleDeDE, "C", "#,##0.00[$€]"},
		{models.LocaleDeDE, "N", "#,###.00"},
	} {
		if got := NewDataStyles(p).WithLocale(tt.loc).Code(ScopeContent, tt.name); got != tt.want {
			t.Errorf("%q %s = %s, want %s", tt.loc, tt.name, got, tt.want)
		}
	}
}

func TestDataStyles_NatNum(t *testing.T) {
	tests := []struct{ name, xml, want string }{
		{"T1", `<number:number-style style:name="T1" number:language="th" number:country="TH" number:transliteration-format="๑" number:transliteration-language="th" number:transliteration-country="TH" number:transliteration-style="short"><number:number number:decimal-places="2" number:min-integer-digits="1"/></number:number-style>`, "[NatNum1][$-41E]0.00"},
		{"T2", `<number:number-style style:name="T2" number:transliteration-format="1" number:transliteration-language="th" number:transliteration-country="TH"><number:number number:decimal-places="2" number:min-integer-digits="1"/></number:number-style>`, "0.00"},
		{"T3", `<number:number-style style:name="T3" number:transliteration-format="๑" number:transliteration-language="xx" number:transliteration-country="YY"><number:number number:decimal-places="2" number:min-integer-digits="1"/></number:number-style>`, "0.00"},
		{"T4", `<number:number-style style:name="T4" number:transliteration-format="一" number:transliteration-language="ja" number:transliteration-country="JP"><number:number number:decimal-places="2" number:min-integer-digits="1"/></number:number-style>`, "0.00"},
	}
	var styles string
	for _, tt := range tests {
		styles += tt.xml
	}
	doc := `<office:document ` + ns + ` xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"><office:styles>` + styles + `</office:styles></office:document>`
	p, err := Open(context.Background(), []byte(doc), Options{})
	if err != nil {
		t.Fatal(err)
	}
	ds := NewDataStyles(p)
	for _, tt := range tests {
		if got := ds.Code(ScopeContent, tt.name); got != tt.want {
			t.Errorf("%s = %s, want %s", tt.name, got, tt.want)
		}
	}
}
