package layout

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
)

// strutCell lays out a table whose one cell holds lines of text, a block
// of lines, a block holding a block of lines and more lines, and returns
// the cell.
func strutCell(t *testing.T) *box {
	t.Helper()
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("a ", n)) }
	inner := el(sty(), txt(sty(), words(6)))
	outer := el(sty(), txt(sty(), words(3)), el(sty(), txt(sty(), words(5))), txt(sty(), words(2)))
	cell := td(mods(width(10)), "")
	cell.Children = []*Node{txt(sty(), words(4)), inner, outer, txt(sty(), words(3))}
	root := doc(deep(table(nil, tr(nil, cell)), font(10)))
	return tableOf(t, root, page(20, 10000)).cells[0]
}

// flowPositions lists the vertical positions and heights b's content holds,
// in tree order.
func flowPositions(b *box) []float64 {
	out := []float64{b.y, b.h}
	for _, l := range b.lines {
		out = append(out, l.y)
	}
	for _, k := range b.kids {
		if k.inline {
			out = append(out, k.anchorY)
			continue
		}
		out = append(out, flowPositions(k)...)
	}
	return out
}

// TestInsertStruts_OneByOne opens runs of gaps in a cell in one pass and
// gets the positions the gaps opened one by one give: lines below a gap
// move by what the gaps above them open, blocks a gap crosses grow by it
// and take the gaps below their top in turn.
func TestInsertStruts_OneByOne(t *testing.T) {
	ref := strutCell(t)
	h := ref.h
	for _, tc := range []struct {
		name   string
		struts []cellStrut
	}{
		{"one", []cellStrut{{at: px(25), d: px(7)}}},
		{"two in one block", []cellStrut{{at: px(45), d: px(3)}, {at: px(78), d: px(11)}}},
		{"every line", nil},
		{"past the end", []cellStrut{{at: h + px(5), d: px(4)}, {at: h + px(30), d: px(2)}}},
		{"at the top", []cellStrut{{at: 0, d: px(9)}, {at: px(12), d: px(1.25)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			struts := tc.struts
			if struts == nil {
				// A gap at every line, each of a different height.
				moved := 0.0
				for i := range 20 {
					struts = append(struts, cellStrut{at: px(float64(10*i)) + moved, d: px(0.37 * float64(i+1))})
					moved += px(0.37 * float64(i+1))
				}
			}
			one, all := strutCell(t), strutCell(t)
			base := one.y
			for _, s := range struts {
				one.insertStrut(base+s.at, s.d, nil, 0)
			}
			all.insertStruts(base, struts)
			want, got := flowPositions(one), flowPositions(all)
			if len(want) != len(got) {
				t.Fatalf("%d positions, want %d", len(got), len(want))
			}
			for i := range want {
				if math.Abs(want[i]-got[i]) > 1e-9 {
					t.Errorf("position %d at %v, want %v", i, got[i], want[i])
				}
			}
		})
	}
}

// A cell holding a table and n paragraphs breaks across some n/4 pages,
// each break reading and moving the content around its cut and each line
// moving once: the work grows with n, not with n times the pages.
func TestSplitIndex_StepsGrowWithContent(t *testing.T) {
	steps := func(n int) (int, int) {
		cell := td(mods(width(100)), "")
		cell.Children = []*Node{table(nil, tr(nil, td(nil, "inner")))}
		for i := range n {
			cell.Children = append(cell.Children, el(sty(), txt(sty(), fmt.Sprintf("p%d", i))))
		}
		root := doc(deep(table(nil, tr(nil, cell)), font(10)))
		pb := page(200, 40)
		e := newEngine(context.Background(), ahem(t), Options{Page: pb, BrowserRules: true}, pb.Width, pb.Height)
		rb := e.generate(root)
		e.layoutRoot(rb)
		if e.err != nil {
			t.Fatalf("layout: %v", e.err)
		}
		return e.splitSteps, e.pageOf(rb.y + rb.h)
	}
	for _, n := range []int{500, 4000} {
		got, pages := steps(n)
		if pages < n/5 {
			t.Fatalf("%d paragraphs fill %d pages, want some %d", n, pages, n/4)
		}
		t.Logf("%d paragraphs, %d pages, %d steps", n, pages, got)
		if most := 16 * n; got > most || got == 0 {
			t.Errorf("%d paragraphs over %d pages cost %d steps, want 1 to %d", n, pages, got, most)
		}
	}
}
