package chart

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// View3D is how a three-dimensional plot is seen (ECMA-376 Part 1,
// 21.2.2.228 view3D). With right-angled axes, or under LibreOffice's
// rules, the renderer draws an oblique parallel projection: the front plane
// of the plot keeps its right angles and its scale, and the depth axis runs
// up and to the side. Under [OfficeRules] without right-angled axes it
// turns the plot's box by RotY, tilts it by RotX and draws it in
// perspective, as Office does.
type View3D struct {
	// RotX tilts the plot towards the viewer, in degrees from -90 to 90:
	// a positive angle looks from above (21.2.2.157 rotX).
	RotX float64
	// RotY turns the plot about its vertical axis, in degrees from 0 to
	// 360: a positive sine looks from the right (21.2.2.158 rotY). A pie
	// turns its first slice clockwise by it.
	RotY float64
	// Depth is the depth of a bar, or of a pie's slab, as a percentage of
	// its width, 20 to 2000, 100 by default (21.2.2.41 depthPercent).
	// Office's pie does not read it (pieSlab).
	Depth float64
	// Perspective is twice the camera's field of view in degrees, 0 to
	// 240 (21.2.2.136 perspective, as [MS-OI29500] reads it). Under
	// [OfficeRules] a pie is seen through the turned view's camera
	// (pie3D.fit); otherwise it is drawn a little flatter with it.
	Perspective float64
	// Height is the height of the plot's box as a percentage of its width,
	// 5 to 500 (21.2.2.83 hPercent): under [OfficeRules] the turned box's,
	// and the right-angled box's, whose value axis takes that share of the
	// category axis's length. 0 scales the box to the plot area, as Office
	// does when the file leaves it out. Office's pie takes its thickness
	// from it, 100 when it is 0 (pieSlab). LibreOffice's rules do not read
	// it.
	Height float64
	// RightAngle draws the axes at right angles, without perspective
	// (21.2.2.155 rAngAx).
	RightAngle bool
}

// BarShape is the solid a three-dimensional bar is drawn as (ECMA-376 Part
// 1, 21.2.3.37 ST_Shape).
type BarShape uint8

// The bar shapes.
const (
	ShapeBox BarShape = iota
	ShapeCylinder
	// ShapeCone and ShapePyramid narrow to a point at the bar's end;
	// ShapeConeToMax and ShapePyramidToMax narrow to a point at the value
	// axis's maximum, so a bar ends in a flat top.
	ShapeCone
	ShapeConeToMax
	ShapePyramid
	ShapePyramidToMax
)

// The shading of the faces of a solid, as a factor on the red, green and
// blue of its fill: the front keeps the fill, a face turned up or down
// takes faceUp, a face turned to the side faceSide.
//
// # Corpus evidence
//
//   - litho/pptx: chart-3d's clustered column, PowerPoint's 100 ppi plot
//     bitmap: the fronts #4472C5, #ED7E30 and #A5A5A5 have tops (52, 86,
//     149), (181, 94, 36) and (126, 126, 126), 0.746 to 0.765 of the front,
//     and right sides (42, 72, 126), (151, 80, 30) and (106, 106, 106), 0.618
//     to 0.642.
const (
	faceUp   = 0.76
	faceSide = 0.64
)

// pieRim is the shading of the rim of a three-dimensional pie, and
// pieHeight its thickness as a fraction of the radius at a depth of 100
// percent, before the tilt shortens it.
//
// # Corpus evidence
//
//   - litho/pptx: chart-pie's 3-D pie (rotX 30, perspective 30): radius
//     159 pixels, top 149 pixels high, rim 37 pixels; orange rim 0.40 to
//     0.57 of the top's colour.
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/3D_Pie-O12-PPT-Charts.pptx
//     (rotX 30, perspective 30): radius 250, top 239, rim 55; blue rim 0.46
//     to 0.55 of the top's.
//   - poi/xlsx: spreadsheet/45544.xlsx (no rotX, perspective 0): radius
//     290.5, top 150, rim 69.
const (
	pieRim    = 0.5
	pieHeight = 0.25
)

// clampFinite returns v within [lo, hi], lo when v is not a number.
func clampFinite(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return math.Max(lo, math.Min(v, hi))
}

// shade returns c with its red, green and blue scaled by f.
func shade(c typeset.Color, f float64) typeset.Color {
	return typeset.Color{R: c.R * f, G: c.G * f, B: c.B * f, A: c.A}
}

// shaded returns the paint of a face shaded by f: the fill's colour, a
// gradient's or a pattern's approximation, scaled, or the fill itself for
// the front.
func shaded(p *Paint, f float64) *Paint {
	if p == nil || p.None || f == 1 {
		return p
	}
	return &Paint{Color: shade(p.Color, f)}
}

// projection maps a point of a three-dimensional plot to the page. A point
// is given as a point of the plot's front plane, x to the right and y down
// as on the page, and its depth z behind that plane: the axes, series and
// labels are laid out on the front plane as on a flat plot, and the
// projection carries them into the view.
//
// The oblique view keeps the front plane on the page and moves a point by
// its depth along a fixed direction. The turned view is a box in space:
// turned about its vertical axis, tilted, and seen from a camera at a
// finite distance, so the front plane is a rectangle of the box's own size
// centred on the plot area, which the camera maps onto the page.
type projection struct {
	// dx and dy are the page offsets of one point of depth in the oblique
	// view: right by the sine of rotY, up by the sine of rotX.
	dx, dy float64
	// depth is the plot's depth, rowDepth a row's, and solid the depth of
	// a bar, a ribbon or a slab, centred in its row.
	depth, rowDepth, solid float64
	// horizontal lays the categories down the page.
	horizontal bool
	// surface puts the series of a surface on the depth axis's ticks, the
	// first at the front and the last at the back, rowDepth apart.
	surface bool
	// hp is the length of the oblique view's value axis over its category
	// axis's under [OfficeRules] when the view states its height
	// percentage, 0 when the box takes the whole plot area
	// (proportioned).
	hp float64
	// kept sizes the oblique view's box under [OfficeRules] when the view
	// states no height percentage: its front plane keeps the plot area's
	// proportions (officeRightAngleMargin).
	kept bool

	// turned selects the turned view; the fields below are its own.
	turned bool
	// sinY, cosY turn the box about its vertical axis by rotY, the right
	// side coming forward for a positive sine; sinX, cosX tilt it by rotX,
	// the camera looking from above for a positive sine.
	sinY, cosY, sinX, cosX float64
	// cam is the camera's distance from the plane through the box's
	// centre that faces it.
	cam float64
	// cx and cy are the centre of the front plane; ox and oy move the box
	// across the camera's view, right and up.
	cx, cy, ox, oy float64
	// origin is the page point the camera looks at: the plot area's centre.
	origin typeset.Point
	// eyeAt is the camera in front-plane coordinates.
	eyeAt [3]float64
}

// view returns front-plane point (x, y, z) in the camera's frame: right,
// up and away from the camera, from the point it looks at.
func (p *projection) view(x, y, z float64) [3]float64 {
	X, Y, Z := x-p.cx, p.cy-y, z-float64(p.depth/2)
	x1 := float64(p.cosY*X) + float64(p.sinY*Z)
	z1 := float64(p.cosY*Z) - float64(p.sinY*X)
	y2 := float64(p.cosX*Y) + float64(p.sinX*z1)
	z2 := float64(p.cosX*z1) - float64(p.sinX*Y)
	return [3]float64{x1 + p.ox, y2 + p.oy, z2}
}

// nearestCamera is the least share of the camera's distance a point of
// the turned box keeps in front of the camera, so a wide field of view
// cannot put a corner behind it. Anti-degeneracy guard, not
// spec-mandated: the box is sized to keep its corners at least this far,
// and a projected point never divides by less.
const nearestCamera = 0.25

// at returns the page point of front-plane point (x, y) at depth z.
func (p *projection) at(x, y, z float64) typeset.Point {
	if !p.turned {
		return typeset.Point{X: x + float64(z*p.dx), Y: y - float64(z*p.dy)}
	}
	v := p.view(x, y, z)
	w := p.cam / math.Max(p.cam+v[2], float64(nearestCamera*p.cam))
	return typeset.Point{X: p.origin.X + float64(v[0]*w), Y: p.origin.Y - float64(v[1]*w)}
}

// eye returns the direction from front-plane point (x, y, z) towards the
// viewer: a face whose outward normal has a positive product with it is
// seen. The oblique view looks along one direction, the turned view from
// the camera.
func (p *projection) eye(x, y, z float64) [3]float64 {
	if !p.turned {
		return [3]float64{p.dx, -p.dy, -1}
	}
	return [3]float64{p.eyeAt[0] - x, p.eyeAt[1] - y, p.eyeAt[2] - z}
}

// sees reports a face at (x, y, z) whose outward normal is n seen by the
// viewer, a face seen edge on included.
func (p *projection) sees(n [3]float64, x, y, z float64) bool {
	e := p.eye(x, y, z)
	return float64(n[0]*e[0])+float64(n[1]*e[1])+float64(n[2]*e[2]) >= 0
}

// farther reports a solid at coordinate a along front-plane axis k (0 for
// x, 1 for y, 2 for depth) farther from the viewer than one at b, which it
// is painted before. Two solids of a grid are parted by a plane across
// that axis, and the one on the viewer's side may hide the other, never
// the reverse.
func (p *projection) farther(a, b float64, k int) bool {
	if !p.turned {
		// A view straight along an axis orders it as one seen from the
		// right and from above.
		s := p.eye(0, 0, 0)[k]
		if s == 0 {
			s = 1
			if k == 1 {
				s = -1
			}
		}
		return (a-b)*math.Copysign(1, s) < 0
	}
	e := p.eyeAt[k]
	return math.Abs(a-e) > math.Abs(b-e)
}

// row returns the front and back depths of the solids of row i.
func (p *projection) row(i int) (float64, float64) {
	if p.surface {
		z := float64(float64(i) * p.rowDepth)
		return z, z
	}
	z0 := float64(float64(i)*p.rowDepth) + float64((p.rowDepth-p.solid)/2)
	return z0, z0 + p.solid
}

// maxDepthShare caps the share of the plot area's width and height the
// depth axis may take, so a deep view keeps a front plane to draw on.
const maxDepthShare = 0.5

// threeD returns the projection of g0's plot area when the chart draws it
// in three dimensions, nil when it draws it flat: the turned view under
// [OfficeRules] for a view without right-angled axes, as Office gives
// rAngAx precedence over the perspective ([MS-OI29500], ECMA-376 Part 1,
// 21.2.2.136 perspective), the oblique view otherwise. A surface is always
// turned, a contour being seen from straight above.
func (rd *renderer) threeD(g0 *Group) *projection {
	v := rd.c.View3D
	surface := g0.Kind == Surface
	projected := surface || g0.ThreeD && (g0.Kind == Bar || g0.Kind == Line || g0.Kind == Area)
	if v == nil || !projected {
		return nil
	}
	rx, ry := clampFinite(v.RotX, -90, 90), v.RotY
	if !numeric.Finite(ry) {
		ry = 0
	}
	p := &projection{horizontal: g0.Kind == Bar && g0.Horizontal, surface: surface}
	if rd.office() && (!v.RightAngle || surface) {
		p.turned = true
		p.sinY, p.cosY = detmath.Sincos(ry * math.Pi / 180)
		p.sinX, p.cosX = detmath.Sincos(rx * math.Pi / 180)
		return p
	}
	p.dx = detmath.Sin(ry * math.Pi / 180)
	p.dy = detmath.Sin(rx * math.Pi / 180)
	if rd.office() && numeric.Positive(v.Height) {
		p.hp = clampFinite(v.Height, 5, 500) / 100
	}
	p.kept = rd.office() && p.hp == 0
	return p
}

