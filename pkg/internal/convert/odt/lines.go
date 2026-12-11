package odt

import (
	"context"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// defaultMarkerWidth is the width of a line end whose style names a
// draw:marker without its draw:marker-start-width or -end-width, which
// ODF 1.3 Part 3, 20.143 and 20.146 leave to the application.
//
// # Corpus evidence
//
//   - probe, odt: on gotenberg/gotenberg:9.4.1 an Arrow marker of no
//     stated width on a hairline prints 10 points wide.
const defaultMarkerWidth = 10.0

// lineDrawing is a draw:line as Writer draws it (ODF 1.3 Part 3, 10.3.3):
// a stroke between its ends, svg:stroke-width wide with butt caps, and
// the outlines of its draw:marker-start and draw:marker-end filled in the
// stroke's colour. Box is the bound of all of it in the coordinates of
// svg:x1 to svg:y2, the rectangle Writer wraps text around.
type lineDrawing struct {
	box   typeset.Rect
	ends  [2]typeset.Point
	width float64
	color typeset.Color
	heads [][]typeset.PathOp
}

// lineDrawing reads the line c and its graphic properties p. A line end
// carries the marker's outline scaled to draw:marker-*-width across the
// line and in proportion along it, its svg:viewBox top at the line's end
// and its bottom towards the line, or its centre at the end under
// draw:marker-*-center (20.144, 20.147); the stroke stops where the
// marker's bottom lies. A line of draw:stroke none draws nothing.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt prints its 1 cm
//     line with a 1.676 cm Arrow marker, the tip at svg:x2 and the stroke
//     ending at the marker's base, and wraps the next paragraph below the
//     marker's lowest point.
//   - probe, odt: on gotenberg/gotenberg:9.4.1 a 0.3 cm Square marker at a
//     line's start lies along the line from the start inwards; a centred
//     Arrow end has its centre on the line's end, the stroke stopping at
//     the marker's base.
func (b *builder) lineDrawing(c *odf.Element, p odf.Props) lineDrawing {
	x1, _ := odf.Length(c.A(odf.NSSVG, "x1"))
	y1, _ := odf.Length(c.A(odf.NSSVG, "y1"))
	x2, _ := odf.Length(c.A(odf.NSSVG, "x2"))
	y2, _ := odf.Length(c.A(odf.NSSVG, "y2"))
	d := lineDrawing{ends: [2]typeset.Point{{X: x1, Y: y1}, {X: x2, Y: y2}}}
	d.color = typeset.Color{R: 0x34 / 255.0, G: 0x65 / 255.0, B: 0xa4 / 255.0, A: 1}
	if col, ok := odf.ParseColor(p.Get("svg:stroke-color")); ok {
		d.color = typeset.Color{R: float64(col.R) / 255, G: float64(col.G) / 255, B: float64(col.B) / 255, A: 1}
	}
	if w, ok := odf.Length(p.Get("svg:stroke-width")); ok && numeric.PositiveFinite(w) {
		d.width = w
	}
	stroked := p.Get("draw:stroke") != "none"
	dx, dy := x2-x1, y2-y1
	length := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	if stroked && length > 0 {
		ux, uy := dx/length, dy/length
		start, end := d.ends[0], d.ends[1]
		if ops, back, ok := b.marker(p, "start", start, typeset.Point{X: -ux, Y: -uy}); ok {
			d.heads = append(d.heads, ops)
			start = typeset.Point{X: start.X + float64(back*ux), Y: start.Y + float64(back*uy)}
		}
		if ops, back, ok := b.marker(p, "end", end, typeset.Point{X: ux, Y: uy}); ok {
			d.heads = append(d.heads, ops)
			end = typeset.Point{X: end.X - float64(back*ux), Y: end.Y - float64(back*uy)}
		}
		d.ends = [2]typeset.Point{start, end}
	}
	minX, minY := math.Min(x1, x2), math.Min(y1, y2)
	maxX, maxY := math.Max(x1, x2), math.Max(y1, y2)
	grow := func(q typeset.Point) {
		minX, maxX = math.Min(minX, q.X), math.Max(maxX, q.X)
		minY, maxY = math.Min(minY, q.Y), math.Max(maxY, q.Y)
	}
	if stroked && d.width > 0 && length > 0 {
		// The butt ends of the stroke reach half its width either side.
		nx, ny := float64(-dy/length*d.width/2), float64(dx/length*d.width/2)
		for _, e := range d.ends {
			grow(typeset.Point{X: e.X + nx, Y: e.Y + ny})
			grow(typeset.Point{X: e.X - nx, Y: e.Y - ny})
		}
	}
	for _, h := range d.heads {
		for _, op := range h {
			n := 1
			switch op.Kind {
			case typeset.CurveTo:
				n = 3
			case typeset.ClosePath:
				n = 0
			case typeset.MoveTo, typeset.LineTo:
			}
			for _, q := range op.P[:n] {
				grow(q)
			}
		}
	}
	if !stroked {
		d.width = -1
	}
	d.box = typeset.Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}
	return d
}

