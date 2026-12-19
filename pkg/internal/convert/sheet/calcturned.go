package sheet

import (
	"math"
	"strings"

	"github.com/go-text/typesetting/segmenter"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// Calc wraps turned cell text (ODF 1.3 Part 3, 20.351 style:rotation-angle
// with 20.230 fo:wrap-option wrap) at a length it finds in at most
// calcTurnPasses passes. The room is the cell's height less its top and
// bottom padding; the first length is the room over the sine of the
// angle. Each pass sets the text at the length and shortens it to the
// room, less calcTurnShorten of the lines' height times the cosine, over
// the sine; a pass that does not shorten it ends the search, and one that
// leaves no length sets the text at half the room over the sine.
//
// # Corpus evidence
//
//   - probe, ods: 112 cells of one word of 100 to 800 "i" in Liberation
//     Sans 10 (Calc breaks a word that does not fit), turned 10, 20, 30,
//     45, 60, 75 and 85 degrees, in rows of 10, 20, 30 and 50 mm, printed
//     by the pinned image: the rule sets 110 of them as Calc does, the
//     other two one character apart. Calc's line height is 11.19 points
//     at 10 points. A 30 mm row at 30 degrees keeps 69 characters a line
//     in two lines, 67 in three, 55 in eight; a 10 mm row at 30 degrees
//     sets 11 a line however long the text, the half room.
//   - probe, ods: 150 words "i" at the same angles and rows and in columns
//     of 15, 30 and 80 mm: the length does not depend on the column; 20
//     point text and padding of 0 and 3 mm follow the same rule.
//   - libreoffice/ods: sc/tdf161483_CellTextRotation, four cells turned
//     32.67 degrees in a 30 mm row, two lines each where one line was set.
const (
	calcTurnPasses  = 5
	calcTurnShorten = 0.283
)

// calcTurned returns the node that draws the turned text d of u as Calc
// sets it, and the horizontal span of the cell it belongs to.
//
// Wrapped text breaks at the length [pageBuilder.calcTurnLines] finds; unwrapped text
// breaks at its line breaks alone. The lines stand one under the other in
// a block as long as the longest line and as tall as the lines. A quarter
// turn takes the room as the block's length, so that the vertical
// alignment sets each line along the room, past it when the line is
// longer, and the horizontal alignment places the block across the cell.
// At other angles the vertical alignment places the block's upright
// bounding box against the cell's padded bottom, padded top or middle,
// the lines set from the block's start; a wrapped block stands against
// the padded left edge whatever the horizontal alignment, an unwrapped
// one where its alignment says, centred under the general alignment. The
// text is cut at the row's top less its padding, at the row's top for an
// unwrapped quarter turn, and at its bottom, and runs over the cells
// beside it.
//
// # Corpus evidence
//
//   - probe, ods: 30, 60 and 330 degrees, start, centre and end, top,
//     middle, bottom and automatic, in a 30 by 30 mm cell and a 120 mm
//     wide one, and a merged cell two columns by two rows: the block's
//     box 1.05 points inside the left edge at every horizontal alignment,
//     0.99 above the bottom under bottom and automatic, 0.99 below the top
//     under top, centred under middle; lines start on the block's left
//     side. Calc clips the text to the row's band from its bottom to its
//     top less the padding (0.99, 0.06 and 8.45 points under padding of
//     0.35, 0 and 3 mm), over the printed columns.
//   - probe, ods: 90 and 270 degrees: the block 1.06 points inside the
//     left edge under start, centred under centre, 1.03 inside the right
//     edge under end; each line starts 0.99 above the bottom under bottom
//     (90) or top (270) and ends 0.93 below the top under top (90) or 0.9
//     above the bottom under bottom (270); the first line on the left at
//     90 degrees and on the right at 270.
//   - probe, ods: unwrapped text of 206 points and of 24 points turned 15,
//     30, 45, 60, 75, 285, 300, 330 and 345 degrees in 30 by 30 mm cells
//     and 80 by 15 mm cells, under start, centre, end and the general
//     alignment, top, middle and bottom: the box 1.05 points inside the
//     left edge under start, 1.0 inside the right edge under end, centred
//     on the cell under centre and under the general alignment, texts and
//     numbers alike; vertically as the wrapped block.
//   - probe, ods: the same texts turned 90 and 270 degrees: placed as the
//     wrapped quarter turn, a text longer than the room starting 0.99
//     above the bottom under bottom and ending 1.0 below the top under top
//     at 90 degrees, past the room's other end; the general alignment
//     sets text at the start and numbers at the end; the text is cut at
//     the row's band whole.
//   - libreoffice/ods: sc/tdf161483_CellTextRotation, the first line's box
//     1.07 points inside the cell, its last 0.97 above the row's bottom,
//     the text cut at the row's top less 0.99 points.
//   - libreoffice/ods: sc/tdf130556, header cells of two lines turned 90
//     degrees, centred and middle: each line centred along the row's
//     height on its own, the pair centred across the cell.
func (b *pageBuilder) calcTurned(rg *region, u *unit, d *display, f font) (*layout.Node, float64, float64) {
	st := u.st
	pad := d.padding
	rot := min(max(st.Align.Rotation, -90), 90)
	quarter := math.Abs(rot) == 90
	turn := rot * math.Pi / 180
	ux, uy := detmath.Cos(turn), detmath.Sin(turn)
	if quarter {
		turn = math.Copysign(math.Pi/2, rot)
		ux, uy = 0, math.Copysign(1, rot)
	}
	room := u.h - pad[css.Top] - pad[css.Bottom]
	lineH := b.m.lineHeight(f)
	var lines []turnedLine
	if d.wrap {
		lines = b.calcTurnLines(d, f, room, math.Abs(uy), math.Abs(ux), lineH)
	} else {
		lines = b.turnedLines(d, f, 0)
	}
	if len(lines) == 0 {
		return nil, 0, 0
	}
	longest := 0.0
	for _, l := range lines {
		longest = max(longest, l.w)
	}
	length := longest
	switch {
	case quarter && d.wrap:
		length = max(room, longest)
	case quarter:
		// An unwrapped line longer than the room runs past its far end.
		length = room
	}
	// Each line's place along the block: Calc starts every line at the
	// block's start, but a quarter turn sets it along the room as the
	// vertical alignment says, the bottom being the start at 90 degrees
	// and the end at 270.
	along := func(w float64) float64 {
		if !quarter {
			return 0
		}
		free := length - w
		switch st.Align.Vertical {
		case VMiddle:
			return free / 2
		case VTop, VJustify, VDistributed:
			if rot > 0 {
				return free
			}
			return 0
		case VBottom:
		}
		if rot > 0 {
			return 0
		}
		return free
	}
	// The block in coordinates from the cell's bottom-left corner, y up:
	// the first line's baseline starts at the origin, the lines run along
	// (ux, uy) and stand lineH apart along (uy, -ux).
	asc := lineH - b.m.descent(f)
	n := float64(len(lines))
	nx, ny := uy, -ux
	// at is the point a distance along the lines and down across them
	// from the first baseline's start.
	at := func(along, down float64) (float64, float64) {
		return float64(along*ux) + float64(down*nx), float64(along*uy) + float64(down*ny)
	}
	top, foot := -asc, float64(n*lineH)-asc
	var corners [4][2]float64
	corners[0][0], corners[0][1] = at(0, top)
	corners[1][0], corners[1][1] = at(length, top)
	corners[2][0], corners[2][1] = at(0, foot)
	corners[3][0], corners[3][1] = at(length, foot)
	minX, maxX, minY, maxY := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, c := range corners {
		minX, maxX = min(minX, c[0]), max(maxX, c[0])
		minY, maxY = min(minY, c[1]), max(maxY, c[1])
	}
	dx := pad[css.Left] - minX
	h := st.Align.Horizontal
	if !d.wrap {
		h = d.hAlign
		if !quarter && st.Align.Horizontal == HGeneral {
			h = HCenter
		}
	}
	if quarter || !d.wrap {
		switch h {
		case HCenter, HCenterContinuous:
			dx = (u.w - maxX - minX) / 2
		case HRight:
			dx = u.w - pad[css.Right] - maxX
		case HGeneral, HLeft, HJustify, HDistributed, HFill:
		}
	}
	dy := pad[css.Bottom] - minY
	switch st.Align.Vertical {
	case VTop, VJustify, VDistributed:
		if !quarter {
			dy = u.h - pad[css.Top] - maxY
		}
	case VMiddle:
		if !quarter {
			dy = (u.h - maxY - minY) / 2
		}
	case VBottom:
	}

	// The clip: the row's band below its top padding, across the region.
	clipTop := min(max(pad[css.Top], 0), u.h)
	if quarter && !d.wrap {
		clipTop = 0
	}
	clip := b.style()
	clip.Position = css.Absolute
	clip.Left = css.Pts(0)
	clip.Top = css.Pts(clipTop)
	clip.Width = css.Pts(max(rg.w, 0.01))
	clip.Height = css.Pts(max(u.h-clipTop, 0.01))
	clip.Overflow = css.OverflowHidden
	n0 := &layout.Node{Kind: layout.Element, Style: clip, Role: "TD"}
	for i, l := range lines {
		// The box's top-left corner lies the ascent above the baseline's
		// start, square to the line.
		px, py := at(along(l.w), float64(float64(i)*lineH)-asc)
		tlx, tly := dx+px, dy+py
		ld := *d
		ld.text, ld.runs, ld.wrap = l.text, l.runs, false
		para := b.paragraph(&ld, f, lineH, css.AlignLeft, paraTurn{rotated: true, rtl: b.cellRTL(st, rg)})
		inner := b.style()
		inner.Position = css.Absolute
		inner.Display = css.Block
		inner.Left = css.Pts(u.x + tlx - rg.x0)
		inner.Top = css.Pts(u.h - tly - clipTop)
		// The layout sets the box before it turns it: a box that runs
		// past the page's bottom would move to a page of its own.
		b.textBottom = max(b.textBottom, u.y+u.h-tly+lineH)
		inner.Width = css.Pts(l.w + slack)
		inner.Height = css.Pts(lineH)
		inner.TransformOrigin = [2]css.Dimension{{Kind: css.Percent}, {Kind: css.Percent}}
		inner.Transform = []css.TransformFunc{{Kind: css.TransformRotate, V: [6]float64{-turn}}}
		if href := b.linkHref(u.cell.Href); href != "" {
			para.Href = href
			para.Role = "Link"
		}
		n0.Children = append(n0.Children, &layout.Node{Kind: layout.Element, Style: inner, Children: []*layout.Node{para}})
	}
	return n0, u.x, u.x + u.w
}

// calcTurnLines breaks d's text into the lines of a wrapped turned cell
// at the length Calc finds for a room of the given height, sin and cos
// the absolute sine and cosine of the angle (see calcTurnPasses).
func (b *pageBuilder) calcTurnLines(d *display, f font, room, sin, cos, lineH float64) []turnedLine {
	if !numeric.PositiveFinite(room) || !numeric.PositiveFinite(sin) {
		return b.turnedLines(d, f, 0)
	}
	length := room / sin
	lines := b.calcTurnBreak(d, f, length)
	for range calcTurnPasses {
		next := (room - float64(calcTurnShorten*float64(len(lines))*lineH*cos)) / sin
		if next >= length {
			break
		}
		if next <= 0 {
			lines = b.calcTurnBreak(d, f, room/2/sin)
			break
		}
		length = next
		lines = b.calcTurnBreak(d, f, length)
	}
	return lines
}

// calcTurnBreak breaks d's text into the lines of a wrapped turned cell
// length points long as Calc's edit engine breaks them: at its line
// breaks; before a piece between two line break opportunities (UAX #14)
// that would end past the length; and inside a piece longer than a line,
// after the last grapheme that fits, one at least, the piece's rest
// starting the next line. The spaces that end a line do not count.
//
// # Corpus evidence
//
//   - probe, ods: words of 26 to 45 letters in rows of 10 and 20 mm turned
//     30, 60, 90, 270 and 330 degrees, alone, after "ab cd " and between
//     others: a word that does not fit beside the line's start begins the
//     next line, and one longer than a line breaks after its last fitting
//     letter, its rest beginning a line the next words may join ("s ef");
//     "well-known-long-" breaks after its hyphens.
func (b *pageBuilder) calcTurnBreak(d *display, f font, length float64) []turnedLine {
	var out []turnedLine
	add := func(from, to int) {
		if len(out) >= maxTurnedLines {
			return
		}
		l := turnedLine{text: d.text[from:to], w: b.turnedWidth(d, f, from, to)}
		if len(d.runs) > 0 {
			l.runs = sliceRuns(d.runs, from, to)
		}
		out = append(out, l)
	}
	fits := func(from, to int) bool { return b.turnedWidth(d, f, from, to) <= length }
	var seg segmenter.Segmenter
	from := 0
	for len(out) < maxTurnedLines {
		stop := len(d.text)
		if i := strings.IndexByte(d.text[from:], '\n'); i >= 0 {
			stop = from + i
		}
		if seg.InitWithString(d.text[from:stop]) != nil {
			// Not UTF-8: the text breaks at its spaces alone.
			return b.turnedLines(d, f, length)
		}
		start := from
		for it := seg.LineIterator(); it.Next() && len(out) < maxTurnedLines; {
			ln := it.Line()
			pFrom := from + ln.OffsetInBytes
			pTo := pFrom + ln.LengthInBytes
			if pFrom > start && !fits(start, pTo) {
				add(start, pFrom)
				start = pFrom
			}
			for len(out) < maxTurnedLines && !fits(start, pTo) {
				cut := b.calcTurnCut(d, f, start, pTo, length)
				if cut >= pTo {
					break
				}
				add(start, cut)
				start = cut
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

// calcTurnCut returns where a line starting at the byte from of d's text
// ends inside a piece that runs to the byte to and does not fit length:
// after the last grapheme that fits, one at least.
func (b *pageBuilder) calcTurnCut(d *display, f font, from, to int, length float64) int {
	var seg segmenter.Segmenter
	if seg.InitWithString(d.text[from:to]) != nil {
		return to
	}
	// The grapheme ends, then a binary search for the last that fits: the
	// width grows with each grapheme.
	var ends []int
	for it := seg.GraphemeIterator(); it.Next(); {
		g := it.Grapheme()
		ends = append(ends, from+g.OffsetInBytes+g.LengthInBytes)
	}
	if len(ends) == 0 {
		return to
	}
	lo, hi := 0, len(ends)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if b.turnedWidth(d, f, from, ends[mid]) <= length {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return ends[lo]
}