// depthPercent returns the view's depth percentage, within its range.
func (v *View3D) depthPercent() float64 {
	if v == nil || !numeric.Positive(v.Depth) {
		return 100
	}
	return clampFinite(v.Depth, 20, 2000)
}

// layout sizes the projection for g0 against the category dimension x and
// returns the front plane: inside inner, the rectangle the projected plot
// fills, for the oblique view, or under [OfficeRules] the box its height
// percentage or the plot area's proportions give (officeRowsHeight of them
// for series in rows of their own), centred on it
// (proportioned); centred on it for the turned view. A solid
// is as deep as a bar is wide, scaled by the view's depth percentage; a
// row adds the group's gap depth; the plot is as deep as its rows.
//
// # Corpus evidence
//
//   - litho/pptx: chart-3d's clustered column (rotX 15, rotY 20, depth 100,
//     gap width and gap depth 150): bars 28 pixels wide, the floor 70
//     deep, projected 23.9 right and 18.1 up (sin 20 and sin 15), the
//     bars' fronts 21 pixels behind the floor's front edge; the front
//     plane's gridlines run 172 pixels apart from bottom to top, as the
//     back wall's.
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content (rotX 23,
//     rotY 45, one series of cylinders, 5 categories 132.8 pixels apart):
//     the side wall's gridlines rise 0.55 for 1 across, the ratio of the
//     sines (0.553), and the floor is 52 pixels deep upward, 133 times sin
//     23.
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx
//     (one series over three categories, turned view) and openxmlsdk/pptx
//     v2FxTestFiles/presentation/Chart_3D_Column_.pptx (three rows over
//     four): a box fitted to Office's tick marks is 0.333 and 0.751 of its
//     width deep.
//   - litho/pptx: chart-surface's contours, six categories by five series
//     seen from above: PowerPoint's grid is 229 by 190 pixels, 1.21 to 1,
//     where series as far apart as the categories make it 1.25 to 1.
func (p *projection) layout(rd *renderer, g0 *Group, x *dim, inner typeset.Rect) typeset.Rect {
	k := 1
	rows := 1
	if g0.Rows {
		for _, g := range rd.c.Groups {
			if g.ThreeD || g.Kind == Surface {
				rows = max(rows, len(g.Series))
			}
		}
	} else if g0.Kind == Bar && g0.Grouping == Clustered {
		k = max(len(g0.Series), 1)
	}
	gap := math.Max(0, math.Min(g0.GapWidth, 500)) / 100
	ov := math.Max(-1, math.Min(g0.Overlap, 100)/100)
	if k == 1 {
		ov = 0
	}
	units := float64(max(x.n, 1))
	if !x.between && x.n > 1 {
		units = float64(x.n - 1)
	}
	gd := math.Max(0, math.Min(g0.GapDepth, 500)) / 100
	dp := rd.c.View3D.depthPercent() / 100
	// The depth per point of the category axis's length.
	ratio := float64(rows) * dp * (1 + gd) / (units * (float64(k) - float64(float64(k-1)*ov) + gap))
	if p.surface {
		// A surface's series stand as far apart as its categories.
		ratio = float64(max(rows-1, 1)) * dp / units
	}
	// The names of the rows stand beside the floor, inside the plot area.
	if w := rd.rowLabelsWidth(p, g0); w > 0 && w < inner.Width/2 {
		inner.Width -= w
		if p.dx < 0 {
			inner.X += w
		}
	}
	if p.turned {
		f := p.turn(rd.c.View3D, inner, ratio, g0.Rows)
		p.rowDepth = p.depth / float64(rows)
		p.solid = p.rowDepth / (1 + gd)
		if p.surface {
			p.rowDepth, p.solid = p.depth/float64(max(rows-1, 1)), 0
		}
		return f
	}
	ax, ay := math.Abs(p.dx), math.Abs(p.dy)
	if p.hp > 0 || p.kept && above(inner.Width, 0) && above(inner.Height, 0) {
		hp, w, h := p.hp, float64(officeRightAngleFill*inner.Width), float64(officeRightAngleFill*inner.Height)
		if p.hp == 0 {
			hp, w, h = inner.Height/inner.Width, inner.Width-officeRightAngleMargin, inner.Height-officeRightAngleMargin
			switch {
			case p.horizontal:
				hp = inner.Width / inner.Height
			case g0.Rows:
				hp, w, h = float64(officeRowsHeight*hp), inner.Width, inner.Height
			}
		}
		front := p.proportioned(inner, ratio, hp, w, h)
		p.rowDepth = p.depth / float64(rows)
		p.solid = p.rowDepth / (1 + gd)
		return front
	}
	var front typeset.Rect
	if p.horizontal {
		front.Height = inner.Height / (1 + float64(ratio*ay))
		p.depth = ratio * front.Height
	} else {
		front.Width = inner.Width / (1 + float64(ratio*ax))
		p.depth = ratio * front.Width
	}
	if ax > 0 {
		p.depth = math.Min(p.depth, maxDepthShare*inner.Width/ax)
	}
	if ay > 0 {
		p.depth = math.Min(p.depth, maxDepthShare*inner.Height/ay)
	}
	front.Width = inner.Width - float64(p.depth*ax)
	front.Height = inner.Height - float64(p.depth*ay)
	p.rowDepth = p.depth / float64(rows)
	p.solid = p.rowDepth / (1 + gd)
	front.X = inner.X
	if p.dx < 0 {
		front.X += float64(p.depth * ax)
	}
	front.Y = inner.Y
	if p.dy > 0 {
		front.Y += float64(p.depth * ay)
	}
	return front
}

// officeRightAngleFill is the share of the plot area's width or height,
// whichever binds, that Office's right-angled box takes when the view
// states its height percentage: the front plane, hPercent of the category
// axis's length along the value axis (ECMA-376 Part 1, 21.2.2.83
// hPercent), with the rise of its depth.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's clustered 3-D columns (rAngAx, rotX 15,
//     rotY 20) in a plot area placed at 275.0 by 187.4 pt, at hPercent 50,
//     82, 100, 150 and 200: front planes 265.7 by 133.2, 219.6 by 180.0,
//     181.4 by 181.4, 122.4 by 182.9 and 92.2 by 183.6 pt, the value axis
//     hPercent of the category axis within 0.01. The box with its depth
//     takes 0.978 to 0.987 of the height that binds (0.984 at rotX 0 and
//     rotY 0, where the depth does not rise) and 0.984 of the width at
//     hPercent 50. A box narrower than the plot area is centred on it
//     within 1 pt when the value labels keep the room they took before the
//     box was sized; under labels 10 pt narrower PowerPoint draws it 5 pt
//     to the left.
//   - probe, pptx: the same chart with its plot area automatic, at
//     hPercent 50, 82 and 150: front planes 262.1 by 131.0, 236.9 by 193.7
//     and 131.8 by 198.0 pt, the value labels beside the box wherever it
//     stands. The three boxes share one centre within 5 pt, the plot area
//     left by the value labels and the legend, the room of labels 10 pt
//     narrower moving it 5 pt left as on a placed plot.
//   - probe, pptx: the same chart as 3-D bars at hPercent 82 and 150:
//     category axes 182.2 and 175.7 pt, value axes 150.5 and 265.7 pt,
//     1/0.82 and 1/1.5 of them: the value axis across the page takes
//     hPercent of the category axis's length as it does up the page.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx, Excel: the
//     right-angled columns of chart 17 (hPercent 72) have a front plane
//     233.1 by 167.8 pt, 0.720; the bars of chart 15 (hPercent 139) a value
//     axis 392.7 pt long over a category axis of about 279 pt.
const officeRightAngleFill = 0.983

// officeRightAngleMargin is the width and height of the plot area, in
// points, that Office's right-angled box leaves free when the view states
// no height percentage: its front plane keeps the plot area's proportions,
// and the box with its depth's rise is as large as the plot area less this
// margin allows, centred on it.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's clustered 3-D columns without hPercent
//     (rAngAx, rotX 15, rotY 20), plot areas placed 147.0 to 191.1 pt high
//     and 275.0 to 429.4 pt wide, value labels "100": the front plane is
//     one share of the plot area across and up within 0.003 on each of 19
//     slides, 0.914 to 0.961 as the depth and the proportions change (gap
//     widths 50 to 300, one series or three, depth percentages 100 and
//     300): the box with its depth's rise is 4.84 pt shorter than the plot
//     area, standard deviation 0.23 pt, where a share of the plot area's
//     height, 0.973, misses the plot areas 147.0 to 171.5 pt high by 1 pt.
//     Its depth's rise matches the oblique view's within the bitmap's
//     0.72 pt. The box is centred on the plot area within 1 pt.
//   - probe, pptx: the same chart under value labels "90", 10 pt narrower
//     than "100": the front plane keeps the proportions of the plot area
//     grown left by that difference, the room the labels of a first layout
//     took (powerPointKeptRoom).
//   - libreoffice/pptx: chart2/bnc864396.pptx, PowerPoint, automatic plot
//     area: front plane 164.2 pt high, slots 77.2 pt; a box filling the
//     plot area gives 168.5 and 79.5, this rule 166.3 and 78.2.
//   - litho/xlsx: charts_bar_column's 3-D clustered column, Excel: 67.8 pt
//     high, slots 46.1 pt; filled 70.3 and 50.3, this rule 69.0 and 48.0.
//     litho/docx: charts-bar-column's, Word: 116.8 and 79.4; filled 120.5
//     and 86.2, this rule 118.6 and 82.5. Their automatic plot areas are
//     not measured.
const officeRightAngleMargin = 4.84

// officeRowsHeight is the share of the plot area's height over its width
// that the front plane of Office's right-angled box of columns takes, high
// over wide, when the view states no height percentage and the group's
// series stand in rows of their own (ECMA-376 Part 1, 21.2.3.17
// ST_Grouping standard): the box with its depth's rise fills the plot
// area's width or height, whichever binds, and is centred on it. It is
// the turned view's rule for such a group (officeAutoHeight); a group of
// one row keeps the plot area's proportions (officeRightAngleMargin).
//
// # Corpus evidence
//
//   - probe, xlsx: 3-D cylinders of one series in rows, rotX 23, rotY 45,
//     the plot area placed 317.0 by 98.4 pt and 317.0 by 131.2 pt: front
//     planes 0.188 and 0.248 high over wide for plot areas of 0.310 and
//     0.414, 0.607 and 0.599 of them; the box with its depth 316.86 pt
//     wide, the plot area's width, centred on its height within 0.1 pt.
//     The value axes count by 2 and by 1 on their front planes, 50.69 and
//     67.61 pt high, where a front plane of the plot area's proportions
//     counts by 1 and by 1.
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content's chart 3,
//     the same chart in a plot area placed 276.45 by 97.6 pt: the box
//     276.42 pt wide, its front plane 236.7 by 50.1 pt, 0.60 of the plot
//     area's proportions; its value axis 0 to 4 by 2.
const officeRowsHeight = 0.6

// proportioned sizes the front plane of the oblique view whose value axis
// is hp times as long as its category axis, the box with its depth's rise
// taking at most w by h points where it binds, and centres the box on
// inner.
func (p *projection) proportioned(inner typeset.Rect, ratio, hp, w, h float64) typeset.Rect {
	ax, ay := math.Abs(p.dx), math.Abs(p.dy)
	// The box's page width and height per point of the category axis.
	bw, bh := 1+float64(ratio*ax), hp+float64(ratio*ay)
	if p.horizontal {
		bw, bh = hp+float64(ratio*ax), 1+float64(ratio*ay)
	}
	c := math.Max(0, math.Min(w/bw, h/bh))
	p.depth = float64(ratio * c)
	if ax > 0 {
		p.depth = math.Min(p.depth, maxDepthShare*inner.Width/ax)
	}
	if ay > 0 {
		p.depth = math.Min(p.depth, maxDepthShare*inner.Height/ay)
	}
	front := typeset.Rect{Width: c, Height: float64(hp * c)}
	if p.horizontal {
		front.Width, front.Height = float64(hp*c), c
	}
	rx, ry := float64(p.depth*ax), float64(p.depth*ay)
	front.X = inner.X + float64((inner.Width-(front.Width+rx))/2)
	if p.dx < 0 {
		front.X += rx
	}
	front.Y = inner.Y + float64((inner.Height-(front.Height+ry))/2)
	if p.dy > 0 {
		front.Y += ry
	}
	return front
}

// labelRoomFrom returns the rectangle the axis labels of plot, a plot area
// Office's layout places, take their room past, front being its front
// plane: the box with its depth's rise when the view states its height
// percentage, which centres that box on the plot area the labels leave
// (officeRightAngleFill); the front plane when it states none, the labels
// beside and under it taking their room as a flat plot's labels take it
// past its plot area, and the box with its margin filling the plot area
// they leave (officeRightAngleMargin); plot otherwise.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's right-angled 3-D columns without hPercent,
//     plot area automatic, 64 slides in frames 409.5 pt wide, values in 10
//     pt Calibri, 14 and 18 pt bold Arial and 18 pt Calibri: the top tick
//     mark stands 17.74, 19.90, 22.06 and 22.78 pt under the chart's top,
//     officeTopPad, half a line of the labels and 6.6 to 6.9 pt, the
//     margin's half and the depth's rise, whatever the frame's height.
//     Labels taking their room past the plot area put litho's front
//     planes' tops 0.3 to 5.6 pt higher and their bottoms 1.1 to 2.1 pt
//     lower, 2.1 to 7.7 pt too tall; past the front plane, their tops and
//     bottoms come within 1.0 and 1.3 pt, their heights within 0.7 pt.
//   - litho/xlsx: charts_bar_column's 3-D clustered columns, Excel: the
//     value labels end 482.08 pt from the page's left and span 67.77 pt;
//     labels taking their room past the plot area end at 473.40 pt and span
//     68.99 pt, past the front plane at 482.37 and 67.62 pt, the category
//     labels then within 0.2 pt of Excel's, 2.1 to 7.8 pt before.
//   - litho/docx: charts-bar-column's, Word: 137.16 and 116.82 pt; 123.63
//     and 118.57 pt past the plot area, 138.14 and 116.62 pt past the front
//     plane, the category labels within 0.8 pt, 0.4 to 12.1 pt before.
//   - litho/pptx: chart-3d's clustered columns, PowerPoint: 52.97 and
//     123.46 pt; 37.46 and 126.28 pt past the plot area, 53.80 and 123.09
//     pt past the front plane.
func (p *projection) labelRoomFrom(plot, front typeset.Rect) typeset.Rect {
	switch {
	case p.hp > 0:
		return p.box(front)
	case p.kept:
		return front
	}
	return plot
}

// box returns the page rectangle of the oblique view's box whose front
// plane is f: the front plane with the rise of its depth.
func (p *projection) box(f typeset.Rect) typeset.Rect {
	rx, ry := float64(p.depth*math.Abs(p.dx)), float64(p.depth*math.Abs(p.dy))
	b := typeset.Rect{X: f.X, Y: f.Y, Width: f.Width + rx, Height: f.Height + ry}
	if p.dx < 0 {
		b.X -= rx
	}
	if p.dy > 0 {
		b.Y -= ry
	}
	return b
}

// The box of Office's turned view.
//
// The camera looks at the centre of the plot area from the distance at
// which its field of view spans the plot area's height: the field of view
// is half the perspective in degrees, and 0.1 degrees for a perspective of
// 0 ([MS-OI29500] on ECMA-376 Part 1, 21.2.2.136 perspective). Without
// hPercent Office scales the box's height to the plot area's height over
// its width: a group whose series stand in rows of their own takes
// officeAutoHeight of it, its depth added, and any other group's front
// plane keeps the plot area's proportions. With hPercent, the height is
// that share of the box's width ([MS-OI29500] on 21.2.2.83 hPercent). The
// box is as deep as the rows make it (layout). Its projection is then
// scaled to fill officeBoxFill of the plot area's width or height,
// whichever binds, and centred on it.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     eight charts at rotX 15, rotY 20, perspective 30, plot areas 120 to
//     222 pt wide and 132 or 152 pt high: a box turned by exactly 20 and
//     15 degrees and fitted to Office's tick marks matches each within
//     0.06 pt; the camera stands 3.80 plot heights from the box's centre,
//     1/(2 tan 7.5 degrees) = 3.798; the projection fills 0.972 of the
//     plot area's width; the box's height is 0.599 of the plot area's
//     height times the box's width plus its depth times sin rotY cos rotX,
//     over the plot area's width.
//   - litho/docx: charts-line-area's 3-D line chart, Word: 3.81 plot
//     heights, the projection 0.973 of the plot area's height, the
//     height rule at 0.602.
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Chart_3D_Column_.pptx,
//     PowerPoint: 3.75 plot heights, 0.971 of the width, the height rule
//     at 0.600.
//   - probe, xlsx: clustered turned columns of one series over 12, 25, 18
//     and 30 in frames 8 columns by 10, 14 and 20 rows and 5 by 14, and
//     over -12 to -30 in 7 by 14: Excel's value axes project 53.16,
//     103.92, 184.47, 119.21 and 123.43 pt long; a front plane of the plot
//     area's proportions projects them within 0.13 pt, the rows' rule 0.70
//     to 0.83 as long, and labels the first by 20 where Excel labels it by
//     10.
//   - probe, xlsx: Excel's clustered turned columns and bars in frames 8
//     columns wide: four front planes of the plot area's proportions within
//     0.5 %, three value axes within 3 pt of the rule.
//   - probe, pptx: PowerPoint's clustered turned columns over the same
//     values, 21 value axes in frames 3.0 in wide, perspectives 0 to 60,
//     rotX and rotY varied: within 0.5 pt of the front plane at the plot
//     area's proportions, where the rows' rule made them 0.61 to 0.85 as
//     long and labelled seven otherwise than PowerPoint; one, 45 pt long,
//     PowerPoint labels by 20 where the rule's front plane takes 10.
const (
	officeBoxFill    = 0.972
	officeAutoHeight = 0.6
	// officeNoFieldOfView is the field of view of a perspective of 0, in
	// degrees.
	officeNoFieldOfView = 0.1
	// turnPasses is how often the box is scaled and moved to fit the plot
	// area: under perspective the projection's size is not proportional
	// to the box's, so each pass scales by what the last one missed.
	turnPasses = 12
)

// turn sizes and places the box of the turned view in inner, ratio being
// its depth per point of its category length and rows reporting series
// that stand in rows of their own, and returns its front plane.
func (p *projection) turn(v *View3D, inner typeset.Rect, ratio float64, rows bool) typeset.Rect {
	p.origin = typeset.Point{X: inner.X + float64(inner.Width/2), Y: inner.Y + float64(inner.Height/2)}
	p.cx, p.cy = p.origin.X, p.origin.Y
	fov := clampFinite(v.Perspective, 0, 240) / 2
	if fov <= 0 {
		fov = officeNoFieldOfView
	}
	p.cam = inner.Height / 2 / detmath.Tan(fov/2*math.Pi/180)
	if !above(inner.Width, 0) || !above(inner.Height, 0) || !numeric.Finite(p.cam) {
		p.cam, p.depth = 1, 0
		return inner
	}
	// The box's height over its width, and its depth over its width.
	slant := float64(math.Abs(p.sinY) * p.cosX)
	aspect := inner.Height / inner.Width
	var hw, dw float64
	if h := v.Height; numeric.Positive(h) {
		hw = clampFinite(h, 5, 500) / 100
	} else if !rows {
		hw = aspect
	} else {
		hw = float64(officeAutoHeight * aspect)
		if p.horizontal {
			// The categories run up the box: its depth follows its
			// height, and the rule solves for it.
			den := 1 - float64(float64(hw*ratio)*slant)
			hw /= math.Max(den, 0.5)
		} else {
			hw = float64(hw * (1 + float64(ratio*slant)))
		}
	}
	dw = ratio
	if p.horizontal {
		dw = float64(ratio * hw)
	}
	w := math.Min(inner.Width, inner.Height)
	p.ox, p.oy = 0, 0
	var f typeset.Rect
	for range turnPasses {
		f = typeset.Rect{X: p.cx - float64(w/2), Y: p.cy - float64(float64(w*hw)/2), Width: w, Height: float64(w * hw)}
		p.depth = float64(w * dw)
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		near := 0.0
		for i := range 8 {
			x, y, z := f.X, f.Y, 0.0
			if i&1 != 0 {
				x += f.Width
			}
			if i&2 != 0 {
				y += f.Height
			}
			if i&4 != 0 {
				z = p.depth
			}
			pt := p.at(x, y, z)
			x0, y0, x1, y1 = math.Min(x0, pt.X), math.Min(y0, pt.Y), math.Max(x1, pt.X), math.Max(y1, pt.Y)
			near = math.Min(near, p.view(x, y, z)[2])
		}
		if !above(x1-x0, 0) || !above(y1-y0, 0) {
			break
		}
		s := math.Min(float64(officeBoxFill*inner.Width)/(x1-x0), float64(officeBoxFill*inner.Height)/(y1-y0))
		if near < 0 {
			// Keep the nearest corner nearestCamera of the way out.
			s = math.Min(s, float64((1-nearestCamera)*p.cam)/-near)
		}
		p.ox -= float64((x0+x1)/2) - p.origin.X
		p.oy += float64((y0+y1)/2) - p.origin.Y
		w *= s
	}
	f = typeset.Rect{X: p.cx - float64(w/2), Y: p.cy - float64(float64(w*hw)/2), Width: w, Height: float64(w * hw)}
	p.depth = float64(w * dw)
	p.eyeAt = p.camera()
	return f
}

// camera returns the camera's place in front-plane coordinates: the
// inverse of view at the camera, which stands cam before the point it
// looks at.
func (p *projection) camera() [3]float64 {
	x1, y2, z2 := -p.ox, -p.oy, -p.cam
	Y := float64(p.cosX*y2) - float64(p.sinX*z2)
	z1 := float64(p.sinX*y2) + float64(p.cosX*z2)
	X := float64(p.cosY*x1) - float64(p.sinY*z1)
	Z := float64(p.sinY*x1) + float64(p.cosY*z1)
	return [3]float64{X + p.cx, p.cy - Y, Z + float64(p.depth/2)}
}

// walls draws the back wall, the side wall and the floor of the front
// plane f, then the gridlines of dims on the back wall and on the side
// wall or the floor. The side wall is the one the viewer sees from inside
// the box.
func (rd *renderer) walls(p *projection, f typeset.Rect, dims []*dim) {
	x0, y0, x1, y1 := f.X, f.Y, f.X+f.Width, f.Y+f.Height
	d := p.depth
	side := x0
	if !p.sees([3]float64{1, 0, 0}, x0, f.Y+float64(f.Height/2), float64(d/2)) {
		side = x1
	}
	quad := func(a, b, c, e typeset.Point) []typeset.PathOp { return polygon(a, b, c, e) }
	rd.paint(quad(p.at(x0, y0, d), p.at(x1, y0, d), p.at(x1, y1, d), p.at(x0, y1, d)), rd.c.BackWall.Fill, rd.c.BackWall.Border)
	rd.paint(quad(p.at(side, y0, 0), p.at(side, y0, d), p.at(side, y1, d), p.at(side, y1, 0)), rd.c.SideWall.Fill, rd.c.SideWall.Border)
	rd.paint(quad(p.at(x0, y1, 0), p.at(x1, y1, 0), p.at(x1, y1, d), p.at(x0, y1, d)), rd.c.Floor.Fill, rd.c.Floor.Border)
	for _, dm := range dims {
		if dm.ax == nil {
			continue
		}
		draw := func(fs []float64, s *Stroke) {
			for _, fr := range fs {
				v := dm.pixel(fr)
				if dm.vertical {
					a, b, c := p.at(side, v, 0), p.at(side, v, d), p.at(x0, v, d)
					e := p.at(x1, v, d)
					if side == x1 {
						c, e = e, c
					}
					rd.add(line(a.X, a.Y, b.X, b.Y, s), line(c.X, c.Y, e.X, e.Y, s))
				} else {
					a, b, c, e := p.at(v, y1, 0), p.at(v, y1, d), p.at(v, y0, d), p.at(v, y1, d)
					rd.add(line(a.X, a.Y, b.X, b.Y, s), line(c.X, c.Y, e.X, e.Y, s))
				}
			}
		}
		if dm.ax.MinorGrid != nil && !dm.category {
			var fs []float64
			for _, v := range dm.sc.minorTicks() {
				fs = append(fs, dm.sc.frac(v))
			}
			draw(fs, dm.ax.MinorGrid)
		}
		if dm.ax.MajorGrid != nil {
			draw(dm.ticks, dm.ax.MajorGrid)
		}
	}
}

// solid is one convex piece of a three-dimensional plot, with the keys
// that order it back to front.
type solid struct {
	// z is its depth's middle; cat and val its middle along the category
	// and value directions on the front plane.
	z, cat, val float64
	draw        func()
}

// paintSolids draws ss in the painter's order of p: the farthest row
// first; within a row, the farthest along the category direction; then
// the farthest along the value direction. Bars, ribbons and slabs stand on
// a grid and do not pierce one another, so a plane across one of those
// directions parts any two of them, and a solid drawn later is never
// behind one drawn before.
func paintSolids(p *projection, ss []solid) {
	catK, valK := 0, 1
	if p.horizontal {
		catK, valK = 1, 0
	}
	sort.SliceStable(ss, func(i, j int) bool {
		a, b := ss[i], ss[j]
		if a.z != b.z {
			return p.farther(a.z, b.z, 2)
		}
		if a.cat != b.cat {
			return p.farther(a.cat, b.cat, catK)
		}
		return p.farther(a.val, b.val, valK)
	})
	for _, s := range ss {
		s.draw()
	}
}

// series3D draws the three-dimensional groups of the plot against x and
// their value dimensions, and returns their data labels.
func (rd *renderer) series3D(p *projection, x *dim, yOf map[*Group]*dim) []func() {
	var ss []solid
	var labels []func()
	for _, g := range rd.c.Groups {
		y := yOf[g]
		if y == nil {
			continue
		}
		if !g.ThreeD && g.Kind != Surface {
			labels = append(labels, rd.series(g, x, y)...)
			continue
		}
		var s []solid
		var l []func()
		switch g.Kind {
		case Bar:
			s, l = rd.bars3D(p, g, x, y)
		case Area:
			s = rd.areas3D(p, g, x, y)
		case Line:
			s = rd.lines3D(p, g, x, y)
		case Surface:
			s = rd.surface3D(p, g, x, y)
		case Pie, Doughnut, Scatter, Bubble, Radar, Unsupported, Waterfall, BoxWhisker, Funnel, Treemap, Sunburst:
		}
		ss = append(ss, s...)
		labels = append(labels, l...)
	}
	paintSolids(p, ss)
	return labels
}

// bars3D lays out a bar group's solids: per category, the series side by
// side, stacked, or one behind the other in their rows.
func (rd *renderer) bars3D(p *projection, g *Group, x, y *dim) ([]solid, []func()) {
	sv := rd.stack(g)
	k := len(g.Series)
	if g.Grouping != Clustered || g.Rows {
		k = 1
	}
	if k == 0 {
		return nil, nil
	}
	gap := math.Max(0, math.Min(g.GapWidth, 500)) / 100
	ov := math.Max(-1, math.Min(g.Overlap, 100)/100)
	if k == 1 {
		ov = 1
	}
	catW := x.length() / float64(max(x.n, 1))
	if !x.between && x.n > 1 {
		catW = x.length() / float64(x.n-1)
	}
	barW := catW / (float64(k) - float64(float64(k-1)*ov) + gap)
	step := barW * (1 - ov)
	total := barW + float64(float64(k-1)*step)
	base := y.sc.clamp(x.crossValue())
	if y.sc.log > 0 {
		base = y.sc.min
	}
	top := y.valuePixel(y.sc.max)
	var ss []solid
	var labels []func()
	for i, s := range g.Series {
		slot, row := i, 0
		if g.Grouping != Clustered || g.Rows {
			slot = 0
		}
		if g.Rows {
			row = i
		}
		z0, z1 := p.row(row)
		for j := 0; j < sv.n && j < x.n; j++ {
			v := sv.hi[i][j]
			if math.IsNaN(v) {
				continue
			}
			b := sv.lo[i][j]
			if math.IsNaN(b) {
				b = base
			}
			c := x.valuePixel(float64(j))
			sign := 1.0
			if x.ax != nil && x.ax.Reverse {
				sign = -1
			}
			if x.vertical {
				sign = -sign
			}
			p0 := c + float64(sign*(float64(-total/2)+float64(float64(slot)*step)))
			p1 := p0 + float64(sign*barW)
			v0, v1 := y.valuePixel(y.sc.clamp(b)), y.valuePixel(y.sc.clamp(v))
			var r typeset.Rect
			if x.vertical {
				r = typeset.Rect{X: math.Min(v0, v1), Y: math.Min(p0, p1), Width: math.Abs(v1 - v0), Height: math.Abs(p1 - p0)}
			} else {
				r = typeset.Rect{X: math.Min(p0, p1), Y: math.Min(v0, v1), Width: math.Abs(p1 - p0), Height: math.Abs(v1 - v0)}
			}
			fill, border := rd.fillOf(g, s, j), rd.borderOf(g, s, j)
			// A cone or pyramid to the maximum keeps the share of its
			// width that the axis's maximum leaves above its end.
			taper := 1.0
			switch s.Shape {
			case ShapeCone, ShapePyramid:
				taper = 0
			case ShapeConeToMax, ShapePyramidToMax:
				if l := math.Abs(top - v0); l > 0 {
					taper = math.Max(0, 1-math.Abs(v1-v0)/l)
				}
			case ShapeBox, ShapeCylinder:
			}
			round := s.Shape == ShapeCylinder || s.Shape == ShapeCone || s.Shape == ShapeConeToMax
			bar := bar3D{p: p, r: r, v0: v0, v1: v1, z0: z0, z1: z1, taper: taper, round: round}
			sl := solid{z: (z0 + z1) / 2, cat: (p0 + p1) / 2, val: (v0 + v1) / 2}
			sl.draw = func() { rd.drawBar3D(bar, fill, border) }
			ss = append(ss, sl)
			lb := rd.labelsAt(g, s, j)
			if lb.Any() {
				raw, neg := sv.raw[i][j], v < b
				stacked := g.Grouping != Clustered
				lr := p.face(r, z0)
				labels = append(labels, func() { rd.barLabel(g, s, j, raw, lb, lr, x.vertical, neg, stacked) })
			}
		}
	}
	return ss, labels
}

// face returns the page rectangle that holds front-plane rectangle r at
// depth z: r itself on the front plane of the oblique view.
func (p *projection) face(r typeset.Rect, z float64) typeset.Rect {
	if !p.turned {
		return r
	}
	a, b := p.at(r.X, r.Y, z), p.at(r.X+r.Width, r.Y+r.Height, z)
	c, e := p.at(r.X+r.Width, r.Y, z), p.at(r.X, r.Y+r.Height, z)
	x0, x1 := math.Min(math.Min(a.X, b.X), math.Min(c.X, e.X)), math.Max(math.Max(a.X, b.X), math.Max(c.X, e.X))
	y0, y1 := math.Min(math.Min(a.Y, b.Y), math.Min(c.Y, e.Y)), math.Max(math.Max(a.Y, b.Y), math.Max(c.Y, e.Y))
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// bar3D is one bar of a three-dimensional bar group: its front rectangle
// r on the front plane, the front-plane coordinates v0 of its base and v1
// of its end along the value direction, its depths, and the share taper
// of its width its end keeps.
type bar3D struct {
	p      *projection
	r      typeset.Rect
	v0, v1 float64
	z0, z1 float64
	taper  float64
	// round draws circular sections: a cylinder or a cone.
	round bool
}

// roundSteps is the number of sides of the polygon that draws a circular
// section.
const roundSteps = 32

// across returns the bar's middle along the category direction and its
// half width there, scaled by s.
func (b bar3D) across(s float64) (float64, float64) {
	if b.p.horizontal {
		return b.r.Y + float64(b.r.Height/2), b.r.Height / 2 * s
	}
	return b.r.X + float64(b.r.Width/2), b.r.Width / 2 * s
}

// point returns the front-plane point at value coordinate v, u along the
// category direction, depth z.
func (b bar3D) point(v, u, z float64) [3]float64 {
	if b.p.horizontal {
		return [3]float64{v, u, z}
	}
	return [3]float64{u, v, z}
}

// section returns the outline of the bar's section at value coordinate v,
// scaled by s about its axis.
func (b bar3D) section(v, s float64) []typeset.Point {
	p := b.p
	zc, hz := float64((b.z0+b.z1)/2), float64((b.z1-b.z0)/2*s)
	c, hw := b.across(s)
	at := func(u, z float64) typeset.Point {
		q := b.point(v, c+u, z)
		return p.at(q[0], q[1], q[2])
	}
	if !b.round {
		return []typeset.Point{at(-hw, zc-hz), at(hw, zc-hz), at(hw, zc+hz), at(-hw, zc+hz)}
	}
	pts := make([]typeset.Point, roundSteps)
	for i := range pts {
		a := 2 * math.Pi * float64(i) / roundSteps
		pts[i] = at(float64(hw*detmath.Cos(a)), zc+float64(hz*detmath.Sin(a)))
	}
	return pts
}

// side returns the indices of the corners of a box section that bound the
// face along the bar's length the viewer sees from the side, and its
// shading: the right or left face of a column, the lower or upper face of
// a horizontal bar. A section's corners run front, then back, from the low
// side of the category direction to its high side: left to right for a
// column, top to bottom for a horizontal bar.
func (b bar3D) side() (int, int, float64) {
	c, _ := b.across(1)
	n := b.point(0, 1, 0)
	at := b.point(float64((b.v0+b.v1)/2), c, float64((b.z0+b.z1)/2))
	f := faceSide
	if b.p.horizontal {
		f = faceUp
	}
	if b.p.sees(n, at[0], at[1], at[2]) {
		return 1, 2, f
	}
	return 0, 3, f
}

// drawBar3D draws one bar: its silhouette or its front face, the face
// along its length that the viewer sees from the side, and the end that
// faces the viewer.
func (rd *renderer) drawBar3D(b bar3D, fill *Paint, border *Stroke) {
	p := b.p
	base, end := b.section(b.v0, 1), b.section(b.v1, b.taper)
	// The end the viewer sees: the upper one of a column seen from above,
	// the right one of a bar seen from the right.
	capSec, capScale, capShade := end, b.taper, faceUp
	if p.horizontal {
		capShade = faceSide
	}
	c, _ := b.across(1)
	n := b.point(b.v0-b.v1, 0, 0)
	at := b.point(b.v0, c, float64((b.z0+b.z1)/2))
	if p.sees(n, at[0], at[1], at[2]) {
		capSec, capScale = base, 1
	}
	if b.round || b.taper < 1 {
		rd.paint(polygon(hull(append(slices.Clone(base), end...))...), fill, border)
		if !b.round && b.taper < 1 {
			// The sloping face that the viewer sees from the side.
			i, j, f := b.side()
			rd.paint(polygon(base[i], base[j], end[j], end[i]), shaded(fill, f), border)
		}
		if capScale > 0 {
			rd.paint(polygon(capSec...), shaded(fill, capShade), border)
		}
		return
	}
	// A box: its front, its long side and its end.
	rd.paint(polygon(base[0], base[1], end[1], end[0]), fill, border)
	i, j, f := b.side()
	rd.paint(polygon(base[i], base[j], end[j], end[i]), shaded(fill, f), border)
	rd.paint(polygon(capSec...), shaded(fill, capShade), border)
}

// hull returns the convex hull of pts in order around it (Andrew's
// monotone chain), pts reordered.
func hull(pts []typeset.Point) []typeset.Point {
	if len(pts) < 3 {
		return pts
	}
	slices.SortFunc(pts, func(a, b typeset.Point) int {
		if a.X != b.X {
			if a.X < b.X {
				return -1
			}
			return 1
		}
		switch {
		case a.Y < b.Y:
			return -1
		case a.Y > b.Y:
			return 1
		}
		return 0
	})
	cross := func(o, a, b typeset.Point) float64 {
		return float64((a.X-o.X)*(b.Y-o.Y)) - float64((a.Y-o.Y)*(b.X-o.X))
	}
	out := make([]typeset.Point, 0, 2*len(pts))
	for _, pt := range pts {
		for len(out) >= 2 && cross(out[len(out)-2], out[len(out)-1], pt) <= 0 {
			out = out[:len(out)-1]
		}
		out = append(out, pt)
	}
	lower := len(out) + 1
	for i := len(pts) - 2; i >= 0; i-- {
		pt := pts[i]
		for len(out) >= lower && cross(out[len(out)-2], out[len(out)-1], pt) <= 0 {
			out = out[:len(out)-1]
		}
		out = append(out, pt)
	}
	return out[:len(out)-1]
}

// strip returns the face swept by the segment from a to b on the front
// plane between depths z0 and z1, and its shading: turned up when the
// viewer sees its upper side.
func (p *projection) strip(a, b typeset.Point, z0, z1 float64) ([]typeset.PathOp, float64) {
	ops := polygon(p.at(a.X, a.Y, z0), p.at(b.X, b.Y, z0), p.at(b.X, b.Y, z1), p.at(a.X, a.Y, z1))
	// The normal of the face on the left of the segment, upward for a
	// segment drawn to the right.
	n := [3]float64{b.Y - a.Y, a.X - b.X, 0}
	if p.sees(n, float64((a.X+b.X)/2), float64((a.Y+b.Y)/2), float64((z0+z1)/2)) {
		return ops, faceUp
	}
	return ops, faceSide
}

// lines3D lays out a line group as ribbons: each series a band as deep as
// a bar along its line, in its row.
func (rd *renderer) lines3D(p *projection, g *Group, x, y *dim) []solid {
	sv := rd.stack(g)
	var ss []solid
	for i, s := range g.Series {
		row := 0
		if g.Rows {
			row = i
		}
		z0, z1 := p.row(row)
		paint := rd.fillOf(g, s, -1)
		if st := rd.borderOf(g, s, -1); st != nil && !st.None {
			paint = &Paint{Color: st.Color}
		}
		var prev *typeset.Point
		for j := 0; j < sv.n && j < x.n; j++ {
			v := sv.hi[i][j]
			if math.IsNaN(v) {
				prev = nil
				continue
			}
			pt := point(x, y, float64(j), y.sc.clamp(v))
			if prev != nil {
				a, b := *prev, pt
				ops, f := p.strip(a, b, z0, z1)
				ss = append(ss, solid{z: (z0 + z1) / 2, cat: (a.X + b.X) / 2, draw: func() {
					rd.paint(ops, shaded(paint, f), nil)
				}})
			}
			prev = &pt
		}
	}
	return ss
}

// areas3D lays out an area group as slabs: each series its area, as deep
// as a bar, in its row: the strips along its upper edge, the end the
// viewer sees, then its front.
func (rd *renderer) areas3D(p *projection, g *Group, x, y *dim) []solid {
	sv := rd.stack(g)
	base := y.sc.clamp(x.crossValue())
	var ss []solid
	for i, s := range g.Series {
		row := 0
		if g.Rows {
			row = i
		}
		z0, z1 := p.row(row)
		var top, bottom []typeset.Point
		for j := 0; j < sv.n && j < x.n; j++ {
			v, b := sv.hi[i][j], sv.lo[i][j]
			if math.IsNaN(v) {
				v = 0
				if g.Grouping != Clustered && i > 0 {
					if v = sv.hi[i-1][j]; math.IsNaN(v) {
						v = 0
					}
				}
			}
			if math.IsNaN(b) {
				b = base
			}
			top = append(top, point(x, y, float64(j), y.sc.clamp(v)))
			bottom = append(bottom, point(x, y, float64(j), y.sc.clamp(b)))
		}
		if len(top) < 2 {
			continue
		}
		fill, border := rd.fillOf(g, s, -1), rd.borderOf(g, s, -1)
		var front []typeset.Point
		front = append(front, top...)
		for _, b := range slices.Backward(bottom) {
			front = append(front, b)
		}
		ss = append(ss, solid{z: (z0 + z1) / 2, draw: func() {
			for j := 1; j < len(top); j++ {
				ops, f := p.strip(top[j-1], top[j], z0, z1)
				rd.paint(ops, shaded(fill, f), border)
			}
			e := len(top) - 1
			if !p.sees([3]float64{1, 0, 0}, top[e].X, top[e].Y, float64((z0+z1)/2)) {
				e = 0
			}
			ops := polygon(p.at(bottom[e].X, bottom[e].Y, z0), p.at(top[e].X, top[e].Y, z0), p.at(top[e].X, top[e].Y, z1), p.at(bottom[e].X, bottom[e].Y, z1))
			rd.paint(ops, shaded(fill, faceSide), border)
			fr := make([]typeset.Point, len(front))
			for k, q := range front {
				fr[k] = p.at(q.X, q.Y, z0)
			}
			rd.paint(polygon(fr...), fill, border)
		}})
	}
	return ss
}

// moveLabels carries the tick labels of d from the front plane into the
// view: each keeps its offset from the point of the axis line it labels,
// which the projection moves. Office sets the labels of a turned plot
// upright beside the projected edges.
func (p *projection) moveLabels(d *dim) {
	for i := range d.labels {
		l := &d.labels[i]
		ax, ay := l.pos, d.lineAt
		if d.vertical {
			ax, ay = d.lineAt, l.pos
		}
		q := p.at(ax, ay, 0)
		l.cx += q.X - ax
		l.cy += q.Y - ay
	}
}

// edge returns the page rectangle spanned by the line of d, an axis on
// the front plane d.inner, once projected: from the projection of its
// first end to that of its last.
func (p *projection) edge(d *dim) typeset.Rect {
	f := d.inner
	a, b := p.at(f.X, d.lineAt, 0), p.at(f.X+f.Width, d.lineAt, 0)
	if d.vertical {
		a, b = p.at(d.lineAt, f.Y, 0), p.at(d.lineAt, f.Y+f.Height, 0)
	}
	return typeset.Rect{X: math.Min(a.X, b.X), Y: math.Min(a.Y, b.Y), Width: math.Abs(b.X - a.X), Height: math.Abs(b.Y - a.Y)}
}

// rowAxis returns the series axis that names the rows of g, nil when it
// draws no labels.
func (rd *renderer) rowAxis(p *projection, g *Group) *Axis {
	a := rd.c.axisAt(g.ZAxis)
	if !g.Rows || a == nil || a.Kind != SeriesAxis || a.Deleted || a.Labels == LabelNone || p.horizontal {
		return nil
	}
	return a
}

// rowTicks reports a series axis that draws its tick marks outside.
func rowTicks(a *Axis) bool {
	return a.Line != nil && (a.MajorTicks == TickOut || a.MajorTicks == TickCross)
}

// rowLabelsWidth returns the width the names of g's rows take beside the
// floor, their gap and tick marks included, 0 when it draws none.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Chart_3D_Column_.pptx,
//     turned view: PowerPoint keeps 65.7 pt between the plot area and the
//     room of its legend for names 56.7 pt wide.
func (rd *renderer) rowLabelsWidth(p *projection, g *Group) float64 {
	a := rd.rowAxis(p, g)
	if a == nil {
		return 0
	}
	w := 0.0
	for _, s := range g.Series {
		if b := rd.measure(s.Name, a.Style, 0); b != nil {
			bw, _ := b.rotated()
			w = math.Max(w, bw)
		}
	}
	if w == 0 {
		return 0
	}
	if p.turned && rowTicks(a) {
		w += tickLength
	}
	if b := rd.rowTitle(p, a); b != nil {
		tw, _ := b.rotated()
		w += officeRowTitleGap + tw
	}
	return w + labelSpacing
}

// officeRowTitleGap separates the title of the series axis of a turned
// view from the names of its rows.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     Excel: a 10 pt bold title turned a quarter stands 8.5 pt right of
//     the end of the 10 pt name "Series1", its line centred on the depth
//     axis's middle.
const officeRowTitleGap = 7.4

// rowTitle lays out the title of the series axis a, which the turned view
// sets beside the names of the rows, nil for none.
func (rd *renderer) rowTitle(p *projection, a *Axis) *block {
	if !p.turned || a.Title == nil {
		return nil
	}
	if a.Title.Stacked {
		st := a.Title.Style
		st.Rotation = 0
		return rd.stackLetters(a.Title.Text, st, float64(rd.page.Height*officeSideTitleWrap))
	}
	maxW := rd.page.Height * 0.8
	if a.Title.Style.Rotation == 0 {
		// An unturned title's lines run across the page (officeTitleReach).
		maxW = rd.page.Width * officeTitleReach
	}
	return rd.measure(a.Title.Text, a.Title.Style, maxW)
}

// rowLabels draws the names of the rows of g along the floor's side edge
// of the front plane f, as the series axis labels them: the edge across
// from the side wall. The turned view marks the rows' bounds and parts the
// names from the edge as Office parts the labels of an axis beside the
// plot area, and sets the axis's title beyond them in its box, filled and
// outlined as the title's frame states, centred on the depth axis's middle
// but never past the bottom of plot, the plot area.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx:
//     Excel fills the 15.2 by 52.2 pt box of the turned series axis
//     title "Texture Fill" with its picture fill, as it fills the box of
//     the value axis title "Gradient Fill".
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Chart_3D_Column_.pptx:
//     PowerPoint draws tick marks at the rows' bounds and sets each name
//     16.9 pt right of the edge, centred on its row, as it sets the value
//     labels 16.9 pt left of theirs (officeSideGap).
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     Excel: the stacked series axis titles of charts 2 and 5, 99 pt
//     high, end at their plot areas' bottoms, 478.0 and 492.5 pt down the
//     page, 23 pt above where the depth axis's middle centres them; the
//     shorter titles of charts 1 and 3 stand centred on it.
func (rd *renderer) rowLabels(p *projection, g *Group, f, plot typeset.Rect) {
	a := rd.rowAxis(p, g)
	if a == nil {
		return
	}
	edge := f.X + f.Width
	al, dir := alignLeft, 1.0
	if !p.sees([3]float64{1, 0, 0}, f.X, f.Y+float64(f.Height/2), float64(p.depth/2)) {
		// The side wall stands on the right.
		edge, al, dir = f.X, alignRight, -1
	}
	gap := labelSpacing
	ticks := len(g.Series) + 1
	if p.surface {
		ticks = len(g.Series)
	}
	if p.turned {
		gap = rd.officeSideGap(a.Style)
		if rowTicks(a) {
			for i := range ticks {
				q := p.at(edge, f.Y+f.Height, float64(float64(i)*p.rowDepth))
				rd.add(line(q.X, q.Y, q.X+float64(dir*tickLength), q.Y, a.Line))
			}
		}
	}
	step := rd.rowLabelStep(p, g, a, edge, f)
	reach := 0.0
	for i, s := range g.Series {
		if i%step != 0 {
			continue
		}
		z0, z1 := p.row(i)
		b := rd.measure(s.Name, a.Style, 0)
		if b == nil {
			continue
		}
		w, _ := b.rotated()
		pt := p.at(edge, f.Y+f.Height, (z0+z1)/2)
		reach = math.Max(reach, float64(dir*(pt.X-edge))+gap+w)
		rd.emit(b.draw(pt.X+float64(dir*(gap+float64(w/2))), pt.Y, al)...)
	}
	if b := rd.rowTitle(p, a); b != nil {
		w, h := b.rotated()
		mid := p.at(edge, f.Y+f.Height, float64(p.depth/2))
		x := edge + float64(dir*(reach+officeRowTitleGap+float64(w/2)))
		y := math.Min(mid.Y, plot.Y+plot.Height-float64(h/2))
		rd.frame(typeset.Rect{X: x - float64(w/2), Y: y - float64(h/2), Width: w, Height: h}, a.Title.Frame)
		rd.emit(b.draw(x, y, alignCenter)...)
	}
}

// rowLabelStep returns the interval of the row names rowLabels writes: 1
// for every row, or under the turned view of a surface the least k such
// that every k-th name, from the first, clears the one before it up the
// page, as Office thins the names of a surface's rows.
//
// # Corpus evidence
//
//   - litho/pptx: chart-surface's 3-D surfaces of five rows, whose names
//     stand 13 pt apart up the page in 12 pt text: PowerPoint writes Y0,
//     Y2 and Y4; its contours, 34 pt apart, all five.
func (rd *renderer) rowLabelStep(p *projection, g *Group, a *Axis, edge float64, f typeset.Rect) int {
	if !p.surface || !p.turned || len(g.Series) < 2 {
		return 1
	}
	var hs []float64
	var ys []float64
	for i, s := range g.Series {
		b := rd.measure(s.Name, a.Style, 0)
		h := 0.0
		if b != nil {
			_, h = b.rotated()
		}
		hs = append(hs, h)
		ys = append(ys, p.at(edge, f.Y+f.Height, float64(float64(i)*p.rowDepth)).Y)
	}
	for k := 1; k < len(g.Series); k++ {
		clear := true
		for i := k; i < len(g.Series) && clear; i += k {
			clear = math.Abs(ys[i]-ys[i-k]) >= (hs[i]+hs[i-k])/2
		}
		if clear {
			return k
		}
	}
	return len(g.Series)
}

// pie3D is the view of a three-dimensional pie. Under [OfficeRules] it is
// Office's camera (cam): the pie is a slab in the turned view's box, seen
// in perspective. Otherwise it is the tilt: the pie's height over its width
// and its rim's thickness over its radius, an affine drawing. perspective is
// the perspective it is drawn with: Office's pie ignores right-angled axes,
// the tilt takes them as perspective 0.
type pie3D struct {
	tilt, rim   float64
	perspective float64
	// cam is the turned view of Office's pie, cam.turned false for the
	// tilt. The slab is slab radii thick and, once fitted (fit), r
	// front-plane points in radius, its axis on the middle of cam's box.
	// face is then the page box of its top face, unexploded, and wall the
	// page height of its side wall at the front; tilt is face's height over
	// its width, what the labels read.
	cam     projection
	slab, r float64
	face    typeset.Rect
	wall    float64
}

// pieView returns the view of a three-dimensional pie group, nil for a
// flat one. A pie tilted by rotX degrees is an ellipse whose height is the
// width times the sine of rotX, and its rim pieHeight of the radius times
// the cosine; a perspective flattens the ellipse by a twentieth at 30.
// Under [OfficeRules] the pie takes Office's camera (pieSlab) and the tilt
// is set when it is fitted.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/45544.xlsx (rotX 15, perspective 0): height over
//     width 0.258, sin 15 = 0.259; rim 0.2375 of the radius.
//   - litho/pptx: chart-pie (rotX 30, perspective 30): 0.469; rim 0.233.
//   - openxmlsdk/pptx: 3D_Pie-O12-PPT-Charts.pptx (rotX 30, perspective 30):
//     0.478; rim 0.22.
//   - probe, xlsx and pptx: x65 and p65's pies with right-angled axes at
//     perspective 0, 30 and 120, Excel and PowerPoint: their silhouettes
//     139, 135 and 92 pt high, as the same pies' without; drawn with
//     perspective their top faces lie within 0.10 to 0.72 pt rms of the
//     print's, without it within 0.10 to 20.6.
func (rd *renderer) pieView(g *Group) *pie3D {
	v := rd.c.View3D
	if v == nil || !g.ThreeD || g.Kind != Pie {
		return nil
	}
	rx := clampFinite(v.RotX, 0, 90)
	persp := 0.0
	if !v.RightAngle || rd.office() {
		persp = clampFinite(v.Perspective, 0, 240)
	}
	a := rx * math.Pi / 180
	t := &pie3D{
		tilt:        detmath.Sin(a) * (1 - persp/600),
		rim:         pieHeight * detmath.Cos(a) * v.depthPercent() / 100,
		perspective: persp,
	}
	if rd.office() {
		h := 100.0
		if numeric.Positive(v.Height) {
			h = clampFinite(v.Height, 5, 500)
		}
		t.cam = projection{turned: true, cosY: 1}
		t.cam.sinX, t.cam.cosX = detmath.Sincos(a)
		t.slab = float64(pieSlab*h) / 100
	}
	return t
}

// tiltOps returns ops squeezed vertically by k about the line y = cy.
func tiltOps(ops []typeset.PathOp, cy, k float64) []typeset.PathOp {
	out := make([]typeset.PathOp, len(ops))
	for i, op := range ops {
		out[i] = op
		for j := range op.P {
			out[i].P[j].Y = cy + float64((op.P[j].Y-cy)*k)
		}
	}
	return out
}

// rim returns the outline of the rim of a tilted pie's sector of centre
// (cx, cy) and radius r between angles a0 and a1 (counter-clockwise, y
// up), the part of it in front, below the centre: nil when none is.
func (t *pie3D) rimOps(cx, cy, r, a0, a1 float64) [][]typeset.PathOp {
	lo, hi := math.Min(a0, a1), math.Max(a0, a1)
	h := float64(t.rim * r)
	var out [][]typeset.PathOp
	// The front half turns from pi to 2 pi, once a turn.
	for m := math.Floor(lo/(2*math.Pi)) - 1; m <= math.Ceil(hi/(2*math.Pi)); m++ {
		s := math.Max(lo, math.Pi+float64(2*math.Pi*m))
		e := math.Min(hi, 2*math.Pi+float64(2*math.Pi*m))
		if e-s < 1e-9 {
			continue
		}
		start := typeset.Point{X: cx + float64(r*detmath.Cos(s)), Y: cy - float64(r*detmath.Sin(s))}
		up := arc([]typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{start}}}, cx, cy, r, s, e)
		up = tiltOps(up, cy, t.tilt)
		end := typeset.Point{X: cx + float64(r*detmath.Cos(e)), Y: cy + h - float64(r*detmath.Sin(e)*t.tilt)}
		down := tiltOps(arc(nil, cx, cy+h, r, e, s), cy+h, t.tilt)
		up = append(up, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{end}})
		up = append(up, down...)
		out = append(out, append(up, typeset.PathOp{Kind: typeset.ClosePath}))
	}
	return out
}

