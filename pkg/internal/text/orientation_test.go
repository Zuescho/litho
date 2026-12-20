package text

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/shaping"
)

// fixtureNotoSansJP is Noto Sans JP among the pinned fixture fonts, whose
// glyphs carry vertical metrics and a vert feature. A test that needs it
// skips when the fixture fonts are absent.
const fixtureNotoSansJP = "../../../test/integration/testdata/fonts/noto-cjk-sans-2.004/NotoSansJP-Regular.otf"

// TestShape_VerticalOrientation sets the characters of a vertical line
// as CSS Writing Modes 4, 5.1 asks: under text-orientation: mixed a
// character whose Vertical_Orientation is U, Tu or Tr (UAX #50) stands
// upright, advancing by its vertical advance, its vertical form when the
// face has one, and centred on the central baseline; a Latin letter,
// whose orientation is R, stays sideways; upright sets every character
// upright.
func TestShape_VerticalOrientation(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(fixtureNotoSansJP)
	if err != nil {
		t.Skipf("fixture fonts absent: %v", err)
	}
	f := newTestFonts(t, fontFile{name: filepath.Base(fixtureNotoSansJP), data: data})
	st := style()
	st.Families = []string{"Noto Sans JP"}
	st.Size = 20
	line := func(o Orientation, s string) ParagraphLine {
		st := st
		st.Orientation = o
		p := shape(t, f, []ParagraphRun{{Text: s, Style: st}}, ParagraphOptions{})
		return p.Line(0, p.Len(), false)
	}
	mixed := line(OrientMixed, "日A、")
	if len(mixed.Spans) != 3 {
		t.Fatalf("%d spans, want 3", len(mixed.Spans))
	}
	for i, want := range []bool{true, false, true} {
		if got := mixed.Spans[i].Text.Upright; got != want {
			t.Errorf("mixed span %d upright %v, want %v", i, got, want)
		}
	}
	ideograph, comma := mixed.Spans[0], mixed.Spans[2]
	if math.Abs(ideograph.Width-20) > 1e-6 {
		t.Errorf("upright ideograph advances %v, want its vertical advance, 20", ideograph.Width)
	}
	gy := ideograph.Text.GlyphY(0)
	// The em box of Noto Sans JP spans 880 units above the baseline and
	// 120 below: the central baseline lies 7.6 points above the
	// alphabetic one at 20 points, and the glyph's horizontal origin
	// half its 20-point advance below it, across the line.
	if math.Abs(gy-(-7.6+10)) > 1e-6 {
		t.Errorf("upright ideograph across the line at %v, want 2.4", gy)
	}
	if hg, mg := line(OrientNone, "、").Spans[0].Text.Glyphs[0].GID, comma.Text.Glyphs[0].GID; hg == mg {
		t.Errorf("upright 、 drawn as glyph %d, its horizontal form", mg)
	}
	if latin, want := mixed.Spans[1].Width, line(OrientNone, "A").Width; latin != want {
		t.Errorf("sideways A advances %v, want its horizontal advance %v", latin, want)
	}
	for i, sp := range line(OrientUpright, "日A").Spans {
		if !sp.Text.Upright {
			t.Errorf("upright: span %d sideways", i)
		}
	}
}

// TestSplitByOrientation keeps a combining mark with its base: an upright
// ideograph's variation selector and a sideways letter's accent stay in
// their base's piece (UAX #50, 4.2).
func TestSplitByOrientation(t *testing.T) {
	t.Parallel()
	text := []rune("葛\U000E0100é日")
	in := shaping.Input{Text: text, RunStart: 0, RunEnd: len(text), Direction: di.DirectionLTR}
	got := splitByOrientation(in, OrientMixed)
	want := []struct {
		start, end int
		vertical   bool
	}{{0, 2, true}, {2, 4, false}, {4, 5, true}}
	if len(got) != len(want) {
		t.Fatalf("%d pieces, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].RunStart != w.start || got[i].RunEnd != w.end || got[i].Direction.IsVertical() != w.vertical {
			t.Errorf("piece %d: [%d, %d) vertical %v, want [%d, %d) %v", i, got[i].RunStart, got[i].RunEnd, got[i].Direction.IsVertical(), w.start, w.end, w.vertical)
		}
	}
}

