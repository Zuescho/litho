package sheet

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxOverflowScan bounds how many columns a cell's text is followed into
// its empty neighbours. Anti-DoS guard, not spec-mandated: a line of text
// crosses a few dozen columns at most.
const maxOverflowScan = 256

// excelShownText is the most characters Excel shows of a cell's text
// ("Excel specifications and limits": a cell holds 32,767 characters,
// 1,024 of which display in the cell). Only a line that does not wrap is
// cut: Excel's print of a wrapped one was not measured.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/cell-value.xlsx prints the first 1,024 of the
//     2,507 characters of its unwrapped C3, overflowing empty columns on
//     11 pages.
const excelShownText = 1024

// cutText returns the first n characters of text and of its runs.
func cutText(text string, runs []Run, n int) (string, []Run) {
	text = string([]rune(text)[:n])
	if len(runs) == 0 {
		return text, nil
	}
	var out []Run
	left := n
	for _, r := range runs {
		if left <= 0 {
			break
		}
		rs := []rune(r.Text)
		if len(rs) > left {
			rs = rs[:left]
		}
		left -= len(rs)
		out = append(out, Run{Text: string(rs), Font: r.Font})
	}
	return text, out
}

// maxCellText caps the characters of a cell drawn. Anti-DoS guard, not
// spec-mandated: Excel stops at 32,767 characters a cell.
const maxCellText = 32767

// shrinkAgainMax is how many times Calc shrinks a text by shrinkStep
// again after its first fit while it still overflows (ScOutputData,
// SC_SHRINKAGAIN_MAX).
const (
	shrinkAgainMax = 7
	shrinkStep     = 0.9
)

// slack widens a box sized to its measured text so that rounding never
// wraps it.
const slack = 0.5

// display is what a cell shows: its formatted text and how it aligns.
type display struct {
	text    string
	runs    []Run
	res     numfmt.Result
	value   bool
	hAlign  HAlign
	font    font
	wrap    bool
	shrink  bool
	textW   float64
	padding [4]float64
	// blanks are the "_x" blanks of text Excel sets as wide as x
	// ([numfmt.Blank]).
	blanks []numfmt.Blank
}

// format returns the format of the code, General for a code numfmt
// refuses, with a warning once per code; under Excel's rules, its Excel
// variant ([numfmt.Format.Excel]); formatting under the conversion's
// locale, a section that names its own keeping it.
func (b *builder) format(code string, wraps bool) *numfmt.Format {
	key := code
	if wraps && b.doc.ExcelRules {
		// A cell that wraps takes the variant whose ending blanks hang.
		key = "\x00" + code
	}
	if f, ok := b.formats[key]; ok {
		return f
	}
	f, err := numfmt.Parse(code)
	if err != nil {
		b.warn(warn.ValueFormatUnsupported, warn.Approximated, "the number format "+quote(code)+" is not understood and shows as General")
		f = numfmt.General
	}
	if b.doc.ExcelRules {
		f = f.Excel()
		if b.doc.Date1904 {
			f = f.SignedDates()
		}
		if wraps {
			f = f.HangingBlanks()
		}
	}
	f = f.WithLocale(b.opts.Locale)
	if len(b.formats) < maxFormats {
		b.formats[key] = f
	}
	return f
}

// maxFormats caps the parsed formats kept. Anti-DoS guard, not
// spec-mandated: a workbook holds at most a few hundred formats.
const maxFormats = 4096

// quote returns s quoted for a warning, shortened.
func quote(s string) string {
	if utf8.RuneCountInString(s) > 64 {
		s = string([]rune(s)[:64]) + "…"
	}
	return "\"" + s + "\""
}

// numValue returns the numfmt value of v.
func numValue(v Value) numfmt.Value {
	switch v.Kind {
	case Number:
		return numfmt.Value{Kind: numfmt.Number, Number: v.Number}
	case Bool:
		return numfmt.Value{Kind: numfmt.Bool, Number: v.Number}
	case Error:
		return numfmt.Value{Kind: numfmt.Error, Text: v.Text}
	case Text, Empty:
	}
	return numfmt.Value{Kind: numfmt.Text, Text: v.Text}
}

// generalCode reports the code of the General format.
func generalCode(code string) bool {
	code = strings.TrimSpace(code)
	return code == "" || strings.EqualFold(code, "General")
}

// roundPlaces returns x rounded to n decimals, halves away from zero, as
// Calc rounds a General number to its limit of decimals
// (rtl::math::round); x itself when the scaled value would lose it.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/numgroup_example.ods, whose default cell style
//     limits General numbers to 2 decimals, prints 17.6028206551877 as
//     17.6 and 24.1070668657122 as 24.11.
func roundPlaces(x float64, n int) float64 {
	p := math.Pow10(n)
	y := float64(x * p)
	if !numeric.Finite(y) || math.Abs(y) >= 1<<52 {
		return x
	}
	return math.Round(y) / p
}

// printedError returns what an error value prints as under e, which is
// not ErrorsDisplayed or ErrorsBlank (ECMA-376 Part 1, 18.18.60
// ST_PrintError: "--" for dash, "#N/A" for NA).
//
// # Corpus evidence
//
//   - litho/xlsx print_errors: Excel prints #DIV/0!, #N/A and #VALUE! as
//     nothing under errors="blank", as "--" under "dash" and as "#N/A"
//     under "NA".
func printedError(e PrintErrors) string {
	if e == ErrorsDash {
		return "--"
	}
	return "#N/A"
}

