package chart

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxLegendEntries caps the entries a legend draws. Anti-DoS guard, not
// spec-mandated: a legend of more entries than this does not fit a page.
const maxLegendEntries = 512

// legendEntry is one entry of the legend: its key and its text.
type legendEntry struct {
	label  *block
	fill   *Paint
	border *Stroke
	// lineKey draws the key as a line with the marker, as line series do;
	// markerKey draws the marker alone, as a scatter series without a line
	// does.
	lineKey, markerKey bool
	// circleKey draws the key as a filled circle, as the legend of a kind
	// the renderer does not draw has (chart2's UnsupportedChart), and an
	// Office bubble series'.
	circleKey bool
	marker    Marker
}

// legendEntries returns the legend's entries in order: a series each, or
// a category each for a group whose points vary in colour.
func (rd *renderer) legendEntries(st TextStyle, maxW float64) []legendEntry {
	var out []legendEntry
	hidden := map[int]bool{}
	for _, h := range rd.c.Legend.Hidden {
		hidden[h] = true
	}
	n := 0
	swapped := len(rd.c.Groups) > 0 && rd.c.Groups[0].Kind == Bar && rd.c.Groups[0].Horizontal
	for _, g := range rd.c.Groups {
		if (g.Kind == Treemap || g.Kind == Sunburst) && len(g.Series) > 0 {
			// A treemap or sunburst lists its top-level parents.
			s := g.Series[0]
			tops, _ := rd.tree(s)
			for i, t := range tops {
				if len(out) < maxLegendEntries && !s.NoLegend && !hidden[n] {
					fill := rd.hierarchyFill(s, i, len(tops))
					out = append(out, legendEntry{label: rd.measure(t.name, st, maxW), fill: fill, border: hierarchyLine(s, fill)})
				}
				n++
			}
			continue
		}
		if g.Kind == Waterfall {
			// A waterfall lists the kinds of its points.
			for _, s := range g.Series {
				for k, name := range waterfallNames {
					if len(out) < maxLegendEntries && !s.NoLegend && !hidden[n] {
						out = append(out, legendEntry{label: rd.measure(name, st, maxW), fill: rd.waterfallFill(s, k), border: s.Border})
					}
					n++
				}
			}
			continue
		}
		if g.Kind == Surface {
			// A surface lists its bands.
			levels, y := rd.surfaceBands(g)
			nb := len(levels) - 1
			for k := 0; k < nb; k++ {
				if len(out) < maxLegendEntries && !hidden[n] {
					e := legendEntry{label: rd.measure(y.tickText(levels[k])+"-"+y.tickText(levels[k+1]), st, maxW)}
					if g.Wireframe {
						e.fill, e.border = &Paint{None: true}, rd.bandLine(g, k, nb)
					} else {
						e.fill = rd.bandFill(g, k, nb)
					}
					out = append(out, e)
				}
				n++
			}
			continue
		}
		// A pie lists its categories; another group whose points vary in
		// colour does too.
		vary := (g.Kind == Pie || g.Kind == Doughnut || g.VaryColors && len(g.Series) == 1) && len(g.Series) > 0
		if vary {
			s := g.Series[0]
			cnt := max(s.Values.Len(), s.Categories.Len())
			for j := 0; j < cnt && len(out) < maxLegendEntries; j++ {
				name := s.Categories.label(j, rd.c.Locale)
				if name == "" && s.Categories.Len() == 0 {
					name = formatGeneral(float64(j + 1))
				}
				if !hidden[n] {
					out = append(out, rd.entry(g, s, j, name, st, maxW))
				}
				n++
			}
			continue
		}
		// Series enter in reverse on a horizontal bar chart that does not
		// stack, and on a stacked chart with the legend at its side, so
		// the legend reads as the chart does (chart2's
		// VSeriesPlotter::createLegendEntries).
		stacked := g.Grouping != Clustered
		reverse := stacked && (rd.c.Legend.Position == LegendLeft || rd.c.Legend.Position == LegendRight)
		if swapped {
			reverse = !stacked
		}
		base := n
		for k, s := range g.Series {
			if len(out) >= maxLegendEntries {
				break
			}
			if !s.NoLegend && !hidden[legendIndex(base, k, len(g.Series), swapped)] {
				e := rd.entry(g, s, -1, s.Name, st, maxW)
				if reverse {
					out = append([]legendEntry{e}, out...)
				} else {
					out = append(out, e)
				}
			}
			// A series' trendlines follow it, each a line key (chart2's
			// VSeriesPlotter::createLegendEntriesForSeries).
			for _, t := range s.Trendlines {
				if len(out) >= maxLegendEntries {
					break
				}
				out = append(out, legendEntry{label: rd.measure(trendName(t, s, rd.office()), st, maxW), border: rd.trendStroke(g, s, t), lineKey: true, marker: Marker{Symbol: MarkerNone}})
			}
		}
		n = base + len(g.Series)
	}
	return out
}

// legendIndex returns the index c:legendEntry names the series k of a
// group of m series by, the group's first counted from base: in series
// order, and from the last on a chart whose bars run across, whatever
// order the legend lists them in (ECMA-376 Part 1, 21.2.2.94 legendEntry;
// oox's LegendConverter::legendEntriesFormatting). The legend entries of
// trendlines are not counted.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/deleted_legend_entry2.xlsx's clustered
//     horizontal bars, series First and Second under a bottom legend,
//     delete entry 1: Excel prints Second alone.
//   - libreoffice/xlsx: chart2/deleted_legend_entry.xlsx's columns,
//     First and Second, delete entry 1: Excel prints First alone.
func legendIndex(base, k, m int, swapped bool) int {
	if swapped {
		return base + m - 1 - k
	}
	return base + k
}

