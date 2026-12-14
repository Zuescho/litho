package limits

import "context"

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
