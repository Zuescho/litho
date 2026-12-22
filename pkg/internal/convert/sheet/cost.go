package sheet

import (
	"context"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// MaxCells caps the cells one workbook reads, all sheets together, with a
// value or a visible style, repetitions expanded: 1,000,000. It is an
// anti-DoS guard, not spec-mandated: a repeated row or cell is one element
// of the file and can ask for a million copies, and a million cells print
// on some twenty thousand pages, past any page cap a conversion runs with.
// Every reader (CSV, SpreadsheetML, OpenDocument) applies it.
const MaxCells = 1_000_000

// CellCost is what one cell costs the conversion's memory budget, charged
// when it is read: the cell of the model and its plan entries
// ([cellModelCost]), and the one structure element the pages build for it
// ([structElemCost]), which lives until the document is written. Its
// glyph runs and fragments are charged apart, when they are laid out, and
// the structure elements past one a cell when the pages build them
// ([elemAccount]). Charging a cell's element when it is read lets a
// workbook the budget cannot write fail while it is read, before any page
// is planned.
//
// # Corpus evidence
//
//   - probe, xlsx, ods, csv: the generated sales workbooks of 320,034
//     cells and the CSV of 300,032 hold 173, 180 and 179 MiB of live heap
//     after a collection once their pages are laid out, 0.60, 0.62 and
//     0.74 times the account, and 173, 173 and 145 MiB at the most while
//     the file is written, 0.61, 0.60 and 0.60 times it.
//   - probe, csv: 1,000,000 cells hold 591 MiB once their pages are laid
//     out, against an account of 796 MiB.
const CellCost = cellModelCost + structElemCost

// cellModelCost is what the model holds of one cell once the workbook is
// read and its pages planned: the Cell, its share of its row, its strings
// and its plan entries.
//
// # Corpus evidence
//
//   - probe, xlsx, ods, csv: the live heap after a collection at the end
//     of reading holds 177 B a cell of the generated sales workbooks read
//     from XLSX, 182 B from ODS, and 248 B a cell of a CSV of numbers and
//     short words, whose cells keep their strings.
const cellModelCost = 256

// structElemCost is what one structure element of a page costs the
// conversion's memory budget until the document is written: the element,
// what the writer records of it while the pages are written (the box it
// paints, the element of each marked-content sequence) and what it keeps
// of it to write the file (its place in the tree, its sequences, its
// reference). The writer makes an element's dictionary only when the file
// reaches it, so the dictionaries are not held.
//
// # Corpus evidence
//
//   - probe, xlsx: while the file is written, the live heap holds 451 B an
//     element of a sales workbook of 320,034 cells, 401,573 elements, 437 B
//     an element more than for the one of 80,000 cells, 100,445 elements,
//     and 529 B an element of a sheet of 1,500 rows of four 1 KiB strings,
//     63,391 elements for 6,000 cells, whose TD carry /ColSpan attributes,
//     its fonts and page dictionaries included.
const structElemCost = 512

// elemAccount follows the structure tree of a workbook: whether the
// document still carries one, and what it costs. It charges the structure
// elements the pages build past the one a cell's charge stands for
// ([CellCost]): a row cut across pages has a TR on each, a run of empty
// cells a spanning TD, and text overflowing into the pages to its right a
// TR and a TD on every one of them, so a sheet of few cells may build many
// elements. Each is charged [structElemCost] as its page is built, and held
// until the document is written.
type elemAccount struct {
	mem *limits.Budget
	// credit is the elements the cells' charge stands for, one a cell
	// read; built is the elements the pages have built.
	credit, built int64
	// sink takes the pages, nil for none; untagged is set once it writes
	// the document without tags.
	sink     typeset.PageSink
	untagged bool
}

// newElemAccount returns the account of the structure elements of doc's
// pages, which sink takes, charging mem. Both may be nil.
func newElemAccount(mem *limits.Budget, doc *Document, sink typeset.PageSink) *elemAccount {
	a := &elemAccount{mem: mem, sink: sink}
	for _, sh := range doc.Sheets {
		for i := range sh.Rows {
			a.credit += int64(len(sh.Rows[i].Cells))
		}
	}
	return a
}

// expect tells the sink that the document holds at least n elements. When
// it writes the document without tags for it, the charge of the elements,
// built and to come, is given back: a page's leave memory with it.
func (a *elemAccount) expect(ctx context.Context, n int64) error {
	if a.sink == nil || a.untagged {
		return nil
	}
	tagged, err := a.sink.Elements(ctx, n)
	if err != nil || tagged {
		return err
	}
	a.untagged = true
	a.mem.Release(max(a.built, a.credit) * structElemCost)
	return nil
}

// add counts the elements of the trees kids, a page's, and charges those
// past the credit. It fails with the budget's refusal, or the sink's past
// the cap on a document's elements.
func (a *elemAccount) add(ctx context.Context, kids []*typeset.StructElem) error {
	if a.untagged {
		return nil
	}
	charged := max(a.built-a.credit, 0)
	a.built += typeset.CountElems(kids...)
	if err := a.mem.ChargeUnits(max(a.built-a.credit, 0)-charged, structElemCost, "structure elements"); err != nil {
		return err
	}
	// The Document element stands over the pages'.
	return a.expect(ctx, a.built+1)
}

// structFloor returns the fewest structure elements the pages planned,
// before any is laid out, are sure to build: what every page builds at the
// least ([pageStructFloor]) and the Document element over them. A workbook
// past the cap on a document's elements ([typeset.MaxStructElems]) is
// written without tags from its first page on, or refused under strict
// limits before it takes the seconds and gigabytes a million cells take to
// lay out. ctx's error stops it.
func structFloor(ctx context.Context, pages []*pagePlan) (int64, error) {
	n := int64(1)
	for _, p := range pages {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n += pageStructFloor(p)
	}
	return n, nil
}

// pageStructFloor returns the fewest structure elements the page p
// builds: its Table when it prints a cell surely shown, a TR for every
// row holding one and an element for each ([builder.tagTable]; the
// structure the layout engine builds, which stays when the page's cells
// cannot be tagged, has a TD for every cell drawn as well). A cell is
// surely shown when it prints, uncovered by a merge, in a row and a column
// that print, and holds a number other than 0 under the General format or
// a text under a format of one section, upright and not left out of the
// print: what a cell's format, a zero, a conditional format or turned
// text may show as nothing is not counted, so the count never passes the
// elements the page builds. A page of notes counts nothing.
func pageStructFloor(p *pagePlan) int64 {
	g := p.sp.g
	if p.notes != nil || g.cond != nil {
		return 0
	}
	colBands := bandsOf(p.repCols, p.cols)
	var cells, rows int64
	for _, rb := range bandsOf(p.repRows, p.rows) {
		for r := rb.first; r <= rb.last; r++ {
			row := g.rows[r]
			if row == nil || g.rowHidden(r) || g.rowHeight(r) <= 0 {
				continue
			}
			n := int64(0)
			for _, cb := range colBands {
				i, _ := slices.BinarySearchFunc(row.Cells, cb.first, func(c Cell, col int) int { return c.Column - col })
				for ; i < len(row.Cells) && row.Cells[i].Column <= cb.last; i++ {
					if surelyShown(g, r, &row.Cells[i]) {
						n++
					}
				}
			}
			if n > 0 {
				cells += n
				rows++
			}
		}
	}
	if cells == 0 {
		return 0
	}
	return 1 + rows + cells
}

// bandsOf returns the bands a page prints, the repeated one first, nil for
// none, and the page's own without the rows or columns the repeated band
// holds already.
func bandsOf(rep *band, own band) []band {
	if rep == nil {
		return []band{own}
	}
	out := []band{*rep}
	if own.first < rep.first {
		out = append(out, band{own.first, min(own.last, rep.first-1)})
	}
	if own.last > rep.last {
		out = append(out, band{max(own.first, rep.last+1), own.last})
	}
	return out
}

// surelyShown reports a cell at row r that its page draws, whatever its
// format makes of it: see [pageStructFloor].
func surelyShown(g *grid, r int, c *Cell) bool {
	if _, ok := g.covered[[2]int{r, c.Column}]; ok || g.colHidden(c.Column) || g.colWidth(c.Column) <= 0 {
		return false
	}
	st := g.baseStyle(r, c.Column, c)
	if st.Unprinted || st.Align.Rotation != 0 || st.Align.Stacked {
		return false
	}
	switch c.Value.Kind {
	case Number:
		return c.Value.Number != 0 && generalCode(st.Format)
	case Text:
		return c.Value.Text != "" && !strings.Contains(st.Format, ";")
	case Empty, Bool, Error:
	}
	return false
}
