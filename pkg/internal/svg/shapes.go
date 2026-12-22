package svg

import (
	"fmt"
	"math"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// kappa is the control point distance, in radii, of the cubic Bézier that
// approximates a quarter circle: 4/3 (√2 − 1).
const kappa = 0.5522847498307936

// geometry returns the outline of the shape n styled st, in its user
// units (SVG 1.1, 9.2 to 9.7, and 8 for path), nil when the shape draws
// nothing: a rect, circle or ellipse of zero size, a polyline of fewer
// than two points. An error in the attributes renders the shape up to the
// error, or not at all, as SVG 1.1, F.2 asks.
func (r *renderer) geometry(n *html.Node, st *style) []typeset.PathOp {
	lc := r.lc(st)
	num := func(key string, a axis) float64 {
		l, ok := parseLength(r.d.geometryOf(n, key))
		if !ok {
			return 0
		}
		return l.resolve(lc, a)
	}
	switch n.Data {
	case "rect":
		x, y := num("x", axisX), num("y", axisY)
		w, h := num("width", axisX), num("height", axisY)
		if !numeric.Positive(w) || !numeric.Positive(h) {
			return nil
		}
		// SVG 1.1, 9.2: an auto radius takes the other's value, and each
		// is at most half its side.
		rxl, rxok := parseLength(r.d.geometryOf(n, "rx"))
		ryl, ryok := parseLength(r.d.geometryOf(n, "ry"))
		rx, ry := 0.0, 0.0
		if rxok && rxl.v >= 0 {
			rx = rxl.resolve(lc, axisX)
		} else {
			rxok = false
		}
		if ryok && ryl.v >= 0 {
			ry = ryl.resolve(lc, axisY)
		} else {
			ryok = false
		}
		switch {
		case rxok && !ryok:
			ry = rx
		case ryok && !rxok:
			rx = ry
		}
		rx, ry = min(rx, w/2), min(ry, h/2)
		if rx <= 0 || ry <= 0 {
			return rectOps(x, y, w, h)
		}
		return roundRect(x, y, w, h, rx, ry)
	case "circle":
		rad := num("r", axisDiag)
		if !numeric.Positive(rad) {
			return nil
		}
		return ellipseOps(num("cx", axisX), num("cy", axisY), rad, rad)
	case "ellipse":
		rx, ry := num("rx", axisX), num("ry", axisY)
		// SVG 2, 10.4: an auto radius takes the other's value, and a
		// negative one is invalid, which leaves it auto.
		rxl, rxok := parseLength(r.d.geometryOf(n, "rx"))
		ryl, ryok := parseLength(r.d.geometryOf(n, "ry"))
		rxok = rxok && rxl.v >= 0
		ryok = ryok && ryl.v >= 0
		switch {
		case rxok && !ryok:
			ry = rx
		case ryok && !rxok:
			rx = ry
		}
		if !numeric.Positive(rx) || !numeric.Positive(ry) {
			return nil
		}
		return ellipseOps(num("cx", axisX), num("cy", axisY), rx, ry)
	case "line":
		return []typeset.PathOp{
			{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: num("x1", axisX), Y: num("y1", axisY)}}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{{X: num("x2", axisX), Y: num("y2", axisY)}}},
		}
	case "polyline", "polygon":
		v, _ := parseNumberList(attrOf(n, "points"), 2*maxPathSegments)
		if len(v) < 4 {
			return nil
		}
		ops := make([]typeset.PathOp, 0, len(v)/2+1)
		for i := 0; i+1 < len(v); i += 2 {
			k := typeset.LineTo
			if i == 0 {
				k = typeset.MoveTo
			}
			ops = append(ops, typeset.PathOp{Kind: k, P: [3]typeset.Point{{X: v[i], Y: v[i+1]}}})
		}
		if n.Data == "polygon" {
			ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
		}
		return ops
	case "path":
		ops, ok := parsePath(r.d.geometryOf(n, "d"))
		if !ok {
			if len(ops) >= maxPathSegments {
				r.d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a path of more than %d segments was cut short", maxPathSegments))
			}
		}
		return trimTrailingMove(ops)
	}
	return nil
}