// pieSlab is the thickness of Office's three-dimensional pie over its
// radius at hPercent 100: the slab grows with the view's height percentage
// and keeps its thickness whatever its depth percentage or tilt.
//
// # Corpus evidence
//
//   - probe, xlsx: x64-pie-camera's 32 pies, Excel, each fitted with a
//     camera of its own: 0.241 to 0.244 of the radius at perspectives 0 to
//     120, rotX 30 and 60, rotY 0 to 200, depthPercent 50 to 200 and in
//     frames 2.5 to 1 wide to 1 to 2 high; 0.122 at hPercent 50, 0.482 at
//     200.
//   - probe, pptx and docx: p64 and d64, the same pies printed by PowerPoint
//     and Word: 0.242 to 0.244, 0.124 and 0.481.
const pieSlab = 0.242

// pieSlice is a sector of a pie under Office's camera: from angle lo to hi
// counter-clockwise, y up, in radians, moved out along its middle, whose
// cosine and sine are c and s, by ex radii.
type pieSlice struct {
	lo, hi, ex, c, s float64
	// j is the slice's point.
	j int
}

// pieRingSteps is how many points of a turn the camera's fit samples on a
// rim of the pie. pieArcStep is the longest arc, in radians of the rim's
// image, a cubic draws; pieEdgeStep the longest, in radians of the rim,
// when that image is no ellipse: the cubic through the projections of
// its control points, which perspective bends away from the arc.
const (
	pieRingSteps = 96
	pieArcStep   = math.Pi / 2
	pieEdgeStep  = math.Pi / 8
)

