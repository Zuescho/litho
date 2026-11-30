package chart

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// trendRun is a piece of a trendline label's line: text, raised as an
// exponent when sup is set.
type trendRun struct {
	text string
	sup  bool
}

// trendDigits is how many decimals Office writes a trendline label's
// number in under the General format.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_labels_trend_errors's slope 1.99272727 prints
//     1.9927, its intercept 0.14000000000000057 0.14, its R² 0.99406 0.9941
//     in Excel; litho/pptx: chart-scatter-bubble's intercept 0.7531770
//     0.7532 in PowerPoint, four decimals and not five figures (0.75318);
//     litho/docx: charts-trendlines-errorbars's 1.2226 and 1.5357 in Word.
const trendDigits = 4

// trendNumber returns v as a trendline label writes it: in the label's
// format, or under General rounded to trendDigits decimals, and in
// scientific notation when that leaves 0 of a number that is not.
func (rd *renderer) trendNumber(t Trendline, v float64) string {
	if f := t.Label.Format; f != "" && !strings.EqualFold(f, "General") {
		return rd.valueText(f, v)
	}
	p := detmath.Pow(10, trendDigits)
	r := math.Round(float64(v*p)) / p
	if r == 0 {
		if v != 0 && numeric.Finite(v) {
			return trendTiny(v)
		}
		r = 0
	}
	return rd.valueText("", r)
}

// trendTiny writes v, a number too small for trendDigits decimals, in
// scientific notation with one figure, as Excel writes it: 2E-15.
func trendTiny(v float64) string {
	s := strconv.FormatFloat(v, 'e', 0, 64)
	m, e, ok := strings.Cut(s, "e")
	if !ok {
		return s
	}
	sign := e[:1]
	digits := strings.TrimLeft(e[1:], "0")
	if len(digits) < 2 {
		digits = strings.Repeat("0", 2-len(digits)) + digits
	}
	return m + "E" + sign + digits
}

// trendEquation returns the runs of trendline t's equation for its fit f,
// as Excel writes each kind: y = 2x + 1, y = 0.5x2 - x + 3 (exponents
// raised), y = 2e0.3x, y = 1.5ln(x) + 2, y = 3x0.5. A term whose
// coefficient is 0 is left out, a coefficient of 1 before a variable is
// not written, and a negative one after the first term is written with a
// minus sign between them.
func (rd *renderer) trendEquation(t Trendline, f trendFit) []trendRun {
	runs := []trendRun{{text: "y = "}}
	first := true
	term := func(coef float64, unit string, exp string) {
		if coef == 0 {
			return
		}
		s := rd.trendNumber(t, coef)
		if unit != "" && (s == "1" || s == "-1") {
			s = strings.TrimSuffix(s, "1")
		}
		switch {
		case first:
		case strings.HasPrefix(s, "-"):
			runs = append(runs, trendRun{text: " - "})
			s = s[1:]
		default:
			runs = append(runs, trendRun{text: " + "})
		}
		first = false
		runs = append(runs, trendRun{text: s + unit})
		if exp != "" {
			runs = append(runs, trendRun{text: exp, sup: true})
		}
	}
	c := f.c
	switch t.Kind {
	case TrendLinear:
		term(c[1], "x", "")
		term(c[0], "", "")
	case TrendPolynomial:
		for i := len(c) - 1; i >= 0; i-- {
			switch i {
			case 0:
				term(c[i], "", "")
			case 1:
				term(c[i], "x", "")
			default:
				term(c[i], "x", strconv.Itoa(i))
			}
		}
	case TrendExponential:
		term(detmath.Exp(c[0]), "e", rd.trendNumber(t, c[1])+"x")
	case TrendLogarithmic:
		term(c[1], "ln(x)", "")
		term(c[0], "", "")
	case TrendPower:
		term(detmath.Exp(c[0]), "x", rd.trendNumber(t, c[1]))
	case TrendMovingAverage:
		return nil
	}
	if first {
		runs = append(runs, trendRun{text: "0"})
	}
	return runs
}

// trendSupScale is the size of a raised exponent in a trendline label,
// in the label's size; the exponent's top is the line's.
const trendSupScale = 0.65

// trendLabelInset is how far left of the end of a trendline Office ends
// its equation label, in the label's size; the label is centred on the
// end's height.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_labels_trend_errors's label of 9 pt text ends
//     6.8 pt left of the end of its trendline, its middle 0.7 pt under
//     it, in Excel; litho/docx: charts-trendlines-errorbars's 8.6 pt left
//     and 2.3 pt under in Word; litho/pptx: chart-scatter-bubble's, in
//     12 pt, 8.8 pt left and 12 pt under in PowerPoint.
const trendLabelInset = 0.75

// trendLabelTop is the least distance in points from the top of the plot
// area to the top of a trendline's label Office places itself: a label
// centred on a trendline that ends near the top is moved down to it.
//
// # Corpus evidence
//
//   - probe, xlsx: the labels of exponential, power and cubic trendlines
//     ending 16.2, 10.2 and 18.5 pt under the top gridline, 22.8 pt high,
//     start 9.4, 9.1 and 8.7 pt under it in Excel; a logarithmic one
//     ending 23.5 pt under it is centred on its end, 1.0 pt lower.
const trendLabelTop = 9.0

// trendLabel draws the equation and R² label of trendline t for its fit
// f at the end of its curve, end on the page: the equation over the R²
// line, each centred on the label's middle, kept trendLabelTop under the
// top of plot, the plot area, and moved by the label's layout.
func (rd *renderer) trendLabel(t Trendline, f trendFit, end typeset.Point, plot typeset.Rect) {
	st := t.Label.Style
	var lines [][]trendRun
	if t.Equation {
		if runs := rd.trendEquation(t, f); runs != nil {
			lines = append(lines, runs)
		}
	}
	if t.RSquared && numeric.Finite(f.r2) {
		lines = append(lines, []trendRun{{text: "R² = " + rd.trendNumber(t, f.r2)}})
	}
	if len(lines) == 0 {
		return
	}
	sup := st
	sup.Size = float64(st.Size * trendSupScale)
	type placed struct {
		b   *block
		sup bool
	}
	var rows [][]placed
	var widths, heights []float64
	w, h := 0.0, 0.0
	for _, line := range lines {
		var row []placed
		lw, lh := 0.0, 0.0
		for _, r := range line {
			s := st
			if r.sup {
				s = sup
			}
			b := rd.measure(r.text, s, 0)
			if b == nil {
				continue
			}
			bw, bh := b.rotated()
			lw += bw
			if !r.sup {
				lh = math.Max(lh, bh)
			}
			row = append(row, placed{b, r.sup})
		}
		rows = append(rows, row)
		widths, heights = append(widths, lw), append(heights, lh)
		w, h = math.Max(w, lw), h+lh
	}
	size := fontSize(st.Size)
	cx := end.X - float64(trendLabelInset*size) - float64(w/2)
	cy := math.Max(end.Y, plot.Y+trendLabelTop+float64(h/2))
	if lay := t.Label.Layout; lay != nil {
		cx, cy = rd.officeLabelPlace(lay, w, h, cx, cy)
	}
	y := cy - float64(h/2)
	for i, row := range rows {
		x := cx - float64(widths[i]/2)
		mid := y + float64(heights[i]/2)
		for _, p := range row {
			bw, bh := p.b.rotated()
			py := mid
			if p.sup {
				py = mid - float64(heights[i]/2) + float64(bh/2)
			}
			rd.out = append(rd.out, p.b.draw(x+float64(bw/2), py, alignCenter)...)
			x += bw
		}
		y += heights[i]
	}
}
