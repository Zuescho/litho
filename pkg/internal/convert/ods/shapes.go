package ods

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The colours of LibreOffice's drawing item pool, which a shape takes when
// no style, not even the document's default graphic style, sets one.
var (
	poolFill   = odf.Color{R: 0x72, G: 0x9f, B: 0xcf}
	poolStroke = odf.Color{R: 0x34, G: 0x65, B: 0xa4}
)

// measureHairline is the width LibreOffice strokes a dimension line of no
// stroke width at: the 0.1 point every page of its PDF starts with, the
// line naming no width of its own, where its guides are stroked at 0.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/LargeAnchorOffset.ods, sc/tdf137576_Measureline.ods,
//     sc/tdf137081_RTL_page_anchored.ods and sc/measurelineHideColSave.ods
//     stroke the dimension line under the page's "0.1 w" and each guide
//     under "0 w".
const measureHairline = 0.1

// The dimension line defaults of LibreOffice's drawing item pool, in
// points: the dimension line 0.8 cm from the measured points, the guides
// starting 1 mm from them and passing the dimension line by 2 mm, the
// arrowheads 2 mm wide (ODF 1.3, Part 3, 20.98 draw:line-distance, 20.90
// draw:guide-overhang, 20.89 draw:guide-distance).
const (
	measureLineDistance  = 0.8 / 2.54 * 72
	measureGuideOverhang = 0.2 / 2.54 * 72
	measureGuideDistance = 0.1 / 2.54 * 72
	measureArrowWidth    = 0.2 / 2.54 * 72
)

// shapeElement reports a drawing shape of ODF 1.3, Part 3, 10.3 and 10.6
// that [reader.shape] draws.
func shapeElement(el *odf.Element) bool {
	if el.Name.Space != odf.NSDraw {
		return false
	}
	switch el.Name.Local {
	case "custom-shape", "rect", "ellipse", "circle", "line", "polyline", "polygon", "path", "regular-polygon", "measure", "connector", "caption":
		return true
	}
	return false
}

// shapeArt is what a shape paints, in sheet coordinates: draw returns
// its fragments, and bounds the box they cover.
type shapeArt struct {
	draw   func(ctx context.Context) []typeset.Fragment
	bounds typeset.Rect
	// line is a dimension line's ends, which its text follows.
	line [4]float64
	// logic, when set, is the shape's unturned box, which the anchors of
	// a shape resized with its cells place (ODF 1.3, Part 3, 19.661
	// table:end-cell-address); nil for a line or a dimension line, whose
	// ends place it.
	logic *logicBox
	// picture marks the art of a turned picture, which is no shape
	// ([sheet.Drawing.Shape]).
	picture bool
	// text is the text the shape shows ([sheet.Drawing.Text]), "" for
	// none.
	text string
	// field, when not nil, makes the art of a form control a form field
	// ([sheet.Drawing.Field]); its functions draw in the box of logic.
	field *ctrlField
}

// ctrlField is the form field of a control's art: the field, and what
// stays on the page and what the widget draws, in the control's unturned
// box (0, 0, w, h) of its logicBox.
type ctrlField struct {
	f typeset.Field
	// page draws what stays on the page, nil for nothing.
	page func(ctx context.Context, box typeset.Rect) []typeset.Fragment
	// widget returns the widget's rectangle, its on and its off drawing.
	widget func(ctx context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment)
}

// logicBox is a shape's unturned box: its corner (x, y) on the sheet, its
// size w by h, the linear part lin of its transform about that corner,
// and what local draws in the box (0, 0, w, h).
type logicBox struct {
	x, y, w, h float64
	lin        typeset.Matrix
	local      func(ctx context.Context, box typeset.Rect) []typeset.Fragment
}

// shape reads a drawing shape (ODF 1.3, Part 3, 10.3 and 10.6) into a
// drawing whose picture paints its geometry with its fill and stroke, under
// its draw:transform, as Calc's drawing layer prints it, its text over it
// ([reader.shapeTextOf]); at is its anchor cell, nil for a shape of the
// sheet. The text of a line or a connector is not drawn.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/legacycellanchoredrotatedhiddenshape.ods prints
//     no shape, its anchor row hidden.
//   - libreoffice/ods: sc/LargeAnchorOffset.ods prints its dimension line
//     from the left edge of its anchor column E.
//   - libreoffice/ods: sc/hideColsShow.ods prints its shape 15 mm right of
//     its anchor column C.
func (r *reader) shape(ts *tableState, el *odf.Element, at *sheet.Anchor) {
	if at != nil && (ts.rowHidden || ts.colHidden(at.Column)) {
		// Calc hides a shape whose anchor cell is in a hidden row or
		// column.
		return
	}
	p := r.styles.Resolve(odf.ScopeContent, odf.FamilyGraphic, el.A(odf.NSDraw, "style-name"), odf.GraphicProps)
	paint, hatch := r.shapePaint(p), r.shapeHatch(p)
	line := r.shapeLine(p)
	// Calc writes the position of a shape anchored to a cell from the
	// cell's corner.
	dx, dy := 0.0, 0.0
	if at != nil {
		dx, dy = ts.colLeft(at.Column), ts.rowY
	}
	var art shapeArt
	var ok bool
	switch el.Name.Local {
	case "line", "connector":
		art, ok = lineArt(el, line, dx, dy)
	case "measure":
		art, ok = measureArt(el, line, p, dx, dy)
		if ok {
			r.measureText(el, &art)
		}
	default:
		art, ok = r.geometryArt(el, paint, hatch, line, dx, dy)
	}
	if !ok {
		return
	}
	if hasText(el) && el.Name.Local != "measure" {
		if art.logic == nil {
			r.warn("shape-text", warn.ContentUnsupported, warn.Omitted, "the text of lines and connectors is not drawn")
		} else {
			art = r.withText(art, r.shapeTextOf(el, el.A(odf.NSDraw, "style-name"), p, el.Name.Local == "custom-shape"))
		}
	}
	r.place(ts, el, at, art)
}

