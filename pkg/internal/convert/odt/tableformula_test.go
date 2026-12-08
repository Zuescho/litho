package odt

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// fcell returns a table cell of formula f storing the stale value 999.
func fcell(f string) string {
	return `<table:table-cell table:formula="` + html.EscapeString(f) + `" office:value-type="float" office:value="999"><text:p>999</text:p></table:table-cell>`
}

// vcell returns a table cell of the float value v.
func vcell(v string) string {
	return `<table:table-cell office:value-type="float" office:value="` + v + `"><text:p>` + v + `</text:p></table:table-cell>`
}

// tcell returns a table cell of the attributes attrs and the paragraph
// text s.
func tcell(attrs, s string) string {
	return `<table:table-cell ` + attrs + `><text:p>` + s + `</text:p></table:table-cell>`
}

// tableTexts converts body and returns the text of the cells of the
// table named name, row by row.
func tableTexts(t *testing.T, d doc, name string) ([]string, *builder) {
	t.Helper()
	b := newTestBuilder(t, d)
	root, _ := b.document(odfBody(b))
	var got []string
	walkNodes(root, func(n *layout.Node) {
		if n.Role == "Table" && n.ID == name {
			walkNodes(n, func(k *layout.Node) {
				if k.Role == "TD" {
					got = append(got, nodeText(k))
				}
			})
		}
	})
	return got, b
}

// dataTable is the table D the formula tests read: 2 3 5 "x" / 7 11 13
// (empty) / 17 "abc" (empty).
const dataTable = `<table:table table:name="D"><table:table-column table:number-columns-repeated="4"/>` +
	`<table:table-row>` + `<table:table-cell office:value-type="float" office:value="2"><text:p>2</text:p></table:table-cell>` +
	`<table:table-cell office:value-type="float" office:value="3"><text:p>3</text:p></table:table-cell>` +
	`<table:table-cell office:value-type="float" office:value="5"><text:p>5</text:p></table:table-cell>` +
	`<table:table-cell><text:p>x</text:p></table:table-cell></table:table-row>` +
	`<table:table-row><table:table-cell office:value-type="float" office:value="7"><text:p>7</text:p></table:table-cell>` +
	`<table:table-cell office:value-type="float" office:value="11"><text:p>11</text:p></table:table-cell>` +
	`<table:table-cell office:value-type="float" office:value="13"><text:p>13</text:p></table:table-cell>` +
	`<table:table-cell><text:p/></table:table-cell></table:table-row>` +
	`<table:table-row><table:table-cell office:value-type="float" office:value="17"><text:p>17</text:p></table:table-cell>` +
	`<table:table-cell office:value-type="string"><text:p>abc</text:p></table:table-cell>` +
	`<table:table-cell><text:p/></table:table-cell><table:table-cell><text:p/></table:table-cell></table:table-row></table:table>`