// display returns what the unit u shows in its box, or false when it
// shows nothing.
//
// # Corpus evidence
//
//   - poi/xlsx Booleans.xlsx, libreoffice/xlsx sc/tdf155046.xlsx: Excel
//     centres TRUE and FALSE in cells of general alignment.
//   - litho/xlsx print_errors, openxmlsdk/xlsx VolTypes.xlsx, poi/xlsx
//     64473.xlsx: Excel centres #DIV/0!, #N/A, #REF! and #VALUE!, and the
//     "--" and "#N/A" it prints in their place under errors="dash" and
//     "NA".
func (b *pageBuilder) display(u *unit) (display, bool) {
	c := u.cell
	if !hasContent(c) {
		return display{}, false
	}
	if c.Value.Kind == Error && b.g.sh.Page.Errors != ErrorsDisplayed {
		if b.g.sh.Page.Errors == ErrorsBlank {
			return display{}, false
		}
		printed := *c
		printed.Value.Text, printed.Runs = printedError(b.g.sh.Page.Errors), nil
		c = &printed
	}
	st := u.st
	d := display{font: resolveFont(st.Font, b.doc.Default.Font), hAlign: st.Align.Horizontal, padding: b.padding(st)}
	d.font.excel = b.doc.ExcelRules
	d.font.zoom = b.g.printZoom()
	if (c.Value.Kind == Number && c.Value.Number == 0 && b.hidesZero(st)) || st.Unprinted {
		return display{}, false
	}
	d.value = c.Value.Kind == Number || c.Value.Kind == Bool || c.Value.Kind == Error
	avail := u.w - d.padding[css.Left] - d.padding[css.Right] - st.Align.Indent
	room := avail
	if b.doc.ExcelRules {
		var margin float64
		d.padding[css.Left], d.padding[css.Right], margin = b.excelInsets(d.font)
		avail = u.w - d.padding[css.Left] - d.padding[css.Right] - st.Align.Indent
		// A value fits between the insets before they round to pixels.
		room = u.w - excelGridLine/b.g.printZoom() - 2*margin - st.Align.Indent
		if d.value {
			// Under Excel's rules a value fits right of its icon.
			room -= b.iconRoom(u, d.padding[css.Left])
		}
	}
	if len(c.Runs) > 0 && c.Value.Kind != Number {
		d.runs = c.Runs
		var sb strings.Builder
		for _, r := range c.Runs {
			sb.WriteString(r.Text)
		}
		d.text = sb.String()
	} else {
		f := b.format(st.Format, st.Align.Wrap)
		v := numValue(c.Value)
		if c.Value.Kind == Text && c.Value.Text == "" && len(c.Runs) > 0 {
			v.Text = ""
		}
		if c.Value.Kind == Number && !b.doc.ExcelRules && b.doc.LimitGeneral && generalCode(st.Format) {
			v.Number = roundPlaces(v.Number, b.doc.GeneralDecimals)
		}
		measure := func(s string) float64 { return b.m.width(d.font, s) }
		if b.doc.ExcelRules {
			measure = func(s string) float64 { return b.m.printedWidth(d.font, s) }
		}
		if d.value && !st.Align.Shrink {
			d.res = f.Fit(v, room, measure)
		} else {
			d.res = f.Apply(v)
		}
		d.text = d.res.Text
		if b.doc.ExcelRules && !st.Align.Wrap {
			d.blanks = d.res.Blanks
		}
		if !d.res.Numeric && d.value && c.Value.Kind == Number {
			// A number in a text section aligns as text.
			d.value = false
		}
		if d.res.HasColor && !b.g.sh.Page.BlackAndWhite {
			d.font.color = d.res.Color
		}
	}
	d.wrap = (st.Align.Wrap || st.Align.Horizontal == HJustify || st.Align.Horizontal == HDistributed) && (!d.value || c.Value.Kind != Number)
	d.shrink = st.Align.Shrink && !d.wrap && st.Align.Horizontal != HFill
	// Every line break starts a line, wrapped or not: a carriage return
	// alone too, as Calc's edit engine reads one.
	if t := normalizeBreaks(d.text); t != d.text {
		// The blanks' bytes moved with the text.
		d.text, d.blanks = t, nil
	}
	if len(d.runs) > 0 {
		runs := make([]Run, len(d.runs))
		for i, r := range d.runs {
			runs[i] = Run{Text: normalizeBreaks(r.Text), Font: r.Font}
		}
		d.runs = runs
	}
	if st.Align.Stacked {
		// Stacked text sets one character a line, centred (ODF
		// style:direction ttb; ECMA-376 Part 1, 18.8.1 textRotation 255),
		// each in its run's font.
		d.text, d.blanks = stack(d.text), nil
		d.runs = stackRuns(d.runs)
		d.wrap = false
		if d.hAlign == HGeneral {
			d.hAlign = HCenter
		}
	}
	if utf8.RuneCountInString(d.text) > maxCellText {
		d.text = string([]rune(d.text)[:maxCellText])
		d.runs, d.blanks = nil, nil
	}
	if b.doc.ExcelRules && !d.value && !d.wrap && utf8.RuneCountInString(d.text) > excelShownText {
		d.text, d.runs = cutText(d.text, d.runs, excelShownText)
	}
	if d.hAlign == HGeneral {
		// Calc aligns values, booleans and errors included, right and text
		// left, or right when it starts with a right-to-left character
		// (sc/source/ui/view/output2.cxx, getAlignmentFromContext).
		switch {
		case b.doc.ExcelRules && (c.Value.Kind == Bool || c.Value.Kind == Error):
			// Excel centres booleans and errors, printed as stated or not
			// (ECMA-376 Part 1, 18.18.40 ST_HorizontalAlignment general:
			// "Boolean types are centered").
			d.hAlign = HCenter
		case d.value:
			d.hAlign = HRight
		case startsRTL(d.text):
			d.hAlign = HRight
		default:
			d.hAlign = HLeft
		}
	}
	if b.doc.ExcelRules && d.res.Hash {
		var whole bool
		d.text, whole = b.excelHashes(d.font, room)
		if !whole {
			// Not one "#" fits: Excel starts it at the cell's left.
			d.hAlign = HLeft
		} else {
			// Excel centres the "#" whatever the cell's alignment
			// (excelHashes).
			d.hAlign = HCenter
		}
	} else if d.res.Fill != 0 && !d.wrap {
		// Repeat the "*x" character to fill the cell, as Calc does
		// (ScDrawStringsVars::RepeatToFill).
		tw := b.m.width(d.font, d.measured())
		// The fill is measured between two bars, so that a fill of
		// spaces, which the measure leaves out at a line's end, counts.
		fw := (b.m.width(d.font, "|"+strings.Repeat(string(d.res.Fill), 20)+"|") - b.m.width(d.font, "||")) / 20
		if fw > 0 && room-tw > fw {
			n := int(math.Min((room-tw)/fw, maxCellText)) // fits int: at most maxCellText, clamped in float first
			at := min(max(d.res.FillAt, 0), len(d.text))
			fill := strings.Repeat(string(d.res.Fill), n)
			d.text = d.text[:at] + fill + d.text[at:]
			d.blanks = shiftBlanks(d.blanks, at, len(fill))
		}
	}
	d.textW = b.textWidth(&d)
	if st.Align.Horizontal == HFill && d.textW > 0 && !d.wrap {
		// Repeat the text to fill the cell (ScOutputData, bRepeat).
		n := int(avail / (d.textW + 0.01))
		if n > 1 {
			d.text = strings.Repeat(d.text, min(n, maxCellText/max(len(d.text), 1)))
			d.runs, d.blanks = nil, nil
			d.textW = b.textWidth(&d)
		}
	}
	return d, d.text != ""
}

