package sheet

import (
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Excel sets turned text (ECMA-376 Part 1, 18.8.1 textRotation) in a line
// box that reaches excelTurnAscent font sizes from the baseline towards
// the glyphs' tops and excelTurnDescent towards their feet, insets
// included; a side the box faces keeps excelTurnSide points more, times
// the sine of the angle, measured along the cell's bottom edge. A line
// starts excelTurnStart points above the cell's bottom and its box ends
// excelTurnEnd points below the cell's top; a quarter turn, whose line
// meets the edges square, keeps excelQuarterStart and excelQuarterEnd.
// excelTurnInset is the inset of a turned text that is not sheared.
//
// # Corpus evidence
//
//   - probe, xlsx: x10-rotation-wrap, Calibri 11 at every angle in rows
//     of 58.08 points: the baseline of left-aligned text 13.15 points
//     from the cell's left side, measured square to it, at 15, 30, 45, 60
//     and 90 degrees; right-aligned text 2.50, 3.19, 3.90, 4.35 and 4.92
//     from the right side; bottom-aligned lines starting 1.62 to 1.74
//     points above the row's bottom border line, 0.66 at 90 degrees; the
//     box of the longest top-aligned line ending 0.48 to 0.55 points below
//     the row's top border line, its end 2.35 below it at 90 degrees.
//     Excel fills the sheared cells 0.42 points below the border lines.
//     Wrapped lines break at 30, 45 and 60 degrees where a line of 101,
//     74.7 and 74.7 points would not fit and keep lines of 71.8, 51 and
//     51 points; litho/xlsx text_rotation breaks a line of 133 points at
//     45 degrees in a row of 106.46: the room, the length a line leaves
//     between the row's top and its start set twice the start's inset up,
//     is 131.8 there and 88.4, 63.5 and 54.9 in the probe.
//   - libreoffice/xlsx: sc/tdf120168.xlsx, Calibri 11 at 45 and 135
//     degrees in cells without a border: the box of the line 1.16 and
//     1.06 points inside the cell's left and right edges, the line
//     starting 1.74 points above the row's bottom.
const (
	excelTurnAscent   = 1.1955
	excelTurnDescent  = 0.15
	excelTurnSide     = 3.27
	excelTurnStart    = 1.7
	excelTurnEnd      = 0.52
	excelQuarterStart = 0.66
	excelQuarterEnd   = 2.35
	excelTurnInset    = 1.1
)

// maxTurnedLines caps the lines a turned cell sets. Anti-DoS guard, not
// spec-mandated: a turned cell shows a few lines, and a cell's text is
// already capped at maxCellText characters.
const maxTurnedLines = 256

// turnedLine is one line of a turned cell's text: its characters and runs
// and its width without its ending spaces.
type turnedLine struct {
	text string
	runs []Run
	w    float64
}

// sheared reports a cell Excel draws as a parallelogram along its turned
// text: one whose text turns by other than a quarter turn and that has a
// border. Its sides run along the text, its bottom edge is the cell's and
// its top edge moves h/tan(angle) along the row.
//
// # Corpus evidence
//
//   - probe, xlsx: x10-rotation-wrap fills and borders its cells, at 15,
//     30, 45, 60, 105 and 135 degrees, as parallelograms whose top edge
//     moves 58.08/tan(angle) points along the row; at 90 and 180 degrees
//     as rectangles.
//   - litho/xlsx: text_rotation, bordered cells, sets its text as x10
//     does; libreoffice/xlsx sc/tdf120168.xlsx, no border, sets its text
//     inside the cell's rectangle.
func (b *pageBuilder) sheared(st *Style) bool {
	if !b.doc.ExcelRules || st.Align.Stacked {
		return false
	}
	a := math.Abs(st.Align.Rotation)
	if a == 0 || a >= 90 {
		return false
	}
	for _, s := range st.Border {
		if s.Line != LineNone {
			return true
		}
	}
	return false
}

// shear returns how far the top edge of u's sheared cell moves right of
// its bottom edge, negative for text that turns clockwise; 0 for a cell
// that is not sheared.
func (b *pageBuilder) shear(u *unit) float64 {
	if !b.sheared(u.st) {
		return 0
	}
	a := u.st.Align.Rotation * math.Pi / 180
	return float64(u.h * detmath.Cos(a) / detmath.Sin(a))
}

// parallelogramOps returns the path of the cell u sheared by s.
func parallelogramOps(u *unit, s float64) []typeset.PathOp {
	bottom, top := u.y+u.h, u.y
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: u.x, Y: bottom}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: u.x + u.w, Y: bottom}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: u.x + u.w + s, Y: top}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: u.x + s, Y: top}}},
		{Kind: typeset.ClosePath},
	}
}

