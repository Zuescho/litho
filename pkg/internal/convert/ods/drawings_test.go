package ods

import (
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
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

// TestLinkAxisFormats formats a value axis linked to its source in the
// format most of its series' first cells hold, a series whose rows are
// all hidden holding General, General winning a tie.
func TestLinkAxisFormats(t *testing.T) {
	money := &sheet.Style{Format: `#,##0.00 "€"`}
	row := func(i int, hidden bool) sheet.Row {
		return sheet.Row{Index: i, Hidden: hidden, Cells: []sheet.Cell{{Column: 0, Style: money, Value: sheet.Value{Kind: sheet.Number, Number: 1}}}}
	}
	for _, tt := range []struct {
		hidden []bool
		want   string
	}{
		{[]bool{false, false, true}, `#,##0.00 "€"`},
		{[]bool{false, true, true}, "General"},
		{[]bool{false, true}, "General"},
		{[]bool{false, false}, `#,##0.00 "€"`},
	} {
		sh := &sheet.Sheet{Name: "S"}
		g := &chart.Group{YAxis: 1}
		for i, h := range tt.hidden {
			sh.Rows = append(sh.Rows, row(i, h))
			g.Series = append(g.Series, &chart.Series{Values: chart.Data{Ref: fmt.Sprintf("S.A%d:S.A%d", i+1, i+1)}})
		}
		c := &chart.Chart{Groups: []*chart.Group{g}, Axes: []*chart.Axis{
			{Kind: chart.CategoryAxis, SourceLinked: true},
			{Kind: chart.ValueAxis, SourceLinked: true, Format: "saved"},
		}}
		r := &reader{doc: &sheet.Document{Sheets: []*sheet.Sheet{sh}}}
		r.linkAxisFormats(c, true)
		if got := c.Axes[1].Format; got != tt.want {
			t.Errorf("hidden %v: format %q, want %q", tt.hidden, got, tt.want)
		}
		if c.Axes[0].Format != "" {
			t.Errorf("hidden %v: the category axis took %q", tt.hidden, c.Axes[0].Format)
		}
	}
}