// TestShape_CombineUpright sets a run of text-combine-upright as one
// upright character an em high (CSS Writing Modes 4, 9.1): its digits
// side by side across the line, within the em, with no break between
// them, the run advancing one em along the line whatever its length; the
// span is marked Combined, so the writer sets it across, not down the
// column, where an upright run of the same text is not.
func TestShape_CombineUpright(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(fixtureNotoSansJP)
	if err != nil {
		t.Skipf("fixture fonts absent: %v", err)
	}
	f := newTestFonts(t, fontFile{name: filepath.Base(fixtureNotoSansJP), data: data})
	st := style()
	st.Families = []string{"Noto Sans JP"}
	st.Size = 20
	st.Orientation = OrientCombine
	for _, s := range []string{"12", "2026"} {
		p := shape(t, f, []ParagraphRun{{Text: s, Style: st}}, ParagraphOptions{})
		l := p.Line(0, p.Len(), false)
		if math.Abs(l.Width-20) > 1e-6 || len(l.Spans) != 1 || !l.Spans[0].Text.Upright || !l.Spans[0].Text.Combined {
			t.Errorf("%s: line of %v in %d spans, want one upright combined span of 20", s, l.Width, len(l.Spans))
			continue
		}
		for i := 1; i < p.Len(); i++ {
			if p.Break(i) != NoBreak {
				t.Errorf("%s: a break before character %d", s, i)
			}
		}
		lt := l.Spans[0].Text
		up := st
		up.Orientation = OrientUpright
		u := shape(t, f, []ParagraphRun{{Text: s, Style: up}}, ParagraphOptions{}).Line(0, p.Len(), false)
		if len(u.Spans) == 0 || !u.Spans[0].Text.Upright || u.Spans[0].Text.Combined {
			t.Errorf("%s: an upright run is not an uncombined upright span", s)
		}
		// Across the line the first glyph sits nearer the far side of
		// the central baseline, and the glyphs span at most the em.
		if first, last := lt.GlyphY(0), lt.GlyphY(len(lt.Glyphs)-1); first <= last || first-last > 20 {
			t.Errorf("%s: glyphs across the line from %v to %v", s, first, last)
		}
	}
}

// TestShape_WordCombine sets a run of horizontal in vertical text as Word
// does under WordMetrics: upright and combined, at its full width where
// text-combine-upright narrows it to the em, its span as long along the
// line as the face's line box, centred across the line on the middle of an
// ideograph's em box and as wide as the run.
func TestShape_WordCombine(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(fixtureNotoSansJP)
	if err != nil {
		t.Skipf("fixture fonts absent: %v", err)
	}
	f := newTestFonts(t, fontFile{name: filepath.Base(fixtureNotoSansJP), data: data})
	st := style()
	st.Families = []string{"Noto Sans JP"}
	st.Size = 20
	st.Orientation = OrientCombine
	st.WordMetrics = true
	m := f.Match(st).Metrics(st.Size)
	for _, s := range []string{"12", "2026"} {
		p := shape(t, f, []ParagraphRun{{Text: s, Style: st}}, ParagraphOptions{})
		l := p.Line(0, p.Len(), false)
		if len(l.Spans) != 1 || !l.Spans[0].Text.Upright || !l.Spans[0].Text.Combined {
			t.Fatalf("%s: %d spans, want one upright combined span", s, len(l.Spans))
		}
		sp := l.Spans[0]
		if math.Abs(l.Width-(m.Ascent+m.Descent)) > 1e-3 {
			t.Errorf("%s: %v along the line, want the line box %v", s, l.Width, m.Ascent+m.Descent)
		}
		if h := sp.Text.HScale; h != 0 && h != 1 {
			t.Errorf("%s: glyphs scaled by %v, want their width", s, h)
		}
		g := sp.Text.Glyphs
		width := sp.Text.GlyphY(0) - sp.Text.GlyphY(len(g)-1)
		if len(s) == 4 && width <= st.Size {
			t.Errorf("%s: glyphs across %v, want wider than the em", s, width)
		}
		if math.Abs(g[0].X-m.Ascent) > 1e-3 {
			t.Errorf("%s: baseline %v along the line, want the ascent %v", s, g[0].X, m.Ascent)
		}
		center := (ideographicEmDescent - ideographicEmAscent) * st.Size / 2
		if across := sp.Ascent + sp.Descent; across < width || math.Abs(sp.Descent-sp.Ascent-2*center) > 1e-3 {
			t.Errorf("%s: span %v above and %v below, want the run's width about %v", s, sp.Ascent, sp.Descent, center)
		}
	}
}

