package chart

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxExplosion caps how far a slice is pushed out of its pie, in percent
// of the radius. Anti-DoS guard, not spec-mandated: ECMA-376's explosion
// has no upper bound, and a pie that makes room for a slice pushed out
// four radii already draws at a fifth of its radius.
const maxExplosion = 400

// minHoleSize and maxHoleSize bound a doughnut's hole, in percent of its
// radius: ECMA-376's ST_HoleSize allows at most 90, and the floor keeps a
// hole visible.
const (
	minHoleSize = 10
	maxHoleSize = 90
)

// arc appends to ops the circular arc of centre (cx, cy) and radius r from
// angle a0 to a1, in radians counter-clockwise from the x axis with y up,
// as cubic Béziers of at most a quarter turn each.
func arc(ops []typeset.PathOp, cx, cy, r, a0, a1 float64) []typeset.PathOp {
	n := int(math.Ceil(math.Abs(a1-a0) / (math.Pi / 2)))
	n = max(n, 1)
	step := (a1 - a0) / float64(n)
	k := 4.0 / 3 * detmath.Tan(step/4)
	at := func(a float64) typeset.Point {
		return typeset.Point{X: cx + float64(r*detmath.Cos(a)), Y: cy - float64(r*detmath.Sin(a))}
	}
	for i := range n {
		s, e := a0+float64(float64(i)*step), a0+float64(float64(i+1)*step)
		p0, p3 := at(s), at(e)
		c1 := typeset.Point{X: p0.X - float64(k*r*detmath.Sin(s)), Y: p0.Y - float64(k*r*detmath.Cos(s))}
		c2 := typeset.Point{X: p3.X + float64(k*r*detmath.Sin(e)), Y: p3.Y + float64(k*r*detmath.Cos(e))}
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{c1, c2, p3}})
	}
	return ops
}

// sector returns the outline of the ring sector between radii r0 and r1
// and angles a0 and a1, a pie slice when r0 is 0.
func sector(cx, cy, r0, r1, a0, a1 float64) []typeset.PathOp {
	start := typeset.Point{X: cx + float64(r1*detmath.Cos(a0)), Y: cy - float64(r1*detmath.Sin(a0))}
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{start}}}
	ops = arc(ops, cx, cy, r1, a0, a1)
	if r0 <= 0 {
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: cx, Y: cy}}})
	} else {
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: cx + float64(r0*detmath.Cos(a1)), Y: cy - float64(r0*detmath.Sin(a1))}}})
		ops = arc(ops, cx, cy, r0, a1, a0)
	}
	return append(ops, typeset.PathOp{Kind: typeset.ClosePath})
}

// pieLabel is a data label of a sector, laid out before the pie is sized.
type pieLabel struct {
	b   *block
	lb  Labels
	mid float64
	// half is half the sector's sweep, in radians.
	half   float64
	r0, r1 float64
	cx, cy float64
	// tilt squeezes the label's offset from the centre vertically on a
	// three-dimensional pie, 0 on a flat one.
	tilt float64
	// depth is the height of a three-dimensional pie's rim, in points.
	depth float64
	// plane reports a three-dimensional pie drawn without perspective,
	// whose labels a workbook sets by Excel's flat rules taken in the
	// pie's plane (officeNearRim).
	plane bool
	// parts counts the label's parts, the lines it takes unwrapped.
	parts int
	// cam is the camera of a three-dimensional pie Office draws
	// (pie3D.fit), nil otherwise, and ex how far its sector is moved out,
	// in radii.
	cam *pie3D
	ex  float64
}

// pies draws a pie or doughnut group into plot: the sectors of the first
// series, or a ring per series, clockwise from the first slice angle.
func (rd *renderer) pies(plot typeset.Rect) {
	g := rd.c.Groups[0]
	if len(g.Series) == 0 {
		return
	}
	series := g.Series
	if g.Kind == Pie {
		series = series[:1]
	}
	cx, cy := plot.X+float64(plot.Width/2), plot.Y+float64(plot.Height/2)
	r := math.Min(plot.Width, plot.Height) / 2
	maxExpl := 0.0
	for _, s := range series {
		maxExpl = math.Max(maxExpl, s.Explosion)
		if rd.officeLayout() {
			// Office shrinks the pie for the series' explosion alone
			// (officePie).
			continue
		}
		for _, p := range s.Points {
			if p.HasExplosion {
				maxExpl = math.Max(maxExpl, p.Explosion)
			}
		}
	}
	maxExpl = math.Max(0, math.Min(maxExpl, maxExplosion)) / 100
	// Labels placed outside take room from the pie, unless the pie's
	// rectangle already leaves it (officeLabelledPie).
	outside := rd.pieOutside(g) && !rd.officeLabelledPie(g)
	maxW, maxH := 0.0, 0.0
	for _, s := range series {
		for j := range rd.data(s.Values).Len() {
			if lb := rd.labelsAt(g, s, j); rd.labelOutside(lb) {
				if b := rd.measure(rd.labelText(g, s, j, 0, lb, 0), lb.Style, 0); b != nil {
					w, h := b.rotated()
					maxW, maxH = math.Max(maxW, w), math.Max(maxH, h)
				}
			}
		}
	}
	if outside && rd.fixed == nil {
		r = math.Min((plot.Width-2*maxW)/2, (plot.Height-2*maxH)/2) - labelSpacing
		if rd.powerPointBestFitPie(g) {
			sq := officePie(plot)
			cx, cy = sq.X+float64(sq.Width/2), sq.Y+float64(sq.Height/2)
			r = float64(sq.Width*officeLabelledShare) / 2
		}
	}
	t := rd.pieView(g)
	if t != nil && rd.fixed == nil {
		// A tilted pie is an ellipse on its rim: its height is its
		// width times the tilt, plus the rim, so the plot's width bounds
		// it before its height does.
		w, h := float64(plot.Width/2), float64(plot.Height/2)
		if outside {
			w = float64((plot.Width-2*maxW)/2) - labelSpacing
			h -= maxH
		}
		r = math.Min(w, h/(t.tilt+float64(t.rim/2)))
	}
	r /= 1 + maxExpl
	if !above(r, 1) {
		return
	}
	hole := 0.0
	if g.Kind == Doughnut {
		hole = float64(r * math.Max(minHoleSize, math.Min(holeSize(g), maxHoleSize)) / 100)
	}
	first := turnAngle(g.FirstSliceAngle)
	dir := -1.0
	if g.CounterClockwise {
		dir = 1
	}
	if rd.fixed != nil {
		// A placed pie fills its rectangle, less the room its most
		// exploded sector takes (chart2's PieChart::getMaxOffset).
		r = math.Min(plot.Width, plot.Height) / 2 / (1 + maxExpl)
		if t != nil {
			r = math.Min(plot.Width/2, plot.Height/2/(t.tilt+float64(t.rim/2))) / (1 + maxExpl)
		}
		if g.Kind == Doughnut {
			hole = float64(r * math.Max(minHoleSize, math.Min(holeSize(g), maxHoleSize)) / 100)
		}
	}
	if t != nil {
		// A three-dimensional pie turns by its view's rotY: its group has
		// no first slice angle (ECMA-376 Part 1, 21.2.2.140 pie3DChart).
		first += rd.c.View3D.RotY
		if !t.cam.turned {
			cy -= float64(t.rim * r / 2)
		}
	}
	start := float64((90 - first) * math.Pi / 180)
	var cut []pieSlice
	if t != nil && t.cam.turned {
		// Office's camera fills the room the labels outside leave.
		room := plot
		if outside && rd.fixed == nil {
			mw := maxW + labelSpacing
			room = typeset.Rect{X: plot.X + mw, Y: plot.Y + maxH, Width: plot.Width - float64(2*mw), Height: plot.Height - float64(2*maxH)}
		}
		cut = rd.pieSlices(series[0], start, dir)
		ex := 0.0
		for _, c := range cut {
			ex = math.Max(ex, c.ex)
		}
		if len(cut) == 0 || !t.fit(room, ex) {
			return
		}
		r = t.face.Width / 2
		cx, cy = t.face.X+float64(t.face.Width/2), t.face.Y+float64(t.face.Height/2)
	}
	ringW := (r - hole) / float64(len(series))
	var labels []pieLabel
	var tops []typeset.Fragment
	for si, s := range series {
		vals := rd.data(s.Values)
		n := min(vals.Len(), MaxPoints)
		total := 0.0
		for j := range n {
			if v, ok := vals.number(j); ok {
				total += math.Abs(v)
			}
		}
		if total <= 0 {
			continue
		}
		var shares []float64
		if rd.office() {
			shares = officeShares(vals, n, total)
		}
		r0 := hole + float64(float64(si)*ringW)
		r1 := r0 + ringW
		a := start
		for j := range n {
			v, ok := vals.number(j)
			if !ok || (v == 0 && !rd.officeZeroLabel(g, t)) {
				continue
			}
			sweep := float64(dir * math.Abs(v) / total * 2 * math.Pi)
			a0, a1 := a, a+sweep
			a = a1
			mid := (a0 + a1) / 2
			ex := s.Explosion
			if p := rd.point(s, j); p != nil && p.HasExplosion {
				ex = p.Explosion
			}
			ex = math.Max(0, math.Min(ex, maxExplosion)) / 100 * r
			if g.Kind == Doughnut && si != len(series)-1 {
				ex = 0
			}
			pcx, pcy := cx+float64(ex*detmath.Cos(mid)), cy-float64(ex*detmath.Sin(mid))
			if t != nil && t.cam.turned {
				// The label follows its slice's top out of the pie.
				sn, c := detmath.Sincos(mid)
				e := ex / r
				h := t.slab / 2
				at, o := t.point(float64(e*c), float64(e*sn), h), t.point(0, 0, h)
				pcx, pcy = cx+(at.X-o.X), cy+(at.Y-o.Y)
			}
			lo, hi := math.Min(a0, a1), math.Max(a0, a1)
			ops := sector(pcx, pcy, r0, r1, hi, lo)
			if math.Abs(sweep) >= 2*math.Pi-1e-9 {
				ops = ellipse(pcx, pcy, r1, r1)
				if r0 > 0 {
					ops = append(ops, ellipse(pcx, pcy, r0, r0)...)
				}
			}
			fill := rd.fillOf(g, s, j)
			switch {
			case v == 0, t != nil && t.cam.turned:
				// A point of zero has no sector, only its label; Office's
				// camera draws the slices once their order is known.
			case t != nil:
				// The rims in front are drawn first, the tops over them.
				for _, rim := range t.rimOps(pcx, pcy, r1, lo, hi) {
					rd.add(paintPath(rim, shaded(fill, pieRim), rd.borderOf(g, s, j)))
				}
				ops = tiltOps(ops, pcy, t.tilt)
				mark := len(rd.out)
				rd.pieSector(ops, fill, rd.borderOf(g, s, j))
				tops = append(tops, rd.out[mark:]...)
				rd.out = rd.out[:mark]
			default:
				rd.pieSector(ops, fill, rd.borderOf(g, s, j))
			}
			lb := rd.labelsAt(g, s, j)
			if !lb.Any() {
				continue
			}
			wrap := 0.0
			if rd.office() {
				// Office wraps a pie's label in the box width the label
				// states, else at a share of the chart's width
				// (officeLabelShare).
				share := officeLabelShare
				if lb.Width > 0 {
					share = lb.Width
				}
				wrap = math.Max(float64(rd.page.Width*share)-2*officeLabelInsetX, 1)
			}
			pct := math.Abs(v) / total
			if shares != nil && wholePercent(percentCode(lb)) {
				pct = shares[j]
			}
			txt := rd.labelText(g, s, j, v, lb, pct)
			b := rd.measure(txt, lb.Style, wrap)
			if b == nil {
				continue
			}
			l := pieLabel{b: b, lb: lb, mid: mid, half: math.Abs(sweep) / 2, r0: r0, r1: r1, cx: pcx, cy: pcy, parts: strings.Count(txt, "\n") + 1}
			if t != nil {
				l.tilt = t.tilt
				l.depth = float64(t.rim * r)
				if t.cam.turned {
					l.depth = t.wall
					l.cam, l.ex = t, ex/r
				}
				l.plane = t.perspective == 0
			}
			labels = append(labels, l)
		}
	}
	if cut != nil {
		rd.cameraSlices(g, series[0], t, cut, dir)
	}
	rd.out = append(rd.out, tops...)
	var out []pieLabel
	for _, l := range labels {
		if (rd.powerPointOutside(l) || rd.officeOutside(l)) && l.lb.Layout == nil {
			out = append(out, l)
			continue
		}
		rd.placePieLabel(l)
	}
	rd.powerPointOutsideLabels(out)
}