// trimTrailingMove drops moveto operators that end the path: they draw
// nothing and would leave an empty subpath.
func trimTrailingMove(ops []typeset.PathOp) []typeset.PathOp {
	for len(ops) > 0 && ops[len(ops)-1].Kind == typeset.MoveTo {
		ops = ops[:len(ops)-1]
	}
	return ops
}

// ellipseOps returns the ellipse of centre (cx, cy) and radii rx, ry as
// four cubic Béziers, starting at the rightmost point and turning
// clockwise on screen, the direction SVG 2, 10.4 draws it in.
func ellipseOps(cx, cy, rx, ry float64) []typeset.PathOp {
	kx, ky := float64(rx*kappa), float64(ry*kappa)
	pt := func(x, y float64) typeset.Point { return typeset.Point{X: x, Y: y} }
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{pt(cx+rx, cy)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(cx+rx, cy+ky), pt(cx+kx, cy+ry), pt(cx, cy+ry)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(cx-kx, cy+ry), pt(cx-rx, cy+ky), pt(cx-rx, cy)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(cx-rx, cy-ky), pt(cx-kx, cy-ry), pt(cx, cy-ry)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(cx+kx, cy-ry), pt(cx+rx, cy-ky), pt(cx+rx, cy)}},
		{Kind: typeset.ClosePath},
	}
}

// roundRect returns the rectangle at (x, y) of w by h with corners of
// radii rx and ry, drawn as SVG 1.1, 9.2 lays it out.
func roundRect(x, y, w, h, rx, ry float64) []typeset.PathOp {
	kx, ky := float64(rx*kappa), float64(ry*kappa)
	pt := func(px, py float64) typeset.Point { return typeset.Point{X: px, Y: py} }
	line := func(px, py float64) typeset.PathOp {
		return typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{pt(px, py)}}
	}
	curve := func(a, b, c typeset.Point) typeset.PathOp {
		return typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{a, b, c}}
	}
	r, b := x+w, y+h
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{pt(x+rx, y)}},
		line(r-rx, y),
		curve(pt(r-rx+kx, y), pt(r, y+ry-ky), pt(r, y+ry)),
		line(r, b-ry),
		curve(pt(r, b-ry+ky), pt(r-rx+kx, b), pt(r-rx, b)),
		line(x+rx, b),
		curve(pt(x+rx-kx, b), pt(x, b-ry+ky), pt(x, b-ry)),
		line(x, y+ry),
		curve(pt(x, y+ry-ky), pt(x+rx-kx, y), pt(x+rx, y)),
		{Kind: typeset.ClosePath},
	}
}