// fit sizes and places Office's pie in room under its camera and reports
// whether it could. The pie is sized for a whole ring moved out by the
// largest explosion, ex radii: the rim one plus ex radii from the axis all
// round, whichever slices stand there, over the slab of the pie as it
// stands.
//
// The camera is the turned view's (turn): it looks at the middle of room
// from the distance at which its field of view, half the perspective,
// spans room's height. Its axis passes through the slab's middle, which it
// tilts by rotX; the view is then moved up by tan(fov/2) times the depth,
// towards the viewer, of the front of the slab's base, ex radii further
// out, in radii: cos rotX (1 + ex) - sin rotX slab/2. A pie seen from
// straight above is not moved. The projection is scaled to fill
// officeBoxFill of room's width or height, whichever binds. The side wall
// shows where the camera sees it, and an exploded slice's cut faces where
// it stands apart from its neighbour.
//
// # Corpus evidence
//
//   - probe, xlsx: x64-pie-camera's 27 unexploded pies, Excel, at
//     perspectives 0 to 120, rotX 15 to 90, rotY 0, 90 and 200, hPercent
//     50 to 200, depthPercent 50 to 200, in frames 2.5 to 1 wide and 1 to
//     2 high: litho's top faces within 0.09 to 0.55 pt rms of the print's
//     (0.73 at perspective 120), its silhouettes within 0.15 to 0.52
//     (0.63), where the tilted drawing missed them by 0.46 to 16.3 and 0.29
//     to 21.8; its sector boundaries within 0.86 to 1.09 pt rms, the white
//     border's floor, where the tilted drawing missed them by up to 29.6.
//     Each pie fitted with a camera of its own looks at the chart image's
//     middle within 2.1 pt. At rotX 15 the measure of the top face takes in
//     the side wall.
//   - probe, pptx: p64, PowerPoint: the top faces within 0.14 to 0.45 pt
//     rms (2.41 at rotX 60, where the measure takes in the side wall), the
//     silhouettes 0.38 to 0.68, the boundaries 0.87 to 1.06, where the
//     tilted drawing missed them by 0.47 to 19.2, 0.55 to 21.5 and 0.93 to
//     27.8.
//   - probe, xlsx: rotX 90 at perspective 30, the view unmoved: top face
//     0.10 pt rms; moved by the rule of rotX 30 and 60, 0.96 pt.
//   - probe, xlsx and pptx: x66 and p66's 144 exploded pies each, Excel
//     and PowerPoint, every slice moved out by 10 to 100 % at perspective
//     absent, 0, 2, 15, 30 and 60, rotY 0 and 30, rotX 15, 40 and 75: the
//     silhouettes within 0.11 to 0.39 pt rms of the print's and 0.31 to
//     0.70, where the pie sized to fill the room with its slices as they
//     stand missed them by up to 5.9 and 5.8, and the pie sized unexploded
//     with its radius divided by one plus the explosion, its slab thinned
//     with it, by up to 1.6 and 1.9. At perspective 120 within 0.58 and
//     0.48 at rotX 40 and 2.3 and 2.6 at 75, against up to 4.4 and 7.4;
//     at rotX 15 the pie stands some 35 pt above the print's whichever
//     size it takes.
//   - probe, xlsx and pptx: x66 and p66's pies under
//     BusinessPerformancetest21's chart 6 view (rotX 40, rotY 30,
//     perspective 2, legend right), the plot area automatic or stated,
//     every slice or one moved out by 25 %: within 0.19 to 0.26 and 0.54
//     to 0.69 pt rms, against 1.01 to 1.23 and 0.62 to 0.87.
//   - probe, xlsx, pptx and docx: x64, p64 and d64's exploded pies at
//     perspective 0 and 30, every slice moved out by 15 % or one by 25 %:
//     top faces within 0.07 to 0.15 pt rms in Excel and Word and 0.35 to
//     0.39 in PowerPoint, against 0.76 to 2.05 sized for the slices as
//     they stand; x65 and p65's, moved out by 5 to 100 % at rotX 15 to
//     75: silhouettes within 0.15 to 0.47 and 0.42 to 0.69.
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content's chart 6
//     (rotX 40, rotY 30, perspective 2, every slice moved out by 25 %):
//     the pie 210.2 pt wide against the reference's 211.0, where sized
//     unexploded and divided it was 204.8.
//   - litho/docx: charts-pie-doughnut's three-dimensional pie, one slice
//     moved out by 15 %: outline 13.8 to 8.2 pt rms from the reference's;
//     its cut faces show where Word's do.
//   - litho/pptx: chart-pie's pie (rotX 30, perspective 30), PowerPoint:
//     outline 1.87 to 0.66 pt rms from the reference's, sector boundaries
//     9.54 to 1.38 pt, the floor of a 144 dpi measure.
//   - litho/xlsx: charts_pie_doughnut's pie (30, 30): boundaries 6.91 to
//     1.40 pt rms.
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content's pies at
//     rotX 50, perspective 30, on pages 5 and 6: outlines 0.96 to 0.18 and
//     1.67 to 0.37 pt rms.
func (t *pie3D) fit(room typeset.Rect, ex float64) bool {
	p := &t.cam
	p.origin = typeset.Point{X: room.X + float64(room.Width/2), Y: room.Y + float64(room.Height/2)}
	p.cx, p.cy = p.origin.X, p.origin.Y
	fov := t.perspective / 2
	if fov <= 0 {
		fov = officeNoFieldOfView
	}
	tf := detmath.Tan(fov / 2 * math.Pi / 180)
	p.cam = room.Height / 2 / tf
	if !above(room.Width, 0) || !above(room.Height, 0) || !numeric.Finite(p.cam) {
		return false
	}
	shift := 0.0
	if p.cosX > 1e-9 {
		shift = float64(tf * (float64((1+ex)*p.cosX) - float64(float64(t.slab/2)*p.sinX)))
	}
	// The rim's points the fit bounds, in radii right of and behind the
	// axis, on the top and on the base.
	var pts [pieRingSteps][2]float64
	for i := range pts {
		sn, c := detmath.Sincos(2 * math.Pi * float64(i) / pieRingSteps)
		pts[i] = [2]float64{float64((1 + ex) * c), float64((1 + ex) * sn)}
	}
	h := t.slab / 2
	t.r = math.Min(room.Width, room.Height) / 2
	for range turnPasses {
		p.depth, p.ox, p.oy = 2*t.r, 0, float64(shift*t.r)
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		near := 0.0
		for _, q := range pts {
			for _, z := range [2]float64{h, -h} {
				x, y, d := p.cx+float64(q[0]*t.r), p.cy-float64(z*t.r), t.r+float64(q[1]*t.r)
				pt := p.at(x, y, d)
				x0, y0, x1, y1 = math.Min(x0, pt.X), math.Min(y0, pt.Y), math.Max(x1, pt.X), math.Max(y1, pt.Y)
				near = math.Min(near, p.view(x, y, d)[2])
			}
		}
		if !above(x1-x0, 0) || !above(y1-y0, 0) {
			return false
		}
		s := math.Min(float64(officeBoxFill*room.Width)/(x1-x0), float64(officeBoxFill*room.Height)/(y1-y0))
		if near < 0 {
			s = math.Min(s, float64((1-nearestCamera)*p.cam)/-near)
		}
		t.r *= s
	}
	p.depth, p.oy = 2*t.r, float64(shift*t.r)
	p.eyeAt = p.camera()
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i := range pieRingSteps {
		s, c := detmath.Sincos(2 * math.Pi * float64(i) / pieRingSteps)
		pt := t.point(c, s, h)
		x0, y0, x1, y1 = math.Min(x0, pt.X), math.Min(y0, pt.Y), math.Max(x1, pt.X), math.Max(y1, pt.Y)
	}
	t.face = typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
	if !above(t.face.Width, 0) {
		return false
	}
	t.tilt = t.face.Height / t.face.Width
	t.wall = t.point(0, -1, -h).Y - t.point(0, -1, h).Y
	return true
}

