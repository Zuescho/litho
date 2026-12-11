package odf

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// MeasureApp is what the LibreOffice application that prints a document
// brings to its dimension lines (ODF 1.3, Part 3, 10.3.12 draw:measure)
// beyond their styles.
type MeasureApp struct {
	// Unit is the application's drawing unit, in points: Writer's twip,
	// Calc's and Impress's hundredth of a millimetre. LibreOffice's item
	// pool states a dimension line's defaults as counts of it (800 for
	// draw:line-distance, 200 for draw:guide-overhang and for a line
	// end's width, 100 for draw:guide-distance), and the application
	// rounds the measured points to it.
	Unit float64
	// Inch writes the measured value in inches, its unit the inch sign,
	// as Impress does; millimetres otherwise.
	Inch bool
	// Pad is the inset of the value's text box, top, right, bottom and
	// left, when the style states no fo:padding: Impress's default
	// graphic style's.
	Pad [4]float64
}

// The applications' dimension line rules.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3 Writer draws a 6 cm
//     dimension line of no stated distances 40 points from its points,
//     its guides from 5 points off them to 10 points past it, and an
//     Arrow end of no stated width 10 points wide; Calc's of the same
//     file 0.8 cm, 1 mm and 2 mm.
//   - libreoffice/ods: sc/LargeAnchorOffset.ods prints its dimension line
//     0.8 cm from its points, its guides from 1 mm off them to 2 mm past
//     it.
//   - probe, odp: through gotenberg/gotenberg:9.10.3 Impress writes the
//     values of 0.6 to 2.8 cm dimension lines as 0.24" to 1.1", and sets
//     them 3.54 points further from the line and, outside the guides,
//     7.1 points further from them than Writer and Calc.
var (
	WriterMeasure  = MeasureApp{Unit: 0.05}
	CalcMeasure    = MeasureApp{Unit: 72 / 2540.0}
	ImpressMeasure = MeasureApp{Unit: 72 / 2540.0, Inch: true, Pad: [4]float64{0.125 / 2.54 * 72, 0.25 / 2.54 * 72, 0.125 / 2.54 * 72, 0.25 / 2.54 * 72}}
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
//   - probe, odt: Writer strokes its hairline dimension lines the same.
const measureHairline = 0.1

// hairlineArrow is the width a hairline's dashes are sized for: half a
// point.
const hairlineArrow = 0.5

// The value's font when no style sets one: Liberation Serif at 11.991
// points, Calc's 12 points as it prints them.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf137576_Measureline.ods prints "37 mm" in
//     Liberation Serif at 11.991 points.
const (
	measureFamily   = "Liberation Serif"
	measureFontSize = 11.991
)

// maxMeasureFont caps a dimension line's font size, in points. Anti-DoS
// guard, not spec-mandated: LibreOffice stops at 999.9 points.
const maxMeasureFont = 1000

// maxMeasureText caps the characters of a dimension line's text read.
// Anti-DoS guard, not spec-mandated: the text is a number and a unit.
const maxMeasureText = 1024

// maxMeasureDepth bounds the nesting of a dimension line's text read.
// Anti-DoS guard, not spec-mandated: its spans nest once or twice.
const maxMeasureDepth = 16

// measureLineWidth is the width a dimension line's text is laid out in:
// 65,536 points, wider than any text [maxMeasureText] bytes long, so the
// text stays on one line.
const measureLineWidth = 1 << 16

// The placement of the value and the arrows, measured on Writer, Calc and
// Impress. The value's baseline stands measureTextLift plus a tenth of
// the widest line end's width and length, half the line's width and the
// text box's bottom inset off the dimension line. LibreOffice counts the
// value measureTextTrim of its size narrower than its advance. It sets
// the value outside the guides, before the first, when that width
// passes the length, and then ends its advance measureTextTrim past the
// first arrow's base less half the arrow's width, half the line's width
// and the box's right inset. It turns the arrows outside, pointing in,
// when the value is outside, when the length is under one and a half
// times the arrows' lengths, or under the value's width and
// measureArrowRoom times them; an arrow outside carries a stub of the
// dimension line half the arrows' lengths and widths long, or, before
// the first when the value is there, its length and the value's width.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 6 cm hairline lines
//     whose Arrow ends are 0.2, 0.3 and 0.5 cm wide, as long or one and a
//     half times as long, set 12 point Liberation Sans 1.25, 1.79, 2.98,
//     1.57, 2.26 and 3.65 points off the line, 0.09 without arrows, 0.72
//     more on a 0.05 cm line.
//   - probe, odt: lines 0.6 to 2.8 cm long under 0.275 and 0.5 cm Arrow
//     ends turn the arrows in when the value plus 2.23 times the arrows'
//     lengths fits (22mm in at 2.2 cm, 20mm out at 2 cm under 0.275 cm
//     ends; 22mm out at 2.8 cm under 0.5 cm ends), the stub reaching
//     19.49 and 35.36 points past the guide; the value goes out past 9mm
//     in 0.9 cm, 26.59 points of advance, and its stub reaches its
//     advance plus the arrow's length less 1.34 points; Calc prints the
//     same, Impress the same but for its insets.
//   - libreoffice/odt: odfimport/fdo56272.odt prints "13.09mm" before
//     its 1.31 cm line, the arrows outside pointing in.
const (
	measureTextLift  = 0.09
	measureTextTrim  = 0.11
	measureArrowRoom = 2.23
)

// MeasureText is the style of a dimension line's value: its families in
// order of preference, its size in points and its colour.
type MeasureText struct {
	Families []string
	Size     float64
	Color    typeset.Color
}

// MeasureTextStyle returns the style of the value of the dimension line
// el: the text properties of its graphic style, over them those of its
// first paragraph's style, and over those its first span's, at
// LibreOffice's default font where none sets one; generic substitutes a
// face by its declaration's generic family, as Writer and Calc do.
func MeasureTextStyle(s *Styles, scope Scope, el *Element, generic bool) MeasureText {
	var layers []Props
	layers = append(layers, s.Layers(scope, FamilyGraphic, el.A(NSDraw, "style-name"), TextProps)...)
	if p := el.Child(NSText, "p"); p != nil {
		layers = append(layers, s.Layers(scope, FamilyParagraph, p.A(NSText, "style-name"), TextProps)...)
		if span := p.Child(NSText, "span"); span != nil {
			layers = append(layers, s.Layers(scope, FamilyText, span.A(NSText, "style-name"), TextProps)...)
		}
	}
	t := MeasureText{Families: []string{measureFamily}, Size: measureFontSize, Color: typeset.Color{A: 1}}
	for _, l := range layers {
		if name, ok := l.Lookup("style:font-name"); ok {
			if ff, ok := s.Fonts[name]; ok {
				t.Families = []string{ff.Family, ff.Substitute(generic), measureFamily}
			} else {
				t.Families = []string{name, measureFamily}
			}
		} else if f, ok := l.Lookup("fo:font-family"); ok && Unquote(f) != "" {
			t.Families = []string{Unquote(f), measureFamily}
		}
		if v, ok := Length(l.Get("fo:font-size")); ok && v > 0 {
			t.Size = min(v, maxMeasureFont)
		}
		if c, ok := ParseColor(l.Get("fo:color")); ok {
			t.Color = typeset.Color{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255, A: 1}
		}
		if l.Get("style:use-window-font-color") == "true" {
			t.Color = typeset.Color{A: 1}
		}
	}
	return t
}

// Measure is a draw:measure (ODF 1.3, Part 3, 10.3.12) laid out as
// LibreOffice draws it, in the coordinates of its svg:x1 to svg:y2.
type Measure struct {
	// Bounds is the box of what [Measure.Draw] paints.
	Bounds typeset.Rect
	// Text is the value the line shows, "" for none.
	Text  string
	frags []typeset.Fragment
}

// measureEnd is a line end's outline and its size.
type measureEnd struct {
	ops           []typeset.PathOp
	width, length float64
}

// LayMeasure lays out the dimension line el of graphic properties p, its
// line ends from ds and its value in style ts, as app prints it: the
// dimension line draw:line-distance to the left of the way from its first
// point to its second, with its line ends; a guide from each point,
// starting draw:guide-distance from it and passing the dimension line by
// draw:guide-overhang, the first and the second guide reaching
// draw:start-guide and draw:end-guide further past their points; and the
// value its paragraph writes (7.6.5 text:measure), the length recounted,
// its unit when draw:show-unit is true, along the line and never upside
// down. The arrows and the value move outside the guides as
// [measureArrowRoom] says. A line end is its draw:marker's outline,
// draw:marker-*-width wide, its viewBox top on the guide; one the
// document does not define is a triangle as long as it is wide. ok is
// false for a line of no length, one whose points do not parse, and one
// of draw:stroke none, which LibreOffice does not draw.
func LayMeasure(ctx context.Context, el *Element, p Props, ds *DrawStyles, app MeasureApp, ts MeasureText, fonts *text.Fonts) (*Measure, bool) {
	x1, ok1 := Length(el.A(NSSVG, "x1"))
	y1, ok2 := Length(el.A(NSSVG, "y1"))
	x2, ok3 := Length(el.A(NSSVG, "x2"))
	y2, ok4 := Length(el.A(NSSVG, "y2"))
	n := detmath.Hypot(x2-x1, y2-y1)
	stroke, ok := p.Lookup("draw:stroke")
	if !ok {
		stroke = "solid"
	}
	if !ok1 || !ok2 || !ok3 || !ok4 || n == 0 || stroke == "none" {
		return nil, false
	}
	line := measureStroke(p, ds, stroke)
	length := func(key string, units float64) float64 {
		if v, ok := Length(p.Get(key)); ok {
			return v
		}
		return float64(units * app.Unit)
	}
	dist := length("draw:line-distance", 800)
	over := length("draw:guide-overhang", 200)
	gap := length("draw:guide-distance", 100)
	startGuide := max(length("draw:start-guide", 0), 0)
	endGuide := max(length("draw:end-guide", 0), 0)
	var pad [4]float64
	for i, side := range [4]string{"top", "right", "bottom", "left"} {
		pad[i] = app.Pad[i]
		if v, ok := Length(p.Get("fo:padding-" + side)); ok {
			pad[i] = max(v, 0)
		} else if v, ok := Length(p.Get("fo:padding")); ok {
			pad[i] = max(v, 0)
		}
	}
	// u runs along the dimension line from the first point's side to the
	// second's; v turns it a quarter counterclockwise on the page, from
	// the points towards the dimension line.
	ux, uy := (x2-x1)/n, (y2-y1)/n
	vx, vy := uy, -ux
	at := func(ox, oy, u, v float64) typeset.Point {
		return typeset.Point{X: ox + float64(u*ux) + float64(v*vx), Y: oy + float64(u*uy) + float64(v*vy)}
	}
	ax, ay := x1+float64(dist*vx), y1+float64(dist*vy)
	ends := [2]*measureEnd{measureMarker(p, ds, app, "start"), measureMarker(p, ds, app, "end")}
	m := &Measure{}
	txt := measureString(el, p, app, measureValue(app, x1, y1, x2, y2))
	var tl *text.Line
	if strings.TrimSpace(txt) != "" && fonts != nil {
		lines, _, err := fonts.Layout(ctx, []text.Run{{Text: txt, Style: text.Style{Families: ts.Families, Size: ts.Size, Color: ts.Color}}}, measureLineWidth, text.Options{Whitespace: text.Preserve})
		// A value that does not lay out is left out: the error ends the
		// conversion at its next check when its context ended.
		if err == nil && len(lines) > 0 {
			tl = &lines[0]
			m.Text = strings.Join(strings.Fields(txt), " ")
		}
	}
	lw := line.Width
	if line.hairline {
		lw = 0
	}
	trim := float64(measureTextTrim * ts.Size)
	textW := 0.0
	if tl != nil {
		textW = max(tl.Width-trim, 0)
	}
	arrows := 0.0
	var lift, widest float64
	for _, e := range ends {
		if e != nil {
			arrows += e.length
			lift = max(lift, (e.width+e.length)/10)
			widest = max(widest, e.width)
		}
	}
	textOut := tl != nil && textW > n
	arrowsOut := arrows > 0 && (textOut || n < 1.5*arrows || textW+float64(measureArrowRoom/2*arrows) > n)
	var out []typeset.Fragment
	seg := func(u0, u1 float64, l measureLine) {
		out = append(out, l.stroke([]typeset.PathOp{
			{Kind: typeset.MoveTo, P: [3]typeset.Point{at(ax, ay, u0, 0)}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{at(ax, ay, u1, 0)}},
		})...)
	}
	main := line
	if line.hairline {
		main.hairline, main.Width = false, measureHairline
	}
	// The dimension line stops at the bases of arrows inside the guides.
	from, to := 0.0, n
	if !arrowsOut {
		if ends[0] != nil {
			from = ends[0].length
		}
		if ends[1] != nil {
			to = n - ends[1].length
		}
	}
	seg(from, to, main)
	lo, hi := 0.0, n
	if arrowsOut {
		stub := 0.0
		for _, e := range ends {
			if e != nil {
				stub += float64((e.length + e.width) / 2)
			}
		}
		first := stub
		if textOut && ends[0] != nil {
			first = ends[0].length + textW
		}
		if ends[0] != nil {
			seg(-first, -ends[0].length, main)
			lo = -first
		}
		if ends[1] != nil {
			seg(n+ends[1].length, n+stub, main)
			hi = n + stub
		}
	}
	guide := func(ox, oy, extra float64) {
		g0, g1 := at(ox, oy, 0, gap-extra), at(ox, oy, 0, dist+over)
		out = append(out, line.stroke([]typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{g0}}, {Kind: typeset.LineTo, P: [3]typeset.Point{g1}}})...)
	}
	guide(x1, y1, startGuide)
	guide(x2, y2, endGuide)
	pts := []typeset.Point{{X: x1, Y: y1}, {X: x2, Y: y2}, at(x1, y1, 0, gap-startGuide), at(x2, y2, 0, gap-endGuide), at(x1, y1, 0, dist+over), at(x2, y2, 0, dist+over), at(ax, ay, lo, 0), at(ax, ay, hi, 0)}
	for i, e := range ends {
		if e == nil {
			continue
		}
		// An arrow inside points out of the line, its body towards the
		// other guide; one outside points into it.
		tip, dir := 0.0, 1.0
		if i == 1 {
			tip, dir = n, -1
		}
		if arrowsOut {
			dir = -dir
		}
		ops := make([]typeset.PathOp, len(e.ops))
		for k, op := range e.ops {
			ops[k] = op
			for j := range op.P {
				// The outline's along runs back from the tip, across is
				// to the line's left.
				along, across := op.P[j].X, op.P[j].Y
				q := at(ax, ay, tip+float64(dir*along), across)
				ops[k].P[j] = q
				pts = append(pts, q)
			}
		}
		out = append(out, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: line.Color}})
	}
	if tl != nil {
		base := measureTextLift + lift + float64(lw/2) + pad[2]
		centre := n / 2
		if textOut {
			first := 0.0
			if ends[0] != nil {
				first = ends[0].length + float64(ends[0].width/2)
			}
			centre = -(first + float64(lw/2) + pad[1]) + trim - float64(tl.Width/2)
		}
		angle := detmath.Atan2(uy, ux)
		if angle >= math.Pi/2-turnEpsilon || angle < -math.Pi/2-turnEpsilon {
			// Text reads left to right or upwards, never upside down.
			angle -= math.Pi
		}
		sin, cos := detmath.Sincos(angle)
		mid := at(ax, ay, centre, 0)
		runs := make([]typeset.Fragment, 0, len(tl.Runs))
		for _, run := range tl.Runs {
			t := *run
			t.Origin = typeset.Point{X: run.Origin.X - float64(tl.Width/2), Y: -base}
			runs = append(runs, &t)
		}
		out = append(out, &typeset.Group{Transform: typeset.Matrix{A: cos, B: sin, C: -sin, D: cos, E: mid.X, F: mid.Y}, Opacity: 1, Content: runs})
		half := float64(tl.Width / 2)
		for _, u := range [2]float64{centre - half, centre + half} {
			pts = append(pts, at(ax, ay, u, base), at(ax, ay, u, base+tl.Ascent))
		}
	}
	m.Bounds = measureBounds(pts, max(line.Width, widest)/2)
	m.frags = out
	return m, true
}