// TestTableFormula_WriterComputesOnLoad locks what Writer prints for the
// formulas of a text table whose stored results are stale, one row a
// formula, each reading the cells of table D.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, each formula below,
//     storing 999 in a cell of no data style, prints the value wanted.
func TestTableFormula_WriterComputesOnLoad(t *testing.T) {
	t.Parallel()
	cases := []struct{ f, want string }{
		{"ooow:sum <D.A1:C1>", "10"},
		{"ooow:sum <D.A1:B2>", "23"},
		{"ooow:SUM(<D.A1:C1>)", "10"},
		{"sum <D.A1:C1>", "10"},
		{"ooow:<D.A1>+<D.B1>*<D.C1>", "17"},
		{"ooow:(<D.A1>+<D.B1>)*<D.C1>", "25"},
		{"ooow:<D.A1>-<D.B1>", "-1"},
		{"ooow:<D.C1>/<D.A1>", "2.5"},
		{"ooow:<D.A1> mul <D.B1>", "6"},
		{"ooow:<D.C1> div <D.A1>", "2.5"},
		{"ooow:<D.A1> add <D.B1>", "5"},
		{"ooow:<D.A1> sub <D.B1>", "-1"},
		{"ooow:<D.A1> pow <D.B1>", "8"},
		{"ooow:2^3^2", "512"},
		{"ooow:-2^2", "-4"},
		{"ooow:2*3^2", "18"},
		{"ooow:10-2-3", "5"},
		{"ooow:mean <D.A1:C1>", "3.33"},
		{"ooow:min <D.A1:C2>", "2"},
		{"ooow:max <D.A1:C2>", "13"},
		{"ooow:mean <D.A1:C3>", "6.44"},
		{"ooow:average <D.A1:C3>", "8.29"},
		{"ooow:min <D.A1:C3>", "0"},
		{"ooow:product <D.A1:C3>", "510510"},
		{"ooow:count <D.A1:C3>", "7"},
		{"ooow:count <D.A1:D2>", "6"},
		{"ooow:sum <D.A1:C3>", "58"},
		{"ooow:sum <D.A1>|<D.B1>|<D.C2>", "18"},
		{"ooow:sum <D.A1:B2>|<D.C1>", "28"},
		{"ooow:max <D.A1:C1>|<D.A2>", "7"},
		{"ooow:mean <D.A1:C1>|<D.A2:C2>", "6.83"},
		{"ooow:count <D.A1>|<D.B3>|<D.C3>", "3"},
		{"ooow:product <D.A1>|<D.B3>", "0"},
		{"ooow:sum <D.A1:C1>+1", "11"},
		{"ooow:2*sum <D.A1:C1>", "20"},
		{"ooow:mean <D.A1:C1>*2", "6.67"},
		{"ooow:1+mean <D.A1:C1>", "4.33"},
		{"ooow:min(<D.A1:C1>)+1", "3"},
		{"ooow:sum(<D.A1>|<D.C2>)<D.A1:C1>", "10"},
		{"ooow:<D.A1> <D.B1:C1>", "8"},
		{"ooow:(1)(2)", "2"},
		{"ooow:<D.A1:C1>", "10"},
		{"ooow:5|7", "12"},
		{"ooow:<D.B3>+1", "1"},
		{"ooow:<D.C3>+1", "1"},
		{"ooow:<D.D1>+<D.A1>", "2"},
		{"ooow:<D.A1>*10%", "0.2"},
		{"ooow:50 phd", "0.5"},
		{"ooow:1e3+<D.A1>", "1002"},
		{"ooow:3 EQ 1+2", "2"},
		{"ooow:2+3 G 4", "2"},
		{"ooow:<D.A1> L <D.B1>", "1"},
		{"ooow:<D.A1> NEQ <D.B1>", "1"},
		{"ooow:<D.A1><=<D.B1>", "1"},
		{"ooow:<D.A1>==<D.A1>", "1"},
		{"ooow:1 and 0", "0"},
		{"ooow:1 or 1 + 1", "2"},
		{"ooow:2 xor 0", "1"},
		{"ooow:not 5", "0"},
		{"ooow:2.567 round 2", "2.57"},
		{"ooow:-2.5 round 0", "-3"},
		{"ooow:abs(0-3)", "3"},
		{"ooow:abs 0-3", "-3"},
		{"ooow:sqrt 16 + 1", "5"},
		{"ooow:int(-2.7)", "-2"},
		{"ooow:sign 0", "0"},
		{"ooow:pi", "3.14"},
		{"ooow:1e15", "1000000000000000"},
		{"ooow:1/3", "0.33"},
		{"ooow:<D.A01>+1", "3"},
		{"ooow:<Nope.A1>+1", "11"},
		// Writer's error text.
		{"ooow:<D.A1>/0", faultyFormula},
		{"ooow:sqrt(0-4)", faultyFormula},
		{"ooow:<D.Z9>+1", faultyFormula},
		{"ooow:+5", faultyFormula},
		{"ooow:(<D.A1>+1", faultyFormula},
		{"ooow:<D.A1><<D.B1>", faultyFormula},
		{"ooow:< A1 >+1", faultyFormula},
		{"of:=SUM([.A1:.C1])", faultyFormula},
		{"oooc:sum <D.A1:C1>", faultyFormula},
		{"ooow:<?>+1", faultyFormula},
		{"ooow:mean(<D.A1:C1>)+1", "2.75"},
		{"ooow:average <D.A1:C3>+1", "7.38"},
		{"ooow:<D.A1> <D.B1> + 1", faultyFormula},
		{"ooow:2*3 4", "8"},
		{"ooow:2 L 3 L 1", "1"},
		{"ooow:log 100", "0"},
		{"ooow:<D.A2> phd", "7"},
		{"ooow:round(<D.C1>/<D.B1>|2)", faultyFormula},
		{"ooow:<D.A1> mod <D.B1>", "3"},
		{"ooow:mod(7|3)", "1"},
		// What litho does not compute keeps the stored value.
		{"ooow:3,5+1", "999"},
		{"ooow:", "999"},
	}
	var rows strings.Builder
	for _, tc := range cases {
		rows.WriteString(`<table:table-row>` + fcell(tc.f) + `</table:table-row>`)
	}
	body := dataTable + `<table:table table:name="F"><table:table-column/>` + rows.String() + `</table:table>`
	got, b := tableTexts(t, doc{body: body}, "F")
	if len(got) != len(cases) {
		t.Fatalf("%d cells, want %d", len(got), len(cases))
	}
	for i, tc := range cases {
		if got[i] != tc.want {
			t.Errorf("%s prints %q, want %q", tc.f, got[i], tc.want)
		}
	}
	if !hasWarning(b, warn.ContentUnsupported) {
		t.Error("no warning for the formulas left uncomputed")
	}
}

