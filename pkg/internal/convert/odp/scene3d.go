package odp

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Impress's defaults for a 3-D scene's objects (LibreOffice
// svx/source/svdraw/svdattr.cxx, the SDRATTR_3D items): a sphere of 50 by
// 50 by 50 millimetres about the origin, a highlight of exponent 15, which
// the sphere's print fits ([builder.sphere] in package slides).
const (
	defaultSphereSize = 5000.0
	defaultShininess  = 15.0
)

// maxSceneLights caps the lights of a 3-D scene read. Anti-DoS guard, not
// spec-mandated: Impress writes eight, the most its scenes hold.
const maxSceneLights = 8

// scene returns the 3-D scene el (ODF 1.3 Part 3, 10.5.1 dr3d:scene) as a
// shape when it holds one sphere (10.5.5 dr3d:sphere) and nothing else to
// draw, as the shapes of Impress's 3-D gallery are written; false
// otherwise, the scene then left out. The sphere fills the scene's box
// under a parallel projection; under a perspective one, Impress fits the
// box to the projection of the sphere's bounding cube, whose near face
// stands closer to the viewpoint than the sphere's outline: the outline
// is the box shrunk by sqrt((1 - k)/(1 + k)), k the sphere's radius over
// its distance from the viewpoint (dr3d:vrp). Its colour is its own fill,
// else the scene's, lit by the scene's ambient colour and enabled lights,
// its highlight in dr3d:specular-color, white when unset, at the
// exponent 15 (dr3d:shininess is not read). A scene that turns its
// sphere turns nothing a viewer sees.
//
// # Corpus evidence
//
//   - libreoffice/odp sd/tdf169675_3d_object_anim.odp: two scenes of 3.5
//     by 3.5 cm, each one default sphere viewed in perspective from 168.9
//     mm, print discs 2.98 cm across centred in their boxes (0.853 of the
//     box, 0.861 by the rule).
func (r *reader) scene(el *odf.Element, pc *pageCtx) (*slides.Shape, bool) {
	var sphere *odf.Element
	lights := make([]*odf.Element, 0, maxSceneLights)
	for _, k := range el.Children {
		if k.IsText() || k.Name.Space != odf.NSDr3d {
			continue
		}
		switch k.Name.Local {
		case "light":
			if len(lights) < maxSceneLights {
				lights = append(lights, k)
			}
		case "sphere":
			if sphere != nil {
				return nil, false
			}
			sphere = k
		default:
			return nil, false
		}
	}
	if sphere == nil {
		return nil, false
	}
	pl := r.placementOf(el, nil)
	box := pl.box
	if el.A(odf.NSDr3d, "projection") != "parallel" {
		radius := defaultSphereSize / 2
		if v, ok := vector3(sphere.A(odf.NSDr3d, "size")); ok {
			radius = max(math.Abs(v[0]), math.Abs(v[1]), math.Abs(v[2])) / 2
		}
		centre := [3]float64{}
		if v, ok := vector3(sphere.A(odf.NSDr3d, "center")); ok {
			centre = v
		}
		if vrp, ok := vector3(el.A(odf.NSDr3d, "vrp")); ok {
			d := math.Sqrt(float64((vrp[0]-centre[0])*(vrp[0]-centre[0])) + float64((vrp[1]-centre[1])*(vrp[1]-centre[1])) + float64((vrp[2]-centre[2])*(vrp[2]-centre[2])))
			if k := radius / d; numeric.Positive(k) && k < 1 {
				f := math.Sqrt((1 - k) / (1 + k))
				box = typeset.Rect{
					X: box.X + float64(float64(box.Width*(1-f))/2), Y: box.Y + float64(float64(box.Height*(1-f))/2),
					Width: box.Width * f, Height: box.Height * f,
				}
			}
		}
	}
	ss := r.shapeStyle(sphere, pc)
	fill := r.fill(ss.graphic, "solid")
	if fill.Kind != slides.FillSolid {
		fill = r.fill(r.shapeStyle(el, pc).graphic, "solid")
	}
	sp := &slides.Sphere{
		Color:     fill.Color,
		Ambient:   css.Color{R: 0x66 / 255.0, G: 0x66 / 255.0, B: 0x66 / 255.0, A: 1},
		Specular:  css.Color{R: 1, G: 1, B: 1, A: 1},
		Shininess: defaultShininess,
	}
	if c, ok := odf.ParseColor(el.A(odf.NSDr3d, "ambient-color")); ok {
		sp.Ambient = cssColor(c)
	}
	if c, ok := odf.ParseColor(ss.graphic.Get("dr3d:specular-color")); ok {
		sp.Specular = cssColor(c)
	}
	for _, l := range lights {
		if l.A(odf.NSDr3d, "enabled") != "true" {
			continue
		}
		dir, ok := vector3(l.A(odf.NSDr3d, "direction"))
		n := math.Sqrt(float64(dir[0]*dir[0]) + float64(dir[1]*dir[1]) + float64(dir[2]*dir[2]))
		c, okC := odf.ParseColor(l.A(odf.NSDr3d, "diffuse-color"))
		if !ok || !okC || !numeric.Positive(n) {
			continue
		}
		sp.Lights = append(sp.Lights, slides.SceneLight{
			Dir:      [3]float64{dir[0] / n, dir[1] / n, dir[2] / n},
			Color:    cssColor(c),
			Specular: l.A(odf.NSDr3d, "specular") == "true",
		})
	}
	s := &slides.Shape{Kind: slides.KindSphere, Box: box, Rotation: pl.rotation, Sphere: sp}
	s.Alt = odf.Describe(el)
	return s, true
}

// vector3 parses a 3-D vector of ODF, "(x y z)" (ODF 1.3 Part 3, 18.3.40
// vector3D), and whether it parsed to three finite numbers.
func vector3(s string) ([3]float64, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return [3]float64{}, false
	}
	f := strings.Fields(s[1 : len(s)-1])
	if len(f) != 3 {
		return [3]float64{}, false
	}
	var v [3]float64
	for i, x := range f {
		n, err := strconv.ParseFloat(x, 64)
		if err != nil || !numeric.Finite(n) {
			return [3]float64{}, false
		}
		v[i] = n
	}
	return v, true
}
