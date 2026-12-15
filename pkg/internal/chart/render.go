package chart

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// The distances of LibreOffice's automatic chart layout, in points
// (chart2's ChartView and VLegend, which count in hundredths of a
// millimetre).
const (
	// mm100 is a hundredth of a millimetre.
	mm100 = 72.0 / 2540
	// layoutDistance is the fraction of the chart's width and height kept
	// clear around the plot area and above a title.
	layoutDistance = 0.02
	// mainTitleExtra is added above the main title: 135.
	mainTitleExtra = 135 * mm100
	// pieDistance replaces layoutDistance around a pie: 350.
	pieDistance = 350 * mm100
	// legendSideMargin and legendTopMargin keep the legend from the
	// chart's edge: 210 and 185.
	legendSideMargin = 210 * mm100
	legendTopMargin  = 185 * mm100
	// minLegendSpacing is the least padding in a legend: 100.
	minLegendSpacing = 100 * mm100
	// tickLength is the length of a tick mark outside the axis: 150.
	tickLength = 150 * mm100
	// minorTickLength is the length of a minor tick mark outside the
	// axis, three quarters of a major one's: 112.5.
	minorTickLength = tickLength * 3 / 4
	// labelSpacing is the gap between an axis and its labels: 100.
	labelSpacing = 100 * mm100
	// xTitleDistance and yTitleDistance are the gaps between the axes and
	// an axis title: 420 below the x axis, 450 left of the y axis.
	xTitleDistance = 420 * mm100
	yTitleDistance = 450 * mm100
	// titleHPad and titleVPad pad a title's text: 0.18 and 0.30 of its font
	// size on each side.
	titleHPad = 0.18
	titleVPad = 0.30
	// lineKeyWidth is the width of a line series' legend key: 800.
	lineKeyWidth = 800 * mm100
)

// Render draws c into r, as LibreOffice draws a chart: the chart area,
// the title and subtitle at the top, the legend at its side, and the plot
// area in the space left, with its axes, gridlines, series and data labels.
// The content is clipped to r; under [OfficeRules], outside a presentation,
// the chart area's border follows it, centred on r's edge and unclipped,
// as Excel and Word stroke it ([renderer.borderOnTop]). Text is shaped
// with fonts and emitted as [typeset.Text] runs, so extraction reads it.
//
// It returns nil for a nil chart, a nil font index, or a rectangle without
// area, and ctx's error stops it early with what it drew so far. The group
// nesting of the result is at most 3. The output depends on c, fonts and r
// alone.
//
// A three-dimensional chart with a view is drawn as a projection (see
// [View3D]); trendline equations are not drawn.
func Render(ctx context.Context, fonts *text.Fonts, c *Chart, r typeset.Rect) []typeset.Fragment {
	return render(ctx, fonts, c, r, nil)
}

// RenderPart draws c into r as [Render] does, for a page that shows only
// the part of r inside shown: a line of text whose box does not reach
// shown is left out, as Microsoft Excel prints a chart that crosses a
// page's edge, writing on each page the text that at least partly shows
// there. What is drawn inside shown does not change.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/external_str_ref.xlsx, chart2/fdo54361.xlsx
//     and chart2/chart-text-can-overlap.xlsx: on each page the chart
//     crosses, Excel writes the title and the labels whose line reaches
//     the page's clip, a cut one whole ("2012" on both pages), and none
//     of the others: page 2 of external_str_ref holds the first line of
//     the title, which ends 4 points inside the clip with its trailing
//     space, and not its second line, nor the axis labels.
//   - probe, xlsx: Calc, printing the same workbooks, writes every text
//     of the chart on every page the chart crosses.
func RenderPart(ctx context.Context, fonts *text.Fonts, c *Chart, r, shown typeset.Rect) []typeset.Fragment {
	return render(ctx, fonts, c, r, &shown)
}

// render draws c into r, writing only the text that reaches shown when
// shown is not nil.
func render(ctx context.Context, fonts *text.Fonts, c *Chart, r typeset.Rect, shown *typeset.Rect) []typeset.Fragment {
	if c == nil || fonts == nil || !numeric.PositiveFinite(r.Width) || !numeric.PositiveFinite(r.Height) {
		return nil
	}
	drawn := &drawCharge{mem: limits.BudgetFrom(ctx)}
	defer drawn.release()
	rd := &renderer{ctx: ctx, fonts: fonts, c: boxed(arranged(binned(live(c)))), page: r, shown: shown, drawn: drawn}
	rd.render(r)
	var border *typeset.Path
	if rd.borderOnTop() {
		border = paintPath(rd.areaPath(r).Ops, nil, rd.c.Area.Border)
	}
	if len(rd.out) == 0 && border == nil {
		return nil
	}
	out := []typeset.Fragment{&typeset.Group{Clip: rectPath(r), Content: rd.out}}
	if border != nil {
		out = append(out, border)
	}
	return out
}