// entry builds the legend entry of series s, or of its point j.
//
// # Corpus evidence
//
//   - litho/docx: charts-line-area's 3-D line chart, Word, and litho/pptx
//     chart-3d's, PowerPoint: each series keys as a square of the legend's
//     key size, 4.94 and 6.48 pt, filled with the line's colour and
//     outlined with the line, 2.25 pt wide.
//   - libreoffice/xlsx: chart2/bubble_chart_simple.xlsx, Excel, and
//     litho/pptx chart-scatter-bubble, PowerPoint: each bubble series
//     keys as a disc of its fill, 4.94 and 7.2 pt across.
func (rd *renderer) entry(g *Group, s *Series, j int, name string, st TextStyle, maxW float64) legendEntry {
	e := legendEntry{label: rd.measure(name, st, maxW), fill: rd.fillOf(g, s, j), border: rd.borderOf(g, s, j)}
	if g.Kind == Unsupported || g.Kind == Bubble && rd.office() {
		e.circleKey, e.border = true, nil
		return e
	}
	if g.Kind == Line && rd.threeD(g) != nil {
		// A line drawn as a ribbon keys as a box filled and outlined
		// with its line, as Office keys it.
		if e.border != nil && !e.border.None {
			e.fill = &Paint{Color: e.border.Color}
		}
		return e
	}
	if lined(g.Kind) && (g.Kind != Radar || !g.Filled) {
		e.marker = rd.markerOf(g, s, j)
		if e.border != nil && !e.border.None {
			e.lineKey = true
		} else {
			e.markerKey = true
		}
	}
	return e
}

// entryShown reports whether a legend entry whose text starts at left
// writes its text on the part of the chart that shows ([RenderPart]),
// clearing its own test when it does: Excel tests the text's box widened
// on its right by pad, the padding the legend keeps after its text, so an
// entry whose text ends just before that part is written there; neither
// its key nor the entries after it widen it. An entry of several lines is
// written whole where its box reaches.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/barOfPieChart.xlsx and barOfPieChart2.xlsx
//     split a chart 8.4 pt past page 1's last column. Excel writes the
//     nine names of the legend beside the plot area on page 2 too, each
//     ending 1.4 pt before page 2's first column, inside the legend's
//     padding.
//   - libreoffice/xlsx: chart2/chart_pie2007.xlsx's legend crosses into
//     page 2 6.9 pt after its left edge, its names past page 1's last
//     column: Excel writes them on page 2 alone.
//   - libreoffice/xlsx: chart2/gapWidth.xlsx's bottom legend of two
//     entries crosses into page 4 between them: Excel writes the first,
//     which ends 8 pt before page 4, on page 3 alone.
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/BusinessPerformancetest21_with_content_TP10209823.xltx:
//     Excel writes both lines of the legend entry "Weak/ Dissastisfied"
//     on pages 3 and 4, its first line's box on page 3 alone.
func (rd *renderer) entryShown(e legendEntry, left, top, pad float64) bool {
	if rd.shown == nil {
		return true
	}
	if !reaches(typeset.Rect{X: left, Y: top, Width: e.label.w + pad, Height: e.label.h}, typeset.Matrix{}, *rd.shown) {
		return false
	}
	e.label.shown = nil
	return true
}