// pieSlices returns the slices of pie series s under Office's camera, the
// first from angle start, turning by dir, each moved out by its explosion.
func (rd *renderer) pieSlices(s *Series, start, dir float64) []pieSlice {
	vals := rd.data(s.Values)
	n := min(vals.Len(), MaxPoints)
	total := 0.0
	for j := range n {
		if v, ok := vals.number(j); ok {
			total += math.Abs(v)
		}
	}
	if total <= 0 {
		return nil
	}
	out := make([]pieSlice, 0, n)
	a := start
	for j := range n {
		v, ok := vals.number(j)
		if !ok || v == 0 {
			continue
		}
		sweep := float64(dir * math.Abs(v) / total * 2 * math.Pi)
		a0, a1 := a, a+sweep
		a = a1
		ex := s.Explosion
		if p := rd.point(s, j); p != nil && p.HasExplosion {
			ex = p.Explosion
		}
		sn, c := detmath.Sincos((a0 + a1) / 2)
		out = append(out, pieSlice{lo: math.Min(a0, a1), hi: math.Max(a0, a1), ex: math.Max(0, math.Min(ex, maxExplosion)) / 100, c: c, s: sn, j: j})
	}
	return out
}

// cameraSlices draws the slices cut of series s of pie group g under
// Office's camera t, turning by dir: the walls the camera sees, farther
// slices first, the side wall and the cut faces where a slice stands apart
// from its neighbour, shaded by officeLight; then the top faces.
func (rd *renderer) cameraSlices(g *Group, s *Series, t *pie3D, cut []pieSlice, dir float64) {
	n := len(cut)
	for _, i := range t.farFirst(cut) {
		c := cut[i]
		lo, hi := false, false
		if n > 1 {
			// Turning clockwise, the slice after this one meets it at lo.
			atLo, atHi := cut[(i+n-1)%n], cut[(i+1)%n]
			if dir < 0 {
				atLo, atHi = atHi, atLo
			}
			lo, hi = c.ex > 0 || atLo.ex > 0, c.ex > 0 || atHi.ex > 0
		}
		u, v := c.shift()
		for _, sd := range t.sides(c, lo, hi) {
			rd.paint(sd.ops, t.sidePaint(rd.fillOf(g, s, c.j), sd, u, v), rd.borderOf(g, s, c.j))
		}
	}
	for _, c := range cut {
		rd.pieSector(t.topOps(c), rd.fillOf(g, s, c.j), rd.borderOf(g, s, c.j))
	}
}

// powerPointOutside reports a best-fit label of a flat pie in a
// presentation (powerPointBestFit) that PowerPoint sets outside its
// sector: one whose box, centred where an inside label goes, leaves the
// sector.
//
// # Corpus evidence
//
//   - libreoffice/pptx: chart2/tdf122765.pptx's best-fit labels of
//     sectors of 1 to 3 per cent print outside the pie, those of 13 to 58
//     per cent inside.
func (rd *renderer) powerPointOutside(l pieLabel) bool {
	if !rd.powerPointBestFit(l.lb) || l.r0 > 0 || l.tilt > 0 || l.half >= math.Pi/2 {
		return false
	}
	w, h := l.b.rotated()
	c, s := detmath.Cos(l.mid), detmath.Sin(l.mid)
	rm := l.r1 * 0.6
	x, y := float64(rm*c), float64(rm*s)
	for _, d := range [][2]float64{{-1, -1}, {-1, 1}, {1, -1}, {1, 1}} {
		px, py := x+float64(d[0]*w/2), y+float64(d[1]*h/2)
		if detmath.Hypot(px, py) > l.r1 {
			return true
		}
		// The corner's angle from the sector's middle.
		a := math.Abs(math.Remainder(detmath.Atan2(py, px)-l.mid, 2*math.Pi))
		if a > l.half {
			return true
		}
	}
	return false
}

