package slides

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// sphereScale is the pixels a point of a sphere's picture: 150 pixels an
// inch, at which the shading's steps stay under a level a pixel on a slide's
// sphere and the outline is a vector clip at any resolution.
const sphereScale = 150.0 / 72

// sphere returns the sphere s fitted to box: a picture of its face lit
// pixel by pixel, clipped to the ellipse inscribed in box, an artifact.
// Each pixel takes the normal of the sphere's point it shows, seen square
// on, and is lit as Impress lights a 3-D object (ODF 1.3 Part 3, 10.5.1
// dr3d:scene, 10.5.2 dr3d:light): the ambient light and each light's
// diffuse light times the material colour, by the cosine between the
// normal and the light, plus each highlight light's specular colour by
// the cosine to the half-way vector raised to the shininess, each channel
// cut at full. A pixel outside the outline takes the colour of the edge
// beside it, so the clip's antialiased edge shows the face's colour. The
// picture is charged to the budget while it is drawn, and its pixels to
// the slide's effect pixels ([effect.MaxPagePixels]): past them the
// sphere is its disc in its colour, with a warning.
//
// # Corpus evidence
//
//   - libreoffice/odp sd/tdf169675_3d_object_anim.odp: LibreOffice prints
//     its sphere of 729FCF under an ambient light of 666666 and one light
//     of CCCCCC toward (1, 1, 1) with a highlight: the left edge 2E4054
//     (ambient alone), the centre 8EB4DB, the top and right 7FAFE0 and
//     83B1E3, within 3 levels of this rule with a shininess of 15.
func (b *builder) sphere(s *Shape, box typeset.Rect) []typeset.Fragment {
	sp := s.Sphere
	if sp == nil || !usable(box) {
		return nil
	}
	w := effect.PixelSide(float64(box.Width * sphereScale))
	h := effect.PixelSide(float64(box.Height * sphereScale))
	clip := shape.Paths(&shape.Geometry{Preset: "ellipse"}, box)
	var ops []typeset.PathOp
	for _, p := range clip {
		ops = append(ops, p.Ops...)
	}
	if !b.effectPixels.Take(effect.Resolution{W: w, H: h}) {
		// Each pixel is lit by every light: a slide's spheres together
		// take no more pixels than its effects may, past which a sphere
		// is its disc in its colour.
		b.warn(warn.LimitReached, warn.Approximated, "a 3-D sphere past the slide's effect pixels is drawn as a flat disc")
		return []typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: colorOf(sp.Color)}}}
	}
	surf, err := effect.New(b.ctx, effect.RGBA, w, h, effect.Grid{X: box.X, Y: box.Y, Scale: sphereScale})
	if err != nil {
		b.warn(warn.LimitReached, warn.Omitted, "a 3-D sphere is too large to draw")
		return nil
	}
	defer surf.Release()
	for y := range h {
		// A row is the unit between two checks of the context: the slide
		// stops at its next shape, which checks it too.
		if b.ctx.Err() != nil {
			return nil
		}
		v := 1 - float64(2*(float64(y)+0.5))/float64(h)
		for x := range w {
			u := float64(2*(float64(x)+0.5))/float64(w) - 1
			c := sp.lit(u, v)
			i := 4 * (y*w + x)
			surf.Pix[i], surf.Pix[i+1], surf.Pix[i+2], surf.Pix[i+3] = channel(c.R), channel(c.G), channel(c.B), 255
		}
	}
	img, err := effect.Encode(b.ctx, surf)
	if err != nil || img == nil {
		// The refusal of the budget stops the conversion, which reports it.
		return nil
	}
	img.Rect = box
	return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: typeset.NonZero}}, Opacity: 1, Content: []typeset.Fragment{img}}}
}

// lit returns the colour of the point of sp seen at (u, v), the shares of
// the half width right and the half height up from the centre of its
// outline; a point outside it takes the edge's normal.
func (sp *Sphere) lit(u, v float64) css.Color {
	r2 := float64(u*u) + float64(v*v)
	n := [3]float64{u, v, 0}
	if r2 >= 1 {
		r := math.Sqrt(r2)
		n = [3]float64{u / r, v / r, 0}
	} else {
		n[2] = math.Sqrt(1 - r2)
	}
	c := sp.Color
	out := [3]float64{float64(sp.Ambient.R * c.R), float64(sp.Ambient.G * c.G), float64(sp.Ambient.B * c.B)}
	for _, l := range sp.Lights {
		d := float64(n[0]*l.Dir[0]) + float64(n[1]*l.Dir[1]) + float64(n[2]*l.Dir[2])
		if d > 0 {
			out[0] += float64(float64(l.Color.R*c.R) * d)
			out[1] += float64(float64(l.Color.G*c.G) * d)
			out[2] += float64(float64(l.Color.B*c.B) * d)
		}
		if !l.Specular {
			continue
		}
		hv := [3]float64{l.Dir[0], l.Dir[1], l.Dir[2] + 1}
		hl := math.Sqrt(float64(hv[0]*hv[0]) + float64(hv[1]*hv[1]) + float64(hv[2]*hv[2]))
		if !(hl > 0) {
			continue
		}
		k := (float64(n[0]*hv[0]) + float64(n[1]*hv[1]) + float64(n[2]*hv[2])) / hl
		if k <= 0 {
			continue
		}
		p := detmath.Pow(k, sp.Shininess)
		out[0] += float64(sp.Specular.R * p)
		out[1] += float64(sp.Specular.G * p)
		out[2] += float64(sp.Specular.B * p)
	}
	return css.Color{R: min(out[0], 1), G: min(out[1], 1), B: min(out[2], 1), A: 1}
}

// channel returns the byte of a colour channel from 0 to 1, rounded.
func channel(v float64) uint8 {
	return uint8(math.Round(min(max(v, 0), 1) * 255)) //nolint:gosec // within 0 and 255
}
