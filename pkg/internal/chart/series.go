package chart

import (
	"iter"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// stackedValues are a group's plotted values: for series i and category
// j, the value's start and end on the value axis. A NaN start stands on
// the category axis; a NaN end is a gap.
type stackedValues struct {
	lo, hi [][]float64
	// raw are the series' values as the file gives them.
	raw [][]float64
	n   int
}

// blanks returns how group g draws a blank point: the chart's
// [Chart.Blanks] as g's kind and its application read it.
//
//   - A stacked area plots a blank as zero whatever the chart says, and
//     so does a stacked line under Office's rules; under LibreOffice's a
//     stacked line leaves a gap where the chart asks for a span.
//   - A standard area under LibreOffice's rules drops to zero at a gap,
//     and under Office's leaves a gap closed down to the axis at the
//     points on either side; under Office's a span drops it to zero: a
//     span joins lines only (21.2.3.10 ST_DispBlanksAs).
//   - A bar draws nothing for a blank under a span, as under a gap, and
//     a bubble nothing under any.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_line_area's stacked line, at gap, joins its top
//     series over its blank April at the sum of the series below it;
//     its standard area, at gap, drops to the axis straight down at
//     March and up at May around the blank April.
//   - probe, xlsx: x20-blank-cells printed by Excel: lines, scatter and
//     radar lines stop at gap, drop to 0 at zero and join at span; a
//     stacked line plots zero at all three, as a stacked area does; a
//     standard area leaves a gap closed straight down at gap and slopes
//     to zero at zero and at span; columns draw no bar and no label at
//     gap and span, a label 0 at zero.
//   - probe, xlsx: x20-blank-cells printed by the pinned LibreOffice: a
//     standard area at gap slopes to zero as at zero, at span joins its
//     points; a stacked area draws zero at gap, zero and span; a stacked
//     line at span leaves the blank series' gap; columns at span draw no
//     bar and no label, at zero a label 0.
func (rd *renderer) blanks(g *Group) Blanks {
	b := rd.c.Blanks
	stacked := g.Grouping != Clustered
	switch g.Kind {
	case Area:
		switch {
		case stacked:
			return BlanksZero
		case !rd.office() && b == BlanksGap:
			return BlanksZero
		case rd.office() && b == BlanksSpan:
			return BlanksZero
		}
	case Line, Radar:
		switch {
		case stacked && rd.office():
			return BlanksZero
		case stacked && b == BlanksSpan:
			return BlanksGap
		}
	case Bar, Waterfall:
		if b == BlanksSpan {
			return BlanksGap
		}
	case Bubble:
		// A bubble without a value draws nothing and joins nothing.
		return BlanksSpan
	case Scatter, Pie, Doughnut, BoxWhisker, Funnel, Treemap, Sunburst, Surface, Unsupported:
	}
	return b
}

// stack resolves the plotted values of a category group.
func (rd *renderer) stack(g *Group) stackedValues {
	var sv stackedValues
	for _, s := range g.Series {
		sv.n = max(sv.n, rd.data(s.Values).Len())
	}
	sv.n = min(sv.n, MaxPoints)
	blank := math.NaN()
	if rd.blanks(g) == BlanksZero {
		blank = 0
	}
	for _, s := range g.Series {
		vals := rd.data(s.Values)
		raw := make([]float64, sv.n)
		for j := range raw {
			if v, ok := vals.number(j); ok {
				raw[j] = v
			} else {
				raw[j] = blank
			}
		}
		sv.raw = append(sv.raw, raw)
	}
	sums := make([]float64, sv.n)
	if g.Grouping == PercentStacked {
		for _, raw := range sv.raw {
			for j, v := range raw {
				if !math.IsNaN(v) {
					sums[j] += math.Abs(v)
				}
			}
		}
	}
	if g.Kind == Waterfall {
		for i, raw := range sv.raw {
			lo, hi := waterfallSpans(raw, g.Series[i].Subtotals)
			sv.lo, sv.hi = append(sv.lo, lo), append(sv.hi, hi)
		}
		return sv
	}
	pos, neg := make([]float64, sv.n), make([]float64, sv.n)
	separate := g.Kind == Bar
	for _, raw := range sv.raw {
		lo, hi := make([]float64, sv.n), make([]float64, sv.n)
		for j, v := range raw {
			if g.Grouping == Clustered || math.IsNaN(v) {
				lo[j], hi[j] = math.NaN(), v
				if g.Grouping != Clustered && math.IsNaN(v) {
					// A gap in a stack keeps the running total.
					lo[j], hi[j] = math.NaN(), math.NaN()
				}
				continue
			}
			if g.Grouping == PercentStacked {
				if sums[j] == 0 {
					v = 0
				} else {
					v /= sums[j]
				}
			}
			acc := &pos[j]
			if separate && v < 0 {
				acc = &neg[j]
			}
			lo[j], hi[j] = *acc, *acc+v
			*acc += v
		}
		sv.lo = append(sv.lo, lo)
		sv.hi = append(sv.hi, hi)
	}
	return sv
}

// valueRange returns the range of the values g plots and whether it is
// percent-stacked.
func (rd *renderer) valueRange(g *Group) (float64, float64, bool) {
	lo, hi := math.Inf(1), math.Inf(-1)
	if g.Kind == Unsupported {
		// The file's axes belong to the last series alone (oox's
		// PlotAreaConverter gives each Office 2016 series its own type
		// group, and the axes to the last).
		if len(g.Series) == 0 {
			return lo, hi, false
		}
		vals := rd.data(g.Series[len(g.Series)-1].Values)
		for j := range min(vals.Len(), MaxPoints) {
			if v, ok := vals.number(j); ok {
				lo, hi = math.Min(lo, v), math.Max(hi, v)
			}
		}
		return lo, hi, false
	}
	if g.Kind == BoxWhisker {
		lo, hi := boxRange(g)
		return lo, hi, false
	}
	if g.Kind == Scatter || g.Kind == Bubble {
		for _, s := range g.Series {
			vals := rd.data(s.Values)
			for j := range min(vals.Len(), MaxPoints) {
				if v, ok := vals.number(j); ok {
					lo, hi = math.Min(lo, v), math.Max(hi, v)
				}
			}
		}
		return lo, hi, false
	}
	sv := rd.stack(g)
	for i := range sv.hi {
		for j, v := range sv.hi[i] {
			if math.IsNaN(v) {
				continue
			}
			lo, hi = math.Min(lo, v), math.Max(hi, v)
			if b := sv.lo[i][j]; !math.IsNaN(b) {
				lo, hi = math.Min(lo, b), math.Max(hi, b)
			}
		}
	}
	return lo, hi, g.Grouping == PercentStacked
}

// series draws g's series against x and y, and returns the drawing of
// their data labels, which go over every series.
func (rd *renderer) series(g *Group, x, y *dim) []func() {
	switch g.Kind {
	case Scatter, Bubble:
		return rd.scatter(g, x, y)
	case Bar:
		return rd.bars(g, x, y)
	case Waterfall:
		labels := rd.bars(g, x, y)
		rd.connectors(g, x, y)
		return labels
	case BoxWhisker:
		return rd.boxes(g, x, y)
	case Funnel:
		return rd.funnel(g, x, y)
	case Area:
		return rd.areas(g, x, y)
	case Unsupported, Treemap, Sunburst, Surface:
		return nil
	case Line:
		rd.dropLines(g, x, y)
		rd.highLow(g, x, y)
		rd.upDown(g, x, y)
	case Pie, Doughnut, Radar:
	}
	return rd.lines(g, x, y)
}

// point maps a category position and a value to the page.
func point(x, y *dim, cat, v float64) typeset.Point {
	cp, vp := x.valuePixel(cat), y.valuePixel(v)
	if x.vertical {
		return typeset.Point{X: vp, Y: cp}
	}
	return typeset.Point{X: cp, Y: vp}
}

// bars draws a bar group: per category, the series side by side with the
// group's gap and overlap, or stacked in one bar (ECMA-376 Part 1,
// 21.2.2.75 gapWidth and 21.2.2.131 overlap, as Office and LibreOffice
// size them).
func (rd *renderer) bars(g *Group, x, y *dim) []func() {
	sv := rd.stack(g)
	k := len(g.Series)
	if g.Grouping != Clustered {
		k = 1
	}
	if k == 0 {
		return nil
	}
	gap := math.Max(0, math.Min(g.GapWidth, 500)) / 100
	ov := math.Max(-1, math.Min(g.Overlap, 100)/100)
	if g.Grouping != Clustered {
		ov = 1
	}
	catW := x.length() / float64(max(x.n, 1))
	if !x.between && x.n > 1 {
		catW = x.length() / float64(x.n-1)
	}
	barW := catW / (float64(k) - float64(float64(k-1)*ov) + gap)
	step := barW * (1 - ov)
	total := barW + float64(float64(k-1)*step)
	base := y.sc.clamp(x.crossValue())
	if y.sc.log > 0 {
		base = y.sc.min
	}
	var labels []func()
	for i, s := range g.Series {
		slot := i
		if g.Grouping != Clustered {
			slot = 0
		}
		for j := 0; j < sv.n && j < x.n; j++ {
			v := sv.hi[i][j]
			if math.IsNaN(v) {
				continue
			}
			b := sv.lo[i][j]
			if math.IsNaN(b) {
				b = base
			}
			c := x.valuePixel(float64(j))
			sign := 1.0
			if x.ax != nil && x.ax.Reverse {
				sign = -1
			}
			if x.vertical {
				sign = -sign
			}
			p0 := c + float64(sign*(float64(-total/2)+float64(float64(slot)*step)))
			p1 := p0 + float64(sign*barW)
			v0, v1 := y.valuePixel(y.sc.clamp(b)), y.valuePixel(y.sc.clamp(v))
			var r typeset.Rect
			if x.vertical {
				r = typeset.Rect{X: math.Min(v0, v1), Y: math.Min(p0, p1), Width: math.Abs(v1 - v0), Height: math.Abs(p1 - p0)}
			} else {
				r = typeset.Rect{X: math.Min(p0, p1), Y: math.Min(v0, v1), Width: math.Abs(p1 - p0), Height: math.Abs(v1 - v0)}
			}
			fill, border := rd.fillOf(g, s, j), rd.borderOf(g, s, j)
			if s.Invert != nil && sv.raw[i][j] < 0 {
				if pt := rd.point(s, j); pt == nil || pt.Fill == nil {
					fill = s.Invert
					if border == nil || border.None {
						border = officeInvertBorder
					}
				}
			}
			rd.paint(rectPath(r).Ops, fill, border)
			lb := rd.labelsAt(g, s, j)
			if lb.Any() {
				raw, neg := sv.raw[i][j], v < b
				stacked := g.Grouping != Clustered
				labels = append(labels, func() { rd.barLabel(g, s, j, raw, lb, r, x.vertical, neg, stacked) })
			}
		}
	}
	return labels
}

// labelsAt returns the data labels of point j of series s in group g: the
// point's own when it has any, a deleted label included, else the
// series' merged with the group's.
func (rd *renderer) labelsAt(g *Group, s *Series, j int) Labels {
	if p := rd.point(s, j); p != nil && p.HasLabels {
		return p.Labels
	}
	return mergeLabels(g.Labels, s.Labels)
}

// mergeLabels returns s, or the group's labels when the series sets none
// and does not turn its labels off.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/DataTable-MultipleLegendEntriesForOneDataSeries.xlsx
//     shows values in its column group's c:dLbls and deletes them in its
//     one series' c:dLbls; Excel prints no value over the columns.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx's first chart
//     shows values in its group's c:dLbls and deletes those of its series
//     Pacific; Excel prints the values of the nine other series and not
//     Pacific's 1981.738082.
func mergeLabels(group, s Labels) Labels {
	if s.Any() || s.Deleted {
		return s
	}
	if group.Any() {
		return group
	}
	return s
}

// valueInk returns the style of a data label lb of the series s showing
// the value v: under [OfficeRules], when the label shows the value alone
// and the section of its number format that formats v names a colour
// ([Red]), the label's style in that colour; else lb's style. A format
// without a bracket names none and is not applied again.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_labels_trend_errors.xlsx, Excel: chart 2's value
//     labels of format #,##0.0;[Red]-#,##0.0 print -5.0 in red (1 0 0 rg)
//     and 12.0, 30, 18.0 and 7.0 in the labels' black.
func (rd *renderer) valueInk(s *Series, v float64, lb Labels) TextStyle {
	st := lb.Style
	if !rd.office() || len(lb.Custom) > 0 || !lb.ShowValue || lb.ShowSeries || lb.ShowCategory || lb.ShowPercent || lb.ShowSize {
		return st
	}
	f := lb.Format
	if f == "" {
		f = rd.data(s.Values).Format
	}
	if !strings.Contains(f, "[") {
		return st
	}
	if r := formatValue(f, v, rd.c.Locale); r.HasColor {
		st.Color = typeset.Color{R: r.Color.R, G: r.Color.G, B: r.Color.B, A: r.Color.A}
	}
	return st
}

// barLabel draws the data label of a bar r.
func (rd *renderer) barLabel(g *Group, s *Series, j int, v float64, lb Labels, r typeset.Rect, horizontal, neg, stacked bool) {
	b := rd.measure(rd.labelText(g, s, j, v, lb, 0), rd.valueInk(s, v, lb), 0)
	if b == nil {
		return
	}
	w, h := b.rotated()
	pl := lb.Placement
	switch pl {
	case LabelAuto, LabelBestFit:
		pl = LabelOutsideEnd
		if stacked {
			pl = LabelCenter
		}
	case LabelAbove, LabelRight:
		// Above a bar is past its end, as LibreOffice places a bar's "top"
		// label.
		pl = LabelOutsideEnd
	case LabelBelow, LabelLeft:
		pl = LabelInsideBase
	case LabelCenter, LabelInsideEnd, LabelInsideBase, LabelOutsideEnd:
	}
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	end := func(inside bool) {
		d := labelSpacing
		if lb.Flush && !inside {
			d = 0
		}
		if inside {
			d = -d
		}
		if horizontal {
			if neg {
				cx = r.X - d - float64(w/2)
				if inside {
					cx = r.X - d + float64(w/2)
				}
			} else {
				cx = r.X + r.Width + d + float64(w/2)
				if inside {
					cx = r.X + r.Width + d - float64(w/2)
				}
			}
			return
		}
		if neg {
			cy = r.Y + r.Height + d + float64(h/2)
			if inside {
				cy = r.Y + r.Height + d - float64(h/2)
			}
		} else {
			cy = r.Y - d - float64(h/2)
			if inside {
				cy = r.Y - d + float64(h/2)
			}
		}
	}
	switch pl {
	case LabelOutsideEnd:
		end(false)
	case LabelInsideEnd:
		end(true)
	case LabelInsideBase:
		if horizontal {
			cx = r.X + labelSpacing + float64(w/2)
		} else {
			cy = r.Y + r.Height - labelSpacing - float64(h/2)
		}
	case LabelAuto, LabelCenter, LabelAbove, LabelBelow, LabelLeft, LabelRight, LabelBestFit:
	}
	rd.labelFrame(b, lb, cx, cy)
}

// labelFrame draws a data label b centred on (cx, cy) with its frame.
func (rd *renderer) labelFrame(b *block, lb Labels, cx, cy float64) {
	w, h := b.rotated()
	if lb.Frame.Fill != nil || lb.Frame.Border != nil {
		pad := float64(0.18 * b.style.Size)
		rd.frame(typeset.Rect{X: cx - float64(w/2) - pad, Y: cy - float64(h/2), Width: w + 2*pad, Height: h}, lb.Frame)
	}
	rd.out = append(rd.out, b.draw(cx, cy, alignCenter)...)
}

// labelText composes a data label's text from its parts: the series
// name, the category, the value and the percentage, joined by the
// separator.
func (rd *renderer) labelText(g *Group, s *Series, j int, v float64, lb Labels, pct float64) string {
	if len(lb.Custom) > 0 {
		return rd.customLabel(g, s, j, v, lb, pct)
	}
	var parts []string
	if lb.ShowSeries && s.Name != "" {
		parts = append(parts, s.Name)
	}
	if lb.ShowCategory {
		cats := rd.data(s.Categories)
		name := cats.label(j, rd.c.Locale)
		if name == "" {
			name = formatGeneral(float64(j + 1))
		}
		parts = append(parts, name)
	}
	if lb.ShowValue && !math.IsNaN(v) {
		f := lb.Format
		if f == "" {
			f = rd.data(s.Values).Format
		}
		parts = append(parts, rd.valueText(f, v))
	}
	if lb.ShowSize && g.Kind == Bubble {
		sz := rd.data(s.Sizes)
		if z, ok := sz.number(j); ok {
			parts = append(parts, rd.valueText(sz.Format, z))
		}
	}
	if lb.ShowPercent && !math.IsNaN(pct) && (g.Kind == Pie || g.Kind == Doughnut || g.Grouping == PercentStacked) {
		parts = append(parts, formatLabel(percentCode(lb), pct, rd.c.Locale))
	}
	sep := lb.Separator
	if sep == "" {
		sep = defaultSeparator(lb, rd.c.Rules)
	}
	return strings.Join(parts, sep)
}

// percentCode returns the number format of a data label's percentage:
// its own, else the label's when it shows no value and its format is a
// percentage, else 0%.
func percentCode(lb Labels) string {
	if lb.PercentFormat != "" {
		return lb.PercentFormat
	}
	if !lb.ShowValue && strings.Contains(lb.Format, "%") {
		return lb.Format
	}
	return "0%"
}

// defaultSeparator returns what joins the parts of a data label that
// names no separator (ECMA-376 Part 1, 21.2.2.166 separator): a
// percentage without the value goes on a line of its own, as Office and
// LibreOffice write it; other parts take a comma and a space under
// [OfficeRules], a semicolon and a space under LibreOffice's.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf134553's labels of category and value print
//     "Green, $112,233" in Excel.
//   - libreoffice/pptx: chart2/tdf146487's and chart2/tdf146756_bestFit's
//     pie labels of category and value print joined by ", " in
//     PowerPoint.
func defaultSeparator(lb Labels, rules Rules) string {
	if lb.ShowPercent && !lb.ShowValue {
		return "\n"
	}
	if rules == OfficeRules {
		return ", "
	}
	return "; "
}

// customLabel returns a data label's own text, its fields filled: the
// value in the label's or the data's format, the percentage in 0%, the
// category and the series name.
func (rd *renderer) customLabel(g *Group, s *Series, j int, v float64, lb Labels, pct float64) string {
	var b strings.Builder
	for _, f := range lb.Custom {
		switch f.Kind {
		case FieldText:
			b.WriteString(f.Text)
		case FieldBreak:
			b.WriteString("\n")
		case FieldValue:
			if !math.IsNaN(v) {
				code := lb.Format
				if code == "" {
					code = rd.data(s.Values).Format
				}
				b.WriteString(rd.valueText(code, v))
			}
		case FieldPercent:
			if !math.IsNaN(pct) && (g.Kind == Pie || g.Kind == Doughnut || g.Grouping == PercentStacked) {
				code := lb.PercentFormat
				if code == "" {
					code = "0%"
				}
				b.WriteString(formatLabel(code, pct, rd.c.Locale))
			}
		case FieldCategory:
			b.WriteString(rd.data(s.Categories).label(j, rd.c.Locale))
		case FieldSeries:
			b.WriteString(s.Name)
		}
	}
	return b.String()
}

// seriesLine returns the line of the series s through pts: stepped by its
// Step, else straight or smoothed (polyline).
func seriesLine(pts []typeset.Point, s *Series) []typeset.PathOp {
	if s.Step == StepNone || len(pts) < 2 {
		return polyline(pts, s.Smooth)
	}
	return polyline(stepped(pts, s.Step), false)
}

// stepped returns the corners of the steps through pts by st: from each
// point to the next, StepStart goes across then up or down, StepEnd up or
// down then across, StepCenterX across half way, up or down, and across
// again, StepCenterY up or down half way, across, and on to the point.
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/stepped_lines.ods, Calc: its scatter and line
//     charts of step-start draw (x0, y0), (x1, y0), (x1, y1); step-end
//     (x0, y0), (x0, y1), (x1, y1); step-center-x through the middle x,
//     step-center-y through the middle y.
func stepped(pts []typeset.Point, st Step) []typeset.Point {
	out := make([]typeset.Point, 0, 3*len(pts))
	out = append(out, pts[0])
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		switch st {
		case StepStart:
			out = append(out, typeset.Point{X: b.X, Y: a.Y})
		case StepEnd:
			out = append(out, typeset.Point{X: a.X, Y: b.Y})
		case StepCenterX:
			mx := a.X + float64((b.X-a.X)/2)
			out = append(out, typeset.Point{X: mx, Y: a.Y}, typeset.Point{X: mx, Y: b.Y})
		case StepCenterY:
			my := a.Y + float64((b.Y-a.Y)/2)
			out = append(out, typeset.Point{X: a.X, Y: my}, typeset.Point{X: b.X, Y: my})
		case StepNone:
		}
		out = append(out, b)
	}
	return out
}

