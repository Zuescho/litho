package sheet

import (
	"cmp"
	"fmt"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The square a note's annotation covers at the top corner of its cell,
// in page points: noteMarkSide wide and tall, its left edge
// noteMarkInset left of the cell's right edge, its top on the cell's
// top. It is where Calc draws the mark of a cell that holds a note, and
// a reader shows the annotation's icon there.
//
// # Corpus evidence
//
//   - probe, ods: Calc exports the note of A1, of a 2 cm column under a
//     2 cm margin, with exportNotes as a Text annotation whose rectangle
//     runs from 3.175 points left of the column's right edge to 0.028
//     right of it, and from the row's top 3.203 points down; B40, C3, E5
//     and J1, on the pages their cells print on, alike. The annotation
//     names the cell, where litho names the note's author, and carries no
//     date.
const (
	noteMarkSide  = 3.203
	noteMarkInset = 3.175
)

// commented returns the indexes in the sheet's notes of those that carry
// a comment, by row then column, made once a sheet.
func (sp *sheetPlan) commented() []int {
	if sp.commentIdx != nil {
		return sp.commentIdx
	}
	notes := sp.g.sh.Notes
	idx := make([]int, 0, len(notes))
	for i := range notes {
		if notes[i].Comment != nil {
			idx = append(idx, i)
		}
	}
	slices.SortStableFunc(idx, func(a, b int) int {
		return cmp.Or(cmp.Compare(notes[a].Row, notes[b].Row), cmp.Compare(notes[a].Column, notes[b].Column))
	})
	sp.commentIdx = idx
	return idx
}

// commentMarks returns the comment marks of the notes whose cells the
// page prints in its own bands, rg, in the coordinates of the page's
// cells: each a point at the cell's top corner, its right one, or its
// left one in a sheet whose columns run from the right. A repeated row or
// column places none, so each note is written once, on the page that
// prints its cell. At most [typeset.MaxCommentMarksPerPage] a page, with
// a warning past them.
func (b *pageBuilder) commentMarks(rg *region) []typeset.CommentMark {
	g := b.g
	idx := b.p.sp.commented()
	if len(idx) == 0 {
		return nil
	}
	notes := g.sh.Notes
	first := sort.Search(len(idx), func(i int) bool { return notes[idx[i]].Row >= rg.rows.first })
	var out []typeset.CommentMark
	for _, i := range idx[first:] {
		n := &notes[i]
		if n.Row > rg.rows.last {
			break
		}
		if n.Column < rg.cols.first || n.Column > rg.cols.last || g.rowHidden(n.Row) || g.colHidden(n.Column) {
			continue
		}
		if len(out) >= typeset.MaxCommentMarksPerPage {
			b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a page of sheet %s holds more than %d notes; the annotations of the rest are left out", quote(g.sh.Name), typeset.MaxCommentMarksPerPage))
			break
		}
		last := n.Column
		if m, ok := g.merges[[2]int{n.Row, n.Column}]; ok {
			last = m.LastColumn
		}
		x := rg.left(g, n.Column, last)
		if !rg.rtl {
			x += g.spanW(n.Column, last)
		}
		out = append(out, typeset.CommentMark{
			Comment: n.Comment,
			At:      typeset.Rect{X: x, Y: rg.y(g, n.Row)},
			Parent:  &typeset.StructElem{Role: "Annot"},
		})
	}
	return out
}

// placeMarks returns the marks of the page's cells, in the coordinates of
// the cells, on the page: the corner a mark names scaled by zoom z and
// moved by (ox, oy), the square of the mark unscaled from there, as the
// annotation's icon keeps its size whatever the print scale.
func placeMarks(marks []typeset.CommentMark, z, ox, oy float64, rtl bool) []typeset.CommentMark {
	for i := range marks {
		r := &marks[i].At
		x := float64(r.X*z) + ox
		if !rtl {
			x -= noteMarkInset
		}
		*r = typeset.Rect{X: x, Y: float64(r.Y*z) + oy, Width: noteMarkSide, Height: noteMarkSide}
	}
	return marks
}
