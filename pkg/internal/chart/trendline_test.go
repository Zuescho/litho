package chart

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestTrendCurve_Fits(t *testing.T) {
	xs := []float64{1, 2, 3, 4, 5}
	tests := []struct {
		name string
		t    Trendline
		ys   []float64
		f    func(float64) float64
	}{
		{"linear", Trendline{Kind: TrendLinear}, []float64{3, 5, 7, 9, 11}, func(x float64) float64 { return 2*x + 1 }},
		{"linear through intercept", Trendline{Kind: TrendLinear, HasIntercept: true, Intercept: 0}, []float64{2, 4, 6, 8, 10}, func(x float64) float64 { return 2 * x }},
		{"polynomial", Trendline{Kind: TrendPolynomial, Order: 2}, []float64{2, 5, 10, 17, 26}, func(x float64) float64 { return x*x + 1 }},
		{"exponential", Trendline{Kind: TrendExponential}, []float64{2 * math.Exp(0.5), 2 * math.Exp(1), 2 * math.Exp(1.5), 2 * math.Exp(2), 2 * math.Exp(2.5)}, func(x float64) float64 { return 2 * math.Exp(0.5*x) }},
		{"logarithmic", Trendline{Kind: TrendLogarithmic}, []float64{1, 1 + 3*math.Log(2), 1 + 3*math.Log(3), 1 + 3*math.Log(4), 1 + 3*math.Log(5)}, func(x float64) float64 { return 3*math.Log(x) + 1 }},
		{"power", Trendline{Kind: TrendPower}, []float64{3, 3 * math.Pow(2, 1.5), 3 * math.Pow(3, 1.5), 3 * math.Pow(4, 1.5), 3 * math.Pow(5, 1.5)}, func(x float64) float64 { return 3 * math.Pow(x, 1.5) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pts := trendCurve(tt.t, xs, tt.ys)
			if len(pts) < 2 || pts[0][0] != 1 || pts[len(pts)-1][0] != 5 {
				t.Fatalf("curve spans %v", pts)
			}
			for _, p := range pts {
				if math.Abs(p[1]-tt.f(p[0])) > 1e-6*math.Max(1, math.Abs(p[1])) {
					t.Fatalf("curve at %v = %v, want %v", p[0], p[1], tt.f(p[0]))
				}
			}
		})
	}
}

func TestTrendCurve_ExtrapolatesAndRefuses(t *testing.T) {
	pts := trendCurve(Trendline{Kind: TrendLinear, Forward: 2, Backward: 1}, []float64{1, 2, 3}, []float64{1, 2, 3})
	if len(pts) != 2 || pts[0][0] != 0 || pts[1][0] != 5 {
		t.Errorf("extrapolated curve = %v, want x from 0 to 5", pts)
	}
	if pts := trendCurve(Trendline{Kind: TrendLinear}, []float64{1}, []float64{1}); pts != nil {
		t.Errorf("one point fits %v", pts)
	}
	if pts := trendCurve(Trendline{Kind: TrendLinear}, []float64{2, 2, 2}, []float64{1, 2, 3}); pts != nil {
		t.Errorf("a vertical cloud fits %v", pts)
	}
	if pts := trendCurve(Trendline{Kind: TrendPower}, []float64{-1, -2}, []float64{1, 2}); pts != nil {
		t.Errorf("a power fit of negative x fits %v", pts)
	}
}

func TestTrendCurve_MovingAverage(t *testing.T) {
	xs := []float64{1, 2, 4, 8, 16}
	ys := []float64{2, 4, 6, 8, 10}
	tests := []struct {
		m    MovingType
		want [][2]float64
	}{
		{MovingPrior, [][2]float64{{4, 4}, {8, 6}, {16, 8}}},
		{MovingAveragedAbscissa, [][2]float64{{7.0 / 3, 4}, {14.0 / 3, 6}, {28.0 / 3, 8}}},
		{MovingCentral, [][2]float64{{2, 4}, {4, 6}, {8, 8}}},
	}
	for _, tt := range tests {
		got := trendCurve(Trendline{Kind: TrendMovingAverage, Period: 3, Moving: tt.m}, xs, ys)
		if !slices.EqualFunc(got, tt.want, func(a, b [2]float64) bool { return math.Abs(a[0]-b[0]) < 1e-9 && math.Abs(a[1]-b[1]) < 1e-9 }) {
			t.Errorf("moving type %d: %v, want %v", tt.m, got, tt.want)
		}
	}
}

