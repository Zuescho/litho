package bookmarks

import (
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/models"
)

// sizeHistogram weighs each font size, rounded to half a point so that
// near-identical sizes merge, by the characters set in it.
type sizeHistogram map[float64]int

// add counts el.
func (h sizeHistogram) add(el models.TextElement) {
	if size := math.Round(math.Abs(el.FontSize)*2) / 2; size > 0 {
		h[size] += max(len(el.Text), 1)
	}
}

// bodySize returns the most common font size, 0 when h is empty. This is taken
// as the body text size; anything significantly larger is a heading candidate.
func (h sizeHistogram) bodySize() float64 {
	// Find the size with the maximum weight. Map order is random, so a tie
	// breaks by size: without it, two sizes of equal weight make the outline
	// change from run to run. The smaller size wins, since body text is set
	// smaller than the headings it runs under.
	var bodySize float64
	var maxWeight int
	for size, weight := range h {
		if weight > maxWeight || (weight == maxWeight && size < bodySize) {
			maxWeight = weight
			bodySize = size
		}
	}

	return bodySize
}

// sizes returns the distinct font sizes, sorted descending.
func (h sizeHistogram) sizes() []float64 {
	sizes := make([]float64, 0, len(h))
	for s := range h {
		sizes = append(sizes, s)
	}
	slices.Sort(sizes)
	slices.Reverse(sizes)
	return sizes
}