// officeOutside reports a label l of a pie in a workbook or a document
// that Excel and Word set outside its sector at best fit (officeNearRim):
// the label of a point of zero (officeZeroLabel), and a label set on a
// line per part whose box, at its place near the rim (officeRimReach),
// crosses a radial edge of its sector by more than officeEdgeSlack. Office
// wraps a label it keeps inside narrower than litho does, inside words, so
// on a flat pie a label litho wraps keeps the half-diagonal test of
// placePieLabel. On a workbook's three-dimensional pie drawn without
// perspective (officeNearRim) the box is set in the pie's plane, its
// height divided by the tilt, wrapped labels included, and how far it
// crosses the edge is measured on the page.
//
// # Corpus evidence
//
//   - probe, xlsx: two-sector pies 90.7 pt in radius, labels of name and
//     percent 22 pt square at best fit: Excel sets the label of a sector of
//     2 or 4 per cent outside (its box 7.7 and 4.3 pt past an edge), of 6
//     to 20 per cent at any angle inside (0.8 pt past an edge to wholly
//     within); a one-letter name at 8 per cent inside; zero points of a
//     five-sector pie outside, first or fourth.
//   - litho/xlsx: charts_pie_doughnut's 6 per cent label of a 67 pt pie
//     prints outside (6.6 pt past an edge), its 11 per cent one inside (0.9
//     pt); real_dashboard's and chart_sheet's eight labels inside.
//   - openxmlsdk/xlsx: xl8galry's ten labels of 3 to 19 per cent print
//     inside, up to 1.5 pt past an edge; ProductCompetitiveAnalysis's 5 per
//     cent label 104 pt wide outside, its other four inside.
//   - probe, xlsx: 45544's labels in five frames: those on a line per part
//     print outside 4.9 pt or more past an edge and inside within 2.8 pt;
//     those Excel wraps inside break inside words, narrower than litho.
//   - litho/docx: charts-pie-doughnut's 8 per cent label prints outside in
//     Word 1.0 pt past an edge, its 12 per cent one inside within it: not
//     separated, left inside.
//   - poi/xlsx: spreadsheet/45544.xlsx's first pie (rotX 15, perspective
//     0): the seven labels, two to five lines of 12 pt, cross an edge by 2
//     to 117 pt in the plane and Excel sets all seven outside.
//   - probe, xlsx: x28's copies of 45544's pie at rotX 30, perspective 0:
//     Excel sets the seven labels of the 57.6 pt pie outside; of the 119.7
//     pt pie it keeps "Marketing 10%" inside, 3.7 pt past an edge in the
//     plane and under 3 on the page, and "Finance - Investment Banking 22%",
//     wrapped on four lines, which crosses by 8.3 in the plane: litho sets
//     that one outside.
func (rd *renderer) officeOutside(l pieLabel) bool {
	if !rd.officeNearRim(l) {
		return false
	}
	if l.half == 0 {
		return true
	}
	if l.half >= math.Pi/2 || (len(l.b.lines) > l.parts && l.tilt == 0) {
		return false
	}
	w, h := l.b.rotated()
	if l.tilt > 0 {
		h /= l.tilt
	}
	c, s := detmath.Cos(l.mid), detmath.Sin(l.mid)
	d := officeRimReach(l.r1, w, h, c, s)
	x, y := float64(d*c), float64(d*s)
	for _, k := range [][2]float64{{-1, -1}, {-1, 1}, {1, -1}, {1, 1}} {
		px, py := x+float64(k[0]*w/2), y+float64(k[1]*h/2)
		// The corner's angle from the sector's middle, and its distance
		// from the nearer radial edge, negative past it.
		a := math.Abs(math.Remainder(detmath.Atan2(py, px)-l.mid, 2*math.Pi))
		if a >= math.Pi/2+l.half {
			return true
		}
		past := float64(detmath.Hypot(px, py) * detmath.Sin(l.half-a))
		if l.tilt > 0 {
			// The distance on the page: the plane's squeezed by the tilt
			// across the nearer edge.
			e := l.mid + math.Copysign(l.half, math.Remainder(detmath.Atan2(py, px)-l.mid, 2*math.Pi))
			ce, se := detmath.Cos(e), float64(detmath.Sin(e)*l.tilt)
			past = float64(past*l.tilt) / detmath.Hypot(ce, se)
		}
		if past < -officeEdgeSlack {
			return true
		}
	}
	return false
}

// officeEdgeSlack is how far past a radial edge of its sector the box of
// a best-fit label may stand at its place near the rim before Excel sets
// the label outside (officeOutside), in points: the middle of the band
// between the 1.5 pt of the farthest label Excel keeps inside and the 4.3
// pt of the nearest it sets outside.
const officeEdgeSlack = 3.0

// officeZeroLabel reports a pie group g of a workbook, flat or seen
// without perspective (t), that labels a point of zero: Excel sets its label outside the pie where
// the point's empty sector stands (officeOutside); an empty cell has no
// label.
//
// # Corpus evidence
//
//   - probe, xlsx: five-sector pies with a zero first or fourth label it
//     "0%" outside the rim at the zero's angle; the same pie with an empty
//     cell for the zero labels four points.
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content_TP10209823's
//     three-dimensional pie labels its zero point outside with a leader.
//   - probe, xlsx: x43's five-sector pie with a zero fourth, made
//     three-dimensional (rotX 30, perspective 30), labels it "Strong 0%"
//     outside, up and left of the pie; litho, which keeps the pies it
//     draws with perspective to 0.6 of the radius, leaves it unlabelled
//     there.
func (rd *renderer) officeZeroLabel(g *Group, t *pie3D) bool {
	return rd.office() && !rd.c.PowerPoint && !rd.c.Word && g.Kind == Pie && (t == nil || t.perspective == 0) && rd.officeLabelledPie(g)
}

// powerPointOutsideLabels sets the labels ls of a pie outside its sectors
// as PowerPoint sets best-fit labels that do not fit inside: each just
// past its sector's edge on the side the sector's middle faces, the
// labels of one side moved apart down the page where they overlap, a
// leader line from the sector to each label its move takes away from it.
func (rd *renderer) powerPointOutsideLabels(ls []pieLabel) {
	type placed struct {
		l          pieLabel
		lx, ly     float64
		w, h       float64
		px, py, ny float64
	}
	var sides [2][]placed
	for _, l := range ls {
		w, h := l.b.rotated()
		c, s := detmath.Cos(l.mid), detmath.Sin(l.mid)
		d := l.r1 + labelSpacing
		ex, ey := l.cx+float64(d*c), l.cy-float64(d*s)
		p := placed{l: l, lx: ex + float64(c*w/2), ly: ey - float64(s*h/2), w: w, h: h, px: l.cx + float64(l.r1*c), py: l.cy - float64(l.r1*s)}
		if l.tilt > 0 {
			p.lx, p.ly, p.px, p.py = officeTiltedOutside(l, w, h)
		}
		p.ny = p.ly
		side := 0
		if c < 0 {
			side = 1
		}
		sides[side] = append(sides[side], p)
	}
	for _, ps := range sides {
		slices.SortStableFunc(ps, func(a, b placed) int { return cmp.Compare(a.ly, b.ly) })
		for i := 1; i < len(ps); i++ {
			if top := ps[i-1].ly + float64((ps[i-1].h+ps[i].h)/2); ps[i].ly < top {
				ps[i].ly = top
			}
		}
		for i, p := range ps {
			if rd.officeFramed(p.l) {
				p.lx, p.ly = rd.officeInFrame(p.lx, p.ly, p.w, p.h)
				ps[i] = p
			}
			if p.l.lb.Leaders && p.ly != p.ny {
				rd.officeLeader(p.px, p.py, p.lx, p.ly, p.w)
			}
			rd.labelFrame(p.l.b, p.l.lb, p.lx, p.ly)
		}
	}
}

// officeFramed reports a label l of a pie in a workbook that Excel sets
// outside its sector at best fit (officeNearRim) and keeps inside the
// chart's frame (officeInFrame).
func (rd *renderer) officeFramed(l pieLabel) bool {
	return !rd.c.Word && rd.officeNearRim(l)
}

// officeInFrame returns the centre (x, y) of a box w by h points moved the
// least that keeps it officeFrameInset inside each edge of the chart's
// frame, or centred across a frame too small for it.
func (rd *renderer) officeInFrame(x, y, w, h float64) (float64, float64) {
	pg := rd.page
	fit := func(v, half, lo, size float64) float64 {
		a, b := lo+officeFrameInset+half, lo+size-officeFrameInset-half
		if a > b {
			return lo + float64(size/2)
		}
		return math.Max(a, math.Min(v, b))
	}
	return fit(x, w/2, pg.X, pg.Width), fit(y, h/2, pg.Y, pg.Height)
}

// officeFrameInset is how far inside the chart's frame Excel keeps the box
// of a pie label it sets outside, in points. The top is measured; no
// print sets a label against the other three sides, which take the same
// inset.
//
// # Corpus evidence
//
//   - probe, xlsx: x57's two-sector pies of 6 to 12 per cent with wrapped
//     names and x43's of 2 and 4 per cent, sectors at twelve o'clock: Excel
//     stops their labels' boxes 5.8 pt under the frame's top, where the
//     place past the rim would cross it.
//   - probe, xlsx: x63's pies with a 6 per cent sector at twelve o'clock,
//     its 10 pt name wrapped, in frames 7 columns by 12, 16 and 24 rows
//     and 5 and 10 columns by 16 (65.3 to 141.5 pt in radius): the box
//     stops 5.8 pt under the top in all five; at 14 pt, 6.6 pt.
const officeFrameInset = 5.8

