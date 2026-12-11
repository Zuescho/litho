package odf

import (
	"context"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

const measureNS = ns + ` xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"`

// measureOf parses a draw:measure and the graphic properties props.
func measureOf(t *testing.T, measure, props string) (*Element, Props) {
	t.Helper()
	el, err := ParseXML(context.Background(), []byte(strings.Replace(measure, "<draw:measure ", "<draw:measure "+measureNS+" ", 1)))
	if err != nil {
		t.Fatal(err)
	}
	gp, err := ParseXML(context.Background(), []byte(`<style:graphic-properties `+measureNS+` `+props+`/>`))
	if err != nil {
		t.Fatal(err)
	}
	return el, PropsOf(gp)
}

// measureSegments returns the stroked two-point paths of frags, outside
// groups, and the fills' points.
func measureSegments(frags []typeset.Fragment) (segs [][2]typeset.Point, widths []float64, fills [][]typeset.Point) {
	for _, f := range frags {
		p, ok := f.(*typeset.Path)
		if !ok {
			continue
		}
		if p.Stroke != nil && len(p.Ops) == 2 {
			segs = append(segs, [2]typeset.Point{p.Ops[0].P[0], p.Ops[1].P[0]})
			widths = append(widths, p.Stroke.Width)
		}
		if p.Fill != nil {
			var pts []typeset.Point
			for _, op := range p.Ops {
				if op.Kind != typeset.ClosePath {
					pts = append(pts, op.P[0])
				}
			}
			fills = append(fills, pts)
		}
	}
	return segs, widths, fills
}

func near(a, b, eps float64) bool { return math.Abs(a-b) <= eps }

func TestMeasureValue(t *testing.T) {
	mm := 72 / 25.4
	cm := 72 / 2.54
	tests := []struct {
		app            MeasureApp
		x1, x2, y1, y2 float64
		want           string
	}{
		{CalcMeasure, 0, 37 * mm, 0, 0, "37"},
		{CalcMeasure, 0, 79.99 * mm, 0, 0, "79.99"},
		{CalcMeasure, 0, 12.5 * mm, 0, 0, "12.5"},
		{CalcMeasure, 0, 0, 0, 0, "0"},
		// Writer rounds each point to the twip: 1,701 and 5,102 twips.
		{WriterMeasure, 3 * cm, 9 * cm, 0, 0, "59.99"},
		{WriterMeasure, 3 * cm, 4 * cm, 0, 0, "10"},
		{WriterMeasure, 1.9 * cm, 3.209 * cm, 0.926 * cm, 0.923 * cm, "13.09"},
		{ImpressMeasure, 3 * cm, 3.6 * cm, 0, 0, "0.24"},
		{ImpressMeasure, 3 * cm, 5.8 * cm, 0, 0, "1.1"},
	}
	for _, tc := range tests {
		if got := measureValue(tc.app, tc.x1, tc.y1, tc.x2, tc.y2); got != tc.want {
			t.Errorf("measureValue(%+v, %v to %v) = %q, want %q", tc.app, tc.x1, tc.x2, got, tc.want)
		}
	}
}

// TestMeasureString locks the text of a dimension line: its spaces, its
// recounted value, and its unit only under draw:show-unit, Impress's in
// inches.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3 Writer prints a
//     dimension line's unit field under draw:show-unit true alone.
func TestMeasureString(t *testing.T) {
	el, _ := measureOf(t, `<draw:measure svg:x1="0in" svg:y1="0in" svg:x2="1in" svg:y2="0in">`+
		`<text:p><text:measure text:kind="gap"/><text:s/><text:measure text:kind="value">25,4</text:measure><text:s text:c="3"/><text:measure text:kind="unit">mm</text:measure></text:p></draw:measure>`, ``)
	_, shown := measureOf(t, `<draw:measure/>`, `draw:show-unit="true"`)
	if got := measureString(el, shown, CalcMeasure, "25.4"); got != " 25.4   mm" {
		t.Errorf("Calc text %q", got)
	}
	if got := measureString(el, Props{}, WriterMeasure, "25.4"); got != " 25.4   " {
		t.Errorf("text without draw:show-unit %q", got)
	}
	if got := measureString(el, shown, ImpressMeasure, "1"); got != ` 1   "` {
		t.Errorf("Impress text %q", got)
	}
}

// TestMeasureRuns_Cap locks the bound on a dimension line's text: a
// paragraph of many wide text:s stops one write past [maxMeasureText].
func TestMeasureRuns_Cap(t *testing.T) {
	root, err := ParseXML(context.Background(), []byte(`<text:p `+ns+`>`+strings.Repeat(`<text:s text:c="1024"/>`, 1000)+`</text:p>`))
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	measureRuns(root, &sb, "", "", 0)
	if n := sb.Len(); n <= maxMeasureText || n > 2*maxMeasureText {
		t.Errorf("%d bytes of text, want past %d by one write at most", n, maxMeasureText)
	}
}

// TestLayMeasure_Guides locks the guides of a dimension line: each from
// its point's guide length less the guide distance past the point to the
// guide overhang past the dimension line, stroked at 0 where the
// hairline dimension line is stroked at 0.1 point ([measureHairline]).
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/measurelineHideColSave.ods, line distance 1.82
//     mm, start guide 5.95 mm and end guide 7.31 mm, prints guides 24.87
//     and 28.72 points long: from 4.95 and 6.31 mm past the points (the
//     guide length less the 1 mm guide distance) to 2 mm past the
//     dimension line.
func TestLayMeasure_Guides(t *testing.T) {
	el, p := measureOf(t, `<draw:measure svg:x1="10mm" svg:y1="50mm" svg:x2="110mm" svg:y2="50mm"/>`,
		`draw:stroke="solid" draw:line-distance="1.82mm" draw:start-guide="5.95mm" draw:end-guide="7.31mm"`)
	m, ok := LayMeasure(context.Background(), el, p, nil, CalcMeasure, MeasureText{}, nil)
	if !ok {
		t.Fatal("not laid out")
	}
	segs, widths, _ := measureSegments(m.Draw(0, 0))
	var lengths, guideWidths []float64
	mainWidth := -1.0
	for i, s := range segs {
		if s[0].X == s[1].X {
			lengths = append(lengths, math.Abs(s[1].Y-s[0].Y))
			guideWidths = append(guideWidths, widths[i])
		} else {
			mainWidth = widths[i]
		}
	}
	mm := 72 / 25.4
	want := []float64{(1.82 + 2 + 5.95 - 1) * mm, (1.82 + 2 + 7.31 - 1) * mm}
	if len(lengths) != 2 || !near(lengths[0], want[0], 0.01) || !near(lengths[1], want[1], 0.01) {
		t.Errorf("guides %v points long, want %v", lengths, want)
	}
	if mainWidth != measureHairline || len(guideWidths) != 2 || guideWidths[0] != 0 || guideWidths[1] != 0 {
		t.Errorf("dimension line stroked at %v, guides at %v; want %v and 0", mainWidth, guideWidths, measureHairline)
	}
}

// TestLayMeasure_WriterDefaults locks Writer's defaults, counted in
// twips: the dimension line 40 points from its points, its guides from 5
// points off them to 10 points past it, a line end of no stated width 10
// points wide; Calc's in hundredths of a millimetre.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3 Writer draws a 6 cm
//     dimension line of no stated distances 40 points above its points,
//     its guides from 5 points off them to 10 points past it.
func TestLayMeasure_WriterDefaults(t *testing.T) {
	el, p := measureOf(t, `<draw:measure svg:x1="0cm" svg:y1="10cm" svg:x2="6cm" svg:y2="10cm"/>`, `draw:marker-end="Arrow"`)
	cm := 72 / 2.54
	for _, tc := range []struct {
		app                    MeasureApp
		dist, gap, over, arrow float64
	}{
		{WriterMeasure, 40, 5, 10, 10},
		{CalcMeasure, 0.8 * cm, 0.1 * cm, 0.2 * cm, 0.2 * cm},
	} {
		m, ok := LayMeasure(context.Background(), el, p, nil, tc.app, MeasureText{}, nil)
		if !ok {
			t.Fatal("not laid out")
		}
		segs, _, fills := measureSegments(m.Draw(0, 0))
		y := 10 * cm
		if len(segs) != 3 || !near(segs[0][0].Y, y-tc.dist, 1e-6) || !near(segs[1][0].Y, y-tc.gap, 1e-6) || !near(segs[1][1].Y, y-tc.dist-tc.over, 1e-6) {
			t.Errorf("%+v: segments %v", tc.app, segs)
		}
		// The end's triangle, as long as it is wide, its tip on the
		// second guide, its base towards the first.
		if len(fills) != 1 || !near(fills[0][0].X, 6*cm, 1e-6) || !near(fills[0][1].X, 6*cm-tc.arrow, 1e-6) || !near(math.Abs(fills[0][1].Y-fills[0][2].Y), tc.arrow, 1e-6) {
			t.Errorf("%+v: arrow %v, want %v wide and long", tc.app, fills, tc.arrow)
		}
	}
}

// TestLayMeasure_Outside locks where the arrows and the value go on a
// line too short to hold them: a value wider than the length goes before
// the first guide, the arrows outside pointing in, the first stub as long
// as the arrow and the value's width; a value that fits with the arrows
// keeps them inside.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/fdo56272.odt prints "13.09mm", 50
//     points of advance, before its 1.31 cm line, its 0.275 cm Arrow ends
//     outside pointing in, the stub reaching 60 points before the first
//     guide.
func TestLayMeasure_Outside(t *testing.T) {
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "layout", "testdata")})
	if err != nil {
		t.Fatal(err)
	}
	ds := &DrawStyles{Markers: map[string]*Marker{"Arrow": {ViewBox: [4]float64{0, 0, 20, 30}, D: "m10 0-10 30h20z"}}}
	ts := MeasureText{Families: []string{"Ahem"}, Size: 10, Color: typeset.Color{A: 1}}
	props := `draw:marker-start="Arrow" draw:marker-start-width="0.2cm" draw:marker-end="Arrow" draw:marker-end-width="0.2cm" draw:show-unit="true"`
	cm := 72 / 2.54
	w := 0.2 * cm
	for _, tc := range []struct {
		length       string
		out, textOut bool
	}{
		// "10mm": 40 points of advance, 38.9 counted, over 28.3.
		{"1", true, true},
		// "20mm": 38.9 counted fit in 56.7 points, not with 1.115 times
		// the two 8.5-point arrows.
		{"2", true, false},
		// "50mm" fits with its arrows in 141.7 points.
		{"5", false, false},
	} {
		el, p := measureOf(t, `<draw:measure svg:x1="0cm" svg:y1="5cm" svg:x2="`+tc.length+`cm" svg:y2="5cm"><text:p><text:measure text:kind="value">0</text:measure><text:measure text:kind="unit">mm</text:measure></text:p></draw:measure>`, props)
		m, ok := LayMeasure(context.Background(), el, p, ds, WriterMeasure, ts, fonts)
		if !ok || m.Text == "" {
			t.Fatalf("%s cm: not laid out", tc.length)
		}
		frags := m.Draw(0, 0)
		segs, _, fills := measureSegments(frags)
		lo := math.Inf(1)
		for _, s := range segs {
			if s[0].Y == s[1].Y {
				lo = math.Min(lo, math.Min(s[0].X, s[1].X))
			}
		}
		if out := lo < 0; out != tc.out {
			t.Errorf("%s cm: dimension line from %v, arrows outside %v, want %v", tc.length, lo, out, tc.out)
		}
		// The first arrow's tip lies on the first guide; its body inside
		// or outside.
		if len(fills) != 2 || fills[0][0].X != 0 || (fills[0][1].X < 0) != tc.out {
			t.Errorf("%s cm: arrows %v", tc.length, fills)
		}
		g, ok := frags[len(frags)-1].(*typeset.Group)
		if !ok {
			t.Fatalf("%s cm: no text group", tc.length)
		}
		centre := g.Transform.E
		switch {
		case tc.textOut:
			// The advance ends past the arrow's base less half its width,
			// trimmed by 0.11 em; the stub reaches the arrow and the
			// counted width.
			if right := centre + 20; !near(right, -(1.5*w+w/2)+1.1, 1e-6) {
				t.Errorf("%s cm: value ends at %v", tc.length, right)
			}
			if !near(lo, -(1.5*w + 38.9), 1e-6) {
				t.Errorf("%s cm: stub from %v", tc.length, lo)
			}
		default:
			n, _ := strconv.ParseFloat(tc.length, 64)
			if !near(centre, n*cm/2, 1e-6) {
				t.Errorf("%s cm: value centred at %v", tc.length, centre)
			}
		}
	}
}
