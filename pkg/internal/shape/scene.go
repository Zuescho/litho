package shape

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Scene is the 3-D scene of a DrawingML shape (ECMA-376 Part 1, 20.1.4.1.26
// scene3d, 20.1.5.12 sp3d): a camera that turns and projects the shape, a
// light rig that lights it, and the depth it is extruded by. A shape lies
// in the plane z = Z of its scene, x to the right, y down and z toward the
// viewer, its centre at the origin; its extrusion runs from that plane
// Depth points back.
//
// A parallel camera maps the shape's plane by an affine map
// ([Scene.Map]); a perspective camera projects it from a viewpoint
// ([Scene.Project]). A top bevel is drawn as lit bands inside the
// outline ([Scene.Bevel]); a bottom bevel and contours are not drawn;
// the preset materials take the light PowerPoint gives them ([materials]).
type Scene struct {
	// Camera names the preset camera (20.1.5.5 camera prst, 20.1.10.47
	// ST_PresetCameraType).
	Camera string
	// Lat, Lon and Rev are the camera's rotation about the x, y and z
	// axes in degrees (20.1.5.11 rot), read when HasRot is set: they
	// replace the preset's.
	Lat, Lon, Rev float64
	HasRot        bool
	// Rig names the light rig (20.1.5.9 lightRig rig, 20.1.10.49
	// ST_LightRigType), "" for threePt; RigDir its direction (dir,
	// 20.1.10.48 ST_LightRigDirection), "" for t.
	Rig, RigDir string
	// RigLat, RigLon and RigRev turn the rig in degrees (the lightRig's
	// rot), read when HasRigRot is set, in place of RigDir.
	RigLat, RigLon, RigRev float64
	HasRigRot              bool
	// Depth is the extrusion's depth in points (sp3d extrusionH), 0 for a
	// flat shape; Z is the shape's distance toward the viewer (sp3d z).
	Depth, Z float64
	// FOV is the camera's field of view in degrees (20.1.5.5 camera fov),
	// read when HasFOV is set: it moves a perspective camera's viewpoint.
	FOV    float64
	HasFOV bool
	// Material names the surface material (sp3d prstMaterial, 20.1.10.50
	// ST_PresetMaterialType), "" for warmMatte.
	Material string
	// Top is the bevel of the shape's top face (20.1.5.2 bevelT), nil for
	// none. Its edge lies [Bevel.Depth] behind the face, and the walls of
	// the extrusion run back from there.
	Top *Bevel
	// Side is the colour of the extrusion's walls (sp3d extrusionClr, or
	// what stands for it), which the reader resolves.
	Side typeset.Color
}

// camera is a preset camera: the rotation it turns a shape by, in
// degrees, and for an oblique camera the share of the depth a point is
// slanted by and the direction of the slant, counter-clockwise from the
// right with y up.
type camera struct {
	lat, lon, rev   float64
	skew, skewAngle float64
	legacy          bool
	// dist is a perspective camera's distance from the shape's plane to
	// its viewpoint in points, 0 for a parallel camera. origin places the
	// viewpoint's foot in the shape's box, a share of its width and height
	// from its centre, and eye shifts it from there in points.
	dist        float64
	origin, eye [2]float64
}

// The viewpoints of the perspective cameras, in points: LibreOffice's
// table gives them in hundredths of a millimetre, 38451 for the modern
// presets, 18981 for the two heroic extreme ones, and 25000 for the legacy
// presets, whose viewpoint it shifts 3472 from a corner or an edge.
const (
	eyeDistance       = 38451 * 72.0 / 2540
	heroicEyeDistance = 18981 * 72.0 / 2540
	legacyEyeDistance = 25000 * 72.0 / 2540
	legacyEyeShift    = 3472 * 72.0 / 2540
	// fovEyeScale is the distance in points of the viewpoint of a camera
	// whose field of view is a right angle; a field of view f puts it at
	// fovEyeScale / tan(f / 2), LibreOffice's 15976 hundredths of a
	// millimetre.
	fovEyeScale = 15976 * 72.0 / 2540
)

// cameras holds the preset cameras of 20.1.10.47 ST_PresetCameraType.
// ECMA-376 names the presets but gives no angles: they are the angles
// LibreOffice's import of scene3d reads them as
// (oox/source/drawingml/scene3dhelper.cxx), checked on PowerPoint's
// prints of the presets below. Oblique cameras slant a point by a share
// of its depth; perspective cameras project it from their viewpoint,
// which LibreOffice's table places in hundredths of a millimetre, a
// distance that does not grow with the shape; legacy cameras turn the
// shape in its plane before the camera turns it, the others after the
// projection.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_lightRig_default's frame under
//     isometricOffAxis1Right fills PowerPoint's bitmap of it to 0.5 pt
//     at latitude 18 and longitude 334 degrees.
//   - libreoffice/pptx: oox/Scene3d_isometricRightUp's home plate under
//     isometricRightUp covers 99 % of PowerPoint's at 35 and 315 degrees.
//   - libreoffice/pptx: oox/Scene3d_obliqueTopRight's projected axes fit a
//     slant of 30 % of the depth toward the top right, its shape's own
//     turn applied after the projection, within 0.01.
//   - libreoffice/pptx: oox/Scene3d_legacyObliqueBottomRight covers 98.7 %
//     of PowerPoint's at a slant of half the depth toward the bottom
//     right.
//   - libreoffice/pptx: oox/Scene3d_perspectiveContrastingLeft's snipped
//     rectangle of 113 by 227 points extruded 144 points covers 99.7 % of
//     PowerPoint's from a viewpoint 1090 points away, and
//     oox/Scene3d_shape_rotation's L of 227 by 113 points extruded 72
//     points 99.3 %, its own turn applied after the projection (94.4 %
//     before it).
//   - libreoffice/pptx: oox/Scene3d_cropped_image's arrow under a field of
//     view of 120 degrees covers 98.2 % of PowerPoint's from a viewpoint
//     260 points away, as 15976 / tan(60 degrees) hundredths of a
//     millimetre put it.
//   - libreoffice/pptx: oox/Scene3d_legacyPerspectiveTopRight's plaque
//     prints its front unscaled and the back of its 288-point extrusion's
//     top right corner at (376.9, 88.5), where a viewpoint 708.7 points
//     away, shifted 98.4 points right and up from the corner, puts it.
var cameras = map[string]camera{
	"isometricBottomDown":     {lat: 35.4, lon: 314.7, rev: 299.8},
	"isometricBottomUp":       {lat: 35.4, lon: 45.3, rev: 60.2},
	"isometricLeftDown":       {lat: 35, lon: 45},
	"isometricLeftUp":         {lat: 325, lon: 45},
	"isometricOffAxis1Left":   {lat: 18, lon: 64},
	"isometricOffAxis1Right":  {lat: 18, lon: 334},
	"isometricOffAxis1Top":    {lat: 301.3, lon: 306.5, rev: 57.6},
	"isometricOffAxis2Left":   {lat: 18, lon: 26},
	"isometricOffAxis2Right":  {lat: 18, lon: 296},
	"isometricOffAxis2Top":    {lat: 301.3, lon: 53.5, rev: 302.4},
	"isometricOffAxis3Bottom": {lat: 58.7, lon: 306.5, rev: 302.4},
	"isometricOffAxis3Left":   {lat: 342, lon: 64},
	"isometricOffAxis3Right":  {lat: 342, lon: 334},
	"isometricOffAxis4Bottom": {lat: 58.7, lon: 53.5, rev: 57.6},
	"isometricOffAxis4Left":   {lat: 342, lon: 26},
	"isometricOffAxis4Right":  {lat: 342, lon: 296},
	"isometricRightDown":      {lat: 325, lon: 315},
	"isometricRightUp":        {lat: 35, lon: 315},
	"isometricTopDown":        {lat: 324.6, lon: 45.3, rev: 299.8},
	"isometricTopUp":          {lat: 324.6, lon: 314.7, rev: 60.2},

	"legacyObliqueBottom":      {skew: 0.5, skewAngle: 90, legacy: true},
	"legacyObliqueBottomLeft":  {skew: 0.5, skewAngle: 45, legacy: true},
	"legacyObliqueBottomRight": {skew: 0.5, skewAngle: 135, legacy: true},
	"legacyObliqueFront":       {legacy: true},
	"legacyObliqueLeft":        {skew: 0.5, skewAngle: 0, legacy: true},
	"legacyObliqueRight":       {skew: 0.5, skewAngle: 180, legacy: true},
	"legacyObliqueTop":         {skew: 0.5, skewAngle: -90, legacy: true},
	"legacyObliqueTopLeft":     {skew: 0.5, skewAngle: -45, legacy: true},
	"legacyObliqueTopRight":    {skew: 0.5, skewAngle: -135, legacy: true},

	"legacyPerspectiveBottom":      {legacy: true, dist: legacyEyeDistance, origin: [2]float64{0, 0.5}, eye: [2]float64{0, legacyEyeShift}},
	"legacyPerspectiveBottomLeft":  {legacy: true, dist: legacyEyeDistance, origin: [2]float64{-0.5, 0.5}, eye: [2]float64{-legacyEyeShift, legacyEyeShift}},
	"legacyPerspectiveBottomRight": {legacy: true, dist: legacyEyeDistance, origin: [2]float64{0.5, 0.5}, eye: [2]float64{legacyEyeShift, legacyEyeShift}},
	"legacyPerspectiveFront":       {legacy: true, dist: legacyEyeDistance},
	"legacyPerspectiveLeft":        {legacy: true, dist: legacyEyeDistance, origin: [2]float64{-0.5, 0}, eye: [2]float64{-legacyEyeShift, 0}},
	"legacyPerspectiveRight":       {legacy: true, dist: legacyEyeDistance, origin: [2]float64{0.5, 0}, eye: [2]float64{legacyEyeShift, 0}},
	"legacyPerspectiveTop":         {legacy: true, dist: legacyEyeDistance, origin: [2]float64{0, -0.5}, eye: [2]float64{0, -legacyEyeShift}},
	"legacyPerspectiveTopLeft":     {legacy: true, dist: legacyEyeDistance, origin: [2]float64{-0.5, -0.5}, eye: [2]float64{-legacyEyeShift, -legacyEyeShift}},
	"legacyPerspectiveTopRight":    {legacy: true, dist: legacyEyeDistance, origin: [2]float64{0.5, -0.5}, eye: [2]float64{legacyEyeShift, -legacyEyeShift}},

	"obliqueBottom":      {skew: 0.3, skewAngle: 90},
	"obliqueBottomLeft":  {skew: 0.3, skewAngle: 45},
	"obliqueBottomRight": {skew: 0.3, skewAngle: 135},
	"obliqueLeft":        {skew: 0.3, skewAngle: 0},
	"obliqueRight":       {skew: 0.3, skewAngle: 180},
	"obliqueTop":         {skew: 0.3, skewAngle: -90},
	"obliqueTopLeft":     {skew: 0.3, skewAngle: -45},
	"obliqueTopRight":    {skew: 0.3, skewAngle: -135},

	"orthographicFront": {},

	"perspectiveAbove":                    {lat: 340, dist: eyeDistance},
	"perspectiveAboveLeftFacing":          {lat: 39.3, lon: 14.3, rev: 341.1, dist: eyeDistance},
	"perspectiveAboveRightFacing":         {lat: 39.3, lon: 345.7, rev: 18.9, dist: eyeDistance},
	"perspectiveBelow":                    {lat: 20, dist: eyeDistance},
	"perspectiveContrastingLeftFacing":    {lat: 10.4, lon: 43.9, rev: 356.4, dist: eyeDistance},
	"perspectiveContrastingRightFacing":   {lat: 10.4, lon: 316.1, rev: 3.6, dist: eyeDistance},
	"perspectiveFront":                    {dist: eyeDistance},
	"perspectiveHeroicExtremeLeftFacing":  {lat: 8.1, lon: 34.5, rev: 357.1, dist: heroicEyeDistance},
	"perspectiveHeroicExtremeRightFacing": {lat: 8.1, lon: 325.5, rev: 2.9, dist: heroicEyeDistance},
	"perspectiveHeroicLeftFacing":         {lat: 349, lon: 14.3, rev: 2.6, dist: eyeDistance},
	"perspectiveHeroicRightFacing":        {lat: 349, lon: 345.7, rev: 357.4, dist: eyeDistance},
	"perspectiveLeft":                     {lon: 20, dist: eyeDistance},
	"perspectiveRelaxed":                  {lat: 309.6, dist: eyeDistance},
	"perspectiveRelaxedModerately":        {lat: 324.8, dist: eyeDistance},
	"perspectiveRight":                    {lon: 340, dist: eyeDistance},
}

// Parallel reports whether s's camera is a parallel one, which maps the
// shape's plane onto the page by an affine map: an isometric, oblique or
// orthographic preset. A perspective camera and a name 20.1.10.47 does
// not list are not.
func (s *Scene) Parallel() bool {
	if s == nil {
		return false
	}
	c, ok := cameras[s.Camera]
	return ok && c.dist == 0
}

// Perspective reports whether s's camera is a perspective one, which
// projects the shape from a viewpoint ([Scene.Project]).
func (s *Scene) Perspective() bool {
	if s == nil {
		return false
	}
	c, ok := cameras[s.Camera]
	return ok && c.dist > 0
}

// Drawn reports whether s's camera is one 20.1.10.47 lists, parallel or
// perspective: the scene draws the shape through it.
func (s *Scene) Drawn() bool {
	return s.Parallel() || s.Perspective()
}

// mat3 is a 3-by-3 matrix, rows first.
type mat3 [3][3]float64

// mul returns a times b, each product rounded on its own so that every
// architecture computes the same matrix.
func (a mat3) mul(b mat3) mat3 {
	var out mat3
	for i := range 3 {
		for j := range 3 {
			out[i][j] = float64(a[i][0]*b[0][j]) + float64(a[i][1]*b[1][j]) + float64(a[i][2]*b[2][j])
		}
	}
	return out
}

// apply returns m times v.
func (a mat3) apply(v [3]float64) [3]float64 {
	var out [3]float64
	for i := range 3 {
		out[i] = float64(a[i][0]*v[0]) + float64(a[i][1]*v[1]) + float64(a[i][2]*v[2])
	}
	return out
}

// rotX, rotY and rotZ return the right-handed turns by deg degrees about
// the x, y and z axes.
func rotX(deg float64) mat3 {
	s, c := detmath.SincosDegrees(deg)
	return mat3{{1, 0, 0}, {0, c, -s}, {0, s, c}}
}

func rotY(deg float64) mat3 {
	s, c := detmath.SincosDegrees(deg)
	return mat3{{c, 0, s}, {0, 1, 0}, {-s, 0, c}}
}

func rotZ(deg float64) mat3 {
	s, c := detmath.SincosDegrees(deg)
	return mat3{{c, -s, 0}, {s, c, 0}, {0, 0, 1}}
}

// view is how a parallel camera sees a shape: m turns a point of the
// shape's space into the viewer's, x right, y down and z toward the
// viewer; k slants a point by its depth, (x + k0 z, y + k1 z) on the page;
// legacy turns the shape in its plane before the camera.
type view struct {
	m      mat3
	k      [2]float64
	legacy bool
	// dist is a perspective camera's distance from the plane z = 0 to its
	// viewpoint, 0 for a parallel camera; eye is the viewpoint's foot in
	// the viewer's space, from the shape's centre.
	dist float64
	eye  [2]float64
}

// view returns the view of s's camera. PowerPoint turns a shape by its
// longitude about the y axis, then its latitude about the x axis, then
// its revolution about the z axis, each the other way from a right-handed
// turn on the page (y down): a revolution of 90 degrees turns the shape a
// quarter anticlockwise.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_pureImage's picture turned by latitude
//     40, longitude 315 and revolution 270 covers 98.7 % of PowerPoint's;
//     the other orders and senses of the turns cover at most 93.5 %.
//   - libreoffice/pptx: oox/camera-rotation-revolution-nonwps's text box
//     of revolution 90 prints turned a quarter anticlockwise.
func (s *Scene) view() view {
	c := cameras[s.Camera]
	lat, lon, rev := c.lat, c.lon, c.rev
	if s.HasRot {
		lat, lon, rev = s.Lat, s.Lon, s.Rev
	}
	v := view{m: rotZ(-rev).mul(rotX(-lat)).mul(rotY(-lon)), legacy: c.legacy, dist: c.dist}
	if c.dist > 0 && s.HasFOV && numeric.Finite(s.FOV) {
		// LibreOffice keeps the field of view within [0.5, 179.5] degrees.
		sn, cs := detmath.SincosDegrees(min(179.5, max(0.5, s.FOV)) / 2)
		v.dist = fovEyeScale * cs / sn
	}
	if c.skew != 0 {
		sn, cs := detmath.SincosDegrees(c.skewAngle)
		v.k = [2]float64{float64(c.skew * cs), float64(-c.skew * sn)}
	}
	return v
}

// projector places points of a shape fitted to a box on the page: x and y
// in the box's coordinates, z in the shape's scene.
type projector struct {
	cx, cy float64
	// pre mirrors the shape, then turns it in its plane under a legacy
	// camera; post turns the projection under the others.
	pre, post [2][2]float64
	v         view
	// turn is the shape's own turn in its plane, clockwise in degrees.
	turn float64
}

// projector returns the projector of s for a shape fitted to box, turned
// clockwise by rot degrees and mirrored by flipH and flipV (20.1.7.6
// xfrm), which PowerPoint applies before the camera's turns.
func (s *Scene) projector(box typeset.Rect, rot float64, flipH, flipV bool) projector {
	p := projector{cx: box.X + float64(box.Width/2), cy: box.Y + float64(box.Height/2), v: s.view()}
	if c := cameras[s.Camera]; c.dist > 0 {
		p.v.eye = [2]float64{float64(c.origin[0]*box.Width) + c.eye[0], float64(c.origin[1]*box.Height) + c.eye[1]}
	}
	fx, fy := 1.0, 1.0
	if flipH {
		fx = -1
	}
	if flipV {
		fy = -1
	}
	if math.IsNaN(rot) || math.IsInf(rot, 0) {
		rot = 0
	}
	sn, cs := detmath.SincosDegrees(rot)
	turn := [2][2]float64{{cs, -sn}, {sn, cs}}
	flip := [2][2]float64{{fx, 0}, {0, fy}}
	p.pre, p.post = flip, turn
	p.turn = rot
	if p.v.legacy {
		p.pre = [2][2]float64{{float64(cs * fx), float64(-sn * fy)}, {float64(sn * fx), float64(cs * fy)}}
		p.post = [2][2]float64{{1, 0}, {0, 1}}
	}
	return p
}

// local returns the point (x, y) of the box in the shape's space,
// mirrored and, under a legacy camera, turned.
func (p *projector) local(x, y float64) (float64, float64) {
	x, y = x-p.cx, y-p.cy
	return float64(p.pre[0][0]*x) + float64(p.pre[0][1]*y), float64(p.pre[1][0]*x) + float64(p.pre[1][1]*y)
}

// place returns where the point (x, y, z) of the shape's space lands on
// the page, and its depth toward the viewer. A perspective camera draws
// the point where the line from its viewpoint through it meets the plane
// z = 0; a point nearer the viewpoint than [minEyeShare] of its distance
// is drawn as if it lay there.
func (p *projector) place(x, y, z float64) (px, py, depth float64) {
	w := p.v.m.apply([3]float64{x, y, z})
	u, v := w[0]+float64(p.v.k[0]*w[2]), w[1]+float64(p.v.k[1]*w[2])
	if d := p.v.dist; d > 0 {
		f := d / max(d-w[2], float64(d*minEyeShare))
		u, v = p.v.eye[0]+float64((u-p.v.eye[0])*f), p.v.eye[1]+float64((v-p.v.eye[1])*f)
	}
	return p.cx + float64(p.post[0][0]*u) + float64(p.post[0][1]*v), p.cy + float64(p.post[1][0]*u) + float64(p.post[1][1]*v), w[2]
}

// eyeInShape returns a perspective camera's viewpoint in the shape's
// space, false for a parallel camera.
func (p *projector) eyeInShape() ([3]float64, bool) {
	if p.v.dist <= 0 {
		return [3]float64{}, false
	}
	return transposed(p.v.m).apply([3]float64{p.v.eye[0], p.v.eye[1], p.v.dist}), true
}

// minEyeShare is the share of a perspective camera's distance a point of
// a shape keeps from its viewpoint: nearer, it is drawn at that distance,
// so no point is drawn more than 16 times its size or behind the
// viewpoint. [Scene.Project] refuses a shape whose box comes nearer.
const minEyeShare = 1.0 / 16

// Map returns the affine map that draws the plane of a shape fitted to
// box, turned clockwise by rot degrees and mirrored by flipH and flipV,
// as s's parallel camera shows it on the page: what the shape's fill,
// line, picture and text are drawn under, in the box's coordinates. Under
// a perspective camera it is the affine map that agrees with the
// projection at the box's centre, which places what follows the shape
// (its links, its shadow) and the text [Scene.Project] keeps invisible.
// The identity for a scene that is neither.
func (s *Scene) Map(box typeset.Rect, rot float64, flipH, flipV bool) typeset.Matrix {
	if !s.Drawn() {
		return typeset.Identity
	}
	p := s.projector(box, rot, flipH, flipV)
	at := func(x, y float64) (float64, float64) {
		lx, ly := p.local(x, y)
		px, py, _ := p.place(lx, ly, s.Z)
		return px, py
	}
	ox, oy := at(p.cx, p.cy)
	ax, ay := at(p.cx+1, p.cy)
	bx, by := at(p.cx, p.cy+1)
	m := typeset.Matrix{A: ax - ox, B: ay - oy, C: bx - ox, D: by - oy}
	m.E = ox - float64(m.A*p.cx) - float64(m.C*p.cy)
	m.F = oy - float64(m.B*p.cx) - float64(m.D*p.cy)
	return m
}