// lineFloor is how far below the top of its paragraph's area the box of
// a line anchored to the paragraph starts at the least: two twips, past
// the twip within which Writer finds a frame touching the line before
// the paragraph.
const lineFloor = 0.1

// lineOf returns the drawing of the line c placed by g. A line anchored
// to a paragraph and placed from it keeps its box [lineFloor] below the
// paragraph's top, what it draws above that overflowing the box: Writer
// wraps the lines before a paragraph around a frame or a shape that
// reaches above it or touches them, never around a line.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt draws its arrow 2.2
//     points into the line before the arrow's paragraph, which stays.
//   - probe, odt: on gotenberg/gotenberg:9.4.1 lines whose stroke or
//     marker reaches 0.1 and 0.15 cm above their paragraph, and one whose
//     ends lie 0.5 cm above it, leave the line before the paragraph in
//     place, where a text frame or a rectangle 0.1 cm above it moves that
//     line below itself.
func (b *builder) lineOf(c *odf.Element, g frameGeom) lineDrawing {
	d := b.lineDrawing(c, g.props)
	if (g.anchor == "paragraph" || g.anchor == "char") && (g.vrel == "" || g.vrel == "paragraph" || g.vrel == "paragraph-content") && d.box.Y < lineFloor {
		d.box.Height = math.Max(0, d.box.Y+d.box.Height-lineFloor)
		d.box.Y = lineFloor
	}
	return d
}

// marker returns the outline of the line end named by draw:marker-<end>
// at the point at, the line leaving the marker in the unit direction out
// (pointing away from the line), and how far back along the line the
// stroke stops; ok is false when the end has no marker.
func (b *builder) marker(p odf.Props, end string, at, out typeset.Point) ([]typeset.PathOp, float64, bool) {
	name := p.Get("draw:marker-" + end)
	if name == "" {
		return nil, 0, false
	}
	m := b.draws().Markers[name]
	if m == nil || !(m.ViewBox[2] > 0) || !(m.ViewBox[3] > 0) {
		return nil, 0, false
	}
	ops, _ := svg.PathData(m.D)
	if len(ops) == 0 {
		return nil, 0, false
	}
	w, ok := odf.Length(p.Get("draw:marker-" + end + "-width"))
	if !ok || !numeric.PositiveFinite(w) {
		w = defaultMarkerWidth
	}
	h := float64(w * m.ViewBox[3] / m.ViewBox[2])
	// The viewBox's top lies on the line's end and its bottom h back
	// along the line; a centred marker moves forward by half of h.
	shift := 0.0
	if p.Get("draw:marker-"+end+"-center") == "true" {
		shift = float64(h / 2)
	}
	// across is the line's left normal of out.
	nx, ny := -out.Y, out.X
	place := func(q typeset.Point) typeset.Point {
		across := float64((q.X-m.ViewBox[0])/m.ViewBox[2]-0.5) * w
		along := shift - float64((q.Y-m.ViewBox[1])/m.ViewBox[3]*h)
		return typeset.Point{X: at.X + float64(along*out.X) + float64(across*nx), Y: at.Y + float64(along*out.Y) + float64(across*ny)}
	}
	placed := make([]typeset.PathOp, len(ops))
	for i, op := range ops {
		placed[i] = op
		for j := range op.P {
			placed[i].P[j] = place(op.P[j])
		}
	}
	return placed, h - shift, true
}

