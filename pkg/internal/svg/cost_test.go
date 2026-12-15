package svg

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func liveHeap() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// TestTreeCostCoversTheTree holds [treeCost] to what a parsed drawing
// holds on the heap once drawn at its default size, its rendering aside,
// which the page that holds it charges: a drawing of many small elements
// of each kind weighs no more than the two charges.
func TestTreeCostCoversTheTree(t *testing.T) {
	const n = 20_000
	for _, unit := range []string{
		"<g/>",
		"<g></g>\n",
		`<rect x="1" y="2" width="3" height="4"/>`,
		`<rect a="1" b="2" c="3" d="4" e="5"/>`,
		"<text>hello</text>",
		"<g><g><g/></g></g>",
		`<path d="M0 0 L1 1"/>`,
		`<circle r="1" style="fill:red;stroke:blue"/>`,
		"<rect a b c d e f g h i j k l m n o p q/>",
		`<use href="#a"/>`,
		"<!--x-->",
	} {
		src := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect id="a" width="1" height="1"/>` + strings.Repeat(unit, n) + "</svg>")
		before := liveHeap()
		d, err := Parse(context.Background(), src, Options{})
		if err != nil {
			t.Fatal(err)
		}
		held := liveHeap() - before
		drawn := typeset.ContentCost(d.Draw(context.Background(), typeset.Rect{Width: 7.5, Height: 7.5}))
		if charged := treeCost(src); held > charged+drawn {
			t.Errorf("%q: the drawing holds %d bytes, past the %d its tree is charged and the %d its rendering is", unit, held, charged, drawn)
		}
		runtime.KeepAlive(d)
		runtime.KeepAlive(src)
	}
}

// TestParse_ChargesTheTreeBeforeBuildingIt checks that a drawing whose
// tree would pass the budget is refused before the tree is built: a few
// megabytes of empty elements hold hundreds of megabytes of nodes.
func TestParse_ChargesTheTreeBeforeBuildingIt(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
	defer done()
	src := []byte(`<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat("<g/>", 100_000) + "</svg>")
	before := liveHeap()
	d, err := Parse(ctx, src, Options{})
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Fatalf("Parse of 100,000 elements under 8 MiB = %v, want the budget's error", err)
	}
	if held := liveHeap() - before; held > 8<<20 {
		t.Errorf("the refused parse holds %d bytes", held)
	}
	if mem.Held() != 0 {
		t.Errorf("the refused charge holds %d bytes", mem.Held())
	}
	runtime.KeepAlive(d)
}

// TestParse_GivesBackTheItemsOfShapedText checks that the drawing's text,
// shaped into a paragraph whose script changes at every character, keeps
// no charge for the paragraph's items once its line is read: 800
// characters in 600 items charge 384 items past those their characters
// pay for, 196,608 bytes, which the drawing gives back.
func TestParse_GivesBackTheItemsOfShapedText(t *testing.T) {
	held := func(s string) int64 {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		d, err := Parse(ctx, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><text>`+s+`</text></svg>`), Options{Fonts: ahem(t)})
		if err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(d)
		return mem.Held()
	}
	latin, mixed := held(strings.Repeat("abcd", 200)), held(strings.Repeat("a中1あ", 200))
	if items := int64(384 * 512); mixed-latin >= items {
		t.Errorf("the drawing of mixed scripts holds %d bytes, %d past the same length of Latin, the items' %d kept", mixed, mixed-latin, items)
	}
}
