package sheet

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// gridWidth is the width of the grid lines Calc prints, in points, and
// they are black (ScPrintFunc::PrintArea, aGridColor COL_BLACK).
//
// # Corpus evidence
//
//   - probe, ods: a flat ODS sheet printed with its grid by Gotenberg
//     9.0.0 strokes the grid lines at 0.1 point in black, after the cell text,
//     and frames the printed cells.
const gridWidth = 0.1

// hairline is the width a border line thinner than it draws at.
const hairline = 0.05

// edgeKey names one cell edge of a page: horizontal edges by the row
// whose top they are and a column, vertical ones by the column whose left
// they are and a row.
type edgeKey struct {
	vertical  bool
	at, along int
}

// edge is a border line to draw.
type edge struct {
	b          Border
	x1, y1, x2 float64
	y2         float64
}

// stronger reports whether a draws over b on a shared edge, as Calc keeps
// the heavier line: the wider, then the double, then the solid one.
func stronger(a, b Border) bool {
	if a.Line == LineNone {
		return false
	}
	if b.Line == LineNone {
		return true
	}
	if a.Width != b.Width {
		return a.Width > b.Width
	}
	rank := func(l Line) int {
		switch l {
		case LineDouble:
			return 3
		case LineSolid:
			return 2
		case LineDashed, LineDashDot, LineDashDotDot:
			return 1
		case LineDotted, LineNone:
		}
		return 0
	}
	return rank(a.Line) > rank(b.Line)
}

// borders collects the border edges of the units of a region, a shared
// edge drawn once with the stronger line.
type borders struct {
	edges map[edgeKey]edge
	order []edgeKey
}

func newBorders() *borders { return &borders{edges: map[edgeKey]edge{}} }

// add records the border b along an edge.
func (bs *borders) add(k edgeKey, b Border, x1, y1, x2, y2 float64) {
	if b.Line == LineNone {
		return
	}
	cur, ok := bs.edges[k]
	if ok && !stronger(b, cur.b) {
		return
	}
	if !ok {
		bs.order = append(bs.order, k)
	}
	bs.edges[k] = edge{b: b, x1: x1, y1: y1, x2: x2, y2: y2}
}

// unitBorders records the four borders of u, one edge a row or a column
// it spans.
func (b *pageBuilder) unitBorders(bs *borders, rg *region, u *unit) {
	g := b.g
	st := u.st
	if s := b.shear(u); s != 0 && !u.merged {
		b.shearedBorders(bs, u, s)
		return
	}
	for c := u.c; c <= u.lastC; c++ {
		if g.colHidden(c) {
			continue
		}
		x1, x2 := rg.edge(g, c), rg.edge(g, c+1)
		bs.add(edgeKey{at: u.r, along: c}, st.Border[css.Top], x1, u.y, x2, u.y)
		next := b.nextRow(u.lastR)
		bs.add(edgeKey{at: next, along: c}, st.Border[css.Bottom], x1, u.y+u.h, x2, u.y+u.h)
	}
	for r := u.r; r <= u.lastR; r++ {
		if g.rowHidden(r) {
			continue
		}
		y1, y2 := rg.y(g, r), rg.y(g, r+1)
		// The left and right borders sit at the start and end of the
		// columns, swapped when they run from the right.
		x0, x1 := rg.edge(g, u.c), rg.edge(g, u.lastC+1)
		bs.add(edgeKey{vertical: true, at: u.c, along: r}, st.Border[css.Left], x0, y1, x0, y2)
		next := b.nextCol(u.lastC)
		bs.add(edgeKey{vertical: true, at: next, along: r}, st.Border[css.Right], x1, y1, x1, y2)
	}
	if (st.DiagonalUp || st.DiagonalDown) && st.Diagonal.Line != LineNone {
		if st.DiagonalDown {
			b.borderPaths = append(b.borderPaths, linePaths(st.Diagonal, u.x, u.y, u.x+u.w, u.y+u.h, false, b.doc.ExcelRules)...)
		}
		if st.DiagonalUp {
			b.borderPaths = append(b.borderPaths, linePaths(st.Diagonal, u.x, u.y+u.h, u.x+u.w, u.y, false, b.doc.ExcelRules)...)
		}
	}
}

// nextRow returns the first row after r that is not hidden.
func (b *pageBuilder) nextRow(r int) int {
	for i := r + 1; i < maxRows && i <= r+maxOverflowScan; i++ {
		if !b.g.rowHidden(i) {
			return i
		}
	}
	return r + 1
}

// nextCol returns the first column after c that is not hidden.
func (b *pageBuilder) nextCol(c int) int {
	for i := c + 1; i < maxColumns && i <= c+maxOverflowScan; i++ {
		if !b.g.colHidden(i) {
			return i
		}
	}
	return c + 1
}

// paths returns the border lines, in edge order, in Excel's bands when
// excel is set ([excelBandShift]).
func (bs *borders) paths(excel bool) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(bs.order))
	for _, k := range bs.order {
		e := bs.edges[k]
		out = append(out, linePaths(e.b, e.x1, e.y1, e.x2, e.y2, true, excel)...)
	}
	return out
}

