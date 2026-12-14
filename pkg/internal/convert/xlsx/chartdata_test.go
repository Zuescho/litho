package xlsx

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

func TestRangeValues_ReadsTheNamedSheetsCells(t *testing.T) {
	r := &reader{doc: &sheet.Document{Sheets: []*sheet.Sheet{{Name: "My sheet", Rows: []sheet.Row{
		{Index: 1, Cells: []sheet.Cell{{Column: 1, Value: sheet.Value{Kind: sheet.Number, Number: 2.5}}}},
		{Index: 2, Cells: []sheet.Cell{{Column: 1, Value: sheet.Value{Kind: sheet.Text, Text: "x"}}}},
	}}}}}
	got := r.rangeValues("'My sheet'!$B$2:$B$3")
	want := []chart.Value{chart.Num(2.5), {Kind: chart.Text, Text: "x"}}
	if len(got) != len(want) {
		t.Fatalf("got %d values, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("value %d = %v, want %v", i, got[i], want[i])
		}
	}
	if r.rangeValues("Other!$A$1:$A$2") != nil || r.rangeValues("$A$1") != nil {
		t.Error("an unknown or unqualified sheet must resolve to nil")
	}
}

// TestCellValues_ReadsCellsAsExcelDraws locks that a chart's range reads
// the workbook's cells, hidden rows and columns left out only for a chart
// that plots visible cells, and that a range of several rows and columns,
// a category range of several levels, reads none.
func TestCellValues_ReadsCellsAsExcelDraws(t *testing.T) {
	num := func(col int, v float64) sheet.Cell {
		return sheet.Cell{Column: col, Value: sheet.Value{Kind: sheet.Number, Number: v}}
	}
	r := &reader{doc: &sheet.Document{Sheets: []*sheet.Sheet{{
		Name:    "S",
		Columns: []sheet.Column{{First: 1, Last: 1, Hidden: true}},
		Rows: []sheet.Row{
			{Index: 0, Cells: []sheet.Cell{num(0, 1), num(1, 10), num(2, 100)}},
			{Index: 1, Hidden: true, Cells: []sheet.Cell{num(0, 2)}},
			{Index: 2, Cells: []sheet.Cell{num(0, 3)}},
		},
	}}}}
	numbers := func(vs []chart.Value) []float64 {
		var out []float64
		for _, v := range vs {
			out = append(out, v.Number)
		}
		return out
	}
	for _, tc := range []struct {
		ref     string
		visible bool
		want    []float64
	}{
		{"S!$A$1:$A$3", false, []float64{1, 2, 3}},
		{"S!$A$1:$A$3", true, []float64{1, 3}},
		{"S!$A$1:$C$1", false, []float64{1, 10, 100}},
		{"S!$A$1:$C$1", true, []float64{1, 100}},
	} {
		if got := numbers(r.cellValues(tc.ref, tc.visible)); !slices.Equal(got, tc.want) {
			t.Errorf("%s, visible only %v: %v, want %v", tc.ref, tc.visible, got, tc.want)
		}
	}
	if got := r.cellValues("S!$A$2:$A$2", true); got == nil || len(got) != 0 {
		t.Errorf("a hidden row alone gives %v, want no point", got)
	}
	for _, ref := range []string{"S!$A$1:$B$2", "Other!$A$1:$A$2", "$A$1"} {
		if got := r.cellValues(ref, false); got != nil {
			t.Errorf("%s gives %v, want nil", ref, got)
		}
	}
}

// TestCellValues_LeavesATableColumnsTotalsOut locks that a range covering
// a table column's data rows and ending on its totals row draws the data
// rows alone, as Excel draws it, and that a range running past the table
// or starting on its header keeps every row.
func TestCellValues_LeavesATableColumnsTotalsOut(t *testing.T) {
	var rows []sheet.Row
	for i := range 5 {
		rows = append(rows, sheet.Row{Index: i, Cells: []sheet.Cell{{Column: 0, Value: sheet.Value{Kind: sheet.Number, Number: float64(i)}}}})
	}
	sh := &sheet.Sheet{Name: "S", Rows: rows}
	r := &reader{
		doc:        &sheet.Document{Sheets: []*sheet.Sheet{sh}},
		tableAreas: []tableArea{{name: "T", sh: sh, area: sheet.Range{FirstRow: 0, LastRow: 3, LastColumn: 1}, totals: 1}},
	}
	for _, tc := range []struct {
		ref  string
		want []float64
	}{
		{"S!$A$2:$A$4", []float64{1, 2}},
		{"S!$A$2:$A$5", []float64{1, 2, 3, 4}},
		{"S!$A$1:$A$4", []float64{0, 1, 2, 3}},
	} {
		var got []float64
		for _, v := range r.cellValues(tc.ref, false) {
			got = append(got, v.Number)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.ref, got, tc.want)
		}
	}
}

// TestCellValues_ReadsAtMostASeriesPoints checks that a union of areas
// reads no more values than a series draws: 256 areas of a whole column
// each give chart.MaxPoints values, and the union stops at the first's.
func TestCellValues_ReadsAtMostASeriesPoints(t *testing.T) {
	r := &reader{doc: &sheet.Document{Sheets: []*sheet.Sheet{{Name: "S"}}}}
	ref := strings.Repeat("S!$A$1:$A$1048576,", maxAreas-1) + "S!$A$1:$A$1048576"
	if got := r.cellValues(ref, false); len(got) != chart.MaxPoints || cap(got) > 2*chart.MaxPoints {
		t.Errorf("%d values, capacity %d; want %d", len(got), cap(got), chart.MaxPoints)
	}
}

// TestChartData_ReadsARangeOnceAndChargesIt checks that a chart range is
// read from the cells once for every chart and drawing of a chart that
// names it, its values charged to the budget, and that a range the budget
// cannot hold reads nothing.
func TestChartData_ReadsARangeOnceAndChargesIt(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	r := &reader{ctx: ctx}
	reads := 0
	read := func(n int) func() []chart.Value {
		return func() []chart.Value { reads++; return make([]chart.Value, n) }
	}
	k := chartRange{ref: "S!$A$1:$A$100"}
	for range 10 {
		if got := r.chartData(k, read(100)); len(got) != 100 {
			t.Fatalf("%d values", len(got))
		}
	}
	if reads != 1 || mem.Held() != 100*chartValueCost {
		t.Errorf("%d reads, %d bytes held; want 1 and %d", reads, mem.Held(), 100*chartValueCost)
	}
	if got := r.chartData(chartRange{ref: "S!$A$1:$A$100", visible: true}, read(100)); len(got) != 100 || reads != 2 {
		t.Errorf("the visible cells of the range read with the others")
	}
	if got := r.chartData(chartRange{ref: "S!$B:$B"}, read(chart.MaxPoints*4)); got != nil || !errors.Is(mem.Err(), limits.ErrMemoryBudget) {
		t.Errorf("a range past the budget gives %d values, budget %v", len(got), mem.Err())
	}
}
