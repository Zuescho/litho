package shape

import (
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Bevel is the bevel of a shape's top face (ECMA-376 Part 1, 20.1.5.2
// bevelT): a band inside the edge of its outline that a profile raises
// from the edge to the face, which the light rig lights by its slope.
type Bevel struct {
	// Preset names the profile (20.1.10.9 ST_BevelPresetType), "" for
	// circle.
	Preset string
	// Width is how far the band reaches in from the edge, Height how far
	// the profile rises over it, in points.
	Width, Height float64
}

// bevelSamples is the number of samples of a bevel profile's slope across
// its width.
const bevelSamples = 20

// bevelProfiles holds the slope of each bevel profile of 20.1.10.9
// ST_BevelPresetType: the angle in degrees of its surface to the face
// at 20 points across the band, from the edge inward, for a bevel as
// high as it is wide; a slope that falls toward the face is negative.
// ECMA-376 names the presets and gives no profile, and LibreOffice draws
// none: they are measured on PowerPoint's print of each preset at a width
// and height of 15 points under the threePt rig, each pixel's colour on
// the four sides of a rectangle matched with the slope that lights all
// four alike ([Scene.shade]). circle is a quarter circle and angle a
// straight chamfer, as their prints are to the measurement's precision.
//
// # Corpus evidence
//
//   - litho/pptx: effects-3d's twelve rectangles of 139 by 220 points in
//     5B9BD5 print their bands 15 points wide, mitred at the corners, and
//     their faces 6DA6E2: the slopes below light each side of each band
//     within 2 to 9 levels a channel, 15 to 30 at the few pixels where a
//     ridge turns.
var bevelProfiles = map[string][bevelSamples]float64{
	"relaxedInset": {70, 70, 66, 62, 58, 46, 44, 40, 36, 39, -50, -50, -48, -44, -40, -36, -30, -14, -12, -6},
	"cross":        {40, 38, 2, 0, 0, 0, 0, 0, 0, 42, 60, 38, 2, 0, 0, 0, 0, 0, 0, 0},
	"coolSlant":    {70, 70, 67, 66, 65, 64, 58, 43, 34, 29, 6, 2, 0, 0, 0, 0, 0, 0, 0, 0},
	"softRound":    {72, 72, 78, -56, -58, -58, -56, -54, -45, -42, -38, -34, -32, -30, -26, -14, -14, -10, -7, -3},
	"convex":       {38, 37, 7, 11, 16, 25, 29, 32, 34, 37, 40, 43, 46, 52, 56, 58, 62, 64, 62, 38},
	"slope":        {80, 80, 72, 65, 36, 32, 4, 0, 0, 0, -2, -9, -36, -63, -72, -77, -82, -61, -35, -6},
	"divot":        {72, 71, 67, 62, 58, 44, 41, 35, 30, 29, 6, 3, 0, 0, 0, 0, 0, 31, 34, 4},
	"riblet":       {68, 67, 62, 58, 54, 50, 46, 46, 42, 38, 30, 28, 7, 4, 1, 0, 0, 0, 36, 36},
	"hardEdge":     {80, 80, 76, 73, 32, 2, 0, 0, 0, 0, 0, -2, -36, -63, -35, -29, -14, -10, -6, -2},
	"artDeco":      {60, 60, 40, 32, 29, 6, -38, 67, 64, 59, 44, 42, 38, 32, 27, 26, 12, 8, 4, 2},
}

// bevelSlope returns the slope, rise over run, of the profile named
// preset at the share u of the band's width from the edge, for a bevel
// as high as it is wide: a quarter circle for circle and an unknown name,
// a straight chamfer for angle, else the measured profile, its samples
// joined by straight lines.
func bevelSlope(preset string, u float64) float64 {
	u = min(1, max(0, u))
	switch preset {
	case "angle":
		return 1
	case "", "circle":
		// A quarter circle that stands upright at the edge and lies flat on
		// the face: sin of the slope's angle is 1 - u.
		s := 1 - u
		return s / math.Sqrt(max(float64(1-float64(s*s)), 1e-6))
	}
	prof, ok := bevelProfiles[preset]
	if !ok {
		return bevelSlope("circle", u)
	}
	x := float64(u*bevelSamples) - 0.5
	i := int(math.Floor(x)) // fits int: within [-1, bevelSamples]
	f := x - float64(i)
	at := func(k int) float64 { return prof[min(bevelSamples-1, max(0, k))] }
	deg := float64(at(i)*(1-f)) + float64(at(i+1)*f)
	sn, cs := detmath.SincosDegrees(deg)
	return sn / cs
}

// bevelHeight returns how high the profile named preset stands at the
// share u of the band's width from the edge, above the edge, for a bevel
// as high as it is wide, in shares of the width: the quarter circle's and
// the chamfer's own, else the measured slopes summed from the edge.
func bevelHeight(preset string, u float64) float64 {
	u = min(1, max(0, u))
	switch preset {
	case "angle":
		return u
	case "", "circle":
		return math.Sqrt(float64(1 - float64((1-u)*(1-u))))
	}
	if _, ok := bevelProfiles[preset]; !ok {
		return bevelHeight("circle", u)
	}
	const n = 4 * bevelSamples
	h := 0.0
	for k := range n {
		a, b := float64(k)/n, float64(k+1)/n
		if a >= u {
			break
		}
		h += float64(bevelSlope(preset, (a+min(b, u))/2) * (min(b, u) - a))
	}
	return h
}

// The bounds of a bevel's bands.
const (
	// bevelStep is the width in points of one band a bevel's profile is
	// cut into: a pixel at 96 pixels an inch, under which the shades of
	// neighbouring bands do not part.
	bevelStep = 0.75
	// minBevelSteps and maxBevelSteps bound the bands a bevel is cut
	// into, whatever its width.
	minBevelSteps = 4
	maxBevelSteps = 40
	// MaxBevelQuads caps the quadrilaterals a bevel draws, bands times the
	// edges of its outline. Anti-DoS guard, not spec-mandated: a preset
	// shape cuts into a few hundred edges and its bevel into a few
	// thousand quadrilaterals, and a bevel past the cap is cut into fewer
	// bands.
	MaxBevelQuads = 1 << 16
	// maxMiter bounds how far an inset corner moves, in shares of the
	// inset: a corner sharper than about 30 degrees moves less than its
	// mitre would ask, as a stroke's miter limit cuts it.
	maxMiter = 4.0
)

// Depth returns how far behind its face a shape's top bevel puts the
// edge of its outline, in points: where the walls of its extrusion
// begin. 0 without a bevel.
func (b *Bevel) Depth() float64 {
	if b == nil || !numeric.PositiveFinite(b.Width) || !numeric.Finite(b.Height) || b.Height <= 0 {
		return 0
	}
	return float64(b.Height * bevelHeight(b.Preset, 1))
}

// Bevel returns the bands of the top bevel of the filled outlines of
// paths, a shape fitted to box, turned clockwise by rot degrees and
// mirrored by flipH and flipV, as s's camera shows them over its front,
// in page coordinates: the outline inset step by step, each band
// between two insets and along one edge lit by the profile's slope there
// and the edge's direction, in the colour c of the front. Painted after
// the front's fill and before its line and text. The band of an edge
// meets its neighbours' at the bisector of their corner, as PowerPoint
// mitres them; seen square on, every band is clipped to the outline.
//
// Under a turned camera the band's points lie as deep behind the face as
// the profile puts them; a band that faces away is left out. nil without
// a top bevel, under a wireframe material, or for a scene whose camera
// 20.1.10.47 does not list.
func (s *Scene) Bevel(paths []Path, box typeset.Rect, rot float64, flipH, flipV bool, c typeset.Color) []typeset.Fragment {
	bands, _ := s.BevelRim(paths, box, rot, flipH, flipV, c, Rim{})
	return bands
}

// Rim is the solid line of a bevelled shape: its width in points and its
// colour, which the bevel lights as it lights the front. The zero Rim is
// no line.
type Rim struct {
	Width float64
	Color typeset.Color
}

// Covers reports whether a bevel of s's top covers the whole width of r,
// so that the line is drawn by the bands alone and its own stroke is left
// out.
func (s *Scene) Covers(r Rim) bool {
	return s != nil && s.Top != nil && r.Width > 0 && s.Top.Width >= r.Width
}

// BevelRim returns the bands of [Scene.Bevel] for a shape whose line r
// the bevel also raises: the profile starts at the line's outer edge, half
// its width outside the outline, and the bands within the line's width
// are lit in its colour; a front of no colour (c's alpha 0) shows the
// line's bands alone. It also returns, under a camera that does not see
// the front square on, the outline of the face the bands rise to, in page
// coordinates: the front's fill and line are clipped to it, since the
// outline itself lies in the face's plane past the bands that slope down
// from it. nil for a front seen square on.
//
// # Corpus evidence
//
//   - probe, pptx: 5B9BD5 rectangles with a circle bevel of 6 by 6 points
//     and lines of 0.75, 2 and 4.5 points in 1F3864 print the line's
//     colour shaded by the slope from its outer edge inward (213B68 to
//     5E79A8 across the 4.5-point line) and the face 4.8 to 6 points in
//     from the line's outer edge; an unfilled rectangle's 4.5-point line
//     under the default bevel prints lit, lighter on its top and left.
//   - probe, pptx: rectangles with a 12-point circle bevel and a 40-point
//     extrusion under isometricRightUp, perspectiveRelaxed and
//     obliqueTopLeft print no part of the front past the bands' outer
//     edge.
func (s *Scene) BevelRim(paths []Path, box typeset.Rect, rot float64, flipH, flipV bool, c typeset.Color, r Rim) ([]typeset.Fragment, []typeset.PathOp) {
	bands, edge, face, turned := s.bevelBands(paths, box, rot, flipH, flipV, c, r, false)
	if len(bands) == 0 {
		return nil, nil
	}
	if turned {
		// The face rises off the outline's plane toward a turned camera,
		// and its bands may print past the outline's edge.
		return bands, face
	}
	// Seen square on, the bands lie within the outline: the clip cuts the
	// insets that cross where the outline is narrower than the bevel.
	return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: edge, Fill: &typeset.Fill{Rule: FillRule}}, Opacity: 1, Content: bands}}, nil
}

