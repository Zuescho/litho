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
	if want := (elems-cells)*structElemCost + faceCharge(t, fonts, "Ahem"); mem.Held() != want {
		t.Errorf("%d bytes held once the pages are handed over, want %d: %d elements past the %d cells at %d bytes, and the font", mem.Held(), want, elems-cells, cells, structElemCost)
	}
}

// faceCharge returns what a conversion is charged for the font of family: a
// paragraph of one script holds nothing else of the budget.
func faceCharge(t *testing.T, fonts *text.Fonts, family string) int64 {
	t.Helper()
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if _, _, err := fonts.Shape(ctx, []text.ParagraphRun{{Text: "a", Style: text.Style{Families: []string{family}, Size: 10}}}, text.ParagraphOptions{}); err != nil {
		t.Fatal(err)
	}
	if mem.Held() == 0 {
		t.Fatal("the test font is charged nothing")
	}
	return mem.Held()
}

// untagSink takes pages and tags no document of more than limit elements.
// It records the first count that passed it, and the pages it had by then.
type untagSink struct {
	pageSink
	limit, count int64
	at           int
	err          error
}

func (s *untagSink) Elements(ctx context.Context, n int64) (bool, error) {
	if s.count == 0 && n > s.limit {
		s.count, s.at = n, s.pages
		limits.BudgetFrom(ctx).ReleaseTags()
	}
	if s.count > 0 {
		return false, s.err
	}
	return true, nil
}

// numberSheet returns a sheet of rows by cols numbers.
func numberSheet(rows, cols int) *Sheet {
	sh := &Sheet{Name: "S", Rows: make([]Row, rows)}
	for r := range rows {
		row := make([]Cell, cols)
		for c := range row {
			row[c] = numCell(c, float64(r+c+1), nil)
		}
		sh.Rows[r] = Row{Index: r, Cells: row}
	}
	return sh
}

// TestConvert_KeepsNoElementPastTheCap locks that a sheet keeps no
// structure element once the sink writes the document without tags, and
// gives their charge back: from before the first page for a sheet whose
// cells are sure to pass the cap, from the page that passes it for one
// whose conditional formats leave its cells uncounted. The sink's refusal
// ends the conversion where it falls.
func TestConvert_KeepsNoElementPastTheCap(t *testing.T) {
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil || fonts.Len() == 0 {
		t.Fatalf("the layout test font: %v", err)
	}
	const rows, cols = 400, 10
	uncounted := numberSheet(rows, cols)
	for i := range uncounted.Rows {
		for j := range uncounted.Rows[i].Cells {
			uncounted.Rows[i].Cells[j].Style = &Style{Format: "0.00"}
		}
	}
	for name, tc := range map[string]struct {
		sh    *Sheet
		first bool
	}{
		"counted before layout": {numberSheet(rows, cols), true},
		"counted by page":       {uncounted, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
			defer done()
			// What the reader charges the cells' elements.
			if err := mem.ChargeTags(rows*cols, structElemCost); err != nil {
				t.Fatal(err)
			}
			sink := &untagSink{limit: 1000}
			doc := excelDoc(tc.sh)
			out, err := Convert(ctx, doc, fonts, office.Options{Sink: sink})
			if err != nil {
				t.Fatal(err)
			}
			if sink.count <= 1000 || (sink.at == 0) != tc.first || sink.pages < 3 {
				t.Fatalf("%d elements told at page %d of %d", sink.count, sink.at, sink.pages)
			}
			if n := len(out.Structure.Kids); n > 0 {
				t.Errorf("the document keeps %d elements", n)
			}
			if len(out.Outline) != 1 || out.Outline[0].Dest.Page != 1 || out.Outline[0].Dest.Elem != nil {
				t.Errorf("outline %+v, want one entry to page 1 naming no element", out.Outline)
			}
			if held := mem.Held() - faceCharge(t, fonts, "Ahem"); held != 0 {
				t.Errorf("%d bytes held for elements the document does not have", held)
			}

			refusing := &untagSink{limit: 1000, err: typeset.ErrLimitExceeded}
			if _, err := Convert(ctx, doc, fonts, office.Options{Sink: refusing}); !errors.Is(err, typeset.ErrLimitExceeded) {
				t.Errorf("err = %v, want the sink's refusal", err)
			}
			if refusing.pages != sink.at {
				t.Errorf("refused after %d pages, want %d", refusing.pages, sink.at)
			}
		})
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
