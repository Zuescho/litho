package slides

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// shapeMatrix returns the transform that draws s's content fitted to box
// on its parent: its 3-D scene's camera map, or its turn, shear and flips
// about box's centre.
func shapeMatrix(s *Shape, box typeset.Rect) typeset.Matrix {
	if s.Scene != nil {
		return s.Scene.Map(box, s.Rotation, s.FlipH, s.FlipV)
	}
	return skewedAboutCentre(box, s.Rotation, s.SkewX, s.FlipH, s.FlipV)
}

// flatMatrix returns the transform that draws s's content fitted to box
// flat on its parent, its 3-D scene left out: its turn, shear and flips
// about box's centre.
func flatMatrix(s *Shape, box typeset.Rect) typeset.Matrix {
	return skewedAboutCentre(box, s.Rotation, s.SkewX, s.FlipH, s.FlipV)
}

// onFront returns frags, drawn in the coordinates of a shape fitted to
// box, turned clockwise by rot degrees and mirrored by flipH and flipV,
// as the camera of sc shows them on the shape's front: under m for a
// parallel camera or none, projected for a perspective one, its text as
// projected glyph outlines over invisible text. A shape that reaches its
// camera's viewpoint is drawn under flat, with a warning; what a
// projection writes is charged to the budget as warped text is.
func (b *builder) onFront(sc *shape.Scene, frags []typeset.Fragment, box typeset.Rect, rot float64, flipH, flipV bool, m, flat typeset.Matrix) []typeset.Fragment {
	if !sc.Perspective() || len(frags) == 0 {
		return group(m, frags)
	}
	out, err := sc.Project(frags, box, rot, flipH, flipV, b.outlines.Run)
	switch {
	case errors.Is(err, shape.ErrNearViewpoint):
		b.warn(warn.ContentUnsupported, warn.Approximated, "a 3-D shape reaches its perspective camera's viewpoint: it prints flat")
		return group(flat, frags)
	case errors.Is(err, shape.ErrProjectionCapped):
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a 3-D projection writes more than %d path operations; the rest is left out", shape.MaxProjectedOps))
	}
	cost := typeset.ContentCost(out)
	if err := b.mem.Charge(cost, "3-D projection"); err != nil {
		// The refusal stops the conversion, which reports it.
		return nil
	}
	b.warped += cost
	return out
}

// textMatrix returns the transform that draws s's text fitted to box:
// turned with the shape but never mirrored, a vertical flip turning it
// half a turn, as Impress and PowerPoint draw a flipped shape's text; a
// 3-D scene's camera maps it as it maps the shape's front, on which the
// text lies, and the text's own scene maps it alone, about the centre of
// block, its lines' box, when it has one.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Text_withExtrusion_100chars's
//     body text, its lines tilted back by latitude 30 in a placeholder
//     taller than them, prints its first line at the placeholder's top,
//     as a turn about the lines' centre leaves it.
func textMatrix(s *Shape, box, block typeset.Rect) typeset.Matrix {
	rot := s.Rotation
	if s.FlipV {
		rot += 180
	}
	if s.Text != nil && s.Text.Scene != nil {
		if block.Width > 0 && block.Height > 0 {
			return s.Text.Scene.Map(block, rot, false, false)
		}
		return s.Text.Scene.Map(box, rot, false, false)
	}
	if s.Scene != nil {
		return s.Scene.Map(box, rot, false, false)
	}
	return skewedAboutCentre(box, rot, s.SkewX, false, false)
}

// textOnFront returns the fragments of txt, the text of s fitted to box,
// as textMatrix maps them, tm, or as the perspective camera that maps
// them projects them ([builder.onFront]).
func (b *builder) textOnFront(s *Shape, txt *textResult, box typeset.Rect, tm typeset.Matrix) []typeset.Fragment {
	rot := s.Rotation
	if s.FlipV {
		rot += 180
	}
	flat := skewedAboutCentre(box, rot, s.SkewX, false, false)
	if s.Text != nil && s.Text.Scene != nil {
		at := box
		if txt.block.Width > 0 && txt.block.Height > 0 {
			at = txt.block
		}
		return b.onFront(s.Text.Scene, txt.frags, at, rot, false, false, tm, flat)
	}
	return b.onFront(s.Scene, txt.frags, box, rot, false, false, tm, flat)
}