// hasText reports a shape with text in its paragraphs.
func hasText(el *odf.Element) bool {
	for _, c := range el.Children {
		if c.Is(odf.NSText, "p") && strings.TrimSpace(c.TextContent()) != "" {
			return true
		}
	}
	return false
}

// place adds the drawing of art to the sheet: anchored to the cell at,
// the offset from its corner kept, and its bottom-right corner to the
// cell table:end-cell-address names when the shape gives one, as Calc
// resizes a shape with its cells; from the sheet's origin when at is nil.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/formula-across-sheets.ods prints no line, its
//     ends both left of the sheet's origin.
func (r *reader) place(ts *tableState, el *odf.Element, at *sheet.Anchor, art shapeArt) {
	if r.drawings >= maxDrawings {
		r.warn("too-many-drawings", warn.LimitReached, warn.Omitted, fmt.Sprintf("pictures and charts past %d are not drawn", maxDrawings))
		return
	}
	b := art.bounds
	if b.X+b.Width <= 0 || b.Y+b.Height <= 0 {
		// A shape wholly left of or above the sheet's origin prints
		// nowhere.
		return
	}
	if !numeric.Positive(b.Width) {
		b.Width = 1
	}
	if !numeric.Positive(b.Height) {
		b.Height = 1
	}
	draw := art.draw
	pic := &layout.Picture{Width: b.Width, Height: b.Height}
	pic.Vector = func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		sx, sy := rect.Width/b.Width, rect.Height/b.Height
		m := typeset.Matrix{A: sx, D: sy, E: rect.X - float64(b.X*sx), F: rect.Y - float64(b.Y*sy)}
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: draw(ctx)}}
	}
	// local maps the control's unturned box into the box rect the drawing
	// is drawn in ([fieldOf]).
	local := func(rect typeset.Rect) typeset.Matrix {
		lb := art.logic
		sx, sy := rect.Width/b.Width, rect.Height/b.Height
		m := lb.lin
		m.E, m.F = lb.x, lb.y
		return mul(typeset.Matrix{A: sx, D: sy, E: rect.X - float64(b.X*sx), F: rect.Y - float64(b.Y*sy)}, m)
	}
	if draw == nil {
		pic = nil
	}
	d := sheet.Drawing{Name: el.A(odf.NSDraw, "name"), Alt: odf.Describe(el), Decorative: r.decorative(el), Shape: !art.picture, Text: art.text, Picture: pic, Width: b.Width, Height: b.Height, Unbounded: true}
	end, resize := cellRef(el.A(odf.NSTable, "end-cell-address"))
	switch {
	case at == nil:
		d.Absolute, d.X, d.Y = true, max(b.X, 0), max(b.Y, 0)
	case resize && art.logic != nil && art.logic.w > 0 && art.logic.h > 0:
		// Calc sets the unturned box of a shape resized with its cells
		// from its anchors, then turns it about its corner
		// (ScDrawLayer::InitializeCellAnchoredObj, lcl_SetLogicRectFromAnchor).
		lb := art.logic
		ex, _ := odf.Length(el.A(odf.NSTable, "end-x"))
		ey, _ := odf.Length(el.A(odf.NSTable, "end-y"))
		d.From = sheet.Anchor{Row: at.Row, Column: at.Column, DX: lb.x - ts.colLeft(at.Column), DY: lb.y - ts.rowY}
		d.To = &sheet.Anchor{Row: end.row, Column: end.col, DX: max(ex, 0), DY: max(ey, 0)}
		d.Width, d.Height = lb.w, lb.h
		d.Painted = &typeset.Rect{X: b.X - lb.x, Y: b.Y - lb.y, Width: b.Width, Height: b.Height}
		resized := func(rect typeset.Rect) typeset.Matrix {
			return mul(translation(rect.X, rect.Y), mul(lb.lin, typeset.Matrix{A: rect.Width / lb.w, D: rect.Height / lb.h}))
		}
		local = resized
		if pic != nil {
			pic.Width, pic.Height = lb.w, lb.h
			pic.Vector = func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
				return []typeset.Fragment{&typeset.Group{Transform: resized(rect), Opacity: 1, Content: lb.local(ctx, typeset.Rect{Width: lb.w, Height: lb.h})}}
			}
		}
	default:
		d.From = sheet.Anchor{Row: at.Row, Column: at.Column, DX: b.X - ts.colLeft(at.Column), DY: b.Y - ts.rowY}
	}
	if art.field != nil && art.logic != nil {
		d.Field = drawingField(art.field, art.logic, local)
	}
	r.drawings++
	ts.sh.Drawings = append(ts.sh.Drawings, d)
}

