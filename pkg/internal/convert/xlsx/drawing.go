package xlsx

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// nsXDR is the spreadsheet drawing namespace (ECMA-376 Part 1, 20.5).
const nsXDR = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"

// The graphic data URIs of a graphic frame (ECMA-376 Part 1, 20.1.2.2.17).
const (
	uriChart   = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	uriDiagram = "http://schemas.openxmlformats.org/drawingml/2006/diagram"
	// uriChartEx is the graphic data of an Office 2016 chart (MS-ODRAWXML,
	// 2.24.3 chartex: histograms, box and whisker, funnel, waterfall,
	// sunburst, treemap and region map charts), which a workbook places in
	// an mc:Choice of the cx1 or cx2 namespaces.
	uriChartEx = "http://schemas.microsoft.com/office/drawing/2014/chartex"
)

// nsC is the DrawingML chart namespace (ECMA-376 Part 1, 21.2).
const nsC = "http://schemas.openxmlformats.org/drawingml/2006/chart"

// userShapes returns the shapes the chart drawing part draws over the
// chart of d (ECMA-376 Part 1, 21.3.2.18 userShapes), as one picture in
// the chart's box, nil for none. A shape anchored by fractions of the
// chart (21.3.2.21 relSizeAnchor) is read as a sheet drawing's, its
// elements those of the spreadsheet drawing (21.3.2: the chart drawing's
// sp, grpSp, pic, cxnSp mirror 20.5.2's); one of an absolute size
// (21.3.2.1 absSizeAnchor) is left out and reported.
func (w *sheetReader) userShapes(part string, d *sheet.Drawing) *layout.Picture {
	r := w.r
	root, err := r.pkg.ParseXML(r.ctx, part, append(understood, ooxml.NSChartDrawing))
	if err != nil {
		if !r.stop(err) {
			r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the shapes over chart %q do not parse: %v", warn.Shown(d.Name), err))
		}
		return nil
	}
	anchors, more := ooxml.ChartShapes(root)
	var leaves []leaf
	for _, a := range anchors {
		if a.Absolute {
			r.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a shape of absolute size over chart %q is left out", warn.Shown(d.Name)))
			continue
		}
		for _, obj := range a.Objects {
			switch obj.Local {
			case "sp", "grpSp", "pic", "cxnSp":
				if o := asSheetDrawing(obj, 0); !hidden(o) {
					w.leaves(part, o, a.X, a.Y, a.Width, a.Height, 0, &leaves)
				}
			case "graphicFrame":
				r.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a chart or table drawn over chart %q is left out", warn.Shown(d.Name)))
			}
		}
	}
	if more {
		r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("chart %q holds more than %d shapes: the rest are left out", warn.Shown(d.Name), ooxml.MaxChartShapes))
	}
	if len(leaves) == 0 {
		return nil
	}
	return r.composite(leaves, &sheet.Drawing{})
}

// asSheetDrawing returns a copy of the chart drawing element e with its
// chart drawing elements in the spreadsheet drawing namespace, which
// names the same elements, for the sheet's drawing reader. The parser
// holds the tree to [ooxml.MaxDepth] levels, which bounds the copy.
func asSheetDrawing(e *ooxml.Element, depth int) *ooxml.Element {
	out := *e
	if out.Space == ooxml.NSChartDrawing {
		out.Space = nsXDR
	}
	if depth > ooxml.MaxDepth {
		out.Children = nil
		return &out
	}
	out.Children = make([]*ooxml.Element, len(e.Children))
	for i, k := range e.Children {
		out.Children[i] = asSheetDrawing(k, depth+1)
	}
	return &out
}

// maxDrawings caps the drawings of one sheet. Anti-DoS guard, not
// spec-mandated: a dashboard holds a few dozen pictures and charts.
const maxDrawings = 4096

// maxGroupDepth caps the nesting of shape groups walked at
// [limits.MaxSourceGroupDepth], which says why.
const maxGroupDepth = limits.MaxSourceGroupDepth

// chartShapes reads the chart part named part through the DrawingML chart
// reader, nil with a warning when it does not parse, and returns the name
// of the drawing part of the shapes drawn over it, "" for none. The
// chart's warnings become the document's, and its series read the sheets'
// cells through [reader.rangeValues] when their part holds no cache.
func (r *reader) chartShapes(part string) (*chart.Chart, string) {
	c, shapes, err := ooxml.ParseChartShapes(r.ctx, r.pkg, part, r.loadPicture)
	if err != nil {
		if r.stop(err) {
			return nil, ""
		}
		r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("chart %s does not parse and is left out: %v", warn.Shown(part), err))
		return nil, ""
	}
	for _, w := range c.Warnings {
		r.warn(w.Code, w.Effect, w.Message)
	}
	r.charts = true
	c.Resolver = func(ref string) []chart.Value {
		return r.chartData(chartRange{ref: ref, resolver: true}, func() []chart.Value { return r.rangeValues(ref) })
	}
	visible := c.VisibleOnly
	c.Cells = func(ref string) []chart.Value {
		return r.chartData(chartRange{ref: ref, visible: visible}, func() []chart.Value { return r.cellValues(ref, visible) })
	}
	c.FormatResolver = r.rangeFormat
	c.Locale = r.locale
	return c, shapes
}

// chartRange names what a chart reads from the cells: the formula ref
// through [reader.cellValues] under visible, or through
// [reader.rangeValues] when resolver is set.
type chartRange struct {
	ref               string
	visible, resolver bool
}

// chartValueCost is what one value a chart reads from the cells costs the
// conversion's budget, as the chart reader charges the values of a cache:
// the value, 32 bytes on a 64-bit platform, and what drawing its point
// holds while the chart is drawn.
const chartValueCost = 64