// hasWarning reports a warning of code c among b's.
func hasWarning(b *builder, c warn.Code) bool {
	for _, w := range b.warnings {
		if w.Code == c {
			return true
		}
	}
	return false
}

// TestTableFormula_DataStyleAndValueType locks a formula's result shown
// in its cell's data style whatever its value type and stored text.
func TestTableFormula_DataStyleAndValueType(t *testing.T) {
	t.Parallel()
	auto := `<number:number-style style:name="N2"><number:number number:decimal-places="2" number:min-decimal-places="2" number:min-integer-digits="1" number:grouping="true"/></number:number-style>` +
		`<number:currency-style style:name="NC" number:language="de" number:country="DE"><number:number number:decimal-places="0" number:min-decimal-places="0" number:min-integer-digits="1" number:grouping="true"/><number:text> </number:text><number:currency-symbol number:language="de" number:country="DE">€</number:currency-symbol></number:currency-style>` +
		`<style:style style:name="c2" style:family="table-cell" style:data-style-name="N2"/>` +
		`<style:style style:name="cc" style:family="table-cell" style:data-style-name="NC"/>`
	f := html.EscapeString("ooow:<A1>*1000/3")
	body := `<table:table table:name="T"><table:table-column table:number-columns-repeated="5"/><table:table-row>` +
		vcell("2") +
		tcell(`table:style-name="c2" table:formula="`+f+`" office:value-type="float" office:value="0"`, "0.00") +
		tcell(`table:style-name="cc" table:formula="`+f+`" office:value-type="currency" office:currency="EUR" office:value="0"`, "0 €") +
		tcell(`table:formula="`+f+`" office:value-type="string" office:string-value="stale"`, "stale") +
		tcell(`table:formula="`+html.EscapeString("ooow:<A1>-<A1>")+`" office:value-type="float" office:value="0"`, "abc") +
		`</table:table-row></table:table>`
	got, _ := tableTexts(t, doc{contentAuto: auto, body: body}, "T")
	if want := "2|666.67|667 €|666.67|0"; strings.Join(got, "|") != want {
		t.Errorf("cells %q, want %q", strings.Join(got, "|"), want)
	}
}

