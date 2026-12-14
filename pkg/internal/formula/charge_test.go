package formula

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestTextBox_ChargesItsRunsOnce charges a token's glyph runs once, as the
// text stack lays them out ([limits.TextCost]): the box adds no charge of
// its own glyphs.
func TestTextBox_ChargesItsRunsOnce(t *testing.T) {
	s := dejavu(t)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	st := mathStyle("DejaVu Math TeX Gyre", 10)
	l := &layouter{ctx: ctx, s: s, mem: mem}
	lines, _, err := l.shape("sin", &st)
	if err != nil || len(lines) == 0 {
		t.Fatalf("shape: %v", err)
	}
	var runs, glyphs int64
	for _, r := range lines[0].Runs {
		if len(r.Glyphs) > 0 {
			runs++
			glyphs += int64(len(r.Glyphs))
		}
	}
	before := mem.Held()
	if b := l.textBox("sin", &st); l.err != nil || b.w <= 0 {
		t.Fatalf("textBox: %v", l.err)
	}
	if got, want := mem.Held()-before, limits.TextCost(runs, glyphs); got != want {
		t.Errorf("a token of %d runs and %d glyphs is charged %d bytes, want %d", runs, glyphs, got, want)
	}
}