// officeTiltedOutside returns the centre (x, y) of the box, w by h points,
// of a label l that Excel sets outside a three-dimensional pie, and the
// point (px, py) of the rim its leader starts from. The point is the rim's
// on the sector's middle, at the foot of the pie's side on its front half.
// The box stands past it along the direction the middle takes on the page,
// its corner or edge facing the pie officeOutsideGap away, counted with one
// line of the label.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/45544.xlsx's first pie (rotX 15, perspective
//     0, 94 pt in radius, labels of 12 pt Arial in two to five lines) moves
//     its labels by hand from where Excel sets them at best fit: less the
//     moves, the seven labels stand outside the pie, the five beside it
//     5.6 to 8.3 pt past the rim and level with its foot in front, within
//     2 pt of this place; the two below it within 6 pt.
//   - probe, xlsx: 45544's pie at rotX 30 in a placed plot 56 pt in
//     radius: Excel sets the seven labels outside; "Consulting 16%" stands
//     6.1 pt past the rim, level with the foot of the side.
func officeTiltedOutside(l pieLabel, w, h float64) (x, y, px, py float64) {
	c, s := detmath.Cos(l.mid), detmath.Sin(l.mid)
	px, py = l.cx+float64(l.r1*c), l.cy-float64(l.r1*s*l.tilt)
	if s < 0 {
		py += l.depth
	}
	dx, dy := c, float64(s*l.tilt)
	n := detmath.Hypot(dx, dy)
	if n == 0 {
		return px, py, px, py
	}
	dx, dy = dx/n, dy/n
	line := h
	if k := len(l.b.lines); k > 0 {
		line = h / float64(k)
	}
	g := officeOutsideGap(l.r1, line)
	return px + float64(dx*(float64(w/2)+g)), py - float64(dy*(float64(h/2)+g)), px, py
}

// pieSector paints a sector's outline ops with fill and border, its
// holes left empty.
func (rd *renderer) pieSector(ops []typeset.PathOp, fill *Paint, border *Stroke) {
	if fill != nil && !fill.None && fill.Shape != nil {
		rd.emit(shape.Fill(ops, opsBounds(ops), *fill.Shape)...)
	}
	if p := paintPath(ops, fill, border); p != nil {
		if p.Fill != nil {
			p.Fill.Rule = typeset.EvenOdd
		}
		rd.emit(p)
	}
}

// pieOutside reports a pie or doughnut group g with a label that takes
// room outside the pie (labelOutside).
func (rd *renderer) pieOutside(g *Group) bool {
	series := g.Series
	if g.Kind == Pie && len(series) > 1 {
		series = series[:1]
	}
	for _, s := range series {
		for j := range rd.data(s.Values).Len() {
			if rd.labelOutside(rd.labelsAt(g, s, j)) {
				return true
			}
		}
	}
	return false
}

// labelOutside reports a pie's label lb that takes room outside the pie:
// one placed outside its end, or at best fit in a presentation
// (powerPointBestFit).
// powerPointBestFitPie reports a flat pie of a presentation whose labels
// that may stand outside are all at best fit (powerPointBestFit), none
// asked outside its end.
func (rd *renderer) powerPointBestFitPie(g *Group) bool {
	if !rd.c.PowerPoint || !rd.officeLayout() || rd.pieView(g) != nil {
		return false
	}
	series := g.Series
	if g.Kind == Pie && len(series) > 1 {
		series = series[:1]
	}
	for _, s := range series {
		for j := range rd.data(s.Values).Len() {
			if lb := rd.labelsAt(g, s, j); lb.Any() && lb.Placement == LabelOutsideEnd {
				return false
			}
		}
	}
	return true
}

// officeLabelledShare is the diameter of a flat pie of a presentation
// whose labels stand at best fit, in the diameter of the unlabelled pie
// of its frame (officePie), centred where that one is, whatever the
// labels' size and which go outside. Excel and Word draw their labelled
// pies at the same share (officeLabelledPie).
//
// # Corpus evidence
//
//   - probe, pptx: twelve two-sector pies in frames 3.0 in square, labels
//     of name and percent in 18 and 10 pt Calibri at best fit, small
//     sectors of 1 to 8 per cent: PowerPoint draws every pie 166.8 pt
//     across, centred in the frame, where the unlabelled pie of the frame
//     is 194 pt; the 3 per cent sectors at four angles keep that size.
//   - probe, pptx: pies with 9 pt percent labels at best fit, in frames 3
//     by 2, 3 by 3 and 4 by 2.4 in, untitled, titled over a bottom legend
//     and beside a right legend, 64.1 to 178.1 pt high in PowerPoint: the
//     share gives 65.9 to 178.0 pt, within 3 per cent, where the room
//     labels outside their end would leave gave up to 9 per cent off.
//   - libreoffice/pptx: chart2/tdf122765.pptx's pie, its labels at best
//     fit, is 416.4 pt across in PowerPoint, centred 301.5 pt down the
//     slide; the share gives 412 pt and the same centre, where the room
//     outside labels leave gave 403.4 pt.
const officeLabelledShare = 0.86

func (rd *renderer) labelOutside(lb Labels) bool {
	return lb.Any() && (lb.Placement == LabelOutsideEnd || rd.powerPointBestFit(lb))
}

// powerPointBestFit reports a label lb of a pie in a presentation placed
// at best fit, which the file states or leaves to the default, and not
// moved by hand: PowerPoint sizes the pie as for labels outside its end,
// wherever the labels land. A label the file places takes no room.
//
// # Corpus evidence
//
//   - probe, pptx: pies of five sectors with percent labels in frames 3
//     by 2, 3 by 3 and 4 by 2.4 in, untitled and with a title and a bottom
//     legend: best-fit labels and the labels of a doughnut stating no
//     position leave the pie 108.4, 174.0, 134.6, 62.6, 128.3 and 88.9 pt
//     across, as outside-end labels do; centred labels leave it the 127.1
//     to 202.1 pt of an unlabelled pie.
//   - libreoffice/pptx: chart2/tdf125444.pptx's pie, whose best-fit labels
//     the file places by manual layouts, prints as large as an unlabelled
//     pie in its frame.
func (rd *renderer) powerPointBestFit(lb Labels) bool {
	return rd.c.PowerPoint && rd.office() && lb.Layout == nil && (lb.Placement == LabelBestFit || lb.Placement == LabelAuto)
}

// placePieLabel draws a sector's label: inside the sector, at the middle
// of its radius, when it fits or is asked there; else outside the edge
// with a leader line. A label the file places (officeLabelPlace) is
// placed from where Office sets it, outside when officeOutside says so.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/45544.xlsx's first pie moves its seven
//     best-fit labels by factor offsets of 0.03 to 0.19 of the chart from
//     Excel's places outside the pie: offset from the outside place they
//     print 6.5 pt from Excel's in all, offset from a place inside 441.9.
func (rd *renderer) placePieLabel(l pieLabel) {
	if rd.wordCamera(l) {
		rd.wordPieLabel(l)
		return
	}
	w, h := l.b.rotated()
	c, s := detmath.Cos(l.mid), detmath.Sin(l.mid)
	if l.tilt > 0 {
		s *= l.tilt
	}
	inside := l.lb.Placement != LabelOutsideEnd
	rm := (l.r0 + l.r1) / 2
	if l.r0 == 0 {
		rm = l.r1 * 0.6
		if l.lb.Placement == LabelCenter && rd.office() && !rd.c.PowerPoint && l.tilt == 0 {
			rm = l.r1 * officeCentreReach
		}
	}
	if l.lb.Placement == LabelInsideEnd {
		rm = l.r1 - float64(math.Max(w, h)/2) - labelSpacing
	}
	if inside && l.lb.Placement != LabelCenter && l.lb.Placement != LabelInsideEnd {
		// Best fit: inside when the label's half diagonal fits the ring.
		if detmath.Hypot(w, h)/2 > float64((l.r1-l.r0)/2)+float64(l.r0*0.4) {
			inside = false
		}
	}
	if inside && l.lb.Layout != nil && rd.officeOutside(l) {
		// A label the file moves from where Excel sets it outside.
		inside = false
	}
	if inside && rd.officeNearRim(l) {
		if l.tilt > 0 {
			rm = officeRimReach(l.r1, w, h/l.tilt, c, s/l.tilt)
		} else {
			rm = officeRimReach(l.r1, w, h, c, s)
		}
	}
	var lx, ly float64
	if inside {
		lx, ly = l.cx+float64(rm*c), l.cy-float64(rm*s)
	} else {
		gap := labelSpacing
		if rd.officeOutsideEnd(l) {
			gap = officeOutsideGap(l.r1, h)
		}
		d := l.r1 + gap
		ex, ey := l.cx+float64(d*c), l.cy-float64(d*s)
		lx, ly = ex+float64(c*w/2), ey-float64(s*h/2)
		if l.tilt > 0 && rd.officeNearRim(l) {
			lx, ly, _, _ = officeTiltedOutside(l, w, h)
		}
		if rd.officeFramed(l) {
			lx, ly = rd.officeInFrame(lx, ly, w, h)
		}
	}
	if lay := l.lb.Layout; lay != nil && rd.office() {
		lx, ly = rd.officeLabelPlace(lay, w, h, lx, ly)
		if l.lb.Leaders {
			rd.officeLeader(l.cx+float64(l.r1*c), l.cy-float64(l.r1*s), lx, ly, w)
		}
	}
	rd.labelFrame(l.b, l.lb, lx, ly)
}

