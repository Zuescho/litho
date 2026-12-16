package xlsx

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// reach returns the [sheet.Drawing.Reach] of a drawing of leaves, nil when
// none of them can paint past the anchor's box: a turned leaf or one
// under a 3-D camera ([leaf.whole]), an outlined shape, whose outline's
// outer half Excel prints past the box, a leaf with effects that paint
// outside it ([leaf.paintsEffects]) and a shape whose text can run past
// it ([leaf.runsOver]). The reach lays that text out with fonts under the
// context it is called with: it holds fonts, and so does not outlive the
// conversion. Excel prints every page these reach, as far as they paint.
//
// The box is what the leaves paint, as [reader.composite] draws them: a
// shape's geometry and outline, a picture's box, an extrusion's walls,
// under the leaf's turn or its camera, the leaves that are not drawn
// whole within their clip, what their effects paint ([leaf.effectInk])
// and the box of a shape whose text runs past it; the lines of that text
// are a box of their own ([leaf.textInk]). A soft edge, which
// paints within the shape, is not counted. The anchors' box itself is
// not: a turned shape's anchor holds its unturned box, which can end past
// a break that nothing it paints reaches, and a turned ellipse counts by
// its curve, not by its turned box.
//
// # Corpus evidence
//
//   - probe, xlsx: x62a-painted-extent-rest prints one page for a
//     rectangle of 200 by 20 points turned 45 degrees whose anchor, the
//     20 by 200 box a quarter turn stores, ends 10 points past the break
//     and whose turned outline ends 12.2 points above it (litho printed a
//     second, empty page), and one page for an ellipse of 200 by 60
//     turned 30 degrees whose curve ends 9.7 points above the break and
//     whose turned box ends 10 points past it.
//   - probe, xlsx: x61a-painted-extent prints on a second page what a
//     rectangle with a 1-point outline, anchored about 5 points above a
//     page break, paints past it, to the edge of its geometry: below the
//     second page's top margin of 54 its ink ends at 80.5 turned 30
//     degrees, 80.5 turned 60, 57.5 under the isometricOffAxis1Right
//     camera, 89.2 over a hard shadow moved 40 points down, 60.8 inside a
//     24-point outline; turned 30 beside a column break, 7.1 points into
//     the next column, and on the first page down to 359.2 (litho cut it
//     at the last row's bottom, 330).
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/3D_Rotation_Parallel prints
//     a second page holding 5.5 points of a picture under an isometric
//     camera whose anchor ends above the break, and the projected corner
//     of another to 366.5 points across, past its anchor's column.
//   - libreoffice/xlsx: sc/tdf142881 prints the end of a bar turned 315
//     degrees whole below the last row of its second page: 7,927 inked
//     pixels at 144 dpi where it ends, against 1,454 cut at that row and
//     7,902 drawn whole; litho/xlsx: shapes_textboxes its turned box whole
//     below its last row (4,528 pixels, 3,188 cut, 4,527 whole).
func reach(fonts *text.Fonts, leaves []leaf, grow float64) func(context.Context, typeset.Rect) []typeset.Rect {
	paints := false
	for i := range leaves {
		l := &leaves[i]
		if l.whole() || l.paintsEffects() || (l.geom != nil && grow > 0) || l.runsOver() {
			paints = true
			break
		}
	}
	if !paints {
		return nil
	}
	return func(ctx context.Context, rect typeset.Rect) []typeset.Rect {
		b, all := newInk(), newInk()
		var lines []typeset.Rect
		clip := typeset.Rect{X: rect.X - grow, Y: rect.Y - grow, Width: float64(rect.Width + 2*grow), Height: float64(rect.Height + 2*grow)}
		for i := range leaves {
			leaves[i].paintedInk(&b, rect, clip)
			if t, ok := leaves[i].textInk(ctx, fonts, &b, rect, clip); ok {
				all.join(t)
				if r, ok := t.rect(); ok {
					lines = append(lines, r)
				}
			}
		}
		all.join(b)
		if out, ok := all.rect(); !ok || out == rect {
			return nil
		}
		var parts []typeset.Rect
		if r, ok := b.rect(); ok {
			parts = append(parts, r)
		}
		return append(parts, lines...)
	}
}