// chartData returns the values read gives for the chart range k, read
// once for every chart, and every drawing of a chart, that names it, and
// charged to the conversion's budget at chartValueCost a value for as long
// as the workbook is converted: a chart reads its series' ranges each time
// it is drawn and described, on each page it crosses, so 255 series of
// one column of 32,000 cells would otherwise hold 8 million values a time,
// uncharged. A range whose values the budget cannot hold reads none, and
// the refusal stops the conversion.
func (r *reader) chartData(k chartRange, read func() []chart.Value) []chart.Value {
	if v, ok := r.chartCells[k]; ok {
		return v
	}
	v := read()
	if !limits.BudgetFrom(r.ctx).Take(int64(len(v)), chartValueCost, "chart data") {
		v = nil
	}
	if r.chartCells == nil {
		r.chartCells = make(map[chartRange][]chart.Value)
	}
	r.chartCells[k] = v
	return v
}

// cellValues returns the values of the cells the formula ref names, as
// Excel draws a chart from them whatever its cache holds, without the
// cells of hidden rows and columns when visible is set (ECMA-376 Part 1,
// 21.2.2.143 plotVisOnly); nil when an area names no sheet of the
// workbook, or spans rows and columns both, as the categories of several
// levels do, whose cache holds the innermost level alone.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/hidden_cells.xlsx, plotVisOnly 0, caches
//     the two visible rows of four; Excel plots the four.
//   - libreoffice/xlsx: chart2/barchart_totalsrow.xlsx's first chart
//     caches values its cells do not hold; Excel draws the cells'.
func (r *reader) cellValues(ref string, visible bool) []chart.Value {
	names, areas := sheetAreas(ref)
	var out []chart.Value
	for i, area := range areas {
		if area.LastRow > area.FirstRow && area.LastColumn > area.FirstColumn {
			return nil
		}
		var sh *sheet.Sheet
		for _, cand := range r.doc.Sheets {
			if cand.Name == names[i] && names[i] != "" {
				sh = cand
				break
			}
		}
		if sh == nil {
			return nil
		}
		area = r.withoutTotals(sh, area)
		if visible {
			out = append(out, sheet.ChartVisibleValues(sh, area)...)
		} else {
			out = append(out, sheet.ChartValues(sh, area)...)
		}
		if len(out) >= chart.MaxPoints {
			// A series draws at most chart.MaxPoints points: the areas
			// past them are not read.
			out = out[:chart.MaxPoints:chart.MaxPoints]
			break
		}
	}
	if out == nil && len(areas) > 0 {
		out = []chart.Value{}
	}
	return out
}

// withoutTotals returns the area of sheet sh a chart draws from area: a
// column of a table's data rows that ends on the table's totals rows
// stands for the column's data alone, and loses those rows. Excel reads
// such a range as the table column it covers, whose totals a chart leaves
// out; a range that runs past the table keeps every row.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/barchart_totalsrow.xlsx: a table A1:D9 with
//     one totals row; Excel plots seven values for the range D2:D9 of the
//     first sheet's chart, rows 2 to 8, and nine for D2:D10 of the second
//     sheet's, the totals row 9 among them.
func (r *reader) withoutTotals(sh *sheet.Sheet, area sheet.Range) sheet.Range {
	if area.FirstColumn != area.LastColumn {
		return area
	}
	for _, t := range r.tableAreas {
		ta := t.area
		if t.sh != sh || t.totals <= 0 || area.FirstColumn < ta.FirstColumn || area.FirstColumn > ta.LastColumn {
			continue
		}
		last := ta.LastRow - t.totals
		if area.LastRow == ta.LastRow && area.FirstRow > ta.FirstRow && area.FirstRow <= last {
			area.LastRow = last
		}
		return area
	}
	return area
}

// rangeFormat returns the number format of the first cell the formula ref
// names, as [reader.rangeValues] reads the range; false when no area
// names a sheet of the workbook.
func (r *reader) rangeFormat(ref string) (string, bool) {
	names, areas := sheetAreas(ref)
	for i, area := range areas {
		for _, sh := range r.doc.Sheets {
			if sh.Name == names[i] && names[i] != "" {
				return sheet.ChartFormat(sh, &r.doc.Default, area), true
			}
		}
	}
	return "", false
}

// rangeValues returns the values of the cells the formula ref names
// ("Sheet1!$B$2:$B$5", "'My sheet'!$B$2:$B$5", or several areas in
// parentheses separated by commas; ECMA-376 Part 1, 21.2.2.115 and
// 18.17.2.3), each area as sheet.ChartValues reads it, in order; nil when
// no area names a sheet of the workbook.
func (r *reader) rangeValues(ref string) []chart.Value {
	names, areas := sheetAreas(ref)
	var out []chart.Value
	for i, area := range areas {
		for _, sh := range r.doc.Sheets {
			if sh.Name != names[i] || names[i] == "" {
				continue
			}
			out = append(out, sheet.ChartValues(sh, r.withoutTotals(sh, area))...)
			break
		}
		if len(out) >= chart.MaxPoints {
			// A series draws at most chart.MaxPoints points: the areas
			// past them are not read.
			return out[:chart.MaxPoints:chart.MaxPoints]
		}
	}
	return out
}

