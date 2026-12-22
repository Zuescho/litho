package docx

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// pxPt is the size of a VML pixel, the unit of a top-level shape's
// unitless lengths (ECMA-376 Part 4, 14.1.2.19).
const pxPt = 0.75

// vml builds the VML drawings of a w:pict or w:object (ECMA-376 Part 4,
// 14.1): groups of shapes, text boxes, pictures, and rectangles, rounded
// rectangles, ovals and lines with their fill and stroke. A shape
// positioned absolutely is anchored by its style's offsets and its
// w10:wrap as a DrawingML anchor is; any other sits in the line.
func (d *document) vml(s *story, c *ooxml.Element, st *css.Style, sink *inlineSink, depth int) {
	d.readShapeTypes(c)
	drawn := false
	for _, k := range c.Kids() {
		if k.Space != ooxml.NSV || k.Local == "shapetype" {
			continue
		}
		vs := ooxml.ParseVMLStyle(attrOr(k, "style"))
		if vs["visibility"] == "hidden" || vs["display"] == "none" {
			continue
		}
		w, h := vmlSize(k, vs, pxPt)
		w, h = d.vmlRelativeSize(vs, w, h)
		n := d.vmlShape(s, k, vs, st, w, h, vs["position"] != "absolute", depth)
		if n == nil {
			continue
		}
		drawn = true
		if k.Local == "group" && vs["position"] != "absolute" {
			d.markInlineGroup(n, true)
		}
		if vs["position"] == "absolute" {
			p := vmlPlacement(k, vs, w, h)
			if d.vmlLineBox(k, vs) {
				fitLineWidth(n)
			}
			alignTurned(&p, n, vmlRotation(vs))
			d.place(p, n, sink)
		}
		sink.add(n)
	}
	if !drawn && c.Local == "object" {
		d.warn(warn.ContentUnsupported, warn.Omitted, "an embedded object without a picture is left out")
	}
}

// vmlLineBox reports whether the VML shape k of style vs is a text box
// whose text runs on one line a paragraph (Part 4, 14.1.2.19 style
// mso-wrap-style none) and whose width can follow it ([fitLineWidth]):
// unturned, left to right, a rectangle without a shadow.
func (d *document) vmlLineBox(k *ooxml.Element, vs ooxml.VMLStyle) bool {
	tb := k.Child(ooxml.NSV, "textbox")
	if tb == nil || tb.Child(ooxml.NSW, "txbxContent") == nil || vs["mso-wrap-style"] != "none" || vmlRotation(vs) != 0 {
		return false
	}
	if vmlFlow(ooxml.ParseVMLStyle(attrOr(tb, "style"))) != "" {
		return false
	}
	if geom := d.vmlGeometry(k); geom != "" && geom != "rect" {
		return false
	}
	col, _, _ := vmlShadow(k)
	return col == nil
}

// readShapeTypes records the shape type numbers of the v:shapetype
// children of c, which later shapes name by id (Part 4, 14.1.2.20).
func (d *document) readShapeTypes(c *ooxml.Element) {
	for _, k := range c.Kids() {
		if !k.Is(ooxml.NSV, "shapetype") {
			continue
		}
		if len(d.vmlTypeElems) < maxVMLTypes {
			d.vmlTypeElems[attrOr(k, "id")] = k
		}
		spt, ok := k.AttrNS(ooxml.NSO, "spt")
		if !ok {
			continue
		}
		if v, ok := ooxml.Int(spt); ok {
			d.vmlTypes[attrOr(k, "id")] = v
		}
	}
}

// vmlSize returns the size of a VML shape in points: its style's width
// and height in units of unit points each, a line's extent between its
// end points.
func vmlSize(k *ooxml.Element, vs ooxml.VMLStyle, unit float64) (float64, float64) {
	w, _ := vs.Length("width", unit)
	h, _ := vs.Length("height", unit)
	if k.Local == "line" {
		x0, y0 := vmlPoint(attrOr(k, "from"))
		x1, y1 := vmlPoint(attrOr(k, "to"))
		w, h = math.Abs(x1-x0), math.Abs(y1-y0)
	}
	if k.Local == "polyline" {
		w, h = 0, 0
		for _, p := range polylinePoints(k) {
			w, h = max(w, p[0]), max(h, p[1])
		}
	}
	return max(0, w), max(0, h)
}

// maxPolylinePoints caps the points of a v:polyline the converter reads.
// Anti-DoS guard, not spec-mandated: a drawn polyline holds a few dozen
// points, a traced freehand line a few thousand.
const maxPolylinePoints = 1 << 16

