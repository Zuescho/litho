package slides

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// warpDeck returns a deck of n slides, each a box of warped text.
func warpDeck(n int, warp *shape.TextWarp) *Document {
	var ss []*Slide
	for range n {
		b := box(40, 40, 600, 400, para(strings.Repeat("WordArt ", 40), arial(24)))
		b.Text.Warp = warp
		ss = append(ss, &Slide{Shapes: []*Shape{b}})
	}
	return deck(ss...)
}

// peakOf converts doc under a budget of limit bytes and returns the
// budget's peak and the conversion's error, the cause of the context's
// end when it ended.
func peakOf(t *testing.T, doc *Document, limit int64) (int64, error) {
	t.Helper()
	ctx, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: limit})
	defer done()
	_, err := Convert(ctx, doc, pinnedFonts(t), office.Options{})
	if err != nil && ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	return b.Peak(), err
}

// TestWarpText_ChargesTheWarpedOutlines checks that the outlines a warp
// draws are charged to the budget while their page is built, and that a
// deck whose warped text passes the budget is refused as other content
// is.
func TestWarpText_ChargesTheWarpedOutlines(t *testing.T) {
	plain, err := peakOf(t, warpDeck(3, nil), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	warped, err := peakOf(t, warpDeck(3, &shape.TextWarp{Preset: "textWave1"}), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	// 320 glyphs of a few dozen operations each, cut into pieces: well
	// past 100 KB of path operations.
	if warped < plain+100_000 {
		t.Fatalf("budget peak %d warped, %d plain: the warped outlines are not charged", warped, plain)
	}
	if _, err := peakOf(t, warpDeck(3, &shape.TextWarp{Preset: "textWave1"}), plain+(warped-plain)/2); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("a budget between the plain and the warped peaks: error %v, want the budget's refusal", err)
	}
}

// TestWarpText_PaintsTheShapesFillAndLine checks that glyphs warped to an
// envelope show the body's WarpFill through their outlines, one clip a
// glyph run, and are stroked by its WarpLine.
func TestWarpText_PaintsTheShapesFillAndLine(t *testing.T) {
	doc := warpDeck(1, &shape.TextWarp{Preset: "textWave1"})
	body := doc.Slides[0].Shapes[0].Text
	body.WarpFill = &Fill{Kind: FillGradient, Gradient: &Gradient{Stops: []Stop{{0, css.Color{A: 1}}, {1, css.Color{R: 0.55, G: 0.16, B: 0.12, A: 1}}}}}
	body.WarpLine = &Line{Width: 2, Color: css.Color{R: 1, A: 1}}
	out, err := Convert(context.Background(), doc, pinnedFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	clips, strokes := 0, 0
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				if v.Clip != nil && len(v.Content) > 0 {
					clips++
				}
				walk(v.Content)
			case *typeset.Path:
				if v.Stroke != nil && v.Stroke.Color.R == 1 {
					strokes++
				}
			}
		}
	}
	walk(out.Pages[0].Content)
	if clips == 0 || strokes == 0 {
		t.Errorf("%d clipped fills, %d red strokes; want both", clips, strokes)
	}
}

// TestWarpText_ShapeGlyphsCastTheGlow checks that the glyphs of a warped
// text marked as the shape cast its glow, as Impress glows a Fontwork
// text, and that other warped text casts none from a shape that draws
// nothing.
func TestWarpText_ShapeGlyphsCastTheGlow(t *testing.T) {
	for _, glyphs := range []bool{true, false} {
		b := box(40, 40, 300, 100, para("Fontwork", arial(24)))
		b.Text.Warp = &shape.TextWarp{Preset: "textWave1"}
		b.Text.ShapeGlyphs = glyphs
		b.Glow = &Glow{Color: css.Color{R: 1, A: 1}, Opacity: 1, Radius: 5}
		ps, _ := effectPage(t, EffectsImpress, b)
		bitmaps := 0
		for _, p := range ps {
			if p.img != nil {
				bitmaps++
			}
		}
		if (bitmaps > 0) != glyphs {
			t.Errorf("shape glyphs %v: %d glow bitmaps", glyphs, bitmaps)
		}
	}
}