// polyline returns the open path through pts, smoothed as a natural
// cubic spline through them when smooth is set, each coordinate a spline of
// the point's index, as LibreOffice smooths lines.
func polyline(pts []typeset.Point, smooth bool) []typeset.PathOp {
	if len(pts) == 0 {
		return nil
	}
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{pts[0]}}}
	if !smooth || len(pts) < 3 {
		for _, p := range pts[1:] {
			ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{p}})
		}
		return ops
	}
	xs, ys := make([]float64, len(pts)), make([]float64, len(pts))
	for i, p := range pts {
		xs[i], ys[i] = p.X, p.Y
	}
	dx, dy := splineSlopes(xs), splineSlopes(ys)
	for i := 1; i < len(pts); i++ {
		p0, p1 := pts[i-1], pts[i]
		c1 := typeset.Point{X: p0.X + dx[i-1]/3, Y: p0.Y + dy[i-1]/3}
		c2 := typeset.Point{X: p1.X - dx[i]/3, Y: p1.Y - dy[i]/3}
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{c1, c2, p1}})
	}
	return ops
}

// splineSlopes returns the first derivatives, per unit step, of the
// natural cubic spline through v at the knots 0, 1, ... (second
// derivatives zero at both ends), by the tridiagonal algorithm.
func splineSlopes(v []float64) []float64 {
	n := len(v)
	// Solve for the second derivatives m of the natural spline:
	// m[i-1] + 4 m[i] + m[i+1] = 6 (v[i+1] - 2 v[i] + v[i-1]).
	m := make([]float64, n)
	c := make([]float64, n)
	d := make([]float64, n)
	for i := 1; i < n-1; i++ {
		r := float64(6 * (v[i+1] - 2*v[i] + v[i-1]))
		den := 4.0
		if i > 1 {
			den -= c[i-1]
			r -= d[i-1]
		}
		c[i] = 1 / den
		d[i] = r / den
	}
	for i := n - 2; i >= 1; i-- {
		m[i] = d[i] - float64(c[i]*m[i+1])
	}
	out := make([]float64, n)
	for i := 0; i < n-1; i++ {
		out[i] = v[i+1] - v[i] - (2*m[i]+m[i+1])/6
	}
	out[n-1] = v[n-1] - v[n-2] + (m[n-2]+2*m[n-1])/6
	return out
}

