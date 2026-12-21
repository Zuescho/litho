package sheet

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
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

// expectSink records whether Expect was called and cancels the
// conversion there: a conversion that reaches it is past its planning.
type expectSink struct {
	cancel   context.CancelFunc
	expected bool
}

func (s *expectSink) Expect(int) { s.expected = true; s.cancel() }

func (*expectSink) Page(context.Context, *typeset.Page) error { return nil }

// TestConvert_RefusesPastTheElementCapBeforeLayout locks that a workbook
// whose pages are sure to build more structure elements than
// typeset.MaxStructElems is refused with the cap's error once its pages
// are planned, before the first is laid out: 920,000 numbers on 92,000
// rows, under MaxCells, build a TD each and a TR a row.
func TestConvert_RefusesPastTheElementCapBeforeLayout(t *testing.T) {
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil || fonts.Len() == 0 {
		t.Fatalf("the layout test font: %v", err)
	}
	const rows, cols = 92_000, 10
	sh := &Sheet{Name: "S", Rows: make([]Row, rows)}
	cells := make([]Cell, rows*cols) // fits int: constants
	for r := range rows {
		row := cells[r*cols : (r+1)*cols : (r+1)*cols]
		for c := range row {
			row[c] = numCell(c, float64(r*cols+c+1), nil)
		}
		sh.Rows[r] = Row{Index: r, Cells: row}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := &expectSink{cancel: cancel}
	_, err = Convert(ctx, newDoc(sh), fonts, office.Options{Sink: sink})
	if !errors.Is(err, typeset.ErrLimitExceeded) {
		t.Fatalf("err = %v, want typeset.ErrLimitExceeded", err)
	}
	if sink.expected {
		t.Error("the pages were announced to the sink: the refusal came after the planning")
	}
}

// TestPageStructFloor_NeverPassesTheElementsBuilt locks that the elements
// counted for each page before it is laid out never pass those its
// structure holds: on a dense sheet of numbers, where they are close, and
// on one of hidden rows and columns, merges, repeated rows and columns,
// zeros, formats, turned and unprinted cells, empty and styled cells.
func TestPageStructFloor_NeverPassesTheElementsBuilt(t *testing.T) {
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil || fonts.Len() == 0 {
		t.Fatalf("the layout test font: %v", err)
	}
	dense := &Sheet{Name: "S"}
	for r := range 2000 {
		row := Row{Index: r}
		for c := range 12 {
			row.Cells = append(row.Cells, numCell(c, float64(r*12+c+1), nil))
		}
		dense.Rows = append(dense.Rows, row)
	}
	hidden := &Style{Format: ";;;"}
	turned := &Style{Align: Alignment{Rotation: 90}}
	unprinted := &Style{Unprinted: true}
	fixed := &Style{Format: "0.00"}
	fill := &Style{Fill: Fill{Color: css.Color{R: 1, A: 1}}}
	mixed := &Sheet{Name: "S", Merges: []Range{{FirstRow: 2, FirstColumn: 0, LastRow: 3, LastColumn: 2}}}
	mixed.Page.RepeatRows = &Range{FirstRow: 0, LastRow: 0}
	mixed.Page.RepeatColumns = &Range{FirstColumn: 0, LastColumn: 0}
	mixed.Columns = []Column{{First: 4, Last: 4, Hidden: true}}
	for r := range 300 {
		row := Row{Index: r, Hidden: r%17 == 5}
		for c := range 30 {
			var cell Cell
			switch (r + c) % 9 {
			case 0:
				cell = numCell(c, 0, nil)
			case 1:
				cell = numCell(c, 3, hidden)
			case 2:
				cell = textCell(c, "turned", turned)
			case 3:
				cell = textCell(c, "left out", unprinted)
			case 4:
				cell = numCell(c, 2.5, fixed)
			case 5:
				cell = Cell{Column: c, Style: fill}
			case 6:
				cell = textCell(c, "", nil)
			default:
				cell = textCell(c, "shown", nil)
			}
			row.Cells = append(row.Cells, cell)
		}
		mixed.Rows = append(mixed.Rows, row)
	}
	for name, sh := range map[string]*Sheet{"dense": dense, "mixed": mixed} {
		doc := newDoc(sh)
		sink := &pageSink{}
		out, err := Convert(context.Background(), doc, fonts, office.Options{Sink: sink})
		if err != nil {
			t.Fatalf("%s: Convert: %v", name, err)
		}
		var built int64
		stack := []*typeset.StructElem{out.Structure}
		for len(stack) > 0 {
			e := stack[len(stack)-1]
			stack = append(stack[:len(stack)-1], e.Kids...)
			built++
		}
		b := newBuilder(context.Background(), doc, fonts, office.Options{})
		floor := int64(1)
		for i, s := range doc.Sheets {
			sp, err := b.planSheet(i, s)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.emitSheet(sp, false); err != nil {
				t.Fatal(err)
			}
			for _, p := range sp.pages {
				floor += pageStructFloor(p)
			}
		}
		if floor < 100 || floor > built {
			t.Errorf("%s: %d elements counted before layout, %d built on %d pages: want at least 100, at most the elements built", name, floor, built, sink.pages)
		}
		t.Logf("%s: %d elements counted before layout, %d built on %d pages", name, floor, built, sink.pages)
	}
}