// TestTrendCurve_MovingAverageOfALongPeriod averages a long series over a
// long period by sliding sums, in time linear in the points: summing each
// window anew costs the square of the points.
func TestTrendCurve_MovingAverageOfALongPeriod(t *testing.T) {
	const n, period = 32_000, 16_000
	xs, ys := make([]float64, n), make([]float64, n)
	for i := range n {
		xs[i], ys[i] = float64(i), float64(2*i)
	}
	start := time.Now()
	var got [][2]float64
	for range 50 {
		got = movingAverage(Trendline{Kind: TrendMovingAverage, Period: period, Moving: MovingPrior}, xs, ys)
	}
	if d := time.Since(start); d > testlimit.Duration(3*time.Second) {
		t.Errorf("50 averages in %v", d)
	}
	if len(got) != n-period+1 {
		t.Fatalf("%d points, want %d", len(got), n-period+1)
	}
	for _, k := range []int{0, len(got) / 2, len(got) - 1} {
		i := k + period - 1
		want := float64(2*i) - float64(period-1)
		if got[k][0] != float64(i) || math.Abs(got[k][1]-want) > 1e-6 {
			t.Errorf("point %d: %v, want (%d, %v)", k, got[k], i, want)
		}
	}
}

func TestRender_TrendlineAndLegendEntry(t *testing.T) {
	green := typeset.Color{G: 1, A: 1}
	c := barChart(1, 2, 3)
	c.Groups[0].Series[0].Trendlines = []Trendline{{Kind: TrendLinear, Line: &Stroke{Color: green, Width: 1}}}
	c.Legend = &Legend{Position: LegendBottom, Style: TextStyle{Size: 10}}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	var lines []*typeset.Path
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, green) {
			lines = append(lines, p)
		}
	})
	if len(lines) != 2 {
		t.Fatalf("got %d green lines, want the trendline and its legend key", len(lines))
	}
	if !slices.Contains(texts(frags), "Linear (S)") {
		t.Errorf("texts %q lack the trendline's legend entry", texts(frags))
	}
	// The line, drawn after the legend, runs from the first category's
	// centre to the last's.
	b := bounds(lines[1])
	if math.Abs(b.Width-384*2.0/3) > 1e-6 {
		t.Errorf("trendline %v wide, want two categories", b.Width)
	}
}

// TestTrendName checks the legend text of an unnamed trendline: chart2's
// names under LibreOffice's rules, Excel's and PowerPoint's shorter ones
// under Office's (see [trendName]).
func TestTrendName(t *testing.T) {
	s := &Series{Name: "y"}
	for _, tc := range []struct {
		tr           Trendline
		libre, offic string
	}{
		{Trendline{Kind: TrendPolynomial, Order: 2}, "Polynomial (y)", "Poly. (y)"},
		{Trendline{Kind: TrendMovingAverage, Period: 3}, "Moving average (y)", "3 per. Mov. Avg. (y)"},
		{Trendline{Kind: TrendExponential}, "Exponential (y)", "Expon. (y)"},
		{Trendline{Kind: TrendLogarithmic}, "Logarithmic (y)", "Log. (y)"},
		{Trendline{Kind: TrendLinear}, "Linear (y)", "Linear (y)"},
		{Trendline{Kind: TrendLinear, Name: "fit"}, "fit", "fit"},
	} {
		if got := trendName(tc.tr, s, false); got != tc.libre {
			t.Errorf("%+v: %q, want %q", tc.tr, got, tc.libre)
		}
		if got := trendName(tc.tr, s, true); got != tc.offic {
			t.Errorf("%+v under Office: %q, want %q", tc.tr, got, tc.offic)
		}
	}
}

// TestOneRow checks that legend entries fit one row when their own widths,
// keys and gaps do (see [oneRow]).
func TestOneRow(t *testing.T) {
	entries := []legendEntry{{label: &block{w: 10}}, {label: &block{w: 40}}, {label: &block{w: 90}}}
	// 3 keys of 20 and 2 gaps of 5: 60 + 10 + 140 = 210.
	if !oneRow(entries, 20, 5, 210) {
		t.Error("entries 210 wide do not fit 210")
	}
	if oneRow(entries, 20, 5, 209) {
		t.Error("entries 210 wide fit 209")
	}
}