// excelHashes returns the "#" Excel fills a cell with for a value that
// does not fit its room, in the font f: as many as the room holds at the
// advance of "#" at the size Excel's printer sets f in, unrounded, one at
// least; and whether one fits. Excel then sets them at the advance rounded
// to a printer pixel, which may run past the room. The "#" stand
// centred whatever the cell's horizontal alignment.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf165503.xlsx fills 53.4 points of room of
//     Calibri 11 with nine "#" (5.498 points each at 11.04 points, set 46
//     printer pixels apart), under the general alignment centred between
//     the cell's insets as its centred text is, 0.42 points right of the
//     middle; poi/xlsx 59106.xlsx sets its centred "#" and its centred
//     dates 0.44 and 0.43 points right of it.
//   - poi/xlsx: 58747.xlsx fills 60.6 points with eleven, 60.72 wide;
//     libreoffice/xlsx: sc/pivottable_1s_difference.xlsx 76.68 with
//     thirteen; openxmlsdk/xlsx: O14ISOStrict/Excel/filter_type.xlsx 63
//     with eleven.
//   - litho/xlsx: real_dashboard fills 26.86 points right of an icon with
//     four; column_widths prints one "#" for 205 in a column of 0.5
//     characters, 2.4 points, from the column's left edge.
//   - probe, xlsx: a date too wide for its column prints five "#" at the
//     same place, 54.48 points from the page's edge, left-aligned,
//     right-aligned and centred.
func (b *pageBuilder) excelHashes(f font, room float64) (string, bool) {
	fw, ok := b.m.printedAdvance(f, '#')
	if !ok {
		// The face draws no "#": the face the text falls back to does.
		g := f
		g.size, g.zoom = math.Round(g.size/excelPixel)*excelPixel, 0
		fw = b.m.width(g, "#")
	}
	if fw <= 0 || room < fw {
		return "#", false
	}
	n := int(min(room/fw, maxCellText)) // fits int: at most maxCellText
	if len(b.m.hashes) < n {
		// One run of "#" serves every cell, sliced to its count.
		b.m.hashes = strings.Repeat("#", n)
	}
	return b.m.hashes[:n], true
}

// measured returns d's text with each blank written as the character
// whose width it takes ([numfmt.Result.Measured]).
func (d *display) measured() string {
	return numfmt.Result{Text: d.text, Blanks: d.blanks}.Measured()
}

// shiftBlanks returns the blanks of a text into whose byte at n bytes were
// inserted.
func shiftBlanks(blanks []numfmt.Blank, at, n int) []numfmt.Blank {
	if len(blanks) == 0 {
		return nil
	}
	out := make([]numfmt.Blank, len(blanks))
	for i, bl := range blanks {
		if bl.Start >= at {
			bl.Start += n
			bl.End += n
		}
		out[i] = bl
	}
	return out
}

// textWidth returns the width of d's text on one line.
func (b *pageBuilder) textWidth(d *display) float64 {
	if len(d.runs) == 0 {
		w := 0.0
		for line := range strings.SplitSeq(d.measured(), "\n") {
			w = max(w, b.m.width(d.font, line))
		}
		return w
	}
	runs := make([]text.ParagraphRun, 0, len(d.runs))
	for _, r := range d.runs {
		runs = append(runs, text.ParagraphRun{Text: r.Text, Style: b.runFont(d.font, r.Font).textStyle(b.m.lang, b.m.fallback)})
	}
	return b.m.runsWidth(runs)
}

// startsRTL reports text whose first strong character is right to left.
func startsRTL(s string) bool {
	for _, r := range s {
		switch {
		case unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko):
			return true
		case unicode.IsLetter(r):
			return false
		}
	}
	return false
}

// padding returns the inset of st's cells.
func (b *pageBuilder) padding(st *Style) [4]float64 {
	p := stylePadding(st, &b.doc.Default)
	for i := range p {
		p[i] = min(max(p[i], 0), maxSide)
	}
	return p
}

// excelInsets returns the insets Excel keeps left and right of a cell's
// text in the font f, in sheet points: on either side a quarter of the
// font's widest digit as the printer sets it at the print scale, rounded
// up to a printer pixel, and on the left the 8 pixels of a grid line, whole
// at any scale. A script counts at the size it prints at. ECMA-376 Part 1,
// 18.3.1.81 baseColWidth counts the same margins in a column's width.
// margin is the quarter of the digit unrounded, which a value has to fit
// between.
//
// # Corpus evidence
//
//   - The Excel references of litho/xlsx: left-aligned Calibri 11 starts
//     20 printer pixels past its column's left edge at 100%, 19 at 87 to
//     95%, 18 at 81%, 17 at 74 to 77%, 16 at 63 to 70%, 15 at 56 to 60%,
//     14 at 49 and 51%, 13 at 37 and 39% and 10 at 10 and 12%; numbers
//     end 8 pixels closer to the right edge.
//   - litho/xlsx: fonts starts Calibri 6, 14, 24 and 36 points 15, 23, 34
//     and 46 pixels past the edge, a superscript of Calibri 11 16;
//     scale_percent its Calibri 14 title 16 at 50% and 38 at 200%.
//   - poi/xlsx: NumberFormatApproxTests.xlsx fills a column of 782 pixels
//     with eleven "#" of Verdana 10, 747.2 pixels, and 48962.xlsx one of
//     583 with four of Verdana 16, 108.8 pixels each: the unrounded margins
//     leave 747.6 and 532, the rounded ones 746 and 531.
func (b *builder) excelInsets(f font) (left, right, margin float64) {
	z := f.zoom
	if !numeric.Positive(z) {
		z = 1
	}
	scale, _ := f.scriptShape()
	em := math.Round(float64(f.size*scale*z) / excelPixel)
	digit := float64(b.m.digit(f) * em)
	right = math.Ceil(math.Round(digit)/4) * excelPixel / z
	return right + excelGridLine/z, right, digit / 4 * excelPixel / z
}

