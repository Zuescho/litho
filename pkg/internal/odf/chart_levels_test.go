package odf

import (
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
)

// TestChartFromDocument_CategoryLevels locks the categories of several
// levels a chart's table lists as text:list items, outermost first, an
// empty item going on with the group above, and the pivot table the chart
// names; categories of one row keep their items as one label.
func TestChartFromDocument_CategoryLevels(t *testing.T) {
	cell := func(joined string, items ...string) string {
		s := `<table:table-cell office:value-type="string"><text:p>` + joined + `</text:p><text:list>`
		for _, it := range items {
			s += `<text:list-item><text:p>` + it + `</text:p></text:list-item>`
		}
		return s + `</text:list>`
	}
	// row returns a table row of the category cell cat and the value v,
	// the first row's cells marked with the ranges they cache.
	row := func(cat, desc, v string) string {
		catG, valG := "", ""
		if desc != "" {
			catG, valG = `<draw:g><svg:desc>`+desc+`</svg:desc></draw:g>`, `<draw:g><svg:desc>Data 1</svg:desc></draw:g>`
		}
		return `<table:table-row>` + cat + catG + `</table:table-cell><table:table-cell office:value-type="float" office:value="` + v + `"><text:p>` + v + `</text:p>` + valG + `</table:table-cell></table:table-row>`
	}
	table := func(addr string) string {
		return `<table:table table:name="local-table"><table:table-header-columns><table:table-column/></table:table-header-columns>` +
			`<table:table-header-rows><table:table-row><table:table-cell><text:p/></table:table-cell><table:table-cell office:value-type="string"><text:p>S</text:p><draw:g><svg:desc>Label 1</svg:desc></draw:g></table:table-cell></table:table-row></table:table-header-rows>` +
			`<table:table-rows>` + row(cell("DE Berlin", "DE", "Berlin"), addr, "1") + row(cell("DE Munich", "", "Munich"), "", "2") + row(cell("FR Paris", "FR", "Paris"), "", "3") +
			`</table:table-rows></table:table>`
	}
	doc := func(addr string) string {
		return `<office:document-content ` + chartNS + `><office:body><office:chart>` +
			`<chart:chart svg:width="16cm" svg:height="9cm" chart:class="chart:bar" loext:data-pilot-source="Pivot1"><chart:plot-area>` +
			`<chart:axis chart:dimension="x" chart:name="primary-x"><chart:categories table:cell-range-address="` + addr + `"/></chart:axis>` +
			`<chart:axis chart:dimension="y" chart:name="primary-y"/>` +
			`<chart:series chart:values-cell-range-address="Data 1" chart:label-cell-address="Label 1"/></chart:plot-area>` + table(addr) +
			`</chart:chart></office:chart></office:body></office:document-content>`
	}
	c := readODFChart(t, doc("Categories"))
	if c.PivotSource != "Pivot1" {
		t.Errorf("pivot source %q", c.PivotSource)
	}
	cats := c.Groups[0].Series[0].Categories
	if want := []chart.Value{chart.Str("Berlin"), chart.Str("Munich"), chart.Str("Paris")}; !reflect.DeepEqual(cats.Values, want) {
		t.Errorf("inner = %+v, want %+v", cats.Values, want)
	}
	if want := [][]chart.Value{{chart.Str("DE"), {}, chart.Str("FR")}}; !reflect.DeepEqual(cats.Levels, want) {
		t.Errorf("levels = %+v, want %+v", cats.Levels, want)
	}
	c = readODFChart(t, doc("Sheet1.A2:Sheet1.A4"))
	if cats := c.Groups[0].Series[0].Categories; cats.Levels != nil || cats.Values[0] != chart.Str("DE Berlin") {
		t.Errorf("categories of one column = %+v", cats)
	}
}