// lines draws a line group: each series a line through its points, split
// at gaps unless the group spans them ([renderer.blanks]), with a marker
// at each point.
func (rd *renderer) lines(g *Group, x, y *dim) []func() {
	sv := rd.stack(g)
	span := rd.blanks(g) == BlanksSpan
	var labels []func()
	for i, s := range g.Series {
		var runs [][]typeset.Point
		var cur []typeset.Point
		var pts []typeset.Point
		var idx []int
		for j := 0; j < sv.n && j < x.n; j++ {
			v := sv.hi[i][j]
			if math.IsNaN(v) {
				if len(cur) > 0 && !span {
					runs = append(runs, cur)
					cur = nil
				}
				continue
			}
			p := point(x, y, float64(j), y.sc.clamp(v))
			cur = append(cur, p)
			pts = append(pts, p)
			idx = append(idx, j)
		}
		if len(cur) > 0 {
			runs = append(runs, cur)
		}
		if st := rd.borderOf(g, s, -1).compose(); st != nil {
			st.Join = typeset.RoundJoin
			st.Cap = typeset.RoundCap
			for _, run := range runs {
				if len(run) > 1 {
					rd.out = append(rd.out, &typeset.Path{Ops: seriesLine(run, s), Stroke: st})
				}
			}
		}
		for k, p := range pts {
			rd.marker(rd.markerOf(g, s, idx[k]), p.X, p.Y)
		}
		for k, p := range pts {
			j := idx[k]
			lb := rd.labelsAt(g, s, j)
			if !lb.Any() {
				continue
			}
			raw := sv.raw[i][j]
			m := rd.markerOf(g, s, j)
			if rd.office() && lb.Placement == LabelAuto {
				lb.Placement = officeLineLabels
			}
			labels = append(labels, func() { rd.pointLabel(g, s, j, raw, lb, p, m.Size) })
		}
	}
	return labels
}

