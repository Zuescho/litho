package svg

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// linksOf parses src with links resolved as written and the foreign
// objects laid out by f, and returns the links of the drawing placed on
// a w by h pixel viewport at the origin, in pixels.
func linksOf(t *testing.T, src string, f *foreignStub, w, h float64) []typeset.Link {
	t.Helper()
	opts := Options{Fonts: ahem(t), Link: func(href string) string { return href }}
	if f != nil {
		opts.Foreign = f.layOut
	}
	d, err := Parse(context.Background(), []byte(src), opts)
	if err != nil {
		t.Fatal(err)
	}
	links := d.Links(context.Background(), typeset.Rect{Width: w * ptPerPx, Height: h * ptPerPx})
	for i := range links {
		r := &links[i].Rect
		r.X, r.Y, r.Width, r.Height = r.X/ptPerPx, r.Y/ptPerPx, r.Width/ptPerPx, r.Height/ptPerPx
	}
	return links
}

// sameRect reports whether two rectangles agree within 0.01 pixel.
func sameRect(a, b typeset.Rect) bool {
	return math.Abs(a.X-b.X) < 0.01 && math.Abs(a.Y-b.Y) < 0.01 && math.Abs(a.Width-b.Width) < 0.01 && math.Abs(a.Height-b.Height) < 0.01
}

// TestLinks_CoverWhatTheyDraw holds that an a element links the bounding
// box of what it draws (SVG 2, 5.4), through the transforms around it,
// its turned corners boxed, a stroke growing it by half its width on each
// side, text by its faces' ascent and descent; a link inside text covers
// its own characters, and each use of an a element links its own place.
func TestLinks_CoverWhatTheyDraw(t *testing.T) {
	t.Parallel()
	src := `<svg xmlns:xlink="http://www.w3.org/1999/xlink" width="200" height="200">
		<defs><a id="u" href="u"><rect width="10" height="10"/></a></defs>
		<a href="rect"><rect x="10" y="20" width="30" height="40"/></a>
		<g transform="translate(100 100) rotate(45)"><a xlink:href="turned"><rect x="-10" y="-10" width="20" height="20"/></a></g>
		<a href="stroke"><line x1="10" y1="150" x2="50" y2="150" stroke="black" stroke-width="4"/></a>
		<a href="pair"><rect x="150" y="10" width="5" height="5"/><rect x="170" y="30" width="5" height="5"/></a>
		<text x="10" y="190" font-size="10">ab<a href="inside">cd</a>ef</text>
		<use href="#u" x="150" y="150"/><use href="#u" x="170" y="170"/>
		<a href=""><rect width="5" height="5"/></a>
	</svg>`
	got := linksOf(t, src, nil, 200, 200)
	d := 10 * math.Sqrt2
	want := []struct {
		uri  string
		rect typeset.Rect
	}{
		{"rect", typeset.Rect{X: 10, Y: 20, Width: 30, Height: 40}},
		{"turned", typeset.Rect{X: 100 - d, Y: 100 - d, Width: 2 * d, Height: 2 * d}},
		{"stroke", typeset.Rect{X: 8, Y: 148, Width: 44, Height: 4}},
		{"pair", typeset.Rect{X: 150, Y: 10, Width: 25, Height: 25}},
		{"inside", typeset.Rect{X: 30, Y: 182, Width: 20, Height: 10}},
		{"u", typeset.Rect{X: 150, Y: 150, Width: 10, Height: 10}},
		{"u", typeset.Rect{X: 170, Y: 170, Width: 10, Height: 10}},
	}
	if len(got) != len(want) {
		t.Fatalf("%d links, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].URI != w.uri || !sameRect(got[i].Rect, w.rect) {
			t.Errorf("link %d: %q at %+v, want %q at %+v", i, got[i].URI, got[i].Rect, w.uri, w.rect)
		}
	}
	if got[4].Contents != "cd" {
		t.Errorf("description %q, want the a element's text", got[4].Contents)
	}
}