// legend lays the legend out and places it at its side of the chart, as
// LibreOffice's VLegend does, taking its room from rem unless it overlays.
//
// # Corpus evidence
//
//   - probe, pptx: legends of nine 14 pt entries placed 0.356 of the frame
//     down and 0.70 and 0.80 of it high, past its bottom: PowerPoint keeps
//     the stated heights, seven and eight entries, and moves the legends up
//     until their bottoms stand at the frame's, 0.07 pt over it, with no
//     inset.
func (rd *renderer) legend(page typeset.Rect, rem *typeset.Rect) {
	lg := rd.c.Legend
	fs := fontSize(lg.Style.Size)
	xPad := max(minLegendSpacing, fs*0.33)
	xOff := max(minLegendSpacing, fs*0.66)
	yPad := max(minLegendSpacing, fs*0.2)
	yOff := max(minLegendSpacing, fs*0.2)
	office, officeSide := rd.officeLegend(), rd.officeSideLegend()
	// officeRows lays out the entries of a legend beside the plot area as
	// Office does, whether Office's layout or the file places the plot
	// area and the legend (officePlacedSideLegend).
	officeRows := officeSide || rd.officePlacedSideLegend()
	if officeRows && !rd.faceLines {
		// Its entries break into Office's lines (faceLineHeight).
		rd.faceLines = true
		defer func() { rd.faceLines = false }()
	}
	if office || officeRows {
		yPad, yOff = officeLegendPad, 2*officeLegendPad
	}
	// leftPad and rightPad pad the entries from the legend's edges.
	leftPad, rightPad := xPad, xPad
	if officeRows {
		leftPad, rightPad = officeSideKeyPad, officeSideTextPad
	}
	if office && rd.c.PowerPoint {
		leftPad, rightPad = float64(fs*powerPointRowLead), float64(fs*powerPointRowTrail)
		xOff = float64(fs * powerPointRowGap)
	}
	side := lg.Position == LegendLeft || lg.Position == LegendRight || lg.Position == LegendTopRight
	maxText := rem.Width * 3 / 10
	if !side {
		maxText = rem.Width
	}
	// sized is the rectangle of a legend beside the plot area whose size
	// the file states, under Office's rules: its entries break at its
	// width and spread over its height (officeSizedRows).
	var sized typeset.Rect
	if l := lg.Layout; l != nil && rd.office() && side {
		if lr := l.rect(page); lr.Width > 0 && lr.Height > 0 {
			sized = lr
		}
	}
	entries := rd.legendEntries(lg.Style, maxText)
	symDist := max(minLegendSpacing, fs*0.22)
	symH := float64(fs * 0.6)
	if office || officeRows {
		symH, symDist = officeKey(entries, fs)
	}
	symW := symH
	lineKey := lineKeyWidth
	if office || officeRows {
		lineKey = officeLineKeyWidth(entries)
	}
	for _, e := range entries {
		if e.lineKey {
			symW = max(symW, lineKey)
		}
	}
	// inset is what the keys, their gaps and pads take from a sized
	// legend's text: officeSizedInset, and what a line key adds to a square
	// one.
	inset := float64(fs*officeSizedInset) + max(0, symW-symH)
	if sized.Width > 0 {
		// The text takes the stated width less inset (officeSizedRows).
		entries = rd.legendEntries(lg.Style, max(1, sized.Width-inset))
	}
	var live []legendEntry
	for _, e := range entries {
		if e.label != nil {
			live = append(live, e)
		}
	}
	if len(live) == 0 {
		return
	}
	entries = live
	entryW, entryH := 0.0, 0.0
	for _, e := range entries {
		entryW = max(entryW, e.label.w)
		entryH = max(entryH, e.label.h)
	}
	symPlus := symW + symDist
	maxEntryW := xOff + symPlus + entryW
	maxEntryH := yOff + entryH
	n := len(entries)
	var cols, rows int
	// tallest and widest are the ink of the tallest entry of a sized
	// legend and the text of its widest, kept or not, which every kept
	// entry is centred on (officeSizedTop, officeSizedLeft).
	tallest, widest := 0.0, 0.0
	switch {
	case sized.Width > 0:
		for _, e := range entries {
			tallest = max(tallest, inkHeight(e.label))
			widest = max(widest, e.label.w)
		}
		cols = officeSizedColumns(sized.Width, widest, fs, inset, n)
		rows = min(officeSizedRows(entries, sized.Height, fs), (n+cols-1)/cols)
		n = min(n, rows*cols) // fits int: rows*cols < 2*len(entries): cols <= n, rows <= ceil(n/cols)
		entries = entries[:n]
	case officeRows:
		// Office keeps a legend beside the plot area in one column and
		// drops the entries its height does not hold (officeSideRows).
		if lg.Layout == nil {
			n = officeSideRows(page, *rem, n, maxEntryH, yPad, yOff)
			entries = entries[:n]
		}
		cols, rows = 1, n
	case side:
		maxRows := numeric.ClampInt((rem.Height-2*yPad)/maxEntryH, 1, math.MaxInt)
		cols = (n + maxRows - 1) / maxRows
		rows = (n + cols - 1) / cols
	default:
		maxCols := numeric.ClampInt((rem.Width-2*xPad)/maxEntryW, 1, math.MaxInt)
		if office && oneRow(entries, symPlus, xOff, rem.Width-2*xPad) {
			maxCols = n
		}
		rows = (n + maxCols - 1) / maxCols
		cols = (n + rows - 1) / rows
	}
	colW := make([]float64, cols)
	rowH := make([]float64, rows)
	for i, e := range entries {
		c, r := i%cols, i/cols
		colW[c] = max(colW[c], e.label.w+symPlus)
		rowH[r] = max(rowH[r], e.label.h)
		if officeRows {
			// Office gives each row of a legend beside the plot area the
			// tallest entry's height (officeSideRows).
			rowH[r] = entryH
		}
	}
	w, h := leftPad+rightPad+float64(float64(cols-1)*xOff), float64(2*yPad)+float64(float64(rows-1)*yOff)
	for _, v := range colW {
		w += v
	}
	for _, v := range rowH {
		h += v
	}
	// buttons is the room a pivot chart's legend gives its field buttons
	// above the entries, in place of the top pad (legendButtons).
	pivot := rd.c.FieldButtons != nil && !office && !officeRows
	buttons := 0.0
	if pivot {
		n := len(rd.c.FieldButtons.Legend)
		if buttons = legendButtons(n, side); buttons > 0 {
			h += buttons - yPad
		}
		if n > 0 && !side {
			w = max(w, float64(float64(n)*(legendButtonWidth+fieldButtonGap))+fieldButtonGap)
		}
		w = max(w, float64(page.Width*pivotLegendWidth))
		h = max(h, float64(page.Height*pivotLegendHeight))
	}
	// sideRoom is the room Office centres a legend beside the plot area
	// in: under the title, or officeTopPad under an untitled chart's top,
	// when the file places the plot area and Office's layout leaves the
	// title where LibreOffice's does.
	sideRoom := *rem
	if officeRows && !officeSide && (rd.c.Title == nil || rd.c.Title.Overlay) {
		sideRoom.Y = page.Y + officeTopPad
		sideRoom.Height = page.Y + page.Height - sideRoom.Y
	}
	var x, y float64
	corner := false
	switch lg.Position {
	case LegendLeft:
		x, y = page.X+legendSideMargin, page.Y+float64(page.Height/2)-float64(h/2)
		if officeRows {
			x, y = page.X+officePad, officeSideLegendTop(page, sideRoom, h)
		}
	case LegendTop:
		x, y = page.X+float64(page.Width/2)-float64(w/2), rem.Y+legendTopMargin
		if office {
			y = rem.Y
		}
	case LegendBottom:
		x, y = page.X+float64(page.Width/2)-float64(w/2), rem.Y+rem.Height-legendTopMargin-h
		switch {
		case office:
			y = page.Y + page.Height - officePad - h
		case pivot:
			// A pivot chart's legend stands on the band of its row
			// buttons, or on the chart's bottom (pivotLegendWidth).
			y = rem.Y + rem.Height - h
		}
	case LegendTopRight:
		x, y = page.X+page.Width-legendSideMargin-w, rem.Y+legendTopMargin
		if officeSide {
			// The first key stands officeCornerKeyTop under rem's top,
			// officeLegendGap lower when the plot area stays beside the
			// legend.
			l := entries[0].label
			ln := l.lines[0]
			keyTop := yPad + float64((l.lineH[0]-ln.Ascent-ln.Descent)/2) + ln.Ascent - float64(fs*officeKeyRaise) - float64(symH/2)
			corner = officeCornerUnder(*rem, h)
			x, y = page.X+page.Width-officePad-w, rem.Y+officeCornerKeyTop-keyTop
			if !corner {
				y += officeLegendGap
			}
		}
	case LegendRight:
		x, y = page.X+page.Width-legendSideMargin-w, page.Y+float64(page.Height/2)-float64(h/2)
		if officeRows {
			x, y = page.X+page.Width-officePad-w, officeSideLegendTop(page, sideRoom, h)
		}
	}
	if l := lg.Layout; l != nil {
		// A placed legend keeps its corner, and its size when the file
		// gives one; one that would leave the chart moves back in by 30
		// hundredths of a millimetre when that keeps it past a quarter of
		// the chart (chart2's lcl_calculatePositionAndRemainingSpace).
		lr := l.rect(page)
		x, y = lr.X, lr.Y
		if lr.Width > 0 && lr.Height > 0 {
			w, h = lr.Width, lr.Height
		}
		const edge = 30 * mm100
		if x+w > page.X+page.Width {
			if nx := page.X + page.Width - w - edge; nx > page.X+float64(page.Width/4) {
				x = nx
			}
		}
		// Office keeps the stated height of a legend that would leave the
		// chart and moves it up until its bottom meets the chart's.
		if y+h > page.Y+page.Height && !rd.office() {
			if ny := page.Y + page.Height - h - edge; ny > page.Y+float64(page.Height/4) {
				y = ny
			}
		}
	}
	x = max(page.X, min(x, page.X+page.Width-w))
	y = max(page.Y, min(y, page.Y+page.Height-h))
	rd.frame(typeset.Rect{X: x, Y: y, Width: w, Height: h}, lg.Frame)
	entriesTop := yPad
	if buttons > 0 {
		rd.drawLegendButtons(typeset.Rect{X: x, Y: y, Width: w, Height: h}, side)
		entriesTop = buttons
	}
	cx := x + leftPad
	for c := 0; c < cols; c++ {
		if sized.Width > 0 {
			// Each column takes an equal share of the stated width
			// (officeSizedColumns); its entries stand across it as the
			// widest would (officeSizedLeft), and in their bands as the
			// tallest would (officeSizedTop).
			pitch := w / float64(cols)
			cx = officeSizedLeft(x+float64(float64(c)*pitch), pitch, widest, fs, inset) - symPlus
		}
		cy := y + entriesTop
		for r := 0; r < rows; r++ {
			i := c + r*cols
			if i >= n {
				break
			}
			e := entries[i]
			top := cy
			if sized.Width > 0 {
				// officeSizedTop places the entry's ink: its first line's
				// box starts half the line's gap higher.
				l := e.label.lines[0]
				top = officeSizedTop(y, h, r, rows, tallest) - float64((e.label.lineH[0]-l.Ascent-l.Descent)/2)
			}
			lineH := e.label.lineH[0]
			sy := top + float64((lineH-symH)/2)
			if office || officeRows {
				l := e.label.lines[0]
				base := top + float64((lineH-l.Ascent-l.Descent)/2) + l.Ascent
				sy = base - float64(fs*officeKeyRaise) - float64(symH/2)
			}
			rd.key(e, typeset.Rect{X: cx, Y: sy, Width: symW, Height: symH})
			if rd.entryShown(e, cx+symPlus, top, rightPad) {
				rd.emit(e.label.draw(cx+symPlus+float64(e.label.w/2), top+float64(e.label.h/2), alignLeft)...)
			}
			cy += rowH[r] + yOff
		}
		cx += colW[c] + xOff
	}
	if lg.Overlay {
		return
	}
	if officeSide {
		// An Office legend beside the plot area keeps officeSideLegendGap
		// from the room of the plot area and its axis labels.
		if lg.Position == LegendLeft {
			d := x + w + officeSideLegendGap - rem.X
			rem.X += d
			rem.Width -= d
		} else {
			rem.Width = x - officeSideLegendGap - rem.X
		}
		if lg.Position == LegendTopRight {
			// A legend in the top right corner moves the plot area down
			// by officeLegendGap beside it; one the plot area goes under
			// moves it down by the legend's height and keeps
			// officeLegendGap more over the chart's bottom.
			d := officeLegendGap
			if corner {
				d = h
				rem.Height -= officeLegendGap
			}
			rem.Y += d
			rem.Height -= d
		}
		return
	}
	if office {
		// An Office legend above or below the plot area keeps
		// officeLegendGap from the room of the axis labels.
		if lg.Position == LegendTop {
			d := y + h + officeLegendGap - rem.Y
			rem.Y += d
			rem.Height -= d
		} else {
			rem.Height = y - officeLegendGap - rem.Y
		}
		return
	}
	switch lg.Position {
	case LegendLeft:
		d := w + legendSideMargin
		rem.X += d
		rem.Width -= d
	case LegendTop, LegendTopRight:
		d := h + legendTopMargin
		rem.Y += d
		rem.Height -= d
	case LegendBottom:
		rem.Height -= h + legendTopMargin
	case LegendRight:
		rem.Width -= w + legendSideMargin
	}
}

