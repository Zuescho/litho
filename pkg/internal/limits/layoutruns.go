package limits

import (
	"context"
	"sync/atomic"
)

type layoutRunsKey struct{}

// WithLayoutRuns returns ctx for a layout that charges the glyph runs it
// keeps: the text stack lays runs out under it uncharged, since the lines
// a layout tries at each break and drops would otherwise stay charged
// until it returns.
func WithLayoutRuns(ctx context.Context) context.Context {
	return context.WithValue(ctx, layoutRunsKey{}, true)
}

// LayoutRuns reports whether a layout under ctx charges the glyph runs the
// text stack lays out ([WithLayoutRuns]).
func LayoutRuns(ctx context.Context) bool {
	v, _ := ctx.Value(layoutRunsKey{}).(bool)
	return v
}

type runTallyKey struct{}

// RunTally counts what the text stack charges for the glyph runs it lays
// out under a context that carries it ([WithRunTally]): a caller that
// keeps part of what a layout draws, and cannot tell from the runs it
// holds what was charged for them, a picture's cached drawing charging
// nothing and a layout's tried lines charging more, gives the tally back
// and charges what it keeps.
type RunTally struct{ n atomic.Int64 }

// WithRunTally returns ctx for a layout whose glyph run charges t counts.
func WithRunTally(ctx context.Context, t *RunTally) context.Context {
	return context.WithValue(ctx, runTallyKey{}, t)
}

// RunTallyFrom returns the tally of ctx ([WithRunTally]), nil for none.
func RunTallyFrom(ctx context.Context) *RunTally {
	t, _ := ctx.Value(runTallyKey{}).(*RunTally)
	return t
}

// Add counts n more bytes of glyph runs charged; a nil tally counts
// nothing.
func (t *RunTally) Add(n int64) {
	if t != nil {
		t.n.Add(n)
	}
}

// Charged returns the bytes of glyph runs counted.
func (t *RunTally) Charged() int64 {
	if t == nil {
		return 0
	}
	return t.n.Load()
}
