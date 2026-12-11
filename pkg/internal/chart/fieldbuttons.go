package chart

import (
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// The geometry of LibreOffice's pivot chart field buttons, in points
// (hundredths of a millimetre in Calc).
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/PivotChartRoundTrip.ods and tdf107097.ods
//     print their row field buttons 85.04 by 19.84 pt, 2.83 pt apart, the
//     first 8.5 pt from the chart's left edge, their bottoms 2.83 pt over
//     its bottom, and the plot area's axis labels 25.5 pt over where an
//     unbuttoned chart puts them.
//   - probe, ods: PivotChartRoundTrip with one, two and three page fields
//     prints them 113.38 by 19.84 pt, 2.83 pt apart, the first 2.83 pt in
//     from the chart's top-left corner, and the plot area and the title
//     25.51 pt lower than without them; with two, three and four row
//     fields, the buttons go on in one row past the chart's right edge.
const (
	fieldButtonHeight = 700 * mm100
	fieldButtonGap    = 100 * mm100
	rowButtonWidth    = 3000 * mm100
	pageButtonWidth   = 4000 * mm100
	// rowButtonInset is the room left of the first row button.
	rowButtonInset = 300 * mm100
	// fieldBand is the band a row of buttons takes from the chart: the
	// button and a gap either side.
	fieldBand = fieldButtonHeight + 2*fieldButtonGap
)

// The geometry of the field buttons over a pivot chart's legend.
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/PivotChartRoundTrip.ods and tdf107097.ods
//     print a "Data" button 2.83 pt inside the legend's top and sides,
//     67.95 and 86.32 pt wide in legends 73.62 and 92.0 pt wide, the first
//     entry's text 8.46 pt under the button.
//   - probe, ods: legends right and left of the plot area hold their
//     buttons one under the other, 2.83 pt apart, as wide as the legend
//     less 5.67 pt; legends above and below it hold them in a row, each
//     56.69 pt wide, 2.83 pt apart, the entries' text 2.79 pt under them,
//     at chart widths of 283, 453 and 680 pt.
const (
	legendButtonWidth = 2000 * mm100
	// sideButtonsGap parts the buttons of a legend beside the plot area
	// from its entries.
	sideButtonsGap = 300 * mm100
)

// The least size of a pivot chart's legend, as fractions of the chart's
// width and height: the legend grows to it and its entries keep to its
// top-left corner. A legend below the plot area stands on the band of the
// row buttons, or on the chart's bottom without them, with no margin.
//
// # Corpus evidence
//
//   - probe, ods: PivotChartRoundTrip, its legend framed, prints its
//     legend 0.1625 of the chart's width wide at chart widths of 283,
//     453 and 680 pt, whatever side the legend stands on, and 0.3444 of
//     the chart's height high at heights of 142, 198, 255, 312 and 369
//     pt; a legend whose entries need more takes their size. The pivot
//     table's data field among the row fields leaves the legend without
//     a button and keeps the size.
//   - probe, ods: the legend below the plot area, framed, stands with its
//     bottom 25.54 pt over the chart's bottom over row buttons and 0.03
//     pt over it without them; above the plot area it stands 5.24 pt
//     under the chart's top, as an unbuttoned legend does.
//   - libreoffice/ods: chart2/multilevelcat.ods, a chart of cells 16 by
//     9 cm, prints its legend as wide as its entries, 58.7 pt.
const (
	pivotLegendWidth  = 13.0 / 80
	pivotLegendHeight = 31.0 / 90
)

// The drop-down arrow of a field button: a triangle pointing down, its
// right corner fieldButtonGap inside the button's right edge, centred on
// the button's height.
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/PivotChartRoundTrip.ods prints the arrow
//     7.94 pt wide and 5.10 pt high, 2.83 pt from the button's right edge.
//   - probe, ods: a field that hides some of its members, row, page or
//     column alike, draws its arrow pure blue.
const (
	fieldArrowWidth  = 280 * mm100
	fieldArrowHeight = 180 * mm100
)

// fieldTextRoom is what a button's text gives up of the button's width:
// the text breaks at the width less it, and its lines centre on the
// widest.
//
// # Corpus evidence
//
//   - probe, ods: a page button 113.38 pt wide keeps "Subdivision | -
//     multiple", 91.77 pt, on its first line and breaks before the last
//     "-", 97.60 pt with it; a legend button 56.69 pt wide breaks
//     "Subdivision", 46.74 pt.
const fieldTextRoom = 700 * mm100

// The fills of the field buttons and the colour of their outlines and
// arrows.
var (
	fieldButtonFill    = rgb(0xe6e6e6)
	dataButtonFill     = rgb(0xf6f6f6)
	fieldButtonOutline = rgb(0xcccccc)
	filteredArrow      = rgb(0x0000ff)
)

// fieldButtonText is the text of the field buttons: LibreOffice sets it
// in its default face, which the pinned image resolves to Liberation
// Serif, at 10 pt.
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/PivotChartRoundTrip.ods and tdf107097.ods
//     print every button's text in Liberation Serif at 10.006 pt, its
//     baseline 6.52 pt over the button's bottom, its first glyph 2.83 pt
//     inside its left edge.
var fieldButtonText = TextStyle{Families: []string{"Liberation Serif"}, Size: 10, Color: typeset.Black}

// fieldBands returns the room r leaves the title, the legend and the plot
// area of a chart with the buttons fb: a band across the top for the page
// fields, one across the bottom for the row fields.
func fieldBands(r typeset.Rect, fb *FieldButtons) typeset.Rect {
	if len(fb.Page) > 0 {
		r.Y += fieldBand
		r.Height -= fieldBand
	}
	if len(fb.Row) > 0 {
		r.Height -= fieldBand
	}
	return r
}

// fieldButtons draws the page and row buttons of the chart r, nothing for
// a chart without field buttons.
func (rd *renderer) fieldButtons(r typeset.Rect) {
	fb := rd.c.FieldButtons
	if fb == nil {
		return
	}
	for i, b := range fb.Page {
		x := r.X + fieldButtonGap + float64(float64(i)*(pageButtonWidth+fieldButtonGap))
		rd.fieldButton(typeset.Rect{X: x, Y: r.Y + fieldButtonGap, Width: pageButtonWidth, Height: fieldButtonHeight}, b)
	}
	for i, b := range fb.Row {
		x := r.X + rowButtonInset + float64(float64(i)*(rowButtonWidth+fieldButtonGap))
		y := r.Y + r.Height - fieldButtonGap - fieldButtonHeight
		rd.fieldButton(typeset.Rect{X: x, Y: y, Width: rowButtonWidth, Height: fieldButtonHeight}, b)
	}
}

// fieldButton draws the button b in slot: its fill and hairline outline,
// its text fieldButtonGap inside its left edge, and its drop-down arrow.
// A text that breaks onto more lines than the slot holds grows the
// button about the slot's middle.
func (rd *renderer) fieldButton(slot typeset.Rect, b FieldButton) {
	blk := rd.measure(b.Label, fieldButtonText, max(1, slot.Width-fieldTextRoom))
	box := slot
	if blk != nil && blk.h > box.Height {
		box.Y -= float64((blk.h - box.Height) / 2)
		box.Height = blk.h
	}
	fill := fieldButtonFill
	if b.Data {
		fill = dataButtonFill
	}
	rd.paint(rectPath(box).Ops, &Paint{Color: fill}, &Stroke{Color: fieldButtonOutline})
	cy := box.Y + float64(box.Height/2)
	if blk != nil {
		rd.out = append(rd.out, blk.draw(box.X+fieldButtonGap+float64(blk.w/2), cy, alignCenter)...)
	}
	if b.Data {
		return
	}
	ink := typeset.Black
	if b.Filtered {
		ink = filteredArrow
	}
	right := box.X + box.Width - fieldButtonGap
	rd.add(&typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: right - fieldArrowWidth, Y: cy - fieldArrowHeight/2}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: right - fieldArrowWidth/2, Y: cy + fieldArrowHeight/2}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: right, Y: cy - fieldArrowHeight/2}}},
		{Kind: typeset.ClosePath},
	}, Fill: &typeset.Fill{Color: ink}})
}

