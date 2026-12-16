package layout

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// decoPaths returns the paths of res's first page filled or stroked in c,
// with their bounds: the points they pass through, cut by the clips of
// the groups around them.
func decoPaths(res *Result, c css.Color) []typeset.Rect {
	want := typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A}
	bounds := func(ops []typeset.PathOp) (x0, y0, x1, y1 float64) {
		x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, op := range ops {
			p := op.P[0]
			switch op.Kind {
			case typeset.MoveTo, typeset.LineTo:
			case typeset.CurveTo:
				p = op.P[2]
			default:
				continue
			}
			x0, y0, x1, y1 = min(x0, p.X), min(y0, p.Y), max(x1, p.X), max(y1, p.Y)
		}
		return x0, y0, x1, y1
	}
	var out []typeset.Rect
	var walk func([]typeset.Fragment, [4]float64)
	walk = func(fs []typeset.Fragment, clip [4]float64) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Color == want || v.Stroke != nil && v.Stroke.Color == want {
					x0, y0, x1, y1 := bounds(v.Ops)
					x0, y0, x1, y1 = max(x0, clip[0]), max(y0, clip[1]), min(x1, clip[2]), min(y1, clip[3])
					out = append(out, typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0})
				}
			case *typeset.Group:
				in := clip
				if v.Clip != nil {
					x0, y0, x1, y1 := bounds(v.Clip.Ops)
					in = [4]float64{max(x0, clip[0]), max(y0, clip[1]), min(x1, clip[2]), min(y1, clip[3])}
				}
				walk(v.Content, in)
			}
		}
	}
	walk(res.Pages[0].Content, [4]float64{math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)})
	return out
}

// CSS Text Decoration 3, 2.5: an underline keeps one thickness and one
// position on each line for the decorations of one decorating box, under
// superscripts and larger text alike, and the runs of other boxes it
// spans draw one line.
func TestTextDecoration_OneUnderlinePerDecoratingBox(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	block := sty(func(s *css.Style) {
		s.TextDecoration = css.Underline
		s.TextDecorationColor = lime
		s.TextDecorationSkipInk = css.SkipInkNone
		s.LineHeight = css.Dimension{Kind: css.Number, Value: 3}
	})
	sup := inlineSty(func(s *css.Style) {
		s.VerticalAlign = css.VerticalAlign{Kind: css.Super}
		s.FontSize = px(20)
	})
	res := runWith(t, doc(el(block, txt(block, "aa"), el(sup, txt(sup, "bb")), txt(block, "cc"))), Options{Page: page(200, 60), BrowserRules: true})
	got := decoPaths(res, lime)
	if len(got) != 1 {
		t.Fatalf("%d underlines %+v, want one across the three runs", len(got), got)
	}
	// Ahem 10px: 20px of text and 40px of superscript; the block's
	// thickness, one pixel, at its baseline plus Blink's gap of one pixel.
	if r := got[0]; !near(r.Width, px(80)) || !near(r.Height, px(1)) {
		t.Errorf("underline %+v, want 80px wide and 1px thick", r)
	}
}

// CSS Text Decoration 3, 2: a decoration propagated to a block container
// is drawn by the anonymous inline box that wraps the block's text, at the
// block's font size: the underline of a 10px block is 4px thick under its
// 40px block child, a tenth of 40px as Blink floors it.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws the underline of a 16px Ahem block
//     10px thick under its 100px block child.
func TestTextDecoration_PropagatedToBlockTakesItsSize(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	outer := sty(func(s *css.Style) {
		s.TextDecoration = css.Underline
		s.TextDecorationColor = lime
		s.TextDecorationSkipInk = css.SkipInkNone
	})
	inner := sty(func(s *css.Style) { s.FontSize = px(40); s.TextDecorationSkipInk = css.SkipInkNone })
	res := runWith(t, doc(el(outer, el(inner, txt(inner, "a")))), Options{Page: page(200, 60), BrowserRules: true})
	got := decoPaths(res, lime)
	if len(got) != 1 || !near(got[0].Height, px(4)) || !near(got[0].Width, px(40)) {
		t.Fatalf("underline %+v, want one 40px wide and 4px thick", got)
	}
}

// CSS Text Decoration 3, 4: a text shadow copies the decorations of the
// text as well as its glyphs, in the shadow's colour.
func TestTextShadow_ShadowsDecorations(t *testing.T) {
	lime, blue := css.Color{G: 1, A: 1}, css.Color{B: 1, A: 1}
	st := sty(func(s *css.Style) {
		s.TextDecoration = css.Underline | css.LineThrough
		s.TextDecorationColor = lime
		s.TextShadow = []css.Shadow{{X: px(2), Y: px(3), Color: blue}}
	})
	res := run(t, doc(el(st, txt(st, "a"))), page(100, 100))
	own, shadow := decoPaths(res, lime), decoPaths(res, blue)
	if len(own) != 2 || len(shadow) != 2 {
		t.Fatalf("decorations %+v, shadows %+v: want an underline and a line-through each", own, shadow)
	}
	for i := range own {
		if !near(shadow[i].X-own[i].X, px(2)) || !near(shadow[i].Y-own[i].Y, px(3)) {
			t.Errorf("shadow %+v of %+v, want it 2px right and 3px down", shadow[i], own[i])
		}
	}
}