// officeSideLegendTop returns the top of a legend h points high that
// Office puts beside the plot area: centred between rem's top, under the
// chart's title or officeTopPad under an untitled chart's top, and
// officePad over the bottom of the chart's rectangle page.
//
// # Corpus evidence
//
//   - probe, xlsx: a legend of two 10 pt entries left or right of the
//     plot area of a chart 145.2 pt high under a 10 pt title has its
//     first key 71.42 pt under the chart's top, both sides alike, its
//     keys 18.08 pt apart; its first key starts 11.0 pt from the left
//     edge, its longest text ends 10.06 to 10.18 pt from the right edge,
//     and the plot area ends 16.0 pt left of the keys at the right, with
//     entries 6.5 to 84.2 pt wide.
//   - libreoffice/xlsx: in untitled charts 203.28 and 209.16 pt high,
//     chart-area-style-border's and fdo54361-1's one-entry right legends
//     and auto_marker_excel10's ten entries have their middle key centred
//     half the chart's height under its top, to 0.05 pt: centred between
//     officeTopPad under the top and officePad over the bottom, 0.2 pt
//     lower than this rule puts them, as under a title.
func officeSideLegendTop(page, rem typeset.Rect, h float64) float64 {
	bottom := page.Y + page.Height - officePad
	return rem.Y + float64((bottom-rem.Y)/2) - float64(h/2)
}