// lit returns s with its fill and line in the colours its 3-D scene's
// rig lights its front with, fitted to box; s itself without a scene. A
// picture fill keeps its colours.
func lit(s *Shape, box typeset.Rect) *Shape {
	if s.Scene == nil {
		return s
	}
	shade := func(c css.Color) css.Color {
		t := s.Scene.Shade(colorOf(c), box, s.Rotation, s.FlipH, s.FlipV)
		return css.Color{R: t.R, G: t.G, B: t.B, A: t.A}
	}
	out := *s
	out.Fill = litFill(s.Fill, shade)
	out.Line.Color = shade(s.Line.Color)
	return &out
}

// litFill returns f with each of its colours passed through shade.
func litFill(f Fill, shade func(css.Color) css.Color) Fill {
	f.Color = shade(f.Color)
	f.Background = shade(f.Background)
	if g := f.Gradient; g != nil {
		ng := *g
		ng.Stops = litStops(g.Stops, shade)
		ng.Blend = litStops(g.Blend, shade)
		f.Gradient = &ng
	}
	return f
}

// litStops returns stops with each colour passed through shade, nil for
// none.
func litStops(stops []Stop, shade func(css.Color) css.Color) []Stop {
	if stops == nil {
		return nil
	}
	out := make([]Stop, len(stops))
	for i, st := range stops {
		st.Color = shade(st.Color)
		out[i] = st
	}
	return out
}

// solid returns the extrusion of s's filled paths, fitted to box, by its
// 3-D scene: its walls in the scene's Side colour and its back in its
// fill's colour, lit by the scene's rig. The zero Solid without a scene,
// a depth or a side colour.
func solid(s *Shape, paths []shape.Path, box typeset.Rect) shape.Solid {
	if s.Scene == nil || s.Scene.Side.A <= 0 {
		return shape.Solid{}
	}
	back := s.Fill.Color
	if s.Fill.Kind == FillGradient && s.Fill.Gradient != nil && len(s.Fill.Gradient.Stops) > 0 {
		back = s.Fill.Gradient.Stops[0].Color
	}
	return s.Scene.Solid(paths, box, s.Rotation, s.FlipH, s.FlipV, colorOf(back))
}

// bevel returns the bands of s's top bevel, fitted to box, in page
// coordinates ([shape.Scene.BevelRim]): the colour of its fill lit by the
// slopes of the bevel's profile, a gradient's stops taken as their mean, a
// picture or pattern fill seen through overlays of the bands' light
// ([shape.Scene.BevelOverlay]). A solid line of one colour is raised by
// the bevel with the fill (rim reports it, and whether the bands cover it
// whole); a dashed line is drawn over the bands. faceClip is the outline
// of the face the bands rise to, under a camera that does not see the
// front square on. nil without a top bevel. What the bands hold is charged
// to the budget as the walls of an extrusion are.
func (b *builder) bevel(s *Shape, paths []shape.Path, box typeset.Rect) (bands []typeset.Fragment, faceClip []typeset.PathOp, rim shape.Rim) {
	if s.Scene == nil || s.Scene.Top == nil {
		return nil, nil, shape.Rim{}
	}
	rim = lineRim(s, paths)
	var c css.Color
	switch s.Fill.Kind {
	case FillSolid:
		c = s.Fill.Color
	case FillGradient:
		if s.Fill.Gradient == nil || len(s.Fill.Gradient.Stops) == 0 {
			return nil, nil, shape.Rim{}
		}
		for _, st := range s.Fill.Gradient.Stops {
			c.R, c.G, c.B, c.A = c.R+st.Color.R, c.G+st.Color.G, c.B+st.Color.B, c.A+st.Color.A
		}
		n := float64(len(s.Fill.Gradient.Stops))
		c = css.Color{R: c.R / n, G: c.G / n, B: c.B / n, A: c.A / n}
	case FillNone:
	case FillPicture, FillPattern:
		return b.chargedBands(s.Scene.BevelOverlay(paths, box, s.Rotation, s.FlipH, s.FlipV)), nil, shape.Rim{}
	}
	if !(c.A > 0) && rim.Width == 0 {
		return nil, nil, shape.Rim{}
	}
	bands, faceClip = s.Scene.BevelRim(paths, box, s.Rotation, s.FlipH, s.FlipV, colorOf(c), rim)
	if len(bands) == 0 {
		return nil, nil, shape.Rim{}
	}
	return b.chargedBands(bands), faceClip, rim
}

// lineRim returns the line of s a bevel raises: a solid line of one
// colour and some width on a stroked path, the zero Rim for none, a
// hairline or a dashed line.
func lineRim(s *Shape, paths []shape.Path) shape.Rim {
	l := &s.Line
	if l.Hairline || len(l.Dash) > 0 || !(l.Width > 0) || !(l.Color.A > 0) {
		return shape.Rim{}
	}
	for _, p := range paths {
		if p.Stroke {
			return shape.Rim{Width: l.Width, Color: colorOf(l.Color)}
		}
	}
	return shape.Rim{}
}

