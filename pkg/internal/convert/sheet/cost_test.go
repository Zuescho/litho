package sheet

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_ChargesTheStructureElementsPastTheCells locks that the
// structure elements a workbook's pages build past one a cell are charged
// as the pages are built and held until the document is written: thirty
// cells whose text overflows into the empty columns to their right print
// on several pages across, each holding a TR and a TD of every row, which
// the cells' own charge, read apart, does not stand for.
func TestConvert_ChargesTheStructureElementsPastTheCells(t *testing.T) {
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil || fonts.Len() == 0 {
		t.Fatalf("the layout test font: %v", err)
	}
	const cells = 30
	sh := &Sheet{Name: "S"}
	for r := range cells {
		sh.Rows = append(sh.Rows, Row{Index: r, Cells: []Cell{textCell(0, strings.Repeat("overflowing ", 200), nil)}})
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	sink := &pageSink{}
	var out *typeset.Document
	out, err = Convert(ctx, excelDoc(sh), fonts, office.Options{Sink: sink})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	var elems int64
	stack := slices.Clone(out.Structure.Kids)
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = append(stack[:len(stack)-1], e.Kids...)
		elems++
	}
	if sink.pages < 3 || elems < 3*cells {
		t.Fatalf("%d pages, %d structure elements: want the text across 3 pages or more", sink.pages, elems)
	}
	if want := (elems - cells) * structElemCost; mem.Held() != want {
		t.Errorf("%d bytes held once the pages are handed over, want %d: %d elements past the %d cells at %d bytes", mem.Held(), want, elems-cells, cells, structElemCost)
	}
}
