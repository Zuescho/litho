package ods

import (
	"fmt"
	"strings"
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

// TestLinkAxisFormats_PercentStacked formats a linked value axis of a
// percent-stacked group in 0%, whatever its series' cells hold.
func TestLinkAxisFormats_PercentStacked(t *testing.T) {
	money := &sheet.Style{Format: `#,##0.00 "€"`}
	sh := &sheet.Sheet{Name: "S", Rows: []sheet.Row{{Index: 0, Cells: []sheet.Cell{{Column: 0, Style: money, Value: sheet.Value{Kind: sheet.Number, Number: 1}}}}}}
	for _, tt := range []struct {
		grouping chart.Grouping
		want     string
	}{
		{chart.PercentStacked, "0%"},
		{chart.Stacked, `#,##0.00 "€"`},
	} {
		g := &chart.Group{YAxis: 1, Grouping: tt.grouping, Series: []*chart.Series{{Values: chart.Data{Ref: "S.A1:S.A1"}}}}
		c := &chart.Chart{Groups: []*chart.Group{g}, Axes: []*chart.Axis{
			{Kind: chart.CategoryAxis, SourceLinked: true},
			{Kind: chart.ValueAxis, SourceLinked: true, Format: "0.00 %"},
		}}
		r := &reader{doc: &sheet.Document{Sheets: []*sheet.Sheet{sh}}}
		r.linkAxisFormats(c, true)
		if got := c.Axes[1].Format; got != tt.want {
			t.Errorf("grouping %v: format %q, want %q", tt.grouping, got, tt.want)
		}
	}
}

// TestStackDrawings checks that a sheet's drawings are drawn in Calc's
// layers, the background first, each by draw:z-index (see
// [stackDrawings]), and in the order read when one states none.
func TestStackDrawings(t *testing.T) {
	order := func(keys []stackKey) string {
		ts := &tableState{sh: &sheet.Sheet{}, order: keys}
		for i := range keys {
			ts.sh.Drawings = append(ts.sh.Drawings, sheet.Drawing{Name: string(rune('a' + i))})
		}
		stackDrawings(ts)
		var b strings.Builder
		for _, d := range ts.sh.Drawings {
			b.WriteString(d.Name)
		}
		return b.String()
	}
	if got := order([]stackKey{{z: 4}, {z: 2, back: true}, {z: 1}, {z: 0}}); got != "bdca" {
		t.Errorf("order = %q, want bdca", got)
	}
	if got := order([]stackKey{{z: 4}, {z: -1}, {z: 0, back: true}}); got != "cab" {
		t.Errorf("order without every z-index = %q, want cab", got)
	}
}