// picture returns the line's picture, its box d.box.
func (d lineDrawing) picture() *layout.Picture {
	w, h := math.Max(d.box.Width, 1), math.Max(d.box.Height, 1)
	pic := &layout.Picture{Width: w, Height: h}
	pic.Vector = func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		if d.width < 0 {
			return nil
		}
		ox, oy := r.X-d.box.X, r.Y-d.box.Y
		at := func(q typeset.Point) typeset.Point { return typeset.Point{X: q.X + ox, Y: q.Y + oy} }
		out := []typeset.Fragment{&typeset.Path{
			Ops:    []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{at(d.ends[0])}}, {Kind: typeset.LineTo, P: [3]typeset.Point{at(d.ends[1])}}},
			Stroke: &typeset.Stroke{Color: d.color, Width: d.width, Cap: typeset.ButtCap, Join: typeset.RoundJoin},
		}}
		for _, head := range d.heads {
			ops := make([]typeset.PathOp, len(head))
			for i, op := range head {
				ops[i] = op
				for j := range op.P {
					ops[i].P[j] = at(op.P[j])
				}
			}
			out = append(out, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: d.color}})
		}
		return out
	}
	return pic
}

// ellipsePart returns the SVG path data of a draw:ellipse or draw:circle
// of kind section, cut or arc in a w by h box (ODF 1.3 Part 3, 19.147
// draw:kind, 19.200 draw:start-angle, 19.144 draw:end-angle), whether it
// is open (an arc, stroked and never filled), and the bounds of what it
// draws in that box; "" for a whole one. The part runs counterclockwise
// from the start angle to the end angle, angles in degrees on the circle
// the ellipse is a scaled copy of: a section closes through the centre, a
// cut along the chord. Writer places and wraps the part by its bounds.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt prints its section
//     from 311.97 to 237.53 degrees as a pie missing its lower wedge, and
//     the paragraph after it a line below the wedge's two lowest points,
//     7.8 points above the ellipse's bottom.
//   - probe, odt: on gotenberg/gotenberg:9.4.1 a 4 by 3 cm ellipse from 30
//     to 300 degrees meets its bounds at the point (rx cos 300, ry sin
//     300) from its centre, not at the polar angle 300; an arc prints its
//     line alone.
func ellipsePart(c *odf.Element, w, h float64) (string, bool, typeset.Rect) {
	kind := c.A(odf.NSDraw, "kind")
	if kind != "section" && kind != "cut" && kind != "arc" {
		return "", false, typeset.Rect{}
	}
	start, okS := odf.ParseAngle(c.A(odf.NSDraw, "start-angle"), false)
	end, okE := odf.ParseAngle(c.A(odf.NSDraw, "end-angle"), false)
	if !okS {
		start = 0
	}
	if !okE {
		end = 360
	}
	sweep := math.Mod(end-start, 360)
	if sweep < 0 {
		sweep += 360
	}
	if sweep == 0 {
		return "", false, typeset.Rect{}
	}
	rx, ry := float64(w/2), float64(h/2)
	point := func(deg float64) (float64, float64) {
		sin, cos := detmath.SincosDegrees(deg)
		return rx + float64(rx*cos), ry - float64(ry*sin)
	}
	sx, sy := point(start)
	ex, ey := point(end)
	minX, minY, maxX, maxY := math.Min(sx, ex), math.Min(sy, ey), math.Max(sx, ex), math.Max(sy, ey)
	if kind == "section" {
		minX, minY, maxX, maxY = math.Min(minX, rx), math.Min(minY, ry), math.Max(maxX, rx), math.Max(maxY, ry)
	}
	for a := 0.0; a < 360; a += 90 {
		if off := math.Mod(a-start+360, 360); off <= sweep {
			x, y := point(a)
			minX, minY, maxX, maxY = math.Min(minX, x), math.Min(minY, y), math.Max(maxX, x), math.Max(maxY, y)
		}
	}
	bounds := typeset.Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}
	large := 0
	if sweep > 180 {
		large = 1
	}
	arc := fmt.Sprintf("M%g %gA%g %g 0 %d 0 %g %g", sx, sy, rx, ry, large, ex, ey)
	switch kind {
	case "section":
		return fmt.Sprintf("M%g %gL", rx, ry) + arc[1:] + "Z", false, bounds
	case "cut":
		return arc + "Z", false, bounds
	}
	return arc, true, bounds
}