// drawing reads the drawing part the sheet's relationship id names
// (ECMA-376 Part 1, 20.5.2.35 wsDr): each anchor in drawing order, its
// pictures and shapes as one picture, its chart as a chart. The form
// controls of the legacy VML drawing are read by [sheetReader.controls].
func (w *sheetReader) drawing(id string) error {
	r := w.r
	rel, ok := r.pkg.RelationshipByID(w.r.ctx, w.part, id)
	if !ok || rel.External || rel.Type != relDrawing || !r.pkg.Has(rel.Target) {
		return nil
	}
	root, err := r.pkg.ParseXML(r.ctx, rel.Target, understood)
	if err != nil {
		if isMalformed(err) {
			r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the drawings of sheet %q do not parse: %v", warn.Shown(w.sh.Name), err))
			return nil
		}
		return err
	}
	for _, a := range root.Kids() {
		if len(w.sh.Drawings) >= maxDrawings {
			r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("sheet %q holds more than %d drawings: the rest are left out", warn.Shown(w.sh.Name), maxDrawings))
			break
		}
		var d sheet.Drawing
		switch {
		case a.Is(nsXDR, "twoCellAnchor"):
			d.From = r.anchorOf(a.Child(nsXDR, "from"))
			to := r.anchorOf(a.Child(nsXDR, "to"))
			d.To = &to
		case a.Is(nsXDR, "oneCellAnchor"):
			d.From = r.anchorOf(a.Child(nsXDR, "from"))
			d.Width, d.Height = extent(a.Child(nsXDR, "ext"))
		case a.Is(nsXDR, "absoluteAnchor"):
			d.Absolute = true
			pos := a.Child(nsXDR, "pos")
			d.X, _ = ooxml.EMU(attr(pos, "x"))
			d.Y, _ = ooxml.EMU(attr(pos, "y"))
			d.X, d.Y = max(0, d.X), max(0, d.Y)
			d.Width, d.Height = extent(a.Child(nsXDR, "ext"))
		default:
			continue
		}
		if !printsWithSheet(a) {
			continue
		}
		if w.content(rel.Target, a, &d) {
			w.sh.Drawings = append(w.sh.Drawings, d)
		}
	}
	return nil
}

// printsWithSheet reports whether the drawing of the anchor a prints
// (ECMA-376 Part 1, 20.5.2.3 clientData fPrintsWithSheet, true by
// default).
func printsWithSheet(a *ooxml.Element) bool {
	v, ok := a.Child(nsXDR, "clientData").Attr("fPrintsWithSheet")
	return !ok || ooxml.OnOff(v, true)
}

// drawingLink returns the target of the hyperlink a drawing's cNvPr
// carries (ECMA-376 Part 1, 20.1.2.2.23 hlinkClick, its r:id naming a
// relationship of the drawing part): an external one as Excel writes it
// ([linkURL]), a place in the workbook, which its internal relationship
// names after a # ("#Sheet2!A1"), as # and the location, which the builder
// resolves to the page that cell prints on as it resolves a cell's; ""
// for none.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/image_hyperlink.xlsx: Excel writes a link to
//     https://www.google.com/ over the picture that carries it;
//     sc/chart_hyperlink.xlsx: one over each chart frame, on every page a
//     chart split by a page break prints on.
//   - libreoffice/xlsx: sc/hyperlink.xlsx links a shape to #Sheet2!A1, and
//     poi/xlsx: openxml4j/50154.xlsx three pictures to #ThirdSheet!A1,
//     #'Another Sheet'!A1 and #'Апаче ПОИ'!A1, spreadsheet/47504.xlsx one
//     to #Sheet1!A1: Excel writes each as a URI of the location, which no
//     reader can follow.
func (w *sheetReader) drawingLink(part string, nv *ooxml.Element) string {
	id, ok := nv.Child(ooxml.NSA, "hlinkClick").AttrNS(ooxml.NSR, "id")
	if !ok {
		return ""
	}
	rel, ok := w.r.pkg.RelationshipByID(w.r.ctx, part, id)
	switch {
	case !ok:
		return ""
	case rel.External:
		return linkURL(rel.Target)
	case rel.Fragment != "":
		return "#" + w.namedPlace(rel.Fragment)
	}
	return ""
}

// anchorOf reads a from or to marker (ECMA-376 Part 1, 20.5.2.15
// CT_Marker): the cell and the offset into it, as Excel prints it. Excel
// counts an offset in screen pixels of 96 an inch (9,525 EMU) and prints
// a pixel at the size its column or row prints a pixel ([reader.columnWidth],
// [reader.rowHeight]), the offset truncated to a printer pixel: an offset
// into a Calibri 11 column prints 1.074 times its EMU's points.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O15Conformance/XL/WebExtension/Bing.xlsx and
//     Youtube.xlsx anchor a picture at 461,962 EMU into column D, 7 pixels
//     into row 6, and end it 423,862 EMU into column K, 3 pixels into row
//     34: Excel prints it 39 points into its column (48.5 pixels of 0.806
//     points, truncated) and 5.04 into its row, 357.96 by 403.68 points,
//     where the EMU read as points give 36.37, 5.25 and 358.2 by 403.56;
//     the slice past the page break shows the picture's right edge only
//     at Excel's place.
func (r *reader) anchorOf(m *ooxml.Element) sheet.Anchor {
	var a sheet.Anchor
	if m == nil {
		return a
	}
	a.Column = max(0, min(childInt(m, "col"), maxColumns-1))
	a.Row = max(0, min(childInt(m, "row"), maxRows-1))
	a.DX, _ = ooxml.EMU(textOf(m.Child(nsXDR, "colOff")))
	a.DY, _ = ooxml.EMU(textOf(m.Child(nsXDR, "rowOff")))
	a.DX, a.DY = printedOffset(max(0, a.DX), r.digitWidth/max(r.screenDigit, 1)), printedOffset(max(0, a.DY), r.standardPrinted*printerPixel/max(r.standardScreen, 1))
	return a
}

// printedOffset returns an offset of v points into a cell as Excel prints
// it: v in screen pixels times perPixel, the points a screen pixel of the
// cell prints at, truncated to a printer pixel.
func printedOffset(v, perPixel float64) float64 {
	px := float64(v*screenPixelsPerPoint) * perPixel
	return math.Floor(px/printerPixel+1e-6) * printerPixel
}