// paintedInk adds to b the bounds of what the leaf paints for the anchor's
// box rect, those of a leaf not drawn whole cut to clip, its shadow
// uncut ([reach]).
func (l *leaf) paintedInk(b *ink, rect, clip typeset.Rect) {
	box := l.box(rect)
	var content []typeset.Fragment
	if l.pic != nil {
		content = []typeset.Fragment{&typeset.Image{Rect: box}}
	} else if l.geom != nil {
		content = opaque(l.style.Paint(l.geom, box))
	}
	if len(content) == 0 {
		return
	}
	var drawn []typeset.Fragment
	m, turned := l.matrix(box)
	switch {
	case l.scene != nil:
		var outlines text.Outlines
		sol := l.solid(box)
		drawn = append(drawn, sol.Under...)
		drawn = append(drawn, onFront(l.scene, content, box, l.rot, l.flipH, l.flipV, m, &outlines, nil)...)
		drawn = append(drawn, sol.Over...)
	case turned:
		drawn = []typeset.Fragment{&typeset.Group{Transform: m, Content: content}}
	default:
		drawn = content
	}
	if !turned {
		m = typeset.Identity
	}
	painted := newInk()
	painted.add(drawn, typeset.Identity, 0)
	if !l.whole() {
		painted.cut(clip)
	}
	b.join(painted)
	if l.fx != nil {
		l.effectInk(b, content, box, m)
	}
}

// runsOver reports a leaf whose text may run past its box: a shape's
// text that does not clip, laid out flat ([leaf.overflows]).
func (l *leaf) runsOver() bool {
	return l.geom != nil && l.text != nil && !l.text.clips && !l.text.upright && l.text.scene == nil && l.scene == nil
}

// textInk returns the box of the lines of the leaf's text, under the
// leaf's transform, where they pass clip for the anchor's box rect, and
// adds the leaf's own box to b: Excel prints the pages text running past
// its box reaches ([leaf.overflows]), and those the box reaches, but not
// those the box would reach grown to the lines. A turned leaf's text
// counts where it runs past its box, as the text of one drawn within its
// clip does. False for text that stays within.
//
// # Corpus evidence
//
//   - probe, xlsx: x63a-painted-extent-bounds's textwide, an unfilled
//     borderless text box B12:H16 whose 14 one-word lines run in column B
//     past a row break after row 19, with a column break after E, prints
//     three pages: above the break A to E and F to H, which the box
//     reaches, and below it A to E, which the lines reach; not F to H
//     below the break, which the box grown to its lines would reach.
func (l *leaf) textInk(ctx context.Context, fonts *text.Fonts, b *ink, rect, clip typeset.Rect) (ink, bool) {
	if !l.runsOver() {
		return ink{}, false
	}
	box := l.box(rect)
	ext, ok := l.text.extent(ctx, fonts, shape.TextRect(l.geom, box))
	if !ok {
		return ink{}, false
	}
	m, turned := l.matrix(box)
	if !turned {
		m = typeset.Identity
	}
	if l.whole() && within(ext, box) || !l.whole() && !l.overflows(ext, box, clip) {
		return ink{}, false
	}
	t := newInk()
	t.box(m, ext.X, ext.Y, ext.X+ext.Width, ext.Y+ext.Height)
	b.box(m, box.X, box.Y, box.X+box.Width, box.Y+box.Height)
	return t, true
}

// within reports whether r lies within o.
func within(r, o typeset.Rect) bool {
	return r.X >= o.X && r.Y >= o.Y && r.X+r.Width <= o.X+o.Width && r.Y+r.Height <= o.Y+o.Height
}