// shape draws a basic shape or a path, styled st: its fill, then its
// stroke (SVG 1.1, 11.1), then its markers (SVG 2, 13.7), or in the order
// a paint-order asks for (SVG 2, 13.8). Opacity on a shape that paints
// only one of the two and no marker folds into its colour, which is
// exact; otherwise it opens a group, which the markers are drawn in too.
// A gradient stroke fills the stroke's outline with the gradient, as the
// typeset model strokes in one colour. A shape that paints nothing itself
// still shows what its filter generates, a flood or a tile (Filter Effects
// 1, 6), as resvg and Chromium draw it.
//
// # Corpus evidence
//
//   - resvg filters/filter/with-region-and-skew-on-intermediate-result: a
//     rectangle of fill none whose filter floods green.
func (r *renderer) shape(n *html.Node, st *style, s sink, depth int) {
	if !st.visible {
		return
	}
	ops := r.geometry(n, st)
	if len(ops) == 0 {
		return
	}
	box := opsBBox(ops)
	r.mark(s, strokeBBox(r, st, box), nil)
	var fill *typeset.Fill
	if n.Data != "line" {
		fill = r.fillOf(st, box)
	}
	stroke, strokeSh := r.strokeOf(st, box)
	scaleDashes(n, stroke, ops)
	marked := n.Data != "rect" && n.Data != "circle" && n.Data != "ellipse" &&
		(st.markerStart != "" || st.markerMid != "" || st.markerEnd != "")
	if fill == nil && stroke == nil && !marked && st.filter == "" {
		return
	}
	if fill != nil && stroke != nil || marked || st.clipPath != "" || st.grouped() {
		inner, done := r.open(s, n, st, &box)
		defer done()
		s = inner
	} else {
		s.alpha *= st.opacity
	}
	if s.alpha <= 0 {
		return
	}
	markers := func() {
		if marked {
			r.markers(n, st, s, ops, depth)
		}
	}
	fill = withAlpha(fill, s.alpha)
	var outline *typeset.Fill
	if strokeSh != nil {
		outline = withAlpha(strokeSh, s.alpha)
	} else {
		stroke = strokeAlpha(stroke, s.alpha)
	}
	if fill == nil && stroke == nil {
		markers()
		return
	}
	ps := s
	if st.nonScalingStroke && stroke != nil {
		var ok bool
		if ops, fill, outline, ps, ok = r.inHostSpace(ops, fill, outline, s); !ok {
			return
		}
	}
	var caps []typeset.PathOp
	if stroke != nil && stroke.Cap != typeset.ButtCap {
		ops, caps = zeroLengthCaps(ops, stroke)
	}
	capFill := func() *typeset.Fill {
		if outline != nil {
			return outline
		}
		return &typeset.Fill{Color: stroke.Color}
	}
	paintFill := func() {
		if fill != nil && len(ops) > 0 {
			r.emitPaint(ps, &typeset.Path{Ops: ops, Fill: fill})
		}
	}
	paintStroke := func() {
		switch {
		case strokeSh != nil:
			if o := strokeOutline(ops, stroke); outline != nil && len(o) > 0 {
				r.emitPaint(ps, &typeset.Path{Ops: o, Fill: outline})
			}
		case stroke != nil && len(ops) > 0:
			r.emit(ps, &typeset.Path{Ops: ops, Stroke: stroke})
		}
		if len(caps) > 0 && (strokeSh == nil || outline != nil) {
			r.emitPaint(ps, &typeset.Path{Ops: caps, Fill: capFill()})
		}
	}
	if st.markersAt == 0 {
		markers()
	}
	switch {
	case st.strokeFirst:
		paintStroke()
		if st.markersAt == 1 {
			markers()
		}
		paintFill()
	case strokeSh == nil && len(ops) > 0 && st.markersAt != 1 && (fill == nil || fill.Tiling == nil || fill.Color.A >= 1):
		// One path fills, then strokes (ISO 32000-1, 8.5.3.1).
		r.emit(ps, &typeset.Path{Ops: ops, Fill: fill, Stroke: stroke})
		if len(caps) > 0 {
			r.emitPaint(ps, &typeset.Path{Ops: caps, Fill: capFill()})
		}
	default:
		paintFill()
		if st.markersAt == 1 {
			markers()
		}
		paintStroke()
	}
	if st.markersAt == 2 {
		markers()
	}
}

// inHostSpace moves a shape's geometry and paints into the host coordinate
// space, the CSS pixels of the drawing's viewport, and returns the sink
// that draws them back where they belong: a stroke then takes its width
// and dashes in that space, whatever transforms and viewBox scale the
// shape (SVG 2, 13.6, non-scaling-stroke). It reports false when the
// transform cannot be inverted, which draws nothing.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints a stroke 2 user units wide under a
//     viewBox scaling by 4, and under scale(3 1) inside it, 2 CSS pixels
//     wide, the path written in CSS pixels; dashes of 5 user units are 5
//     CSS pixels long.
func (r *renderer) inHostSpace(ops []typeset.PathOp, fill, outline *typeset.Fill, s sink) ([]typeset.PathOp, *typeset.Fill, *typeset.Fill, sink, bool) {
	m := mul(r.host, s.ctm)
	inv, ok := invert(m)
	if !ok {
		return nil, nil, nil, s, false
	}
	r.hostUsed = true
	moved := func(f *typeset.Fill) *typeset.Fill {
		if f == nil || f.Shading == nil && f.Tiling == nil {
			return f
		}
		c := *f
		if c.Tiling != nil {
			t := *c.Tiling
			t.Transform = mul(m, t.Transform)
			c.Tiling = &t
			return &c
		}
		sh := *c.Shading
		sh.Transform = mul(m, sh.Transform)
		c.Shading = &sh
		return &c
	}
	return transformOps(ops, m), moved(fill), moved(outline), s.with(inv), true
}

