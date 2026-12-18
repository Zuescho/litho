package chart

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// The distances of Office's automatic layout of a two-dimensional
// cartesian chart, in points or ems of the text they follow, as Excel,
// PowerPoint and Word print a chart whose title, legend and plot area the
// file leaves to the application.
const (
	// officePad keeps the axis labels and a legend under the plot area
	// from the chart's left, right and bottom edges.
	officePad = 6.5
	// officeRightRoom is kept right of the plot area and of the labels
	// under or over it that overhang its right edge, inside officePad.
	officeRightRoom = 4.5
	// officeTitleTop is the distance from the chart's top edge to the top
	// of the title's first line.
	officeTitleTop = 7.5
	// officeTitleGap separates the title's last line from what follows.
	officeTitleGap = 6.5
	// officeLegendPad pads each legend entry above and below its line.
	officeLegendPad = 2.94
	// officeLegendGap separates a legend above or below the plot area
	// from the room of its axis labels.
	officeLegendGap = 6.0
	// officeSideLabelGap separates the plot area from the labels of an
	// axis beside it in Excel and Word, in ems of their font size
	// (officeSideGap).
	officeSideLabelGap = 0.928
	// powerPointSideLabelGap separates the plot area from the labels of an
	// axis beside it in PowerPoint, in parts of their face's ascent and
	// descent (officeSideGap).
	powerPointSideLabelGap = 0.76
	// office2016SideLabelGap, in points whatever the labels' size,
	// replaces officeSideLabelGap in an Office 2016 chart.
	office2016SideLabelGap = 6.6
	// officeUnderLabelGap separates the plot area from the labels of an
	// axis under or over it, in ems of their font size.
	officeUnderLabelGap = 0.634
	// officeMinLabelRoom is the height of the room an axis beside the
	// plot area keeps above it, half of it over the plot area's top, when
	// its labels overhang less.
	officeMinLabelRoom = 12.0
	// officeAxisTitlePad separates the title of an axis under or over the
	// plot area from the axis labels; twice as much separates it from the
	// chart's edge or the legend.
	//
	// # Corpus evidence
	//
	//   - litho/xlsx: Excel's 10 pt bold title of a category axis under
	//     the plot area adds its line and 8.97 pt to the room under it,
	//     with or without a legend below, its line 2.99 pt under the
	//     labels' line.
	officeAxisTitlePad = 2.99
	// officeTopPad is the distance from the chart's top edge to what
	// comes first under it when no title stands there: a legend above the
	// plot area, or the room of the axis labels.
	officeTopPad = 5.0
	// officeSideKeyPad is the distance from the edge of a legend beside
	// the plot area to its keys, and officeSideTextPad from its longest
	// text to its other edge; the legend stands officePad from the
	// chart's edge.
	officeSideKeyPad  = 4.5
	officeSideTextPad = 3.6
	// officeSideLegendGap separates a legend beside the plot area from the
	// room of the plot area and its axis labels.
	officeSideLegendGap = 7.0
)

// The key of an entry of a legend Office places, in ems of the legend's
// font size: a square officeKeySize wide whose centre stands
// officeKeyRaise over the text's baseline, officeKeyGap before the text.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel's keys are 5.49 pt squares at 10 pt, centred
//     2.86 pt over the baseline, 2.38 to 2.44 pt before the text, in
//     legends above, below and beside the plot area.
//   - litho/docx: Word's are 4.94 pt squares at 9 pt, centred 2.61 pt
//     over the baseline, 2.21 to 2.31 pt before the text.
const (
	officeKeySize  = 0.549
	officeKeyRaise = 0.2875
	officeKeyGap   = 0.245
)

// officeCalibriLine is Calibri's ascent and descent, 2500 of its 2048
// units an em, on which officeKeySize and officeKeyGap are measured.
const officeCalibriLine = 2500.0 / 2048

// officeKey returns the size of the square key of a legend Office places
// and its gap before the text: officeKeySize and officeKeyGap of the em
// in Calibri, in another face as much of the face's ascent and descent as
// they are of Calibri's, the line of entries' first line; the ems alone
// for a line without metrics.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/64450.xlsx, Excel, 9.96 pt Arial: keys 5.03 pt,
//     0.505 em, 2.21 pt before the text; libreoffice/xlsx:
//     chart2/barOfPieChart.xlsx, barOfPieChart2.xlsx and bartest-stroke.xlsx,
//     openxmlsdk/xlsx O14ISOStrict/Excel/xl8galry.xlsx, Arial at 9.2 to
//     11 pt: keys 0.502 to 0.505 em, gaps 0.213 to 0.227 em. Arial's ascent
//     and descent are 1.117 ems, Calibri's 1.221: the rule gives 0.502 and
//     0.224 em.
//   - Excel's Calibri keys over 45 workbooks: 0.549 em (0.546 to 0.557),
//     gaps 0.244 em; Word's over 8 documents: 0.542 and 0.246.
//   - libreoffice/pptx, openxmlsdk/pptx, poi/pptx, PowerPoint on its 0.72
//     pt grid: Arial keys 5.04 pt at 10.08 pt (0.499 em) and 8.64 at 17.28
//     (0.500), where the rule gives 5.06 and 8.68; Calibri 0.499 to 0.56
//     em over 48 decks.
func officeKey(entries []legendEntry, fs float64) (size, gap float64) {
	for _, e := range entries {
		if e.label == nil || len(e.label.lines) == 0 {
			continue
		}
		l := e.label.lines[0]
		if h := l.Ascent + l.Descent; numeric.Positive(h) {
			return float64(h*officeKeySize) / officeCalibriLine, float64(h*officeKeyGap) / officeCalibriLine
		}
		break
	}
	return float64(fs * officeKeySize), float64(fs * officeKeyGap)
}

// office reports a chart drawn by Office's rules.
func (rd *renderer) office() bool { return rd.c.Rules == OfficeRules }

// officeLayout reports a chart whose title, legend and plot area Office's
// rules place: a two-dimensional cartesian chart under [OfficeRules]
// whose file does not place its plot area, a three-dimensional one, whose
// plot area Office lays out as a flat one's (its oblique view's front
// plane and depth fitted in that room), a pie or doughnut without data
// labels (officePie, officePieRoom for a three-dimensional one), a flat
// one with labels in a presentation (powerPointPie), or one whose labels
// Office sizes it for (officeLabelledPie) or keeps at its unlabelled size
// (officeInsidePie). Other labelled pies and radar charts keep
// LibreOffice's layout.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/3D_Bar-O12-XL-Charts.xlsx's
//     oblique bars (rotX 15, rotY 20, right-angled axes): Excel's front
//     plane runs from 141.5 to 300.1 pt down the page and starts 26.3 pt
//     right of the chart's edge; LibreOffice's distances put it at 132.6
//     to 304.4 pt and 19.9 pt, Office's at 138.9 to 301.8 pt and 20.9
//     pt; its axis labels lie 3.3 pt on average from Excel's, 12.3 pt
//     under LibreOffice's distances. libreoffice/pptx chart2/bnc864396.pptx,
//     litho/pptx chart-3d, litho/xlsx charts_bar_column and litho/docx
//     charts-bar-column move closer by the same measure (4.6 to 2.8, 8.5
//     to 8.2, 1.4 to 1.3 and 4.7 to 4.7 pt).
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Chart_3D_Column_.pptx,
//     turned view: PowerPoint's plot area stands 31.7 pt from the chart's
//     left edge, 15.8 pt from its top and 39.9 pt from its bottom, the
//     room of a flat chart's 18 pt value and category labels by Office's
//     distances (32.3, 15.8 and 39.8 pt).
//   - probe, docx: d64-docx-pie-camera's 28 unexploded three-dimensional
//     pies, Word: in Office's layout litho's top faces lie within 0.05 to
//     0.17 pt rms of the print's (0.55 at perspective 120; at rotX 15 and
//     60 the measure takes in the side wall, and the silhouettes lie within
//     0.16 and 0.19), in LibreOffice's within 0.63 to 1.24 pt (1.22); its
//     four exploded pies within 0.89 to 1.74 pt, against 1.63 to 2.52.
//   - litho/docx: charts-pie-doughnut's three-dimensional pie: outline
//     8.2 to 7.0 pt rms from the reference's.
//   - probe, docx: d65-docx-pie-labels' 25 labelled three-dimensional pies,
//     Word, legends at each side and none, perspective 0 to 120: litho's
//     silhouettes lie within 0.1 to 0.5 pt of the print's on each side
//     (1.3 to 1.4 for the exploded ones), where LibreOffice's layout missed
//     them by 2.7 to 40.4 pt.
func (rd *renderer) officeLayout() bool {
	if rd.laidOut == 0 {
		rd.laidOut = 1
		if rd.findOfficeLayout() {
			rd.laidOut = 2
		}
	}
	return rd.laidOut == 2
}

// findOfficeLayout is [renderer.officeLayout] before it is kept: a pie's
// answer reads every label, and each label measured asks again.
func (rd *renderer) findOfficeLayout() bool {
	c := rd.c
	if !rd.office() || len(c.Groups) == 0 || c.PlotLayout != nil {
		return false
	}
	g0 := c.Groups[0]
	if g0.Kind == Pie || g0.Kind == Doughnut {
		if rd.pieView(g0) != nil {
			return !rd.pieLabelled(g0) || rd.officeLabelledPie(g0) || rd.officeInsidePie(g0)
		}
		return !rd.pieLabelled(g0) || c.PowerPoint || rd.officeLabelledPie(g0) || rd.officeInsidePie(g0)
	}
	if g0.Kind == Radar {
		return false
	}
	return true
}

// pieLabelled reports a pie or doughnut group g that labels a point.
func (rd *renderer) pieLabelled(g *Group) bool {
	series := g.Series
	if g.Kind == Pie && len(series) > 1 {
		series = series[:1]
	}
	for _, s := range series {
		for j := range min(rd.data(s.Values).Len(), MaxPoints) {
			if rd.labelsAt(g, s, j).Any() {
				return true
			}
		}
	}
	return false
}

// officeLabelledPie reports a labelled pie or doughnut group g of a
// workbook, a document or, three-dimensional, a presentation that Office
// draws at officeLabelledShare of the pie its frame leaves an unlabelled
// one, centred where that one is: every label the file does not place
// stands at best fit, at the kind's default or, on a flat pie or in a
// document, outside its end, and one at least does. A label the file
// places takes no room. Pies of pie and bars of pie keep their own
// layout, a presentation's flat pies theirs (powerPointPie).
//
// # Corpus evidence
//
//   - litho/xlsx: chart_sheet, real_dashboard and charts_pie_doughnut's
//     pies with percent labels at best fit or the default print 0.869,
//     0.862 and 0.857 of the radius their frames give the same pie
//     unlabelled, centred on it within 0.2 pt; charts_pie_doughnut's pie
//     with labels outside its end 0.857, its doughnut and real_budget's
//     doughnut 0.858 and 0.864.
//   - litho/docx: charts-pie-doughnut's pies with labels at best fit and
//     outside their end are 72.1 pt in radius in Word, 0.859 of the 83.97
//     pt of the unlabelled pie.
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content_TP10209823's
//     three-dimensional pie, its labels at the default, is 200.6 pt wide
//     in Excel, 0.857 of the unlabelled one's 234.1 pt.
//   - probe, xlsx: best-fit pies in four frames, 65.2 to 124.5 pt in
//     radius in Excel, 0.857 to 0.865 of their unlabelled twins; a
//     three-dimensional one 0.871.
//   - probe, pptx: eighteen two-sector three-dimensional pies (rotX 30)
//     in frames 3.0 in square, name and percent labels at best fit in 18
//     and 10 pt: PowerPoint draws every one 162.4 pt wide, whatever the
//     labels' size, 0.865 of the 187.8 pt litho draws the unlabelled
//     pie of the frame; litho shrank them for the labels to 133.8 and
//     159.0 pt.
//   - litho/pptx: chart-pie's three-dimensional pie, its labels at best
//     fit, spans 342.7 to 477.0 pt down the slide in PowerPoint; the
//     share gives 343.5 to 476.7, where LibreOffice's layout gave 349.2
//     to 482.1.
//   - probe, docx: d65-docx-pie-labels' three-dimensional pies, Word, best
//     fit and outside the end, beside a right or left legend: 120.9 pt
//     wide, 0.858 of the 140.9 of the same pies with centred labels, 182.9
//     over a bottom or top legend and with none; the share gives 121.2 and
//     182.3.
func (rd *renderer) officeLabelledPie(g *Group) bool {
	c := rd.c
	if !rd.office() || (c.PowerPoint && rd.pieView(g) == nil) || g.OfPie != nil {
		return false
	}
	series := g.Series
	if g.Kind == Pie && len(series) > 1 {
		series = series[:1]
	}
	sized := false
	for _, s := range series {
		for j := range min(rd.data(s.Values).Len(), MaxPoints) {
			lb := rd.labelsAt(g, s, j)
			if !lb.Any() || lb.Layout != nil {
				continue
			}
			switch {
			case lb.Placement == LabelAuto || lb.Placement == LabelBestFit:
			case lb.Placement == LabelOutsideEnd && (rd.pieView(g) == nil || c.Word):
			default:
				return false
			}
			sized = true
		}
	}
	return sized
}