// Chromium draws an overline grown up from one pixel below the glyphs' top
// edge, however thick: CSS Text Decoration 4, 2.4 and 2.5 leave its exact
// position to the user agent.
func TestTextDecoration_OverlineGrowsUp(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	st := sty(func(s *css.Style) {
		s.TextDecoration = css.Overline
		s.TextDecorationColor = lime
		s.TextDecorationThickness = css.Pts(px(6))
		s.LineHeight = css.Dimension{Kind: css.Number, Value: 3}
	})
	res := runWith(t, doc(el(st, txt(st, "a"))), Options{Page: page(100, 100), BrowserRules: true})
	got := decoPaths(res, lime)
	// Line height 30px: the Ahem glyph's top, its ascent line, is 10px
	// down.
	if len(got) != 1 || !near(got[0].Y, px(5)) || !near(got[0].Height, px(6)) {
		t.Fatalf("overline %+v, want 6px thick ending at 11px", got)
	}
}

// A wavy line keeps its phase across the runs of its decorating box: with
// [Options.BrowserRules] the runs draw one wave, as Chromium does.
func TestTextDecoration_WavyLineJoinsRuns(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	block := sty(func(s *css.Style) {
		s.TextDecoration = css.Underline
		s.TextDecorationStyle = css.DecorationWavy
		s.TextDecorationColor = lime
		s.TextDecorationSkipInk = css.SkipInkNone
	})
	span := inlineSty()
	res := runWith(t, doc(el(block, txt(block, "aa"), el(span, txt(span, "bb")), txt(block, "cc"))), Options{Page: page(200, 60), BrowserRules: true})
	if got := decoPaths(res, lime); len(got) != 1 || !near(got[0].Width, px(60)) {
		t.Errorf("waves %+v, want one 60px long", got)
	}
}