// point returns the page point of the pie's point u radii right of its
// axis and v behind it, at height h radii above the slab's middle.
func (t *pie3D) point(u, v, h float64) typeset.Point {
	p := &t.cam
	return p.at(p.cx+float64(u*t.r), p.cy-float64(h*t.r), t.r+float64(v*t.r))
}

// shift returns the move of slice s out of the pie, in radii right and
// behind.
func (s pieSlice) shift() (float64, float64) {
	return float64(s.ex * s.c), float64(s.ex * s.s)
}

// rimImage is the page image of a rim of the pie: the ellipse c + e1 cos t
// + e2 sin t, e1 and e2 its semi-axes, e2 a quarter turn on from e1; turn
// is 1 when it runs the way of the rim's angle, -1 against it.
type rimImage struct {
	c, e1, e2 typeset.Point
	turn      float64
}

// rimAt returns the page image of the pie's rim at height h about the point
// (u, v), and false when it is no ellipse, the rim seen edge on. A circle
// seen by the camera is a conic: the rim's points (cos a, sin a, 1) go to
// the page through the matrix m, so its image is the conic n^T q n, n the
// inverse of m and q the unit circle's.
func (t *pie3D) rimAt(u, v, h float64) (rimImage, bool) {
	p := &t.cam
	at := func(du, dv float64) [3]float64 {
		return p.view(p.cx+float64((u+du)*t.r), p.cy-float64(h*t.r), t.r+float64((v+dv)*t.r))
	}
	o, x, z := at(0, 0), at(1, 0), at(0, 1)
	// The rows give the page's right, down and scale, the columns the
	// rim's cos a, sin a and 1.
	m := [3][3]float64{
		{x[0] - o[0], z[0] - o[0], o[0]},
		{o[1] - x[1], o[1] - z[1], -o[1]},
		{(x[2] - o[2]) / p.cam, (z[2] - o[2]) / p.cam, 1 + o[2]/p.cam},
	}
	var n [3][3]float64
	for i := range 3 {
		for j := range 3 {
			a, b := m[(j+1)%3], m[(j+2)%3]
			n[i][j] = float64(a[(i+1)%3]*b[(i+2)%3]) - float64(a[(i+2)%3]*b[(i+1)%3])
		}
	}
	det := float64(float64(m[0][0]*n[0][0])+float64(m[0][1]*n[1][0])) + float64(m[0][2]*n[2][0])
	if det == 0 {
		return rimImage{}, false
	}
	var q [3][3]float64
	for i := range 3 {
		for j := range 3 {
			q[i][j] = float64(float64(n[0][i]*n[0][j])+float64(n[1][i]*n[1][j])) - float64(n[2][i]*n[2][j])
		}
	}
	a, b, c, d, e, f := q[0][0], q[0][1], q[1][1], q[0][2], q[1][2], q[2][2]
	k := float64(a*c) - float64(b*b)
	if !above(k, float64(1e-9*float64(float64(a*a)+float64(c*c)))) {
		return rimImage{}, false
	}
	cx := (float64(b*e) - float64(c*d)) / k
	cy := (float64(b*d) - float64(a*e)) / k
	g := float64(float64(d*cx)+float64(e*cy)) + f
	phi := detmath.Atan2(2*b, a-c) / 2
	sn, cs := detmath.Sincos(phi)
	l1 := float64(float64(a*float64(cs*cs))+float64(float64(2*b)*float64(sn*cs))) + float64(c*float64(sn*sn))
	l2 := float64(float64(a*float64(sn*sn))-float64(float64(2*b)*float64(sn*cs))) + float64(c*float64(cs*cs))
	if !above(-g/l1, 0) || !above(-g/l2, 0) {
		return rimImage{}, false
	}
	r1, r2 := math.Sqrt(-g/l1), math.Sqrt(-g/l2)
	turn := 1.0
	if det < 0 {
		turn = -1
	}
	return rimImage{
		c:    typeset.Point{X: p.origin.X + cx, Y: p.origin.Y + cy},
		e1:   typeset.Point{X: float64(r1 * cs), Y: float64(r1 * sn)},
		e2:   typeset.Point{X: float64(-r2 * sn), Y: float64(r2 * cs)},
		turn: turn,
	}, true
}