// polylinePoints returns the points of a v:polyline (ECMA-376 Part 4,
// 14.1.2.15 points: x and y pairs separated by commas or spaces, lengths
// of a unit or, bare, of pixels, as a v:line's ends), in points from the
// shape's anchor; a pair that does not read ends the list.
func polylinePoints(k *ooxml.Element) [][2]float64 {
	f := strings.FieldsFunc(attrOr(k, "points"), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	var out [][2]float64
	for i := 0; i+1 < len(f) && len(out) < maxPolylinePoints; i += 2 {
		x, okX := ooxml.Measure(strings.TrimSuffix(f[i], "px"), pxPt)
		y, okY := ooxml.Measure(strings.TrimSuffix(f[i+1], "px"), pxPt)
		if !okX || !okY {
			break
		}
		out = append(out, [2]float64{x, y})
	}
	return out
}

// polylineSource returns the path of a v:polyline as a VML path over its
// box from its anchor to its farthest point, in hundredths of a point, so
// that [shape.VML] draws it; false for fewer than two points.
func polylineSource(k *ooxml.Element) (shape.VMLSource, bool) {
	pts := polylinePoints(k)
	if len(pts) < 2 {
		return shape.VMLSource{}, false
	}
	var b strings.Builder
	w, h := 0.0, 0.0
	for i, p := range pts {
		switch i {
		case 0:
			b.WriteString("m")
		case 1:
			b.WriteString("l")
		default:
			b.WriteString(",")
		}
		b.WriteString(strconv.FormatFloat(math.Round(p[0]*100), 'f', 0, 64) + "," + strconv.FormatFloat(math.Round(p[1]*100), 'f', 0, 64))
		w, h = max(w, p[0]), max(h, p[1])
	}
	b.WriteString(" e")
	return shape.VMLSource{Path: b.String(), SizeX: max(w*100, 1), SizeY: max(h*100, 1)}, true
}

// vmlRelativeSize returns the size of a VML shape of style vs whose style
// gives it w by h points: an mso-width-percent or mso-height-percent
// above 0 sizes that side as that share, in tenths of a percent, of the
// area its mso-width-relative or mso-height-relative names, the page when
// it names none (MS-OI29500, 2.1.1394), as wp14:sizeRelH and sizeRelV
// size a DrawingML one ([document.relativeSize]). A shape whose page is
// not known keeps its size.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlimport/n779627b.docx: Word draws a header's
//     v:roundrect of width 545.6pt, height 751.35pt, mso-width-percent
//     920 and mso-height-percent 940 and no relative area, centred on a
//     612 by 792 point page, about 563 by 744 points, 92 and 94 per cent
//     of the page.
func (d *document) vmlRelativeSize(vs ooxml.VMLStyle, w, h float64) (float64, float64) {
	if d.page == nil {
		return w, h
	}
	if pct, ok := ooxml.Int(vs["mso-width-percent"]); ok && pct > 0 {
		_, aw := hArea(d.page, vmlSizeRel(vs["mso-width-relative"], false))
		w = float64(float64(min(pct, maxVMLPercent)) / 1000 * aw)
	}
	if pct, ok := ooxml.Int(vs["mso-height-percent"]); ok && pct > 0 {
		_, ah := vArea(d.page, vmlSizeRel(vs["mso-height-relative"], true))
		h = float64(float64(min(pct, maxVMLPercent)) / 1000 * ah)
	}
	return w, h
}

// maxVMLPercent bounds a VML size percentage, in tenths of a percent.
// Anti-DoS guard, not spec-mandated: Word writes at most 1000, the whole
// area; ten times it keeps a shape within ten pages' size.
const maxVMLPercent = 10000

// vmlSizeRel maps a VML mso-width-relative or mso-height-relative value
// (MS-OI29500, 2.1.1394) to the area it names, the page when empty.
func vmlSizeRel(v string, vertical bool) string {
	if v == "" {
		return "page"
	}
	return vmlRel(v, vertical)
}

// vmlPoint parses a VML point ("10pt,20pt", Part 4, 14.1.2.12 from) in
// points.
func vmlPoint(s string) (float64, float64) {
	a, b, _ := strings.Cut(s, ",")
	x, _ := ooxml.Measure(strings.TrimSuffix(strings.TrimSpace(a), "px"), pxPt)
	y, _ := ooxml.Measure(strings.TrimSuffix(strings.TrimSpace(b), "px"), pxPt)
	return x, y
}

// vmlRel maps a VML mso-position-horizontal-relative or
// mso-position-vertical-relative value (MS-OI29500, 2.1.1394) to its
// DrawingML name (20.4.3.4, 20.4.3.5): text is the column horizontally
// and the paragraph vertically.
func vmlRel(v string, vertical bool) string {
	switch v {
	case "page", "margin":
		return v
	case "char":
		return "character"
	case "line":
		return "line"
	case "left-margin-area":
		return "leftMargin"
	case "right-margin-area":
		return "rightMargin"
	case "top-margin-area":
		return "topMargin"
	case "bottom-margin-area":
		return "bottomMargin"
	case "inner-margin-area":
		return "insideMargin"
	case "outer-margin-area":
		return "outsideMargin"
	}
	if vertical {
		return "paragraph"
	}
	return "column"
}

// vmlWrapDistance is the room, top, right, bottom and left, in points,
// the text keeps from a VML shape that states no mso-wrap-distance
// (Part 4, 14.1.2.19): 9 points at its sides, none above and below it.
//
// # Corpus evidence
//
//   - probe, docx: beside a 200-point VML text box of w10:wrap square
//     at the right margin, its left edge at 339 points, Word ends the
//     lines of 2.73-point "l " cells at 327.5: within 9 points of the
//     edge and the next cell, where a DrawingML box of distL 0 at 340
//     lets them run to 338.22.
//   - litho/docx shapes-vml: beside a right-aligned VML text box of
//     square wrap whose left edge Word prints at 338.75 points, Word
//     moves "leading" to the next line, where it would end at 330.2,
//     past 329.75.
var vmlWrapDistance = [4]float64{0, 9, 0, 9}

// vmlPlacement returns the placement of an absolutely positioned VML
// shape: its margin-left and margin-top (with left and top) offsets, a
// line's from the nearer of its end points (Part 4, 14.1.2.12 from and
// to), its mso-position alignments and references, a negative z-index
// behind the text, and its w10:wrap (none when absent: in front of the
// text).
//
// # Corpus evidence
//
//   - litho/docx shapes-vml: Word prints a line from 330pt,6pt to
//     420pt,56pt starting 330 pt right of the margin, 6 pt below its
//     paragraph's top.
//   - libreoffice/docx ooxmlimport/groupshape-line.docx: a line from
//     75.3pt,9.6pt starts 75.3 pt right of the margin.
func vmlPlacement(k *ooxml.Element, vs ooxml.VMLStyle, w, h float64) placement {
	p := placement{w: w, h: h, wrap: "wrapNone"}
	ml, _ := vs.Length("margin-left", pxPt)
	l, _ := vs.Length("left", pxPt)
	mt, _ := vs.Length("margin-top", pxPt)
	t, _ := vs.Length("top", pxPt)
	p.posH, p.posV = ml+l, mt+t
	if k.Local == "line" {
		x0, y0 := vmlPoint(attrOr(k, "from"))
		x1, y1 := vmlPoint(attrOr(k, "to"))
		p.posH, p.posV = p.posH+min(x0, x1), p.posV+min(y0, y1)
	}
	p.relH = vmlRel(vs["mso-position-horizontal-relative"], false)
	p.relV = vmlRel(vs["mso-position-vertical-relative"], true)
	if a := vs["mso-position-horizontal"]; a != "" && a != "absolute" {
		p.alignH = a
	}
	if a := vs["mso-position-vertical"]; a != "" && a != "absolute" {
		p.alignV = a
	}
	p.behind = strings.HasPrefix(vs["z-index"], "-")
	if v, ok := ooxml.Int(vs["z-index"]); ok {
		p.z = max(0, min(v, maxZ))
	}
	p.dist = vmlWrapDistance
	for i, name := range []string{"mso-wrap-distance-top", "mso-wrap-distance-right", "mso-wrap-distance-bottom", "mso-wrap-distance-left"} {
		if v, ok := vs.Length(name, pxPt); ok {
			p.dist[i] = max(0, v)
		}
	}
	if wr := k.Child(ooxml.NSW10, "wrap"); wr != nil {
		switch attrOr(wr, "type") {
		case "square":
			p.wrap = "wrapSquare"
		case "tight":
			p.wrap = "wrapTight"
		case "through":
			p.wrap = "wrapThrough"
		case "topAndBottom":
			p.wrap = "wrapTopAndBottom"
		}
	}
	return p
}

// alignTurned aligns the VML shape n of placement p, turned by rot
// degrees, by its turned box: a shape turned by about a quarter (45 to
// 135 degrees, or 225 to 315) is aligned as its height wide and its
// width tall, its own box kept centred on the aligned one. An axis the
// shape is positioned on by its offsets keeps them.
//
// # Corpus evidence
//
//   - openxmlsdk/docx
//     v2FxTestFiles/wordprocessing/footer_header/footer_header-odd.docx:
//     Word prints a header's group of 105.1 by 274.25 points, rotation
//     90 and flipped both ways, aligned right and top on the page, as a
//     274.25 by 105.1 point drawing in the page's top right corner.
func alignTurned(p *placement, n *layout.Node, rot float64) {
	a := math.Mod(math.Abs(rot), 180)
	if a < 45 || a >= 135 || p.alignH == "" && p.alignV == "" {
		return
	}
	w, h := p.w, p.h
	st := n.Style
	if p.alignH != "" {
		p.w = h
		st.Margin[css.Left] = css.Pts(float64((h - w) / 2))
	}
	if p.alignV != "" {
		p.h = w
		st.Margin[css.Top] = css.Pts(float64((w - h) / 2))
	}
}

// vmlShape builds the VML shape k of w by h points: a group, a text box,
// a picture, or a preset geometry drawn with the shape's fill and stroke;
// a shape of another geometry is left out, with a warning, and keeps its
// room in the line when inLine. A text box turned by its rotation turns
// with its text, laid out left to right whatever its layout-flow says.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/TextFrameRotation.docx prints the text
//     of its text box of rotation:-90 and layout-flow vertical
//     bottom-to-top reading from the bottom up, a left-to-right line
//     turned a quarter counter-clockwise, not the flow turned again.
func (d *document) vmlShape(s *story, k *ooxml.Element, vs ooxml.VMLStyle, st *css.Style, w, h float64, inLine bool, depth int) *layout.Node {
	if depth > maxNesting {
		return nil
	}
	if k.Local == "group" {
		n := d.vmlGroup(s, k, st, w, h, depth)
		setTransform(n.Style, vmlRotation(vs), strings.Contains(vs["flip"], "x"), strings.Contains(vs["flip"], "y"))
		return n
	}
	ss := vmlShapeStyle(k, d.vmlTypeOf(k))
	if ls := attrOr((vmlInherit{k, d.vmlTypeOf(k)}).child("stroke"), "linestyle"); ls != "" && ls != "single" && ss.Line != nil {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a VML line of several strokes is drawn as one")
	}
	if tb := k.Child(ooxml.NSV, "textbox"); tb != nil {
		if content := tb.Child(ooxml.NSW, "txbxContent"); content != nil {
			n := d.textBox(s, content, w, h, ss, vmlInsets(attrOr(tb, "inset")), attrOr(k, "alt"), depth)
			tbs := ooxml.ParseVMLStyle(attrOr(tb, "style"))
			fit := tbs["mso-fit-shape-to-text"] == "t"
			rot := vmlRotation(vs)
			if !fit {
				keepExtent(n, h)
			} else if rot != 0 || vmlFlow(tbs) == "" {
				// A box of vertical text that fits its text keeps its
				// height, along which its lines run.
				fitToText(n)
			}
			geom := d.vmlGeometry(k)
			drawn := geom != "" && geom != "rect" && (rot != 0 || vmlFlow(tbs) == "")
			if drawn {
				// A text box of another shape draws it behind its text,
				// laid out in the shape's text rectangle.
				g := &shape.Geometry{Preset: geom}
				if k.Local == "roundrect" {
					g.Adjust = []shape.Adjust{{Name: "adj", Value: arcSize(k)}}
				}
				d.shapeTextBox(n, g, ss, nil, w, h, vmlAnchor(vs["v-text-anchor"]), fit)
			}
			d.textBoxShadow(n, k, drawn)
			if rot != 0 {
				setTransform(n.Style, rot, false, false)
			} else {
				flow := vmlFlow(tbs)
				d.turn(n, flow)
				d.anchorVertical(n, flow, vmlAnchor(vs["v-text-anchor"]), h)
			}
			return n
		}
	}
	if n := d.vmlHorizontalRule(k, st, w, h); n != nil {
		return n
	}
	if img := k.Child(ooxml.NSV, "imagedata"); img != nil {
		id, ok := img.AttrNS(ooxml.NSR, "id")
		if !ok {
			id, _ = img.AttrNS(ooxml.NSO, "relid")
		}
		ref := ooxml.PictureRef{Embed: id}
		ref.Bright, ref.Contrast = vmlLum(img)
		n := d.picture(s, ref, st, w, h, vmlAlt(k, img))
		if caption, ok := d.captions[k]; ok && n != nil && n.Role == "Figure" && n.Alt == "" {
			n.Alt = caption
		}
		if n != nil {
			setTransform(n.Style, vmlRotation(vs), strings.Contains(vs["flip"], "x"), strings.Contains(vs["flip"], "y"))
		}
		return n
	}
	if k.Child(ooxml.NSV, "textpath") != nil {
		if n := d.vmlTextPath(k, st, w, h); n != nil {
			setTransform(n.Style, vmlRotation(vs), strings.Contains(vs["flip"], "x"), strings.Contains(vs["flip"], "y"))
			return n
		}
	}
	geom := d.vmlGeometry(k)
	g := &shape.Geometry{Preset: geom}
	if k.Local == "roundrect" {
		g.Adjust = []shape.Adjust{{Name: "adj", Value: arcSize(k)}}
	}
	if geom == "" {
		g = d.vmlCustom(k)
	}
	if g == nil {
		d.warn(warn.ContentUnsupported, warn.Omitted, "a VML shape of a custom geometry is left out")
		if !inLine || w <= 0 && h <= 0 {
			return nil
		}
		return d.box(st, w, h)
	}
	d.checkGeometry(g)
	d.resolveBlip(s, &ss)
	if ss.Blip != nil && !ss.Blip.Tile && !vmlTrue(attrOr((vmlInherit{k, d.vmlTypeOf(k)}).child("fill"), "rotate")) {
		// A frame fill stating no rotate stands upright in its turned
		// shape ([vmlPictureFill]).
		b := *ss.Blip
		b.Upright = vmlRotation(vs)
		ss.Blip = &b
	}
	n := d.vectorShape(st, g, ss, w, h)
	if col, dx, dy := d.shapeShadow(k); col != nil && n.Picture != nil {
		shadow := ooxml.ShapeStyle{Fill: col}
		drawn := n.Picture.Vector
		n.Picture.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
			moved := r
			moved.X, moved.Y = r.X+dx, r.Y+dy
			return append(shadow.Paint(g, moved), drawn(ctx, r)...)
		}
	}
	setTransform(n.Style, vmlRotation(vs), strings.Contains(vs["flip"], "x"), strings.Contains(vs["flip"], "y"))
	return n
}

