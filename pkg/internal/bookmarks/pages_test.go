package bookmarks

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"weak"

	"github.com/gotenberg/litho/pkg/models"
)

// TestGenerateHoldsOnePage pins that the glyphs of a page are gone by the time
// the next one is extracted, and that the outline still weighs all of them: the
// body size, set by the last pages alone, makes the first line a heading.
func TestGenerateHoldsOnePage(t *testing.T) {
	t.Parallel()
	const pages = 10
	var earlier []weak.Pointer[models.TextElement]
	input := Input{Pages: func(yield func(PageTextElements) bool) {
		for i := range pages {
			runtime.GC()
			for k, glyphs := range earlier {
				if glyphs.Value() != nil {
					t.Errorf("page %d: the glyphs of page %d are still held", i+1, k+1)
				}
			}
			elements := []models.TextElement{{Text: fmt.Sprintf("Chapter %c", 'A'+i), X: 50, Y: 800, FontSize: 24, MCID: -1}}
			if i >= 8 {
				elements = append(elements, models.TextElement{Text: strings.Repeat("body ", 200), X: 50, Y: 700, FontSize: 10, MCID: -1})
			}
			earlier = append(earlier, weak.Make(&elements[0]))
			if !yield(PageTextElements{PageNum: i + 1, Elements: elements}) {
				return
			}
		}
	}}
	outline, err := Generate(t.Context(), input, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(outline) != pages || outline[0].Title != "Chapter A" || outline[9].PageNumber != 10 {
		t.Errorf("got %+v, want a heading for each of the %d pages", outline, pages)
	}
}
