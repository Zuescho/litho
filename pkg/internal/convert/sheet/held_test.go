package sheet

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// pageSink takes the pages of a conversion and drops them.
type pageSink struct{ pages int }

func (*pageSink) Expect(int) {}

func (*pageSink) Elements(context.Context, int64) (bool, error) { return true, nil }

func (s *pageSink) Page(context.Context, *typeset.Page) error { s.pages++; return nil }

// TestConvert_ShapeTextHeldByThePagesItShows locks that the glyph runs of
// a drawing's text are charged to the budget by the pages that keep them:
// a text box drawn on each of the pages it crosses lays all its lines out
// on each, and a page that leaves out the lines it does not show gives
// their charge back, so a conversion that hands its pages over holds
// nothing of the text's runs once it ends, only its font and the structure
// element the text has on each page, which live until the document is
// written: a box
// whose text the text stack charges, one drawn by a function that charges
// its runs as it lays them out ([Drawing.Draw]), and one that draws its
// runs from a cache, laying out nothing after the first page.
func TestConvert_ShapeTextHeldByThePagesItShows(t *testing.T) {
	fonts := pinnedFonts(t)
	face := faceCharge(t, fonts, "Liberation Sans")
	held := func(lines int, mode string) (int64, int) {
		charged := mode == "charged as drawn"
		var cache []typeset.Fragment
		vector := func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
			if mode == "cached" && cache != nil {
				return cache
			}
			var out []typeset.Fragment
			for i := range lines {
				ls, _, err := fonts.Layout(ctx, []text.Run{{Text: fmt.Sprintf("Line %d of the box", i), Style: text.Style{Size: 10, Families: []string{"Liberation Sans"}, Color: typeset.Black}}}, r.Width, text.Options{})
				if err != nil {
					t.Fatal(err)
				}
				for _, l := range ls {
					for _, run := range l.Runs {
						tx := *run
						tx.Origin = typeset.Point{X: r.X + run.Origin.X, Y: r.Y + 12*float64(i+1)}
						out = append(out, &tx)
						if charged && !limits.BudgetFrom(ctx).Take(1, typeset.TextHeld(&typeset.Page{Content: []typeset.Fragment{&tx}}), "glyph runs") {
							t.Fatal("charge refused")
						}
					}
				}
			}
			cache = out
			return out
		}
		d := Drawing{From: Anchor{}, Width: 300, Height: 12 * 300, Name: "Box", Alt: "Box", Picture: &layout.Picture{Width: 1, Height: 1, Vector: vector}, Shape: true}
		if charged {
			d.Draw = func(ctx context.Context, r, _ typeset.Rect) []typeset.Fragment { return vector(ctx, r) }
		}
		sh := &Sheet{Name: "S", Drawings: []Drawing{d}}
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		sink := &pageSink{}
		if _, err := Convert(ctx, excelDoc(sh), fonts, office.Options{Sink: sink}); err != nil {
			t.Fatalf("Convert: %v", err)
		}
		return mem.Held(), sink.pages
	}
	for _, mode := range []string{"laid out", "charged as drawn", "cached"} {
		empty, _ := held(0, mode)
		got, pages := held(300, mode)
		if pages < 4 {
			t.Fatalf("%d pages, want the box across 4 or more", pages)
		}
		if want := empty + face + int64(pages)*structElemCost; got != want {
			t.Errorf("%s: %d bytes held after the conversion, want %d: what the box holds without text, its font and the element of its text on each of %d pages", mode, got, want, pages)
		}
	}
}