// arcSize returns the adjustment of the DrawingML roundRect preset that
// rounds the corners of the v:roundrect k as its arcsize does (Part 4,
// 14.1.2.17 roundrect arcsize, 0.2 when absent): a corner's radius is
// arcsize times the shape's shorter side, as the preset's adj is in
// 1/100,000 of it (ECMA-376 Part 1, 20.1.10.56 roundRect), at most half.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlimport/n779627b.docx: Word rounds a
//     v:roundrect of arcsize 2637f (0.0402), 561.5 by 743.5 points, with
//     corners whose straight edges start 18 to 19.5 points from the
//     corner, a radius of about 22.6 points, arcsize times its shorter
//     side.
//   - probe, docx: Word rounds v:roundrect shapes of 200 by 100 points
//     with radii of 20, 10, 50 and 25 points for arcsize absent, 0.1, 50%
//     and 16384f.
func arcSize(k *ooxml.Element) float64 {
	f, ok := ooxml.VMLFraction(attrOr(k, "arcsize"))
	if !ok {
		f = 0.2
	}
	return min(f, 0.5) * 100000
}

// vmlFlow maps a v:textbox's layout-flow (MS-OI29500, 2.1.1394) onto a
// text direction: vertical reads top to bottom, or bottom to top with
// mso-layout-flow-alt bottom-to-top.
func vmlFlow(vs ooxml.VMLStyle) string {
	if !strings.HasPrefix(vs["layout-flow"], "vertical") {
		return ""
	}
	if vs["mso-layout-flow-alt"] == "bottom-to-top" {
		return "btLr"
	}
	return "tbRl"
}