// pointLabel draws the data label of a line or scatter point p, beside a
// marker of size ms.
func (rd *renderer) pointLabel(g *Group, s *Series, j int, v float64, lb Labels, p typeset.Point, ms float64) {
	b := rd.measure(rd.labelText(g, s, j, v, lb, math.NaN()), rd.valueInk(s, v, lb), 0)
	if b == nil {
		return
	}
	w, h := b.rotated()
	d := labelSpacing + float64(ms/2)
	cx, cy := p.X, p.Y
	switch lb.Placement {
	case LabelCenter:
	case LabelBelow:
		cy += d + float64(h/2)
	case LabelLeft:
		cx -= d + float64(w/2)
	case LabelRight:
		cx += d + float64(w/2)
	case LabelAuto, LabelInsideEnd, LabelInsideBase, LabelOutsideEnd, LabelAbove, LabelBestFit:
		cy -= d + float64(h/2)
	}
	if lay := lb.Layout; lay != nil && rd.office() {
		cx, cy = rd.officeLabelPlace(lay, w, h, cx, cy)
		if lb.PointLeaders {
			rd.pointLeader(p, cx, cy, w, lb)
		}
	}
	rd.labelFrame(b, lb, cx, cy)
}

// pointLeader draws the leader line from the point p to its data label
// of width w centred at (lx, ly), as Office draws a line chart's: the
// pie's path ([renderer.officeLeader]) in the labels' leader line, an
// arrow head on the point when the line asks for one, as long and as wide
// as officeArrowScale times the line's width.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf134553.xlsx moves its three line labels by
//     manual layouts and draws each leader 1.5 pt wide in accent 2 from
//     the point to a level stub ending 3.03 pt before the label's text,
//     a triangle 6.0 pt long and 6.0 wide on the point.
func (rd *renderer) pointLeader(p typeset.Point, lx, ly, w float64, lb Labels) {
	st := lb.LeaderLine
	if st == nil {
		st = &Stroke{Color: typeset.Black, Width: officeLeaderWidth}
	}
	side := -1.0
	if p.X > lx {
		side = 1
	}
	end := lx + float64(side*(float64(w/2)+officeLeaderGap))
	stub := end + float64(side*officeLeaderStub)
	if (p.X-end)*side <= officeLeaderStub {
		return
	}
	start := p
	if lb.LeaderArrow {
		dx, dy := stub-p.X, ly-p.Y
		n := detmath.Hypot(dx, dy)
		size := float64(officeArrowScale * math.Max(st.Width, officeLeaderWidth))
		if n > size {
			ux, uy := dx/n, dy/n
			bx, by := p.X+float64(ux*size), p.Y+float64(uy*size)
			half := size / 2
			tri := polyline([]typeset.Point{p, {X: bx - float64(uy*half), Y: by + float64(ux*half)}, {X: bx + float64(uy*half), Y: by - float64(ux*half)}}, true)
			rd.out = append(rd.out, &typeset.Path{Ops: tri, Fill: &typeset.Fill{Color: st.Color}})
			start = typeset.Point{X: bx, Y: by}
		}
	}
	ops := polyline([]typeset.Point{start, {X: stub, Y: ly}, {X: end, Y: ly}}, false)
	rd.out = append(rd.out, &typeset.Path{Ops: ops, Stroke: st.compose()})
}