// turnEpsilon is the slack under which a text's angle counts as the
// quarter turn it lies on.
const turnEpsilon = 1e-9

// Draw returns the fragments of m moved by (dx, dy).
func (m *Measure) Draw(dx, dy float64) []typeset.Fragment {
	if dx == 0 && dy == 0 {
		return m.frags
	}
	return []typeset.Fragment{&typeset.Group{Transform: typeset.Matrix{A: 1, D: 1, E: dx, F: dy}, Opacity: 1, Content: m.frags}}
}

// measureBounds returns the box of pts grown by pad.
func measureBounds(pts []typeset.Point, pad float64) typeset.Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, q := range pts {
		x0, y0 = math.Min(x0, q.X), math.Min(y0, q.Y)
		x1, y1 = math.Max(x1, q.X), math.Max(y1, q.Y)
	}
	return typeset.Rect{X: x0 - pad, Y: y0 - pad, Width: x1 - x0 + 2*pad, Height: y1 - y0 + 2*pad}
}

// measureLine is a dimension line's stroke; a hairline strokes at 0.
type measureLine struct {
	shape.Line
	hairline bool
}

// stroke returns the fragments that stroke ops with l.
func (l measureLine) stroke(ops []typeset.PathOp) []typeset.Fragment {
	if l.Color.A <= 0 {
		return nil
	}
	out := shape.Stroke(ops, l.Line)
	if l.hairline {
		for _, f := range out {
			if p, ok := f.(*typeset.Path); ok && p.Stroke != nil {
				p.Stroke.Width = 0
			}
		}
	}
	return out
}

