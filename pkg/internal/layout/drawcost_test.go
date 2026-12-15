package layout

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// heapNoise is what the live heap moves by between two readings with
// nothing allocated in between: a measurement compares above it.
const heapNoise = 4 << 10

// liveHeap returns the bytes the live objects hold, after a collection.
func liveHeap() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// costShapes are documents of many small boxes of one kind each.
func costShapes() map[string]func() *Node {
	const n = 10_000
	red := css.Color{R: 1, A: 1}
	repeat := func(st *css.Style, kid func() *Node) *Node {
		root := el(sty())
		for range n {
			var kids []*Node
			if kid != nil {
				kids = append(kids, kid())
			}
			root.Children = append(root.Children, el(st, kids...))
		}
		return root
	}
	return map[string]func() *Node{
		"empty blocks": func() *Node { return repeat(sty(height(2)), nil) },
		"paragraphs of a word": func() *Node {
			st := sty()
			return repeat(st, func() *Node { return txt(st, "alpha") })
		},
		"bordered paragraphs on a background": func() *Node {
			st := sty(border(1, css.Solid, red), bg(css.Color{B: 1, A: 1}))
			return repeat(st, func() *Node { return txt(st, "alpha") })
		},
		"a column of one-word lines": func() *Node {
			st := sty()
			return el(sty(width(1)), txt(st, strings.TrimSpace(strings.Repeat("a bb ", n/2))))
		},
		"bordered table cells": func() *Node {
			var rows []*Node
			for range n / 4 {
				var cells []*Node
				for range 4 {
					cs := sty(display(css.TableCell), border(1, css.Solid, red))
					cells = append(cells, part(css.TableCell, []func(*css.Style){border(1, css.Solid, red)}, txt(cs, "r c")))
				}
				rows = append(rows, tr(nil, cells...))
			}
			return el(sty(), table(nil, rows...))
		},
	}
}

// TestBoxCostCoversABox holds [boxCost] to what a box holds once block
// flow has laid it out: what the engine holds then, its boxes, their line
// boxes and inline state, their shaped text and glyphs, stays within what
// it charged.
func TestBoxCostCoversABox(t *testing.T) {
	fonts := ahem(t)
	for name, mk := range costShapes() {
		root := mk()
		ShareStyles(context.Background(), root, nil)
		ctx, b, done := limits.WithBudget(context.Background(), models.Limits{})
		pb := page(400, 600)
		before := liveHeap()
		e, rb, err := layoutFlow(ctx, root, fonts, Options{Page: pb}, pb, nil, nil, css.HorizontalTB)
		if err != nil {
			t.Fatal(err)
		}
		if held, charged := liveHeap()-before, b.Held(); held > charged+heapNoise {
			t.Errorf("%s: %d boxes hold %d bytes after block flow, %d a box, past the %d charged", name, e.boxes, held, held/int64(e.boxes), charged)
		}
		runtime.KeepAlive(rb)
		e.release()
		done()
	}
}

// TestDisplayCostCoversTheList holds [ditemCost] and the fragment costs
// to what painting adds: the display list of each document holds no more
// than the engine charged for it.
func TestDisplayCostCoversTheList(t *testing.T) {
	fonts := ahem(t)
	for name, mk := range costShapes() {
		root := mk()
		ShareStyles(context.Background(), root, nil)
		ctx, _, done := limits.WithBudget(context.Background(), models.Limits{})
		pb := page(400, 600)
		e, rb, err := layoutFlow(ctx, root, fonts, Options{Page: pb}, pb, nil, nil, css.HorizontalTB)
		if err != nil {
			t.Fatal(err)
		}
		before := liveHeap()
		disp, _, _ := e.paint(rb)
		e.settleDrawn(disp)
		if held := liveHeap() - before; held > e.drawn+heapNoise {
			t.Errorf("%s: the display list holds %d bytes, past the %d charged", name, held, e.drawn)
		}
		if e.drawn != displayCost(disp) {
			t.Errorf("%s: %d charged for a display list of %d", name, e.drawn, displayCost(disp))
		}
		runtime.KeepAlive(disp)
		e.release()
		done()
	}
}