// paintsEffects reports a leaf whose effects paint past its silhouette:
// an outer shadow, a preset shadow, a glow or a reflection.
func (l *leaf) paintsEffects() bool {
	return l.fx != nil && (l.fx.Shadow != nil || l.fx.Preset != nil || glows(l.fx.Glow) || l.fx.Reflection != nil)
}

// glows reports a glow that is drawn: of a colour not fully transparent
// and a radius above 0.
func glows(g *css.OfficeGlow) bool {
	return g != nil && g.Color.A > 0 && effectRadius(g.Radius) > 0
}

// effectInk adds to b the bounds of what the effects of a leaf whose box
// is box and whose content is content paint under the leaf's transform
// m, past the clip, as [underEffects] draws them: an outer shadow's
// silhouette through the shadow's map, grown by its blur radius, as far
// as the Gaussian of a third of that radius draws its bitmap; the copies
// of a preset shadow through theirs ([officefx.PresetMaps]); the
// silhouette grown by a glow's radius, the box of the glow's bitmap; and
// the content through a reflection's map, grown by its blur radius,
// whatever its fade. The effects of the runs of its text are not counted.
//
// # Corpus evidence
//
//   - probe, xlsx: x62a-painted-extent-rest prints a second page for an
//     outer shadow blurred 40 points and not moved, under a rectangle that
//     ends 5.5 points above the break: its ink reaches 8.5 points below
//     the second page's top margin.
//   - probe, xlsx: x63a-painted-extent-bounds prints a second page for the
//     same shadow under a rectangle ending 30 points above the break, which
//     the whole radius passes by 10 points and half of it does not reach;
//     its fitblur, fitted to a page across with such a shadow 25 points
//     left of column L's right edge, prints columns 37.68 points apart,
//     the zoom that fits A to M, which the whole radius reaches.
//   - probe, xlsx: x62a-painted-extent-rest prints a second page for a
//     red glow of 20 points round the same rectangle: its ink reaches 7.8
//     points below the second page's top margin. x63a-painted-extent-bounds
//     prints one for the glow round a rectangle ending 12 points above the
//     break, which the whole radius passes and half of it does not reach.
//   - probe, xlsx: x62a-painted-extent-rest prints a second page for a
//     full reflection under the same rectangle, mirrored about its bottom
//     edge and fading from 52 % to 0.3 % opacity: its ink reaches 86
//     points below the second page's top margin, of the 109 the mirrored
//     rectangle reaches past the break. x63a-painted-extent-bounds prints
//     one for a rectangle 165 points tall ending 120 points above the
//     break whose reflection fades to nothing at half its height: the
//     mirrored rectangle passes the break by 45 points, what the fade
//     leaves ends 37.5 points above it.
//   - probe, xlsx: x62a-painted-extent-rest prints a second page for
//     the preset shadow shdw1 moved 40 points down from a rectangle that
//     ends 5.5 points above the break: its ink reaches 35.2 points below
//     the second page's top margin, as a hard outer shadow moved 40
//     points does in x61a-painted-extent.
func (l *leaf) effectInk(b *ink, content []typeset.Fragment, box typeset.Rect, m typeset.Matrix) {
	fx := l.fx
	if fx.Shadow != nil {
		if sm, ok := officefx.ShadowMap(fx.Shadow, box); ok {
			sh := newInk()
			sh.add(content, mulMatrix(m, sm), 0)
			sh.grow(effectRadius(fx.Shadow.Blur))
			b.join(sh)
		}
	}
	if glows(fx.Glow) {
		g := newInk()
		g.add(content, m, 0)
		g.grow(effectRadius(fx.Glow.Radius))
		b.join(g)
	}
	if r := fx.Reflection; r != nil {
		rf := newInk()
		rf.add(content, mulMatrix(m, officefx.ReflectionMap(r, box)), 0)
		rf.grow(effectRadius(r.Blur))
		b.join(rf)
	}
	if fx.Preset != nil {
		src := l.effectSource(box)
		for _, pm := range officefx.PresetMaps(src, fx.Preset) {
			b.add(src.Content, mulMatrix(m, pm), 0)
		}
	}
}

