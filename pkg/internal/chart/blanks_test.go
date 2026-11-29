package chart

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// withBlank returns values with point i blank.
func withBlank(i int, vs ...float64) []Value {
	out := nums(vs...)
	out[i] = Value{}
	return out
}

// blankChart returns a chart of kind and grouping over two series: red
// 1, 2, blank, 4, 5 and blue 1, 1, 1, 1, 1, both stroked and filled in
// their colour, with blanks and rules.
func blankChart(kind Kind, grouping Grouping, blanks Blanks, rules Rules) *Chart {
	axes := plainAxes()
	if kind == Scatter {
		axes[0].Kind = ValueAxis
		axes[0].BetweenCategories = false
	}
	xs := Data{Values: nums(1, 2, 3, 4, 5), Cached: true}
	return &Chart{
		Axes: axes, Blanks: blanks, Rules: rules,
		Groups: []*Group{{Kind: kind, Grouping: grouping, GapWidth: 150, XAxis: 0, YAxis: 1, Series: []*Series{
			{Name: "R", Categories: xs, Values: Data{Values: withBlank(2, 1, 2, 0, 4, 5), Cached: true}, Fill: &Paint{Color: red}, Border: &Stroke{Color: red, Width: 1}},
			{Name: "B", Index: 1, Categories: xs, Values: Data{Values: nums(1, 1, 1, 1, 1), Cached: true}, Fill: &Paint{Color: blue}, Border: &Stroke{Color: blue, Width: 1}},
		}}},
	}
}

// strokes returns the point count of each path of frags stroked in col
// and not filled.
func strokes(frags []typeset.Fragment, col typeset.Color) []int {
	var out []int
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Fill == nil && p.Stroke != nil && near(p.Stroke.Color, col) {
			n := 0
			for _, op := range p.Ops {
				if op.Kind != typeset.ClosePath {
					n++
				}
			}
			out = append(out, n)
		}
	})
	return out
}

// TestRender_BlankPoints draws a blank point of each kind of group as
// the chart's [Chart.Blanks] and its application ask: a line stops at a
// gap, joins over a span, drops to zero; a stacked line plots zero under
// Office's rules and stops under LibreOffice's; a standard area at a gap
// leaves a gap closed to the axis under Office's rules and drops to zero
// under LibreOffice's, and at a span drops to zero under Office's and
// joins its points under LibreOffice's; a scatter line stops at a gap.
func TestRender_BlankPoints(t *testing.T) {
	tests := []struct {
		name     string
		kind     Kind
		grouping Grouping
		blanks   Blanks
		rules    Rules
		// lines are the point counts of the red series' lines, fills of
		// its filled pieces.
		lines, fills []int
	}{
		{"line gap", Line, Clustered, BlanksGap, OfficeRules, []int{2, 2}, nil},
		{"line zero", Line, Clustered, BlanksZero, OfficeRules, []int{5}, nil},
		{"line span", Line, Clustered, BlanksSpan, OfficeRules, []int{4}, nil},
		{"line span, LibreOffice", Line, Clustered, BlanksSpan, LibreOfficeRules, []int{4}, nil},
		{"stacked line gap, Office", Line, Stacked, BlanksGap, OfficeRules, []int{5}, nil},
		{"stacked line gap, LibreOffice", Line, Stacked, BlanksGap, LibreOfficeRules, []int{2, 2}, nil},
		{"stacked line span, LibreOffice", Line, Stacked, BlanksSpan, LibreOfficeRules, []int{2, 2}, nil},
		{"area gap, Office", Area, Clustered, BlanksGap, OfficeRules, nil, []int{4, 4}},
		{"area span, Office", Area, Clustered, BlanksSpan, OfficeRules, nil, []int{10}},
		{"area gap, LibreOffice", Area, Clustered, BlanksGap, LibreOfficeRules, nil, []int{10}},
		{"area span, LibreOffice", Area, Clustered, BlanksSpan, LibreOfficeRules, nil, []int{8}},
		{"area zero, Office", Area, Clustered, BlanksZero, OfficeRules, nil, []int{10}},
		{"scatter gap", Scatter, Clustered, BlanksGap, OfficeRules, []int{2, 2}, nil},
		{"scatter span", Scatter, Clustered, BlanksSpan, LibreOfficeRules, []int{4}, nil},
		{"scatter zero", Scatter, Clustered, BlanksZero, OfficeRules, []int{5}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := blankChart(tt.kind, tt.grouping, tt.blanks, tt.rules)
			frags := Render(context.Background(), ahem(t), c, chartRect)
			if got := strokes(frags, red); tt.kind != Area && !slices.Equal(got, tt.lines) {
				t.Errorf("lines of %v points, want %v", got, tt.lines)
			}
			if tt.kind == Area {
				var got []int
				for _, p := range paths(frags, red) {
					n := 0
					for _, op := range p.Ops {
						if op.Kind != typeset.ClosePath {
							n++
						}
					}
					got = append(got, n)
				}
				if !slices.Equal(got, tt.fills) {
					t.Errorf("areas of %v points, want %v", got, tt.fills)
				}
			}
		})
	}
}

// TestRender_StackedAreaBlankStaysOnTheStack draws a stacked area's blank
// point at the top of the series under it, under either rules: the
// series over the blank keeps its place on the stack and does not drop
// to the axis.
func TestRender_StackedAreaBlankStaysOnTheStack(t *testing.T) {
	for _, rules := range []Rules{OfficeRules, LibreOfficeRules} {
		c := blankChart(Area, Stacked, BlanksGap, rules)
		// Blue first, red, with its blank, stacked on it.
		g := c.Groups[0]
		g.Series[0], g.Series[1] = g.Series[1], g.Series[0]
		frags := Render(context.Background(), ahem(t), c, chartRect)
		reds := paths(frags, red)
		blues := paths(frags, blue)
		if len(reds) != 1 || len(blues) != 1 {
			t.Fatalf("rules %v: %d red and %d blue areas, want one each", rules, len(reds), len(blues))
		}
		// The red area's lowest edge is the blue area's top: nothing of it
		// reaches below the blue series.
		if r, b := bounds(reds[0]), bounds(blues[0]); math.Abs((r.Y+r.Height)-b.Y) > 1e-6 {
			t.Errorf("rules %v: red area reaches %v, the blue area's top is %v", rules, r.Y+r.Height, b.Y)
		}
	}
}

// TestRender_BlankBarLabel labels a blank column's value 0 when the chart
// plots blanks as zero, and draws no label for it at a gap or a span.
func TestRender_BlankBarLabel(t *testing.T) {
	for _, tc := range []struct {
		blanks Blanks
		want   []string
	}{
		{BlanksZero, []string{"1", "2", "0", "4"}},
		{BlanksGap, []string{"1", "2", "4"}},
		{BlanksSpan, []string{"1", "2", "4"}},
	} {
		c := barChart(1, 2, 0, 4)
		c.Blanks = tc.blanks
		s := c.Groups[0].Series[0]
		s.Values.Values[2] = Value{}
		s.Labels = Labels{ShowValue: true}
		if got := texts(Render(context.Background(), ahem(t), c, chartRect)); !slices.Equal(got, tc.want) {
			t.Errorf("blanks %v: labels %q, want %q", tc.blanks, got, tc.want)
		}
	}
}