// GlyphBevel returns the bands of the top bevel of glyph outlines, as
// [Scene.BevelRim] lays them out for a front of colour c and no line,
// clipped to the outlines at the bevel's edge and at its face together
// (nonzero winding, as glyph outlines fill): a glyph's stroke is often
// narrower than twice the bevel, and the insets that cross there would
// otherwise print past the glyph under a turned camera. face is the
// outline of the faces the bands rise to under a camera that does not
// see the glyphs square on, which the glyphs are clipped to; nil seen
// square on.
func (s *Scene) GlyphBevel(paths []Path, box typeset.Rect, rot float64, c typeset.Color) (bands []typeset.Fragment, face []typeset.PathOp) {
	bands, edge, face, turned := s.bevelBands(paths, box, rot, false, false, c, Rim{}, true)
	if len(bands) == 0 {
		return nil, nil
	}
	clip := edge
	if turned {
		clip = append(slices.Clip(edge), face...)
	} else {
		face = nil
	}
	return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: clip, Fill: &typeset.Fill{Rule: typeset.NonZero}}, Opacity: 1, Content: bands}}, face
}

// bevelBands lays out the bands of [Scene.BevelRim]: the lit bands, the
// outline at the bevel's edge (clip) and at its face, in page coordinates, and
// whether the camera sees the front other than square on. For glyphs, each
// point of the outline is inset no further than halfway to the outline
// across from it ([insetLimits]), so that a stroke narrower than twice
// the bevel meets itself in its middle instead of crossing over.
func (s *Scene) bevelBands(paths []Path, box typeset.Rect, rot float64, flipH, flipV bool, c typeset.Color, r Rim, glyphs bool) (bands []typeset.Fragment, clip, faceOps []typeset.PathOp, turned bool) {
	b := s.Top
	if !s.Drawn() || s.Wireframe() || b == nil || !numeric.PositiveFinite(b.Width) || !numeric.Finite(b.Height) || b.Height < 0 {
		return nil, nil, nil, false
	}
	if !(r.Width > 0) || !numeric.Finite(r.Width) || !(r.Color.A > 0) {
		r = Rim{}
	}
	if !(c.A > 0) && r.Width == 0 {
		return nil, nil, nil, false
	}
	w := min(b.Width, float64(min(box.Width, box.Height)/2))
	if !numeric.Positive(w) {
		return nil, nil, nil, false
	}
	p := s.projector(box, rot, flipH, flipV)
	eye, persp := p.eyeInShape()
	if persp && !p.clear(box, s.Z, s.Z-b.Depth()) {
		return nil, nil, nil, false
	}
	// A bevel's bands follow the edges the cap keeps; past it the outline
	// is left unbevelled, as its walls are.
	loops, _ := outlineLoops(paths, &p)
	edges := 0
	for _, lp := range loops {
		edges += len(lp.pts)
	}
	if edges == 0 {
		return nil, nil, nil, false
	}
	steps := numeric.ClampInt(math.Ceil(w/bevelStep), minBevelSteps, maxBevelSteps)
	steps = max(1, min(steps, MaxBevelQuads/edges))
	l := s.lighting(&p)
	toViewer := l.toViewer
	if p.v.legacy {
		toViewer = transposed(l.space).apply(toViewer)
	}
	k := b.Height / w
	// depth[i] is how far below the face the profile lies at the inset
	// of step i.
	depth := make([]float64, steps+1)
	top := bevelHeight(b.Preset, 1)
	for i := range depth {
		depth[i] = float64(b.Height * (top - bevelHeight(b.Preset, float64(i)/float64(steps))))
	}
	type quad struct {
		ops   []typeset.PathOp
		color typeset.Color
	}
	// reach is the inset the bands paint to: the face, or the line's inner
	// edge on a front of no colour.
	reach := steps
	if !(c.A > 0) {
		reach = numeric.ClampInt(math.Ceil(float64(r.Width*float64(steps))/w), 1, steps)
	}
	var quads []quad
	allNormals := make([][][3]float64, len(loops))
	for li := range loops {
		allNormals[li] = edgeNormals(&loops[li], outward(loops, li))
	}
	var limits [][]float64
	if glyphs {
		limits = insetLimits(loops, allNormals, w)
	}
	for li := range loops {
		lp := &loops[li]
		normals := allNormals[li]
		var lim []float64
		if limits != nil {
			lim = limits[li]
		}
		n := len(lp.pts)
		insets := make([][]typeset.Point, steps+1)
		for i := range insets {
			insets[i] = inset(lp.pts, normals, float64(w*float64(i))/float64(steps)-float64(r.Width/2), lim)
		}
		at := func(i, j int) typeset.Point {
			q := insets[i][j%n]
			x, y, _ := p.place(q.X, q.Y, s.Z-depth[i])
			return typeset.Point{X: x, Y: y}
		}
		for j := range n {
			kind := typeset.LineTo
			if j == 0 {
				kind = typeset.MoveTo
			}
			clip = append(clip, typeset.PathOp{Kind: kind, P: [3]typeset.Point{at(0, j)}})
		}
		clip = append(clip, typeset.PathOp{Kind: typeset.ClosePath})
		for j := range n {
			kind := typeset.LineTo
			if j == 0 {
				kind = typeset.MoveTo
			}
			faceOps = append(faceOps, typeset.PathOp{Kind: kind, P: [3]typeset.Point{at(steps, j)}})
		}
		faceOps = append(faceOps, typeset.PathOp{Kind: typeset.ClosePath})
		for i := range reach {
			col := c
			if float64(w*(float64(i)+0.5))/float64(steps) < r.Width {
				col = r.Color
			}
			slope := float64(k * bevelSlope(b.Preset, (float64(i)+0.5)/float64(steps)))
			sn := slope / math.Sqrt(float64(1+float64(slope*slope)))
			cs := 1 / math.Sqrt(float64(1+float64(slope*slope)))
			for j := range n {
				nrm := normals[j]
				if nrm == ([3]float64{}) {
					continue
				}
				face := [3]float64{float64(nrm[0] * sn), float64(nrm[1] * sn), cs}
				look := toViewer
				if persp {
					a := lp.pts[j]
					look = [3]float64{eye[0] - a.X, eye[1] - a.Y, eye[2] - s.Z}
				}
				if dot(face, look) <= 0 {
					continue
				}
				// Each band reaches to the face and the next band inward paints
				// over it, so no seam shows between two bands.
				quads = append(quads, quad{
					ops: []typeset.PathOp{
						{Kind: typeset.MoveTo, P: [3]typeset.Point{at(i, j)}},
						{Kind: typeset.LineTo, P: [3]typeset.Point{at(i, j+1)}},
						{Kind: typeset.LineTo, P: [3]typeset.Point{at(reach, j+1)}},
						{Kind: typeset.LineTo, P: [3]typeset.Point{at(reach, j)}},
						{Kind: typeset.ClosePath},
					},
					color: l.shade(col, face),
				})
			}
		}
	}
	var last *typeset.Path
	for _, q := range quads {
		if last != nil && last.Fill.Color == q.color {
			last.Ops = append(last.Ops, q.ops...)
			continue
		}
		last = &typeset.Path{Ops: q.ops, Fill: &typeset.Fill{Color: q.color, Rule: typeset.NonZero}}
		bands = append(bands, last)
	}
	return bands, clip, faceOps, persp || math.Abs(toViewer[2]) < 1-1e-9
}