// TestTableFormula_MergedCells locks how a formula names the cells of
// rows that hold spanning cells: one name a cell however many columns it
// spans, the covered place under a cell spanning rows a cell of its own
// that writes nothing, a range the cells Writer's selection rectangle
// holds.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, over a first row
//     of a cell spanning two columns holding 1 and one holding 2, then
//     rows 4 8 16 and 32 64 128: <A1:B2> and <A1:A2> print 13, <B1:C2>
//     18, <A2:B1> 31, <B1:C3> 146, <A1:A3> 109, <B2:C3> 216, <A1:C3>
//     255, <C1> is an error, <B1:B2> 18, <B1:B3> 146, count <B1:B2> 2,
//     product <A1:A2> 32, count <A2:B1> 5. Under a cell spanning two rows:
//     <A1:A3> prints 33, count <A1:C2> 5, mean <A1:C2> 6.2, <B2> the
//     cell after the covered one, <A2>+1 an error, <A2> 0, 1+<A2> 1,
//     <A1:C1> 6, <A2:B2> 8, <B1:A2> 11, <A3:A1> 33, count <B1:A2> 3.
func TestTableFormula_MergedCells(t *testing.T) {
	t.Parallel()
	row := func(cells ...string) string {
		return `<table:table-row>` + strings.Join(cells, "") + `</table:table-row>`
	}
	cov := `<table:covered-table-cell/>`
	h := `<table:table table:name="H"><table:table-column table:number-columns-repeated="3"/>` +
		row(tcell(`table:number-columns-spanned="2" office:value-type="float" office:value="1"`, "1"), cov, vcell("2")) +
		row(vcell("4"), vcell("8"), vcell("16")) + row(vcell("32"), vcell("64"), vcell("128"))
	for _, f := range []string{"sum <A1:B2>", "sum <A1:A2>", "sum <B1:C2>", "sum <A2:B1>", "sum <B1:C3>", "sum <A1:A3>", "sum <B2:C3>", "sum <A1:C3>", "<C1>", "sum <B1:B2>", "sum <B1:B3>", "count <B1:B2>", "product <A1:A2>", "count <A2:B1>"} {
		h += row(fcell("ooow:"+f), `<table:table-cell/>`, `<table:table-cell/>`)
	}
	h += `</table:table>`
	v := `<table:table table:name="V"><table:table-column table:number-columns-repeated="3"/>` +
		row(tcell(`table:number-rows-spanned="2" office:value-type="float" office:value="1"`, "1"), vcell("2"), vcell("4")) +
		row(cov, vcell("8"), vcell("16")) + row(vcell("32"), vcell("64"), vcell("128"))
	for _, f := range []string{"sum <A1:A3>", "count <A1:C2>", "mean <A1:C2>", "<B2>", "<A2>+1", "<A2>", "1+<A2>", "sum <A1:C1>", "sum <A2:B2>", "sum <B1:A2>", "sum <A3:A1>", "count <B1:A2>"} {
		v += row(fcell("ooow:"+f), `<table:table-cell/>`, `<table:table-cell/>`)
	}
	v += `</table:table>`
	got, _ := tableTexts(t, doc{body: h + v}, "H")
	// The first rows' cells print first; the formulas sit in the first
	// column of the rows after them.
	var hs []string
	for i := 8; i < len(got); i += 3 {
		hs = append(hs, got[i])
	}
	if want := "13|13|18|31|146|109|216|255|" + faultyFormula + "|18|146|2|32|5"; strings.Join(hs, "|") != want {
		t.Errorf("spanning columns: %q, want %q", strings.Join(hs, "|"), want)
	}
	got, _ = tableTexts(t, doc{body: h + v}, "V")
	var vs []string
	for i := 8; i < len(got); i += 3 {
		vs = append(vs, got[i])
	}
	if want := "33|5|6.2|8|" + faultyFormula + "|0|1|6|8|11|33|3"; strings.Join(vs, "|") != want {
		t.Errorf("spanning rows: %q, want %q", strings.Join(vs, "|"), want)
	}
}