// measureStroke reads the stroke of graphic properties p (ODF 1.3, Part
// 3, 20.410 svg:stroke-width, 20.408 svg:stroke-color, 20.168
// draw:stroke-dash), a solid hairline of LibreOffice's pool colour
// #3465a4 where no style sets one.
func measureStroke(p Props, ds *DrawStyles, kind string) measureLine {
	w, _ := Length(p.Get("svg:stroke-width"))
	w = max(w, 0)
	c, ok := ParseColor(p.Get("svg:stroke-color"))
	if !ok {
		c = Color{R: 0x34, G: 0x65, B: 0xa4}
	}
	l := measureLine{Line: shape.Line{Width: w, Color: typeset.Color{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255, A: 1}, Join: typeset.RoundJoin}}
	if v, ok := Percent(p.Get("svg:stroke-opacity")); ok {
		l.Color.A = math.Max(0, math.Min(1, v))
	}
	if w == 0 {
		l.Width, l.hairline = hairlineArrow, true
	}
	if kind == "dash" && ds != nil {
		if d := ds.Dashes[p.Get("draw:stroke-dash")]; d != nil {
			l.Dash = d.DashArray(l.Width)
		}
	}
	switch p.Get("svg:stroke-linecap") {
	case "round":
		l.Cap = typeset.RoundCap
	case "square":
		l.Cap = typeset.SquareCap
	}
	return l
}

