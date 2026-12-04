package markdown

import (
	"context"
	"errors"
	"html/template"
	"runtime"
	"strings"
	"testing"

	md "github.com/gomarkdown/markdown"
	"github.com/gomarkdown/markdown/ast"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// mustRender renders src as Convert does, failing the test on error.
func mustRender(t testing.TB, src []byte) ([]byte, string) {
	t.Helper()
	body, title, err := render(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	return body, title
}

// sourceOnly returns the inserts of a template that calls toHTML on the
// source alone, its HTML body, with room for any number of calls.
func sourceOnly(body []byte) inserts {
	return inserts{source: part{html: template.HTML(body), size: 1}, max: 1 << 30} //nolint:gosec // test input
}

// liveHeap returns the bytes the live objects hold, after a collection.
func liveHeap() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// TestASTNodeCostCoversANode holds [astNodeCost] to what a node of the
// parsed Markdown tree holds on the heap, for documents of many small
// blocks and spans of each kind.
func TestASTNodeCostCoversANode(t *testing.T) {
	const n = 20_000
	for name, unit := range map[string]string{
		"paragraphs":  "word\n\n",
		"list items":  "- a\n",
		"headings":    "# h\n\n",
		"emphases":    "*a* ",
		"code spans":  "`x` ",
		"links":       "[a](b) ",
		"quotes":      "> q\n\n",
		"table rows":  "| a | b |\n",
		"fenced code": "```\nx\n```\n\n",
	} {
		src := []byte(strings.Repeat(unit, n))
		if name == "table rows" {
			src = []byte("| h | k |\n|---|---|\n" + string(src))
		}
		before := liveHeap()
		doc := md.Parse(src, nil)
		held := liveHeap() - before
		nodes := int64(0)
		ast.WalkFunc(doc, func(_ ast.Node, entering bool) ast.WalkStatus {
			if entering {
				nodes++
			}
			return ast.GoToNext
		})
		if per := held / nodes; per > astNodeCost {
			t.Errorf("%s: a node holds %d bytes, past astNodeCost, %d", name, per, astNodeCost)
		}
		runtime.KeepAlive(src)
		runtime.KeepAlive(doc)
	}
}

func TestRender_ChargesTheTreeThenTheBody(t *testing.T) {
	src := []byte(strings.Repeat("- a\n", 1000))
	ctx, mem, end := limits.WithBudget(context.Background(), limits.WithDefaults(models.Limits{MaxConvertMemoryBytes: 1 << 30}))
	defer end()
	body, _, err := render(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if mem.Held() != int64(len(body)) {
		t.Errorf("render holds %d bytes charged, want the body's %d", mem.Held(), len(body))
	}
	if mem.Peak() < 2000*astNodeCost {
		t.Errorf("render peaked at %d bytes, under the tree of 3,000 nodes", mem.Peak())
	}
	ctx, _, end2 := limits.WithBudget(context.Background(), limits.WithDefaults(models.Limits{MaxConvertMemoryBytes: 1000 * astNodeCost}))
	defer end2()
	if _, _, err := render(ctx, src); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("render under a budget smaller than its tree = %v, want ErrMemoryBudget", err)
	}
}

// TestParseCost_CoversTheParsersCopies charges what the parser copies of a
// document nested past freeNesting, about what its buffers hold, and
// nothing for quotes and lists a few levels deep; a document of quotes
// nested sixty levels is refused under a budget its copies pass before it
// is parsed.
func TestParseCost_CoversTheParsersCopies(t *testing.T) {
	honest := []byte("# Title\n\n> A quote\n> > nested\n\n- one\n  - two\n    - three\n\n1. first\n2. second\n\n    code\n\nText.\n")
	if got := parseCost(honest); got != 0 {
		t.Errorf("a document nested a few levels costs %d", got)
	}
	var deep strings.Builder
	for i := 1; i <= 2000; i++ {
		deep.WriteString(strings.Repeat(">", min(i, 60)) + " " + strings.Repeat("x", 100) + "\n")
	}
	src := []byte(deep.String())
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	md.Parse(src, nil)
	runtime.ReadMemStats(&after)
	allocated := int64(after.TotalAlloc - before.TotalAlloc)
	if cost := parseCost(src); !raceEnabled && (cost < allocated/4 || cost > 2*allocated) {
		t.Errorf("parseCost %d bytes, the parser allocates %d", cost, allocated)
	}
	ctx, mem, end := limits.WithBudget(context.Background(), limits.WithDefaults(models.Limits{MaxConvertMemoryBytes: 1 << 20}))
	defer end()
	if _, _, err := render(ctx, src); !errors.Is(err, limits.ErrMemoryBudget) || mem.Peak() > 1<<20 {
		t.Errorf("render = %v, peak %d", err, mem.Peak())
	}
}