// linePaths returns the strokes of a border line from (x1, y1) to (x2,
// y2): one line, or two for a double one, extended by half its width at
// both ends when extend is set so that the lines of a corner meet, as Calc
// draws a cell frame, dashed in multiples of its width; under Excel's
// rules, when excel is set, a straight line moved into Excel's band
// ([excelBandShift]), a solid one filled as a rectangle.
func linePaths(b Border, x1, y1, x2, y2 float64, extend, excel bool) []typeset.Fragment {
	w := b.Width
	if !numeric.Positive(w) {
		w = hairline
	}
	w = min(w, maxBorderWidth)
	dx, dy := x2-x1, y2-y1
	horizontal := dy == 0
	vertical := dx == 0
	if extend && (horizontal || vertical) {
		if horizontal {
			x1, x2 = min(x1, x2)-float64(w/2), max(x1, x2)+float64(w/2)
		} else {
			y1, y2 = min(y1, y2)-float64(w/2), max(y1, y2)+float64(w/2)
		}
	}
	if excel && (horizontal || vertical) {
		d := excelBandShift(w)
		x1, y1, x2, y2 = x1+d, y1+d, x2+d, y2+d
	}
	stroke := func(lw, off float64) typeset.Fragment {
		ox, oy := 0.0, 0.0
		switch {
		case horizontal:
			oy = off
		case vertical:
			ox = off
		}
		s := &typeset.Stroke{Color: colorOf(b.Color), Width: lw, Cap: typeset.ButtCap}
		switch b.Line {
		case LineDashed:
			s.Dash = []float64{3 * lw, lw}
		case LineDotted:
			s.Dash = []float64{lw, lw}
		case LineDashDot:
			s.Dash = []float64{3 * lw, lw, lw, lw}
		case LineDashDotDot:
			s.Dash = []float64{3 * lw, lw, lw, lw, lw, lw}
		case LineSolid, LineDouble, LineNone:
		}
		if b.Color.A == 0 {
			s.Color = typeset.Black
		}
		if excel && s.Dash == nil && (horizontal || vertical) {
			// Excel fills its solid band ([excelBandShift]).
			ax, ay, bx, by := min(x1, x2)+ox, min(y1, y2)+oy, max(x1, x2)+ox, max(y1, y2)+oy
			if horizontal {
				ay, by = ay-float64(lw/2), ay+float64(lw/2)
			} else {
				ax, bx = ax-float64(lw/2), ax+float64(lw/2)
			}
			return &typeset.Path{Ops: rectOps(ax, ay, bx-ax, by-ay), Fill: &typeset.Fill{Color: s.Color}}
		}
		return &typeset.Path{Ops: lineOps(x1+ox, y1+oy, x2+ox, y2+oy), Stroke: s}
	}
	if b.Line == LineDouble {
		gap := b.Gap
		if !numeric.Positive(gap) {
			gap = w / 3
		}
		gap = min(gap, w)
		lw := max((w-gap)/2, hairline)
		off := float64(gap/2) + float64(lw/2)
		return []typeset.Fragment{stroke(lw, -off), stroke(lw, off)}
	}
	return []typeset.Fragment{stroke(w, 0)}
}

// excelBandShift returns how far right and down of a cell's edge Excel
// centres a rule w points wide: it fills a band of whole printer pixels
// that starts 4 pixels past the edge less half the band's pixels, rounded
// down, so that a thin rule of 8 pixels runs from the edge to 8 pixels
// past it, a medium one of 16 from 4 before it to 12 past it, a thick one
// of 24 from 8 before it to 16 past it, a hair of 1 from 4 to 5 past it.
// The band runs along the edge as far past both ends as the line's width
// reaches from its centre, shifted alike, so that the bands of a corner
// meet. A diagonal line keeps its centre.
//
// # Corpus evidence
//
//   - litho/xlsx: borders, a box in each style at 100%: the thin box's top
//     rule fills 68.52 to 69.48 points down the page, its left 180.14 to
//     181.10 across, the cell's edges at 68.52 and 180.12; medium 0.50
//     lower and right of the edge's line, 1.92 wide; thick 0.50, 2.88
//     wide; double 0.50, two bands of 0.96 0.96
//     apart; hair 0.56, 0.12 wide; the horizontal rules run from the
//     vertical band's far side to the far side of the band at their end.
//   - litho/xlsx, libreoffice/xlsx, openxmlsdk/xlsx, poi/xlsx: rules of
//     0.96, 1.92 and 2.88 points in 188, 36 and 23 of the 632 references,
//     each in the same place against its cell's edge (paper-grid-a5-portrait,
//     paper_sizes, merged_cells, 56644, ProductCompetitiveAnalysis).
//   - poi/xlsx: 50846-border_colours prints the rule under the page's last
//     row in the grid line's room past it ([excelGridLine]).
func excelBandShift(w float64) float64 {
	n := math.Round(w / excelPixel)
	return float64((4-math.Floor(n/2))*excelPixel) + float64(w/2)
}

// excelFillStart and excelFillBleed place the fill of a cell under
// Excel's rules: from 4 printer pixels right of and below the cell's
// edges, on the device grid its rules take ([excelBandShift]), to 5 past
// its far edges, a pixel over the next cell's fill.
//
// # Corpus evidence
//
//   - litho/xlsx: cell_styles fills its styled cells from 0.50 points
//     right of and below the cells' edges to 0.67 and 0.62 past their far
//     ones, each fill 0.12 over the next one's top; merged_cells, real_invoice,
//     cf_cell_rules and real_budget from 0.48 to 0.55 to 0.60 to 0.70.
const (
	excelFillStart = 4 * excelPixel
	excelFillBleed = 1 * excelPixel
)

// maxBorderWidth caps a border line's width, in points. Anti-DoS guard,
// not spec-mandated: Calc's thickest line is 9 points.
const maxBorderWidth = 36
