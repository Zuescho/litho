package annot

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// synthFreeText draws the frame a FreeText annotation that holds no text shows
// (ISO 32000-1, 12.5.6.6, Table 174): /Rect stroked with the border's width
// and dash in the colour /DA sets, black when it sets none, the stroke inside
// /Rect, and filled with /C, as poppler 26.11.0 draws it. PDF.js draws no
// frame. A FreeText that holds text is drawn from /DA's font, which needs a
// font: it is not synthesised.
func synthFreeText(ctx context.Context, doc *document.Document, dict ast.PdfDict, rect geom.Rect) (drawing, bool) {
	if contents, err := document.ResolveObject(ctx, doc, dict["Contents"]); err == nil {
		if s, ok := contents.(ast.PdfString); ok && len(document.DecodePdfString(s)) > 0 {
			return drawing{}, false
		}
	}
	b := readBorder(ctx, doc, dict)
	d := drawing{
		stroke: daColour(ctx, doc, dict["DA"]),
		fill:   readColour(ctx, doc, dict["C"], nil),
		width:  b.width,
		dash:   b.dash,
		clip:   rect,
	}
	return d, frame(&d, rect)
}

// frame adds rect to d, filled, and stroked with the stroke inside it.
// It reports false when nothing is left to draw.
func frame(d *drawing, rect geom.Rect) bool {
	half := 0.0
	if d.strokes() {
		half = d.width / 2
	}
	box := geom.Rect{
		Min: geom.Point{X: rect.Min.X + half, Y: rect.Min.Y + half},
		Max: geom.Point{X: rect.Max.X - half, Y: rect.Max.Y - half},
	}
	if box.Max.X <= box.Min.X || box.Max.Y <= box.Min.Y {
		return false
	}
	p := rectPath(box)
	d.add(p, paintFillStroke)
	return len(d.shapes) > 0
}

// daColour reads the non-stroking colour a default appearance string sets
// (ISO 32000-1, 12.7.3.3): the operands of its last g, rg or k operator,
// black when it sets none.
func daColour(ctx context.Context, doc *document.Document, obj ast.PdfObject) []float64 {
	da, err := document.ResolveString(ctx, doc, obj)
	if err != nil || len(da) == 0 {
		return black
	}
	fields := strings.Fields(string(da))
	out := black
	for i, f := range fields {
		n := 0
		switch f {
		case "g":
			n = 1
		case "rg":
			n = 3
		case "k":
			n = 4
		}
		if n == 0 || i < n {
			continue
		}
		c := make([]float64, n)
		ok := true
		for j := range n {
			v, err := strconv.ParseFloat(fields[i-n+j], 64)
			if err != nil {
				ok = false
				break
			}
			c[j] = min(max(v, 0), 1)
		}
		if ok {
			out = c
		}
	}
	return out
}

// synthWidget draws the box a widget shows from its appearance
// characteristics when its field shows nothing else (ISO 32000-1, 12.5.6.19,
// Table 189), as [widgetBox] draws it. A text or choice field with a value, a
// check box or radio button that is on, and a push button with a caption or
// an icon draw glyphs or a mark a font gives: they are not synthesised.
func synthWidget(ctx context.Context, doc *document.Document, dict ast.PdfDict, rect geom.Rect) (drawing, bool) {
	mk, err := document.ResolveDict(ctx, doc, dict["MK"])
	if err != nil || mk == nil {
		return drawing{}, false
	}
	if rect.Max.X <= rect.Min.X || rect.Max.Y <= rect.Min.Y || !widgetShowsBoxAlone(ctx, doc, dict, mk) {
		return drawing{}, false
	}
	d, _ := widgetBox(ctx, doc, dict, mk, rect)
	return d, len(d.shapes) > 0
}

// WidgetBoxContent returns the content operators that paint, in a form whose
// box is width by height from the origin, the box the widget dict's /MK
// states ([widgetBox]), and inset, how far its border reaches inside the box,
// 0 for none. The content is nil when /MK paints nothing. A generated field
// appearance paints it under the value, as the renderer paints it for a field
// with no appearance, so both draw one box.
func WidgetBoxContent(ctx context.Context, doc *document.Document, dict ast.PdfDict, width, height float64) (content []byte, inset float64) {
	mk, err := document.ResolveDict(ctx, doc, dict["MK"])
	if err != nil || mk == nil || width <= 0 || height <= 0 {
		return nil, 0
	}
	d, inset := widgetBox(ctx, doc, dict, mk, geom.Rect{Max: geom.Point{X: width, Y: height}})
	if len(d.shapes) == 0 {
		return nil, 0
	}
	return append(d.content(), '\n'), inset
}