// officeInsidePie reports a labelled pie group g of a workbook or a
// document, flat or, in a document, three-dimensional, whose labels all
// stand inside their sectors, centred or at their inside end: Excel and
// Word draw it as large as the same pie unlabelled (officePie,
// officePieRoom).
//
// # Corpus evidence
//
//   - probe, xlsx: a five-sector pie with labels of name and percent
//     centred, at the inside end and unlabelled, in frames 7 columns by
//     16 rows, prints 210.4 pt across in Excel all three times; LibreOffice's
//     layout gave the labelled ones 212.5.
//   - probe, docx: d65-docx-pie-labels' three-dimensional pies, Word,
//     centred and at the inside end, beside a right legend: 140.9 pt wide
//     at perspective 0 and 30; the unlabelled pie's room gives 140.9.
func (rd *renderer) officeInsidePie(g *Group) bool {
	c := rd.c
	if !rd.office() || c.PowerPoint || g.Kind != Pie || g.OfPie != nil || (rd.pieView(g) != nil && !c.Word) || len(g.Series) == 0 {
		return false
	}
	s := g.Series[0]
	inside := false
	for j := range min(rd.data(s.Values).Len(), MaxPoints) {
		lb := rd.labelsAt(g, s, j)
		if !lb.Any() || lb.Layout != nil {
			continue
		}
		if p := lb.Placement; p != LabelCenter && p != LabelInsideEnd && p != LabelInsideBase {
			return false
		}
		inside = true
	}
	return inside
}

// powerPointPie returns the rectangle a labelled flat pie or doughnut of a
// presentation is drawn in, in the rectangle plot that Office's layout
// leaves it (officePlot): plot itself when a label stands outside the pie
// or at best fit (powerPointBestFit), the pie then shrinking for labels
// outside its end, or taking officeLabelledShare of officePie's square
// when every such label is at best fit; else officePie's square.
//
// # Corpus evidence
//
//   - probe, pptx: pies of five sectors with 9 pt percent labels at best
//     fit or outside their end, in frames 3 by 2, 3 by 3 and 4 by 2.4 in,
//     untitled, with a title and a bottom legend, and with a right legend:
//     PowerPoint's pies are 62.6 to 178.1 pt across, within 8 per cent of
//     the pie labels outside their end leave in plot, where LibreOffice's
//     layout made them up to 47 per cent smaller; centred labels leave the
//     pie of an unlabelled one.
func (rd *renderer) powerPointPie(plot typeset.Rect) typeset.Rect {
	if rd.pieLabelled(rd.c.Groups[0]) && rd.pieOutside(rd.c.Groups[0]) {
		return plot
	}
	return officePie(plot)
}

// officePie returns the square a flat, unlabelled pie or doughnut fills in
// the rectangle plot that Office's layout leaves it (officePlot): plot
// less officeMinLabelRoom/2 at its top and officePieInset at its other
// sides, the pie centred in it. The pie shrinks by its series' explosion,
// as LibreOffice's does, and not by a point's: an exploded point reaches
// past the square.
//
// # Corpus evidence
//
//   - probe, xlsx: pies with a 14 pt title and a right legend in frames
//     258 by 116.2, 361.2 by 174.2, 464.4 by 232.3 and 206.4 by 203.3 pt
//     print in Excel with their tops 37.08 pt under the frame's top, their
//     bottoms 4.4 to 4.5 pt over the room the legend and the bottom pad
//     leave, centred across the room left of the legend within 0.05 pt,
//     and the narrow one 4.48 pt from either side of that room; untitled
//     ones over a bottom legend 6.0 pt under the room's top.
//   - libreoffice/xlsx: chart2/chart_pie2007.xlsx's pie, 18 pt title and
//     right legend, is 156.2 pt across in a room 166.6 pt high; and
//     chart2/deleted_legend_entry2.xlsx's, untitled over a bottom legend,
//     centred 98.7 pt under the top as this rule puts it.
//   - litho/xlsx, litho/docx: charts_pie_doughnut's and
//     charts-pie-doughnut's pies with one point exploded have the radius
//     of their unexploded ones; charts-pie-doughnut's "All slices
//     exploded", its series exploded 12%, is 64.75 pt in radius in Word
//     where the square gives 72.53, 1.12 times as much.
func officePie(plot typeset.Rect) typeset.Rect {
	room := officePieRoom(plot)
	d := math.Min(room.Width, room.Height)
	return typeset.Rect{X: room.X + float64((room.Width-d)/2), Y: room.Y + float64((room.Height-d)/2), Width: d, Height: d}
}

// officePieRoom returns the room a pie takes in the rectangle plot that
// Office's layout leaves it (officePlot): plot less officeMinLabelRoom/2
// at its top and officePieInset at its other sides. A flat pie is the
// square centred in it (officePie), a three-dimensional pie its camera's
// fit in it (pie3D.fit).
func officePieRoom(plot typeset.Rect) typeset.Rect {
	top := float64(officeMinLabelRoom / 2)
	return typeset.Rect{X: plot.X + officePieInset, Y: plot.Y + top, Width: plot.Width - 2*officePieInset, Height: plot.Height - top - officePieInset}
}

// scaleRect returns r scaled by k about its middle.
func scaleRect(r typeset.Rect, k float64) typeset.Rect {
	w, h := float64(r.Width*k), float64(r.Height*k)
	return typeset.Rect{X: r.X + float64((r.Width-w)/2), Y: r.Y + float64((r.Height-h)/2), Width: w, Height: h}
}

// officePieInset is the least distance from a flat pie to the sides and
// bottom of the room Office's layout leaves it (officePie).
const officePieInset = 4.48

// officeLegend reports a legend Office's rules place: one above or below
// the plot area of a chart [renderer.officeLayout] places, at no position
// the file fixes.
func (rd *renderer) officeLegend() bool {
	lg := rd.c.Legend
	return lg != nil && lg.Layout == nil && (lg.Position == LegendTop || lg.Position == LegendBottom) && rd.officeLayout()
}

// officeSideLegend reports a legend Office's rules place left or right of
// the plot area of a chart [renderer.officeLayout] places, at no position
// the file fixes: at the left, at the right or at the top right.
func (rd *renderer) officeSideLegend() bool {
	lg := rd.c.Legend
	return lg != nil && lg.Layout == nil && (lg.Position == LegendLeft || lg.Position == LegendRight || lg.Position == LegendTopRight) && rd.officeLayout()
}

// officePlacedSideLegend reports a legend left or right of the plot area
// under Office's rules that the file places, or beside a plot area the
// file places, without stating its size: Office spaces its entries as
// those of a legend its layout places ([renderer.officeSideLegend]), every
// row as tall as the tallest entry, the keys and pads alike.
//
// # Corpus evidence
//
//   - probe, xlsx: three 10 pt entries, the second on two lines, beside
//     a placed plot area and in a legend placed at 0.75 and 0.2 of the
//     chart: Excel's entries stand 30.17 pt apart in both, as beside an
//     automatic plot area, and the legend beside the placed plot area
//     stands where the automatic layout puts it; LibreOffice's rows put
//     the entries 14.04 and 25.23 pt apart.
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/
//     VendorScorecardReport_TP10194032.xltx chart 3, a placed plot area,
//     and BusinessPerformancetest21_with_content_TP10209823.xltx chart 4,
//     a legend placed without a size: Excel's one-line rows stand 18.07 pt
//     apart and its two-line rows 30.17 pt.
func (rd *renderer) officePlacedSideLegend() bool {
	lg := rd.c.Legend
	if lg == nil || !rd.office() || len(rd.c.Groups) == 0 || rd.officeSideLegend() {
		return false
	}
	if lg.Position != LegendLeft && lg.Position != LegendRight {
		return false
	}
	if l := lg.Layout; l != nil && l.Width > 0 && l.Height > 0 {
		return false
	}
	return lg.Layout != nil || rd.c.PlotLayout != nil
}

// officeCutsBars reports the bars of g, a flat group under Office's rules
// whose categories x stand on the ticks (ECMA-376 Part 1, 21.2.2.32
// crossBetween midCat): the first and last categories' bars reach past
// the plot area by half their group's width, and Office cuts them at its
// edges. Excel and Word are not measured.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's flat clustered columns on the ticks:
//     PowerPoint draws the first and last groups' halves inside the plot
//     area alone, the first category's first bar not at all.
func (rd *renderer) officeCutsBars(g *Group, x *dim) bool {
	return rd.office() && g.Kind == Bar && x.category && !x.between && rd.threeD(g) == nil
}

// officePlot draws the title and legend of r's chart where Office puts
// them and returns the rectangle left for the plot area and its axis
// labels.
//
// # Corpus evidence
//
//   - probe, xlsx: across 46 column charts 361.2 pt wide and 72.6 to
//     174.2 pt high, with a 10 pt bold title and no legend, Excel puts the
//     plot area 32.31 pt under the chart's top, 25.05 pt over its bottom
//     and 11.0 pt from its right edge, whatever the height; its value
//     labels start 6.5 pt from the left edge.
//   - litho/xlsx: the same distances hold for 14 pt titles (37.20 pt from
//     the top), and a legend under the plot area adds 24.09 pt at the
//     bottom.
//   - litho/docx: Word puts the plot area 37.09 pt under the top with a
//     14 pt title and 9 pt labels, 23.20 pt over the bottom, 46.08 pt with
//     a legend under it, and 11.0 pt from the right edge.
//   - litho/xlsx, litho/docx: the line of a legend under the plot area
//     ends 9.45 pt over the chart's bottom at 10 pt and 9.41 pt at 9 pt;
//     the entries of a side legend lie 18.1 pt apart at 10 pt and 16.9 pt
//     at 9 pt, their line and 5.9 pt.
//   - probe, pptx: PowerPoint's value axis is 57.2 pt shorter than the
//     chart, where Excel's is 57.36 pt shorter.
//   - probe, xlsx: without a title, Excel puts the plot area 11.10 pt
//     under the chart's top in frames 87, 145 and 203 pt high, half a
//     10 pt label line under officeTopPad, and a legend above it 5.0 pt
//     under the top.
func (rd *renderer) officePlot(r typeset.Rect) typeset.Rect {
	c := rd.c
	rem := r
	top := false
	if t := c.Title; t != nil {
		if bottom, ok := rd.officeTitle(t, r); ok && !t.Overlay {
			rem.Height -= bottom + officeTitleGap - rem.Y
			rem.Y = bottom + officeTitleGap
			top = true
		}
	}
	left, right, bottom := officePad, officePad, officePad
	dx := layoutDistance * r.Width
	if !top && (rd.officeSideLegend() || rd.officeLegend() && c.Legend.Position == LegendTop) {
		// What comes first under an untitled chart's top, a legend above
		// the plot area or the room a legend beside it is centred in,
		// starts officeTopPad under it.
		rem.Y += officeTopPad
		rem.Height -= officeTopPad
		top = true
	}
	if lg := c.Legend; lg != nil {
		side := rd.officeSideLegend()
		before := rem
		rd.legend(r, &rem)
		if rd.placedLegendRoom() {
			w := rd.officeSideLegendWidth(before) + officePad + officeSideLegendGap
			if lg.Position == LegendLeft {
				end := rem.X + rem.Width
				rem.X = r.X + w
				rem.Width = end - rem.X
			} else {
				rem.Width = r.X + r.Width - w - rem.X
			}
			side = true
		}
		if !lg.Overlay {
			switch lg.Position {
			case LegendLeft:
				left = dx
				if side {
					left = 0
				}
			case LegendRight:
				right = dx
				if side {
					right = 0
				}
			case LegendTopRight:
				right = dx
				if side {
					right = 0
				}
				top = true
			case LegendTop:
				top = true
			case LegendBottom:
				if rd.officeLegend() {
					bottom = 0
				}
			}
		}
	}
	if !top {
		rem.Y += officeTopPad
		rem.Height -= officeTopPad
	}
	return typeset.Rect{X: rem.X + left, Y: rem.Y, Width: rem.Width - left - right, Height: rem.Height - bottom}
}

// officeTitle draws t at the top of the chart's rectangle r, its first
// line officeTitleTop under r's top unless the file places it, and returns
// the bottom of its last line; ok is false when t draws nothing.
func (rd *renderer) officeTitle(t *Title, r typeset.Rect) (float64, bool) {
	b := rd.measure(t.Text, t.Style, float64(r.Width*0.8)-float64(2*titleHPad*t.Style.Size))
	if b == nil {
		return 0, false
	}
	w, h := b.rotated()
	cx, top := r.X+float64(r.Width/2), r.Y+officeTitleTop
	if t.Layout != nil {
		lr := t.Layout.rect(r)
		cx, top = lr.X+float64(w/2), lr.Y
	}
	px, py := float64(titleHPad*b.style.Size), float64(titleVPad*b.style.Size)
	rd.frame(typeset.Rect{X: cx - float64(w/2) - px, Y: top - py, Width: w + 2*px, Height: h + 2*py}, t.Frame)
	rd.emit(b.draw(cx, top+float64(h/2), alignCenter)...)
	return r.Y + officeTitleTop + h, true
}