// bevelProbe is the grey a bevel over a picture or a pattern is lit in to
// read the rig's ratio of each band to the front: the middle of the scale,
// where neither the light nor the shade clips.
var bevelProbe = typeset.Color{R: 0.5, G: 0.5, B: 0.5, A: 1}

// BevelOverlay returns the bands of the top bevel of the filled outlines
// of paths, as [Scene.Bevel] lays them out, for a face that is a picture
// or a pattern: each band a light or dark overlay of the ratio the rig
// lights the band in to the light of the front, so that the face stays one
// image and each band shows it lit as the band is. A band darker than the
// front multiplies what lies under it by the ratio (ISO 32000-1, 11.3.5,
// Table 136 Multiply); a lighter one divides it by one less the ratio's
// complement (ColorDodge), which multiplies it by the ratio short of white.
// Painted over the face and under its line. nil without a top bevel.
func (s *Scene) BevelOverlay(paths []Path, box typeset.Rect, rot float64, flipH, flipV bool) []typeset.Fragment {
	bands := s.Bevel(paths, box, rot, flipH, flipV, bevelProbe)
	if len(bands) == 0 {
		return nil
	}
	front := s.Shade(bevelProbe, box, rot, flipH, flipV)
	if !(front.R > 0) || !(front.G > 0) || !(front.B > 0) {
		return nil
	}
	return overlayBands(bands, front, 0)
}

