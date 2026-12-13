package layout

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// The tests of this file cover rows split across pages (CSS Fragmentation
// 3, 4.4), the first ones WeasyPrint's draw tests for split rows
// (tests/draw/test_table.py, release 70.0) rebuilt with Ahem.

func TestWeasyPrint_TablesSplitRow(t *testing.T) {
	cell := mods(border(1, css.Solid, black), fg(red), valign(css.AlignTop))
	two := td(cell, "a")
	two.Children = append(two.Children, br(sty()), txt(sty(fg(red)), "a"))
	root := doc(deep(table(nil, tr(nil, td(cell, "a"), two)), font(2)))
	assertPages(t, run(t, root, page(8, 4)), 4, `
		KKKKKKKK
		KRRKKRRK
		KRRKKRRK
		K__KK__K
		K__KKRRK
		K__KKRRK
		KKKKKKKK
		________`, wpLetters)
}

func TestWeasyPrint_Tables17(t *testing.T) {
	cell := mods(border(2, css.Solid, red), padding(1))
	root := doc(deep(table(mods(collapse), tr(nil, td(cell, "a a a a"), td(cell, "a"))), font(2), fg(blue)))
	assertPages(t, run(t, root, wpPage(16, 10, 1)), 10, `
		________________
		_RRRRRRRRRRRRRR_
		_RRRRRRRRRRRRRR_
		_RR____RR____RR_
		_RR_BB_RR_BB_RR_
		_RR_BB_RR_BB_RR_
		_RR_BB_RR____RR_
		_RR_BB_RR____RR_
		_RR____RR____RR_
		________________
		________________
		_RR_BB_RR____RR_
		_RR_BB_RR____RR_
		_RR_BB_RR____RR_
		_RR_BB_RR____RR_
		_RR____RR____RR_
		_RRRRRRRRRRRRRR_
		_RRRRRRRRRRRRRR_
		________________
		________________`, wpLetters)
}

func TestWeasyPrint_Tables18(t *testing.T) {
	cell := mods(border(1, css.Solid, red), padding(1))
	root := doc(deep(table(mods(border(1, css.Solid, red), spacing(1, 1)), tr(nil, td(cell, "a a a a"))), font(2), fg(blue)))
	assertPages(t, run(t, root, wpPage(12, 11, 1)), 11, `
		____________
		_RRRRRRRRRR_
		_R________R_
		_R_RRRRRR_R_
		_R_R____R_R_
		_R_R_BB_R_R_
		_R_R_BB_R_R_
		_R_R_BB_R_R_
		_R_R_BB_R_R_
		_R_R____R_R_
		____________
		____________
		_R_R_BB_R_R_
		_R_R_BB_R_R_
		_R_R_BB_R_R_
		_R_R_BB_R_R_
		_R_R____R_R_
		_R_RRRRRR_R_
		_R________R_
		_RRRRRRRRRR_
		____________
		____________`, wpLetters)
}

func TestWeasyPrint_Tables22(t *testing.T) {
	cell := mods(bg(blue), border(1, css.Solid, red))
	root := doc(deep(table(mods(collapse),
		thead(nil, tr(nil, td(cell, "abcde"), td(cell, "abcde"))),
		tbody(nil, tr(nil, td(cell, "abc abc"), td(cell, "")))), font(2), wpBreaks))
	assertPages(t, run(t, root, wpPage(25, 9, 1)), 9, `
		_________________________
		_rrrrrrrrrrrrrrrrrrrrrrr_
		_rKKKKKKKKKKrKKKKKKKKKKr_
		_rKKKKKKKKKKrKKKKKKKKKKr_
		_rrrrrrrrrrrrrrrrrrrrrrr_
		_rKKKKKKBBBBrBBBBBBBBBBr_
		_rKKKKKKBBBBrBBBBBBBBBBr_
		_rBBBBBBBBBBrBBBBBBBBBBr_
		_________________________
		_________________________
		_rrrrrrrrrrrrrrrrrrrrrrr_
		_rKKKKKKKKKKrKKKKKKKKKKr_
		_rKKKKKKKKKKrKKKKKKKKKKr_
		_rrrrrrrrrrrrrrrrrrrrrrr_
		_rKKKKKKBBBBrBBBBBBBBBBr_
		_rKKKKKKBBBBrBBBBBBBBBBr_
		_rrrrrrrrrrrrrrrrrrrrrrr_
		_________________________`, wpLetters)
}

// wpBreaks gives the orphans and widows of WeasyPrint's test stylesheet.
func wpBreaks(s *css.Style) { s.Orphans, s.Widows = 1, 1 }

// splitTable returns a table of a header row, one body row of n lines of
// text and a footer row, every line 10px tall.
func splitTable(n int, m ...func(*css.Style)) *Node {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprint(i % 10)
	}
	body := td(mods(width(10)), strings.Join(lines, " "))
	tb := table(mods(m...), thead(nil, tr(nil, td(nil, "H"))), tbody(nil, tr(nil, body)), tfoot(nil, tr(nil, td(nil, "F"))))
	return deep(tb, font(10), wpBreaks)
}