// vmlAnchor maps a VML v-text-anchor (MS-OI29500, 2.1.1394) onto the
// DrawingML anchor it stands for: t, ctr or b.
func vmlAnchor(v string) string {
	switch {
	case strings.HasPrefix(v, "middle"):
		return "ctr"
	case strings.HasPrefix(v, "bottom"):
		return "b"
	}
	return "t"
}

// vmlRotation returns the rotation of a VML shape's style in degrees.
func vmlRotation(vs ooxml.VMLStyle) float64 {
	v, ok := ooxml.Measure(strings.TrimSuffix(vs["rotation"], "fd"), 1)
	if !ok {
		return 0
	}
	if strings.HasSuffix(vs["rotation"], "fd") {
		v /= 65536
	}
	return v
}

// vmlGeometry returns the preset geometry a VML shape draws (Part 4,
// 14.1.2): its element's, else its shape type's o:spt mapped onto the
// DrawingML preset of the same shape ([ooxml.VMLPreset]), "" for a shape
// of its own path (14.1.2.19 path, or its v:path's v), which draws that
// path whatever its o:spt names, or a type without a preset.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/cloud.docx: Word prints a v:shape of
//     o:spt 100 and a path of its own, a cloud of arcs, as that cloud.
func (d *document) vmlGeometry(k *ooxml.Element) string {
	switch k.Local {
	case "rect":
		return "rect"
	case "roundrect":
		return "roundRect"
	case "oval":
		return "ellipse"
	case "line":
		return "line"
	case "shape":
	default:
		return ""
	}
	if ownPath(k) {
		return ""
	}
	spt := d.vmlType(k)
	if spt < 0 {
		return ""
	}
	p, _ := ooxml.VMLPreset(spt)
	return p
}

// ownPath reports a VML shape k that spells out a path of its own.
func ownPath(k *ooxml.Element) bool {
	if v, ok := k.Attr("path"); ok && strings.TrimSpace(v) != "" {
		return true
	}
	v, _ := k.Child(ooxml.NSV, "path").Attr("v")
	return strings.TrimSpace(v) != ""
}

