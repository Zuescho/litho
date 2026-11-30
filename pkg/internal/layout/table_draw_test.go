package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

var yellow = css.Color{R: 1, G: 1, A: 1}

func TestTableDraw_Separated(t *testing.T) {
	cell := mods(width(2), height(2), border(1, css.Solid, blue), bg(lime))
	root := doc(table(mods(border(1, css.Solid, red), spacing(1, 1)), tr(nil, td(cell, ""), td(cell, ""))))
	assertPixels(t, run(t, root, page(13, 8)), 1, `
		RRRRRRRRRRRRR
		R___________R
		R_BBBB_BBBB_R
		R_BGGB_BGGB_R
		R_BGGB_BGGB_R
		R_BBBB_BBBB_R
		R___________R
		RRRRRRRRRRRRR`)
}

func TestTableDraw_EmptyCellsHide(t *testing.T) {
	cell := mods(width(2), height(2), border(1, css.Solid, blue), func(s *css.Style) { s.EmptyCells = css.Hide })
	full := td(cell, "a")
	deep(full, font(1), fg(black))
	root := doc(table(mods(border(1, css.Solid, red), spacing(1, 1)), tr(mods(bg(yellow)), full, td(cell, ""))))
	assertPixels(t, run(t, root, page(13, 8)), 1, `
		RRRRRRRRRRRRR
		R___________R
		R_BBBB______R
		R_BKyB______R
		R_ByyB______R
		R_BBBB______R
		R___________R
		RRRRRRRRRRRRR`)
}

func TestTableDraw_Collapsed(t *testing.T) {
	cell := mods(width(2), height(2), border(1, css.Solid, red), bg(lime))
	row := func() *Node { return tr(nil, td(cell, ""), td(cell, "")) }
	root := doc(table(mods(collapse, border(3, css.Solid, blue)), row(), row()))
	assertPixels(t, run(t, root, page(11, 11)), 1, `
		BBBBBBBBBBB
		BBBBBBBBBBB
		BBBBBBBBBBB
		BBBGGRGGBBB
		BBBGGRGGBBB
		BBBRRRRRBBB
		BBBGGRGGBBB
		BBBGGRGGBBB
		BBBBBBBBBBB
		BBBBBBBBBBB
		BBBBBBBBBBB`)
}

func TestTableDraw_BackgroundLayers(t *testing.T) {
	cell := mods(width(2), height(2))
	root := doc(table(mods(bg(red), spacing(1, 1)),
		col(mods(bg(blue))),
		tr(mods(bg(lime)), td(cell, ""), td(cell, "")),
		tr(nil, td(cell, ""), td(append(cell, bg(yellow)), ""))))
	assertPixels(t, run(t, root, page(7, 7)), 1, `
		RRRRRRR
		RGGRGGR
		RGGRGGR
		RRRRRRR
		RBBRyyR
		RBBRyyR
		RRRRRRR`)
}

func TestTableDraw_HeaderOnTwoPages(t *testing.T) {
	cell := mods(width(4), height(2))
	root := doc(table(nil,
		thead(mods(bg(blue)), tr(nil, td(cell, ""))),
		tbody(nil, tr(mods(bg(lime)), td(cell, "")), tr(mods(bg(red)), td(cell, "")), tr(mods(bg(yellow)), td(cell, "")))))
	res := run(t, root, page(4, 6))
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		BBBB
		BBBB
		GGGG
		GGGG
		RRRR
		RRRR`)
	assertPixels(t, res, 2, `
		BBBB
		BBBB
		yyyy
		yyyy
		____
		____`)
}

// TestTableDraw_WordCollapsedLines draws the horizontal collapsed borders
// of a table laid out by Word's rules from the top edge of each grid
// line's widest border, the line's top edge the bottom of the row above
// (see tableData.wordLines), where CSS centres each border on the line.
func TestTableDraw_WordCollapsedLines(t *testing.T) {
	thin := mods(width(2), height(2), side(css.Top, 2, css.Solid, red), side(css.Bottom, 2, css.Solid, red))
	thick := mods(width(2), height(2), side(css.Top, 4, css.Solid, blue), side(css.Bottom, 4, css.Solid, blue))
	word := func(s *css.Style) { s.WordRules = 15 }
	root := doc(table(mods(collapse, word), tr(nil, td(thin, ""), td(thick, ""))))
	assertPixels(t, run(t, root, page(4, 10)), 1, `
		RRBB
		RRBB
		__BB
		__BB
		____
		____
		RRBB
		RRBB
		__BB
		__BB`)
}

// TestTableDraw_WordBreakBorders repeats a table's outer borders where a
// page break falls between the rows of a table laid out by Word's rules
// (css.Office.BreakBorders): the 4-pixel blue border under the last row
// of page 1, from the bottom of its content, and over the first row of
// page 2, from the page's top edge, each with its room, where the 2-pixel
// red inside border would otherwise close page 1 and open page 2.
func TestTableDraw_WordBreakBorders(t *testing.T) {
	blueLine := css.Border{Width: px(4), Style: css.Solid, Color: blue}
	cell := mods(width(2), height(4), side(css.Top, 2, css.Solid, red), side(css.Bottom, 2, css.Solid, red),
		func(s *css.Style) { s.BreakBorders = [2]css.Border{blueLine, blueLine} })
	word := func(s *css.Style) { s.WordRules = 15 }
	root := doc(table(mods(collapse, word), tr(nil, td(cell, "")), tr(nil, td(cell, ""))))
	res := run(t, root, page(2, 12))
	assertPixels(t, res, 1, `
		RR
		RR
		__
		__
		__
		__
		BB
		BB
		BB
		BB
		__
		__`)
	assertPixels(t, res, 2, `
		BB
		BB
		BB
		BB
		__
		__
		__
		__
		RR
		RR
		__
		__`)
}

// TestTableDraw_WordBreakBordersSpan repeats no border of a cell that
// spans rows across a page break: the second row starts the next page at
// its top, the spanning cell's 4-pixel border taking no room there.
func TestTableDraw_WordBreakBordersSpan(t *testing.T) {
	blueLine := css.Border{Width: px(4), Style: css.Solid, Color: blue}
	breaks := func(s *css.Style) { s.BreakBorders = [2]css.Border{blueLine, blueLine} }
	cell := mods(width(2), height(4), side(css.Top, 2, css.Solid, red), side(css.Bottom, 2, css.Solid, red))
	span := td(append(mods(breaks), cell...), "")
	span.RowSpan = 2
	word := func(s *css.Style) { s.WordRules = 15 }
	root := doc(table(mods(collapse, word), tr(nil, span, td(cell, "")), tr(nil, td(cell, ""))))
	tm := tableOf(t, root, page(4, 12))
	if got := pxOf(tm.rows[1].box.y); got != 12 {
		t.Errorf("second row at %v, want 12, the top of page 2", got)
	}
}