// overlayBands turns the lit band paths of frags into overlays of their
// ratio to front, keeping the groups that clip them.
func overlayBands(frags []typeset.Fragment, front typeset.Color, depth int) []typeset.Fragment {
	if depth > maxOverlayDepth {
		return nil
	}
	out := make([]typeset.Fragment, 0, len(frags))
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Group:
			g := *v
			g.Content = overlayBands(v.Content, front, depth+1)
			out = append(out, &g)
		case *typeset.Path:
			if v.Fill == nil {
				continue
			}
			c := v.Fill.Color
			r := [3]float64{c.R / front.R, c.G / front.G, c.B / front.B}
			blend := typeset.BlendMultiply
			var k [3]float64
			if r[0]+r[1]+r[2] > 3 {
				blend = typeset.BlendColorDodge
				for i := range 3 {
					k[i] = max(0, 1-1/max(r[i], 1))
				}
			} else {
				for i := range 3 {
					k[i] = min(r[i], 1)
				}
			}
			p := *v
			fill := *v.Fill
			fill.Color = typeset.Color{R: k[0], G: k[1], B: k[2], A: 1}
			p.Fill = &fill
			out = append(out, &typeset.Group{Opacity: 1, Blend: blend, Content: []typeset.Fragment{&p}})
		}
	}
	return out
}