// vmlCustom returns the geometry a v:shape spells out with its own path
// or its shape type's, its formulas and adjustments (ECMA-376 Part 4,
// 14.1.2.19 path, 14.1.2.6 formulas), or a v:polyline with its points
// ([polylineSource]), nil for a shape of no path or one that draws a text
// path; what the path's grammar refuses is warned of.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/FDO74774.docx prints its chart markers,
//     freeforms of relative curves (v) and lines, where Word draws them;
//     ooxmlimport/ink.docx prints its ink strokes, open curves unfilled
//     by filled="f"; ooxmlimport/tdf105127.docx its freeform triangle.
func (d *document) vmlCustom(k *ooxml.Element) *shape.Geometry {
	var src shape.VMLSource
	var ok bool
	switch {
	case k.Is(ooxml.NSV, "polyline"):
		src, ok = polylineSource(k)
	case k.Is(ooxml.NSV, "shape"):
		src, ok = ooxml.VMLPath(k, d.vmlTypeOf(k))
	}
	if !ok {
		return nil
	}
	c, problems := shape.VML(src)
	if len(problems) > 0 {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a VML shape's path is drawn in part: "+strings.Join(problems, "; "))
	}
	return &shape.Geometry{Custom: c}
}

// vmlType returns the shape type number of a v:shape: its own o:spt, else
// its shape type's (Part 4, 14.1.2.20), -1 for none.
func (d *document) vmlType(k *ooxml.Element) int {
	if !k.Is(ooxml.NSV, "shape") {
		return -1
	}
	if v, has := k.AttrNS(ooxml.NSO, "spt"); has {
		if spt, ok := ooxml.Int(v); ok {
			return spt
		}
	}
	if spt, ok := d.vmlTypes[strings.TrimPrefix(attrOr(k, "type"), "#")]; ok {
		return spt
	}
	return -1
}

// maxVMLTypes caps the VML shape types a document records. Anti-DoS
// guard, not spec-mandated: Word writes one shape type per kind of shape
// it uses, a few dozen at most.
const maxVMLTypes = 4096

// vmlShapeStyle returns the fill and stroke of a VML shape k of shape
// type typ (nil for none) (Part 4, 14.1.2.19 filled, fillcolor, stroked,
// strokecolor, strokeweight, and the v:fill and v:stroke children): a
// white fill and a black stroke of 0.75 point by default, a fill's
// opacity as its colour's alpha. What k leaves unsaid its type says
// (14.1.2.20 shapetype: a shape takes the attributes and children of the
// type it names).
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlimport/groupshape-fontname.docx prints no
//     outline and no fill for its canvas shape of type _x0000_t75, whose
//     shape type alone says filled="f" stroked="f".
func vmlShapeStyle(k, typ *ooxml.Element) ooxml.ShapeStyle {
	in := vmlInherit{k, typ}
	var ss ooxml.ShapeStyle
	if vmlOn(in.holder("filled"), "filled") {
		c := css.Color{R: 1, G: 1, B: 1, A: 1}
		if v, ok := ooxml.VMLColor(in.attr("fillcolor")); ok {
			c = v
		}
		fill := in.child("fill")
		if fill != nil {
			if v, ok := ooxml.VMLColor(attrOr(fill, "color")); ok {
				c = v
			}
			if v, ok := ooxml.VMLFraction(attrOr(fill, "opacity")); ok {
				c.A = v
			}
		}
		if fill == nil || vmlOn(fill, "on") {
			ss.Fill = &c
			ss.Gradient = vmlGradient(fill, c)
			ss.Blip = vmlPictureFill(fill, c)
		}
	}
	if vmlOn(in.holder("stroked"), "stroked") {
		c := css.Color{A: 1}
		if v, ok := ooxml.VMLColor(in.attr("strokecolor")); ok {
			c = v
		}
		ss.LineWidth = pxPt
		if v, ok := ooxml.Measure(strings.TrimSuffix(in.attr("strokeweight"), "px"), 1); ok {
			ss.LineWidth = max(0, v)
		}
		stroke := in.child("stroke")
		if stroke != nil {
			if v, ok := ooxml.VMLColor(attrOr(stroke, "color")); ok {
				c = v
			}
			if v, ok := ooxml.Measure(attrOr(stroke, "weight"), 1); ok {
				ss.LineWidth = max(0, v)
			}
		}
		if stroke == nil || vmlOn(stroke, "on") {
			ss.Line = &c
			vmlStroke(&ss, stroke)
		}
	}
	return ss
}

// vmlPictureFill returns the picture fill of a v:fill of type frame or
// tile (Part 4, 14.1.2.5 type, r:id or o:relid): its picture stretched
// over the shape, or tiled at its natural size, faded to the fill's
// opacity, over the fill's colour c at that opacity; nil for another type
// or a fill naming no picture. A tiled fill's colour under its picture is
// not measured and painted as a frame fill's. Its
// recolor and the picture's colours are left as they are. A frame fill
// whose rotate is off (14.1.2.5 rotate, false by default) does not turn
// with a turned shape: [document.vmlShape] stretches its picture upright
// over the bounding box of the turned shape, cut to the shape. A tiled
// fill of a turned shape and a flipped shape's picture are not measured
// and turn and flip with it.
//
// # Corpus evidence
//
//   - litho/docx shapes-vml: Word stretches the picture of a v:rect's
//     frame fill over the rectangle; the rectangle turned 30 degrees, its
//     fill stating no rotate, Word keeps the picture upright inside it.
//   - probe, docx: vml-fills-shadows.docx, printed by Word for the web: a
//     120 by 80 point v:rect turned 30 degrees, its frame fill stating no
//     rotate, prints its picture upright, 1.2 times as wide as the
//     rectangle (the 143.9 points of the turned rectangle's bounding
//     box: two shapes of the picture 60 pixels apart stand 72 points
//     apart), cut to the turned rectangle; with rotate="t" the picture
//     turns with the rectangle and fills it.
//   - openxmlsdk/docx O14ISOStrict/Graphics/AlphaMod_-_Parent_Cont_-_Enum_tree.docx:
//     Word stretches the picture of a cube's frame fill of opacity 28836f
//     over the cube's box, faded to 44 per cent, across its three faces.
//   - probe, docx: vml-fill-under.docx, printed by Word for the web: a
//     v:rect of fillcolor #ff0000 with a frame fill whose picture is
//     transparent outside an ellipse of rgb(200, 30, 30) prints red
//     around the ellipse; at opacity 32768f it prints rgb(255, 127, 127)
//     around it and the ellipse rgb(226, 77, 77), the picture at half
//     over the colour at half; over its shadow of opacity .5, grey 191,
//     rgb(223, 95, 95) and rgb(210, 61, 61), the shadow seen through
//     both.
func vmlPictureFill(fill *ooxml.Element, c css.Color) *ooxml.BlipFill {
	typ := attrOr(fill, "type")
	if typ != "frame" && typ != "tile" {
		return nil
	}
	id, ok := fill.AttrNS(ooxml.NSR, "id")
	if !ok {
		id, _ = fill.AttrNS(ooxml.NSO, "relid")
	}
	if id == "" {
		return nil
	}
	c.A = max(0, min(1, c.A))
	return &ooxml.BlipFill{Embed: id, Tile: typ == "tile", ScaleX: 1, ScaleY: 1, Fade: 1 - c.A, Under: c}
}

