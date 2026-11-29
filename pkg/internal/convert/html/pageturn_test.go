package html

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// A page of page-orientation rotate-left or rotate-right is laid out on
// its page box and printed on a sheet of the other orientation, its
// content and links turned with it (CSS Page 3, 7.3), as Chromium prints
// it; an upright page is printed as laid out.
func TestPageOrientation_TurnsTheSheet(t *testing.T) {
	src := `<!doctype html><style>@page { size: 400px 300px; margin: 0 } @page l { page-orientation: rotate-left } @page r { page-orientation: rotate-right }
		body { margin: 0 } div { height: 50px } .l { page: l } .r { page: r }</style>
		<div>Plain</div><div class="l"><a href="https://example.com/">Left</a></div><div class="r">Right</div>`
	doc := convertDoc(t, src, Options{PreferCSSPageSize: true})
	if len(doc.Pages) != 3 {
		t.Fatalf("%d pages, want 3", len(doc.Pages))
	}
	for i, want := range [][2]float64{{300, 225}, {225, 300}, {225, 300}} {
		if pg := doc.Pages[i]; !approx(pg.Width, want[0], 0.01) || !approx(pg.Height, want[1], 0.01) {
			t.Errorf("page %d is %v by %v, want %v by %v", i+1, pg.Width, pg.Height, want[0], want[1])
		}
	}
	g, ok := doc.Pages[1].Content[0].(*typeset.Group)
	if !ok || g.Transform != (typeset.Matrix{B: -1, C: 1, F: 300}) {
		t.Errorf("rotate-left content %+v", doc.Pages[1].Content[0])
	}
	if l := doc.Pages[1].Links; len(l) != 1 || l[0].Rect.X != 0 || l[0].Rect.Height <= l[0].Rect.Width {
		t.Errorf("rotate-left link %+v, want one along the sheet's left edge", l)
	}
	if g, ok := doc.Pages[2].Content[0].(*typeset.Group); !ok || g.Transform != (typeset.Matrix{B: 1, C: -1, E: 225}) {
		t.Errorf("rotate-right content %+v", doc.Pages[2].Content[0])
	}
	if turnMatrix(css.TurnUpright, 1, 2) != typeset.Identity {
		t.Errorf("upright turns")
	}
}
