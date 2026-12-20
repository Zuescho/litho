package sheet

import (
	"slices"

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
//   - probe, csv: 1,000,000 cells are refused a third of a second in,
//     while read, where they took 62 seconds and 2.4 GiB before the
//     composition refused them.
//   - probe, xlsx, ods, csv: the generated sales workbooks of 320,034
//     cells and the CSV of 300,032, sampled every 150 ms through their
//     conversion, never hold more live heap after a collection than 0.81
//     times the account; their real peak, the writing of the structure
//     tree, 285, 322 and 245 MiB, is 0.66, 0.74 and 0.68 times it.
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
// and its dictionary, its /K array and its entry in the file's objects,
// which the writer builds for every element at once when it writes the
// structure tree, the conversion's real peak.
//
// # Corpus evidence
//
//   - probe, xlsx: at that peak the live heap holds 623 B an element of a
//     sales workbook of 320,034 cells, 401,601 elements, and 764 B an
//     element of a sheet of 1,500 rows of four 1 KiB strings, 63,390
//     elements for 6,000 cells, whose TD carry /ColSpan attributes.
const structElemCost = 896

// elemAccount charges the structure elements the pages of a workbook
// build past the one a cell's charge stands for ([CellCost]): a row cut
// across pages has a TR on each, a run of empty cells a spanning TD, and
// text overflowing into the pages to its right a TR and a TD on every one
// of them, so a sheet of few cells may build many elements. Each is
// charged [structElemCost] as its page is built, and held until the
// document is written.
type elemAccount struct {
	mem *limits.Budget
	// credit is the elements the cells' charge stands for, one a cell
	// read; built is the elements the pages have built.
	credit, built int64
}

// newElemAccount returns the account of the structure elements of doc's
// pages, charging mem, which may be nil.
func newElemAccount(mem *limits.Budget, doc *Document) *elemAccount {
	a := &elemAccount{mem: mem}
	for _, sh := range doc.Sheets {
		for i := range sh.Rows {
			a.credit += int64(len(sh.Rows[i].Cells))
		}
	}
	return a
}

// add counts the elements of the trees kids, a page's, and charges those
// past the credit. It fails with the budget's refusal.
func (a *elemAccount) add(kids []*typeset.StructElem) error {
	n := int64(0)
	stack := slices.Clone(kids)
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e == nil {
			continue
		}
		n++
		stack = append(stack, e.Kids...)
	}
	charged := max(a.built-a.credit, 0)
	a.built += n
	return a.mem.ChargeUnits(max(a.built-a.credit, 0)-charged, structElemCost, "structure elements")
}