// legendButtons returns the room the legend's field buttons take above
// its entries, from the legend's top to the first entry's top, 0 for a
// legend without buttons; side tells a legend beside the plot area, which
// stacks them, from one above or below it, which sets them in a row.
func legendButtons(n int, side bool) float64 {
	switch {
	case n == 0:
		return 0
	case side:
		return float64(float64(n)*(fieldButtonHeight+fieldButtonGap)) + sideButtonsGap
	}
	return fieldButtonGap + fieldButtonHeight + fieldButtonGap
}

// drawLegendButtons draws the legend's field buttons in the legend box
// lb, stacked beside the plot area, in a row above or below it.
func (rd *renderer) drawLegendButtons(lb typeset.Rect, side bool) {
	for i, b := range rd.c.FieldButtons.Legend {
		slot := typeset.Rect{X: lb.X + fieldButtonGap, Y: lb.Y + fieldButtonGap, Width: legendButtonWidth, Height: fieldButtonHeight}
		if side {
			slot.Y += float64(float64(i) * (fieldButtonHeight + fieldButtonGap))
			slot.Width = lb.Width - 2*fieldButtonGap
		} else {
			slot.X += float64(float64(i) * (legendButtonWidth + fieldButtonGap))
		}
		rd.fieldButton(slot, b)
	}
}
