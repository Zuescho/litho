package svg

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestDraw_Patterns holds how a pattern paints (SVG 2, 14.3): its tile in
// patternUnits, objectBoundingBox by default, repeated from its x and y;
// its content in patternContentUnits or fitted by its viewBox; placed by
// patternTransform; its attributes and content inherited through href;
// under fill-opacity; on strokes; and a tile of no size painting the
// fallback.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints hatching under a rotated
//     userSpaceOnUse pattern, dots in objectBoundingBox tiles, content in
//     bounding box units, a viewBox fitted to the tile, a pattern
//     inheriting another's by href at half opacity, a stroke painted with
//     a pattern, a pattern painted with another, and the fallback colour
//     of a pattern of zero width, as litho does; it draws each tile as a
//     picture where litho writes a tiling pattern.
func TestDraw_Patterns(t *testing.T) {
	t.Parallel()
	checker := `<pattern id="p" width="20" height="20" patternUnits="userSpaceOnUse"><rect width="10" height="10" fill="red"/></pattern>`
	tests := []struct {
		name   string
		src    string
		probes []probe
	}{
		{"user-space", `<svg width="100" height="100">` + checker + `<rect width="100" height="100" fill="url(#p)"/></svg>`,
			[]probe{{5, 5, red}, {15, 5, white}, {25, 25, red}, {35, 25, white}, {5, 15, white}, {85, 85, red}}},
		{"bounding-box", `<svg width="100" height="100"><pattern id="p" x="0.1" width="0.5" height="0.5"><rect width="10" height="10" fill="red"/></pattern><rect x="20" y="20" width="60" height="60" fill="url(#p)"/></svg>`,
			// Tiles of 30 from x 26 and y 20.
			[]probe{{28, 22, red}, {24, 22, white}, {58, 52, red}, {40, 22, white}}},
		{"content-bbox", `<svg width="100" height="100"><pattern id="p" width="1" height="1" patternContentUnits="objectBoundingBox"><rect width="0.5" height="1" fill="red"/></pattern><rect x="20" y="20" width="60" height="60" fill="url(#p)"/></svg>`,
			[]probe{{30, 50, red}, {70, 50, white}}},
		{"viewbox", `<svg width="100" height="100"><pattern id="p" width="50" height="50" patternUnits="userSpaceOnUse" viewBox="0 0 2 2"><rect width="1" height="1" fill="red"/></pattern><rect width="100" height="100" fill="url(#p)"/></svg>`,
			[]probe{{10, 10, red}, {35, 10, white}, {60, 60, red}, {35, 35, white}}},
		{"transform", `<svg width="100" height="100"><pattern id="p" width="20" height="20" patternUnits="userSpaceOnUse" patternTransform="translate(10 0)"><rect width="10" height="10" fill="red"/></pattern><rect width="100" height="100" fill="url(#p)"/></svg>`,
			[]probe{{5, 5, white}, {15, 5, red}}},
		{"href", `<svg width="100" height="100">` + checker + `<pattern id="q" href="#p" x="10"/><rect width="100" height="100" fill="url(#q)"/></svg>`,
			[]probe{{5, 5, white}, {15, 5, red}}},
		{"opacity", `<svg width="100" height="100">` + checker + `<rect width="100" height="100" fill="url(#p)" fill-opacity="0.5"/></svg>`,
			[]probe{{5, 5, [3]uint8{255, 128, 128}}, {15, 5, white}}},
		{"stroke", `<svg width="100" height="100">` + checker + `<rect x="10" y="10" width="80" height="80" fill="none" stroke="url(#p)" stroke-width="20"/></svg>`,
			[]probe{{5, 5, red}, {45, 45, white}, {85, 85, red}}},
		{"no-size", `<svg width="100" height="100"><pattern id="p" height="10"><rect width="5" height="5" fill="red"/></pattern><rect width="100" height="100" fill="url(#p) lime"/></svg>`,
			[]probe{{50, 50, lime}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkProbes(t, draw(t, tt.src, 100, 100), 40, tt.probes)
		})
	}
}

