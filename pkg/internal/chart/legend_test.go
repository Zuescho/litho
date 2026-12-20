package chart

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// sizedEntries returns legend entries of the given line counts, lineH
// points a line.
func sizedEntries(lineH float64, lines ...int) []legendEntry {
	out := make([]legendEntry, len(lines))
	for i, n := range lines {
		out[i] = legendEntry{label: &block{h: float64(n) * lineH, lines: make([]text.Line, n)}}
	}
	return out
}

// TestOfficeSizedRows_TallestOfAll locks the bands of a sized Office
// legend to the tallest entry of the legend, kept or not.
//
// # Corpus evidence
//
//   - probe, pptx: nine 14 pt Arial entries, the fourth on two lines, keep
//     one in 46.8 pt and two in 57.8 and 79.9 pt; with the ninth on two
//     lines, one in 46.8 pt and two in 68.9 pt.
func TestOfficeSizedRows_TallestOfAll(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []int
		h     float64
		want  int
	}{
		{"the fourth on two lines in 46.8 pt", []int{1, 1, 1, 2, 1, 1, 1, 1, 1}, 46.79, 1},
		{"the fourth on two lines in 57.8 pt", []int{1, 1, 1, 2, 1, 1, 1, 1, 1}, 57.8, 2},
		{"the fourth on two lines in 79.9 pt", []int{1, 1, 1, 2, 1, 1, 1, 1, 1}, 79.82, 2},
		{"the ninth on two lines in 46.8 pt", []int{1, 1, 1, 1, 1, 1, 1, 1, 2}, 46.79, 1},
		{"the ninth on two lines in 68.9 pt", []int{1, 1, 1, 1, 1, 1, 1, 1, 2}, 68.81, 2},
	} {
		if got := officeSizedRows(sizedEntries(16.1, tc.lines...), tc.h, 14); got != tc.want {
			t.Errorf("%s: kept %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestRender_OfficeSizedLegendCentredOnWidest holds the entries a sized
// Office legend keeps to their place across its width: centred as the
// widest entry of the legend, kept or not, would be, so dropping it moves
// none.
func TestRender_OfficeSizedLegendCentredOnWidest(t *testing.T) {
	layout := func(powerPoint bool, h float64) (string, float64) {
		c := officeChart(1, 2, 3)
		c.PowerPoint = powerPoint
		c.Groups[0].Series[0].Name = "AA"
		for i, n := range []string{"BB", "CCCC"} {
			c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: i + 1, Name: n, Values: Data{Values: nums(1, 2, 3), Cached: true}, Fill: &Paint{Color: green}})
		}
		c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}, Layout: &ManualLayout{X: 0.65, Y: 0.2, Width: 0.3, Height: h / 200}}
		_, frags := plotBounds(t, c, typeset.Rect{Width: 200, Height: 200})
		var lines []string
		x := math.Inf(1)
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && tx.Origin.X > 130 {
				s := ""
				for gi := range tx.Glyphs {
					s += tx.GlyphText(gi)
				}
				lines = append(lines, s)
				x = min(x, tx.Origin.X)
			}
		})
		return strings.Join(lines, "|"), x
	}
	for _, powerPoint := range []bool{false, true} {
		// 25 pt hold two bands of a 10 pt line, 40 pt three: "CCCC", 40 pt
		// of Ahem, is dropped from the first and kept in the second.
		two, x2 := layout(powerPoint, 25)
		three, x3 := layout(powerPoint, 40)
		if two != "AA|BB" || three != "AA|BB|CCCC" {
			t.Fatalf("legend lines = %q and %q, want %q and %q", two, three, "AA|BB", "AA|BB|CCCC")
		}
		if math.Abs(x2-x3) > 1e-6 {
			t.Errorf("PowerPoint %v: text %.3f pt from the left with the widest dropped, %.3f with it kept, want the same", powerPoint, x2, x3)
		}
	}
}

// TestOfficeSizedLeft locks where a sized Office legend's text starts:
// centred as the widest, officeSizedShift ems right, and no nearer the left
// edge than the inset its text width leaves the key.
//
// # Corpus evidence
//
//   - probe, pptx: three 10 pt entries, "North" 24.45 pt the widest, start
//     their text 19.71 pt into a legend 53.73 pt wide; broken to 18.92 pt
//     in one 30.22 pt wide, 11.48 pt into it.
func TestOfficeSizedLeft(t *testing.T) {
	for _, tc := range []struct {
		name          string
		w, widest, at float64
	}{
		{"centred and shifted", 53.73, 24.45, (53.73-24.45)/2 + 10*officeSizedShift},
		{"held at the inset", 30.22, 18.92, 10 * officeSizedInset},
	} {
		if got := officeSizedLeft(0, tc.w, tc.widest, 10, 10*officeSizedInset); math.Abs(got-tc.at) > 1e-9 {
			t.Errorf("%s: text at %.3f, want %.3f", tc.name, got, tc.at)
		}
	}
}