// stylePadding returns st's padding, def's when st states none: a padding
// of zero on every side that [Style.PaddingStated] does not keep.
//
// # Corpus evidence
//
//   - probe, ods: a cell turned 30 degrees whose style states
//     fo:padding="0mm" sets its text block against the cell's left edge
//     and bottom in the pinned LibreOffice; litho, taking the Default
//     style's point of padding, set it 0.96 points inside.
func stylePadding(st, def *Style) [4]float64 {
	if st.Padding == ([4]float64{}) && !st.PaddingStated {
		return def.Padding
	}
	return st.Padding
}

// emptyAt reports a cell text may overflow into: no content, not part of
// a merge.
func (b *pageBuilder) emptyAt(r, c int) bool {
	if c < 0 || c >= maxColumns {
		return false
	}
	if _, ok := b.g.covered[[2]int{r, c}]; ok {
		return false
	}
	if _, ok := b.g.merges[[2]int{r, c}]; ok {
		return false
	}
	return !hasContent(b.g.cell(r, c))
}

// textNode returns the node that draws the unit's text in the region, and
// the horizontal span of its clip in region coordinates, nil when it shows
// nothing.
func (b *pageBuilder) textNode(rg *region, u *unit) (*layout.Node, float64, float64) {
	d, ok := b.display(u)
	if !ok {
		return nil, 0, 0
	}
	st := u.st
	if b.doc.ExcelRules && st.Align.Rotation != 0 && !st.Align.Stacked {
		return b.excelTurned(rg, u, &d, d.font)
	}
	if !b.doc.ExcelRules && st.Align.Rotation != 0 && !st.Align.Stacked {
		return b.calcTurned(rg, u, &d, d.font)
	}
	g := b.g
	pad := d.padding
	indent := min(max(st.Align.Indent, 0), maxSide)
	left, right := pad[css.Left], pad[css.Right]
	switch d.hAlign {
	case HLeft, HJustify, HDistributed, HFill:
		left += indent
	case HRight:
		right += indent
	case HGeneral, HCenter, HCenterContinuous:
	}
	avail := u.w - left - right
	// The clip: the box, grown into the empty cells beside it while the
	// text needs room, on the sides its alignment leaves free.
	cx0, cx1 := u.x, u.x+u.w
	need := d.textW - avail
	if !d.wrap && !d.shrink && !d.value && need > 0 && !u.merged && !st.Align.Stacked {
		// The cells on the right follow the cell, or precede it when the
		// columns run from the right.
		right, rightStep, left, leftStep := u.lastC+1, 1, u.c-1, -1
		if rg.rtl {
			right, rightStep, left, leftStep = u.c-1, -1, u.lastC+1, 1
		}
		growRight := func(n float64) {
			c := right
			for i := 0; n > 0 && i < maxOverflowScan && b.emptyAt(u.r, c); i, c = i+1, c+rightStep {
				w := g.colWidth(c)
				cx1 += w
				n -= w
			}
		}
		growLeft := func(n float64) {
			c := left
			for i := 0; n > 0 && i < maxOverflowScan && b.emptyAt(u.r, c); i, c = i+1, c+leftStep {
				w := g.colWidth(c)
				cx0 -= w
				n -= w
			}
		}
		switch d.hAlign {
		case HLeft, HJustify, HDistributed, HFill, HGeneral:
			growRight(need)
		case HRight:
			growLeft(need)
		case HCenter, HCenterContinuous:
			growLeft(need / 2)
			growRight(need / 2)
		}
	}
	if st.Align.Horizontal == HCenterContinuous && !u.merged {
		// Centre across this cell and the empty cells to its right that
		// share the alignment.
		c := u.lastC + 1
		for i := 0; i < maxOverflowScan && b.emptyAt(u.r, c); i, c = i+1, c+1 {
			if s := g.style(u.r, c, g.cell(u.r, c)); s.Align.Horizontal != HCenterContinuous {
				break
			}
			if rg.rtl {
				cx0 -= g.colWidth(c)
			} else {
				cx1 += g.colWidth(c)
			}
		}
		u = &unit{r: u.r, c: u.c, lastR: u.lastR, lastC: u.lastC, cell: u.cell, st: u.st, x: cx0, y: u.y, w: cx1 - cx0, h: u.h}
		avail = u.w - left - right
	}
	f := d.font
	if d.shrink && d.textW > avail && d.textW > 0 && avail > 0 {
		// Shrink to fit: the size times the available width over the
		// text's, then 10% less at a time while it overflows, at most
		// seven times (ScOutputData, SC_SHRINKAGAIN_MAX).
		scale := avail / d.textW
		for i := 0; i < shrinkAgainMax && d.textW*scale > avail; i++ {
			scale *= shrinkStep
		}
		f.size *= scale
		d.textW *= scale
		// The shrunk size is set as computed ([font.printedSize]).
		f.zoom = 0
	}
	lineH := b.m.lineHeight(f)
	// The text box, positioned in the region by the alignment.
	boxW := avail
	if !d.wrap {
		boxW = d.textW + slack
	}
	var boxX float64
	align := css.AlignLeft
	switch d.hAlign {
	case HRight:
		boxX = u.x + u.w - right - boxW
		align = css.AlignRight
	case HCenter, HCenterContinuous:
		boxX = u.x + left + float64((avail-boxW)/2)
		align = css.AlignCenter
	case HJustify:
		boxX = u.x + left
		align = css.AlignJustify
	case HDistributed:
		boxX = u.x + left
		align = css.AlignJustifyAll
	case HLeft, HGeneral, HFill:
		boxX = u.x + left
	}
	if d.wrap {
		boxX = u.x + left
		if b.doc.ExcelRules {
			// Excel breaks the lines in the room the cell has at 100%, and
			// the insets it keeps at the print scale move them.
			whole := d.font
			whole.zoom = 1
			l, r, _ := b.excelInsets(whole)
			grown := pad[css.Left] + pad[css.Right] - l - r
			boxW += grown
			switch d.hAlign {
			case HRight:
				boxX -= grown
			case HCenter, HCenterContinuous:
				boxX -= float64(grown / 2)
			case HGeneral, HLeft, HFill, HJustify, HDistributed:
			}
		}
		boxW *= d.font.wrapScale()
	}
	if !b.doc.ExcelRules && !d.wrap && !d.value && len(d.runs) == 0 && !strings.Contains(d.text, "\n") && d.textW > 0 {
		// A clipped text is shortened as LibreOffice shortens it
		// (ScOutputData::LayoutStringsImpl, aShort): a left-aligned one
		// to its characters in the proportion its visible width bears to
		// its width, plus one, a right-aligned one from its end; a
		// centred one is kept whole. Excel writes the whole text and
		// clips it.
		rs := []rune(d.text)
		switch {
		case align == css.AlignLeft && boxX+d.textW > cx1+epsilon:
			ratio := (cx1 - right - boxX) / d.textW
			if n := int(ratio*float64(len(rs))) + 1; ratio > 0 && n < len(rs) {
				d.text = string(rs[:n])
				d.textW = b.m.width(f, d.text)
				boxW = d.textW + slack
			}
		case align == css.AlignRight && boxX+boxW-d.textW < cx0-epsilon:
			end := boxX + boxW
			ratio := (end - cx0 - left) / d.textW
			if n := int(ratio*float64(len(rs))) + 1; ratio > 0 && n < len(rs) {
				d.text = string(rs[len(rs)-n:])
				d.textW = b.m.width(f, d.text)
				boxW = d.textW + slack
				boxX = end - boxW
			}
		}
	}
	if !d.wrap {
		// A line taller than its row runs past the row's bottom.
		ext := float64(lineH * float64(1+strings.Count(d.text, "\n")))
		b.textBottom = max(b.textBottom, u.y+max(u.h, ext+pad[css.Top]))
	}
	pitch, shift, hang := lineH, 0.0, 0.0
	padTop, padBottom := pad[css.Top], pad[css.Bottom]
	if z := b.g.zoom; b.doc.ExcelRules && z > 0 {
		// Excel keeps the top and bottom insets whole at any print scale.
		padTop, padBottom = padTop/z, padBottom/z
	}
	if b.doc.ExcelRules && st.Align.Stacked {
		// Excel sets stacked characters a printed line apart, as it sets
		// wrapped lines.
		pitch = b.excelLine(f)
	}
	if b.doc.ExcelRules && !st.Align.Stacked {
		if d.wrap {
			pitch = b.excelLine(f)
		}
		shift = b.excelShift(st.Align.Vertical, f, lineH, pitch, padBottom)
		if st.Align.Vertical == VBottom {
			// A row Excel measures sets its text above its deepest font.
			shift -= b.g.drops[u.lastR]
			if r := b.g.rows[u.lastR]; r != nil && r.ThickBottom {
				shift -= thickBottomLift
			}
		}
		if len(d.runs) == 0 {
			// A cell whose own font is a script moves its line: a text node
			// takes no vertical-align of the block it fills.
			shift += b.excelScriptShift(st.Align.Vertical, f)
		}
		if shift > 0 {
			// The box moved down runs past the row's bottom, where the
			// cell's clip cuts it.
			b.textBottom = max(b.textBottom, u.y+u.h+shift)
		}
		// The last baseline stands this high above the row's bottom.
		up := padBottom + float64((pitch-lineH)/2) + b.m.descent(f) - shift
		if st.Align.Vertical == VBottom && (d.wrap || boxX >= cx0-epsilon && boxX+d.textW <= cx1+epsilon) {
			lines := float64(1 + strings.Count(d.text, "\n"))
			if d.wrap {
				lines = max(lines, math.Ceil(d.textW/max(boxW, 0.01)))
			}
			if hang = b.excelHang(f, u.h-padTop-up-float64((lines-1)*pitch), up); hang > 0 {
				b.hung = max(b.hung, u.y+u.h+hang)
			}
		}
	}
	para := b.paragraph(&d, f, pitch, align, paraTurn{rtl: b.cellRTL(st, rg)})
	if b.doc.ExcelRules && d.wrap && st.Align.Vertical == VTop {
		n := b.keepShownLines(para, u.h-padTop-shift, pitch)
		// The last line kept may cross the row's bottom, where the
		// cell's clip cuts it.
		b.textBottom = max(b.textBottom, u.y+padTop+shift+float64(float64(n)*pitch))
	}
	ik := innerKey{left: boxX - cx0, width: math.Max(boxW, 0.01), height: u.h, top: padTop, bottom: padBottom, vertical: st.Align.Vertical, shift: shift}
	inner := b.innerStyle(ik)
	clip := b.clipStyle(clipKey{left: cx0 - rg.x0, width: math.Max(cx1-cx0, 0.01), height: u.h + hang})
	n := &layout.Node{Kind: layout.Element, Style: clip, Role: "TD", Children: []*layout.Node{
		{Kind: layout.Element, Style: inner, Children: []*layout.Node{para}},
	}}
	if href := b.linkHref(u.cell.Href); href != "" {
		para.Href = href
		para.Role = "Link"
	}
	return n, cx0, cx1
}

