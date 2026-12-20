package chart

import (
	"context"
	"math"
	"strings"
	"unicode"

	"github.com/go-text/typesetting/segmenter"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/officeface"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxLabelRunes caps the characters of one text of the chart laid out.
// Anti-DoS guard, not spec-mandated: titles and labels are a line or two,
// and a longer one is cut rather than shaped.
const maxLabelRunes = 2048

// minFontSize and maxFontSize bound the font sizes drawn, in points: the
// text stack refuses sizes outside (0, 1000], and Office allows 1 to 400.
const (
	minFontSize = 1
	maxFontSize = 400
)

// defaultFontSize is the size of a chart text whose style gives none
// drawable, in points.
const defaultFontSize = 10

// fontSize returns the size v of a chart text, defaultFontSize when v is
// under minFontSize or NaN.
func fontSize(v float64) float64 {
	if !atLeast(v, minFontSize) {
		return defaultFontSize
	}
	return v
}

// block is a laid-out text: its lines, unrotated size and style.
type block struct {
	lines []text.Line
	// w and h are the unrotated size of the lines.
	w, h  float64
	style TextStyle
	// lineH is the height of each line.
	lineH []float64
	// shown, when not nil, is the part of the page that shows: a line
	// whose box does not reach it is not drawn.
	shown *typeset.Rect
	// hang, set with shown, is the advance of the spaces each line ends
	// with, which its box takes for the test against shown.
	hang []float64
	// gapBelow puts each line's baseline its ascent under the line's top,
	// the line gap under its descent (powerPointLabelLine).
	gapBelow bool
	// cols, when not nil, sets the text stacked (stackLetters): each column's
	// letters, one a line, in cells pitch points square.
	cols  [][]text.Line
	pitch float64
	// grid is the grid, in points, of the application whose metrics of
	// the face draw the text's underline (officeUnderline), 0 for none.
	grid float64
}

// rotated returns the block's bounding box size once rotated.
func (b *block) rotated() (float64, float64) {
	if b == nil {
		return 0, 0
	}
	a := b.style.Rotation * math.Pi / 180
	c, s := math.Abs(detmath.Cos(a)), math.Abs(detmath.Sin(a))
	return float64(b.w*c) + float64(b.h*s), float64(b.w*s) + float64(b.h*c)
}

// textStyle maps a chart text style to the text stack's.
func textStyle(st TextStyle) text.Style {
	size := fontSize(st.Size)
	size = min(size, maxFontSize)
	w := 400
	if st.Bold {
		w = 700
	}
	col := st.Color
	if col.A <= 0 {
		col = typeset.Black
	}
	return text.Style{Families: st.Families, Size: size, Weight: w, Italic: st.Italic, Color: col, NoKerning: st.NoKerning}
}

// shapeStyle is textStyle for the text stack's shaping of a text in st:
// under [OfficeRules] without the font's common ligatures
// (officeNoLigatures).
func (rd *renderer) shapeStyle(st TextStyle) text.Style {
	ts := textStyle(st)
	if rd.office() {
		ts.Settings = officeNoLigatures
	}
	return ts
}

// officeNoLigatures are the font settings of chart text under
// [OfficeRules]: the common ligatures, liga and clig, off (CSS Fonts 4,
// 6.4 no-common-ligatures). Office sets a chart's letters one glyph each,
// where Carlito, Calibri's stand-in, joins fi, ff, fl, ft, ti, tf and tt.
// Shared, never modified.
//
// # Corpus evidence
//
//   - litho/xlsx, libreoffice/xlsx, openxmlsdk/xlsx, poi/xlsx: 59 words of
//     chart text holding fi, ff, fl, ft, ti, tf or tt in 22 documents
//     ("Satisfied", "Effectiveness", "Diversified", "profit") print in
//     Excel's references letter by letter: no font of the 22 maps a glyph
//     to two letters.
//   - litho/docx and probe, docx: 11 such words in 6 documents
//     ("Observations", "deviation", "Scatter", "negative"), Word's
//     references and the printed d54 themeless probe alike.
//   - litho/pptx, libreoffice/pptx: 21 such words in 11 documents
//     ("offered", "config", "first", "filled"), PowerPoint's references
//     alike.
var officeNoLigatures = &text.FontSettings{Features: []text.Feature{{Tag: "liga"}, {Tag: "clig"}}}

// measure lays s out in st, breaking lines no wider than maxW points (0
// for no limit). It returns nil for an empty text or one the text stack
// cannot lay out.
func (rd *renderer) measure(s string, st TextStyle, maxW float64) *block {
	s = strings.TrimRight(s, "\n")
	if strings.TrimSpace(s) == "" || rd.fonts == nil {
		return nil
	}
	if r := []rune(s); len(r) > maxLabelRunes {
		s = string(r[:maxLabelRunes])
	}
	if !numeric.Positive(maxW) {
		maxW = 1e4
	}
	ts := rd.shapeStyle(st)
	if rd.office() && maxW < 1e4 && officeJoins(s) {
		s = rd.officeLines(s, ts, maxW)
	}
	lines, _, err := rd.fonts.Layout(rd.ctx, []text.Run{{Text: s, Style: ts}}, maxW, text.Options{Whitespace: text.Preserve})
	if err != nil || len(lines) == 0 {
		return nil
	}
	b := &block{lines: lines, style: st, shown: rd.shown, grid: rd.underlineGrid()}
	b.style.Size = ts.Size
	if rd.shown != nil {
		b.hang = make([]float64, len(lines))
		for i, l := range lines {
			b.hang[i] = rd.hangingAdvance(l, ts)
		}
	}
	face := rd.faceLines || rd.officeLayout()
	b.gapBelow = face && rd.labelLines
	for i, l := range lines {
		b.w = max(b.w, l.Width)
		h := lineHeight(ts.Size)
		switch {
		case b.gapBelow && i == len(lines)-1:
			h = powerPointLabelLine(l, ts.Size)
		case face:
			h = faceLineHeight(l, ts.Size)
		}
		b.lineH = append(b.lineH, h)
		b.h += h
	}
	return b
}

// widestWord returns the advance in st of the widest word of s: the widest
// piece of s between two line break opportunities (UAX #14, as Office
// takes them under [OfficeRules]: officeSegments), the spaces that end it
// left out.
func (rd *renderer) widestWord(s string, st TextStyle) float64 {
	r := []rune(s)
	if len(r) > maxLabelRunes {
		r = r[:maxLabelRunes]
	}
	var words []string
	if rd.office() {
		words = officeSegments(string(r))
	} else {
		var seg segmenter.Segmenter
		seg.Init(r)
		for it := seg.LineIterator(); it.Next(); {
			words = append(words, string(it.Line().Text))
		}
	}
	w := 0.0
	for _, word := range words {
		if b := rd.measure(strings.TrimRightFunc(word, unicode.IsSpace), st, 0); b != nil {
			w = max(w, b.w)
		}
	}
	return w
}

// hangingAdvance returns the advance of the spaces that end the line l,
// laid out in ts: the width they add between two letters. Excel counts
// them in the box of a line it tests against a page's edge
// ([RenderPart]).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/external_str_ref.xlsx's 18 pt bold title
//     wraps after "9A ", and Excel writes that line, its space included,
//     on page 2, where the line ends 3.7 pt inside the clip with the
//     space and would end 0.3 pt short of it without.
func (rd *renderer) hangingAdvance(l text.Line, ts text.Style) float64 {
	var spaces []rune
	for i := len(l.Runs) - 1; i >= 0; i-- {
		gs := l.Runs[i].Glyphs
		j := len(gs) - 1
		for ; j >= 0; j-- {
			t := l.Runs[i].GlyphText(j)
			if t == "" {
				continue
			}
			if strings.TrimSpace(t) != "" {
				break
			}
			spaces = append(spaces, []rune(t)...)
		}
		if j >= 0 {
			break
		}
	}
	if len(spaces) == 0 {
		return 0
	}
	width := func(s string) float64 {
		ls, _, err := rd.fonts.Layout(rd.ctx, []text.Run{{Text: s, Style: ts}}, 1e4, text.Options{Whitespace: text.Preserve})
		if err != nil || len(ls) != 1 {
			return 0
		}
		return ls[0].Width
	}
	return math.Max(0, width("x"+string(spaces)+"x")-width("xx"))
}

// chartLineHeight is the height of a line of chart text, in ems.
// LibreOffice's chart text shapes take 1.12 to 1.125 times the font size a
// line, whether the face is Carlito or Liberation Sans, though their
// ascent and descent sum to 1.22 and 1.117 ems.
const chartLineHeight = 1.12

// lineHeight returns the height a chart text line of size points takes.
func lineHeight(size float64) float64 {
	return size * chartLineHeight
}

// faceLineHeight returns the height Office gives a line of chart text: the
// ascent, descent and line gap of the faces on l, or lineHeight(size) for
// a line without metrics.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel prints a 10 pt bold Calibri title's baseline
//     9.52 pt below the line's top, Calibri's ascent, and moves the plot
//     area 2.44 pt down from 10 pt tick labels to 14 pt ones, half of four
//     times Calibri's line of 1.2207 ems.
//   - litho/xlsx: Excel prints a 14 pt title's baseline 13.33 pt below the
//     same top, and puts the plot area 4.89 pt lower than under the
//     probe's 10 pt title.
func faceLineHeight(l text.Line, size float64) float64 {
	if h := l.Ascent + l.Descent + l.LineGap; numeric.Positive(h) {
		return h
	}
	return lineHeight(size)
}

// powerPointLabelLine returns the height PowerPoint gives the last line of
// an axis label, l in a face of size points: its faces' ascent and
// descent. The line gap of the faces only parts a line from the next
// (faceLineHeight), under the line's descent: neither the room under an
// axis nor the half of a label that overhangs the plot area counts it.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's clustered columns flat, value and category
//     labels in 18 pt bold Arial, automatic plot areas in frames 144 to
//     302.4 pt high: the plot area starts 14.86 pt under the chart's top,
//     where officeTopPad and half of Arial's ascent and descent give 15.05
//     pt and half of its line with the gap 15.34; the room under the axis
//     is 37.70 pt on seven frames and 37.19 on the eighth, whose tick marks
//     PowerPoint rounds 0.72 pt shorter, where Office's gap, Arial's line
//     with its gap and officePad give 38.62 pt.
//   - probe, pptx: the same chart in 10 and 14 pt Arial: rooms of 23.51
//     and 30.71 pt under the axis where the line with its gap gives 24.34
//     and 31.48 pt, the plot area 12.70 pt under the top at 14 pt where it
//     gives 13.04. In Calibri, whose faces have no line gap, 24.95, 32.15
//     and 40.07 pt at 10, 14 and 18 pt, where Office's gap and line give
//     25.05, 32.47 and 39.88 pt.
//   - probe, pptx: the second line of "2nd Qtr" lies 20.70 to 20.74 pt
//     under the first on 53 three-dimensional slides in 18 pt bold Arial,
//     11.50 to 11.52 pt on seven in 10 pt: Arial's ascent, descent and line
//     gap.
func powerPointLabelLine(l text.Line, size float64) float64 {
	if h := l.Ascent + l.Descent; numeric.Positive(h) {
		return h
	}
	return lineHeight(size)
}

// lastBaseline returns the distance from the top of b's unrotated box to
// the baseline of its last line, as draw sets it.
func (b *block) lastBaseline() float64 {
	if len(b.lines) == 0 {
		return b.h
	}
	i := len(b.lines) - 1
	l := b.lines[i]
	top := b.h - b.lineH[i]
	if b.gapBelow {
		return top + l.Ascent
	}
	return top + float64((b.lineH[i]-l.Ascent-l.Descent)/2) + l.Ascent
}

// officeStackPitch is the side of the square cell a letter of a stacked
// text takes, in ems: the distance from a letter to the next down a column
// and from a column to the next.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     Excel: the 10 pt bold Calibri titles of charts 2 and 5, "Vertical
//     Title" and "Border Color & Style", stacked beside the value axis and
//     the series axis, set their letters 14.04 to 14.28 pt apart down a
//     column, 14.22 pt on average, and their columns 14.22 pt apart. The
//     space of "Color &" takes a cell.
const officeStackPitch = 1.42

// stackLetters lays s out in st stacked: each letter in a cell officeStackPitch
// ems square, the cells of a column down the page, the columns from left
// to right, each centred on the tallest. A column holds the cells that fit
// in maxH points, one at least. The text breaks into columns between words
// (UAX #14), a word longer than a column between its letters, and at a
// line feed; a column drops the spaces it would end with. It returns nil
// for an empty text or one the text stack cannot lay out.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     Excel, charts 209 pt high: "Vertical Title" stacks in the columns
//     "Vertical" and "Title", "Border Color & Style" in "Border", "Color &"
//     and "Style", the shorter columns centred on the tallest; eight cells
//     fit a column beside the plot area and twelve do not.
func (rd *renderer) stackLetters(s string, st TextStyle, maxH float64) *block {
	s = strings.TrimRight(s, "\n")
	if strings.TrimSpace(s) == "" || rd.fonts == nil {
		return nil
	}
	r := []rune(s)
	if len(r) > maxLabelRunes {
		r = r[:maxLabelRunes]
	}
	ts := rd.shapeStyle(st)
	pitch := float64(officeStackPitch * ts.Size)
	rows := maxLabelRunes
	if numeric.Positive(maxH) && maxH < float64(float64(maxLabelRunes)*pitch) {
		rows = int(math.Max(1, maxH/pitch)) // fits int: under maxLabelRunes, checked above
	}
	var cols [][]rune
	var col []rune
	end := func() {
		if t := []rune(strings.TrimRightFunc(string(col), unicode.IsSpace)); len(t) > 0 {
			cols = append(cols, t)
		}
		col = nil
	}
	for _, para := range strings.Split(string(r), "\n") {
		var seg segmenter.Segmenter
		seg.Init([]rune(para))
		for it := seg.LineIterator(); it.Next(); {
			piece := it.Line().Text
			word := []rune(strings.TrimRightFunc(string(piece), unicode.IsSpace))
			if len(col) > 0 && len(col)+len(word) > rows {
				end()
			}
			for len(word) > rows {
				col = append(col, word[:rows]...)
				end()
				word = word[rows:]
				piece = piece[rows:]
			}
			if len(col) == 0 {
				piece = []rune(strings.TrimLeftFunc(string(piece), unicode.IsSpace))
			}
			col = append(col, piece...)
		}
		end()
	}
	if len(cols) == 0 {
		return nil
	}
	b := &block{style: st, shown: rd.shown, pitch: pitch}
	b.style.Size = ts.Size
	tallest := 0
	for _, c := range cols {
		cells := make([]text.Line, len(c))
		for i, ch := range c {
			ls, _, err := rd.fonts.Layout(rd.ctx, []text.Run{{Text: string(ch), Style: ts}}, 1e4, text.Options{Whitespace: text.Preserve})
			if err == nil && len(ls) == 1 {
				cells[i] = ls[0]
			}
		}
		b.cols = append(b.cols, cells)
		tallest = max(tallest, len(c))
	}
	b.w = float64(float64(len(cols)) * pitch)
	b.h = float64(float64(tallest) * pitch)
	return b
}

// drawStacked emits the letters of b, a stacked block whose unrotated box
// starts at (x0, y0), each centred in its cell, turned by turn when it is
// not the zero matrix.
func (b *block) drawStacked(x0, y0 float64, turn typeset.Matrix) []typeset.Fragment {
	var out []typeset.Fragment
	for j, col := range b.cols {
		x := x0 + float64((float64(j)+0.5)*b.pitch)
		top := y0 + float64((b.h-float64(float64(len(col))*b.pitch))/2)
		for i, l := range col {
			y := top + float64(float64(i)*b.pitch)
			box := typeset.Rect{X: x - float64(b.pitch/2), Y: y, Width: b.pitch, Height: b.pitch}
			if b.shown != nil && !reaches(box, turn, *b.shown) {
				continue
			}
			base := y + float64((b.pitch-l.Ascent-l.Descent)/2) + l.Ascent
			for _, run := range l.Runs {
				t := *run
				t.Origin = typeset.Point{X: x - float64(l.Width/2) + run.Origin.X, Y: base}
				out = append(out, &t)
			}
		}
	}
	return out
}

// align is a horizontal alignment of a block's lines.
type align uint8

const (
	alignCenter align = iota
	alignLeft
	alignRight
)

// draw emits b with its unrotated box centred on (cx, cy), its lines
// aligned within the box by al, rotated about the centre by its style's
// rotation.
func (b *block) draw(cx, cy float64, al align) []typeset.Fragment {
	if b == nil {
		return nil
	}
	x0, y := cx-float64(b.w/2), cy-float64(b.h/2)
	var turn typeset.Matrix
	if b.style.Rotation != 0 {
		turn = rotateAbout(b.style.Rotation, cx, cy)
	}
	var out []typeset.Fragment
	if b.cols != nil {
		out = b.drawStacked(x0, y, turn)
	}
	for i, l := range b.lines {
		dx := 0.0
		switch al {
		case alignCenter:
			dx = (b.w - l.Width) / 2
		case alignRight:
			dx = b.w - l.Width
		case alignLeft:
		}
		base := y + float64((b.lineH[i]-l.Ascent-l.Descent)/2) + l.Ascent
		if b.gapBelow {
			base = y + l.Ascent
		}
		box := typeset.Rect{X: x0 + dx, Y: y, Width: l.Width, Height: b.lineH[i]}
		if i < len(b.hang) {
			box.Width += b.hang[i]
		}
		if b.shown != nil && !reaches(box, turn, *b.shown) {
			y += b.lineH[i]
			continue
		}
		for _, run := range l.Runs {
			t := *run
			t.Origin = typeset.Point{X: x0 + dx + run.Origin.X, Y: base}
			out = append(out, &t)
		}
		if b.style.Underline && numeric.Positive(l.Width) {
			out = append(out, officeUnderline(x0+dx, base, l.Width, b.style, b.grid))
		}
		y += b.lineH[i]
	}
	if b.style.Rotation == 0 || len(out) == 0 {
		return out
	}
	return []typeset.Fragment{&typeset.Group{Transform: turn, Content: out}}
}

// officeUnderlineGap and officeUnderlineThickness place the single
// underline of chart text in a face whose underline Office was not
// measured on ([officeface.Underline]), or under LibreOffice's rules, in ems:
// the top of the line below the baseline, and its thickness, the
// thickness Excel gives the underline of Calibri cell text.
const (
	officeUnderlineGap       = 0.105
	officeUnderlineThickness = 135.0 / 2048
)

// The grids, in points, the Office applications round a face's underline
// to ([officeface.Underline]): Excel's printer pixel of 600 dots an inch,
// Word's quarter point, PowerPoint's hundredth of an inch.
const (
	excelUnderlineGrid      = 72.0 / 600
	wordUnderlineGrid       = 0.25
	powerPointUnderlineGrid = 0.72
)

// underlineGrid returns the grid of the application whose metrics of a
// face draw the chart's underlines: under [OfficeRules] Word's for a
// chart of a document, PowerPoint's for one of a presentation, Excel's
// for one of a workbook; 0 under LibreOffice's rules, whose chart text
// takes [officeUnderlineGap].
func (rd *renderer) underlineGrid() float64 {
	switch {
	case !rd.office():
		return 0
	case rd.c.Word:
		return wordUnderlineGrid
	case rd.c.PowerPoint:
		return powerPointUnderlineGrid
	}
	return excelUnderlineGrid
}

// officeUnderline returns the single underline of a line of chart text in
// st whose advance, without the spaces that end it, runs w points from
// (x, base) on its baseline, in the text's colour (ECMA-376 Part 1,
// 21.1.2.3.9 rPr u, 20.1.10.82 ST_TextUnderlineType sng): a bar at the
// underline of the text's first face rounded to grid, as the application
// draws the underline of its own text ([officeface.Underline]), or
// officeUnderlineGap ems below the baseline and officeUnderlineThickness
// ems thick for a face whose underline was not measured or a grid of 0.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/external_str_ref.xlsx, Excel: the 18 pt
//     bold Calibri title of u="sng" prints, under each of its two lines, a
//     bar from the line's first letter to its last, its trailing space
//     left out, 2.03 pt below the baseline and 1.20 pt thick: Calibri's
//     underline on Excel's grid is 2.04 and 1.20, 0.105 em 1.89 and 1.19.
//   - libreoffice/xlsx: chart2/axis_character_properties.xlsx, Excel: the
//     category labels of u="sng" in 9.96 pt bold italic Calibri, a bar
//     1.01 pt below the baseline, 0.60 pt thick: Calibri's underline on
//     Excel's grid is 1.08 and 0.60, 0.105 em 1.05 and 0.66.
//   - libreoffice/pptx: chart2/CustomDataLabel_tdf115107.pptx, PowerPoint:
//     the underlined run "Abc" of a data label in 12.27 pt Calibri, 1.17
//     pt below the printed baseline, 0.72 pt thick; the print sets its
//     text 1.0013 times lower than the slide places it, here 0.26 pt, so
//     the bar's top stands 1.43 below the slide's baseline: Calibri's
//     underline on PowerPoint's grid is 1.44 and 0.72, 0.105 em 1.29 and
//     0.81.
func officeUnderline(x, base, w float64, st TextStyle, grid float64) *typeset.Path {
	size := fontSize(st.Size)
	col := st.Color
	if col.A <= 0 {
		col = typeset.Black
	}
	gap, thick := float64(officeUnderlineGap*size), float64(officeUnderlineThickness*size)
	if grid > 0 && len(st.Families) > 0 {
		if g, k, ok := officeface.Underline(st.Families[0], st.Bold, size, grid); ok {
			gap, thick = g, k
		}
	}
	p := rectPath(typeset.Rect{X: x, Y: base + gap, Width: w, Height: thick})
	p.Fill = &typeset.Fill{Color: col}
	return p
}

// reaches reports whether the box of a line, turned by m when m is not
// the zero matrix, overlaps shown: the bounding box of its turned corners
// and shown share some area.
func reaches(box typeset.Rect, m typeset.Matrix, shown typeset.Rect) bool {
	x0, y0, x1, y1 := box.X, box.Y, box.X+box.Width, box.Y+box.Height
	if m != (typeset.Matrix{}) {
		x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, p := range [4][2]float64{{box.X, box.Y}, {box.X + box.Width, box.Y}, {box.X, box.Y + box.Height}, {box.X + box.Width, box.Y + box.Height}} {
			x := float64(m.A*p[0]) + float64(m.C*p[1]) + m.E
			y := float64(m.B*p[0]) + float64(m.D*p[1]) + m.F
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
	}
	return x1 > shown.X && x0 < shown.X+shown.Width && y1 > shown.Y && y0 < shown.Y+shown.Height
}

// rotateAbout returns the transform that turns the page counter-clockwise
// by deg degrees about (cx, cy), in y-down coordinates.
func rotateAbout(deg, cx, cy float64) typeset.Matrix {
	a := deg * math.Pi / 180
	c, s := detmath.Cos(a), detmath.Sin(a)
	return typeset.Matrix{A: c, B: -s, C: s, D: c, E: cx - float64(cx*c) - float64(cy*s), F: cy + float64(cx*s) - float64(cy*c)}
}

// renderer holds one [Render] call's state.
type renderer struct {
	ctx   context.Context
	fonts *text.Fonts
	c     *Chart
	// page is the chart's rectangle.
	page typeset.Rect
	// officeRect is the rectangle Office's layout leaves the plot area and
	// its axis labels, once the title and the legend take theirs
	// (officePlot); zero when Office's layout does not place the chart.
	officeRect typeset.Rect
	out        []typeset.Fragment
	// laidOut keeps [renderer.officeLayout]'s answer: 0 before it is
	// asked, 1 for false, 2 for true.
	laidOut int8
	// drawn charges what out holds to the conversion's budget ([renderer.emit]).
	drawn *drawCharge
	// fixed is the plot area's rectangle without its axis labels when the
	// file fixes it, nil when the layout finds it.
	fixed *typeset.Rect
	// autoPlot is the plot area's rectangle with its axis labels as the
	// layout finds it, before a rectangle the file states replaces it.
	autoPlot typeset.Rect
	// faceLines lays text out in Office's lines (faceLineHeight) outside
	// Office's layout, while placeLabels lays out labels PowerPoint keeps
	// its automatic layout's room for (powerPointPlacedLabels).
	faceLines bool
	// labelLines lays the axis labels of a presentation's chart out in
	// PowerPoint's label lines (powerPointLabelLine) while placeLabels
	// lays them out.
	labelLines bool
	// points indexes each series' point overrides by point index.
	points map[*Series]map[int]*Point
	// shown, when not nil, is the part of the page that shows
	// ([RenderPart]).
	shown *typeset.Rect
	// levels are the bounds of the bands of the chart's surface group,
	// once found ([renderer.surfaceLevels]); surfaceY is the value
	// dimension the plot drew the surface against.
	levels   []float64
	surfaceY *dim
	// twin marks a dry run of a contour in Office's 3-D view
	// (officeContourView), which counts its own value axis.
	twin bool
}