// officeLabelGap returns the distance Office keeps between the plot area
// and the labels of d, set in st: officeSideGap beside it,
// officeUnderLabelGap ems under or over it.
//
// # Corpus evidence
//
//   - probe, xlsx: the top of Excel's 10 pt category labels lies 6.34 pt
//     under the plot area.
//   - litho/docx: Word keeps 5.71 pt over 9 pt category labels.
//   - litho/docx: Word keeps 6.53 and 6.36 pt beside the 8 pt value
//     labels of charts-chartex's waterfall and histogram, Office 2016
//     charts (office2016SideLabelGap), and 7.0 pt beside its funnel's
//     8 pt category labels.
//   - litho/pptx: PowerPoint keeps 6.68 pt beside the 7.92 pt value
//     labels of chartex's histogram and 6.84 pt beside its funnel's
//     category labels; libreoffice/pptx: 6.47 pt beside funnel-pp1's
//     12 pt ones, where a gap in ems would give 9.8.
func (rd *renderer) officeLabelGap(d *dim, st TextStyle) float64 {
	if d.vertical && rd.c.Office2016 {
		return office2016SideLabelGap
	}
	if d.vertical {
		return rd.officeSideGap(st)
	}
	return float64(officeUnderLabelGap * fontSize(st.Size))
}

// officeSideGap returns the distance Office keeps between the plot area
// and the labels of an axis beside it, set in st. PowerPoint keeps
// powerPointSideLabelGap of the ascent and descent of st's face,
// lineHeight(size) for a face without metrics; Excel and Word keep
// officeSideLabelGap ems, and so does PowerPoint when the fonts hold
// neither st's first family nor a metric-compatible stand-in for it. Tick
// marks outside the axis do not widen it. The edge of a label is the end of
// its advance.
//
// Excel's references in Arial fit PowerPoint's rule as well (8.55 pt at 10
// pt, where the em gap gives 9.28), but the plot area of those charts ends
// short of Excel's at the right, and the em gap's wider room hides it:
// Excel and Word keep the em gap, which is the same in Calibri.
//
// # Corpus evidence
//
//   - probe, xlsx: the right edge of Excel's value labels lies 7.43, 9.28,
//     12.99 and 16.70 pt left of the plot area at 8, 10, 14 and 18 pt
//     Calibri (ascent and descent 1.2207 ems), with tick marks outside
//     the axis; PowerPoint's rule gives 7.42, 9.28, 12.99 and 16.70 pt.
//   - litho/xlsx: 9.28 pt for 10 pt Calibri value labels without tick
//     marks.
//   - litho/docx: Word keeps 8.35 pt beside 9 pt Calibri value labels.
//   - libreoffice/xlsx: Excel keeps 8.55 to 8.57 pt beside 10 pt Arial
//     value labels (chart2/bartest-stroke.xlsx, deleted_data_labels.xlsx;
//     poi/xlsx spreadsheet/64450.xlsx), 9.20 to 9.28 pt beside 10 pt
//     Calibri ones and 8.26 to 8.35 pt beside 9 pt Calibri ones on 31
//     charts. With PowerPoint's rule the Arial charts score lower
//     (bartest-stroke layout 0.9534 to 0.9483): their category labels
//     drift up to 0.78 pt left of Excel's across the plot area.
//   - probe, pptx: test.pptx's columns flat in placed plot areas, the
//     labels' advance ending 9.19, 12.90 and 16.64 pt left of the axis at
//     10, 14 and 18 pt Calibri and 8.53, 11.96 and 15.00 pt in Arial (1.117
//     ems), regular and bold alike; 15.00 to 15.65 pt on 27 slides in 18 pt
//     bold Arial; this rule gives 9.28, 12.99, 16.70, 8.49, 11.88 and
//     15.28 pt, where ems give 9.28, 12.99, 16.70, 9.28, 12.99 and 16.70.
//   - probe, pptx: the same chart in automatic plot areas, whose left edge
//     PowerPoint rounds to 0.72 pt: 8.11 to 8.75 pt on 63 slides at 10 pt
//     Arial, 8.89 to 8.98 pt on 17 at 10 pt Calibri, 15.03 to 15.55 pt on
//     23 at 18 pt Arial and 16.61 pt on 119 at 18 pt Calibri, 26 of them
//     without tick marks.
//   - probe, pptx: right-angled 3-D boxes in automatic plot areas, from
//     the front plane: 8.90 to 9.59, 10.76 to 11.46, 16.46 to 17.01 and
//     21.91 to 22.58 pt at 10, 12, 18 and 24 pt Calibri (the rule 9.28,
//     11.13, 16.70, 22.27), 11.86 to 12.39 at 14 pt bold Arial (11.88),
//     14.97 to 15.85 at 18 pt bold Arial (15.28), 20.33 to 20.98 at 24 pt
//     Arial (20.38) and 20.11 to 20.73 at 24 pt Times New Roman (1.107
//     ems, 20.19); in placed ones 15.00 to 15.82 pt on the 18 pt bold Arial
//     slides whose labels stay where the plot area puts them.
//   - libreoffice/pptx: chart2/1904NullDate.pptx and tdf60316.pptx print
//     12 pt Aptos labels 10.82 pt left of the plot area; the fonts hold no
//     Aptos, and Noto Sans in its place (1.362 ems) would give 12.42 pt,
//     where ems give 11.14.
func (rd *renderer) officeSideGap(st TextStyle) float64 {
	size := fontSize(st.Size)
	if !rd.c.PowerPoint || rd.fonts == nil || len(st.Families) > 0 && !rd.fonts.Covers(st.Families[0], true, '0') {
		// A substitute's metrics say nothing of the face PowerPoint
		// prints with: the gap keeps Office's measure in ems.
		return float64(officeSideLabelGap * size)
	}
	ext := lineHeight(size)
	if b := rd.measure("0", st, 0); b != nil && len(b.lines) > 0 {
		if h := b.lines[0].Ascent + b.lines[0].Descent; numeric.Positive(h) {
			ext = h
		}
	}
	return float64(powerPointSideLabelGap * ext)
}

// powerPointPlacedLabels reports d, an axis of a plot area the file places
// (ECMA-376 Part 1, 21.2.2.95 manualLayout, inner), whose labels the file
// does not turn and PowerPoint lays out as under the plot area its
// automatic layout places: officeLabelGap from the axis, in Office's lines
// (faceLineHeight). Under a flat plot area and a right-angled box (the
// oblique view) that is the category axis under or over it and the value
// axis beside it. Excel and Word keep LibreOffice's gap and line there,
// and so do labels the file turns and the turned view. The count of a flat
// value axis reads the automatic layout's plot area before any label takes
// room (powerPointFlatLength), so the gap does not move it.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's clustered columns flat, all text in Arial
//     and Calibri at 10, 14 and 18 pt: the category labels' baselines lie
//     16.18, 22.18 and 28.22 pt (Arial) and 16.47, 23.35 and 29.48 pt
//     (Calibri) under a placed plot area's axis, and 15.73, 22.06, 27.67,
//     16.13, 22.75 and 29.38 pt under an automatic one's: alike within the
//     0.72 pt PowerPoint's tick marks grow or shrink as it rounds them, the
//     labels' ascent starting 0.35 to 0.37 em under the tick mark's end.
//     LibreOffice's gap and line put them at 16.15, 19.78 and 23.40 pt in
//     Arial, 16.10, 19.71 and 23.32 pt in Calibri; Office's at 15.55,
//     21.78, 28.01, 15.86, 22.21 and 28.55 pt.
//   - probe, pptx: the same chart in 18 pt bold Arial: 27.55 to 28.22 pt
//     under the axis on seventeen placed plot areas 82.7 to 207.6 pt high,
//     27.67 to 28.22 pt on eight automatic ones.
//   - probe, pptx: test.pptx's right-angled 3-D columns in placed plot
//     areas, with and without hPercent: 18 pt bold Arial category labels
//     print their first baseline 27.67 to 28.24 pt under the front plane on
//     45 slides and 10 pt ones 15.55 to 16.08 pt on six, where LibreOffice's
//     gap and line put them 4.3 and 1.1 pt higher and Office's within 0.5
//     pt (17 pt ones 1.3 pt lower). The right edge of the 18 pt value labels
//     lies 14.9 to 15.7 pt left of the axis, as under an automatic plot
//     area, where LibreOffice's gap leaves 7.1 pt and Office's 15.28 pt
//     (officeSideGap): on the 58 slides whose labels stay where the plot
//     area puts them, they print 7.7 to 9.6 pt left of where LibreOffice's
//     gap puts them.
//   - probe, pptx: 2-D placed plot areas print their value labels 15.0 to
//     15.7 pt left of the axis as well at 18 pt bold Arial, 7.8 pt left of
//     LibreOffice's gap: Office's gap puts them within 1 pt of PowerPoint's
//     on all 49 slides of two decks, where LibreOffice's did on 20, every
//     count and category label unmoved.
//   - libreoffice/pptx: chart2/tdf116163.pptx turns its 18 pt Arial labels
//     a quarter under a placed plot area; Office's gap moves them further
//     from PowerPoint's print (layout 0.9116 to 0.8969).
func (rd *renderer) powerPointPlacedLabels(d *dim) bool {
	if !rd.office() || !rd.c.PowerPoint || rd.fixed == nil || d.category == d.vertical || d.style().Rotation != 0 {
		return false
	}
	pj := rd.threeD(rd.c.Groups[0])
	return pj == nil || !pj.turned
}

// officeRoom returns bb, the plot area inner with its axis labels, grown
// as Office's layout grows it: to hold half of officeMinLabelRoom above
// inner when an axis beside the plot area draws labels, and
// officeRightRoom right of inner and of the labels under or over it unless
// a legend stands at the top right.
//
// # Corpus evidence
//
//   - probe, xlsx: with 8 pt value labels, Excel puts the plot area
//     12.5 pt under a 10 pt title, where 10, 14 and 18 pt labels put it
//     6.5 pt plus half their line under it.
//   - litho/xlsx: a bar chart, whose category labels lie between its
//     ticks, has its plot area 12.5 pt under a 14 pt title.
//   - litho/docx: Word puts the plot area 12.5 pt under a 14 pt title
//     with 9 pt value labels, and with 9 pt category labels on a bar
//     chart.
//   - probe, xlsx: Excel's plot area ends 11.0 pt from the chart's right
//     edge, whatever its height.
//   - litho/xlsx: 11.0 pt as well under 14 pt titles; 18.61 pt when the
//     last label of a horizontal value axis, 15.2 pt wide, is centred on
//     the plot area's right edge, and 16.07 pt for a scatter chart's
//     10.1 pt one; 30.98 pt with value labels 15.2 pt wide right of the
//     plot area, 6.5 pt from the edge.
//   - litho/docx: Word ends the plot areas of charts-chartex's waterfall
//     and histogram, Office 2016 charts, 5.96 and 6.22 pt from the right
//     edge; litho/pptx: PowerPoint chartex's histogram 6.98 pt from it.
func (rd *renderer) officeRoom(bb, inner typeset.Rect, dims []*dim) typeset.Rect {
	if !rd.officeLayout() {
		return bb
	}
	right := inner.X + inner.Width
	for _, d := range dims {
		if d.vertical && d.labelled() {
			bb = union(bb, typeset.Rect{X: inner.X, Y: inner.Y - officeMinLabelRoom/2, Width: inner.Width})
			break
		}
	}
	for _, d := range dims {
		if d.vertical {
			continue
		}
		for _, l := range d.labels {
			if l.spill {
				continue
			}
			w, _ := l.b.rotated()
			right = math.Max(right, l.cx+float64(w/2))
		}
		right = math.Max(right, officeTimeReserve(d))
	}
	if lg := rd.c.Legend; lg != nil && !lg.Overlay && (lg.Position == LegendTopRight || lg.Position == LegendRight) && !rd.officeSideLegend() && !rd.placedLegendRoom() {
		// A legend the file places keeps LibreOffice's distance to the
		// plot area (officePlot).
		return bb
	}
	if rd.c.Office2016 {
		// An Office 2016 chart keeps no room past officePad.
		return bb
	}
	return union(bb, typeset.Rect{X: right, Y: inner.Y, Width: officeRightRoom})
}

// officeTitleRoom returns the room the title b of d's axis takes across
// the axis: its height for an axis under or over the plot area, its width
// for one beside it.
//
// # Corpus evidence
//
//   - probe, xlsx: a 10 pt bold title of a value axis beside the plot
//     area moves the plot area 21.20 pt right, a 14 pt one 26.09 pt,
//     their line and 8.99 pt, however long the title; the title's line
//     ends 3.04 pt left of the value labels and starts 5.97 pt right of
//     the chart's edge pad, centred on the plot area's height. A 14 pt
//     title of the category axis is centred on the plot area's width.
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     Excel: the stacked titles of charts 2 and 5, two and three columns
//     wide, end 2.9 pt left of the value labels, as chart 1's turned
//     title does: a stacked title takes its columns' width, no inset.
func officeTitleRoom(d *dim, b *block) float64 {
	w, h := b.rotated()
	if !d.vertical {
		if b.cols != nil {
			return h + officeStackedTitleLead
		}
		return h
	}
	if b.style.Rotation == 0 && b.cols == nil {
		return w + 2*officeUprightTitleInset
	}
	return w
}