// excelHang returns how far below its cell the clip of a bottom-aligned
// text in the font f reaches, in sheet points: Excel cuts a text at its
// cell where its first line does not fit between the row's top inset and
// its baseline, room points lower, or where the cell cuts it sideways;
// else it cuts it at the page's cells alone, and the descenders of a text
// whose last baseline stands only up points above the row's bottom, or
// below it at a small print scale, show whole. A first line within a
// printer pixel of the room fits.
//
// # Corpus evidence
//
//   - litho/xlsx: options_paper_fit_ref prints the Calibri 11 text of its
//     rows of 15 printer pixels, fitted at 12%, on the rule that closes
//     each row, uncut; scale_percent at 10% 5 pixels below the bottom of
//     rows of 12, uncut, but for its Calibri 14 title, taller than its
//     row and cut at it.
//   - litho/xlsx: fonts cuts at the row the Calibri 14 text of a row of 121
//     pixels, not the Calibri 24 text of a row of 251, whose descenders pass
//     its bottom; the sheets fitted at 37 to 60% cut at the row where the
//     ascent and the inset pass the baseline, fit_to_page at 49%.
func (b *pageBuilder) excelHang(f font, room, up float64) float64 {
	z := b.g.printZoom()
	descent := b.m.descent(f)
	if descent <= up+epsilon {
		return 0
	}
	ascent := math.Round(float64((b.m.lineHeight(f)-descent)*z) / excelPixel)
	if ascent > float64(room*z)/excelPixel+1 {
		return 0
	}
	// The glyphs' feet may reach a pixel past the face's descent.
	return descent - up + excelPixel/z
}

