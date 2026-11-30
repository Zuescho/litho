package office

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestLayoutHold_GivesBackWhatAResultHolds gives back what a layout's
// result held of the budget once it returned, and no more: a charge made
// and released inside the layout, and one held before it, stay as they
// are.
func TestLayoutHold_GivesBackWhatAResultHolds(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	if err := mem.Charge(1000, "the source"); err != nil {
		t.Fatal(err)
	}
	h := NewLayoutHold(ctx)
	lay := h.Wrap(func() (*layout.Result, error) {
		if err := mem.Charge(500, "boxes"); err != nil {
			return nil, err
		}
		if err := mem.ChargeUnits(5, limits.GlyphCost, "glyph runs"); err != nil {
			return nil, err
		}
		mem.Release(500)
		return &layout.Result{}, nil
	})
	if _, err := lay(); err != nil {
		t.Fatal(err)
	}
	h.Drop()
	h.Drop()
	if got := mem.Held(); got != 1000 {
		t.Errorf("held %d bytes, want 1000", got)
	}
}