// TestTableFormula_OrderCyclesAndOtherTables locks formulas that read
// formula cells below them and in later tables, circles of formulas,
// user fields and the cell of a nested table.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, A1 <B1>+1 over B1
//     <C1>*2 and C1 5 prints 11 and 10; a formula reading a later table's
//     formula cell prints its computed value; B1 <B2> and B2 <B1>+1 print
//     the error text both, and so does sum <B1:B3> in B3; <A1>+uf adds
//     the user field uf; a cell holding a table read by <B1>+1 is an
//     error while the nested table's own <A1>+1 reads its own A1.
func TestTableFormula_OrderCyclesAndOtherTables(t *testing.T) {
	t.Parallel()
	row := func(cells ...string) string {
		return `<table:table-row>` + strings.Join(cells, "") + `</table:table-row>`
	}
	inner := `<table:table-cell><table:table table:name="Inner"><table:table-column table:number-columns-repeated="2"/>` +
		row(vcell("100"), fcell("ooow:<A1>+1")) + `</table:table></table:table-cell>`
	body := `<text:user-field-decls><text:user-field-decl office:value-type="float" office:value="50" text:name="uf"/></text:user-field-decls>` +
		`<table:table table:name="T"><table:table-column table:number-columns-repeated="3"/>` +
		row(fcell("ooow:<B1>+1"), fcell("ooow:<C1>*2"), vcell("5")) +
		row(fcell("ooow:<B2>"), fcell("ooow:<A2>+1"), fcell("ooow:<Later.A1>+1")) +
		row(fcell("ooow:<A1>+uf"), fcell("ooow:sum <B1:B3>"), fcell("ooow:<A1>+zzz")) +
		row(vcell("2"), inner, fcell("ooow:<B4>+1")) +
		`</table:table>` +
		`<table:table table:name="Later"><table:table-column/>` + row(fcell("ooow:10*2")) + `</table:table>`
	got, _ := tableTexts(t, doc{body: body}, "T")
	want := []string{"11", "10", "5", faultyFormula, faultyFormula, "21", "61", faultyFormula, "11", "2", "100101", "100", "101", faultyFormula}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("cells %q, want %q", strings.Join(got, "|"), strings.Join(want, "|"))
	}
}

// TestTableFormula_IncorrectSum locks the totals of an expense table
// written with Writer's list syntax and a trailing range, the cells of
// its rows spanning two columns.
func TestTableFormula_IncorrectSum(t *testing.T) {
	t.Parallel()
	auto := `<number:currency-style style:name="NC"><number:number number:decimal-places="0" number:min-decimal-places="0" number:min-integer-digits="1" number:grouping="true"/><number:text> </number:text><number:currency-symbol>€</number:currency-symbol></number:currency-style>` +
		`<style:style style:name="cc" style:family="table-cell" style:data-style-name="NC"/>`
	cur := func(v string) string {
		return tcell(`table:style-name="cc" office:value-type="currency" office:currency="EUR" office:value="`+v+`"`, v+" €")
	}
	sum := func(f string) string {
		return tcell(`table:style-name="cc" table:formula="`+html.EscapeString(f)+`" office:value-type="currency" office:currency="EUR" office:value="0"`, "0 €")
	}
	str := func(s string) string { return tcell(`office:value-type="string"`, s) }
	span := func(s string) string {
		return tcell(`table:number-columns-spanned="2" office:value-type="string"`, s) + `<table:covered-table-cell/>`
	}
	row := func(cells ...string) string {
		return `<table:table-row>` + strings.Join(cells, "") + `</table:table-row>`
	}
	body := `<table:table table:name="T"><table:table-column table:number-columns-repeated="4"/>` +
		`<table:table-header-rows>` + row(str("2017:"), str("über 8 h"), str("215 Tage * 12 €/Tag ="), cur("2580")) + `</table:table-header-rows>` +
		row(str(""), span("ersetzt"), cur("-1302")) +
		row(str(""), span("Summe"), sum("ooow:sum(<D1>|<C2>)<D1:C2>")) +
		row(str(""), str(""), str(""), `<table:table-cell><text:p/></table:table-cell>`) +
		row(str("2019:"), str("über 8 h"), str("225 Tage * 12 €/Tag ="), cur("2700")) +
		row(str(""), str("über 24 h"), str("6 Tage * 24 €/Tag ="), cur("144")) +
		row(str(""), span("Kürzung"), cur("-134")) +
		row(str(""), span("verbleiben"), sum("ooow:sum(<D5>|<D6>|<C7>)<D5:C7>")) +
		row(str(""), span("ersetzt"), cur("-1284")) +
		row(str(""), span("Summe"), sum("ooow:sum(<D5>|<D6>|<C7>|<C9>)<D5:C9>")) +
		`</table:table>`
	got, _ := tableTexts(t, doc{contentAuto: auto, body: body}, "T")
	var totals []string
	for _, s := range got {
		if strings.HasSuffix(s, "€") && !strings.Contains(s, "=") {
			totals = append(totals, s)
		}
	}
	if want := "-1,302 €|1,278 €|2,700 €|144 €|-134 €|2,710 €|-1,284 €|4,136 €"; strings.Join(totals, "|") != want {
		t.Errorf("amounts %q, want %q", strings.Join(totals, "|"), want)
	}
}

