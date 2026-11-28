package slides

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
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