// childInt returns the integer text of m's child local, 0 for none.
func childInt(m *ooxml.Element, local string) int {
	n, _ := ooxml.Int(textOf(m.Child(nsXDR, local)))
	return n
}

// extent reads an ext element's cx and cy (ECMA-376 Part 1, 20.1.7.3) in
// points.
func extent(e *ooxml.Element) (w, h float64) {
	w, _ = ooxml.EMU(attr(e, "cx"))
	h, _ = ooxml.EMU(attr(e, "cy"))
	return max(0, w), max(0, h)
}

// leaf is one picture or shape of an anchor, placed in the anchor's box
// by fractions of its width and height.
type leaf struct {
	x, y, w, h   float64
	rot          float64
	flipH, flipV bool
	pic          *layout.Picture
	crop         [4]float64
	geom         *shape.Geometry
	style        ooxml.ShapeStyle
	text         *shapeText
	// anchored marks a leaf that fills its anchor: its anchor holds the
	// box the rotation leaves, its width and height swapped for a quarter
	// turn (ECMA-376 Part 1, 20.5.2.33, as Excel writes rotated shapes).
	anchored bool
	// fx are the leaf's effects, nil for none.
	fx *css.OfficeEffects
	// scene is the leaf's 3-D scene, nil for none or a camera that is not
	// parallel.
	scene *shape.Scene
}

// outer returns the box the leaf fills in the anchor's box rect.
func (l *leaf) outer(rect typeset.Rect) typeset.Rect {
	return typeset.Rect{X: rect.X + float64(l.x*rect.Width), Y: rect.Y + float64(l.y*rect.Height), Width: float64(l.w * rect.Width), Height: float64(l.h * rect.Height)}
}

// fills reports a leaf that fills its anchor's box.
func (l *leaf) fills() bool {
	return l.x == 0 && l.y == 0 && l.w == 1 && l.h == 1
}

// box returns the leaf's own box in the anchor's box rect: its outer box,
// turned a quarter for an anchored leaf turned a quarter.
func (l *leaf) box(rect typeset.Rect) typeset.Rect {
	outer := l.outer(rect)
	if l.anchored && quarterTurn(l.rot) {
		return typeset.Rect{X: outer.X + float64((outer.Width-outer.Height)/2), Y: outer.Y + float64((outer.Height-outer.Width)/2), Width: outer.Height, Height: outer.Width}
	}
	return outer
}

// content reads the object of anchor a of the drawing part into d: a
// chart frame as a chart, everything else as a picture drawing its leaves.
// It reports false when the anchor holds nothing to draw.
func (w *sheetReader) content(part string, a *ooxml.Element, d *sheet.Drawing) bool {
	for _, obj := range a.Kids() {
		if obj.Space != nsXDR {
			continue
		}
		switch obj.Local {
		case "graphicFrame":
			nv := obj.Find(nsXDR, "cNvPr")
			d.Name = attr(nv, "name")
			d.Alt, d.Decorative = ooxml.Describe(nv)
			d.Href = w.drawingLink(part, nv)
			data := obj.Find(ooxml.NSA, "graphicData")
			switch ooxml.GraphicURI(data) {
			case uriChart:
				id, _ := data.Child(nsC, "chart").AttrNS(ooxml.NSR, "id")
				rel, ok := w.r.pkg.RelationshipByID(w.r.ctx, part, id)
				if !ok || rel.External || !w.r.pkg.Has(rel.Target) {
					return false
				}
				var shapes string
				d.Chart, shapes = w.r.chartShapes(rel.Target)
				if d.Chart != nil && shapes != "" {
					d.Overlay = w.userShapes(shapes, d)
				}
				return true
			case uriChartEx:
				// An Office 2016 chart (MS-ODRAWXML, 2.24.3 cx:chart):
				// Excel caches no data for it, so the chart reads its
				// ranges through the workbook.
				id, _ := data.Child(ooxml.NSChartEx, "chart").AttrNS(ooxml.NSR, "id")
				rel, ok := w.r.pkg.RelationshipByID(w.r.ctx, part, id)
				if !ok || rel.External || !w.r.pkg.Has(rel.Target) {
					return false
				}
				c, err := ooxml.ParseChartEx(w.r.ctx, w.r.pkg, rel.Target)
				if err != nil {
					if w.r.stop(err) {
						return false
					}
					w.r.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("the Office 2016 chart %q is left out: %v", warn.Shown(d.Name), err))
					return false
				}
				for _, x := range c.Warnings {
					w.r.warn(x.Code, x.Effect, x.Message)
				}
				w.r.charts = true
				c.Resolver = w.r.rangeValues
				numericLabelsHidden(c)
				generalLabelsFixed(c)
				d.Chart = c
				return true
			case uriDiagram:
				w.r.warn(warn.ContentUnsupported, warn.Omitted, "a SmartArt diagram is left out: the workbook holds no picture of it")
			default:
				w.r.warn(warn.ContentUnsupported, warn.Omitted, "a drawing of an unknown kind is left out")
			}
			return false
		case "pic", "sp", "cxnSp", "grpSp":
			if hidden(obj) {
				return false
			}
			nv := obj.Find(nsXDR, "cNvPr")
			d.Name = attr(nv, "name")
			d.Alt, d.Decorative = ooxml.Describe(nv)
			d.Href = w.drawingLink(part, nv)
			var leaves []leaf
			w.leaves(part, obj, 0, 0, 1, 1, 0, &leaves)
			if len(leaves) == 1 {
				leaves[0].anchored = true
			}
			if len(leaves) == 0 {
				return false
			}
			d.Shape = !slices.ContainsFunc(leaves, func(l leaf) bool { return l.pic != nil })
			if d.Shape {
				d.Text = leavesText(leaves)
			}
			d.Picture = w.r.composite(leaves, d)
			return d.Picture != nil
		}
	}
	return false
}

