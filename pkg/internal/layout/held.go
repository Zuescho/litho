package layout

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// hold charges mem what the glyph runs of r's pages cost
// ([typeset.TextHeld]), the formula the holder that hands a page over
// gives it back by: a run a page draws twice, as a shadow draws its copy,
// is charged twice. It fails when the budget refuses the charge.
func (r *Result) hold(mem *limits.Budget) error {
	var held int64
	for _, p := range r.Pages {
		held += typeset.TextHeld(p)
	}
	if err := mem.Charge(held, "glyph runs"); err != nil {
		return fmt.Errorf("laying out: %w", err)
	}
	r.mem, r.held = mem, held
	return nil
}

// Release gives back what the glyph runs of r's pages are charged, for a
// caller that drops the result or draws its fragments into another
// layout, which charges them with its own pages. A caller that keeps the
// pages leaves them charged and gives each back as it hands it over
// ([typeset.TextHeld]). Release gives back once.
func (r *Result) Release() {
	if r == nil {
		return
	}
	r.mem.Release(r.held)
	r.held = 0
}

// Keep keeps the first n pages of r and gives back what the glyph runs of
// the others are charged.
func (r *Result) Keep(n int) {
	if r == nil || n >= len(r.Pages) {
		return
	}
	n = max(n, 0)
	for _, p := range r.Pages[n:] {
		c := min(typeset.TextHeld(p), r.held)
		r.mem.Release(c)
		r.held -= c
	}
	r.Pages = r.Pages[:n]
}

// Retain gives back what the glyph runs of r's pages are charged past what
// the runs of content cost, content being what the caller keeps of them,
// as a body clipped to its frame keeps its first lines. The caller then
// holds that charge in place of r, and gives it back as it hands content
// over ([typeset.TextHeld]); r gives back nothing more.
func (r *Result) Retain(content []typeset.Fragment) {
	if r == nil {
		return
	}
	kept := min(typeset.TextHeld(&typeset.Page{Content: content}), r.held)
	r.mem.Release(r.held - kept)
	r.held = 0
}
