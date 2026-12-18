package chart

import (
	"math"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// trendSamples is how many points a curved trendline is drawn through.
const trendSamples = 100

// maxPolynomialOrder caps a polynomial trendline's degree: Office and
// LibreOffice offer 2 to 6.
const maxPolynomialOrder = 6

// trendPoints returns the points a trendline fits through: the series'
// valid x and y values in order.
func trendPoints(xs, ys []float64) ([]float64, []float64) {
	var fx, fy []float64
	for i := range min(len(xs), len(ys)) {
		if !numeric.Finite(xs[i]) || !numeric.Finite(ys[i]) {
			continue
		}
		fx, fy = append(fx, xs[i]), append(fy, ys[i])
	}
	return fx, fy
}

// trendCurve returns the points of trendline t fitted to xs and ys, in
// data units, nil when the fit is undefined: LibreOffice's regression
// curve calculators (chart2's LinearRegressionCurveCalculator and its
// siblings) by least squares, a moving average by its windows.
func trendCurve(t Trendline, xs, ys []float64) [][2]float64 {
	xs, ys = trendPoints(xs, ys)
	if len(xs) < 2 {
		return nil
	}
	if t.Kind == TrendMovingAverage {
		return movingAverage(t, xs, ys)
	}
	f := fitTrend(t, xs, ys)
	if f == nil {
		return nil
	}
	lo, hi := xs[0], xs[0]
	for _, x := range xs {
		lo, hi = math.Min(lo, x), math.Max(hi, x)
	}
	if numeric.PositiveFinite(t.Backward) {
		lo -= t.Backward
	}
	if numeric.PositiveFinite(t.Forward) {
		hi += t.Forward
	}
	if t.Kind == TrendLogarithmic || t.Kind == TrendPower {
		lo = math.Max(lo, hi/1e6)
		if !numeric.Positive(hi) {
			return nil
		}
	}
	n := trendSamples
	if t.Kind == TrendLinear {
		n = 2
	}
	var out [][2]float64
	for i := range n {
		x := lo + (hi-lo)*float64(i)/float64(n-1)
		if y := f(x); numeric.Finite(y) {
			out = append(out, [2]float64{x, y})
		}
	}
	return out
}

// trendFit is a least-squares fit of a trendline: the coefficients c[0]
// + c[1] u + ... of the polynomial it fits in the space its kind
// straightens the data into (ln y over x for an exponential, y over ln x
// for a logarithm, ln y over ln x for a power), and its coefficient of
// determination (determination).
type trendFit struct {
	c  []float64
	r2 float64
}

// fit returns the least-squares fit of t's kind to xs and ys, false when
// the data cannot define one or t is a moving average.
func fit(t Trendline, xs, ys []float64) (trendFit, bool) {
	var px, py, ox, oy []float64
	order, forced, c0 := 1, t.HasIntercept, t.Intercept
	switch t.Kind {
	case TrendLinear:
		px, py = xs, ys
	case TrendPolynomial:
		px, py = xs, ys
		order = min(max(t.Order, 2), maxPolynomialOrder)
	case TrendExponential:
		for i := range xs {
			if ys[i] > 0 {
				px, py = append(px, xs[i]), append(py, detmath.Log(ys[i]))
				ox, oy = append(ox, xs[i]), append(oy, ys[i])
			}
		}
		forced = t.HasIntercept && t.Intercept > 0
		c0 = detmath.Log(math.Max(t.Intercept, math.SmallestNonzeroFloat64))
	case TrendLogarithmic:
		for i := range xs {
			if xs[i] > 0 {
				px, py = append(px, detmath.Log(xs[i])), append(py, ys[i])
				ox, oy = append(ox, xs[i]), append(oy, ys[i])
			}
		}
		forced = false
	case TrendPower:
		for i := range xs {
			if xs[i] > 0 && ys[i] > 0 {
				px, py = append(px, detmath.Log(xs[i])), append(py, detmath.Log(ys[i]))
				ox, oy = append(ox, xs[i]), append(oy, ys[i])
			}
		}
		forced = false
	case TrendMovingAverage:
		return trendFit{}, false
	}
	c := polyFit(px, py, order, forced, c0)
	if c == nil {
		return trendFit{}, false
	}
	if ox == nil {
		ox, oy = px, py
	}
	return trendFit{c: c, r2: determination(trendFunc(t.Kind, c), ox, oy)}, true
}

// determination returns the coefficient of determination Office writes
// for the curve f through the points xs and ys: the square of the
// correlation of the values and the curve's values at them, taken in the
// values' own space whatever the kind straightens them into, and for a
// fit whose constant is forced too. It is one less the residual sum of
// squares over the total for a fit of a free polynomial.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel writes R² = 0.9954 for an exponential fit whose
//     straightened R² is 0.9876, 0.9964 for a power fit (0.9966), and
//     0.9953 for a line forced through 5 whose residuals over the values'
//     sum of squares about zero give 0.7737: the squared correlation of
//     the values and the curve's, on each.
func determination(f func(float64) float64, xs, ys []float64) float64 {
	n := float64(len(xs))
	if n == 0 || f == nil {
		return math.NaN()
	}
	fs := make([]float64, len(xs))
	my, mf := 0.0, 0.0
	for i, x := range xs {
		fs[i] = f(x)
		my += ys[i]
		mf += fs[i]
	}
	my, mf = my/n, mf/n
	sxy, sxx, syy := 0.0, 0.0, 0.0
	for i := range xs {
		dy, df := ys[i]-my, fs[i]-mf
		sxy += float64(dy * df)
		syy += float64(dy * dy)
		sxx += float64(df * df)
	}
	if !numeric.Positive(syy) || !numeric.Positive(sxx) {
		return 1
	}
	return float64(sxy*sxy) / float64(sxx*syy)
}

// fitTrend returns the curve of a least-squares fit of t's kind to xs and
// ys, nil when the data cannot define one.
func fitTrend(t Trendline, xs, ys []float64) func(float64) float64 {
	f, ok := fit(t, xs, ys)
	if !ok {
		return nil
	}
	return trendFunc(t.Kind, f.c)
}

// trendFunc returns the curve of kind whose coefficients in the space the
// kind straightens the data into are c, nil for a moving average.
func trendFunc(kind TrendKind, c []float64) func(float64) float64 {
	switch kind {
	case TrendLinear:
		return func(x float64) float64 { return c[0] + float64(c[1]*x) }
	case TrendPolynomial:
		return func(x float64) float64 {
			y := 0.0
			for _, v := range slices.Backward(c) {
				y = float64(y*x) + v
			}
			return y
		}
	case TrendExponential:
		return func(x float64) float64 { return detmath.Exp(c[0] + float64(c[1]*x)) }
	case TrendLogarithmic:
		return func(x float64) float64 { return c[0] + float64(c[1]*detmath.Log(x)) }
	case TrendPower:
		return func(x float64) float64 { return detmath.Exp(c[0]) * detmath.Pow(x, c[1]) }
	case TrendMovingAverage:
	}
	return nil
}

// polyFit returns the coefficients c[0] + c[1] x + ... of the
// least-squares polynomial of degree order through xs and ys, its
// constant forced to c0 when forced, nil when the points do not determine
// it.
func polyFit(xs, ys []float64, order int, forced bool, c0 float64) []float64 {
	first := 0
	if forced {
		first = 1
	}
	k := order + 1 - first
	if len(xs) < k || k < 1 {
		return nil
	}
	// The normal equations: sum over the points of x^(i+j) for the
	// unknown powers first..order.
	a := make([][]float64, k)
	for i := range a {
		a[i] = make([]float64, k+1)
	}
	for p := range xs {
		y := ys[p]
		if forced {
			y -= c0
		}
		for i := range k {
			xi := detmath.Pow(xs[p], float64(i+first))
			for j := range k {
				a[i][j] += float64(xi * detmath.Pow(xs[p], float64(j+first)))
			}
			a[i][k] += float64(xi * y)
		}
	}
	sol, ok := solve(a)
	if !ok {
		return nil
	}
	out := make([]float64, order+1)
	if forced {
		out[0] = c0
	}
	copy(out[first:], sol)
	return out
}

// solve solves the augmented linear system a by Gaussian elimination with
// partial pivoting; false for a singular one.
func solve(a [][]float64) ([]float64, bool) {
	n := len(a)
	for c := range n {
		p := c
		for r := c + 1; r < n; r++ {
			if math.Abs(a[r][c]) > math.Abs(a[p][c]) {
				p = r
			}
		}
		if math.Abs(a[p][c]) < 1e-300 {
			return nil, false
		}
		a[c], a[p] = a[p], a[c]
		for r := c + 1; r < n; r++ {
			f := a[r][c] / a[c][c]
			for j := c; j <= n; j++ {
				a[r][j] -= float64(f * a[c][j])
			}
		}
	}
	x := make([]float64, n)
	for r := n - 1; r >= 0; r-- {
		s := a[r][n]
		for j := r + 1; j < n; j++ {
			s -= float64(a[r][j] * x[j])
		}
		x[r] = s / a[r][r]
		if !numeric.Finite(x[r]) {
			return nil, false
		}
	}
	return x, true
}

// maxWindowSums caps the additions a moving average makes window by
// window, the way chart2 sums each window. Anti-DoS guard, not
// spec-mandated: a monthly series averaged over a year adds a few
// thousand; past the cap the sums slide, which rounds a little apart.
const maxWindowSums = 1 << 20

// movingAverage returns the points of a moving average of xs and ys, as
// chart2's MovingAverageRegressionCurveCalculator places them: each
// window of Period points ending at a point, at that point's x (prior),
// at the window's average x (averaged abscissa), or with the x values
// shifted back by half the period (central).
func movingAverage(t Trendline, xs, ys []float64) [][2]float64 {
	p := max(t.Period, 2)
	if p > len(xs) {
		return nil
	}
	var avgX, avgY []float64
	if windows := len(xs) - p + 1; windows > maxWindowSums/p {
		// Past the cap each window's sum slides from the last one's: a
		// long series of a long period would add every window anew, the
		// square of the points.
		sx, sy := 0.0, 0.0
		for i := range xs {
			sx += xs[i]
			sy += ys[i]
			if i >= p {
				sx -= xs[i-p]
				sy -= ys[i-p]
			}
			if i >= p-1 {
				avgX, avgY = append(avgX, sx/float64(p)), append(avgY, sy/float64(p))
			}
		}
	} else {
		for i := p - 1; i < len(xs); i++ {
			sx, sy := 0.0, 0.0
			for j := range p {
				sx += xs[i-j]
				sy += ys[i-j]
			}
			avgX, avgY = append(avgX, sx/float64(p)), append(avgY, sy/float64(p))
		}
	}
	var px []float64
	switch t.Moving {
	case MovingAveragedAbscissa:
		px = avgX
	case MovingCentral:
		for i := p / 2; i < len(xs)-1; i++ {
			px = append(px, xs[i])
		}
	case MovingPrior:
		px = xs[p-1:]
	}
	out := make([][2]float64, 0, len(avgY))
	for i := range min(len(px), len(avgY)) {
		out = append(out, [2]float64{px[i], avgY[i]})
	}
	return out
}

// trendlines draws the trendlines of g's series against x and y, clipped
// to the plot area.
func (rd *renderer) trendlines(g *Group, x, y *dim) {
	xy := g.Kind == Scatter || g.Kind == Bubble
	var paths []typeset.Fragment
	var labels []func()
	for _, s := range g.Series {
		if len(s.Trendlines) == 0 {
			continue
		}
		vals, cats := rd.data(s.Values), rd.data(s.Categories)
		xAt := xValues(cats)
		n := min(vals.Len(), MaxPoints)
		xs, ys := make([]float64, n), make([]float64, n)
		for j := range n {
			xs[j], ys[j] = math.NaN(), math.NaN()
			if v, ok := vals.number(j); ok {
				ys[j] = v
			}
			xs[j] = float64(j + 1)
			if xy {
				if xv, ok := xAt(j); ok {
					xs[j] = xv
				} else {
					xs[j] = math.NaN()
				}
			}
		}
		for _, t := range s.Trendlines {
			st := rd.trendStroke(g, s, t).compose()
			if st == nil {
				continue
			}
			var pts []typeset.Point
			for _, p := range trendCurve(t, xs, ys) {
				pt := point(x, y, p[0]-1, p[1])
				if xy {
					pt = typeset.Point{X: x.valuePixel(p[0]), Y: y.valuePixel(p[1])}
				}
				// A forecast far past the axis lands past the float range
				// on the page, where no path can reach it.
				if numeric.Finite(pt.X) && numeric.Finite(pt.Y) {
					pts = append(pts, pt)
				}
			}
			if len(pts) > 1 {
				st.Join = typeset.RoundJoin
				paths = append(paths, &typeset.Path{Ops: polyline(pts, false), Stroke: st})
				if t.Equation || t.RSquared {
					fx, fy := trendPoints(xs, ys)
					if f, ok := fit(t, fx, fy); ok {
						end := pts[len(pts)-1]
						labels = append(labels, func() { rd.trendLabel(t, f, end, y.inner) })
					}
				}
			}
		}
	}
	if len(paths) > 0 {
		rd.emit(&typeset.Group{Clip: rectPath(x.inner), Content: paths})
	}
	for _, l := range labels {
		l()
	}
}

// officeTrendRange widens the ranges of x and y, the axes of an Office
// scatter or bubble series s of values vals and x values cats, to its
// trendlines' curves: Office scales the axes over a trendline's forward
// and backward extensions and the values the curve takes there.
//
// # Corpus evidence
//
//   - litho/docx: charts-trendlines-errorbars's x values of 1 to 8 with a
//     linear trendline 2 forward run their axis from 0 to 12 in Word.
//   - litho/xlsx: charts_labels_trend_errors's y values up to 19.9, whose
//     trendline reaches 24.05 two forward, run their axis to 30 in Excel,
//     the border rule's interval past 25; litho/pptx: chart-scatter-bubble's
//     x values up to 8.8, a trendline 1 forward, run to 12 in PowerPoint.
func officeTrendRange(s *Series, vals, cats Data, x, y *dim) {
	if len(s.Trendlines) == 0 {
		return
	}
	n := min(vals.Len(), MaxPoints)
	xs, ys := make([]float64, n), make([]float64, n)
	xAt := xValues(cats)
	for j := range n {
		xs[j], ys[j] = math.NaN(), math.NaN()
		if v, ok := vals.number(j); ok {
			ys[j] = v
		}
		if xv, ok := xAt(j); ok {
			xs[j] = xv
		}
	}
	for _, t := range s.Trendlines {
		if t.Kind == TrendMovingAverage {
			continue
		}
		for _, p := range trendCurve(t, xs, ys) {
			x.lo, x.hi = math.Min(x.lo, p[0]), math.Max(x.hi, p[0])
			y.lo, y.hi = math.Min(y.lo, p[1]), math.Max(y.hi, p[1])
		}
	}
}

// trendStroke returns the line of trendline t of series s: its own, or a
// line in the series' colour.
func (rd *renderer) trendStroke(g *Group, s *Series, t Trendline) *Stroke {
	if t.Line != nil {
		return t.Line
	}
	c := rd.fillOf(g, s, -1).Color
	if b := rd.borderOf(g, s, -1); lined(g.Kind) && b != nil && !b.None {
		c = b.Color
	}
	return &Stroke{Color: c, Width: 0.75}
}

// trendName returns the legend text of trendline t of series s: its name,
// or its kind's and the series' (chart2's
// RegressionCurveHelper::getUINameForRegressionCurve); under Office's
// rules, office, the shorter names Excel and PowerPoint print for the
// exponential, logarithmic, polynomial and moving average kinds.
// ECMA-376 Part 1, 21.2.2.122 name leaves an unnamed trendline's text to
// the application.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_labels_trend_errors chart 1 prints "Poly. (y)"
//     and "3 per. Mov. Avg. (y)" in Excel.
//   - litho/pptx: chart-labels-axes chart11 prints "Poly. (North)", "2
//     per. Mov. Avg. (North)" and "Expon. (South)" in PowerPoint, and a
//     legend entry starting "Log." for the logarithmic trendline of West.
func trendName(t Trendline, s *Series, office bool) string {
	if t.Name != "" {
		return t.Name
	}
	kind := "Linear"
	switch t.Kind {
	case TrendExponential:
		kind = "Exponential"
		if office {
			kind = "Expon."
		}
	case TrendLogarithmic:
		kind = "Logarithmic"
		if office {
			kind = "Log."
		}
	case TrendPolynomial:
		kind = "Polynomial"
		if office {
			kind = "Poly."
		}
	case TrendPower:
		kind = "Power"
	case TrendMovingAverage:
		kind = "Moving average"
		if office {
			kind = strconv.Itoa(t.Period) + " per. Mov. Avg."
		}
	case TrendLinear:
	}
	return kind + " (" + s.Name + ")"
}