// officeCentreReach is how far out Excel and Word centre a centred label
// of a flat pie, in its radius.
//
// # Corpus evidence
//
//   - probe, xlsx: a five-sector pie 105.2 pt in radius with centred
//     labels of name and percent: Excel centres them 0.492 to 0.508 of the
//     radius out, where LibreOffice's 0.6 is.
const officeCentreReach = 0.5

// officeOutsideEnd reports a label l of a flat pie in a workbook or a
// document that the file sets outside the end of its sector: Excel and
// Word set it officeOutsideGap past the rim. A presentation's keep
// LibreOffice's spacing.
func (rd *renderer) officeOutsideEnd(l pieLabel) bool {
	return rd.office() && !rd.c.PowerPoint && l.tilt == 0 && l.lb.Placement == LabelOutsideEnd
}

// officeOutsideGap returns how far past the rim of a pie of radius r
// Excel and Word set a label h points high outside the end of its sector,
// in points: the distance from the rim at which the label's box, its
// corner or edge facing the pie on the ray through the sector's middle,
// stands. It grows with the pie and a little with the label.
//
// # Corpus evidence
//
//   - probe, xlsx: five-sector pies 90.7 pt in radius, value labels of 7,
//     10, 14 and 20 pt outside the end: Excel's label centres give gaps of
//     7.7, 7.9, 8.3 and 8.8 pt on the mean of five, within 1.5 pt each by
//     the sector's angle; 10 pt labels on pies 52.5 and 179.6 pt in radius
//     6.2 and 12.0 pt. The rule gives 7.7, 7.9, 8.3, 8.8, 6.2 and 11.9.
//   - probe, docx: the same pies 83.5 pt in radius in Word, 7, 10, 14 and
//     20 pt: 7.4, 7.6, 8.0 and 8.4 pt; the rule 7.4, 7.6, 7.9 and 8.5.
//   - litho/xlsx: charts_pie_doughnut's 9 pt labels of a 49.6 pt pie print
//     their boxes 4.2 to 4.5 pt past the rim in Excel, 3.2 to 4.5 by the
//     rule, 0.2 to 1.5 by LibreOffice's spacing.
//   - litho/docx: charts-pie-doughnut's 9 pt labels of a 72.1 pt pie print
//     their boxes 5.4 to 6.7 pt past the rim in Word, 3.4 to 6.3 by the
//     rule, -0.7 to 2.1 by LibreOffice's spacing.
func officeOutsideGap(r, h float64) float64 {
	return officeOutsideBase + float64(officeOutsideRadius*r) + float64(officeOutsideHeight*h)
}

// officeOutsideBase, officeOutsideRadius and officeOutsideHeight are the
// terms of officeOutsideGap: points, points a point of radius, points a
// point of label height.
const (
	officeOutsideBase   = 3.0
	officeOutsideRadius = 0.045
	officeOutsideHeight = 0.07
)

// officeNearRim reports a label l that Excel and Word set inside a pie's
// sector near its rim (officeRimReach): one at best fit or the kind's
// default, of a sector short of the whole pie, flat, or three-dimensional
// in a workbook and drawn without perspective (perspective 0, or
// right-angled axes), where Excel takes the reach in the pie's plane. The
// prints measured carry perspective 0 with rAngAx 0 or absent; none
// carries right-angled axes, which litho draws without perspective too. A
// pie drawn with perspective keeps 0.6 of the radius: on the prints at
// perspective 30 the rule in the plane puts some labels on the wrong side
// of the rim, those of the pie's back half most, as perspective shrinks
// it. A doughnut's labels stay in the middle of their ring, a
// presentation's and a document's three-dimensional pie's at
// LibreOffice's distance.
//
// # Corpus evidence
//
//   - litho/xlsx: chart_sheet's labels of 10 pt percent stand 0.92 of the
//     radius out in Excel, real_dashboard's of name and percent 0.77 to
//     0.81, charts_pie_doughnut's 0.65 to 0.75: their boxes 0 to 6 pt
//     inside the rim, against 0.6 of the radius for all.
//   - litho/docx: charts-pie-doughnut's best-fit labels stand 0.68 to
//     0.78 of the radius out in Word, 1 to 3 pt from where officeRimReach
//     puts them.
//   - openxmlsdk/xlsx: ProductCompetitiveAnalysis_TP10186503.xltx's pie,
//     its plot area placed, sets its four inside labels 0.84 to 0.88 of
//     the radius out; officeRimReach 0.85 to 0.90.
//   - probe, xlsx: 45544's seven labels of name and percent in four
//     frames, at 0.57 to 0.86 of radii of 65 to 124 pt, a 57 per cent
//     sector's at 0.78: within 4 pt of officeRimReach but for two that
//     Excel slides 8 to 10 degrees off their sector's middle.
//   - poi/xlsx: spreadsheet/45544.xlsx's first pie (rotX 15, perspective
//     0) and x28's at rotX 30, perspective 0: Excel sets their labels by
//     the rules in the plane (officeOutside, officeTiltedOutside).
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content_TP10209823's
//     pie (rotX 30, perspective 30): in the plane its front 17 per cent
//     label goes outside and its back 25 per cent one stays inside, where
//     Excel does the reverse; its labels stand 473 pt from Excel's in all,
//     against 411 at 0.6 of the radius.
//   - probe, xlsx: x43's five-sector pies at perspective 30 gain in the
//     plane in all (581 to 325 pt) but lose on their back half ("Poor
//     23%" at rotX 30, 19.1 to 26.7 pt).
func (rd *renderer) officeNearRim(l pieLabel) bool {
	pl := l.lb.Placement
	return rd.office() && !rd.c.PowerPoint && l.r0 == 0 && (l.tilt == 0 || (l.plane && !rd.c.Word)) && l.half < math.Pi && (pl == LabelAuto || pl == LabelBestFit)
}

// officeRimReach returns how far from a pie's centre Office sets a label
// of w by h inside the pie of radius r, along the direction (c, s): as
// far out as its box stays officeRimInset inside the rim, and at the
// centre when the box is wider than that.
func officeRimReach(r, w, h, c, s float64) float64 {
	// The farthest corner of the box centred at d along (c, s) stands
	// (d|c| + w/2, d|s| + h/2) from the centre: d solves
	// d² + bd + k = 0 for that corner on the circle of r less the inset.
	in := r - officeRimInset
	b := float64(math.Abs(c)*w) + float64(math.Abs(s)*h)
	k := float64((float64(w*w)+float64(h*h))/4) - float64(in*in)
	disc := float64(b*b) - float64(4*k)
	if disc <= 0 {
		return 0
	}
	return math.Max(0, (math.Sqrt(disc)-b)/2)
}

// officeRimInset is how far inside a pie's rim Office keeps the box of a
// best-fit label it sets inside its sector (officeRimReach), in points.
const officeRimInset = 2.0

// officeLabelPlace returns the centre of a data label of w by h points
// that the file moves by lay from its automatic centre (ax, ay): an edge
// sets the label's box, its text inset by officeLabelInsetX and
// officeLabelInsetY, at a fraction of the chart; a factor moves the
// centre by a fraction of the chart's size (ECMA-376 Part 1, 21.2.2.95).
func (rd *renderer) officeLabelPlace(lay *LabelLayout, w, h, ax, ay float64) (float64, float64) {
	pg := rd.page
	x := ax + float64(lay.X*pg.Width)
	if lay.EdgeX {
		x = pg.X + float64(lay.X*pg.Width) + officeLabelInsetX + float64(w/2)
	}
	y := ay + float64(lay.Y*pg.Height)
	if lay.EdgeY {
		y = pg.Y + float64(lay.Y*pg.Height) + officeLabelInsetY + float64(h/2)
	}
	return x, y
}

