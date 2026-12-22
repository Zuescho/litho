package remediation

import (
	"context"
	"math"
	"testing"
)

// levels returns a soft mask of w x h levels, each what f gives its centre.
func levels(w, h int, f func(x, y float64) float64) *opacity {
	o := &opacity{a: make([]uint8, 0, w*h), w: w, h: h}
	for y := range h {
		for x := range w {
			o.a = append(o.a, uint8(255*min(max(f(float64(x)+0.5, float64(y)+0.5), 0), 1)))
		}
	}
	return o
}

// TestSilhouette pins which soft masks are cut at one half into an explicit
// mask: a shape whose edge is smoothed over a pixel or two is, and one with
// partial levels away from an edge, a glass, a shadow, a glow, is not, however
// small the image.
func TestSilhouette(t *testing.T) {
	t.Parallel()
	disc := func(r, soft float64) func(x, y float64) float64 {
		return func(x, y float64) float64 { return (r - math.Hypot(x-64, y-64)) / soft }
	}
	for _, tc := range []struct {
		name string
		mask *opacity
		want bool
	}{
		{"opaque", levels(128, 128, func(_, _ float64) float64 { return 1 }), true},
		{"clear", levels(128, 128, func(_, _ float64) float64 { return 0 }), true},
		{"disc", levels(128, 128, disc(50, 1)), true},
		{"disc of a soft edge", levels(128, 128, disc(50, 2)), true},
		{"one pixel", levels(1, 1, func(_, _ float64) float64 { return 1 }), true},
		{"disc with a glow", levels(128, 128, disc(60, 25)), false},
		{"glass", levels(128, 128, func(x, y float64) float64 { return 0.4 * min(disc(50, 1)(x, y), 1) }), false},
		{"one translucent pixel", levels(1, 1, func(_, _ float64) float64 { return 0.5 }), false},
		{"disc over a shadow", levels(128, 128, func(x, y float64) float64 {
			if y > 116 && y < 124 {
				return 0.3
			}
			return disc(50, 1)(x, y)
		}), false},
	} {
		for _, scale := range []int{1, 2, glyphMaskScale} {
			cut, err := tc.mask.silhouette(context.Background(), scale)
			if err != nil {
				t.Fatal(err)
			}
			if (cut != nil) != tc.want {
				t.Errorf("%s at %d samples a side: silhouette %v, want %v", tc.name, scale, cut != nil, tc.want)
			}
			if cut != nil && (cut.w != tc.mask.w*scale || cut.h != tc.mask.h*scale) {
				t.Errorf("%s at %d samples a side: mask of %d x %d", tc.name, scale, cut.w, cut.h)
			}
		}
	}
}

// TestSilhouetteCutsWhereTheEdgeRuns pins where the cut falls: a row of levels
// 255, 64, 0 puts the edge between the first two, where the line between their
// centres crosses one half, and a mask bit is 1 where the image is masked out.
func TestSilhouetteCutsWhereTheEdgeRuns(t *testing.T) {
	t.Parallel()
	row := make([]uint8, 64)
	for i := range 32 {
		row[i] = 255
	}
	row[32] = 64
	cut, err := (&opacity{a: row, w: 64, h: 1}).silhouette(context.Background(), 4)
	if err != nil || cut == nil {
		t.Fatalf("cut %v, err %v", cut, err)
	}
	// Centres at 31.5 and 32.5, the level 127.5 at 31.5 + 127.5/191 = 32.17.
	for x := range cut.w {
		masked := cut.bits[x/8]>>(7-x%8)&1 == 1
		if want := (float64(x)+0.5)/4 > 32.17; masked != want {
			t.Errorf("sample %d masked %v, want %v", x, masked, want)
		}
	}
}

// TestSpreadTakesTheNearestColour pins that every pixel the mask hides takes
// the colour of the nearest one it shows.
func TestSpreadTakesTheNearestColour(t *testing.T) {
	t.Parallel()
	const w, h = 9, 5
	o := &opacity{a: make([]uint8, w*h), w: w, h: h}
	img := &glyphImage{pix: make([]byte, w*h), w: w, h: h, comps: 1, opacity: o}
	o.a[2*w+1], img.pix[2*w+1] = 255, 10
	o.a[2*w+7], img.pix[2*w+7] = 200, 20
	o.a[2*w+4], img.pix[2*w+4] = 100, 99
	img.spread(func(a uint8) bool { return a >= 128 })
	for y := range h {
		for x := range w {
			got := img.pix[y*w+x]
			if x < 4 && got != 10 || x > 4 && got != 20 || got != 10 && got != 20 {
				t.Errorf("pixel (%d, %d) is %d", x, y, got)
			}
		}
	}
}