// measureMarker returns the line end draw:marker-<end> names, its outline
// in (along, across) coordinates: along from the tip back along the
// line, across to its left; nil for none.
func measureMarker(p Props, ds *DrawStyles, app MeasureApp, end string) *measureEnd {
	name := p.Get("draw:marker-" + end)
	if name == "" {
		return nil
	}
	w, ok := Length(p.Get("draw:marker-" + end + "-width"))
	if !ok || !numeric.PositiveFinite(w) {
		w = float64(200 * app.Unit)
	}
	var mk *Marker
	if ds != nil {
		mk = ds.Markers[name]
	}
	var ops []typeset.PathOp
	vb := [4]float64{0, 0, 1, 1}
	if mk != nil && mk.ViewBox[2] > 0 && mk.ViewBox[3] > 0 {
		ops, _ = svg.PathData(mk.D)
		vb = mk.ViewBox
	}
	if len(ops) == 0 {
		ops = []typeset.PathOp{
			{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 0.5, Y: 0}}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 1, Y: 1}}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 0, Y: 1}}},
			{Kind: typeset.ClosePath},
		}
		vb = [4]float64{0, 0, 1, 1}
	}
	h := float64(w * vb[3] / vb[2])
	placed := make([]typeset.PathOp, len(ops))
	for i, op := range ops {
		placed[i] = op
		for j := range op.P {
			q := op.P[j]
			placed[i].P[j] = typeset.Point{X: float64((q.Y - vb[1]) / vb[3] * h), Y: float64(((q.X-vb[0])/vb[2] - 0.5) * w)}
		}
	}
	return &measureEnd{ops: placed, width: w, length: h}
}