// numericLabelsHidden hides the tick labels of an Office 2016 chart's
// axes that label numbers, as Excel prints such a chart: the value axes,
// and a category axis whose categories hold no text, a histogram's bins
// and categories the file leaves to their index among them. A category
// axis of text labels keeps them; the gridlines stay.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/SimpleHistogram.xlsx, chart2/boxWhisker.xlsx,
//     chart2/box-whisker-gapwidth.xlsx and chart2/clusteredColumn.xlsx
//     print their gridlines and no tick label, neither the values nor the
//     bins and numbered categories.
//   - litho/xlsx: charts_chartex prints the categories of its waterfall,
//     Pareto and box and whisker charts (Start, Late, A) and no value,
//     percentage or bin label.
func numericLabelsHidden(c *chart.Chart) {
	text := false
	for _, g := range c.Groups {
		for _, s := range g.Series {
			if s.Bins != nil {
				continue
			}
			cats := s.Categories.Values
			if cats == nil && s.Categories.Ref != "" && c.Resolver != nil {
				cats = c.Resolver(s.Categories.Ref)
			}
			if slices.ContainsFunc(cats, func(v chart.Value) bool { return v.Kind == chart.Text }) {
				text = true
			}
		}
	}
	for _, a := range c.Axes {
		if a.Kind == chart.ValueAxis || !text {
			a.Labels = chart.LabelNone
		}
	}
}

// generalLabelsFixed writes the General values of an Office 2016 chart's
// data labels with six decimals, as Excel prints such a chart: a label
// whose own format and whose data's format are General takes the format
// 0.000000. A label of another format keeps it.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/clusteredColumn.xlsx prints its labels as
//     5.000000 and -6.000000.
//   - litho/xlsx: charts_chartex prints its waterfall's labels as
//     100.000000 and -15.000000, its histogram's counts as 7.000000 and
//     its Pareto's as 42.000000.
func generalLabelsFixed(c *chart.Chart) {
	fixed := func(lb *chart.Labels, data string) {
		if lb.Format == "" && data == "" {
			lb.Format = generalLabelFormat
		}
	}
	for _, g := range c.Groups {
		for _, s := range g.Series {
			fixed(&s.Labels, s.Values.Format)
			for i := range s.Points {
				if s.Points[i].HasLabels {
					fixed(&s.Points[i].Labels, s.Values.Format)
				}
			}
		}
	}
}

// generalLabelFormat is the number format Excel prints the General values
// of an Office 2016 chart's data labels in.
const generalLabelFormat = "0.000000"

// leavesText returns the text the shapes of leaves show, their
// paragraphs in order ([sheet.Drawing.Text]).
func leavesText(leaves []leaf) string {
	var paras []string
	for _, l := range leaves {
		if l.text == nil {
			continue
		}
		for _, p := range l.text.paras {
			var sb strings.Builder
			for _, r := range p.runs {
				sb.WriteString(r.Text)
			}
			paras = append(paras, sb.String())
		}
	}
	return sheet.ShownText(paras)
}

// hidden reports a shape its non-visual properties hide (ECMA-376 Part 1,
// 20.1.2.2.8 cNvPr hidden).
func hidden(obj *ooxml.Element) bool {
	for _, nv := range obj.Kids() {
		if pr := nv.Child(nsXDR, "cNvPr"); pr != nil {
			return boolAttr(pr, "hidden")
		}
	}
	return false
}