// Inset and beveled border bands (ISO 32000-1, Table 166): the greys
// Acrobat paints an inset border's inner band with, its top and left half and
// its bottom and right half.
//
// # Corpus evidence
//
//   - pdfjs bug1724918.pdf, bug1675139.pdf, evaljs.pdf, issue13003.pdf,
//     issue14023.pdf, bug1922766.pdf: Acrobat-written widgets with /BS /S /I
//     stroke /BC at /W, then the band inside it in 0.501953 G above and
//     0.75293 G below.
var (
	insetLight = []float64{0.501953}
	insetDark  = []float64{0.75293}
)

// widgetBox draws, over rect, the box a widget's appearance characteristics
// mk state (ISO 32000-1, 12.5.6.19, Table 189), as Acrobat builds a field's
// appearance: /BG fills rect; /BC strokes the border the widget's /BS or
// /Border states (12.5.4, Tables 164 and 166), a solid one 1 wide when it
// states neither, inside rect. A dashed border dashes that stroke, an
// underline strokes the bottom edge alone. A beveled or inset border strokes
// the frame and paints a band as wide inside it: inset, [insetLight] on the
// top and left and [insetDark] on the bottom and right; beveled, white on the
// top and left and /BG at half its intensity (grey 0.5 with no /BG) on the
// bottom and right. inset is how far the border reaches inside rect: its
// width, twice it for a beveled or inset one, 0 when /BC strokes nothing.
//
// A check box or radio button whose mark is the circle ([circleMark]) is
// drawn round instead ([roundWidgetBox]).
func widgetBox(ctx context.Context, doc *document.Document, dict, mk ast.PdfDict, rect geom.Rect) (d drawing, inset float64) {
	b := readBorder(ctx, doc, dict)
	d = drawing{stroke: readColour(ctx, doc, mk["BC"], nil), width: b.width, dash: b.dash, clip: rect}
	background := readColour(ctx, doc, mk["BG"], nil)
	if circleMark(ctx, doc, dict, mk) && !b.underline {
		return roundWidgetBox(d, b, background, rect)
	}
	if background != nil {
		d.addInk(rectPath(rect), background)
	}
	if !d.strokes() {
		return d, 0
	}
	w := d.width
	switch {
	case b.underline:
		var p geom.Path
		p.MoveTo(geom.Point{X: rect.Min.X, Y: rect.Min.Y + float64(w/2)})
		p.LineTo(geom.Point{X: rect.Max.X, Y: rect.Min.Y + float64(w/2)})
		d.add(p, paintStroke)
		return d, w
	case b.shade != "":
		frame(&d, rect)
		light, dark := insetLight, insetDark
		if b.shade == "B" {
			light, dark = white, []float64{0.5}
			if background != nil {
				dark = darker(background)
			}
		}
		inner := geom.Rect{
			Min: geom.Point{X: rect.Min.X + w, Y: rect.Min.Y + w},
			Max: geom.Point{X: rect.Max.X - w, Y: rect.Max.Y - w},
		}
		bevel(&d, inner, light, dark)
		return d, 2 * w
	}
	frame(&d, rect)
	return d, w
}

// buttonRadio is the Radio flag of a button field's /Ff (ISO 32000-1,
// 12.7.4.2.1, Table 226, bit 16).
const buttonRadio = 1 << 15

// circleMarkCode is the ZapfDingbats code of the filled circle, the mark a
// radio button shows when /MK /CA names none (ISO 32000-1, 12.7.4.2.4).
const circleMarkCode = 'l'

// circleMark reports whether a check box or radio button shows the circle as
// its mark: its /MK /CA names it, or names none on a radio button. Acrobat
// draws such a button round, its box and its mark alike, whether it is a
// radio button or a check box. A push button never is.
func circleMark(ctx context.Context, doc *document.Document, dict, mk ast.PdfDict) bool {
	fieldType, _, flags := inheritedFieldEntries(ctx, doc, dict)
	if fieldType != "Btn" {
		return false
	}
	ff := int64(readNumber(ctx, doc, flags, 0))
	if ff&buttonPush != 0 {
		return false
	}
	if ca, err := document.ResolveString(ctx, doc, mk["CA"]); err == nil && len(ca) > 0 {
		return ca[0] == circleMarkCode
	}
	return ff&buttonRadio != 0
}