// areaOrder returns the series of an area group in the order they are
// painted: under LibreOffice's rules the last first, at the back, so the
// first stays in front (chart2's AreaChart reverses a two-dimensional area
// chart's series, ReverseSeriesOrderAreaAndNetChart); under [OfficeRules]
// in their own order, each later series over the ones before it.
//
// # Corpus evidence
//
//   - libreoffice/pptx: chart2/tdf127811's two standard area series print
//     the second over the first in PowerPoint.
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/2D_Area-O12-PPT-Charts the
//     same.
func areaOrder(series []*Series, rules Rules) iter.Seq2[int, *Series] {
	if rules == OfficeRules {
		return slices.All(series)
	}
	return slices.Backward(series)
}

// areas draws an area group: each series filled between its line and the
// series under it, or the category axis. A blank point the group does
// not plot as zero ([renderer.blanks]) splits the area into pieces
// closed down to the axis at the points either side of it, or is left
// out of the line when the group spans it; a piece of one point draws
// nothing.
func (rd *renderer) areas(g *Group, x, y *dim) []func() {
	sv := rd.stack(g)
	base := y.sc.clamp(x.crossValue())
	span := rd.blanks(g) == BlanksSpan
	var labels []func()
	for i, s := range areaOrder(g.Series, rd.c.Rules) {
		var top, bottom []typeset.Point
		var pieces [][2]int
		first := -1
		for j := 0; j < sv.n && j < x.n; j++ {
			v, b := sv.hi[i][j], sv.lo[i][j]
			if math.IsNaN(b) {
				b = base
			}
			top = append(top, point(x, y, float64(j), y.sc.clamp(v)))
			bottom = append(bottom, point(x, y, float64(j), y.sc.clamp(b)))
			switch {
			case math.IsNaN(v) && !span && first >= 0:
				pieces = append(pieces, [2]int{first, j})
				first = -1
			case !math.IsNaN(v) && first < 0:
				first = j
			}
		}
		if first >= 0 {
			pieces = append(pieces, [2]int{first, len(top)})
		}
		for _, pc := range pieces {
			var pts, under []typeset.Point
			for j := pc[0]; j < pc[1]; j++ {
				if !math.IsNaN(sv.hi[i][j]) {
					pts = append(pts, top[j])
					under = append(under, bottom[j])
				}
			}
			if len(pts) < 2 {
				continue
			}
			for _, b := range slices.Backward(under) {
				pts = append(pts, b)
			}
			rd.paint(polygon(pts...), rd.fillOf(g, s, -1), rd.borderOf(g, s, -1))
		}
		for j := 0; j < len(top); j++ {
			lb := rd.labelsAt(g, s, j)
			if !lb.Any() || math.IsNaN(sv.raw[i][j]) {
				continue
			}
			raw := sv.raw[i][j]
			p := typeset.Point{X: (top[j].X + bottom[j].X) / 2, Y: (top[j].Y + bottom[j].Y) / 2}
			labels = append(labels, func() {
				lb2 := lb
				lb2.Placement = LabelCenter
				rd.pointLabel(g, s, j, raw, lb2, p, 0)
			})
		}
	}
	return labels
}

