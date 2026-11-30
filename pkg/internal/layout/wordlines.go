package layout

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// This file draws a word processor's border of several lines or of 3-D
// shades (css.Border.Lines): bands across the border's width, in the
// order css.BorderLines.Bands gives from the top or the left of the page,
// whichever side of the box they lie on, or from the box's outer edge
// for Writer's kinds.

// hlsLevels is the scale of the hue, lightness and saturation Word works
// its 3-D shades in, as Windows' colour dialog does: 0 to 240.
const hlsLevels = 240.0

// shadeKnot is a lightness at which the shades of a 3-D border were
// measured, and the lightness of its light, middle and dark bands, on the
// [hlsLevels] scale. Between two knots the shades run straight.
type shadeKnot struct {
	l, light, mid, dark float64
}

// wordShadeKnots are the shades Word prints a threeDEmboss or
// threeDEngrave border of a colour in, by the colour's lightness; the hue
// and the saturation are the colour's. Under a lightness of 120 the bands
// are 40 lighter, 30 and 40 darker; from 120 the light band is the colour,
// the others 70 and 80 darker; black and the darkest greys, and white,
// take bands of their own. A step separates 119 from 120. Word also
// makes some middle bands less saturated (FF8080's is D51616), which the
// knots leave out.
//
// # Corpus evidence
//
//   - probe, docx: threeDEmboss and threeDEngrave borders of sz 24 print
//     light, middle and dark bands of auto and 000000 in C0C0C0, 606060
//     and 000000; 202020 in 747474, 2A2A2A and 1F1F1F; 404040 in 6A6A6A,
//     202020 and 151515; 800000 in D50000, 400000 and 2B0000; 808080 in
//     7F7F7F, 353535 and 2A2A2A; FF0000 in FF0000, 6B0000 and 550000;
//     FFC000 in FFBF00, 6B5000 and 554000; FF8080 in FF8080, D51616 and
//     D50000; C0C0C0 in C0C0C0, 757575 and 6B6B6B; E0E0E0 in E0E0E0,
//     959595 and 8B8B8B; FFFFFF in FFFFFF, A0A0A0 and 808080; 00B050 in
//     06FF76, 007133 and 005B29; 0070C0 in 159CFF, 004A80 and 003E6A.
var wordShadeKnots = [...]shadeKnot{
	{0, 180, 90, 0},
	{30, 109, 40, 29},
	{60, 100, 30, 20},
	{119.99, 159.99, 89.99, 79.99},
	{120, 120, 50, 40},
	{211, 211, 141, 131},
	{240, 240, 150, 120},
}

// wordShades returns the colours of the three bands of a 3-D border of
// colour c, light, middle and dark ([wordShadeKnots]).
func wordShades(c typeset.Color) [3]typeset.Color {
	h, l, s := toHLS(c)
	l = float64(l * hlsLevels)
	k := wordShadeKnots[len(wordShadeKnots)-1]
	light, mid, dark := k.light, k.mid, k.dark
	for i := 1; i < len(wordShadeKnots); i++ {
		a, z := wordShadeKnots[i-1], wordShadeKnots[i]
		if l > z.l {
			continue
		}
		f := (l - a.l) / (z.l - a.l)
		at := func(x, y float64) float64 { return x + float64((y-x)*f) }
		light, mid, dark = at(a.light, z.light), at(a.mid, z.mid), at(a.dark, z.dark)
		break
	}
	out := [3]typeset.Color{}
	for i, v := range [3]float64{light, mid, dark} {
		out[i] = fromHLS(h, min(max(v/hlsLevels, 0), 1), s, c.A)
	}
	return out
}

// toHLS returns the hue, in turns, the lightness and the saturation of c,
// each from 0 to 1.
func toHLS(c typeset.Color) (h, l, s float64) {
	hi, lo := max(c.R, c.G, c.B), min(c.R, c.G, c.B)
	l = (hi + lo) / 2
	d := hi - lo
	if d <= 0 {
		return 0, l, 0
	}
	if l <= 0.5 {
		s = d / (hi + lo)
	} else {
		s = d / (2 - hi - lo)
	}
	switch hi {
	case c.R:
		h = (c.G - c.B) / d
	case c.G:
		h = 2 + (c.B-c.R)/d
	default:
		h = 4 + (c.R-c.G)/d
	}
	h /= 6
	if h < 0 {
		h++
	}
	return h, l, s
}

