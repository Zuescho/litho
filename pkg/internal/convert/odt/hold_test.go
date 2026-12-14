package odt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// treeShapes returns the bodies of documents whose trees the builder holds
// until they are laid out: plain paragraphs, paragraphs of a link and a
// tab, whose link node holds a style of its own, and paragraphs of twenty
// spans each of their own text style.
func treeShapes(n int) map[string]doc {
	var plain, links, spans, auto, items strings.Builder
	for i := range n {
		fmt.Fprintf(&plain, `<text:p>Paragraph %d of the body</text:p>`, i)
		fmt.Fprintf(&links, `<text:p>Para %d <text:a xlink:type="simple" xlink:href="https://example.com/%d">link</text:a><text:tab/>end</text:p>`, i, i)
	}
	for i := range n / 20 {
		spans.WriteString(`<text:p>`)
		for j := range 20 {
			k := i*20 + j
			fmt.Fprintf(&spans, `<text:span text:style-name="T%d">s%d </text:span>`, k, k)
			fmt.Fprintf(&auto, `<style:style style:name="T%d" style:family="text"><style:text-properties fo:color="#%06x"/></style:style>`, k, k)
		}
		spans.WriteString(`</text:p>`)
	}
	items.WriteString(`<text:list text:style-name="L1">`)
	for i := range n {
		fmt.Fprintf(&items, `<text:list-item><text:p>Item %d</text:p></text:list-item>`, i)
	}
	items.WriteString(`</text:list>`)
	return map[string]doc{
		"list items": {body: items.String(), contentAuto: `<text:list-style style:name="L1"><text:list-level-style-bullet text:level="1" text:bullet-char="•">` +
			`<style:list-level-properties text:list-level-position-and-space-mode="label-alignment"><style:list-level-label-alignment text:label-followed-by="space"/></style:list-level-properties>` +
			`</text:list-level-style-bullet></text:list-style>`},
		"plain": {body: plain.String()},
		"links": {body: links.String()},
		"spans": {body: spans.String(), contentAuto: auto.String()},
	}
}

// liveHeap returns the bytes the live objects hold after a collection.
func liveHeap() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc) // fits int64: a heap is far below 2^63 bytes
}

// TestTreeHold_CoversTheTree holds [treeNodeCost] and the style charges of
// [treeHold] to what the tree holds: the live heap the builder adds while
// it builds each document stays within what it charged.
func TestTreeHold_CoversTheTree(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's shadow memory is no measure of the heap")
	}
	const heapNoise = 1 << 20
	for name, d := range treeShapes(20_000) {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		b := newTestBuilder(t, d)
		b.ctx = ctx
		body := odfBody(b)
		before := liveHeap()
		b.holdTree()
		root, _ := b.document(body)
		held, charged := liveHeap()-before, mem.Held()
		if b.err != nil {
			t.Fatal(b.err)
		}
		if held > charged+heapNoise {
			t.Errorf("%s: %d nodes hold %d bytes, %d a node, past the %d charged", name, b.nodes, held, held/int64(b.nodes), charged)
		}
		runtime.KeepAlive(root)
		b.releaseTree()
		if mem.Held() != 0 {
			t.Errorf("%s: %d bytes still held after the tree's release", name, mem.Held())
		}
		done()
	}
}

// TestConvert_ChargesTheTreeAsItIsBuilt refuses a document whose tree
// passes the budget while the tree is built, its nodes and styles charged
// as they are made, not once the layout holds them.
func TestConvert_ChargesTheTreeAsItIsBuilt(t *testing.T) {
	data := treeShapes(20_000)["links"].pack(t)
	const budget = 96 << 20
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
	defer done()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Convert(ctx, bytes.NewReader(data), fixtureFonts(t), office.Options{})
	runtime.ReadMemStats(&after)
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Fatalf("Convert: %v, want the budget's refusal", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 2*budget {
		t.Errorf("allocated %d MiB before the refusal", got>>20)
	}
}
