package odt

import (
	"encoding/xml"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/models"
)

// This file shows the values of table cells as Writer does
// ([builder.cellValueText]).

// maxStyleChain bounds the parent styles followed for a cell's data
// style. Anti-DoS guard, not spec-mandated.
const maxStyleChain = 32

// cellDataStyle returns the data style name of the cell style name,
// following its parent styles (style:data-style-name, ODF 1.3 Part 3,
// 19.479), "" for none.
func (b *builder) cellDataStyle(name string) string {
	for range maxStyleChain {
		if name == "" {
			return ""
		}
		s := b.styles.Style(b.scope, odf.FamilyCell, name)
		if s == nil || s.El == nil {
			return ""
		}
		if ds, ok := s.El.Lookup(odf.NSStyle, "data-style-name"); ok {
			return ds
		}
		name = s.Parent
	}
	return ""
}

// faultyFormula is the text Writer prints in a table cell whose formula
// it cannot compute (sw's STR_POOLCOREUI_CALC_SYNTAX error text).
const faultyFormula = "** Expression is faulty **"

// cellValueText returns the text Writer shows for the cell c of table t
// in place of its paragraphs' text, false when it shows the paragraphs:
// a cell with an office:value-type whose cell style names a data style
// and whose content is one paragraph shows its value in that format,
// whatever the paragraph's text, and a string cell its
// office:string-value. A cell of two paragraphs or more shows them, and
// so does a cell of value 0 in the standard (General) number format
// without a formula: Writer leaves such a cell's text as it stands rather
// than show a 0. A cell's table:formula is computed again, as Writer
// computes it on load ([builder.tableFormula]): its one paragraph shows
// the result in the cell's data style, else as [writerGeneral] does,
// whatever its value type, and a formula Writer fails on shows Writer's
// error text; the reference <?>, which Writer writes for a cell a deleted
// row or column took away, is one. A formula litho does not compute
// shows the stored value. A data style of no language formats in the
// conversion's locale, whatever language the text states, as Writer
// formats in its system locale.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/tdf139126.odt prints "** Expression is
//     faulty **" in its cell of formula <?>+<D2>, which stores the value
//     1.8e308 and prints it in full.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, cells storing 5 of
//     the formulas <?>+1, <?>, sum <?> and <A1>*<?> print the error text;
//     <A1>+1 prints 8 for an A1 of 7.
//   - libreoffice/odt: odfimport/incorrectsum.odt stores 0 in its three
//     total cells, which LibreOffice prints as the sums of the cells
//     above, 1,278 €, 2,710 € and 4,136 €.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, every formula cell
//     storing 999 prints its formula's result, in a cell of a string
//     value type or of none too; a formula of result 0 prints 0 in the
//     General format over a paragraph saying "abc".
//   - libreoffice/odt: odfimport/fdo60842.odt prints its date, currency
//     and string cells by their values ("18/02/2012", "500 000,00",
//     "USD") where the string cell's paragraph says "This text should not
//     appear".
//   - libreoffice/odt: odfexport/tdf131025_noZerosInTable.odt prints
//     "Banana" in a cell of value 0 in its standard number format.
//   - probe, odt: gotenberg/gotenberg:9.10.3 prints a cell of value
//     1234.5 in a style of grouping and two decimals 1,234.50 whether its
//     paragraph says "1234.5", "1.234,5", "1234.5 kg", "99" or "abc", a
//     value of 7 whose paragraph says "1234.5" 7.00, a heading of text
//     "h" 5.00 for a value of 5; a cell of two paragraphs keeps them, two
//     empty ones printing nothing; value 0 prints 0.00 in that style, 0 in
//     a style of no decimals, 0.0% in a percentage style, and the text
//     "abc" in the standard format, which prints 1234.5 for that value.
func (b *builder) cellValueText(t, c *odf.Element) (string, bool) {
	if f := c.A(odf.NSTable, "formula"); strings.Contains(f, "<?>") {
		return faultyFormula, true
	} else if t != nil && strings.TrimSpace(strings.TrimPrefix(f, "ooow:")) != "" {
		switch r := b.tableFormula(t, c); r.st {
		case wFaulty:
			return faultyFormula, true
		case wOK:
			if !singleParagraph(c) {
				return "", false
			}
			loc := office.FieldLocale(b.locale, "")
			style := b.cellDataStyle(c.A(odf.NSTable, "style-name"))
			if style == "" || b.generalStyle(style) {
				dec, _ := numfmt.Separators(loc)
				return writerGeneral(r.v, dec), true
			}
			if s, ok := b.formatValue(style, numfmt.Value{Kind: numfmt.Number, Number: r.v}, loc); ok {
				return s, true
			}
		case wRefused:
		}
	}
	vt := c.A(odf.NSOffice, "value-type")
	if vt == "string" {
		return c.Lookup(odf.NSOffice, "string-value")
	}
	if !singleParagraph(c) {
		return "", false
	}
	var v numfmt.Value
	switch vt {
	case "float", "percentage", "currency":
		n, err := strconv.ParseFloat(strings.TrimSpace(c.A(odf.NSOffice, "value")), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return "", false
		}
		v = numfmt.Value{Kind: numfmt.Number, Number: n}
	case "date":
		n, ok := dateSerial(c.A(odf.NSOffice, "date-value"))
		if !ok {
			return "", false
		}
		v = numfmt.Value{Kind: numfmt.Number, Number: n}
	default:
		return "", false
	}
	style := b.cellDataStyle(c.A(odf.NSTable, "style-name"))
	if v.Number == 0 && c.A(odf.NSTable, "formula") == "" && b.generalStyle(style) {
		return "", false
	}
	loc := office.FieldLocale(b.locale, "")
	if b.generalStyle(style) {
		dec, _ := numfmt.Separators(loc)
		return writerGeneral(v.Number, dec), true
	}
	return b.formatValue(style, v, loc)
}