func TestTableSplit_HeaderAndFooterRepeat(t *testing.T) {
	// Pages 50px tall hold a header, three lines and a footer: the row's
	// seven lines take three pages.
	res := run(t, doc(splitTable(7)), page(20, 50))
	var got []string
	for p := range res.Pages {
		var s []string
		for _, x := range texts(res, p+1) {
			s = append(s, strings.TrimSpace(x.text))
		}
		got = append(got, strings.Join(s, ""))
	}
	// The content of the split row paints before the copies of the header.
	if fmt.Sprint(got) != "[H012F 345HF 6HF]" {
		t.Errorf("pages %q, want the row's lines under a header and over a footer on each", got)
	}
	tm := tableOf(t, doc(splitTable(7)), page(20, 50))
	if len(tm.seqs) != 3 {
		t.Fatalf("%d runs, want 3", len(tm.seqs))
	}
	var pieces []string
	for _, s := range tm.seqs {
		for _, pr := range s {
			if pr.piece {
				pieces = append(pieces, fmt.Sprintf("%v-%v %v%v", pxOf(pr.y0), pxOf(pr.y1), pr.cutTop, pr.cutBottom))
			}
		}
	}
	if want := "[10-40 falsetrue 60-90 truetrue 110-120 truefalse]"; fmt.Sprint(pieces) != want {
		t.Errorf("pieces %v, want %v", pieces, want)
	}
}

func TestTableSplit_AvoidMovesRow(t *testing.T) {
	// A row that avoids breaks inside moves whole to the next page when it
	// fits there; one that does not avoid them breaks.
	for _, avoid := range []bool{false, true} {
		row := tr(nil, td(mods(width(10)), "a a a a"))
		if avoid {
			row.Style.BreakInside = css.InsideAvoid
		}
		root := doc(el(sty(height(30))), deep(table(nil, row), font(10)))
		tm := tableOf(t, root, page(20, 50))
		got := pxOf(tm.rows[0].box.y)
		want := 30.0
		if avoid {
			want = 50
		}
		if got != want || avoid == tm.cells[0].cell.split {
			t.Errorf("avoid %v: row at %v, split %v, want %v", avoid, got, tm.cells[0].cell.split, want)
		}
	}
}

func TestTableSplit_OrphansAndWidows(t *testing.T) {
	// Two orphans and two widows: of five lines, with room for three the
	// break leaves three on the first page; with room for one, the row
	// moves to the next page whole.
	for _, tc := range []struct{ above, first, second int }{{20, 3, 2}, {35, 0, 5}} {
		cell := td(mods(width(10)), "a b c d e")
		cell.Style.Orphans, cell.Style.Widows = 2, 2
		root := doc(el(sty(height(float64(tc.above)))), deep(table(nil, tr(nil, cell)), font(10)))
		res := run(t, root, page(20, 50))
		if n := len(texts(res, 1)); n != tc.first {
			t.Errorf("%dpx above: %d lines on page 1, want %d", tc.above, n, tc.first)
		}
		if n := len(texts(res, 2)); n != tc.second {
			t.Errorf("%dpx above: %d lines on page 2, want %d", tc.above, n, tc.second)
		}
	}
}

func TestTableSplit_InsertStrut(t *testing.T) {
	// The cell's lines below the cut move down; a block the cut crosses
	// grows.
	inner := el(sty(), txt(sty(), "a b c"))
	root := doc(deep(table(nil, tr(nil, td(mods(width(10)), ""))), font(10)))
	root.Children[0].Children[0].Children[0].Children[0].Children = []*Node{inner}
	tm := tableOf(t, root, page(20, 1000))
	c := tm.cells[0]
	blk := c.kids[0]
	c.insertStrut(blk.lines[1].y, px(7), nil, 0)
	if got := []float64{pxOf(blk.lines[0].y), pxOf(blk.lines[1].y), pxOf(blk.lines[2].y), pxOf(blk.h)}; fmt.Sprint(got) != "[0 17 27 37]" {
		t.Errorf("lines at %v and block height %v, want [0 17 27 37]", got[:3], got[3])
	}
}

func TestTable_CaptionStaysWhenTableMoves(t *testing.T) {
	// The first row does not fit below the caption: the table moves to the
	// next page and its caption stays, as Chromium breaks between them
	// (WPT css/CSS2/pagination/table-page-break-inside-avoid-8).
	tb := table(nil, caption(mods(height(5)), el(sty(height(5)))), tr(nil, td(mods(height(20)), "a")))
	root := doc(el(sty(height(35))), tb)
	rb := boxes(t, root, page(20, 50))
	w := kid(t, rb, 0, 1)
	if w.tdata == nil {
		t.Fatal("no table wrapper")
	}
	if c, tt := pxOf(w.kids[0].y), pxOf(w.tdata.table.y); c != 35 || tt != 50 {
		t.Errorf("caption at %v and table at %v, want 35 and 50", c, tt)
	}
}

// TestTableSplit_NestedTableRows splits a row whose cell holds a table
// taller than the page between the nested table's rows, as Writer splits
// it, rather than moving the outer table to the next page whole.
func TestTableSplit_NestedTableRows(t *testing.T) {
	cell := mods(fg(red), valign(css.AlignTop))
	var rows []*Node
	for range 3 {
		rows = append(rows, tr(nil, td(cell, "a")))
	}
	inner := td(nil, "")
	inner.Children = []*Node{table(nil, rows...)}
	root := doc(deep(el(sty(), txt(sty(fg(blue)), "b")), font(2)), deep(table(nil, tr(nil, inner)), font(2)))
	assertPages(t, run(t, root, page(4, 4)), 4, `
		BB__
		BB__
		RR__
		RR__
		RR__
		RR__
		RR__
		RR__`, wpLetters)
}

