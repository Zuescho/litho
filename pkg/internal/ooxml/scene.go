package ooxml

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Scene3D is the 3-D scene and shape a drawing's properties give
// (ECMA-376 Part 1, 20.1.4.1.26 scene3d, 20.1.5.12 sp3d).
type Scene3D struct {
	// Scene is the scene to draw the shape in.
	Scene shape.Scene
	// Extrusion is the extrusion colour element (sp3d extrusionClr), nil
	// when the file gives none: a reader resolves it with its colours.
	Extrusion *Element
	// BottomBevel reports a bottom bevel (sp3d bevelB), which is not
	// drawn; the top bevel is the scene's.
	BottomBevel bool
}

// maxSceneDepth bounds an extrusion's depth and a shape's distance
// toward the viewer, in points. Anti-DoS guard, not spec-mandated:
// ST_PositiveCoordinate reaches 2^63 EMU, and a depth past 20 inches,
// longer than any page, draws walls off every page whatever their length.
const maxSceneDepth = 1440

// ParseScene3D reads the scene3d and sp3d children of pr, a shape's or a
// text body's properties (an spPr, a bodyPr), false when pr holds
// neither. A scene without a camera has the front camera.
func ParseScene3D(pr *Element) (Scene3D, bool) {
	scene, sp := pr.Child(NSA, "scene3d"), pr.Child(NSA, "sp3d")
	if scene == nil && sp == nil {
		return Scene3D{}, false
	}
	out := Scene3D{Scene: shape.Scene{Camera: "orthographicFront"}}
	s := &out.Scene
	if cam := scene.Child(NSA, "camera"); cam != nil {
		if v, ok := cam.Attr("prst"); ok {
			s.Camera = v
		}
		s.Lat, s.Lon, s.Rev, s.HasRot = sceneRot(cam.Child(NSA, "rot"))
		if v, ok := cam.Attr("fov"); ok {
			// ST_FOVAngle, 60000ths of a degree within [0, 180] (20.1.10.30).
			if n, ok := Int(v); ok && n >= 0 && n <= 10800000 {
				s.FOV, s.HasFOV = float64(n)/60000, true
			}
		}
	}
	if rig := scene.Child(NSA, "lightRig"); rig != nil {
		s.Rig = attrOr(rig, "rig")
		s.RigDir = attrOr(rig, "dir")
		s.RigLat, s.RigLon, s.RigRev, s.HasRigRot = sceneRot(rig.Child(NSA, "rot"))
	}
	if sp != nil {
		s.Depth = sceneLength(attrOr(sp, "extrusionH"))
		s.Z = sceneLength(attrOr(sp, "z"))
		s.Material = attrOr(sp, "prstMaterial")
		out.Extrusion = sp.Child(NSA, "extrusionClr")
		s.Top = parseBevel(sp.Child(NSA, "bevelT"))
		out.BottomBevel = sp.Child(NSA, "bevelB") != nil
	}
	return out, true
}

// defaultBevel is the width and height of a bevel that gives neither, in
// points: 76200 EMU (ECMA-376 Part 1, 20.1.5.2 bevelT w and h).
const defaultBevel = 6

// parseBevel returns the bevel b gives (20.1.5.1 bevelB, 20.1.5.2 bevelT:
// w and h in EMU, 6 points each by default, prst a 20.1.10.9
// ST_BevelPresetType, circle by default), nil for none or one of no
// width.
func parseBevel(b *Element) *shape.Bevel {
	if b == nil {
		return nil
	}
	out := &shape.Bevel{Preset: attrOr(b, "prst"), Width: defaultBevel, Height: defaultBevel}
	if v, ok := b.Attr("w"); ok {
		out.Width = sceneLength(v)
	}
	if v, ok := b.Attr("h"); ok {
		out.Height = sceneLength(v)
	}
	if out.Width <= 0 || out.Height < 0 {
		return nil
	}
	return out
}

// ParseStyledScene3D reads the 3-D scene and shape of a drawing whose
// properties are spPr ([ParseScene3D]), else of the theme's effect style
// its style references (20.1.4.2.7 effectRef, idx 1 or more into
// 20.1.4.1.12 effectStyleLst: an effect style holds a scene3d and an sp3d
// as a shape's properties do); false when neither holds one.
func ParseStyledScene3D(spPr, style *Element, theme *Theme) (Scene3D, bool) {
	if sc, ok := ParseScene3D(spPr); ok {
		return sc, true
	}
	idx, ok := Int(attrOr(style.Child(NSA, "effectRef"), "idx"))
	if !ok || theme == nil || idx < 1 || idx > len(theme.EffectStyles) {
		return Scene3D{}, false
	}
	return ParseScene3D(theme.EffectStyles[idx-1])
}