// TestPaint_ChargesAsItPaints pins the charge of the display list as the
// painter emits it: a block of 2,000 lines, each cutting 40 nested
// bordered inline boxes, paints 80,000 border fragments. Under a budget
// that holds the layout and a tenth of its list, the painter is refused
// once the list it holds passes the budget and stops at the next line,
// rather than painting the whole list before the layout charges it.
func TestPaint_ChargesAsItPaints(t *testing.T) {
	fonts := ahem(t)
	red := css.Color{R: 1, A: 1}
	doc := func() *Node {
		var n *Node = txt(inlineSty(), strings.Repeat("a ", 2000))
		for range 40 {
			n = el(inlineSty(border(1, css.Solid, red)), n)
		}
		root := el(sty(width(20)), n)
		ShareStyles(context.Background(), root, nil)
		return root
	}
	pb := page(400, 600)
	lay := func(l models.Limits) (*engine, *ditem, int64) {
		ctx, b, done := limits.WithBudget(context.Background(), l)
		t.Cleanup(done)
		e, rb, err := layoutFlow(ctx, doc(), fonts, Options{Page: pb}, pb, nil, nil, css.HorizontalTB)
		if err != nil {
			t.Fatal(err)
		}
		laid := b.Held()
		disp, _, _ := e.paint(rb)
		return e, disp, laid
	}
	e, disp, laid := lay(models.Limits{})
	whole := displayCost(disp)
	e.release()
	e, disp, _ = lay(models.Limits{MaxConvertMemoryBytes: laid + whole/10})
	defer e.release()
	if !errors.Is(e.err, limits.ErrMemoryBudget) {
		t.Fatalf("painting a list of %d bytes past a budget for %d: %v, want the budget's refusal", whole, whole/10, e.err)
	}
	if got := displayCost(disp); got > whole/5 {
		t.Errorf("the refused painter holds a list of %d bytes, want at most a fifth of the whole %d", got, whole)
	}
}

func TestSettleDrawn_GivesBackWhatTheListDoesNotHold(t *testing.T) {
	ctx, b, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	e := newEngine(ctx, ahem(t), Options{}, 100, 100)
	e.chargeDrawn(10_000)
	d := &ditem{group: true}
	e.settleDrawn(d)
	if e.drawn != ditemCost || e.held != ditemCost || b.Held() != ditemCost {
		t.Errorf("after settling an empty list, drawn %d, held %d, budget %d, want %d", e.drawn, e.held, b.Held(), ditemCost)
	}
	e.release()
	if b.Held() != 0 {
		t.Errorf("the budget holds %d bytes once the engine is released", b.Held())
	}
}

// TestAssemble_ChargesThePagesCopies checks that the copies the assembly
// of the pages makes are charged as it makes them: the fragments of a
// fixed box repeated on every page, and boxes taller than many pages
// copied on each. The same document on one page charges the rest.
func TestAssemble_ChargesThePagesCopies(t *testing.T) {
	const pages = 50
	red := css.Color{R: 1, A: 1}
	docs := []struct {
		name string
		root func(pages int) *Node
		// copies is what the copies of the document on pages pages
		// hold past those of its one-page form.
		copies int64
	}{
		{"a fixed box", func(pages int) *Node {
			fixed := el(sty(width(40), func(s *css.Style) { s.Position = css.Fixed; s.Top = css.Pts(0) }))
			for range 2000 {
				fixed.Children = append(fixed.Children, square(1, 1, red, display(css.InlineBlock)))
			}
			return doc(fixed, square(10, float64(40*pages), css.Color{}))
		}, (pages - 1) * 2000 * leafCopyCost},
		{"tall boxes", func(pages int) *Node {
			var boxes []*Node
			for range 200 {
				boxes = append(boxes, square(1, float64(40*pages), red, abs(0, auto, auto, 0)))
			}
			return doc(boxes...)
		}, (pages - 1) * 200 * leafCopyCost},
	}
	fonts := ahem(t)
	peak := func(t *testing.T, root *Node) int64 {
		t.Helper()
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		res, err := Layout(ctx, root, fonts, Options{Page: page(40, 40), MaxPages: 2 * pages})
		if err != nil {
			t.Fatal(err)
		}
		res.Release()
		return mem.Peak()
	}
	for _, d := range docs {
		t.Run(d.name, func(t *testing.T) {
			one, many := peak(t, d.root(1)), peak(t, d.root(pages))
			if many-one < d.copies {
				t.Errorf("the layout of %d pages peaked at %d bytes charged, %d past one page, under the %d its pages' copies hold", pages, many, many-one, d.copies)
			}
		})
	}
}
