package svg

import (
	"context"
	"testing"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// foreignStub lays a foreign object out as a red square twice the box's
// width and height, from its top left, and records the room it was given.
type foreignStub struct{ rooms []int }

func (f *foreignStub) layOut(_ context.Context, _ *html.Node, w, h float64, room int) []typeset.Fragment {
	f.rooms = append(f.rooms, room)
	return []typeset.Fragment{&typeset.Path{Ops: rectOps(0, 0, 2*w, 2*h), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}}
}

// parseForeign parses src with the stub laying out its foreign objects.
func parseForeign(t *testing.T, src string, f *foreignStub) *Document {
	t.Helper()
	d, err := Parse(context.Background(), []byte(src), Options{Fonts: ahem(t), Foreign: f.layOut})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestDraw_ForeignObject holds where a foreign object's content goes (SVG
// 2, 5.9): in its box at x and y, under its transform, clipped to the box
// unless its overflow is visible, and nowhere for a box of no size.
func TestDraw_ForeignObject(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		src    string
		probes []probe
	}{
		{"clipped", `<svg width="100" height="100"><foreignObject x="20" y="30" width="40" height="20"/></svg>`,
			[]probe{{25, 35, red}, {55, 45, red}, {65, 45, white}, {25, 55, white}, {15, 35, white}}},
		{"visible", `<svg width="100" height="100"><foreignObject x="20" y="30" width="40" height="20" overflow="visible"/></svg>`,
			[]probe{{25, 35, red}, {65, 45, red}, {95, 65, red}}},
		{"transform", `<svg width="100" height="100"><g transform="translate(50 0) scale(2)"><foreignObject width="10" height="10"/></g></svg>`,
			[]probe{{55, 5, red}, {68, 18, red}, {72, 5, white}, {45, 5, white}}},
		{"no-size", `<svg width="100" height="100"><foreignObject width="40"/></svg>`,
			[]probe{{5, 5, white}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := parseForeign(t, tt.src, &foreignStub{})
			checkProbes(t, drawDoc(t, d, 100, 100), 40, tt.probes)
		})
	}
}

// TestDraw_ForeignObjectRoom holds that the content is given the group
// nesting the drawing leaves, and that one under the deepest groups is
// left out with a warning.
func TestDraw_ForeignObjectRoom(t *testing.T) {
	t.Parallel()
	f := &foreignStub{}
	parseForeign(t, `<svg width="10" height="10"><foreignObject width="5" height="5"/><g opacity="0.5"><foreignObject width="5" height="5"/></g></svg>`, f)
	if len(f.rooms) != 2 || f.rooms[0] != maxGroupNesting-1 || f.rooms[1] != maxGroupNesting-2 {
		t.Errorf("rooms %v, want %d then %d", f.rooms, maxGroupNesting-1, maxGroupNesting-2)
	}
	d := parseForeign(t, `<svg width="10" height="10"><g opacity="0.5"><g opacity="0.5"><g opacity="0.5"><foreignObject width="5" height="5"/></g></g></g></svg>`, &foreignStub{})
	found := false
	for _, w := range d.Warnings() {
		found = found || w.Code == warn.LimitReached
	}
	if !found {
		t.Errorf("warnings %+v, want the nesting cap's", d.Warnings())
	}
}

// TestDraw_ForeignObjectWithoutLayout holds that a drawing with nothing
// to lay foreign objects out with warns of them, and that a switch then
// draws the fallback after one, as draw.io's exports hold.
func TestDraw_ForeignObjectWithoutLayout(t *testing.T) {
	t.Parallel()
	d := parse(t, `<svg width="100" height="100"><switch><foreignObject width="100" height="100" requiredFeatures="http://www.w3.org/TR/SVG11/feature#Extensibility"/><rect width="100" height="100" fill="lime"/></switch><foreignObject width="1" height="1"/></svg>`)
	checkProbes(t, drawDoc(t, d, 100, 100), 40, []probe{{50, 50, lime}})
	found := false
	for _, w := range d.Warnings() {
		found = found || w.Message == "foreign objects are not drawn"
	}
	if !found {
		t.Errorf("warnings %+v", d.Warnings())
	}
}
