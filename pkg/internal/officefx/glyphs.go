package officefx

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// glyphEffects returns the bitmaps of fx under the glyphs t on
// PowerPoint's rules, in paint order: the reflection, the shadow, the
// glow, each drawn from what the glyphs paint ([effect.Paint]) by the
// rules of a shape's ([PowerPoint]), its scales and skews about the point
// of the glyphs' ink that its alignment names. A shadow without a blur is
// a copy of the glyphs in its colour: outlines, the glyphs' paths in the
// page's coordinates, paint it, or the glyphs' text when nil. It returns
// the errors of [Under].
//
// # Corpus evidence
//
//   - litho/pptx: text-fill-effects prints in PowerPoint its runs with an
//     outer shadow, a glow and a reflection as bitmaps marked as
//     artifacts under the text, which stays text.
func glyphEffects(ctx context.Context, t *typeset.Text, outlines []effect.Path, fx *css.OfficeEffects, pixels *effect.Page) ([]typeset.Fragment, Notes, error) {
	if fx.Reflection == nil && fx.Shadow == nil && fx.Glow == nil {
		return nil, Notes{}, nil
	}
	glyphs := *t
	glyphs.Color = typeset.Color{A: 1}
	glyphs.Parent = nil
	ink, skipped, ok, err := inkBounds(ctx, &glyphs, pixels)
	if err != nil || !ok {
		return nil, Notes{Skipped: skipped}, err
	}
	var out []typeset.Fragment
	var notes Notes
	add := func(f typeset.Fragment, n Notes, err error) error {
		notes = notes.join(n)
		if f != nil {
			out = append(out, f)
		}
		return err
	}
	if r := fx.Reflection; r != nil {
		colored := glyphs
		colored.Color = t.Color
		if err := add(glyphReflection(ctx, &colored, r, ink, pixels)); err != nil {
			return nil, Notes{}, err
		}
	}
	if sh := fx.Shadow; sh != nil {
		scaled := *sh
		k := pptScale(t.Size, pptShadowSize)
		scaled.Dist, scaled.Blur = float64(k*radius(sh.Dist)), float64(k*radius(sh.Blur))
		if err := add(glyphShadow(ctx, &glyphs, outlines, &scaled, ink, pixels)); err != nil {
			return nil, Notes{}, err
		}
	}
	if g := fx.Glow; g != nil {
		scaled := *g
		scaled.Radius = float64(pptScale(t.Size, pptGlowSize) * radius(g.Radius))
		if err := add(glyphGlow(ctx, &glyphs, &scaled, ink, pixels)); err != nil {
			return nil, Notes{}, err
		}
	}
	return out, notes, nil
}

// pptShadowSize is the font size, in points, at which PowerPoint moves
// the outer shadow of a run of text the distance it states and blurs it
// by the radius it states: see [pptScale].
//
// # Corpus evidence
//
//   - probe, pptx: runs of Calibri printed at 12.27, 23.81, 48.31 and
//     72.12 points, each with a shadow blurred 8 points at no distance:
//     PowerPoint's soft masks fit the glyphs blurred by Gaussians of 0.70,
//     1.10, 1.80 and 2.60 points (least squares at 100 pixels an inch,
//     steps of 0.05), where a third of the stated radius is 2.67 at every
//     size; a third of the radius scaled by (size/80)^(2/3) gives 0.77,
//     1.19, 1.91 and 2.49.
//   - probe, pptx: runs of Calibri printed at 12.27, 23.79, 48.31 and
//     72.12 points, each with a shadow 10 points down and no blur:
//     PowerPoint draws the shadow as the glyphs moved 2.89, 4.49, 7.04 and
//     9.36 points (the centroid of its soft mask against the centroid of
//     the glyphs' ink); 10 (size/80)^(2/3) gives 2.87, 4.46, 7.14 and
//     9.33, within 0.11 points. Word's scale gives 2.95, 4.66, 7.59 and
//     10.01.
//   - litho/pptx: text-fill-effects prints a 40 point run's shadow 3
//     points toward 45 degrees 1.29 points down, the rule 1.35.
const pptShadowSize = 80