// drawingField returns the sheet field of the control field cf of
// unturned box lb, local mapping that box into the box its drawing is
// drawn in: a control turned or sheared by its transform is no field.
func drawingField(cf *ctrlField, lb *logicBox, local func(typeset.Rect) typeset.Matrix) *sheet.DrawingField {
	in := typeset.Rect{Width: lb.w, Height: lb.h}
	df := &sheet.DrawingField{Field: cf.f}
	if cf.page != nil {
		df.Page = func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Group{Transform: local(box), Opacity: 1, Content: cf.page(ctx, in)}}
		}
	}
	df.Widget = func(ctx context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment, bool) {
		m := local(box)
		if m.B != 0 || m.C != 0 || !(m.A > 0) || !(m.D > 0) {
			return typeset.Rect{}, nil, nil, false
		}
		r, on, off := cf.widget(ctx, in)
		wrap := func(frags []typeset.Fragment) []typeset.Fragment {
			if len(frags) == 0 {
				return nil
			}
			return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: frags}}
		}
		x, y := apply(m, r.X, r.Y)
		return typeset.Rect{X: x, Y: y, Width: r.Width * m.A, Height: r.Height * m.D}, wrap(on), wrap(off), true
	}
	return df
}

// turnEpsilon is the slack under which a transform's shear or a text's
// angle reads as none, against the rounding of the trigonometry that
// builds it.
const turnEpsilon = 1e-9

// shapePaint reads the fill of graphic properties p (ODF 1.3, Part 3,
// 20.118 draw:fill and the properties it selects), nil for none: a fill
// no style sets is solid, as LibreOffice's item pool gives it. A gradient
// is drawn linear or axial between its colours, the other kinds radial; a
// picture fill is drawn as the fill colour, with a warning; a hatch paints
// the fill colour under its lines when draw:fill-hatch-solid is true,
// nothing else ([reader.shapeHatch] draws the lines).
func (r *reader) shapePaint(p odf.Props) *shape.Paint {
	kind, ok := p.Lookup("draw:fill")
	if !ok {
		kind = "solid"
	}
	alpha := 1.0
	if v, ok := odf.Percent(p.Get("draw:opacity")); ok {
		alpha = math.Max(0, math.Min(1, v))
	} else if v, ok := odf.Percent(p.Get("draw:transparency")); ok {
		alpha = math.Max(0, math.Min(1, 1-v))
	}
	col := func(c odf.Color) typeset.Color {
		return typeset.Color{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255, A: alpha}
	}
	solid := func() *shape.Paint {
		c, ok := odf.ParseColor(p.Get("draw:fill-color"))
		if !ok {
			c = poolFill
		}
		return &shape.Paint{Kind: shape.PaintSolid, Color: col(c)}
	}
	switch kind {
	case "none":
		return nil
	case "gradient":
		g := r.drawStyles().Gradients[p.Get("draw:fill-gradient-name")]
		if g == nil {
			return solid()
		}
		// ODF's draw:angle turns counterclockwise from a start colour at
		// the top (19.112); the paint's angle clockwise from the x axis.
		pt := &shape.Paint{Kind: shape.PaintGradient, Angle: math.Mod(90-g.Angle+720, 360)}
		s, e := col(g.Start), col(g.End)
		switch g.Style {
		case "", "linear":
			pt.Stops = []typeset.ColorStop{{Offset: 0, Color: s}, {Offset: 1, Color: e}}
		case "axial":
			pt.Stops = []typeset.ColorStop{{Offset: 0, Color: e}, {Offset: 0.5, Color: s}, {Offset: 1, Color: e}}
		default:
			pt.Radial = true
			pt.Stops = []typeset.ColorStop{{Offset: 0, Color: e}, {Offset: 1, Color: s}}
		}
		return pt
	case "hatch":
		// The lines are drawn over this ([reader.shapeHatch]).
		if p.Get("draw:fill-hatch-solid") == "true" {
			return solid()
		}
		return nil
	case "bitmap":
		r.warn("shape-fill", warn.ContentUnsupported, warn.Approximated, "picture fills of drawing shapes are drawn as their fill colour")
		return solid()
	}
	return solid()
}

// hatchArt draws a hatch's lines over the area ops encloses within box,
// nil for no hatch.
type hatchArt func(ops []typeset.PathOp, box typeset.Rect) []typeset.Fragment

// shapeHatch returns the hatch the graphic properties p fill a shape with
// (ODF 1.3, Part 3, 20.145 draw:fill-hatch-name, 16.42.5 draw:hatch), nil
// for another fill: its lines draw:distance apart through the top-left
// corner of the shape's box, clipped to the shape, as Calc draws them, over
// the colour [reader.shapePaint] paints under a solid hatch.
//
// # Corpus evidence
//
//   - probe, ods: through gotenberg/gotenberg:9.10.3, Calc draws a
//     rectangle's horizontal hatch of draw:distance 0.5 cm in 0.1-point
//     lines 14.2 points apart from the shape's top edge.
func (r *reader) shapeHatch(p odf.Props) hatchArt {
	if p.Get("draw:fill") != "hatch" {
		return nil
	}
	h := r.drawStyles().Hatches[p.Get("draw:fill-hatch-name")]
	if h == nil {
		return nil
	}
	alpha := 1.0
	if v, ok := odf.Percent(p.Get("draw:opacity")); ok {
		alpha = math.Max(0, math.Min(1, v))
	} else if v, ok := odf.Percent(p.Get("draw:transparency")); ok {
		alpha = math.Max(0, math.Min(1, 1-v))
	}
	col := typeset.Color{R: float64(h.Color.R) / 255, G: float64(h.Color.G) / 255, B: float64(h.Color.B) / 255, A: alpha}
	style := office.ParseHatchStyle(h.Style)
	return func(ops []typeset.PathOp, box typeset.Rect) []typeset.Fragment {
		lines := office.HatchLines(style, h.Distance, h.Rotation, box)
		if lines == nil {
			return nil
		}
		return []typeset.Fragment{&typeset.Group{
			Transform: typeset.Identity, Opacity: 1,
			Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{}},
			Content: []typeset.Fragment{&typeset.Path{Ops: lines, Stroke: &typeset.Stroke{Color: col, Width: office.HatchLineWidth}}},
		}}
	}
}