// roundWidgetBox draws, over rect, the round box of a button whose mark is
// the circle, as Acrobat builds its appearance: /BG fills a disc as wide as
// the shorter side of rect, centred on it; /BC strokes the border inside the
// disc; a beveled or inset border paints its two bands as half rings inside
// the border, the light one on the top left. d holds the border's stroke
// colour, width and dash, b the border, background /BG. inset is as for
// [widgetBox].
//
// # Corpus evidence
//
//   - pdfjs bug1675139.pdf, bug1724918.pdf, bug1922766.pdf, issue14023.pdf,
//     issue12706.pdf, js-colors.pdf, issue18801.pdf, bug1219400.pdf: Acrobat
//     and Excel write their round buttons so, the bands stroked as arcs one
//     border width wide, centred one and a half widths inside the disc.
func roundWidgetBox(d drawing, b border, background []float64, rect geom.Rect) (drawing, float64) {
	c := geom.Point{X: (rect.Min.X + rect.Max.X) / 2, Y: (rect.Min.Y + rect.Max.Y) / 2}
	r := float64(min(rect.Max.X-rect.Min.X, rect.Max.Y-rect.Min.Y) / 2)
	if background != nil {
		var p geom.Path
		ellipse(&p, c, r, r)
		d.addInk(p, background)
	}
	if !d.strokes() {
		return d, 0
	}
	w := d.width
	if stroke := r - float64(w/2); stroke > 0 {
		var p geom.Path
		ellipse(&p, c, stroke, stroke)
		d.add(p, paintStroke)
	}
	if b.shade == "" {
		return d, w
	}
	light, dark := insetLight, insetDark
	if b.shade == "B" {
		light, dark = white, []float64{0.5}
		if background != nil {
			dark = darker(background)
		}
	}
	if inner := r - float64(2*w); inner > 0 {
		d.addInk(halfRing(c, r-w, inner, 45), light)
		d.addInk(halfRing(c, r-w, inner, 225), dark)
	}
	return d, 2 * w
}

// CircleMarkPath returns the path operators of the dot a check box or radio
// button that is on shows when its mark is the circle ([circleMark]), in a
// form whose box is width by height from the origin, and false when its mark
// is another one. Acrobat draws that mark as a disc, not as the ZapfDingbats
// glyph, centred on the box, its radius half of what the round box leaves
// inside its border: the border's width, twice it for a beveled or inset one,
// whether or not /BC strokes it. The size /DA sets plays no part.
//
// # Corpus evidence
//
//   - pdfjs bug1675139.pdf, bug1724918.pdf, issue14023.pdf, js-colors.pdf,
//     bug1219400.pdf, bug1922766.pdf: the dot of every Acrobat-written round
//     button, radio button or check box, has that radius.
func CircleMarkPath(ctx context.Context, doc *document.Document, dict ast.PdfDict, width, height float64) ([]byte, bool) {
	mk, err := document.ResolveDict(ctx, doc, dict["MK"])
	if err != nil {
		mk = nil
	}
	if width <= 0 || height <= 0 || !circleMark(ctx, doc, dict, mk) {
		return nil, false
	}
	b := readBorder(ctx, doc, dict)
	reach := b.width
	if b.shade != "" {
		reach *= 2
	}
	r := (float64(min(width, height)/2) - reach) / 2
	if r <= 0 {
		return nil, false
	}
	var p geom.Path
	ellipse(&p, geom.Point{X: width / 2, Y: height / 2}, r, r)
	return appendPath(nil, p), true
}

// halfRing returns the closed outline of the half of the ring between radii
// outer and inner around c that runs counter-clockwise from the angle from,
// in degrees, through 180 degrees: two quarter arcs of Béziers along each
// edge.
func halfRing(c geom.Point, outer, inner, from float64) geom.Path {
	at := func(radius, deg float64) (geom.Point, geom.Point) {
		sin, cos := detmath.SincosDegrees(deg)
		return geom.Point{X: c.X + float64(radius*cos), Y: c.Y + float64(radius*sin)},
			geom.Point{X: -sin, Y: cos}
	}
	arc := func(p *geom.Path, radius, a0, a1 float64) {
		k := float64(bezierCircle * radius)
		if a1 < a0 {
			k = -k
		}
		p0, t0 := at(radius, a0)
		p1, t1 := at(radius, a1)
		p.CubicTo(geom.Point{X: p0.X + float64(k*t0.X), Y: p0.Y + float64(k*t0.Y)},
			geom.Point{X: p1.X - float64(k*t1.X), Y: p1.Y - float64(k*t1.Y)}, p1)
	}
	var p geom.Path
	start, _ := at(outer, from)
	p.MoveTo(start)
	arc(&p, outer, from, from+90)
	arc(&p, outer, from+90, from+180)
	end, _ := at(inner, from+180)
	p.LineTo(end)
	arc(&p, inner, from+180, from+90)
	arc(&p, inner, from+90, from)
	p.Close()
	return p
}

