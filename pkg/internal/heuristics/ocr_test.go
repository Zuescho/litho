package heuristics

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/graphics"
)

// letter is the crop box the tests cover: US Letter.
var letter = [4]float64{0, 0, 612, 792}

// placed is a picture ctm places on the page, clipped to the page alone.
func placed(ctm ...float64) graphics.ImageBox {
	b := graphics.ImageBox{
		CTM:  [6]float64(ctm),
		MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1),
		Clip: graphics.BoundingBox{MaxX: 612, MaxY: 792},
	}
	for _, c := range [4][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		x := float64(b.CTM[0]*c[0]) + float64(b.CTM[2]*c[1]) + b.CTM[4]
		y := float64(b.CTM[1]*c[0]) + float64(b.CTM[3]*c[1]) + b.CTM[5]
		b.MinX, b.MaxX = math.Min(b.MinX, x), math.Max(b.MaxX, x)
		b.MinY, b.MaxY = math.Min(b.MinY, y), math.Max(b.MaxY, y)
	}
	return b
}

// tiled cuts w by h points at the page's origin into cols by rows pictures,
// each short of its neighbours by gap.
func tiled(w, h float64, cols, rows int, gap float64) []graphics.ImageBox {
	var out []graphics.ImageBox
	tw, th := w/float64(cols), h/float64(rows)
	for r := range rows {
		for c := range cols {
			out = append(out, placed(tw-gap, 0, 0, th-gap, float64(c)*tw, float64(r)*th))
		}
	}
	return out
}

func TestRequiresOCR(t *testing.T) {
	t.Parallel()
	with := func(b graphics.ImageBox, change func(*graphics.ImageBox)) []graphics.ImageBox {
		change(&b)
		return []graphics.ImageBox{b}
	}
	full := placed(612, 0, 0, 792, 0, 0)
	for _, tc := range []struct {
		name     string
		pictures []graphics.ImageBox
		crop     [4]float64
		want     bool
	}{
		{"one image over the page", []graphics.ImageBox{full}, letter, true},
		{"A4 on Letter", []graphics.ImageBox{placed(595, 0, 0, 842, 0, 0)}, letter, true},
		{"flipped", []graphics.ImageBox{placed(-612, 0, 0, -792, 612, 792)}, letter, true},
		{"turned a quarter", []graphics.ImageBox{placed(0, 792, -612, 0, 612, 0)}, letter, true},
		{"strips", tiled(612, 792, 1, 33, 0), letter, true},
		{"one row of samples a strip", tiled(612, 792, 1, 3300, 0), letter, true},
		{"tiles a rounding apart", tiled(612, 792, 8, 100, 0.005), letter, true},
		{"strips over just 40 % of the page", tiled(612, 0.41*792, 1, 20, 0), letter, true},
		{"strips over just less than 40 %", tiled(612, 0.39*792, 1, 20, 0), letter, false},
		{"tiles set apart", tiled(612, 792, 10, 10, 28), letter, false},
		{"a scan with its margins trimmed, 60 %", []graphics.ImageBox{placed(474, 0, 0, 613.5, 69, 89)}, letter, true},
		{"a logo of the page's proportions", []graphics.ImageBox{placed(61.2, 0, 0, 79.2, 270, 350)}, letter, false},
		{"a third drawn many times", []graphics.ImageBox{placed(204, 0, 0, 792, 0, 0), placed(204, 0, 0, 792, 0, 0), placed(204, 0, 0, 792, 0, 0)}, letter, false},
		{"a lozenge whose bounds are most of the page", []graphics.ImageBox{placed(230, 300, -230, 300, 306, 96)}, letter, false},
		{"a scan set a degree askew", []graphics.ImageBox{placed(611.9, 10.7, -13.8, 791.9, 7, -5)}, letter, true},
		{"beside the crop box", []graphics.ImageBox{placed(612, 0, 0, 792, 700, 0)}, letter, false},
		{"over a crop box inside it", []graphics.ImageBox{placed(306, 0, 0, 396, 100, 100)}, [4]float64{400, 480, 110, 110}, true},
		{"clipped to a corner", with(full, func(b *graphics.ImageBox) { b.Clip.MaxX = 100 }), letter, false},
		{"hidden", with(full, func(b *graphics.ImageBox) { b.Hidden = true }), letter, false},
		{"collapsed to a line", []graphics.ImageBox{placed(612, 792, 612, 792, 0, 0)}, letter, false},
		{"not a number", []graphics.ImageBox{placed(math.NaN(), 0, 0, 792, 0, 0)}, letter, false},
		{"infinite", []graphics.ImageBox{placed(math.Inf(1), 0, 0, math.Inf(1), 0, 0)}, letter, false},
		{"no picture", nil, letter, false},
		{"an empty crop box", []graphics.ImageBox{full}, [4]float64{}, false},
		{"a crop box with no number", []graphics.ImageBox{full}, [4]float64{0, 0, math.NaN(), 792}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got, err := RequiresOCR(context.Background(), tc.pictures, tc.crop); err != nil || got != tc.want {
				t.Errorf("RequiresOCR = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

// TestRequiresOCR_StopsWithItsContext pins that a page of many pictures does
// not outlive a cancelled call.
func TestRequiresOCR_StopsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RequiresOCR(ctx, tiled(612, 792, 1, 33, 0), letter); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

// BenchmarkRequiresOCR measures the page that costs the most a picture: a
// hundred thousand pictures over the same 39 % of the page, none of which
// ends the count.
func BenchmarkRequiresOCR(b *testing.B) {
	pictures := make([]graphics.ImageBox, 100_000)
	for i := range pictures {
		pictures[i] = placed(612, 0, 0, 0.39*792, 0, 0)
	}
	for b.Loop() {
		if scan, err := RequiresOCR(context.Background(), pictures, letter); scan || err != nil {
			b.Fatalf("a page covered at 39 %% is a scan: %v, %v", scan, err)
		}
	}
}