// fromHLS returns the colour of hue h, in turns, lightness l and
// saturation s, of alpha a.
func fromHLS(h, l, s, a float64) typeset.Color {
	if s <= 0 {
		return typeset.Color{R: l, G: l, B: l, A: a}
	}
	q := float64(l * (1 + s))
	if l > 0.5 {
		q = l + s - float64(l*s)
	}
	p := 2*l - q
	channel := func(t float64) float64 {
		t -= math.Floor(t)
		switch {
		case t < 1.0/6:
			return p + float64((q-p)*6*t)
		case t < 0.5:
			return q
		case t < 2.0/3:
			return p + float64((q-p)*(2.0/3-t)*6)
		}
		return p
	}
	return typeset.Color{R: channel(h + 1.0/3), G: channel(h), B: channel(h - 1.0/3), A: a}
}

// writerShades returns the dark, middle and light shades Writer draws a
// groove or a ridge of colour c in, and the dark shade of an inset or an
// outset: the hue and the saturation are c's; under a lightness of one
// half the bands are 0, 42 and 83 levels of 255 lighter than c, from one
// half 85 and 42 darker and 3 lighter; an inset's or an outset's dark
// band is half as light.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, groove and ridge
//     borders of 000000 print bands of 000000, 2A2A2A and 535353; 808080
//     of 2B2B2B, 565656 and 838383; FF0000 of 550000, AB0000 and FF0606;
//     6666FF of 0000BB, 1212FF and 6C6CFF; 99FF66 of 3EBB00, 61FF12 and
//     9DFF6C; FFFFFF of AAAAAA, D5D5D5 and FFFFFF; 003366 of 003264,
//     005DBA and 0D86FF; insets and outsets of those colours a dark band
//     of half their lightness (6666FF: 0000B3).
func writerShades(c typeset.Color) (dark, mid, light, half typeset.Color) {
	h, l, s := toHLS(c)
	d, m, li := l, l+42.0/255, l+83.0/255
	if l >= 0.5 {
		d, m, li = l-85.0/255, l-42.0/255, l+3.0/255
	}
	at := func(v float64) typeset.Color { return fromHLS(h, min(max(v, 0), 1), s, c.A) }
	return at(d), at(m), at(li), at(l / 2)
}

// lineBands returns the bands of the border lines l of colour c that
// paint, as fractions of the border's width from its start (its top or
// its left) and their colours, in that order; n of them.
func lineBands(l css.BorderLines, c typeset.Color) (from, to [5]float64, cols [5]typeset.Color, n int) {
	b, k, shaded := l.Bands()
	total := 0.0
	for _, v := range b[:k] {
		total += v
	}
	if total <= 0 {
		return from, to, cols, 0
	}
	var shades [3]typeset.Color
	if shaded {
		shades = wordShades(c)
		if l.Kind == css.LinesEngrave {
			shades[0], shades[2] = shades[2], shades[0]
		}
	}
	if l.Kind.Writer() {
		dark, mid, light, half := writerShades(c)
		switch l.Kind { //nolint:exhaustive // the other kinds draw in c
		case css.LinesWriterGroove:
			shades = [3]typeset.Color{dark, mid, light}
		case css.LinesWriterRidge:
			shades = [3]typeset.Color{light, mid, dark}
		case css.LinesWriterInset:
			shaded, shades = false, [3]typeset.Color{c, c, half}
		case css.LinesWriterOutset:
			shaded, shades = false, [3]typeset.Color{half, c, c}
		}
	}
	at := 0.0
	for i, v := range b[:k] {
		start := at / total
		at += v
		if !shaded && i%2 == 1 {
			continue
		}
		from[n], to[n], cols[n] = start, at/total, c
		if shaded || l.Kind == css.LinesWriterInset || l.Kind == css.LinesWriterOutset {
			cols[n] = shades[i]
		}
		n++
	}
	return from, to, cols, n
}