// officeSideTitleWrap is the length a line of the title of an axis
// beside the plot area wraps at, in heights of the chart, and the height
// of a column of a stacked one (stackLetters); officeSideTitleInset the
// least distance from the plot area's top to the title's top: a title
// centred on the plot area that would rise higher starts there and runs
// down past the centre, out of the chart if it must. Beside a
// three-dimensional plot the title is centred on the value axis and the
// inset is kept from the plot area's top, not from the front plane's.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel's 10 pt bold value-axis titles of 24 and 38
//     characters, 97.4 and 153.8 pt long, are centred on the plot area
//     when they fit its height and otherwise start 3.07 to 3.22 pt under
//     its top, in charts 101.64, 145.2 and 203.28 pt high, one, two and
//     three lines long; the lines wrap within 0.757 to 0.769 of the
//     chart's height (153.8 pt kept on one line at 203.28 pt, 78.2 pt
//     broken at 101.64 pt).
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     Excel: the stacked value axis titles of charts 2 and 5, 113 and 99
//     pt high, stand centred on value axes 88 pt long in plot areas 152
//     pt high, 1.9 pt from the axis's centre; an inset from the front
//     plane's top would put them 14 and 7 pt lower.
const (
	officeSideTitleWrap  = 0.76
	officeSideTitleInset = 3.2
)

// officeTitleReach is the share of the chart's width at which a line of
// the unturned title of an axis beside the plot area, or of a turned
// view's series axis, wraps, and of its height that a column of a stacked
// title under or over the plot area holds: the reach of a title away from
// the plot area, where officeSideTitleWrap is its length along the axis.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel's 10 pt bold value-axis titles set across beside
//     flat columns: "Horizontal Title", 63.7 pt, on one line in a chart
//     361.2 pt wide; "Fill & Inner Shadow", 81.0 pt, broken after "Inner"
//     there, at 203.3 and 348.5 pt high alike, and kept on one line in
//     charts 464.4 pt wide; "Fill & Perspective Shadow" on three lines,
//     "Fill & Perspective", 71.5 pt, broken: the lines wrap between 0.176
//     and 0.197 of the chart's width, whatever its height.
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     Excel, charts 387 pt wide: "Horizontal Title" kept on one line,
//     "Fill & Inner Shadow" broken after "Inner", the series axis's "Fill
//     & Perspective Shadow" on three lines: under 0.185 of the width.
//   - probe, xlsx: Excel's 10 pt bold "Text Direction" stacked under flat
//     columns, letters 14.22 pt apart: columns of one, two and four letters
//     in charts 145.2, 203.3 and 348.5 pt high, between 0.163 and 0.196 of
//     the height. Axis_Title-O12's chart 8, 209 pt high: two letters.
const officeTitleReach = 0.18

// officeStackedTitleLead is the room, in points, a stacked title under or
// over the plot area keeps from the axis labels besides its columns' height
// (officeTitleRoom).
//
// # Corpus evidence
//
//   - probe, xlsx: Excel's 10 pt bold "Text Direction" stacked under flat
//     columns in columns of one, two and four letters (charts 145.2, 203.3
//     and 348.5 pt high): the letters stand where a block of their cells
//     put under the labels would stand, the plot area ending 3.05, 3.08
//     and 3.12 pt higher than such a block leaves it.
const officeStackedTitleLead = 3.1

// officeUprightTitleInset pads each side of the unturned title of an axis
// beside the plot area, in points.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_scatter_bubble's 10 pt bold "y", unturned by
//     its file, takes 16.73 pt beside the plot area for 4.72 pt of text,
//     7.50 pt from the chart's edge pad and 4.55 pt from the value
//     labels: 1.5 pt more on each side than a turned title's line.
const officeUprightTitleInset = 1.5

// officeOrigin returns the value Office counts the ticks of the linear
// scale sc from: its minimum, so that a minimum the file fixes off the
// major unit's multiples still bears the first label.
//
// # Corpus evidence
//
//   - litho/xlsx: an axis fixed from 50 to 200 with an automatic unit of
//     20 is labelled 50, 70, ..., 190 by Excel.
func officeOrigin(sc scale) float64 {
	if sc.log > 0 {
		return 0
	}
	return sc.min
}

// categoryWrap returns the share of the distance between ticks at which a
// category label under or over the plot area breaks: 5% short of it under
// LibreOffice's rules, to keep a gap between labels (chart2's
// createTextShapes), and the whole distance in a chart Office lays out but
// under PowerPoint's right-angled box without its height percentage
// (powerPointBoxWrap).
//
// # Corpus evidence
//
//   - probe, xlsx: Excel breaks "Category number three" into its three
//     words under ticks 36.85 pt apart, "Category" 36.52 pt wide on a line
//     of its own, and keeps "number one", 49.9 pt, on one line under
//     ticks 54.05 pt apart while it breaks "number three", 56.4 pt.
//   - probe, pptx: PowerPoint's clustered columns under "1st Qtr" to "4th
//     Qtr" in 18 pt bold Arial, ticks 62.1 to 72.9 pt apart: "2nd Qtr",
//     64.0 pt, breaks at 63.4 pt and stays whole from 64.7 pt.
func (rd *renderer) categoryWrap(d *dim) float64 {
	switch {
	case d.boxed:
		return powerPointBoxWrap
	case rd.officeLayout():
		return 1
	}
	return 0.95
}

// officeLabelCount returns the interval, in categories, between the text
// category labels of d Office prints under or over the plot area, in st,
// ticks slot points apart: the stated skip; for labels free to turn, 1,
// which turns them when they overlap (placeLabels); else every
// ceil(n/k)-th from the first of the n categories, k the number of times
// the widest word of any of their labels goes into the room of the n
// categories, at least one and at most n. The labels so chosen are printed
// though they overlap: Office counts on words alone, broken or whole, and
// never tests the labels against their neighbours (officeStep).
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's flat clustered columns in 10 pt Arial,
//     labels unturned, automatic plot area, 36 slides of four, seven and
//     ten categories in frames 2.0 to 7.0 in wide: one-word names 30.0 to
//     62.3 pt wide, two-word names whose widest word is 40.6 pt, three-word
//     names whose widest is 33.9 pt. Counted on the plot area before the
//     labels take room at its ends (dim.bare: the value labels' room at
//     the left, 57.3 pt from the frame's right edge), 55.4 to 420.6 pt
//     long, the rule prints the labels PowerPoint prints on 35. The slide
//     left is at the edge: seven names, the widest 56.1 pt, under 168.5 pt
//     go in 3.003 times and PowerPoint prints every fourth. Four names
//     print every other label, never every third; seven print every
//     seventh, fourth, third, second or every one, never every fifth or
//     sixth; ten names under 96.5 pt print the first and sixth, 7.8 pt
//     over each other after the plot area gives the last label room.
//   - probe, pptx: on the plot area after that room ten names under 77.6
//     pt and four of 62.3 pt under 119.5 pt would print one label, where
//     PowerPoint prints two. Testing the one-word labels for overlap misses
//     six of 21: seven names under ticks 23.4 pt apart print every fourth
//     where every third would leave 18 pt between neighbours.
//   - probe, pptx: the same names with tickLblSkip 2 and 1: every second
//     or every label, over its neighbours when the words do not fit.
func (rd *renderer) officeLabelCount(d *dim, st TextStyle, slot float64, unturned bool) int {
	if s := d.labelSkip(); s > 0 {
		return s
	}
	n := min(d.n, len(d.names))
	if !unturned || n <= 1 {
		return 1
	}
	room := float64(float64(n) * slot)
	widest := 0.0
	for i := range n {
		if b := rd.measure(d.names[i], st, 0); b == nil || b.w <= widest {
			// A label no wider than the widest word holds no wider word.
			continue
		}
		widest = math.Max(widest, rd.widestWord(d.names[i], st))
		if widest > room {
			// One label only: no wider word changes the count.
			break
		}
	}
	if widest <= 0 {
		return 1
	}
	k := numeric.ClampInt(math.Floor((room+0.01)/widest), 1, n)
	return (n + k - 1) / k
}

// officeStep lays out, in st, every step-th category label of d from the
// first, horizontal and unturned, in the room of step categories, slot
// points each: broken between words at the share of that room
// categoryWrap gives, each label on one line when a word of one is wider
// than the room (officeWholeWords). breakable is false when the labels
// stay on one line.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's flat clustered columns, "Northern Quarter"
//     to "Western Quarter" in 10 pt Arial, unturned, every other label
//     printed: PowerPoint breaks the 75.1 pt label under ticks 33.12 pt
//     apart and keeps "Eastern Quarter", 70.9 pt, on one line; with
//     tickLblSkip 2 it keeps "Northern Quarter" on one line under ticks
//     38.16 pt apart and breaks it under ticks 22.50 and 31.86 pt apart.
//     "First Fiscal Quarter" breaks after "Fiscal", 48.2 pt, under ticks
//     30.42 pt apart, after each word under ticks 22.50 pt apart.
func (rd *renderer) officeStep(d *dim, st TextStyle, step int, slot float64) ([]item, []*block, bool) {
	var items []item
	for i := 0; i < d.n && i < len(d.names); i += max(1, step) {
		items = append(items, item{d.names[i], d.catFrac(float64(i))})
	}
	room := float64(max(1, step)) * slot
	maxW := room * rd.categoryWrap(d)
	blocks := make([]*block, len(items))
	for i, it := range items {
		blocks[i] = rd.measure(it.text, st, maxW)
	}
	if !rd.officeWholeWords(items, blocks, st, room, maxW) {
		for i, it := range items {
			blocks[i] = rd.measure(it.text, st, 0)
		}
		return items, blocks, false
	}
	return items, blocks, true
}

// officeWholeWords lays out again, in st, the category labels items whose
// blocks broke at maxW, a share of slot, the distance between the ticks,
// so that no word breaks: Office breaks a category label between its
// words only. It reports false when a word of any label is wider than
// slot: Office then keeps every label on one line. Otherwise a label
// with a word wider than maxW breaks at that word's width, the word alone
// on its line. LibreOffice breaks such a word where the file lets the
// labels overlap (placeLabels).
//
// # Corpus evidence
//
//   - probe, pptx: PowerPoint's 3-D columns under "1st Qtr" to "4th Qtr" in
//     18 pt bold Arial, explicitly unturned, "2nd" 31.9 pt wide: each
//     label on one line over its neighbours where the box gives the
//     labels 30.6, 28.7 and 23.0 pt between ticks on one line; "2nd" and
//     "Qtr" on two lines, "2nd" past its slot, where one-line labels would
//     have 35.0, 32.5 and 33.0 pt. It never prints part of a word. Two
//     frames whose one-line labels would have 30.1 and 31.5 pt print two
//     lines as well, against the rule: PowerPoint shrinks their box to
//     keep the labels inside the frame.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx, Excel: the line
//     chart of its sixteenth page, explicitly unturned, prints
//     "Northeast", 47.8 pt, and "Mountain" on one line under ticks 46.6 pt
//     apart.
//   - probe, pptx: LibreOffice breaks the same chart's "2nd" into "2n" and
//     "d" under ticks 30 pt apart.
func (rd *renderer) officeWholeWords(items []item, blocks []*block, st TextStyle, slot, maxW float64) bool {
	widest := make([]float64, len(items))
	for i, b := range blocks {
		if b == nil || len(b.lines) < 2 {
			// A label on one line holds no word wider than maxW.
			continue
		}
		widest[i] = rd.widestWord(items[i].text, st)
		if widest[i] > slot+0.01 {
			return false
		}
	}
	for i, w := range widest {
		if w > maxW+0.01 {
			blocks[i] = rd.measure(items[i].text, st, w+0.01)
		}
	}
	return true
}

// powerPointBoxWrap is the share of the front plane's distance between
// ticks at which PowerPoint breaks a category label under a right-angled
// box without its height percentage (officeRightAngleMargin).
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's clustered 3-D columns without hPercent, 54
//     slides, 156 labels "1st Qtr" to "4th Qtr" in 18 and 10 pt bold Arial
//     and "Northern Quarter" to "Western Quarter" in 10 pt, front planes'
//     ticks 31.7 to 101.2 pt apart, gap widths 50 to 300, depth
//     percentages 100 and 300, placed and automatic plot areas: against
//     the printed front planes, a share of 0.908 breaks all but six labels
//     as PowerPoint does, and every share from 0.903 to 0.910 all but six
//     to ten; the whole distance misses 58, a margin of 6.0 pt 10. The
//     labels left are not one rule's: on two slides whose front planes
//     have ticks 64.98 pt apart, "4th Qtr", 58.8 pt, breaks on one and
//     stays whole on the other.
const powerPointBoxWrap = 0.908