// thickBottomLift is how much higher Excel sets the bottom-aligned text
// of a row marked thickBot ([Row] ThickBottom) than in a row of the same
// height without the mark, in points: 8 printer pixels, whatever the
// border the mark stands for, custom row height or not.
//
// # Corpus evidence
//
//   - probe, xlsx: x58c-thick-rows sets the Calibri 11 labels of rows
//     marked thickBot 0.96 points higher than those of rows marked
//     thickTop or not marked, under medium, thick and double bottom
//     borders, in rows with no height, 15 points stored and 15 points
//     custom alike.
//   - libreoffice/xlsx: sc/Test_ThemeColor_Text_Background_Border.xlsx
//     sets the text of its rows marked thickBot 0.94 points higher, and
//     litho/xlsx row_heights its row marked thickBot over thin borders
//     0.93.
const thickBottomLift = 8 * excelPixel

// keepShownLines keeps, of the wrapped lines of the paragraph para set
// pitch points apart from the top of a room h points tall, those that
// start inside it, and returns how many it keeps at most, 0 when it
// clamps nothing: Excel writes no line of a top-aligned cell that starts
// below the cell, where the cell's clip would hide it whole, and writes
// the last line that starts inside it though it crosses the cell's
// bottom.
//
// # Corpus evidence
//
//   - litho/xlsx: real_invoice writes the first of the two and three
//     wrapped lines of its top-aligned descriptions and rich_text the first
//     of three, in rows of 14.52 points, and no word of the others.
//   - libreoffice/xlsx: sc/row-index-1-based.xlsx, B2, top-aligned
//     wrapped Arial 10 of three lines in a custom row of 38.25 points:
//     Excel prints the third line, its glyphs ending 2.2 points above the
//     row's bottom, its line box past it, on a page whose cells end at
//     that row.
func (b *pageBuilder) keepShownLines(para *layout.Node, h, pitch float64) int {
	if !numeric.PositiveFinite(pitch) || !numeric.Finite(h) {
		return 0
	}
	// A page is at most maxSide points tall: more lines than it holds a
	// hundredth of a point apart clamp nothing.
	lines := min(math.Floor(max(h, 0)/max(pitch, 0.01)-1e-9), maxSide*100)
	st := *para.Style
	st.LineClamp.MaxLines = 1 + numeric.ClampInt(lines, 0, math.MaxInt-1)
	para.Style = &st
	return st.LineClamp.MaxLines
}

// excelScriptShift returns how far down Excel moves the text of a cell
// whose font f is a superscript or a subscript from where the script's
// own line sets it: raised half the size or lowered a fifth from the
// baseline the full-size font takes ([font.scriptShape]), a top-aligned
// superscript kept below the cell's top inset, where its own line starts.
//
// # Corpus evidence
//
//   - probe, xlsx: in rows of 36 points Excel for the web sets top-aligned
//     Calibri superscripts of 11 and 20 points on their own ascent under
//     the inset (62 and 110 printer pixels below the fill's top), and
//     subscripts a fifth of the size below the full-size font's top
//     baseline (110 and 196: 92 and 163, and 18 and 33); bottom-aligned
//     superscripts half the size above the row's bottom baseline.
func (b *pageBuilder) excelScriptShift(v VAlign, f font) float64 {
	_, up := f.scriptShape()
	if up == 0 {
		return 0
	}
	if v != VTop {
		return -float64(f.size * up)
	}
	if up > 0 {
		return 0
	}
	full := f
	full.script = Baseline
	own := b.m.lineGap(f) + b.m.lineHeight(f) - b.m.descent(f)
	at := b.m.lineGap(full) + b.m.lineHeight(full) - b.m.descent(full)
	return float64(at-own) - float64(f.size*up)
}

