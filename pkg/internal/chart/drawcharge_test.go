package chart

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRender_ChargesItsDrawing checks that a chart's drawing is charged
// to the budget while it is drawn: a scatter series of 32,000 starred
// points with error bars both ways draws about 110 MB, which a budget of
// 4 MiB refuses before the drawing holds more than it; a drawing the
// budget fits gives its charge back once drawn.
func TestRender_ChargesItsDrawing(t *testing.T) {
	vals := make([]Value, MaxPoints)
	for i := range vals {
		vals[i] = Num(float64(i%97) + 1)
	}
	bars := func(x bool) ErrorBars {
		return ErrorBars{X: x, Kind: ErrorFixed, Plus: 1, Minus: 1, Up: true, Down: true, Line: &Stroke{Color: red, Width: 1}}
	}
	axes := plainAxes()
	axes[0].Kind, axes[0].BetweenCategories = ValueAxis, false
	c := &Chart{Axes: axes, Rules: OfficeRules, Groups: []*Group{{Kind: Scatter, XAxis: 0, YAxis: 1, Series: []*Series{{
		Name: "R", Categories: Data{Values: vals, Cached: true}, Values: Data{Values: vals, Cached: true},
		Border: &Stroke{Color: red, Width: 1}, Marker: Marker{Symbol: MarkerOfficeStar, Size: 7},
		ErrorBars: []ErrorBars{bars(false), bars(true)},
	}}}}}
	r := typeset.Rect{Width: 500, Height: 300}

	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	frags := Render(ctx, ahem(t), c, r)
	if !errors.Is(mem.Err(), limits.ErrMemoryBudget) {
		t.Errorf("budget %v, want its refusal", mem.Err())
	}
	if got := typeset.ContentCost(frags); got > 4<<20+1<<10 {
		t.Errorf("the refused drawing holds %d bytes, past the budget", got)
	}

	ctx, mem, done = limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if frags := Render(ctx, ahem(t), c, r); len(frags) == 0 || mem.Err() != nil {
		t.Fatalf("%d fragments, budget %v", len(frags), mem.Err())
	}
	if mem.Held() != 0 || mem.Peak() < 100<<20 {
		t.Errorf("held %d after drawing, peak %d; want 0 and the drawing's 100 MB or more", mem.Held(), mem.Peak())
	}
}