// effectRadius returns an effect's radius r within [0,
// officefx.MaxRadius], as the effects are drawn, 0 for a value that is
// not finite.
func effectRadius(r float64) float64 {
	if !numeric.PositiveFinite(r) {
		return 0
	}
	return min(r, officefx.MaxRadius)
}

// ink is a growing bounding box of what fragments paint.
type ink struct{ x0, y0, x1, y1 float64 }

// newInk returns an empty ink.
func newInk() ink {
	return ink{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
}

// rect returns the box, false when empty.
func (b *ink) rect() (typeset.Rect, bool) {
	if !(b.x0 <= b.x1 && b.y0 <= b.y1) {
		return typeset.Rect{}, false
	}
	return typeset.Rect{X: b.x0, Y: b.y0, Width: b.x1 - b.x0, Height: b.y1 - b.y0}, true
}

// join adds o to b, nothing for an empty o.
func (b *ink) join(o ink) {
	if !(o.x0 <= o.x1 && o.y0 <= o.y1) {
		return
	}
	b.x0, b.y0 = math.Min(b.x0, o.x0), math.Min(b.y0, o.y0)
	b.x1, b.y1 = math.Max(b.x1, o.x1), math.Max(b.y1, o.y1)
}

// grow grows a non-empty b by d on every side.
func (b *ink) grow(d float64) {
	if !(b.x0 <= b.x1 && b.y0 <= b.y1) || !(d > 0) {
		return
	}
	b.x0, b.y0, b.x1, b.y1 = b.x0-d, b.y0-d, b.x1+d, b.y1+d
}

// cut keeps b within r.
func (b *ink) cut(r typeset.Rect) {
	b.x0, b.y0 = math.Max(b.x0, r.X), math.Max(b.y0, r.Y)
	b.x1, b.y1 = math.Min(b.x1, r.X+r.Width), math.Min(b.y1, r.Y+r.Height)
}

// point adds (x, y) under t, grown by h on every side.
func (b *ink) point(t typeset.Matrix, x, y, h float64) {
	px, py := applyMatrix(t, x, y)
	if !numeric.Finite(px) || !numeric.Finite(py) {
		return
	}
	b.x0, b.x1 = math.Min(b.x0, px-h), math.Max(b.x1, px+h)
	b.y0, b.y1 = math.Min(b.y0, py-h), math.Max(b.y1, py+h)
}

// box adds the rectangle from (x0, y0) to (x1, y1) under t.
func (b *ink) box(t typeset.Matrix, x0, y0, x1, y1 float64) {
	b.point(t, x0, y0, 0)
	b.point(t, x1, y0, 0)
	b.point(t, x0, y1, 0)
	b.point(t, x1, y1, 0)
}

// add adds what frags paint under t: a path's outline to the extremes of
// its curves, its stroke's half width added; an image's rectangle; a
// group's content under its transform. Text is not counted.
func (b *ink) add(frags []typeset.Fragment, t typeset.Matrix, depth int) {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Image:
			if v != nil {
				b.box(t, v.Rect.X, v.Rect.Y, v.Rect.X+v.Rect.Width, v.Rect.Y+v.Rect.Height)
			}
		case *typeset.Path:
			if v != nil {
				b.path(v, t)
			}
		case *typeset.Group:
			if v == nil || depth >= maxGroupDepth {
				continue
			}
			g := v.Transform
			if g == (typeset.Matrix{}) {
				g = typeset.Identity
			}
			b.add(v.Content, mulMatrix(t, g), depth+1)
		}
	}
}

