package annot

import (
	"context"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// attachmentStroke is the width of the strokes of a file attachment icon's
// symbol, in units of its noteIconSize square.
const attachmentStroke = 1.5

// synthFileAttachment draws the icon a FileAttachment annotation shows (ISO
// 32000-1, 12.5.6.15, Table 187) for /Name: PushPin, the default, Paperclip,
// Graph or Tag. A name outside the table draws as PushPin, as poppler 26.11.0
// and PDF.js draw it.
//
// The table names the icons and leaves their look to the viewer, so these are
// litho's own, drawn in the noteIconSize square and stretched over /Rect, as
// poppler draws its icon through Algorithm 8.1 (12.5.5): unlike a Text
// annotation's, the icon does not keep its own size. /C is the colour of a
// rounded background, painted only when present (Table 164), as poppler
// paints it; the symbol is black, or white over a dark background.
func synthFileAttachment(ctx context.Context, doc *document.Document, dict ast.PdfDict, rect geom.Rect) (drawing, bool) {
	w, h := rect.Max.X-rect.Min.X, rect.Max.Y-rect.Min.Y
	if w <= 0 || h <= 0 {
		return drawing{}, false
	}
	name, err := document.ResolveName(ctx, doc, dict["Name"])
	if err != nil {
		doc.Logger.Debug("unreadable FileAttachment /Name, drawing the PushPin icon", slog.Any("err", err))
	}
	background := readColour(ctx, doc, dict["C"], nil)
	ink := black
	if background != nil && luminance(background) < darkBackground {
		ink = white
	}
	sx, sy := w/noteIconSize, h/noteIconSize
	d := drawing{stroke: ink, width: attachmentStroke * min(sx, sy), clip: rect}
	ic := icon{d: &d, origin: rect.Min, ink: ink, sx: sx, sy: sy}
	if background != nil {
		var frame geom.Path
		ic.roundRect(&frame, 0, 0, noteIconSize, noteIconSize, noteIconRadius)
		d.addInk(frame, background)
	}
	switch name {
	case "Paperclip":
		ic.paperclip()
	case "Graph":
		ic.graph()
	case "Tag":
		ic.tag()
	default:
		ic.pushPin()
	}
	return d, true
}

// pushPin draws a pin leaning right, its head to the upper right and its
// needle to the lower left.
func (ic icon) pushPin() {
	ic.polyline(true,
		[2]float64{8, 14}, [2]float64{12, 15}, [2]float64{17, 20},
		[2]float64{20, 17}, [2]float64{15, 12}, [2]float64{14, 8})
	ic.polyline(false, [2]float64{11, 11}, [2]float64{4.5, 4.5})
}

// paperclip draws an upright paper clip: three straight runs joined by
// half-turns.
func (ic icon) paperclip() {
	var p geom.Path
	p.MoveTo(ic.at(11.5, 9))
	p.LineTo(ic.at(11.5, 15.5))
	ic.halfTurn(&p, 11.5, 15.5, 14, true)
	p.LineTo(ic.at(14, 6.5))
	ic.halfTurn(&p, 14, 6.5, 9, false)
	p.LineTo(ic.at(9, 17))
	ic.halfTurn(&p, 9, 17, 16.5, true)
	p.LineTo(ic.at(16.5, 9))
	ic.d.add(p, paintStroke)
}

// halfTurn adds a half circle from (x0, y) to (x1, y), above the line when up
// is set and below it otherwise, as two quarter Béziers.
func (ic icon) halfTurn(p *geom.Path, x0, y, x1 float64, up bool) {
	r := float64((x1 - x0) / 2)
	cx := x0 + r
	k := float64(bezierCircle * r)
	dy := r
	if r < 0 {
		dy = -r
	}
	ky := float64(bezierCircle * dy)
	if !up {
		dy, ky = -dy, -ky
	}
	p.CubicTo(ic.at(x0, y+ky), ic.at(cx-k, y+dy), ic.at(cx, y+dy))
	p.CubicTo(ic.at(cx+k, y+dy), ic.at(x1, y+ky), ic.at(x1, y))
}

// graph draws two axes and a rising line ending in an arrowhead.
func (ic icon) graph() {
	ic.polyline(false, [2]float64{5, 19}, [2]float64{5, 5}, [2]float64{19.5, 5})
	ic.polyline(false, [2]float64{7.5, 8}, [2]float64{11, 12}, [2]float64{13.5, 10}, [2]float64{18, 15.5})
	ic.polyline(false, [2]float64{15.5, 15.5}, [2]float64{18, 15.5}, [2]float64{18, 13})
}

// tag draws a price tag pointing left, its eyelet near the point, and three
// lines of writing.
func (ic icon) tag() {
	ic.polyline(true,
		[2]float64{4.5, 12}, [2]float64{9.5, 17.5}, [2]float64{19.5, 17.5},
		[2]float64{19.5, 6.5}, [2]float64{9.5, 6.5})
	var eyelet geom.Path
	ellipse(&eyelet, ic.at(9.5, 12), float64(1.5*ic.sx), float64(1.5*ic.sy))
	ic.d.add(eyelet, paintStroke)
	for _, y := range []float64{14.5, 12, 9.5} {
		ic.polyline(false, [2]float64{12.5, y}, [2]float64{17, y})
	}
}