// TestOfficeSizedColumns locks how many columns a sized Office legend's
// width holds: each its widest entry's text where officeSizedLeft puts it
// and officeSizedColumnPad.
//
// # Corpus evidence
//
//   - probe, pptx: three 10 pt entries, "North" 24.45 pt, in one column 67.16
//     pt wide, two 80.6 and 94.03 pt wide; nine, "Seventh" 36.69 pt, in two
//     columns 115.2 pt wide and three 172.8 pt wide; three 17 pt bold,
//     "North" 45.32 pt, in two 163.8 pt wide.
//   - probe, pptx: the three entries in 10 pt Arial in one column up to
//     76.0 pt wide and in two from 77.5 pt; in 14 pt Arial ("North" 34.23
//     pt) in one up to 102.5 pt and in two from 105.0 pt.
func TestOfficeSizedColumns(t *testing.T) {
	for _, tc := range []struct {
		w, widest, size float64
		n, want         int
	}{
		{67.16, 24.45, 10, 3, 1},
		{80.6, 24.45, 10, 3, 2},
		{94.03, 24.45, 10, 3, 2},
		{115.2, 36.69, 10, 9, 2},
		{172.8, 36.69, 10, 9, 3},
		{163.8, 45.32, 17, 3, 2},
		{400, 24.45, 10, 3, 3},
		{76.0, 24.45, 10, 3, 1},
		{77.5, 24.45, 10, 3, 2},
		{102.5, 34.23, 14, 3, 1},
		{105.0, 34.23, 14, 3, 2},
	} {
		if got := officeSizedColumns(tc.w, tc.widest, tc.size, tc.size*officeSizedInset, tc.n); got != tc.want {
			t.Errorf("%d entries, the widest %.2f pt, in %.2f pt: %d columns, want %d", tc.n, tc.widest, tc.w, got, tc.want)
		}
	}
}

// TestRender_OfficeSizedLegendColumns holds a sized Office legend wide
// enough for two columns to its layout: the entries fill the rows first,
// the columns take equal shares of the width, the rows as many as the
// height holds.
func TestRender_OfficeSizedLegendColumns(t *testing.T) {
	for _, powerPoint := range []bool{false, true} {
		c := officeChart(1, 2, 3)
		c.PowerPoint = powerPoint
		c.Groups[0].Series[0].Name = "AA"
		for i, n := range []string{"BB", "CC", "DD", "EE"} {
			c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: i + 1, Name: n, Values: Data{Values: nums(1, 2, 3), Cached: true}, Fill: &Paint{Color: green}})
		}
		// 80 pt hold two columns of 20 pt of Ahem and 11.3 pt of inset; 25
		// pt hold two rows of a 10 pt line: four of the five entries.
		c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}, Layout: &ManualLayout{X: 0.55, Y: 0.2, Width: 0.4, Height: 0.125}}
		r := typeset.Rect{Width: 200, Height: 200}
		_, frags := plotBounds(t, c, r)
		type word struct {
			s    string
			x, y float64
		}
		var words []word
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && tx.Origin.X > 110 && tx.Origin.Y < 100 {
				s := ""
				for gi := range tx.Glyphs {
					s += tx.GlyphText(gi)
				}
				words = append(words, word{s, tx.Origin.X, tx.Origin.Y})
			}
		})
		if len(words) != 4 {
			t.Fatalf("PowerPoint %v: legend words %v, want four", powerPoint, words)
		}
		at := map[string]word{}
		for _, w := range words {
			at[w.s] = w
		}
		box := c.Legend.Layout.rect(r)
		for _, tc := range []struct {
			s        string
			col, row int
		}{{"AA", 0, 0}, {"BB", 1, 0}, {"CC", 0, 1}, {"DD", 1, 1}} {
			w, ok := at[tc.s]
			if !ok {
				t.Fatalf("PowerPoint %v: %q not printed: %v", powerPoint, tc.s, words)
			}
			if got, want := w.x-at["AA"].x, float64(tc.col)*box.Width/2; math.Abs(got-want) > 1e-6 {
				t.Errorf("PowerPoint %v: %q %.3f pt right of AA, want %.3f", powerPoint, tc.s, got, want)
			}
			if got, want := w.y-at["AA"].y, float64(tc.row)*box.Height/2; math.Abs(got-want) > 1e-6 {
				t.Errorf("PowerPoint %v: %q %.3f pt under AA, want %.3f", powerPoint, tc.s, got, want)
			}
		}
	}
}

