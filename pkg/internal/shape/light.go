package shape

import (
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// light is one light of a rig: its colour's intensity per channel, which
// may pass 1, the direction its light travels in Office's rig space, and
// whether it lights a face (diffuse) and makes a highlight (specular).
type light struct {
	rgb               [3]float64
	dir               [3]float64
	diffuse, specular bool
}

// rig is a preset light rig: an ambient light on every face and its
// lights.
type rig struct {
	ambient float64
	lights  []light
}

// rigs holds the light rigs of ECMA-376 Part 1, 20.1.10.49
// ST_LightRigType. ECMA-376 names them but gives no lights: the lights
// are LibreOffice's table of Office's rigs (oox/source/drawingml/
// scene3dhelper.cxx), checked on PowerPoint's prints of harsh, threePt and
// twoPt, whose faces it lights to within 2 levels a channel ([Scene.shade]).
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_lightRig_default's frame under harsh
//     light prints its top wall 0.80 and its left wall 1.52 of its
//     colour, its front 0.835.
//   - libreoffice/pptx: oox/Scene3d_isometricRightUp's home plate under
//     threePt prints its top wall 0.743, its slanted wall 0.448 of its
//     colour, its left wall and its front that plus a white highlight.
//   - libreoffice/pptx: oox/Scene3d_lightRig_modernCamera's arrow under
//     twoPt prints its front 0.984 of its colour.
var rigs = map[string]rig{
	"balanced":      {0.13, []light{{[3]float64{1.05, 1.05, 1.05}, [3]float64{0.5263, -0.4092, -0.7453}, true, true}, {[3]float64{1, 1, 1}, [3]float64{-0.9386, 0.3426, -0.041}, true, true}, {[3]float64{0.5, 0.5, 0.5}, [3]float64{0.0934, 0.763, 0.6396}, true, true}}},
	"brightRoom":    {1.5, []light{{[3]float64{1, 1, 1}, [3]float64{0, -1, 0}, true, false}, {[3]float64{1, 1, 1}, [3]float64{0.8227, -0.1882, -0.5364}, false, true}, {[3]float64{-0.5, -0.5, -0.5}, [3]float64{0, 0, -1}, true, false}, {[3]float64{0.5, 0.5, 0.5}, [3]float64{0, 1, 0}, true, false}}},
	"chilly":        {0.11, []light{{[3]float64{0.31, 0.32, 0.32}, [3]float64{0.6574, -0.7316, -0.1806}, true, true}, {[3]float64{0.45, 0.45, 0.45}, [3]float64{-0.3539, -0.1505, -0.9231}, true, false}, {[3]float64{1.03, 1.02, 1.15}, [3]float64{0.672, -0.6185, -0.4073}, true, false}, {[3]float64{0.41, 0.45, 0.48}, [3]float64{-0.5781, 0.7976, 0.1722}, true, true}}},
	"contrasting":   {1, []light{{[3]float64{1, 1, 1}, [3]float64{0, -1, 0}, false, true}, {[3]float64{1, 1, 1}, [3]float64{0, 1, 0}, false, true}}},
	"flat":          {1, []light{{[3]float64{0.821, 0.821, 0.821}, [3]float64{-0.9546, -0.1619, -0.2502}, false, true}, {[3]float64{2.072, 2.54, 2.91}, [3]float64{0.0009, 0.8605, 0.5095}, false, true}, {[3]float64{3.843, 3.843, 3.843}, [3]float64{0.6574, -0.7316, -0.1806}, false, true}}},
	"flood":         {0.13, []light{{[3]float64{1.1, 1.1, 1.1}, [3]float64{0.5685, -0.7651, -0.3022}, true, true}, {[3]float64{1.1, 1.1, 1.1}, [3]float64{-0.2366, -0.9595, -0.1531}, true, true}, {[3]float64{0.55, 0.55, 0.55}, [3]float64{-0.8982, 0.1386, -0.4171}, true, true}}},
	"freezing":      {0, []light{{[3]float64{0.53, 0.567, 0.661}, [3]float64{0.6574, -0.7316, -0.1806}, true, true}, {[3]float64{0.37, 0.461, 0.461}, [3]float64{-0.2781, -0.4509, -0.8482}, true, false}, {[3]float64{0.649, 0.638, 0.904}, [3]float64{0.672, -0.6185, -0.4073}, true, false}, {[3]float64{0.971, 1.19, 1.363}, [3]float64{-0.1825, 0.968, 0.1722}, true, true}}},
	"glow":          {1, []light{{[3]float64{1, 1, 1}, [3]float64{0, -1, 0}, true, true}, {[3]float64{0.7, 0.7, 0.7}, [3]float64{0, 1, 0}, true, true}}},
	"harsh":         {0.28, []light{{[3]float64{0.88, 0.88, 0.88}, [3]float64{0.6689, -0.6755, -0.3104}, true, true}, {[3]float64{0.88, 0.88, 0.88}, [3]float64{-0.592, -0.7371, -0.326}, true, true}}},
	"legacyFlat1":   {0.305, []light{{[3]float64{0.58, 0.58, 0.58}, [3]float64{0, 0, -0.2}, true, true}, {[3]float64{0.58, 0.58, 0.58}, [3]float64{0, 0, -0.2}, true, false}}},
	"legacyFlat2":   {0.305, []light{{[3]float64{0.58, 0.58, 0.58}, [3]float64{-1, -1, -0.2}, true, true}, {[3]float64{0.58, 0.58, 0.58}, [3]float64{0, 1, -0.2}, true, false}}},
	"legacyFlat3":   {0.305, []light{{[3]float64{0.58, 0.58, 0.58}, [3]float64{0, -1, -0.2}, true, true}, {[3]float64{0.58, 0.58, 0.58}, [3]float64{0, 1, -0.2}, true, false}}},
	"legacyFlat4":   {0.305, []light{{[3]float64{0.58, 0.58, 0.58}, [3]float64{1, -1, -0.2}, true, true}, {[3]float64{0.58, 0.58, 0.58}, [3]float64{0, 1, -0.2}, true, false}}},
	"legacyHarsh1":  {0.061, []light{{[3]float64{0.793, 0.793, 0.793}, [3]float64{0, 0, -0.2}, true, true}, {[3]float64{0.214, 0.214, 0.214}, [3]float64{0, 0, -0.2}, true, false}}},
	"legacyHarsh2":  {0.061, []light{{[3]float64{0.793, 0.793, 0.793}, [3]float64{-1, -1, -0.2}, true, true}, {[3]float64{0.214, 0.214, 0.214}, [3]float64{0, 1, -0.2}, true, false}}},
	"legacyHarsh3":  {0.061, []light{{[3]float64{0.793, 0.793, 0.793}, [3]float64{0, -1, -0.2}, true, true}, {[3]float64{0.214, 0.214, 0.214}, [3]float64{0, 1, -0.2}, true, false}}},
	"legacyHarsh4":  {0.061, []light{{[3]float64{0.793, 0.793, 0.793}, [3]float64{1, -1, -0.2}, true, true}, {[3]float64{0.214, 0.214, 0.214}, [3]float64{0, 1, -0.2}, true, false}}},
	"legacyNormal1": {0.153, []light{{[3]float64{0.671, 0.671, 0.671}, [3]float64{0, 0, -0.2}, true, true}, {[3]float64{0.366, 0.366, 0.366}, [3]float64{0, 0, -0.2}, true, false}}},
	"legacyNormal2": {0.153, []light{{[3]float64{0.671, 0.671, 0.671}, [3]float64{-1, -1, -0.2}, true, true}, {[3]float64{0.366, 0.366, 0.366}, [3]float64{0, 1, -0.2}, true, false}}},
	"legacyNormal3": {0.153, []light{{[3]float64{0.671, 0.671, 0.671}, [3]float64{0, -1, -0.2}, true, true}, {[3]float64{0.366, 0.366, 0.366}, [3]float64{0, 1, -0.2}, true, false}}},
	"legacyNormal4": {0.153, []light{{[3]float64{0.671, 0.671, 0.671}, [3]float64{1, -1, -0.2}, true, true}, {[3]float64{0.366, 0.366, 0.366}, [3]float64{0, 1, -0.2}, true, false}}},
	"morning":       {0, []light{{[3]float64{0.669, 0.648, 0.596}, [3]float64{0.6574, -0.7316, -0.1806}, true, true}, {[3]float64{0.459, 0.454, 0.385}, [3]float64{-0.2781, -0.4509, -0.8482}, true, false}, {[3]float64{0.9, 0.86, 0.83}, [3]float64{0.672, -0.6185, -0.4073}, true, false}, {[3]float64{0.911, 0.846, 0.728}, [3]float64{-0.1825, 0.968, 0.1722}, true, true}}},
	"soft":          {0.3, []light{{[3]float64{0.8, 0.8, 0.8}, [3]float64{-0.6897, 0.2484, -0.6802}, true, true}}},
	"sunrise":       {0, []light{{[3]float64{0.667, 0.63, 0.527}, [3]float64{0.6574, -0.7316, -0.1806}, true, true}, {[3]float64{0.459, 0.459, 0.371}, [3]float64{-0.2781, -0.4509, -0.8482}, true, false}, {[3]float64{0.826, 0.712, 0.638}, [3]float64{0.672, -0.6185, -0.4073}, true, false}, {[3]float64{1.511, 1.319, 0.994}, [3]float64{-0.1825, 0.968, 0.1722}, true, false}}},
	"sunset":        {0, []light{{[3]float64{0.672, 0.169, 0.169}, [3]float64{0.6574, -0.7316, -0.1806}, true, true}, {[3]float64{0.459, 0.448, 0.327}, [3]float64{0.0922, -0.3551, -0.9303}, true, false}, {[3]float64{0.775, 0.612, 0.502}, [3]float64{0.672, -0.6185, -0.4073}, true, false}, {[3]float64{0.761, 0.69, 0.397}, [3]float64{-0.424, 0.8891, 0.1722}, true, false}}},
	"threePt":       {0, []light{{[3]float64{1.141, 1.141, 1.141}, [3]float64{-0.6515, -0.2693, -0.7093}, true, true}, {[3]float64{0.5, 0.5, 0.5}, [3]float64{0.8482, 0.2469, -0.4686}, true, true}, {[3]float64{1, 1, 1}, [3]float64{0.5634, -0.2812, 0.7769}, true, true}}},
	"twoPt":         {0.25, []light{{[3]float64{0.84, 0.84, 0.84}, [3]float64{0.5266, -0.4089, -0.7454}, true, true}, {[3]float64{0.3, 0.3, 0.3}, [3]float64{-0.8983, 0.2365, -0.3704}, true, true}}},
}

// material is how a preset material takes light: the share of a light's
// colour a face reflects (diffusion), the strength of its highlights and
// their Phong exponent, and whether a face darkens as it turns its edge to
// the viewer (darkEdge).
type material struct {
	diffusion, specularity, power float64
	darkEdge                      bool
}

// warmMatte is the default material (20.1.10.50 ST_PresetMaterialType
// warmMatte), as LibreOffice reads it (oox/source/drawingml/
// scene3dhelper.cxx), checked on PowerPoint's prints.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_isometricRightUp's front and left wall
//     under threePt take a white highlight of 0.065 and 0.177, its other
//     walls none; a front camera's flat rectangle in
//     oox/camera-rotation-revolution-nonwps takes 0.02: a Phong
//     highlight of strength 0.3 and exponent 8 gives each within 0.01.
var warmMatte = material{diffusion: 1, specularity: 0.3, power: 8}

// materials holds the preset materials of 20.1.10.50 ST_PresetMaterialType
// that PowerPoint lights otherwise than warmMatte, as its prints show them.
// ECMA-376 names the materials and gives no figures. matte has no
// highlight; plastic and metal take LibreOffice's highlights (strength 0.6
// and 1, exponent 12); softEdge a highlight of 1.3 at exponent 35; dkEdge
// LibreOffice's highlight (1, 35) and darkens a face by n(2 - n), n the
// cosine between its normal and the view, so a front seen square on keeps
// its colour; legacyMetal reflects 0.68 of the light and no highlight.
// The others (flat, clear, powder, softmetal and the legacy ones) are lit
// as warmMatte: flat's walls are not measured to a rule (its left wall
// prints near its own colour where warmMatte lights it 0.59). The top
// walls of metal and softEdge take a grey that no light of the rig
// reaches, which is not drawn.
//
// # Corpus evidence
//
//   - probe, pptx: eight 5B9BD5 rectangles extruded 30 points under
//     isometricOffAxis1Right and threePt print front, top and left walls
//     matte 5EA1DD 42729D 345A7C, plastic 61A4E0 42729D 8CB2D4, softEdge
//     5EA1DD and 7E9EBB, dkEdge 5C9DD9 223C52 556F85, legacyMetal 41709A
//     2C4C68 2D4C6C, metal 65A5E1 6E91B3 FDFFFF; each table entry gives
//     its front within 4 levels a channel and its walls within 7, but
//     metal's left wall (C9EFFF, 52 levels in red), legacyMetal's (up to
//     24) and the grey top walls of metal and softEdge (up to 44).
//   - libreoffice/pptx: sd/bnc862510_5's dkEdge box and sd-data/n819614's
//     dkEdge nodes print their fronts, seen square on, in their fill
//     colour.
var materials = map[string]material{
	"matte":       {diffusion: 1},
	"plastic":     {diffusion: 1, specularity: 0.6, power: 12},
	"metal":       {diffusion: 1, specularity: 1, power: 12},
	"softEdge":    {diffusion: 1, specularity: 1.3, power: 35},
	"dkEdge":      {diffusion: 1, specularity: 1, power: 35, darkEdge: true},
	"legacyMetal": {diffusion: 0.68},
}

// rigDirs turns a rig about the viewer's axis by its direction
// (20.1.10.48 ST_LightRigDirection), in degrees clockwise on the page.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_lightRig_dir_rotation's harsh rig of
//     direction r lights the frame's top wall as Scene3d_lightRig_default
//     lights its left wall, turned a quarter clockwise.
var rigDirs = map[string]float64{"t": 0, "tr": 45, "r": 90, "br": 135, "b": 180, "bl": 225, "l": 270, "tl": 315}

// lighting is a rig turned into the shape's space with what a face's
// colour is lit by: the direction each light comes from, the direction
// the viewer looks from, the material.
type lighting struct {
	r        rig
	toLight  [][3]float64
	toViewer [3]float64
	mat      material
	// space turns a normal of the shape into the space the lights are in.
	space mat3
}

// lighting returns how s lights its shape seen through p. A modern
// camera moves about a shape and its lights alike, which then light the
// shape's faces as they face in its own space; a legacy camera turns the
// shape by its latitude and longitude under lights fixed to the viewer,
// and its revolution and the shape's own turn carry the lights with the
// shape.
//
// # Corpus evidence
//
//   - probe, pptx: six rectangles under legacyObliqueBottomRight turned
//     by (latitude, longitude, revolution) (0,0,20), (0,0,90), (0,20,0),
//     (20,0,0), (0,10,20) and (340,0,0) print every visible front and
//     wall within 2 levels a channel with the revolution's lights turned
//     along; with the lights fixed to the viewer (0,0,90) is 26 to 132
//     levels off.
//   - probe, pptx: rectangles under legacyPerspectiveTopRight turned 30
//     and 90 degrees in their plane light the walls they turned to, as
//     the unturned one lights its top and right walls.
//   - libreoffice/pptx: oox/Scene3d_lightRig_modernCamera and
//     Scene3d_lightRig_legacyCamera turn the same arrow alike under twoPt;
//     the modern camera prints its front 0.98 of its colour, the legacy one
//     0.37, as the arrow's front faces each rig.
//   - libreoffice/pptx: oox/Scene3d_lightRig_rot_rotation's rig turned by
//     latitude 315 and longitude 330 lights the frame's three visible
//     faces to within 2 levels when the rig turns by its latitude about x,
//     then its longitude about y.
func (s *Scene) lighting(p *projector) lighting {
	r, ok := rigs[s.Rig]
	if !ok {
		r = rigs["threePt"]
	}
	turn := rotZ(rigDirs[s.RigDir])
	if s.HasRigRot {
		turn = rotY(s.RigLon).mul(rotX(s.RigLat)).mul(rotZ(s.RigRev))
	}
	mat, ok := materials[s.Material]
	if !ok {
		mat = warmMatte
	}
	l := lighting{r: r, mat: mat, space: mat3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}}
	for _, li := range r.lights {
		// Office's rig space names the axes the other way round: a light
		// travelling along (x, y, z) there travels along (-y, -x, z) in the
		// shape's space.
		d := turn.apply([3]float64{-li.dir[1], -li.dir[0], li.dir[2]})
		l.toLight = append(l.toLight, unit3([3]float64{-d[0], -d[1], -d[2]}))
	}
	// The viewer looks along the direction that projects to a point: the
	// z axis of the view, slanted against an oblique camera's slant.
	look := unit3([3]float64{-p.v.k[0], -p.v.k[1], 1})
	if p.v.dist > 0 {
		// A perspective camera looks from its viewpoint, toward the centre.
		look = unit3([3]float64{p.v.eye[0], p.v.eye[1], p.v.dist})
	}
	if p.v.legacy {
		// The lights of a legacy camera turn with the shape in its plane:
		// its revolution and its own turn move the shape and its lights
		// alike, its latitude and longitude turn it under them.
		// The view's slant stays on the page.
		rev := cameras[s.Camera].rev
		if s.HasRot {
			rev = s.Rev
		}
		carry := rotZ(rev - p.turn)
		l.space = carry.mul(p.v.m)
		l.toViewer = carry.apply(look)
		return l
	}
	l.toViewer = transposed(p.v.m).apply(look)
	return l
}

