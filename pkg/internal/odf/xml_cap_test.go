package odf

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestParseXML_CapCountsElements locks what [MaxElements] counts, the
// elements alone, as a sheet of a paragraph a cell needs, and that every
// tag and piece of text is charged to the memory budget, which refuses the
// same document when it is lower.
func TestParseXML_CapCountsElements(t *testing.T) {
	const cells = 700_000 // two elements, five tokens each
	src := []byte("<t>" + strings.Repeat("<c><p>1</p></c>", cells) + "</t>")
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	root, err := ParseXML(ctx, src)
	if err != nil {
		t.Fatalf("%d elements: %v", 2*cells+1, err)
	}
	if len(root.Children) != cells {
		t.Errorf("%d cells read, want %d", len(root.Children), cells)
	}
	if want := int64(5*cells+2) * limits.XMLElementCost; mem.Held() < want {
		t.Errorf("%d bytes charged, want at least %d", mem.Held(), want)
	}
	low, _, stop := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer stop()
	if _, err := ParseXML(low, src); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("under 64 MiB: %v, want ErrMemoryBudget", err)
	}
	// The document element is one of them.
	src = []byte("<t>" + strings.Repeat("<a/>", MaxElements) + "</t>")
	if _, err := ParseXML(context.Background(), src); !errors.Is(err, limits.ErrInputTooLarge) || errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("%d elements: %v, want ErrInputTooLarge", MaxElements+1, err)
	}
}
