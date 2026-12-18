package chart

import (
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// layoutPasses is how often the plot area is fitted to its axis labels:
// LibreOffice measures the labels at a first size, shrinks the plot area by
// what they take and lays them out again.
const layoutPasses = 3

// dim is one dimension of a cartesian plot area: an axis with its scale or
// categories, resolved for a plot rectangle.
type dim struct {
	ax *Axis
	// category spaces n categories evenly; between puts them between the
	// ticks.
	category bool
	n        int
	between  bool
	names    []string
	sc       scale
	// vertical draws the dimension up the page.
	vertical bool
	format   string
	// sourced reports format read from the source cells of an axis
	// linked to its source ([Axis.SourceLinked]), "" being General there.
	sourced bool
	// zero and border are the automatic scale's rules; lo and hi the
	// data's range.
	zero, border bool
	lo, hi       float64
	// trimEnds drops from the automatic scale the major interval no value
	// reaches at an end ([trimScale]).
	trimEnds bool
	// untrimmed keeps the end trimEnds drops, for the first labels of
	// PowerPoint's placed plot area (powerPointKeptRoom).
	untrimmed bool
	// whole counts the automatic scale's intervals with the end trimEnds
	// drops, though the scale drops it: PowerPoint's placed box whose
	// first labels stand clear of the chart's edge (powerPointLabelsClear).
	whole bool
	// percent formats the ticks as percentages of a percent-stacked group.
	percent bool
	// time lays a date axis out in time, nil for evenly spaced
	// categories; timeFormat formats its labels.
	time       *timeAxis
	timeFormat string
	// officeScale counts the automatic major intervals by Office's rule
	// (officeIntervals up the chart, officeHorizontalIntervals across it)
	// rather than LibreOffice's.
	officeScale bool
	// loc is the separators of the chart's locale.
	loc models.Locale
	// other is the crossing dimension.
	other *dim
	// counted is the front plane whose length Office counts d's labels on
	// (officeCountLength): inner but for a turned plot before its last
	// pass.
	counted typeset.Rect
	// roomBack counts d's labels with the whole room the category labels
	// take given back (officeCountLength).
	roomBack bool
	// boxed breaks d's category labels as PowerPoint does under a
	// right-angled box without its height percentage (categoryWrap).
	boxed bool
	// autoBox counts d, a value axis up the page, as PowerPoint counts it
	// under its right-angled box without its height percentage in a plot
	// area its layout places, on counted, the front plane
	// (powerPointBoxLabelHeight).
	autoBox bool
	// acrossPlot counts d, a value axis across the page, on counted, the
	// plot area Office's automatic right-angled box without its height
	// percentage fills (officeAcrossBox).
	acrossPlot bool
	// sideRoom is the room the labels of a secondary value axis at the
	// right of the plot area take past its edge, which Office counts the
	// intervals of d, a value axis across the chart, with
	// (officeRightAxisRoom).
	sideRoom float64
	// autoLength is the length along d of the plot area the chart's
	// automatic layout gives before any axis label takes room, though the
	// file places the plot area, 0 for a three-dimensional plot
	// (powerPointHorizontalIntervals, powerPointFlatLength).
	autoLength float64
	// bare is the length along d, a category axis across the page, of the
	// plot area the automatic layout gives before d's own labels take room
	// at its ends, which Office counts and breaks those labels on
	// (officeLabelCount); 0 counts them on the plot area itself.
	bare float64
	// fixed, when not nil, is the scale d takes in place of its automatic
	// one: a contour's, its surface's in Office's 3-D view
	// (officeContourView).
	fixed *scale

	// The geometry of the last layout pass.
	inner  typeset.Rect
	lineAt float64
	// span is the axis's line on the page where a turned view carries
	// it off inner's edge, the projection of that edge: the extent of the
	// title Office centres on it (axisTitle); zero otherwise.
	span   typeset.Rect
	labels []tickLabel
	ticks  []float64
	// outside is where the labels go: -1 to the left or below, +1 to the
	// right or above.
	outside float64
	// table is the data table drawn in place of the labels, nil for none.
	table *dataTable
	// levels are the labels of the outer levels of categories of several
	// levels, outermost first (Data.Levels); seps the lines between their
	// groups (placeLevels).
	levels [][]string
	seps   []levelSep
}

// item is one axis label's text at its fraction of the axis.
type item struct {
	text string
	f    float64
}

// tickLabel is one axis label at its position along the axis.
type tickLabel struct {
	b   *block
	pos float64
	// cx and cy centre the label.
	cx, cy float64
	// drawn, when set, is drawn in b's place from b's start: b's text
	// with an ellipsis that b's room leaves out (officeCut).
	drawn *block
	// turned marks a label Office turned (officeTurnedCentre), whose box
	// may run into the chart's edge pad up to officeTurnedEdge.
	turned bool
	// spill marks a label that takes no room right of the plot area
	// (officeTimeSpills).
	spill bool
}

// draw returns the drawing of l.
func (l tickLabel) draw() []typeset.Fragment {
	if l.drawn == nil {
		return l.b.draw(l.cx, l.cy, alignCenter)
	}
	// The drawn block starts where b starts: its centre lies half the
	// difference of their widths further along the text.
	r := l.b.style.Rotation * math.Pi / 180
	d := float64((l.drawn.w - l.b.w) / 2)
	return l.drawn.draw(l.cx+float64(d*detmath.Cos(r)), l.cy-float64(d*detmath.Sin(r)), alignCenter)
}

// visible reports a drawn axis.
func (d *dim) visible() bool { return d.ax == nil || !d.ax.Deleted }

// labelled reports an axis that draws tick labels.
func (d *dim) labelled() bool {
	return d.visible() && (d.ax == nil || d.ax.Labels != LabelNone)
}

// catFrac returns where category i lies along d.
func (d *dim) catFrac(i float64) float64 {
	var f float64
	switch {
	case d.time != nil:
		f = d.time.frac(i, d.between)
	case d.between:
		f = (i + 0.5) / float64(max(d.n, 1))
	case d.n <= 1:
		f = 0.5
	default:
		f = i / float64(d.n-1)
	}
	if d.ax != nil && d.ax.Reverse {
		f = 1 - f
	}
	return f
}

// pixel maps a fraction along d to a page coordinate.
func (d *dim) pixel(f float64) float64 {
	if d.vertical {
		return d.inner.Y + d.inner.Height - float64(f*d.inner.Height)
	}
	return d.inner.X + float64(f*d.inner.Width)
}

// valuePixel maps a value to a page coordinate.
func (d *dim) valuePixel(v float64) float64 {
	if d.category {
		return d.pixel(d.catFrac(v))
	}
	return d.pixel(d.sc.frac(v))
}

// length returns the axis length on the page.
func (d *dim) length() float64 {
	if d.vertical {
		return d.inner.Height
	}
	return d.inner.Width
}

// slotOn returns the distance between the ticks of d's categories along
// an axis length long: a category's room between the ticks, the distance
// between two categories on them.
func (d *dim) slotOn(length float64) float64 {
	if !d.between && d.n > 1 {
		return length / float64(d.n-1)
	}
	return length / float64(max(d.n, 1))
}

// crossValue returns the value of the other dimension where this one's
// axis line runs, from this axis's crossing (ECMA-376 Part 1, 21.2.2.33
// crosses). Over categories it is a category's index, its centre at a
// whole number. Office and Calc cross between the categories when they
// stand between the ticks (21.2.2.32 crossBetween): a crossing at category
// k runs on the low edge of k.
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/tdf151091.ods, Calc: the value axis of a
//     horizontal bar chart states chart:axis-position 1 over categories
//     between the ticks, and Calc draws it and its labels on the plot
//     area's bottom edge, under the first category's bars.
//   - probe, pptx: test.pptx's value axis states crossesAt 1 over
//     categories between the ticks; PowerPoint draws it on the front
//     plane's left edge, on 32 slides of three decks.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx, Excel: chart 17's
//     value axis (crossesAt 1, between) runs on its front plane's left
//     edge, and chart 15's, across its bars, on the bottom edge.
func (d *dim) crossValue() float64 {
	o := d.other
	cross, at := CrossAuto, 0.0
	if d.ax != nil {
		cross, at = d.ax.Crosses, d.ax.CrossAt
	}
	if o.category {
		switch cross {
		case CrossMax:
			return float64(o.n) - 0.5
		case CrossValue:
			if o.between {
				return at - 1.5
			}
			return at - 1
		case CrossAuto, CrossMin:
		}
		if o.between {
			return -0.5
		}
		return 0
	}
	switch cross {
	case CrossMin:
		return o.sc.min
	case CrossMax:
		return o.sc.max
	case CrossValue:
		return o.sc.clamp(at)
	case CrossAuto:
	}
	if o.sc.log > 0 {
		return o.sc.min
	}
	return o.sc.clamp(0)
}

// crossPixel returns where the axis line of d runs on the page.
func (d *dim) crossPixel() float64 {
	o := d.other
	v := d.crossValue()
	if o.category {
		f := (v + 0.5) / float64(max(o.n, 1))
		if !o.between && o.n > 1 {
			f = v / float64(o.n-1)
		}
		if o.ax != nil && o.ax.Reverse {
			f = 1 - f
		}
		return o.pixel(math.Max(0, math.Min(1, f)))
	}
	return o.pixel(o.sc.frac(v))
}

// atHighEnd reports an axis line at the high end of the other dimension,
// whose labels go outside on that side.
func (d *dim) atHighEnd() bool {
	if d.ax != nil {
		switch d.ax.Labels {
		case LabelHigh:
			return true
		case LabelLow:
			return false
		case LabelNextTo, LabelNone:
		}
		if d.ax.Crosses == CrossMax {
			return d.other.ax == nil || !d.other.ax.Reverse
		}
	}
	return d.other.ax != nil && d.other.ax.Reverse && d.other.category
}

// tickPositions returns the fractions along d of its major ticks.
func (d *dim) tickPositions() []float64 {
	var out []float64
	if d.category && d.time != nil {
		for _, f := range d.time.ticks(d.between) {
			if d.ax != nil && d.ax.Reverse {
				f = 1 - f
			}
			out = append(out, f)
		}
		return out
	}
	if d.category {
		step := 1
		if d.ax != nil && d.ax.TickSkip > 0 {
			// Office marks every n-th category from the first
			// (ECMA-376 Part 1, 21.2.2.210 tickMarkSkip).
			step = d.ax.TickSkip
		}
		if d.between {
			for i := 0; i <= d.n; i += step {
				out = append(out, float64(i)/float64(max(d.n, 1)))
			}
		} else {
			for i := 0; i < d.n; i += step {
				out = append(out, d.catFrac(float64(i)))
			}
		}
		return out
	}
	for _, v := range d.sc.ticks() {
		out = append(out, d.sc.frac(v))
	}
	return out
}

// cartesian draws the groups of a plot area with axes into avail.
func (rd *renderer) cartesian(avail typeset.Rect) {
	c := rd.c
	g0 := c.Groups[0]
	if g0.Kind == Radar {
		rd.radar(avail)
		return
	}
	x, ys, yOf := rd.dims(g0)
	if x == nil {
		return
	}
	all := append([]*dim{x}, ys...)
	avail = rd.reserveTitles(avail, all...)
	inner := avail
	pj := rd.threeD(g0)
	auto := avail
	if pj == nil {
		if c.PlotLayout != nil {
			auto = rd.reserveTitles(rd.autoPlot, all...)
		}
		for _, d := range all {
			d.autoLength = auto.Width
			if d.vertical {
				d.autoLength = auto.Height
			}
		}
	}
	// roomBack gives the whole room of the category labels back to the
	// count of a right-angled box: one its height percentage sizes, and in
	// PowerPoint one without in a placed plot area (officeCountLength).
	roomBack := pj != nil && (pj.hp > 0 || pj.kept && c.PowerPoint && rd.fixed != nil)
	// autoBox counts PowerPoint's box without its height percentage in an
	// automatic plot area (powerPointBoxLabelHeight).
	autoBox := pj != nil && pj.kept && c.PowerPoint && rd.fixed == nil
	// clear counts the value axis of PowerPoint's placed box on the plot
	// area alone, its first labels clear of the chart's edge
	// (powerPointLabelsClear).
	clear := false
	// fit lays the plot out in inner. A three-dimensional plot puts its
	// axes, labels and series on its front plane: in the oblique view the
	// rest of inner is taken by its depth; the turned view sizes its plot
	// area as a flat plot's and fits its box in it on the last pass, which
	// carries the labels into the view.
	fit := func(last bool) {
		front := inner
		if pj != nil && (last || !pj.turned) {
			front = pj.layout(rd, g0, x, inner)
		}
		// Before its last pass the turned view counts its value axes on
		// the front plane its box would take in inner, which the last
		// pass draws them along (officeCountLength).
		counted := front
		if pj != nil && pj.turned && !last {
			counted = pj.layout(rd, g0, x, inner)
		}
		if pj != nil && pj.hp > 0 && rd.fixed != nil {
			// In a placed plot area, the box with its depth's rise, at
			// the plot area's size it fills (officeCountLength).
			counted = pj.box(front)
			counted.Width /= officeRightAngleFill
			counted.Height /= officeRightAngleFill
		}
		if roomBack && pj.kept && rd.fixed != nil {
			// PowerPoint counts a placed box without its height percentage
			// on the plot area (officeCountLength).
			counted = inner
		}
		for _, d := range all {
			d.inner = front
			d.counted = counted
			d.roomBack = roomBack && !clear
			d.whole = clear
			d.boxed = pj != nil && pj.kept && c.PowerPoint
			d.autoBox = autoBox && d.vertical
			d.acrossPlot = !d.vertical && rd.officeAcrossBox(pj)
			if d.acrossPlot {
				d.counted = inner
			}
		}
		if rd.office() && pj == nil && !x.category && !x.vertical {
			x.sideRoom = officeRightAxisRoom(ys, front)
		}
		for _, d := range all {
			rd.fitScale(d)
		}
		for _, d := range all {
			rd.placeLabels(d)
			d.span = typeset.Rect{}
			if pj != nil && last {
				pj.moveLabels(d)
				if pj.turned {
					d.span = pj.edge(d)
				}
			}
		}
	}
	// settle lays the plot out in room as the automatic layout does: the
	// plot area takes what the labels leave of it.
	settle := func(room typeset.Rect) {
		inner = room
		for pass := 0; pass < layoutPasses; pass++ {
			fit(false)
			// The labels take room past the plot area's edges, or past an
			// oblique box's (labelRoomFrom).
			ref := inner
			if pj != nil {
				ref = pj.labelRoomFrom(inner, x.inner)
			}
			bb := rd.officeRoom(labelBounds(ref, all), ref, all)
			next := typeset.Rect{X: room.X + (ref.X - bb.X), Y: room.Y + (ref.Y - bb.Y)}
			next.Width = room.X + room.Width - (bb.X + bb.Width - (ref.X + ref.Width)) - next.X
			next.Height = room.Y + room.Height - (bb.Y + bb.Height - (ref.Y + ref.Height)) - next.Y
			if !above(next.Width, 4) || !above(next.Height, 4) {
				break
			}
			if math.Abs(next.X-inner.X)+math.Abs(next.Y-inner.Y)+math.Abs(next.Width-inner.Width)+math.Abs(next.Height-inner.Height) < 0.01 {
				break
			}
			inner = next
			if pj == nil && rd.officeLayout() && x.category && !x.vertical {
				// Office counts the category labels across the page on
				// the plot area before they take room at its ends.
				x.bare = rd.bareWidth(room, ref, all)
			}
		}
	}
	if rd.fixed == nil {
		settle(avail)
	} else {
		inner = *rd.fixed
		if roomBack {
			// The count reads the room the category labels take
			// (officeCountLength): lay them out once first. PowerPoint
			// lays the value labels of that first layout out before the
			// end of the axis goes (powerPointKeptRoom).
			for _, d := range ys {
				d.untrimmed = c.PowerPoint
			}
			fit(false)
			if c.PowerPoint {
				clear = pj.kept && rd.powerPointLabelsClear(ys)
				if in, ok := rd.valueLabelsInset(ys); ok && in < powerPointLabelInset {
					// PowerPoint moves the plot area right to keep those
					// labels inside the chart.
					inner.X += powerPointLabelInset - in
				}
				// PowerPoint keeps the room these first labels take around
				// the plot area: what the final labels give back, the plot
				// area takes.
				kept := powerPointKeptRoom(inner, all)
				for _, d := range ys {
					d.untrimmed = false
				}
				for range 2 {
					fit(false)
					inner = kept.grow(labelSides(all))
				}
			}
		}
	}
	fit(true)
	if rd.ctx.Err() != nil {
		return
	}
	rd.frame(inner, c.PlotArea)
	var labels []func()
	if pj != nil {
		rd.walls(pj, x.inner, all)
		for _, d := range all {
			rd.axisLine(d, pj)
		}
		labels = rd.series3D(pj, x, yOf)
		rd.rowLabels(pj, g0, x.inner, inner)
	} else {
		for _, d := range all {
			rd.grids(d, inner)
		}
		for _, d := range all {
			rd.axisLine(d, nil)
		}
		for _, g := range c.Groups {
			if rd.ctx.Err() != nil {
				return
			}
			y := yOf[g]
			if y == nil {
				continue
			}
			start := len(rd.out)
			labels = append(labels, rd.series(g, x, y)...)
			if rd.officeCutsBars(g, x) && len(rd.out) > start {
				cut := &typeset.Group{Clip: rectPath(inner), Content: slices.Clone(rd.out[start:])}
				rd.out = append(rd.out[:start], cut)
			}
		}
		for _, g := range c.Groups {
			if y := yOf[g]; y != nil {
				rd.groupErrorBars(g, x, y)
				rd.trendlines(g, x, y)
			}
		}
	}
	for _, f := range labels {
		f()
	}
	for _, d := range all {
		for _, l := range d.labels {
			rd.emit(l.draw()...)
		}
		if d.table != nil {
			rd.drawDataTable(d, d.table)
		}
	}
	ext := labelBounds(inner, all)
	for _, d := range all {
		rd.axisTitle(d, ext, inner)
	}
}

// bareWidth returns the width of the plot area the automatic layout gives
// in room when, around ref, the plot area of its last pass, every label of
// dims takes room but those of category axes across the page
// (dim.bare).
func (rd *renderer) bareWidth(room, ref typeset.Rect, dims []*dim) float64 {
	var rest []*dim
	for _, d := range dims {
		if !d.category || d.vertical {
			rest = append(rest, d)
		}
	}
	bb := rd.officeRoom(labelBounds(ref, rest), ref, rest)
	left := room.X + (ref.X - bb.X)
	return room.X + room.Width - (bb.X + bb.Width - (ref.X + ref.Width)) - left
}

// labelBounds returns the smallest rectangle holding inner and the axis
// labels of dims.
func labelBounds(inner typeset.Rect, dims []*dim) typeset.Rect {
	bb := inner
	for _, d := range dims {
		for _, l := range d.labels {
			w, h := l.b.rotated()
			r := typeset.Rect{X: l.cx - float64(w/2), Y: l.cy - float64(h/2), Width: w, Height: h}
			if l.turned {
				r.X += officePad - officeTurnedEdge
				r.Width -= officePad - officeTurnedEdge
			}
			if right := inner.X + inner.Width; l.spill && r.X+r.Width > right {
				r.Width = math.Max(0, right-r.X)
			}
			bb = union(bb, r)
		}
	}
	return bb
}

// compatible reports a group that can share the plot area of g0.
func compatible(g0, g *Group) bool {
	xy0, xy := g0.Kind == Scatter || g0.Kind == Bubble, g.Kind == Scatter || g.Kind == Bubble
	if xy0 != xy || g.Kind == Pie || g.Kind == Doughnut || g.Kind == Radar {
		return false
	}
	return g0.Horizontal == g.Horizontal || g.Kind != Bar
}

// union returns the smallest rectangle holding a and b.
func union(a, b typeset.Rect) typeset.Rect {
	x0, y0 := math.Min(a.X, b.X), math.Min(a.Y, b.Y)
	x1, y1 := math.Max(a.X+a.Width, b.X+b.Width), math.Max(a.Y+a.Height, b.Y+b.Height)
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// axisAt returns axis i of the chart, nil when out of range.
func (c *Chart) axisAt(i int) *Axis {
	if i < 0 || i >= len(c.Axes) {
		return nil
	}
	return c.Axes[i]
}

// dims builds the dimensions of g0's plot area: the category (or x)
// dimension, and a value dimension per value axis the groups drawn in it
// name, the first g0's, with the value ranges of their groups.
//
// # Corpus evidence
//
//   - probe, xlsx: on 5 column charts with a line on a secondary axis and
//     7 percent-stacked column charts, frames 5 to 14 rows high, Excel
//     labels each value axis by officeIntervals.
//   - litho/xlsx: charts_bar_column's 3-D clustered column is labelled 0
//     to 200 by 50 by Excel, the count of officeIntervals.
//   - litho/pptx: chart-3d's 3-D column chart with a depth axis is
//     labelled 0 to 6 by 2 by PowerPoint, the count of officeIntervals.
func (rd *renderer) dims(g0 *Group) (*dim, []*dim, map[*Group]*dim) {
	c := rd.c
	xy := g0.Kind == Scatter || g0.Kind == Bubble
	xAxis, xGroup := g0.XAxis, g0
	if a := c.axisAt(xAxis); a != nil && a.Deleted {
		// A combined chart draws the category axis of a group that shows
		// one, against that group's value axis.
		for _, g := range c.Groups {
			if b := c.axisAt(g.XAxis); b != nil && !b.Deleted && compatible(g0, g) {
				xAxis, xGroup = g.XAxis, g
				break
			}
		}
	}
	x := &dim{ax: c.axisAt(xAxis), loc: c.Locale}
	horizontal := g0.Kind == Bar && g0.Horizontal || g0.Kind == Funnel
	x.vertical = horizontal
	if xy {
		x.border = true
		x.zero = rd.officeXZero()
		x.lo, x.hi = math.Inf(1), math.Inf(-1)
	} else {
		x.category = true
		x.between = x.ax == nil || x.ax.BetweenCategories
		if g0.Kind == Area && x.ax == nil || g0.Kind == Surface {
			// A surface's points stand on the category ticks, whatever
			// its value axis says.
			x.between = false
		}
	}
	if x.ax != nil {
		x.format = x.ax.Format
	}
	var ys []*dim
	var xCats Data
	timed := rd.office() && !xy && !horizontal && x.ax != nil && x.ax.Kind == DateAxis
	byAxis := map[int]*dim{}
	yOf := map[*Group]*dim{}
	for _, g := range c.Groups {
		if g != g0 && !compatible(g0, g) {
			continue
		}
		key := g.YAxis
		if a := c.axisAt(key); a == nil || a.Kind != ValueAxis {
			key = g0.YAxis
		} else if g != g0 && rd.officeSharesAxis(a, c.axisAt(g0.YAxis)) {
			key = g0.YAxis
		}
		y := byAxis[key]
		if y == nil {
			if len(ys) >= maxValueAxes {
				y = ys[len(ys)-1]
			} else {
				y = &dim{ax: c.axisAt(key), zero: true, border: true, other: x, vertical: !horizontal, loc: c.Locale}
				y.lo, y.hi = math.Inf(1), math.Inf(-1)
				if g.Kind == Surface && !g.ThreeD && rd.office() && !rd.twin && rd.levels != nil && rd.surfaceY != nil {
					sc := rd.surfaceY.sc
					y.fixed = &sc
				}
				if y.ax != nil {
					y.format = y.ax.Format
				}
				ys = append(ys, y)
			}
			byAxis[key] = y
		}
		yOf[g] = y
		// Office lays a date axis out in time under line charts
		// (timeAxis); the probes hold no other kind.
		timed = timed && g.Kind == Line
		for _, s := range g.Series {
			vals := rd.data(s.Values)
			if y.format == "" && !y.sourced {
				y.format = vals.Format
				if y.ax != nil && y.ax.SourceLinked && rd.c.FormatResolver != nil && vals.Ref != "" {
					if code, ok := rd.c.FormatResolver(vals.Ref); ok {
						y.format, y.sourced = code, true
					}
				}
			}
			cats := rd.data(s.Categories)
			if xy {
				if x.format == "" && cats.numeric() {
					x.format = cats.Format
				}
				xAt := xValues(cats)
				for i := range min(vals.Len(), MaxPoints) {
					xv, ok := xAt(i)
					if _, vok := vals.number(i); ok && vok {
						x.lo, x.hi = math.Min(x.lo, xv), math.Max(x.hi, xv)
					}
				}
				if rd.office() {
					officeTrendRange(s, vals, cats, x, y)
				}
			} else {
				x.n = min(max(x.n, vals.Len(), cats.Len()), MaxPoints)
				if x.names == nil && cats.Len() > 0 {
					xCats = cats
					for i := range min(cats.Len(), MaxPoints) {
						x.names = append(x.names, cats.labelAs(i, x.format, c.Locale))
					}
					if len(cats.Levels) > 0 && !rd.office() {
						x.levels = levelNames(cats, len(x.names), c.Locale)
					}
				}
			}
		}
		lo, hi, pct := rd.valueRange(g)
		y.lo, y.hi = math.Min(y.lo, lo), math.Max(y.hi, hi)
		y.percent = y.percent || pct
		if rd.office() {
			rd.officeErrorRange(g, x, y)
		}
	}
	if len(ys) == 0 {
		return nil, nil, nil
	}
	x.other = ys[0]
	if y := yOf[xGroup]; y != nil {
		x.other = y
	}
	if a := x.other.ax; a != nil && (a.Position == AxisRight || a.Position == AxisTop) {
		// The category axis crosses the primary value axis, not a
		// secondary one on the far side.
		for _, y := range ys {
			if y.ax != nil && (y.ax.Position == AxisLeft || y.ax.Position == AxisBottom) {
				x.other = y
				break
			}
		}
	}
	for _, y := range ys {
		if math.IsInf(y.lo, 0) || math.IsInf(y.hi, 0) {
			y.lo, y.hi = 0, 0
		}
		if y.percent {
			y.border = false
			if y.ax == nil || y.ax.Format == "" {
				y.format = "0%"
			}
		}
	}
	if rd.office() && g0.Kind != Unsupported {
		// Office counts the labels of every value axis, primary or
		// secondary, percent-stacked or not, two- or three-dimensional,
		// up the chart (officeIntervals) or across it
		// (officeHorizontalIntervals).
		for _, y := range ys {
			y.officeScale = true
			// Office's three-dimensional value axis ends at the multiple
			// of its major unit the data reach: the unit is the one the
			// axis takes with the interval LibreOffice adds for data at
			// the end, and the interval goes ([trimScale]).
			if rd.threeD(g0) != nil {
				y.trimEnds = true
			}
		}
		x.officeScale = xy
	}
	if xy && (math.IsInf(x.lo, 0) || math.IsInf(x.hi, 0)) {
		x.lo, x.hi = 0, 0
	}
	if g0.Kind == Bubble && rd.office() {
		// Office's bubble axes make room for the bubbles
		// (officeBubbleRoom), the room in place of the interval the
		// border rule adds.
		x.border = false
		officeBubbleRoom(x)
		for _, y := range ys {
			y.border = false
			officeBubbleRoom(y)
		}
	}
	if timed {
		if x.time = newTimeAxis(x.ax, xCats); x.time != nil {
			x.timeFormat = officeTimeFormat(x.format, x.ax, xCats, c.FormatResolver)
		}
	}
	if !rd.office() && x.ax != nil && x.ax.Kind == DateAxis {
		code := x.format
		if x.ax.SourceLinked {
			code = ""
		}
		if names := calcPeriodNames(xCats, code, c.Locale); names != nil {
			x.names = names
		}
	}
	if !xy {
		for len(x.names) < x.n {
			x.names = append(x.names, formatGeneral(float64(len(x.names)+1)))
		}
		if x.n == 0 {
			x.n = 1
		}
	}
	return x, ys, yOf
}

// officeRightAxisRoom returns the room the labels of the value axes of ys at
// the right of the plot area inner took past its edge on the last pass:
// Office counts the intervals of a scatter's x axis on the plot area as
// it stands before a secondary axis at its right takes that room
// (officeHorizontalIntervals).
//
// # Corpus evidence
//
//   - probe, xlsx: scatters over six text x values, a second group on a
//     value axis at the right, in frames 6 to 10 columns wide: Excel
//     labels the x axis 0 to 8 by 2, then 0 to 7 by 1 on 249.2 pt, where
//     officeHorizontalIntervals allows six intervals, then 0 to 7 and 0
//     to 6 by 1: the counts of the same scatters without the second
//     group, whose plot areas run 12.3 to 12.6 pt wider.
//   - libreoffice/xlsx: chart2/axis_title_default_rotation.xlsx's scatter
//     over six text x values beside a right secondary axis, Excel: 0 to 7
//     by 1, 35.5 pt intervals.
func officeRightAxisRoom(ys []*dim, inner typeset.Rect) float64 {
	right := float64(inner.X + inner.Width)
	room := 0.0
	for _, y := range ys {
		if !y.vertical || y.ax == nil || y.ax.Position != AxisRight {
			continue
		}
		for _, l := range y.labels {
			if l.b == nil {
				continue
			}
			w, _ := l.b.rotated()
			room = math.Max(room, float64(l.cx+float64(w/2))-right)
		}
	}
	return room
}

// maxValueAxes caps the value axes of a plot area: a primary and a
// secondary, as Office and LibreOffice offer.
const maxValueAxes = 2

// xValues returns the x value of point i of a scatter series whose x data
// is cats: the number, or the 1-based index when the x data is not
// numeric. Whether it is numeric is read once, not once a point.
func xValues(cats Data) func(i int) (float64, bool) {
	if cats.numeric() {
		return cats.number
	}
	return func(i int) (float64, bool) { return float64(i + 1), true }
}

// data returns d with its values filled by the chart's resolver when the
// file held no cache.
func (rd *renderer) data(d Data) Data {
	if d.Values == nil && !d.Cached && d.Ref != "" && rd.c.Resolver != nil {
		vals := rd.c.Resolver(d.Ref)
		if len(vals) > MaxPoints {
			vals = vals[:MaxPoints]
		}
		d.Values = vals
	}
	return d
}

// auto returns d's automatic scale under opt, its ends trimmed where d
// trims them.
func (d *dim) auto(opt scaleOptions) scale {
	opt.trimmed = d.trimEnds && d.vertical && !d.whole
	sc := autoScale(d.ax, d.lo, d.hi, opt)
	if d.trimEnds && !d.untrimmed {
		sc = trimScale(sc, d.ax, d.lo, d.hi)
	}
	return sc
}

// trimScale returns the linear scale sc, resolved for the values [lo, hi],
// without the major interval at an automatic end that no value reaches:
// the one the border rule adds ([scaleOptions]), past the maximum above
// zero or the minimum below it. The major unit stays the one chosen with
// that interval, so the axis ends at the first of its multiples the data
// reach. An end at zero stays, and so does an end the axis fixes and a
// minimum above zero, which the zero rule sets half the data's span below
// them and Office keeps.
//
// # Corpus evidence
//
//   - litho/pptx: chart-3d's clustered 3-D columns and 3-D bar cones,
//     whose data reach 5, run from 0 to 5 by 1 in PowerPoint, where
//     chart-bar's 2-D columns and bars over the same data run from 0 to
//     6; its 3-D column chart with a depth axis, over the same data, runs
//     from 0 to 6 by 2, 6 being the first multiple of 2 the data reach.
//     Its 3-D line, on a slide of its own, runs from 0 to 5 by 0.5, the
//     unit counted on the axis this rule leaves (trimmedEnds).
//   - openxmlsdk/pptx: Chart_3D_Column_.pptx's 3-D columns, whose data
//     reach 5, are labelled 0 to 5 by 1 by PowerPoint, the unit of the
//     axis from 0 to 6.
//   - probe, xlsx: Excel's 3-D clustered columns over data up to 4.8,
//     9.5, 47, 95 and 170 run to 6, 10, 60, 100 and 200 by 2, 5, 20, 50
//     and 50, each the first multiple of the major unit the data reach.
//     No document measures the low end of an axis of negative data,
//     where the rule drops the interval as well.
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/BusinessPerformancetest21_with_content_TP10209823.xltx,
//     Excel: the 3-D bars of charts 14 and 15 over 10.9 % to 13.0 % run
//     from 9.0 % to 13.0 % by 1.0 %, the low end a whole interval under
//     the lowest value, the high end trimmed at 13.0 %.
func trimScale(sc scale, ax *Axis, lo, hi float64) scale {
	if sc.log > 0 || !(sc.major > 0) {
		return sc
	}
	autoMin, autoMax := true, true
	if ax != nil {
		autoMin, autoMax = math.IsNaN(finite(ax.Min)), math.IsNaN(finite(ax.Max))
	}
	// A difference of two ends a rounding away from a value still
	// reaches it.
	eps := float64(1e-9 * sc.major)
	if autoMax && sc.max != 0 && sc.max-sc.major > sc.min && sc.max-sc.major >= hi-eps {
		sc.max -= sc.major
	}
	if autoMin && sc.min < 0 && sc.min+sc.major < sc.max && sc.min+sc.major <= lo+eps {
		sc.min += sc.major
	}
	return sc
}

// fitScale resolves d's scale for its current length, with as many major
// intervals as its labels leave room for.
func (rd *renderer) fitScale(d *dim) {
	if d.category {
		if d.time != nil {
			d.time.fit(d.length())
		}
		return
	}
	// Office's flat value axes end a margin past the values
	// (officeMargin); its three-dimensional ones keep the border rule and
	// trim its interval (trimScale).
	opt := scaleOptions{zero: d.zero, border: d.border, maxCount: maxAutoTicks, twentieth: d.officeScale && !d.trimEnds}
	if d.fixed != nil {
		d.sc = *d.fixed
		return
	}
	d.sc = d.auto(opt)
	if !d.labelled() {
		return
	}
	need := 0.0
	ticks := d.sc.ticks()
	// Ticks whose labels format alike are fewer intervals than they look:
	// LibreOffice caps the count so no label repeats (tdf#48041).
	same, run, prev := 0, 0, ""
	for i, v := range ticks {
		t := d.tickText(v)
		if i > 0 && t == prev {
			run++
			same = max(same, run)
		} else {
			run = 0
		}
		prev = t
	}
	for _, v := range ticks {
		b := rd.measure(d.tickText(v), d.style(), 0)
		if b == nil {
			continue
		}
		w, h := b.rotated()
		if d.vertical {
			need = math.Max(need, h)
		} else {
			need = math.Max(need, w)
		}
	}
	if d.officeScale {
		if b := rd.measure(d.tickText(ticks[0]), d.style(), 0); b != nil {
			lineH := faceLineHeight(b.lines[0], b.style.Size)
			switch {
			case d.vertical:
				h := officeLabelLine(lineH)
				length := rd.officeCountLength(d)
				switch {
				case d.autoBox:
					h = powerPointBoxLabelHeight(float64(b.style.Size))
				case rd.powerPointFlat(d):
					h, length = lineH, powerPointFlatLength(d.autoLength, lineH)
				case rd.c.PowerPoint:
					h = powerPointLabelHeight(float64(b.style.Size))
				}
				opt.maxCount = officeIntervals(length, h)
				if !d.trimEnds {
					// Office caps the data's span, not the axis
					// (officeSpanCap).
					opt.maxCount = officeLabelIntervals(length, h)
					opt.spanCap = officeSpanCap
				}
			case rd.c.PowerPoint && d.autoLength > 0:
				opt.maxCount = powerPointHorizontalIntervals(d.autoLength, rd.digitWidth(d.style()))
			default:
				length := d.length() + d.sideRoom
				if d.acrossPlot {
					length = d.counted.Width
				}
				opt.maxCount = officeHorizontalIntervals(length, lineH, rd.c.PowerPoint)
			}
			if same > 0 {
				opt.maxCount = max(1, min(opt.maxCount, len(ticks)/(same+1)))
			}
			d.sc = d.auto(opt)
			d.sc.origin = officeOrigin(d.sc)
			return
		}
	}
	if need > 0 || same > 0 {
		if need > 0 {
			opt.maxCount = numeric.ClampInt(d.length()/need, 2, math.MaxInt)
		}
		if same > 0 {
			opt.maxCount = max(2, min(opt.maxCount, len(ticks)/(same+1)))
		}
		d.sc = d.auto(opt)
	}
}

// calcUprightWrap is the share of the chart's height at which LibreOffice
// breaks a category label turned by a quarter turn: the room it gives a
// label standing upright under the axis is the chart's height, not the
// distance between the ticks (chart2's VCartesianAxis::createTextShapes,
// the label's maximum space at 90 and 270 degrees).
//
// # Corpus evidence
//
//   - probe, ods: libreoffice/ods chart2/tdf108021.ods's labels "Very
//     long name1, Very long name1, Very long name1" turned upright in
//     charts 141.7, 198.4, 255.1, 311.8 and 368.5 pt high break after
//     76.5, 120.4 and 155.6 pt, 199.6 pt, then not at all (232.1 pt):
//     limits that hold together from 0.640 to 0.700 of the height.
const calcUprightWrap = 2.0 / 3

// style returns the tick label style of d.
func (d *dim) style() TextStyle {
	if d.ax != nil {
		return d.ax.Style
	}
	return TextStyle{Size: defaultFontSize, Color: typeset.Black}
}

// tickText formats a tick value of d, divided by its axis's display unit.
func (d *dim) tickText(v float64) string {
	if d.ax != nil && d.ax.DisplayUnit > 0 {
		v /= d.ax.DisplayUnit
	}
	return formatLabel(d.format, v, d.loc)
}

// tickInk returns the colour the section of d's number format that
// formats the tick value v names ([Red], [Color10]), ok false when it
// names none. Office prints a value axis's labels in that colour; the
// text of a code without a bracket names none and is not formatted
// again.
//
// # Corpus evidence
//
//   - libreoffice/pptx: chart2/tdf137691_dataTable.pptx, PowerPoint: the
//     value axis of format "$"#,##0_);[Red]("$"#,##0) prints its four
//     negative labels, ($700,000) to ($100,000), in red (1 0 0 rg) and its
//     positive ones in the axis's grey; the data table under the plot
//     prints its negative values, of the same format, in black.
func (d *dim) tickInk(v float64) (typeset.Color, bool) {
	if !strings.Contains(d.format, "[") {
		return typeset.Color{}, false
	}
	if d.ax != nil && d.ax.DisplayUnit > 0 {
		v /= d.ax.DisplayUnit
	}
	r := formatValue(d.format, v, d.loc)
	if !r.HasColor {
		return typeset.Color{}, false
	}
	return typeset.Color{R: r.Color.R, G: r.Color.G, B: r.Color.B, A: r.Color.A}, true
}

// placeLabels lays out d's tick labels along its axis.
func (rd *renderer) placeLabels(d *dim) {
	d.labels = d.labels[:0]
	d.ticks = d.tickPositions()
	d.lineAt = d.crossPixel()
	high := d.atHighEnd()
	d.outside = -1
	if high {
		d.outside = 1
	}
	if d.ax != nil && (d.ax.Labels == LabelLow || d.ax.Labels == LabelHigh) {
		o := d.other
		if d.ax.Labels == LabelLow {
			d.lineAt = o.pixel(0)
		} else {
			d.lineAt = o.pixel(1)
		}
	}
	d.table = nil
	if t := rd.layoutDataTable(d); t != nil {
		// The data table takes the labels' place under the axis.
		d.table = t
		right := d.inner.X + d.inner.Width
		h := t.height()
		d.labels = append(d.labels, tickLabel{b: &block{w: right - t.x, h: h}, cx: (t.x + right) / 2, cy: t.top + float64(h/2)})
		return
	}
	if !d.labelled() {
		return
	}
	gap := labelSpacing
	if d.ax != nil && (d.ax.MajorTicks == TickOut || d.ax.MajorTicks == TickCross) {
		gap += tickLength
	}
	st := d.style()
	if rd.powerPointPlacedLabels(d) {
		rd.faceLines = true
		defer func() { rd.faceLines = false }()
	}
	if rd.office() && rd.c.PowerPoint {
		rd.labelLines = true
		defer func() { rd.labelLines = false }()
	}
	if rd.faceLines || rd.officeLayout() {
		gap = rd.officeLabelGap(d, st)
	}
	if len(d.levels) > 0 && d.category && !d.vertical && d.time == nil && !rd.officeLayout() {
		rd.placeLevels(d, st, gap)
		return
	}
	var items []item
	// inks holds the colour a value label's format section names, nil
	// when none names one (tickInk).
	var inks []typeset.Color
	// slot is the distance between a horizontal category axis's ticks,
	// which maxW takes a share of.
	maxW, slot := 0.0, 0.0
	switch {
	case d.time != nil:
		items = d.timeItems()
	case d.category:
		for i := 0; i < d.n && i < len(d.names); i += max(1, d.labelSkip()) {
			items = append(items, item{d.names[i], d.catFrac(float64(i))})
		}
		if !d.vertical {
			maxW = d.slotOn(d.length())
			slot = maxW
			maxW *= rd.categoryWrap(d)
			if s := math.Abs(detmath.Sin(st.Rotation * math.Pi / 180)); s > 0.5 {
				// A turned label breaks at a share of the chart's height.
				maxW = rd.page.Height * 0.4 / s
				if !rd.office() && math.Mod(math.Abs(st.Rotation), 180) == 90 {
					maxW = float64(rd.page.Height * calcUprightWrap)
				}
			}
		} else {
			maxW = d.inner.Width * 0.3
			if rd.fixed != nil {
				// Beside a placed plot area the labels take the room
				// left of the axis (chart2's VCartesianAxis for a
				// vertical category axis).
				maxW = math.Max(d.inner.X-rd.page.X-labelSpacing, maxW)
			}
		}
	default:
		ticks := d.sc.ticks()
		for i, v := range ticks {
			items = append(items, item{d.tickText(v), d.sc.frac(v)})
			if !rd.office() {
				continue
			}
			if c, ok := d.tickInk(v); ok {
				if inks == nil {
					inks = make([]typeset.Color, len(ticks))
				}
				inks[i] = c
			}
		}
	}
	breakable := d.category && (d.ax == nil || !d.ax.NoBreak)
	overlap := d.ax != nil && d.ax.Overlap
	if !breakable {
		maxW = 0
	}
	measure := func(st TextStyle, maxW float64) []*block {
		bs := make([]*block, len(items))
		for i, it := range items {
			s := st
			if i < len(inks) && inks[i].A > 0 {
				s.Color = inks[i]
			}
			bs[i] = rd.measure(it.text, s, maxW)
		}
		return bs
	}
	blocks := measure(st, maxW)
	if rd.fixed != nil && d.category && !d.vertical && st.Rotation != 0 {
		// Beside a placed plot area, a turned label longer than the room
		// under the axis loses its end for an ellipsis (chart2's
		// lcl_ResizeTextShapeToFitAvailableSpace).
		room := rd.page.Y + rd.page.Height - d.lineAt
		for i, b := range blocks {
			if b == nil {
				continue
			}
			_, h := b.rotated()
			if rd.c.PowerPoint && rd.office() {
				if t, c := rd.powerPointTruncate(items[i].text, room-rd.officeLabelGap(d, st), func(t string) *block { return rd.measure(t, st, maxW) }); c != nil {
					items[i].text, blocks[i] = t, c
				}
				continue
			}
			if t := truncateLabel(items[i].text, b.w, h-room); t != items[i].text {
				items[i].text = t
				blocks[i] = rd.measure(t, st, maxW)
			}
		}
	}
	// steps chooses Office's categories to label with their breaks
	// (officeStep), once place is defined.
	steps := rd.office() && breakable && d.time == nil && !d.vertical && maxW > 0 && st.Rotation == 0
	if breakable && !d.vertical && maxW > 0 && st.Rotation == 0 && !steps && !overlap && rd.breaksWord(items[min(1, len(items)):], blocks[min(1, len(blocks)):], st, maxW) {
		// A label whose words break inside a word keeps its words whole on
		// one line instead (chart2's VCartesianAxis::createTextShapes, after
		// lcl_hasWordBreak).
		breakable = false
		blocks = measure(st, 0)
	}
	var drawn []*block
	officeTurn := false
	place := func(blocks []*block) {
		d.labels = d.labels[:0]
		for i, it := range items {
			b := blocks[i]
			if b == nil {
				continue
			}
			w, h := b.rotated()
			p := d.pixel(it.f)
			l := tickLabel{b: b, pos: p, spill: rd.officeTimeSpills(d, b)}
			if drawn != nil {
				l.drawn = drawn[i]
			}
			// A vertical axis's labels sit beside the line, a horizontal
			// one's under or over it (LibreOffice's
			// AXIS2D_TICKLABELSPACING).
			if d.vertical {
				l.cy = p
				l.cx = d.lineAt + float64(d.outside*(gap+float64(w/2)))
			} else {
				l.cx = p
				l.cy = d.lineAt - float64(d.outside*(gap+float64(h/2)))
				if r := b.style.Rotation; d.outside < 0 && r != 0 && math.Abs(r) < 90 {
					// A turned label under the axis ends at its tick, its
					// box beside it (chart2's lcl_correctRotation_Bottom).
					a := math.Abs(r) * math.Pi / 180
					l.cx = p - math.Copysign(w/2, r)
					l.cy = d.lineAt + gap + float64(b.h/2) + float64(b.w*detmath.Sin(a)/2)
					if officeTurn {
						l.cx, l.cy = officeTurnedCentre(b, p, d.lineAt+gap)
						// A date axis's turned labels keep officePad
						// from the edge (officeTimeReserve).
						l.turned = d.time == nil
					}
				}
			}
			d.labels = append(d.labels, l)
		}
	}
	if steps {
		if d.bare > 0 {
			// Office counts and breaks the labels on the plot area before
			// they take room at its ends (officeLabelCount).
			slot = d.slotOn(d.bare)
		}
		items, blocks, breakable = rd.officeStep(d, st, rd.officeLabelCount(d, st, slot, overlap), slot)
		place(blocks)
		if overlap || !overlapping(d.labels) {
			return
		}
		// Labels free to turn that overlap turn below, a stated skip's
		// every one.
	} else {
		place(blocks)
	}
	// Labels kept whole that still overlap turn by 45 degrees, on a
	// horizontal axis whose labels are not turned already (chart2's
	// canAutoAdjustLabelPlacement and autoRotate45).
	crowded := overlapping(d.labels) || d.time != nil && rd.officeLayout() && officeTimeCrowded(d.labels)
	if rd.c.PowerPoint && rd.officeLayout() && d.ax != nil && d.ax.Kind == DateAxis && d.category {
		crowded = powerPointDatesCrowded(d)
	}
	if d.category && !d.vertical && !breakable && !overlap && st.Rotation == 0 && crowded {
		st.Rotation = 45
		blocks = measure(st, 0)
		if rd.officeLayout() && d.outside < 0 {
			officeTurn = true
			drawn = rd.officeCut(d, items, blocks, st, gap)
		}
		place(blocks)
		// A date axis's labels, and in PowerPoint text categories' too,
		// stand upright when 45 degrees leave them too close
		// (officeTimeTurns45).
		if (d.time != nil || rd.c.PowerPoint) && rd.officeLayout() && !officeTimeTurns45(d.labels) {
			st.Rotation = 90
			drawn = nil
			blocks = measure(st, 0)
			place(blocks)
		}
		if rd.officeLayout() && officeKeepsTurned(d.labels) {
			return
		}
	}
	if d.officeScale && !d.category && (rd.powerPointFlat(d) || d.autoBox || rd.officeLabelExcess(d.other) > 0 || d.roomBack && rd.officeLabelRoom(d.other) > 0) {
		// Office counts this axis at a length the category labels give
		// back, or on another plot area's, and prints every label of
		// that count (officeLabelExcess, officeCountLength,
		// powerPointFlatLength).
		return
	}
	if d.labelSkip() > 0 {
		return
	}
	d.labels = thin(d.labels, d.vertical)
}

// labelSkip returns the stated skip of d's labels, a category axis whose
// categories are text: every labelSkip-th category is labelled from the
// first, each label printed though it overlaps its neighbours, 0 when the
// file leaves the choice to the application, which thins labels that
// overlap (ECMA-376 Part 1, 21.2.2.208 tickLblSkip). Under Office's rules
// a label breaks in the room of labelSkip categories (officeStep); under
// LibreOffice's, and for labels free to turn, the width a label breaks at
// and the automatic turn of labels that overlap stay as without a skip:
// no print shows a skip beside labels free to turn. A date axis keeps its
// own count.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's clustered 3-D columns, labels "1st Qtr" to
//     "4th Qtr" in 18 pt bold Arial, 58 to 64 pt wide, explicitly unturned,
//     tickLblSkip 1: on six slides whose labels lie 23.0 to 30.7 pt apart,
//     right-angled or in perspective, PowerPoint prints all four over
//     their neighbours.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx, Excel: a label
//     for every category on each of the seventeen category axes that
//     state tickLblSkip 1, vertical axes and axes under the plot area.
func (d *dim) labelSkip() int {
	if d.ax == nil || !d.category || d.time != nil {
		return 0
	}
	return d.ax.LabelSkip
}

// officeCut shortens the labels of d, a category axis under the plot
// area whose labels Office turns by 45 degrees, when one of them is too
// long for the plot area to keep officeTurnedPlot of the chart's height
// over it: every label then keeps its first word, or the longest run of
// that word's characters that fits when the word does not, and an
// ellipsis after it that takes no room; a label of one word that fits
// stays whole. items and blocks are the labels' texts and layouts, the
// blocks replaced in place by the shortened runs; gap separates the
// labels from the axis. It returns the blocks drawn in their place, the
// runs with their ellipsis, nil for a label kept whole, and nil when no
// label is cut.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel turns the six labels "Category number one" to
//     "six" under ticks 19.65 pt apart by 45 degrees and prints them
//     whole in charts 203.28 and 290.4 pt high, plot areas 82.17 and
//     169.29 pt high; "Category..." at 145.2 pt, a plot area of 65.65 pt
//     where "Category number..." would leave 41.3 pt; "Categor..." at
//     116.16 pt, a plot area of 39.81 pt where "Category..." would leave
//     36.61 pt. The plot area keeps between 0.3152 and 0.3427 of the
//     chart's height, whatever its width (154.8 and 206.4 pt). The room
//     under the plot area, 44.04 and 47.24 pt, is that of "Categor" and
//     "Category" turned, the ellipsis left out; its dots run past the
//     place of a whole label's end by their own length.
//   - probe, xlsx: the same labels under untitled charts 116.16 and
//     145.2 pt high and titled ones 130.68 and 159.72 pt high are all
//     printed "Category...", where "Category number..." would leave the
//     plot area 0.431 of the chart's height in the untitled chart 145.2 pt
//     high and whole labels leave 0.4267 in the untitled chart 174.24 pt
//     high, printed whole: no share of the height admits the second word
//     and refuses the whole label, so a cut keeps the first word alone.
//     Labels whose first words differ in length are not measured.
func (rd *renderer) officeCut(d *dim, items []item, blocks []*block, st TextStyle, gap float64) []*block {
	room := rd.page.Y + rd.page.Height - officePad - gap - d.inner.Y - float64(rd.page.Height*officeTurnedPlot)
	fits := func(b *block) bool {
		if b == nil {
			return true
		}
		_, h := b.rotated()
		return h <= room
	}
	cut := false
	for _, b := range blocks {
		if !fits(b) {
			cut = true
			break
		}
	}
	if !cut {
		return nil
	}
	drawn := make([]*block, len(blocks))
	for i, b := range blocks {
		words := strings.Fields(items[i].text)
		if len(words) == 0 || len(words) == 1 && fits(b) {
			continue
		}
		short, text := rd.measure(words[0], st, 0), words[0]
		if !fits(short) {
			r := []rune(words[0])
			if len(r) < 2 {
				continue
			}
			for n := len(r) - 1; n >= 1; n-- {
				t := string(r[:n])
				if c := rd.measure(t, st, 0); fits(c) || n == 1 {
					short, text = c, t
					break
				}
			}
		}
		if short == nil {
			continue
		}
		blocks[i], drawn[i] = short, rd.measure(text+officeEllipsis, st, 0)
	}
	return drawn
}

// officeTurnedCentre returns the centre of the box of b, a label turned
// under a horizontal axis, that Office puts with the middle of the
// label's end over the tick at x = p and its highest corner at y = top.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel's six labels turned by 45 degrees under a
//     column chart 203.28 pt high, the longest 95.2 pt long, take
//     88.80 pt under the plot area: 6.34 pt of gap, their turned line box
//     and officePad. The baseline of each ends 2.7 to 3.5 pt right of its
//     tick, read from the outlines Excel draws, where the middle of a
//     12.2 pt line's end lies 2.4 pt left of it.
func officeTurnedCentre(b *block, p, top float64) (float64, float64) {
	w, h := b.rotated()
	a := b.style.Rotation * math.Pi / 180
	half := float64(b.h / 2)
	// The middle of the end lies half a line inside the box's corner
	// beside the tick.
	right := p + float64(half*math.Abs(detmath.Sin(a)))
	return right - math.Copysign(w/2, b.style.Rotation), top + float64(h/2)
}

// officeTurnedEdge is the least distance, in points, from the chart's
// left edge to the box of a label Office turns (officeTurnedCentre),
// which runs into the edge pad that keeps other labels officePad from
// it.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel moves the plot area of a column chart 154.8 pt
//     wide 61.64 pt right of the chart's edge for the first of six labels
//     turned by 45 degrees, "Category number one", whose turned box,
//     placed by officeTurnedCentre, then starts 1.7 pt from the edge, its
//     outline 5.16 pt.
const officeTurnedEdge = 1.7

// officeTurnedPlot is the least share of the chart's height the plot area
// keeps over category labels Office turns (officeCut): a third, inside
// the measured bounds of 0.3152 and 0.3427.
//
// # Corpus evidence
//
//   - probe, xlsx: untitled charts 145.2 and 174.24 pt high whose whole
//     labels would leave the plot area 0.312 and 0.4267 of the chart's
//     height are cut and kept whole. A share of the room under the
//     plot area's top, between 0.4366 and 0.4557, fits the same eleven
//     charts, titled and untitled.
const officeTurnedPlot = 1.0 / 3

// powerPointDatesCrowded reports the unturned labels of d, a date axis
// under a plot area, that PowerPoint turns: one wider than the axis's
// length over its categories less powerPointDateGap, whether the dates
// stand on the ticks or between them.
//
// # Corpus evidence
//
//   - probe, pptx: five dates 38.1 pt wide under area and line charts
//     2.2 to 4.4 in wide: on the ticks (crossBetween midCat) PowerPoint
//     turns them where the axis over five is 37.0 pt and keeps them level
//     at 42.7 pt, where the ticks lie 46.2 and 53.4 pt apart; between the
//     ticks it turns them at 41.5 pt and keeps them at 47.3 pt. Five names
//     41.3 pt wide on ticks 45.3 pt apart stay level: text categories keep
//     chart2's test of overlapping boxes.
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/2D_Area-O12-PPT-Charts.pptx
//     turns 68.6 pt dates on ticks 76.5 pt apart.
func powerPointDatesCrowded(d *dim) bool {
	if d.n < 1 {
		return false
	}
	room := float64(d.length()/float64(d.n)) - powerPointDateGap
	for _, l := range d.labels {
		if l.b.w > room {
			return true
		}
	}
	return false
}

// powerPointDateGap is the least room, in points, PowerPoint keeps beside
// a level date label in its share of the axis (powerPointDatesCrowded):
// inside the measured bounds of 3.4 and 4.6.
const powerPointDateGap = 4.0

// officeEllipsis ends a label Office cuts short.
const officeEllipsis = "\u2026"

// officeKeepsTurned reports labels turned by 45 degrees that Office
// prints every one of: labels whose neighbours lie at least
// officeTurnedPitch of their line apart across the text.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel prints all six labels turned by 45 degrees
//     under ticks 13.69 and 19.65 pt apart, 9.68 and 13.89 pt apart
//     across their 12.2 pt lines. No document shows a label it leaves
//     out; closer labels are thinned as LibreOffice thins them.
func officeKeepsTurned(ls []tickLabel) bool {
	for i := 1; i < len(ls); i++ {
		a, b := ls[i-1], ls[i]
		r := a.b.style.Rotation * math.Pi / 180
		across := math.Abs(float64((b.cx-a.cx)*detmath.Sin(r)) + float64((b.cy-a.cy)*detmath.Cos(r)))
		line := a.b.h / float64(max(1, len(a.b.lines)))
		if across < float64(officeTurnedPitch*line)-0.01 {
			return false
		}
	}
	return true
}

// officeTurnedPitch is the least distance across the text, in lines,
// between neighbouring turned labels that Office prints all of
// (officeKeepsTurned).
const officeTurnedPitch = 0.79

// powerPointTruncate returns s, a turned label, cut to its longest start
// that fits room points with an ellipsis after it, and its layout through
// measure; c is nil when s fits whole. A label under a plot area the file
// places loses its end so in PowerPoint, in the room from the label gap
// (officeLabelGap) to the chart's bottom edge, where chart2 cuts by an
// average character (truncateLabel).
//
// A label longer than maxLabelRunes, the most measure lays out, is cut to
// that many runes, the ellipsis included, before the search. The search
// bisects the start's length: at most 13 layouts a label (the whole
// label, log2 of maxLabelRunes, and the last start when none fitted). A
// turned label of one line is never shorter for a longer start, so
// whether a start fits falls once from true to false and the bisection
// finds the longest. A label that wraps in the measure's width may gain
// a line for a shorter start, so there the test is not monotone: the
// search returns a start that fits, not always the longest, or its first
// rune when none it tries fits.
//
// # Corpus evidence
//
//   - libreoffice/pptx: chart2/tdf116163.pptx turns its five 18 pt Arial
//     category labels by 90 degrees under a placed plot area 75.5 pt over
//     the chart's bottom edge: PowerPoint prints "Aaaa", "Bbbb…", "Ccc",
//     "Dddd…" and "Eeiie…", 42.0 to 61.0 pt long, and refuses "Ddddd…",
//     71.0 pt: a room from 61.0 to 68.0 pt, which the label gap of 11.4
//     pt leaves at 64.1.
func (rd *renderer) powerPointTruncate(s string, room float64, measure func(string) *block) (string, *block) {
	fits := func(b *block) bool {
		if b == nil {
			return true
		}
		_, h := b.rotated()
		return h <= room
	}
	r := []rune(s)
	if len(r) <= maxLabelRunes {
		if fits(measure(s)) {
			return s, nil
		}
	} else {
		r = r[:maxLabelRunes-1]
	}
	if len(r) < 2 {
		return s, nil
	}
	// lo fits or is the shortest start kept; hi is known not to fit, or
	// is past the runes kept.
	lo, hi := 1, len(r)
	if len([]rune(s)) > len(r) {
		hi = len(r) + 1
	}
	var best *block
	for lo < hi-1 {
		mid := lo + (hi-lo)/2
		if c := measure(string(r[:mid]) + officeEllipsis); fits(c) {
			lo, best = mid, c
		} else {
			hi = mid
		}
	}
	t := string(r[:lo]) + officeEllipsis
	if best == nil {
		best = measure(t)
	}
	return t, best
}

// truncateLabel shortens s, w points wide, by excess points as chart2
// does: as many characters of the average width as cover the excess, and
// one more, then three for an ellipsis, which follows what is left when
// that is more than three characters. The count truncates towards zero,
// so a label that fits by less than a character's width still loses one
// (chart2's integer division in lcl_ResizeTextShapeToFitAvailableSpace).
func truncateLabel(s string, w, excess float64) string {
	r := []rune(s)
	if len(r) == 0 || !numeric.Positive(w) || math.IsNaN(excess) {
		return s
	}
	avg := w / float64(len(r))
	remove := int(math.Max(-1, excess/avg)) + 1
	if remove <= 0 {
		return s
	}
	n := len(r) - remove - 3
	if n < 0 {
		n = min(3, len(r))
	}
	if n > 3 {
		return string(r[:n]) + "..."
	}
	return string(r[:n])
}

// overlapping reports neighbouring labels of a horizontal axis whose boxes
// overlap.
func overlapping(ls []tickLabel) bool {
	for i := 1; i < len(ls); i++ {
		if labelsOverlap(ls[i-1], ls[i]) {
			return true
		}
	}
	return false
}

// labelsOverlap reports two labels of a horizontal axis, turned alike,
// whose turned boxes overlap: their distance along the text and across it
// is less than their half sizes (chart2's doesOverlap tests the turned
// shapes, not their bounding boxes).
func labelsOverlap(a, b tickLabel) bool {
	r := a.b.style.Rotation * math.Pi / 180
	dx, dy := b.cx-a.cx, b.cy-a.cy
	along := math.Abs(float64(dx*detmath.Cos(r)) - float64(dy*detmath.Sin(r)))
	across := math.Abs(float64(dx*detmath.Sin(r)) + float64(dy*detmath.Cos(r)))
	return along < float64((a.b.w+b.b.w)/2)-0.01 && across < float64((a.b.h+b.b.h)/2)-0.01
}

// breaksWord reports a label whose layout in blocks, at most maxW wide,
// breaks a word across lines: a word wider than maxW alone.
func (rd *renderer) breaksWord(items []item, blocks []*block, st TextStyle, maxW float64) bool {
	for i, b := range blocks {
		if b == nil || len(b.lines) < 2 {
			continue
		}
		for w := range strings.FieldsSeq(items[i].text) {
			if wb := rd.measure(w, st, 0); wb != nil && wb.w > maxW+0.01 {
				return true
			}
		}
	}
	return false
}

// thin drops labels that overlap the previous one kept, keeping every
// k-th label as LibreOffice does when they do not fit.
func thin(ls []tickLabel, vertical bool) []tickLabel {
	if len(ls) < 2 {
		return ls
	}
	overlaps := func(a, b tickLabel) bool {
		if vertical {
			_, ah := a.b.rotated()
			_, bh := b.b.rotated()
			return math.Abs(a.cy-b.cy) < float64((ah+bh)/2)-0.01
		}
		return labelsOverlap(a, b)
	}
	for step := 1; step < len(ls); step++ {
		ok := true
		for i := step; i < len(ls); i += step {
			if overlaps(ls[i-step], ls[i]) {
				ok = false
				break
			}
		}
		if ok {
			if step == 1 {
				return ls
			}
			var out []tickLabel
			for i := 0; i < len(ls); i += step {
				out = append(out, ls[i])
			}
			return out
		}
	}
	// Only the first label fits.
	return ls[:1]
}

// grids draws d's gridlines across inner.
func (rd *renderer) grids(d *dim, inner typeset.Rect) {
	if d.ax == nil {
		return
	}
	draw := func(fs []float64, s *Stroke) {
		for _, f := range fs {
			p := d.pixel(f)
			if d.vertical {
				rd.add(line(inner.X, p, inner.X+inner.Width, p, s))
			} else {
				rd.add(line(p, inner.Y, p, inner.Y+inner.Height, s))
			}
		}
	}
	if d.ax.MinorGrid != nil && !d.category {
		var fs []float64
		for _, v := range d.sc.minorTicks() {
			fs = append(fs, d.sc.frac(v))
		}
		draw(fs, d.ax.MinorGrid)
	}
	if d.ax.MajorGrid != nil {
		draw(d.ticks, d.ax.MajorGrid)
	}
}

// axisLine draws d's axis line and tick marks. Under the projection pj of
// a three-dimensional plot, nil for a flat one, the line runs along the
// projected edge of the front plane and each tick mark keeps its length
// and direction on the page from the point it marks.
func (rd *renderer) axisLine(d *dim, pj *projection) {
	if !d.visible() || d.ax == nil {
		return
	}
	at := d.lineAt
	// mark returns the page point of the axis line at position p along d.
	mark := func(p float64) typeset.Point {
		x, y := p, at
		if d.vertical {
			x, y = at, p
		}
		if pj == nil {
			return typeset.Point{X: x, Y: y}
		}
		return pj.at(x, y, 0)
	}
	var a, b typeset.Point
	if d.vertical {
		a, b = mark(d.inner.Y), mark(d.inner.Y+d.inner.Height)
	} else {
		a, b = mark(d.inner.X), mark(d.inner.X+d.inner.Width)
	}
	rd.add(line(a.X, a.Y, b.X, b.Y, d.ax.Line))
	if d.ax.Line == nil {
		return
	}
	tick := func(fs []float64, kind TickMark, length float64) {
		out, in := 0.0, 0.0
		switch kind {
		case TickOut:
			out = length
		case TickIn:
			in = length
		case TickCross:
			out, in = length, length
		case TickNone:
			return
		}
		for _, f := range fs {
			m := mark(d.pixel(f))
			if d.vertical {
				rd.add(line(m.X-float64(d.outside*in), m.Y, m.X+float64(d.outside*out), m.Y, d.ax.Line))
			} else {
				rd.add(line(m.X, m.Y+float64(d.outside*in), m.X, m.Y-float64(d.outside*out), d.ax.Line))
			}
		}
	}
	tick(d.ticks, d.ax.MajorTicks, tickLength)
	var fs []float64
	if d.category {
		// A category axis's minor ticks halve its major intervals
		// (chart2's category axis subdivides each interval once).
		for i := 1; i < len(d.ticks); i++ {
			fs = append(fs, (d.ticks[i-1]+d.ticks[i])/2)
		}
	} else {
		for _, v := range d.sc.minorTicks() {
			fs = append(fs, d.sc.frac(v))
		}
	}
	tick(fs, d.ax.MinorTicks, minorTickLength)
	if pj == nil {
		for _, sp := range d.seps {
			rd.add(line(sp.pos, at, sp.pos, at-float64(d.outside*sp.length), d.ax.Line))
		}
	}
}

// titleBlock lays out d's axis title, nil for none.
func (rd *renderer) titleBlock(d *dim) *block {
	if d.ax == nil || d.ax.Title == nil || d.ax.Deleted {
		return nil
	}
	st := d.ax.Title.Style
	if d.vertical && st.Rotation == 0 && !d.ax.Title.Upright {
		st.Rotation = 90
	}
	maxW := rd.page.Width * 0.8
	if d.vertical {
		maxW = rd.page.Height * 0.8
		if rd.officeLayout() {
			maxW = rd.page.Height * officeSideTitleWrap
			if st.Rotation == 0 {
				// An unturned title's lines run across the page
				// (officeTitleReach).
				maxW = rd.page.Width * officeTitleReach
			}
		}
	}
	if d.ax.Title.Blank {
		// A letter measures the one line the title keeps; nothing draws
		// it (axisTitle).
		return rd.measure("X", st, maxW)
	}
	if d.vertical && d.ax.Title.Stacked {
		// A stacked title's columns run down the page as far as a line of
		// a turned one runs (officeSideTitleWrap).
		st.Rotation = 0
		return rd.stackLetters(d.ax.Title.Text, st, float64(rd.page.Height*officeSideTitleWrap))
	}
	if d.ax.Title.Stacked && rd.office() {
		// Under or over the plot area its columns reach down the page as
		// far as an unturned title beside it reaches across
		// (officeTitleReach).
		st.Rotation = 0
		return rd.stackLetters(d.ax.Title.Text, st, float64(rd.page.Height*officeTitleReach))
	}
	return rd.measure(d.ax.Title.Text, st, maxW)
}

// reserveTitles takes the room of the axis titles from avail, as
// LibreOffice's createAxisTitleShapes2D does.
func (rd *renderer) reserveTitles(avail typeset.Rect, dims ...*dim) typeset.Rect {
	for _, d := range dims {
		b := rd.titleBlock(d)
		if b == nil {
			continue
		}
		w, h := b.rotated()
		w += float64(2 * titleHPad * b.style.Size)
		h += float64(2 * titleVPad * b.style.Size)
		high := d.atHighEnd()
		if rd.officeLayout() {
			room := officeTitleRoom(d, b) + 3*officeAxisTitlePad
			if d.vertical {
				avail.Width -= room
				if !high {
					avail.X += room
				}
			} else {
				avail.Height -= room
				if high {
					avail.Y += room
				}
			}
			continue
		}
		if d.vertical {
			avail.Width -= w + yTitleDistance
			if !high {
				avail.X += w + yTitleDistance
			}
		} else {
			avail.Height -= h + xTitleDistance
			if high {
				avail.Y += h + xTitleDistance
			}
		}
	}
	return avail
}

// axisTitle draws d's title beside ext, the plot area with its axis
// labels, as LibreOffice's changePositionOfAxisTitle places it; plot is
// the plot area, the box of a three-dimensional plot's projection inside.
func (rd *renderer) axisTitle(d *dim, ext, plot typeset.Rect) {
	b := rd.titleBlock(d)
	if b == nil || d.ax.Title.Blank {
		return
	}
	w, h := b.rotated()
	w += float64(2 * titleHPad * b.style.Size)
	h += float64(2 * titleVPad * b.style.Size)
	dx, dy := float64(layoutDistance*rd.page.Width), float64(layoutDistance*rd.page.Height)
	// along spans the title's axis; Office centres the title on the plot
	// area, LibreOffice on the plot area with its axis labels.
	along := ext
	office := rd.officeLayout()
	if office {
		along = d.inner
		if d.span.Width > 0 || d.span.Height > 0 {
			along = d.span
		}
	}
	var cx, cy float64
	if d.vertical {
		cy = along.Y + float64(along.Height/2)
		gap := dx + float64(w/2)
		if office {
			gap = officeAxisTitlePad + float64(officeTitleRoom(d, b)/2)
		}
		if d.outside > 0 {
			cx = ext.X + ext.Width + gap
		} else {
			cx = ext.X - gap
		}
	} else {
		cx = along.X + float64(along.Width/2)
		gap := dy + float64(h/2)
		if office {
			gap = officeAxisTitlePad + float64(officeTitleRoom(d, b)/2)
			if b.cols != nil {
				// The lead stands between the labels and the columns.
				gap += officeStackedTitleLead / 2
			}
		}
		if d.outside > 0 {
			cy = ext.Y - gap
		} else {
			cy = ext.Y + ext.Height + gap
		}
	}
	cx = math.Max(rd.page.X+float64(w/2), math.Min(cx, rd.page.X+rd.page.Width-float64(w/2)))
	cy = math.Max(rd.page.Y+float64(h/2), math.Min(cy, rd.page.Y+rd.page.Height-float64(h/2)))
	if office && d.vertical {
		// Office keeps the title's top officeSideTitleInset under the
		// plot area's, out of the chart's bottom if it must.
		_, th := b.rotated()
		cy = math.Max(along.Y+float64(along.Height/2), plot.Y+officeSideTitleInset+float64(th/2))
	}
	rd.frame(typeset.Rect{X: cx - float64(w/2), Y: cy - float64(h/2), Width: w, Height: h}, d.ax.Title.Frame)
	rd.emit(b.draw(cx, cy, alignCenter)...)
}