// shade returns the colour c of a face whose outward normal in the
// shape's space is n, as l lights it: each channel times the ambient
// light and each light on the face (Lambert), plus each light's white
// highlight toward the viewer (Phong), within [0, 1].
func (l *lighting) shade(c typeset.Color, n [3]float64) typeset.Color {
	n = unit3(l.space.apply(n))
	var diff, spec [3]float64
	for ch := range 3 {
		diff[ch] = l.r.ambient
	}
	for i, li := range l.r.lights {
		to := l.toLight[i]
		d := dot(n, to)
		if d <= 0 {
			continue
		}
		if li.diffuse {
			for ch := range 3 {
				diff[ch] += float64(li.rgb[ch] * d)
			}
		}
		if li.specular && l.mat.specularity > 0 {
			refl := [3]float64{float64(2*d*n[0]) - to[0], float64(2*d*n[1]) - to[1], float64(2*d*n[2]) - to[2]}
			if rv := dot(refl, l.toViewer); rv > 0 {
				h := float64(l.mat.specularity * detmath.Pow(rv, l.mat.power))
				for ch := range 3 {
					spec[ch] += float64(li.rgb[ch] * h)
				}
			}
		}
	}
	k := l.mat.diffusion
	if l.mat.darkEdge {
		nv := max(0, dot(n, l.toViewer))
		k = float64(k * nv * (2 - nv))
	}
	ch := [3]float64{c.R, c.G, c.B}
	for i := range 3 {
		ch[i] = min(1, max(0, float64(float64(k*diff[i])*ch[i])+spec[i]))
	}
	return typeset.Color{R: ch[0], G: ch[1], B: ch[2], A: c.A}
}