// roundDecimal rounds x to places decimals, halves away from zero, as
// its decimal digits read: 2.675 to 2.68, though its binary value lies
// below.
func roundDecimal(x float64, places int) float64 {
	scale := math.Pow10(places)
	y, err := strconv.ParseFloat(strconv.FormatFloat(x*scale, 'g', 15, 64), 64)
	if err != nil {
		return x
	}
	return math.Round(y) / scale
}

// writerGeneral returns x as Writer shows a number of the standard
// (General) format in a table cell: rounded to two decimals, halves away
// from zero, trailing zeros dropped, no grouping, in the decimal
// separator dec; a number of 1e16 or more in size in scientific notation
// of two decimals.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a value cell in the
//     General format prints 0.125 0.13 and 1234.5678 1234.57; a formula
//     in that format or in a cell of no data style prints 1/3 0.33, 1/8
//     0.13, 2.675 2.68, 1.005 1.01, 0.001 0, -0.004 0, 1e15
//     1000000000000000, 1e16 1.00E+16, 1.5e20 1.50E+20, 123456789012.345
//     123456789012.35.
func writerGeneral(x float64, dec string) string {
	if math.Abs(x) >= 1e16 {
		return strings.Replace(strconv.FormatFloat(x, 'E', 2, 64), ".", dec, 1)
	}
	r := roundDecimal(x, 2)
	if r == 0 {
		return "0"
	}
	return strings.Replace(strconv.FormatFloat(r, 'f', -1, 64), ".", dec, 1)
}

// singleParagraph reports a table cell whose content is one text:p or
// text:h, the one text node whose text Writer replaces by the cell's
// value.
func singleParagraph(c *odf.Element) bool {
	n := 0
	for _, k := range c.Children {
		switch {
		case k.IsText():
			if strings.TrimSpace(k.Text) != "" {
				return false
			}
		case k.Is(odf.NSText, "p") || k.Is(odf.NSText, "h"):
			n++
		default:
			return false
		}
	}
	return n == 1
}

// generalStyle reports a data style name that is a number style in the
// standard format, General ([odf.DataStyles.Code]).
func (b *builder) generalStyle(name string) bool {
	if name == "" {
		return false
	}
	if b.data == nil {
		b.data = odf.NewDataStyles(b.pkg)
	}
	el := b.data.Element(b.scope, name)
	return el != nil && el.Is(odf.NSNumber, "number-style") && b.data.Code(b.scope, name) == "General"
}

// formatValue returns v in the data style name, false when name is ""
// or names no style the converter formats. A style that names no
// language formats in loc, en-US for "" ([office.FieldLocale]).
func (b *builder) formatValue(name string, v numfmt.Value, loc models.Locale) (string, bool) {
	if name == "" {
		return "", false
	}
	if b.data == nil {
		b.data = odf.NewDataStyles(b.pkg)
	}
	data := b.data
	if loc != "" {
		if b.localData[loc] == nil {
			if b.localData == nil {
				b.localData = map[models.Locale]*odf.DataStyles{}
			}
			b.localData[loc] = b.data.WithLocale(loc)
		}
		data = b.localData[loc]
	}
	code := data.Code(b.scope, name)
	el := data.Element(b.scope, name)
	if el != nil && el.Is(odf.NSNumber, "date-style") && el.A(odf.NSNumber, "format-source") == "language" {
		if c, ok := languageDates[el.A(odf.NSNumber, "language")]; ok {
			code = c
		}
	}
	if code == "" {
		return "", false
	}
	f, err := numfmt.Parse(code)
	if err != nil {
		return "", false
	}
	if el != nil {
		lang := el.A(odf.NSNumber, "language")
		if cc := el.A(odf.NSNumber, "country"); lang != "" && cc != "" {
			lang += "-" + cc
		}
		if lang != "" {
			f = f.WithLocale(numfmt.LocaleOf(lang))
		} else if loc != "" {
			f = f.WithLocale(loc)
		}
	}
	return f.Apply(v).Text, true
}

// languageDates holds the short date format of a language, which a date
// style of number:format-source language prints in whatever its parts
// say (ODF 1.3 Part 3, 19.351): LibreOffice's locale data. Only the
// languages the corpus shows are listed.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/fdo60842.odt, fr LU: 2012-02-18 prints 18/02/2012.
var languageDates = map[string]string{"fr": "DD/MM/YYYY"}

// nullDate is day 0 of the serial numbers data styles format dates by,
// 1899-12-30 (ODF 1.3 Part 3, 9.4.2 table:null-date's default).
var nullDate = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

// dateSerial parses an office:date-value (19.385, an XML Schema date or
// dateTime) to days since [nullDate].
func dateSerial(s string) (float64, bool) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "Z")
	for _, l := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.Parse(l, s); err == nil {
			return t.Sub(nullDate).Hours() / 24, true
		}
	}
	return 0, false
}

// valueParagraph returns the cell c with its paragraphs replaced by one
// holding text, styled as its first paragraph.
func valueParagraph(c *odf.Element, text string) *odf.Element {
	p := &odf.Element{Name: xml.Name{Space: odf.NSText, Local: "p"}}
	for _, k := range c.Children {
		if k.Is(odf.NSText, "p") || k.Is(odf.NSText, "h") {
			p.Attr = k.Attr
			break
		}
	}
	if text != "" {
		p.Children = []*odf.Element{{Text: text}}
	}
	out := *c
	out.Children = []*odf.Element{p}
	return &out
}