// borderOnTop reports a chart area whose border Excel and Word stroke
// last, over the chart's content and centred on the edge of the chart's
// box, unclipped by it: a chart under [OfficeRules] outside a
// presentation. Other charts stroke it under their content, inside the
// clip of the box.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/56557.xlsx, a chartsheet's empty chart, prints
//     its 0.75-point frame centred on the drawing's 732.92 by 478.96 point
//     box after its fill, clipped by the page alone.
//   - libreoffice/xlsx: chart2/chart-area-style-border.xlsx strokes the
//     chart area's border after the plot, the series and the legend, with
//     no clip around it.
//   - litho/docx: charts-bar-column, Word strokes the frame of the chart
//     last, in a clip wider than the chart's box.
func (rd *renderer) borderOnTop() bool {
	return rd.office() && !rd.c.PowerPoint && rd.c.Area.Border.compose() != nil
}

// render lays the chart out into r and paints it.
func (rd *renderer) render(r typeset.Rect) {
	c := rd.c
	area := c.Area
	if rd.borderOnTop() {
		area.Border = nil
	}
	rd.paint(rd.areaPath(r).Ops, area.Fill, area.Border)
	if rd.ctx.Err() != nil {
		return
	}
	pie := len(c.Groups) > 0 && (c.Groups[0].Kind == Pie || c.Groups[0].Kind == Doughnut)
	if rd.officeLayout() {
		plot := rd.officePlot(r)
		rd.officeRect = plot
		if rd.ctx.Err() != nil || !above(plot.Width, 1) || !above(plot.Height, 1) {
			return
		}
		switch {
		case pie:
			sq := officePie(plot)
			switch {
			case rd.pieView(c.Groups[0]) != nil:
				sq = officePie3DRoom(plot)
			case c.PowerPoint:
				sq = rd.powerPointPie(plot)
			}
			if rd.officeLabelledPie(c.Groups[0]) {
				sq = scaleRect(sq, officeLabelledShare)
			}
			if !rd.ofPieDrawn(plot, sq) {
				rd.pies(sq)
			}
		case hierarchical(c):
			rd.hierarchy(plot)
		default:
			rd.cartesian(plot)
		}
		if c.Notice != nil {
			rd.notice(c.Notice, r)
		}
		return
	}
	rem := r
	if c.FieldButtons != nil {
		rem = fieldBands(r, c.FieldButtons)
	}
	if c.Title != nil {
		rd.title(c.Title, r, &rem, float64(layoutDistance*r.Height)+mainTitleExtra)
	}
	if c.Subtitle != nil {
		rd.title(c.Subtitle, r, &rem, layoutDistance*r.Height)
	}
	if c.Legend != nil {
		rd.legend(r, &rem)
	}
	if rd.ctx.Err() != nil {
		return
	}
	dx, dy := layoutDistance*r.Width, layoutDistance*r.Height
	if pie {
		dx, dy = pieDistance, pieDistance
	}
	plot := typeset.Rect{X: rem.X + dx, Y: rem.Y + dy, Width: rem.Width - 2*dx, Height: rem.Height - 2*dy}
	rd.autoPlot = plot
	if c.PowerPoint && c.PlotLayout != nil && !pie && !hierarchical(c) {
		// PowerPoint counts the axes of a plot area the file places on
		// the one its own automatic layout gives (powerPointFlatLength,
		// powerPointHorizontalIntervals).
		rd.autoPlot = rd.officeAutoPlot(r)
	}
	if l := c.PlotLayout; l != nil && l.Width > 0 && l.Height > 0 {
		// A plot area the file places: its rectangle with the axis labels,
		// or without them, as a pie's always is (oox's PlotAreaConverter,
		// chart2's DiagramPositioning).
		plot = l.rect(r)
		if l.Inner || pie {
			rd.fixed = &plot
		}
	}
	if !above(plot.Width, 1) || !above(plot.Height, 1) {
		rd.fieldButtons(r)
		return
	}
	switch {
	case len(c.Groups) == 0:
	case pie:
		if !rd.ofPieDrawn(plot, plot) {
			rd.pies(plot)
		}
	case hierarchical(c):
		rd.hierarchy(plot)
	default:
		rd.cartesian(plot)
	}
	rd.fieldButtons(r)
	if c.Notice != nil {
		rd.notice(c.Notice, r)
	}
}

