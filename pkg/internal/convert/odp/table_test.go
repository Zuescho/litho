package odp

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_TableGridCap locks the cell cap on the grid a table lays out,
// every row padded to the widest: rows of no cells, and short rows under
// more columns, count the cells they are padded to.
func TestRead_TableGridCap(t *testing.T) {
	t.Parallel()
	for name, table := range map[string]string{
		"empty rows": `<table:table-column/>` +
			`<table:table-row table:number-rows-repeated="100000"/><table:table-row table:number-rows-repeated="100000"/>`,
		"short rows": `<table:table-column table:number-columns-repeated="2"/>` +
			`<table:table-row table:number-rows-repeated="100000"><table:table-cell/></table:table-row>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc, warnings := read(t, flat{body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><table:table>` + table + `</table:table></draw:frame>`)}.bytes())
			if len(doc.Slides) != 1 || len(doc.Slides[0].Shapes) != 1 {
				t.Fatalf("slides = %+v", doc.Slides)
			}
			s := doc.Slides[0].Shapes[0]
			tb := s.Table
			if s.Kind != slides.KindTable || tb == nil {
				t.Fatal("no table read")
			}
			cells := 0
			for _, row := range tb.Rows {
				cells += max(len(row.Cells), len(tb.ColumnWidths))
			}
			if cells > maxTableCells {
				t.Errorf("the grid holds %d cells, want at most %d", cells, maxTableCells)
			}
			if !hasWarning(warnings, warn.LimitReached) {
				t.Errorf("warnings = %+v, want table-cells", warnings)
			}
			if tb.Rows[0].Cells[0].Covered || tb.Rows[0].Cells[0].ColSpan != 1 {
				t.Errorf("first cell = %+v", tb.Rows[0].Cells[0])
			}
		})
	}
}

// TestRead_TableHeaderFlags locks the header row and column of a table to
// the flags that select its template's first row and first column (ODF 1.3,
// Part 3, 9.1.2 table:use-first-row-styles and
// table:use-first-column-styles), as tblPr firstRow and firstCol set them
// for a PresentationML table.
func TestRead_TableHeaderFlags(t *testing.T) {
	t.Parallel()
	const grid = `<table:table-column table:number-columns-repeated="2"/>` +
		`<table:table-row><table:table-cell/><table:table-cell/></table:table-row>`
	for _, tc := range []struct {
		attrs       string
		row, column bool
	}{
		{``, false, false},
		{` table:use-first-row-styles="true"`, true, false},
		{` table:use-first-column-styles="true"`, false, true},
		{` table:use-first-row-styles="true" table:use-first-column-styles="true"`, true, true},
		{` table:use-first-row-styles="false"`, false, false},
	} {
		doc, _ := read(t, flat{body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><table:table` + tc.attrs + `>` + grid + `</table:table></draw:frame>`)}.bytes())
		tb := doc.Slides[0].Shapes[0].Table
		if tb == nil {
			t.Fatalf("%q: no table read", tc.attrs)
		}
		if tb.HeaderRow != tc.row || tb.HeaderColumn != tc.column {
			t.Errorf("%q: header row %v, column %v; want %v, %v", tc.attrs, tb.HeaderRow, tb.HeaderColumn, tc.row, tc.column)
		}
	}
}