// measureValue returns the length from (x1, y1) to (x2, y2), in points,
// as app writes a dimension line's value: each point rounded to its
// unit, the length rounded to it, in millimetres or inches with at most
// two decimals, the trailing zeros dropped, a full stop for the decimal
// separator whatever the file's locale wrote.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/LargeAnchorOffset.ods prints its "79,99" as
//     79.99; sc/tdf137576_Measureline.ods prints 37 mm as 37.
//   - probe, odt: Writer prints a 6 cm line from 3 cm as 59.99, its
//     points 1,701 and 5,102 twips from the page's edge.
//   - libreoffice/odt: odfimport/fdo56272.odt prints its 1.309 cm line
//     as 13.09.
func measureValue(app MeasureApp, x1, y1, x2, y2 float64) string {
	r := func(v float64) float64 { return math.Round(v / app.Unit) }
	units := math.Round(detmath.Hypot(r(x2)-r(x1), r(y2)-r(y1)))
	pt := float64(units * app.Unit)
	v := pt * 25.4 / 72
	if app.Inch {
		v = pt / 72
	}
	s := strconv.FormatFloat(math.Round(v*100)/100, 'f', 2, 64)
	return strings.TrimRight(strings.TrimRight(s, "0"), ".")
}

// measureString returns the text the paragraphs of el write, a text:s
// as its text:c spaces (ODF 1.3, Part 3, 6.1.3), a tab or line break as
// a space, a value field (7.6.5 text:measure kind value) as value and a
// unit field as app's unit when draw:show-unit is true, else nothing.
func measureString(el *Element, p Props, app MeasureApp, value string) string {
	unit := ""
	if p.Get("draw:show-unit") == "true" {
		unit = "mm"
		if app.Inch {
			unit = `"`
		}
	}
	var sb strings.Builder
	for _, c := range el.Children {
		if c.Is(NSText, "p") {
			measureRuns(c, &sb, value, unit, 0)
		}
	}
	return sb.String()
}

// measureRuns writes the text of el to sb as [measureString] says. It
// stops once sb holds more than [maxMeasureText] bytes.
func measureRuns(el *Element, sb *strings.Builder, value, unit string, depth int) {
	if depth > maxMeasureDepth {
		return
	}
	for _, c := range el.Children {
		if sb.Len() > maxMeasureText {
			return
		}
		switch {
		case c.IsText():
			sb.WriteString(c.Text)
		case c.Is(NSText, "s"):
			n, err := intconv.Atoi(c.A(NSText, "c"))
			if err != nil || n < 1 {
				n = 1
			}
			sb.WriteString(strings.Repeat(" ", min(n, maxMeasureText)))
		case c.Is(NSText, "tab"), c.Is(NSText, "line-break"):
			sb.WriteByte(' ')
		case c.Is(NSText, "measure"):
			switch c.A(NSText, "kind") {
			case "value":
				sb.WriteString(value)
			case "unit":
				sb.WriteString(unit)
			}
		default:
			measureRuns(c, sb, value, unit, depth+1)
		}
	}
}
