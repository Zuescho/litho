package sheet

import (
	"math"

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

// calcTurned returns the node that draws the wrapped turned text d of u as
// Calc sets it, and the horizontal span of the cell it belongs to.
//
// The lines, broken at the length calcTurnLength finds, stand one under
// the other in a block as long as the longest line and as tall as the
// lines; Calc places the block's upright bounding box against the cell's
// padded left edge whatever the horizontal alignment, and against its
// padded bottom, padded top or middle as the vertical alignment says,
// the lines set from the block's start. A quarter turn takes the room as
// the block's length: the horizontal alignment places the block across
// the cell, and the vertical alignment sets each line along the room. The
// text is cut at the row's top less its padding and at its bottom, and
// runs over the cells beside it.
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
//   - libreoffice/ods: sc/tdf161483_CellTextRotation, the first line's box
//     1.07 points inside the cell, its last 0.97 above the row's bottom,
//     the text cut at the row's top less 0.99 points.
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
	lines := b.calcTurnLines(d, f, room, math.Abs(uy), math.Abs(ux), lineH)
	if len(lines) == 0 {
		return nil, 0, 0
	}
	longest := 0.0
	for _, l := range lines {
		longest = max(longest, l.w)
	}
	length := longest
	if quarter {
		length = max(room, longest)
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
	if quarter {
		switch st.Align.Horizontal {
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
		if u.cell.Href != "" {
			para.Href = cellHref(u.cell.Href)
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
	lines := b.turnedLines(d, f, length)
	for range calcTurnPasses {
		next := (room - float64(calcTurnShorten*float64(len(lines))*lineH*cos)) / sin
		if next >= length {
			break
		}
		if next <= 0 {
			lines = b.turnedLines(d, f, room/2/sin)
			break
		}
		length = next
		lines = b.turnedLines(d, f, length)
	}
	return lines
}