// excelShift returns how far down Excel sets a cell's text from where its
// box, padded 8 printer pixels at the top and 1 at the bottom, aligns
// lines pitch points apart in the font f, whose own line is lineH: a
// top-aligned first line starts at the padding, the face's line gap above
// its ascent and its leading below it; a
// centred text is centred in the padded box, the face's line gap above its
// ascent as GDI sets a line; a bottom-aligned last line
// sets its baseline the bottom baseline above the cell's bottom edge
// ([builder.bottomBaseline]), whatever the font, so that text in a
// larger font hangs below the cell and is cut there. Justified and
// distributed text is set from the top.
//
// # Corpus evidence
//
//   - litho/xlsx: fonts sets its Calibri 6, 8.5, 14, 24 and 36 point
//     cells and its Arial, Times New Roman, Courier New and Cambria cells
//     on the baseline of the Calibri 11 label beside them, 26 printer
//     pixels above the row's bottom, the descenders of the 36 point text
//     cut at the cell's bottom edge.
//   - All Excel references (litho/xlsx, libreoffice/xlsx, openxmlsdk/xlsx,
//     poi/xlsx): the first row of a page sets bottom-aligned Calibri 11
//     text 95 printer pixels below its top in rows of 121 (5,700 cells),
//     26 pixels above the bottom in rows of 127, 145, 151, 188, 228, 242
//     and 323 pixels; top-aligned Calibri 11 text 96 pixels below the top
//     (sc/tdf153767.xlsx, sc/tdf113271.xlsx, 64667.xlsx).
//   - All Excel references: centred text is set 8 pixels plus half the
//     room left by its line below the top: Calibri 14 at 119 pixels in a
//     row of 151 (sc/pivottable_duplicated_member_filter.xlsx), Calibri 12
//     at 101 in 127 (63934.xlsx), at 196.2 in 323 (fills_gradient), 337.8
//     in 605 (52716.xlsx).
//   - probe, xlsx: Excel for the web sets top-aligned Arial 11, Times New
//     Roman 11 and Arial 20 text in Calibri 11 books 0.46, 0.52 and 0.59
//     points lower than their ascent under the padding, the faces' line
//     gaps (0.36, 0.47, 0.65), and centred ones 0.20, 0.20 and 0.22 lower
//     than the middle, half of them; Calibri, without a line gap, sets on
//     its ascent.
func (b *pageBuilder) excelShift(v VAlign, f font, lineH, pitch, padBottom float64) float64 {
	half := float64((pitch - lineH) / 2)
	gap := b.m.lineGap(f)
	switch v {
	case VBottom:
		return padBottom + half + b.m.descent(f) - b.bottomBaseline(b.g.zoom)
	case VMiddle:
		return gap / 2
	case VTop, VJustify, VDistributed:
	}
	return gap - half
}

// bottomBaseline returns how far above a cell's bottom edge Excel sets
// the baseline of bottom-aligned text, in sheet points at the print scale
// z (0 for 100%): where the Default font's baseline falls in a row of the
// standard height, as the scale prints it ([excelZoomed]), when that
// font's line starts at the cell's top inset, which Excel keeps whole at
// any scale. At a small scale the baseline falls below the cell.
//
// # Corpus evidence
//
//   - All Excel references: Calibri 11 books set bottom-aligned text 26
//     printer pixels above the cell's bottom, where this gives 25.4 (121
//     less 8 and an ascent of 87.6); Arial 10 books 20 (103 less 8 and
//     75.1), Calibri 10 books 22.8 (openxmlsdk/xlsx NoExtDataE8.xlsx: 22),
//     Calibri 12 books 27 (sc/tdf155046.xlsx: 26.8).
//   - litho/xlsx: scale_percent sets its Calibri 11 text 52 printer pixels
//     below the top of rows of 61 at 50%, and 17 below the top of rows of
//     12 at 10% (this gives 51.8 and 16.6).
func (b *builder) bottomBaseline(z float64) float64 {
	if !b.baseSet {
		b.baseSet = true
		def := resolveFont(Font{}, b.doc.Default.Font)
		b.ascent = b.m.lineHeight(def) - b.m.descent(def)
		// Without a standard row the Default font's text sits on the
		// padding.
		b.base = max(b.doc.Default.Padding[css.Bottom], 0) + b.m.descent(def)
	}
	std := b.doc.StandardRowHeight
	if !numeric.Positive(std) {
		return b.base
	}
	top := b.doc.Default.Padding[css.Top]
	if z > 0 {
		std, top = excelZoomed(std, z), top/z
	}
	return float64(std-top) - b.ascent
}

// paragraph returns the block holding d's text in the font f, turned
// as t says.
func (b *pageBuilder) paragraph(d *display, f font, lineH float64, align css.TextAlign, t paraTurn) *layout.Node {
	st := b.paraStyle(f, lineH, align, d.wrap, t)
	text := d.text
	if !b.doc.ExcelRules {
		text = b.calcTabs(st, d)
	}
	n := &layout.Node{Kind: layout.Element, Style: st}
	if len(d.runs) == 0 && len(d.blanks) > 0 && text == d.text {
		n.Children = b.blankedText(st, f, d)
		return n
	}
	if len(d.runs) == 0 {
		tn := &layout.Node{Kind: layout.Text, Style: st, Text: text}
		office.SymbolNode(tn, b.fonts, b.symbolRule(), b.symbols)
		n.Children = []*layout.Node{tn}
		return n
	}
	for _, r := range d.runs {
		rs := b.style()
		rf := b.runFont(f, r.Font)
		rf.apply(rs)
		rs.Display = css.Inline
		rs.WhiteSpace = st.WhiteSpace
		rs.LineHeight = st.LineHeight
		if !b.doc.ExcelRules && r.Font != nil {
			rs.LineHeight = css.Dimension{Kind: css.Number, Value: b.runLine(rf, d.wrap) / math.Max(rf.size, 0.01)}
		}
		if b.doc.ExcelRules && (rf.script != Baseline || !d.wrap) {
			// Excel sets a run of another size or a script on the
			// baseline the cell's alignment gives its line, without
			// growing the line.
			rs.LineHeight = css.Dimension{Kind: css.Number}
		}
		tn := &layout.Node{Kind: layout.Text, Style: rs, Text: r.Text}
		office.SymbolNode(tn, b.fonts, b.symbolRule(), b.symbols)
		n.Children = append(n.Children, &layout.Node{Kind: layout.Element, Style: rs, Children: []*layout.Node{tn}})
	}
	return n
}

