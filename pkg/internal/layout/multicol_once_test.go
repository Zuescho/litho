package layout

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// onceDoc builds multi-column documents of numbered words for
// [TestMulticol_EveryWordOnce], recording every word it writes.
type onceDoc struct {
	words []string
}

// text returns n words of prefix, numbered, and records them.
func (d *onceDoc) text(prefix string, n int) string {
	ws := make([]string, n)
	for i := range ws {
		ws[i] = fmt.Sprintf("%s%03d", prefix, i)
	}
	d.words = append(d.words, ws...)
	return strings.Join(ws, " ")
}

// para returns a block of n words of prefix, changed by mods.
func (d *onceDoc) para(prefix string, n int, mods ...func(*css.Style)) *Node {
	st := sty(mods...)
	return el(st, txt(st, d.text(prefix, n)))
}

// TestMulticol_EveryWordOnce lays out generated multi-column documents
// whose column sets meet the end of a page at every offset: two to four
// columns, a spanner or other content before the columns, and paragraphs
// that avoid breaks, floats and tables in the columns. Every word of the
// source is drawn exactly once, and no two runs of text of a page overlap.
func TestMulticol_EveryWordOnce(t *testing.T) {
	t.Parallel()
	span := func(s *css.Style) { s.Columns.SpanAll = true }
	avoid := func(s *css.Style) { s.BreakInside = css.InsideAvoid }
	cols := func(n int) func(*css.Style) {
		return func(s *css.Style) { s.Columns.Count = n; s.ColumnGap = css.Pts(px(10)) }
	}
	floatLeft := func(s *css.Style) { s.Float = css.FloatLeft; s.Width = css.Pts(px(40)) }
	cell := func(s *css.Style) { s.Display = css.TableCell }
	tableRow := func(s *css.Style) { s.Display = css.TableRow }
	table := func(s *css.Style) { s.Display = css.Table }
	variants := []struct {
		name  string
		build func(d *onceDoc, n, k int) *Node
	}{
		{"spanner", func(d *onceDoc, n, k int) *Node {
			return doc(el(sty(cols(n)), d.para("a", k), d.para("h", 1, span), d.para("b", 24)))
		}},
		{"spanner before avoid", func(d *onceDoc, n, k int) *Node {
			return doc(el(sty(cols(n)), d.para("a", k), d.para("h", 1, span), d.para("b", 4, avoid), d.para("c", 20)))
		}},
		{"two spanners", func(d *onceDoc, n, k int) *Node {
			return doc(el(sty(cols(n)), d.para("a", k), d.para("h", 1, span), d.para("b", 6), d.para("i", 1, span), d.para("c", 12)))
		}},
		{"float", func(d *onceDoc, n, k int) *Node {
			fl := sty(floatLeft)
			return doc(el(sty(cols(n)), d.para("a", k), d.para("h", 1, span),
				el(sty(), el(fl, txt(fl, d.text("f", 2))), txt(sty(), d.text("b", 24)))))
		}},
		{"table", func(d *onceDoc, n, k int) *Node {
			rows := make([]*Node, 4)
			for i := range rows {
				rows[i] = el(sty(tableRow), d.para(fmt.Sprintf("t%d", i), 1, cell))
			}
			return doc(el(sty(cols(n)), d.para("a", k), d.para("h", 1, span), el(sty(table), rows...), d.para("b", 12)))
		}},
		{"columns after content", func(d *onceDoc, n, k int) *Node {
			return doc(d.para("a", k), el(sty(cols(n)), d.para("b", 24)))
		}},
	}
	heights := []float64{61.37, 83.9, 97.2}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			for n := 2; n <= 4; n++ {
				for _, ph := range heights {
					for k := 1; k <= 40; k++ {
						d := &onceDoc{}
						root := v.build(d, n, k)
						res, err := Layout(context.Background(), root, ahem(t), Options{Page: page(200, ph)})
						if err != nil {
							t.Fatalf("%d columns, page %vpx, %d words: Layout: %v", n, ph, k, err)
						}
						if msg := placedOnce(res, d.words); msg != "" {
							t.Fatalf("%d columns, page %vpx, %d words: %s", n, ph, k, msg)
						}
					}
				}
			}
		})
	}
}

// placedOnce returns what is wrong with the text of res, which draws the
// Ahem words of want: a word drawn other than once, a word not in want, or
// two runs of one page that overlap; "" when nothing is.
func placedOnce(res *Result, want []string) string {
	count := make(map[string]int, len(want))
	for _, w := range want {
		count[w] = 0
	}
	type rect struct {
		x0, x1, y0, y1 float64
		text           string
	}
	for p := range res.Pages {
		var rs []rect
		for _, r := range texts(res, p+1) {
			s := strings.TrimRight(r.text, " ")
			for _, w := range strings.Fields(s) {
				c, ok := count[w]
				if !ok {
					return fmt.Sprintf("page %d draws %q, not in the source", p+1, w)
				}
				count[w] = c + 1
			}
			// Ahem glyphs are em squares, ascent 0.8 em.
			em := r.run.Size
			rs = append(rs, rect{r.x, r.x + float64(float64(len(s))*em), r.y - 0.8*em, r.y + 0.2*em, s})
		}
		for i := range rs {
			for j := i + 1; j < len(rs); j++ {
				a, b := rs[i], rs[j]
				if a.x0 < b.x1-0.01 && b.x0 < a.x1-0.01 && a.y0 < b.y1-0.01 && b.y0 < a.y1-0.01 {
					return fmt.Sprintf("page %d: %q overlaps %q", p+1, a.text, b.text)
				}
			}
		}
	}
	for _, w := range want {
		if c := count[w]; c != 1 {
			return fmt.Sprintf("%q drawn %d times", w, c)
		}
	}
	return ""
}
