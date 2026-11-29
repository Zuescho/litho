package sheet

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestBandFill paints a header box's colour, then its picture tiled from
// the box's top-left corner and clipped to it, stretched over it or drawn
// once at its position.
func TestBandFill(t *testing.T) {
	var drawn []typeset.Rect
	pic := &layout.Picture{Width: 1, Height: 1, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		drawn = append(drawn, r)
		return nil
	}}
	box := typeset.Rect{X: 10, Y: 20, Width: 25, Height: 8}
	cases := []struct {
		name string
		fill BandFill
		want []typeset.Rect
	}{
		{"tiled", BandFill{Picture: pic, Width: 10, Height: 10, Repeat: BandTile}, []typeset.Rect{{X: 10, Y: 20, Width: 10, Height: 10}, {X: 20, Y: 20, Width: 10, Height: 10}, {X: 30, Y: 20, Width: 10, Height: 10}}},
		{"stretched", BandFill{Picture: pic, Width: 10, Height: 10, Repeat: BandStretch}, []typeset.Rect{box}},
		{"once, centred", BandFill{Picture: pic, Width: 5, Height: 4, Repeat: BandOnce, Position: [2]float64{0.5, 0.5}}, []typeset.Rect{{X: 20, Y: 22, Width: 5, Height: 4}}},
	}
	for _, tc := range cases {
		drawn = nil
		frags := bandFill(context.Background(), &tc.fill, box)
		if len(frags) != 1 {
			t.Fatalf("%s: %d fragments, want the clipped picture", tc.name, len(frags))
		}
		if g, ok := frags[0].(*typeset.Group); !ok || g.Clip == nil {
			t.Errorf("%s: %T, want a clipped group", tc.name, frags[0])
		}
		if len(drawn) != len(tc.want) {
			t.Fatalf("%s: copies %v, want %v", tc.name, drawn, tc.want)
		}
		for i := range drawn {
			if drawn[i] != tc.want[i] {
				t.Errorf("%s: copy %d at %v, want %v", tc.name, i, drawn[i], tc.want[i])
			}
		}
	}
	coloured := bandFill(context.Background(), &BandFill{Color: typeset.Color{R: 1, A: 1}}, box)
	if len(coloured) != 1 {
		t.Fatalf("colour alone: %d fragments", len(coloured))
	}
	if p, ok := coloured[0].(*typeset.Path); !ok || p.Fill == nil || p.Fill.Color != (typeset.Color{R: 1, A: 1}) {
		t.Errorf("colour alone: %+v, want a red rectangle", coloured[0])
	}
}