// formulaTable returns a table:table element named name of rows rows of
// one cell each, cell(r) giving the attributes of row r's cell (0-based)
// and its paragraph text.
func formulaTable(name string, rows int, cell func(r int) (attrs []xml.Attr, text string)) *odf.Element {
	t := &odf.Element{Name: xml.Name{Space: odf.NSTable, Local: "table"}, Attr: []xml.Attr{{Name: xml.Name{Space: odf.NSTable, Local: "name"}, Value: name}}}
	for r := range rows {
		attrs, s := cell(r)
		p := &odf.Element{Name: xml.Name{Space: odf.NSText, Local: "p"}, Children: []*odf.Element{{Text: s}}}
		c := &odf.Element{Name: xml.Name{Space: odf.NSTable, Local: "table-cell"}, Attr: attrs, Children: []*odf.Element{p}}
		t.Children = append(t.Children, &odf.Element{Name: xml.Name{Space: odf.NSTable, Local: "table-row"}, Children: []*odf.Element{c}})
	}
	return t
}

// tableAttr returns the attribute table:local.
func tableAttr(local, v string) xml.Attr {
	return xml.Attr{Name: xml.Name{Space: odf.NSTable, Local: local}, Value: v}
}

// TestTableFormula_ColumnOfRunningSumsIsBounded locks the bound on the
// cells formulas read: a column of 100,000 cells each summing the cells
// above it, five billion reads if computed in full, reads at most
// [maxTableFormulaReads] cells and computes at most [maxTableFormulas]
// formulas; the cells past the bounds keep their stored values.
func TestTableFormula_ColumnOfRunningSumsIsBounded(t *testing.T) {
	t.Parallel()
	const rows = maxTableCells
	tab := formulaTable("T", rows, func(r int) ([]xml.Attr, string) {
		if r == 0 {
			return []xml.Attr{{Name: xml.Name{Space: odf.NSOffice, Local: "value-type"}, Value: "float"}, {Name: xml.Name{Space: odf.NSOffice, Local: "value"}, Value: "1"}}, "1"
		}
		return []xml.Attr{tableAttr("formula", fmt.Sprintf("ooow:sum <A1:A%d>", r))}, "0"
	})
	b := &builder{ctx: context.Background(), warned: map[string]bool{}}
	computed, refused := 0, 0
	for _, row := range tab.Children[1:] {
		r := b.tableFormula(tab, row.Children[0])
		switch r.st {
		case wOK:
			computed++
		case wRefused:
			refused++
		case wFaulty:
			t.Fatalf("a running sum is an error")
		}
	}
	if b.calc.reads > maxTableFormulaReads {
		t.Errorf("%d cells read, the cap is %d", b.calc.reads, maxTableFormulaReads)
	}
	if computed == 0 || refused == 0 || computed+refused != rows-1 {
		t.Errorf("%d computed, %d refused of %d", computed, refused, rows-1)
	}
	if !hasWarning(b, warn.LimitReached) {
		t.Error("no warning at the cap")
	}
}

// TestTableFormula_FormulasOfATableAreCapped locks [maxTableFormulas]:
// the formulas of a table past the cap keep their stored values.
func TestTableFormula_FormulasOfATableAreCapped(t *testing.T) {
	t.Parallel()
	tab := formulaTable("T", maxTableFormulas+2, func(int) ([]xml.Attr, string) {
		return []xml.Attr{tableAttr("formula", "ooow:1+1")}, "0"
	})
	b := &builder{ctx: context.Background(), warned: map[string]bool{}}
	var last wresult
	for _, row := range tab.Children {
		last = b.tableFormula(tab, row.Children[0])
	}
	if last.st != wRefused {
		t.Errorf("the last formula past the cap is %v, want refused", last.st)
	}
	if first := b.calc.done[tab.Children[0].Children[0]]; first.st != wOK || first.v != 2 {
		t.Errorf("the first formula is %+v, want 2", first)
	}
}