// TestTrendNumber writes a trendline label's General number at four
// decimals at most, and a stated format as it says.
func TestTrendNumber(t *testing.T) {
	rd := &renderer{c: &Chart{Rules: OfficeRules}}
	for _, tc := range []struct {
		v      float64
		format string
		want   string
	}{
		{1.9927272727272725, "", "1.9927"},
		{0.14000000000000057, "General", "0.14"},
		{0.7531769810930875, "", "0.7532"},
		{-0.00001, "", "-1E-05"},
		{2e-15, "", "2E-15"},
		{1.9927272727272725, "0.00", "1.99"},
	} {
		if got := rd.trendNumber(Trendline{Label: TrendLabel{Format: tc.format}}, tc.v); got != tc.want {
			t.Errorf("trendNumber(%v, %q) = %q, want %q", tc.v, tc.format, got, tc.want)
		}
	}
}

// TestRender_TrendlineEquation writes a trendline's equation and R² as
// Excel does, right of none of the curve: a linear fit's two terms, a
// negative constant after a minus sign, a polynomial's exponents raised.
func TestRender_TrendlineEquation(t *testing.T) {
	scatter := func(ys []float64, tl Trendline) *Chart {
		c := bubbleChart(OfficeRules, 1, 1, 1)
		g := c.Groups[0]
		g.Kind = Scatter
		g.Series[0].Sizes = Data{}
		g.Series[0].Values = Data{Values: nums(ys...), Cached: true}
		tl.Label.Style = TextStyle{Size: 10, Color: typeset.Black}
		g.Series[0].Trendlines = []Trendline{tl}
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		return c
	}
	text := func(c *Chart) string {
		return strings.Join(texts(Render(context.Background(), ahem(t), c, chartRect)), "")
	}
	if got := text(scatter([]float64{3, 5, 7}, Trendline{Kind: TrendLinear, Equation: true, RSquared: true})); !strings.Contains(got, "y = 2x + 1") || !strings.Contains(got, "R² = 1") {
		t.Errorf("linear label %q, want y = 2x + 1 and R² = 1", got)
	}
	if got := text(scatter([]float64{-1, 1, 3}, Trendline{Kind: TrendLinear, Equation: true})); !strings.Contains(got, "y = 2x - 3") || strings.Contains(got, "R²") {
		t.Errorf("label %q, want y = 2x - 3 alone", got)
	}
	poly := scatter([]float64{1, 4, 9}, Trendline{Kind: TrendPolynomial, Order: 2, Equation: true})
	frags := Render(context.Background(), ahem(t), poly, chartRect)
	var base, sup *typeset.Text
	walk(frags, 0, func(f typeset.Fragment, _ int) {
		if tx, ok := f.(*typeset.Text); ok && len(tx.Glyphs) > 0 {
			switch {
			case tx.GlyphText(0) == "x" || strings.HasPrefix(textOf(tx), "x"):
				base = tx
			case textOf(tx) == "2" && base != nil && sup == nil:
				sup = tx
			}
		}
	})
	if got := strings.Join(texts(frags), ""); !strings.Contains(got, "y = x2") {
		t.Errorf("polynomial label %q, want y = x2", got)
	}
	if sup == nil || base == nil || sup.Origin.Y >= base.Origin.Y {
		t.Errorf("exponent %+v, want it raised over x", sup)
	}
}

// TestFit_Determination holds R² to Excel's on the probe's points: the
// squared correlation of the values and the curve's, for fits Excel
// straightens and for a line forced through a constant.
//
// # Corpus evidence
//
//   - probe, xlsx: x 1 to 8, Excel's labels R² = 0.9954, 0.9964 and
//     0.9953.
func TestFit_Determination(t *testing.T) {
	xs := []float64{1, 2, 3, 4, 5, 6, 7, 8}
	noise := []float64{0.3, -0.2, 0.4, -0.5, 0.1, 0.35, -0.3, 0.2}
	gen := func(f func(x, e float64) float64) []float64 {
		var out []float64
		for i, x := range xs {
			out = append(out, math.Round(f(x, noise[i])*1000)/1000)
		}
		return out
	}
	tests := []struct {
		name string
		t    Trendline
		ys   []float64
		want float64
	}{
		{"exponential", Trendline{Kind: TrendExponential}, gen(func(x, e float64) float64 { return 1.5*math.Exp(0.3*x) + e }), 0.9954},
		{"power", Trendline{Kind: TrendPower}, gen(func(x, e float64) float64 { return 3*math.Sqrt(x) + e/3 }), 0.9964},
		{"forced", Trendline{Kind: TrendLinear, HasIntercept: true, Intercept: 5}, gen(func(x, e float64) float64 { return 2*x - 3 + e }), 0.9953},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, ok := fit(tt.t, xs, tt.ys)
			if !ok || math.Abs(f.r2-tt.want) > 0.00005 {
				t.Errorf("R² = %.5f, want %.4f", f.r2, tt.want)
			}
		})
	}
}

