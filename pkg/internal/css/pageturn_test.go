package css

import "testing"

// TestPage_Orientation checks the page-orientation descriptor (CSS Page 3,
// 7.3): its three keywords cascade as descriptors do, an invalid value is
// dropped, and TurnsPages reports a rule that turns a page.
func TestPage_Orientation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		css   string
		turn  PageTurn
		turns bool
	}{
		{`@page { page-orientation: rotate-left }`, TurnLeft, true},
		{`@page { page-orientation: ROTATE-RIGHT }`, TurnRight, true},
		{`@page { page-orientation: rotate-left; page-orientation: upright }`, TurnUpright, true},
		{`@page { page-orientation: upright }`, TurnUpright, false},
		{`@page { page-orientation: sideways }`, TurnUpright, false},
		{`@page wide { page-orientation: rotate-right }`, TurnUpright, true},
	}
	for _, tt := range tests {
		sheet := mustParse(t, tt.css)
		r := NewResolver(a4, []Sheet{{Sheet: sheet, Origin: Author}})
		ps := r.pageOf(t, PageSelector{First: true, Right: true})
		if ps.Turn != tt.turn || r.TurnsPages() != tt.turns {
			t.Errorf("%s: turn %v, turns pages %v", tt.css, ps.Turn, r.TurnsPages())
		}
		for _, w := range sheet.Warnings() {
			if w.Message == `property "page-orientation" is not supported and was ignored` {
				t.Errorf("%s: %v", tt.css, w)
			}
		}
	}
}
