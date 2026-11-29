package office

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// HatchStyle is how many sets of lines a hatch draws (ODF 1.3, Part 3,
// 19.218 draw:style of draw:hatch).
type HatchStyle uint8

// The hatch styles: one set of lines; two crossing at a right angle;
// three, the third 45 degrees clockwise of the first.
const (
	HatchSingle HatchStyle = iota
	HatchDouble
	HatchTriple
)

// ParseHatchStyle returns the hatch style of a draw:style value, single
// for any value but double and triple.
func ParseHatchStyle(v string) HatchStyle {
	switch v {
	case "double":
		return HatchDouble
	case "triple":
		return HatchTriple
	}
	return HatchSingle
}

// HatchLineWidth is the width of a hatch's lines, in points: the hairline
// LibreOffice strokes them with, 0.1 point in its PDF.
const HatchLineWidth = 0.1

// MaxHatchLines caps the lines of one hatch. Anti-DoS guard, not
// spec-mandated: a hatch of LibreOffice's densest preset, 0.25 mm apart,
// over an A3 page takes about 4,000 lines.
const MaxHatchLines = 1 << 14

// HatchLines returns the lines of a hatch over r (ODF 1.3, Part 3, 16.42.5
// draw:hatch): sets of parallel lines distance points apart, the first
// set at angle degrees counter-clockwise from the horizontal, every set
// through r's top-left corner, as LibreOffice lays a hatch on the area it
// fills. A double hatch adds a set at a right angle, a triple one also a
// set 45 degrees clockwise of the first. Each line spans r's diagonal
// both ways, for a clip to cut. It returns nil for a hatch without
// spacing, an area that is not finite or more than [MaxHatchLines] lines.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, Writer draws the
//     hatch of a page and of a frame in 0.1-point lines through the
//     area's top-left corner; draw:rotation 30 degrees of a triple hatch
//     prints sets at 30, 120 and 165 degrees.
func HatchLines(style HatchStyle, distance, angle float64, r typeset.Rect) []typeset.PathOp {
	if !numeric.PositiveFinite(distance) || !numeric.Finite(r.X) || !numeric.Finite(r.Y) || !numeric.Finite(r.Width) || !numeric.Finite(r.Height) {
		return nil
	}
	angles := []float64{angle}
	switch style {
	case HatchDouble:
		angles = append(angles, angle+90)
	case HatchTriple:
		angles = append(angles, angle+90, angle-45)
	case HatchSingle:
	}
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	reach := float64(detmath.Hypot(r.Width, r.Height) / 2)
	var ops []typeset.PathOp
	for _, a := range angles {
		// With y down, a counter-clockwise angle runs up the page.
		s, c := detmath.Sincos(a * math.Pi / 180)
		dx, dy := c, -s
		nx, ny := s, c
		// The lines pass through the top-left corner: the offsets along
		// the normal of the lines that cross the area.
		o := float64((r.X-cx)*nx) + float64((r.Y-cy)*ny)
		lo := math.Ceil((-reach - o) / distance)
		hi := math.Floor((reach - o) / distance)
		if !numeric.Finite(hi-lo) || hi-lo+1 > MaxHatchLines || float64(len(ops)/2)+hi-lo+1 > MaxHatchLines {
			return nil
		}
		for k := lo; k <= hi; k++ {
			off := o + float64(k*distance)
			px, py := cx+float64(off*nx), cy+float64(off*ny)
			ops = append(ops,
				typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: px - float64(reach*dx), Y: py - float64(reach*dy)}}},
				typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: px + float64(reach*dx), Y: py + float64(reach*dy)}}})
		}
	}
	return ops
}