// bevel adds the two bands of a beveled border d.width wide inside rect: the
// top and left one filled with light, the bottom and right one with dark. A
// rect too small for both bands gets none.
func bevel(d *drawing, rect geom.Rect, light, dark []float64) {
	w := d.width
	if twice := float64(2 * w); twice >= rect.Max.X-rect.Min.X || twice >= rect.Max.Y-rect.Min.Y {
		return
	}
	x0, y0, x1, y1 := rect.Min.X, rect.Min.Y, rect.Max.X, rect.Max.Y
	band := func(pts ...[2]float64) geom.Path {
		var p geom.Path
		p.MoveTo(geom.Point{X: pts[0][0], Y: pts[0][1]})
		for _, pt := range pts[1:] {
			p.LineTo(geom.Point{X: pt[0], Y: pt[1]})
		}
		p.Close()
		return p
	}
	d.addInk(band([2]float64{x0, y0}, [2]float64{x0, y1}, [2]float64{x1, y1},
		[2]float64{x1 - w, y1 - w}, [2]float64{x0 + w, y1 - w}, [2]float64{x0 + w, y0 + w}), light)
	d.addInk(band([2]float64{x0, y0}, [2]float64{x1, y0}, [2]float64{x1, y1},
		[2]float64{x1 - w, y1 - w}, [2]float64{x1 - w, y0 + w}, [2]float64{x0 + w, y0 + w}), dark)
}

// darker returns c moved halfway to black, in its own colour space: a CMYK
// colour moves its components towards 1.
func darker(c []float64) []float64 {
	out := make([]float64, len(c))
	for i, v := range c {
		if len(c) == 4 {
			out[i] = v + float64((1-v)/2)
		} else {
			out[i] = v / 2
		}
	}
	return out
}

// rectPath returns the closed outline of r.
func rectPath(r geom.Rect) geom.Path {
	var p geom.Path
	p.MoveTo(r.Min)
	p.LineTo(geom.Point{X: r.Max.X, Y: r.Min.Y})
	p.LineTo(r.Max)
	p.LineTo(geom.Point{X: r.Min.X, Y: r.Max.Y})
	p.Close()
	return p
}

// buttonPush is the Pushbutton flag of a button field's /Ff (ISO 32000-1,
// 12.7.4.2.1, Table 226, bit 17).
const buttonPush = 1 << 16

// widgetShowsBoxAlone reports whether a widget with no appearance stream shows
// nothing but its /MK box: a text or choice field with no value, a check box
// or radio button that is off, a push button with no caption and no icon, or
// a signature field. /FT, /V and /Ff are inheritable (12.7.3.1, Table 220).
func widgetShowsBoxAlone(ctx context.Context, doc *document.Document, dict, mk ast.PdfDict) bool {
	fieldType, value, flags := inheritedFieldEntries(ctx, doc, dict)
	switch fieldType {
	case "Tx", "Ch":
		return !fieldShowsValue(ctx, doc, value)
	case "Btn":
		if int64(readNumber(ctx, doc, flags, 0))&buttonPush != 0 {
			for _, key := range []ast.PdfName{"CA", "I"} {
				if _, has := mk[key]; has {
					return false
				}
			}
			return true
		}
		state, err := document.ResolveName(ctx, doc, dict["AS"])
		if err != nil || state == "" {
			if state, err = document.ResolveName(ctx, doc, value); err != nil {
				doc.Logger.Debug("unreadable button /V, reading the button as off", slog.Any("err", err))
			}
		}
		return state == "" || state == "Off"
	case "Sig":
		return true
	}
	return false
}

// inheritedFieldEntries returns the /FT, /V and /Ff a widget's field states,
// each from the nearest node of its field that states it: they are
// inheritable (ISO 32000-1, 12.7.3.1, Table 220).
func inheritedFieldEntries(ctx context.Context, doc *document.Document, dict ast.PdfDict) (fieldType ast.PdfName, value, flags ast.PdfObject) {
	node := dict
	seen := make(map[int]bool)
	for depth := 0; depth <= fieldname.MaxTreeDepth && node != nil; depth++ {
		if fieldType == "" {
			if ft, err := document.ResolveName(ctx, doc, node["FT"]); err == nil {
				fieldType = ft
			}
		}
		if v, ok := node["V"]; ok && value == nil {
			value = v
		}
		if f, ok := node["Ff"]; ok && flags == nil {
			flags = f
		}
		_, parent, ok := document.ResolveFieldParent(ctx, doc, node, seen)
		if !ok {
			break
		}
		node = parent
	}
	return fieldType, value, flags
}

// fieldShowsValue reports whether a field value puts text on the widget: a
// non-empty string or selection.
func fieldShowsValue(ctx context.Context, doc *document.Document, value ast.PdfObject) bool {
	resolved, err := document.ResolveObject(ctx, doc, value)
	if err != nil {
		return false
	}
	switch v := resolved.(type) {
	case ast.PdfString:
		return len(document.DecodePdfString(v)) > 0
	case ast.PdfArray:
		return len(v) > 0
	}
	return false
}
