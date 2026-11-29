package ods

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
)

// TestLiveValues reads a chart range from the sheet's cells, the hidden
// rows left out when visible, and leaves a range of rows and columns both
// to the chart's table.
func TestLiveValues(t *testing.T) {
	num := func(col int, v float64) sheet.Cell {
		return sheet.Cell{Column: col, Value: sheet.Value{Kind: sheet.Number, Number: v}}
	}
	sh := &sheet.Sheet{Name: "S", Rows: []sheet.Row{
		{Index: 0, Cells: []sheet.Cell{num(0, 1), num(1, 10)}},
		{Index: 1, Hidden: true, Cells: []sheet.Cell{num(0, 2), num(1, 20)}},
		{Index: 2, Cells: []sheet.Cell{num(0, 3), num(1, 30)}},
	}}
	r := &reader{doc: &sheet.Document{Sheets: []*sheet.Sheet{sh}}}
	if v := r.liveValues("S.A1:S.A3", true); len(v) != 2 || v[1].Number != 3 {
		t.Errorf("visible values %v, want 1 and 3", v)
	}
	if v := r.liveValues("S.A1:S.A3", false); len(v) != 3 {
		t.Errorf("values %v, want all three", v)
	}
	if v := r.liveValues("S.A1:S.B3", true); v != nil {
		t.Errorf("a range of rows and columns read %v, want nil", v)
	}
}