// at returns the page point of the ellipse at its angle a.
func (e rimImage) at(a float64) typeset.Point {
	sn, cs := detmath.Sincos(a)
	return typeset.Point{X: float64(e.c.X+float64(e.e1.X*cs)) + float64(e.e2.X*sn), Y: float64(e.c.Y+float64(e.e1.Y*cs)) + float64(e.e2.Y*sn)}
}

// angle returns the ellipse's angle of its page point q.
func (e rimImage) angle(q typeset.Point) float64 {
	dx, dy := q.X-e.c.X, q.Y-e.c.Y
	l1 := float64(e.e1.X*e.e1.X) + float64(e.e1.Y*e.e1.Y)
	l2 := float64(e.e2.X*e.e2.X) + float64(e.e2.Y*e.e2.Y)
	return detmath.Atan2((float64(dx*e.e2.X)+float64(dy*e.e2.Y))/l2, (float64(dx*e.e1.X)+float64(dy*e.e1.Y))/l1)
}

// arcOps appends to ops the page image of the pie's rim at height h about
// the point (u, v) from angle a0 to a1: arcs of its ellipse (rimAt) in
// cubics of at most pieArcStep, or of the rim seen edge on in cubics of
// at most pieEdgeStep through the projections of their control points.
// The arc ends on the projection of the rim's point at a1.
func (t *pie3D) arcOps(ops []typeset.PathOp, u, v, h, a0, a1 float64) []typeset.PathOp {
	s1, c1 := detmath.Sincos(a1)
	end := t.point(u+c1, v+s1, h)
	e, ok := t.rimAt(u, v, h)
	if !ok {
		n := numeric.ClampInt(math.Ceil(math.Abs(a1-a0)/pieEdgeStep), 1, int(4*math.Pi/pieEdgeStep))
		step := (a1 - a0) / float64(n)
		k := 4.0 / 3 * detmath.Tan(step/4)
		for i := range n {
			s, f := a0+float64(float64(i)*step), a0+float64(float64(i+1)*step)
			ss, cs := detmath.Sincos(s)
			sf, cf := detmath.Sincos(f)
			q := end
			if i < n-1 {
				q = t.point(u+cf, v+sf, h)
			}
			ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{
				t.point(u+cs-float64(k*ss), v+ss+float64(k*cs), h),
				t.point(u+cf+float64(k*sf), v+sf-float64(k*cf), h),
				q,
			}})
		}
		return ops
	}
	s0, c0 := detmath.Sincos(a0)
	t0 := e.angle(t.point(u+c0, v+s0, h))
	dir := e.turn
	if a1 < a0 {
		dir = -dir
	}
	// The ellipse's sweep, the way the rim runs, a whole turn for a whole
	// rim.
	sweep := math.Mod(float64(dir*(e.angle(end)-t0)), 2*math.Pi)
	if sweep < 0 {
		sweep += 2 * math.Pi
	}
	if sweep < 1e-9 && math.Abs(a1-a0) > math.Pi {
		sweep = 2 * math.Pi
	}
	sweep = float64(dir * sweep)
	n := pieArcs(0, sweep)
	step := sweep / float64(n)
	k := 4.0 / 3 * detmath.Tan(step/4)
	for i := range n {
		s, f := t0+float64(float64(i)*step), t0+float64(float64(i+1)*step)
		ss, cs := detmath.Sincos(s)
		sf, cf := detmath.Sincos(f)
		p, q := e.at(s), end
		if i < n-1 {
			q = e.at(f)
		}
		// The tangents at s and f, k long.
		ds := typeset.Point{X: float64(e.e2.X*cs) - float64(e.e1.X*ss), Y: float64(e.e2.Y*cs) - float64(e.e1.Y*ss)}
		df := typeset.Point{X: float64(e.e2.X*cf) - float64(e.e1.X*sf), Y: float64(e.e2.Y*cf) - float64(e.e1.Y*sf)}
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{
			{X: p.X + float64(k*ds.X), Y: p.Y + float64(k*ds.Y)},
			{X: q.X - float64(k*df.X), Y: q.Y - float64(k*df.Y)},
			q,
		}})
	}
	return ops
}

