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
	// Bevel reports a top or bottom bevel (sp3d bevelT, bevelB), which is
	// not drawn.
	Bevel bool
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
		out.Bevel = sp.Child(NSA, "bevelT") != nil || sp.Child(NSA, "bevelB") != nil
	}
	return out, true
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
