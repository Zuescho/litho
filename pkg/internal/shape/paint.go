package shape

import (
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// PaintKind is how an area is painted.
type PaintKind uint8

// The paint kinds (ECMA-376 Part 1, 20.1.8 the fill properties; ODF 1.3
// Part 3, 20.182 draw:fill).
const (
	PaintNone PaintKind = iota
	PaintSolid
	PaintGradient
	PaintPicture
	PaintPattern
)

// Paint is a fill as plain values, for [Fill].
type Paint struct {
	// Kind says which of the fields below paint.
	Kind PaintKind
	// Color is a PaintSolid's colour, a PaintPattern's foreground, and
	// the colour a PaintPicture is painted over: the outline is filled
	// with it first, at its own alpha, unless that alpha is 0.
	Color typeset.Color
	// Background is a PaintPattern's background.
	Background typeset.Color
	// Stops are a PaintGradient's stops, by position in [0, 1]; Angle
	// is a linear gradient's direction in degrees, clockwise from the
	// positive x axis (20.1.8.41 lin ang); Radial makes the gradient run
	// from the box's centre, stop 0, to its corners, stop 1, instead.
	Stops  []typeset.ColorStop
	Angle  float64
	Radial bool
	// Rect makes the gradient run from the box's centre, stop 0, to its
	// edges, stop 1, along rectangles (20.1.10.67 ST_PathShadeType rect);
	// it takes over Radial.
	Rect bool
	// Picture is a PaintPicture's image, stretched over the box unless
	// TileWidth and TileHeight, in points, are both positive, which
	// repeat it from the box's corner at that size.
	Picture               *typeset.ImageSource
	TileWidth, TileHeight float64
	// FillRect is the rectangle a stretched picture fills: its insets
	// from the box's left, top, right and bottom edges as fractions of
	// the box's width and height, a negative one past the box, cut off
	// (20.1.8.30 fillRect). The zero value is the box.
	FillRect [4]float64
	// Opacity is a PaintPicture's constant alpha, from 0 to 1, as
	// [typeset.Group] reads it: zero is replaced by 1.
	Opacity float64
	// Upright is the turn, in degrees clockwise, that the box's owner
	// applies to it and a stretched PaintPicture does not follow: the
	// picture is stretched over the bounding box of the box so turned,
	// upright on the page, about the box's centre. Zero turns the
	// picture with the box.
	Upright float64
	// Pattern is a PaintPattern's preset (20.1.10.51 ST_PresetPatternVal:
	// "pct50", "dkUpDiag", ...).
	Pattern string
}

// Fill returns the fragments that paint the interior of the outline ops,
// fitted to box, with p, filled by [FillRule]:
//
//   - a solid colour as a flat fill;
//   - a gradient as a [typeset.Shading]: linear across the box at the
//     angle, the axis long enough that the box's corners meet stops 0 and
//     1, or radial from the centre as an ellipse through the corners (a
//     DrawingML path gradient of any shape is drawn so); a box with no
//     area paints its first stop;
//   - a picture stretched over the box, or tiled, clipped to the outline,
//     over p.Color when that has any alpha;
//   - a pattern as its background, then its foreground: the line
//     patterns (horizontal, vertical, diagonal, grids, crosses) as lines
//     at the preset's pitch and weight, the others as the foreground at
//     the preset's ink coverage.
//
// An outline that encloses no area, a line, paints nothing: a renderer
// would draw its zero-width fill as a hairline. The gradient's scaled and
// rotWithShape flags (20.1.8.33 gradFill) and a
// picture's source rectangle and tile alignment are not modelled.
//
// Fill takes no context: it reads ops in passes linear in their length,
// and makes at most [maxPictureTiles] tiles or [maxPatternLines] pattern
// lines.
func Fill(ops []typeset.PathOp, box typeset.Rect, p Paint) []typeset.Fragment {
	if !hasArea(ops) {
		return nil
	}
	flat := func(c typeset.Color) *typeset.Path {
		return &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: c, Rule: FillRule}}
	}
	switch p.Kind {
	case PaintSolid:
		return []typeset.Fragment{flat(p.Color)}
	case PaintGradient:
		stops := normalStops(p.Stops)
		if len(stops) == 0 {
			return nil
		}
		if p.Rect {
			if frags := rectGradient(ops, box, stops); frags != nil {
				return frags
			}
		}
		sh := gradientShading(box, stops, p.Angle, p.Radial)
		if sh == nil {
			return []typeset.Fragment{flat(stops[0].Color)}
		}
		return []typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule, Shading: sh}}}
	case PaintPicture:
		if p.Picture == nil || box.Width <= 0 || box.Height <= 0 {
			return nil
		}
		var content []typeset.Fragment
		if numeric.Finite(p.Upright) && math.Mod(p.Upright, 360) != 0 && !tiled(p) {
			content = uprightPicture(box, p)
		} else {
			content = pictureTiles(box, p)
		}
		pic := &typeset.Group{
			Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule}},
			Opacity: p.Opacity,
			Content: content,
		}
		if p.Color.A > 0 {
			return []typeset.Fragment{flat(p.Color), pic}
		}
		return []typeset.Fragment{pic}
	case PaintPattern:
		return patternFill(ops, box, p, flat)
	case PaintNone:
	}
	return nil
}