// Shade returns the colour c of the front of a shape fitted to box,
// turned by rot degrees and mirrored by flipH and flipV, as s lights it:
// the colour its fill, line and picture show. c itself for a scene whose
// camera 20.1.10.47 does not list.
func (s *Scene) Shade(c typeset.Color, box typeset.Rect, rot float64, flipH, flipV bool) typeset.Color {
	if !s.Drawn() {
		return c
	}
	p := s.projector(box, rot, flipH, flipV)
	l := s.lighting(&p)
	return l.shade(c, [3]float64{0, 0, 1})
}

// dot returns the dot product of a and b.
func dot(a, b [3]float64) float64 {
	return float64(a[0]*b[0]) + float64(a[1]*b[1]) + float64(a[2]*b[2])
}

// unit3 returns v scaled to length 1, v itself when it has no length.
func unit3(v [3]float64) [3]float64 {
	l := detmath.Hypot(detmath.Hypot(v[0], v[1]), v[2])
	if l == 0 {
		return v
	}
	return [3]float64{v[0] / l, v[1] / l, v[2] / l}
}

// transposed returns the transpose of m, which undoes a rotation.
func transposed(m mat3) mat3 {
	return mat3{{m[0][0], m[1][0], m[2][0]}, {m[0][1], m[1][1], m[2][1]}, {m[0][2], m[1][2], m[2][2]}}
}