// TestLinks_ForeignObjects holds that the links of a foreign object's
// content follow it: placed in its box under its transform, cut to the
// box where its overflow is hidden, and left out where the cut leaves
// nothing.
func TestLinks_ForeignObjects(t *testing.T) {
	t.Parallel()
	f := &foreignStub{links: []typeset.Link{
		{Rect: typeset.Rect{X: 3, Y: 3, Width: 6, Height: 3}, URI: "https://example.com/a", Contents: "a"},
		{Rect: typeset.Rect{X: 3, Y: 30, Width: 6, Height: 3}, URI: "#below"},
	}}
	src := `<svg width="200" height="200">
		<foreignObject x="10" y="10" width="20" height="20"/>
		<g transform="translate(100 0) scale(2)"><foreignObject width="20" height="20" overflow="visible"/></g>
	</svg>`
	got := linksOf(t, src, f, 200, 200)
	want := []struct {
		uri  string
		rect typeset.Rect
	}{
		{"https://example.com/a", typeset.Rect{X: 14, Y: 14, Width: 8, Height: 4}},
		{"https://example.com/a", typeset.Rect{X: 108, Y: 8, Width: 16, Height: 8}},
		{"#below", typeset.Rect{X: 108, Y: 80, Width: 16, Height: 8}},
	}
	if len(got) != len(want) {
		t.Fatalf("%d links, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].URI != w.uri || !sameRect(got[i].Rect, w.rect) {
			t.Errorf("link %d: %q at %+v, want %q at %+v", i, got[i].URI, got[i].Rect, w.uri, w.rect)
		}
	}
}

// TestLinks_KeptOnlyWhereTheyLead holds that a drawing without a link
// resolver keeps none, and that the a elements of markers, patterns and
// masks, painted rather than placed, and the part of a link outside the
// viewport keep none either.
func TestLinks_KeptOnlyWhereTheyLead(t *testing.T) {
	t.Parallel()
	src := `<svg width="100" height="100">
		<defs>
			<marker id="m" markerWidth="10" markerHeight="10"><a href="marker"><rect width="5" height="5"/></a></marker>
			<pattern id="p" width="10" height="10" patternUnits="userSpaceOnUse"><a href="pattern"><rect width="5" height="5"/></a></pattern>
			<mask id="k"><a href="mask"><rect width="100" height="100" fill="white"/></a></mask>
		</defs>
		<path d="M10 10 L50 10" stroke="black" marker-end="url(#m)"/>
		<rect x="10" y="20" width="20" height="20" fill="url(#p)" mask="url(#k)"/>
		<a href="edge"><rect x="90" y="90" width="40" height="40"/></a>
		<a href="outside"><rect x="200" y="200" width="10" height="10"/></a>
	</svg>`
	got := linksOf(t, src, nil, 100, 100)
	if len(got) != 1 || got[0].URI != "edge" || !sameRect(got[0].Rect, typeset.Rect{X: 90, Y: 90, Width: 10, Height: 10}) {
		t.Errorf("links %+v, want edge alone, cut to the viewport", got)
	}
	d := parse(t, src)
	if l := d.Links(context.Background(), typeset.Rect{Width: 75, Height: 75}); len(l) != 0 {
		t.Errorf("links %+v without a resolver, want none", l)
	}
}

// TestLinks_Bounded holds that a drawing keeps at most maxLinks links.
func TestLinks_Bounded(t *testing.T) {
	t.Parallel()
	var sb strings.Builder
	sb.WriteString(`<svg width="100" height="100"><defs><a id="a" href="x"><rect width="1" height="1"/></a></defs><g id="g">`)
	for range 50 {
		sb.WriteString(`<use href="#a"/>`)
	}
	sb.WriteString(`</g>`)
	for range 50 {
		sb.WriteString(`<use href="#g"/>`)
	}
	sb.WriteString(`</svg>`)
	if got := linksOf(t, sb.String(), nil, 100, 100); len(got) != maxLinks {
		t.Errorf("%d links, want %d", len(got), maxLinks)
	}
}