// shapeShadow returns the hard shadow a VML shape k casts under itself,
// a copy of its outline: [vmlShadow]'s colour, at its v:shadow's opacity
// (Part 4, 14.1.2.18 opacity, 1 by default), and offset; nil for none. A
// shadow of a type other than single, a perspective, double or embossed
// one, is left out with a warning.
//
// # Corpus evidence
//
//   - litho/docx shapes-vml: Word draws the shadow of #7f7f7f and offset
//     3pt,3pt of a dashed v:roundrect under it, 3 points right and down.
//   - openxmlsdk/docx O14ISOStrict/Graphics/AlphaMod_-_Parent_Cont_-_Enum_tree.docx:
//     Word draws a cube's shadow of opacity .5 and offset 6pt,6pt grey,
//     6 points right of and below it.
func (d *document) shapeShadow(k *ooxml.Element) (*css.Color, float64, float64) {
	c, dx, dy := vmlShadow(k)
	if c == nil {
		return nil, 0, 0
	}
	sh := k.Child(ooxml.NSV, "shadow")
	if t := attrOr(sh, "type"); t != "" && t != "single" {
		d.warn(warn.ContentUnsupported, warn.Omitted, "a VML shadow of type "+warn.Shown(t)+" is left out")
		return nil, 0, 0
	}
	col := css.Color{R: c.R, G: c.G, B: c.B, A: c.A}
	if v, ok := ooxml.VMLFraction(attrOr(sh, "opacity")); ok {
		col.A = v
	}
	return &col, dx, dy
}

// textBoxShadow gives the VML text box n of shape k the shadow k casts
// ([document.shapeShadow]), a copy of its box offset under it. A text
// box whose geometry is drawn behind its text, not by its box (drawn),
// keeps no shadow, with a warning.
//
// # Corpus evidence
//
//   - probe, docx: vml-fills-shadows.docx, printed by Word for the web:
//     a 200 by 50 point v:rect text box with a v:shadow of #7f7f7f and
//     offset 4pt,4pt prints a grey band 4 points wide right of its
//     border and below it, ending 4 points past the box's right and
//     bottom edges.
func (d *document) textBoxShadow(n *layout.Node, k *ooxml.Element, drawn bool) {
	col, dx, dy := d.shapeShadow(k)
	if col == nil || n == nil || n.Style == nil {
		return
	}
	if drawn {
		d.warn(warn.ContentUnsupported, warn.Omitted, "the shadow of a VML text box of a drawn shape is left out")
		return
	}
	// The box's style is its own, as the turn after it takes it.
	n.Style.BoxShadow = []css.Shadow{{X: dx, Y: dy, Color: *col}}
}

// vmlDashes maps the named dash styles of a v:stroke (ECMA-376 Part 4,
// 19.1.2.21 dashstyle, ST_StrokeDashStyle) onto the DrawingML preset
// dashes Word draws them as (Part 1, 20.1.10.48 ST_PresetLineDashVal).
var vmlDashes = map[string]string{ // a read-only spec table, ECMA-376 Part 4, 19.1.2.21.
	"shortdash": "sysDash", "shortdot": "sysDot", "shortdashdot": "sysDashDot", "shortdashdotdot": "sysDashDotDot",
	"dot": "dot", "dash": "dash", "longdash": "lgDash", "dashdot": "dashDot", "longdashdot": "lgDashDot", "longdashdotdot": "lgDashDotDot",
}

// maxVMLDashes caps the lengths of a custom VML dash. Anti-DoS guard, not
// spec-mandated: a dash pattern holds a few lengths.
const maxVMLDashes = 32

// vmlStroke sets on ss the dashes, arrowheads, caps and joins a v:stroke
// states (ECMA-376 Part 4, 19.1.2.21 dashstyle, startarrow, endarrow and
// their widths and lengths, endcap, joinstyle), drawn as the DrawingML
// line properties they stand for: a custom dash style lists its dash and
// space lengths in line widths. A compound line style is drawn single,
// warned of by the caller.
func vmlStroke(ss *ooxml.ShapeStyle, stroke *ooxml.Element) {
	if stroke == nil {
		return
	}
	if v := strings.ToLower(attrOr(stroke, "dashstyle")); v != "" && v != "solid" {
		if p, ok := vmlDashes[v]; ok {
			ss.Dash = p
		} else if lens := strings.Fields(v); len(lens) <= maxVMLDashes {
			var out []float64
			for _, l := range lens {
				f, ok := ooxml.Measure(l, 1)
				if !ok || f < 0 {
					out = nil
					break
				}
				out = append(out, f)
			}
			if len(out) > 0 && len(out)%2 == 1 {
				out = append(out, out...)
			}
			ss.CustDash = out
		}
	}
	ss.Head = vmlArrow(attrOr(stroke, "startarrow"), attrOr(stroke, "startarrowwidth"), attrOr(stroke, "startarrowlength"))
	ss.Tail = vmlArrow(attrOr(stroke, "endarrow"), attrOr(stroke, "endarrowwidth"), attrOr(stroke, "endarrowlength"))
	switch attrOr(stroke, "endcap") {
	case "round":
		ss.Cap = typeset.RoundCap
	case "square":
		ss.Cap = typeset.SquareCap
	case "flat":
		ss.Cap = typeset.ButtCap
	}
	switch attrOr(stroke, "joinstyle") {
	case "round":
		ss.Join = typeset.RoundJoin
	case "bevel":
		ss.Join = typeset.BevelJoin
	case "miter":
		ss.Join = typeset.MiterJoin
	}
}

