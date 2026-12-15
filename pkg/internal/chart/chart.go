package chart

import (
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// Chart is one chart as a reader found it: its title, its legend, its plot
// area with the chart groups, their series and the axes, and the formats of
// every part. A reader resolves what the file leaves to the application, the
// automatic colours, line widths and text properties included, so the
// renderer draws the model without knowing the file format.
//
// A Chart is read-only once a reader returns it and safe for concurrent
// [Render] calls.
type Chart struct {
	// Title is the main title, nil for none.
	Title *Title
	// Subtitle is the OpenDocument subtitle drawn under the title, nil for
	// none (ODF 1.3 Part 3, 11.2.3 chart:subtitle).
	Subtitle *Title
	// Legend is the legend, nil for none.
	Legend *Legend
	// Groups are the chart groups of the plot area in drawing order: a bar
	// group and a line group share the plot area of a combined chart. The
	// first group decides the plot area's layout.
	Groups []*Group
	// Axes are the axes of the plot area. A group names its axes by index.
	Axes []*Axis
	// PlotLayout, when set, places the plot area where the file says
	// instead of in the space the title and legend leave.
	PlotLayout *ManualLayout
	// DataTable, when set, draws the series' values in a table under the
	// plot area, in place of the category axis's labels.
	DataTable *DataTable
	// Area is the chart area's fill and border, PlotArea the plot area's
	// (the wall of a two-dimensional chart).
	Area, PlotArea Frame
	// RoundedCorners rounds the corners of the chart area's fill and
	// border (ECMA-376 Part 1, 21.2.2.156 roundedCorners).
	RoundedCorners bool
	// View3D, when set, draws the groups marked [Group.ThreeD] in three
	// dimensions, seen as it says; nil draws every group flat.
	View3D *View3D
	// Floor, SideWall and BackWall are the fill and border of the floor
	// and walls of a three-dimensional plot (ECMA-376 Part 1, 21.2.2.69
	// floor, 21.2.2.171 sideWall, 21.2.2.11 backWall).
	Floor, SideWall, BackWall Frame
	// Palette lists the automatic colours of series and, in a group with
	// VaryColors, of points, used in order for an item with no fill of its
	// own.
	Palette []typeset.Color
	// PaletteCycleTint darkens the automatic colours of the first cycles
	// through Palette and lightens those of the last, as Office does when
	// series outnumber its six accent colours (ECMA-376 Part 1, 21.2.2.202
	// style).
	PaletteCycleTint bool
	// Resolver, when set, supplies the values of a series whose file holds
	// no cache, from its range reference.
	Resolver Resolver
	// Cells, when set, reads the values of a range from the cells of the
	// document the chart is drawn in, ahead of the file's cache: a
	// spreadsheet application draws a chart from its book's cells, the
	// cache being what it last saw. A range Cells returns nil for keeps
	// its cache.
	Cells Resolver
	// CellGrid, when set, reads a range of rows and columns from the cells
	// of the document the chart is drawn in, row by row, nil when it
	// cannot: the categories of several levels a spreadsheet application
	// draws from its book's cells ([Data.Levels]).
	CellGrid func(ref string) [][]Value
	// VisibleOnly reports a chart that plots the visible cells of its
	// ranges alone (ECMA-376 Part 1, 21.2.2.143 plotVisOnly).
	VisibleOnly bool
	// Blanks says how the series draw a point their data leave blank; the
	// reader resolves the file's default. Each kind of group reads it as
	// its application does ([renderer.blanks]).
	Blanks Blanks
	// OmitHidden leaves out a series whose values range names cells that
	// [Chart.Cells] gives none of, all of them hidden, as Calc leaves a
	// series on hidden rows out of the plot and the legend.
	OmitHidden bool
	// Pivot reports a chart drawn from a pivot table (ECMA-376 Part 1,
	// 21.2.2.142 pivotSource), whose data are the table's, not the cells
	// its ranges name.
	Pivot bool
	// FormatResolver, when set, returns the number format code of the
	// first cell of a range reference, "" for General, and false when it
	// cannot: the source format of an axis linked to its source.
	FormatResolver func(ref string) (string, bool)
	// Locale is the locale the chart's numbers are written in, unless a
	// number format names its own; the zero Locale writes en-US's.
	Locale models.Locale
	// Notice, when set, is a text drawn over the middle of the chart in
	// its frame, at most two thirds of the chart's width, over the plot
	// area and its axes: the reader's note that it does not draw the
	// chart's kind.
	Notice *Title
	// Warnings lists what the reader did not carry into the model.
	Warnings []typeset.Warning
	// Rules names the application whose automatic layout and value-axis
	// scale [Render] follows where the file leaves them to it.
	Rules Rules
	// Office2016 marks a chart of the kinds Office 2016 added
	// (MS-ODRAWXML, 2.24.3 chartex), which under [OfficeRules] keep their
	// own distances beside the value axis and right of the plot area.
	Office2016 bool
	// Word marks a chart of a Word document, which under [OfficeRules]
	// takes Word's legend keys where Excel's and PowerPoint's differ.
	Word bool
	// PowerPoint marks a chart of a presentation, which under
	// [OfficeRules] counts the intervals of a value axis drawn across the
	// chart as PowerPoint does, where Excel's count differs.
	PowerPoint bool
	// Surface marks a chart whose file holds a surface chart group
	// (ECMA-376 Part 1, 21.2.2.203 surfaceChart, and surface3DChart; ODF
	// 1.3 Part 3, 19.15 chart:class chart:surface). Only [AltText] reads
	// it: an OOXML surface group is a [Surface] group of Groups, an ODF
	// one is left out of them.
	Surface bool
	// PivotSource names the pivot table an OpenDocument chart draws
	// (LibreOffice's loext:data-pilot-source on chart:chart), "" for none.
	// The renderer does not read it: the converter that holds the pivot
	// tables resolves it into [Chart.FieldButtons].
	PivotSource string
	// FieldButtons, when set, marks a chart drawn from a pivot table, on
	// which LibreOffice draws the table's field buttons and keeps its
	// legend at least [pivotLegendWidth] and [pivotLegendHeight] of the
	// chart. Only LibreOffice's rules read it.
	FieldButtons *FieldButtons
}

// FieldButtons are the field buttons LibreOffice draws on a chart drawn
// from a pivot table: the page fields in a band across the chart's top,
// the row fields in a band across its bottom, the column fields and the
// data field above the legend's entries.
type FieldButtons struct {
	Page, Row, Legend []FieldButton
}

// FieldButton is one field button of a pivot chart.
type FieldButton struct {
	// Label is the text the button shows.
	Label string
	// Data marks the button of the pivot table's data field: lighter, and
	// without a drop-down arrow.
	Data bool
	// Filtered draws the drop-down arrow blue: the field hides some of its
	// members.
	Filtered bool
}

// Rules is the application whose automatic chart layout a [Chart] follows.
// Both rule sets read the same model; they differ in the distances around
// the title, the legend and the plot area, the height of a line of chart
// text and the number of intervals of an automatic value axis.
type Rules uint8

// The rule sets.
const (
	// LibreOfficeRules lays the chart out and scales its value axes as
	// LibreOffice's chart2 does: the rules of an OpenDocument chart.
	LibreOfficeRules Rules = iota
	// OfficeRules lays a two-dimensional cartesian chart out and scales
	// its vertical value axis as Microsoft Office does: the rules of a
	// DrawingML chart part, and a flat pie or doughnut without data
	// labels. Labelled and three-dimensional pies, radar charts,
	// three-dimensional plots and a plot area the file places keep
	// LibreOffice's layout.
	OfficeRules
)

// Kind is the chart type of a [Group].
type Kind uint8

// The chart kinds.
const (
	// Bar draws a bar per point: vertical columns, or horizontal bars with
	// [Group.Horizontal] (ECMA-376 Part 1, 21.2.2.16 barChart).
	Bar Kind = iota
	// Line joins the points of a series with a line (21.2.2.97 lineChart).
	Line
	// Area fills under the line of a series (21.2.2.5 areaChart).
	Area
	// Pie draws the points of the first series as sectors (21.2.2.141
	// pieChart).
	Pie
	// Doughnut is a pie with a hole, each series a ring (21.2.2.50
	// doughnutChart).
	Doughnut
	// Scatter places points by their x and y values (21.2.2.161
	// scatterChart).
	Scatter
	// Bubble is a scatter chart whose points are circles sized by a third
	// value (21.2.2.20 bubbleChart).
	Bubble
	// Radar draws each series as a polygon around the centre (21.2.2.153
	// radarChart).
	Radar
	// Unsupported is a chart kind the renderer does not draw, as a
	// funnel or a box and whisker chart of Office 2016 (MS-ODRAWXML,
	// 2.24.3.53 ST_SeriesLayout): its axes are drawn, scaled to its last
	// series alone, its categories on the ticks, and no series; its
	// legend keys are circles.
	Unsupported
	// Waterfall draws the points of a series as floating columns, each
	// starting where the running total of the points before it ends, and
	// its subtotal points as columns from the axis (MS-ODRAWXML, 2.24.4.21
	// ST_SeriesLayout waterfall).
	Waterfall
	// BoxWhisker draws the values of each category of a series as a box
	// from their low to their high quartile with whiskers to their
	// extremes ([Series.Box]; MS-ODRAWXML, 2.24.4.21 ST_SeriesLayout
	// boxWhisker).
	BoxWhisker
	// Funnel draws the points of its first series as bars from the top
	// down, each centred across the plot area and as wide as its value is
	// of the greatest (MS-ODRAWXML, 2.24.4.21 ST_SeriesLayout funnel).
	Funnel
	// Treemap draws the points of its first series as rectangles that
	// fill the plot area, each as large as its value, nested in their
	// parents' ([Series.Hierarchy]; MS-ODRAWXML, 2.24.4.21
	// ST_SeriesLayout treemap).
	Treemap
	// Sunburst draws the points of its first series as sectors of rings
	// around a hole, a ring a level of their parents ([Series.Hierarchy];
	// MS-ODRAWXML, 2.24.4.21 ST_SeriesLayout sunburst).
	Sunburst
	// Surface draws the values of its series as a surface over a grid,
	// the categories across and the series one behind the other, its
	// faces filled by bands of value, each band a major interval of the
	// value axis (ECMA-376 Part 1, 21.2.2.203 surfaceChart, and
	// surface3DChart). It is always seen through a projection: a
	// two-dimensional surface chart, a contour, is the surface seen from
	// straight above.
	Surface
)

// String returns the kind's name, as warnings spell it.
func (k Kind) String() string {
	switch k {
	case Bar:
		return "bar"
	case Line:
		return "line"
	case Area:
		return "area"
	case Pie:
		return "pie"
	case Doughnut:
		return "doughnut"
	case Scatter:
		return "scatter"
	case Bubble:
		return "bubble"
	case Radar:
		return "radar"
	case Unsupported:
		return "unsupported"
	case Waterfall:
		return "waterfall"
	case BoxWhisker:
		return "box and whisker"
	case Funnel:
		return "funnel"
	case Treemap:
		return "treemap"
	case Sunburst:
		return "sunburst"
	case Surface:
		return "surface"
	}
	return "unknown"
}

// Grouping says how the series of a bar, line or area group combine
// (ECMA-376 Part 1, 21.2.3.17 ST_Grouping; ODF 1.3 Part 3, 20.15
// chart:stacked and 20.14 chart:percentage).
type Grouping uint8

// The groupings.
const (
	// Clustered draws the series side by side, or over each other for
	// lines and areas: Office's "clustered" and "standard".
	Clustered Grouping = iota
	// Stacked adds each series to the ones before it.
	Stacked
	// PercentStacked stacks the series and scales each category to 100%.
	PercentStacked
)

// Blanks is how a chart draws a point whose data are blank (ECMA-376
// Part 1, 21.2.2.42 dispBlanksAs and 21.2.3.10 ST_DispBlanksAs; ODF 1.3
// Part 3, 20.67 chart:treat-empty-cells).
type Blanks uint8

// The ways to draw a blank point.
const (
	// BlanksGap leaves the point out: a line stops at it, no bar is drawn
	// (gap, leave-gap).
	BlanksGap Blanks = iota
	// BlanksZero draws the point as the value 0 (zero, use-zero).
	BlanksZero
	// BlanksSpan joins the points on either side with the series' line
	// (span, ignore).
	BlanksSpan
)

// Group is one chart group of the plot area: series of one kind drawn
// against the same axes.
type Group struct {
	Kind Kind
	// Stock marks a Line group the file states as a stock chart
	// (ECMA-376 Part 1, 21.2.2.198 stockChart; ODF 1.3 Part 3, 19.15
	// chart:class chart:stock), drawn as a line chart. Only [AltText]
	// reads it.
	Stock bool
	// Horizontal draws a bar group's bars along the x direction, the
	// category axis vertical (ECMA-376 Part 1, 21.2.2.17 barDir bar).
	Horizontal bool
	Grouping   Grouping
	// VaryColors gives every point of a single-series group its own
	// automatic colour, as pies do (21.2.2.227 varyColors).
	VaryColors bool
	// GapWidth is the space between two categories' bars as a percentage
	// of a bar's width, 150 by default (21.2.2.75 gapWidth). Overlap is how
	// much the bars of one category overlap, from -100 (a bar's width
	// apart) to 100 (on top of each other) (21.2.2.131 overlap).
	GapWidth, Overlap float64
	// HoleSize is a doughnut's hole diameter as a percentage of the outer
	// diameter (21.2.2.82 holeSize).
	HoleSize float64
	// FirstSliceAngle is the angle in degrees, clockwise from twelve
	// o'clock, at which a pie's first sector starts (21.2.2.68
	// firstSliceAng).
	FirstSliceAngle float64
	// CounterClockwise draws a pie's sectors counter-clockwise, as an
	// OpenDocument pie with a reversed angle axis does.
	CounterClockwise bool
	// BubbleScale is the size of the largest bubble as a percentage of the
	// default, 100 by default (21.2.2.21 bubbleScale).
	BubbleScale float64
	// BubbleWidth sizes a bubble's diameter, not its area, in proportion to
	// its size (ECMA-376 Part 1, 21.2.2.164 sizeRepresents w).
	BubbleWidth bool
	// NegativeBubbles draws the bubbles of negative size, as large as
	// their size without its sign and filled with their series' Invert
	// (ECMA-376 Part 1, 21.2.2.185 showNegBubbles). Without it they are
	// left out.
	NegativeBubbles bool
	// Filled draws a radar group's polygons filled (21.2.3.37
	// ST_RadarStyle filled).
	Filled bool
	// ThreeD marks a group the file draws in three dimensions. With
	// [Chart.View3D] set, a bar, line, area or pie group is drawn as a
	// projection; any other group, or every group without a view, is
	// drawn as its two-dimensional kind.
	ThreeD bool
	// Rows puts a three-dimensional group's series one behind the other,
	// each in its own row along the depth axis, the first in front
	// (ECMA-376 Part 1, 21.2.3.17 ST_Grouping standard on a 3-D chart).
	Rows bool
	// Shape is the solid a three-dimensional bar group draws its bars as
	// (21.2.2.162 shape), where a series states none of its own
	// ([Series.Shape]).
	Shape BarShape
	// GapDepth is the depth between the rows of a three-dimensional
	// group, as a percentage of a bar's depth, 150 by default (21.2.2.74
	// gapDepth).
	GapDepth float64
	// ZAxis indexes [Chart.Axes]: the series axis whose labels name a
	// three-dimensional group's rows, -1 for none.
	ZAxis int
	// XAxis and YAxis index [Chart.Axes]: the category (or x value) axis
	// and the value axis. -1 for none, as a pie has.
	XAxis, YAxis int
	Series       []*Series
	// Labels are the data labels the group's series inherit.
	Labels Labels
	// HighLow, when set, draws a line group's high-low lines: at each
	// category, a line from the lowest of its series' values to the
	// highest (ECMA-376 Part 1, 21.2.2.80 hiLowLines).
	HighLow *Stroke
	// DropLines, when set, draws a line group's drop lines: at each
	// category, a line from the highest of its series' points down to the
	// category axis (ECMA-376 Part 1, 21.2.2.53 dropLines).
	DropLines *Stroke
	// OfPie, when set, draws a pie group as a pie of pie or a bar of pie:
	// the points it splits off are drawn in a second plot beside the pie,
	// which shows them as one sector (ECMA-376 Part 1, 21.2.2.126
	// ofPieChart).
	OfPie *OfPie
	// UpDown, when set, draws a line group's up-down bars: at each
	// category, a bar from the first series' value to the last's
	// (21.2.2.218 upDownBars).
	UpDown *UpDownBars
	// Wireframe draws a surface group as lines, each band's in its colour,
	// with no fill (ECMA-376 Part 1, 21.2.2 wireframe).
	Wireframe bool
	// Bands are the formats of a surface group's bands, by index from the
	// lowest (21.2.2.13 bandFmt); a band it does not list, or whose frame
	// sets nothing, takes the automatic one.
	Bands []Frame
}

// OfPie is how a pie of pie or bar of pie splits its points and draws the
// second plot (ECMA-376 Part 1, 21.2.2.126 ofPieChart).
type OfPie struct {
	// Bar draws the second plot as a stacked bar, else as a pie
	// (ofPieType).
	Bar bool
	// Split says which points go to the second plot, with SplitAt
	// (splitType, splitPos).
	Split   OfPieSplit
	SplitAt float64
	// Custom lists the 0-based indices of the points a custom split sends
	// to the second plot (custSplit secondPiePt).
	Custom []int
	// SecondSize is the size of the second plot in percent of the pie's,
	// 5 to 200 (secondPieSize).
	SecondSize float64
	// Lines, when set, joins the sector of the split points to the second
	// plot (serLines).
	Lines *Stroke
}

// OfPieSplit is how an [OfPie] chooses the points of its second plot
// (ECMA-376 Part 1, 21.2.3 ST_SplitType).
type OfPieSplit uint8

// The splits.
const (
	// SplitPosition sends the last SplitAt points.
	SplitPosition OfPieSplit = iota
	// SplitValue sends the points whose value is below SplitAt.
	SplitValue
	// SplitPercent sends the points below SplitAt percent of the total.
	SplitPercent
	// SplitCustom sends the points [OfPie.Custom] lists.
	SplitCustom
)

// UpDownBars are the up-down bars of a line group (ECMA-376 Part 1,
// 21.2.2.218 upDownBars).
type UpDownBars struct {
	// GapWidth is the space between two categories' bars as a percentage
	// of a bar's width, 150 by default (21.2.2.75 gapWidth).
	GapWidth float64
	// Up is the frame of a bar whose last value is not below its first
	// (21.2.2.219 upBars), Down of one whose last value is below it
	// (21.2.2.51 downBars).
	Up, Down Frame
}

// Series is one data series.
type Series struct {
	// Index orders the series for the automatic colours and markers
	// (ECMA-376 Part 1, 21.2.2.84 idx).
	Index int
	// Shape is the solid the series' bars are drawn as in a
	// three-dimensional bar group: its own (21.2.2.162 shape), else its
	// group's.
	Shape BarShape
	// Name is the series' name, as the legend shows it.
	Name string
	// NameRef is the range the series' name comes from, as written, ""
	// for a name the file states itself; [Chart.Cells] reads it ahead of
	// Name.
	NameRef string
	// Unnamed marks a Name the reader gives a series its file does not
	// name, as the application names it ("Series1", "Column B"); only
	// [AltText] reads it.
	Unnamed bool
	// Categories are the category labels, or the x values of a scatter or
	// bubble series; Values the values, or the y values; Sizes the bubble
	// sizes.
	Categories, Values, Sizes Data
	// Fill is the area fill of bars, areas, sectors and bubbles, nil for
	// the automatic colour.
	Fill *Paint
	// Border is the outline of bars, areas, sectors and bubbles, and the
	// line of a line, scatter or radar series. nil takes the automatic
	// line: none for filled series, a line in the automatic colour for
	// lines.
	Border *Stroke
	// Invert, when set, fills the bars whose value is negative in place of
	// Fill, outlined in black when the series has no outline (ECMA-376
	// Part 1, 21.2.2.86 invertIfNegative; officeInvertBorder), and the
	// bubbles of negative size a group draws ([Group.NegativeBubbles]).
	Invert *Paint
	// Marker is the symbol drawn at each point of a line, scatter or radar
	// series.
	Marker Marker
	// Smooth draws a line series as a curve through its points.
	Smooth bool
	// Step draws a line series as steps between its points, when not
	// StepNone; it takes precedence over Smooth.
	Step Step
	// Explosion moves a pie's sectors out from the centre by a percentage
	// of the radius (21.2.2.61 explosion).
	Explosion float64
	// Labels are the series' data labels.
	Labels Labels
	// Points override the format of single points.
	Points []Point
	// NoLegend leaves the series out of the legend.
	NoLegend bool
	// Trendlines are the regression curves drawn over the series.
	Trendlines []Trendline
	// ErrorBars are the series' error bars, of the values and, on a
	// scatter series, of the x values.
	ErrorBars []ErrorBars
	// Bins, when set, draws the series as a histogram: its values are
	// counted into bins, which become the series' categories and values
	// (MS-ODRAWXML, 2.24.3.5 CT_Binning).
	Bins *Binning
	// Arrange gathers and orders the points before they are drawn.
	Arrange Arrangement
	// Subtotals are the indices of a waterfall series' points that are
	// totals: their columns stand on the axis and the running total
	// restarts from their value (MS-ODRAWXML, 2.24.3.90 CT_Subtotals).
	Subtotals []int
	// Connector, when set, joins the end of each column of a waterfall
	// series to the start of the next (MS-ODRAWXML, 2.24.3.83
	// CT_SeriesElementVisibilities connectorLines).
	Connector *Stroke
	// Box is how a box and whisker series draws its boxes, nil for the
	// defaults: inclusive quartiles, nothing but the boxes and whiskers.
	Box *Box
	// Hierarchy holds the parents of a treemap or sunburst series' points,
	// nil for points without parents.
	Hierarchy *Hierarchy

	// samples are the sorted values of each category of a box and
	// whisker series, which [Render] gathers before it draws.
	samples [][]float64
}

// TrendKind is the regression a [Trendline] fits (ECMA-376 Part 1,
// 21.2.3.51 ST_TrendlineType; ODF 1.3 Part 3, 20.86 chart:regression-type).
type TrendKind uint8

// The trendline kinds.
const (
	TrendLinear TrendKind = iota
	TrendExponential
	TrendLogarithmic
	TrendPolynomial
	TrendPower
	TrendMovingAverage
)

// MovingType is how a moving average places its points (ODF 1.3 Part 3,
// 20.86.1 chart:regression-moving-type).
type MovingType uint8

// The moving average types.
const (
	// MovingPrior averages each point with the points before it, at the
	// point's x.
	MovingPrior MovingType = iota
	// MovingCentral averages the same windows, placed at the middle
	// point's x.
	MovingCentral
	// MovingAveragedAbscissa places each average at the average x of its
	// window.
	MovingAveragedAbscissa
)

// Trendline is a regression curve fitted to a series' points: x is a
// scatter series' x value, or a category's 1-based index (ECMA-376 Part 1,
// 21.2.2.211 trendline; ODF 1.3 Part 3, 11.15 chart:regression-curve).
type Trendline struct {
	Kind TrendKind
	// Order is a polynomial's degree, 2 to 6.
	Order int
	// Period is a moving average's window, at least 2.
	Period int
	Moving MovingType
	// Forward and Backward extend the curve past the greatest and the
	// least x, in x units.
	Forward, Backward float64
	// Intercept, when HasIntercept, forces the curve through (0,
	// Intercept): a linear, polynomial or exponential fit.
	Intercept    float64
	HasIntercept bool
	// Name is the legend entry's text; "" takes the kind's name and the
	// series' ("Linear (Sales)").
	Name string
	// Line is the curve's line, nil for the series' colour.
	Line *Stroke
	// Equation and RSquared write the curve's equation and its coefficient
	// of determination in a label at the curve's end (ECMA-376 Part 1,
	// 21.2.2.49 dispEq, 21.2.2.48 dispRSqr). A moving average has
	// neither.
	Equation, RSquared bool
	// Label is that label's text style and number format, "" for
	// General, and the place the file moves it to (21.2.2.212
	// trendlineLbl).
	Label TrendLabel
}

// TrendLabel is how a trendline's equation label is written and placed.
type TrendLabel struct {
	Style  TextStyle
	Format string
	// Layout moves the label from where it goes by default, nil for none.
	Layout *LabelLayout
}

// ErrorKind is how [ErrorBars] size a point's error (ECMA-376 Part 1,
// 21.2.3.20 ST_ErrValType; ODF 1.3 Part 3, 20.32 chart:error-category).
type ErrorKind uint8

// The error kinds.
const (
	// ErrorFixed is Plus above and Minus below every point.
	ErrorFixed ErrorKind = iota
	// ErrorPercent is Plus percent of each point's value.
	ErrorPercent
	// ErrorMargin is Plus percent of the series' largest absolute value.
	ErrorMargin
	// ErrorCustom takes each point's errors from PlusData and MinusData.
	ErrorCustom
	// ErrorStdDev is Plus standard deviations of the series' values,
	// ErrorStdErr Plus standard errors, ErrorVariance Plus variances.
	ErrorStdDev
	ErrorStdErr
	ErrorVariance
)

// ErrorBars are the error bars of a series' values, or of its x values
// (ECMA-376 Part 1, 21.2.2.55 errBars; ODF 1.3 Part 3, 11.16
// chart:error-indicator).
type ErrorBars struct {
	// X bars the x values of a scatter series instead of its values.
	X    bool
	Kind ErrorKind
	// Plus and Minus are the amounts of the fixed kind, or the
	// percentage, margin or multiple of the others (Plus alone).
	Plus, Minus float64
	// PlusData and MinusData are a custom kind's errors, a point each.
	PlusData, MinusData Data
	// Up and Down draw the bar above and below the point (right and
	// left for X).
	Up, Down bool
	// NoCap leaves out the short line across each bar's end.
	NoCap bool
	// Line is the bars' line, nil for a hairline in black.
	Line *Stroke
}

// Binning is how a histogram series counts its values into bins.
type Binning struct {
	// Width is the width of a bin, Count the number of bins; when both
	// are 0, the width follows Scott's rule: 3.5 standard deviations
	// over the cube root of the count of values.
	Width float64
	Count int
	// ClosedLeft closes each bin on its left, [a, b), the last on both
	// sides, where bins close on their right, (a, b], the first on both
	// (MS-ODRAWXML, 2.24.4.14 ST_IntervalClosedSide).
	ClosedLeft bool
	// Underflow and Overflow, when their Has flag is set, gather the
	// values under and over them into a bin of their own at each end
	// (2.24.4.7 ST_DoubleOrAutomatic).
	Underflow, Overflow       float64
	HasUnderflow, HasOverflow bool
}

// Point is the format of one data point that differs from its series
// (ECMA-376 Part 1, 21.2.2.52 dPt; ODF 1.3 Part 3, 11.12 chart:data-point).
type Point struct {
	// Index is the point's 0-based index in the series.
	Index int
	// Fill and Border, when not nil, replace the series' or the automatic
	// ones.
	Fill   *Paint
	Border *Stroke
	// Marker, when HasMarker is set, replaces the series' marker.
	Marker    Marker
	HasMarker bool
	// Explosion, when HasExplosion is set, replaces the series' explosion.
	Explosion    float64
	HasExplosion bool
	// Labels, when HasLabels is set, replaces the series' data labels.
	Labels    Labels
	HasLabels bool
}

// Paint is a fill: a flat colour, a gradient or a pattern, or none.
type Paint struct {
	// None paints nothing.
	None bool
	// Color is the fill colour, and a gradient's or a pattern's
	// approximation where one colour is drawn (a line, a legend key's
	// border).
	Color typeset.Color
	// Shape, when set, paints a gradient or a pattern instead of Color,
	// fitted to the bounding box of each area it fills (a bar, a sector,
	// the chart area), through [shape.Fill].
	Shape *shape.Paint
}

// Stroke is a line: its colour, width and dashes, or none.
type Stroke struct {
	// None draws no line.
	None bool
	// Color is the line colour.
	Color typeset.Color
	// Width is the line width in points; zero draws the thinnest line.
	Width float64
	// Dash is the dash pattern in points, empty for solid.
	Dash []float64
	// Round draws the line's ends, and each dash's, round.
	Round bool
}

// Frame is the fill and border of a rectangle of the chart: the chart
// area, the plot area, the title, the legend, a data label.
type Frame struct {
	// Fill is the background, nil for none.
	Fill *Paint
	// Border is the outline, nil for none.
	Border *Stroke
}

// TextStyle is the character format of a text of the chart.
type TextStyle struct {
	// Families lists the font families in preference order.
	Families []string
	// Size is the font size in points.
	Size float64
	Bold bool
	// Italic asks for an italic face.
	Italic bool
	// Color fills the glyphs.
	Color typeset.Color
	// Rotation turns the text counter-clockwise by this many degrees.
	Rotation float64
	// NoKerning sets the text without the font's pair kerning; the
	// default kerns.
	NoKerning bool
	// Underline draws a single line under each line of the text, where
	// Office draws it (officeUnderline).
	Underline bool
}

// Title is a chart or axis title.
type Title struct {
	// Text is the title's text; a line feed breaks a line.
	Text  string
	Style TextStyle
	Frame Frame
	// Overlay lets the title sit over the plot area instead of taking
	// space from it (ECMA-376 Part 1, 21.2.2.132 overlay).
	Overlay bool
	// Layout, when set, puts the title's top-left corner where the file
	// says; its size stays automatic, and it still takes its space from
	// the plot area.
	Layout *ManualLayout
	// Upright keeps the title of an axis drawn up the chart unturned, as
	// a file that states a rotation of zero asks; such a title otherwise
	// turns 90 degrees.
	Upright bool
	// Stacked sets the title of an axis, or of the series axis of a
	// turned view, one letter over the next in columns read from left to
	// right (ECMA-376 Part 1, 20.1.10.83 ST_TextVerticalType wordArtVert).
	// Under LibreOffice's rules the title of an axis across the page keeps
	// its lines across.
	Stacked bool
	// Auto marks a Text the application supplies where the file states
	// none: the placeholder "Chart Title" or "Axis Title", or the name of
	// a chart's only series. Only [AltText] reads it.
	Auto bool
	// Blank marks an axis title whose text the author emptied: it keeps
	// the room of one line of its style and draws nothing there.
	Blank bool
}

// DataTable is the table of the series' values a chart draws under its
// plot area: a header row of the categories, aligned with them, then a row
// a series, its name in a first column left of the plot area (ECMA-376
// Part 1, 21.2.2.54 dTable; ODF 1.3 Part 3, loext:data-table).
type DataTable struct {
	// HBorder, VBorder and Outline draw the lines between the rows, the
	// lines between the columns and the table's outline; Keys draws each
	// series' legend key before its name.
	HBorder, VBorder, Outline, Keys bool
	Style                           TextStyle
	// Fill is the background of each cell's text, nil for none; Office
	// leaves it out under [OfficeRules].
	Fill *Paint
	// Line is the border lines' stroke, nil for none.
	Line *Stroke
}

// ManualLayout is where a file places a part of the chart, as fractions of
// the chart's rectangle from its top-left corner (ECMA-376 Part 1,
// 21.2.2.95 manualLayout in its edge mode; ODF 1.3 Part 3, 19.237 svg:x
// and 19.539 svg:width on a chart element).
type ManualLayout struct {
	// X and Y place the part's top-left corner.
	X, Y float64
	// Width and Height size it, 0 for its automatic size.
	Width, Height float64
	// Inner places a plot area's rectangle without its axis labels and
	// titles, which lie outside it (21.2.2.96 layoutTarget inner); else
	// the rectangle holds them.
	Inner bool
}

// rect returns the layout's rectangle in r, its size 0 when automatic.
func (l *ManualLayout) rect(r typeset.Rect) typeset.Rect {
	return typeset.Rect{X: r.X + float64(l.X*r.Width), Y: r.Y + float64(l.Y*r.Height), Width: l.Width * r.Width, Height: l.Height * r.Height}
}

// Step is how a stepped line goes from one point to the next: the
// step-start, step-end, step-center-x and step-center-y values of ODF 1.3
// Part 3's chart:interpolation attribute, as LibreOffice draws them.
type Step uint8

// The steps.
const (
	// StepNone draws straight segments, or a curve.
	StepNone Step = iota
	// StepStart holds the point's value across, then rises or falls at
	// the next point.
	StepStart
	// StepEnd rises or falls at the point, then holds the next value
	// across.
	StepEnd
	// StepCenterX steps half way across.
	StepCenterX
	// StepCenterY steps half way up: up to the middle value, across, then
	// to the next point.
	StepCenterY
)

// LegendPosition is where the legend sits.
type LegendPosition uint8

// The legend positions (ECMA-376 Part 1, 21.2.3.24 ST_LegendPos; ODF 1.3
// Part 3, 19.15 chart:legend-position).
const (
	LegendRight LegendPosition = iota
	LegendLeft
	LegendTop
	LegendBottom
	// LegendTopRight sits in the top-right corner, as Office's tr.
	LegendTopRight
)

// Legend is the chart's legend.
type Legend struct {
	Position LegendPosition
	// Overlay lets the legend sit over the plot area.
	Overlay bool
	Style   TextStyle
	Frame   Frame
	// Layout, when set, puts the legend's top-left corner where the file
	// says, and its size when not 0; the plot area still leaves the room
	// the legend takes at its position.
	Layout *ManualLayout
	// Hidden lists legend entries, by the index the file names them by
	// (legendIndex), that the file deletes (ECMA-376 Part 1, 21.2.2.94
	// legendEntry delete).
	Hidden []int
}

// AxisKind is what an axis measures.
type AxisKind uint8

// The axis kinds (ECMA-376 Part 1, 21.2.2.25 catAx, 21.2.2.226 valAx,
// 21.2.2.39 dateAx, 21.2.2.175 serAx).
const (
	// CategoryAxis spaces the categories evenly.
	CategoryAxis AxisKind = iota
	// ValueAxis scales values linearly or logarithmically.
	ValueAxis
	// DateAxis spaces categories by their dates; it is drawn as a category
	// axis.
	DateAxis
	// SeriesAxis is the depth axis of a 3D chart; it is not drawn.
	SeriesAxis
)

// AxisPosition is the side of the plot area an axis is drawn on.
type AxisPosition uint8

// The axis positions (ECMA-376 Part 1, 21.2.3.3 ST_AxPos).
const (
	AxisBottom AxisPosition = iota
	AxisLeft
	AxisTop
	AxisRight
)

// Crossing is where an axis crosses the axis it is drawn against.
type Crossing uint8

// The crossings (ECMA-376 Part 1, 21.2.3.10 ST_Crosses).
const (
	// CrossAuto crosses at zero, or at the minimum when zero is out of
	// range.
	CrossAuto Crossing = iota
	// CrossMin crosses at the other axis' minimum.
	CrossMin
	// CrossMax crosses at the other axis' maximum.
	CrossMax
	// CrossValue crosses at Axis.CrossAt.
	CrossValue
)

// TickMark is how the ticks of an axis are drawn (ECMA-376 Part 1,
// 21.2.3.48 ST_TickMark).
type TickMark uint8

// The tick marks.
const (
	TickNone TickMark = iota
	TickOut
	TickIn
	TickCross
)

// LabelPosition is where an axis's tick labels sit (ECMA-376 Part 1,
// 21.2.3.47 ST_TickLblPos).
type LabelPosition uint8

// The tick label positions.
const (
	// LabelNextTo draws the labels beside the axis line.
	LabelNextTo LabelPosition = iota
	// LabelLow draws them at the low end of the crossing axis.
	LabelLow
	// LabelHigh draws them at the high end of the crossing axis.
	LabelHigh
	// LabelNone draws no labels.
	LabelNone
)

// Axis is one axis of the plot area.
type Axis struct {
	Kind AxisKind
	// Deleted hides the axis, its line, labels and title; its gridlines
	// still draw.
	Deleted  bool
	Position AxisPosition
	// Crosses is where this axis crosses its crossing axis, CrossAt the
	// value when Crosses is CrossValue.
	Crosses Crossing
	CrossAt float64
	// Min, Max, MajorUnit and MinorUnit fix the scale; NaN leaves a bound
	// automatic.
	Min, Max, MajorUnit, MinorUnit float64
	// Log is the logarithm base of a logarithmic scale, 0 for linear.
	Log float64
	// Reverse runs the axis from its maximum to its minimum.
	Reverse bool
	// Format is the number format code of the labels, "" or "General" for
	// the source's.
	Format string
	// DisplayUnit divides the values the tick labels show, 0 or 1 for none
	// (ECMA-376 Part 1, 21.2.2.47 dispUnits); a reader states it in
	// Title when no title is set.
	DisplayUnit float64
	// SourceLinked reports labels in the format of the source data
	// (ECMA-376 Part 1, 21.2.2.121 numFmt, sourceLinked): the format
	// [Chart.FormatResolver] gives the first series' values, else their
	// cache's, when Format is empty. An OpenDocument reader keeps in
	// Format the format the file saved (ODF 1.3, Part 3, 20.20
	// chart:link-data-style-to-source), which its converter may replace
	// by the one the source cells give.
	SourceLinked bool
	// Labels says where the tick labels go.
	Labels LabelPosition
	// MajorTicks and MinorTicks are the tick marks.
	MajorTicks, MinorTicks TickMark
	// MajorGrid and MinorGrid are the gridlines, nil for none.
	MajorGrid, MinorGrid *Stroke
	// Line is the axis line, nil for none.
	Line *Stroke
	// Style is the tick labels' character format.
	Style TextStyle
	// Title is the axis title, nil for none.
	Title *Title
	// NoBreak keeps each category label on one line: a label wider than
	// its category neither wraps nor breaks (LibreOffice's TextBreak off;
	// ODF 1.3 Part 3, 20.25 text:line-break false).
	NoBreak bool
	// Overlap lets the labels overlap rather than be rotated or thinned
	// out (ODF 1.3 Part 3, 20.21 chart:text-overlap).
	Overlap bool
	// BetweenCategories puts a category axis's categories between its tick
	// marks rather than on them (ECMA-376 Part 1, 21.2.2.32 crossBetween).
	BetweenCategories bool
	// LabelSkip and TickSkip label and mark every n-th category of a
	// category axis whose categories are text, from the first, 0 for the
	// application's choice (ECMA-376 Part 1, 21.2.2.208 tickLblSkip and
	// 21.2.2.210 tickMarkSkip): a stated LabelSkip prints each of its labels
	// whether or not it overlaps a neighbour.
	LabelSkip, TickSkip int
	// BaseTimeUnit and MajorTimeUnit are a date axis's unit of its
	// categories and of its major unit, TimeAuto for the application's
	// choice (ECMA-376 Part 1, 21.2.2.39 dateAx: baseTimeUnit and
	// majorTimeUnit).
	BaseTimeUnit, MajorTimeUnit TimeUnit
}

// TimeUnit is a unit of time of a date axis (ECMA-376 Part 1, 21.2.3.49
// ST_TimeUnit).
type TimeUnit uint8

// The time units.
const (
	// TimeAuto leaves the unit to the application.
	TimeAuto TimeUnit = iota
	TimeDays
	TimeMonths
	TimeYears
)

// LabelPlacement is where a data label sits relative to its point
// (ECMA-376 Part 1, 21.2.3.13 ST_DLblPos).
type LabelPlacement uint8

// The data label placements.
const (
	// LabelAuto takes the kind's default: outside the end of a bar, right
	// of a line point, inside a pie's sector near its edge.
	LabelAuto LabelPlacement = iota
	LabelCenter
	LabelInsideEnd
	LabelInsideBase
	LabelOutsideEnd
	LabelAbove
	LabelBelow
	LabelLeft
	LabelRight
	// LabelBestFit places a pie's label inside its sector when it fits,
	// else outside with a leader line.
	LabelBestFit
)

// Labels are the data labels of a series or a point.
type Labels struct {
	// ShowValue, ShowCategory, ShowSeries and ShowPercent choose the parts
	// of a label; ShowKey draws the legend symbol before it.
	ShowValue, ShowCategory, ShowSeries, ShowPercent, ShowKey bool
	// ShowSize shows a bubble's size after its value (ECMA-376 Part 1,
	// 21.2.2.178 showBubbleSize); only a bubble group reads it.
	ShowSize bool
	// Separator joins the parts; empty takes the kind's default, a line
	// break for pies and "; " otherwise.
	Separator string
	Placement LabelPlacement
	// Format is the number format code of the values, "" for the source's.
	Format string
	// PercentFormat is the number format code of the percentages, ""
	// for Format when the label shows no value, else "0%".
	PercentFormat string
	Style         TextStyle
	Frame         Frame
	// Flush sets a label outside a column's end with its line against
	// the end, no space between, as Office places the labels of its 2016
	// chart kinds.
	Flush bool
	// Layout, when not nil, moves the label from its automatic place
	// (ECMA-376 Part 1, 21.2.2.95 manualLayout of a c:dLbl).
	Layout *LabelLayout
	// Width, when positive, is the width of the label's box as a share of
	// the chart's width, which an Office pie's label wraps in instead of
	// officeLabelShare (MS-ODRAWXML, c15:layout of a c:dLbl).
	Width float64
	// Leaders draws a line from a pie sector to its label when the label
	// stands away from it (21.2.2.177 showLeaderLines).
	Leaders bool
	// PointLeaders draws, under [OfficeRules], a line from a point of a
	// line or scatter chart to its label when a manual layout moves the
	// label away (MS-ODRAWXML, c15:showLeaderLines); LeaderLine is that
	// line, nil for a thin black one, and LeaderArrow ends it with a
	// triangle at the point (ECMA-376 Part 1, 20.1.2.2.15 headEnd).
	PointLeaders bool
	LeaderLine   *Stroke
	LeaderArrow  bool
	// Custom, when not empty, is the label's own text, which replaces the
	// parts the flags choose (ECMA-376 Part 1, 21.2.2.47 dLbl's tx; ODF
	// 1.3 Part 3, loext:data-label's text:p).
	Custom []LabelField
	// Deleted marks labels a series turns off (ECMA-376 Part 1, 21.2.2.40
	// delete in a series' c:dLbls): the series shows none, whatever its
	// group's labels show.
	Deleted bool
}

// LabelLayout is where a file moves a data label, along each axis in one
// of two modes (ECMA-376 Part 1, 21.2.2.95 manualLayout, 21.2.3.27
// ST_LayoutMode): the edge mode puts the label's left or top edge at that
// fraction of the chart's width or height from its left or top; the
// factor mode moves the label by that fraction of the chart's width or
// height from its automatic place.
type LabelLayout struct {
	X, Y         float64
	EdgeX, EdgeY bool
}

// LabelField is one piece of a data label's own text: text as written,
// or a field the renderer fills.
type LabelField struct {
	Kind LabelFieldKind
	// Text is a FieldText's text, and what a field the renderer cannot
	// fill shows.
	Text string
}

// LabelFieldKind is what a [LabelField] holds (the field types of
// ECMA-376 Part 1, 21.1.2.2.4 fld as Office writes them in charts).
type LabelFieldKind uint8

// The label field kinds.
const (
	FieldText LabelFieldKind = iota
	FieldValue
	FieldCategory
	FieldSeries
	FieldPercent
	// FieldBreak breaks the line.
	FieldBreak
)

// Any reports labels that show something.
func (l Labels) Any() bool {
	return l.ShowValue || l.ShowCategory || l.ShowSeries || l.ShowPercent || l.ShowSize || len(l.Custom) > 0
}

// MarkerSymbol is the shape of a data point's marker. The standard shapes
// are LibreOffice's, in its order, which the automatic symbol cycles
// through by series.
type MarkerSymbol uint8

// The marker symbols.
const (
	// MarkerAuto takes the standard symbol of the series' index.
	MarkerAuto MarkerSymbol = iota
	MarkerNone
	MarkerSquare
	MarkerDiamond
	MarkerArrowDown
	MarkerArrowUp
	MarkerArrowRight
	MarkerArrowLeft
	MarkerBowTie
	MarkerSandglass
	MarkerCircle
	MarkerStar
	MarkerX
	MarkerPlus
	MarkerAsterisk
	MarkerHorizontalBar
	MarkerVerticalBar
	// MarkerOfficeX, MarkerOfficeStar and MarkerOfficePlus are Office's x,
	// star and plus: strokes alone, two diagonals, the diagonals and a
	// vertical, a vertical and a horizontal. MarkerOfficeDot and
	// MarkerOfficeDash are its dot and dash: bars a fifth of the size
	// high, from the centre to the right edge and across.
	MarkerOfficeX
	MarkerOfficeStar
	MarkerOfficePlus
	MarkerOfficeDot
	MarkerOfficeDash
)

// Marker is a data point's symbol.
type Marker struct {
	Symbol MarkerSymbol
	// Size is the symbol's width and height in points.
	Size float64
	// Fill and Border, nil for the series' automatic colour.
	Fill   *Paint
	Border *Stroke
}