// TestRender_OfficeLegendPastBottom holds a placed Office legend whose
// stated height runs past the chart's bottom to that height, moved up
// until its bottom meets the chart's; LibreOffice's stops 30 hundredths of
// a millimetre short of it.
func TestRender_OfficeLegendPastBottom(t *testing.T) {
	frameFill := typeset.Color{R: 0.2, G: 0.3, B: 0.4, A: 1}
	for _, rules := range []Rules{OfficeRules, LibreOfficeRules} {
		c := officeChart(1, 2, 3)
		c.Rules = rules
		c.PowerPoint = rules == OfficeRules
		c.Groups[0].Series[0].Name = "AA"
		c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}, Frame: Frame{Fill: &Paint{Color: frameFill}}, Layout: &ManualLayout{X: 0.75, Y: 0.5, Width: 0.2, Height: 0.7}}
		r := typeset.Rect{Width: 200, Height: 200}
		_, frags := plotBounds(t, c, r)
		bottom := math.Inf(-1)
		for _, p := range paths(frags, frameFill) {
			if b := bounds(p); b.X > 140 {
				bottom = max(bottom, b.Y+b.Height)
			}
		}
		want := 200.0
		if rules != OfficeRules {
			want -= 30 * mm100
		}
		if math.Abs(bottom-want) > 1e-6 {
			t.Errorf("rules %v: legend's bottom at %.3f, want %.3f", rules, bottom, want)
		}
	}
}

// TestRender_PowerPointLegendRow holds the entries of a legend under the
// plot area of a PowerPoint chart to PowerPoint's distances: the frame
// powerPointRowLead ems before the first key and powerPointRowTrail ems
// after the last text, each text powerPointRowGap ems before the next
// key; Excel keeps LibreOffice's 0.33 and 0.66 em. Ahem's glyphs are one
// em wide.
func TestRender_PowerPointLegendRow(t *testing.T) {
	frameFill := typeset.Color{R: 0.2, G: 0.3, B: 0.4, A: 1}
	r := typeset.Rect{Width: 400, Height: 200}
	layout := func(powerPoint bool) (typeset.Rect, []float64) {
		c := officeChart(1, 2, 3)
		c.PowerPoint = powerPoint
		s := c.Groups[0].Series[0]
		c.Groups[0].Series = []*Series{s, {Name: "TT", Values: s.Values, Fill: s.Fill}, {Name: "UUU", Values: s.Values, Fill: s.Fill}}
		c.Groups[0].Series[0].Name = "S"
		c.Legend = &Legend{Position: LegendBottom, Style: TextStyle{Size: 10, Color: typeset.Black}, Frame: Frame{Fill: &Paint{Color: frameFill}}}
		frags := Render(context.Background(), ahem(t), c, r)
		var box typeset.Rect
		for _, p := range paths(frags, frameFill) {
			box = bounds(p)
		}
		var xs []float64
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && len(tx.Glyphs) > 0 && tx.Origin.Y > box.Y && tx.Origin.Y < box.Y+box.Height {
				xs = append(xs, tx.Origin.X)
			}
		})
		return box, xs
	}
	const sym = ahemKey + ahemKeyGap
	check := func(name string, box typeset.Rect, xs []float64, lead, gap, trail float64) {
		t.Helper()
		if len(xs) != 3 {
			t.Fatalf("%s: %d legend texts, want 3", name, len(xs))
		}
		if got, want := xs[0]-sym-box.X, 10*lead; math.Abs(got-want) > 1e-6 {
			t.Errorf("%s: first key %.3f pt into the legend, want %.3f", name, got, want)
		}
		if got, want := xs[1]-(xs[0]+10)-sym, 10*gap; math.Abs(got-want) > 1e-6 {
			t.Errorf("%s: first text ends %.3f pt before the next key, want %.3f", name, got, want)
		}
		if got, want := box.X+box.Width-(xs[2]+30), 10*trail; math.Abs(got-want) > 1e-6 {
			t.Errorf("%s: last text ends %.3f pt before the edge, want %.3f", name, got, want)
		}
	}
	box, xs := layout(true)
	check("PowerPoint", box, xs, powerPointRowLead, powerPointRowGap, powerPointRowTrail)
	box, xs = layout(false)
	check("Excel", box, xs, 0.33, 0.66, 0.33)
}

// TestRender_DeletedLegendEntryAcross deletes the legend entry a file
// names by index, counted from the last series on a chart whose bars run
// across and from the first on any other (legendIndex).
func TestRender_DeletedLegendEntryAcross(t *testing.T) {
	for _, tc := range []struct {
		name       string
		horizontal bool
		want, gone string
	}{
		{"bars across", true, "Second", "First"},
		{"columns", false, "First", "Second"},
	} {
		c := officeChart(1, 2)
		g := c.Groups[0]
		g.Horizontal = tc.horizontal
		g.Series[0].Name = "First"
		g.Series = append(g.Series, &Series{Index: 1, Name: "Second", Values: Data{Values: nums(2, 1), Cached: true}, Fill: &Paint{Color: green}})
		c.Legend = &Legend{Position: LegendBottom, Hidden: []int{1}}
		got := strings.Join(texts(Render(context.Background(), ahem(t), c, chartRect)), " ")
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.gone) {
			t.Errorf("%s: legend %q, want %s without %s", tc.name, got, tc.want, tc.gone)
		}
	}
}

