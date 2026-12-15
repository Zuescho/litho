package slides

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestSphere_StopsWhenCancelled checks that a sphere drawn under an ended
// context draws nothing and stops at its first row: it holds no more than
// its surface, never the picture it would encode from it.
//
// # Corpus evidence
//
//   - litho/stress odp-spheres: a cancel came back after up to 956 ms
//     before, 21 ms at most after.
func TestSphere_StopsWhenCancelled(t *testing.T) {
	gray := css.Color{R: 0.8, G: 0.8, B: 0.8, A: 1}
	sp := &Sphere{Color: css.Color{R: 0.5, A: 1}, Ambient: gray, Specular: gray, Shininess: 15,
		Lights: []SceneLight{{Dir: [3]float64{0, 0, 1}, Color: gray, Specular: true}}}
	box := typeset.Rect{Width: 200, Height: 200}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	b := &builder{ctx: ctx, warned: map[string]bool{}}
	if got := b.sphere(&Shape{Kind: KindSphere, Sphere: sp}, box); got != nil {
		t.Errorf("a cancelled sphere drew %+v, want nothing", got)
	}
	surface := int64(effect.PixelSide(box.Width*sphereScale)) * int64(effect.PixelSide(box.Height*sphereScale)) * int64(effect.RGBA)
	if peak := mem.Peak(); peak > surface {
		t.Errorf("a cancelled sphere held %d bytes, want at most its surface's %d", peak, surface)
	}
}

// TestChargedBands_StopsWhenCancelled checks that the bands of a bevel made
// under an ended context are dropped uncharged: a text's bevel stops at
// its next glyph.
//
// # Corpus evidence
//
//   - litho/pptx hostile-text-bevel-wide: a cancel came back after up to
//     615 ms, answered as a budget refusal; 2.5 ms at most after.
func TestChargedBands_StopsWhenCancelled(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	b := &builder{ctx: ctx, mem: mem}
	bands := []typeset.Fragment{&typeset.Path{Ops: rectOps(typeset.Rect{Width: 10, Height: 10}), Fill: &typeset.Fill{}}}
	if got := b.chargedBands(bands); got != nil {
		t.Errorf("bands under an ended context kept: %+v", got)
	}
	if held := mem.Held(); held != 0 {
		t.Errorf("bands under an ended context charged %d bytes", held)
	}
}