// ofPieDrawn draws the first group as a pie of pie or a bar of pie in
// plot, its pie sized by square, and reports whether it did: false for a
// group without [Group.OfPie], or one whose split leaves a plot empty.
func (rd *renderer) ofPieDrawn(plot, square typeset.Rect) bool {
	g := rd.c.Groups[0]
	if g.Kind != Pie || g.OfPie == nil || len(g.Series) == 0 || rd.pieView(g) != nil {
		return false
	}
	return rd.ofPie(g, plot, square)
}

// hierarchical reports a chart drawn as a treemap or a sunburst.
func hierarchical(c *Chart) bool {
	return len(c.Groups) > 0 && (c.Groups[0].Kind == Treemap || c.Groups[0].Kind == Sunburst)
}

// notice draws t centred on the chart's rectangle r, its lines at most two
// thirds of r's width, in a frame that fits them (chart2's
// UnsupportedChart: a text shape growing from the page's centre, its
// width capped at two thirds of the page's). LibreOffice sets the text
// narrower than the face's advances, by noticeNarrowing, so the lines
// break where they would at that width.
func (rd *renderer) notice(t *Title, r typeset.Rect) {
	b := rd.measure(t.Text, t.Style, r.Width*2/3/noticeNarrowing)
	if b == nil {
		return
	}
	w, h := b.rotated()
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	rd.frame(typeset.Rect{X: cx - float64(w/2), Y: cy - float64(h/2), Width: w, Height: h}, t.Frame)
	rd.emit(b.draw(cx, cy, alignCenter)...)
}

// title places t centred at the top of rem, top distance below rem's top,
// and takes its height from rem unless it overlays.
func (rd *renderer) title(t *Title, page typeset.Rect, rem *typeset.Rect, distance float64) {
	b := rd.measure(t.Text, t.Style, float64(page.Width*0.8)-float64(2*titleHPad*t.Style.Size))
	if b == nil {
		return
	}
	w, h := b.rotated()
	w += float64(2 * titleHPad * b.style.Size)
	h += float64(2 * titleVPad * b.style.Size)
	cx := rem.X + float64(rem.Width/2)
	top := rem.Y + distance
	if t.Layout != nil {
		// A placed title keeps its top-left corner where the file says
		// (oox's LayoutConverter positions the title shape).
		lr := t.Layout.rect(page)
		cx, top = lr.X+float64(w/2), lr.Y
	}
	rd.frame(typeset.Rect{X: cx - float64(w/2), Y: top, Width: w, Height: h}, t.Frame)
	rd.emit(b.draw(cx, top+float64(h/2), alignCenter)...)
	if t.Overlay {
		return
	}
	rem.Y += h + distance
	rem.Height -= h + distance
}

// frame paints the fill and border of rect.
func (rd *renderer) frame(rect typeset.Rect, f Frame) {
	rd.paint(rectPath(rect).Ops, f.Fill, f.Border)
}

// paint fills the outline ops with fill, a gradient or pattern through
// the shape package, and strokes it with border.
func (rd *renderer) paint(ops []typeset.PathOp, fill *Paint, border *Stroke) {
	if fill != nil && !fill.None && fill.Shape != nil {
		rd.emit(shape.Fill(ops, opsBounds(ops), *fill.Shape)...)
	}
	rd.add(paintPath(ops, fill, border))
}

