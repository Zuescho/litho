package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestLinesPlaced reports each line box of the counted blocks, in tree
// order, with its page, its baseline and the page area's left edge, and
// none of a block left out. The widows of the first block move two of its
// lines to the second page.
func TestLinesPlaced(t *testing.T) {
	counted := el(sty(), txt(inlineSty(), "aa aa aa aa"))
	skipped := el(sty(), txt(inlineSty(), "bb"))
	last := el(sty(), txt(inlineSty(), "cc"))
	pb := page(20, 30)
	pb.Width += px(5)
	pb.Margin[3] = px(5)
	var got []NumberedLine
	runWith(t, el(sty(), counted, skipped, last), Options{
		Page:        pb,
		CountLines:  map[*Node]bool{counted: true, last: true},
		LinesPlaced: func(lines []NumberedLine) { got = lines },
	})
	want := []struct {
		n        *Node
		page     int
		baseline float64
	}{{counted, 0, 8}, {counted, 0, 18}, {counted, 1, 8}, {counted, 1, 18}, {last, 2, 8}}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Node != w.n || g.Page != w.page || !near(g.Baseline, px(w.baseline)) || !near(g.Left, px(5)) || !near(g.Right, px(25)) {
			t.Errorf("line %d = page %d baseline %.2f left %.2f, want page %d baseline %.2f left %.2f", i, g.Page, g.Baseline, g.Left, w.page, px(w.baseline), px(5))
		}
	}
}

// TestLinesPlaced_Columns gives a line in the second column of a
// multi-column block the left edge of that column.
func TestLinesPlaced_Columns(t *testing.T) {
	counted := el(sty(), txt(inlineSty(), "aa aa aa aa"))
	cols := el(sty(func(s *css.Style) {
		s.Columns.Count = 2
		s.ColumnGap = css.Pts(px(10))
		s.Height = css.Pts(px(20))
	}), counted)
	var got []NumberedLine
	runWith(t, el(sty(), cols), Options{
		Page:        page(50, 100),
		CountLines:  map[*Node]bool{counted: true},
		LinesPlaced: func(lines []NumberedLine) { got = lines },
	})
	want := []float64{0, 0, 30, 30}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if !near(got[i].Left, px(w)) || !near(got[i].Right, px(w+20)) {
			t.Errorf("line %d edges %.2f-%.2f, want %.2f-%.2f", i, got[i].Left, got[i].Right, px(w), px(w+20))
		}
	}
}