// TestTableFormula_DepthAndLengthAreCapped locks [maxTableFormulaDepth]
// and [maxTableFormulaLen]: a chain of formula cells each reading the
// next, deeper than the cap, a formula nesting its parentheses past it
// and one longer than the cap keep their stored values without exhausting
// the stack.
func TestTableFormula_DepthAndLengthAreCapped(t *testing.T) {
	t.Parallel()
	const chain = 10 * maxTableFormulaDepth
	tab := formulaTable("T", chain+3, func(r int) ([]xml.Attr, string) {
		switch {
		case r < chain:
			return []xml.Attr{tableAttr("formula", fmt.Sprintf("ooow:<A%d>+1", r+2))}, "0"
		case r == chain+1:
			return []xml.Attr{tableAttr("formula", "ooow:"+strings.Repeat("(", 2*maxTableFormulaDepth)+"1"+strings.Repeat(")", 2*maxTableFormulaDepth))}, "0"
		case r == chain+2:
			return []xml.Attr{tableAttr("formula", "ooow:1"+strings.Repeat("+1", maxTableFormulaLen))}, "0"
		}
		return []xml.Attr{{Name: xml.Name{Space: odf.NSOffice, Local: "value-type"}, Value: "float"}, {Name: xml.Name{Space: odf.NSOffice, Local: "value"}, Value: "5"}}, "5"
	})
	b := &builder{ctx: context.Background(), warned: map[string]bool{}}
	cellAt := func(r int) *odf.Element { return tab.Children[r].Children[0] }
	if r := b.tableFormula(tab, cellAt(0)); r.st != wRefused {
		t.Errorf("the head of a chain deeper than the cap: %+v, want refused", r)
	}
	for r := range chain {
		b.tableFormula(tab, cellAt(r))
	}
	if r := b.calc.done[cellAt(chain-1)]; r.st != wOK || r.v != 6 {
		t.Errorf("the last link: %+v, want 6", r)
	}
	for _, r := range []int{chain + 1, chain + 2} {
		if got := b.tableFormula(tab, cellAt(r)); got.st != wRefused {
			t.Errorf("row %d: %+v, want refused", r+1, got)
		}
	}
}

// TestCellName locks Writer's cell names: 52 letters a column.
func TestCellName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		s        string
		row, col int
		ok       bool
	}{
		{"A1", 0, 0, true}, {"Z1", 0, 25, true}, {"a1", 0, 26, true}, {"z3", 2, 51, true},
		{"AA1", 0, 52, true}, {"A01", 0, 0, true}, {"A0", 0, 0, false}, {"A", 0, 0, false},
		{"1", 0, 0, false}, {"A-1", 0, 0, false}, {"AAAAA1", 0, 0, false}, {"A99999999999", 0, 0, false},
	} {
		row, col, ok := cellName(tc.s)
		if ok != tc.ok || ok && (row != tc.row || col != tc.col) {
			t.Errorf("cellName(%q) = %d, %d, %v", tc.s, row, col, ok)
		}
	}
}

// TestCellNumber locks Writer's reading of a cell's text as a number.
func TestCellNumber(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		s, dec, grp string
		n           float64
		blank       bool
		st          wstatus
	}{
		{"42", ".", ",", 42, false, wOK},
		{" 42 ", ".", ",", 42, false, wOK},
		{"1,234.5", ".", ",", 1234.5, false, wOK},
		{"1.234,5", ",", ".", 1234.5, false, wOK},
		{"-3", ".", ",", -3, false, wOK},
		{"1.5e2", ".", ",", 150, false, wOK},
		{"50%", ".", ",", 0.5, false, wOK},
		{"abc", ".", ",", 0, true, wOK},
		{"", ".", ",", 0, true, wOK},
		{"TRUE", ".", ",", 0, false, wRefused},
		{"12 kg", ".", ",", 0, false, wRefused},
		{"3/4", ".", ",", 0, false, wRefused},
		{"1.234,5", ".", ",", 0, false, wRefused},
	} {
		it, st := cellNumber(tc.s, tc.dec, tc.grp)
		if st != tc.st || st == wOK && (it.n != tc.n || it.blank != tc.blank) {
			t.Errorf("cellNumber(%q) = %+v, %v", tc.s, it, st)
		}
	}
}