// TestTextDecoration_ZigzagWave checks that css.Office.ZigzagWave draws a
// wavy underline as one filled strip, from the face's underline position
// down two units of its underline thickness on a 0.72-point grid, across
// the run; without it the wave is a stroke.
func TestTextDecoration_ZigzagWave(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	wavy := func(zigzag bool) *css.Style {
		return sty(func(s *css.Style) {
			s.FontSize = 20
			s.TextDecoration = css.Underline
			s.TextDecorationStyle = css.DecorationWavy
			s.TextDecorationColor = lime
			s.ZigzagWave = zigzag
		})
	}
	st := wavy(true)
	res := runWith(t, doc(el(st, txt(st, "aaaa"))), Options{Page: page(200, 60)})
	f := res.Pages[0]
	var fills, strokes int
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, fr := range fs {
			switch v := fr.(type) {
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Color.G == 1 && v.Fill.Color.R == 0 {
					fills++
				}
				if v.Stroke != nil && v.Stroke.Color.G == 1 && v.Stroke.Color.R == 0 {
					strokes++
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(f.Content)
	got := decoPaths(res, lime)
	if fills != 1 || strokes != 0 || len(got) != 1 {
		t.Fatalf("%d fills, %d strokes, %+v, want one filled strip", fills, strokes, got)
	}
	u := zigzagUnit(got[0].Height / 2)
	if !near(got[0].Height, 2*u) || !near(math.Mod(u, zigzagGrid), 0) && !near(math.Mod(u, zigzagGrid), zigzagGrid) || !near(got[0].Width, 80) {
		t.Errorf("strip %+v, want two units of 0.72-point multiples tall and 80 points long", got[0])
	}
	st = wavy(false)
	res = runWith(t, doc(el(st, txt(st, "aaaa"))), Options{Page: page(200, 60)})
	fills, strokes = 0, 0
	walk(res.Pages[0].Content)
	if fills != 0 || strokes != 1 {
		t.Errorf("%d fills, %d strokes without ZigzagWave, want one stroke", fills, strokes)
	}
}

// TestZigzagUnit checks the unit of a PowerPoint wave for Calibri's
// underline thickness, 134 of 2048 units, at 12, 18, 36 and 54 points:
// 0.72, 1.44, 2.16 and 3.6 points, and one grid step for a hairline.
func TestZigzagUnit(t *testing.T) {
	for _, tt := range []struct{ size, want float64 }{{12, 0.72}, {18, 1.44}, {36, 2.16}, {54, 3.6}} {
		if got := zigzagUnit(tt.size * 134 / 2048); !near(got, tt.want) {
			t.Errorf("unit at %v points %v, want %v", tt.size, got, tt.want)
		}
	}
	if got := zigzagUnit(0.01); !near(got, 0.72) {
		t.Errorf("unit of a hairline %v, want 0.72", got)
	}
}

// CSS Text Decoration 4, 2.10.5: an underline of skip-ink auto or all
// stops short of the glyphs it crosses, by its thickness on each side; one
// of none crosses them.
func TestTextDecoration_SkipInk(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	tests := []struct {
		name   string
		skip   css.SkipInk
		text   string
		width  float64
		office bool
	}{
		// "a a": glyphs at 0-10px and 20-30px, the space between; the
		// underline keeps 1px clear of each glyph.
		{"auto", css.SkipInkAuto, "a a", 8, false},
		{"none", css.SkipInkNone, "a a", 30, false},
		{"auto without BrowserRules", css.SkipInkAuto, "a a", 30, true},
		{"all", css.SkipInkAll, "a a", 8, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(func(s *css.Style) {
				s.TextDecoration = css.Underline
				s.TextDecorationColor = lime
				s.TextDecorationSkipInk = tt.skip
				s.TextUnderlineOffset = css.Pts(px(-3))
				s.TextDecorationThickness = css.Pts(px(1))
			})
			res := runWith(t, doc(el(st, txt(st, tt.text))), Options{Page: page(100, 20), BrowserRules: !tt.office})
			got := decoPaths(res, lime)
			if len(got) != 1 {
				t.Fatalf("%d underline paths, want 1", len(got))
			}
			if !near(got[0].Width, px(tt.width)) {
				t.Errorf("underline %+v, want %vpx wide", got[0], tt.width)
			}
		})
	}
}

// Chromium's skip-ink auto crosses the glyphs of Han, kana and Hangul and
// skips any other, a Latin letter among them included.
func TestIdeographic(t *testing.T) {
	for s, want := range map[string]bool{"漢": true, "かカ": true, "한": true, "ㄅ": true, "a": false, "漢a": false, "ж": false, "": false} {
		if got := ideographic(s); got != want {
			t.Errorf("ideographic(%q) = %v, want %v", s, got, want)
		}
	}
}

// CSS Text Decoration 4, 2.7 and 2.8.1: text-underline-position: under
// sets the underline under the decorating box's descent, one pixel below
// it as Chromium draws it, and from-font at the face's underline
// position; text-underline-offset counts from either.
func TestTextDecoration_UnderlinePosition(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	tests := []struct {
		name   string
		pos    css.UnderlinePosition
		offset float64
		top    float64
	}{
		// Ahem 10px, line height 1: baseline 8px, descent 2px.
		{"auto", 0, 0, 9},
		{"under", css.UnderUnder, 0, 11},
		{"under with offset", css.UnderUnder, 2, 13},
		{"auto with offset", 0, 2, 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(func(s *css.Style) {
				s.TextDecoration = css.Underline
				s.TextDecorationColor = lime
				s.TextDecorationSkipInk = css.SkipInkNone
				s.TextUnderlinePosition = tt.pos
				if tt.offset != 0 {
					s.TextUnderlineOffset = css.Pts(px(tt.offset))
				}
			})
			res := runWith(t, doc(el(st, txt(st, "a"))), Options{Page: page(100, 20), BrowserRules: true})
			if got := decoPaths(res, lime); len(got) != 1 || !near(got[0].Y, px(tt.top)) {
				t.Errorf("underline %+v, want its top at %vpx", got, tt.top)
			}
		})
	}
}

// A line-through whose offset and thickness the style sets
// (css.Style.LineThroughOffset) lies that far above the baseline at that
// thickness, apart from the underline's; a double one adds its second
// line a thickness above.
func TestTextDecoration_LineThroughOffset(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	for _, tt := range []struct {
		name  string
		style css.DecorationStyle
		tops  []float64
	}{
		// Ahem 10px, line height 1: baseline 8px; the line's top 3px
		// above it, 1px thick.
		{"solid", css.DecorationSolid, []float64{5}},
		{"double", css.DecorationDouble, []float64{5, 3}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(func(s *css.Style) {
				s.TextDecoration = css.Underline | css.LineThrough
				s.TextDecorationStyle = tt.style
				s.TextDecorationColor = lime
				s.TextDecorationSkipInk = css.SkipInkNone
				s.TextDecorationThickness = css.Pts(px(2))
				s.TextUnderlineOffset = css.Pts(px(1))
				s.LineThroughOffset = float32(px(3))
				s.LineThroughThickness = float32(px(1))
			})
			res := runWith(t, doc(el(st, txt(st, "a"))), Options{Page: page(100, 20)})
			var tops []float64
			for _, r := range decoPaths(res, lime) {
				if near(r.Height, px(1)) {
					tops = append(tops, r.Y)
				}
			}
			if len(tops) != len(tt.tops) {
				t.Fatalf("%d lines 1px thick at %v, want %d", len(tops), tops, len(tt.tops))
			}
			for i, want := range tt.tops {
				if !near(tops[i], px(want)) && !near(tops[len(tops)-1-i], px(want)) {
					t.Errorf("line-through tops %v, want %vpx", tops, tt.tops)
				}
			}
		})
	}
}