// leaves collects the leaves of obj placed in the box (x, y, w, h), in
// fractions of the anchor's box: a top-level object fills it, the
// children of a group are mapped from the group's child coordinates
// (ECMA-376 Part 1, 20.1.7.5 chOff and chExt).
func (w *sheetReader) leaves(part string, obj *ooxml.Element, x, y, bw, bh float64, depth int, out *[]leaf) {
	r := w.r
	switch obj.Local {
	case "pic":
		ref := ooxml.ParsePicture(asPicture(obj))
		var pic *layout.Picture
		if ref.SVG != "" {
			pic = r.loadPicture(part, ref.SVG)
		}
		if pic == nil && ref.Embed != "" {
			pic = r.loadPicture(part, ref.Embed)
		}
		if pic == nil && ref.Link != "" {
			r.warn(warn.PictureMissing, warn.Omitted, "a linked picture is left out: linked files are not read")
		}
		blip := obj.Child(nsXDR, "blipFill").Child(ooxml.NSA, "blip")
		pic = ooxml.BlipColors(r.ctx, &r.recolored, r.recolor(pic, blip), blip, r.blipColor)
		if msg := r.recolored.Cut(); msg != "" {
			r.warn(warn.LimitReached, warn.Omitted, msg)
		}
		if pic != nil {
			l := leaf{x: x, y: y, w: bw, h: bh, rot: ref.Rotation, flipH: ref.FlipH, flipV: ref.FlipV, pic: pic, crop: ref.Crop, fx: r.effectList(obj.Child(nsXDR, "spPr"), obj.Child(nsXDR, "style"))}
			l.scene = r.scene3D(obj.Child(nsXDR, "spPr"), obj.Child(nsXDR, "style"), ooxml.ParseShapeStyle(obj.Child(nsXDR, "spPr"), obj.Child(nsXDR, "style"), r.theme))
			if l.scene != nil && l.scene.Top != nil {
				r.warn(warn.ContentUnsupported, warn.Approximated, "a 3-D bevel over a picture is not drawn")
				l.scene.Top = nil
			}
			*out = append(*out, l)
		}
	case "sp", "cxnSp":
		spPr := obj.Child(nsXDR, "spPr")
		g := ooxml.ParseGeometry(spPr)
		switch {
		case obj.Local == "cxnSp" && !shape.Known(g):
			// A connector the engine does not know joins its ends.
			g = &shape.Geometry{Preset: "line"}
		case !shape.Known(g):
			r.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("a %s shape is drawn as its bounding box", g.Preset))
		default:
			if err := shape.Check(g); err != nil {
				r.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("a shape's geometry is drawn in part: %v", err))
			}
		}
		l := leaf{x: x, y: y, w: bw, h: bh, geom: g, style: ooxml.ParseShapeStyle(spPr, obj.Child(nsXDR, "style"), r.theme), fx: r.effectList(spPr, obj.Child(nsXDR, "style"))}
		l.text = r.shapeTextOf(obj.Child(nsXDR, "txBody"), obj.Child(nsXDR, "style"))
		l.scene = r.scene3D(spPr, obj.Child(nsXDR, "style"), l.style)
		if xfrm := spPr.Child(ooxml.NSA, "xfrm"); xfrm != nil {
			l.rot, l.flipH, l.flipV = ooxml.Transform2D(xfrm)
		}
		*out = append(*out, l)
	case "grpSp":
		if depth >= maxGroupDepth {
			r.warn(warn.LimitReached, warn.Omitted, "shape groups nested too deep are left out")
			return
		}
		xfrm := obj.Child(nsXDR, "grpSpPr").Child(ooxml.NSA, "xfrm")
		cx, cy := emuAttr(xfrm.Child(ooxml.NSA, "chOff"), "x"), emuAttr(xfrm.Child(ooxml.NSA, "chOff"), "y")
		cw, ch := emuAttr(xfrm.Child(ooxml.NSA, "chExt"), "cx"), emuAttr(xfrm.Child(ooxml.NSA, "chExt"), "cy")
		if cw <= 0 || ch <= 0 {
			cw, ch = emuAttr(xfrm.Child(ooxml.NSA, "ext"), "cx"), emuAttr(xfrm.Child(ooxml.NSA, "ext"), "cy")
			cx, cy = emuAttr(xfrm.Child(ooxml.NSA, "off"), "x"), emuAttr(xfrm.Child(ooxml.NSA, "off"), "y")
		}
		for _, k := range obj.Kids() {
			if k.Space != nsXDR || hidden(k) {
				continue
			}
			switch k.Local {
			case "pic", "sp", "cxnSp", "grpSp":
			case "graphicFrame":
				r.warn(warn.ContentUnsupported, warn.Omitted, "a chart inside a shape group is left out")
				continue
			default:
				continue
			}
			kx := xfrmOf(k)
			if kx == nil || cw <= 0 || ch <= 0 {
				continue
			}
			ox, oy := emuAttr(kx.Child(ooxml.NSA, "off"), "x"), emuAttr(kx.Child(ooxml.NSA, "off"), "y")
			ew, eh := emuAttr(kx.Child(ooxml.NSA, "ext"), "cx"), emuAttr(kx.Child(ooxml.NSA, "ext"), "cy")
			w.leaves(part, k, x+float64((ox-cx)/cw*bw), y+float64((oy-cy)/ch*bh), ew/cw*bw, eh/ch*bh, depth+1, out)
		}
	}
}

// asPicture returns an xdr:pic as the DrawingML picture shape it mirrors
// (ECMA-376 Part 1, 20.5.2.25 pic, whose blipFill and spPr are the
// spreadsheet drawing's), so the shared picture reader finds its parts.
func asPicture(obj *ooxml.Element) *ooxml.Element {
	out := &ooxml.Element{Space: ooxml.NSPic, Local: "pic"}
	for _, c := range obj.Kids() {
		if c.Space == nsXDR {
			alias := *c
			alias.Space = ooxml.NSPic
			c = &alias
		}
		out.Children = append(out.Children, c)
	}
	return out
}

// xfrmOf returns the transform of a group member: its shape properties'
// a:xfrm, or its group properties' for a group.
func xfrmOf(k *ooxml.Element) *ooxml.Element {
	for _, pr := range []string{"spPr", "grpSpPr"} {
		if x := k.Child(nsXDR, pr).Child(ooxml.NSA, "xfrm"); x != nil {
			return x
		}
	}
	return nil
}

// emuAttr returns e's EMU attribute local in points, 0 when absent.
func emuAttr(e *ooxml.Element, local string) float64 {
	v, _ := ooxml.EMU(attr(e, local))
	return v
}

