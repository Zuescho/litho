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
// Only parallel cameras are modelled: [Scene.Parallel] says whether the
// camera is one. Bevels and contours are not drawn; every material but
// the wireframe is lit as warmMatte.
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
	// Material names the surface material (sp3d prstMaterial, 20.1.10.50
	// ST_PresetMaterialType), "" for warmMatte.
	Material string
}

// camera is a preset camera: the rotation it turns a shape by, in
// degrees, and for an oblique camera the share of the depth a point is
// slanted by and the direction of the slant, counter-clockwise from the
// right with y up.
type camera struct {
	lat, lon, rev   float64
	skew, skewAngle float64
	legacy          bool
	perspective     bool
}

// cameras holds the preset cameras of 20.1.10.47 ST_PresetCameraType.
// ECMA-376 names the presets but gives no angles: they are the angles
// LibreOffice's import of scene3d reads them as
// (oox/source/drawingml/scene3dhelper.cxx), checked on PowerPoint's
// prints of the four presets below. Oblique cameras slant a point
// by a share of its depth; legacy cameras turn the shape in its plane
// before the camera turns it, the others after the projection.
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

	"legacyPerspectiveBottom":      {legacy: true, perspective: true},
	"legacyPerspectiveBottomLeft":  {legacy: true, perspective: true},
	"legacyPerspectiveBottomRight": {legacy: true, perspective: true},
	"legacyPerspectiveFront":       {legacy: true, perspective: true},
	"legacyPerspectiveLeft":        {legacy: true, perspective: true},
	"legacyPerspectiveRight":       {legacy: true, perspective: true},
	"legacyPerspectiveTop":         {legacy: true, perspective: true},
	"legacyPerspectiveTopLeft":     {legacy: true, perspective: true},
	"legacyPerspectiveTopRight":    {legacy: true, perspective: true},

	"obliqueBottom":      {skew: 0.3, skewAngle: 90},
	"obliqueBottomLeft":  {skew: 0.3, skewAngle: 45},
	"obliqueBottomRight": {skew: 0.3, skewAngle: 135},
	"obliqueLeft":        {skew: 0.3, skewAngle: 0},
	"obliqueRight":       {skew: 0.3, skewAngle: 180},
	"obliqueTop":         {skew: 0.3, skewAngle: -90},
	"obliqueTopLeft":     {skew: 0.3, skewAngle: -45},
	"obliqueTopRight":    {skew: 0.3, skewAngle: -135},

	"orthographicFront": {},

	"perspectiveAbove":                    {perspective: true},
	"perspectiveAboveLeftFacing":          {perspective: true},
	"perspectiveAboveRightFacing":         {perspective: true},
	"perspectiveBelow":                    {perspective: true},
	"perspectiveContrastingLeftFacing":    {perspective: true},
	"perspectiveContrastingRightFacing":   {perspective: true},
	"perspectiveFront":                    {perspective: true},
	"perspectiveHeroicExtremeLeftFacing":  {perspective: true},
	"perspectiveHeroicExtremeRightFacing": {perspective: true},
	"perspectiveHeroicLeftFacing":         {perspective: true},
	"perspectiveHeroicRightFacing":        {perspective: true},
	"perspectiveLeft":                     {perspective: true},
	"perspectiveRelaxed":                  {perspective: true},
	"perspectiveRelaxedModerately":        {perspective: true},
	"perspectiveRight":                    {perspective: true},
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
	return ok && !c.perspective
}

// Flat reports whether s draws its shape as it is: a front camera that
// does not tilt the shape, with no depth. Its camera may still turn the
// shape in its plane, and its light rig light it.
func (s *Scene) Flat() bool {
	if !s.Parallel() || numeric.Positive(s.Depth) {
		return false
	}
	v := s.view()
	return v.m[2][2] == 1 && v.k == [2]float64{}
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
	v := view{m: rotZ(-rev).mul(rotX(-lat)).mul(rotY(-lon)), legacy: c.legacy}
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
}

// projector returns the projector of s for a shape fitted to box, turned
// clockwise by rot degrees and mirrored by flipH and flipV (20.1.7.6
// xfrm), which PowerPoint applies before the camera's turns.
func (s *Scene) projector(box typeset.Rect, rot float64, flipH, flipV bool) projector {
	p := projector{cx: box.X + float64(box.Width/2), cy: box.Y + float64(box.Height/2), v: s.view()}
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
// the page, and its depth toward the viewer.
func (p *projector) place(x, y, z float64) (px, py, depth float64) {
	w := p.v.m.apply([3]float64{x, y, z})
	u, v := w[0]+float64(p.v.k[0]*w[2]), w[1]+float64(p.v.k[1]*w[2])
	return p.cx + float64(p.post[0][0]*u) + float64(p.post[0][1]*v), p.cy + float64(p.post[1][0]*u) + float64(p.post[1][1]*v), w[2]
}

// Map returns the affine map that draws the plane of a shape fitted to
// box, turned clockwise by rot degrees and mirrored by flipH and flipV,
// as s's parallel camera shows it on the page: what the shape's fill,
// line, picture and text are drawn under, in the box's coordinates. The
// identity for a scene that is not parallel.
func (s *Scene) Map(box typeset.Rect, rot float64, flipH, flipV bool) typeset.Matrix {
	if !s.Parallel() {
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