// zeroLengthCaps splits the zero-length subpaths out of ops: SVG 1.1,
// 11.4 draws their round or square cap, a disc or an axis-aligned square
// of the stroke width centred on the point, which a PDF viewer may leave
// out. It returns ops without them and the caps' outlines.
func zeroLengthCaps(ops []typeset.PathOp, s *typeset.Stroke) ([]typeset.PathOp, []typeset.PathOp) {
	var keep, caps []typeset.PathOp
	half := float64(s.Width / 2)
	for i := 0; i < len(ops); {
		j := i + 1
		for j < len(ops) && ops[j].Kind != typeset.MoveTo {
			j++
		}
		sub := ops[i:j]
		p := sub[0].P[0]
		zero := sub[0].Kind == typeset.MoveTo && len(sub) > 1
		for _, op := range sub[1:] {
			for _, q := range op.P[:pointsOf(op.Kind)] {
				zero = zero && q == p
			}
		}
		switch {
		case !zero:
			keep = append(keep, sub...)
		case s.Cap == typeset.RoundCap:
			caps = append(caps, ellipseOps(p.X, p.Y, half, half)...)
		default:
			caps = append(caps, rectOps(p.X-half, p.Y-half, s.Width, s.Width)...)
		}
		i = j
	}
	return keep, caps
}

// withAlpha returns f with its colours' alpha multiplied by a, nil when
// nothing is left to paint.
func withAlpha(f *typeset.Fill, a float64) *typeset.Fill {
	if f == nil || a >= 1 {
		return f
	}
	c := *f
	if c.Tiling != nil {
		// The alpha of a pattern fill's colour is the opacity the pattern
		// paints at ([renderer.emitPaint]).
		c.Color.A *= a
		if c.Color.A <= 0 {
			return nil
		}
		return &c
	}
	if c.Shading == nil {
		c.Color.A *= a
		if c.Color.A <= 0 {
			return nil
		}
		return &c
	}
	sh := *c.Shading
	sh.Stops = append([]typeset.ColorStop(nil), sh.Stops...)
	for i := range sh.Stops {
		sh.Stops[i].Color.A *= a
	}
	if !anyOpaque(sh.Stops) {
		return nil
	}
	c.Shading = &sh
	return &c
}

// scaleDashes scales the dashes of s, the stroke of the shape n whose path
// is ops, by the path's length over the one pathLength states (SVG 2,
// 9.6.1): the author's length for the whole path, every subpath counted. A
// zero or unreadable pathLength leaves the line solid, and a negative one
// changes nothing. The length is the path's in user space, which a
// non-scaling stroke measures its dashes by too.
//
// # Corpus evidence
//
//   - resvg painting/stroke-dasharray/path-length-on-rect.
//   - probe, html: Chromium 156 scales a dash array, percentages included,
//     and its offset; draws a line of pathLength "0" or "6px" solid; reads
//     "-3", and a pathLength on a group, as none; and dashes a non-scaling
//     stroke 30 user units long, doubled by a viewBox, at pathLength 3 and
//     dash 1, every 10 CSS pixels.
func scaleDashes(n *html.Node, s *typeset.Stroke, ops []typeset.PathOp) {
	if s == nil || len(s.Dash) == 0 {
		return
	}
	v, ok := attrOK(n, "pathLength")
	if !ok {
		return
	}
	k := 0.0
	if l, good := parseNumberList(v, 1); good && len(l) == 1 {
		if l[0] < 0 {
			return
		}
		k = pathLength(ops) / l[0]
	}
	sum := 0.0
	for i := range s.Dash {
		s.Dash[i] *= k
		sum += s.Dash[i]
	}
	s.DashPhase *= k
	if !numeric.PositiveFinite(sum) || !numeric.Finite(s.DashPhase) {
		s.Dash, s.DashPhase = nil, 0
	}
}