// TestShape_CombineAcrossScripts sets a combined run that starts with a
// digit after an ideograph and goes on in Latin letters as one upright
// character: one span, not one for the digit and one for the letters.
func TestShape_CombineAcrossScripts(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(fixtureNotoSansJP)
	if err != nil {
		t.Skipf("fixture fonts absent: %v", err)
	}
	f := newTestFonts(t, fontFile{name: filepath.Base(fixtureNotoSansJP), data: data})
	st := style()
	st.Families = []string{"Noto Sans JP"}
	st.Size = 20
	st.Orientation = OrientUpright
	for _, metrics := range []bool{false, true} {
		st.WordMetrics = metrics
		tcy := st
		tcy.Orientation = OrientCombine
		p := shape(t, f, []ParagraphRun{{Text: "東", Style: st}, {Text: "1A2", Style: tcy}, {Text: "京", Style: st}}, ParagraphOptions{})
		var combined []int
		for _, sp := range p.Line(0, p.Len(), false).Spans {
			if sp.Text.Combined {
				combined = append(combined, len(sp.Text.Glyphs))
			}
		}
		if len(combined) != 1 || combined[0] != 3 {
			t.Errorf("word metrics %v: combined spans of %v glyphs, want one of 3", metrics, combined)
		}
	}
}

// TestShape_WordCombineUnspaced puts no autospace beside a run Word sets
// horizontally in vertical text, in a paragraph that spaces ideographs
// from digits: the line is the ideographs' advances and the run's line
// box, as without the autospace.
func TestShape_WordCombineUnspaced(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(fixtureNotoSansJP)
	if err != nil {
		t.Skipf("fixture fonts absent: %v", err)
	}
	f := newTestFonts(t, fontFile{name: filepath.Base(fixtureNotoSansJP), data: data})
	st := style()
	st.Families = []string{"Noto Sans JP"}
	st.Size = 20
	st.WordMetrics = true
	st.Orientation = OrientUpright
	tcy := st
	tcy.Orientation = OrientCombine
	runs := []ParagraphRun{{Text: "年", Style: st}, {Text: "12", Style: tcy}, {Text: "年", Style: st}}
	plain := shape(t, f, runs, ParagraphOptions{})
	want := plain.Line(0, plain.Len(), false).Width
	for i := range runs {
		runs[i].Style.Autospace, runs[i].Style.AutospaceNumeric = 5, true
	}
	p := shape(t, f, runs, ParagraphOptions{})
	if got := p.Line(0, p.Len(), false).Width; math.Abs(got-want) > 1e-6 {
		t.Errorf("line %v long, want %v: no autospace beside the run", got, want)
	}
}

// TestShape_Stacked sets each upright glyph of a run with a stacked gap in
// a cell of its face's ascent and descent plus the gap, its baseline the
// gap and the ascent below the cell's top, as PowerPoint stacks the
// letters of wordArtVert text; without the gap the glyphs keep their
// vertical metrics.
func TestShape_Stacked(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(fixtureNotoSansJP)
	if err != nil {
		t.Skipf("fixture fonts absent: %v", err)
	}
	f := newTestFonts(t, fontFile{name: filepath.Base(fixtureNotoSansJP), data: data})
	st := style()
	st.Families = []string{"Noto Sans JP"}
	st.Size = 20
	st.Orientation = OrientUpright
	plain := shape(t, f, []ParagraphRun{{Text: "AB", Style: st}}, ParagraphOptions{}).Line(0, 2, false)
	st.Stacked = true
	p := shape(t, f, []ParagraphRun{{Text: "AB", Style: st}}, ParagraphOptions{})
	l := p.Line(0, 2, false)
	m := f.Match(st).Metrics(st.Size)
	cell := m.Ascent + m.Descent + 4
	if len(l.Spans) != 1 || len(l.Spans[0].Text.Glyphs) != 2 {
		t.Fatalf("line of %d spans, want one of two glyphs", len(l.Spans))
	}
	g := l.Spans[0].Text.Glyphs
	if math.Abs(l.Width-2*cell) > 1e-6 || math.Abs(g[1].X-g[0].X-cell) > 1e-6 || math.Abs(g[0].X-(4+m.Ascent)) > 1e-6 {
		t.Errorf("glyphs at %v and %v on a line of %v, want cells of %v from %v", g[0].X, g[1].X, l.Width, cell, 4+m.Ascent)
	}
	if math.Abs(plain.Width-l.Width) < 1 {
		t.Errorf("the gap does not change the line: %v and %v", plain.Width, l.Width)
	}
}