// hasArea reports whether the outline ops encloses any area: the
// shoelace sum of each subpath over its points, Bézier control points
// included, taken from the subpath's first point, is not zero.
func hasArea(ops []typeset.PathOp) bool {
	var area, sub float64
	var first, last typeset.Point
	open := false
	add := func(p typeset.Point) {
		// From the subpath's first point: far from the origin, the
		// products of absolute coordinates cancel to nothing.
		ax, ay := last.X-first.X, last.Y-first.Y
		bx, by := p.X-first.X, p.Y-first.Y
		sub += float64(ax*by) - float64(bx*ay)
		last = p
	}
	closeSub := func() {
		if open {
			add(first)
			area += math.Abs(sub)
		}
		sub, open = 0, false
	}
	for _, op := range ops {
		switch op.Kind {
		case typeset.MoveTo:
			closeSub()
			first, last, open = op.P[0], op.P[0], true
		case typeset.LineTo:
			add(op.P[0])
		case typeset.CurveTo:
			add(op.P[0])
			add(op.P[1])
			add(op.P[2])
		case typeset.ClosePath:
			closeSub()
		}
	}
	closeSub()
	return area > 1e-9
}

// normalStops returns the stops sorted by position, clamped to [0, 1],
// with a stop at each end, as a shading needs; nil for none.
func normalStops(in []typeset.ColorStop) []typeset.ColorStop {
	if len(in) == 0 {
		return nil
	}
	s := make([]typeset.ColorStop, 0, len(in)+2)
	for _, st := range in {
		if !numeric.Finite(st.Offset) {
			continue
		}
		st.Offset = math.Max(0, math.Min(1, st.Offset))
		s = append(s, st)
	}
	if len(s) == 0 {
		return nil
	}
	slices.SortStableFunc(s, func(a, b typeset.ColorStop) int {
		switch {
		case a.Offset < b.Offset:
			return -1
		case a.Offset > b.Offset:
			return 1
		}
		return 0
	})
	if s[0].Offset > 0 {
		s = append([]typeset.ColorStop{{Offset: 0, Color: s[0].Color}}, s...)
	}
	if last := s[len(s)-1]; last.Offset < 1 || len(s) == 1 {
		s = append(s, typeset.ColorStop{Offset: 1, Color: last.Color})
	}
	return s
}

// gradientShading returns the shading of a gradient over box, nil when
// the box has no area.
func gradientShading(box typeset.Rect, stops []typeset.ColorStop, angle float64, radial bool) *typeset.Shading {
	if box.Width <= 0 || box.Height <= 0 || !numeric.Finite(angle) {
		return nil
	}
	cx, cy := box.X+float64(box.Width/2), box.Y+float64(box.Height/2)
	if radial {
		// The unit circle scaled to the ellipse through the corners.
		return &typeset.Shading{
			Kind: typeset.Radial, From: typeset.Point{}, To: typeset.Point{}, ToRadius: 1, Stops: stops,
			Transform: typeset.Matrix{A: box.Width / math.Sqrt2, D: box.Height / math.Sqrt2, E: cx, F: cy},
		}
	}
	a := angle * math.Pi / 180
	dx, dy := detmath.Cos(a), detmath.Sin(a)
	half := (float64(box.Width*math.Abs(dx)) + float64(box.Height*math.Abs(dy))) / 2
	return &typeset.Shading{
		Kind:  typeset.Axial,
		From:  typeset.Point{X: cx - float64(dx*half), Y: cy - float64(dy*half)},
		To:    typeset.Point{X: cx + float64(dx*half), Y: cy + float64(dy*half)},
		Stops: stops,
	}
}

