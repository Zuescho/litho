package xlsx

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/models"
)

// recalculated reads a workbook into the model under a recalculation mode.
func recalculated(t *testing.T, data []byte, mode models.Recalculation) *sheet.Document {
	t.Helper()
	doc, _, err := load(context.Background(), bytes.NewReader(data), testFonts(t), office.Options{Recalculation: mode})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestRead_RecalculatedFormulas checks the formulas a workbook computed again
// keeps: those of cells that share one, each with how far its references move,
// and none for an array and a data table, which are counted.
func TestRead_RecalculatedFormulas(t *testing.T) {
	t.Parallel()
	ws := `<sheetData>` +
		`<row r="1"><c r="A1"><v>2</v></c><c r="B1"><f t="shared" ref="B1:C2" si="0">A1*2</f><v>9</v></c><c r="C1"><f t="shared" si="0"/><v>9</v></c></row>` +
		`<row r="2"><c r="A2"><v>3</v></c><c r="B2"><f t="shared" si="0"/></c><c r="C2"><f t="shared" si="7"/><v>9</v></c></row>` +
		`<row r="3"><c r="A3"><f t="array" ref="A3">SUM(A1:A2*2)</f><v>9</v></c><c r="B3"><f t="dataTable" ref="B3" r1="A1"/><v>9</v></c></row>` +
		`</sheetData>`
	doc := recalculated(t, oneSheet(t, ws), models.RecalculateAlways)
	if !doc.Recalculated || doc.KeptFormulas != 2 {
		t.Errorf("recalculated %v, %d formulas kept, want the array and the data table", doc.Recalculated, doc.KeptFormulas)
	}
	for _, tc := range []struct {
		row, col int
		formula  string
		move     [2]int
	}{
		{0, 1, "A1*2", [2]int{}},
		{0, 2, "A1*2", [2]int{0, 1}},
		{1, 1, "A1*2", [2]int{1, 0}},
		{1, 2, sharedPending, [2]int{}},
		{2, 0, "", [2]int{}},
		{2, 1, "", [2]int{}},
	} {
		c, ok := cellAt(doc.Sheets[0], tc.row, tc.col)
		if !ok || c.Formula != tc.formula || doc.FormulaOffsets[[3]int{0, tc.row, tc.col}] != tc.move {
			t.Errorf("cell %d, %d: %q moved %v, want %q moved %v", tc.row, tc.col, c.Formula, doc.FormulaOffsets[[3]int{0, tc.row, tc.col}], tc.formula, tc.move)
		}
	}
}

// TestRead_SharedFormulasWithoutResults checks that the cells of a shared
// formula the file stores no result for are computed, whichever cells do have
// one.
func TestRead_SharedFormulasWithoutResults(t *testing.T) {
	t.Parallel()
	ws := `<sheetData>` +
		`<row r="1"><c r="A1"><v>2</v></c><c r="B1"><f t="shared" ref="B1:B4" si="0">A1*2</f><v>9</v></c></row>` +
		`<row r="2"><c r="A2"><v>3</v></c><c r="B2"><f t="shared" si="0"/></c></row>` +
		`<row r="3"><c r="A3"><v>4</v></c><c r="B3"><f t="shared" si="0"/><v>7</v></c></row>` +
		`</sheetData>`
	doc := recalculated(t, oneSheet(t, ws), models.RecalculateAsNeeded)
	for row, want := range []string{"", "A1*2", ""} {
		c, ok := cellAt(doc.Sheets[0], row, 1)
		if !ok || c.Formula != want || c.NoResult != (want != "") {
			t.Errorf("row %d: %q, no result %v, want %q", row+1, c.Formula, c.NoResult, want)
		}
	}
	if doc.Recalculated || doc.FormulaOffsets[[3]int{0, 1, 1}] != [2]int{1, 0} {
		t.Errorf("recalculated %v, moved %v", doc.Recalculated, doc.FormulaOffsets)
	}
}

// TestRead_FullCalcOnLoad checks that a workbook that asks to be computed as
// it opens is, unless the caller asks for its cached results.
func TestRead_FullCalcOnLoad(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{name: "S", xml: `<sheetData><row r="1"><c r="A1"><f>1+1</f><v>7</v></c></row></sheetData>`}}, minimalStyles, "", `<calcPr calcId="1" fullCalcOnLoad="1"/>`, nil)
	data := zipFiles(t, files)
	for mode, want := range map[models.Recalculation]bool{models.RecalculateAsNeeded: true, models.RecalculateAlways: true, models.RecalculateNever: false} {
		doc := recalculated(t, data, mode)
		if doc.Recalculated != want || (doc.Sheets[0].Rows[0].Cells[0].Formula != "") != want {
			t.Errorf("mode %d: recalculated %v, want %v", mode, doc.Recalculated, want)
		}
	}
}