// TestPatterns_TooManyCellsPaintTheFallback holds a pattern whose tiles
// over its shape pass typeset.MaxTilingCells, a valid but tiny tile that
// would ask a viewer for 10^16 cells: the shape paints the reference's
// fallback colour, or nothing without one, with a warning.
func TestPatterns_TooManyCellsPaintTheFallback(t *testing.T) {
	t.Parallel()
	tiny := `<pattern id="p" width="0.000001" height="0.000001" patternUnits="userSpaceOnUse"><rect width="0.0000005" height="0.0000005" fill="red"/></pattern>`
	for _, tt := range []struct {
		name, fill string
		want       [3]uint8
	}{{"fallback", "url(#p) lime", lime}, {"none", "url(#p)", white}} {
		d := parse(t, `<svg width="100" height="100">`+tiny+`<rect width="100" height="100" fill="`+tt.fill+`"/></svg>`)
		checkProbes(t, drawDoc(t, d, 100, 100), 40, []probe{{50, 50, tt.want}})
		found := false
		for _, w := range d.Warnings() {
			found = found || w.Code == warn.LimitReached
		}
		if !found {
			t.Errorf("%s: warnings %+v, want the pattern's cells reported", tt.name, d.Warnings())
		}
	}
}

// TestPatterns_Bounded holds that patterns painted with patterns stop at
// maxPatternChain with a warning, that a pattern reached again from its
// own content paints nothing there, and that a pattern text fill, which
// litho does not draw, is reported.
func TestPatterns_Bounded(t *testing.T) {
	t.Parallel()
	var chain strings.Builder
	chain.WriteString(`<svg width="10" height="10">`)
	for i := range maxPatternChain + 2 {
		fmt.Fprintf(&chain, `<pattern id="p%d" width="5" height="5" patternUnits="userSpaceOnUse"><rect width="5" height="5" fill="url(#p%d)"/></pattern>`, i, i+1)
	}
	chain.WriteString(`<rect width="10" height="10" fill="url(#p0)"/></svg>`)
	self := `<svg width="10" height="10"><pattern id="p" width="5" height="5" patternUnits="userSpaceOnUse"><rect width="5" height="5" fill="url(#p)"/></pattern><rect width="10" height="10" fill="url(#p)"/></svg>`
	text := `<svg width="10" height="10"><pattern id="p" width="5" height="5"><rect width="5" height="5"/></pattern><text y="8" fill="url(#p)">X</text></svg>`
	for _, tt := range []struct {
		name, src string
		code      warn.Code
		quiet     bool
	}{{"chain", chain.String(), warn.LimitReached, false}, {"self", self, warn.LimitReached, true}, {"text", text, warn.ContentUnsupported, false}} {
		d := parse(t, tt.src)
		drawDoc(t, d, 10, 10)
		ws := d.Warnings()
		found := false
		for _, w := range ws {
			found = found || w.Code == tt.code
		}
		if tt.quiet && len(ws) > 0 || !tt.quiet && !found {
			t.Errorf("%s: warnings %+v, want %q", tt.name, ws, tt.code)
		}
	}
}

// TestPatterns_OpacityOutsideTheCell holds that a translucent pattern fill
// paints under a group of its opacity and keeps its cell opaque, as
// PDF/A-1 asks of a pattern's content.
func TestPatterns_OpacityOutsideTheCell(t *testing.T) {
	t.Parallel()
	d := parse(t, `<svg width="100" height="100"><pattern id="p" width="20" height="20" patternUnits="userSpaceOnUse"><rect width="10" height="10" fill="red"/></pattern><rect width="100" height="100" fill="url(#p)" fill-opacity="0.5"/></svg>`)
	var group *typeset.Group
	var tiling *typeset.Tiling
	var walk func([]typeset.Fragment, *typeset.Group)
	walk = func(fs []typeset.Fragment, parent *typeset.Group) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content, v)
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Tiling != nil {
					group, tiling = parent, v.Fill.Tiling
				}
			}
		}
	}
	walk(d.Draw(context.Background(), typeset.Rect{Width: 75, Height: 75}), nil)
	if tiling == nil || group == nil || group.Opacity != 0.5 {
		t.Fatalf("pattern fill under %+v", group)
	}
	for _, f := range tiling.Content {
		if g, ok := f.(*typeset.Group); ok && g.Opacity < 1 {
			t.Errorf("the cell holds a translucent group %+v", g)
		}
	}
}
