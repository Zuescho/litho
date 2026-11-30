package sheet

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestCommentMarks_AtTheCellsTopRightCorner holds where a note's
// annotation sits: a square of noteMarkSide whose left edge lies
// noteMarkInset left of its cell's right edge and whose top is the cell's,
// on the page that prints the cell, once; a hidden row's note writes
// none, and so does a note without a comment. Each mark belongs to an
// Annot element of the page's structure.
func TestCommentMarks_AtTheCellsTopRightCorner(t *testing.T) {
	sh := notesSheet(NotesNone)
	sh.DefaultColumnWidth, sh.DefaultRowHeight = 50, 20
	sh.Rows = append(sh.Rows, Row{Index: 2, Hidden: true, Cells: []Cell{textCell(0, "hidden", nil)}})
	ada := &typeset.Comment{Author: "Ada", Text: "On B1."}
	sh.Notes[0].Comment = ada
	sh.Notes = append(sh.Notes, Note{Row: 2, Column: 0, Text: "hidden", Comment: &typeset.Comment{Text: "hidden"}})
	out := convert(t, newDoc(sh), office.Options{})
	var marks []typeset.CommentMark
	for _, pg := range out.Pages {
		marks = append(marks, pg.Comments...)
	}
	if len(marks) != 1 {
		t.Fatalf("%d marks, want B1's alone: %+v", len(marks), marks)
	}
	m := marks[0]
	// B1's right edge is two columns of 50 points from the 36-point
	// margin, which Calc truncates to whole hundredths of a millimetre.
	want := typeset.Rect{X: 36 + 100 - noteMarkInset, Y: 36, Width: noteMarkSide, Height: noteMarkSide}
	if m.Comment != ada || math.Abs(m.At.X-want.X) > 0.1 || math.Abs(m.At.Y-want.Y) > 0.1 || m.At.Width != want.Width || m.At.Height != want.Height || m.Lines != nil {
		t.Errorf("mark %+v at %+v, want %+v", m.Comment, m.At, want)
	}
	if m.Parent == nil || m.Parent.Role != "Annot" || !inTree(out.Structure, m.Parent) {
		t.Errorf("mark's element %+v is no Annot of the tree", m.Parent)
	}
}

// TestCommentMarks_CappedPerPage reaches typeset.MaxCommentMarksPerPage:
// a page whose cells hold more notes writes that many annotations, and
// warns of the rest.
func TestCommentMarks_CappedPerPage(t *testing.T) {
	const cols = 64
	sh := &Sheet{Name: "S", DefaultColumnWidth: 4, DefaultRowHeight: 4}
	sh.Page = a4()
	n := typeset.MaxCommentMarksPerPage + 10
	for i := range n {
		sh.Notes = append(sh.Notes, Note{Row: i / cols, Column: i % cols, Text: "n", Comment: &typeset.Comment{Text: "n"}})
	}
	sh.Rows = []Row{{Index: n / cols, Cells: []Cell{textCell(cols-1, "end", nil)}}}
	out := convert(t, newDoc(sh), office.Options{})
	if len(out.Pages) != 1 {
		t.Fatalf("%d pages, want the notes' cells on one", len(out.Pages))
	}
	if got := len(out.Pages[0].Comments); got != typeset.MaxCommentMarksPerPage {
		t.Errorf("%d marks, want the cap %d", got, typeset.MaxCommentMarksPerPage)
	}
	warned := false
	for _, w := range out.Warnings {
		warned = warned || w.Code == warn.LimitReached
	}
	if !warned {
		t.Errorf("no warning of the notes past the cap: %v", out.Warnings)
	}
}

// inTree reports whether e is root or under it.
func inTree(root, e *typeset.StructElem) bool {
	if root == nil {
		return false
	}
	if root == e {
		return true
	}
	for _, k := range root.Kids {
		if inTree(k, e) {
			return true
		}
	}
	return false
}