// pptInnerShadowSize is the font size, in points, at which PowerPoint
// draws the inner shadow of a run of text at the distance and blur it
// states: see [pptScale].
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: Text_withShadow_100chars prints in PowerPoint its
//     two 32 point lines of Calibri bold with an inner shadow blurred
//     5 pt, 4 pt toward 225 degrees, at 50% black, as bitmaps over the
//     glyphs whose alpha sums to 270,110 and 175,895 at 100 pixels an
//     inch; the rule gives 304,539 and 200,018 (rms 8.8 and 8.7 levels
//     after the best shift), the shadow's 80 points 489,810 and 323,681
//     (rms 16.7 and 13.0).
//   - litho/pptx: text-fill-effects prints its 40 point run of the same
//     inner shadow at 128,568; the rule gives 131,571 (rms 7.3), the
//     shadow's 80 points 227,640 (rms 10.7).
const pptInnerShadowSize = 195

// pptGlowSize is the font size, in points, at which PowerPoint draws the
// glow of a run of text at the radius it states: see [pptScale].
//
// # Corpus evidence
//
//   - probe, pptx: glows of 8 points on runs of Calibri printed at
//     23.79, 48.31 and 72.12 points fit the shape's rule ([PowerPoint])
//     best at radii scaled by 0.55, 0.89 and 1.04 (rms 5.1, 3.5 and 2.4
//     levels at 100 pixels an inch); (size/66)^(2/3) gives 0.51, 0.81 and
//     1.06. Over the four sizes with 12.27 points, the full radius at 64
//     to 68 points fits best, at 80 points (the shadow's) the levels rise
//     by 0.5 to 2.9 at 48 and 72 points, unscaled by 10 to 25 at 12 and
//     24.
//   - litho/pptx: text-fill-effects prints a 40 point run's glow of 8
//     points best at a radius scaled by 0.70, the rule 0.72.
//   - litho/pptx: effects-glow-softedge-reflection prints a 40 point bold
//     run's glow of 11 points with its half alpha across the middle of
//     the glyphs from 319.25 to 408.31 points; the rule's reaches from
//     318.57 to 408.84, the unscaled radius 1.28 points further each way.
const pptGlowSize = 66

// pptScale returns the factor PowerPoint scales a length of an effect of
// a run of text by at font size size, (size/full)^(2/3), full the size
// at which it draws the length it states: [pptShadowSize] for a shadow's
// distance and blur, [pptGlowSize] for a glow's radius. A size that is
// not positive and finite scales nothing. A reflection moves by a rule of
// its own ([pptReflectionDist]); its blur is not scaled.
func pptScale(size, full float64) float64 {
	if !numeric.PositiveFinite(size) {
		return 1
	}
	return detmath.Pow(min(size, maxFontSize)/full, 2.0/3)
}

// take returns the grid of an effect over box blurred by sigma after a
// growth or shrink of morph points ([PlanGrid]), and false when it draws
// nothing; notes say whether the page's pixels left it out or the
// engine's cap lowered its resolution.
func take(box typeset.Rect, sigma, morph float64, pixels *effect.Page) (Grid, Notes, bool) {
	g, reduced, ok := PlanGrid(box, sigma, morph)
	if !ok {
		return Grid{}, Notes{}, false
	}
	n := Notes{Reduced: reduced}
	if !pixels.Take(effect.Resolution{W: g.W, H: g.H}) {
		return Grid{}, Notes{Skipped: true}, false
	}
	return g, n, true
}