// keptRoom is the room the first axis labels of a plot area the file
// places take beside it, which PowerPoint keeps (powerPointKeptRoom).
type keptRoom struct {
	placed typeset.Rect
	room   sides
}

// sides holds a length for each side of a plot area: left, right, above
// and below.
type sides [4]float64

// powerPointKeptRoom returns the room PowerPoint keeps for placed, a plot
// area the file places by its inner rectangle (ECMA-376 Part 1, 21.2.2.95
// manualLayout, 21.2.2.97 layoutTarget), whose axes dims hold their first
// labels: those of the value axis before the end its data do not reach
// goes (trimScale). PowerPoint lays the labels out once around placed,
// then lays them out again on the final axis: the room the final labels
// give back on a side, the plot area takes there (keptRoom.grow). A value
// axis whose final labels are narrower, 0 to 90 after 0 to 100, widens the
// plot area away from them; category labels on fewer lines, under the
// wider plot area, lengthen it towards them.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's right-angled 3-D columns without hPercent,
//     values in 18 pt bold Arial, plot areas placed, 78 slides of four
//     decks: on the 44 whose final labels are 0 to 90, or 0 to 900 over
//     data to 900, the front plane takes 0.032 to 0.038 more of the plot
//     area across than up, what a plot area 10.08 pt wider on the left
//     takes back ("100" less "90", "1000" less "900"); on the 34 whose
//     final labels end as the first ones did ("100", "1000", "10" over data
//     to 9) the two shares agree within 0.0065, but for 0.012 and 0.017 on
//     two narrow frames.
//   - probe, pptx: four of those plot areas, 225.4 and 235.2 pt high, count
//     0 to 90 by 10 without the category labels' room too: they grow all
//     the same, the first labels being the axis's before its end goes.
//   - probe, pptx: the same chart, its categories at 17 pt, in frames 401.0
//     to 413.1 pt wide: under 0 to 90 the categories keep "2nd Qtr" on one
//     line where the first labels, counted by 10 with two lines' room,
//     broke it, and the front plane keeps the proportions of the plot area
//     grown left by 10.08 pt and down by 19.44 pt, a line of the labels.
//   - probe, pptx: at hPercent 82 the box, as high as the plot area allows,
//     stands 5.0 pt further left under 0 to 90 than under 0 to 100, centred
//     on the plot area grown left by 10.08 pt (7 slides).
func powerPointKeptRoom(placed typeset.Rect, dims []*dim) keptRoom {
	return keptRoom{placed: placed, room: labelSides(dims)}
}

// grow returns the plot area k keeps room for when the final labels take
// now beside it (labelSides): the placed plot area grown on each side by
// the room those labels give back there.
func (k keptRoom) grow(now sides) typeset.Rect {
	var back sides
	for i := range back {
		back[i] = math.Max(0, k.room[i]-now[i])
	}
	r := k.placed
	r.X -= back[0]
	r.Y -= back[2]
	r.Width += back[0] + back[1]
	r.Height += back[2] + back[3]
	return r
}

// labelSides returns the room the labels of dims take beside the plot
// area, by their own size: the widest label left and right of it, the
// tallest above and below it.
func labelSides(dims []*dim) sides {
	var s sides
	for _, d := range dims {
		i := 3
		switch {
		case d.vertical && d.outside < 0:
			i = 0
		case d.vertical:
			i = 1
		case d.outside > 0:
			i = 2
		}
		for _, l := range d.labels {
			w, h := l.b.rotated()
			if d.vertical {
				s[i] = math.Max(s[i], w)
			} else {
				s[i] = math.Max(s[i], h)
			}
		}
	}
	return s
}

// officeLabelExcess returns how much more room the labels of x, a
// category axis under the plot area, took at the last layout pass than
// one line of them: the length Office adds back to a value axis beside the
// plot area before it counts its labels (officeIntervals), as if the
// category labels had neither wrapped nor turned.
//
// # Corpus evidence
//
//   - probe, xlsx: column charts 145.2 pt high whose six long category
//     labels wrap to two or three lines, or turn by 45 degrees, have plot
//     areas 63.43 and 65.65 pt high, too short for 0 to 50 by 10 by
//     officeIntervals, and Excel labels them 0 to 50 by 10, the count at
//     87.84 pt, the height with labels of one line; line charts over dates
//     whose labels turn have 60.86 pt and 0 to 10 by 2, the count at
//     87.84 pt as well.
//   - probe, xlsx: the same labels turned in charts 116.16, 203.28 and
//     290.4 pt high, plot areas 39.81, 82.17 and 169.29 pt high, are
//     labelled 0 to 60 by 20 and 0 to 50 by 5, the counts at 58.80,
//     145.92 and 233.04 pt.
func (rd *renderer) officeLabelExcess(x *dim) float64 {
	if x == nil || !x.category || x.vertical || x.outside > 0 || !rd.officeLayout() {
		return 0
	}
	if t := x.table; t != nil {
		return rd.officeTableExcess(x, t)
	}
	ext, line := 0.0, 0.0
	for _, l := range x.labels {
		_, h := l.b.rotated()
		ext = math.Max(ext, l.cy+float64(h/2)-x.lineAt)
		if len(l.b.lines) > 0 {
			line = math.Max(line, faceLineHeight(l.b.lines[0], l.b.style.Size))
		}
	}
	if line == 0 {
		return 0
	}
	return math.Max(0, ext-rd.officeLabelGap(x, x.style())-line)
}

// officeTableExcess returns how much more room t, the data table drawn
// under the plot area in place of the labels of x, takes than one line of
// those labels: Office counts the value axis beside the plot area as if
// the category labels stood there on one line (officeLabelExcess).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/ChartDataTable.xlsx's lines over a data
//     table of three series, a plot area 79.6 pt high in 10 pt labels:
//     Excel labels 0 to 4.5 by 0.5, ten labels 8.85 pt apart, which
//     officeIntervals counts on a length of 112.5 to 123.75 pt, the plot
//     area with the table's room less one label line.
func (rd *renderer) officeTableExcess(x *dim, t *dataTable) float64 {
	b := rd.measure("0", x.style(), 0)
	if b == nil || len(b.lines) == 0 {
		return 0
	}
	line := faceLineHeight(b.lines[0], b.style.Size)
	return math.Max(0, t.top+float64(t.height())-x.lineAt-rd.officeLabelGap(x, x.style())-line)
}

// officeIntervals returns the most major intervals Office's automatic
// scale gives a value axis length points long whose labels Office counts
// h points high (officeLabelLine, powerPointLabelHeight): as many labels
// as fit end to end along it, one interval fewer, at least one and at most
// maxAutoTicks.
//
// # Corpus evidence
//
//   - probe, xlsx: on 80 column charts of one series, frames 5 to 30 rows
//     high, labels of 8, 10, 14 and 18 pt Calibri, Excel's choice is the
//     smallest step of 1, 2 and 5 times a power of ten whose labels fit
//     by this count, on every chart. The tightest charts bound the height
//     of a 10 pt label to (11.77, 12.22] pt and of a 14 pt one to more
//     than 17.08 pt (five labels refused on 85.42 pt). Charts too short
//     for two labels keep one interval.
func officeIntervals(length, h float64) int {
	if !numeric.Positive(h) {
		return maxAutoTicks
	}
	return officeClampIntervals(math.Floor(length/h) - 1)
}

// officeLabelIntervals returns the intervals officeIntervals counts for a
// value axis length points long whose labels Office counts h points high,
// without its cap of ten: at least one, at most maxIntervals.
func officeLabelIntervals(length, h float64) int {
	if !numeric.Positive(h) {
		return maxAutoTicks
	}
	return int(math.Max(1, math.Min(math.Floor(length/h)-1, maxIntervals)))
}

// officeCountLength returns the length Office counts the labels of d, a
// value axis up the chart, on: the plot area's length with the room the
// category labels take past one line given back (officeLabelExcess). The
// front plane of a three-dimensional plot is its plot area: the rise of
// its depth does not count. The turned view counts on that front plane
// from its first pass, though it lays its labels out against the flat
// plot area until its last. PowerPoint counts the value axis of a flat
// plot on another length (powerPointFlatLength).
//
// A right-angled box its height percentage sizes (officeRightAngleFill)
// counts, in a placed plot area, on the height of the plot area it fills,
// its front plane and the rise of its depth over officeRightAngleFill,
// which is the plot area's where the height binds and less where the
// width does; in an automatic one, on its front plane. The room the
// category labels take under the plot area, their gap included
// (officeLabelRoom), is given back, on one line or more. PowerPoint counts
// a right-angled box without its height percentage (officeRightAngleMargin)
// the same way in a placed plot area, on the plot area itself, but on that
// plot area alone where its first labels stand clear of the chart's edge
// (powerPointLabelsClear); in an automatic one, on its front plane with the
// room past one line given back and labels of its own height
// (powerPointBoxLabelHeight). Excel and Word give back the room past one
// line there.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's right-angled columns at hPercent 82, values to
//     90 in 18 pt bold Arial (22.25 pt a label), plot areas placed 137.6 to
//     187.4 pt high: under categories on two lines, their last baseline 48.5 pt
//     under the axis, PowerPoint labels 0 to 90 by 10 from 176.4 pt and 0 to
//     100 by 20 at 171.5 pt and under, ten labels' room starting between 222.4
//     and 227.3 pt; at hPercent 50 a box the width binds, 133.2 pt high in a
//     plot area 187.4 pt high, keeps 0 to 100 by 20, the count on the 140.2 pt
//     its box fills. Categories on one line, their baseline 27.7 pt under the
//     axis, keep 0 to 100 by 20 in plot areas up to 191.1 pt high, take 0 to 90
//     by 10 from 196.0 pt and keep 0 to 100 by 50 at 98.0 pt.
//   - probe, pptx: the same chart with its plot area automatic, front planes
//     193.7 and 198.0 pt high under categories on two lines: 0 to 90 by 10,
//     every label printed though neighbours touch. Under categories on one
//     line, their baseline 27.7 pt under the axis, a front plane 185.0 pt high
//     keeps 0 to 100 by 20 and one 214.4 pt high takes 0 to 90 by 10. Without
//     its height percentage the automatic plot keeps 0 to 100 by 20 on a front
//     plane 191.0 pt high and takes 0 to 90 by 10 from 198.1 pt
//     (powerPointBoxLabelHeight).
//   - probe, pptx: the same chart without its height percentage, plot
//     areas placed: under categories on one line, 0 to 100 by 20 in a plot
//     area 191.1 pt high and 0 to 90 by 10 from 196.0 pt; on two lines, by
//     20 up to 171.5 pt and by 10 from 176.4 pt, ten labels' room starting
//     between 222.4 and 227.3 pt as with the percentage. Automatic, under
//     two lines: by 20 on front planes 134.4 and 155.9 pt high, by 10 from
//     177.4 pt (powerPointBoxLabelHeight). Five print by 20 in frames 416.1
//     pt wide, by 10 at 407.1 pt, whatever the box's depth: their first
//     labels stand clear of the chart's edge (powerPointLabelsClear). All 70
//     such slides count as PowerPoint does.
//   - probe, pptx: right-angled 3-D columns over 12 to 30, Calibri 10
//     values, frames 3.0 in wide and 1.4 to 3.3 in high: PowerPoint labels
//     0 to 30 by 10 on front planes 51.5 and 79.4 pt high and by 5 from
//     107.7 pt, three and five labels' room for the trimmed axis
//     (trimmedEnds), then seven. Depth percentages of 50 to 200 and gap
//     depths of 0 to 500 at 2.4 in keep 0 to 30 by 5: the counts of the
//     automatic box (powerPointBoxLabelHeight), which gives none of the
//     category labels' 17.6 pt room back.
//   - litho/pptx: chart-3d's clustered 3-D columns over data up to 5 take
//     0 to 5 by 1 on a front plane 155 pt high in 12 pt labels, room for
//     nine; its projected box, 170 pt, has room for the ten intervals of
//     0.5 PowerPoint refuses.
//   - probe, xlsx: Excel's right-angled columns and bars in frames 8 to
//     20 rows high keep their counts under the rule.
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Chart_3D_Column_.pptx,
//     turned: PowerPoint labels 0 to 5 by 1 and sizes the plot for those
//     labels; counted on the flat plot area, 345 pt high, the first passes
//     would label by 0.5 and keep room for labels such as "4.5".
func (rd *renderer) officeCountLength(d *dim) float64 {
	n := d.length()
	if d.counted.Width > 0 && d.counted.Height > 0 {
		n = d.counted.Width
		if d.vertical {
			n = d.counted.Height
		}
	}
	if d.roomBack {
		return n + rd.officeLabelRoom(d.other)
	}
	return n + rd.officeLabelExcess(d.other)
}

// powerPointFlat reports d, a value axis up a flat PowerPoint chart, which
// PowerPoint counts by powerPointFlatLength.
func (rd *renderer) powerPointFlat(d *dim) bool {
	return rd.c.PowerPoint && d.vertical && !d.category && d.autoLength > 0
}