// TestTableSplit_ClonedCellBorders draws the borders of a split cell whole
// on each page when the cell, or the table in the collapsing model, clones
// its decorations at a break, as Writer draws a split row.
func TestTableSplit_ClonedCellBorders(t *testing.T) {
	clone := func(s *css.Style) { s.BoxDecorationBreak = css.DecorationCloneAll }
	two := func(m []func(*css.Style)) *Node {
		c := td(m, "a")
		c.Children = append(c.Children, br(sty()), txt(sty(fg(red)), "a"), br(sty()), txt(sty(fg(red)), "a"))
		return c
	}
	cell := mods(border(1, css.Solid, black), fg(red), valign(css.AlignTop), clone)
	want := `
		KKKK____
		KRRK____
		KRRK____
		KKKK____
		KKKK____
		KRRK____
		KRRK____
		KKKK____`
	tests := []struct {
		name string
		root *Node
	}{
		{"separated", doc(deep(table(nil, tr(nil, two(cell))), font(2)))},
		{"collapsed", doc(deep(table(mods(collapse, clone), tr(nil, two(mods(border(1, css.Solid, black), fg(red), valign(css.AlignTop))))), font(2)))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, tt.root, page(8, 4))
			if len(res.Pages) < 2 {
				t.Fatalf("%d pages, want at least 2", len(res.Pages))
			}
			var rows string
			for i := range 2 {
				rows += "\n" + strings.Join(grid(render(t, res, i+1)), "\n")
			}
			if got := strings.ReplaceAll(rows[1:], "B", "K"); got != normalize(want) {
				t.Errorf("pixels:\n%s\nwant:\n%s", got, normalize(want))
			}
		})
	}
}

