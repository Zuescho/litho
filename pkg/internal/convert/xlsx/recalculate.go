package xlsx

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// sharedFormula names a shared formula: the index of its sheet, and its own
// (ECMA-376 Part 1, 18.3.1.40 f, si).
type sharedFormula struct {
	sheet int
	index string
}

// sharedCells are the cells of a shared formula: the one that holds its text,
// from which the relative references of the others count, and the others, by
// row and column.
type sharedCells struct {
	text     string
	row, col int
	others   [][2]int
}

// sharedPending is the formula of a cell that shares the text of another,
// until the workbook is read ([reader.shareFormulas]).
const sharedPending = "shared"

// recalculatesOnLoad reports whether the workbook root asks for every formula
// to be computed as it opens (ECMA-376 Part 1, 18.2.2 calcPr, fullCalcOnLoad):
// a program that writes formulas without computing them sets it, and Excel
// follows it, whatever results the cells hold.
func recalculatesOnLoad(root *ooxml.Element) bool {
	return boolAttr(root.Child(nsMain, "calcPr"), "fullCalcOnLoad")
}

// recalculated returns the formula of the cell at row and col, under
// models.RecalculateAlways, for the builder to compute, "" for one whose cell
// keeps its cached result: an array formula and a data table, whose cells
// hold parts of one result (18.3.1.40 f, t array and dataTable), and a
// formula past [formulaFits]. It counts those.
func (w *sheetReader) recalculated(f *ooxml.Element, row, col int) string {
	r := w.r
	text := strings.TrimSpace(f.Text)
	kind := attr(f, "t")
	if kind == "array" || kind == "dataTable" || !formulaFits(text) {
		r.keptFormulas++
		return ""
	}
	if kind != "shared" {
		return text
	}
	return w.shared(f, text, row, col)
}

// shared returns the formula of the cell at row and col that shares the
// formula f, text when the cell is the one that holds it, [sharedPending]
// for another.
func (w *sheetReader) shared(f *ooxml.Element, text string, row, col int) string {
	r := w.r
	k := sharedFormula{sheet: w.index, index: attr(f, "si")}
	cells := r.shared[k]
	if cells == nil {
		cells = &sharedCells{}
		if r.shared == nil {
			r.shared = map[sharedFormula]*sharedCells{}
		}
		r.shared[k] = cells
	}
	if text != "" {
		cells.text, cells.row, cells.col = text, row, col
		return text
	}
	cells.others = append(cells.others, [2]int{row, col})
	return sharedPending
}

// shareFormulas gives the cells of doc that share a formula its text, and how
// far its relative references move for each (sheet.Document.FormulaOffsets).
func (r *reader) shareFormulas(doc *sheet.Document) {
	doc.Recalculated, doc.KeptFormulas = r.recalculation == models.RecalculateAlways, r.keptFormulas
	texts := map[[3]int]string{}
	for k, cells := range r.shared {
		for _, at := range cells.others {
			if cells.text == "" {
				// No cell holds the formula: it is not computed.
				continue
			}
			texts[[3]int{k.sheet, at[0], at[1]}] = cells.text
			if doc.FormulaOffsets == nil {
				doc.FormulaOffsets = map[[3]int][2]int{}
			}
			doc.FormulaOffsets[[3]int{k.sheet, at[0], at[1]}] = [2]int{at[0] - cells.row, at[1] - cells.col}
		}
	}
	if len(texts) == 0 {
		return
	}
	for si, sh := range doc.Sheets {
		if sh == nil {
			continue
		}
		for ri := range sh.Rows {
			row := &sh.Rows[ri]
			for ci := range row.Cells {
				c := &row.Cells[ci]
				if c.Formula != sharedPending {
					continue
				}
				if text, ok := texts[[3]int{si, row.Index, c.Column}]; ok {
					c.Formula = text
				}
			}
		}
	}
}