// vmlArrow returns the arrowhead of a v:stroke's startarrow or endarrow
// (ECMA-376 Part 4, 19.1.2.21, ST_StrokeArrowType: block, classic, oval,
// diamond, open) and its width and length (ST_StrokeArrowWidth narrow,
// medium, wide; ST_StrokeArrowLength short, medium, long), as the
// DrawingML line end it stands for (Part 1, 20.1.10.33 triangle, stealth,
// oval, diamond, arrow).
func vmlArrow(kind, width, length string) shape.Arrowhead {
	var a shape.Arrowhead
	switch kind {
	case "block":
		a.Kind = shape.ArrowTriangle
	case "classic":
		a.Kind = shape.ArrowStealth
	case "oval":
		a.Kind = shape.ArrowOval
	case "diamond":
		a.Kind = shape.ArrowDiamond
	case "open":
		a.Kind = shape.ArrowOpen
	default:
		return a
	}
	size := func(v, small, large string) shape.ArrowSize {
		switch v {
		case small:
			return shape.ArrowSmall
		case large:
			return shape.ArrowLarge
		}
		return shape.ArrowMedium
	}
	a.Width, a.Length = size(width, "narrow", "wide"), size(length, "short", "long")
	return a
}

// vmlInherit reads a VML shape's attributes and children, its shape
// type's where the shape has none (Part 4, 14.1.2.20).
type vmlInherit struct{ k, typ *ooxml.Element }

// holder returns the element that sets the attribute name: the shape,
// else its type, else nil.
func (in vmlInherit) holder(name string) *ooxml.Element {
	if _, ok := in.k.Attr(name); ok {
		return in.k
	}
	if _, ok := in.typ.Attr(name); ok {
		return in.typ
	}
	return nil
}

// attr returns the attribute name of the shape, else of its type.
func (in vmlInherit) attr(name string) string {
	return attrOr(in.holder(name), name)
}

// child returns the VML child local of the shape, else of its type.
func (in vmlInherit) child(local string) *ooxml.Element {
	if c := in.k.Child(ooxml.NSV, local); c != nil {
		return c
	}
	return in.typ.Child(ooxml.NSV, local)
}

// vmlTypeOf returns the v:shapetype a VML shape names by its type
// attribute, nil for none.
func (d *document) vmlTypeOf(k *ooxml.Element) *ooxml.Element {
	id, ok := k.Attr("type")
	if !ok {
		return nil
	}
	return d.vmlTypeElems[strings.TrimPrefix(id, "#")]
}

// vmlGradient returns the linear gradient of a v:fill of type gradient
// (Part 4, 14.1.2.5 type, color2, colors, angle, focus) whose first colour
// is c: from color2 to c along the direction angle plus 90 degrees,
// clockwise from the positive x axis; white for a missing color2. A focus
// f between 0 and 100% puts color2 at f along that direction and c at
// the ends on either side of it, so that 100% reverses the gradient and
// 50% reflects it; a negative focus is read as none. A colors list
// replaces both ends: each of its stops at its position from c's end, 0,
// to color2's, 1, in c's opacity. nil for another type.
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/Normalize/pict_pict.docx:
//     Word fills a diamond of fill colour white, color2 #d6e3bc and focus
//     100% from white at its top to #d6e3bc at its bottom.
//   - libreoffice/docx ooxmlexport/fdo76016.docx: Word fills an arrow of
//     fill colour #c2d69b, color2 #9bbb59 and focus 50% from #c2d69b at
//     its top to #9bbb59 at its middle and back to #c2d69b at its bottom.
//   - litho/docx shapes-wordart: Word fills the Classic WordArt of fill
//     colour #4472C4, color2 #ED7D31 and angle -90 from #ED7D31 at its
//     left edge to #4472C4 at its right.
//   - libreoffice/docx ooxmlexport/fdo78300.docx: Word fills the WordArt
//     of angle -90 and colors "0 #a603ab;13763f #0819fb;22938f
//     #1a8d48;34079f yellow;47841f #ee3f17;57672f #e81766;1 #a603ab" with
//     the stops from its right edge to its left: purple, pink and orange
//     over "Homer", yellow over "was", green, blue and purple over
//     "sleeping".
func vmlGradient(fill *ooxml.Element, c css.Color) *ooxml.Gradient {
	if attrOr(fill, "type") != "gradient" {
		return nil
	}
	angle, _ := ooxml.Measure(strings.TrimSuffix(attrOr(fill, "angle"), "fd"), 1)
	if strings.HasSuffix(attrOr(fill, "angle"), "fd") {
		angle /= 65536
	}
	tc := func(c css.Color) typeset.Color { return typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A} }
	if stops := vmlColors(attrOr(fill, "colors"), c.A); len(stops) >= 2 {
		return &ooxml.Gradient{Stops: stops, Angle: angle + 90}
	}
	c2 := css.Color{R: 1, G: 1, B: 1, A: c.A}
	if v, ok := ooxml.VMLColor(attrOr(fill, "color2")); ok {
		c2 = v
		c2.A = c.A
	}
	// VMLFraction reads a negative focus as 0.
	f, _ := ooxml.VMLFraction(attrOr(fill, "focus"))
	stops := []typeset.ColorStop{{Offset: f, Color: tc(c2)}}
	if f > 0 {
		stops = append([]typeset.ColorStop{{Offset: 0, Color: tc(c)}}, stops...)
	}
	if f < 1 {
		stops = append(stops, typeset.ColorStop{Offset: 1, Color: tc(c)})
	}
	return &ooxml.Gradient{Stops: stops, Angle: angle + 90}
}