// officeLineKey and officeDashedLineKey are the widths, in points, of the
// keys of the line series in a legend Office places: every line key of a
// legend is officeDashedLineKey wide when one of its lines is dashed,
// officeLineKey otherwise, whatever the font size.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: auto_marker_excel10's right legend draws its line
//     keys 19.20 pt wide at 10 pt, whatever the marker; litho/xlsx
//     charts_line_area and charts_combo_secondary, 19.2 pt unscaled.
//   - litho/pptx: chart-line's keys are 18.72 to 19.44 pt wide at
//     11.97 pt, but for chart 8, whose second series is dashed: both its
//     keys 25.20 pt. Chart 7's dashed drop lines leave its keys 19.2 pt.
//   - litho/docx: charts-line-area's keys, of a solid, a dashed and a
//     dotted series, are 25.20 pt wide at 9 pt, as
//     charts-trendlines-errorbars' dashed trendlines; its marked solid
//     lines, and those of charts-scatter-bubble-radar and
//     charts-stock-combo, 19.2 pt.
//   - litho/xlsx: charts_labels_trend_errors's dashed trendlines, Excel,
//     25.2 pt before the page's scale; litho/pptx: chart-scatter-bubble's
//     dotted trendline, PowerPoint, 25.2 pt.
const (
	officeLineKey       = 19.2
	officeDashedLineKey = 25.2
)

// officeLineKeyWidth returns the width of the line keys of a legend of
// entries Office places (officeDashedLineKey).
func officeLineKeyWidth(entries []legendEntry) float64 {
	for _, e := range entries {
		if e.lineKey && e.border != nil && !e.border.None && len(e.border.Dash) > 0 {
			return officeDashedLineKey
		}
	}
	return officeLineKey
}

// officeCornerKeyTop is the distance from the top of the room under a
// chart's title to the first key of a legend in its top right corner
// that the plot area goes under ([officeCornerUnder]).
//
// # Corpus evidence
//
//   - probe, xlsx: legends of 10 pt entries at the top right of charts
//     361.2 pt wide under a 10 pt title have their first key 33.50 pt
//     under the chart's top when the plot area goes under them, 39.50 pt
//     when it stays beside them, the plot area's top 32.31 plus the
//     legend's height or 38.31 pt under it, and 31.05 or 25.05 pt over
//     its bottom; the keys stand 319.39 pt from the left and the plot
//     area ends 57.80 pt from the right edge, as beside a right legend.
const officeCornerKeyTop = 7.29

// officeCornerUnder reports a legend h points high at the top right of
// a chart that Office puts the plot area under rather than beside: one
// shorter than a third of rem, the room under the chart's title.
//
// # Corpus evidence
//
//   - probe, xlsx: one entry in a chart 145.2 pt high and two in charts
//     145.2 and 203.28 pt high go over the plot area, legends of 0.12 to
//     0.25 of the chart's height; two entries in a chart 101.64 pt high,
//     three, four, five and six at 145.2 pt and four at 203.28 pt stand
//     beside it, legends of 0.36 to 0.75 of the chart's height, each
//     entry 18.08 pt high.
//   - probe, xlsx: one entry goes over the plot area in charts 87.12 and
//     101.64 pt high and stands beside it at 72.6 pt, two stand beside it
//     at 116.16 and 130.68 pt: a legend of one entry at 72.6 pt and one
//     of two at 145.2 pt are both 0.249 of the chart's height and go
//     different ways, and a plot area under the legend kept at least the
//     legend's height would put one entry beside it at 87.12 pt. A third
//     of the room under a 10 pt title fits all sixteen charts; the
//     measured bounds of that share are 0.3299 and 0.3676.
func officeCornerUnder(rem typeset.Rect, h float64) bool {
	return h < float64(rem.Height/3)
}

// officeSideRows returns how many of n entries, each pitch points apart
// with yOff between them and yPad above and below them all, a legend
// beside the plot area holds: as many as fit between rem's top and
// officePad over the bottom of the chart's rectangle page, at least one.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: auto_marker_excel10's right legend of twelve
//     10 pt entries 18.08 pt apart, in an untitled chart 209.16 pt high,
//     prints its first ten in one column and drops the last two, where
//     eleven would take 199.0 pt of the 197.66 pt between officeTopPad
//     under the top and officePad over the bottom.
func officeSideRows(page, rem typeset.Rect, n int, pitch, yPad, yOff float64) int {
	avail := page.Y + page.Height - officePad - rem.Y
	fit := int(math.Floor((avail - float64(2*yPad) + yOff) / pitch))
	return max(1, min(n, fit))
}