// glyphMatrix returns the map of a run's shadow or reflection whose ink
// is b: skewed by kx and ky about the ink's centre, scaled by sx and sy
// about the point of the ink align names, then moved dist along dir. A
// shape's skews about the point its alignment names ([Rules.ShadowMatrix]).
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf114848 prints in PowerPoint the shadows of
//     its two WordArt lines, skewed by kx -30 degrees and scaled by sy 30%
//     about the bottom left, as one bitmap from 78.5 to 634.7 pt across;
//     their glyphs' shadows skewed about the ink's centre reach from 84.9
//     to 644.0 pt, about its bottom left from 99.1 to 658.2 pt.
func glyphMatrix(b typeset.Rect, align css.RectAlign, sx, sy, kx, ky, dist, dir float64) typeset.Matrix {
	sx, sy = factor(sx), factor(sy)
	tx, ty := tanDeg(kx), tanDeg(ky)
	cx, cy := b.X+float64(b.Width/2), b.Y+float64(b.Height/2)
	dx, dy := offset(dist, dir)
	// Scaling about the alignment point is scaling about the centre and
	// moving by the alignment point's offset from the centre times 1 less
	// the scale.
	dx += float64((unit(align.X) - 0.5) * b.Width * (1 - sx))
	dy += float64((unit(align.Y) - 0.5) * b.Height * (1 - sy))
	// x' = sx (x + tx y), y' = sy (ty x + y), about the centre.
	m := typeset.Matrix{A: sx, B: float64(sy * ty), C: float64(sx * tx), D: sy}
	return mul(translate(cx+dx, cy+dy), mul(m, translate(-cx, -cy)))
}

// inkScale is the resolution, in pixels a point, the bounds of what a
// run's glyphs paint are found at: a third of a point.
const inkScale = 3

// inkBounds returns the bounds of what t paints, to a third of a point,
// false when it paints nothing. The surface it paints them on counts
// against the pixels of the page's effects, as the effects' own do: a
// page of many runs would paint each at no cost to the cap. When it would
// pass them, inkBounds reports false and skipped.
func inkBounds(ctx context.Context, t *typeset.Text, pixels *effect.Page) (ink typeset.Rect, skipped, ok bool, err error) {
	size := t.Size
	if !numeric.PositiveFinite(size) || len(t.Glyphs) == 0 {
		return typeset.Rect{}, false, false, nil
	}
	x0, x1 := math.Inf(1), math.Inf(-1)
	for _, g := range t.Glyphs {
		x0, x1 = min(x0, g.X), max(x1, g.X)
	}
	hs := t.HScale
	if hs == 0 {
		hs = 1
	}
	// The run's advance box, grown by two sizes every way: no glyph of a
	// face reaches that far past its origin.
	box := typeset.Rect{X: t.Origin.X + float64(x0*hs) - 2*size, Y: t.Origin.Y - float64(3*size), Width: float64((x1-x0)*hs) + float64(4*size), Height: 5 * size}
	if !usable(box) || math.Ceil(box.Width*inkScale)*math.Ceil(box.Height*inkScale) > effect.MaxPixels {
		return typeset.Rect{}, false, false, nil
	}
	w, h := int(math.Ceil(box.Width*inkScale)), int(math.Ceil(box.Height*inkScale)) // fits int: their product is at most effect.MaxPixels, checked above
	if !pixels.Take(effect.Resolution{W: w, H: h}) {
		return typeset.Rect{}, true, false, nil
	}
	surfaces, err := effect.Paint(ctx, []effect.Content{{Fragments: []typeset.Fragment{t}, Grid: effect.Grid{X: box.X, Y: box.Y, Scale: inkScale}, W: w, H: h}})
	if err != nil {
		return typeset.Rect{}, false, false, err
	}
	s := surfaces[0]
	defer s.Release()
	px0, py0, px1, py1 := w, h, -1, -1
	for y := range h {
		for x := range w {
			if s.Pix[(y*w+x)*4+3] != 0 {
				px0, py0, px1, py1 = min(px0, x), min(py0, y), max(px1, x), max(py1, y)
			}
		}
	}
	if px1 < 0 {
		return typeset.Rect{}, false, false, nil
	}
	return typeset.Rect{
		X: box.X + float64(px0)/inkScale, Y: box.Y + float64(py0)/inkScale,
		Width: float64(px1-px0+1) / inkScale, Height: float64(py1-py0+1) / inkScale,
	}, false, true, nil
}