// sceneRot returns the angles of a rot element (20.1.5.11: lat, lon and
// rev in 60000ths of a degree) in degrees, false when it is absent.
func sceneRot(rot *Element) (lat, lon, rev float64, ok bool) {
	if rot == nil {
		return 0, 0, 0, false
	}
	angle := func(name string) float64 {
		v, _ := Int(attrOr(rot, name))
		return math.Mod(float64(v)/60000, 360)
	}
	return angle("lat"), angle("lon"), angle("rev"), true
}

// sceneLength returns an EMU length of a 3-D shape in points, within
// [-maxSceneDepth, maxSceneDepth], 0 when it does not parse.
func sceneLength(v string) float64 {
	pt, ok := EMU(v)
	if !ok || !numeric.Finite(pt) {
		return 0
	}
	return max(-maxSceneDepth, min(pt, maxSceneDepth))
}

// ExtrusionColor returns the colour of an extrusion's sides: the
// extrusion colour when the file gives one, else the shape's line colour
// when it is stroked, else its fill colour.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_lightRig_default's frame, stroked in
//     accent2 and filled in pale green with no extrusion colour, prints
//     its sides in accent2; oox/Scene3d_isometricRightUp's home plate,
//     not stroked, prints its sides in its fill colour.
func ExtrusionColor(extrusion, line, fill css.Color, hasExtrusion, stroked bool) css.Color {
	switch {
	case hasExtrusion:
		return extrusion
	case stroked:
		return line
	}
	return fill
}

// Lit returns s with each colour of its fill and line passed through
// shade: the colours a 3-D scene's rig lights the shape's front with
// ([shape.Scene.Shade]). A picture fill keeps its colours.
func (s ShapeStyle) Lit(shade func(typeset.Color) typeset.Color) ShapeStyle {
	css3 := func(c *css.Color) *css.Color {
		if c == nil {
			return nil
		}
		t := shade(typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A})
		return &css.Color{R: t.R, G: t.G, B: t.B, A: t.A}
	}
	grad := func(g *Gradient) *Gradient {
		if g == nil {
			return nil
		}
		out := *g
		out.Stops = make([]typeset.ColorStop, len(g.Stops))
		for i, st := range g.Stops {
			st.Color = shade(st.Color)
			out.Stops[i] = st
		}
		return &out
	}
	s.Fill, s.PatternBg, s.Line = css3(s.Fill), css3(s.PatternBg), css3(s.Line)
	s.Gradient, s.LineGradient = grad(s.Gradient), grad(s.LineGradient)
	return s
}

// BevelColor returns the colour a bevel of a shape of style s lights: its
// fill colour, or the mean of its gradient's stops; false for no fill, a
// pattern or a picture.
func (s ShapeStyle) BevelColor() (typeset.Color, bool) {
	switch {
	case s.Fill != nil:
		return typeset.Color{R: s.Fill.R, G: s.Fill.G, B: s.Fill.B, A: s.Fill.A}, s.Fill.A > 0
	case s.Gradient != nil && len(s.Gradient.Stops) > 0:
		var c typeset.Color
		for _, st := range s.Gradient.Stops {
			c.R, c.G, c.B, c.A = c.R+st.Color.R, c.G+st.Color.G, c.B+st.Color.B, c.A+st.Color.A
		}
		n := float64(len(s.Gradient.Stops))
		c = typeset.Color{R: c.R / n, G: c.G / n, B: c.B / n, A: c.A / n}
		return c, c.A > 0
	}
	return typeset.Color{}, false
}

// Translucent reports whether s's fill lets what lies beneath it show: a
// colour or a gradient stop of alpha under 1.
func (s ShapeStyle) Translucent() bool {
	if s.Fill != nil && s.Fill.A < 1 {
		return true
	}
	if s.Gradient != nil {
		for _, st := range s.Gradient.Stops {
			if st.Color.A < 1 {
				return true
			}
		}
	}
	return false
}

// SideColor returns the colour of the sides of a shape of style s
// extruded with the extrusion colour element ext, nil for none
// ([ExtrusionColor]), its scheme colours resolved through theme; false
// when none paints.
func (s ShapeStyle) SideColor(ext *Element, theme *Theme) (typeset.Color, bool) {
	e, hasExt := DrawingColor(ext, themeResolver(theme, nil))
	var line, fill css.Color
	stroked := s.Line != nil && s.LineWidth > 0
	if stroked {
		line = *s.Line
	}
	switch {
	case s.Fill != nil:
		fill = *s.Fill
	case s.Gradient != nil && len(s.Gradient.Stops) > 0:
		c := s.Gradient.Stops[0].Color
		fill = css.Color{R: c.R, G: c.G, B: c.B, A: c.A}
	}
	c := ExtrusionColor(e, line, fill, hasExt, stroked)
	return typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A}, c.A > 0
}
