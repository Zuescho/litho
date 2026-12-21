package slides

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxTableCells caps the cells of a table drawn. Anti-DoS guard, not
// spec-mandated: a slide's table shows a few hundred cells.
const maxTableCells = 1 << 14

// verticalCellHeight returns the height the vertical text body of a
// cell w wide inside its insets needs, its insets left out: Impress lays
// the lines out as long as the cell is wide, and the cell grows to that
// length when a line wraps, to its longest line otherwise.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf100926.pptx's 213-point columns of vert and
//     vert270 text wrap in Impress "Top to Bottom vertical text" before
//     "text" and grow the 119-point row to 204; sd/tcPr-vert-roundtrip.pptx's
//     148-point line in a 320-point column leaves its 173-point row as it is.
func (b *builder) verticalCellHeight(body *TextBody, w float64) float64 {
	nb := *body
	nb.Wrap = false
	return min(b.naturalWidth(&nb, noFit), w)
}

// table returns the fragments of the table shape s in its box: the
// columns from the box's left edge at their widths, the rows from its top
// at their heights, each row grown to the tallest text of its cells, each
// cell's fill, text and borders (ECMA-376 Part 1, 21.1.3.13 tbl). It hangs
// a Table element from parent, with a TR per row and a TD per cell, a
// merged cell one TD with its spans and nothing for the cells it covers,
// a row the source lists short padded with empty TDs, so every row counts
// the table's columns (ISO 14289-1, 7.2; ISO 32000-1, 14.8.5.7). The
// model carries no header row, so every cell is a TD. Under Impress's
// rules a cell's text turned a quarter turn clockwise (vert) sits at the
// cell's left edge when anchored at its top, at its right edge at its
// bottom; under [Table.VerticalFitsRow] it sits as a turned shape's text
// does, its first line at the right edge.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf100926.pptx prints in Impress its vert
//     cells' text anchored at the top against the cell's left edge, and in
//     PowerPoint its vert and vert270 cells' lines as long as the 119-point
//     row less its insets, the first line at the right and left edge, the
//     row not grown.
func (b *builder) table(s *Shape, parent *typeset.StructElem) []typeset.Fragment {
	t := s.Table
	if t == nil || len(t.ColumnWidths) == 0 || len(t.Rows) == 0 {
		return nil
	}
	cols := t.ColumnWidths
	rows := t.Rows
	// Divided rather than multiplied: the product of two lengths a
	// document sets overflows a 32-bit int.
	if len(rows) > maxTableCells/len(cols) {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a table has more than %d cells; the rest are left out", maxTableCells))
		if len(cols) > maxTableCells {
			cols = cols[:maxTableCells]
		}
		rows = rows[:max(maxTableCells/len(cols), 1)]
	}
	side := func(v float64) float64 {
		if !numeric.PositiveFinite(v) {
			return 0
		}
		return min(v, maxCoordinate)
	}
	xs := make([]float64, len(cols)+1)
	xs[0] = s.Box.X
	for i, w := range cols {
		xs[i+1] = xs[i] + side(w)
	}
	hs := make([]float64, len(rows))
	for r, row := range rows {
		hs[r] = side(row.Height)
		// A row grows to the text of its cells that span it alone.
		for c := range min(len(row.Cells), len(cols)) {
			cell := &row.Cells[c]
			if cell.Covered || cell.Text == nil || max(cell.RowSpan, 1) > 1 {
				continue
			}
			w := xs[min(c+max(cell.ColSpan, 1), len(cols))] - xs[c]
			inner := b.insetRect(typeset.Rect{Width: w, Height: max(hs[r], 1)}, cell.Text.Insets)
			tb := side(cell.Text.Insets[css.Top]) + side(cell.Text.Insets[css.Bottom])
			if cell.Text.Vertical.Vertical() {
				if !t.VerticalFitsRow {
					hs[r] = max(hs[r], b.verticalCellHeight(cell.Text, inner.Width)+tb)
				}
				continue
			}
			if lay := b.layoutBody(cell.Text, inner.Width, inner.Height, noFit); lay != nil {
				hs[r] = max(hs[r], lay.height+tb)
				lay.drop()
			}
		}
	}
	ys := make([]float64, len(rows)+1)
	ys[0] = s.Box.Y
	for r := range rows {
		ys[r+1] = ys[r] + hs[r]
	}
	tbl := &typeset.StructElem{Role: "Table"}
	parent.Kids = append(parent.Kids, tbl)
	// spanned holds, for each grid cell a span covers, 1 plus the grid
	// index of the cell whose span it is, 0 for none, so that a row the
	// source lists short still counts every column (ISO 14289-1, 7.2).
	spanned := make([]int, len(rows)*len(cols)) // fits int: rows*cols <= maxTableCells (2^14), cut at lines 64-70
	var fills, texts, borders []typeset.Fragment
	if t.Background != nil {
		whole := typeset.Rect{X: xs[0], Y: ys[0], Width: xs[len(xs)-1] - xs[0], Height: ys[len(ys)-1] - ys[0]}
		fills = b.fill(t.Background, whole, rectOps(whole), shape.FillNorm)
	}
	for r, row := range rows {
		tr := &typeset.StructElem{Role: "TR"}
		tbl.Kids = append(tbl.Kids, tr)
		for c := range min(len(row.Cells), len(cols)) {
			cell := &row.Cells[c]
			if cell.Covered || spanned[r*len(cols)+c] != 0 {
				continue
			}
			c1 := min(c+max(cell.ColSpan, 1), len(cols))
			r1 := min(r+max(cell.RowSpan, 1), len(rows))
			for y := r; y < r1; y++ {
				for x := c; x < c1; x++ {
					spanned[y*len(cols)+x] = r*len(cols) + c + 1
				}
			}
			td := &typeset.StructElem{Role: "TD"}
			switch {
			case r == 0 && t.HeaderRow:
				td.Role, td.Scope = "TH", typeset.ScopeColumn
			case c == 0 && t.HeaderColumn:
				td.Role, td.Scope = "TH", typeset.ScopeRow
			}
			if c1-c > 1 {
				td.ColSpan = c1 - c
			}
			if r1-r > 1 {
				td.RowSpan = r1 - r
			}
			tr.Kids = append(tr.Kids, td)
			rc := typeset.Rect{X: xs[c], Y: ys[r], Width: xs[c1] - xs[c], Height: ys[r1] - ys[r]}
			fills = append(fills, b.fill(&cell.Fill, rc, rectOps(rc), shape.FillNorm)...)
			if cell.Text != nil && len(cell.Text.Paragraphs) > 0 {
				body := cell.Text
				if body.Vertical == css.SidewaysRL && !t.VerticalFitsRow {
					// Impress puts a vert cell's text at the left edge
					// anchored at its top, at the right edge at its bottom:
					// the two anchors swap.
					vb := *body
					switch body.Anchor {
					case AnchorTop:
						vb.Anchor = AnchorBottom
					case AnchorBottom:
						vb.Anchor = AnchorTop
					case AnchorMiddle:
					}
					body = &vb
				}
				txt := b.shapeText(body, nil, rc)
				texts = append(texts, txt.frags...)
				b.links = append(b.links, txt.links...)
				td.Kids = append(td.Kids, txt.structure...)
			}
			x0, y0, x1, y1 := rc.X, rc.Y, rc.X+rc.Width, rc.Y+rc.Height
			for side, ops := range [4][]typeset.PathOp{
				css.Top: lineOps(x0, y0, x1, y0), css.Right: lineOps(x1, y0, x1, y1),
				css.Bottom: lineOps(x0, y1, x1, y1), css.Left: lineOps(x0, y0, x0, y1),
			} {
				if t.SharedEdgesFromBefore && sharedEdgeBefore(rows, spanned, len(cols), r, c, css.Side(side)) {
					continue
				}
				borders = append(borders, b.stroke(&cell.Borders[side], ops)...)
			}
			// PowerPoint strokes the diagonals after the sides.
			borders = append(borders, b.stroke(&cell.Diagonals[0], lineOps(x0, y0, x1, y1))...)
			borders = append(borders, b.stroke(&cell.Diagonals[1], lineOps(x0, y1, x1, y0))...)
		}
		for c := len(row.Cells); c < len(cols); c++ {
			if spanned[r*len(cols)+c] == 0 {
				tr.Kids = append(tr.Kids, &typeset.StructElem{Role: "TD"})
			}
		}
	}
	out := make([]typeset.Fragment, 0, len(fills)+len(texts)+len(borders))
	out = append(out, fills...)
	out = append(out, texts...)
	return append(out, borders...)
}