// powerPointFlatLength returns the length PowerPoint's automatic scale
// counts the labels of a value axis up a flat chart on, in labels of line
// points high, the line of their face at their size (faceLineHeight):
// auto, the height of the plot area the chart's automatic layout gives
// before any axis label takes room, less one such line and
// powerPointFlatInset. As many labels as fit end to end along that length
// are printed, one interval fewer (officeLabelIntervals). The category
// labels do not count, neither their size nor the lines they wrap to, nor
// does a plot area the file places by hand (ECMA-376 Part 1, 21.2.2.95
// manualLayout): PowerPoint counts on its automatic layout's plot area and
// prints every label of that count. The weight of the labels does not
// count; their face does, through its line.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's columns made flat over data to 30, value
//     labels in 18 pt Calibri, frames 2.3 to 3.5 in high, seven sets of
//     thirteen: category labels at 10, 18 and 24 pt, with and without
//     the legend, frames 409.5 and 216 pt wide, with and without tick
//     marks. PowerPoint labels 0 to 40 by 10 up to 3.0 in and 0 to 35 by
//     5 from 3.1 in, in every set, though the category labels change the
//     plot area's height by up to 29 pt: eight labels of 21.97 pt refused
//     on 204.5 pt of automatic plot area and kept on 211.7 pt.
//   - probe, pptx: the same chart in 18 pt Arial, regular or bold, steps
//     at 2.9 in (automatic plot area 197.3 pt) where Calibri steps at 3.1
//     in: Arial's line, 20.70 pt, against Calibri's 21.97.
//   - probe, pptx: column charts 3 in wide under 10 pt category labels,
//     value labels in Calibri 10, 11, 14 and 18, Arial 12 and 18 bold:
//     Calibri 14 keeps eleven labels on 216.0 pt of automatic plot area,
//     Arial 12 refuses eleven on 175.7 pt; together they bound the inset to
//     [10.11, 10.94) pt, the tightest of all the probes.
//   - probe, pptx: 2-D clustered columns over data to 90 in 18 pt bold
//     Arial, the plot area placed 0.68 of the frame high, frames 144 to
//     302 pt high: PowerPoint labels 0 to 100 by 50, by 20 and by 10 at
//     the frame heights the automatic plot area does. In the frame 275.25
//     pt high, plot areas placed 82.7 to 206.7 pt high all keep 0 to 100
//     by 10, eleven labels 8.3 pt apart on the shortest; in a frame 345.6
//     pt high, 103.8 to 207.6 pt, the same.
//   - probe, pptx: 2-D columns over data to 90 under categories in Arial
//     and Calibri at 10, 14 and 18 pt, with long names wrapped to two or
//     three lines and placed legends: every count as the rule gives.
func powerPointFlatLength(auto, line float64) float64 {
	return auto - line - powerPointFlatInset
}

// powerPointFlatInset is the length, in points, PowerPoint's count of a
// flat chart's value axis leaves out of the automatic plot area besides
// one label line (powerPointFlatLength).
const powerPointFlatInset = 10.5

// officeAutoPlot returns the rectangle Office's automatic layout leaves
// the plot area of r's chart and its axis labels (officePlot), though the
// file places the plot area: the layout of a copy of the chart without
// the placement, whose drawing is dropped.
func (rd *renderer) officeAutoPlot(r typeset.Rect) typeset.Rect {
	c := *rd.c
	c.PlotLayout = nil
	auto := *rd
	auto.c = &c
	auto.out = nil
	auto.laidOut = 0
	return auto.officePlot(r)
}

// powerPointLabelsClear reports the first labels of ys, the value axes of
// PowerPoint's right-angled box without hPercent in a plot area the file
// places, laid out before the end of the axis goes (powerPointKeptRoom),
// standing powerPointLabelClearance or more from the chart's left edge.
// PowerPoint then counts the value axis on the placed plot area alone,
// against the axis with the interval no value reaches still on it
// (trimmedEnds), and gives none of the category labels' room back; nearer
// the edge it counts with that room (officeCountLength). A box its
// hPercent sizes gives the room back wherever its labels stand.
func (rd *renderer) powerPointLabelsClear(ys []*dim) bool {
	in, ok := rd.valueLabelsInset(ys)
	return ok && in >= powerPointLabelClearance
}

// valueLabelsInset returns the distance from the chart's left edge to the
// left edge of the labels of ys, value axes whose labels stand left of the
// plot area, and false when they draw none.
func (rd *renderer) valueLabelsInset(ys []*dim) (float64, bool) {
	left := math.Inf(1)
	for _, d := range ys {
		if !d.vertical || d.outside > 0 {
			continue
		}
		for _, l := range d.labels {
			w, _ := l.b.rotated()
			left = math.Min(left, l.cx-float64(w/2))
		}
	}
	if math.IsInf(left, 1) {
		return 0, false
	}
	return left - rd.page.X, true
}

// powerPointLabelClearance is the least distance, in points, from the
// chart's left edge to the first value labels of PowerPoint's placed box at
// which it counts the value axis on the plot area alone
// (powerPointLabelsClear), measured on litho's first labels, laid out at
// Office's gap (officeSideGap) on the untrimmed axis.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's right-angled 3-D columns without hPercent,
//     values to 90 in 18 pt bold Arial, plot areas placed at 0.1138 of the
//     frame from its left edge: under categories in 18 and 17 pt, frames
//     408.6 to 413.1 pt wide print 0 to 90 by 10, the count with the
//     category labels' room, and frames 414.6 pt wide and more 0 to 100 by
//     20, the count on the plot area alone (eight slides, gap widths 50 to
//     300, depth percentages 100 and 300, one series or three); litho's
//     first labels "100" stand 5.59 and 5.78 pt from the edge at 413.1 and
//     414.6 pt.
//   - probe, pptx: the same chart over data to 9, plot areas 191.1 to 235.2
//     pt high, prints 0 to 10 by 2 on six slides, where the room or the
//     trimmed axis counts by 1 on five: "10" stands 13.8 to 14.8 pt from
//     the edge. Over data to 90 and 900 in the same frames, "100" and
//     "1000" stand 5.6 pt and less from it, and the counts take the room.
//   - probe, pptx: on all 78 placed boxes without hPercent of the decks the
//     rule counts as PowerPoint does: litho's first labels stand 5.59 pt or
//     less from the edge on the 38 slides that need the room, 5.78 pt or
//     more on the 13 that need the plot area alone.
const powerPointLabelClearance = 5.68

// powerPointLabelInset is the least distance, in points, PowerPoint keeps
// from the chart's left edge to the first value labels of its right-angled
// box in a plot area the file places, those laid out before the end of the
// axis goes (powerPointKeptRoom): a placed plot area that would put them
// nearer moves right by the difference before the plot area takes back
// the room its final labels give (keptRoom.grow).
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's right-angled 3-D columns without hPercent,
//     values "0" to "100" in 18 pt bold Arial, plot areas placed so that
//     litho's labels would stand 16.5 to 21.7 pt left of the chart's edge
//     (frames 199 to 244 pt wide, categories at 10 pt): PowerPoint prints
//     them 3.40 to 3.43 pt inside it on six slides, the box moved right.
//   - probe, pptx: the same chart on 35 more slides whose first labels
//     would stand nearer the edge than this, ending at "90", "900" or
//     "100" (frames 361.9 to 407.1 pt wide or 3.9 to 4.8 in high, with and
//     without hPercent): PowerPoint prints the final labels 3.6 to 8.7 pt
//     inside the edge; moved by this rule and grown back, litho's print 0.1
//     to 1.4 pt left of PowerPoint's, where without it they print 1.1 to
//     11.2 pt left of them.
const powerPointLabelInset = 3.4

// officeLabelRoom returns the room the labels of x, a category axis under
// the plot area, take below its line, their gap included: down to the
// bottom of their lines, or in PowerPoint to the baseline of the last line
// of an unturned label, the descent under it left out.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's right-angled 3-D columns in placed plot
//     areas, values to 90 in 18 pt bold Arial (22.25 pt a label), category
//     labels printed with their last baseline 27.7 pt under the front plane
//     on one line and 48.5 pt on two: PowerPoint counts 0 to 100 by 20 in
//     plot areas 191.1 pt high and 0 to 90 by 10 from 196.0 pt under one
//     line, by 20 at 171.5 pt and by 10 from 176.4 pt under two, with and
//     without hPercent. Room given back down to the lines' bottom, 31.5 and
//     52.2 pt, counts by 10 at 191.1 and 171.5 pt; any room 1.25 to 5.05 pt
//     shorter than that fits both, and the descent of Arial's line is 3.82
//     pt. The room down to the baseline fits 99 of the 115 placed boxes of
//     the decks: not three whose hPercent box gives up a line of the plot
//     area, nor thirteen in frames 414.6 pt wide and more or over data to 9.
func (rd *renderer) officeLabelRoom(x *dim) float64 {
	if x == nil || !x.category || x.vertical || x.outside > 0 {
		return 0
	}
	ext := 0.0
	for _, l := range x.labels {
		_, h := l.b.rotated()
		bottom := l.cy + float64(h/2)
		if rd.c.PowerPoint && l.b.style.Rotation == 0 {
			bottom = l.cy - float64(l.b.h/2) + l.b.lastBaseline()
		}
		ext = math.Max(ext, bottom-x.lineAt)
	}
	return ext
}

// officeSpanCap is the most units Office's automatic unit gives the data's
// extent on a two-dimensional value axis up the chart, a twentieth of the
// extent added at each end the border rule may extend: ten. The axis,
// rounded out to the unit with the border rule's intervals, may then take
// more, up to as many as its labels fit.
//
// # Corpus evidence
//
//   - probe, xlsx: columns of -4 to 5 in frames 6, 9, 12, 16 and 22 rows
//     high print from -5 to 10 by 5, -6 to 6 by 2, then -5 to 6 by 1 three
//     times in Excel: eleven intervals where labels fit twelve and more,
//     the extent 9.9 units of 1 and 19.8 of 0.5, refused though the
//     tallest axis has room for twenty-five labels.
//   - libreoffice/xlsx: chart2/invertIfNeg_bar.xlsx's columns of -4 to 5
//     run from -5 to 6 by 1 in Excel; chart2/majorTickMark.xlsx's,
//     data_label.xlsx's and fdo54361-1.xlsx's of 1 to 5 from 0 to 6 by 1,
//     the extent 10.5 units of 0.5, with room for twelve and thirteen
//     labels; bar_chart_simple.xlsx's of -2 to 3 from -3 to 4 by 1, 11
//     units of 0.5.
//   - litho/xlsx, litho/docx: charts_line_area's and charts-line-area's
//     100% stacked areas run from 0 to 100% by 10%, ten units of 10%, an
//     axis the border rule does not extend.
const officeSpanCap = maxAutoTicks

// officeHorizontalIntervals returns the most major intervals Office's
// automatic scale gives a value axis drawn across the chart, length points
// long, whose labels are lineH points high: one interval for every
// officeLabelPitch label lines along it, at least one and at most
// maxAutoTicks. The labels' widths do not count. Excel drops the part of
// an interval left at the end; PowerPoint, in a three-dimensional chart of
// a presentation, rounds it to the nearest interval, and counts a
// two-dimensional one by powerPointHorizontalIntervals.
//
// # Corpus evidence
//
//   - probe, xlsx: on 34 bar charts of one series, axes 110 to 688 pt
//     long, labels of 8, 10 and 14 pt Calibri from 5 to 25 pt wide,
//     Excel's choice is the smallest step of 1, 2 and 5 times a power of
//     ten whose intervals are each at least three label lines long, on
//     every chart. At 10 pt the intervals bound the length of three lines
//     to (35.73, 36.70] pt whatever the labels' width: 9 intervals of
//     35.73 pt refused under labels 15 pt wide, 3 of 36.70 pt kept under
//     labels 25 pt wide. At 8 pt intervals of 32.5 pt are kept, at 14 pt
//     intervals of 35.4 pt refused, which a fixed length misses and three
//     rounded lines (29.25 pt and 51.75 pt) fit.
//   - probe, xlsx: on 15 scatter charts, frames 4 to 10 columns wide, the
//     horizontal axis follows the same count, and the vertical one the
//     count of officeIntervals.
//   - probe, pptx: on 64 bar charts of PowerPoint, axes 108 to 421 pt
//     long, labels of 10, 12, 14 and 18 pt Calibri, the choice is the
//     smallest step whose intervals number at most the length over three
//     rounded lines, rounded to the nearest whole number, on every chart:
//     at 12 pt five intervals of 40.55 pt are kept and ten of 41.6 pt
//     refused, which no least length an interval explains; at 18 pt two
//     intervals of 54.06 pt are kept on an axis 108.11 pt long, 1.66
//     times three lines of 21.75 pt. The same labels in Arial 12 pt on
//     16 charts take fewer intervals than this count gives on 10 of them
//     (three refused on 123.54 pt, where 40.5 pt lines give 3.05): not
//     explained.
func officeHorizontalIntervals(length, lineH float64, round bool) int {
	h := officeLabelLine(lineH)
	if !numeric.Positive(h) {
		return maxAutoTicks
	}
	n := length / float64(officeLabelPitch*h)
	if round {
		return officeClampIntervals(math.Round(n))
	}
	return officeClampIntervals(math.Floor(n))
}

