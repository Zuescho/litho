package ooxml

import (
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// group reads one chart type element of the plot area, nil for an element
// that is not one.
func (p *chartReader) group(e *Element) *chart.Group {
	g := &chart.Group{XAxis: -1, YAxis: -1, ZAxis: -1, GapWidth: 150, BubbleScale: 100, GapDepth: 150}
	switch e.Local {
	case "barChart", "bar3DChart":
		g.Kind = chart.Bar
		g.Horizontal = childVal(e, "barDir") == "bar"
	case "lineChart", "line3DChart", "stockChart":
		g.Kind = chart.Line
	case "areaChart", "area3DChart":
		g.Kind = chart.Area
	case "pieChart", "pie3DChart", "ofPieChart":
		g.Kind = chart.Pie
		if e.Local == "ofPieChart" {
			g.OfPie = p.ofPie(e)
		}
	case "doughnutChart":
		g.Kind = chart.Doughnut
		// A doughnut without a holeSize element: the schema gives no
		// value (21.2.2.50), Office requires the element ([MS-OI29500]
		// 2.1.1458), and no reference shows one; the hole is half the
		// diameter.
		g.HoleSize = 50
	case "scatterChart":
		g.Kind = chart.Scatter
	case "bubbleChart":
		g.Kind = chart.Bubble
	case "radarChart":
		g.Kind = chart.Radar
		g.Filled = childVal(e, "radarStyle") == "filled"
	case "surfaceChart", "surface3DChart":
		g.Kind = chart.Surface
		g.Rows = true
		g.Wireframe = boolVal(e, "wireframe", false)
		g.Bands = p.bands(e.Child(NSChart, "bandFmts"))
		p.c.Surface = true
	default:
		return nil
	}
	if strings.HasSuffix(e.Local, "3DChart") && g.Kind != chart.Surface {
		g.ThreeD = true
		p.read3D(e, g)
	}
	if e.Local == "surface3DChart" {
		g.ThreeD = true
	}
	if e.Local == "stockChart" {
		g.Stock = true
	}
	switch childVal(e, "grouping") {
	case "stacked":
		g.Grouping = chart.Stacked
	case "percentStacked":
		g.Grouping = chart.PercentStacked
	}
	// An absent c:varyColors varies the points of every kind of group,
	// as the element's val defaults to true (21.2.2.227), outside a file
	// Office 2007 saved (varyColorsDefault).
	g.VaryColors = boolVal(e, "varyColors", varyColorsDefault(p.mso2007))
	if v := percentVal(e, "gapWidth", 150); !math.IsNaN(v) {
		g.GapWidth = v
	}
	if v := percentVal(e, "overlap", 0); !math.IsNaN(v) {
		g.Overlap = v
	}
	if v := percentVal(e, "holeSize", 10); !math.IsNaN(v) {
		g.HoleSize = v
	}
	if v := floatVal(e, "firstSliceAng"); !math.IsNaN(v) {
		g.FirstSliceAngle = v
	}
	if v := percentVal(e, "bubbleScale", 100); !math.IsNaN(v) {
		g.BubbleScale = v
	}
	// ECMA-376 Part 1, 21.2.2.164 sizeRepresents: "w" sizes a bubble's
	// width by its value, the default "area" its area.
	if k := e.Child(NSChart, "sizeRepresents"); k != nil && attrOr(k, "val") == "w" {
		g.BubbleWidth = true
	}
	g.NegativeBubbles = g.Kind == chart.Bubble && boolVal(e, "showNegBubbles", false)
	var ids []string
	for _, k := range e.Kids() {
		if k.Is(NSChart, "axId") {
			ids = append(ids, attrOr(k, "val"))
		}
	}
	if len(ids) >= 2 {
		if i, ok := p.axes[ids[0]]; ok {
			g.XAxis = i
		}
		if i, ok := p.axes[ids[1]]; ok {
			g.YAxis = i
		}
	}
	if len(ids) >= 3 && (g.ThreeD || g.Kind == chart.Surface) {
		if i, ok := p.axes[ids[2]]; ok {
			g.ZAxis = i
		}
	}
	if g.Kind == chart.Bar && g.Horizontal {
		// A horizontal bar group draws its category axis on the left.
		if a := p.c.Axes; g.XAxis >= 0 && g.XAxis < len(a) && a[g.XAxis].Position == chart.AxisBottom {
			a[g.XAxis].Position = chart.AxisLeft
		}
	}
	g.Labels = p.labels(e.Child(NSChart, "dLbls"), chart.Labels{})
	if g.Kind == chart.Line {
		p.stockLines(e, g)
		if dl := e.Child(NSChart, "dropLines"); dl != nil && !g.ThreeD {
			g.DropLines = p.lineOf(dl.Child(NSChart, "spPr"), &chart.Stroke{Color: typeset.Black, Width: dropLineWidth})
		}
	}
	scatterLines := true
	if g.Kind == chart.Scatter {
		switch childVal(e, "scatterStyle") {
		case "marker", "none":
			scatterLines = childVal(e, "scatterStyle") == "none"
		}
	}
	lineMarkers := boolVal(e, "marker", true)
	var idx []int
	for _, se := range e.Kids() {
		if !se.Is(NSChart, "ser") {
			continue
		}
		if len(g.Series) >= chart.MaxSeries {
			p.warn(warn.LimitReached, warn.Omitted, "series past the chart's limit are not drawn")
			break
		}
		s := p.series(se, g, scatterLines, lineMarkers)
		s.Shape = barShape(childVal(se, "shape"), g.Shape)
		g.Series = append(g.Series, s)
		i, ok := Int(childVal(se, "idx"))
		if !ok {
			i = s.Index
		}
		idx = append(idx, max(0, min(i, chart.MaxSeries*8)))
	}
	// The series draw in their c:order, and take their automatic colour
	// and marker from their c:idx (oox's SeriesConverter formats a series
	// by its mnIndex, the idx).
	sortSeries(g.Series, idx)
	return g
}

// read3D reads what a three-dimensional chart group adds to its kind: a
// bar group's solid, the gap between its rows, and whether its series
// stand one behind the other (ECMA-376 Part 1, 21.2.2.15 bar3DChart,
// 21.2.2.95 line3DChart, 21.2.2.4 area3DChart: the standard grouping
// puts each series in a row of its own).
func (p *chartReader) read3D(e *Element, g *chart.Group) {
	g.Rows = childVal(e, "grouping") == "standard" && g.Kind != chart.Pie
	if v := percentVal(e, "gapDepth", 150); !math.IsNaN(v) {
		g.GapDepth = math.Max(0, math.Min(v, 500))
	}
	if g.Kind != chart.Bar {
		return
	}
	g.Shape = barShape(childVal(e, "shape"), chart.ShapeBox)
}

// barShape returns the solid an ST_Shape value names (ECMA-376 Part 1,
// 21.2.3.37), def for none or an unknown one. 21.2.2.162 shape is CT_Shape
// on a bar group and on each of its series: a series that states one
// draws its bars in it, the others in the group's.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/BusinessPerformancetest21_with_content_TP10209823.xltx
//     prints its Customer Service and More Work charts, whose groups
//     state a pyramid and a cone and whose one series states a box, in
//     boxes.
func barShape(v string, def chart.BarShape) chart.BarShape {
	switch v {
	case "box":
		return chart.ShapeBox
	case "cylinder":
		return chart.ShapeCylinder
	case "cone":
		return chart.ShapeCone
	case "coneToMax":
		return chart.ShapeConeToMax
	case "pyramid":
		return chart.ShapePyramid
	case "pyramidToMax":
		return chart.ShapePyramidToMax
	}
	return def
}

// maxTrendlines caps the trendlines of one series. Anti-DoS guard, not
// spec-mandated: Office offers a few a series.
const maxTrendlines = 16

// maxErrorBars caps the error bars of one series. Anti-DoS guard, not
// spec-mandated: a series has at most one set in each direction.
const maxErrorBars = 16

// trendline reads a c:trendline (ECMA-376 Part 1, 21.2.2.211), false for
// an unknown type: its curve, and its equation and R² label (21.2.2.49
// dispEq, 21.2.2.48 dispRSqr, 21.2.2.212 trendlineLbl), which a moving
// average does not write.
func (p *chartReader) trendline(e *Element) (chart.Trendline, bool) {
	var t chart.Trendline
	switch childVal(e, "trendlineType") {
	case "linear", "":
		t.Kind = chart.TrendLinear
	case "exp":
		t.Kind = chart.TrendExponential
	case "log":
		t.Kind = chart.TrendLogarithmic
	case "poly":
		t.Kind = chart.TrendPolynomial
	case "power":
		t.Kind = chart.TrendPower
	case "movingAvg":
		t.Kind = chart.TrendMovingAverage
	default:
		return t, false
	}
	// 21.2.2.130 order defaults to 2, 21.2.2.136 period to 2.
	t.Order, t.Period = 2, 2
	if v, ok := Int(childVal(e, "order")); ok && v >= 2 && v <= 6 {
		t.Order = v
	}
	if v, ok := Int(childVal(e, "period")); ok && v >= 2 && v <= chart.MaxPoints {
		t.Period = v
	}
	if v := floatVal(e, "forward"); v > 0 {
		t.Forward = v
	}
	if v := floatVal(e, "backward"); v > 0 {
		t.Backward = v
	}
	if v := floatVal(e, "intercept"); !math.IsNaN(v) {
		t.Intercept, t.HasIntercept = v, true
	}
	t.Name = textOf(e.Child(NSChart, "name"))
	if ln := e.Child(NSChart, "spPr").Child(NSA, "ln"); ln != nil {
		t.Line = p.seriesLine(ln, nil)
	}
	if t.Kind != chart.TrendMovingAverage {
		t.Equation, t.RSquared = boolVal(e, "dispEq", false), boolVal(e, "dispRSqr", false)
	}
	t.Label.Style = p.textStyle(textProps{}, 10, false, 1)
	if lbl := e.Child(NSChart, "trendlineLbl"); lbl != nil {
		if tp := lbl.Child(NSChart, "txPr"); tp != nil {
			t.Label.Style = p.textStyle(p.textProps(tp), 10, false, 1)
		}
		t.Label.Format = attrOr(lbl.Child(NSChart, "numFmt"), "formatCode")
		t.Label.Layout = labelLayout(lbl)
	}
	return t, true
}

// errorBars reads a c:errBars (ECMA-376 Part 1, 21.2.2.55) of a series of
// group g, false for an unknown value type: a bar chart's bars run along
// its values whatever c:errDir says, as oox's ErrorBarConverter reads
// them.
func (p *chartReader) errorBars(e *Element, g *chart.Group) (chart.ErrorBars, bool) {
	b := chart.ErrorBars{X: childVal(e, "errDir") == "x" && (g.Kind == chart.Scatter || g.Kind == chart.Bubble)}
	val := floatVal(e, "val")
	if math.IsNaN(val) {
		val = 0
	}
	switch childVal(e, "errValType") {
	case "fixedVal", "":
		b.Kind, b.Plus, b.Minus = chart.ErrorFixed, val, val
	case "percentage":
		b.Kind, b.Plus = chart.ErrorPercent, val
	case "stdDev":
		b.Kind, b.Plus = chart.ErrorStdDev, val
	case "stdErr":
		b.Kind, b.Plus = chart.ErrorStdErr, 1
	case "cust":
		b.Kind = chart.ErrorCustom
		b.PlusData, b.MinusData = readData(e.Child(NSChart, "plus")), readData(e.Child(NSChart, "minus"))
	default:
		return b, false
	}
	switch childVal(e, "errBarType") {
	case "plus":
		b.Up = true
	case "minus":
		b.Down = true
	default:
		b.Up, b.Down = true, true
	}
	b.NoCap = boolVal(e, "noEndCap", false)
	b.Line = p.lineOf(e.Child(NSChart, "spPr"), p.autoLine())
	return b, true
}

// sortSeries orders series by their c:order, which their Index holds,
// stable (ECMA-376 Part 1, 21.2.2.128 order), then gives each its c:idx,
// idx in the series' file order, as Index (21.2.2.84 idx).
func sortSeries(ss []*chart.Series, idx []int) {
	of := make(map[*chart.Series]int, len(ss))
	for i, s := range ss {
		if i < len(idx) {
			of[s] = idx[i]
		}
	}
	for i := 1; i < len(ss); i++ {
		for j := i; j > 0 && ss[j].Index < ss[j-1].Index; j-- {
			ss[j], ss[j-1] = ss[j-1], ss[j]
		}
	}
	for _, s := range ss {
		if v, ok := of[s]; ok {
			s.Index = v
		}
	}
}

// filled reports a kind whose series are areas rather than lines.
func filled(g *chart.Group) bool {
	return g.Kind == chart.Bar || g.Kind == chart.Area || g.Kind == chart.Pie || g.Kind == chart.Doughnut || g.Kind == chart.Bubble || g.Kind == chart.Surface || g.Kind == chart.Radar && g.Filled
}

// maxBands caps the band formats of a surface group. Anti-DoS guard, not
// spec-mandated: a surface's bands are the major intervals of its value
// axis, which Office keeps to a few dozen.
const maxBands = 256

// bands reads a surface group's band formats (ECMA-376 Part 1, 21.2.2.14
// bandFmts): each c:bandFmt's frame at its c:idx, the bands it skips
// automatic.
func (p *chartReader) bands(e *Element) []chart.Frame {
	var out []chart.Frame
	for _, b := range e.Kids() {
		if !b.Is(NSChart, "bandFmt") {
			continue
		}
		i, ok := Int(childVal(b, "idx"))
		if !ok || i < 0 || i >= maxBands {
			continue
		}
		for len(out) <= i {
			out = append(out, chart.Frame{})
		}
		out[i] = p.frame(b.Child(NSChart, "spPr"), chart.Frame{})
	}
	return out
}

// series reads one c:ser (ECMA-376 Part 1, 21.2.2.167 and its kind's
// variants).
func (p *chartReader) series(e *Element, g *chart.Group, scatterLines, lineMarkers bool) *chart.Series {
	s := &chart.Series{}
	idx, hasIdx := Int(childVal(e, "idx"))
	order, ok := Int(childVal(e, "order"))
	if !ok {
		order = idx
	}
	s.Index = max(0, min(order, chart.MaxSeries*8))
	markerKey := s.Index
	if hasIdx {
		markerKey = max(0, idx)
	}
	s.Name = richText(e.Child(NSChart, "tx"))
	s.NameRef = textOf(e.Child(NSChart, "tx").Child(NSChart, "strRef").Child(NSChart, "f"))
	switch g.Kind {
	case chart.Scatter, chart.Bubble:
		s.Categories = p.data(e.Child(NSChart, "xVal"), "x values")
		s.Values = p.data(e.Child(NSChart, "yVal"), "y values")
		s.Sizes = p.data(e.Child(NSChart, "bubbleSize"), "bubble sizes")
	case chart.Bar, chart.Line, chart.Area, chart.Pie, chart.Doughnut, chart.Radar, chart.Unsupported, chart.Waterfall, chart.BoxWhisker, chart.Funnel, chart.Treemap, chart.Sunburst, chart.Surface:
		s.Categories = p.data(e.Child(NSChart, "cat"), "categories")
		s.Values = p.data(e.Child(NSChart, "val"), "values")
	}
	spPr := e.Child(NSChart, "spPr")
	if filled(g) {
		f := p.frame(spPr, chart.Frame{})
		s.Fill, s.Border = f.Fill, f.Border
		if s.Border == nil {
			s.Border = p.autoSeriesBorder()
		}
		if s.Border != nil && s.Border.None {
			s.Border = nil
		}
	} else {
		width := p.thinLine() * float64(seriesLineScale(p.style)) / 100
		s.Border = p.seriesLine(spPr.Child(NSA, "ln"), &chart.Stroke{Color: p.c.Palette[0], Width: width})
		if spPr.Child(NSA, "ln").Child(NSA, "solidFill") == nil && !s.Border.None {
			// The automatic colour, from the palette once every series is
			// known.
			p.autoLines = append(p.autoLines, s)
		}
		if g.Kind == chart.Scatter && !scatterLines && spPr.Child(NSA, "ln") == nil {
			s.Border = &chart.Stroke{None: true}
		}
		if f, ok := p.fill(spPr); ok && g.Kind == chart.Radar {
			s.Fill = f
		}
	}
	autoSize := officeMarkerSize(p.thinLine() * float64(seriesLineScale(p.style)) / 100)
	if w, ok := EMU(attrOr(spPr.Child(NSA, "ln"), "w")); ok && w >= 0 {
		autoSize = officeMarkerSize(w)
	}
	if g.Kind == chart.Line || g.Kind == chart.Scatter || g.Kind == chart.Radar {
		s.Marker = p.marker(e.Child(NSChart, "marker"), lineMarkers, autoSize, s)
		if s.Marker.Symbol == chart.MarkerAuto {
			s.Marker.Symbol = officeAutoSymbol(markerKey)
		}
	}
	if g.Kind == chart.Bar && boolVal(e, "invertIfNegative", unstatedInvert) {
		s.Invert = p.invertFill(e)
	}
	if g.Kind == chart.Bubble && g.NegativeBubbles {
		// Office fills a bubble of negative size white whether or not the
		// series inverts its negative points.
		//
		// litho/pptx: chart-scatter-bubble's bubble of -8, whose series
		// states invertIfNegative 0, prints white in PowerPoint.
		s.Invert = p.invertFill(e)
	}
	s.Smooth = boolVal(e, "smooth", g.Kind == chart.Line && !p.mso2007)
	if v := floatVal(e, "explosion"); v > 0 {
		s.Explosion = v
	}
	s.Labels = p.labels(e.Child(NSChart, "dLbls"), g.Labels)
	for _, dp := range e.Kids() {
		if dp.Is(NSChart, "dPt") && len(s.Points) < chart.MaxPoints {
			pt := p.dataPoint(dp, g, autoSize, s)
			if pt.HasMarker && pt.Marker.Symbol == chart.MarkerAuto {
				pt.Marker.Symbol = officeAutoSymbol(markerKey)
			}
			if filled(g) && spPr != nil && dp.Child(NSChart, "spPr") == nil {
				// A point without its own shape properties takes the
				// series' over the varied colour (oox's DataPointConverter).
				pt.Fill, pt.Border = s.Fill, s.Border
			}
			s.Points = append(s.Points, pt)
		}
	}
	p.pointLabels(e.Child(NSChart, "dLbls"), s)
	for _, tl := range e.Kids() {
		if tl.Is(NSChart, "trendline") && len(s.Trendlines) < maxTrendlines {
			if t, ok := p.trendline(tl); ok {
				s.Trendlines = append(s.Trendlines, t)
			}
		}
	}
	for _, eb := range e.Kids() {
		if eb.Is(NSChart, "errBars") && len(s.ErrorBars) < maxErrorBars {
			if b, ok := p.errorBars(eb, g); ok {
				s.ErrorBars = append(s.ErrorBars, b)
			}
		}
	}
	return s
}

// seriesLineScale returns the width of a line series in percent of the
// theme's thinnest line for a chart style (oox's spLinearSeriesLines).
func seriesLineScale(style int) int {
	switch {
	case style <= 8:
		return 300
	case style <= 24, style >= 33:
		return 500
	}
	return 700
}

// marker reads a c:marker of series s (ECMA-376 Part 1, 21.2.2.106), the
// symbols mapped by [markerSymbol]; a line series without one shows the
// automatic symbol when its group shows markers. A marker that states no
// c:size takes autoSize. Its outline is Office's where the file states
// none (officeMarkerLine).
func (p *chartReader) marker(e *Element, show bool, autoSize float64, s *chart.Series) chart.Marker {
	m := chart.Marker{Symbol: chart.MarkerAuto, Size: autoSize}
	if !show {
		m.Symbol = chart.MarkerNone
	}
	if e == nil {
		m.Border = &chart.Stroke{Width: p.thinLine()}
		p.autoMarks = append(p.autoMarks, autoMark{stroke: m.Border, series: s, line: true})
		return m
	}
	if sym, ok := markerSymbol(childVal(e, "symbol")); ok {
		m.Symbol = sym
	}
	if v, ok := Int(childVal(e, "size")); ok && v >= 2 && v <= 72 {
		m.Size = float64(v)
	}
	sp := e.Child(NSChart, "spPr")
	if f, ok := p.fill(sp); ok {
		m.Fill = f
	}
	ln := sp.Child(NSA, "ln")
	m.Border = p.stroke(ln, &chart.Stroke{Width: officeMarkerLine})
	coloured := lineColoured(ln)
	if !coloured && m.Border != nil && !m.Border.None {
		p.autoMarks = append(p.autoMarks, autoMark{stroke: m.Border, series: s})
	}
	if m.Fill != nil && m.Fill.None {
		m.Fill = nil
		if coloured && m.Border != nil && !m.Border.None {
			m.Fill = &chart.Paint{Color: m.Border.Color}
		}
	}
	return m
}

// officeMarkerLine is the width, in points, of the outline Office draws
// around a marker whose c:marker states no line width, in the series'
// automatic colour when it states no line colour either. A series without
// c:marker outlines its automatic markers in its line's colour, as wide
// as the theme's thinnest line (thinLine).
//
// # Corpus evidence
//
//   - litho/docx: charts-line-area's circles, squares and triangles of 7 pt
//     and charts-scatter-bubble-radar's of 6 pt, each c:marker filled and
//     without a:ln, print a 0.5 pt outline in their colour, in the plot
//     and the legend; charts-stock-combo's and charts-trendlines-errorbars'
//     markers without c:spPr (circle 7, diamond 8) the same.
//   - litho/xlsx: real_financial_statement's and charts_combo_secondary's
//     c00000 circles, c:spPr filled and without a:ln, print a5a5a5 and
//     ed7d31 outlines, the automatic colours of series idx 2 and 1, 0.5 pt
//     before the page's scale; libreoffice/xlsx: chart2/deleted_data_labels.xlsx's
//     004586 and ff420e markers print 4472c4 and ed7d31 outlines, 0.5 pt.
//   - libreoffice/pptx: chart2/tdf137691_dataTable.pptx's markers, whose
//     a:ln states a colour and no width, print 0.5 pt outlines.
//   - libreoffice/xlsx: chart2/dispBlanksAs_2007.xlsx and
//     axis_title_default_rotation.xlsx, series without c:marker or
//     c:spPr: 0.75 pt outlines in the lines' colour. poi/pptx:
//     slideshow/scatter-chart.pptx the same, its line not drawn;
//     libreoffice/pptx: chart2/tdf105517.pptx 0.79 pt. Excel's charts of
//     seven and twelve such series (auto_marker_excel10,
//     VendorScorecardReport_TP10194032.xltx), whose automatic lines are
//     1.5 pt, outline them 0.5 pt.
const officeMarkerLine = 0.5

// autoMark is a marker outline whose colour is automatic: the series'
// line colour when line is set, else its automatic colour.
type autoMark struct {
	stroke *chart.Stroke
	series *chart.Series
	line   bool
}

// lineColoured reports an a:ln that states its colour or no line.
func lineColoured(ln *Element) bool {
	for _, e := range ln.Kids() {
		if e.Space == NSA && (e.Local == "noFill" || e.Local == "solidFill" || e.Local == "gradFill") {
			return true
		}
	}
	return false
}

// dataPoint reads a c:dPt of series s, its marker sized autoSize unless
// it states a size.
func (p *chartReader) dataPoint(e *Element, g *chart.Group, autoSize float64, s *chart.Series) chart.Point {
	var pt chart.Point
	if v, ok := Int(childVal(e, "idx")); ok && v >= 0 {
		pt.Index = v
	}
	sp := e.Child(NSChart, "spPr")
	if filled(g) {
		f := p.frame(sp, chart.Frame{})
		pt.Fill, pt.Border = f.Fill, f.Border
	} else if ln := sp.Child(NSA, "ln"); ln != nil {
		pt.Border = p.stroke(ln, nil)
	}
	if m := e.Child(NSChart, "marker"); m != nil {
		pt.Marker, pt.HasMarker = p.marker(m, true, autoSize, s), true
	}
	if v := floatVal(e, "explosion"); !math.IsNaN(v) {
		pt.Explosion, pt.HasExplosion = math.Max(0, v), true
	}
	return pt
}

// labels reads a c:dLbls over the inherited labels (ECMA-376 Part 1,
// 21.2.2.49): a flag the element leaves out keeps the inherited value.
func (p *chartReader) labels(e *Element, inherit chart.Labels) chart.Labels {
	l := inherit
	if e == nil {
		return l
	}
	if boolVal(e, "delete", false) {
		return chart.Labels{Deleted: true}
	}
	l.Deleted = false
	p.labelFlags(e, &l)
	if e.Child(NSChart, "showLeaderLines") != nil {
		l.Leaders = boolVal(e, "showLeaderLines", false)
	}
	p.pointLeaders(e, &l)
	if l.Style.Size == 0 {
		l.Style = p.textStyle(textProps{}, 10, false, 1)
	}
	if tp := e.Child(NSChart, "txPr"); tp != nil {
		l.Style = p.textStyle(p.textProps(tp), 10, false, 1)
	}
	if sp := e.Child(NSChart, "spPr"); sp != nil {
		l.Frame = p.frame(sp, chart.Frame{})
	}
	return l
}

// pointLeaders reads into l the leader lines a c:dLbls states in its
// extension list for a chart other than a pie (MS-ODRAWXML,
// c15:showLeaderLines and c15:leaderLines): whether they show, their line
// and an arrow head at the point (ECMA-376 Part 1, 20.1.2.2.15 headEnd).
func (p *chartReader) pointLeaders(e *Element, l *chart.Labels) {
	for _, ext := range e.Child(NSChart, "extLst").Kids() {
		for _, k := range ext.Kids() {
			switch k.Local {
			case "showLeaderLines":
				v := attrOr(k, "val")
				l.PointLeaders = v == "1" || v == "true"
			case "leaderLines":
				sp := k.Child(NSChart, "spPr")
				l.LeaderLine = p.lineOf(sp, nil)
				if t := attrOr(sp.Child(NSA, "ln").Child(NSA, "headEnd"), "type"); t != "" && t != "none" {
					l.LeaderArrow = true
				}
			}
		}
	}
}

// labelFlags reads the label parts, position, separator and number format
// of a c:dLbls or c:dLbl into l.
func (p *chartReader) labelFlags(e *Element, l *chart.Labels) {
	flag := func(name string, dst *bool) {
		if e.Child(NSChart, name) != nil {
			*dst = boolVal(e, name, false)
		}
	}
	flag("showVal", &l.ShowValue)
	flag("showCatName", &l.ShowCategory)
	flag("showSerName", &l.ShowSeries)
	flag("showPercent", &l.ShowPercent)
	flag("showBubbleSize", &l.ShowSize)
	flag("showLegendKey", &l.ShowKey)
	if sep := e.Child(NSChart, "separator"); sep != nil {
		l.Separator = sep.Text
	}
	if nf := e.Child(NSChart, "numFmt"); nf != nil {
		l.Format = attrOr(nf, "formatCode")
	}
	switch childVal(e, "dLblPos") {
	case "bestFit":
		l.Placement = chart.LabelBestFit
	case "b":
		l.Placement = chart.LabelBelow
	case "ctr":
		l.Placement = chart.LabelCenter
	case "inBase":
		l.Placement = chart.LabelInsideBase
	case "inEnd":
		l.Placement = chart.LabelInsideEnd
	case "l":
		l.Placement = chart.LabelLeft
	case "outEnd":
		l.Placement = chart.LabelOutsideEnd
	case "r":
		l.Placement = chart.LabelRight
	case "t":
		l.Placement = chart.LabelAbove
	}
}

// pointLabels reads the c:dLbl elements of a series' c:dLbls into point
// overrides.
func (p *chartReader) pointLabels(e *Element, s *chart.Series) {
	for _, d := range e.Kids() {
		if !d.Is(NSChart, "dLbl") {
			continue
		}
		idx, ok := Int(childVal(d, "idx"))
		if !ok || idx < 0 {
			continue
		}
		l := s.Labels
		if boolVal(d, "delete", false) {
			l = chart.Labels{}
		} else {
			l.Deleted = false
			p.labelFlags(d, &l)
			l.Layout = labelLayout(d)
			l.Width = labelWidth(d)
			if tp := d.Child(NSChart, "txPr"); tp != nil {
				l.Style = p.textStyle(p.textProps(tp), 10, false, 1)
			}
			if rich := d.Child(NSChart, "tx").Child(NSChart, "rich"); rich != nil {
				l.Custom = labelFields(rich, d)
				l.Style = p.textStyle(p.textProps(rich), l.Style.Size, l.Style.Bold, 1)
			}
		}
		pt := s.Points
		found := false
		for i := range pt {
			if pt[i].Index == idx {
				pt[i].Labels, pt[i].HasLabels, found = l, true, true
			}
		}
		if !found && len(s.Points) < chart.MaxPoints {
			s.Points = append(s.Points, chart.Point{Index: idx, Labels: l, HasLabels: true})
		}
	}
}

// labelLayout reads the c:layout of a c:dLbl (ECMA-376 Part 1, 21.2.2.88
// and 21.2.2.95 manualLayout), nil when automatic: x and y in the mode
// xMode and yMode name, factor by default (21.2.2.208, 21.2.2.217). A
// value past maxLabelShift chart sizes from where it counts is held there.
func labelLayout(e *Element) *chart.LabelLayout {
	ml := e.Child(NSChart, "layout").Child(NSChart, "manualLayout")
	if ml == nil {
		return nil
	}
	l := &chart.LabelLayout{EdgeX: childVal(ml, "xMode") == "edge", EdgeY: childVal(ml, "yMode") == "edge"}
	read := func(local string) float64 {
		v := floatVal(ml, local)
		if math.IsNaN(v) {
			return 0
		}
		return math.Max(-maxLabelShift, math.Min(v, maxLabelShift))
	}
	l.X, l.Y = read("x"), read("y")
	if l.X == 0 && l.Y == 0 && !l.EdgeX && !l.EdgeY {
		return nil
	}
	return l
}

// labelWidth returns the width of a data label's box as a share of the
// chart's width, from the c15:layout in the label's extension list
// (MS-ODRAWXML, c15), 0 when it states none. The share is kept to
// (0, 1]: a box wider than the chart wraps nothing more.
func labelWidth(dLbl *Element) float64 {
	for _, ext := range dLbl.Child(NSChart, "extLst").Kids() {
		for _, k := range ext.Kids() {
			if k.Local != "layout" {
				continue
			}
			if v := floatVal(k.Child(NSChart, "manualLayout"), "w"); v > 0 && !math.IsNaN(v) {
				return math.Min(v, 1)
			}
		}
	}
	return 0
}

// maxLabelShift bounds a data label's manual place, in chart sizes from
// the chart's corner or the label's automatic place. Not spec-mandated
// (21.2.2.95 leaves x and y unbounded): it keeps a hostile value finite
// while a label may still stand outside the chart.
const maxLabelShift = 2

// data reads a data source element (c:cat, c:val, c:xVal, c:yVal,
// c:bubbleSize; ECMA-376 Part 1, 21.2.2.24 and 21.2.2.224): its reference
// and its cache, or its literal values.
func (p *chartReader) data(e *Element, what string) chart.Data {
	if e == nil {
		return chart.Data{}
	}
	d := readData(e)
	if !d.Cached && d.Ref != "" {
		p.warn(warn.ChartNoCache, warn.Omitted, "a series' "+what+" have no cached values in the file and are drawn empty")
	}
	return d
}

// readData reads the reference and cache of a data source element.
func readData(e *Element) chart.Data {
	var d chart.Data
	for _, src := range e.Kids() {
		if src.Space != NSChart {
			continue
		}
		var cache *Element
		switch src.Local {
		case "numRef", "strRef":
			d.Ref = textOf(src.Child(NSChart, "f"))
			cache = src.Child(NSChart, "numCache")
			if cache == nil {
				cache = src.Child(NSChart, "strCache")
			}
		case "multiLvlStrRef":
			d.Ref = textOf(src.Child(NSChart, "f"))
			if mc := src.Child(NSChart, "multiLvlStrCache"); mc != nil {
				// The innermost level labels the categories.
				if lvl := mc.Child(NSChart, "lvl"); lvl != nil {
					cache = &Element{Space: NSChart, Local: "strCache", Children: append([]*Element{mc.Child(NSChart, "ptCount")}, lvl.Children...)}
				}
			}
		case "numLit", "strLit":
			cache = src
		}
		if cache != nil {
			d.Cached = true
			d.Values, d.Format = readCache(cache)
		}
		break
	}
	return d
}

// readCache reads a c:numCache, c:strCache or literal: c:ptCount points,
// each c:pt at its c:idx, missing ones empty.
func readCache(cache *Element) ([]chart.Value, string) {
	numeric := cache.Local == "numCache" || cache.Local == "numLit"
	format := textOf(cache.Child(NSChart, "formatCode"))
	n, ok := Int(childVal(cache, "ptCount"))
	if !ok || n < 0 {
		n = 0
	}
	for _, pt := range cache.Kids() {
		if pt != nil && pt.Is(NSChart, "pt") {
			if i, ok := Int(attrOr(pt, "idx")); ok && i >= n && i < chart.MaxPoints {
				n = i + 1
			}
		}
	}
	n = min(n, chart.MaxPoints)
	vals := make([]chart.Value, n)
	next := 0
	for _, pt := range cache.Kids() {
		if pt == nil || !pt.Is(NSChart, "pt") {
			continue
		}
		i, ok := Int(attrOr(pt, "idx"))
		if !ok {
			i = next
		}
		next = i + 1
		if i < 0 || i >= n {
			continue
		}
		text := textOf(pt.Child(NSChart, "v"))
		if numeric {
			if v := parseFloat(text); !math.IsNaN(v) {
				vals[i] = chart.Value{Kind: chart.Number, Number: v, Text: text}
				continue
			}
		}
		vals[i] = chart.Str(text)
	}
	return vals, format
}

// autoSeriesBorder returns the automatic outline of a filled series for
// the chart's style (oox's spFilledSeriesLines): the light colour for
// styles 9 to 16, the dark colour shaded to half for 33, none otherwise.
func (p *chartReader) autoSeriesBorder() *chart.Stroke {
	switch {
	case p.style >= 9 && p.style <= 16:
		c, _ := p.theme.Color("lt1")
		return &chart.Stroke{Color: toTypeset(c), Width: themeLineWidth}
	case p.style == 33:
		c, _ := p.theme.Color("dk1")
		return &chart.Stroke{Color: toTypeset(shadeColor(c, 0.5)), Width: themeLineWidth}
	}
	return nil
}

// maxLabelFields caps the pieces of one data label's own text. Anti-DoS
// guard, not spec-mandated: a label is a few runs and fields.
const maxLabelFields = 256

// labelFields reads a data label's own text, a c:rich (ECMA-376 Part 1,
// 21.2.2.156): its runs as text, its fields (a:fld, 21.1.2.2.4) by type,
// a line break between paragraphs and at a:br. A CELLREF or CELLRANGE
// field shows its cell's cached text from the label's c15:dlblFieldTable,
// else the field's own text.
func labelFields(rich, dLbl *Element) []chart.LabelField {
	cells := map[string]string{}
	for _, ext := range dLbl.Child(NSChart, "extLst").Kids() {
		for _, tbl := range ext.Kids() {
			if tbl.Local != "dlblFieldTable" {
				continue
			}
			for _, ent := range tbl.Kids() {
				id, val := "", ""
				for _, k := range ent.Kids() {
					switch k.Local {
					case "txfldGUID":
						id = strings.TrimSpace(k.Text)
					case "dlblFieldTableCache":
						if d, _ := readCache(k); len(d) > 0 {
							val = d[0].Text
						}
					}
				}
				if id != "" {
					cells[id] = val
				}
			}
		}
	}
	var out []chart.LabelField
	add := func(f chart.LabelField) {
		if len(out) < maxLabelFields {
			out = append(out, f)
		}
	}
	first := true
	for _, para := range rich.Kids() {
		if !para.Is(NSA, "p") {
			continue
		}
		if !first {
			add(chart.LabelField{Kind: chart.FieldBreak})
		}
		first = false
		for _, r := range para.Kids() {
			switch {
			case r.Is(NSA, "r"):
				add(chart.LabelField{Text: textOf(r.Child(NSA, "t"))})
			case r.Is(NSA, "br"):
				add(chart.LabelField{Kind: chart.FieldBreak})
			case r.Is(NSA, "fld"):
				f := chart.LabelField{Text: textOf(r.Child(NSA, "t"))}
				switch attrOr(r, "type") {
				case "VALUE", "Y_VALUE":
					f.Kind = chart.FieldValue
				case "CATEGORYNAME", "X_VALUE":
					f.Kind = chart.FieldCategory
				case "SERIESNAME":
					f.Kind = chart.FieldSeries
				case "PERCENTAGE":
					f.Kind = chart.FieldPercent
				case "CELLREF", "CELLRANGE":
					if v, ok := cells[attrOr(r, "id")]; ok {
						f.Text = v
					}
				}
				add(f)
			}
		}
	}
	return out
}

// markerSymbol maps an ST_MarkerStyle name (ECMA-376 Part 1, 21.2.3.27;
// MS-ODRAWXML, 2.8.4.4 ST_MarkerStyle) to its symbol, and false for a
// name it does not know: the x, star, plus, dot and dash to Office's own
// shapes, the others as LibreOffice maps them.
func markerSymbol(name string) (chart.MarkerSymbol, bool) {
	switch name {
	case "none":
		return chart.MarkerNone, true
	case "square":
		return chart.MarkerSquare, true
	case "diamond":
		return chart.MarkerDiamond, true
	case "triangle":
		return chart.MarkerArrowUp, true
	case "x":
		return chart.MarkerOfficeX, true
	case "star":
		return chart.MarkerOfficeStar, true
	case "dot":
		return chart.MarkerOfficeDot, true
	case "dash":
		return chart.MarkerOfficeDash, true
	case "circle":
		return chart.MarkerCircle, true
	case "plus":
		return chart.MarkerOfficePlus, true
	case "auto":
		return chart.MarkerAuto, true
	}
	return chart.MarkerAuto, false
}

// officeMarkerSize returns the size, in points, Office gives a marker
// whose c:marker states no c:size, for a series line width points wide
// (its stated a:ln w, drawn or not, else the chart style's): twice the
// width and 2.5 points, within ST_MarkerSize's 2 to 72 (ECMA-376 Part 1,
// 21.2.3.28). The rule is fitted on lines of 2.25 to 8 points.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: axis_title_default_rotation and dispBlanksAs_2007,
//     automatic 2.25 pt lines: markers 6.96 pt (7 on Excel's 0.24 pt grid).
//   - poi/pptx: slideshow/scatter-chart.pptx, a 2.25 pt line not drawn:
//     7.2 pt (PowerPoint's 0.72 pt grid). libreoffice/pptx:
//     chart2/tdf105517.pptx, 6 pt line: 14.4 pt; tdf137691_dataTable.pptx,
//     8 pt line: 18.72 pt.
//   - libreoffice/xlsx: auto_marker_excel10 (twelve series) and
//     openxmlsdk/xlsx VendorScorecardReport_TP10194032.xltx (seven): Excel
//     draws their automatic lines 1.5 pt wide and the markers 6 pt, half a
//     point over the rule; litho draws those lines 2.25 pt wide.
//   - Explicit sizes print as stated in every application: litho/docx
//     circles of 6 and 7 at 6 and 7 pt, libreoffice/xlsx circles of 5 at
//     5.04 pt.
func officeMarkerSize(width float64) float64 {
	return max(2, min(72, float64(2*width)+2.5))
}

// officeAutoSymbols is the sequence of symbols Office gives series whose
// marker is automatic (ECMA-376 Part 1, 21.2.3.27 ST_MarkerStyle auto),
// one a series by its c:idx, then again from the first.
var officeAutoSymbols = [...]string{"diamond", "square", "triangle", "x", "star", "circle", "plus", "dot", "dash"}

// officeAutoSymbol returns the symbol Office draws for an automatic marker
// of the series of index idx (c:idx, not c:order nor the series' place
// among the drawn ones), mapped as [markerSymbol] maps the names.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: auto_marker_excel10's twelve series without
//     c:marker print diamond, square, triangle, x, star, circle, plus, dot
//     (a bar right of the centre), dash, then diamond, square, triangle
//     again, in the legend as in the plot.
//   - libreoffice/xlsx: axis_title_default_rotation's six scatter series
//     over two groups print diamond to circle by c:idx; dispBlanksAs_2007's
//     two print diamond and square.
//   - openxmlsdk/xlsx: VendorScorecardReport_TP10194032.xltx charts 3 to 6
//     print x, star, circle and plus for idx 3 to 6 after three series of
//     c:symbol none; chart 2 adds diamond, square and triangle for idx 0
//     to 2.
//   - libreoffice/pptx: chart2/tdf105517.pptx's series of idx 2 and order 1
//     prints triangles; tdf137691_dataTable.pptx's idx 0, whose c:marker
//     states no symbol, prints diamonds. poi/pptx: slideshow/scatter-chart.pptx
//     prints diamonds for idx 0.
//   - litho/docx, the other Word corpora: no automatic marker.
func officeAutoSymbol(idx int) chart.MarkerSymbol {
	sym, _ := markerSymbol(officeAutoSymbols[max(0, idx)%len(officeAutoSymbols)]) // every name of the sequence maps
	return sym
}

// unstatedInvert is whether a bar series that states no invertIfNegative
// inverts its negative bars: ECMA-376 Part 1, 21.2.2.86 leaves the absent
// element to the application, and Office inverts them.
//
// # Corpus evidence
//
//   - probe, xlsx: ten column charts whose series of -4 to 5 states no
//     invertIfNegative and no fill print their bar of -4 white with a black
//     outline in Excel, the others in the automatic colour.
const unstatedInvert = true

// nsChart14 is the namespace of Office 2010's chart extensions (MS-ODRAWXML,
// 2.3.1 c14).
const nsChart14 = "http://schemas.microsoft.com/office/drawing/2007/8/2/chart"

// invertFill returns the fill of the negative bars of the series e, which
// asks to invert them (ECMA-376 Part 1, 21.2.2.86 invertIfNegative): the
// fill its c14:invertSolidFillFmt extension states (MS-ODRAWXML, 2.3.1.13),
// else white, as Office fills them.
func (p *chartReader) invertFill(e *Element) *chart.Paint {
	for _, ext := range e.Child(NSChart, "extLst").Kids() {
		for _, k := range ext.Kids() {
			if k.Is(nsChart14, "invertSolidFillFmt") {
				if f, ok := p.fill(k.Child(nsChart14, "spPr")); ok && f != nil {
					return f
				}
			}
		}
	}
	return &chart.Paint{Color: typeset.Color{R: 1, G: 1, B: 1, A: 1}}
}

// stockLines reads the high-low lines and up-down bars of the line group
// element e into g (ECMA-376 Part 1, 21.2.2.80 hiLowLines, 21.2.2.218
// upDownBars). Their automatic formats are Office's: the theme's line for
// high-low lines; up bars filled white and down bars black, each outlined
// in black 0.5 pt wide, the width an outline the file states without one
// takes too. A three-dimensional group draws neither.
//
// # Corpus evidence
//
//   - litho/pptx: chart-stock's up-down bars, whose shape properties state
//     fills alone, print outlined in black 0.5 pt in PowerPoint.
//   - litho/xlsx: charts_radar_stock_surface's up bars, whose line states
//     a colour and no width, and its down bars, which state no line, print
//     outlined in black 0.5 pt in Excel.
func (p *chartReader) stockLines(e *Element, g *chart.Group) {
	hl, ud := e.Child(NSChart, "hiLowLines"), e.Child(NSChart, "upDownBars")
	if hl == nil && ud == nil {
		return
	}
	if g.ThreeD {
		p.warn(warn.ContentUnsupported, warn.Omitted, "the high-low lines and up-down bars of a 3-D chart are not drawn")
		return
	}
	if hl != nil {
		g.HighLow = p.lineOf(hl.Child(NSChart, "spPr"), p.autoLine())
	}
	if ud == nil {
		return
	}
	b := &chart.UpDownBars{GapWidth: 150}
	if v := percentVal(ud, "gapWidth", 150); !math.IsNaN(v) {
		b.GapWidth = v
	}
	outline := &chart.Stroke{Color: typeset.Black, Width: upDownOutline}
	b.Up = p.frame(ud.Child(NSChart, "upBars").Child(NSChart, "spPr"), chart.Frame{Fill: &chart.Paint{Color: typeset.Color{R: 1, G: 1, B: 1, A: 1}}, Border: outline})
	b.Down = p.frame(ud.Child(NSChart, "downBars").Child(NSChart, "spPr"), chart.Frame{Fill: &chart.Paint{Color: typeset.Black}, Border: outline})
	g.UpDown = b
}

// dropLineWidth is the width of Office's automatic drop line, in points,
// drawn black (ECMA-376 Part 1, 21.2.2.53 dropLines).
//
// # Corpus evidence
//
//   - litho/docx: charts-line-area.docx, Word: a dropLines element without
//     shape properties prints black lines 0.5 pt wide.
//   - litho/xlsx: charts_labels_trend_errors.xlsx, Excel: black, 0.38 pt
//     on a page printed at 75.6 %, 0.5 pt.
const dropLineWidth = 0.5

// upDownOutline is the width of the automatic outline of Office's up-down
// bars, in points (stockLines).
const upDownOutline = 0.5

// ofPie reads how the ofPieChart element e splits its points and draws
// its second plot (ECMA-376 Part 1, 21.2.2.126 ofPieChart and its ofPieType,
// splitType, splitPos, custSplit, secondPieSize and serLines children).
// An automatic split, or a split without a position, sends the last
// officeOfPieAuto points; an absent size is the schema's 75%.
func (p *chartReader) ofPie(e *Element) *chart.OfPie {
	o := &chart.OfPie{Bar: childVal(e, "ofPieType") == "bar", SecondSize: 75, SplitAt: officeOfPieAuto}
	if v := percentVal(e, "secondPieSize", 75); !math.IsNaN(v) {
		o.SecondSize = math.Max(5, math.Min(v, 200))
	}
	at := floatVal(e, "splitPos")
	switch childVal(e, "splitType") {
	case "val":
		o.Split = chart.SplitValue
	case "percent":
		o.Split = chart.SplitPercent
	case "cust":
		o.Split = chart.SplitCustom
		for _, k := range e.Child(NSChart, "custSplit").Kids() {
			if !k.Is(NSChart, "secondPiePt") || len(o.Custom) >= chart.MaxPoints {
				continue
			}
			if i, ok := Int(attrOr(k, "val")); ok && i >= 0 && i < chart.MaxPoints {
				o.Custom = append(o.Custom, i)
			}
		}
	case "pos":
	default:
		// An automatic split keeps the default position.
		at = math.NaN()
	}
	if !math.IsNaN(at) {
		o.SplitAt = at
	}
	if l := e.Child(NSChart, "serLines"); l != nil {
		o.Lines = p.lineOf(l.Child(NSChart, "spPr"), &chart.Stroke{Color: typeset.Black, Width: upDownOutline})
	}
	return o
}

// officeOfPieAuto is how many of the last points Office sends to the second
// plot of a pie of pie or bar of pie that leaves the split automatic.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/barOfPieChart.xlsx states no splitType and
//     no splitPos; Excel draws its last three points of nine in the bar.
const officeOfPieAuto = 3

// varyColorsDefault returns what a chart group without c:varyColors
// reads: true, the element's default (ECMA-376 Part 1, 21.2.2.227), for
// every kind of group, and false in a file Office 2007 saved (oox's
// TypeGroupModel).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/fdo78080.xlsx's single-series columns,
//     without c:varyColors in a file no Office saved: Excel's legend keys
//     the five categories, each with the series' fill.
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/
//     BusinessPerformancetest21_with_content_TP10209823.xltx, an Office
//     2007 file: its single-series bars without the element key the
//     series.
func varyColorsDefault(mso2007 bool) bool {
	return !mso2007
}