// glyphCoverage returns the coverage of t moved by tr on g: the alpha of
// the glyphs drawn by the renderer.
func glyphCoverage(ctx context.Context, g Grid, t *typeset.Text, tr typeset.Matrix) (*effect.Surface, error) {
	surfaces, err := effect.Paint(ctx, []effect.Content{{Fragments: []typeset.Fragment{t}, Transform: tr, Grid: g.Place(), W: g.W, H: g.H}})
	if err != nil {
		return nil, err
	}
	defer surfaces[0].Release()
	return effect.AlphaOf(ctx, surfaces[0])
}

// glyphShadow returns the shadow of the glyphs t, opaque black, as
// PowerPoint draws a shape's ([PowerPoint]): a bitmap of the glyphs
// mapped by the shadow about ink, blurred, in its colour; a copy of the
// glyphs in its colour for a shadow without a blur, their outlines filled
// when outlines holds them, so the copy holds no text and the run reads
// once (ISO 32000-1, 14.8.2.2: the copy is no content of the document's
// text), and the glyphs' text otherwise.
//
// # Corpus evidence
//
//   - libreoffice/pptx sd/tdf111789.pptx: PowerPoint's page text holds a
//     shadowed shape's text once.
func glyphShadow(ctx context.Context, t *typeset.Text, outlines []effect.Path, sh *css.OfficeShadow, ink typeset.Rect, pixels *effect.Page) (typeset.Fragment, Notes, error) {
	c, ok := opaqueEnough(sh.Color)
	if !ok {
		return nil, Notes{}, nil
	}
	tr := glyphMatrix(ink, sh.Align, sh.SX, sh.SY, sh.KX, sh.KY, sh.Dist, sh.Dir)
	blurRad := radius(sh.Blur)
	if blurRad == 0 {
		opaque := typeset.Color{R: c.R, G: c.G, B: c.B, A: 1}
		if len(outlines) > 0 {
			p := &typeset.Path{Ops: pathOps(outlines), Fill: &typeset.Fill{Color: opaque, Rule: typeset.NonZero}}
			if t.Stroke > 0 {
				p.Stroke = &typeset.Stroke{Color: opaque, Width: t.Stroke, Join: typeset.RoundJoin}
			}
			return &typeset.Group{Transform: tr, Opacity: c.A, Content: []typeset.Fragment{p}}, Notes{}, nil
		}
		cp := *t
		cp.Color = opaque
		return &typeset.Group{Transform: tr, Opacity: c.A, Content: []typeset.Fragment{&cp}}, Notes{}, nil
	}
	g, notes, ok := take(Grow(MapRect(ink, tr), blurRad), blurRad/3, 0, pixels)
	if !ok {
		return nil, notes, nil
	}
	cov, err := glyphCoverage(ctx, g, t, tr)
	if err != nil {
		return nil, Notes{}, err
	}
	defer cov.Release()
	if err := BlurEdge(ctx, cov, Gaussian(g.Span(blurRad/3))); err != nil {
		return nil, Notes{}, err
	}
	img, err := Tinted(ctx, cov, c)
	if err != nil {
		return nil, Notes{}, err
	}
	f, err := g.Image(ctx, img)
	return f, notes, err
}

// glyphGlow returns the glow of the glyphs t, opaque black, as PowerPoint
// draws a shape's ([PowerPoint]): their coverage made opaque from half,
// grown and blurred, in the glow's colour.
func glyphGlow(ctx context.Context, t *typeset.Text, gl *css.OfficeGlow, ink typeset.Rect, pixels *effect.Page) (typeset.Fragment, Notes, error) {
	c, ok := opaqueEnough(gl.Color)
	r := radius(gl.Radius)
	if !ok || r <= 0 {
		return nil, Notes{}, nil
	}
	sigma, morph := PowerPoint.GlowSize(r)
	g, notes, ok := take(Grow(ink, r), sigma, morph, pixels)
	if !ok {
		return nil, notes, nil
	}
	cov, err := glyphCoverage(ctx, g, t, typeset.Identity)
	if err != nil {
		return nil, Notes{}, err
	}
	defer cov.Release()
	if err := effect.Threshold(cov, PowerPoint.SilhouetteLevel); err != nil {
		return nil, Notes{}, err
	}
	mask, err := PowerPoint.GrownBlur(ctx, g, cov, r)
	if err != nil {
		return nil, Notes{}, err
	}
	defer mask.Release()
	img, err := Tinted(ctx, mask, c)
	if err != nil {
		return nil, Notes{}, err
	}
	f, err := g.Image(ctx, img)
	return f, notes, err
}