// pieArcs returns the number of cubics of at most pieArcStep from angle
// a0 to a1.
func pieArcs(a0, a1 float64) int {
	return numeric.ClampInt(math.Ceil(math.Abs(a1-a0)/pieArcStep), 1, int(4*math.Pi/pieArcStep))
}

// topOps returns the page outline of slice s's top face.
func (t *pie3D) topOps(s pieSlice) []typeset.PathOp {
	u, v := s.shift()
	h := t.slab / 2
	sn, c := detmath.Sincos(s.lo)
	ops := make([]typeset.PathOp, 1, 2*pieArcs(s.lo, s.hi)+3)
	ops[0] = typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{t.point(u+c, v+sn, h)}}
	ops = t.arcOps(ops, u, v, h, s.lo, s.hi)
	if s.hi-s.lo < 2*math.Pi-1e-9 {
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{t.point(u, v, h)}})
	}
	return append(ops, typeset.PathOp{Kind: typeset.ClosePath})
}

// eyeFrom returns the camera's foot on the pie's plane from the axis of
// slice s, in radii right and behind.
func (t *pie3D) eyeFrom(s pieSlice) (float64, float64) {
	u, v := s.shift()
	e := t.cam.eyeAt
	return (e[0]-t.cam.cx)/t.r - u, (e[2]-t.r)/t.r - v
}