// frameOutline gives st, the box of a text frame of geometry g whose text
// box is k, the outline Writer draws for it: a frame whose graphic style
// sets draw:stroke solid is outlined in svg:stroke-color at
// svg:stroke-width, a hairline when the style states none, in place of
// its fo:border (ODF 1.3 Part 3, 20.148, 20.150, 20.152), and a text box
// of draw:corner-radius (19.137) rounds the frame's corners, each radius
// cut to half the frame's width across and half its height down. It
// reports whether it rounded the corners: Writer does not cut a rounded
// frame's text at its corners.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt outlines a 5.102 by
//     2.117 cm frame of radius 1.799 cm in a blue hairline, its corners
//     1.799 cm across and 1.058 cm down, its text starting left of the
//     curve.
//   - probe, odt: on gotenberg/gotenberg:9.4.1 frames of draw:stroke solid
//     print a hairline outline of their stroke colour whatever fo:border
//     says, a 0.1 cm one at 0.1 cm; a 0.6 cm radius rounds a 5 by 2 cm
//     frame by 0.6 cm, a 3 cm one by 2.5 cm across and 1 cm down.
func frameOutline(st *css.Style, k *odf.Element, g frameGeom) bool {
	if g.props.Get("draw:stroke") == "solid" {
		bd := css.Border{Width: css.MinBorderStroke, Style: css.Solid, Color: css.Color{R: 0x34 / 255.0, G: 0x65 / 255.0, B: 0xa4 / 255.0, A: 1}}
		if col, ok := odf.ParseColor(g.props.Get("svg:stroke-color")); ok {
			bd.Color = cssColor(col)
		}
		if w, ok := odf.Length(g.props.Get("svg:stroke-width")); ok && w > bd.Width {
			bd.Width = w
		}
		st.Border = [4]css.Border{bd, bd, bd, bd}
	}
	r, ok := odf.Length(k.A(odf.NSDraw, "corner-radius"))
	if !ok || !numeric.PositiveFinite(r) || !g.hasW || !g.hasH {
		return false
	}
	rad := css.Radius{H: css.Pts(math.Min(r, g.w/2)), V: css.Pts(math.Min(r, g.h/2))}
	st.BorderRadius = [4]css.Radius{rad, rad, rad, rad}
	return true
}

// measure lays out the dimension line c of geometry g as Writer prints
// it ([odf.LayMeasure], [odf.WriterMeasure]); ok is false for one it
// does not draw.
func (b *builder) measure(c *odf.Element, g frameGeom) (*odf.Measure, bool) {
	return odf.LayMeasure(b.ctx, c, g.props, b.draws(), odf.WriterMeasure, odf.MeasureTextStyle(b.styles, b.scope, c, true), b.fonts)
}

// measurePicture returns the picture of the dimension line m, its box
// m.Bounds.
func measurePicture(m *odf.Measure) *layout.Picture {
	w, h := math.Max(m.Bounds.Width, 1), math.Max(m.Bounds.Height, 1)
	pic := &layout.Picture{Width: w, Height: h}
	pic.Vector = func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return m.Draw(r.X-m.Bounds.X, r.Y-m.Bounds.Y)
	}
	return pic
}
