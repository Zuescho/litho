package pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"strings"
	"testing"
)

// TestClip_WithoutAPath pins what W does to the page when no path is built
// (ISO 32000-1, 8.5.4): nothing, in the text litho reads and in the page it
// draws alike, as poppler and PDF.js have it. A path begun after the W still
// clips, and a path of one point clips everything away.
func TestClip_WithoutAPath(t *testing.T) {
	t.Parallel()
	const upper, lower = "BT /F1 24 Tf 20 100 Td (Upper) Tj ET\n", "BT /F1 24 Tf 20 20 Td (Lower) Tj ET\n"
	for _, tc := range []struct{ name, clip, want string }{
		{"W n", "W n\n", "Upper Lower"},
		{"W* n", "W* n\n", "Upper Lower"},
		{"W f", "W f\n", "Upper Lower"},
		{"W n, then a clip", "W n 0 90 200 60 re W n\n", "Upper"},
		{"a clip, then W n", "0 90 200 60 re W n W n\n", "Upper"},
		{"a path built after the W", "W 0 90 200 60 re n\n", "Upper"},
		{"a form that ends on a W", "/Fm Do 0 90 200 60 re n\n", "Upper Lower"},
		{"a path of one point", "10 10 m W n\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			draw := tc.clip + upper + lower
			data := buildPDF([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> /XObject << /Fm 5 0 R >> >> >>",
				fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(draw), draw),
				"<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Length 1 >>\nstream\nW\nendstream",
			})
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			text, err := r.ExtractText(ctx, 1)
			if got := strings.Join(strings.Fields(text), " "); err != nil || got != tc.want {
				t.Errorf("ExtractText = %q, %v; want %q", got, err, tc.want)
			}

			pages, err := r.resolvePages(ctx)
			if err != nil {
				t.Fatalf("resolvePages: %v", err)
			}
			img, err := r.ocrRender(ctx, pages[0], true)
			if err != nil {
				t.Fatalf("drawing the page: %v", err)
			}
			b := img.Bounds()
			mid := b.Min.Y + b.Dy()*13/20 // Between the two lines, at 70 points.
			for _, half := range []struct {
				word string
				area image.Rectangle
			}{
				{"Upper", image.Rect(b.Min.X, b.Min.Y, b.Max.X, mid)},
				{"Lower", image.Rect(b.Min.X, mid, b.Max.X, b.Max.Y)},
			} {
				if got, want := hasInk(img, half.area), strings.Contains(tc.want, half.word); got != want {
					t.Errorf("the page drawn shows %s: %v, want %v", half.word, got, want)
				}
			}
		})
	}
}

// hasInk reports a dark pixel of img in area.
func hasInk(img image.Image, area image.Rectangle) bool {
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if r, _, _, _ := img.At(x, y).RGBA(); r < 0x8000 {
				return true
			}
		}
	}
	return false
}