// pptReflectionDist is what a run's reflection distance times its font
// size is divided by: PowerPoint moves the copy of a run of size s whose
// reflection lies d points away d s/15.2 points along its direction,
// whatever the direction. See [glyphReflection].
//
// # Corpus evidence
//
//   - probe, pptx: reflections 0, 4, 8 and 16 points away down of Calibri
//     at 12, 24, 48 and 72 points put the top of the mirrored H's stems
//     (the copy's baseline) 0.37, 3.23, 6.09, 11.82; 0.29, 6.74, 13.19,
//     26.11; 0.15, 13.08, 26.01, 51.89; -0.02, 17.95, 37.36 and 74.76
//     points below the baseline. Less the reading at no distance, which a
//     blur of half a point moves, the shift is linear in the distance at
//     each size, 0.715, 1.613, 3.233 and 4.67 points a point: d s/15.2
//     within 1.35 points at 16 points away, 0.08 a point of distance.
//   - probe, pptx: reflections 8 points away toward 0, 45 and 135 degrees
//     of Calibri at 23.79 and 48.34 points move the copy's ink 13.29 and
//     26.25 points right, 9.39 and 18.75 right and 8.95 and 18.19 down,
//     8.91 and 18.27 left and 8.95 and 18.19 down; d s/15.2 along the
//     direction is 12.52 and 25.44 points, 8.85 and 17.99 each way at 45
//     degrees.
//   - probe, pptx: reflections 8 points away of Calibri at 24 and 48
//     points toward 270 and 90 degrees start their fades 19.41 and 38.98
//     points above, 6.51 and 12.98 below the baseline, 1.5 L and L/2 for
//     a shift L of d s/14.8 (19.46, 38.92, 6.49, 12.97), as the copies'
//     baselines read in the first probe at 24 and 48 points (d s/14.87
//     and 14.85). There d s/16.8 fits 12 points and d s/15.5 72: no one
//     ratio fits the four sizes, and 15.2 errs least across them, 7.6
//     points summed over the twelve copies, 9.3 at 14.8.
const pptReflectionDist = 15.2

// pptRunBox is the height of the box of a run of PowerPoint's text that a
// reflection aligns on, mirrors and fades over, a share of the font size,
// from the baseline up: alignment t names its top, ctr its middle, b and
// bl the baseline.
//
// # Corpus evidence
//
//   - probe, pptx: reflections 8 points away down of Calibri at 24 and 48
//     points, aligned ctr and t, start their fades (where the alpha fitted
//     along the copy's first stem reaches the start opacity) 15.81 and
//     31.78, 38.13 and 76.39 points above the baseline. Mirrored about a
//     line h s up, moved L down, the box grown by L/2, a fade starts L/2
//     less h s (ctr) or 2 h s (t) below the baseline: h is 0.929 and
//     0.932 for ctr, 0.929 and 0.931 for t with L of d s/14.8, which
//     these sizes take, 0.922 to 0.927 with that of [pptReflectionDist].
//   - probe, pptx: at no distance the fades of Calibri at 23.81 and
//     48.31 points run 10.06 and 20.18 points, 45.5% of 0.921 and 0.924
//     sizes. 8 points away at 24 and 48 points they run 12.80 and 25.80
//     points in every direction and alignment: 45.5% of 0.93 sizes and
//     0.47 of the shift. A box of 0.95 sizes gives 13.25 and 26.47.
const pptRunBox = 0.93