// sharedEdgeBefore reports whether the cell at row r and column c leaves
// its border on side to the cell before the edge, under
// [Table.SharedEdgesFromBefore]: side is its left or top, another cell
// lies before it, and either cell states its own border there. The cell
// before is the one whose span covers the grid cell left of or above it,
// as spanned records it: 1 plus its grid index.
//
// # Corpus evidence
//
//   - litho/pptx: table-borders prints each of its ten inner edges as the
//     cell before states it, left of a column edge and above a row edge:
//     a 1-point black right border over the next cell's 6-point red left
//     one, a stated none over the next cell's black left and top ones, a
//     dotted right border over a stated none, and the grid style's black
//     right border of a cell stating none over the next cell's dotted
//     left one.
//   - poi/pptx: slideshow/table-with-theme.pptx prints the top border its
//     style's band1H gives the second row over the first row's insideH of
//     none, neither cell stating its own.
func sharedEdgeBefore(rows []TableRow, spanned []int, ncols, r, c int, side css.Side) bool {
	br, bc, after := r, c, css.Bottom
	switch side {
	case css.Left:
		bc, after = c-1, css.Right
	case css.Top:
		br = r - 1
	case css.Right, css.Bottom:
		return false
	}
	if br < 0 || bc < 0 {
		return false
	}
	if rows[r].Cells[c].Stated[side] {
		return true
	}
	k := spanned[br*ncols+bc] - 1 // fits int: br < len(rows), ncols = len(cols): product <= maxTableCells (2^14)
	if k < 0 {
		return false
	}
	return rows[k/ncols].Cells[k%ncols].Stated[after]
}