// pieSide is a side of a slice the camera sees: its page outline, and the
// angles on the pie's plane of the normal Office lights it by
// (officeLight), from a0 to a1 along a stretch of side wall, outward, and
// a0 alone on a flat cut face, into the slice.
type pieSide struct {
	ops    []typeset.PathOp
	a0, a1 float64
	wall   bool
}

// sides returns the sides of slice s the camera sees, none when it sees
// none: its cut face at lo when lo is set and at hi when hi is, where it
// faces the camera, then the stretches of its side wall the camera sees,
// the rim's points whose outward normal leans towards the camera's foot on
// the pie's plane by more than the radius over the foot's distance.
func (t *pie3D) sides(s pieSlice, lo, hi bool) []pieSide {
	eu, ev := t.eyeFrom(s)
	u, v := s.shift()
	h := t.slab / 2
	var out []pieSide
	// A cut face's outward normal turns away from the slice: back from lo,
	// on from hi.
	for _, c := range [2]struct {
		on   bool
		a, n float64
	}{{lo, s.lo, 1}, {hi, s.hi, -1}} {
		sn, cs := detmath.Sincos(c.a)
		if !c.on || float64(float64(c.n*sn)*eu)-float64(float64(c.n*cs)*ev) <= 0 {
			continue
		}
		// The middle's and the rim's top and bottom, round the face the way
		// the wall runs about its normal.
		ct, cb := t.point(u, v, h), t.point(u, v, -h)
		rt, rb := t.point(u+cs, v+sn, h), t.point(u+cs, v+sn, -h)
		if c.n < 0 {
			rt, cb = cb, rt
		}
		out = append(out, pieSide{ops: []typeset.PathOp{
			{Kind: typeset.MoveTo, P: [3]typeset.Point{ct}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{rt}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{rb}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{cb}},
			{Kind: typeset.ClosePath},
		}, a0: c.a + float64(c.n*math.Pi/2)})
	}
	d := detmath.Hypot(eu, ev)
	if d <= 1 {
		return out
	}
	mid, half := detmath.Atan2(ev, eu), detmath.Acos(1/d)
	for m := math.Floor((s.lo-mid-half)/(2*math.Pi)) - 1; m <= math.Ceil((s.hi-mid+half)/(2*math.Pi))+1; m++ {
		a0 := math.Max(s.lo, mid-half+float64(2*math.Pi*m))
		a1 := math.Min(s.hi, mid+half+float64(2*math.Pi*m))
		if a1-a0 < 1e-9 {
			continue
		}
		s0, c0 := detmath.Sincos(a0)
		s1, c1 := detmath.Sincos(a1)
		ops := make([]typeset.PathOp, 0, 4+2*pieArcs(a0, a1))
		ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{t.point(u+c0, v+s0, h)}})
		ops = t.arcOps(ops, u, v, h, a0, a1)
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{t.point(u+c1, v+s1, -h)}})
		ops = t.arcOps(ops, u, v, -h, a1, a0)
		ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
		out = append(out, pieSide{ops: ops, a0: a0, a1: a1, wall: true})
	}
	return out
}

// officeLight is the light Office shades the sides of a three-dimensional
// pie by, in the camera's frame (right, up, away from the camera): a side
// whose outward normal n makes the dot product d with it is its fill
// scaled by officeAmbient plus d where d is positive, each channel at most
// full. The light comes from the upper left, in front, and turns with the
// camera, so a pie turned by rotY is lit as one that is not; the top face
// it would light to within 0.07 of the fill keeps the fill. A cut face is
// lit by the normal that points into its slice: one facing left and in
// front stays dark, one facing right is lit.
//
// # Corpus evidence
//
//   - probe, xlsx: x64's pies at rotX 15, 30 and 60, perspective 30, the
//     fill's share on the front wall by its angle on the page (270 degrees
//     at the front): 0.93, 0.86 and 0.73 at the left, falling to 0.40
//     from 316, 296 and 250 degrees on; the light fits the 62 samples
//     within 0.012 rms, 0.042 at worst, the grey, orange, blue, light blue
//     and yellow fills alike.
//   - probe, xlsx: x64's pies at perspective 0 to 120, rotY 0, 90 and 200,
//     depth 50 to 200 and the wide and tall rooms: the same shares within
//     0.035 at every angle, the light fixed to the camera; at heights of
//     50 and 200 per cent within 0.06.
//   - probe, pptx and docx: p65 and d64's pies at rotX 30: the same shares
//     as Excel's, 0.842 to 0.855 at the left, 0.40 from 296 degrees on.
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/3D_Pie-O12-PPT-Charts.pptx
//     (rotX 30, perspective 30): the blue wall 0.70 of the top's at 216
//     degrees, 0.39 from 320 on.
//   - probe, xlsx: x65's pie with every slice moved out by its radius: the
//     cut faces that face left, in front and right in front at 0.40 of
//     their fill, as the normal into the slice gives; the outward normal
//     would light the first two to about 0.8 and 0.55.
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content_TP10209823.xltx
//     (rotX 30, perspective 10, every slice moved out by a quarter): the
//     top slice's cut faces at 0.39 on the left and 0.74 on the right of
//     its fill; the normal into the slice gives 0.40 and 0.75.
var officeLight = [3]float64{-0.420, 0.455, -0.434}

// officeAmbient is the share of its fill a side of an Office pie keeps
// that officeLight does not reach (officeLight).
const officeAmbient = 0.404

// sideLight returns the light's dot product with the outward normal at
// angle a on the pie's plane as p cos a + q sin a (officeLight).
func (t *pie3D) sideLight() (p, q float64) {
	c := &t.cam
	z := float64(officeLight[1]*c.sinX) + float64(officeLight[2]*c.cosX)
	return float64(officeLight[0]*c.cosY) - float64(z*c.sinY), float64(officeLight[0]*c.sinY) + float64(z*c.cosY)
}

// sideShade returns the share of its fill a side of the pie keeps whose
// outward normal lies on the pie's plane at angle a (officeLight).
func (t *pie3D) sideShade(a float64) float64 {
	p, q := t.sideLight()
	sn, c := detmath.Sincos(a)
	return officeAmbient + math.Max(0, float64(p*c)+float64(q*sn))
}

// sidePaint returns the paint of side s of a slice moved out by (u, v)
// radii and filled with fill: a cut face its fill shaded by sideShade; a
// stretch of side wall the light does not reach its fill at
// officeAmbient, and one it reaches a gradient across the page from its
// left to its right edge through the shade of its rim's points, at most
// pieShadeStep apart and where the light leaves the wall.
func (t *pie3D) sidePaint(fill *Paint, s pieSide, u, v float64) *Paint {
	if fill == nil || fill.None {
		return fill
	}
	lit := func(f float64) typeset.Color {
		c := fill.Color
		return typeset.Color{R: math.Min(1, float64(c.R*f)), G: math.Min(1, float64(c.G*f)), B: math.Min(1, float64(c.B*f)), A: c.A}
	}
	if !s.wall {
		return &Paint{Color: lit(t.sideShade(s.a0))}
	}
	box := opsBounds(s.ops)
	n := numeric.ClampInt(math.Ceil((s.a1-s.a0)/pieShadeStep), 1, int(2*math.Pi/pieShadeStep))
	var at [int(2*math.Pi/pieShadeStep) + 4]float64
	angles := at[:0]
	for k := 0; k <= n; k++ {
		angles = append(angles, s.a0+float64((s.a1-s.a0)*float64(k)/float64(n)))
	}
	p, q := t.sideLight()
	dark := detmath.Atan2(-p, q)
	for m := math.Floor((s.a0-dark)/math.Pi) + 1; dark+float64(m*math.Pi) < s.a1; m++ {
		angles = append(angles, dark+float64(m*math.Pi))
	}
	reached := false
	for _, a := range angles {
		reached = reached || t.sideShade(a) > officeAmbient+1e-9
	}
	if !reached || box.Width <= 0 {
		return &Paint{Color: lit(t.sideShade((s.a0 + s.a1) / 2))}
	}
	stops := make([]typeset.ColorStop, 0, len(angles))
	for _, a := range angles {
		sn, c := detmath.Sincos(a)
		x := t.point(u+c, v+sn, 0).X
		stops = append(stops, typeset.ColorStop{Offset: (x - box.X) / box.Width, Color: lit(t.sideShade(a))})
	}
	return &Paint{Color: lit(t.sideShade((s.a0 + s.a1) / 2)), Shape: &shape.Paint{Kind: shape.PaintGradient, Stops: stops}}
}

// pieShadeStep is the widest arc of the rim, in radians, between two
// stops of a side wall's gradient (sidePaint): with a stop where the
// light leaves the wall, the shade then departs from the light's by under
// 0.02 of the fill at rotX 30 to 60, 0.03 at 15, the most within a few
// points of the silhouette's edge.
const pieShadeStep = math.Pi / 8

// farFirst returns the order in which the walls of slices are painted:
// the slice whose middle, half way out, lies farther from the camera's
// foot first. A wall never hides a top face, which the camera sees from
// above, so the tops are painted after every wall.
func (t *pie3D) farFirst(sl []pieSlice) []int {
	order := make([]int, len(sl))
	key := make([]float64, len(sl))
	for i, s := range sl {
		order[i] = i
		eu, ev := t.eyeFrom(s)
		key[i] = detmath.Hypot(eu-float64(s.c/2), ev-float64(s.s/2))
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(key[b], key[a]) })
	return order
}