// officeSizedRows returns how many of entries a legend beside the plot
// area, h points high as the file states it, holds under Office's rules,
// for its font size in points: the most, at least one, whose equal bands of
// the height each hold the lines of the tallest entry of the legend, kept
// or not, at the size PowerPoint prints them, rounded to
// powerPointSizeStep, whatever the face's line height. Each entry breaks at
// the stated width less its key, inside a word when a word is wider
// (legend), and the entries kept share the height in their bands
// (officeSizedTop). Excel's prints fit the rule; Word's are not measured
// and take it too.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's legend of three 10 pt Arial entries, placed
//     82.08 pt high and 26.64 to 67.0 pt wide: PowerPoint breaks "East",
//     "West" and "North" inside the word ("Ea"/"st", "Eas"/"t", "Wes"/"t",
//     "Nort"/"h") and keeps "We" and "Eas" whole: the text breaks at the
//     stated width less 10.84 to 11.74 pt, 1.084 to 1.174 em. Every entry
//     prints, two lines each in the narrowest frames.
//   - probe, pptx: the same legend 53.7 pt wide and 35.8 to 55.1 pt high,
//     three one-line entries: PowerPoint keeps all three in bands of a
//     third of the height, 11.93 pt at 35.8 pt, where a gap of more than
//     0.065 em between the lines would drop one.
//   - probe, pptx: the same legend 53.73 pt wide, 22.0 to 34.4 pt high,
//     three one-line 10 pt entries, printed at 10.08 pt: two kept up to
//     28.9 pt, three from 30.28 pt, bands of 10.09 pt, under the 11.5 pt
//     between the lines of one entry. Nine such entries keep seven, eight
//     and nine in 71.6, 82.6 and 93.6 pt: a line takes more than 9.64 and
//     at most 10.09 pt.
//   - probe, pptx: the nine with "Northernmost East" first, on three lines
//     ("Northern"/"most"/"East"), keep two entries in 71.6 and 82.6 pt,
//     three in 93.6 and 104.7, four in 121.2 and 137.7 and five in 165.2
//     pt: a band of three lines takes more than 27.53 and at most 30.28 pt.
//   - probe, pptx: nine 14 pt entries, printed at 13.68 pt, the fourth,
//     seventh and eighth on two lines ("Fourt"/"h", "Seve"/"nth",
//     "Eight"/"h"), keep three in 99.1 pt, four in 115.6 and 132.2, five in
//     148.7, six in 165.2, seven in 192.8 and eight in 220.3 pt: a band of
//     two lines takes more than 26.42 and at most 27.53 pt, under the 16.1
//     pt between its lines and over 28 pt, two lines of the stated size.
//   - probe, pptx: the nine 14 pt entries with only the fourth on two
//     lines ("Fourt"/"h") keep one in 46.8 pt and two in 57.8, 68.9 and
//     79.9 pt, the three first on one line each; with only the ninth on two
//     lines, one in 46.8 pt and two in 68.9 pt. The bands hold the two
//     lines of an entry they drop: the tallest kept, one line, would keep
//     three and five.
//   - probe, pptx: three one-line 17 pt bold Arial entries, printed at
//     17.28 pt, all kept in legends 52.38 to 58.36 pt high, bands of 17.46
//     pt and more, under the 19.5 pt a line of the face takes.
//   - libreoffice/pptx: chart2/tdf122765.pptx, PowerPoint: nine 14 pt
//     Calibri entries placed 158.4 by 215 pt, "kozepesen hosszu szoveg",
//     143.6 pt, first, on two lines: it prints seven entries in bands of
//     30.7 pt, though the nine stacked would take 171 pt, and eight bands
//     of 26.9 pt would not hold two lines of 13.68 pt. The entry is 143.5
//     pt in Carlito without kerning, as Office sets legend text.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx's first chart,
//     Excel: a legend of ten 11 pt Arial entries placed 52.04 by 126.17 pt
//     prints "Bar", "Foo", "Pacific", "Mountai"/"n" and "Central" and drops
//     the five after, "Northeas"/"t" first: a line takes more than 10.51
//     and at most 12.62 pt. Its charts on the thirteenth and nineteenth
//     pages keep six 9.4 pt entries, one or two of them on two lines, in
//     115.6 pt: a line takes more than 8.26 and at most 9.63 pt, though six
//     bands of two lines of the face, 10.8 pt each, would not fit. Its chart
//     on the second page keeps two of four two-line entries in 46.55 pt.
//     Excel prints 9.4 pt text at 9.36 pt and 11 pt at 11.04 pt: a line of
//     0.956 to 1.025 em fits every page, and PowerPoint's printed size lies
//     inside.
//   - openxmlsdk/xlsx: DonutChart_TP10214150.xltx, Excel: nine one-line 14
//     pt Tw Cen MT entries, all printed in a legend placed 199 pt high.
func officeSizedRows(entries []legendEntry, h, size float64) int {
	line := float64(math.Round(size/powerPointSizeStep) * powerPointSizeStep)
	most := 1
	for _, e := range entries {
		most = max(most, len(e.label.lines))
	}
	return numeric.ClampInt((h+0.01)/float64(float64(most)*line), 1, max(1, len(entries)))
}

