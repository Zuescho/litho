package chart

import (
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// defaultPalette is LibreOffice's own series colours, the automatic
// colours of a chart whose reader sets no palette (chart2's
// ChartColorPaletteHelper default palette).
var defaultPalette = []typeset.Color{
	rgb(0x004586), rgb(0xff420e), rgb(0xffd320), rgb(0x579d1c), rgb(0x7e0021), rgb(0x83caff),
	rgb(0x314004), rgb(0xaecf00), rgb(0x4b1f6f), rgb(0xff950e), rgb(0xc5000b), rgb(0x0084d1),
}

// rgb returns the opaque colour 0xRRGGBB.
func rgb(v uint32) typeset.Color {
	return typeset.Color{R: float64(v>>16&0xff) / 255, G: float64(v>>8&0xff) / 255, B: float64(v&0xff) / 255, A: 1}
}

// AutoColor returns the automatic colour of item i of n items: the
// palette's colours in turn, and with PaletteCycleTint the colours of
// each cycle through the palette shaded or tinted as Office does: from a
// 70% shade before the first cycle to a 70% tint after the last, in equal
// steps (oox's ObjectFormatter, getPhColor).
func (c *Chart) AutoColor(i, n int) typeset.Color {
	pal := c.Palette
	if len(pal) == 0 {
		pal = defaultPalette
	}
	if i < 0 {
		i = 0
	}
	col := pal[i%len(pal)]
	if !c.PaletteCycleTint || n <= 0 {
		return col
	}
	cycle, last := i/len(pal), (n-1)/len(pal)
	t := float64(float64(cycle+1)/float64(last+2)*1.4) - 0.7
	switch {
	case t < -1e-9:
		f := 1 + t
		col.R, col.G, col.B = col.R*f, col.G*f, col.B*f
	case t > 1e-9:
		col.R, col.G, col.B = col.R+float64((1-col.R)*t), col.G+float64((1-col.G)*t), col.B+float64((1-col.B)*t)
	}
	return col
}

// SeriesColor returns the automatic colour of series i of n: AutoColor's,
// but with PaletteCycleTint as Office varies the cycles of its series
// colours. Office counts a cycle for every whole palette the series fill,
// one more than full cycles (n/len), so that six series of six colours
// take the first cycle's variation; it shades and tints in linear light,
// from a 70% shade before the first cycle to a 70% tint after the last in
// equal steps.
//
// # Corpus evidence
//
//   - probe, xlsx: line series without c:spPr in a workbook of Office
//     2013's theme: three print the six accents plain (4472c4, ed7d31,
//     a5a5a5); six and seven print the first six 3b64ad, d26e2a, 929292,
//     e2aa00, 5089bc, 62993e (shaded to 0.767 of their linear light), the
//     seventh 8fa2d4 (tinted 0.233); nine add f1a78a and bfbfbf; twelve
//     print the first cycle 375da1 to 5b8e39 (0.65) and the second plain.
//   - probe, pptx: nine such series print PowerPoint's colours alike.
//   - probe, docx: nine such series print Word's colours alike (3b64ad,
//     8fa2d4).
//   - libreoffice/xlsx: chart2/auto_marker_excel10.xlsx, twelve automatic
//     series: the first cycle shaded 0.65 in linear light, the second
//     plain.
func (c *Chart) SeriesColor(i, n int) typeset.Color {
	pal := c.Palette
	if !c.PaletteCycleTint || len(pal) == 0 || n <= 0 {
		return c.AutoColor(i, n)
	}
	i = max(i, 0)
	col := pal[i%len(pal)]
	cycle, last := i/len(pal), n/len(pal)
	t := float64(float64(cycle+1)/float64(last+2)*1.4) - 0.7
	f := func(v float64) float64 {
		l := linearLight(v)
		switch {
		case t < -1e-9:
			l *= 1 + t
		case t > 1e-9:
			l += float64((1 - l) * t)
		}
		return encodeLight(l)
	}
	col.R, col.G, col.B = f(col.R), f(col.G), f(col.B)
	return col
}

// linearLight and encodeLight convert an sRGB component to and from
// linear light (IEC 61966-2-1).
func linearLight(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return detmath.Pow((v+0.055)/1.055, 2.4)
}

func encodeLight(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return float64(1.055*detmath.Pow(v, 1/2.4)) - 0.055
}

// seriesCount returns the number of series of the chart, for the colour
// cycles.
func (c *Chart) seriesCount() int {
	n := 0
	for _, g := range c.Groups {
		n += len(g.Series)
	}
	return n
}

// maxMarkerSize caps a marker's size, in points. Anti-DoS guard, not
// spec-mandated: ECMA-376's ST_MarkerSize allows 2 to 72, and the cap
// keeps a marker from a lenient file inside its chart.
const maxMarkerSize = 100

// lined reports a kind whose series draw as lines.
func lined(k Kind) bool { return k == Line || k == Scatter || k == Radar }

// fillOf returns the fill of point j of series s in group g, j -1 for the
// series itself. Under Office's rules a pie's point without a fill of its
// own takes its series' fill when the series states one, whether the
// group varies its colours or not; LibreOffice varies them over it.
//
// # Corpus evidence
//
//   - poi/xlsx: 45540_classic_Footer.xlsx, 45540_classic_Header.xlsx and
//     45544.xlsx fill the first sector of each of their 3-D pies, which
//     varies its colours and has no c:dPt for that point, in the series'
//     9999FF, as Excel prints them.
func (rd *renderer) fillOf(g *Group, s *Series, j int) *Paint {
	if p := rd.point(s, j); p != nil && p.Fill != nil {
		return p.Fill
	}
	if g.Kind == Waterfall && j >= 0 {
		return rd.waterfallFill(s, rd.waterfallKind(s, j))
	}
	// Office fills a pie's point with the series' fill.
	if s.Fill != nil && (g.Kind == Pie || g.Kind == Doughnut) && rd.office() {
		return s.Fill
	}
	// A pie varies its colours over the series' fill; another kind only
	// when the series has none (oox's SeriesConverter::createDataSeries).
	if g.VaryColors && j >= 0 && (g.Kind == Pie || g.Kind == Doughnut || len(g.Series) == 1 && s.Fill == nil) {
		return &Paint{Color: rd.c.AutoColor(j, s.Values.Len())}
	}
	if s.Fill != nil {
		return s.Fill
	}
	return &Paint{Color: rd.c.SeriesColor(s.Index, rd.c.seriesCount())}
}

// borderOf returns the outline of point j of series s, nil for none. A
// line kind's border is its line, in the automatic colour by default.
func (rd *renderer) borderOf(g *Group, s *Series, j int) *Stroke {
	if p := rd.point(s, j); p != nil && p.Border != nil {
		return p.Border
	}
	if s.Border != nil {
		return s.Border
	}
	if lined(g.Kind) && (g.Kind != Radar || !g.Filled) {
		return &Stroke{Color: rd.c.SeriesColor(s.Index, rd.c.seriesCount()), Width: 1}
	}
	return nil
}

// point returns the override of point j of series s, nil for none: the
// first of s.Points with that index. The series' overrides are indexed on
// first use, so a lookup per plotted point stays linear in the points.
func (rd *renderer) point(s *Series, j int) *Point {
	if j < 0 || len(s.Points) == 0 {
		return nil
	}
	idx, ok := rd.points[s]
	if !ok {
		idx = make(map[int]*Point, len(s.Points))
		for i := range s.Points {
			if _, seen := idx[s.Points[i].Index]; !seen {
				idx[s.Points[i].Index] = &s.Points[i]
			}
		}
		if rd.points == nil {
			rd.points = make(map[*Series]map[int]*Point)
		}
		rd.points[s] = idx
	}
	return idx[j]
}

// markerOf returns the marker of point j of series s, its symbol resolved.
// outlinedOffice reports a marker m of an Excel or PowerPoint chart whose
// border is drawn, which markerOf leaves without an automatic fill so
// that officeSquare tells a stated fill.
func (rd *renderer) outlinedOffice(m Marker) bool {
	return rd.office() && m.Border != nil && !m.Border.None
}

func (rd *renderer) markerOf(g *Group, s *Series, j int) Marker {
	m := s.Marker
	if p := rd.point(s, j); p != nil && p.HasMarker {
		m = p.Marker
	}
	if m.Symbol == MarkerAuto {
		m.Symbol = MarkerSquare + MarkerSymbol(max(s.Index, 0)%int(MarkerVerticalBar-MarkerSquare+1)) //nolint:gosec // under 15 by the modulo
	}
	if !numeric.Positive(m.Size) {
		m.Size = 5
	}
	m.Size = min(m.Size, maxMarkerSize)
	if m.Fill == nil && (!stroked(m.Symbol) || !rd.c.Word && !rd.outlinedOffice(m)) {
		if b := rd.borderOf(g, s, j); b != nil && !b.None {
			m.Fill = &Paint{Color: b.Color}
		} else {
			m.Fill = rd.fillOf(g, s, j)
		}
	}
	return m
}
