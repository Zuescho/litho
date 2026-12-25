package layout

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// heldShapes are documents whose layout shapes runs that no page keeps:
// lines tried at each break, a shadow that draws a copy of each run, a
// paragraph whose changes of direction make more shaped items than its
// characters pay for.
func heldShapes() map[string]*Node {
	words := strings.TrimSpace(strings.Repeat("a bb ccc dddd ", 2_000))
	st := sty()
	shadowed := sty(func(s *css.Style) {
		s.TextShadow = []css.Shadow{{X: px(2), Y: px(3), Color: css.Color{B: 1, A: 1}}}
	})
	mixed := strings.Repeat("ab \u05d0\u05d1 ", 2_000)
	return map[string]*Node{
		"a paragraph over pages": doc(el(st, txt(st, words))),
		"shadowed text":          doc(el(shadowed, txt(shadowed, words))),
		"mixed directions":       doc(el(st, txt(st, mixed))),
	}
}

// faceCharge returns what a conversion is charged for the test font: a
// paragraph of one script holds nothing else of the budget.
func faceCharge(t *testing.T, fonts *text.Fonts) int64 {
	t.Helper()
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if _, _, err := fonts.Shape(ctx, []text.ParagraphRun{{Text: "a", Style: text.Style{Families: []string{"Ahem"}, Size: 10}}}, text.ParagraphOptions{}); err != nil {
		t.Fatal(err)
	}
	if mem.Held() == 0 {
		t.Fatal("the test font is charged nothing")
	}
	return mem.Held()
}

// TestLayout_KeepsChargedWhatItsPagesHold leaves charged, once a layout
// returns, what the glyph runs of its pages cost beside their font, a shadow's copy of a
// run counted as a run, and [Result.Release] gives it all back.
func TestLayout_KeepsChargedWhatItsPagesHold(t *testing.T) {
	fonts := ahem(t)
	face := faceCharge(t, fonts)
	for name, root := range heldShapes() {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		res, err := Layout(ctx, root, fonts, Options{Page: page(200, 300), MaxPages: 10_000})
		if err != nil {
			t.Fatal(err)
		}
		var want int64
		for _, p := range res.Pages {
			want += typeset.TextHeld(p)
		}
		if got := mem.Held() - face; got != want || want == 0 {
			t.Errorf("%s: %d pages leave %d bytes charged, want the %d their runs cost", name, len(res.Pages), got, want)
		}
		res.Keep(1)
		if got, want := mem.Held()-face, typeset.TextHeld(res.Pages[0]); got != want {
			t.Errorf("%s: the first page kept leaves %d bytes charged, want %d", name, got, want)
		}
		res.Release()
		res.Release()
		if got := mem.Held() - face; got != 0 {
			t.Errorf("%s: a released result leaves %d bytes charged", name, got)
		}
		done()
	}
}

// TestLayout_GivesBackAFailedLayout leaves nothing charged by a layout that
// fails, here past its page cap.
func TestLayout_GivesBackAFailedLayout(t *testing.T) {
	fonts := ahem(t)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if _, err := Layout(ctx, heldShapes()["a paragraph over pages"], fonts, Options{Page: page(200, 300), MaxPages: 2}); err == nil {
		t.Fatal("a layout of more than 2 pages under a cap of 2 succeeds")
	}
	if got := mem.Held() - faceCharge(t, fonts); got != 0 {
		t.Errorf("a failed layout leaves %d bytes charged", got)
	}
}

// TestResult_RetainGivesBackWhatTheCallerDrops gives back the runs a caller
// drops of a result's pages and leaves charged those it keeps.
func TestResult_RetainGivesBackWhatTheCallerDrops(t *testing.T) {
	fonts := ahem(t)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	res, err := Layout(ctx, heldShapes()["a paragraph over pages"], fonts, Options{Page: page(200, 300), MaxPages: 10_000})
	if err != nil {
		t.Fatal(err)
	}
	face := faceCharge(t, fonts)
	kept := res.Pages[0].Content[:1]
	res.Retain(kept)
	if got, want := mem.Held()-face, typeset.TextHeld(&typeset.Page{Content: kept}); got != want {
		t.Errorf("keeping one fragment leaves %d bytes charged, want %d", got, want)
	}
	res.Release()
	if got, want := mem.Held()-face, typeset.TextHeld(&typeset.Page{Content: kept}); got != want {
		t.Errorf("a result released after Retain gives back the caller's charge: %d held, want %d", got, want)
	}
}