// officeSizedColumns returns how many columns a legend beside the plot
// area, w points wide as the file states it, lays its n entries out in
// under Office's rules, for its font size in points: as many equal
// columns, at least one and at most n, as each hold the widest entry's
// text, widest points, unbroken, where officeSizedLeft puts it (inset
// points from the column's edge at least), and officeSizedColumnPad after
// it. The entries fill the columns row by row; the rows are as many as
// the height holds (officeSizedRows) or as the entries need, whichever is
// fewer.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's three 10 pt Arial entries, "North" 24.45
//     pt the widest, in one column in a legend 67.16 pt wide and in two
//     ("East", "West", then "North") 80.60 and 94.03 pt wide, the columns
//     40.35 and 47.05 pt apart: the inset lies between 0.913 and 1.585 em.
//   - probe, pptx: nine 10 pt entries, "Seventh" 36.69 pt the widest, in
//     two columns 57.65 pt apart in a legend 115.2 pt wide and in three
//     57.65 pt apart in one 172.8 pt wide. 22.02, 33.03 and 55.05 pt high,
//     two columns keep four, six and nine entries in two, three and five
//     rows, three columns six, nine and nine in two, three and three rows,
//     the rows h/rows apart, each entry's text at the same place in its
//     column.
//   - probe, pptx: three 17 pt bold entries, "North" 45.32 pt, in two
//     columns 81.98 pt apart in a legend 163.8 pt wide, whether its height,
//     51.31 to 64.13 pt, holds two rows of one line or three.
//   - probe, pptx: the three 10 pt Arial entries in one column in legends
//     68.5 to 76.0 pt wide and in two from 77.5 pt; in 14 pt Arial, "North"
//     34.23 pt, in one up to 102.5 pt and in two from 105.0 pt. The widest
//     text and the inset alone, 1.13 em, would split them from 71.5 and
//     102.5 pt; the text placed by officeSizedLeft ends 1.68 and 1.20 pt
//     before the column's end where PowerPoint keeps one column, 2.05 and
//     1.99 pt where it makes two.
func officeSizedColumns(w, widest, size, inset float64, n int) int {
	cols := 1
	for k := 2; k <= n; k++ {
		share := w / float64(k)
		if officeSizedLeft(0, share, widest, size, inset)+widest+officeSizedColumnPad > share {
			break
		}
		cols = k
	}
	return cols
}

// officeSizedColumnPad is the least room, in points, a column of a sized
// Office legend keeps right of its widest text where officeSizedLeft puts
// it (officeSizedColumns): inside the bounds PowerPoint's prints leave,
// 1.68 to 1.99 pt at 10 and 14 pt.
const officeSizedColumnPad = 1.8

// officeSizedInset is the part of the stated width of a legend, in ems of
// its font, that its square keys, their gaps and pads take from its text
// (officeSizedRows): inside the bounds the prints leave, 1.084 to 1.174 em.
const officeSizedInset = 1.13

// officeSizedTop returns the top of the ink of the r-th of rows entries of
// a legend whose stated height h, from y, they share in equal bands
// (officeSizedRows): each entry centred in its band as the tallest entry of
// the legend, kept or not, tallest points of ink high (inkHeight), above
// the band's top when the band is shorter.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's three entries, placed 82.08 pt high, stand
//     27.36 pt apart, a third of the height: one-line entries 8.56 pt
//     under their band's top, two-line ones 3.06 pt, centred.
//   - probe, pptx: the same legend 53.73 pt wide: the first line of 10 pt
//     Arial entries stands (b - 10.8)/2 pt under its band's top in bands b
//     of 10.09 to 18.35 pt, one line each, and (b - 32.8)/2 pt in bands of
//     30.28 to 41.29 pt under a first entry on three lines, 0.29 and 1.29 pt
//     above the band's top in bands of 10.09 and 30.28 pt. Nine 14 pt
//     entries, the fourth on two lines, stand (b - 30.3)/2 pt under, three
//     one-line entries kept in 99.1 pt among them as well: 1.41 pt under
//     bands of 33.03 pt, where centred on one line they would stand 8.7 pt
//     under. The ink of a line, ascent and descent with no line gap, fits
//     these within 0.2 to 0.5 pt, the first line lower than the rule.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx's first chart,
//     Excel: five entries 25.24 pt apart, a fifth of the stated 126.17 pt,
//     each one-line entry at its band's top, beside a two-line one that
//     fills its band. On its nineteenth page six 9.4 pt entries, two on two
//     lines, 19.27 pt apart: Excel prints them 0.75 pt higher than line
//     boxes at their bands' tops and 0.3 pt lower than this rule.
//   - libreoffice/pptx: chart2/tdf122765.pptx, PowerPoint: seven entries
//     30.7 pt apart, a seventh of the stated 215 pt, the first on two lines
//     of 14 pt Calibri, 28 pt of ink, the one-line entries' text 1.45 pt
//     under their bands' tops: centred on the two lines' ink, 1.35 pt.
func officeSizedTop(y, h float64, r, rows int, tallest float64) float64 {
	band := h / float64(max(1, rows))
	return y + float64(float64(r)*band) + float64((band-tallest)/2)
}

// officeSizedLeft returns the left of the text of a legend whose stated
// width w, from x, its entries share under Office's rules, for its font
// size in points: the widest text of the legend, kept or not, widest points
// wide, centred across the width and moved officeSizedShift ems right,
// inset points from the left edge at least (the room the text width
// leaves its key), each key before its text.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's three 10 pt Arial entries in legends 53.73
//     pt wide: the text of "East" starts 19.71 pt from the legend's left
//     edge whether "North", the widest, is kept (three entries, 30.28 to
//     34.41 pt high) or dropped (two, 22.02 to 28.90 pt): 5.07 pt right of
//     "North" centred; in a legend 67.16 pt wide, 5.15 pt.
//   - probe, pptx: nine 14 pt entries, two kept, start their text 16.83 pt
//     from the edge where the widest line of all is "North", 34.23 pt, and
//     16.03 pt where it is "Nineti", 35.78 pt, neither entry kept: 7.08 and
//     7.06 pt right of centred.
//   - probe, pptx: three 17 pt bold entries, 8.48 pt right of centred.
//   - probe, pptx: the three 10 pt entries in legends 26.87 and 30.22 pt
//     wide, broken inside the word, start their text 11.48 pt from the
//     edge, 0.36 and 0.72 pt right of centred and shifted.
//   - openxmlsdk/xlsx: StatusReportforProjectSponsors_TP10204408.xltx,
//     Excel: two two-line 8 pt entries as wide as the text width allows
//     start their text 9.55 pt from the legend's edge, 1.19 em.
func officeSizedLeft(x, w, widest, size, inset float64) float64 {
	return x + max(inset, float64((w-widest)/2)+float64(size*officeSizedShift))
}

