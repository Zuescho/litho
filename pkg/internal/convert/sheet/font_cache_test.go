package sheet

import (
	"context"
	"strconv"
	"testing"
)

// TestMeasurer_KeepsTheLatestWidths locks that the width cache keeps
// serving past its bound: a text measured after the cache filled is
// cached too, so the cell that measures it again for its box shapes it
// once, and the cache never holds more than its bound.
func TestMeasurer_KeepsTheLatestWidths(t *testing.T) {
	m := newMeasurer(context.Background(), pinnedFonts(t), "")
	f := font{families: []string{"Liberation Sans"}, size: 10}
	last := ""
	for i := range maxMeasureCache + 10 {
		last = strconv.Itoa(i)
		m.width(f, last)
		if len(m.cache) > maxMeasureCache {
			t.Fatalf("%d widths cached after %d texts, want at most %d", len(m.cache), i+1, maxMeasureCache)
		}
	}
	w, ok := m.cache[measureKey{font: m.key(f), text: last}]
	if !ok {
		t.Fatalf("the last text measured, %q, is not cached", last)
	}
	if want := m.runsWidth(nil); w <= want {
		t.Errorf("cached width %.3f, want more than an empty text's %.3f", w, want)
	}
}