// opsBounds returns the bounding box of the points of ops.
func opsBounds(ops []typeset.PathOp) typeset.Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range ops {
		n := 1
		switch op.Kind {
		case typeset.CurveTo:
			n = 3
		case typeset.ClosePath:
			n = 0
		case typeset.MoveTo, typeset.LineTo:
		}
		for _, pt := range op.P[:n] {
			x0, y0, x1, y1 = math.Min(x0, pt.X), math.Min(y0, pt.Y), math.Max(x1, pt.X), math.Max(y1, pt.Y)
		}
	}
	if x0 > x1 || y0 > y1 {
		return typeset.Rect{}
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// paintPath returns a path of ops filled and stroked, nil when it paints
// nothing.
func paintPath(ops []typeset.PathOp, fill *Paint, border *Stroke) *typeset.Path {
	p := &typeset.Path{Ops: ops}
	if fill != nil && !fill.None && fill.Shape == nil && fill.Color.A > 0 {
		p.Fill = &typeset.Fill{Color: fill.Color}
	}
	p.Stroke = border.compose()
	if p.Fill == nil && p.Stroke == nil {
		return nil
	}
	return p
}

// compose returns the stroke s draws, nil for none.
func (s *Stroke) compose() *typeset.Stroke {
	if s == nil || s.None || s.Color.A <= 0 || !numeric.NonNegative(s.Width) {
		return nil
	}
	st := &typeset.Stroke{Color: s.Color, Width: min(s.Width, maxStrokeWidth), Dash: s.Dash, Join: typeset.RoundJoin}
	if s.Round {
		st.Cap = typeset.RoundCap
	}
	return st
}

// noticeNarrowing is the width LibreOffice gives a chart's notice text,
// as a fraction of the width of the face's advances.
//
// # Corpus evidence
//
//   - libreoffice/pptx: chart2/funnel-pp1.pptx prints the 10-point Liberation Serif
//     notice 275.93 points wide, where its advances sum to 282.78.
//   - libreoffice/xlsx: chart2/funnel1.xlsx prints the notice's first line
//     185.51 points wide, where its advances sum to 190.50.
const noticeNarrowing = 0.9757

// maxStrokeWidth caps a line's width, in points. Anti-DoS guard, not
// spec-mandated: ECMA-376's ST_LineWidth allows at most 20116800 EMU,
// 1584 points.
const maxStrokeWidth = 1584

// officeCornerRadius is the radius of the rounded corners of an Office
// chart area, at the centre of its border, in points.
//
// # Corpus evidence
//
//   - litho/pptx: chart-labels-axes slide 3 rounds its chart area's
//     2.25-point border by 10 points at its centre line.
//   - litho/xlsx: charts_axes_legends rounds its sixth chart's border by
//     6.6 points on a page printed at about 65 %: 10 points.
const officeCornerRadius = 10

// areaPath returns the outline of the chart area r, its corners rounded
// by [officeCornerRadius] when the chart asks for it, at most half its
// shorter side.
func (rd *renderer) areaPath(r typeset.Rect) *typeset.Path {
	if !rd.c.RoundedCorners {
		return rectPath(r)
	}
	return roundedRectPath(r, math.Min(officeCornerRadius, math.Min(r.Width, r.Height)/2))
}

// roundedRectPath returns the outline of r with its corners rounded by
// quarter circles of radius rad.
func roundedRectPath(r typeset.Rect, rad float64) *typeset.Path {
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.Width, r.Y+r.Height
	k := float64(rad * (1 - kappa))
	pt := func(x, y float64) typeset.Point { return typeset.Point{X: x, Y: y} }
	return &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{pt(x0+rad, y0)}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{pt(x1-rad, y0)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(x1-k, y0), pt(x1, y0+k), pt(x1, y0+rad)}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{pt(x1, y1-rad)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(x1, y1-k), pt(x1-k, y1), pt(x1-rad, y1)}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{pt(x0+rad, y1)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(x0+k, y1), pt(x0, y1-k), pt(x0, y1-rad)}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{pt(x0, y0+rad)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(x0, y0+k), pt(x0+k, y0), pt(x0+rad, y0)}},
		{Kind: typeset.ClosePath},
	}}
}

// rectPath returns the outline of r.
func rectPath(r typeset.Rect) *typeset.Path {
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.Width, r.Y+r.Height
	return &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x0, Y: y0}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x1, Y: y0}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x1, Y: y1}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x0, Y: y1}}},
		{Kind: typeset.ClosePath},
	}}
}

// line returns a straight segment stroked with s, nil for no stroke.
func line(x0, y0, x1, y1 float64, s *Stroke) *typeset.Path {
	st := s.compose()
	if st == nil {
		return nil
	}
	return &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x0, Y: y0}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x1, Y: y1}}},
	}, Stroke: st}
}

// add appends the fragments that are not nil paths.
func (rd *renderer) add(ps ...*typeset.Path) {
	for _, p := range ps {
		if p != nil {
			rd.emit(p)
		}
	}
}

// drawCharge is what a chart's drawing holds of the conversion's budget
// while [Render] draws it: the caller that keeps the drawing charges it
// as it keeps its pages.
type drawCharge struct {
	mem  *limits.Budget
	held int64
}

// release gives back what the drawing held.
func (d *drawCharge) release() {
	d.mem.Release(d.held)
	d.held = 0
}

// emit adds the fragments fs to the chart's drawing, each charged to the
// conversion's budget ([typeset.FragmentCost]) until [Render] returns: a
// point drawn holds from 100 bytes to 3.5 KB, its marker and error bars
// included, so 255 series of 32,000 points, which their values alone fit
// in a budget, would otherwise draw tens of gigabytes. Past the budget it
// adds nothing, and the refusal stops the drawing.
func (rd *renderer) emit(fs ...typeset.Fragment) {
	for _, f := range fs {
		if d := rd.drawn; d != nil {
			n := typeset.FragmentCost(f)
			if !d.mem.Take(1, n, "chart drawing") {
				return
			}
			if d.mem != nil {
				d.held += n
			}
		}
		rd.out = append(rd.out, f)
	}
}