// maxOverlayDepth caps the groups [overlayBands] walks into. Recursion
// guard, not spec-mandated: a bevel's bands are one clip group deep.
const maxOverlayDepth = 4

// OverFace returns the bands of a bevel painted over face, the fills of
// the shape's front: face then bands, or, when the fill is translucent,
// both as one knockout group (ISO 32000-1, 11.4.6), so that a band
// replaces the face beneath it and the bands painted over each other
// toward the face, as one opaque surface would, instead of compositing
// the fill's alpha twice over.
func OverFace(face, bands []typeset.Fragment, translucent bool) []typeset.Fragment {
	if len(bands) == 0 {
		return face
	}
	all := make([]typeset.Fragment, 0, len(face)+len(bands))
	all = append(append(all, face...), bands...)
	if !translucent {
		return all
	}
	return []typeset.Fragment{&typeset.Group{Opacity: 1, Transparency: &typeset.TransparencyGroup{Knockout: true}, Content: all}}
}

// inset returns the points of the closed polygon pts moved d points
// inward, each corner along the bisector of its two edges by the mitre
// that keeps both edges d away, at most [maxMiter] times d; normals holds
// the outward normal of each edge, from point i to point i+1. lim, when
// not nil, holds the furthest inset of each point: a point moves by the
// lesser of d and its own.
func inset(pts []typeset.Point, normals [][3]float64, d float64, lim []float64) []typeset.Point {
	n := len(pts)
	out := make([]typeset.Point, n)
	for i := range n {
		mx, my, den := miter(normals, i)
		di := d
		if lim != nil {
			di = min(d, lim[i])
		}
		f := di / max(den, 1e-9)
		// di is negative for an outline grown outward: the mitre is bounded
		// by its length either way.
		if l := detmath.Hypot(mx, my); l > 0 && math.Abs(float64(f*l)) > float64(maxMiter*math.Abs(di)) {
			f = maxMiter * di / l
		}
		out[i] = typeset.Point{X: pts[i].X - float64(f*mx), Y: pts[i].Y - float64(f*my)}
	}
	return out
}

