package sheet

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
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

// TestMeasurer_GivesBackWhatItShapes checks that measuring a cell's text,
// whose script changes at every character, keeps no charge for the
// paragraphs it shapes and drops: its width, its printed width and its
// line height. The fonts it draws with stay charged, once.
func TestMeasurer_GivesBackWhatItShapes(t *testing.T) {
	fonts := pinnedFonts(t)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	m := newMeasurer(ctx, fonts, "")
	f := font{families: []string{"Liberation Sans"}, size: 10}
	measure := func(s string) int64 {
		m.width(f, s)
		m.printedWidth(f, s+"b")
		m.textLineHeight(f, s+"c")
		return mem.Held()
	}
	faces := measure("a中1あ")
	if held := measure(strings.Repeat("a中1あ", 200)); held != faces {
		t.Errorf("measuring the text left %d bytes charged past the fonts' %d", held-faces, faces)
	}
}
