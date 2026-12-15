package chart

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// kappa places the control points of a cubic Bézier quarter circle.
const kappa = 0.5522847498

// polygon returns the closed outline through pts.
func polygon(pts ...typeset.Point) []typeset.PathOp {
	if len(pts) == 0 {
		return nil
	}
	ops := make([]typeset.PathOp, 0, len(pts)+1)
	ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{pts[0]}})
	for _, p := range pts[1:] {
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{p}})
	}
	return append(ops, typeset.PathOp{Kind: typeset.ClosePath})
}

// ellipse returns the outline of the ellipse of centre (cx, cy) and radii
// rx, ry.
func ellipse(cx, cy, rx, ry float64) []typeset.PathOp {
	kx, ky := float64(rx*kappa), float64(ry*kappa)
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: cx + rx, Y: cy}}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: cx + rx, Y: cy + ky}, {X: cx + kx, Y: cy + ry}, {X: cx, Y: cy + ry}}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: cx - kx, Y: cy + ry}, {X: cx - rx, Y: cy + ky}, {X: cx - rx, Y: cy}}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: cx - rx, Y: cy - ky}, {X: cx - kx, Y: cy - ry}, {X: cx, Y: cy - ry}}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: cx + kx, Y: cy - ry}, {X: cx + rx, Y: cy - ky}, {X: cx + rx, Y: cy}}},
		{Kind: typeset.ClosePath},
	}
}

// segments returns the open path of the strokes between the pairs of
// points of pts.
func segments(pts ...typeset.Point) []typeset.PathOp {
	ops := make([]typeset.PathOp, 0, len(pts))
	for i := 0; i+1 < len(pts); i += 2 {
		ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{pts[i]}}, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{pts[i+1]}})
	}
	return ops
}

// stroked reports a symbol drawn as strokes alone, in its border.
func stroked(sym MarkerSymbol) bool {
	return sym == MarkerOfficeX || sym == MarkerOfficeStar || sym == MarkerOfficePlus
}

// officeBar is the height of Office's dot and dash, a fraction of the
// marker's size.
const officeBar = 0.2

// officeMarkerPath returns the path of Office's symbol sym of size s
// centred on (x, y), and false for a symbol Office draws as LibreOffice
// does. The x, star and plus are open strokes; the dot and dash are bars
// officeBar of the size high.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/auto_marker_excel10.xlsx, Excel, 6 pt
//     markers: the x strokes the diagonals of the 6 pt square, the star
//     the same and a vertical through the centre, the plus a vertical and
//     a horizontal 6 pt long, each painted as a fill of open lines (which
//     fills nothing) and a stroke; the dot is a rectangle 3 by 1.2 pt from
//     the centre to the right, the dash 6 by 1.2 pt across the centre,
//     each filled and stroked. Diamond, square, triangle (apex up) and
//     circle fill the 6 pt square as LibreOffice's do.
//   - litho/pptx: chart-stock, PowerPoint: the 7 pt dashes print 6.48 by
//     0.72 pt on PowerPoint's 0.72 pt grid, where a fifth of 6.48 is 1.3.
//   - litho/docx, the Word corpora: no x, star, plus, dot or dash.
func officeMarkerPath(sym MarkerSymbol, x, y, s float64) ([]typeset.PathOp, bool) {
	h := s / 2
	pt := func(dx, dy float64) typeset.Point { return typeset.Point{X: x + float64(dx*h), Y: y + float64(dy*h)} }
	switch sym {
	case MarkerOfficeX:
		return segments(pt(1, 1), pt(-1, -1), pt(-1, 1), pt(1, -1)), true
	case MarkerOfficeStar:
		return segments(pt(1, 1), pt(-1, -1), pt(0, -1), pt(0, 1), pt(-1, 1), pt(1, -1)), true
	case MarkerOfficePlus:
		return segments(pt(0, -1), pt(0, 1), pt(-1, 0), pt(1, 0)), true
	case MarkerOfficeDot:
		return polygon(pt(0, -officeBar), pt(1, -officeBar), pt(1, officeBar), pt(0, officeBar)), true
	case MarkerOfficeDash:
		return polygon(pt(-1, -officeBar), pt(1, -officeBar), pt(1, officeBar), pt(-1, officeBar)), true
	case MarkerAuto, MarkerNone, MarkerSquare, MarkerDiamond, MarkerArrowDown, MarkerArrowUp, MarkerArrowRight, MarkerArrowLeft,
		MarkerBowTie, MarkerSandglass, MarkerCircle, MarkerStar, MarkerX, MarkerPlus, MarkerAsterisk, MarkerHorizontalBar, MarkerVerticalBar:
	}
	return nil, false
}

