package css

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// GradientPoints places a gradient written in the legacy -webkit-gradient()
// syntax by points of its box, which the standard gradients cannot name: a
// linear one runs from From to To, a radial one blends the circle of
// centre From and radius FromRadius into the circle of centre To and
// radius ToRadius. The points are Points or Percent of the box's width and
// height from its top-left corner, the radii in points.
type GradientPoints struct {
	From, To             [2]Dimension
	FromRadius, ToRadius float64
}

// parseWebkitGradient parses the arguments of -webkit-gradient(), the
// gradient syntax WebKit shipped before CSS Images 3 and Chromium still
// paints: linear or radial, the start point (with its radius for radial),
// the end point (with its radius), then the stops from(<color>),
// to(<color>) and color-stop(<number> | <percentage>, <color>), at 0, 1
// and the offset given, clamped to 0 to 1 and sorted by offset, as
// Chromium sorts them. A point is two of left, center, right, top, bottom,
// a number of pixels or a percentage. The gradient pads past its ends.
func parseWebkitGradient(args []token) (*gradientSpec, bool) {
	parts := splitCommas(args)
	if len(parts) < 3 {
		return nil, false
	}
	k, ok := keyword(parts[0])
	if !ok || k != "linear" && k != "radial" {
		return nil, false
	}
	g := &gradientSpec{kind: LinearGradient, points: &GradientPoints{}}
	var stopsFrom int
	if k == "linear" {
		var ok0, ok1 bool
		g.points.From, ok0 = webkitPoint(parts[1])
		g.points.To, ok1 = webkitPoint(parts[2])
		if !ok0 || !ok1 {
			return nil, false
		}
		stopsFrom = 3
	} else {
		if len(parts) < 5 {
			return nil, false
		}
		g.kind = RadialGradient
		var ok0, ok1, ok2, ok3 bool
		g.points.From, ok0 = webkitPoint(parts[1])
		g.points.FromRadius, ok1 = webkitRadius(parts[2])
		g.points.To, ok2 = webkitPoint(parts[3])
		g.points.ToRadius, ok3 = webkitRadius(parts[4])
		if !ok0 || !ok1 || !ok2 || !ok3 {
			return nil, false
		}
		stopsFrom = 5
	}
	type stop struct {
		at float64
		c  colorValue
	}
	var stops []stop
	for _, p := range parts[stopsFrom:] {
		t, ok := single(p)
		if !ok || t.typ != tFunction || len(stops) >= maxGradientStops {
			return nil, false
		}
		in := splitCommas(significant(t.children))
		var at float64
		var col []token
		switch lower(t.value) {
		case "from", "to":
			if len(in) != 1 {
				return nil, false
			}
			if lower(t.value) == "to" {
				at = 1
			}
			col = in[0]
		case "color-stop":
			if len(in) != 2 {
				return nil, false
			}
			v, ok := single(in[0])
			if !ok {
				return nil, false
			}
			switch v.typ { //nolint:exhaustive // a stop's offset is a number or a percentage
			case tNumber:
				at = v.num
			case tPercentage:
				at = v.num / 100
			default:
				return nil, false
			}
			if !numeric.Finite(at) {
				return nil, false
			}
			col = in[1]
		default:
			return nil, false
		}
		ct, ok := single(col)
		if !ok {
			return nil, false
		}
		c, ok := parseColor(ct)
		if !ok {
			return nil, false
		}
		stops = append(stops, stop{at: min(max(at, 0), 1), c: c})
	}
	slices.SortStableFunc(stops, func(a, b stop) int {
		switch {
		case a.at < b.at:
			return -1
		case a.at > b.at:
			return 1
		}
		return 0
	})
	for _, s := range stops {
		g.stops = append(g.stops, stopSpec{color: s.c, pos: pctLength(s.at * 100), hasPos: true})
	}
	return g, true
}

// webkitPoint parses a point of -webkit-gradient(): a horizontal then a
// vertical part, each a keyword, a number of pixels or a percentage.
func webkitPoint(v []token) ([2]Dimension, bool) {
	if len(v) != 2 {
		return [2]Dimension{}, false
	}
	var out [2]Dimension
	for i, t := range v {
		switch t.typ { //nolint:exhaustive // a point's part is a keyword, a number or a percentage
		case tNumber:
			out[i] = Pts(t.num * Pt)
		case tPercentage:
			out[i] = Dimension{Kind: Percent, Value: t.num / 100}
		case tIdent:
			k := lower(t.value)
			switch {
			case k == "center":
				out[i] = Dimension{Kind: Percent, Value: 0.5}
			case i == 0 && k == "left" || i == 1 && k == "top":
				out[i] = Dimension{Kind: Percent}
			case i == 0 && k == "right" || i == 1 && k == "bottom":
				out[i] = Dimension{Kind: Percent, Value: 1}
			default:
				return [2]Dimension{}, false
			}
		default:
			return [2]Dimension{}, false
		}
		if !numeric.Finite(out[i].Value) {
			return [2]Dimension{}, false
		}
	}
	return out, true
}

// webkitRadius parses a radius of -webkit-gradient(): a non-negative
// number of pixels, returned in points.
func webkitRadius(v []token) (float64, bool) {
	t, ok := single(v)
	if !ok || t.typ != tNumber || !numeric.Finite(t.num) || t.num < 0 {
		return 0, false
	}
	return t.num * Pt, true
}