// rectGradient returns a rectangle path gradient over box clipped to ops:
// the four triangles between the box's centre and its edges, each shaded
// from the centre, stop 0, to its edge, stop 1. nil when the box has no
// area.
//
// # Corpus evidence
//
//   - litho/docx shapes-fills-lines: Word fills a path rect gradient of
//     FFC000 at 0 and 7030A0 at 1 orange at the centre and purple at every
//     edge, the seams running from the corners to the centre.
func rectGradient(ops []typeset.PathOp, box typeset.Rect, stops []typeset.ColorStop) []typeset.Fragment {
	if box.Width <= 0 || box.Height <= 0 {
		return nil
	}
	c := typeset.Point{X: box.X + float64(box.Width/2), Y: box.Y + float64(box.Height/2)}
	tl, tr := typeset.Point{X: box.X, Y: box.Y}, typeset.Point{X: box.X + box.Width, Y: box.Y}
	br, bl := typeset.Point{X: tr.X, Y: box.Y + box.Height}, typeset.Point{X: box.X, Y: box.Y + box.Height}
	tri := func(a, b typeset.Point, edge typeset.Point) typeset.Fragment {
		return &typeset.Path{
			Ops: []typeset.PathOp{
				{Kind: typeset.MoveTo, P: [3]typeset.Point{c}},
				{Kind: typeset.LineTo, P: [3]typeset.Point{a}},
				{Kind: typeset.LineTo, P: [3]typeset.Point{b}},
				{Kind: typeset.ClosePath},
			},
			Fill: &typeset.Fill{Rule: typeset.NonZero, Shading: &typeset.Shading{Kind: typeset.Axial, From: c, To: edge, Stops: stops}},
		}
	}
	return []typeset.Fragment{&typeset.Group{
		Clip: &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule}},
		Content: []typeset.Fragment{
			tri(tl, tr, typeset.Point{X: c.X, Y: box.Y}),
			tri(tr, br, typeset.Point{X: tr.X, Y: c.Y}),
			tri(br, bl, typeset.Point{X: c.X, Y: br.Y}),
			tri(bl, tl, typeset.Point{X: box.X, Y: c.Y}),
		},
	}}
}

// maxPictureTiles caps the copies of a tiled picture. Anti-DoS guard, not
// spec-mandated: past it the picture is stretched, as a tile too small to
// see is no texture anyway.
const maxPictureTiles = 4096

// pictureTiles places a picture fill's image over box.
func pictureTiles(box typeset.Rect, p Paint) []typeset.Fragment {
	tw, th := p.TileWidth, p.TileHeight
	if numeric.PositiveFinite(tw) && numeric.PositiveFinite(th) && math.Ceil(box.Width/tw)*math.Ceil(box.Height/th) <= maxPictureTiles {
		var out []typeset.Fragment
		for y := box.Y; y < box.Y+box.Height; y += th {
			for x := box.X; x < box.X+box.Width; x += tw {
				out = append(out, &typeset.Image{Rect: typeset.Rect{X: x, Y: y, Width: tw, Height: th}, Source: p.Picture})
				if !moves(x, tw) {
					break
				}
			}
			if !moves(y, th) {
				break
			}
		}
		return out
	}
	r := box
	if f := p.FillRect; f != [4]float64{} {
		fw, fh := 1-f[0]-f[2], 1-f[1]-f[3]
		if fw > 0 && fh > 0 {
			r = typeset.Rect{
				X: float64(box.X + float64(f[0]*box.Width)), Y: float64(box.Y + float64(f[1]*box.Height)),
				Width: float64(fw * box.Width), Height: float64(fh * box.Height),
			}
		}
	}
	return []typeset.Fragment{&typeset.Image{Rect: r, Source: p.Picture}}
}

// tiled reports a picture paint that repeats its picture.
func tiled(p Paint) bool {
	return numeric.PositiveFinite(p.TileWidth) && numeric.PositiveFinite(p.TileHeight)
}

// uprightPicture returns the stretched picture of p over the bounding
// box of box turned by p.Upright about its centre, turned back by as
// much, so that it stands upright once its owner turns box.
func uprightPicture(box typeset.Rect, p Paint) []typeset.Fragment {
	sin, cos := detmath.SincosDegrees(p.Upright)
	w := math.Abs(float64(box.Width*cos)) + math.Abs(float64(box.Height*sin))
	h := math.Abs(float64(box.Width*sin)) + math.Abs(float64(box.Height*cos))
	cx, cy := box.X+float64(box.Width/2), box.Y+float64(box.Height/2)
	bb := typeset.Rect{X: cx - float64(w/2), Y: cy - float64(h/2), Width: w, Height: h}
	// The turn back, -Upright, about the centre: y runs downward, so a
	// clockwise turn by t maps (x, y) to (x cos t - y sin t, x sin t +
	// y cos t).
	m := typeset.Matrix{A: cos, B: -sin, C: sin, D: cos}
	m.E = cx - float64(m.A*cx) - float64(m.C*cy)
	m.F = cy - float64(m.B*cx) - float64(m.D*cy)
	return []typeset.Fragment{&typeset.Group{Transform: m, Content: pictureTiles(bb, p)}}
}