// miter returns the bisector of the outward normals of the two edges that
// meet at point i of a closed polygon, their sum, and one plus their dot
// product, which [inset] divides an inset by to keep both edges at it.
func miter(normals [][3]float64, i int) (mx, my, den float64) {
	n := len(normals)
	a, b := normals[(i+n-1)%n], normals[i]
	if a == ([3]float64{}) {
		a = b
	}
	if b == ([3]float64{}) {
		b = a
	}
	return a[0] + b[0], a[1] + b[1], 1 + float64(a[0]*b[0]) + float64(a[1]*b[1])
}

// maxLimitPoints caps the points of the outlines [insetLimits] measures,
// each against every edge. Anti-DoS guard, not spec-mandated: a glyph's
// outline cuts into a few hundred points at [solidCurveSteps] chords a
// curve, and the points of a larger outline are inset unlimited.
const maxLimitPoints = 2048

// insetLimits returns, for each point of loops, the inset at which it
// stands halfway along its inset direction to the first edge it meets of
// loops but its own two, at most w: two points across a stroke meet in its
// middle. normals holds each loop's outward edge normals. nil past
// [maxLimitPoints] points.
func insetLimits(loops []loop, normals [][][3]float64, w float64) [][]float64 {
	total := 0
	for _, lp := range loops {
		total += len(lp.pts)
	}
	if total > maxLimitPoints {
		return nil
	}
	out := make([][]float64, len(loops))
	for li, lp := range loops {
		out[li] = make([]float64, len(lp.pts))
		n := len(lp.pts)
		for i, p := range lp.pts {
			mx, my, den := miter(normals[li], i)
			l := detmath.Hypot(mx, my)
			lim := w
			if l > 0 {
				// The point moves k points for each point of inset, its mitre
				// at most maxMiter.
				k := min(l/max(den, 1e-9), maxMiter)
				ux, uy := -mx/l, -my/l
				hit := float64(2 * k * w)
				for lj, other := range loops {
					m := len(other.pts)
					for j := range m {
						if lj == li && (j == i || j == (i+n-1)%n) {
							continue
						}
						if t, ok := rayHits(p, ux, uy, other.pts[j], other.pts[(j+1)%m]); ok && t < hit {
							hit = t
						}
					}
				}
				lim = min(w, hit/float64(2*k))
			}
			out[li][i] = lim
		}
	}
	return out
}

// rayHits returns how far along the ray from p in the unit direction
// (ux, uy) it crosses the segment a to b, and whether it does.
func rayHits(p typeset.Point, ux, uy float64, a, b typeset.Point) (float64, bool) {
	ex, ey := b.X-a.X, b.Y-a.Y
	den := float64(ux*ey) - float64(uy*ex)
	if math.Abs(den) < 1e-12 {
		return 0, false
	}
	qx, qy := a.X-p.X, a.Y-p.Y
	t := (float64(qx*ey) - float64(qy*ex)) / den
	u := (float64(qx*uy) - float64(qy*ux)) / den
	if t <= 1e-9 || u < 0 || u > 1 {
		return 0, false
	}
	return t, true
}