// strokeAlpha returns s with its colour's alpha multiplied by a, nil when
// nothing is left to paint.
func strokeAlpha(s *typeset.Stroke, a float64) *typeset.Stroke {
	if s == nil || a >= 1 {
		return s
	}
	c := *s
	c.Color.A *= a
	if c.Color.A <= 0 {
		return nil
	}
	return &c
}

// strokeOf returns the stroke of a shape styled st (SVG 1.1, 11.4), nil
// when it has none: no stroke paint, or a zero width. A gradient or a
// pattern stroke also returns the fill that paints the stroke's outline,
// its alpha multiplied by stroke-opacity, and the stroke's colour is then
// meaningless.
func (r *renderer) strokeOf(st *style, box bbox) (*typeset.Stroke, *typeset.Fill) {
	if st.stroke.kind == paintNone || st.strokeOpacity <= 0 {
		return nil, nil
	}
	w := st.strokeWidth.resolve(r.lc(st), axisDiag)
	if !numeric.Positive(w) {
		return nil, nil
	}
	var sh *typeset.Fill
	c := typeset.Black
	p := st.stroke
	if p.kind == paintURL {
		if f, ok := r.patternFill(p, st, box); ok {
			if f == nil {
				if p.fallback == nil {
					return nil, nil
				}
				p = *p.fallback
			} else if sh = withAlpha(f, st.strokeOpacity); sh == nil {
				return nil, nil
			}
		} else {
			g, fb, ok := r.shading(p, st, box)
			switch {
			case ok && g == nil:
				return nil, nil
			case ok:
				f := withAlpha(&typeset.Fill{Shading: g}, st.strokeOpacity)
				if f == nil {
					return nil, nil
				}
				sh = f
			case fb == nil:
				return nil, nil
			default:
				p = *fb
			}
		}
	}
	if sh == nil {
		var ok bool
		c, ok = r.colorOf(p, st)
		if !ok {
			return nil, nil
		}
		c.A *= st.strokeOpacity
		if c.A <= 0 {
			return nil, nil
		}
	}
	s := &typeset.Stroke{Color: c, Width: w, Cap: st.lineCap, Join: st.lineJoin, Miter: st.miterLimit}
	if len(st.dashArray) > 0 {
		dash := make([]float64, 0, 2*len(st.dashArray))
		sum := 0.0
		for _, l := range st.dashArray {
			v := l.resolve(r.lc(st), axisDiag)
			dash = append(dash, v)
			sum += v
		}
		// An odd count repeats to an even one, and a pattern of zero
		// length draws a solid line (SVG 1.1, 11.4).
		if len(dash)%2 == 1 {
			dash = append(dash, dash...)
		}
		if numeric.PositiveFinite(sum) {
			s.Dash = dash
			off := st.dashOffset.resolve(r.lc(st), axisDiag)
			period := 2 * sum
			if len(st.dashArray)%2 == 0 {
				period = sum
			}
			// The typeset model takes a phase into the pattern, so a
			// negative offset wraps into one period.
			off = math.Mod(off, period)
			if off < 0 {
				off += period
			}
			s.DashPhase = off
		}
	}
	return s, sh
}

// strokeBBox returns box, the bounding box of a shape styled st, grown by
// half its stroke's width on every side when it is stroked: the box a
// link around the shape covers.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 links an a element around a horizontal
//     line 100 user units long under a stroke 10 wide over 110 by 10, the
//     butt caps notwithstanding, and one around an unstroked rectangle
//     over the rectangle alone.
func strokeBBox(r *renderer, st *style, box bbox) bbox {
	if st.stroke.kind == paintNone || !box.ok {
		return box
	}
	w := st.strokeWidth.resolve(r.lc(st), axisDiag)
	if !numeric.Positive(w) {
		return box
	}
	h := float64(w / 2)
	return bbox{x0: box.x0 - h, y0: box.y0 - h, x1: box.x1 + h, y1: box.y1 + h, ok: true}
}