// shearedBorders records the borders of u's sheared cell: its top edge
// moved by s, its left and right borders along the text.
func (b *pageBuilder) shearedBorders(bs *borders, u *unit, s float64) {
	st := u.st
	top, bottom := u.y, u.y+u.h
	bs.add(edgeKey{at: u.r, along: u.c}, st.Border[css.Top], u.x+s, top, u.x+u.w+s, top)
	bs.add(edgeKey{at: b.nextRow(u.lastR), along: u.c}, st.Border[css.Bottom], u.x, bottom, u.x+u.w, bottom)
	bs.add(edgeKey{vertical: true, at: u.c, along: u.r}, st.Border[css.Left], u.x, bottom, u.x+s, top)
	bs.add(edgeKey{vertical: true, at: b.nextCol(u.lastC), along: u.r}, st.Border[css.Right], u.x+u.w, bottom, u.x+u.w+s, top)
}

// excelTurned returns the node that draws the turned text d of u as Excel
// sets it, and the horizontal span of its clip in region coordinates.
//
// The text is laid out for an angle a between 0 and 90 degrees, counter-
// clockwise; a clockwise text is that layout mirrored, its lines read
// from the other end. In a sheared cell the lines run along the cell's
// sides: the horizontal alignment places them across the sides and
// aligns them along their length, the vertical alignment moves the block
// along the sides, its longest line deciding, and every line starts on
// one row of the sheared grid. A quarter turn aligns its lines along
// their length by the vertical alignment instead, General setting them
// against the glyphs' feet. A cell that is not sheared sets its lines as
// a sheared one does and moves the block between its left and right
// edges. Text that wraps breaks at the length the row leaves its longest
// line; text longer than the row starts at the bottom and is cut at the
// row's top. Wrapped text is clipped to the cell across the row too, and
// a wrapped line the clip hides whole is not written; text that does not
// wrap runs past the cell's sides.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf119292.xlsx, two bordered cells of wrapped
//     Calibri 11 turned 90 and 270 degrees in a row of 44.25 points, too
//     short for their four lines: Excel prints the first two lines whole,
//     the third cut at the cell's side (its box 84.38 to 95.42 points,
//     the cell's side at 87.8) and no word of the fourth, "degrees", whose
//     box lies past the side.
func (b *pageBuilder) excelTurned(rg *region, u *unit, d *display, f font) (*layout.Node, float64, float64) {
	st := u.st
	rot := min(max(st.Align.Rotation, -90), 90)
	mirror := rot < 0
	alpha := math.Abs(rot) * math.Pi / 180
	sa, ca := detmath.Sin(alpha), detmath.Cos(alpha)
	quarter := math.Abs(rot) == 90
	if quarter {
		sa, ca = 1, 0
	}
	shear := b.sheared(st)
	ascent := float64(f.size * excelTurnAscent)
	descent := float64(f.size*excelTurnDescent) + float64(excelTurnSide*sa)
	start, end := excelTurnStart, excelTurnEnd
	if quarter {
		start, end = excelQuarterStart, excelQuarterEnd
	}
	pitch := b.excelLine(f)
	w, h := u.w, u.h

	room := 0.0
	if d.wrap {
		// A wrapped line breaks where it would not fit between the
		// row's top and its start set twice the start's inset up.
		room = (h - 2*start - end - float64(ascent*ca)) / sa
	}
	lines := b.turnedLines(d, f, room)
	if len(lines) == 0 {
		return nil, 0, 0
	}
	longest := 0.0
	for _, l := range lines {
		longest = max(longest, l.w)
	}

	// The alignments, in the counter-clockwise layout: a mirrored cell
	// swaps left and right.
	h0 := st.Align.Horizontal
	switch h0 {
	case HGeneral:
		h0 = HLeft
		if quarter {
			h0 = HRight
		}
		if mirror {
			h0 = HRight
			if quarter {
				h0 = HLeft
			}
		}
	case HJustify, HDistributed, HFill:
		h0 = HLeft
	case HCenterContinuous:
		h0 = HCenter
	case HLeft, HCenter, HRight:
	}
	if mirror {
		switch h0 {
		case HLeft:
			h0 = HRight
		case HRight:
			h0 = HLeft
		case HGeneral, HCenter, HFill, HJustify, HCenterContinuous, HDistributed:
		}
	}
	// The mirrored layout reads its lines from the other end: a line
	// that ends at the bottom starts there in the layout, so the vertical
	// alignment holds as it is.
	v := st.Align.Vertical

	// Across the sides: the distance of each baseline from the left side,
	// measured square to it.
	n := float64(len(lines))
	across := float64(w * sa)
	first := ascent
	switch h0 {
	case HRight:
		first = across - descent - float64((n-1)*pitch)
	case HCenter:
		first = (ascent + across - descent - float64((n-1)*pitch)) / 2
	case HGeneral, HLeft, HFill, HJustify, HCenterContinuous, HDistributed:
	}

	// Along the sides: where the lines start, and each line's offset from
	// there.
	bottom := start
	top := h - end - float64(longest*sa) - float64(ascent*ca)
	if quarter {
		top = h - end - longest
	}
	top = max(top, bottom)
	base := bottom
	switch v {
	case VTop, VJustify, VDistributed:
		base = top
	case VMiddle:
		base = (top + bottom) / 2
	case VBottom:
	}
	lineAlign := h0
	if quarter {
		switch v {
		case VTop, VJustify, VDistributed:
			lineAlign = HRight
		case VMiddle:
			lineAlign = HCenter
		case VBottom:
			lineAlign = HLeft
		}
	}
	// lo and hi are a line's box across the row, in the cell's
	// coordinates.
	type placed struct{ x, y, l, lo, hi float64 }
	at := make([]placed, len(lines))
	minX, maxX := math.Inf(1), math.Inf(-1)
	for i, l := range lines {
		off := 0.0
		switch lineAlign {
		case HRight:
			off = longest - l.w
		case HCenter:
			off = (longest - l.w) / 2
		case HGeneral, HLeft, HFill, HJustify, HCenterContinuous, HDistributed:
		}
		q := first + float64(float64(i)*pitch)
		x := (q + float64(ca*base)) / sa
		at[i] = placed{x: x + float64(off*ca), y: base + float64(off*sa), l: l.w}
		// The line's box: its ends, raised to the glyphs' tops and lowered
		// to their feet.
		at[i].lo, at[i].hi = math.Inf(1), math.Inf(-1)
		for _, t := range []float64{0, l.w} {
			px := at[i].x + float64(t*ca)
			at[i].lo = min(at[i].lo, px-float64(ascent*sa))
			at[i].hi = max(at[i].hi, px+float64(descent*sa))
		}
		minX, maxX = min(minX, at[i].lo), max(maxX, at[i].hi)
	}
	if !shear && !quarter {
		// An unsheared cell moves the block between its edges.
		dx := 0.0
		switch h0 {
		case HRight:
			dx = w - excelTurnInset - maxX
		case HCenter:
			dx = (w - maxX - minX) / 2
		case HGeneral, HLeft, HFill, HJustify, HCenterContinuous, HDistributed:
			dx = excelTurnInset - minX
		}
		for i := range at {
			at[i].x += dx
			at[i].lo, at[i].hi = at[i].lo+dx, at[i].hi+dx
		}
		minX, maxX = minX+dx, maxX+dx
	}
	if mirror {
		minX, maxX = w-maxX, w-minX
		for i := range at {
			at[i].lo, at[i].hi = w-at[i].hi, w-at[i].lo
		}
	}

	// The clip: the row, from the cell or the text's left edge to the
	// cell's or the text's right one; a wrapped text to the cell's own
	// edges.
	cx0 := u.x + min(0, minX)
	cx1 := u.x + max(w, maxX)
	sh := b.shear(u)
	if d.wrap {
		cx0, cx1 = u.x, u.x+w
	}
	if sh != 0 {
		cx0 = min(cx0, u.x+sh)
		cx1 = max(cx1, u.x+w+sh)
	}
	clip := b.clipStyle(clipKey{left: cx0 - rg.x0, width: math.Max(cx1-cx0, 0.01), height: h})
	n0 := &layout.Node{Kind: layout.Element, Style: clip, Role: "TD"}
	lineH := b.m.lineHeight(f)
	asc := lineH - b.m.descent(f)
	for i, l := range lines {
		p := at[i]
		if d.wrap && (u.x+p.hi <= cx0 || u.x+p.lo >= cx1) {
			// Excel writes no wrapped line the clip hides whole.
			continue
		}
		theta := alpha
		ox, oy := p.x, p.y
		if mirror {
			// The mirrored line starts where the layout's ends.
			ox, oy = w-(p.x+float64(p.l*ca)), p.y+float64(p.l*sa)
			theta = -alpha
		}
		if quarter {
			theta = math.Copysign(math.Pi/2, theta)
		}
		// The box's top-left corner lies the ascent above the baseline's
		// start, square to the line.
		tlx := ox - float64(asc*detmath.Sin(theta))
		tly := oy + float64(asc*detmath.Cos(theta))
		ld := *d
		ld.text, ld.runs, ld.wrap = l.text, l.runs, false
		para := b.paragraph(&ld, f, lineH, css.AlignLeft, paraTurn{rotated: true, rtl: b.cellRTL(st, rg)})
		inner := b.style()
		inner.Position = css.Absolute
		inner.Display = css.Block
		inner.Left = css.Pts(u.x + tlx - cx0)
		inner.Top = css.Pts(h - tly)
		// The layout sets the box before it turns it: a box that runs
		// past the page's bottom would move to a page of its own.
		b.textBottom = max(b.textBottom, u.y+h-tly+lineH)
		inner.Width = css.Pts(l.w + slack)
		inner.Height = css.Pts(lineH)
		inner.TransformOrigin = [2]css.Dimension{{Kind: css.Percent}, {Kind: css.Percent}}
		inner.Transform = []css.TransformFunc{{Kind: css.TransformRotate, V: [6]float64{-theta}}}
		if href := b.linkHref(u.cell.Href); href != "" {
			para.Href = href
			para.Role = "Link"
		}
		n0.Children = append(n0.Children, &layout.Node{Kind: layout.Element, Style: inner, Children: []*layout.Node{para}})
	}
	return n0, cx0, cx1
}

