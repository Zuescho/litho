package office

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// MaxIndexEntries caps the entries the updated tables of contents and
// indexes of a text document hold, all of them together, and the
// paragraphs recorded as their sources. Anti-DoS guard, not
// spec-mandated: a long book's table of contents of three levels holds a
// few thousand entries, and every entry is a paragraph the layout sets
// once more.
const MaxIndexEntries = 10_000

// LayoutHold measures what a layout's result keeps charged to the
// conversion's budget once the layout returns: the glyph runs of its lines,
// which the text stack charges ([limits.TextCost]) and the pages hold
// until they are written. A converter that lays a document out again
// drops the earlier result, whose pages are never written, and gives that
// back with [LayoutHold.Drop].
type LayoutHold struct {
	mem  *limits.Budget
	held int64
}

// NewLayoutHold returns a hold on ctx's budget.
func NewLayoutHold(ctx context.Context) *LayoutHold {
	return &LayoutHold{mem: limits.BudgetFrom(ctx)}
}

// Wrap returns lay, recording what the result of each call holds.
func (h *LayoutHold) Wrap(lay func() (*layout.Result, error)) func() (*layout.Result, error) {
	return func() (*layout.Result, error) {
		before := h.mem.Held()
		res, err := lay()
		h.held = max(0, h.mem.Held()-before)
		return res, err
	}
}

// Drop gives back what the last result held, once.
func (h *LayoutHold) Drop() {
	h.mem.Release(h.held)
	h.held = 0
}