// composite returns the picture of an anchor's leaves: a lone picture
// without rotation or flips as itself, cropped, anything else as a vector
// picture drawing each leaf in its place, a shape's text over its
// outline. The picture's natural size is
// the anchor's when the anchor gives one, else the lone picture's.
func (r *reader) composite(leaves []leaf, d *sheet.Drawing) *layout.Picture {
	if len(leaves) == 1 && leaves[0].pic != nil && leaves[0].rot == 0 && !leaves[0].flipH && !leaves[0].flipV && leaves[0].fx == nil && leaves[0].scene == nil && leaves[0].fills() {
		pic := ooxml.Cropped(leaves[0].pic, leaves[0].crop)
		if d.To == nil && (d.Width <= 0 || d.Height <= 0) {
			d.Width, d.Height = pic.Width, pic.Height
		}
		return pic
	}
	w, h := d.Width, d.Height
	if w <= 0 || h <= 0 {
		w, h = 1, 1
	}
	out := &layout.Picture{Width: w, Height: h}
	fonts := r.fonts
	fx := slices.ContainsFunc(leaves, func(l leaf) bool { return l.fx != nil })
	pixels := &r.effectPixels
	pixels.Bind(r.ctx)
	late, _ := r.ctx.Value(lateKey{}).(*lateWarnings) // a type assertion, nil when absent
	// An outline is centred on its geometry, and Excel prints its outer
	// half past the anchor's box, a line's whole width along a row.
	grow := 0.0
	for _, l := range leaves {
		if l.geom != nil && (l.style.Line != nil || l.style.LineGradient != nil) {
			grow = max(grow, l.style.LineWidth/2)
		}
	}
	d.Reach = reach(fonts, leaves, grow)
	// draw draws the leaves into rect, for a region that culls them to
	// area ([sheet.Drawing.Draw]); with mem, it charges each leaf's glyph
	// runs once the leaf is drawn ([typeset.TextHeld]) and stops at the
	// first that passes the budget, so that text laid out uncharged
	// ([limits.WithLayoutRuns]) is held uncharged one leaf at a time.
	draw := func(ctx context.Context, rect, area typeset.Rect, mem *limits.Budget) []typeset.Fragment {
		// The leaves are clipped to the anchor's box and their outlines'
		// outer half, but a turned one, which Excel draws whole about the
		// centre of the box its anchor holds ([leaf.whole]); each keeps its
		// place in the paint order.
		clip := typeset.Rect{X: rect.X - grow, Y: rect.Y - grow, Width: float64(rect.Width + 2*grow), Height: float64(rect.Height + 2*grow)}
		var drawn, frags []typeset.Fragment
		// outlines reads the glyphs of text a perspective camera projects.
		var outlines text.Outlines
		flush := func() {
			if len(frags) > 0 {
				drawn = append(drawn, &typeset.Group{Clip: ooxml.RectPath(clip), Content: frags})
				frags = nil
			}
		}
		for _, l := range leaves {
			if l.whole() {
				flush()
			}
			start := len(frags)
			outer, box := l.outer(rect), l.box(rect)
			var content, upright, own, over []typeset.Fragment
			if l.pic != nil {
				pic := ooxml.Cropped(l.pic, l.crop)
				if pic.Vector != nil {
					content = pic.Vector(ctx, box)
				} else if pic.Source != nil {
					content = []typeset.Fragment{&typeset.Image{Rect: box, Source: pic.Source}}
				}
			} else {
				content = opaque(l.lit(box).Paint(l.geom, box))
				// The text sits in the geometry's text rectangle (ECMA-376
				// Part 1, 20.1.9.22 rect), as LibreOffice lays it out; text
				// kept upright in a turned shape keeps the outer box, and
				// text in a 3-D scene of its own is drawn through it.
				switch {
				case l.text != nil && l.text.upright:
					upright = l.text.draw(ctx, fonts, outer, pixels, late)
				case l.text != nil && l.text.scene != nil:
					if txt := l.text.draw(ctx, fonts, shape.TextRect(l.geom, box), pixels, late); len(txt) > 0 {
						walls := textWalls(l.text.scene, txt, box, l.rot, &outlines, late)
						own = append(own, walls.Under...)
						own = append(own, onFront(l.text.scene, txt, box, l.rot, false, false, l.text.scene.Map(box, l.rot, false, false), &outlines, late)...)
						own = append(own, walls.Over...)
					}
				case l.text != nil:
					tb := shape.TextRect(l.geom, box)
					m, ok := l.matrix(box)
					if !ok {
						m = typeset.Identity
					}
					b := everything
					if l.scene == nil {
						// A 3-D camera projects the text, which no band maps.
						b = l.text.bandIn(tb, m, area)
					}
					txt, ext, ok := l.text.drawSpan(ctx, fonts, tb, b, pixels, late)
					if ok && l.overflows(ext, box, clip) {
						over = txt
					} else {
						content = append(content, txt...)
					}
				}
			}
			sol := l.solid(box)
			frags = append(frags, sol.Under...)
			if m, ok := l.matrix(box); ok && len(content) > 0 {
				if l.scene != nil {
					// A bevel's bands paint over the fills and under the lines.
					fills, lines := splitLines(content)
					face := onFront(l.scene, fills, box, l.rot, l.flipH, l.flipV, m, &outlines, late)
					frags = append(frags, shape.OverFace(face, l.bevel(box), l.style.Translucent())...)
					frags = append(frags, onFront(l.scene, lines, box, l.rot, l.flipH, l.flipV, m, &outlines, late)...)
				} else {
					frags = append(frags, &typeset.Group{Transform: m, Content: content})
				}
			} else {
				frags = append(frags, content...)
			}
			frags = append(frags, own...)
			frags = append(frags, sol.Over...)
			frags = append(frags, upright...)
			if mem != nil && !mem.Take(1, typeset.TextHeld(&typeset.Page{Content: frags[start:]})+typeset.TextHeld(&typeset.Page{Content: over}), "glyph runs") {
				frags = frags[:start]
				break
			}
			if l.whole() {
				drawn, frags = append(drawn, frags...), nil
			}
			if len(over) > 0 {
				flush()
				if m, ok := l.matrix(box); ok {
					drawn = append(drawn, &typeset.Group{Transform: m, Content: over})
				} else {
					drawn = append(drawn, over...)
				}
			}
		}
		flush()
		if !fx || mem != nil && mem.Err() != nil {
			return drawn
		}
		// The effects reach past the anchor's box, outside its clip.
		return append(underEffects(ctx, leaves, rect, pixels, late), drawn...)
	}
	out.Vector = func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		return draw(ctx, rect, typeset.Rect{X: math.Inf(-1), Y: math.Inf(-1), Width: math.Inf(1), Height: math.Inf(1)}, nil)
	}
	d.Draw = func(ctx context.Context, rect, area typeset.Rect) []typeset.Fragment {
		return draw(ctx, rect, area, limits.BudgetFrom(ctx))
	}
	return out
}

