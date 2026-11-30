package svg

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestMarkers_Vertices holds the vertices and directions SVG 2, 13.7.4
// places markers at: every segment end, one vertex for an arc drawn as
// several cubics, the bisector inside a path and at both ends of a closed
// subpath, a zero-length segment taking the direction before it, and no
// vertex of its own for the subpath a segment after a closepath starts.
func TestMarkers_Vertices(t *testing.T) {
	t.Parallel()
	const deg = math.Pi / 180
	tests := []struct {
		name string
		d    string
		want []vertex
	}{
		{"open", "M0 0 L10 0 L10 10", []vertex{{p(0, 0), 0}, {p(10, 0), 45 * deg}, {p(10, 10), 90 * deg}}},
		{"closed", "M0 0 H10 V10 Z", []vertex{{p(0, 0), -67.5 * deg}, {p(10, 0), 45 * deg}, {p(10, 10), 157.5 * deg}, {p(0, 0), -67.5 * deg}}},
		{"arc", "M0 0 A10 10 0 1 1 0 20", []vertex{{p(0, 0), 0}, {p(0, 20), 180 * deg}}},
		{"zero-length", "M0 0 L10 0 L10 0 L10 10", []vertex{{p(0, 0), 0}, {p(10, 0), 0}, {p(10, 0), 45 * deg}, {p(10, 10), 90 * deg}}},
		{"after-close", "M0 0 H10 Z L0 10", []vertex{{p(0, 0), 90 * deg}, {p(10, 0), 90 * deg}, {p(0, 0), 90 * deg}, {p(0, 10), 90 * deg}}},
		{"two-subpaths", "M0 0 H10 M0 10 V20", []vertex{{p(0, 0), 0}, {p(10, 0), 0}, {p(0, 10), 90 * deg}, {p(0, 20), 90 * deg}}},
		{"curve", "M0 0 C0 0 10 0 10 10", []vertex{{p(0, 0), 0}, {p(10, 10), 90 * deg}}},
	}
	for _, tt := range tests {
		var segs []pathSeg
		ops, ok := parsePathSegs(tt.d, &segs)
		if !ok {
			t.Fatalf("%s: parsing %q failed", tt.name, tt.d)
		}
		got := markerVertices(ops, segs)
		if len(got) != len(tt.want) {
			t.Errorf("%s: %d vertices %v, want %d", tt.name, len(got), got, len(tt.want))
			continue
		}
		for i, v := range got {
			w := tt.want[i]
			if math.Abs(v.p.X-w.p.X) > 1e-9 || math.Abs(v.p.Y-w.p.Y) > 1e-9 || math.Abs(math.Remainder(v.angle-w.angle, 2*math.Pi)) > 1e-6 {
				t.Errorf("%s: vertex %d = %v at %.2f°, want %v at %.2f°", tt.name, i, v.p, v.angle/deg, w.p, w.angle/deg)
			}
		}
	}
}

// TestMarkers_Orient holds the values of orient (SVG 2, 13.7.2).
func TestMarkers_Orient(t *testing.T) {
	t.Parallel()
	tests := []struct {
		v     string
		start bool
		want  float64
		ok    bool
	}{
		{"", false, 0, true},
		{"auto", true, 1, true},
		{"auto-start-reverse", true, 1 + math.Pi, true},
		{"auto-start-reverse", false, 1, true},
		{"90", false, math.Pi / 2, true},
		{"0.25turn", false, math.Pi / 2, true},
		{"100grad", false, math.Pi / 2, true},
		{"45deg", false, math.Pi / 4, true},
		{"bad", false, 0, false},
		{"1e307rad", false, 0, false},
		{"1e306turn", false, 0, false},
	}
	for _, tt := range tests {
		got, ok := markerOrient(tt.v, 1, tt.start)
		if ok != tt.ok || !(math.Abs(got-tt.want) <= 1e-9) {
			t.Errorf("orient %q: %v %v, want %v %v", tt.v, got, ok, tt.want, tt.ok)
		}
	}
}