// shapeStroke is a shape's line: a shape.Line, drawn as the thinnest
// line the device draws when hairline is set.
type shapeStroke struct {
	line     shape.Line
	hairline bool
	// startArrow and endArrow are the widths of the arrowheads at the
	// line's ends, 0 for none.
	startArrow, endArrow float64
}

// hairlineWidth is the width a hairline's arrowheads and dashes are sized
// for: half a point.
const hairlineWidth = 0.5

// shapeLine reads the stroke of graphic properties p (ODF 1.3, Part 3,
// 20.167 draw:stroke, 20.410 svg:stroke-width, 20.408 svg:stroke-color,
// 20.168 draw:stroke-dash, 20.146 and 20.143 the markers), nil for none:
// a stroke no style sets is a solid hairline, as LibreOffice's item pool
// gives it.
func (r *reader) shapeLine(p odf.Props) *shapeStroke {
	stroke, ok := p.Lookup("draw:stroke")
	if !ok {
		stroke = "solid"
	}
	if stroke == "none" {
		return nil
	}
	w, _ := odf.Length(p.Get("svg:stroke-width"))
	w = max(w, 0)
	c, ok := odf.ParseColor(p.Get("svg:stroke-color"))
	if !ok {
		c = poolStroke
	}
	s := &shapeStroke{line: shape.Line{Width: w, Color: typeset.Color{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255, A: 1}, Join: typeset.RoundJoin}}
	if v, ok := odf.Percent(p.Get("svg:stroke-opacity")); ok {
		s.line.Color.A = math.Max(0, math.Min(1, v))
	}
	if w == 0 {
		s.line.Width, s.hairline = hairlineWidth, true
	}
	if stroke == "dash" {
		if d := r.drawStyles().Dashes[p.Get("draw:stroke-dash")]; d != nil {
			s.line.Dash = d.DashArray(s.line.Width)
		}
	}
	switch p.Get("svg:stroke-linecap") {
	case "round":
		s.line.Cap = typeset.RoundCap
	case "square":
		s.line.Cap = typeset.SquareCap
	}
	arrow := func(end string) float64 {
		if p.Get("draw:marker-"+end) == "" {
			return 0
		}
		if mw, ok := odf.Length(p.Get("draw:marker-" + end + "-width")); ok && mw > 0 {
			return mw
		}
		return measureArrowWidth
	}
	s.startArrow, s.endArrow = arrow("start"), arrow("end")
	return s
}

// stroke returns the fragments that stroke ops with s.
func (s *shapeStroke) stroke(ops []typeset.PathOp) []typeset.Fragment {
	if s == nil || s.line.Color.A <= 0 || len(ops) < 2 {
		return nil
	}
	out := shape.Stroke(ops, s.line)
	if s.hairline {
		for _, f := range out {
			if p, ok := f.(*typeset.Path); ok && p.Stroke != nil {
				p.Stroke.Width = 0
			}
		}
	}
	return out
}

// arrowhead returns a filled triangle of width w and a length of 1.5
// widths whose tip is (x, y), pointing away from (fx, fy), in colour c:
// the "Arrow" marker of LibreOffice's line ends (its svg:viewBox is 20 by
// 30).
func arrowhead(x, y, fx, fy, w float64, c typeset.Color) typeset.Fragment {
	dx, dy := x-fx, y-fy
	n := detmath.Hypot(dx, dy)
	if n == 0 {
		return nil
	}
	ux, uy := dx/n, dy/n
	l := 1.5 * w
	bx, by := x-float64(ux*l), y-float64(uy*l)
	pt := func(px, py float64) [3]typeset.Point { return [3]typeset.Point{{X: px, Y: py}} }
	return &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: pt(x, y)},
		{Kind: typeset.LineTo, P: pt(bx-float64(uy*w/2), by+float64(ux*w/2))},
		{Kind: typeset.LineTo, P: pt(bx+float64(uy*w/2), by-float64(ux*w/2))},
		{Kind: typeset.ClosePath},
	}, Fill: &typeset.Fill{Color: c}}
}

// segment returns the path of the line from (x1, y1) to (x2, y2).
func segment(x1, y1, x2, y2 float64) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x1, Y: y1}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x2, Y: y2}}},
	}
}

// bounds returns the bounding box of the points pts, grown by pad.
func bounds(pts [][2]float64, pad float64) typeset.Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range pts {
		x0, y0 = math.Min(x0, p[0]), math.Min(y0, p[1])
		x1, y1 = math.Max(x1, p[0]), math.Max(y1, p[1])
	}
	if math.IsInf(x0, 0) {
		return typeset.Rect{}
	}
	return typeset.Rect{X: x0 - pad, Y: y0 - pad, Width: x1 - x0 + 2*pad, Height: y1 - y0 + 2*pad}
}

