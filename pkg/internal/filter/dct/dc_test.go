package dct

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"
)

// boxMeans averages samples, n a pixel in rows of w, over 8 x 8 boxes.
func boxMeans(samples []byte, n, w, h int) []byte {
	rw, rh := ceilDiv(w, 8), ceilDiv(h, 8)
	out := make([]byte, rw*rh*n)
	for by := range rh {
		for bx := range rw {
			for c := range n {
				sum, k := 0, 0
				for y := by * 8; y < min(by*8+8, h); y++ {
					for x := bx * 8; x < min(bx*8+8, w); x++ {
						sum += int(samples[(y*w+x)*n+c])
						k++
					}
				}
				out[(by*rw+bx)*n+c] = byte((sum + k/2) / k)
			}
		}
	}
	return out
}

func TestDecodeDC_KeepsTheDCOfEveryBlock(t *testing.T) {
	progressive, err := os.ReadFile("testdata/progressive.jpg")
	if err != nil {
		t.Fatal(err)
	}
	restart, err := os.ReadFile("testdata/restart.jpg")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"grey baseline", encoded(t, 203, 77, true)},
		{"colour 4:2:0 baseline", encoded(t, 200, 120, false)},
		{"progressive", progressive},
		{"restart intervals", restart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full := &decoder{data: tc.data, maxSamples: DefaultMaxSamples}
			if err := full.decodeSegments(context.Background()); err != nil {
				t.Fatal(err)
			}
			dc := &decoder{data: tc.data, maxSamples: DefaultMaxSamples, dcOnly: true}
			if err := dc.decodeSegments(context.Background()); err != nil {
				t.Fatal(err)
			}
			for ci, c := range full.comps {
				got := dc.comps[ci].coeffs
				if len(got) != c.bw*c.bh {
					t.Fatalf("component %d: %d DC coefficients, want %d", ci, len(got), c.bw*c.bh)
				}
				for b := range got {
					if got[b] != c.coeffs[b*64] {
						t.Fatalf("component %d block %d: DC %d, want %d", ci, b, got[b], c.coeffs[b*64])
					}
				}
			}
		})
	}
}

func TestDecodeDC_IsTheEighthOfTheImage(t *testing.T) {
	// A smooth grey picture, which the inverse DCT never clamps, so the
	// decoded samples of a block average to its DC.
	g := image.NewGray(image.Rect(0, 0, 203, 77))
	for y := range 77 {
		for x := range 203 {
			g.SetGray(x, y, color.Gray{Y: uint8(40 + x/2 + y/3)})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, g, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	full, n, w, h := decode(t, buf.Bytes(), 0)
	dc, err := DecodeDC(context.Background(), buf.Bytes(), -1, DefaultMaxSamples)
	if err != nil {
		t.Fatalf("DecodeDC: %v", err)
	}
	if dc.Components != n || dc.FullWidth != w || dc.FullHeight != h || dc.Width != ceilDiv(w, 8) || dc.Height != ceilDiv(h, 8) {
		t.Fatalf("DecodeDC gives %d components of %dx%d (of %dx%d), want %d of %dx%d", dc.Components, dc.Width, dc.Height, dc.FullWidth, dc.FullHeight, n, ceilDiv(w, 8), ceilDiv(h, 8))
	}
	want := boxMeans(full, n, w, h)
	for i := range want {
		// The full decode rounds each sample; a box of a partial block at
		// the edge averages fewer samples than the DC does.
		if d := abs(int(want[i]) - int(dc.Samples[i])); d > 3 {
			t.Fatalf("reduced sample %d is %d, %d from the mean %d of its box", i, dc.Samples[i], d, want[i])
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestDecodeDC_RefusesMoreBlocksThanItsDataCodes(t *testing.T) {
	data := encoded(t, 16, 16, true)
	// The frame header's height and width, raised to 65535 x 65535: 67
	// million blocks a few hundred bytes cannot code.
	p := segment(t, data, 0xC0)
	data = bytes.Clone(data)
	data[p+5], data[p+6], data[p+7], data[p+8] = 0xFF, 0xFF, 0xFF, 0xFF
	_, err := DecodeDC(context.Background(), data, -1, DefaultMaxSamples)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("DecodeDC of a 65535 x 65535 frame in %d bytes: %v, want ErrLimit", len(data), err)
	}
}