// scatter draws a scatter or bubble group: each point at its x and y
// values, joined by the series' line in data order, or as a bubble.
func (rd *renderer) scatter(g *Group, x, y *dim) []func() {
	var labels []func()
	maxSize := 0.0
	if g.Kind == Bubble {
		for _, s := range g.Series {
			sz := rd.data(s.Sizes)
			for j := range min(sz.Len(), MaxPoints) {
				if v, ok := sz.number(j); ok {
					maxSize = math.Max(maxSize, math.Abs(v))
				}
			}
		}
	}
	scaleB := g.BubbleScale
	if !numeric.Positive(scaleB) {
		scaleB = 100
	}
	// The largest bubble's radius is a quarter of the plot area's smaller
	// side (LibreOffice's BubbleChart), its diameter under Office's rules
	// (officeBubbleShare), or what Office's layout of the chart gives it
	// (officeBubbleDiameter).
	share := 0.25
	if rd.office() {
		share = officeBubbleShare / 2
	}
	scaleB = math.Min(scaleB, 300) / 100
	if rd.office() {
		scaleB = officeBubbleScale(scaleB)
	}
	rmax := float64(math.Min(x.inner.Width, y.inner.Height)*share) * scaleB
	if d := rd.officeBubbleDiameter(); d > 0 {
		rmax = d / 2 * scaleB
	}
	blanks := rd.blanks(g)
	for _, s := range g.Series {
		cats, vals, sizes := rd.data(s.Categories), rd.data(s.Values), rd.data(s.Sizes)
		var pts []typeset.Point
		var idx []int
		// breaks are the indexes into pts where a line starts again after
		// a blank point.
		var breaks []int
		for j := range min(vals.Len(), MaxPoints) {
			yv, ok := vals.number(j)
			if !ok {
				switch blanks {
				case BlanksZero:
					yv = 0
				case BlanksGap:
					if len(pts) > 0 && (len(breaks) == 0 || breaks[len(breaks)-1] != len(pts)) {
						breaks = append(breaks, len(pts))
					}
					continue
				case BlanksSpan:
					continue
				}
			}
			xv, ok := xValue(cats, j)
			if !ok {
				continue
			}
			pts = append(pts, typeset.Point{X: x.valuePixel(x.sc.clamp(xv)), Y: y.valuePixel(y.sc.clamp(yv))})
			idx = append(idx, j)
		}
		radii := make([]float64, len(pts))
		if g.Kind == Bubble {
			for k, p := range pts {
				v, ok := sizes.number(idx[k])
				fill := rd.fillOf(g, s, idx[k])
				if ok && v < 0 && g.NegativeBubbles {
					v = -v
					if s.Invert != nil {
						fill = s.Invert
					}
				}
				if !ok || v <= 0 || maxSize <= 0 {
					continue
				}
				r := rmax * math.Sqrt(v/maxSize)
				if g.BubbleWidth {
					r = rmax * v / maxSize
				}
				radii[k] = r
				rd.paint(ellipse(p.X, p.Y, r, r), fill, rd.borderOf(g, s, idx[k]))
			}
		} else {
			if st := rd.borderOf(g, s, -1).compose(); st != nil {
				st.Join = typeset.RoundJoin
				st.Cap = typeset.RoundCap
				from := 0
				for _, to := range append(breaks, len(pts)) {
					if to-from > 1 {
						rd.out = append(rd.out, &typeset.Path{Ops: seriesLine(pts[from:to], s), Stroke: st})
					}
					from = to
				}
			}
			for k, p := range pts {
				rd.marker(rd.markerOf(g, s, idx[k]), p.X, p.Y)
			}
		}
		for k, p := range pts {
			j := idx[k]
			lb := rd.labelsAt(g, s, j)
			if !lb.Any() {
				continue
			}
			v, _ := vals.number(j)
			ms := rd.markerOf(g, s, j).Size
			if g.Kind == Bubble && rd.office() && lb.Placement == LabelAuto {
				// Office sets a bubble's label right of it (officeBubbleLabelGap).
				lb.Placement = LabelRight
				ms = float64(2 * (radii[k] + officeBubbleLabelGap - labelSpacing))
			}
			labels = append(labels, func() { rd.pointLabel(g, s, j, v, lb, p, ms) })
		}
	}
	return labels
}