// CSS Text Decoration 3, 2.3 leaves the dash pattern to the user agent:
// under BrowserRules a dashed line takes Blink's, dashes of two
// thicknesses from 3px up with the gap fitted so the line ends on a dash,
// and a line too short for two dashes is solid.
func TestBlinkDashes(t *testing.T) {
	for _, tc := range []struct {
		w, thick  float64
		dash, gap float64
	}{
		{200, 1, 3, 80.0 / 39},
		{200, 4, 8, 4},
		{200, 6, 12, 6.8},
		{200, 8, 16, 7},
		{20, 4, 20.0 / 20 * 8, 20.0 / 20 * 4},
	} {
		got := blinkDashes(px(tc.w), px(tc.thick))
		if len(got) != 2 || !near(got[0], px(tc.dash)) || !near(got[1], px(tc.gap)) {
			t.Errorf("blinkDashes(%vpx, %vpx) = %v, want %vpx and %vpx", tc.w, tc.thick, got, tc.dash, tc.gap)
		}
	}
	if got := blinkDashes(px(10), px(4)); got != nil {
		t.Errorf("blinkDashes(10px, 4px) = %v, want a solid line", got)
	}
}

// Under BrowserRules a wavy underline is Blink's wave: one cubic a
// wavelength of 1 + 2·round(2t + 0.5) pixels, its axis a thickness and a
// pixel and a half below the line's top.
func TestTextDecoration_WavyIsBlinksWave(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	st := sty(func(s *css.Style) {
		s.TextDecoration = css.Underline
		s.TextDecorationStyle = css.DecorationWavy
		s.TextDecorationColor = lime
		s.TextDecorationThickness = css.Pts(px(4))
		s.TextDecorationSkipInk = css.SkipInkNone
	})
	res := runWith(t, doc(el(st, txt(st, "aaaaaaaaaa"))), Options{Page: page(200, 60), BrowserRules: true})
	var curves []typeset.PathOp
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Stroke != nil && v.Stroke.Color == (typeset.Color{G: 1, A: 1}) {
					for _, op := range v.Ops {
						if op.Kind == typeset.CurveTo {
							curves = append(curves, op)
						}
					}
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(res.Pages[0].Content)
	if len(curves) < 2 {
		t.Fatalf("%d curves, want a wave of cubics", len(curves))
	}
	if got := curves[1].P[2].X - curves[0].P[2].X; !near(got, px(19)) {
		t.Errorf("wavelength %v, want 19px", got)
	}
	if got := curves[0].P[0].Y - curves[0].P[2].Y; !near(got, px(13.5)) {
		t.Errorf("control distance %v, want 13.5px", got)
	}
}

// TestTextDecoration_LineThroughIsBlinks pins where a line-through draws
// with [Options.BrowserRules]: two thirds of the whole-pixel ascent below
// the text top, less half the unrounded thickness, rounded to the pixel
// and counted from the baseline.
//
// # Corpus evidence
//
//   - probe, html: gotenberg/gotenberg:9.10.3 Chromium draws 104
//     line-throughs of Liberation Serif and DejaVu Sans at 9 to 60 px on
//     the tops blinkLineThrough returns.
func TestTextDecoration_LineThroughIsBlinks(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	for _, tc := range []struct {
		size, top, thick float64 // px
	}{
		// Ahem's ascent is 0.8 em: 16 px at 20 px, 2/3 of it less 1 px is
		// 9.67, 10 on the grid; at 25 px, 20 px less 1.25 is 12.08, 12.
		{20, 10, 2},
		{25, 12, 2},
		// 13 px: the baseline at 10.4 px, an ascent of 10 px whole, 6.67
		// less 0.65 is 6.02, 6: the line keeps Blink's distance above the
		// baseline.
		{13, 6.4, 1},
	} {
		st := sty(func(s *css.Style) {
			s.FontSize = px(tc.size)
			s.LineHeight = css.Dimension{Kind: css.Number, Value: 1}
			s.TextDecoration = css.LineThrough
			s.TextDecorationColor = lime
		})
		res := runWith(t, doc(el(st, txt(st, "a"))), Options{Page: page(200, 200), BrowserRules: true})
		got := decoPaths(res, lime)
		if len(got) != 1 || !near(got[0].Y, px(tc.top)) || !near(got[0].Height, px(tc.thick)) {
			t.Errorf("%v px: line-through %+v, want %v px thick from %v px", tc.size, got, tc.thick, tc.top)
		}
	}
}

// decoDashes returns the dash arrays of the paths of res's first page
// stroked in c.
func decoDashes(res *Result, c css.Color) [][]float64 {
	want := typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A}
	var out [][]float64
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Stroke != nil && v.Stroke.Color == want {
					out = append(out, v.Stroke.Dash)
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(res.Pages[0].Content)
	return out
}

// TestTextDecoration_OfficeUnderline checks that css.Office.OfficeUnderline
// draws a dotted or dashed underline in its application's pattern: Word's
// in points whatever the thickness, PowerPoint's in units of
// OfficeUnderlineUnit, else of the thickness; an overline keeps the
// decoration style's pattern.
func TestTextDecoration_OfficeUnderline(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	tests := []struct {
		name  string
		style css.DecorationStyle
		kind  css.OfficeUnderline
		unit  float32
		line  css.TextDecoration
		want  []float64
	}{
		{"word dotted", css.DecorationDotted, css.WordDotted, 0, css.Underline, []float64{1.5, 1.5}},
		{"word dotted heavy", css.DecorationDotted, css.WordDotted, 0.5, css.Underline, []float64{1.5, 1.5}},
		{"powerpoint dotted", css.DecorationDotted, css.PowerPointDotted, 0.72, css.Underline, []float64{0.72, 0.72}},
		{"powerpoint dotted of the thickness", css.DecorationDotted, css.PowerPointDotted, 0, css.Underline, []float64{2, 2}},
		{"word dash", css.DecorationDashed, css.WordDash, 0, css.Underline, []float64{4, 2}},
		{"powerpoint dash", css.DecorationDashed, css.PowerPointDash, 2.16, css.Underline, []float64{6.48, 4.32}},
		{"word dash long", css.DecorationDashed, css.WordDashLong, 0, css.Underline, []float64{8, 4}},
		{"powerpoint dash long", css.DecorationDashed, css.PowerPointDashLong, 3.6, css.Underline, []float64{25.2, 14.4}},
		{"word dot dash", css.DecorationDashed, css.WordDotDash, 0, css.Underline, []float64{3, 1, 1, 1}},
		{"powerpoint dot dash", css.DecorationDashed, css.PowerPointDotDash, 2.88, css.Underline, []float64{8.64, 5.76, 2.88, 5.76}},
		{"word dot dot dash", css.DecorationDashed, css.WordDotDotDash, 0, css.Underline, []float64{2.25, 0.75, 0.75, 0.75, 0.75, 0.75}},
		{"powerpoint dot dot dash", css.DecorationDashed, css.PowerPointDotDotDash, 0.72, css.Underline, []float64{2.16, 1.44, 0.72, 1.44, 0.72, 1.44}},
		{"overline", css.DecorationDotted, css.WordDotted, 0, css.Overline, []float64{2, 2}},
		{"none", css.DecorationDotted, css.OfficeUnderlineNone, 0, css.Underline, []float64{2, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(func(s *css.Style) {
				s.FontSize = 20
				s.TextDecoration = tt.line
				s.TextDecorationStyle = tt.style
				s.TextDecorationColor = lime
				s.TextDecorationThickness = css.Pts(2)
				s.TextDecorationSkipInk = css.SkipInkNone
				s.OfficeUnderline = tt.kind
				s.OfficeUnderlineUnit = tt.unit
			})
			res := runWith(t, doc(el(st, txt(st, "aaaa"))), Options{Page: page(200, 60)})
			got := decoDashes(res, lime)
			if len(got) != 1 || len(got[0]) != len(tt.want) {
				t.Fatalf("dash arrays %v, want one of %v", got, tt.want)
			}
			for i := range tt.want {
				if !near(got[0][i], tt.want[i]) {
					t.Fatalf("dash array %v, want %v", got[0], tt.want)
				}
			}
		})
	}
}

// TestTextDecoration_PowerPointWavyDouble checks that a wavy underline of
// css.PowerPointWavyDouble draws as two filled zigzag strips, each 0.72
// points thick zigzagging by the unit less 0.72, the lower one's top at
// the underline's top and the upper one a strip's height above.
func TestTextDecoration_PowerPointWavyDouble(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	for _, tc := range []struct {
		name      string
		unit      float32
		amplitude float64
	}{
		{"Calibri 36", 2.16, 1.44},
		{"Calibri 12", 0.72, 0.72},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sty(func(s *css.Style) {
				s.FontSize = 20
				s.TextDecoration = css.Underline
				s.TextDecorationStyle = css.DecorationWavy
				s.TextDecorationColor = lime
				s.TextDecorationThickness = css.Pts(float64(tc.unit))
				s.TextUnderlineOffset = css.Pts(3)
				s.TextDecorationSkipInk = css.SkipInkNone
				s.ZigzagWave = true
				s.OfficeUnderline = css.PowerPointWavyDouble
				s.OfficeUnderlineUnit = tc.unit
			})
			res := runWith(t, doc(el(st, txt(st, "aaaa"))), Options{Page: page(200, 60)})
			var fills []*typeset.Path
			var walk func([]typeset.Fragment)
			walk = func(fs []typeset.Fragment) {
				for _, fr := range fs {
					switch v := fr.(type) {
					case *typeset.Path:
						if v.Fill != nil && v.Fill.Color.G == 1 && v.Fill.Color.R == 0 {
							fills = append(fills, v)
						}
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(res.Pages[0].Content)
			if len(fills) != 1 {
				t.Fatalf("%d filled paths, want one of two strips", len(fills))
			}
			var tops []float64
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, op := range fills[0].Ops {
				switch op.Kind {
				case typeset.MoveTo:
					tops = append(tops, op.P[0].Y)
					fallthrough
				case typeset.LineTo:
					lo, hi = min(lo, op.P[0].Y), max(hi, op.P[0].Y)
				}
			}
			strip := tc.amplitude + zigzagGrid
			if len(tops) != 2 || !near(tops[1]-tops[0], strip) || !near(hi-lo, 2*strip) {
				t.Errorf("strips starting at %v over %v to %v, want two %v-point strips one above the other", tops, lo, hi, strip)
			}
		})
	}
}

// TestTextDecoration_PowerPointWavy locks PowerPoint's wavy underline
// ([css.PowerPointWavy]): one strip a grid step thick zigzagging by two
// units less a step, over a band of two units that starts half a unit,
// rounded up to the grid, above the single underline's top (the top of
// a wavyDbl's lower strip); and its wavyHeavy ([css.PowerPointWavyHeavy]),
// from the same place.
func TestTextDecoration_PowerPointWavy(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	fills := func(t *testing.T, kind css.OfficeUnderline, unit float32) []*typeset.Path {
		t.Helper()
		st := sty(func(s *css.Style) {
			s.FontSize = 20
			s.TextDecoration = css.Underline
			s.TextDecorationStyle = css.DecorationWavy
			s.TextDecorationColor = lime
			s.TextDecorationThickness = css.Pts(float64(unit))
			s.TextUnderlineOffset = css.Pts(3)
			s.TextDecorationSkipInk = css.SkipInkNone
			s.ZigzagWave = true
			s.OfficeUnderline = kind
			s.OfficeUnderlineUnit = unit
		})
		res := runWith(t, doc(el(st, txt(st, "aaaa"))), Options{Page: page(200, 60)})
		var out []*typeset.Path
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, fr := range fs {
				switch v := fr.(type) {
				case *typeset.Path:
					if v.Fill != nil && v.Fill.Color.G == 1 && v.Fill.Color.R == 0 {
						out = append(out, v)
					}
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(res.Pages[0].Content)
		if len(out) != 1 {
			t.Fatalf("%d filled paths, want one", len(out))
		}
		return out
	}
	for _, tc := range []struct {
		name            string
		unit            float32
		amplitude, lift float64
	}{
		{"Calibri 12", 0.72, 0.72, 0.72},
		{"Calibri 18", 1.44, 2.16, 0.72},
		{"Calibri 36", 2.16, 3.6, 1.44},
		{"Calibri 54", 3.6, 6.48, 2.16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The lower strip of a wavyDbl starts at the single top.
			var single float64
			for _, op := range fills(t, css.PowerPointWavyDouble, tc.unit)[0].Ops {
				if op.Kind == typeset.MoveTo {
					single = op.P[0].Y
				}
			}
			ops := fills(t, css.PowerPointWavy, tc.unit)[0].Ops
			lo, hi := math.Inf(1), math.Inf(-1)
			var moves int
			for _, op := range ops {
				switch op.Kind {
				case typeset.MoveTo:
					moves++
					fallthrough
				case typeset.LineTo:
					lo, hi = min(lo, op.P[0].Y), max(hi, op.P[0].Y)
				}
			}
			first, last := ops[0].P[0], ops[len(ops)-2].P[0]
			if moves != 1 || !near(lo, single-tc.lift) || !near(hi-lo, tc.amplitude+zigzagGrid) || !near(first.X, last.X) || !near(last.Y-first.Y, zigzagGrid) {
				t.Errorf("band %v to %v, strip from %+v to %+v; want a %v strip over %v from %v", lo, hi, first, last, zigzagGrid, tc.amplitude+zigzagGrid, single-tc.lift)
			}
		})
	}
	// wavyHeavy: a strip of half a unit, at least two steps, over a band
	// of two units, at least a step taller, from wavy's band top.
	for _, tc := range []struct {
		name                   string
		unit                   float32
		amplitude, strip, lift float64
	}{
		{"heavy, Calibri 12", 0.72, 0.72, 1.44, 0.72},
		{"heavy, Calibri 18", 1.44, 1.44, 1.44, 0.72},
		{"heavy, Calibri 36", 2.16, 2.88, 1.44, 1.44},
		{"heavy, Calibri 44", 2.88, 4.32, 1.44, 1.44},
		{"heavy, Calibri 54", 3.6, 5.04, 2.16, 2.16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var single float64
			for _, op := range fills(t, css.PowerPointWavyDouble, tc.unit)[0].Ops {
				if op.Kind == typeset.MoveTo {
					single = op.P[0].Y
				}
			}
			ops := fills(t, css.PowerPointWavyHeavy, tc.unit)[0].Ops
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, op := range ops {
				if op.Kind == typeset.MoveTo || op.Kind == typeset.LineTo {
					lo, hi = min(lo, op.P[0].Y), max(hi, op.P[0].Y)
				}
			}
			first, last := ops[0].P[0], ops[len(ops)-2].P[0]
			if !near(lo, single-tc.lift) || !near(hi-lo, tc.amplitude+tc.strip) || !near(first.X, last.X) || !near(last.Y-first.Y, tc.strip) {
				t.Errorf("band %v to %v, strip from %+v to %+v; want a %v strip over %v from %v", lo, hi, first, last, tc.strip, tc.amplitude+tc.strip, single-tc.lift)
			}
		})
	}
}

// TestTextDecoration_OfficeUnderlineLine checks that the underlines of
// inline boxes that touch join into one line under
// css.Office.OfficeUnderlineLine: the pattern runs on from the first
// box's start, which the second box's dash phase states; under
// OfficeLineJoined only boxes of one place and thickness join, and under
// OfficeLineWord boxes of any, at the mean of their tops and thicknesses
// counted by width, on Word's quarter-point grid.
func TestTextDecoration_OfficeUnderlineLine(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	for _, tc := range []struct {
		name         string
		line         css.OfficeUnderlineLine
		offset2      float64
		phase        float64
		thick        float64
		joinedGeomOK bool
	}{
		{"joined", css.OfficeLineJoined, 3, math.Mod(30, 10.8), 2.16, true},
		{"joined, another place", css.OfficeLineJoined, 4, 0, 0, false},
		{"none", css.OfficeLineNone, 3, 0, 0, false},
		// Ahem 10px is 7.5pt a glyph: 30 points of each box at 3 and 5
		// points below the baseline give one line at 4, 2.16 thick
		// rounded to 2.25.
		{"word", css.OfficeLineWord, 5, math.Mod(30, 10.8), 2.25, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := func(offset float64) func(*css.Style) {
				return func(s *css.Style) {
					s.TextDecoration = css.Underline
					s.TextDecorationStyle = css.DecorationDashed
					s.TextDecorationColor = lime
					s.TextDecorationThickness = css.Pts(2.16)
					s.TextUnderlineOffset = css.Pts(offset)
					s.TextDecorationSkipInk = css.SkipInkNone
					s.OfficeUnderline = css.PowerPointDash
					s.OfficeUnderlineUnit = 2.16
					s.OfficeUnderlineLine = tc.line
				}
			}
			a, b := inlineSty(mod(3)), inlineSty(mod(tc.offset2))
			res := runWith(t, doc(el(sty(), el(a, txt(a, "aaaa")), el(b, txt(b, "aaaa")))), Options{Page: page(200, 60)})
			want := typeset.Color{G: 1, A: 1}
			var lines []*typeset.Path
			var walk func([]typeset.Fragment)
			walk = func(fs []typeset.Fragment) {
				for _, f := range fs {
					switch v := f.(type) {
					case *typeset.Path:
						if v.Stroke != nil && v.Stroke.Color == want {
							lines = append(lines, v)
						}
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(res.Pages[0].Content)
			if len(lines) != 2 {
				t.Fatalf("%d lines, want one a box", len(lines))
			}
			if lines[0].Stroke.DashPhase != 0 || !near(lines[1].Stroke.DashPhase, tc.phase) {
				t.Errorf("dash phases %v and %v, want 0 and %v", lines[0].Stroke.DashPhase, lines[1].Stroke.DashPhase, tc.phase)
			}
			if tc.joinedGeomOK {
				for i, l := range lines {
					mid := l.Ops[0].P[0].Y
					if !near(l.Stroke.Width, tc.thick) || !near(mid-l.Stroke.Width/2, lines[0].Ops[0].P[0].Y-lines[0].Stroke.Width/2) {
						t.Errorf("line %d %v thick, its top at %v; want one line %v thick", i, l.Stroke.Width, mid-l.Stroke.Width/2, tc.thick)
					}
				}
			}
		})
	}
}

// TestPowerPointJoin checks the line PowerPoint draws under runs of
// several sizes ([powerPointJoin]) on u03's Calibri runs: the means of
// their single underlines' tops and units, counted by width, on the
// 0.72-point grid, a heavy line a unit above that top and one and a half
// units thick, rounded up when solid and down when dashed.
func TestPowerPointJoin(t *testing.T) {
	mean := func(w []float64, v []float64) float64 {
		var s, n float64
		for i := range w {
			s += w[i] * v[i]
			n += w[i]
		}
		return s / n
	}
	for _, tc := range []struct {
		name             string
		widths, tops, us []float64
		line             css.OfficeUnderlineLine
		style            css.DecorationStyle
		top, thick, unit float64
	}{
		{"sng 28 and 18", []float64{118.6, 70.3}, []float64{2.88, 2.16}, []float64{2.16, 1.44}, css.OfficeLinePowerPoint, css.DecorationSolid, 2.88, 2.16, 2.16},
		{"dash 18 and 28", []float64{76.7, 109.0}, []float64{2.16, 2.88}, []float64{1.44, 2.16}, css.OfficeLinePowerPoint, css.DecorationDashed, 2.88, 2.16, 2.16},
		{"sng 18, 28 and 18", []float64{50.1, 47.4, 43.7}, []float64{2.16, 2.88, 2.16}, []float64{1.44, 2.16, 1.44}, css.OfficeLinePowerPoint, css.DecorationSolid, 2.16, 1.44, 1.44},
		{"sng 28 and 11", []float64{118.6, 88.1}, []float64{2.88, 1.44}, []float64{2.16, 0.72}, css.OfficeLinePowerPoint, css.DecorationSolid, 2.16, 1.44, 1.44},
		{"heavy 28 and 18", []float64{118.6, 70.3}, []float64{2.88, 2.16}, []float64{2.16, 1.44}, css.OfficeLinePowerPointHeavy, css.DecorationSolid, 0.72, 3.6, 2.16},
		{"heavy 18, 28 and 18", []float64{50.1, 47.4, 43.7}, []float64{2.16, 2.88, 2.16}, []float64{1.44, 2.16, 1.44}, css.OfficeLinePowerPointHeavy, css.DecorationSolid, 0.72, 2.16, 1.44},
		{"dashHeavy 28 and 18", []float64{118.6, 70.3}, []float64{2.88, 2.16}, []float64{2.16, 1.44}, css.OfficeLinePowerPointHeavy, css.DecorationDashed, 0.72, 2.88, 2.16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			top, thick, unit := powerPointJoin(mean(tc.widths, tc.tops), mean(tc.widths, tc.us), mean(tc.widths, tc.us), deco{line: tc.line, style: tc.style})
			if !near(top, tc.top) || !near(thick, tc.thick) || !near(float64(unit), tc.unit) {
				t.Errorf("top %v thick %v unit %v, want %v %v %v", top, thick, unit, tc.top, tc.thick, tc.unit)
			}
		})
	}
}

// TestTextDecoration_PowerPointLine checks that inline boxes of one face
// under css.OfficeLinePowerPoint draw one line at the mean of their units
// and tops on PowerPoint's grid, where css.OfficeLineJoined keeps each
// box's own.
func TestTextDecoration_PowerPointLine(t *testing.T) {
	lime := css.Color{G: 1, A: 1}
	for _, tc := range []struct {
		name  string
		line  css.OfficeUnderlineLine
		thick [2]float64
	}{
		// Equal widths: units 2.16 and 0.72 give 1.44; tops 3 and 5 give
		// 4, 4.32 on the grid.
		{"powerpoint", css.OfficeLinePowerPoint, [2]float64{1.44, 1.44}},
		{"joined", css.OfficeLineJoined, [2]float64{2.16, 0.72}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := func(offset, unit float64) func(*css.Style) {
				return func(s *css.Style) {
					s.TextDecoration = css.Underline
					s.TextDecorationColor = lime
					s.TextDecorationThickness = css.Pts(unit)
					s.TextUnderlineOffset = css.Pts(offset)
					s.TextDecorationSkipInk = css.SkipInkNone
					s.OfficeUnderlineUnit = float32(unit)
					s.OfficeUnderlineLine = tc.line
				}
			}
			a, b := inlineSty(mod(3, 2.16)), inlineSty(mod(5, 0.72))
			res := runWith(t, doc(el(sty(), el(a, txt(a, "aaaa")), el(b, txt(b, "aaaa")))), Options{Page: page(200, 60)})
			var base float64
			var lines []*typeset.Path
			var walk func([]typeset.Fragment)
			walk = func(fs []typeset.Fragment) {
				for _, f := range fs {
					switch v := f.(type) {
					case *typeset.Text:
						base = v.Origin.Y
					case *typeset.Path:
						if v.Fill != nil && v.Fill.Color == (typeset.Color{G: 1, A: 1}) {
							lines = append(lines, v)
						}
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(res.Pages[0].Content)
			if len(lines) != 2 {
				t.Fatalf("%d lines, want one a box", len(lines))
			}
			for i, l := range lines {
				lo, hi := math.Inf(1), math.Inf(-1)
				for _, op := range l.Ops {
					if op.Kind != typeset.ClosePath {
						lo, hi = min(lo, op.P[0].Y), max(hi, op.P[0].Y)
					}
				}
				if !near(hi-lo, tc.thick[i]) || tc.line == css.OfficeLinePowerPoint && !near(lo-base, 4.32) {
					t.Errorf("line %d %v below the baseline, %v thick; want %v thick", i, lo-base, hi-lo, tc.thick[i])
				}
			}
		})
	}
}