// blankedText returns the nodes that draw d's text in the paragraph style
// st and the font f, each of its blanks an empty box as wide as the
// character it stands for, as Excel leaves the room of a "_x" of the
// number format (ECMA-376 Part 1, 18.8.31 numFmts).
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/filter_type.xlsx ends its
//     positive values under [$$-409]#,##0.00_);\([$$-409]#,##0.00\) the
//     3.36 points of ")" left of where its negative ones end.
func (b *pageBuilder) blankedText(st *css.Style, f font, d *display) []*layout.Node {
	var out []*layout.Node
	textNode := func(s string) {
		if s == "" {
			return
		}
		tn := &layout.Node{Kind: layout.Text, Style: st, Text: s}
		office.SymbolNode(tn, b.fonts, b.symbolRule(), b.symbols)
		out = append(out, tn)
	}
	at := 0
	for _, bl := range d.blanks {
		if bl.Start < at || bl.End > len(d.text) || bl.Start > bl.End {
			break
		}
		textNode(d.text[at:bl.Start])
		out = append(out, &layout.Node{Kind: layout.Element, Style: b.blankStyle(b.m.width(f, string(bl.Of)))})
		at = bl.End
	}
	textNode(d.text[at:])
	return out
}

// calcTabs sets the tabs of d's paragraph style st as Calc draws them and
// returns d's plain text to lay out: a cell Calc draws through its edit
// engine, one of several lines or of runs, advances a tab to the next
// multiple of the engine's default 0.72 cm from the text's start; a
// plain cell of one line draws a tab with no advance at all.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf103829_textTab.ods, Liberation Sans 24: in
//     a cell of two paragraphs a leading tab advances 20.41 points and
//     three tabs after "[" end 42.71 points on, at the stops 20.41
//     points apart from the text's start; in a cell of one paragraph the
//     leading tab and the three tabs between brackets advance nothing.
func (b *pageBuilder) calcTabs(st *css.Style, d *display) string {
	edit := len(d.runs) > 0 || strings.Contains(d.text, "\n")
	if edit {
		st.TabStops = []css.TabStop{}
		st.TabSize = css.Pts(calcEditTab)
		// Text that does not wrap runs past the cell's edge, its tabs
		// with it.
		st.TabOverMargin = !d.wrap
		return d.text
	}
	return strings.ReplaceAll(d.text, "\t", "")
}

// calcEditTab is the default tab interval of LibreOffice's edit engine,
// 720 hundredths of a millimetre (editeng DEFTAB), in points.
const calcEditTab = 720 * 72 / 2540.0

// runLine returns the line of a run in the font f, wrapped or not: the
// face's own ascent and descent, so that a line of runs in several fonts
// is as tall as its tallest ascent and descent together, as LibreOffice's
// edit engine sets a line.
//
// # Corpus evidence
//
//   - litho/ods: cjk-cells prints its stacked Han characters, in Noto
//     Sans CJK JP 11 under a Liberation Sans 11 cell font, 16.02 points
//     apart, Noto Sans CJK's ascent and descent; indic-thai-cells its
//     wrapped Noto Sans Devanagari 11 lines 14.5 points apart.
func (b *pageBuilder) runLine(f font, wrap bool) float64 {
	h := b.m.lineHeight(f)
	if wrap {
		h = editLine(h)
	}
	return h
}

// stackRuns returns runs with a line break between their characters, for
// stacked text, nil for none.
func stackRuns(runs []Run) []Run {
	if len(runs) == 0 {
		return nil
	}
	out := make([]Run, 0, len(runs))
	first := true
	for _, r := range runs {
		var b strings.Builder
		for _, c := range r.Text {
			if !first {
				b.WriteByte('\n')
			}
			first = false
			b.WriteRune(c)
		}
		out = append(out, Run{Text: b.String(), Font: r.Font})
	}
	return out
}

// stack returns s with a line break between its characters, for stacked
// text.
func stack(s string) string {
	var b strings.Builder
	for i, r := range []rune(s) {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// normalizeBreaks returns s with its CR LF and CR line breaks written LF
// and its other control characters but the tab left out, as Calc draws
// them.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/escape-unicode.xlsx, a cell that does not wrap holding
//     "Line 1\r\nLine 2\r\nLine 3\r\nLine 4", prints four lines in a
//     row grown to them.
//   - libreoffice/csv: sc/tdf80149.csv, a field holding U+0016, prints nothing for
//     it.
func normalizeBreaks(s string) string {
	if strings.ContainsRune(s, '\r') {
		s = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
	}
	// The other control characters draw nothing.
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f) {
			return -1
		}
		return r
	}, s)
}

// cellRTL reports a cell whose text runs right to left: one whose
// alignment says so (ECMA-376 Part 1, 18.8.1 readingOrder 2; ODF
// style:writing-mode rl-tb), and under Calc's rules any cell of a sheet
// whose columns run from the right, as Calc's cells take the direction of
// the sheet above them ([grid.mirrored]). Excel keeps a cell's text left
// to right in such a sheet unless its own reading order turns it.
//
// # Corpus evidence
//
//   - litho/xlsx: rtl_sheet prints "Mixed: Excel 2016" left of its Arabic
//     word and the number of "3.50 ر.س." left of its currency, as a left
//     to right line sets them, in a right-to-left sheet; its Hebrew cells
//     of reading order 2 run right to left.
func (b *pageBuilder) cellRTL(st *Style, rg *region) bool {
	return st.Align.RightToLeft || (rg.rtl && !b.doc.ExcelRules)
}

// runFont returns the font of a rich text run r over the cell's font f,
// in black on a sheet printed in black and white
// ([PageSetup.BlackAndWhite]).
func (b *pageBuilder) runFont(f font, r *Font) font {
	rf := overlay(f, r)
	if b.g.sh.Page.BlackAndWhite {
		rf.color = css.Color{A: 1}
	}
	return rf
}

// hidesZero reports a cell of style st whose zero value prints blank on
// a sheet that hides zeros (Sheet.HideZeros): under Excel's rules every
// zero but one its number format writes by a zero section of its own.
//
// # Corpus evidence
//
//   - probe, xlsx: x21-show-zeros-off, under showZeros 0, Excel prints
//     blank the constant 0, a formula's 0, -0 and 0 as a date, and prints
//     "zero" for 0 in 0;-0;"zero" and "-" for 0 in an accounting format;
//     0.001 in the format 0 prints 0.
func (b *pageBuilder) hidesZero(st *Style) bool {
	if !b.g.sh.HideZeros {
		return false
	}
	return !b.doc.ExcelRules || !b.format(st.Format, st.Align.Wrap).ZeroSection()
}