// TestDraw_Markers holds how a marker instance is placed and painted (SVG
// 2, 13.7): its refX and refY on the vertex, turned by orient, scaled by
// the stroke width under markerUnits strokeWidth, clipped to its viewport
// unless its overflow is visible, styled from its own ancestors, and
// painted where paint-order puts it.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints arrowheads, dots and rectangles
//     on paths, polylines, a polygon, an arc, Béziers and a line as these
//     rules place them, 95 of 409,600 pixels apart at 192 dpi.
func TestDraw_Markers(t *testing.T) {
	t.Parallel()
	const tip = `<marker id="m" markerWidth="10" markerHeight="10" refX="0" refY="5" orient="auto" markerUnits="userSpaceOnUse"><rect width="10" height="10" fill="red"/></marker>`
	tests := []struct {
		name   string
		src    string
		probes []probe
	}{
		{
			"end-auto", `<svg width="100" height="100">` + tip + `<path d="M10 10 L10 50" stroke="black" marker-end="url(#m)"/></svg>`,
			// Turned to point down: the marker covers x 5 to 15, y 50 to 60.
			[]probe{{12, 55, red}, {8, 55, red}, {20, 55, white}, {10, 65, white}},
		},
		{
			"start-reverse", `<svg width="100" height="100"><marker id="m" markerWidth="10" markerHeight="10" refY="5" orient="auto-start-reverse" markerUnits="userSpaceOnUse"><rect width="10" height="10" fill="red"/></marker><path d="M50 50 L90 50" stroke="black" marker-start="url(#m)"/></svg>`,
			[]probe{{45, 50, red}, {55, 47, white}},
		},
		{
			"stroke-width-units", `<svg width="100" height="100"><marker id="m" markerWidth="2" markerHeight="2" refX="1" refY="1"><rect width="2" height="2" fill="red"/></marker><path d="M50 50 L90 50" stroke="none" stroke-width="10" marker-start="url(#m)"/></svg>`,
			[]probe{{42, 42, red}, {58, 58, red}, {38, 50, white}},
		},
		{
			"clipped", `<svg width="100" height="100"><marker id="m" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse"><rect x="-20" y="-20" width="60" height="60" fill="red"/></marker><path d="M50 50 L90 50" marker-start="url(#m)"/></svg>`,
			[]probe{{55, 55, red}, {45, 45, white}, {65, 55, white}},
		},
		{
			"overflow-visible", `<svg width="100" height="100"><marker id="m" overflow="visible" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse"><rect x="-20" y="-20" width="60" height="60" fill="red"/></marker><path d="M50 50 L90 50" marker-start="url(#m)"/></svg>`,
			[]probe{{55, 55, red}, {45, 45, red}, {65, 55, red}},
		},
		{
			"viewbox-ref", `<svg width="100" height="100"><marker id="m" viewBox="0 0 100 100" refX="center" refY="center" markerWidth="20" markerHeight="20" markerUnits="userSpaceOnUse"><rect width="100" height="100" fill="red"/></marker><polyline points="50,50 90,50" marker-start="url(#m)"/></svg>`,
			[]probe{{42, 42, red}, {58, 58, red}, {35, 50, white}},
		},
		{
			"own-ancestors", `<svg width="100" height="100" fill="blue"><defs><marker id="m" markerWidth="20" markerHeight="20" markerUnits="userSpaceOnUse"><rect width="20" height="20"/></marker></defs><g fill="red"><line x1="50" y1="50" x2="90" y2="50" marker-start="url(#m)"/></g></svg>`,
			[]probe{{60, 60, blue}},
		},
		{
			"paint-order", `<svg width="100" height="100"><marker id="m" markerWidth="20" markerHeight="20" refY="10" markerUnits="userSpaceOnUse"><rect width="20" height="20" fill="red"/></marker><path d="M10 50 L50 50" stroke="lime" stroke-width="10" marker-end="url(#m)" paint-order="markers"/></svg>`,
			[]probe{{48, 50, lime}, {55, 50, red}},
		},
		{
			"opacity-groups-markers", `<svg width="100" height="100"><marker id="m" markerWidth="20" markerHeight="20" refY="10" markerUnits="userSpaceOnUse"><rect width="20" height="20" fill="blue"/></marker><path d="M10 50 L50 50" stroke="none" opacity="0" marker-end="url(#m)"/></svg>`,
			[]probe{{55, 50, white}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkProbes(t, draw(t, tt.src, 100, 100), 40, tt.probes)
		})
	}
}

// TestMarkers_Bounded holds that markers that repeat or nest stop at their
// caps with a warning, and that a marker reached again from its own
// content is dropped.
func TestMarkers_Bounded(t *testing.T) {
	t.Parallel()
	var pts strings.Builder
	for i := range maxMarkers + 10 {
		fmt.Fprintf(&pts, "%d,%d ", i%100, i/100)
	}
	many := `<svg width="10" height="10"><marker id="m"><rect width="1" height="1"/></marker><polyline points="` + pts.String() + `" marker-mid="url(#m)"/></svg>`
	var chain strings.Builder
	chain.WriteString(`<svg width="10" height="10">`)
	for i := range maxMarkerChain + 2 {
		fmt.Fprintf(&chain, `<marker id="m%d"><path d="M0 0L1 1" marker-start="url(#m%d)"/></marker>`, i, i+1)
	}
	chain.WriteString(`<path d="M0 0L1 1" marker-start="url(#m0)"/></svg>`)
	self := `<svg width="10" height="10"><marker id="m"><path d="M0 0L1 1L2 2" marker-mid="url(#m)"/></marker><path d="M0 0L1 1L2 2" marker-mid="url(#m)"/></svg>`
	for name, src := range map[string]string{"many": many, "chain": chain.String()} {
		d := parse(t, src)
		drawDoc(t, d, 10, 10)
		found := false
		for _, w := range d.Warnings() {
			found = found || w.Code == warn.LimitReached
		}
		if !found {
			t.Errorf("%s: no limit warning in %+v", name, d.Warnings())
		}
	}
	d := parse(t, self)
	drawDoc(t, d, 10, 10)
	if ws := d.Warnings(); len(ws) != 0 {
		t.Errorf("a marker that marks itself warned %+v", ws)
	}
}

// p returns the point (x, y).
func p(x, y float64) typeset.Point { return typeset.Point{X: x, Y: y} }
