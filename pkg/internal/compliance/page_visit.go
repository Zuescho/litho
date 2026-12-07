package compliance

import "context"

// pageStep is what one check does on one page of a group's page loop
// ([visitPages]): i is the index of p in the run's pages.
type pageStep func(ctx context.Context, i int, p *pageCtx)

// visitPages runs steps on the pages in order: every step on a page, in the
// order given, before any step on the next page. A check whose judgement
// needs the whole document keeps its state across pages in its step and
// judges after the loop.
//
// The steps of a page share one reading of its content ([heldReading]): the
// first step that asks for it reads it, through the run's [pageReadings], and
// the others are handed that reading while the page's steps run, so that a
// page is decoded and parsed once a loop even when the run's [pageReadings]
// cannot keep it until the last step asks for it.
//
// The loop checks ctx before each step on each page, where a walk of the
// pages checks it before each page, and stops when it is done.
func visitPages(ctx context.Context, pages []pageCtx, steps ...pageStep) {
	held := &heldReading{}
	ctx = context.WithValue(ctx, heldReadingKey{}, held)
	defer held.hold(nil)
	for i := range pages {
		held.hold(&pages[i])
		for _, step := range steps {
			if ctx.Err() != nil {
				return
			}
			step(ctx, i, &pages[i])
		}
	}
}

// heldReadingKey is the context key of the [heldReading] of a page loop.
type heldReadingKey struct{}

// heldReading is the reading of the page a loop of [visitPages] is on, made
// when a step first asks for it and kept until the loop moves to the next
// page. It belongs to the goroutine that runs the loop.
type heldReading struct {
	page *pageCtx
	read partContent
	made bool
}

// hold makes p the page whose reading is held, dropping the one held before.
func (h *heldReading) hold(p *pageCtx) {
	*h = heldReading{page: p}
}

// holds reports whether the reading of p is the one held: p is the page held,
// or a page that reads the same content in the same document.
func (h *heldReading) holds(p *pageCtx) bool {
	if h.page == nil {
		return false
	}
	if h.page == p {
		return true
	}
	return p.readKey != "" && p.readKey == h.page.readKey && p.doc == h.page.doc
}

// heldReadingFrom returns the [heldReading] of the page loop ctx runs in,
// nil outside one.
func heldReadingFrom(ctx context.Context) *heldReading {
	h, _ := ctx.Value(heldReadingKey{}).(*heldReading)
	return h
}

// pageCheck is a check of a group's page loop: step is what it does on each
// page, and finish what it does once the loop is over, where it states what it
// gathered across the pages. Either may be nil.
type pageCheck struct {
	step   pageStep
	finish func(ctx context.Context)
}

// runPageChecks runs checks over the pages in one page loop ([visitPages]),
// then finishes each in order. Each check states its violations into its own
// slice, which the group joins in the order of its checks: a check's
// violations come before the next check's, whatever page each was found on.
func runPageChecks(ctx context.Context, pages []pageCtx, checks ...pageCheck) {
	steps := make([]pageStep, 0, len(checks))
	for _, c := range checks {
		if c.step != nil {
			steps = append(steps, c.step)
		}
	}
	if len(steps) > 0 {
		visitPages(ctx, pages, steps...)
	}
	for _, c := range checks {
		if c.finish != nil {
			c.finish(ctx)
		}
	}
}