// lineEnds reads a line's or a connector's svg:x1, svg:y1, svg:x2 and
// svg:y2 (ODF 1.3, Part 3, 19.568 to 19.573), moved by (dx, dy).
func lineEnds(el *odf.Element, dx, dy float64) (x1, y1, x2, y2 float64, ok bool) {
	x1, ok1 := odf.Length(el.A(odf.NSSVG, "x1"))
	y1, ok2 := odf.Length(el.A(odf.NSSVG, "y1"))
	x2, ok3 := odf.Length(el.A(odf.NSSVG, "x2"))
	y2, ok4 := odf.Length(el.A(odf.NSSVG, "y2"))
	return x1 + dx, y1 + dy, x2 + dx, y2 + dy, ok1 && ok2 && ok3 && ok4
}

// lineArt draws a draw:line or draw:connector (ODF 1.3, Part 3, 10.3.3 and
// 10.3.10) as the straight line between its ends, with its arrowheads.
func lineArt(el *odf.Element, s *shapeStroke, dx, dy float64) (shapeArt, bool) {
	x1, y1, x2, y2, ok := lineEnds(el, dx, dy)
	if !ok || s == nil {
		return shapeArt{}, false
	}
	pad := math.Max(s.line.Width, math.Max(s.startArrow, s.endArrow))
	return shapeArt{
		bounds: bounds([][2]float64{{x1, y1}, {x2, y2}}, pad),
		draw: func(context.Context) []typeset.Fragment {
			out := s.stroke(segment(x1, y1, x2, y2))
			if s.startArrow > 0 {
				out = appendFrag(out, arrowhead(x1, y1, x2, y2, s.startArrow, s.line.Color))
			}
			if s.endArrow > 0 {
				out = appendFrag(out, arrowhead(x2, y2, x1, y1, s.endArrow, s.line.Color))
			}
			return out
		},
	}, true
}

// appendFrag appends f to out when it is not nil.
func appendFrag(out []typeset.Fragment, f typeset.Fragment) []typeset.Fragment {
	if f == nil {
		return out
	}
	return append(out, f)
}

// measureArt draws a draw:measure (ODF 1.3, Part 3, 10.3.12), its points
// moved by (dx, dy), as LibreOffice draws a dimension line: the
// dimension line draw:line-distance to the left of the way from its
// first point to its second, with its arrowheads, and a guide from each
// point, starting draw:guide-distance from it and passing the dimension
// line by draw:guide-overhang, the first and the second guide reaching
// draw:start-guide and draw:end-guide further past their points;
// [reader.measureText] adds the measured value.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf137576_Measureline.ods, measured downwards,
//     prints its dimension line right of its points.
//   - libreoffice/ods: sc/measurelineHideColSave.ods, line distance 1.82
//     mm, start guide 5.95 mm and end guide 7.31 mm, prints guides 24.87
//     and 28.72 points long: from 4.95 and 6.31 mm past the points (the
//     guide length less the 1 mm guide distance) to 2 mm past the
//     dimension line.
func measureArt(el *odf.Element, s *shapeStroke, p odf.Props, dx, dy float64) (shapeArt, bool) {
	x1, y1, x2, y2, ok := lineEnds(el, dx, dy)
	n := detmath.Hypot(x2-x1, y2-y1)
	if !ok || s == nil || n == 0 {
		return shapeArt{}, false
	}
	length := func(key string, def float64) float64 {
		if v, ok := odf.Length(p.Get(key)); ok {
			return v
		}
		return def
	}
	dist := length("draw:line-distance", measureLineDistance)
	over := length("draw:guide-overhang", measureGuideOverhang)
	gap := length("draw:guide-distance", measureGuideDistance)
	startGuide := max(length("draw:start-guide", 0), 0)
	endGuide := max(length("draw:end-guide", 0), 0)
	// The normal turns the way from the first point to the second a
	// quarter counterclockwise on the page.
	nx, ny := (y2-y1)/n, -(x2-x1)/n
	ax, ay := x1+float64(nx*dist), y1+float64(ny*dist)
	bx, by := x2+float64(nx*dist), y2+float64(ny*dist)
	arrow := s.startArrow
	if arrow == 0 {
		arrow = s.endArrow
	}
	guide := func(x, y, extra float64) []typeset.PathOp {
		from := gap - extra
		return segment(x+float64(nx*from), y+float64(ny*from), x+float64(nx*(dist+over)), y+float64(ny*(dist+over)))
	}
	pts := [][2]float64{
		{x1, y1},
		{x2, y2},
		{x1 + float64(nx*(gap-startGuide)), y1 + float64(ny*(gap-startGuide))},
		{x2 + float64(nx*(gap-endGuide)), y2 + float64(ny*(gap-endGuide))},
		{x1 + float64(nx*(dist+over)), y1 + float64(ny*(dist+over))},
		{x2 + float64(nx*(dist+over)), y2 + float64(ny*(dist+over))},
	}
	return shapeArt{
		bounds: bounds(pts, math.Max(arrow, s.line.Width)),
		line:   [4]float64{ax, ay, bx, by},
		draw: func(context.Context) []typeset.Fragment {
			main := s
			if s.hairline {
				// LibreOffice strokes a hairline dimension line at the
				// 0.1 point its page starts with, its guides at 0.
				thin := *s
				thin.hairline, thin.line.Width = false, measureHairline
				main = &thin
			}
			out := main.stroke(segment(ax, ay, bx, by))
			out = append(out, s.stroke(guide(x1, y1, startGuide))...)
			out = append(out, s.stroke(guide(x2, y2, endGuide))...)
			if s.startArrow > 0 {
				out = appendFrag(out, arrowhead(ax, ay, bx, by, s.startArrow, s.line.Color))
			}
			if s.endArrow > 0 {
				out = appendFrag(out, arrowhead(bx, by, ax, ay, s.endArrow, s.line.Color))
			}
			return out
		},
	}, true
}