// moves reports whether adding step to the coordinate v changes it. Far
// enough from the origin a small step rounds back to v, and a loop that
// steps across a box there would never end.
func moves(v, step float64) bool { return v+step != v }

// patternPixel is the size of one pixel of a preset pattern's 8 by 8
// tile: Office draws the tile at 96 pixels to the inch.
const patternPixel = 0.75

// linePattern is a preset pattern drawn as lines: each direction's lines
// every pitch pixels, weight pixels wide, dashed when dash is set.
type linePattern struct {
	horz, vert, down, up bool
	pitch, weight        float64
	dash                 bool
}

// linePatterns are the line patterns of 20.1.10.51, by name, as their 8 by
// 8 tiles draw them. A diagonal's weight counts the pixels it inks along a
// row, so its stroke is that weight over the square root of 2.
//
// # Corpus evidence
//
//   - litho/pptx: fill-pattern's PowerPoint reference inks a quarter of
//     ltDnDiag, half of dkDnDiag and three eighths of wdDnDiag, and 0.175
//     of dnDiag and upDiag, which this table draws as lines 1.4 pixels wide
//     every 8; drawn so, every line swatch's mean grey lies within 11 of
//     the reference's on 255 but diagCross's, 18 lighter.
var linePatterns = map[string]linePattern{ // a read-only spec table, ECMA-376 Part 1, 20.1.10.51.
	"horz": {horz: true, pitch: 8, weight: 1}, "vert": {vert: true, pitch: 8, weight: 1},
	"ltHorz": {horz: true, pitch: 4, weight: 1}, "ltVert": {vert: true, pitch: 4, weight: 1},
	"dkHorz": {horz: true, pitch: 4, weight: 2}, "dkVert": {vert: true, pitch: 4, weight: 2},
	"narHorz": {horz: true, pitch: 2, weight: 1}, "narVert": {vert: true, pitch: 2, weight: 1},
	"dashHorz": {horz: true, pitch: 4, weight: 1, dash: true}, "dashVert": {vert: true, pitch: 4, weight: 1, dash: true},
	"dnDiag": {down: true, pitch: 8, weight: 1.4}, "upDiag": {up: true, pitch: 8, weight: 1.4},
	"ltDnDiag": {down: true, pitch: 4, weight: 1}, "ltUpDiag": {up: true, pitch: 4, weight: 1},
	"dkDnDiag": {down: true, pitch: 4, weight: 2}, "dkUpDiag": {up: true, pitch: 4, weight: 2},
	"wdDnDiag": {down: true, pitch: 8, weight: 3}, "wdUpDiag": {up: true, pitch: 8, weight: 3},
	"dashDnDiag": {down: true, pitch: 4, weight: 1, dash: true}, "dashUpDiag": {up: true, pitch: 4, weight: 1, dash: true},
	"cross": {horz: true, vert: true, pitch: 8, weight: 1}, "lgGrid": {horz: true, vert: true, pitch: 8, weight: 1},
	"smGrid": {horz: true, vert: true, pitch: 4, weight: 1}, "diagCross": {down: true, up: true, pitch: 8, weight: 1},
}

// patternCoverage is the share of a preset pattern's tile its foreground
// inks, for the patterns drawn as a blend (20.1.10.51), as Office prints
// them: the percentage presets do not ink their nominal share.
//
// # Corpus evidence
//
//   - litho/pptx: fill-pattern's PowerPoint reference, each swatch's mean
//     grey between its background's and its foreground's, inks pct5 0.04,
//     pct10 0.07, pct20 0.13, pct25 0.25, pct30 0.38, pct40 0.47, pct50
//     0.50, pct60 0.63, pct70 0.75, pct75 0.88, pct80 0.94, pct90 0.97, and
//     the shares this table gives the others to within 0.01.
var patternCoverage = map[string]float64{ // a read-only table of Office's preset tiles, ECMA-376 Part 1, 20.1.10.51.
	"pct5": 0.04, "pct10": 0.07, "pct20": 0.13, "pct25": 0.25, "pct30": 0.38, "pct40": 0.47,
	"pct50": 0.50, "pct60": 0.63, "pct70": 0.75, "pct75": 0.88, "pct80": 0.94, "pct90": 0.97,
	"smCheck": 0.5, "lgCheck": 0.5, "dotGrid": 0.13, "smConfetti": 0.13, "lgConfetti": 0.375,
	"horzBrick": 0.37, "diagBrick": 0.18, "solidDmnd": 0.41, "openDmnd": 0.24, "dotDmnd": 0.09,
	"plaid": 0.51, "sphere": 0.59, "weave": 0.31, "divot": 0.10, "shingle": 0.19, "wave": 0.21,
	"trellis": 0.75, "zigZag": 0.25,
}