// powerPointHorizontalIntervals returns the most major intervals
// PowerPoint's automatic scale gives a value axis drawn across a
// two-dimensional chart: one interval for every powerPointDigitPitch
// widths of a digit of its labels, digit points wide, along length, the
// plot area's length under the chart's automatic layout before any axis
// label takes room, rounded to the nearest whole number, at least one and
// at most maxAutoTicks. The count reads neither the plot area's final
// length, which the category labels beside it shorten, nor a plot area
// the file places by hand (ECMA-376 Part 1, 21.2.2.95 manualLayout), nor
// the labels' number format.
//
// # Corpus evidence
//
//   - probe, pptx: 52 bar charts 2.4 in high over 1.2 to 4.4 and 3.16 to
//     4.45, frames 2.0 to 4.0 in wide, value labels in Calibri 10 and 12,
//     Arial 10 and 12 and Times New Roman 12: PowerPoint labels 0 to 5 by
//     1 where the length holds 4.5 pitches (Calibri 10 from 3.2 in,
//     Calibri 12 and Arial 10 from 3.6 in, Arial 12 at 4.0 in) and 0 to 6
//     by 2 below it, on every chart. The windows bound the pitch to
//     (8.69, 8.99] digits. A digit's width tells the faces apart where
//     their line heights order them the other way: Arial 10, lines 11.5
//     pt, refuses what Calibri 12, lines 14.6 pt, refuses, and keeps what
//     it keeps.
//   - probe, pptx: the same bars under five category names that wrap to
//     two lines and take 35 to 90 pt from the plot area take the counts of
//     one-letter categories frame by frame: 0 to 5 by 1 on a final axis of
//     138.6 pt at 4.0 in, where one-letter categories leave 251.9 pt; the
//     number formats General and #,##0 count alike.
//   - libreoffice/pptx: chart2/tdf48041.pptx places its plot area 180.5 pt
//     wide by hand in a frame 329.2 pt wide; PowerPoint labels its Arial 12
//     axis 0 to 5 by 1, the count of the automatic plot area.
func powerPointHorizontalIntervals(length, digit float64) int {
	if !numeric.Positive(digit) {
		return maxAutoTicks
	}
	return officeClampIntervals(math.Round(length / float64(powerPointDigitPitch*digit)))
}

// powerPointDigitPitch is the length of a major interval of a value axis
// drawn across a PowerPoint chart, in widths of a digit of its labels
// (powerPointHorizontalIntervals).
const powerPointDigitPitch = 8.85

// digitWidth returns the advance of the digit 0 in st, 0 when the text
// stack cannot lay it out.
func (rd *renderer) digitWidth(st TextStyle) float64 {
	if b := rd.measure("0", st, 0); b != nil {
		return b.w
	}
	return 0
}

// officeLabelPitch is the length of a major interval of a value axis drawn
// across the chart, in label lines (officeHorizontalIntervals).
const officeLabelPitch = 3

// officeLabelLine returns the height Excel's and Word's automatic scale
// counts a label of line height lineH as: the line rounded to a whole
// pixel at 96 pixels an inch. A height in proportion to the size, and
// floor or ceiling rounding, miss Excel's charts.
func officeLabelLine(lineH float64) float64 {
	return math.Round(lineH*96/72) * 72 / 96
}

// powerPointLabelHeight returns the height PowerPoint's automatic scale
// counts a label of a value axis up a three-dimensional plot as, but for
// its automatic right-angled box (powerPointBoxLabelHeight), for its font size
// in points: 1.28 points a point less 0.79, whatever the face. The windows
// below are those of flat plots counted on their plot area, which bound the
// height there; PowerPoint counts a flat plot's axis on another length, in
// lines of the labels' face (powerPointFlatLength). On those plot areas no
// rounding of the line, at 96, 100 or 120 pixels an inch, to the nearest
// pixel, up or down, fits the 10, 11, 14 and 18 point charts together;
// 1.26 to 1.31 points a point with an offset of -0.48 to -1.16 points does.
//
// # Corpus evidence
//
//   - probe, pptx: 16 column charts 3 in wide, value labels in Calibri 14
//     and 11: 14 pt refuses eleven labels on 186.33 pt and keeps them on
//     189.21 pt, a label in (16.94, 17.20] pt; 11 pt refuses eleven on
//     144.89 pt and keeps them on 147.81, (13.17, 13.44] pt. The line
//     rounded at 120 pixels an inch, 16.8 pt at 14 pt, keeps eleven on
//     186.33 pt.
//   - probe, pptx: 18 column charts 1.4 to 3.3 in high: Calibri 18
//     refuses four labels on 88.7 pt, more than 22.17 pt a label; Arial
//     18 bold lies in (20.27, 22.40] pt, Arial 12 in (13.70, 16.32].
//   - libreoffice/pptx: chart2/stacked-non-stacked-mix-y-axis.pptx keeps
//     nine 18 pt Calibri labels on an axis whose gridlines span 202.32 pt,
//     at most 22.48 pt a label.
//   - probe, pptx: 10 pt Calibri keeps six labels on 72.8 pt, at most
//     12.13 pt a label.
//   - probe, pptx: PowerPoint prints a chart's text at its size rounded
//     to 0.72 pt (14 pt at 13.68, 11 pt at 10.8, 12 pt at 12.24); the
//     printed size's line misses the same windows.
func powerPointLabelHeight(size float64) float64 {
	return float64(1.28*size) - 0.79
}

// officeClampIntervals returns n intervals, at least one and at most
// maxAutoTicks.
func officeClampIntervals(n float64) int {
	return int(math.Max(1, math.Min(n, maxAutoTicks)))
}

// officeSharesAxis reports a group Office draws against first, the value
// axis of the chart's first group, in place of own, its value axis: one
// the file deletes (ECMA-376 Part 1, 21.2.2.40 delete) while first is
// shown. The group's values join that axis's range, and no scale of its
// own is resolved. LibreOffice keeps a scale of its own for the deleted
// secondary axis.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx's "Line - Column"
//     and "Column - Area" sheets, columns of 1 and 2 with a line or area
//     of 4 and 3 on secondary axes both deleted, are drawn by Excel on one
//     axis from 0 to 4.5, the line and columns at their values on it.
func (rd *renderer) officeSharesAxis(own, first *Axis) bool {
	return rd.office() && own.Deleted && first != nil && first.Kind == ValueAxis && !first.Deleted
}

// officeBubbleDiameter returns the diameter Office gives the largest
// bubble of a chart its layout places, at a bubble scale of 100: 0.2307
// of the smaller side of the chart, less the rooms of its title and its
// legend, and 2.4 points less, whatever the plot area its axis labels
// leave; 0 when Office's layout does not place the chart. The room left
// is the rectangle officePlot returns with the pads it takes back at each
// edge.
//
// # Corpus evidence
//
//   - probe, xlsx: one bubble of size 1 on axes fixed from 0 to 10, in
//     frames 4 columns wide and 6, 10, 14, 18 and 24 rows high, 8 and 12
//     columns wide and 10 rows high, prints 17.78, 31.16, 44.56, 45.28,
//     45.28, 31.16 and 31.16 pt across, within 0.01 pt of the rule on the
//     frames' 87.44, 145.48, 203.54 and 206.66 pt sides; plot areas
//     166.67 pt wide and 168.88 and 226.9 pt high hold bubbles of 44.56
//     and 45.28 pt. A 14 pt title takes 26.06 pt, a bottom legend in 9 pt
//     22.81 pt and both 48.9 pt (25.15, 25.90 and 19.88 pt bubbles). The
//     same charts with the chart style of Excel 2013 (c14 style 102, 9 pt
//     text, translucent bubbles without a line) print the same untitled
//     bubbles.
//   - litho/xlsx: charts_scatter_bubble's largest bubble is 21.85 pt
//     across in Excel, litho's by the rule 21.78 pt;
//     libreoffice/xlsx: chart2/bubble_chart_simple.xlsx's 34.63 pt,
//     litho's 34.53 pt; litho/pptx: chart-scatter-bubble's 84.22 pt in
//     PowerPoint, litho's 83.82 pt. Each is also about a quarter of its
//     plot area's smaller side, which the probe's frames refute.
func (rd *renderer) officeBubbleDiameter() float64 {
	room := rd.officeRect
	if !above(room.Width, 1) || !above(room.Height, 1) {
		return 0
	}
	side := math.Min(room.Width+2*officePad, room.Height+officeTopPad+officePad)
	return math.Max(0, float64(officeBubbleSlope*side)-officeBubbleLess)
}

// officeBubbleSlope and officeBubbleLess give the largest bubble's
// diameter from the chart's smaller side (officeBubbleDiameter).
const (
	officeBubbleSlope = 0.2307
	officeBubbleLess  = 2.4
)

// officeBubbleScale returns the factor Office gives the largest bubble's
// diameter at a bubble scale of s, a share of 100 % from 0 to 3
// (ECMA-376 Part 1, 21.2.2.21 bubbleScale): s (1 + k) / (s + k), with k
// officeBubbleKnee, 1 at 100 %. The diameter does not grow in proportion
// to the scale: it is 0.13 of the full size at 10 % and 2.05 times it at
// 300 %.
//
// # Corpus evidence
//
//   - probe, xlsx: a bubble of size 4 beside one of size 1, at scales 10,
//     25, 50, 75, 100, 150, 200, 250 and 300, in frames 8 columns by 10
//     and by 20 rows: the largest bubble is 3.94, 9.42, 17.62, 24.81,
//     31.16, 41.91, 50.64, 57.88 and 63.97 pt across in the short frames
//     and 8.15, 19.54, 36.54, 51.44, 64.64, 86.92, 105.03, 120.04 and
//     132.67 pt in the tall ones, the same shares of the size at 100 in
//     both, within 0.3 % of the rule; the bubble of size 1 is half the
//     other at every scale.
func officeBubbleScale(s float64) float64 {
	return float64(s*(1+officeBubbleKnee)) / (s + officeBubbleKnee)
}

// officeBubbleKnee is the bubble scale, as a share of 100 %, at which
// Office's largest bubble reaches half the size it reaches without bound
// (officeBubbleScale): 10/3.
const officeBubbleKnee = 10.0 / 3

// officeBubbleShare is the diameter of the largest bubble of an Office
// bubble chart whose file places its plot area, at a bubble scale of 100,
// in the plot area's smaller side; a bubble's area, or its width under
// sizeRepresents w, is in proportion to its size. A chart Office's layout
// places takes officeBubbleDiameter instead. LibreOffice gives the
// largest bubble that share as its radius.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_scatter_bubble's bubbles of sizes 2 to 12 are
//     8.92 to 21.85 pt across in Excel, the diameter over the square root
//     of the size 6.31 for each, the largest 0.252 of the plot area's
//     86.63 pt height.
const officeBubbleShare = 0.25

// officeXZero reports a chart whose scatter or bubble x axis the
// automatic scale extends to zero as it does a value axis: Office's, where
// a range of positive (or negative) x values whose minimum is under 5/6
// of its maximum starts at zero ([scaleOptions] zero). LibreOffice's x
// axis takes the border rule alone. No print measures an x range whose
// minimum is 5/6 of its maximum or more.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/fdo70609.xlsx's scatter of x 1 to 4 prints
//     its x axis from 0 to 4 by 0.5 in Excel, chart2/markerColor.xlsx's of
//     x 1 to 3 from 0 to 3 by 0.5; the border rule alone starts them at
//     0.5. chart2/dispBlanksAs_2013.xlsx's x values of text, counted 1 to
//     5, print from 0 to 6 by 1, where the border rule alone gives 0.5 to
//     5.5 by 0.5.
//   - litho/xlsx, litho/docx, litho/pptx: every scatter and bubble x axis
//     of charts_scatter_bubble, charts_labels_trend_errors,
//     charts-scatter-bubble-radar, charts-trendlines-errorbars and
//     chart-scatter-bubble, x from 1 to 10 and from 1.2 to 8.8, starts at 0
//     in Excel, Word and PowerPoint.
//   - probe, xlsx: bubbles at x 2 and 8 print their x axis from 0 to 10
//     by 1 in Excel.
func (rd *renderer) officeXZero() bool { return rd.office() }

