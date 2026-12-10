package ooxml

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// NSChartDrawing is the chart drawing namespace (ECMA-376 Part 1, 21.3):
// the shapes a chart's drawing part places over the chart. Its sp, grpSp,
// pic, cxnSp and graphicFrame elements hold what the spreadsheet and
// presentation drawings' elements of the same names hold.
const NSChartDrawing = "http://schemas.openxmlformats.org/drawingml/2006/chartDrawing"

// MaxChartShapes caps the anchors read from a chart's drawing part.
// Anti-DoS guard, not spec-mandated: a chart carries a few callouts and
// arrows.
const MaxChartShapes = 256

// ChartShape is one anchor of a chart's drawing part.
type ChartShape struct {
	// X, Y, Width and Height place the anchor's objects in fractions of
	// the chart's frame, held to it.
	X, Y, Width, Height float64
	// Absolute marks an absSizeAnchor (21.3.2.1), whose size is a length
	// rather than a fraction: X and Y alone are read.
	Absolute bool
	// Objects lists the anchor's shapes, groups, pictures, connectors and
	// graphic frames, in the chart drawing namespace.
	Objects []*Element
}

// ChartShapes reads the anchors of a chart drawing part's root
// (21.3.2.18 userShapes): each relSizeAnchor (21.3.2.21) placed by its
// from and to markers, each absSizeAnchor marked. It reads at most
// [MaxChartShapes] anchors and reports whether the root holds more.
func ChartShapes(root *Element) ([]ChartShape, bool) {
	var out []ChartShape
	for _, a := range root.Kids() {
		if a.Space != NSChartDrawing || a.Local != "relSizeAnchor" && a.Local != "absSizeAnchor" {
			continue
		}
		if len(out) == MaxChartShapes {
			return out, true
		}
		s := ChartShape{Absolute: a.Local == "absSizeAnchor"}
		s.X, s.Y = chartFraction(a.Child(NSChartDrawing, "from"))
		if !s.Absolute {
			tx, ty := chartFraction(a.Child(NSChartDrawing, "to"))
			s.Width, s.Height = math.Max(0, tx-s.X), math.Max(0, ty-s.Y)
		}
		for _, obj := range a.Kids() {
			if obj.Space != NSChartDrawing {
				continue
			}
			switch obj.Local {
			case "sp", "grpSp", "pic", "cxnSp", "graphicFrame":
				s.Objects = append(s.Objects, obj)
			}
		}
		out = append(out, s)
	}
	return out, false
}

// chartFraction reads the x and y of a chart drawing's marker (21.3.2.22
// x, 21.3.2.24 y), fractions of the chart's width and height, held to
// the chart.
func chartFraction(m *Element) (float64, float64) {
	read := func(local string) float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(textOf(m.Child(NSChartDrawing, local))), 64)
		if err != nil || !numeric.Finite(v) {
			return 0
		}
		return math.Max(0, math.Min(v, 1))
	}
	return read("x"), read("y")
}