// maxPatternLines caps the lines of a line pattern. Anti-DoS guard, not
// spec-mandated: past it the pattern is drawn as a blend.
const maxPatternLines = 4096

// patternFill paints a preset pattern.
func patternFill(ops []typeset.PathOp, box typeset.Rect, p Paint, flat func(typeset.Color) *typeset.Path) []typeset.Fragment {
	// A transparent colour paints nothing, and the backend refuses it.
	var out []typeset.Fragment
	if p.Background.A > 0 {
		out = append(out, flat(p.Background))
	}
	if p.Color.A <= 0 {
		return out
	}
	if lp, ok := linePatterns[p.Pattern]; ok {
		if lines := patternLines(box, lp); lines != nil {
			w := lp.weight * patternPixel
			if lp.down || lp.up {
				w /= math.Sqrt2
			}
			stroke := &typeset.Stroke{Color: p.Color, Width: w}
			if lp.dash {
				stroke.Dash = []float64{4 * patternPixel, 4 * patternPixel}
			}
			return append(out, &typeset.Group{
				Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule}},
				Content: []typeset.Fragment{&typeset.Path{Ops: lines, Stroke: stroke}},
			})
		}
	}
	cov, ok := patternCoverage[p.Pattern]
	if !ok {
		if lp, isLine := linePatterns[p.Pattern]; isLine {
			cov = math.Min(1, lp.weight/lp.pitch*(btoi(lp.horz)+btoi(lp.vert)+btoi(lp.down)+btoi(lp.up)))
		} else {
			cov = 0.5
		}
	}
	return append(out, &typeset.Group{Opacity: cov, Content: []typeset.Fragment{flat(p.Color)}})
}

// btoi is 1 for true.
func btoi(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// patternLines returns the lines of a line pattern over box, nil past
// maxPatternLines.
func patternLines(box typeset.Rect, lp linePattern) []typeset.PathOp {
	step := float64(lp.pitch * patternPixel)
	if box.Width <= 0 || box.Height <= 0 || (box.Width+box.Height)/step*4 > maxPatternLines {
		return nil
	}
	pt := func(x, y float64) [3]typeset.Point { return [3]typeset.Point{{X: x, Y: y}} }
	var ops []typeset.PathOp
	line := func(x0, y0, x1, y1 float64) {
		ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: pt(x0, y0)}, typeset.PathOp{Kind: typeset.LineTo, P: pt(x1, y1)})
	}
	x0, y0, x1, y1 := box.X, box.Y, box.X+box.Width, box.Y+box.Height
	if lp.horz {
		for y := y0 + float64(step/2); y < y1; y += step {
			line(x0, y, x1, y)
			if !moves(y, step) {
				break
			}
		}
	}
	if lp.vert {
		for x := x0 + float64(step/2); x < x1; x += step {
			line(x, y0, x, y1)
			if !moves(x, step) {
				break
			}
		}
	}
	// Diagonals at 45 degrees, a pitch apart along each axis.
	if lp.down {
		for d := -box.Height; d < box.Width; d += step {
			line(x0+d, y0, x0+d+box.Height, y1)
		}
	}
	if lp.up {
		for d := 0.0; d < box.Width+box.Height; d += step {
			line(x0+d, y0, x0+d-box.Height, y1)
		}
	}
	return ops
}

// Shade returns the colour c as a path's fill mode m paints it: darker or
// lighter by the shares LibreOffice's custom shape engine uses (darken
// 40%, darkenLess 20% toward black; lighten 40%, lightenLess 20% toward
// white); c itself for the other modes.
func Shade(c typeset.Color, m FillMode) typeset.Color {
	toward := func(t, f float64) typeset.Color {
		return typeset.Color{R: c.R + float64((t-c.R)*f), G: c.G + float64((t-c.G)*f), B: c.B + float64((t-c.B)*f), A: c.A}
	}
	switch m {
	case FillDarken:
		return toward(0, 0.4)
	case FillDarkenLess:
		return toward(0, 0.2)
	case FillLighten:
		return toward(1, 0.4)
	case FillLightenLess:
		return toward(1, 0.2)
	case FillNorm, FillNone:
	}
	return c
}