// TestRead_ResultsInRulesAndCharts checks that the rules of the conditional
// formats and the charts take the results of formulas the file stores no
// result for: a chain of a hundred cells, whose first holds 100, the range of
// a colour scale, a data bar, icons and a share of its values, and operands
// that name a cell of each sheet.
func TestRead_ResultsInRulesAndCharts(t *testing.T) {
	t.Parallel()
	const n = 100
	var rows strings.Builder
	for r := 1; r <= n; r++ {
		f := "1"
		if r < n {
			f = "A" + strconv.Itoa(r+1) + "+1"
		}
		fmt.Fprintf(&rows, `<row r="%d"><c r="A%d"><f>%s</f></c></row>`, r, r, f)
	}
	format := func(typ, rest string) string {
		return `<conditionalFormatting sqref="A1:A100"><cfRule type="` + typ + `" priority="1" ` + rest + `</cfRule></conditionalFormatting>`
	}
	ends := `<cfvo type="min"/><cfvo type="max"/>`
	first := testSheet{
		name: "S",
		xml: `<sheetData>` + rows.String() + `</sheetData>` +
			format("colorScale", `><colorScale>`+ends+`<color rgb="FFFF0000"/><color rgb="FF00FF00"/></colorScale>`) +
			format("dataBar", `><dataBar><cfvo type="num" val="$A$100"/><cfvo type="max"/><color rgb="FF638EC6"/></dataBar>`) +
			format("iconSet", `><iconSet iconSet="3Arrows"><cfvo type="percent" val="0"/><cfvo type="percent" val="50"/><cfvo type="percentile" val="100"/></iconSet>`) +
			format("top10", `percent="1" rank="10">`) +
			format("cellIs", `operator="between"><formula>$A$90</formula><formula>T!$A$1</formula>`) +
			`<drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}
	second := testSheet{name: "T", xml: `<sheetData><row r="1"><c r="A1"><f>S!A1*2</f></c></row></sheetData>`}
	data := zipFiles(t, workbookFiles([]testSheet{first, second}, minimalStyles, "", "", map[string]string{
		"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="2540000"/>` +
			`<xdr:graphicFrame macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="2" name="Chart"/><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr><xdr:xfrm/>` +
			`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart r:id="rIdC"/></a:graphicData></a:graphic></xdr:graphicFrame><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`,
		"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rIdC" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chart" Target="../charts/chart1.xml"/></Relationships>`,
		"xl/charts/chart1.xml": `<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart><c:plotArea><c:barChart><c:barDir val="col"/><c:grouping val="clustered"/>` +
			`<c:ser><c:idx val="0"/><c:order val="0"/><c:val><c:numRef><c:f>S!$A$1:$A$3</c:f></c:numRef></c:val></c:ser><c:axId val="1"/><c:axId val="2"/></c:barChart>` +
			`<c:catAx><c:axId val="1"/><c:crossAx val="2"/></c:catAx><c:valAx><c:axId val="2"/><c:crossAx val="1"/></c:valAx></c:plotArea></c:chart></c:chartSpace>`,
	}))
	for _, mode := range []models.Recalculation{models.RecalculateAsNeeded, models.RecalculateAlways} {
		doc := recalculated(t, data, mode)
		if _, err := sheet.Convert(t.Context(), doc, testFonts(t), office.Options{}); err != nil {
			t.Fatal(err)
		}
		sh := doc.Sheets[0]
		want := [][]float64{{1, n}, {1, n}, {1, 50.5, n}, {n / 10}, {11, 2 * n}}
		if len(sh.Conditional) != len(want) {
			t.Fatalf("mode %d: %d formats", mode, len(sh.Conditional))
		}
		for i, c := range sh.Conditional {
			var got []float64
			for _, v := range c.Rules[0].Values {
				got = append(got, v.Number)
			}
			if !slices.Equal(got, want[i]) || c.Rules[0].Formula != "" {
				t.Errorf("mode %d, format %d: %v, formula %q, want %v", mode, i, got, c.Rules[0].Formula, want[i])
			}
		}
		if got := sh.Drawings[0].Chart.Cells("S!$A$1:$A$3"); !slices.Equal(got, []chart.Value{chart.Num(100), chart.Num(99), chart.Num(98)}) {
			t.Errorf("mode %d: the chart draws %+v", mode, got)
		}
	}
}