// geometryArt draws a shape of a box: a custom shape's enhanced geometry,
// a rectangle, an ellipse, a polygon, polyline or path, in the box svg:x,
// svg:y, svg:width and svg:height give, under its draw:transform, moved
// by (dx, dy), filled with paint and hatch, nil for none.
//
// # Corpus evidence
//
//   - libreoffice/ods chart2/moving-type.ods: Calc prints a draw:caption
//     beside the chart, its box, its callout line and its text.
func (r *reader) geometryArt(el *odf.Element, paint *shape.Paint, hatch hatchArt, s *shapeStroke, dx, dy float64) (shapeArt, bool) {
	x, _ := odf.Length(el.A(odf.NSSVG, "x"))
	y, _ := odf.Length(el.A(odf.NSSVG, "y"))
	w, okW := odf.Length(el.A(odf.NSSVG, "width"))
	h, okH := odf.Length(el.A(odf.NSSVG, "height"))
	if !okW || !okH || w < 0 || h < 0 || (w == 0 && h == 0) {
		return shapeArt{}, false
	}
	var g *shape.Geometry
	switch el.Name.Local {
	case "custom-shape":
		eg := el.Child(odf.NSDraw, "enhanced-geometry")
		if eg != nil {
			g = odf.ParseGeometry(eg)
		}
		if g != nil && !shape.Known(g) {
			r.warn("custom-geometry", warn.ContentUnsupported, warn.Approximated, "the shape type "+strconv.Quote(g.Preset)+" is drawn as its bounding box")
		}
	case "rect":
		if rad, ok := odf.Length(el.A(odf.NSDraw, "corner-radius")); ok && rad > 0 {
			if side := math.Min(w, h); side > 0 {
				g = &shape.Geometry{Preset: "roundRect", Adjust: []shape.Adjust{{Name: "adj", Value: math.Min(rad/side, 0.5) * adjustUnit}}}
			}
		}
	case "caption":
		// A callout: its box and the line to its caption point.
		g = odf.CaptionGeometry(el, w, h)
	case "ellipse", "circle":
		if k := el.A(odf.NSDraw, "kind"); k != "" && k != "full" {
			r.warn("approximated", warn.ContentUnsupported, warn.Approximated, "ellipse sections, cuts and arcs are drawn as whole ellipses")
		}
		g = &shape.Geometry{Preset: "ellipse"}
	case "polyline", "polygon", "path", "regular-polygon":
		g = outline(el)
		if g == nil {
			r.warn("custom-geometry", warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("the outline of draw:%s is drawn as its bounding box", warn.Shown(el.Name.Local)))
		}
		if el.Name.Local == "polyline" {
			paint = nil
		}
	}
	m := translation(x, y)
	if tr := el.A(odf.NSDraw, "transform"); tr != "" {
		t, ok := parseTransform(tr)
		if !ok {
			r.warn("transform", warn.ContentUnsupported, warn.Approximated, "a draw:transform that does not parse is not applied")
		} else {
			m = mul(t, m)
		}
	}
	m = mul(translation(dx, dy), m)
	if g != nil && g.MirrorH != g.MirrorV && (math.Abs(m.B) > turnEpsilon || math.Abs(m.C) > turnEpsilon) {
		// LibreOffice mirrors a turned custom shape about the page's axis
		// through its centre, after the turn: the geometry's own mirror,
		// undone, then mirrored on the page.
		cx, cy := apply(m, w/2, h/2)
		local, page := typeset.Matrix{A: -1, D: 1, E: w}, typeset.Matrix{A: -1, D: 1, E: 2 * cx}
		if g.MirrorV {
			local, page = typeset.Matrix{A: 1, D: -1, F: h}, typeset.Matrix{A: 1, D: -1, F: 2 * cy}
		}
		m = mul(page, mul(m, local))
	}
	pts := outlinePoints(g, m, w, h)
	pad := 0.0
	if s != nil {
		pad = s.line.Width / 2
	}
	local := func(_ context.Context, box typeset.Rect) []typeset.Fragment {
		var out []typeset.Fragment
		for _, path := range shape.Paths(g, box) {
			if path.Fill && paint != nil {
				pt := *paint
				if path.Mode != shape.FillNorm && pt.Kind == shape.PaintSolid {
					pt.Color = shape.Shade(pt.Color, path.Mode)
				}
				out = append(out, shape.Fill(path.Ops, box, pt)...)
			}
			if path.Fill && hatch != nil {
				out = append(out, hatch(path.Ops, box)...)
			}
			if path.Stroke {
				out = append(out, s.stroke(path.Ops)...)
			}
		}
		return out
	}
	lin := m
	lin.E, lin.F = 0, 0
	return shapeArt{
		bounds: bounds(pts, pad),
		draw: func(ctx context.Context) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: local(ctx, typeset.Rect{Width: w, Height: h})}}
		},
		logic: &logicBox{x: m.E, y: m.F, w: w, h: h, lin: lin, local: local},
	}, true
}