// TestRender_OfficeSideLegendEqualRows gives every row of an Office legend
// beside the plot area the tallest entry's height, its keys equally
// spaced when one entry wraps to two lines.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/
//     VendorScorecardReport_TP10194032.xltx's 3-D pie, five 10 pt entries
//     at the right, the first on two lines: Excel's entries stand 30.17 pt
//     apart, the first to the second as the fourth to the fifth.
func TestRender_OfficeSideLegendEqualRows(t *testing.T) {
	c := officeChart(1)
	c.Groups[0].Series = nil
	for i, n := range []string{"A\nA", "B", "C"} {
		c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: i, Name: n, Values: Data{Values: nums(float64(i + 1)), Cached: true}, Fill: &Paint{Color: red}})
	}
	c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}}
	frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 361.2, Height: 180})
	var keys []typeset.Rect
	for _, p := range paths(frags, red) {
		if b := bounds(p); math.Abs(b.Width-ahemKey) < 1e-6 {
			keys = append(keys, b)
		}
	}
	if len(keys) != 3 {
		t.Fatalf("%d legend keys, want 3", len(keys))
	}
	if a, b := keys[1].Y-keys[0].Y, keys[2].Y-keys[1].Y; math.Abs(a-b) > 1e-6 {
		t.Errorf("keys %.3f and %.3f pt apart, want equal", a, b)
	}
}

// TestRender_OfficePlacedSideLegendRows spaces the entries of an Office
// legend beside a plot area the file places, and of one the file places
// without a size, as those of a legend Office places
// (officePlacedSideLegend): every row as tall as the tallest entry, the
// keys sized by officeKey.
func TestRender_OfficePlacedSideLegendRows(t *testing.T) {
	for _, tc := range []struct {
		name   string
		plot   *ManualLayout
		legend *ManualLayout
	}{
		{"placed plot", &ManualLayout{X: 0.05, Y: 0.1, Width: 0.6, Height: 0.75, Inner: true}, nil},
		{"placed legend", nil, &ManualLayout{X: 0.75, Y: 0.2}},
	} {
		c := officeChart(1)
		c.Groups[0].Series = nil
		for i, n := range []string{"A", "B\nB", "C"} {
			c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: i, Name: n, Values: Data{Values: nums(float64(i + 1)), Cached: true}, Fill: &Paint{Color: red}})
		}
		c.PlotLayout = tc.plot
		c.Legend = &Legend{Position: LegendRight, Layout: tc.legend, Style: TextStyle{Size: 10, Color: typeset.Black}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 361.2, Height: 180})
		var keys []typeset.Rect
		for _, p := range paths(frags, red) {
			if b := bounds(p); math.Abs(b.Width-ahemKey) < 1e-6 {
				keys = append(keys, b)
			}
		}
		if len(keys) != 3 {
			t.Fatalf("%s: %d legend keys, want 3", tc.name, len(keys))
		}
		if a, b := keys[1].Y-keys[0].Y, keys[2].Y-keys[1].Y; math.Abs(a-b) > 1e-6 {
			t.Errorf("%s: keys %.3f and %.3f pt apart, want equal", tc.name, a, b)
		}
	}
}

// TestOfficeKey sizes an Office legend key and its gap by the face's
// ascent and descent: officeKeySize and officeKeyGap ems in Calibri,
// Excel's 0.502 and 0.224 ems in Arial, the ems alone without metrics.
func TestOfficeKey(t *testing.T) {
	entry := func(asc, desc float64) []legendEntry {
		return []legendEntry{{label: nil}, {label: &block{lines: []text.Line{{Ascent: asc, Descent: desc}}}}}
	}
	for _, tc := range []struct {
		name            string
		entries         []legendEntry
		wantKey, wantGp float64
	}{
		{"calibri", entry(9.521, 2.686), 5.49, 2.45},
		{"arial", entry(9.053, 2.119), 5.024, 2.242},
		{"none", entry(0, 0), 5.49, 2.45},
	} {
		key, gap := officeKey(tc.entries, 10)
		if math.Abs(key-tc.wantKey) > 0.005 || math.Abs(gap-tc.wantGp) > 0.005 {
			t.Errorf("%s: key %.3f gap %.3f, want %.3f and %.3f", tc.name, key, gap, tc.wantKey, tc.wantGp)
		}
	}
}
