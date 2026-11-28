package slides

import (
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
	var ops []typeset.PathOp
	glyphs := 0
	var walk func(frags []typeset.Fragment, m typeset.Matrix)
	walk = func(frags []typeset.Fragment, m typeset.Matrix) {
		for _, f := range frags {
			switch f := f.(type) {
			case *typeset.Group:
				t := f.Transform
				if t == (typeset.Matrix{}) {
					t = typeset.Identity
				}
				walk(f.Content, then(t, m))
			case *typeset.Text:
				if glyphs += len(f.Glyphs); glyphs > maxSolidGlyphs {
					b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the 3-D extrusion of more than %d glyphs of a text is not drawn", maxSolidGlyphs))
					return
				}
				for _, op := range b.outlines.Run(nil, f) {
					for i := range op.P {
						op.P[i].X, op.P[i].Y = apply(m, op.P[i].X, op.P[i].Y)
					}
					ops = append(ops, op)
				}
			}
		}
	}
	walk(txt.frags, typeset.Identity)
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

// charged returns sol after charging what its faces hold to the budget
// until the slide's page is handed over, as warped text is: an
// extrusion multiplies the path operations of an outline. The zero Solid
// when the budget refuses, which stops the conversion.
func (b *builder) charged(sol shape.Solid) shape.Solid {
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