// outlinePoints returns the points of the outline of g in a box w by h,
// through m: the box's corners for no geometry, else the ends and control
// points of its paths. Their bounds are the box Calc gives the shape on
// the sheet (its bound rectangle), which it mirrors on a right-to-left
// sheet ([sheet.Drawing.Painted]): a turned polyline's own extent, not
// that of the turned box its points are fitted to.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf137081_RTL_page_anchored.ods prints its
//     turned polyline with the left edge of its points where its turned
//     box's left edge lies, where the polyline of the same sheet left to
//     right ends at its box's right edge.
//   - probe, ods: that polyline, and a rectangle of its box and turn, on
//     a sheet left to right and right to left with a value in A1: the
//     right-to-left polyline lies 19 points left of where mirroring its
//     turned box puts it; the rectangles lie where litho puts them.
func outlinePoints(g *shape.Geometry, m typeset.Matrix, w, h float64) [][2]float64 {
	var pts [][2]float64
	if g != nil {
		for _, path := range shape.Paths(g, typeset.Rect{Width: w, Height: h}) {
			for _, op := range path.Ops {
				n := 0
				switch op.Kind {
				case typeset.MoveTo, typeset.LineTo:
					n = 1
				case typeset.CurveTo:
					n = 3
				case typeset.ClosePath:
				}
				for _, p := range op.P[:n] {
					px, py := apply(m, p.X, p.Y)
					pts = append(pts, [2]float64{px, py})
				}
			}
		}
	}
	if len(pts) == 0 {
		for _, c := range [][2]float64{{0, 0}, {w, 0}, {0, h}, {w, h}} {
			px, py := apply(m, c[0], c[1])
			pts = append(pts, [2]float64{px, py})
		}
	}
	return pts
}

// adjustUnit is the unit of a preset geometry's adjust value: 100,000 for
// the whole (ECMA-376 Part 1, 20.1.10.40 ST_PositiveFixedPercentage).
const adjustUnit = 100000

// outline reads the outline of a draw:path, draw:polygon, draw:polyline
// or draw:regular-polygon (ODF 1.3, Part 3, 10.3.7, 10.3.5, 10.3.4,
// 10.3.6) as a custom geometry: svg:d or draw:points in the coordinate
// space svg:viewBox fitted to the shape's box, or the regular polygon
// draw:corners, draw:concave and draw:sharpness describe; nil when it
// does not parse.
func outline(el *odf.Element) *shape.Geometry {
	var c *shape.Custom
	view := typeset.Rect{}
	if v, ok := odf.ParseViewBox(el.A(odf.NSSVG, "viewBox")); ok && v[2] > 0 && v[3] > 0 {
		view = typeset.Rect{X: v[0], Y: v[1], Width: v[2], Height: v[3]}
	}
	switch el.Name.Local {
	case "path":
		c = odf.PathData(el.A(odf.NSSVG, "d"), view)
	case "polygon", "polyline":
		c = odf.Points(el.A(odf.NSDraw, "points"), view, el.Name.Local == "polygon")
	case "regular-polygon":
		// A count that does not parse reads as 0, which RegularPolygon
		// refuses; a sharpness that does not parse reads as 0, a concave
		// polygon's inner corners left on its outer circle.
		n, _ := intconv.Atoi(el.A(odf.NSDraw, "corners"))
		sharp, _ := strconv.ParseFloat(strings.TrimSuffix(el.A(odf.NSDraw, "sharpness"), "%"), 64)
		c = odf.RegularPolygon(n, el.A(odf.NSDraw, "concave") == "true", sharp)
	}
	if c == nil {
		return nil
	}
	return &shape.Geometry{Custom: c}
}

// drawStyles returns the document's gradients, dashes and markers, read
// once.
func (r *reader) drawStyles() *odf.DrawStyles {
	if r.draw == nil {
		r.draw = odf.NewDrawStyles(r.pkg)
	}
	return r.draw
}

// colHidden reports a hidden column c of the table read.
func (ts *tableState) colHidden(c int) bool {
	for _, col := range ts.sh.Columns {
		if col.First <= c && c <= col.Last {
			return col.Hidden
		}
	}
	return false
}

// transformedPicture adds the picture pic of the frame el, of size w by h,
// drawn under the draw:transform tr (ODF 1.3, Part 3, 19.228) from the
// corner of its anchor cell at, or the sheet's origin when at is nil.
func (r *reader) transformedPicture(ts *tableState, el *odf.Element, at *sheet.Anchor, pic *layout.Picture, tr string, w, h float64) {
	m, ok := parseTransform(tr)
	if !ok {
		r.warn("transform", warn.ContentUnsupported, warn.Approximated, "a draw:transform that does not parse is not applied")
		m = typeset.Identity
	}
	x, _ := odf.Length(el.A(odf.NSSVG, "x"))
	y, _ := odf.Length(el.A(odf.NSSVG, "y"))
	m = mul(m, translation(x, y))
	if at != nil {
		m = mul(translation(ts.colLeft(at.Column), ts.rowY), m)
	}
	pts := make([][2]float64, 0, 4)
	for _, c := range [][2]float64{{0, 0}, {w, 0}, {0, h}, {w, h}} {
		px, py := apply(m, c[0], c[1])
		pts = append(pts, [2]float64{px, py})
	}
	local := func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
		switch {
		case pic.Vector != nil:
			return pic.Vector(ctx, box)
		case pic.Source != nil:
			return []typeset.Fragment{&typeset.Image{Rect: box, Source: pic.Source}}
		}
		return nil
	}
	lin := m
	lin.E, lin.F = 0, 0
	r.place(ts, el, at, shapeArt{
		bounds: bounds(pts, 0),
		draw: func(ctx context.Context) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: local(ctx, typeset.Rect{Width: w, Height: h})}}
		},
		logic:   &logicBox{x: m.E, y: m.F, w: w, h: h, lin: lin, local: local},
		picture: true,
	})
}