// path adds the outline of p under t.
func (b *ink) path(p *typeset.Path, t typeset.Matrix) {
	h := 0.0
	if p.Stroke != nil && numeric.PositiveFinite(p.Stroke.Width) {
		// The stroke's half width, at the largest scale t draws it.
		sx := math.Sqrt(float64(t.A*t.A) + float64(t.B*t.B))
		sy := math.Sqrt(float64(t.C*t.C) + float64(t.D*t.D))
		h = float64(p.Stroke.Width/2) * math.Max(sx, sy)
	}
	var cur typeset.Point
	for _, op := range p.Ops {
		switch op.Kind {
		case typeset.MoveTo, typeset.LineTo:
			cur = op.P[0]
			b.point(t, cur.X, cur.Y, h)
		case typeset.CurveTo:
			p0, p1, p2, p3 := cur, op.P[0], op.P[1], op.P[2]
			b.point(t, p3.X, p3.Y, h)
			// The curve's extremes on each axis of the page, where its
			// derivative is zero (a Bézier curve maps to the Bézier curve
			// of its mapped points).
			q := [4][2]float64{}
			for i, pt := range [4]typeset.Point{p0, p1, p2, p3} {
				q[i][0], q[i][1] = applyMatrix(t, pt.X, pt.Y)
			}
			for axis := range 2 {
				for _, s := range cubicExtremes(q[0][axis], q[1][axis], q[2][axis], q[3][axis]) {
					x := cubicAt(q[0][0], q[1][0], q[2][0], q[3][0], s)
					y := cubicAt(q[0][1], q[1][1], q[2][1], q[3][1], s)
					b.point(typeset.Identity, x, y, h)
				}
			}
			cur = p3
		case typeset.ClosePath:
		}
	}
}

// cubicExtremes returns the parameters in (0, 1) where the cubic Bézier
// of the values v0 to v3 turns.
func cubicExtremes(v0, v1, v2, v3 float64) []float64 {
	// The derivative over 3 is a t² + b t + c.
	a := float64(-v0+float64(3*v1)) - float64(3*v2) + v3
	bb := float64(2 * (v0 - float64(2*v1) + v2))
	c := v1 - v0
	var out []float64
	add := func(s float64) {
		if s > 0 && s < 1 {
			out = append(out, s)
		}
	}
	const eps = 1e-12
	if math.Abs(a) < eps {
		if math.Abs(bb) >= eps {
			add(-c / bb)
		}
		return out
	}
	disc := float64(bb*bb) - float64(4*float64(a*c))
	if disc < 0 {
		return out
	}
	r := math.Sqrt(disc)
	add((-bb + r) / float64(2*a))
	add((-bb - r) / float64(2*a))
	return out
}

// cubicAt returns the cubic Bézier of the values v0 to v3 at s.
func cubicAt(v0, v1, v2, v3, s float64) float64 {
	u := 1 - s
	return float64(float64(u*u)*float64(u*v0)) + float64(3*float64(u*u)*float64(s*v1)) + float64(3*float64(u*s)*float64(s*v2)) + float64(float64(s*s)*float64(s*v3))
}

// applyMatrix maps (x, y) by m.
func applyMatrix(m typeset.Matrix, x, y float64) (float64, float64) {
	return float64(m.A*x) + float64(m.C*y) + m.E, float64(m.B*x) + float64(m.D*y) + m.F
}

// mulMatrix returns the map that applies b, then a.
func mulMatrix(a, b typeset.Matrix) typeset.Matrix {
	return typeset.Matrix{
		A: float64(a.A*b.A) + float64(a.C*b.B),
		B: float64(a.B*b.A) + float64(a.D*b.B),
		C: float64(a.A*b.C) + float64(a.C*b.D),
		D: float64(a.B*b.C) + float64(a.D*b.D),
		E: float64(a.A*b.E) + float64(a.C*b.F) + a.E,
		F: float64(a.B*b.E) + float64(a.D*b.F) + a.F,
	}
}