// chargedBands returns the bands of a bevel once what they hold is
// charged to the budget, as the walls of an extrusion are; nil when the
// budget refuses them or the context has ended, which stops the
// conversion alike: the bevel of a text checks it once a glyph's bands,
// each of which may take a few milliseconds to make.
func (b *builder) chargedBands(bands []typeset.Fragment) []typeset.Fragment {
	if b.ctx.Err() != nil {
		return nil
	}
	cost := typeset.ContentCost(bands)
	if err := b.mem.Charge(cost, "3-D bevel"); err != nil {
		// The refusal stops the conversion, which reports it.
		return nil
	}
	b.warped += cost
	return bands
}

// pictureBevel returns the light of the top bevel of the picture s,
// fitted to box, over the picture: overlays of each band's light
// ([shape.Scene.BevelOverlay]) on the picture's outline, its geometry's
// or its box's. nil without a top bevel.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/PowerPoint/Photo_Album3's photographs
//     carry PowerPoint's picture style bevel (circle, 2 by 1.5 points)
//     under a 7-point white frame, which covers the bands; PowerPoint
//     lights the frame's outer edge instead (left side 234 and 249 of 255
//     over 1.4 points), which litho leaves flat.
func (b *builder) pictureBevel(s *Shape, box typeset.Rect) []typeset.Fragment {
	if s.Scene == nil || s.Scene.Top == nil {
		return nil
	}
	g := s.Geometry
	if g == nil {
		g = &shape.Geometry{Preset: "rect"}
	}
	return b.chargedBands(s.Scene.BevelOverlay(shape.Paths(g, box), box, s.Rotation, s.FlipH, s.FlipV))
}

// translucent reports whether the fill f lets what lies beneath it show:
// a colour or a gradient stop of alpha under 1.
func translucent(f *Fill) bool {
	if f.Color.A < 1 && f.Kind == FillSolid {
		return true
	}
	if f.Kind == FillGradient && f.Gradient != nil {
		for _, st := range f.Gradient.Stops {
			if st.Color.A < 1 {
				return true
			}
		}
	}
	return false
}

// maxSolidGlyphs caps the glyphs of a text body whose outlines are
// extruded. Anti-DoS guard, not spec-mandated: a slide's body of a few
// hundred characters stays far under it, and the walls of the glyphs
// past it are left out, the text itself drawn.
const maxSolidGlyphs = 2000

// textSolid returns the extrusion of the glyphs of txt, the text of s, by
// its text's own 3-D scene: the walls of each glyph's outline in the
// scene's Side colour, lit by the scene's rig, the glyphs themselves staying
// text. The zero Solid without a text scene, a depth or a side colour.
func (b *builder) textSolid(s *Shape, txt *textResult, box typeset.Rect) shape.Solid {
	body := s.Text
	if body == nil || body.Scene == nil || body.Scene.Depth <= 0 || body.Scene.Side.A <= 0 || txt == nil {
		return shape.Solid{}
	}
	ops, all := b.outlines.Fragments(nil, txt.frags, maxSolidGlyphs)
	if !all {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the 3-D extrusion of more than %d glyphs of a text is not drawn", maxSolidGlyphs))
	}
	if len(ops) == 0 {
		return shape.Solid{}
	}
	block := txt.block
	if block.Width <= 0 || block.Height <= 0 {
		block = box
	}
	rot := s.Rotation
	if s.FlipV {
		rot += 180
	}
	return body.Scene.Solid([]shape.Path{{Ops: ops, Fill: true}}, block, rot, false, false, body.Scene.Side)
}