// linesSide draws the side s of a border of lines bdr ([css.Border.Lines])
// of colour c on the border box r, its sides bd points wide, into g,
// unclipped: each band an axis-aligned rectangle along the side at its
// share of the side's width, counted from the top or the left of the
// page, so that a band lies where it does on every side of the box (from
// the box's outer edge for Writer's kinds), its
// ends reaching into the corners as far as the band's depth from the
// outer edge goes into the other side, as Word draws them: the bands of
// two sides meet at a corner as nested L shapes.
func linesSide(g *ditem, s css.Side, bdr css.Border, c typeset.Color, r typeset.Rect, bd [4]float64) {
	w := bd[s]
	if w <= 0 {
		return
	}
	from, to, cols, n := lineBands(bdr.Lines, c)
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.Width, r.Y+r.Height
	if wave, period := bdr.Lines.Kind.Wave(); wave {
		for i := range n {
			a, z := float64(from[i]*w), float64(to[i]*w)
			if s == css.Bottom || s == css.Right {
				a, z = float64((1-to[i])*w), float64((1-from[i])*w)
			}
			g.kids = append(g.kids, &ditem{frag: waveSide(s, r, a, z, period, cols[i])})
		}
		return
	}
	for i := range n {
		// The band's depth from the side's outer edge: the bottom and
		// the right sides count Word's bands from their inner edge.
		a, z := float64(from[i]*w), float64(to[i]*w)
		if (s == css.Bottom || s == css.Right) && !bdr.Lines.Kind.Writer() {
			a, z = float64((1-to[i])*w), float64((1-from[i])*w)
		}
		if d := css.MinBorderStroke - (z - a); bdr.Lines.Kind.Writer() && z > a && d > 0 {
			// Writer strokes a line of a twip or two at its thinnest
			// stroke, centred on the band.
			half := float64(d / 2)
			a, z = a-half, z+half
		}
		var band typeset.Rect
		switch s {
		case css.Top, css.Bottom:
			l, rr := x0+float64(a*bd[css.Left]/w), x1-float64(a*bd[css.Right]/w)
			band = typeset.Rect{X: l, Y: y0 + a, Width: rr - l, Height: z - a}
			if s == css.Bottom {
				band.Y = y1 - z
			}
		case css.Left, css.Right:
			t, b := y0+float64(a*bd[css.Top]/w), y1-float64(a*bd[css.Bottom]/w)
			band = typeset.Rect{X: x0 + a, Y: t, Width: z - a, Height: b - t}
			if s == css.Right {
				band.X = x1 - z
			}
		}
		if band.Width > 0 && band.Height > 0 {
			g.kids = append(g.kids, &ditem{frag: &typeset.Path{Ops: rectOps(band), Fill: &typeset.Fill{Color: cols[i]}}})
		}
	}
}

// waveStroke is the width of the line of Word's wave borders.
//
// # Corpus evidence
//
//   - litho/docx para-borders-shading: Word's zigzags cross a vertical
//     line of a 600 dpi render in runs of 0.6 to 0.7 points at their
//     slope of about 45 degrees.
const waveStroke = 0.4

// maxWaveTeeth caps the zigzags drawn along one side of a wave border.
// Anti-DoS guard, not spec-mandated: a side of the largest page,
// 14,400 points, takes 4,800 teeth of 3 points.
const maxWaveTeeth = 8192

// waveSide returns the zigzag of colour c along the side s of the border
// box r, between the depths a and z from the side's outer edge: teeth of
// half the period from the side's start to its end, the stroke inside
// the band.
func waveSide(s css.Side, r typeset.Rect, a, z, period float64, c typeset.Color) *typeset.Path {
	half := waveStroke / 2
	lo, hi := a+half, max(z-half, a+half)
	length := r.Width
	if s == css.Left || s == css.Right {
		length = r.Height
	}
	step := period / 2
	teeth := numeric.ClampInt(math.Ceil(length/step), math.MinInt, maxWaveTeeth)
	if teeth > 0 {
		step = length / float64(teeth)
	}
	at := func(along, depth float64) typeset.Point {
		switch s {
		case css.Top:
			return typeset.Point{X: r.X + along, Y: r.Y + depth}
		case css.Bottom:
			return typeset.Point{X: r.X + along, Y: r.Y + r.Height - depth}
		case css.Left:
			return typeset.Point{X: r.X + depth, Y: r.Y + along}
		case css.Right:
			return typeset.Point{X: r.X + r.Width - depth, Y: r.Y + along}
		}
		return typeset.Point{}
	}
	ops := make([]typeset.PathOp, 0, teeth+1)
	ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{at(0, hi)}})
	for i := 1; i <= teeth; i++ {
		d := hi
		if i%2 == 1 {
			d = lo
		}
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{at(float64(float64(i)*step), d)}})
	}
	return &typeset.Path{Ops: ops, Stroke: &typeset.Stroke{Color: c, Width: waveStroke, Join: typeset.MiterJoin}}
}