// officeLeader draws the leader line from (px, py) on a pie sector's
// edge to the data label of width w centred at (lx, ly): straight to a
// short level stub that ends officeLeaderGap from the label's text on the
// side facing the point, at the text's middle height. A point under the
// label draws none.
func (rd *renderer) officeLeader(px, py, lx, ly, w float64) {
	side := -1.0
	if px > lx {
		side = 1
	}
	end := lx + float64(side*(float64(w/2)+officeLeaderGap))
	stub := end + float64(side*officeLeaderStub)
	if (px-end)*side <= officeLeaderStub {
		return
	}
	ops := polyline([]typeset.Point{{X: px, Y: py}, {X: stub, Y: ly}, {X: end, Y: ly}}, false)
	rd.emit(&typeset.Path{Ops: ops, Stroke: (&Stroke{Color: typeset.Black, Width: officeLeaderWidth}).compose()})
}

// wordCamera reports a label l of a three-dimensional pie in a document
// that Word sets on its camera's drawing (wordPieLabel): one the file does
// not place.
func (rd *renderer) wordCamera(l pieLabel) bool {
	return rd.office() && rd.c.Word && l.cam != nil && l.r0 == 0 && l.lb.Layout == nil
}

// wordPieLabel draws label l of a three-dimensional pie in a document as
// Word sets it on the pie its camera draws: a centred label officeCentreReach
// of the radius out in the pie's plane; a label at the inside end where its
// box, taken in the plane at the face's tilt, reaches the rim along the
// sector's middle; one outside the end officeOutsideGap past the rim along
// the middle's direction on the page (wordOutside); a best-fit label inside
// where its box fits the sector's top face (wordFit), else with its corner
// on the rim (wordBeside).
//
// # Corpus evidence
//
//   - probe, docx: d65-docx-pie-labels' five-sector pies, labels of name and
//     percent: centred labels print 0.49 to 0.50 of the middle's length out
//     on the page at perspective 0 and 30, where LibreOffice's 0.6 is; at
//     the inside end their boxes reach the rim along the middle within 0.5
//     pt in the plane; outside the end within 0.6 to 2.7 pt of wordOutside's
//     place on the right and 3.4 to 5.0 on the left (Strong 8 per cent's box
//     stopped by the frame).
func (rd *renderer) wordPieLabel(l pieLabel) {
	w, h := l.b.rotated()
	t := l.cam
	c, s := detmath.Cos(l.mid), detmath.Sin(l.mid)
	u, v, top := float64(l.ex*c), float64(l.ex*s), t.slab/2
	var x, y float64
	switch l.lb.Placement {
	case LabelCenter:
		p := t.point(u+float64(officeCentreReach*c), v+float64(officeCentreReach*s), top)
		x, y = p.X, p.Y
	case LabelInsideEnd:
		// The box in the plane: its height over the face's tilt, in radii.
		d := 1 - (float64(math.Abs(c)*w/2)+float64(math.Abs(s)*h/2/t.tilt))/t.r
		p := t.point(u+float64(d*c), v+float64(d*s), top)
		x, y = p.X, p.Y
	case LabelOutsideEnd:
		x, y = rd.wordOutside(l, w, h)
	case LabelAuto, LabelBestFit, LabelInsideBase, LabelAbove, LabelBelow, LabelLeft, LabelRight:
		var ok bool
		if x, y, ok = wordFit(l, w, h); !ok {
			x, y = rd.wordBeside(l, w, h)
		}
	}
	rd.labelFrame(l.b, l.lb, x, y)
}

// wordRim returns the page point of the rim of l's sector on its middle,
// at its top on the pie's back half and at the foot of its side on the
// front, and the unit direction the middle takes there on the page.
func wordRim(l pieLabel) (p typeset.Point, dx, dy float64) {
	t := l.cam
	c, s := detmath.Cos(l.mid), detmath.Sin(l.mid)
	u, v, top := float64(l.ex*c), float64(l.ex*s), t.slab/2
	o, rim := t.point(u, v, top), t.point(u+c, v+s, top)
	dx, dy = rim.X-o.X, rim.Y-o.Y
	n := detmath.Hypot(dx, dy)
	if n > 0 {
		dx, dy = dx/n, dy/n
	}
	if s < 0 {
		rim = t.point(u+c, v+s, -top)
	}
	return rim, dx, dy
}

// wordOutside returns the centre of the box, w by h points, of a label l
// that Word sets outside the end of its sector: past the rim (wordRim)
// along the middle's direction on the page, its corner or edge facing the
// pie officeOutsideGap away, counted with one line of the label, and kept
// wordFrameInset inside the chart's frame.
func (rd *renderer) wordOutside(l pieLabel, w, h float64) (float64, float64) {
	p, dx, dy := wordRim(l)
	line := h
	if k := len(l.b.lines); k > 0 {
		line = h / float64(k)
	}
	g := officeOutsideGap(l.cam.r, line)
	return rd.wordInFrame(p.X+float64(dx*(float64(w/2)+g)), p.Y+float64(dy*(float64(h/2)+g)), w, h)
}

// wordBeside returns the centre of the box, w by h points, of a best-fit
// label l that Word sets outside its sector: its corner facing the pie on
// the rim (wordRim), on the side the middle faces, kept wordFrameInset
// inside the chart's frame.
//
// # Corpus evidence
//
//   - probe, docx: d65-docx-pie-labels' best-fit labels outside, leader
//     lines off: the box's corner facing the pie within 0.7 to 2.7 pt of
//     the rim's point on the sector's middle, at its top on the back half
//     and at the foot of the side in front.
func (rd *renderer) wordBeside(l pieLabel, w, h float64) (float64, float64) {
	p, dx, dy := wordRim(l)
	x, y := p.X+float64(math.Copysign(w/2, dx)), p.Y+float64(math.Copysign(h/2, dy))
	return rd.wordInFrame(x, y, w, h)
}

// wordInFrame returns the centre (x, y) of a box w by h points moved the
// least that keeps it wordFrameInset inside each edge of the chart's frame.
func (rd *renderer) wordInFrame(x, y, w, h float64) (float64, float64) {
	pg := rd.page
	fit := func(v, half, lo, size float64) float64 {
		a, b := lo+wordFrameInset+half, lo+size-wordFrameInset-half
		if a > b {
			return lo + float64(size/2)
		}
		return math.Max(a, math.Min(v, b))
	}
	return fit(x, w/2, pg.X, pg.Width), fit(y, h/2, pg.Y, pg.Height)
}

// wordFrameInset is how far inside the chart's frame Word keeps the box
// of a pie label it sets outside, in points.
//
// # Corpus evidence
//
//   - probe, docx: d65-docx-pie-labels' "Strong 8%" outside the left of
//     pies 121 pt across, at the end and at best fit: its box stops 3.3 and
//     3.9 pt inside the frame's left edge, where the rule's place lies past
//     it.
const wordFrameInset = 3.5

// wordFit returns the centre of the box, w by h points, of a best-fit
// label l that Word keeps inside its sector's top face on the page, and
// whether it does: the box goes where it reaches officeRimInset inside the
// face along the sector's middle when it stands there wordFitMargin inside
// the sector, else where it stands deepest inside the sector, if that is
// wordFitMargin; otherwise it goes outside.
//
// # Corpus evidence
//
//   - probe, docx: d65-docx-pie-labels' five-sector pies 121 and 182 pt
//     across, best fit: the labels Word keeps inside stand 1.1 to 10.4 pt
//     inside their sector's top face where they fit deepest, those it sets
//     outside 0.3 pt inside or past it; the 39 per cent sector's label goes
//     inside at perspective 30, outside at 0, the 23 per cent one the
//     reverse, as perspective swells the pie's front. On the large pies the
//     labels stand at the rim's reach (2.2 to 3.4 pt from it), on the small
//     ones where they fit deepest (1.9 and 2.3 pt).
func wordFit(l pieLabel, w, h float64) (float64, float64, bool) {
	t := l.cam
	c, s := detmath.Cos(l.mid), detmath.Sin(l.mid)
	u, v, top := float64(l.ex*c), float64(l.ex*s), t.slab/2
	lo, hi := l.mid-l.half, l.mid+l.half
	n := numeric.ClampInt(math.Ceil((hi-lo)/(2*math.Pi/pieRingSteps)), 1, pieRingSteps)
	sector := make([]typeset.Point, 0, n+2)
	for i := range n + 1 {
		sn, cs := detmath.Sincos(lo + float64((hi-lo)*float64(i)/float64(n)))
		sector = append(sector, t.point(u+cs, v+sn, top))
	}
	sector = append(sector, t.point(u, v, top))
	margin := func(x, y float64) float64 {
		m := math.Inf(1)
		for _, k := range [4][2]float64{{-1, -1}, {-1, 1}, {1, -1}, {1, 1}} {
			m = math.Min(m, polygonDepth(sector, x+float64(k[0]*w/2), y+float64(k[1]*h/2)))
		}
		return m
	}
	// Along the middle, from the rim in, the first place whose box stands
	// officeRimInset inside the rim.
	for i := wordFitSteps; i >= 0; i-- {
		f := float64(i) / wordFitSteps
		p := t.point(u+float64(f*c), v+float64(f*s), top)
		if m, rim := margin(p.X, p.Y), wordRimDepth(t, u, v, top, p.X, p.Y, w, h); rim >= officeRimInset {
			if m >= wordFitMargin {
				return p.X, p.Y, true
			}
			break
		}
	}
	// Where the box stands deepest: a grid over the sector, then finer.
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, q := range sector {
		x0, y0, x1, y1 = math.Min(x0, q.X), math.Min(y0, q.Y), math.Max(x1, q.X), math.Max(y1, q.Y)
	}
	bx, by, best := 0.0, 0.0, math.Inf(-1)
	for y := y0; y <= y1; y += wordFitGrid {
		for x := x0; x <= x1; x += wordFitGrid {
			if m := margin(x, y); m > best {
				bx, by, best = x, y, m
			}
		}
	}
	for step := wordFitGrid / 2; step >= wordFitGrid/8; step /= 2 {
		cx, cy := bx, by
		for _, d := range [8][2]float64{{-1, -1}, {-1, 0}, {-1, 1}, {0, -1}, {0, 1}, {1, -1}, {1, 0}, {1, 1}} {
			x, y := cx+float64(d[0]*step), cy+float64(d[1]*step)
			if m := margin(x, y); m > best {
				bx, by, best = x, y, m
			}
		}
	}
	return bx, by, best >= wordFitMargin
}