// The distances, in ems of its font, of a legend PowerPoint puts above or
// below the plot area: powerPointRowLead from its left edge to the first
// key, powerPointRowGap from each text to the next key and
// powerPointRowTrail from the last text to its right edge. Excel and Word
// keep LibreOffice's.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's flat columns, three entries under or over
//     the plot area in 10, 14 and 18 pt Calibri, 10 pt Arial and 17 pt
//     bold Arial: PowerPoint's legend frame starts 7.92, 11.52, 13.68, 7.92
//     and 13.68 pt before the first key, each text ends 7.40 to 13.77 pt
//     before the next key (0.71 to 0.79 em) and the last 3.99, 6.55, 8.06,
//     4.34 and 7.29 pt before the frame's right edge, the frame centred on
//     the chart; PowerPoint rounds the keys and the frame to 0.36 pt.
//     LibreOffice's distances, 0.33 and 0.66 em, put the last text 3.7 pt
//     left of PowerPoint's at 10 pt and 9.5 pt at 18 pt.
//   - litho/pptx: chart-bar's three 12 pt entries under the plot area
//     stand 19.05 pt from one text to the next in PowerPoint's print, 17.41
//     pt under LibreOffice's distances.
//   - litho/xlsx: Excel's charts_bar_column puts 1.61 em from one text to
//     the next, Word's charts-bar-column 1.68 em (litho/docx), where
//     PowerPoint puts 1.55 to 1.64 em.
const (
	powerPointRowLead  = 0.79
	powerPointRowGap   = 0.76
	powerPointRowTrail = 0.44
)

// officeSizedShift is how far right of centred, in ems of its font, a
// sized Office legend's widest text stands (officeSizedLeft): 0.49 to 0.53
// em on PowerPoint's prints at 10, 14 and 17 pt.
const officeSizedShift = 0.51

// inkHeight returns the height of b's lines from the first's ascent to the
// last's descent with no line gap between them: the room Office centres a
// sized legend's entries on (officeSizedTop).
func inkHeight(b *block) float64 {
	ink := 0.0
	for _, l := range b.lines {
		ink += float64(l.Ascent + l.Descent)
	}
	return ink
}

// oneRow reports entries that fit in one row of width avail, each as wide
// as its own key and label, xOff apart: Office lays a legend above or
// below the plot area out in one row when they do, where LibreOffice
// gives every column the widest entry's width.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_labels_trend_errors chart 1 prints its four
//     entries, "y", "Linear fit", "Poly. (y)" and "3 per. Mov. Avg. (y)",
//     in one row below the plot area in Excel, each as wide as its text.
func oneRow(entries []legendEntry, symPlus, xOff, avail float64) bool {
	w := float64(len(entries)-1) * xOff
	for _, e := range entries {
		w += symPlus + e.label.w
	}
	return w <= avail
}

// key draws an entry's legend key into r.
func (rd *renderer) key(e legendEntry, r typeset.Rect) {
	if e.circleKey {
		d := math.Min(r.Width, r.Height) / 2
		rd.paint(ellipse(r.X+float64(r.Width/2), r.Y+float64(r.Height/2), d, d), e.fill, nil)
		return
	}
	if e.markerKey {
		m := e.marker
		m.Size = math.Min(m.Size, r.Height)
		rd.marker(m, r.X+float64(r.Width/2), r.Y+float64(r.Height/2))
		return
	}
	if !e.lineKey {
		rd.paint(rectPath(r).Ops, e.fill, keyBorder(e.border))
		return
	}
	cy := r.Y + float64(r.Height/2)
	if e.border != nil {
		b := *e.border
		b.Width = math.Min(b.Width, r.Height)
		rd.add(line(r.X, cy, r.X+r.Width, cy, &b))
	}
	m := e.marker
	m.Size = math.Min(m.Size, r.Height)
	rd.marker(m, r.X+float64(r.Width/2), cy)
}

// keyBorder returns the border a legend key draws: the item's border, no
// wider than a hairline-thin 1 point.
func keyBorder(s *Stroke) *Stroke {
	if s == nil {
		return nil
	}
	b := *s
	b.Width = math.Min(b.Width, 1)
	return &b
}

// officeSideLegendWidth returns the width of the legend Office lays out
// beside the plot area in rem: one column of keys and texts, its padding
// included. Its key and gap are officeKeySize and officeKeyGap ems in any
// face: officeSideKeyPad and officeSideTextPad are fitted with them, and
// the room PowerPoint keeps for a placed legend follows the sum, not the
// face's key (officeKey).
//
// # Corpus evidence
//
//   - probe, pptx: p26-pptx-3d-auto-sizes, legends placed left and right
//     in 18 pt bold Arial: the plot areas and the 3-D box's value count
//     PowerPoint prints come from this width; the face's key, 0.85 pt
//     narrower with its gap 0.38 pt narrower, moves the value labels 1.1 pt
//     left of PowerPoint's and counts slide 19 by 5 where it prints by 10.
//     In 10 pt Arial (p25, p27 to p30) the face's key comes nearer
//     PowerPoint's plots: the pads are not measured apart from the key.
func (rd *renderer) officeSideLegendWidth(rem typeset.Rect) float64 {
	lg := rd.c.Legend
	fs := fontSize(lg.Style.Size)
	entries := rd.legendEntries(lg.Style, rem.Width*3/10)
	symW, gap := float64(fs*officeKeySize), float64(fs*officeKeyGap)
	text := 0.0
	for _, e := range entries {
		if e.label == nil {
			continue
		}
		if e.lineKey {
			symW = max(symW, officeLineKeyWidth(entries))
		}
		text = max(text, e.label.w)
	}
	return officeSideKeyPad + symW + gap + text + officeSideTextPad
}
