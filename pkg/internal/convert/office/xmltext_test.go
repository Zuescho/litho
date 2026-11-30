package office

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

func TestTextCharge_ChargesTextPastTheElementsShare(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	c := NewTextCharge(limits.BudgetFrom(ctx))
	for range 10 {
		c.Element()
	}
	// Ten elements' share covers their text: nothing is charged.
	if err := c.Add(10 * limits.XMLElementCost); err != nil || c.Settle() != nil || mem.Held() != 0 {
		t.Fatalf("within the share: %v, %d bytes held", err, mem.Held())
	}
	// Past it, each byte costs one, charged a step at a time.
	if err := c.Add(textChargeStep - 1); err != nil || mem.Held() != 0 {
		t.Fatalf("under a step: %v, %d bytes held", err, mem.Held())
	}
	if err := c.Settle(); err != nil || mem.Held() != textChargeStep-1 {
		t.Fatalf("settled: %v, %d bytes held", err, mem.Held())
	}
	if err := c.Add(1 << 20); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("a megabyte more under a budget of one: %v, want the budget's refusal", err)
	}
}