// turnedLines breaks d's text into the lines of a turned cell: at its line
// breaks, and where room is positive at the last space before a line
// would grow past room, as Excel wraps; a word longer than room keeps its
// line.
func (b *pageBuilder) turnedLines(d *display, f font, room float64) []turnedLine {
	width := func(from, to int) float64 { return b.turnedWidth(d, f, from, to) }
	var out []turnedLine
	add := func(from, to int) {
		if len(out) >= maxTurnedLines {
			return
		}
		l := turnedLine{text: d.text[from:to], w: width(from, to)}
		if len(d.runs) > 0 {
			l.runs = sliceRuns(d.runs, from, to)
		}
		out = append(out, l)
	}
	from := 0
	for len(out) < maxTurnedLines {
		stop := len(d.text)
		if i := strings.IndexByte(d.text[from:], '\n'); i >= 0 {
			stop = from + i
		}
		start := from
		if numeric.PositiveFinite(room) {
			// Each word that starts after a space may start a line. A
			// line's width grows by each word with the spaces before it,
			// so that every character is measured once.
			lineW, prev := 0.0, start
			for i := from; i < stop; i++ {
				if d.text[i] == ' ' || i == from || d.text[i-1] != ' ' {
					continue
				}
				end := i
				for end < stop && d.text[end] != ' ' {
					end++
				}
				grown := lineW + width(prev, end)
				if i > start && grown > room {
					add(start, i)
					start, grown = i, width(i, end)
				}
				lineW, prev = grown, end
			}
		}
		add(start, stop)
		if stop == len(d.text) {
			break
		}
		from = stop + 1
	}
	return out
}

// turnedWidth returns the width of d's text between the bytes from and to, set
// in f, or in d's runs, without the spaces that end them.
func (b *pageBuilder) turnedWidth(d *display, f font, from, to int) float64 {
	s := strings.TrimRight(d.text[from:to], " ")
	if s == "" {
		return 0
	}
	if len(d.runs) == 0 {
		return b.m.width(f, s)
	}
	runs := sliceRuns(d.runs, from, from+len(s))
	prs := make([]text.ParagraphRun, 0, len(runs))
	for _, r := range runs {
		prs = append(prs, text.ParagraphRun{Text: r.Text, Style: b.runFont(f, r.Font).textStyle(b.m.lang, b.m.fallback)})
	}
	return b.m.runsWidth(prs)
}

// sliceRuns returns the runs that cover the bytes between from and to of the text
// runs spell together.
func sliceRuns(runs []Run, from, to int) []Run {
	var out []Run
	at := 0
	for _, r := range runs {
		s, e := at, at+len(r.Text)
		at = e
		if e <= from || s >= to {
			continue
		}
		out = append(out, Run{Text: r.Text[max(from, s)-s : min(to, e)-s], Font: r.Font})
	}
	return out
}
