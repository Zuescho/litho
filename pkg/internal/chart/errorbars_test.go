package chart

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestErrorAmounts_Kinds(t *testing.T) {
	vals := Data{Values: nums(2, 4, 6), Cached: true}
	tests := []struct {
		name     string
		e        ErrorBars
		j        int
		up, down float64
	}{
		{"fixed", ErrorBars{Kind: ErrorFixed, Plus: 1, Minus: 0.5}, 0, 1, 0.5},
		{"percent", ErrorBars{Kind: ErrorPercent, Plus: 10}, 1, 0.4, 0.4},
		{"margin", ErrorBars{Kind: ErrorMargin, Plus: 50}, 0, 3, 3},
		{"custom", ErrorBars{Kind: ErrorCustom, PlusData: Data{Values: nums(1, 2, 3), Cached: true}, MinusData: Data{Values: nums(9), Cached: true}}, 1, 2, math.NaN()},
		{"std dev", ErrorBars{Kind: ErrorStdDev, Plus: 2}, 2, 4, 4},
		{"std err", ErrorBars{Kind: ErrorStdErr, Plus: 1}, 2, 2 / math.Sqrt(3), 2 / math.Sqrt(3)},
		{"variance", ErrorBars{Kind: ErrorVariance, Plus: 1}, 2, 4, 4},
	}
	rd := &renderer{c: &Chart{}}
	same := func(a, b float64) bool { return math.IsNaN(a) && math.IsNaN(b) || math.Abs(a-b) < 1e-9 }
	for _, tt := range tests {
		up, down := rd.errorAmounts(tt.e, vals, seriesErrorStats(tt.e, vals), tt.j)
		if !same(up, tt.up) || !same(down, tt.down) {
			t.Errorf("%s: %v, %v; want %v, %v", tt.name, up, down, tt.up, tt.down)
		}
	}
}

func TestRender_ErrorBarsWithCaps(t *testing.T) {
	green := typeset.Color{G: 1, A: 1}
	c := barChart(1, 2)
	c.Groups[0].Series[0].ErrorBars = []ErrorBars{{Kind: ErrorFixed, Plus: 0.5, Minus: 0.5, Up: true, Line: &Stroke{Color: green, Width: 1}}}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	var lines []typeset.Rect
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, green) {
			lines = append(lines, bounds(p))
		}
	})
	// Two points, each a bar above it and its cap.
	if len(lines) != 4 {
		t.Fatalf("got %d green lines, want 4", len(lines))
	}
	if lines[0].Width != 0 || lines[0].Height <= 0 || math.Abs(lines[1].Width-2*errorCap) > 1e-9 || lines[1].Height != 0 {
		t.Errorf("bar %+v and cap %+v, want a vertical bar and a cap %v wide", lines[0], lines[1], 2*errorCap)
	}
}

func TestRender_SeriesWideErrorBarsStayLinear(t *testing.T) {
	// A margin or a standard deviation reads every value of the series:
	// once per point, that is about 2e9 reads here, seconds where once
	// per series takes milliseconds.
	green := typeset.Color{G: 1, A: 1}
	vals := make([]float64, MaxPoints)
	for i := range vals {
		vals[i] = float64(i % 7)
	}
	line := &Stroke{Color: green, Width: 1}
	c := barChart(vals...)
	c.Groups[0].Series[0].ErrorBars = []ErrorBars{
		{Kind: ErrorStdDev, Plus: 1, Up: true, NoCap: true, Line: line},
		{Kind: ErrorMargin, Plus: 10, Down: true, NoCap: true, Line: line},
	}
	fonts := ahem(t)
	done := make(chan []typeset.Fragment, 1)
	go func() { done <- Render(context.Background(), fonts, c, chartRect) }()
	select {
	case frags := <-done:
		n := 0
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, green) {
				n++
			}
		})
		if n != 2*MaxPoints {
			t.Errorf("got %d error bars, want %d", n, 2*MaxPoints)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Render does not return within 3 seconds")
	}
}

// TestRender_ScatterXValuesStayLinear draws a scatter series of
// [MaxPoints] points with error bars both ways and a trend line: whether
// the x data is numeric is read once a series, where once a point is about
// 10^9 reads in each of the axes, the series, the error bars and the trend
// line, seconds where once a series takes milliseconds.
func TestRender_ScatterXValuesStayLinear(t *testing.T) {
	vals := make([]Value, MaxPoints)
	for i := range vals {
		vals[i] = Num(float64(i%97) + 1)
	}
	bars := func(x bool) ErrorBars {
		return ErrorBars{X: x, Kind: ErrorFixed, Plus: 1, Minus: 1, Up: true, Down: true, Line: &Stroke{Color: red, Width: 1}}
	}
	axes := plainAxes()
	axes[0].Kind, axes[0].BetweenCategories = ValueAxis, false
	c := &Chart{Axes: axes, Rules: OfficeRules, Groups: []*Group{{Kind: Scatter, XAxis: 0, YAxis: 1, Series: []*Series{{
		Name: "R", Categories: Data{Values: vals, Cached: true}, Values: Data{Values: vals, Cached: true},
		Border:     &Stroke{Color: red, Width: 1},
		ErrorBars:  []ErrorBars{bars(false), bars(true)},
		Trendlines: []Trendline{{Kind: TrendLinear, Line: &Stroke{Color: red, Width: 1}}},
	}}}}}
	fonts := ahem(t)
	done := make(chan []typeset.Fragment, 1)
	go func() { done <- Render(context.Background(), fonts, c, chartRect) }()
	select {
	case frags := <-done:
		if len(frags) == 0 {
			t.Error("nothing drawn")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Render does not return within 3 seconds")
	}
}

// TestOfficeErrorRange holds an Office value axis to reach the ends of
// its error bars (officeErrorRange): columns up to 40 with bars of 4 above
// range to 44 and with bars of 3 below from 17; LibreOffice's range keeps
// the values alone, and an Office percent-stacked group keeps its range.
func TestOfficeErrorRange(t *testing.T) {
	for _, tc := range []struct {
		rules  Rules
		pct    bool
		lo, hi float64
	}{
		{OfficeRules, false, 17, 44},
		{LibreOfficeRules, false, 20, 40},
		{OfficeRules, true, 0, 1},
	} {
		c := barChart(20, 40)
		c.Rules = tc.rules
		if tc.pct {
			c.Groups[0].Grouping = PercentStacked
		}
		c.Groups[0].Series[0].ErrorBars = []ErrorBars{{Kind: ErrorFixed, Plus: 4, Minus: 3, Up: true, Down: true}}
		rd := &renderer{c: c}
		_, ys, _ := rd.dims(c.Groups[0])
		if len(ys) != 1 || ys[0].lo != tc.lo || ys[0].hi != tc.hi {
			t.Errorf("rules %v, percent %v: range %v to %v, want %v to %v", tc.rules, tc.pct, ys[0].lo, ys[0].hi, tc.lo, tc.hi)
		}
	}
}