// TestTableSplit_CSSClonedCellBorders draws a split cell of
// box-decoration-break: clone with its borders whole on each page under
// the browser rules in the separated model ([tableData.cloneEdges]).
func TestTableSplit_CSSClonedCellBorders(t *testing.T) {
	c := td(mods(border(1, css.Solid, black), fg(red), valign(css.AlignTop), func(s *css.Style) { s.BoxDecorationBreak = css.DecorationClone }), "a")
	c.Children = append(c.Children, br(sty()), txt(sty(fg(red)), "a"), br(sty()), txt(sty(fg(red)), "a"))
	res := runWith(t, doc(deep(table(nil, tr(nil, c)), font(2), wpBreaks)), Options{Page: page(8, 4), BrowserRules: true})
	if len(res.Pages) < 2 {
		t.Fatalf("%d pages, want at least 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		KKKK____
		KRRK____
		KRRK____
		KKKK____`)
	assertPixels(t, res, 2, `
		KKKK____
		KRRK____
		KRRK____
		KKKK____`)
}

// TestTableSplit_SpanningCellLines moves the line of a row-spanning cell
// that a page cut between its rows runs through to the next page, where
// the next row starts, rather than slicing it.
func TestTableSplit_SpanningCellLines(t *testing.T) {
	span := td(mods(fg(red), valign(css.AlignTop)), "a")
	span.Children = append(span.Children, br(sty()), txt(sty(fg(red)), "a"), br(sty()), txt(sty(fg(red)), "a"))
	spans(span, 1, 3)
	row := func(h float64, kids ...*Node) *Node {
		return tr(mods(func(s *css.Style) { s.Height = css.Pts(px(h)) }), kids...)
	}
	root := doc(deep(table(mods(collapse), row(1, span, td(nil, "")), row(2.5, td(nil, "")), row(2.5, td(nil, ""))), font(2)))
	assertPages(t, run(t, root, page(4, 5)), 5, `
		RR__
		RR__
		RR__
		RR__
		____
		RR__
		RR__
		____
		____
		____`, wpLetters)
	// Rows of an exact height move the line too.
	exact := func(h float64) *Node {
		return tr(mods(func(s *css.Style) { s.Height, s.ExactHeight = css.Pts(px(h)), true }), td(nil, ""))
	}
	span = td(mods(fg(red), valign(css.AlignTop)), "a")
	span.Children = append(span.Children, br(sty()), txt(sty(fg(red)), "a"), br(sty()), txt(sty(fg(red)), "a"))
	spans(span, 1, 3)
	first := exact(1)
	first.Children = append([]*Node{span}, first.Children...)
	root = doc(deep(table(mods(collapse), first, exact(2.5), exact(2.5)), font(2)))
	assertPages(t, run(t, root, page(4, 5)), 5, `
		RR__
		RR__
		RR__
		RR__
		____
		RR__
		RR__
		____
		____
		____`, wpLetters)
}

// TestTable_ExactHeightRow keeps a row of an exact height at its height,
// its cell's content past it clipped, and adds no page for that content.
func TestTable_ExactHeightRow(t *testing.T) {
	cell := td(mods(fg(red), valign(css.AlignTop)), "a")
	cell.Children = append(cell.Children, br(sty()), txt(sty(fg(red)), "a"), br(sty()), txt(sty(fg(red)), "a"))
	exact := func(s *css.Style) { s.Height, s.ExactHeight = css.Pts(px(3)), true }
	root := doc(deep(table(mods(collapse), tr(mods(exact), cell), tr(nil, td(mods(fg(blue)), "b"))), font(2)))
	res := run(t, root, page(4, 6))
	if len(res.Pages) != 1 {
		t.Fatalf("%d pages, want 1", len(res.Pages))
	}
	assertPages(t, res, 6, `
		RR__
		RR__
		RR__
		BB__
		BB__
		____`, wpLetters)
}

// TestTable_ExactHeightOpenSides draws the text of a cell of an exact row
// of css.Office.ExactOpenSides past the cell's sides, cut at its bottom
// alone, where a row without it cuts the text at the cell's sides too.
func TestTable_ExactHeightOpenSides(t *testing.T) {
	for _, open := range []bool{false, true} {
		cell := td(mods(fg(red), valign(css.AlignTop), width(px(2))), "aa")
		cell.Children = append(cell.Children, br(sty()), txt(sty(fg(red)), "aa"))
		exact := func(s *css.Style) { s.Height, s.ExactHeight, s.ExactOpenSides = css.Pts(px(3)), true, open }
		root := doc(deep(table(mods(collapse, func(s *css.Style) { s.TableLayout = css.TableFixed; s.Width = css.Pts(px(2)) }), tr(mods(exact), cell)), font(2)))
		want := `
		RR__
		RR__
		RR__
		____`
		if open {
			want = `
		RRRR
		RRRR
		RRRR
		____`
		}
		assertPages(t, run(t, root, page(4, 4)), 4, want, wpLetters)
	}
}

func TestTables_PageEdgeCutsABlankHeight(t *testing.T) {
	// CSS Fragmentation 3, 4.1: in a row that starts its page and is
	// taller than it, a block of specified height whose lines lie above
	// the page edge breaks there; as Chromium breaks it, the rest of its
	// height continues on the next page rather than moving it whole.
	c := td(mods(valign(css.AlignTop)), "")
	c.Children = []*Node{el(sty(width(4), height(6), bg(blue))), el(sty(width(4), height(6), bg(red)))}
	root := doc(table(mods(spacing(0, 0)), tr(nil, c)))
	res := runWith(t, root, Options{Page: page(4, 10), BrowserRules: true})
	assertPages(t, res, 10, `
		BBBB
		BBBB
		BBBB
		BBBB
		BBBB
		BBBB
		RRRR
		RRRR
		RRRR
		RRRR
		RRRR
		RRRR
		____
		____
		____
		____
		____
		____
		____
		____`, nil)
}

func TestTables_RowAfterOthersCutsABlankHeight(t *testing.T) {
	// CSS Fragmentation 3, 4.4: a row group that avoids breaks inside it
	// but is taller than a page breaks inside anyway, and a row of it that
	// does not fit what is left of the page breaks there like any row: as
	// Chromium breaks it, the page edge cuts the blank height of the block
	// it runs through, past the lines above it, rather than the row moving
	// whole to the next page.
	first := td(mods(valign(css.AlignTop)), "")
	first.Children = []*Node{el(sty(width(4), height(4), bg(lime)))}
	c := td(mods(valign(css.AlignTop)), "")
	c.Children = []*Node{el(sty(width(4), height(7), bg(blue))), el(sty(width(4), height(6), bg(red)))}
	group := tbody(nil, tr(nil, first), tr(nil, c))
	group.Style.BreakInside = css.InsideAvoid
	root := doc(table(mods(spacing(0, 0)), group))
	res := runWith(t, root, Options{Page: page(4, 10), BrowserRules: true})
	assertPages(t, res, 10, `
		GGGG
		GGGG
		GGGG
		GGGG
		BBBB
		BBBB
		BBBB
		BBBB
		BBBB
		BBBB
		BBBB
		RRRR
		RRRR
		RRRR
		RRRR
		RRRR
		RRRR
		____
		____
		____`, nil)
}

func TestTableSplit_WordLeastHeight(t *testing.T) {
	// Under Word's rules a row whose least height does not fit the 20
	// pixels left moves whole; one of a smaller least height, or of
	// none, or under CSS's rules splits after the two lines that fit.
	for _, tc := range []struct {
		least float64
		word  bool
		moves bool
	}{{40, true, true}, {15, true, false}, {0, true, false}, {40, false, false}} {
		row := tr(nil, td(mods(width(10)), "a b c d"))
		if tc.least > 0 {
			row.Style.Height = css.Pts(px(tc.least))
		}
		tbl := table(nil, row)
		if tc.word {
			tbl.Style.WordRules = 15
		}
		root := doc(el(sty(height(30))), deep(tbl, font(10)))
		tm := tableOf(t, root, page(20, 50))
		if got := pxOf(tm.rows[0].box.y); (got == 50) != tc.moves || tm.cells[0].cell.split == tc.moves {
			t.Errorf("least %v, word %v: row at %v, split %v, want moved %v", tc.least, tc.word, got, tm.cells[0].cell.split, tc.moves)
		}
	}
}

// TestTableSplit_WordBreakBordersHostile lays out a table of 3,000 rows
// of Word's rules breaking on every page under repeated borders of no
// width and of 4 pixels: one page holds two rows, then one; borders far
// taller than the page end the layout at the page cap rather than run
// on.
func TestTableSplit_WordBreakBordersHostile(t *testing.T) {
	table3000 := func(w float64) *Node {
		line := css.Border{Width: px(w), Style: css.Solid, Color: blue}
		cell := mods(width(2), height(4), side(css.Top, 2, css.Solid, red), side(css.Bottom, 2, css.Solid, red),
			func(s *css.Style) { s.BreakBorders = [2]css.Border{line, line} })
		rows := make([]*Node, 3000)
		for i := range rows {
			rows[i] = tr(nil, td(cell, ""))
		}
		return doc(table(mods(collapse, func(s *css.Style) { s.WordRules = 15 }), rows...))
	}
	for _, tc := range []struct{ w, pages float64 }{{0, 1501}, {4, 3000}} {
		if res := run(t, table3000(tc.w), page(2, 12)); float64(len(res.Pages)) != tc.pages {
			t.Errorf("width %v: %d pages, want %v", tc.w, len(res.Pages), tc.pages)
		}
	}
	if _, err := Layout(context.Background(), table3000(1e6), ahem(t), Options{Page: page(2, 12)}); !errors.Is(err, limits.ErrTooManyPages) {
		t.Errorf("enormous borders: error %v, want limits.ErrTooManyPages", err)
	}
}

// nestedRowTable returns an outer table of one row whose cell holds a
// table of two rows: one line of blue, then n lines of red, every line
// 2px tall, the rows styled by m.
func nestedRowTable(n int, inner func(*css.Style), m ...func(*css.Style)) *Node {
	cell := mods(fg(red), valign(css.AlignTop))
	tall := td(cell, "a")
	for range n - 1 {
		tall.Children = append(tall.Children, br(sty()), txt(sty(fg(red)), "a"))
	}
	var rm []func(*css.Style)
	if inner != nil {
		rm = mods(inner)
	}
	nested := td(nil, "")
	nested.Children = []*Node{table(nil, tr(nil, td(mods(fg(blue), valign(css.AlignTop)), "b")), tr(rm, tall))}
	return deep(table(nil, tr(nil, nested)), append([]func(*css.Style){font(2), wpBreaks}, m...)...)
}

// TestTableSplit_NestedRowLines breaks a row of a nested table between
// the lines of its cell at a page end, as a row of the outer table
// breaks, under every rule set: Chromium's, Word's and Writer's alike.
// A row taller than the page breaks on every page it reaches, none of
// its lines past a page's end.
func TestTableSplit_NestedRowLines(t *testing.T) {
	word := func(s *css.Style) { s.WordRules = 1 }
	writer := func(s *css.Style) { s.WriterLines = true }
	for _, tc := range []struct {
		name    string
		browser bool
		m       []func(*css.Style)
	}{{"browser", true, nil}, {"word", false, []func(*css.Style){word}}, {"writer", false, []func(*css.Style){writer}}} {
		t.Run(tc.name, func(t *testing.T) {
			root := doc(nestedRowTable(5, nil, tc.m...))
			assertPixels(t, runWith(t, root, Options{Page: page(4, 4), BrowserRules: tc.browser}), 1, `
				BB__
				BB__
				RR__
				RR__`)
			res := runWith(t, root, Options{Page: page(4, 4), BrowserRules: tc.browser})
			if len(res.Pages) != 3 {
				t.Fatalf("%d pages, want 3: one line of blue and four of red, two lines a page", len(res.Pages))
			}
			for p := 2; p <= 3; p++ {
				assertPixels(t, res, p, `
					RR__
					RR__
					RR__
					RR__`)
			}
		})
	}
}

// TestTableSplit_NestedRowAvoid moves a row of a nested table that avoids
// a break inside it to the next page whole when it fits there, and breaks
// it there when it does not, as Chromium and Writer print it.
func TestTableSplit_NestedRowAvoid(t *testing.T) {
	avoid := func(s *css.Style) { s.BreakInside = css.InsideAvoid }
	res := runWith(t, doc(nestedRowTable(2, avoid)), Options{Page: page(4, 4), BrowserRules: true})
	assertPixels(t, res, 1, `
		BB__
		BB__
		____
		____`)
	assertPixels(t, res, 2, `
		RR__
		RR__
		RR__
		RR__`)
	res = runWith(t, doc(nestedRowTable(3, avoid)), Options{Page: page(4, 4), BrowserRules: true})
	if len(res.Pages) != 3 {
		t.Fatalf("%d pages, want 3: the blue line, then the red row moved and broken", len(res.Pages))
	}
	assertPixels(t, res, 3, `
		RR__
		RR__
		____
		____`)
}

// TestTableSplit_NestedHeaderRepeats paints the header row of a nested
// table at the top of every page its body breaks onto, the body's lines
// below it, as Writer and Chromium repeat it.
func TestTableSplit_NestedHeaderRepeats(t *testing.T) {
	cell := mods(fg(red), valign(css.AlignTop))
	tall := td(cell, "a")
	for range 2 {
		tall.Children = append(tall.Children, br(sty()), txt(sty(fg(red)), "a"))
	}
	nested := td(nil, "")
	nested.Children = []*Node{table(nil, thead(nil, tr(nil, td(mods(fg(blue), valign(css.AlignTop)), "b"))), tbody(nil, tr(nil, tall)))}
	root := doc(deep(table(nil, tr(nil, nested)), font(2), wpBreaks))
	for _, browser := range []bool{true, false} {
		res := runWith(t, root, Options{Page: page(4, 4), BrowserRules: browser})
		if len(res.Pages) != 3 {
			t.Fatalf("browser %v: %d pages, want 3: the header over one line on each", browser, len(res.Pages))
		}
		for p := 1; p <= 3; p++ {
			assertPixels(t, res, p, `
				BB__
				BB__
				RR__
				RR__`)
		}
	}
}

// pagesGrid returns the pixel rows of the first n pages of res, one after
// the other, black read as black whatever its shade.
func pagesGrid(t *testing.T, res *Result, n int) string {
	t.Helper()
	if len(res.Pages) < n {
		t.Fatalf("%d pages, want at least %d", len(res.Pages), n)
	}
	var rows string
	for i := range n {
		rows += "\n" + strings.Join(grid(render(t, res, i+1)), "\n")
	}
	return strings.ReplaceAll(rows[1:], "B", "K")
}

// TestTableSplit_NestedClonedBorders draws the borders of a nested cell
// that a page cut breaks whole on each page when it clones its
// decorations, as Writer and Word close a split cell, and leaves them
// open when it slices them, as Chromium does.
func TestTableSplit_NestedClonedBorders(t *testing.T) {
	clone := func(s *css.Style) { s.BoxDecorationBreak = css.DecorationCloneAll }
	nested := func(tm, cm []func(*css.Style)) *Node {
		c := td(append(mods(border(1, css.Solid, black), fg(red), valign(css.AlignTop)), cm...), "a")
		c.Children = append(c.Children, br(sty()), txt(sty(fg(red)), "a"), br(sty()), txt(sty(fg(red)), "a"))
		outer := td(nil, "")
		outer.Children = []*Node{table(tm, tr(nil, c))}
		return doc(deep(table(nil, tr(nil, outer)), font(2), wpBreaks))
	}
	cloned := `
		KKKK____
		KRRK____
		KRRK____
		KKKK____
		KKKK____
		KRRK____
		KRRK____
		KKKK____`
	tests := []struct {
		name string
		root *Node
		want string
	}{
		{"separated", nested(nil, mods(clone)), cloned},
		{"collapsed", nested(mods(collapse, clone), nil), cloned},
		{"sliced", nested(nil, nil), `
			KKKK____
			KRRK____
			KRRK____
			K__K____
			KRRK____
			KRRK____
			KRRK____
			KRRK____`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pagesGrid(t, run(t, tt.root, page(8, 4)), 2)
			if got != normalize(tt.want) {
				t.Errorf("pixels:\n%s\nwant:\n%s", got, normalize(tt.want))
			}
		})
	}
}

// TestTableSplit_ClonedPieceEnds closes the piece of a split row of cells
// that clone their decorations right below the line each keeps, rather
// than at the page's end, top-level and nested alike, as Writer and Word
// draw it: a cell of three lines on a page of two and a half.
func TestTableSplit_ClonedPieceEnds(t *testing.T) {
	clone := func(s *css.Style) { s.BoxDecorationBreak = css.DecorationCloneAll }
	cell := func() *Node {
		c := td(mods(border(1, css.Solid, black), fg(red), valign(css.AlignTop), clone), "a")
		c.Children = append(c.Children, br(sty()), txt(sty(fg(red)), "a"), br(sty()), txt(sty(fg(red)), "a"))
		return c
	}
	outer := td(nil, "")
	outer.Children = []*Node{table(nil, tr(nil, cell()))}
	want := `
		KKKK____
		KRRK____
		KRRK____
		KKKK____
		________`
	for name, root := range map[string]*Node{
		"top":    doc(deep(table(nil, tr(nil, cell())), font(2), wpBreaks)),
		"nested": doc(deep(table(nil, tr(nil, outer)), font(2), wpBreaks)),
	} {
		t.Run(name, func(t *testing.T) {
			got := pagesGrid(t, run(t, root, page(8, 5)), 1)
			if got != normalize(want) {
				t.Errorf("pixels:\n%s\nwant:\n%s", got, normalize(want))
			}
		})
	}
}

// TestTableSplit_NestedTallKeptRow breaks a row of a nested table that
// avoids a break inside it and is taller than a page where it stands
// under Writer's rules, and moves one that fits a page whole, as Writer
// prints them.
func TestTableSplit_NestedTallKeptRow(t *testing.T) {
	avoid := func(s *css.Style) { s.BreakInside = css.InsideAvoid }
	res := runWith(t, doc(nestedRowTable(3, avoid)), Options{Page: page(4, 4)})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2: the blue line and a red one, then two red", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		BB__
		BB__
		RR__
		RR__`)
	res = runWith(t, doc(nestedRowTable(2, avoid)), Options{Page: page(4, 4)})
	assertPixels(t, res, 1, `
		BB__
		BB__
		____
		____`)
}

// TestTableSplit_NestedSpanningCellLines breaks a nested cell that spans
// two rows between its lines at the page's end, its next lines starting
// the next page beside the second row, which grows to hold them, as
// Chromium prints it: no line straddles the cut.
func TestTableSplit_NestedSpanningCellLines(t *testing.T) {
	span := td(mods(fg(red), valign(css.AlignTop)), "a")
	for range 3 {
		span.Children = append(span.Children, br(sty()), txt(sty(fg(red)), "a"))
	}
	spans(span, 1, 2)
	blue := func() *Node { return td(mods(fg(blue), valign(css.AlignTop)), "b") }
	nested := td(nil, "")
	nested.Children = []*Node{table(nil, tr(nil, blue(), span), tr(nil, blue()))}
	root := doc(deep(table(nil, tr(nil, nested)), font(2), wpBreaks))
	res := runWith(t, root, Options{Page: page(4, 5), BrowserRules: true})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		BBRR
		BBRR
		__RR
		__RR
		____`)
	assertPixels(t, res, 2, `
		BBRR
		BBRR
		__RR
		__RR
		____`)
}

// spanTable is a table of two rows, a blue line in the first cell of
// each, beside a red cell of n lines that spans both, every line 2 units
// tall.
func spanTable(n int, m ...func(*css.Style)) *Node {
	span := td(mods(fg(red), valign(css.AlignTop)), "a")
	for range n - 1 {
		span.Children = append(span.Children, br(sty()), txt(sty(fg(red)), "a"))
	}
	spans(span, 1, 2)
	blue := func() *Node { return td(mods(fg(blue), valign(css.AlignTop)), "b") }
	return doc(deep(table(nil, tr(nil, blue(), span), tr(nil, blue())), append([]func(*css.Style){font(2), wpBreaks}, m...)...))
}

// TestTableRows_SpanExcessToLastRow gives the height the rows of a cell
// spanning them lack to the last row under Writer's and Word's rules, the
// first row as tall as its own line, and shares it among them under
// Chromium's.
func TestTableRows_SpanExcessToLastRow(t *testing.T) {
	word := func(s *css.Style) { s.WordRules = 15 }
	res := runWith(t, spanTable(4, word), Options{Page: page(4, 10)})
	assertPixels(t, res, 1, `
		BBRR
		BBRR
		BBRR
		BBRR
		__RR
		__RR
		__RR
		__RR
		____
		____`)
	res = runWith(t, spanTable(4), Options{Page: page(4, 10)})
	assertPixels(t, res, 1, `
		BBRR
		BBRR
		BBRR
		BBRR
		__RR
		__RR
		__RR
		__RR
		____
		____`)
	res = runWith(t, spanTable(4), Options{Page: page(4, 10), BrowserRules: true})
	assertPixels(t, res, 1, `
		BBRR
		BBRR
		__RR
		__RR
		BBRR
		BBRR
		__RR
		__RR
		____
		____`)
}

// TestTableSplit_SpanningCellCut breaks a cell spanning two rows between
// its lines where a page cuts it, the rows beside it staying where they
// stand: under Writer's rules the last row grows to hold the lines that
// move to the next page, under Chromium's the rows keep their heights.
func TestTableSplit_SpanningCellCut(t *testing.T) {
	res := runWith(t, spanTable(4), Options{Page: page(4, 5)})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		BBRR
		BBRR
		BBRR
		BBRR
		____`)
	assertPixels(t, res, 2, `
		__RR
		__RR
		__RR
		__RR
		____`)
	res = runWith(t, spanTable(4), Options{Page: page(4, 5), BrowserRules: true})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		BBRR
		BBRR
		__RR
		__RR
		____`)
	assertPixels(t, res, 2, `
		BBRR
		BBRR
		__RR
		__RR
		____`)
}

// TestTableSplit_SpanningCellClonedEdges closes a cell spanning rows with
// its bottom border below the lines it keeps above a page cut and opens it
// with its top border on the next page when it clones its decorations, as
// Writer draws it; a sliced one draws neither.
func TestTableSplit_SpanningCellClonedEdges(t *testing.T) {
	clone := func(s *css.Style) { s.BoxDecorationBreak = css.DecorationCloneAll }
	build := func(m ...func(*css.Style)) *Node {
		span := td(mods(append([]func(*css.Style){border(1, css.Solid, black), fg(red), valign(css.AlignTop)}, m...)...), "a")
		for range 3 {
			span.Children = append(span.Children, br(sty()), txt(sty(fg(red)), "a"))
		}
		spans(span, 1, 2)
		b := func() *Node { return td(mods(fg(blue), valign(css.AlignTop)), "b") }
		return doc(deep(table(nil, tr(nil, b(), span), tr(nil, b())), font(2), wpBreaks))
	}
	res := runWith(t, build(clone), Options{Page: page(6, 8)})
	assertPixels(t, res, 1, `
		BBKKKK
		BBKRRK
		BBKRRK
		BBKRRK
		__KRRK
		__KRRK
		__KRRK
		__KKKK`)
	assertPixels(t, res, 2, `
		__KKKK
		__KRRK
		__KRRK
		__KKKK
		______
		______
		______
		______`)
}

// TestTableSplit_NestedSpanningCellOverflows keeps the rows a nested cell
// spans at their heights when a page break cuts the cell under Chromium's
// rules, the lines the break moves overflowing its last row, and grows
// the last row to hold them under Writer's.
func TestTableSplit_NestedSpanningCellOverflows(t *testing.T) {
	span := td(mods(fg(red), valign(css.AlignTop)), "a")
	for range 6 {
		span.Children = append(span.Children, br(sty()), txt(sty(fg(red)), "a"))
	}
	spans(span, 1, 2)
	blue := func() *Node { return td(mods(fg(blue), valign(css.AlignTop)), "b") }
	nested := td(nil, "")
	nested.Children = []*Node{table(nil, tr(nil, blue(), span), tr(nil, blue()))}
	root := doc(deep(table(nil, tr(nil, nested)), font(3), wpBreaks))
	// over returns how far the spanning cell's content runs past its
	// content box.
	over := func(o Options) float64 {
		var c *box
		var walk func(b *box, depth int)
		walk = func(b *box, depth int) {
			if b.tpart == partTable && b.tdata != nil {
				if depth > 0 {
					for _, k := range b.tdata.cells {
						if k.cell.rowSpan > 1 {
							c = k
						}
					}
				}
				depth++
			}
			for _, k := range b.kids {
				walk(k, depth)
			}
		}
		walk(boxesWith(t, root, o), 0)
		if c == nil {
			t.Fatal("no spanning cell")
		}
		end := 0.0
		wholeSpans(c, func(_, y1 float64) { end = max(end, y1) }, 0)
		return end - (c.contentY() + c.h)
	}
	if d := over(Options{Page: page(4, 11), BrowserRules: true}); d < -eps {
		t.Errorf("Chromium's rules: content %v past the cell, want at or past its bottom: the rows keep their heights", d)
	}
	if d := over(Options{Page: page(4, 11)}); d > eps {
		t.Errorf("Writer's rules: content %v past the cell, want inside", d)
	}
}

// TestTableSplit_TallKeptRowStartsInPlace breaks a top-level row that
// avoids a break inside it and is taller than a page where it stands
// under Writer's rules when the page holds at most one line fewer of it
// than the next would, and moves it to the next page first otherwise.
func TestTableSplit_TallKeptRowStartsInPlace(t *testing.T) {
	build := func(above int) *Node {
		cell := td(mods(fg(red), valign(css.AlignTop)), "a")
		for range 11 {
			cell.Children = append(cell.Children, br(sty()), txt(sty(fg(red)), "a"))
		}
		kids := []*Node{}
		for range above {
			kids = append(kids, el(sty(fg(blue)), txt(sty(fg(blue)), "b")))
		}
		avoid := func(s *css.Style) { s.BreakInside = css.InsideAvoid }
		kids = append(kids, table(nil, tr(mods(avoid), cell)))
		return doc(deep(el(sty(), kids...), font(2), wpBreaks))
	}
	res := runWith(t, build(1), Options{Page: page(4, 10)})
	assertPixels(t, res, 1, `
		BB__
		BB__
		RR__
		RR__
		RR__
		RR__
		RR__
		RR__
		RR__
		RR__`)
	res = runWith(t, build(2), Options{Page: page(4, 10)})
	assertPixels(t, res, 1, `
		BB__
		BB__
		BB__
		BB__
		____
		____
		____
		____
		____
		____`)
}

// TestTableSplit_NestedClonedSpanCloses records the cut of a nested cell
// spanning two rows that clones its decorations where a page's end breaks
// it, so that it closes there and opens on the next page
// ([painter.spanFragments]), as Word prints it; a cell that slices them
// stays one box.
func TestTableSplit_NestedClonedSpanCloses(t *testing.T) {
	for _, clone := range []bool{false, true} {
		span := td(mods(fg(red), valign(css.AlignTop)), "a")
		for range 11 {
			span.Children = append(span.Children, br(sty()), txt(sty(fg(red)), "a"))
		}
		spans(span, 1, 2)
		blue := func() *Node { return td(mods(fg(blue), valign(css.AlignTop)), "b") }
		inner := table(mods(collapse, func(s *css.Style) {
			if clone {
				s.BoxDecorationBreak = css.DecorationCloneAll
			}
		}), tr(nil, blue(), span), tr(nil, blue()))
		nested := td(nil, "")
		nested.Children = []*Node{inner}
		rb := boxes(t, doc(deep(table(nil, tr(nil, nested)), font(2), wpBreaks, func(s *css.Style) { s.WordRules = 15 })), page(8, 16))
		var tables []*tableData
		var walk func(*box)
		walk = func(b *box) {
			if b.tdata != nil && (len(tables) == 0 || tables[len(tables)-1] != b.tdata) {
				tables = append(tables, b.tdata)
			}
			for _, k := range b.kids {
				walk(k)
			}
		}
		walk(rb)
		if len(tables) != 2 {
			t.Fatalf("%d tables, want 2", len(tables))
		}
		td := tables[1]
		cuts := 0
		for _, c := range td.cells {
			if c.cell.rowSpan == 2 {
				cuts = len(c.cell.cuts)
			}
		}
		if (cuts > 0) != clone {
			t.Errorf("clone %v: span cut %d times, want cuts %v", clone, cuts, clone)
		}
	}
}