// glyphReflection returns the reflection of t, the glyphs in their
// colour, as PowerPoint draws a run's: the glyphs scaled and skewed by the
// reflection's map about the point its alignment names on the run's box,
// [pptRunBox] sizes up from the baseline across the glyphs' ink, so a
// mirror aligned at the bottom turns them about the baseline, then moved
// d s/15.2 points along
// its direction ([pptReflectionDist]). The run's box grown down by half
// that distance, mapped the same way, cuts the copy above it and carries
// the fade, which therefore starts half the distance above the copy's
// baseline in every direction. The copy is drawn by [effect.Paint],
// blurred by a Gaussian of a third of its radius and faded from its
// start opacity to its end opacity between its positions across the
// mapped box.
//
// # Corpus evidence
//
//   - probe, pptx: the fade along the copy's first stem of a reflection
//     8 points away of Calibri at 23.79 points falls from 0.259 at the
//     copy's baseline by 0.042 a point toward 0 degrees and toward 90
//     alike, the alpha ending 5.71 points below the copy's baseline both
//     ways: the fade follows the copy, its box grown by half the whole
//     distance. Toward 0 degrees the copy turns about the baseline
//     itself, 0.30 and 0.19 points below it at 23.79 and 48.34 points.
//   - probe, pptx: at a vertical scale of -50% toward 90 degrees the
//     copy's baseline lies 13.25 and 26.10 points down at 23.79 and 48.34
//     points, as at -100% (13.26, 26.11), and its fade ends 2.12 and 5.71
//     points below it, at -100% 5.71 and 11.46: the scale is about the
//     baseline, before the move, and shrinks the fade with the copy.
//   - probe, pptx: alignment b and bl draw the same copy at a horizontal
//     scale of 100%.
//   - probe, pptx: toward 270 degrees the copy lies above the text,
//     mirrored and faded as one toward 90 degrees: its fade ends 5.71 and
//     11.46 points from the copy's baseline either way, at 24 and 48
//     points. A skew kx of 20 degrees leans the copy about its baseline:
//     the left edge of its first stem moves left 0.364 and 0.376 points a
//     point down (tan 20 degrees is 0.364), from where the unskewed stem
//     stands at the copy's baseline, within 0.2 points of litho's. A
//     vertical scale of -150% keeps the copy's baseline where -100% puts
//     it and stretches the fade by 1.5, from 3.44 to 22.54 and 6.33 to
//     45.35 points below the baseline.
func glyphReflection(ctx context.Context, t *typeset.Text, rf *css.OfficeReflection, ink typeset.Rect, pixels *effect.Page) (typeset.Fragment, Notes, error) {
	if !(rf.StartAlpha > 0) && !(rf.EndAlpha > 0) {
		return nil, Notes{}, nil
	}
	run := ink
	if h := float64(pptRunBox * t.Size); numeric.PositiveFinite(h) {
		run.Y, run.Height = t.Origin.Y-h, h
	}
	dist := float64(radius(rf.Dist)*min(t.Size, maxFontSize)) / pptReflectionDist
	grown := run
	grown.Height += float64(dist / 2)
	sin, cos := sincosDeg(rf.Dir)
	mirror := mul(translate(float64(dist*cos), float64(dist*sin)), skewScale(run, rf.Align, rf.SX, rf.SY, rf.KX, rf.KY))
	fade := mapRect(grown, mirror)
	copied := mapRect(ink, mirror)
	if top := fade.Y; copied.Y < top {
		copied.Height = max(copied.Height-(top-copied.Y), 0)
		copied.Y = top
	}
	blurRad := radius(rf.Blur)
	g, notes, ok := take(Grow(copied, blurRad), blurRad/3, 0, pixels)
	if !ok {
		return nil, notes, nil
	}
	surfaces, err := effect.Paint(ctx, []effect.Content{{
		Fragments: []typeset.Fragment{t}, Transform: mirror,
		Grid: g.Place(), W: g.W, H: g.H,
	}})
	if err != nil {
		return nil, Notes{}, err
	}
	s := surfaces[0]
	defer s.Release()
	if err := BlurEdge(ctx, s, Gaussian(g.Span(blurRad/3))); err != nil {
		return nil, Notes{}, err
	}
	x0, y0, x1, y1 := FadeLine(fade, rf)
	px := g.Pixels()
	sx0, sy0 := apply(px, x0, y0)
	sx1, sy1 := apply(px, x1, y1)
	if err := effect.AlphaRamp(ctx, s, sx0, sy0, sx1, sy1, unit(rf.StartAlpha), unit(rf.EndAlpha)); err != nil {
		return nil, Notes{}, err
	}
	img, err := Straight(ctx, s)
	if err != nil {
		return nil, Notes{}, err
	}
	f, err := g.Image(ctx, img)
	return f, notes, err
}