// wordRimDepth returns how far inside the rim of the top face, about the
// point (u, v), the box w by h points centred at (x, y) stands, in points
// on the page: the least of its corners', each measured along the face's
// radius through it.
func wordRimDepth(t *pie3D, u, v, top, x, y, w, h float64) float64 {
	o := t.point(u, v, top)
	m := math.Inf(1)
	for _, k := range [4][2]float64{{-1, -1}, {-1, 1}, {1, -1}, {1, 1}} {
		px, py := x+float64(k[0]*w/2), y+float64(k[1]*h/2)
		// The rim's point the corner's direction from the middle meets,
		// sought on the rim by its angle in the plane.
		a := detmath.Atan2(-(py-o.Y)/t.tilt, px-o.X)
		sn, cs := detmath.Sincos(a)
		r := t.point(u+cs, v+sn, top)
		m = math.Min(m, detmath.Hypot(r.X-o.X, r.Y-o.Y)-detmath.Hypot(px-o.X, py-o.Y))
	}
	return m
}

// wordFitMargin is how far inside its sector's top face a best-fit label's
// box must stand for Word to keep it inside (wordFit), in points.
// wordFitSteps is how many places along the sector's middle wordFit tries,
// wordFitGrid the step of its grid, in points.
const (
	wordFitMargin = 0.7
	wordFitSteps  = 100
	wordFitGrid   = 1.0
)

// polygonDepth returns how far inside the closed polygon ps the point (x,
// y) stands, in points: its distance from the nearest edge, negative
// outside.
func polygonDepth(ps []typeset.Point, x, y float64) float64 {
	in := false
	d := math.Inf(1)
	for i := range ps {
		a, b := ps[i], ps[(i+len(ps)-1)%len(ps)]
		if (a.Y > y) != (b.Y > y) && x < a.X+float64((y-a.Y)*(b.X-a.X))/(b.Y-a.Y) {
			in = !in
		}
		dx, dy := b.X-a.X, b.Y-a.Y
		k := 0.0
		if l := float64(dx*dx) + float64(dy*dy); l > 0 {
			k = math.Max(0, math.Min(1, (float64((x-a.X)*dx)+float64((y-a.Y)*dy))/l))
		}
		d = math.Min(d, detmath.Hypot(x-a.X-float64(k*dx), y-a.Y-float64(k*dy)))
	}
	if !in {
		return -d
	}
	return d
}

// radar draws a radar group into avail: a spoke per category clockwise
// from twelve o'clock, the value gridlines as polygons, each series a
// closed line or filled polygon.
func (rd *renderer) radar(avail typeset.Rect) {
	g := rd.c.Groups[0]
	x := &dim{ax: rd.c.axisAt(g.XAxis), category: true}
	y := &dim{ax: rd.c.axisAt(g.YAxis), zero: true, border: true}
	for _, s := range g.Series {
		cats := rd.data(s.Categories)
		x.n = max(x.n, rd.data(s.Values).Len(), cats.Len())
		if x.names == nil {
			for i := range cats.Len() {
				x.names = append(x.names, cats.label(i, rd.c.Locale))
			}
		}
	}
	x.n = min(x.n, MaxPoints)
	for len(x.names) < x.n {
		x.names = append(x.names, formatGeneral(float64(len(x.names)+1)))
	}
	if x.n < 1 {
		return
	}
	lo, hi, _ := rd.valueRange(g)
	if math.IsInf(lo, 0) {
		lo, hi = 0, 0
	}
	opt := scaleOptions{zero: true, border: !rd.office(), maxCount: maxAutoTicks}
	y.sc = autoScale(y.ax, lo, hi, opt)
	st := x.style()
	if rd.office() {
		rd.faceLines = true
		defer func() { rd.faceLines = false }()
	}
	maxW, maxH := 0.0, 0.0
	var names []*block
	for _, n := range x.names {
		b := rd.measure(n, st, avail.Width*0.3)
		names = append(names, b)
		if b != nil && x.labelled() {
			w, h := b.rotated()
			maxW, maxH = math.Max(maxW, w), math.Max(maxH, h)
		}
	}
	cx, cy := avail.X+float64(avail.Width/2), avail.Y+float64(avail.Height/2)
	r := math.Min(float64(avail.Width/2)-maxW-labelSpacing, float64(avail.Height/2)-maxH-labelSpacing)
	if !above(r, 1) {
		return
	}
	if rd.office() && y.labelled() {
		if h := rd.officeRadarLabel(y); numeric.Positive(h) {
			opt.maxCount = officeRadarIntervals(r, h)
			y.sc = autoScale(y.ax, lo, hi, opt)
		}
	}
	angle := func(i int) float64 { return math.Pi/2 - 2*math.Pi*float64(i)/float64(x.n) }
	at := func(i int, v float64) typeset.Point {
		f := math.Max(0, math.Min(1, y.sc.frac(v)))
		a := angle(i)
		return typeset.Point{X: cx + float64(r*f*detmath.Cos(a)), Y: cy - float64(r*f*detmath.Sin(a))}
	}
	if y.ax != nil && y.ax.MajorGrid != nil {
		for _, v := range y.sc.ticks() {
			var pts []typeset.Point
			for i := range x.n {
				pts = append(pts, at(i, v))
			}
			if p := paintPath(polygon(pts...), nil, y.ax.MajorGrid); p != nil {
				rd.emit(p)
			}
		}
	}
	var spoke *Stroke
	if x.ax != nil {
		spoke = x.ax.MajorGrid
		if spoke == nil {
			spoke = x.ax.Line
		}
	}
	for i := range x.n {
		p := at(i, y.sc.max)
		rd.add(line(cx, cy, p.X, p.Y, spoke))
	}
	sv := rd.stack(g)
	for i, s := range g.Series {
		var pts []typeset.Point
		var idx []int
		for j := 0; j < sv.n && j < x.n; j++ {
			v := sv.hi[i][j]
			if math.IsNaN(v) {
				continue
			}
			pts = append(pts, at(j, v))
			idx = append(idx, j)
		}
		if len(pts) == 0 {
			continue
		}
		if g.Filled {
			rd.paint(polygon(pts...), rd.fillOf(g, s, -1), rd.borderOf(g, s, -1))
		} else if st := rd.borderOf(g, s, -1).compose(); st != nil {
			ops := polygon(pts...)
			rd.emit(&typeset.Path{Ops: ops, Stroke: st})
			for k, p := range pts {
				rd.marker(rd.markerOf(g, s, idx[k]), p.X, p.Y)
			}
		}
	}
	if x.labelled() {
		for i, b := range names {
			if b == nil {
				continue
			}
			w, h := b.rotated()
			a := angle(i)
			if rd.office() {
				lx, ly := officeRadarName(a, cx, cy, r, w, h+float64(2*officeRadarNamePad*b.style.Size))
				rd.emit(b.draw(lx, ly, alignCenter)...)
				continue
			}
			d := r + labelSpacing
			lx := cx + float64(d*detmath.Cos(a)) + float64(detmath.Cos(a)*w/2)
			ly := cy - float64(d*detmath.Sin(a)) - float64(detmath.Sin(a)*h/2)
			rd.emit(b.draw(lx, ly, alignCenter)...)
		}
	}
	if y.labelled() {
		for _, v := range y.sc.ticks() {
			b := rd.measure(formatLabel(y.format, v, rd.c.Locale), y.style(), 0)
			if b == nil {
				continue
			}
			w, _ := b.rotated()
			p := at(0, v)
			gap := labelSpacing
			if rd.office() {
				gap = float64(officeRadarValueGap * b.style.Size)
			}
			rd.emit(b.draw(p.X-gap-float64(w/2), p.Y, alignRight)...)
		}
	}
}

