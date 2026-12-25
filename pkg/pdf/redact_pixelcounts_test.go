package pdf

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"testing"
)

// The boxes the pixel check counts cover the pixels that comparing each pixel
// with each region gives, whatever the region's coordinates.
func TestPixelCounts_MatchTheRegions(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	odd := []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1e300, -1e300, 0, 3, 7.5}
	for range 3000 {
		w, h := 1+rnd.IntN(40), 1+rnd.IntN(40)
		regions := make([][4]float64, 1+rnd.IntN(6))
		for i := range regions {
			x, y := rnd.Float64()*60-10, rnd.Float64()*60-10
			if rnd.IntN(2) == 0 {
				x, y = math.Round(x), math.Round(y)
			}
			regions[i] = [4]float64{x, y, x + float64(rnd.IntN(20)), y + rnd.Float64()*20}
			if rnd.IntN(10) == 0 {
				regions[i][rnd.IntN(4)] = odd[rnd.IntN(len(odd))]
			}
		}
		held, met := newPixelCounts(w, h), newPixelCounts(w, h)
		for _, r := range regions {
			held.addBox(heldPixels(r))
			met.addBox(metPixels(r))
		}
		gotHeld, gotMet := make([]bool, w*h), make([]bool, w*h)
		_ = held.each(context.Background(), func(p int) { gotHeld[p] = true })
		_ = met.each(context.Background(), func(p int) { gotMet[p] = true })
		for y := range h {
			for x := range w {
				wantHeld, wantMet := false, false
				for _, r := range regions {
					e := growBox(r, -redactCheckMargin)
					wantHeld = wantHeld || float64(x) >= e[0] && float64(x+1) <= e[2] && float64(y) >= e[1] && float64(y+1) <= e[3]
					wantMet = wantMet || boxMeetsPixel(growBox(r, redactCheckMargin), x, y)
				}
				if gotHeld[y*w+x] != wantHeld || gotMet[y*w+x] != wantMet {
					t.Fatalf("regions %v, pixel %d,%d: held %t want %t, met %t want %t", regions, x, y, gotHeld[y*w+x], wantHeld, gotMet[y*w+x], wantMet)
				}
			}
		}
	}
}

func TestPixelCounts_StopWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	counts := newPixelCounts(10, 10)
	counts.addBox(0, 0, 10, 10)

	err := counts.each(ctx, func(int) { t.Error("a pixel was read past the end of the context") })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("each returned %v, want the context's error", err)
	}
}