// FromGlyphs reports whether the rules of fx draw a run's effects from
// its glyphs as they paint, [Source.Glyphs], rather than from their
// outlines, [Source.Paths]: PowerPoint's do.
func FromGlyphs(fx *css.OfficeEffects) bool {
	return fx != nil && fx.Rules == css.OfficePowerPoint
}

// Over returns the bitmaps of fx painted over a run's glyphs on
// PowerPoint's rules: the inner shadow (ECMA-376 Part 1, 20.1.8.40
// innerShdw), an artifact with a nil parent, the glyphs staying text
// under it. It returns none for other rules, for a source without
// glyphs, and the notes and errors of [Under].
func Over(ctx context.Context, src *Source, fx *css.OfficeEffects, pixels *effect.Page) ([]typeset.Fragment, Notes, error) {
	if !FromGlyphs(fx) || src.Glyphs == nil || fx.InnerShadow == nil {
		return nil, Notes{}, nil
	}
	glyphs := *src.Glyphs
	glyphs.Color = typeset.Color{A: 1}
	glyphs.Parent = nil
	ink, skipped, ok, err := inkBounds(ctx, &glyphs, pixels)
	if err != nil || !ok {
		return nil, Notes{Skipped: skipped}, err
	}
	scaled := *fx.InnerShadow
	k := pptScale(glyphs.Size, pptInnerShadowSize)
	scaled.Dist, scaled.Blur = float64(k*radius(scaled.Dist)), float64(k*radius(scaled.Blur))
	f, notes, err := glyphInner(ctx, &glyphs, &scaled, ink, pixels)
	if err != nil || f == nil {
		return nil, notes, err
	}
	return []typeset.Fragment{f}, notes, nil
}

// glyphInner returns the inner shadow sh of the glyphs t, opaque black,
// whose ink is ink, as PowerPoint draws a shape's ([InnerMask]): what
// lies outside the glyphs moved against the shadow's offsets, blurred,
// kept where the glyphs paint, in its colour.
func glyphInner(ctx context.Context, t *typeset.Text, sh *css.OfficeShadow, ink typeset.Rect, pixels *effect.Page) (typeset.Fragment, Notes, error) {
	c, ok := opaqueEnough(sh.Color)
	if !ok {
		return nil, Notes{}, nil
	}
	dx, dy := offset(sh.Dist, sh.Dir)
	blurRad := radius(sh.Blur)
	margin := float64(detmath.Hypot(dx, dy)) + blurRad
	g, notes, ok := take(Grow(ink, margin), blurRad/3, 0, pixels)
	if !ok {
		return nil, notes, nil
	}
	cov, err := glyphCoverage(ctx, g, t, typeset.Identity)
	if err != nil {
		return nil, Notes{}, err
	}
	mask, err := InnerMask(ctx, g, cov, dx, dy, blurRad)
	cov.Release()
	if err != nil {
		return nil, Notes{}, err
	}
	defer mask.Release()
	img, err := Tinted(ctx, mask, c)
	if err != nil {
		return nil, Notes{}, err
	}
	f, err := g.Image(ctx, img)
	return f, notes, err
}