// markerPath returns the outline of symbol sym of size s centred on (x,
// y), as LibreOffice's ShapeFactory draws its standard symbols, and
// Office's own where they differ (officeMarkerPath).
func markerPath(sym MarkerSymbol, x, y, s float64) []typeset.PathOp {
	if ops, ok := officeMarkerPath(sym, x, y, s); ok {
		return ops
	}
	h := s / 2
	pt := func(dx, dy float64) typeset.Point { return typeset.Point{X: x + float64(dx*h), Y: y + float64(dy*h)} }
	switch sym {
	case MarkerDiamond:
		return polygon(pt(0, -1), pt(1, 0), pt(0, 1), pt(-1, 0))
	case MarkerArrowDown:
		return polygon(pt(-1, -1), pt(1, -1), pt(0, 1))
	case MarkerArrowUp:
		return polygon(pt(-1, 1), pt(0, -1), pt(1, 1))
	case MarkerArrowRight:
		return polygon(pt(-1, -1), pt(1, 0), pt(-1, 1))
	case MarkerArrowLeft:
		return polygon(pt(1, -1), pt(1, 1), pt(-1, 0))
	case MarkerBowTie:
		return polygon(pt(-1, -1), pt(1, 1), pt(1, -1), pt(-1, 1))
	case MarkerSandglass:
		return polygon(pt(-1, -1), pt(1, -1), pt(-1, 1), pt(1, 1))
	case MarkerCircle:
		return ellipse(x, y, h, h)
	case MarkerStar:
		var pts []typeset.Point
		for i := range 8 {
			a := float64(float64(i)*math.Pi/4) - math.Pi/2
			r := 1.0
			if i%2 == 1 {
				r = 0.35
			}
			pts = append(pts, pt(r*detmath.Cos(a), r*detmath.Sin(a)))
		}
		return polygon(pts...)
	case MarkerX:
		t := 0.25
		return polygon(pt(-1, -1), pt(-1+t, -1), pt(0, -t), pt(1-t, -1), pt(1, -1), pt(1, -1+t), pt(t, 0), pt(1, 1-t), pt(1, 1),
			pt(1-t, 1), pt(0, t), pt(-1+t, 1), pt(-1, 1), pt(-1, 1-t), pt(-t, 0), pt(-1, -1+t))
	case MarkerPlus:
		t := 0.2
		return polygon(pt(-t, -1), pt(t, -1), pt(t, -t), pt(1, -t), pt(1, t), pt(t, t), pt(t, 1), pt(-t, 1), pt(-t, t), pt(-1, t), pt(-1, -t), pt(-t, -t))
	case MarkerAsterisk:
		t := 0.15
		var pts []typeset.Point
		for i := range 6 {
			a := float64(i) * math.Pi / 3
			c, s := detmath.Cos(a), detmath.Sin(a)
			pts = append(pts, pt(c-float64(t*s), s+float64(t*c)), pt(c+float64(t*s), s-float64(t*c)))
		}
		return polygon(pts...)
	case MarkerHorizontalBar:
		return polygon(pt(-1, -0.3), pt(1, -0.3), pt(1, 0.3), pt(-1, 0.3))
	case MarkerVerticalBar:
		return polygon(pt(-0.3, -1), pt(0.3, -1), pt(0.3, 1), pt(-0.3, 1))
	case MarkerAuto, MarkerNone, MarkerSquare, MarkerOfficeX, MarkerOfficeStar, MarkerOfficePlus, MarkerOfficeDot, MarkerOfficeDash:
	}
	return polygon(pt(-1, -1), pt(1, -1), pt(1, 1), pt(-1, 1))
}

// marker draws m centred on (x, y). A symbol of strokes alone is drawn
// in its border, or in its fill's colour and strokedWidth without one.
func (rd *renderer) marker(m Marker, x, y float64) {
	if m.Symbol == MarkerNone || m.Symbol == MarkerAuto || !numeric.Positive(m.Size) {
		return
	}
	border := m.Border
	if border != nil && !border.None {
		b := *border
		b.Width = math.Min(b.Width, m.Size/4)
		border = &b
	}
	fill := m.Fill
	if stroked(m.Symbol) {
		if rd.officeSquare(m, border) {
			h := float64(m.Size / 2)
			sq := polygon(typeset.Point{X: x - h, Y: y - h}, typeset.Point{X: x + h, Y: y - h}, typeset.Point{X: x + h, Y: y + h}, typeset.Point{X: x - h, Y: y + h})
			rd.add(paintPath(sq, fill, &Stroke{Color: fill.Color, Width: border.Width}))
		}
		if border == nil || border.None {
			if fill == nil {
				return
			}
			border = &Stroke{Color: fill.Color, Width: math.Min(strokedWidth, m.Size/4)}
		}
		fill = nil
	}
	rd.add(paintPath(markerPath(m.Symbol, x, y, m.Size), fill, border))
}

// officeSquare reports a marker m of strokes alone, its border border,
// that Word, Excel and PowerPoint draw over a square of its fill: one
// whose marker states a fill (markerOf leaves an automatic one unset) and
// outlines its strokes. The square is outlined in the fill's colour at the
// border's width.
//
// # Corpus evidence
//
//   - probe, docx: x, star and plus markers of 9 pt filled red without
//     a:ln print a red square 9 pt wide outlined in red 0.5 pt, the
//     strokes over it 0.5 pt in the series' automatic colour; the same
//     symbols without c:spPr print their strokes alone.
//   - probe, xlsx: the same markers print the same red squares 8.88 pt
//     wide in Excel, outlined 0.5 pt, the strokes over them in the
//     series' colours. probe, pptx: the same in PowerPoint, 7.92 pt wide.
func (rd *renderer) officeSquare(m Marker, border *Stroke) bool {
	return rd.c != nil && (rd.c.Word || rd.office()) && m.Fill != nil && !m.Fill.None && border != nil && !border.None
}

// strokedWidth is the width, in points, of a symbol of strokes alone
// whose marker has no border: the thinnest line of an Office theme.
const strokedWidth = 0.75