// The measured value's font when no style sets one: Liberation Serif at
// 11.991 points, Calc's 12 points as it prints them, and the gap between
// the dimension line and the text's baseline, 0.935 points.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf137576_Measureline.ods prints "37 mm" in
//     Liberation Serif at 11.991 points.
const (
	measureFamily   = "Liberation Serif"
	measureFontSize = 11.991
	measureTextGap  = 0.935
)

// measureText adds to art, a dimension line's drawing, its measured value
// as the file writes it in the shape's paragraph (ODF 1.3, Part 3, 7.6.5
// text:measure, with the text:s spaces): centred along the dimension
// line, turned with the line and never upside down, its baseline 0.935
// points off the line, as Calc lays it out.
func (r *reader) measureText(el *odf.Element, art *shapeArt) {
	var sb strings.Builder
	x1, y1, x2, y2, _ := lineEnds(el, 0, 0)
	value := measureValue(detmath.Hypot(x2-x1, y2-y1))
	for _, c := range el.Children {
		if c.Is(odf.NSText, "p") {
			spacedText(c, &sb, value, 0)
		}
	}
	txt := sb.String()
	if strings.TrimSpace(txt) == "" || r.fonts == nil {
		return
	}
	tp := r.styles.Resolve(odf.ScopeContent, odf.FamilyGraphic, el.A(odf.NSDraw, "style-name"), odf.TextProps)
	size := measureFontSize
	if v, ok := odf.Length(tp.Get("fo:font-size")); ok && v > 0 {
		size = min(v, maxMeasureFont)
	}
	families := []string{measureFamily}
	if f := strings.Trim(tp.Get("fo:font-family"), "'\""); f != "" {
		families = []string{f, measureFamily}
	}
	fonts, prev := r.fonts, art.draw
	ax, ay, bx, by := art.line[0], art.line[1], art.line[2], art.line[3]
	angle := detmath.Atan2(by-ay, bx-ax)
	if angle >= math.Pi/2-turnEpsilon || angle < -math.Pi/2-turnEpsilon {
		// Text reads left to right or upwards, never upside down.
		angle -= math.Pi
	}
	sin, cos := detmath.Sincos(angle)
	mx, my := (ax+bx)/2, (ay+by)/2
	art.text = sheet.ShownText([]string{txt})
	art.draw = func(ctx context.Context) []typeset.Fragment {
		out := prev(ctx)
		lines, _, err := fonts.Layout(ctx, []text.Run{{Text: txt, Style: text.Style{Families: families, Size: size, Color: typeset.Color{A: 1}}}}, measureLineWidth, text.Options{Whitespace: text.Preserve})
		if err != nil || len(lines) == 0 {
			// The text is left out: a draw function returns no error, and
			// an error that stops the conversion (its context ended) ends
			// the layout at its next check.
			return out
		}
		l := lines[0]
		var runs []typeset.Fragment
		for _, run := range l.Runs {
			t := *run
			t.Origin = typeset.Point{X: run.Origin.X - float64(l.Width/2), Y: -measureTextGap}
			runs = append(runs, &t)
		}
		return append(out, &typeset.Group{Transform: typeset.Matrix{A: cos, B: sin, C: -sin, D: cos, E: mx, F: my}, Opacity: 1, Content: runs})
	}
}

// measureLineWidth is the width a dimension line's text is laid out in:
// 65,536 points, wider than any text [maxFieldText] bytes long, so the
// text stays on one line.
const measureLineWidth = 1 << 16

// maxMeasureFont caps a dimension line's font size, in points. Anti-DoS
// guard, not spec-mandated: Calc stops at 999.9 points.
const maxMeasureFont = 1000

// measureValue returns a length in points as Calc writes a dimension
// line's value: in millimetres, at most two decimals, the trailing zeros
// dropped, a full stop for the decimal separator whatever the file's
// locale wrote.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/LargeAnchorOffset.ods prints its "79,99" as
//     79.99.
//   - libreoffice/ods: sc/tdf137576_Measureline.ods prints 37 mm as 37.
func measureValue(pt float64) string {
	s := strconv.FormatFloat(math.Round(pt*2540/72)/100, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

// spacedText writes the text of el to sb, a text:s as its text:c spaces
// (ODF 1.3, Part 3, 6.1.3), a tab or line break as a space, and a
// dimension line's value field (7.6.5 text:measure kind value) as value.
// It stops once sb holds more than [maxFieldText] bytes.
func spacedText(el *odf.Element, sb *strings.Builder, value string, depth int) {
	if depth > maxTextDepth {
		return
	}
	for _, c := range el.Children {
		if sb.Len() > maxFieldText {
			return
		}
		switch {
		case c.IsText():
			sb.WriteString(c.Text)
		case c.Is(odf.NSText, "s"):
			n, err := intconv.Atoi(c.A(odf.NSText, "c"))
			if err != nil || n < 1 {
				n = 1
			}
			sb.WriteString(strings.Repeat(" ", min(n, maxFieldText)))
		case c.Is(odf.NSText, "tab"), c.Is(odf.NSText, "line-break"):
			sb.WriteByte(' ')
		case c.Is(odf.NSText, "measure") && c.A(odf.NSText, "kind") == "value":
			sb.WriteString(value)
		default:
			spacedText(c, sb, value, depth+1)
		}
	}
}

// maxFieldText caps the characters of a shape's text read. Anti-DoS
// guard, not spec-mandated: a dimension line's text is a number and a
// unit.
const maxFieldText = 1024