// officeRadarNameReach is how far from a radar's centre Office anchors
// the label of a category, in radii.
const officeRadarNameReach = 1.04

// officeRadarNamePad is the room Office keeps above and below the line of
// a radar's category label, in ems: half the line gap of Calibri, which
// Carlito, its stand-in, records as none.
const officeRadarNamePad = 0.11

// officeRadarName returns the centre of the box, w by h points (the label's
// lines in Office's line height, faceLineHeight, and officeRadarNamePad
// above and below), of the label of the category whose spoke
// leaves (cx, cy) at the angle a, counter-clockwise from three o'clock, in
// a radar of radius r under [OfficeRules]. The label is anchored at the
// point officeRadarNameReach radii out along the spoke: a label of a
// spoke straight up or down is centred across it, its box's bottom or top
// on the point; any other stands beside the point, centred on it up the
// page, its box's near side on it.
//
// # Corpus evidence
//
//   - probe, xlsx: x30's radars, Excel, five categories, radii 24.9 to
//     163.4 pt at 8, 10 and 14 pt: the labels of the four slanted spokes
//     start or end within 0.1 pt of 1.04 radii out and centre on its
//     height within 0.4 pt; the top label's baseline stands 0.377 to
//     0.380 em over that point, Carlito's descent and officeRadarNamePad
//     giving 0.379.
//   - litho/pptx: chart-radar.pptx, PowerPoint, six categories, radius
//     66.95 pt at 12 pt: "Power" starts 0.15 pt left of the point and
//     centres 0.6 pt above it; "Comfort" at the bottom sets its baseline
//     1.05 em under it, where officeRadarNamePad and Carlito's ascent give
//     1.06.
func officeRadarName(a, cx, cy, r, w, h float64) (float64, float64) {
	d := float64(officeRadarNameReach * r)
	c, s := detmath.Cos(a), detmath.Sin(a)
	px, py := cx+float64(d*c), cy-float64(d*s)
	if math.Abs(c) < 1e-9 {
		return px, py - math.Copysign(h/2, s)
	}
	return px + math.Copysign(w/2, c), py
}

// officeRadarValueGap is the distance, in ems of the label's size, from
// the end of a radar's value label to the spoke it labels under
// [OfficeRules].
//
// # Corpus evidence
//
//   - probe, xlsx: x30's radars, Excel: the value labels end 10.14 pt
//     left of the spoke at 10 pt, 8.09 at 8 pt and 14.19 at 14 pt, in
//     frames 116 to 436 pt high; litho ended them 2.84 pt from it.
//   - litho/pptx: chart-radar.pptx, PowerPoint: 12.05 pt at 12 pt;
//     poi/pptx: radar-chart.pptx, 18.1 to 18.3 pt at 18 pt.
//   - litho/docx: charts-scatter-bubble-radar.docx, Word: 9.0 pt at 9 pt.
const officeRadarValueGap = 1.01

// holeSize returns a doughnut's hole as a percentage of its diameter, 50
// by default.
func holeSize(g *Group) float64 {
	if g.HoleSize > 0 {
		return g.HoleSize
	}
	return 50
}

// turnAngle returns the angle a degrees as a pie turns by it: a itself
// within a turn either way, reduced by whole turns past one, and 0 for a
// non-finite one. ECMA-376 Part 1, 21.2.2.68 firstSliceAng holds 0 to 360
// degrees and ODF 1.3, 19.12 chart:angle-offset any angle. Reducing keeps
// the sector angles far below 2^53 radians, past which the rim's loop over
// turns cannot step.
func turnAngle(a float64) float64 {
	switch {
	case math.IsNaN(a) || math.IsInf(a, 0):
		return 0
	case math.Abs(a) > 360:
		return math.Mod(a, 360)
	}
	return a
}

// officeShares returns the shares of the first n points of vals, whose
// magnitudes sum to total, as Office writes them in whole percents: each
// point's percentage, its magnitude times 100 over the total, rounded
// down, the points of the largest remainders, first in order among equal
// ones, given a percent more until the whole is 100 (the largest
// remainder method). A point that is no number keeps NaN.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/BusinessPerformancetest21_with_content_TP10209823.xltx
//     labels its pie of 3, 2, 5, 0 and 2 "25%", "17%", "41%", "0%" and
//     "17%" in Excel, where each rounded alone sums to 101.
//   - litho/pptx: deck-quarterly-report labels its doughnut of 7, 4.5
//     and 2.3 "51%", "32%" and "17%" in PowerPoint.
//   - libreoffice/pptx: chart2/percentage-number-formats.pptx labels its
//     pie of 8.2, 3.2, 1.4 and 1.2 "58%" in a label of General format,
//     its other labels of 0.00% format "22.86%" and "8.57%" unadjusted.
//   - poi/xlsx: spreadsheet/45544.xlsx labels its 3-D pie in 0.0% with
//     the shares each rounded alone, 99.9 in all.
func officeShares(vals Data, n int, total float64) []float64 {
	out := make([]float64, n)
	rem := make([]float64, n)
	left := 100.0
	for j := range n {
		v, ok := vals.number(j)
		if !ok {
			out[j], rem[j] = math.NaN(), -1
			continue
		}
		p := math.Abs(v) * 100 / total
		out[j] = math.Floor(p)
		rem[j] = p - out[j]
		left -= out[j]
	}
	order := make([]int, n)
	for j := range order {
		order[j] = j
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(rem[b], rem[a]) })
	for _, j := range order {
		if left < 0.5 || rem[j] <= 0 {
			break
		}
		out[j]++
		left--
	}
	for j := range out {
		out[j] /= 100
	}
	return out
}

// wholePercent reports a number format that writes a percentage without
// decimals: one with no digit placeholder after a decimal point.
func wholePercent(code string) bool {
	for i := 0; i+1 < len(code); i++ {
		if code[i] == '.' && strings.IndexByte("0#?", code[i+1]) >= 0 {
			return false
		}
	}
	return true
}

// officeRadarLabel returns the height Office counts a value label of y, a
// radar's value axis, as: its line rounded to a whole pixel at 96 pixels
// an inch (officeLabelLine), or PowerPoint's height for its size
// (powerPointLabelHeight); 0 when the label draws nothing.
func (rd *renderer) officeRadarLabel(y *dim) float64 {
	b := rd.measure(formatLabel(y.format, y.sc.max, rd.c.Locale), y.style(), 0)
	if b == nil || len(b.lines) == 0 {
		return 0
	}
	if rd.c.PowerPoint {
		return powerPointLabelHeight(float64(b.style.Size))
	}
	return officeLabelLine(faceLineHeight(b.lines[0], b.style.Size))
}

// officeRadarIntervals returns the most major intervals Office's automatic
// scale gives the value axis of a radar of radius r points whose labels it
// counts h points high (officeRadarLabel): n intervals when the radius
// holds n less half a label, at least one and at most maxAutoTicks. Office
// adds no interval for a value at the end of the axis (scaleOptions.border).
//
// # Corpus evidence
//
//   - probe, xlsx: a radar over values to 9.5 in 10 pt Calibri, frames 7
//     columns wide and 8 to 30 rows high, radii 24.9 to 163.5 pt: Excel
//     labels 0 to 10 by 5 at radii 24.9 and 39.4 pt, by 2 from 54.0 to
//     112.0 pt and by 1 at 141.0 and 163.5 pt, a label counted 12 pt high;
//     at 8 pt by 2 on 72.8 pt, at 14 pt by 5 on 59.9 pt. Values 1 to 5 run
//     from 0 to 6 by 2 on 39.4 pt and from 0 to 5 by 1 on 112.0 pt, the 5
//     at the end of the axis.
//   - litho/docx: charts-scatter-bubble-radar's radars, Word: 0 to 10 by 2
//     on 71 pt in 9 pt labels.
//   - poi/pptx: radar-chart.pptx, PowerPoint: 0 to 10 by 2 on 109 pt in
//     18 pt labels; litho/pptx: chart-radar.pptx, 0 to 5 by 1 on 67 pt in
//     12 pt labels.
func officeRadarIntervals(r, h float64) int {
	return officeClampIntervals(math.Floor(r/h + 0.5))
}
