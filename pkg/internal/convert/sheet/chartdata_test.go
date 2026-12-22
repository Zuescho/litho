package sheet

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

func TestChartValues_ReadsTheCellsRowByRow(t *testing.T) {
	sh := &Sheet{Rows: []Row{
		{Index: 1, Cells: []Cell{{Column: 1, Value: Value{Kind: Number, Number: 2.5}}}},
		{Index: 3, Cells: []Cell{{Column: 1, Value: Value{Kind: Text, Text: "x"}}, {Column: 2, Value: Value{Kind: Bool, Number: 1}}}},
	}}
	got := ChartValues(sh, Range{FirstRow: 1, FirstColumn: 1, LastRow: 3, LastColumn: 2})
	want := []chart.Value{chart.Num(2.5), {}, {}, {}, {Kind: chart.Text, Text: "x"}, chart.Num(1)}
	if len(got) != len(want) {
		t.Fatalf("got %d values, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("value %d = %v, want %v", i, got[i], want[i])
		}
	}
}

// TestChartFormat checks that the source format of a chart range is its
// first cell's: the cell's style, else its row's, else its column's, else
// the default, a style's chart format over its format.
func TestChartFormat(t *testing.T) {
	def := &Style{Format: "0.0"}
	sh := &Sheet{
		Columns: []Column{{First: 3, Last: 3, Style: &Style{Format: "0%"}}},
		Rows: []Row{
			{Index: 0, Cells: []Cell{{Column: 1, Style: &Style{Format: "#,##0"}}}},
			{Index: 1, Style: &Style{Format: "0.00"}, Cells: []Cell{{Column: 1}, {Column: 2, Style: &Style{Format: "mm/dd/yyyy", ChartFormat: "m/d/yyyy"}}}},
		},
	}
	for _, tc := range []struct {
		rg   Range
		want string
	}{
		{Range{FirstRow: 0, LastRow: 1, FirstColumn: 1, LastColumn: 1}, "#,##0"},
		{Range{FirstRow: 1, LastRow: 1, FirstColumn: 1, LastColumn: 1}, "0.00"},
		{Range{FirstRow: 1, LastRow: 1, FirstColumn: 2, LastColumn: 2}, "m/d/yyyy"},
		{Range{FirstRow: 5, LastRow: 6, FirstColumn: 3, LastColumn: 3}, "0%"},
		{Range{FirstRow: 5, LastRow: 6, FirstColumn: 2, LastColumn: 2}, "0.0"},
	} {
		if got := ChartFormat(sh, def, tc.rg); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.rg, got, tc.want)
		}
	}
}

// TestChartValues_PassesOverHiddenStretches checks that the work of
// reading a chart's range is bounded by the cells the sheet lists, not
// by the range: a range of every row and column of a sheet whose
// unlisted rows or whose columns are hidden, and a row of a full sheet's
// width, read at once with the values of their visible cells.
func TestChartValues_PassesOverHiddenStretches(t *testing.T) {
	const rows, cols = 1 << 20, 1 << 14
	whole := Range{FirstRow: 0, FirstColumn: 0, LastRow: rows - 1, LastColumn: cols - 1}
	wide := make([]Cell, cols)
	for i := range wide {
		wide[i] = Cell{Column: i, Value: Value{Kind: Number, Number: float64(i)}}
	}
	for _, tc := range []struct {
		name  string
		sh    *Sheet
		rg    Range
		calls int
		want  []chart.Value
	}{
		{
			name: "unlisted rows hidden",
			sh: &Sheet{UnlistedRowsHidden: true, Rows: []Row{
				{Index: 5, Cells: []Cell{{Column: 0, Value: Value{Kind: Number, Number: 1}}}},
				{Index: rows - 2, Cells: []Cell{{Column: 0, Value: Value{Kind: Number, Number: 2}}}},
			}},
			rg:    Range{FirstRow: 0, LastRow: rows - 1},
			calls: 20000,
			want:  []chart.Value{chart.Num(1), chart.Num(2)},
		},
		{
			name: "every column hidden",
			sh: &Sheet{Columns: []Column{{First: 0, Last: cols - 1, Hidden: true}}, Rows: []Row{
				{Index: 3, Cells: []Cell{{Column: 7, Value: Value{Kind: Number, Number: 1}}}},
			}},
			rg:    whole,
			calls: 1,
		},
		{
			name:  "a full row",
			sh:    &Sheet{Rows: []Row{{Index: 0, Cells: wide}}},
			rg:    Range{FirstRow: 0, LastRow: 0, LastColumn: cols - 1},
			calls: 200,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			var got []chart.Value
			for range tc.calls {
				got = ChartVisibleValues(tc.sh, tc.rg)
			}
			if d := time.Since(start); d > testlimit.Duration(2*time.Second) {
				t.Fatalf("%d reads took %v", tc.calls, d)
			}
			if tc.want != nil && !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if tc.name == "a full row" && (len(got) != cols || got[cols-1] != chart.Num(cols-1)) {
				t.Errorf("got %d values", len(got))
			}
		})
	}
}

// TestChartValues_SameAsCellByCell checks the reading against one that
// visits every cell of the range, on sheets with hidden rows and columns.
func TestChartValues_SameAsCellByCell(t *testing.T) {
	naive := func(sh *Sheet, rg Range, visible bool) []chart.Value {
		var out []chart.Value
		for ri := rg.FirstRow; ri <= rg.LastRow; ri++ {
			var row *Row
			for i := range sh.Rows {
				if sh.Rows[i].Index == ri {
					row = &sh.Rows[i]
					break
				}
			}
			if visible && ((row != nil && row.Hidden) || (row == nil && sh.UnlistedRowsHidden)) {
				continue
			}
			for c := rg.FirstColumn; c <= rg.LastColumn; c++ {
				hidden := false
				for _, col := range sh.Columns {
					if col.First <= c && c <= col.Last {
						hidden = col.Hidden
						break
					}
				}
				if visible && hidden {
					continue
				}
				out = append(out, chartValue(rowCell(row, c)))
			}
		}
		return out
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 500 {
		sh := &Sheet{UnlistedRowsHidden: rnd.IntN(2) == 0}
		for c := 0; c < 12; {
			n := 1 + rnd.IntN(3)
			sh.Columns = append(sh.Columns, Column{First: c, Last: c + n - 1, Hidden: rnd.IntN(2) == 0})
			c += n + rnd.IntN(2)
		}
		for r := 0; r < 12; r++ {
			if rnd.IntN(3) == 0 {
				continue
			}
			row := Row{Index: r, Hidden: rnd.IntN(3) == 0}
			for c := 0; c < 12; c++ {
				if rnd.IntN(2) == 0 {
					row.Cells = append(row.Cells, Cell{Column: c, Value: Value{Kind: Number, Number: float64(r*100 + c)}})
				}
			}
			sh.Rows = append(sh.Rows, row)
		}
		r0, c0 := rnd.IntN(12), rnd.IntN(12)
		rg := Range{FirstRow: r0, FirstColumn: c0, LastRow: r0 + rnd.IntN(12-r0), LastColumn: c0 + rnd.IntN(12-c0)}
		for _, visible := range []bool{false, true} {
			if got, want := chartValues(sh, rg, visible), naive(sh, rg, visible); !slices.Equal(got, want) {
				t.Fatalf("%+v visible %v: got %v, want %v", rg, visible, got, want)
			}
		}
	}
}