// maxVMLColors caps the stops of a VML gradient's colors list. Anti-DoS
// guard, not spec-mandated: Word's preset gradients state at most ten.
const maxVMLColors = 256

// vmlColors reads the colors list of a v:fill (Part 4, 14.1.2.5 colors:
// stops separated by semicolons, each a position, a fraction or a count
// of 65536ths, then a colour) as the stops of [vmlGradient]: each at one
// less its position, in the order of their offsets, in opacity alpha. An
// entry that does not read is left out; nil when fewer than two read.
func vmlColors(list string, alpha float64) []typeset.ColorStop {
	if strings.TrimSpace(list) == "" {
		return nil
	}
	var stops []typeset.ColorStop
	for entry := range strings.SplitSeq(list, ";") {
		if len(stops) >= maxVMLColors {
			break
		}
		pos, col, ok := strings.Cut(strings.TrimSpace(entry), " ")
		if !ok {
			continue
		}
		at, okP := ooxml.VMLFraction(pos)
		c, okC := ooxml.VMLColor(strings.TrimSpace(col))
		if !okP || !okC {
			continue
		}
		stops = append(stops, typeset.ColorStop{Offset: 1 - at, Color: typeset.Color{R: c.R, G: c.G, B: c.B, A: alpha}})
	}
	if len(stops) < 2 {
		return nil
	}
	// The list runs from c's end; reversed, stops that share a position
	// keep their order along the gradient.
	slices.Reverse(stops)
	slices.SortStableFunc(stops, func(a, b typeset.ColorStop) int { return cmp.Compare(a.Offset, b.Offset) })
	return stops
}

// vmlOn reads a VML boolean attribute (Part 4, 14.1.2.19 ST_TrueFalse: t,
// true, f, false), true when absent.
func vmlOn(e *ooxml.Element, name string) bool {
	switch strings.ToLower(strings.TrimSpace(attrOr(e, name))) {
	case "f", "false", "0", "off":
		return false
	}
	return true
}

// vmlInsets returns the insets of a v:textbox (Part 4, 14.1.2.22 inset:
// left, top, right, bottom, 0.1 inch and 0.05 inch by default) as top,
// right, bottom, left.
func vmlInsets(s string) [4]float64 {
	in := [4]float64{3.6, 7.2, 3.6, 7.2}
	order := []css.Side{css.Left, css.Top, css.Right, css.Bottom}
	for i, part := range strings.Split(s, ",") {
		if i >= len(order) {
			break
		}
		if v, ok := ooxml.Measure(strings.TrimSuffix(strings.TrimSpace(part), "px"), pxPt); ok {
			in[order[i]] = max(0, v)
		}
	}
	return in
}

// vmlGroup builds a v:group (Part 4, 14.1.2.7) of w by h points: an
// inline block holding its shapes, each positioned and sized by its style
// in the group's coordinate space (coordorigin, coordsize: 1000 by 1000
// by default).
func (d *document) vmlGroup(s *story, g *ooxml.Element, st *css.Style, w, h float64, depth int) *layout.Node {
	gs := d.inlineCopy(st)
	gs.Display = css.InlineBlock
	gs.Width, gs.Height = css.Pts(w), css.Pts(h)
	gs.Position = css.Relative
	gs.LineHeight = css.Dimension{Kind: css.Normal}
	n := &layout.Node{Kind: layout.Element, Style: gs}
	ox, oy := ooxml.VMLPair(attrOr(g, "coordorigin"), 0)
	cw, ch := ooxml.VMLPair(attrOr(g, "coordsize"), 1000)
	sx, sy := 1.0, 1.0
	if cw > 0 {
		sx = w / cw
	}
	if ch > 0 {
		sy = h / ch
	}
	d.readShapeTypes(g)
	for _, k := range g.Kids() {
		if k.Space != ooxml.NSV || k.Local == "shapetype" {
			continue
		}
		vs := ooxml.ParseVMLStyle(attrOr(k, "style"))
		if vs["visibility"] == "hidden" {
			continue
		}
		kw, kh := vmlSize(k, vs, 1)
		x, _ := vs.Length("left", 1)
		y, _ := vs.Length("top", 1)
		if k.Local == "line" {
			x0, y0 := vmlPoint(attrOr(k, "from"))
			x1, y1 := vmlPoint(attrOr(k, "to"))
			x, y = min(x0, x1)/pxPt, min(y0, y1)/pxPt
			kw, kh = kw/pxPt, kh/pxPt
		}
		kid := d.vmlShape(s, k, vs, st, kw*sx, kh*sy, false, depth+1)
		if kid == nil {
			continue
		}
		kid.Style.Position = css.Absolute
		kid.Style.Left, kid.Style.Top = css.Pts((x-ox)*sx), css.Pts((y-oy)*sy)
		if kid.Style.Display == css.Inline || kid.Style.Display == css.InlineBlock {
			kid.Style.Display = css.Block
		}
		n.Children = append(n.Children, kid)
	}
	return describeGroup(n, strings.TrimSpace(attrOr(g, "alt")))
}

// vmlAlt returns what a VML picture says of itself for a reader who cannot
// see it: its shape's alt attribute, else its v:imagedata's o:title, in
// the Office namespace (ECMA-376 Part 4, 19.1.2, the VML elements), ""
// for neither.
func vmlAlt(sp, img *ooxml.Element) string {
	if alt := strings.TrimSpace(attrOr(sp, "alt")); alt != "" {
		return alt
	}
	title, _ := img.AttrNS(ooxml.NSO, "title")
	return strings.TrimSpace(title)
}