// officeBubbleRoom widens the data range of d, an axis of an Office bubble
// chart, at each end by officeBubbleMargin of its extent from zero, the
// room Office's automatic scale gives the bubbles, whatever their sizes
// and the plot area's. The widened range takes no further interval from
// the border rule.
//
// # Corpus evidence
//
//   - probe, xlsx: eight bubble charts of one or two bubbles, (1, 1),
//     (9, 9), (0.2, 50), (100, 100), (1, 1) and (9, 9) of sizes 1 and 4
//     either way, (2, 2) and (8, 8), (5, 0.5) and (5, 9.5), print the
//     axes of litho's automatic scale over the data widened so by any
//     margin from 0.1125 to 0.1425: from -2 to 12 by 2 for (1, 1) and
//     (9, 9), from 0 to 10 by 1 for (2, 2) and (8, 8).
//   - litho/xlsx: charts_scatter_bubble's bubbles at y from 2.1 to 16.2
//     print their axis from -5 to 20 by 5: a margin above 0.1296.
//   - litho/pptx: chart-scatter-bubble's bubbles at x from 1 to 5.5 and
//     y from 5 to 30 print their axes from 0 to 7 and from 0 to 35: a
//     margin from 0.0909 to 0.1667, where the border rule would take the
//     widened 34.05 to 40.
//   - libreoffice/xlsx: chart2/bubble_chart_simple.xlsx's bubbles at x 1
//     and y 0, 2 and 4 print their axes from 0 to 1.2 by 0.2 and from -1
//     to 5 by 1.
func officeBubbleRoom(d *dim) {
	if d.lo > d.hi {
		return
	}
	e := float64(officeBubbleMargin * (math.Max(d.hi, 0) - math.Min(d.lo, 0)))
	d.lo, d.hi = d.lo-e, d.hi+e
}

// officeBubbleMargin is the share of an axis's extent Office adds at each
// end of a bubble chart's data (officeBubbleRoom), inside the margins
// measured.
const officeBubbleMargin = 0.135

// officeBubbleLabelGap is the distance from a bubble's edge to its data
// label, which Office sets right of the bubble, centred on it, when the
// file states no position.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_scatter_bubble's bubble-size labels start 5.2 to
//     5.7 pt right of their bubbles' edges in Excel, the ink of a digit
//     half a point inside its advance, their middles within 0.6 pt of the
//     bubbles' centres.
const officeBubbleLabelGap = 5.2

// officeLabelInsetX and officeLabelInsetY are how far a data label's text
// stands from the left and top edges of its box, which a manual layout in
// the edge mode places, in points.
//
// # Corpus evidence
//
//   - poi/xlsx: 45540_classic_Footer.xlsx, printed at 90 %, sets the text of
//     its seven 12 pt bold Arial pie labels, centred line under line, 2.67
//     to 2.82 pt right of the edge their manual layouts give and its first
//     baseline 11.56 pt under the top edge, 1.79 pt above the line's
//     ascent: 3.0 and 2.0 pt before the scale.
const (
	officeLabelInsetX = 3.0
	officeLabelInsetY = 2.0
)

// officeLabelShare is the widest a pie's data label grows before its text
// wraps, as a share of the chart's width, its insets included.
//
// # Corpus evidence
//
//   - poi/xlsx: 45540_classic_Footer.xlsx's 528.9 pt wide chart wraps
//     "Finance - Investment Banking" after "Finance -" and "Investment"
//     and "Finance - Sales and Trading" after "Sales", and keeps "Finance -
//     Company", 99.6 pt, on a line: lines no wider than 101.0 pt, a fifth
//     of the chart less the insets 100.4.
//   - libreoffice/pptx: chart2/tdf146487.pptx's labels state a c15:layout
//     box 0.38 of the chart wide, and PowerPoint prints "Green,
//     $7,654,321" on one line, wider than a fifth of the chart: a label's
//     stated width takes the share's place ([Labels.Width]).
const officeLabelShare = 0.2

// officeLineLabels documents where Office sets the data label of a line
// chart's point that states no position: right of the point, where
// LibreOffice sets it above (ECMA-376 Part 1, 21.2.2.48 dLblPos leaves
// the default to the application).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/deleted_data_labels.xlsx prints the label
//     "1" of its first line's first point right of the marker;
//     sc/tdf134553.xlsx sets its labels, before their manual layouts move
//     them, centred on their points' heights right of them.
const officeLineLabels = LabelRight

// officeArrowScale is the length and width of the arrow head Office ends
// a data label's leader line with, as a multiple of the line's width
// (ECMA-376 Part 1, 20.1.2.2.15 headEnd, its medium size).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf134553.xlsx draws a triangle 6.0 pt long and
//     6.0 wide on a leader 1.5 pt wide.
const officeArrowScale = 4.0

// officeLeaderGap, officeLeaderStub and officeLeaderWidth draw the leader
// line of a pie's data label: it ends officeLeaderGap points from the
// label's text after a level stub of officeLeaderStub points, a black
// line officeLeaderWidth points wide.
//
// # Corpus evidence
//
//   - poi/xlsx: 45540_classic_Footer.xlsx, printed at 90 %, draws its seven
//     leader lines 0.45 pt wide in black, each a 4.08 pt level stub ending
//     1.35 to 1.47 pt from the first glyph of its label's line, joined
//     straight to the sector's edge: 0.5, 4.5 and 1.5 pt before the scale.
const (
	officeLeaderGap   = 1.5
	officeLeaderStub  = 4.5
	officeLeaderWidth = 0.5
)

// officeInvertBorder outlines a negative bar Office fills inverted when
// its series has no outline of its own.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/invertIfNeg_bar.xlsx's bar of -4, whose
//     series states no line and a white inverted fill, prints white with
//     a black 0.75 pt outline in Excel.
//   - litho/pptx: chart-bar's bars of -2 and -4, inverted without a fill
//     of their own, print white with a black outline in PowerPoint.
//   - litho/xlsx: charts_labels_trend_errors's bar of -5 the same in
//     Excel.
var officeInvertBorder = &Stroke{Color: typeset.Black, Width: 0.75}

// officeAcrossBox reports pj, Office's right-angled box without its height
// percentage in a plot area its layout places (officeRightAngleMargin),
// whose value axis across the page Office counts on the plot area the box
// fills, its depth's rise and margin included, rather than on its front
// plane (officeHorizontalIntervals).
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's right-angled 3-D bars, six automatic plots
//     2.0 to 4.0 in wide, values in 10 pt Calibri: PowerPoint labels 0 to 40
//     by 20, 0 to 30 by 10 four times and 0 to 30 by 5, the counts of the
//     plot areas, 106.0 to 250.0 pt wide; on front planes as long as
//     PowerPoint's within 0.3 pt (labelRoomFrom), 91.1 to 226.5 pt, the
//     count is by 20 and by 10 on two of them.
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/BusinessPerformancetest21_with_content_TP10209823.xltx,
//     Excel: the 3-D bars of "Operating Margin" label 9 to 13% by 1%, four
//     intervals, on a front plane 143.0 pt long, which holds three pitches
//     of 36.0 pt at 10 pt; counted on its front plane litho's axis takes 10
//     to 14% by 2%, on its plot area 10 to 13% by 1%.
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/3D_Bar-O12-XL-Charts.xlsx's
//     bars keep Excel's 0 to 6 by 1 and 0 to 10 by 2 either way.
func (rd *renderer) officeAcrossBox(pj *projection) bool {
	return pj != nil && pj.kept && rd.fixed == nil
}

// placedLegendRoom reports a legend the file places beside a chart Office
// lays out (ECMA-376 Part 1, 21.2.2.95 manualLayout in the legend,
// 21.2.2.101 legendPos), at the right in PowerPoint and Excel, at the left
// in PowerPoint: Office draws the legend where the file puts it, and keeps
// the plot area and its labels clear of the legend its own layout would
// draw on that side (officeSideLegend), as wide as its widest entry
// (officeSideLegendWidth), however narrow or wide the placed one. Placed
// legends at the top or bottom, Excel's at the left and Word's are not
// measured and keep LibreOffice's distance.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's legend, placed 0.808 of the chart from its
//     left edge and 0.187 of it wide, entries in 17 pt bold Arial, beside
//     right-angled 3-D columns in an automatic plot area: in frames 216 pt
//     wide, where the placed legend is 40.3 pt wide and breaks "East" over
//     two lines, PowerPoint's front plane ends 42.5 to 51.8 pt left of it,
//     on 32 slides; LibreOffice's distance to the placed legend made litho's
//     18 to 34 pt wider, and the legend of PowerPoint's layout, 66.9 pt
//     wide, puts its edges within 2.1 pt. In frames 409.5 pt wide, where the
//     placed legend is about as wide as its entries, litho's front planes
//     ended 3.7 to 4.8 pt short of PowerPoint's right edge, and end 0.2 to
//     1.7 pt past it under this rule, on 64 slides.
//   - probe, pptx: test.pptx's 2-D columns beside the same legend, plot
//     area automatic, frames 409.5 pt wide: the plot area ended 4.95 pt
//     short of PowerPoint's right edge, and ends 0.67 pt past it; in frames
//     216 pt wide its edges stand within 1.11 pt of PowerPoint's, on 4
//     slides.
//   - probe, pptx: the same legend placed at the left, 40.3 pt wide, beside
//     the 3-D columns in frames 216 pt wide: PowerPoint's front plane
//     starts 76.3 pt right of the placed legend's edge, on 4 slides;
//     LibreOffice's distance made litho's start 28.7 pt left of it, and
//     the legend of PowerPoint's layout puts it 1.13 pt right of it, the
//     value axis counted as PowerPoint's on all four.
//   - libreoffice/pptx: chart2/tdf122765.pptx's pie, beside a legend
//     placed at the left over the pie's room, keeps its size and stands
//     1.5 pt left of PowerPoint's centre, where LibreOffice's distance put
//     it 2.0 pt right.
//   - probe, pptx: the same legend placed at the right 0.40 of the chart
//     wide, wider than its entries, frames 409.5 pt wide: PowerPoint's
//     front plane runs under the placed legend's left part and ends 0.9 to
//     1.3 pt short of where this rule ends it, on 4 slides.
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/StatusReportforProjectSponsors_TP10204408.xltx,
//     Excel: the columns of "Schedule and Budget Variance", beside a legend
//     placed at the right that breaks "Schedule Variance in Days": the
//     category labels start within 0.5 pt of Excel's and break as Excel
//     breaks them, where LibreOffice's distance put them 14 to 16 pt off,
//     "Campaign message developed" on two lines instead of three.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx, Excel: page 13's
//     columns beside a placed right legend that breaks "Northeast": value
//     and category labels within 0.9 pt of Excel's, where LibreOffice's
//     distance put them 6.5 to 6.9 pt right.
func (rd *renderer) placedLegendRoom() bool {
	lg := rd.c.Legend
	if lg == nil || lg.Layout == nil || lg.Overlay || !rd.officeLayout() {
		return false
	}
	return lg.Position == LegendRight && !rd.c.Word || lg.Position == LegendLeft && rd.c.PowerPoint
}

// powerPointBoxLabelHeight returns the height PowerPoint's automatic scale
// counts a label of the value axis up the chart as under its right-angled
// box without its height percentage in a plot area its layout places, for
// the labels' font size in points: the size PowerPoint prints them at,
// rounded to powerPointSizeStep, and powerPointBoxLabelLead, whatever the
// face. The box counts on its front plane, with the room the category
// labels take past one line given back (officeLabelExcess), and prints
// every label of its count.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's right-angled 3-D columns without hPercent,
//     plot area automatic, 96 slides of five decks: values to 90 in 10 pt
//     Calibri, 14 and 18 pt bold Arial, to 9 in 18 pt bold Arial, to 30 in
//     10 pt Calibri and in 18 pt bold Arial and Calibri, categories on one
//     line and on two. On PowerPoint's own front planes (tick marks) the
//     counts bound a label to (11.62, 12.10] pt at 10 pt, (14.90, 15.62] at
//     14 pt, (19.75, 19.80] at 18 pt bold Arial and (19.54, 20.57] at 18 pt
//     Calibri: no line of the face, no share of a flat plot's label
//     (powerPointLabelHeight, 17.13 and 22.25 pt at 14 and 18 pt) and no
//     length added to the front plane fits them all; the printed size (13.68
//     at 14 pt) and 1.75 to 1.80 pt does. On litho's front planes, within
//     0.5 pt of PowerPoint's, which rounds them to 0.72 pt (labelRoomFrom),
//     the windows are (11.43, 12.06], (14.91, 15.62], (19.693, 19.696] and
//     (19.58, 20.61] pt, 1.693 to 1.696 pt over the printed size: this lead
//     counts all 96 slides as PowerPoint does. Giving the category labels'
//     whole room back on these front planes, as a placed box does, counts
//     17 of them a step finer.
//   - probe, pptx: the same chart over data to 9 in 18 pt bold Arial prints
//     ten labels on a front plane 198.0 pt high, neighbours overlapping.
func powerPointBoxLabelHeight(size float64) float64 {
	return float64(math.Round(size/powerPointSizeStep)*powerPointSizeStep) + powerPointBoxLabelLead
}

// powerPointSizeStep is the step, in points, PowerPoint rounds the size of
// a chart's text to when it prints it: 14 pt at 13.68, 11 pt at 10.8, 12 pt
// at 12.24 (powerPointLabelHeight).
const powerPointSizeStep = 0.72

// powerPointBoxLabelLead is the height, in points, a label of the value axis
// of PowerPoint's automatic right-angled box counts over its printed size
// (powerPointBoxLabelHeight).
const powerPointBoxLabelLead = 1.694