// overflows reports a leaf whose text runs past the clip its shape is
// drawn within: lines whose box ext, for the shape's box at box, passes
// clip, in a shape whose text does not clip ([shapeText.clips]) and that
// is not drawn whole already. Excel draws such text whole, past the box
// (ECMA-376 Part 1, 21.1.2.1.1 bodyPr vertOverflow and horzOverflow,
// overflow by default), and prints the pages it reaches ([reach]).
//
// # Corpus evidence
//
//   - probe, xlsx: x62a-painted-extent-rest prints the 28 lines of a
//     borderless text box anchored B12:E16, which hold four of them,
//     whole: from 219.5 points down its first page to that page's bottom,
//     then on a second page from its top margin to 314.5.
func (l *leaf) overflows(ext, box, clip typeset.Rect) bool {
	if l.text == nil || l.text.clips || l.whole() {
		return false
	}
	if m, ok := l.matrix(box); ok {
		b := newInk()
		b.box(m, ext.X, ext.Y, ext.X+ext.Width, ext.Y+ext.Height)
		ext, _ = b.rect()
	}
	return ext.X < clip.X || ext.Y < clip.Y || ext.X+ext.Width > clip.X+clip.Width || ext.Y+ext.Height > clip.Y+clip.Height
}

// whole reports a leaf drawn whole, past its anchor's box: a turned shape
// or picture, whose anchor holds its unturned box, the box with its
// width and height swapped for a quarter turn ([leaf.box]), and which
// Excel turns about that box's centre and prints entire, its corners
// past the anchor included (ECMA-376 Part 1, 20.5.2.33 twoCellAnchor;
// 20.1.7.6 xfrm rot).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf142881.xlsx prints two snipped rectangles
//     turned 135 and 315 degrees, 251 by 32 points, whose anchors hold
//     them unturned, as long diagonal bars reaching far past their
//     anchors' boxes, with their text.
//   - libreoffice/xlsx: sc/tdf135828_Shape_Rect.xlsx prints an up arrow
//     turned 77 degrees at its own size, its anchor holding the box a
//     quarter turn swaps.
func (l *leaf) whole() bool {
	return math.Mod(l.rot, 360) != 0 || l.scene != nil || (l.text != nil && l.text.scene != nil)
}

// quarterTurn reports a rotation of 45 to 135 or 225 to 315 degrees, for
// which a shape's anchor holds its box turned a quarter.
func quarterTurn(rot float64) bool {
	rot = math.Mod(math.Mod(rot, 360)+360, 360)
	return rot >= 45 && rot < 135 || rot >= 225 && rot < 315
}

// opaque returns the paths of frags without their fully transparent fill
// or outline, which typeset refuses, and without the paths left painting
// nothing.
func opaque(frags []typeset.Fragment) []typeset.Fragment {
	out := frags[:0]
	for _, f := range frags {
		if p, ok := f.(*typeset.Path); ok {
			if p.Fill != nil && p.Fill.Shading == nil && p.Fill.Color.A <= 0 {
				p.Fill = nil
			}
			if p.Stroke != nil && p.Stroke.Color.A <= 0 {
				p.Stroke = nil
			}
			if p.Fill == nil && p.Stroke == nil {
				continue
			}
		}
		out = append(out, f)
	}
	return out
}

// transform returns the matrix rotating box clockwise by rot degrees and
// mirroring it about its centre (ECMA-376 Part 1, 20.1.7.6), false when it
// changes nothing.
func transform(box typeset.Rect, rot float64, flipH, flipV bool) (typeset.Matrix, bool) {
	if rot == 0 && !flipH && !flipV {
		return typeset.Matrix{}, false
	}
	cx, cy := box.X+float64(box.Width/2), box.Y+float64(box.Height/2)
	sx, sy := 1.0, 1.0
	if flipH {
		sx = -1
	}
	if flipV {
		sy = -1
	}
	// Page coordinates grow downwards, so a clockwise turn is a positive
	// angle.
	rad := rot * math.Pi / 180
	cos, sin := detmath.Cos(rad), detmath.Sin(rad)
	a, b, c, dd := cos*sx, sin*sx, -sin*sy, cos*sy
	return typeset.Matrix{A: a, B: b, C: c, D: dd, E: cx - float64(a*cx) - float64(c*cy), F: cy - float64(b*cx) - float64(dd*cy)}, true
}

// loadPicture decodes the picture the relationship id of part names, once
// per target, nil with a warning when it cannot be drawn.
func (r *reader) loadPicture(part, id string) *layout.Picture {
	rel, ok := r.pkg.RelationshipByID(r.ctx, part, id)
	if !ok || rel.External {
		if ok {
			r.warn(warn.PictureMissing, warn.Omitted, "a linked picture is left out: linked files are not read")
		}
		return nil
	}
	if pic, ok := r.pictures[rel.Target]; ok {
		return pic
	}
	if len(r.pictures) >= limits.MaxConvertPictures {
		r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("pictures past %d are not drawn", limits.MaxConvertPictures))
		return nil
	}
	r.pictures[rel.Target] = nil
	data, err := r.pkg.Read(rel.Target)
	if err != nil {
		if r.stop(err) {
			return nil
		}
		r.warn(warn.PictureMissing, warn.Omitted, fmt.Sprintf("picture %s cannot be read: %v", warn.Shown(rel.Target), err))
		return nil
	}
	pic, note, err := ooxml.DecodePicture(r.ctx, data, r.fonts, rel.Target)
	if err != nil {
		switch {
		case r.stop(err):
		case errors.Is(err, ooxml.ErrUnsupportedPicture):
			r.warn(warn.PictureFormatUnsupported, warn.Omitted, fmt.Sprintf("picture %s is left out: %v", warn.Shown(rel.Target), err))
		default:
			r.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("picture %s does not decode: %v", warn.Shown(rel.Target), err))
		}
		return nil
	}
	if note != "" {
		r.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("picture %s is drawn reduced: %s", warn.Shown(rel.Target), note))
	}
	r.pictures[rel.Target] = pic
	return pic
}