// textBevel returns the top bevel of the glyphs of txt, the text of s, by
// its text's own 3-D scene ([shape.Scene.GlyphBevel]): the outlines of
// each run's glyphs inset step by step, each band lit by the slope of
// the bevel's profile in the run's colour, painted over the glyphs, which
// stay text; the glyphs' face is lit as a bevelled shape's front is, so
// txt's runs take the colour the rig lights them in. faceClip holds the
// outlines of the faces the bands rise to under a camera that does not
// see the text square on, which the glyphs are clipped to. A run of no
// colour, an invisible run and the glyphs past [maxSolidGlyphs] are left
// unbevelled, a run painted with a gradient and the glyphs past the cap
// with a warning. nil without a text bevel. What the
// bands hold is charged to the budget as a shape's bevel is.
//
// # Corpus evidence
//
//   - probe, pptx: 60-point bold Calibri in 5B9BD5 under a 3 by 3 point
//     circle bevel and the threePt rig prints each glyph's edges lit
//     toward the top left and a dark rim toward the bottom right, the
//     face of a 7-point stem 64A7EB where a flat front of 5B9BD5 prints
//     6DA6E2.
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Text_withEffects_100chars
//     and _200chars print their gradient text under a metal relaxedInset
//     bevel 10 points wide, wider than half its strokes, with soft light;
//     overlays of the bands' light over the gradient printed it far
//     brighter (layout 0.88 to 0.77) and slowed the PDF/A conversions of
//     the 200-character deck past the rig's time limit.
func (b *builder) textBevel(s *Shape, txt *textResult, box typeset.Rect) (bands []typeset.Fragment, faceClip []typeset.PathOp) {
	body := s.Text
	if body == nil || body.Scene == nil || body.Scene.Top == nil || txt == nil {
		return nil, nil
	}
	block := txt.block
	if block.Width <= 0 || block.Height <= 0 {
		block = box
	}
	rot := s.Rotation
	if s.FlipV {
		rot += 180
	}
	sc := body.Scene
	glyphs := 0
	capped, shaded := false, false
	var walk func(frags []typeset.Fragment, m typeset.Matrix, depth int)
	walk = func(frags []typeset.Fragment, m typeset.Matrix, depth int) {
		if depth > maxBevelDepth {
			return
		}
		for i, f := range frags {
			switch f := f.(type) {
			case *typeset.Group:
				t := f.Transform
				if t == (typeset.Matrix{}) {
					t = typeset.Identity
				}
				walk(f.Content, then(t, m), depth+1)
			case *typeset.Text:
				// A run painted with a gradient is invisible text followed by
				// the shading that fills its outlines ([css.OfficeTextPaint]).
				if f.Invisible && i+1 < len(frags) && shadingPath(frags[i+1]) {
					shaded = true
				}
				if f.Invisible || !(f.Color.A > 0) || capped {
					continue
				}
				if glyphs += len(f.Glyphs); glyphs > maxSolidGlyphs {
					capped = true
					continue
				}
				for g := range f.Glyphs {
					ops := mapOps(b.outlines.Glyph(nil, f, g), m)
					if len(ops) == 0 {
						continue
					}
					run, face := sc.GlyphBevel([]shape.Path{{Ops: ops, Fill: true}}, block, rot, f.Color)
					// Each glyph's bands are charged as they are made: a
					// wide bevel lays many bands on each of thousands of
					// glyphs.
					if len(run) == 0 {
						continue
					}
					if run = b.chargedBands(run); run == nil {
						// The refusal stops the conversion, which reports it.
						return
					}
					bands = append(bands, run...)
					faceClip = append(faceClip, face...)
				}
				f.Color = sc.Shade(f.Color, block, rot, false, false)
			}
		}
	}
	walk(txt.frags, typeset.Identity, 0)
	if capped {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the 3-D bevel of more than %d glyphs of a text is not drawn", maxSolidGlyphs))
	}
	if shaded {
		b.warn(warn.ContentUnsupported, warn.Approximated, "the 3-D bevel of text filled with a gradient is not drawn")
	}
	if len(bands) == 0 || b.mem.Err() != nil {
		return nil, nil
	}
	return bands, faceClip
}

// shadingPath reports whether f is a path filled with a shading.
func shadingPath(f typeset.Fragment) bool {
	p, ok := f.(*typeset.Path)
	return ok && p.Fill != nil && p.Fill.Shading != nil
}

// maxBevelDepth caps the groups [builder.textBevel] walks into. Recursion
// guard, not spec-mandated: a laid-out text body nests a few groups.
const maxBevelDepth = 16

// charged returns sol after charging what its faces hold to the budget
// until the slide's page is handed over, as warped text is: an
// extrusion multiplies the path operations of an outline. The zero Solid
// when the budget refuses, which stops the conversion.
func (b *builder) charged(sol shape.Solid) shape.Solid {
	if sol.Partial {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the 3-D walls of an outline past %d edges are not drawn", shape.MaxSolidEdges))
	}
	if len(sol.Under)+len(sol.Over)+len(sol.Edges) == 0 {
		return sol
	}
	cost := typeset.ContentCost(sol.Under) + typeset.ContentCost(sol.Over) + typeset.ContentCost([]typeset.Fragment{&typeset.Path{Ops: sol.Edges}})
	if err := b.mem.Charge(cost, "3-D walls"); err != nil {
		// The refusal stops the conversion, which reports it.
		return shape.Solid{}
	}
	b.warped += cost
	return sol
}
