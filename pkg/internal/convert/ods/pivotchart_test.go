package ods

import (
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
)

// TestRead_PivotChartButtons locks the field buttons a chart drawn from
// a pivot table takes from the table: its page, row and column fields in
// document order, the data field's button where the data field stands,
// and the filtered fields' blue arrows.
func TestRead_PivotChartButtons(t *testing.T) {
	manifest := `<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0">` +
		`<manifest:file-entry manifest:full-path="/" manifest:media-type="application/vnd.oasis.opendocument.spreadsheet"/>` +
		`<manifest:file-entry manifest:full-path="Object 1/" manifest:media-type="application/vnd.oasis.opendocument.chart"/>` +
		`<manifest:file-entry manifest:full-path="Object 2/" manifest:media-type="application/vnd.oasis.opendocument.chart"/></manifest:manifest>`
	member := func(name, display string) string {
		return `<table:data-pilot-member table:name="` + name + `" table:display="` + display + `"/>`
	}
	field := func(name, orient, extra, members string) string {
		return `<table:data-pilot-field table:source-field-name="` + name + `" table:orientation="` + orient + `"` + extra + `>` +
			`<table:data-pilot-level><table:data-pilot-members>` + members + `</table:data-pilot-members></table:data-pilot-level></table:data-pilot-field>`
	}
	content := `<office:document-content ` + nsDecl + `><office:body><office:spreadsheet><table:table table:name="S">` +
		`<table:table-row><table:table-cell>` +
		`<draw:frame svg:x="0in" svg:y="0in" svg:width="2in" svg:height="1in"><draw:object xlink:href="./Object 1"/></draw:frame>` +
		`<draw:frame svg:x="0in" svg:y="1in" svg:width="2in" svg:height="1in"><draw:object xlink:href="./Object 2"/></draw:frame>` +
		`</table:table-cell></table:table-row></table:table>` +
		`<table:data-pilot-tables><table:data-pilot-table table:name="Other"/><table:data-pilot-table table:name="Pivot1">` +
		field("", "column", ` table:is-data-layout-field="true"`, "") +
		field("Region", "page", "", member("North", "true")+member("South", "false")) +
		field("Year", "page", ` table:selected-page="2024"`, "") +
		field("Shop", "page", "", "") +
		field("Segment", "row", "", member("Big", "false")) +
		field("Size", "row", ` xmlns:tableooo="http://openoffice.org/2009/table" tableooo:display-name="Shown"`, "") +
		field("Month", "column", "", "") +
		field("Sales", "data", "", "") +
		`</table:data-pilot-table></table:data-pilot-tables>` +
		`</office:spreadsheet></office:body></office:document-content>`
	chartDoc := func(source string) string {
		return `<office:document-content ` + nsDecl + ` xmlns:chart="urn:oasis:names:tc:opendocument:xmlns:chart:1.0">` +
			`<office:body><office:chart><chart:chart chart:class="chart:bar" svg:width="2in" svg:height="1in" loext:data-pilot-source="` + source + `"><chart:plot-area>` +
			`<chart:series chart:values-cell-range-address="S.B2:S.B3"/></chart:plot-area></chart:chart></office:chart></office:body></office:document-content>`
	}
	data := zipOf(t, "mimetype", "application/vnd.oasis.opendocument.spreadsheet", "META-INF/manifest.xml", manifest, "content.xml", content,
		"Object 1/content.xml", chartDoc("Pivot1"), "Object 2/content.xml", chartDoc("Missing"))
	doc, _ := read(t, data)
	ds := doc.Sheets[0].Drawings
	if len(ds) != 2 || ds[0].Chart == nil || ds[1].Chart == nil {
		t.Fatalf("drawings = %+v", ds)
	}
	want := &chart.FieldButtons{
		Page: []chart.FieldButton{
			{Label: "Region | - multiple -", Filtered: true},
			{Label: "Year | 2024", Filtered: true},
			{Label: "Shop | - all -"},
		},
		Row:    []chart.FieldButton{{Label: "Segment", Filtered: true}, {Label: "Size"}},
		Legend: []chart.FieldButton{{Label: "Data", Data: true}, {Label: "Month"}},
	}
	if got := ds[0].Chart.FieldButtons; !reflect.DeepEqual(got, want) {
		t.Errorf("buttons = %+v, want %+v", got, want)
	}
	if got := ds[1].Chart.FieldButtons; got != nil {
		t.Errorf("a chart of a missing pivot table has buttons %+v", got)
	}
}