// TestRender_TrendLabelUnderThePlotTop keeps the label of a trendline that
// ends at the plot area's top trendLabelTop under it.
func TestRender_TrendLabelUnderThePlotTop(t *testing.T) {
	c := bubbleChart(OfficeRules, 1, 1, 1)
	g := c.Groups[0]
	g.Kind = Scatter
	g.Series[0].Sizes = Data{}
	g.Series[0].Values = Data{Values: nums(1, 2, 3), Cached: true}
	c.Axes[1].Max = 3
	c.PlotArea = Frame{Fill: &Paint{Color: blue}}
	g.Series[0].Trendlines = []Trendline{{Kind: TrendLinear, Equation: true, Label: TrendLabel{Style: TextStyle{Size: 10, Color: typeset.Black}}}}
	plot, frags := plotBounds(t, c, chartRect)
	top := math.Inf(1)
	walk(frags, 0, func(f typeset.Fragment, _ int) {
		if tx, ok := f.(*typeset.Text); ok && strings.HasPrefix(textOf(tx), "y") {
			top = math.Min(top, tx.Origin.Y-8)
		}
	})
	if math.Abs(top-(plot.Y+trendLabelTop)) > 0.5 {
		t.Errorf("label top %.2f, want %.2f under the plot's top %.2f", top, plot.Y+trendLabelTop, plot.Y)
	}
}

// TestRender_OfficeTrendRange widens an Office scatter chart's axes to its
// trendline's forward extension: a trendline 3 forward of x = 3 takes the
// x axis to 6.
func TestRender_OfficeTrendRange(t *testing.T) {
	c := bubbleChart(OfficeRules, 1, 1, 1)
	g := c.Groups[0]
	g.Kind = Scatter
	g.Series[0].Sizes = Data{}
	g.Series[0].Values = Data{Values: nums(3, 5, 7), Cached: true}
	g.Series[0].Trendlines = []Trendline{{Kind: TrendLinear, Forward: 3}}
	c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
	if got := texts(Render(context.Background(), ahem(t), c, chartRect)); !slices.Contains(got, "6") {
		t.Errorf("labels %q, want the x axis to reach 6", got)
	}
}

func textOf(tx *typeset.Text) string {
	s := ""
	for gi := range tx.Glyphs {
		s += tx.GlyphText(gi)
	}
	return s
}

// TestRender_TrendlineForecastPastTheFloatRange checks that a forecast
// that lands past the float range on the page draws no point there: a
// power trendline over abscissas near 1e300 forecast 1e308 past them
// maps its far end to an infinite coordinate, which makes a path the page
// refuses.
func TestRender_TrendlineForecastPastTheFloatRange(t *testing.T) {
	const n = 1000
	xs, ys := make([]Value, n), make([]Value, n)
	for i := range n {
		xs[i], ys[i] = Num(float64(i)*1e300), Num(float64((i*7919)%1000+1))
	}
	st := &Stroke{Color: red, Width: 1}
	axes := plainAxes()
	axes[0].Kind, axes[0].BetweenCategories = ValueAxis, false
	c := &Chart{Axes: axes, Rules: OfficeRules, Groups: []*Group{{Kind: Scatter, XAxis: 0, YAxis: 1, Series: []*Series{{
		Name: "R", Categories: Data{Values: xs, Cached: true}, Values: Data{Values: ys, Cached: true}, Border: st,
		Trendlines: []Trendline{{Kind: TrendPower, Forward: 1e308, Backward: 1e308, Line: st}},
	}}}}}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	walk(frags, 1, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok {
			for _, op := range p.Ops {
				for _, pt := range op.P {
					if math.IsNaN(pt.X) || math.IsNaN(pt.Y) || math.IsInf(pt.X, 0) || math.IsInf(pt.Y, 0) {
						t.Fatalf("non-finite point in %+v", p.Ops[:min(3, len(p.Ops))])
					}
				}
			}
		}
	})
}
