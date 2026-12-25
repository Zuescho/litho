package slides

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestText_LinePlacement checks the baselines of PPTX text against the
// pitches Impress prints (p1.pptx and p2.pptx of the measurement decks:
// Arial at 20 and 40 points in a box without insets at 28.35, 28.35), a
// single spaced first baseline where PowerPoint puts it, 19.44 and 38.88
// points below the top ([powerPointSingleAscent]).
func TestText_LinePlacement(t *testing.T) {
	a20 := arial(20)
	two := Paragraph{Runs: []Run{{Text: "Hxg two", Style: a20}, {Break: true, Style: a20}, {Text: "Hxg three", Style: a20}}, Style: a20}
	spaced := func(p Paragraph, before, after float64) Paragraph {
		p.SpaceBefore, p.SpaceAfter = before, after
		return p
	}
	lined := func(p Paragraph, prop, pts float64) Paragraph {
		p.LineSpacing, p.LineSpacingPoints = prop, pts
		return p
	}
	pct := func(p Paragraph, before float64) Paragraph {
		p.SpaceBeforePct = before
		return p
	}
	for _, tc := range []struct {
		name  string
		paras []Paragraph
		want  map[string]float64
	}{
		{"single", []Paragraph{para("Hxg one", a20), two, para("Hxg four", a20)}, map[string]float64{"Hxg one": 47.79, "Hxg two": 71.79, "Hxg three": 95.79, "Hxg four": 119.79}},
		{"forty", []Paragraph{para("Hxg one", arial(40)), para("Hxg four", arial(40))}, map[string]float64{"Hxg one": 67.23, "Hxg four": 115.23}},
		// PowerPoint puts a spaced line's baseline three quarters of it
		// down: 27.36 points at 150% ([powerPointSpacedAscent]).
		{"prop150", []Paragraph{lined(para("A1", a20), 1.5, 0), lined(para("A2", a20), 1.5, 0)}, map[string]float64{"A1": 55.71, "A2": 91.71}},
		// PowerPoint keeps the single line's descent at 80%: 15.12 points
		// down ([powerPointShrinksFromAbove]).
		{"prop80", []Paragraph{lined(para("A1", a20), 0.8, 0), lined(para("A2", a20), 0.8, 0)}, map[string]float64{"A1": 43.47, "A2": 62.67}},
		{"exact30", []Paragraph{lined(para("A1", a20), 0, 30), lined(para("A2", a20), 0, 30)}, map[string]float64{"A1": 50.67, "A2": 80.67}},
		// A closing line break leaves a line as tall as the end mark's
		// size (sd-data/n759180.pptx: 13 points, end mark 5).
		{"closing-break", []Paragraph{{Runs: []Run{{Text: "B0", Style: a20}, {Break: true, Style: a20}}, Style: arial(5)}, para("B1", a20)}, map[string]float64{"B0": 47.79, "B1": 77.79}},
		{"spacing", []Paragraph{spaced(para("P0", a20), 10, 5), spaced(para("P1", a20), 10, 5), spaced(para("P2", a20), 10, 5)}, map[string]float64{"P0": 47.79, "P1": 86.79, "P2": 125.79}},
		// A percentage spacing is a share of the 24-point single line.
		{"spacing-percent", []Paragraph{pct(para("P0", a20), 0.2), pct(para("P1", a20), 0.2), pct(para("P2", a20), 0.2)}, map[string]float64{"P0": 47.79, "P1": 76.59, "P2": 105.39}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := deck(&Slide{Shapes: []*Shape{box(28.35, 28.35, 340, 340, tc.paras...)}})
			pg := convert(t, doc, office.Options{}).Pages[0]
			for s, y := range tc.want {
				r := find(t, pg, s)
				if !near(r.y, y, 0.2) || !near(r.x, 28.35, 0.2) {
					t.Errorf("%s at %.2f, %.2f, want 28.35, %.2f", s, r.x, r.y, y)
				}
			}
		})
	}
}

// TestText_FontLinePlacement checks the baselines of OpenDocument text,
// lines following the faces' metrics and paragraphs spaced by the larger
// of the two spacings, against the numbers Impress prints (m1.fodp and
// m2.fodp of the measurement decks: Liberation Sans 20 in a frame without
// padding at 28.35, 28.35).
func TestText_FontLinePlacement(t *testing.T) {
	ls := RunStyle{Families: []string{"Liberation Sans"}, Size: 20, Color: css.Color{A: 1}}
	spaced := func(p Paragraph, before, after float64) Paragraph {
		p.SpaceBefore, p.SpaceAfter = before, after
		return p
	}
	lined := func(p Paragraph, prop, pts float64) Paragraph {
		p.LineSpacing, p.LineSpacingPoints = prop, pts
		return p
	}
	for _, tc := range []struct {
		name  string
		paras []Paragraph
		want  map[string]float64
	}{
		{"single", []Paragraph{para("P0", ls), para("P1", ls)}, map[string]float64{"P0": 46.46, "P1": 68.77}},
		{"prop150", []Paragraph{lined(para("P0", ls), 1.5, 0), lined(para("P1", ls), 1.5, 0)}, map[string]float64{"P0": 57.6, "P1": 91.05}},
		{"exact30", []Paragraph{lined(para("P0", ls), 0, 30), lined(para("P1", ls), 0, 30)}, map[string]float64{"P0": 54.15, "P1": 84.14}},
		{"max", []Paragraph{spaced(para("P0", ls), 5, 10), spaced(para("P1", ls), 5, 10), spaced(para("P2", ls), 5, 10)}, map[string]float64{"P0": 46.46, "P1": 78.78, "P2": 111.09}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sh := box(28.35, 28.35, 340, 340, tc.paras...)
			sh.Text.FontLineSpacing, sh.Text.MaxParagraphSpacing = true, true
			pg := convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0]
			for s, y := range tc.want {
				if r := find(t, pg, s); !near(r.y, y, 0.2) {
					t.Errorf("%s at %.2f, want %.2f", s, r.y, y)
				}
			}
		})
	}
}

// TestText_DrawnFaceLineHeight checks that an OpenDocument line is as tall
// as the face that draws it: Chinese text in a family the fonts lack is
// drawn in Noto Sans CJK SC, 1.448 em tall, and its lines at 140 %
// proportional spacing stand 1.448 x 20 x 1.4 = 40.54 points apart, as
// Impress spaces sd/tdf153161_FlushToSave.odp; Latin text in Liberation
// Sans keeps that face's 1.117 em.
func TestText_DrawnFaceLineHeight(t *testing.T) {
	cjk := RunStyle{Families: []string{"方正楷体_GBK", "Liberation Sans"}, Size: 20, Lang: "zh-CN", Color: css.Color{A: 1}}
	ls := RunStyle{Families: []string{"Liberation Sans"}, Size: 20, Color: css.Color{A: 1}}
	lined := func(p Paragraph) Paragraph {
		p.LineSpacing = 1.4
		return p
	}
	for _, tc := range []struct {
		name  string
		style RunStyle
		a, b  string
		pitch float64
	}{
		{"cjk", cjk, "早期一", "早期二", float64(1.448 * 20 * 1.4)},
		{"latin", ls, "Hxg0", "Hxg1", float64(1.117 * 20 * 1.4)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sh := box(28.35, 28.35, 340, 340, lined(para(tc.a, tc.style)), lined(para(tc.b, tc.style)))
			sh.Text.FontLineSpacing, sh.Text.MaxParagraphSpacing = true, true
			doc := deck(&Slide{Shapes: []*Shape{sh}})
			doc.Fallback = text.FallbackLibreOffice
			pg := convert(t, doc, office.Options{}).Pages[0]
			a, b := find(t, pg, tc.a), find(t, pg, tc.b)
			if got := b.y - a.y; !near(got, tc.pitch, 0.1) {
				t.Errorf("lines %.2f apart, want %.2f", got, tc.pitch)
			}
		})
	}
}

// TestText_UnwrappedOverflow checks where unwrapped text wider than its
// box sits, as Impress prints sd/tdf113198.pptx (centred, overflowing both
// sides) and sd/tdf104722.pptx (start-aligned, overflowing right): every
// character drawn, the block aligned on the box by its first paragraph.
func TestText_UnwrappedOverflow(t *testing.T) {
	const s = "A line far wider than its box"
	for _, tc := range []struct {
		align css.TextAlign
		want  func(x, w float64) bool
	}{
		{css.AlignLeft, func(x, _ float64) bool { return near(x, 100, 0.2) }},
		{css.AlignCenter, func(x, w float64) bool { return near(x+w/2, 125, 0.5) }},
		{css.AlignRight, func(x, w float64) bool { return near(x+w, 150, 0.5) }},
	} {
		p := para(s, arial(20))
		p.Align = tc.align
		sh := box(100, 100, 50, 30, p)
		sh.Text.Wrap = false
		pg := convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0]
		rs := runs(pg)
		if len(rs) != 1 || rs[0].text != s {
			t.Fatalf("align %d: runs %v, want one line", tc.align, rs)
		}
		b := &builder{ctx: context.Background(), fonts: pinnedFonts(t)}
		w := b.width(s, b.textStyle(&RunStyle{Families: []string{"Arial"}, Size: 20}, 1))
		if !tc.want(rs[0].x, w) {
			t.Errorf("align %d: line at %.2f, %.2f wide", tc.align, rs[0].x, w)
		}
	}
}

// TestText_Clip checks that a clipped body leaves out the lines whose
// baseline falls outside its rectangle, as Impress prints
// sd/style-overflow-behavior-clip.fodp, and cuts the rest at it.
func TestText_Clip(t *testing.T) {
	for _, clip := range []bool{false, true} {
		sh := box(100, 100, 300, 30, para("Kept", arial(20)), para("Gone", arial(20)))
		sh.Text.Clip = clip
		pg := convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0]
		var got []string
		for _, r := range runs(pg) {
			got = append(got, r.text)
		}
		want := 2
		if clip {
			want = 1
		}
		if len(got) != want || got[0] != "Kept" {
			t.Errorf("clip %v: runs %q", clip, got)
		}
		if g, ok := pg.Content[0].(*typeset.Group); clip && (!ok || g.Clip == nil) {
			t.Errorf("clip %v: no clipping group", clip)
		}
	}
}

// TestText_Scripts checks where superscripts and subscripts sit and how
// large they are: an OpenDocument text's moved automatically by its face
// (Liberation Sans 20 up 6.8 and down 1.4, as Impress prints them) at 58%
// of its size, a PresentationML text's by PowerPoint's shifts, 30% up and
// 25% down, at two thirds.
func TestText_Scripts(t *testing.T) {
	for _, tc := range []struct {
		fontLines      bool
		up, down, size float64
	}{
		{true, 6.8, 1.4, 11.6},
		{false, 6, 5, 40.0 / 3},
	} {
		ls := RunStyle{Families: []string{"Liberation Sans"}, Size: 20, Color: css.Color{A: 1}}
		sup, sub := ls, ls
		sup.Script, sub.Script = Superscript, Subscript
		sh := box(100, 100, 400, 200, Paragraph{Runs: []Run{{Text: "Base", Style: ls}, {Text: "Up", Style: sup}}, Style: ls},
			Paragraph{Runs: []Run{{Text: "Base2", Style: ls}, {Text: "Down", Style: sub}}, Style: ls})
		sh.Text.FontLineSpacing = tc.fontLines
		d := deck(&Slide{Shapes: []*Shape{sh}})
		if tc.fontLines {
			d.Fallback = text.FallbackLibreOffice
		}
		pg := convert(t, d, office.Options{}).Pages[0]
		b1, u, b2, d2 := find(t, pg, "Base"), find(t, pg, "Up"), find(t, pg, "Base2"), find(t, pg, "Down")
		if !near(b1.y-u.y, tc.up, 0.05) || !near(d2.y-b2.y, tc.down, 0.05) || !near(u.size, tc.size, 0.01) {
			t.Errorf("font lines %v: up %.2f, down %.2f, size %.2f", tc.fontLines, b1.y-u.y, d2.y-b2.y, u.size)
		}
	}
}

// TestText_DefaultTab checks the default tab stops: an inch apart in
// PresentationML text, half an inch in OpenDocument text, as Impress
// prints a frame without tab stops.
func TestText_DefaultTab(t *testing.T) {
	for _, tc := range []struct {
		fontLines bool
		want      float64
	}{{false, 72}, {true, 36}} {
		sh := box(100, 100, 400, 100, para("0\t1", arial(20)))
		sh.Text.FontLineSpacing = tc.fontLines
		pg := convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0]
		var x1 float64
		for _, r := range runs(pg) {
			if i := strings.Index(r.text, "1"); i >= 0 {
				x1 = r.x
			}
		}
		if !near(x1, 100+tc.want, 0.2) {
			t.Errorf("font lines %v: second digit at %.2f, want %.2f; runs %v", tc.fontLines, x1, 100+tc.want, runs(pg))
		}
	}
}

// TestText_PowerPointKeepsEmoji checks that a line of a PowerPoint
// presentation breaks at the space before a run of emoji, not between two
// of them, as PowerPoint sets "A " and ten emoji in a narrow box, where
// under Impress's fallback the emoji fill the first line.
func TestText_PowerPointKeepsEmoji(t *testing.T) {
	first := func(fallback text.Fallback) int {
		d := deck(&Slide{Shapes: []*Shape{box(100, 100, 120, 300, para("A \U0001F600\U0001F602\U0001F970\U0001F60D", arial(20)))}})
		d.Fallback = fallback
		out := convert(t, d, office.Options{})
		a := find(t, out.Pages[0], "A")
		n := 0
		for _, r := range runs(out.Pages[0]) {
			if near(r.y, a.y, 0.5) {
				for _, c := range r.text {
					if c >= 0x1F300 {
						n++
					}
				}
			}
		}
		return n
	}
	if got := first(text.FallbackFontconfig); got != 0 {
		t.Errorf("%d emoji on the line of A under PowerPoint's rules, want 0", got)
	}
	if got := first(text.FallbackLibreOffice); got == 0 {
		t.Errorf("no emoji on the line of A under Impress's fallback, want some")
	}
}

// TestText_OfficeEmoji checks that an emoji of a PowerPoint presentation
// advances as Segoe UI Emoji's do, 2812 units of 2048, the text after it
// moving with it, where under Impress's fallback it keeps Noto Color
// Emoji's 2550.
func TestText_OfficeEmoji(t *testing.T) {
	span := func(fallback text.Fallback) float64 {
		d := deck(&Slide{Shapes: []*Shape{box(100, 100, 400, 200, para("A\U0001F600B", arial(20)))}})
		d.Fallback = fallback
		out := convert(t, d, office.Options{})
		return find(t, out.Pages[0], "B").x - find(t, out.Pages[0], "A").x
	}
	if got, want := span(text.FallbackFontconfig)-span(text.FallbackLibreOffice), 20*(2812.0-2550)/2048; !near(got, want, 0.05) {
		t.Errorf("B moves %.2f points further under PowerPoint's rules, want %.2f", got, want)
	}
}

// TestText_PowerPointDropsLigatures checks that under PowerPoint's rules
// "fit" in Calibri prints three glyphs, where under Impress's rules the
// face's "fi" ligature prints two.
func TestText_PowerPointDropsLigatures(t *testing.T) {
	glyphs := func(fallback text.Fallback) int {
		st := RunStyle{Families: []string{"Calibri"}, Size: 20, Color: css.Color{A: 1}}
		d := deck(&Slide{Shapes: []*Shape{box(100, 100, 400, 200, para("fit", st))}})
		d.Fallback = fallback
		n := 0
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					n += len(v.Glyphs)
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(convert(t, d, office.Options{}).Pages[0].Content)
		return n
	}
	if got := glyphs(text.FallbackFontconfig); got != 3 {
		t.Errorf("\"fit\" prints %d glyphs under PowerPoint's rules, want 3", got)
	}
	if got := glyphs(text.FallbackLibreOffice); got != 2 {
		t.Errorf("\"fit\" prints %d glyphs under Impress's rules, want 2 (the face's fi ligature)", got)
	}
}

// TestText_PowerPointClampsIndent checks a paragraph whose indent takes
// its first line far left of the box: under PowerPoint's rules the first
// line starts at the box's edge and the second at the 36-point margin;
// under Impress's the margin grows until the first line starts at the
// edge, and the first line takes the whole paragraph.
func TestText_PowerPointClampsIndent(t *testing.T) {
	lines := func(fallback text.Fallback) []run {
		p := para("aaaa bbbb cccc dddd eeee ffff gggg hhhh", arial(20))
		p.MarginLeft, p.Indent = 36, -4000
		d := deck(&Slide{Shapes: []*Shape{box(100, 100, 200, 300, p)}})
		d.Fallback = fallback
		return runs(convert(t, d, office.Options{}).Pages[0])
	}
	if got := lines(text.FallbackFontconfig); len(got) != 3 || !near(got[0].x, 100, 0.01) || !near(got[1].x, 136, 0.01) {
		t.Errorf("PowerPoint: lines %+v, want three, the first at 100, the second at 136", got)
	}
	if got := lines(text.FallbackLibreOffice); len(got) != 1 {
		t.Errorf("Impress: lines %+v, want one", got)
	}
	// A bulleted first line moves right, its bullet at the box's edge and
	// its text as far past it as the indent says; the other lines keep
	// their margin under PowerPoint's rules. Impress pushes the paragraph.
	bulleted := func(fallback text.Fallback) []run {
		p := para("aaaa bbbb cccc dddd eeee ffff gggg hhhh", arial(20))
		p.MarginLeft, p.Indent = 36, -100
		p.Bullet = &Bullet{Kind: BulletChar, Char: "•"}
		d := deck(&Slide{Shapes: []*Shape{box(100, 100, 200, 300, p)}})
		d.Fallback = fallback
		var out []run
		for _, r := range runs(convert(t, d, office.Options{}).Pages[0]) {
			if strings.TrimSpace(r.text) != "•" {
				out = append(out, r)
			}
		}
		return out
	}
	if got := bulleted(text.FallbackFontconfig); len(got) < 2 || !near(got[0].x, 200, 0.01) || !near(got[1].x, 136, 0.01) {
		t.Errorf("PowerPoint: bulleted lines %+v, want the first at 200, the second at 136", got)
	}
	if got := bulleted(text.FallbackLibreOffice); len(got) < 2 || !near(got[1].x, 200, 0.01) {
		t.Errorf("Impress: bulleted lines %+v, want the second at 200", got)
	}
}

// TestText_KeepInWord checks that under PowerPoint's rules a line breaks
// after a closing parenthesis or a solidus only at a space: "(b)+cdef" and
// "b/cdefg" start the second line, where under Impress's rules the line
// breaks after ")" and "/".
func TestText_KeepInWord(t *testing.T) {
	starts := func(fallback text.Fallback, s string) []string {
		d := deck(&Slide{Shapes: []*Shape{box(100, 100, 75, 200, para(s, arial(20)))}})
		d.Fallback = fallback
		var out []string
		for _, r := range runs(convert(t, d, office.Options{}).Pages[0]) {
			out = append(out, strings.TrimSpace(r.text))
		}
		return out
	}
	if got := starts(text.FallbackFontconfig, "Aa (b)+cdefg"); len(got) < 2 || !strings.HasPrefix(got[1], "(b)+") {
		t.Errorf("lines %q under PowerPoint's rules, want the second to start with (b)+", got)
	}
	if got := starts(text.FallbackLibreOffice, "Aa (b)+cdefg"); len(got) < 2 || !strings.HasPrefix(got[1], "+") {
		t.Errorf("lines %q under Impress's rules, want the second to start with +", got)
	}
	if got := starts(text.FallbackFontconfig, "Aa bc/defgh"); len(got) < 2 || !strings.HasPrefix(got[1], "bc/") {
		t.Errorf("lines %q under PowerPoint's rules, want the second to start with bc/", got)
	}
	if got := starts(text.FallbackLibreOffice, "Aa bc/defgh"); len(got) < 2 || !strings.HasPrefix(got[1], "defgh") {
		t.Errorf("lines %q under Impress's rules, want the second to start with defgh", got)
	}
	for _, s := range []string{"Aa bc}defgh", "Aa bc…defgh"} {
		if got := starts(text.FallbackFontconfig, s); len(got) < 2 || !strings.HasPrefix(got[1], "bc") {
			t.Errorf("lines %q under PowerPoint's rules, want the second to start with bc", got)
		}
		if got := starts(text.FallbackLibreOffice, s); len(got) < 2 || !strings.HasPrefix(got[1], "defgh") {
			t.Errorf("lines %q under Impress's rules, want the second to start with defgh", got)
		}
	}
}

// TestText_PowerPointCentresBlock checks that under PowerPoint's rules a
// body anchored at the centre that wraps narrows to its widest line in the
// middle of its rectangle, lines aligned left or right in it, and that an
// unwrapped vertical line longer than its rectangle overflows both ends;
// under Impress's rules the wrapped block keeps the rectangle's width and
// the vertical line overflows past its end.
func TestText_PowerPointCentresBlock(t *testing.T) {
	a20 := arial(20)
	wide := widthOf(t, "bbbbbbbbb", a20)
	wrapped := func(fallback text.Fallback, align css.TextAlign) *typeset.Page {
		p := para("Aa bbbbbbbbb cc", a20)
		p.Align = align
		sh := box(100, 100, 120, 200, p)
		sh.Text.HorizontalAnchor = HorizontalCenter
		d := deck(&Slide{Shapes: []*Shape{sh}})
		d.Fallback = fallback
		return convert(t, d, office.Options{}).Pages[0]
	}
	if wide >= 120 {
		t.Fatalf("the widest line is %v points, want it narrower than the box", wide)
	}
	start := 100 + (120-wide)/2
	if got := find(t, wrapped(text.FallbackFontconfig, css.AlignLeft), "b").x; !near(got, start, 0.5) {
		t.Errorf("left-aligned widest line at %v under PowerPoint's rules, want %v", got, start)
	}
	pg := wrapped(text.FallbackFontconfig, css.AlignRight)
	if got := find(t, pg, "b").x; !near(got, start, 0.5) {
		t.Errorf("right-aligned widest line at %v under PowerPoint's rules, want %v", got, start)
	}
	if got, want := find(t, pg, "cc").x+widthOf(t, "cc", a20), start+wide; !near(got, want, 0.5) {
		t.Errorf("right-aligned last line ends at %v under PowerPoint's rules, want %v", got, want)
	}
	if got := find(t, wrapped(text.FallbackLibreOffice, css.AlignLeft), "b").x; !near(got, 100, 0.5) {
		t.Errorf("left-aligned widest line at %v under Impress's rules, want 100", got)
	}
	vertical := func(fallback text.Fallback) float64 {
		sh := box(100, 100, 50, 50, para("Long line here", a20))
		sh.Text.Wrap, sh.Text.Vertical, sh.Text.HorizontalAnchor = false, css.VerticalRL, HorizontalCenter
		d := deck(&Slide{Shapes: []*Shape{sh}})
		d.Fallback = fallback
		return find(t, convert(t, d, office.Options{}).Pages[0], "Long").y
	}
	long := widthOf(t, "Long line here", a20)
	if got, want := vertical(text.FallbackFontconfig), 100+(50-long)/2; !near(got, want, 0.5) {
		t.Errorf("vertical line starts at %v under PowerPoint's rules, want %v", got, want)
	}
	if got := vertical(text.FallbackLibreOffice); !near(got, 100, 0.5) {
		t.Errorf("vertical line starts at %v under Impress's rules, want 100", got)
	}
}

// TestText_NonNegativeAdvance checks that under PowerPoint's rules a
// spacing of -4000 points, past the cap, sets every glyph of "ABC" where
// the first is, where under Impress's rules the spacing past the cap is
// dropped and the glyphs keep their advances.
func TestText_NonNegativeAdvance(t *testing.T) {
	glyphX := func(fallback text.Fallback) []float64 {
		st := arial(20)
		st.Spacing = -4000
		d := deck(&Slide{Shapes: []*Shape{box(100, 100, 300, 100, para("ABC", st))}})
		d.Fallback = fallback
		var xs []float64
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					for _, g := range v.Glyphs {
						xs = append(xs, v.Origin.X+g.X)
					}
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(convert(t, d, office.Options{}).Pages[0].Content)
		return xs
	}
	if got := glyphX(text.FallbackFontconfig); len(got) != 3 || got[1] != got[0] || got[2] != got[0] {
		t.Errorf("glyphs at %v under PowerPoint's rules, want all three at one place", got)
	}
	if got := glyphX(text.FallbackLibreOffice); len(got) != 3 || !(got[1] > got[0] && got[2] > got[1]) {
		t.Errorf("glyphs at %v under Impress's rules, want them apart", got)
	}
}

// TestText_ClusterAlone checks that under PowerPoint's rules a paragraph
// whose margins leave its lines no room prints one character a line, where
// under Impress's rules each word overflows its line.
func TestText_ClusterAlone(t *testing.T) {
	lines := func(fallback text.Fallback) int {
		p := para("ab cd", arial(20))
		p.MarginRight = 500
		d := deck(&Slide{Shapes: []*Shape{box(100, 100, 200, 400, p)}})
		d.Fallback = fallback
		return len(runs(convert(t, d, office.Options{}).Pages[0]))
	}
	if got := lines(text.FallbackFontconfig); got != 4 {
		t.Errorf("%d lines under PowerPoint's rules, want 4", got)
	}
	if got := lines(text.FallbackLibreOffice); got != 2 {
		t.Errorf("%d lines under Impress's rules, want 2", got)
	}
}

// TestText_EmptyTextRectUnwraps checks that under PowerPoint's rules a
// geometry whose text rectangle has no width sets each paragraph on one
// line, where under Impress's rules its words still break.
func TestText_EmptyTextRectUnwraps(t *testing.T) {
	lines := func(fallback text.Fallback) int {
		sh := box(100, 100, 200, 100, para("ab cd", arial(20)))
		sh.Geometry = &shape.Geometry{Custom: &shape.Custom{Text: &shape.TextBox{}}}
		d := deck(&Slide{Shapes: []*Shape{sh}})
		d.Fallback = fallback
		return len(runs(convert(t, d, office.Options{}).Pages[0]))
	}
	if got := lines(text.FallbackFontconfig); got != 1 {
		t.Errorf("%d lines under PowerPoint's rules, want 1", got)
	}
	if got := lines(text.FallbackLibreOffice); got < 2 {
		t.Errorf("%d lines under Impress's rules, want the words broken", got)
	}
}

// TestText_Highlight checks that a highlighted run paints its text box
// in the highlight's colour behind its glyphs.
func TestText_Highlight(t *testing.T) {
	green := css.Color{G: 1, A: 1}
	st := arial(18)
	st.Highlight = green
	pg := convert(t, deck(&Slide{Shapes: []*Shape{box(0, 0, 300, 100, para("Test", st))}}), office.Options{}).Pages[0]
	var pp []placedPath
	paths(pg.Content, typeset.Identity, &pp)
	for _, p := range pp {
		if p.p.Fill != nil && p.p.Fill.Color == colorOf(green) {
			if b := p.bounds(); b.Height < 18 || b.Height > 22 || b.Width < 30 || b.Width > 40 {
				t.Errorf("highlight %+v, want about 35 by 20", b)
			}
			return
		}
	}
	t.Errorf("no green fill among %d paths", len(pp))
}

// TestText_BodyRotation states that a body's rotation turns its text
// clockwise about the centre of its text rectangle, inside the shape
// (ECMA-376 Part 1, 21.1.2.1.1 bodyPr rot): a quarter turn takes the line's
// start to where the rectangle's centre turns it.
func TestText_BodyRotation(t *testing.T) {
	at := func(rot float64) run {
		sh := box(100, 100, 200, 100, para("Turned", arial(20)))
		sh.Text.Rotation = rot
		return find(t, convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0], "Turned")
	}
	flat, turned := at(0), at(90)
	// About (200, 150), y down: (x, y) goes to (200 - (y - 150), 150 + (x - 200)).
	wx, wy := 200-(flat.y-150), 150+(flat.x-200)
	if !near(turned.x, wx, 0.01) || !near(turned.y, wy, 0.01) {
		t.Errorf("turned line at %.2f,%.2f, want %.2f,%.2f (flat at %.2f,%.2f)", turned.x, turned.y, wx, wy, flat.x, flat.y)
	}
}

// TestText_ImpressFitAscent checks where Impress sets the first line of
// text it shrinks to fit: ten paragraphs of 24-point Liberation Sans 0.3
// cm apart in a frame 20 by 8 cm fit at 70% of their size and 80% of
// their spacing, the first baseline 0.8 times the scaled line height
// below the frame's top (fit-levels.odp printed by Impress: 12.15
// points), where PowerPoint's rules keep the glyphs' ascent.
func TestText_ImpressFitAscent(t *testing.T) {
	ls := RunStyle{Families: []string{"Liberation Sans"}, Size: 24, Color: css.Color{A: 1}}
	for _, tc := range []struct {
		name     string
		fallback text.Fallback
		below    float64
	}{
		{"impress", text.FallbackLibreOffice, 12.15},
		{"powerpoint", text.FallbackFontconfig, 15.19},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paras []Paragraph
			for i := range 10 {
				p := para(fmt.Sprintf("Line%d", i), ls)
				p.SpaceAfter = 8.504
				paras = append(paras, p)
			}
			sh := box(56.69, 56.69, 566.93, 226.77, paras...)
			sh.Text.FontLineSpacing, sh.Text.MaxParagraphSpacing = true, true
			sh.Text.Autofit = AutofitShrink
			doc := deck(&Slide{Shapes: []*Shape{sh}})
			doc.Fallback = tc.fallback
			pg := convert(t, doc, office.Options{}).Pages[0]
			r := find(t, pg, "Line0")
			if !near(r.size, 17, 0.01) || !near(r.y-56.69, tc.below, 0.1) {
				t.Errorf("first line at %.2f points, %.2f below the top, want 17 points %.2f below", r.size, r.y-56.69, tc.below)
			}
		})
	}
}

// TestText_PowerPointSubtractsReduction checks the pitch of lines under a
// saved spacing reduction of 20%: under PowerPoint's rules 90% spacing
// takes 70% of 1.2 sizes and an exact 20 points stays 20; under Impress's
// it takes 72% and 16 points.
func TestText_PowerPointSubtractsReduction(t *testing.T) {
	ls := RunStyle{Families: []string{"Liberation Sans"}, Size: 20, Color: css.Color{A: 1}}
	pitch := func(fallback text.Fallback, prop, exact float64) float64 {
		a, b := para("Aaa", ls), para("Bbb", ls)
		for _, p := range []*Paragraph{&a, &b} {
			p.LineSpacing, p.LineSpacingPoints = prop, exact
		}
		sh := box(50, 50, 400, 300, a, b)
		sh.Text.Autofit, sh.Text.SavedFit, sh.Text.SpacingReduction = AutofitShrink, true, 0.2
		doc := deck(&Slide{Shapes: []*Shape{sh}})
		doc.Fallback = fallback
		pg := convert(t, doc, office.Options{}).Pages[0]
		return find(t, pg, "Bbb").y - find(t, pg, "Aaa").y
	}
	for _, tc := range []struct {
		name        string
		fallback    text.Fallback
		prop, exact float64
		want        float64
	}{
		{"powerpoint 90%", text.FallbackFontconfig, 0.9, 0, 0.7 * 24},
		{"impress 90%", text.FallbackLibreOffice, 0.9, 0, 0.72 * 24},
		{"powerpoint exact", text.FallbackFontconfig, 0, 20, 20},
		{"impress exact", text.FallbackLibreOffice, 0, 20, 16},
	} {
		if got := pitch(tc.fallback, tc.prop, tc.exact); !near(got, tc.want, 0.01) {
			t.Errorf("%s: lines %.2f points apart, want %.2f", tc.name, got, tc.want)
		}
	}
}

// TestText_PowerPointSpacedAscent checks where PowerPoint's rules set the
// baselines of spaced lines, three quarters of each line below its top on
// the 0.72-point grid: Arial 36 at an exact 20 points 15.12 down, though
// its single line is taller; Arial 18 at 150% 24.48 down; a 20-point line
// at 150% and a 44-point line after a break 68.4 apart. Impress puts the
// room a spacing adds above the glyphs.
func TestText_PowerPointSpacedAscent(t *testing.T) {
	lined := func(p Paragraph, prop, pts float64) Paragraph {
		p.LineSpacing, p.LineSpacingPoints = prop, pts
		return p
	}
	mixed := Paragraph{Runs: []Run{{Text: "Small", Style: arial(20)}, {Break: true, Style: arial(20)}, {Text: "Big", Style: arial(44)}}, Style: arial(20)}
	for _, tc := range []struct {
		name     string
		fallback text.Fallback
		p        Paragraph
		word     string
		below    float64
	}{
		{"powerpoint exact", text.FallbackFontconfig, lined(para("Exact", arial(36)), 0, 20), "Exact", 15.12},
		{"powerpoint 150%", text.FallbackFontconfig, lined(para("Half", arial(18)), 1.5, 0), "Half", 24.48},
		{"powerpoint mixed", text.FallbackFontconfig, lined(mixed, 1.5, 0), "Big", 27.36 + 68.4},
		{"impress exact", text.FallbackLibreOffice, lined(para("Exact", arial(36)), 0, 20), "Exact", 36 - 43.2 + 20},
	} {
		doc := deck(&Slide{Shapes: []*Shape{box(28.35, 28.35, 340, 340, tc.p)}})
		doc.Fallback = tc.fallback
		pg := convert(t, doc, office.Options{}).Pages[0]
		if got := find(t, pg, tc.word).y - 28.35; !near(got, tc.below, 0.05) {
			t.Errorf("%s: %s %.2f below the top, want %.2f", tc.name, tc.word, got, tc.below)
		}
	}
}

// TestText_PowerPointKeepsParagraphSpace checks that a saved spacing
// reduction leaves the 12 points before a paragraph whole under
// PowerPoint's rules, single lines of 24 points reduced to 80% and 12
// points apart, and scales it with the lines under Impress's.
func TestText_PowerPointKeepsParagraphSpace(t *testing.T) {
	ls := RunStyle{Families: []string{"Liberation Sans"}, Size: 20, Color: css.Color{A: 1}}
	for _, tc := range []struct {
		name     string
		fallback text.Fallback
		want     float64
	}{
		{"powerpoint", text.FallbackFontconfig, 0.8*24 + 12},
		{"impress", text.FallbackLibreOffice, 0.8 * (24 + 12)},
	} {
		a, b := para("Aaa", ls), para("Bbb", ls)
		b.SpaceBefore = 12
		sh := box(50, 50, 400, 300, a, b)
		sh.Text.Autofit, sh.Text.SavedFit, sh.Text.SpacingReduction = AutofitShrink, true, 0.2
		doc := deck(&Slide{Shapes: []*Shape{sh}})
		doc.Fallback = tc.fallback
		pg := convert(t, doc, office.Options{}).Pages[0]
		if got := find(t, pg, "Bbb").y - find(t, pg, "Aaa").y; !near(got, tc.want, 0.01) {
			t.Errorf("%s: paragraphs %.2f points apart, want %.2f", tc.name, got, tc.want)
		}
	}
}

// TestText_ImpressClosingBreak checks the empty line a closing break
// leaves under Impress's rules: as tall as the break's run, 12 points
// after a 24-point line, the next paragraph's baseline 40.2 points below
// (outline-levels.odp printed by Impress); PowerPoint's rules take the
// end mark's 24 points.
func TestText_ImpressClosingBreak(t *testing.T) {
	ls := func(size float64) RunStyle {
		return RunStyle{Families: []string{"Liberation Sans"}, Size: size, Color: css.Color{A: 1}}
	}
	for _, tc := range []struct {
		name     string
		fallback text.Fallback
		pitch    float64
	}{
		{"impress", text.FallbackLibreOffice, 40.2},
		{"powerpoint", text.FallbackFontconfig, 53.6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Paragraph{Runs: []Run{{Text: "Big", Style: ls(24)}, {Break: true, Style: ls(12)}}, Style: ls(24)}
			sh := box(28.35, 28.35, 340, 340, p, para("Next", ls(24)))
			sh.Text.FontLineSpacing, sh.Text.MaxParagraphSpacing = true, true
			doc := deck(&Slide{Shapes: []*Shape{sh}})
			doc.Fallback = tc.fallback
			pg := convert(t, doc, office.Options{}).Pages[0]
			if got := find(t, pg, "Next").y - find(t, pg, "Big").y; !near(got, tc.pitch, 0.1) {
				t.Errorf("next paragraph %.2f below, want %.2f", got, tc.pitch)
			}
		})
	}
}

// TestText_EastAsianVerticalUpright checks that the runs of a body of
// East Asian vertical text (ECMA-376 Part 1, 20.1.10.83 eaVert; ODF 1.3,
// Part 3, 20.404 tb-rl) set the characters Unicode stands upright (§, ×)
// upright in the turned lines, the Latin ones sideways, and that a body
// whose text turns whole (vert) sets every character sideways.
//
// # Corpus evidence
//
//   - litho/pptx: text-vertical prints in PowerPoint "日本語の縦書き"
//     upright and "Latin text" and "123" sideways in its eaVert and
//     mongolianVert boxes, and every character sideways in its vert box.
//   - litho/odp: cjk-slides prints, through gotenberg/gotenberg:9.10.3,
//     the Japanese of its tb-rl text box upright.
func TestText_EastAsianVerticalUpright(t *testing.T) {
	upright := func(mode css.WritingMode) map[string]bool {
		sh := box(100, 100, 200, 200, para("A§B×", arial(20)))
		sh.Text.Vertical = mode
		got := map[string]bool{}
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					for gi := range v.Glyphs {
						got[v.GlyphText(gi)] = v.Upright
					}
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0].Content)
		return got
	}
	ea := upright(css.VerticalRL)
	for s, want := range map[string]bool{"A": false, "§": true, "B": false, "×": true} {
		if ea[s] != want {
			t.Errorf("eaVert: %q upright %v, want %v", s, ea[s], want)
		}
	}
	for s, up := range upright(css.SidewaysRL) {
		if up {
			t.Errorf("vert: %q upright, want every character sideways", s)
		}
	}
}

// TestText_Stacked stacks every character of a wordArtVert body upright
// in cells of the face's ascent and descent plus 0.2 em (ECMA-376 Part 1,
// 20.1.10.83 wordArtVert, wordArtVertRtl), a word that does not fit its
// column starting the next one: the columns run from the left for
// wordArtVert and from the right for wordArtVertRtl, a cell apart, and a
// body that clips its overflow keeps only the columns that fit whole.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx
//     O14ISOStrict/PowerPoint/vertOverflowEllipsis_bodyPrVertOverflow_VertOverflowEllipsis.pptx:
//     PowerPoint prints "Text will overflow at some point in this shape"
//     in Calibri 18 as six columns from the left, 25.6 points apart, four
//     to six letters each, the seventh column cut at the box.
func TestText_Stacked(t *testing.T) {
	t.Parallel()
	page := func(mode css.WritingMode, clip bool) *typeset.Page {
		sh := box(100, 100, 200, 60, para("AB CD EF", arial(20)))
		sh.Text.Vertical, sh.Text.Stacked, sh.Text.Clip = mode, true, clip
		return convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0]
	}
	// Liberation Sans, Arial's stand-in: 0.905 + 0.212 + 0.2 em at 20.
	const cell = 26.34
	for mode, sign := range map[css.WritingMode]float64{css.VerticalLR: 1, css.VerticalRL: -1} {
		pg := page(mode, false)
		// The runs are placed by their first glyph's origin, half its width
		// left of the column's axis.
		a, c, e := find(t, pg, "A"), find(t, pg, "C"), find(t, pg, "E")
		if !near(c.x-a.x, sign*cell, 1) || !near(e.x-c.x, sign*cell, 1) || !near(a.y, c.y, 0.01) {
			t.Errorf("%v: columns at %v, %v and %v, want %v apart", mode, a.x, c.x, e.x, sign*cell)
		}
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					if !v.Upright && strings.TrimSpace(v.GlyphText(0)) != "" {
						t.Errorf("%v: %q not upright", mode, v.GlyphText(0))
					}
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(pg.Content)
	}
	// A box 60 points wide holds two columns whole, not a third.
	sh := box(100, 100, 60, 60, para("AB CD EF GH", arial(20)))
	sh.Text.Vertical, sh.Text.Stacked, sh.Text.Clip = css.VerticalLR, true, true
	pg := convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0]
	var text strings.Builder
	for _, r := range runs(pg) {
		text.WriteString(r.text)
	}
	if got := strings.Join(strings.Fields(text.String()), ""); got != "ABCD" {
		t.Errorf("clipped stacked text draws %q, want the two columns that fit", got)
	}
}

// TestText_ColumnsRightToLeft locks the order of a body's columns from
// the right: the first column is the right one, and a paragraph that is
// not right to left keeps its full stop at the right of its words.
//
// # Corpus evidence
//
//   - probe, pptx: pptbidi5-languages.pptx, printed by PowerPoint for the
//     web, lays the left-to-right paragraphs of a two-column body whose
//     bodyPr says rtlCol="1" in its right column, each from the left:
//     "abc: " at the line's left, a he-IL run "05/12/2026 15:47" after
//     it as "15:47 05/12/2026".
//   - litho/pptx: text-columns prints the en-US paragraphs of its rtlCol
//     box from the right column on, "ut aliquip ex ea commodo
//     consequat." with its full stop at the right.
func TestText_ColumnsRightToLeft(t *testing.T) {
	a20 := arial(20)
	p := para("abc.", a20)
	sh := box(100, 100, 400, 100, p)
	sh.Text.Columns, sh.Text.ColumnsRightToLeft = 2, true
	pg := convert(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Pages[0]
	var abc, stop float64
	for _, r := range runs(pg) {
		if i := strings.Index(r.text, "abc"); i >= 0 {
			abc = r.x
		}
		if i := strings.Index(r.text, "."); i >= 0 {
			stop = r.x + float64(i)
		}
	}
	if abc < 300 {
		t.Errorf("abc at %v, want it in the right column, from 300", abc)
	}
	if stop <= abc {
		t.Errorf("full stop at %v, abc at %v: want the full stop at the right", stop, abc)
	}
}

// TestText_ImpressFieldPitch locks the pitch of the lines a wrapped
// hyperlink continues on in an OpenDocument body: the line's ascent
// below the line before, where the lines after it keep the face's
// ascent plus descent; a PresentationML body keeps one pitch throughout.
// With FieldBreakLine the break after the wrapped hyperlink adds an empty
// line, and none after a hyperlink on one line. The pitches are Impress's
// print of the same box (probe, odp; see impressFieldPitch and the ODP
// reader's ignoresFieldBreak).
// TestText_RunLines locks the height of each line of a paragraph to the
// text on it: a line of small text after a line of large text is a small
// line, the empty line two breaks leave takes the size of the second.
//
// # Corpus evidence
//
//   - probe, odp: through gotenberg/gotenberg:9.10.3, Liberation Sans 14
//     and 36 point lines step 15.8, 35.6 and 20.4 points single spaced,
//     34.0, 29.4 and 38.6 at a fixed 1.2 cm; 20 point text, a 20 and a 44
//     point break and 44 point text step 93.2 points, a 44 and a 20 point
//     break 66.3.
func TestText_RunLines(t *testing.T) {
	sized := func(sz float64) RunStyle {
		return RunStyle{Families: []string{"Liberation Sans"}, Size: sz, Color: css.Color{A: 1}}
	}
	text := func(s string, sz float64) Run { return Run{Text: s, Style: sized(sz)} }
	brk := func(sz float64) Run { return Run{Break: true, Style: sized(sz)} }
	mixed := []Run{text("small", 14), brk(14), text("BIG", 36), brk(36), text("small", 14)}
	for _, tc := range []struct {
		name  string
		odf   bool
		fixed float64
		runs  []Run
		want  []float64
	}{
		{"odp mixed", true, 0, mixed, []float64{35.55, 20.30}},
		{"odp fixed", true, 34.02, mixed, []float64{29.36, 38.68}},
		// Each PowerPoint line splits at its own size ([powerPointSingleAscent]):
		// 13.68 and 3.12 points at 14 points, 35.28 and 7.92 at 36.
		{"pptx mixed", false, 0, mixed, []float64{38.4, 21.6}},
		{"odp empty line of the second break", true, 0, []Run{text("twenty", 20), brk(20), brk(44), text("FORTY", 44)}, []float64{93.2}},
		{"odp empty line of a small break", true, 0, []Run{text("twenty", 20), brk(44), brk(20), text("FORTY", 44)}, []float64{66.4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Paragraph{Style: sized(14), Runs: tc.runs, LineSpacingPoints: tc.fixed}
			sh := box(28.35, 28.35, 500, 300, p)
			sh.Text.FontLineSpacing, sh.Text.MaxParagraphSpacing = tc.odf, tc.odf
			doc := deck(&Slide{Shapes: []*Shape{sh}})
			pg := convert(t, doc, office.Options{}).Pages[0]
			var ys []float64
			for _, r := range runs(pg) {
				if len(ys) == 0 || !near(r.y, ys[len(ys)-1], 0.5) {
					ys = append(ys, r.y)
				}
			}
			if len(ys) != len(tc.want)+1 {
				t.Fatalf("%d lines, want %d", len(ys), len(tc.want)+1)
			}
			for i, w := range tc.want {
				if got := ys[i+1] - ys[i]; !near(got, w, 0.1) {
					t.Errorf("line %d stands %.2f below line %d, want %.2f", i+2, got, i+1, w)
				}
			}
		})
	}
}

func TestText_ImpressFieldPitch(t *testing.T) {
	ls := RunStyle{Families: []string{"Liberation Sans"}, Size: 44, Color: css.Color{A: 1}}
	const long, short = "Some multi line hyperlink/field", "Short"
	for _, tc := range []struct {
		name       string
		link       string
		odf, empty bool
		want       []float64
	}{
		{"odp", long, true, false, []float64{39.83, 49.16, 49.16}},
		{"odp empty line", long, true, true, []float64{39.83, 98.32, 49.16}},
		{"odp one line", short, true, true, []float64{49.16, 49.16}},
		{"pptx", long, false, false, []float64{52.8, 52.8, 52.8}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Paragraph{Style: ls, Runs: []Run{
				{Text: tc.link, Href: "https://example.org/", Style: ls},
				{Break: true, Style: ls},
				{Text: "text that follows after a linebreak", Style: ls},
			}}
			sh := box(28.35, 28.35, 325.24, 300, p)
			sh.Text.FontLineSpacing, sh.Text.MaxParagraphSpacing = tc.odf, tc.odf
			sh.Text.FieldBreakLine = tc.empty
			doc := deck(&Slide{Shapes: []*Shape{sh}})
			pg := convert(t, doc, office.Options{}).Pages[0]
			var ys []float64
			for _, r := range runs(pg) {
				if len(ys) == 0 || !near(r.y, ys[len(ys)-1], 0.5) {
					ys = append(ys, r.y)
				}
			}
			if len(ys) != len(tc.want)+1 {
				t.Fatalf("%d lines, want %d", len(ys), len(tc.want)+1)
			}
			for i, w := range tc.want {
				if got := ys[i+1] - ys[i]; !near(got, w, 0.1) {
					t.Errorf("line %d stands %.2f below line %d, want %.2f", i+2, got, i+1, w)
				}
			}
		})
	}
}

// TestText_ImpressTurnsBlock checks that under Impress's rules a block of
// text turned a quarter turn, centred by its text area's horizontal
// anchor, sits in the middle of its lines' length, the bottom to top text
// as the top to bottom.
func TestText_ImpressTurnsBlock(t *testing.T) {
	for _, mode := range []css.WritingMode{css.SidewaysLR, css.SidewaysRL} {
		sh := box(28.35, 28.35, 100, 300, para("Short", arial(20)))
		sh.Text.Vertical, sh.Text.HorizontalAnchor = mode, HorizontalCenter
		doc := deck(&Slide{Shapes: []*Shape{sh}})
		doc.Fallback = text.FallbackLibreOffice
		pg := convert(t, doc, office.Options{}).Pages[0]
		r := find(t, pg, "Short")
		// The run's origin is its first glyph's: from the middle, half
		// the word's length toward the lines' start.
		mid := 28.35 + 150.0
		if d := r.y - mid; d < -40 || d > 40 || near(r.y, 28.35, 1) || near(r.y, 328.35, 1) {
			t.Errorf("writing mode %v: run starts at y %.2f, want near the middle %.2f", mode, r.y, mid)
		}
	}
}

// TestText_PowerPointSingleAscent checks the first baseline of a single
// spaced body under PowerPoint's rules: the 1.2-size line split in the
// proportion of the face's ascent to its descent, on a hundredth of an
// inch below the box's top (Calibri 0.936 em, Arial 0.972 em, Verdana
// 1.008 em, as PowerPoint prints them); Impress's rules put it the size
// below.
func TestText_PowerPointSingleAscent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		family   string
		size     float64
		fallback text.Fallback
		want     float64
	}{
		{"calibri 12", "Calibri", 12, text.FallbackFontconfig, 11.52},
		{"calibri 18", "Calibri", 18, text.FallbackFontconfig, 16.56},
		{"calibri 20", "Calibri", 20, text.FallbackFontconfig, 18.72},
		{"calibri 32", "Calibri", 32, text.FallbackFontconfig, 30.24},
		{"arial 18", "Arial", 18, text.FallbackFontconfig, 17.28},
		// Verdana's own shares, not those of the face drawing it.
		{"verdana 20", "Verdana", 20, text.FallbackFontconfig, 20.16},
		// Faces litho draws in Noto Sans, split as the faces PowerPoint
		// prints them in.
		{"lucida sans unicode 27", "Lucida Sans Unicode", 27, text.FallbackFontconfig, 23.04},
		{"tahoma 11", "Tahoma", 11, text.FallbackFontconfig, 10.8},
		{"impress calibri 18", "Calibri", 18, text.FallbackLibreOffice, 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := RunStyle{Families: []string{tc.family}, Size: tc.size, Color: css.Color{A: 1}}
			doc := deck(&Slide{Shapes: []*Shape{box(50, 50, 400, 300, para("Haxg", st))}})
			doc.Fallback = tc.fallback
			pg := convert(t, doc, office.Options{}).Pages[0]
			if got := find(t, pg, "Haxg").y - 50; !near(got, tc.want, 0.005) {
				t.Errorf("first baseline %.3f below the top, want %.3f", got, tc.want)
			}
		})
	}
}

// TestText_PowerPointShrinksFromAbove checks the first baseline of a body
// spaced under 100% under PowerPoint's rules: the single line's descent
// kept, the baseline no higher than the face's typographic share of the
// line, on a hundredth of an inch (Calibri 28 at 90% 32 steps down, Arial
// 24 at 93% 30, Calibri 18 under a 20% reduction 18, Calibri 12 at 50% 8,
// as PowerPoint prints them); Impress's rules put it at four fifths of
// the line.
func TestText_PowerPointShrinksFromAbove(t *testing.T) {
	for _, tc := range []struct {
		name      string
		family    string
		size      float64
		prop, red float64
		fallback  text.Fallback
		want      float64
	}{
		{"calibri 28 at 90%", "Calibri", 28, 0.9, 0, text.FallbackFontconfig, 23.04},
		{"arial 24 at 93%", "Arial", 24, 0.93, 0, text.FallbackFontconfig, 21.6},
		{"calibri 18 reduced by 20%", "Calibri", 18, 1, 0.2, text.FallbackFontconfig, 12.96},
		{"calibri 12 at 50%", "Calibri", 12, 0.5, 0, text.FallbackFontconfig, 5.76},
		// Helvetica prints in Arial, whatever face draws it.
		{"helvetica 36 at 90%", "Helvetica", 36, 0.9, 0, text.FallbackFontconfig, 30.96},
		{"impress calibri 28 at 90%", "Calibri", 28, 0.9, 0, text.FallbackLibreOffice, 24.192},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := RunStyle{Families: []string{tc.family}, Size: tc.size, Color: css.Color{A: 1}}
			p := para("Haxg", st)
			p.LineSpacing = tc.prop
			sh := box(50, 50, 400, 300, p)
			if tc.red > 0 {
				sh.Text.Autofit, sh.Text.SavedFit, sh.Text.SpacingReduction = AutofitShrink, true, tc.red
			}
			doc := deck(&Slide{Shapes: []*Shape{sh}})
			doc.Fallback = tc.fallback
			pg := convert(t, doc, office.Options{}).Pages[0]
			if got := find(t, pg, "Haxg").y - 50; !near(got, tc.want, 0.005) {
				t.Errorf("first baseline %.3f below the top, want %.3f", got, tc.want)
			}
		})
	}
}

// TestText_PowerPointAlignsFontAscent checks the first baseline of a
// single spaced line aligned at the top, the centre or the bottom under
// PowerPoint's rules: Calibri's ascent, 0.952 em, on a hundredth of an
// inch (24 steps at 18 points, as PowerPoint prints the four fontAlgn
// decks), where a line aligned on its baselines splits at 23.
func TestText_PowerPointAlignsFontAscent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		align    FontAlign
		fallback text.Fallback
		want     float64
	}{
		{"top", FontAlignTop, text.FallbackFontconfig, 17.28},
		{"centre", FontAlignCenter, text.FallbackFontconfig, 17.28},
		{"bottom", FontAlignBottom, text.FallbackFontconfig, 17.28},
		{"base", FontAlignBase, text.FallbackFontconfig, 16.56},
		{"auto", FontAlignAuto, text.FallbackFontconfig, 16.56},
		{"impress top", FontAlignTop, text.FallbackLibreOffice, 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := RunStyle{Families: []string{"Calibri"}, Size: 18, Color: css.Color{A: 1}}
			p := para("Haxg", st)
			p.FontAlign = tc.align
			doc := deck(&Slide{Shapes: []*Shape{box(50, 50, 400, 300, p)}})
			doc.Fallback = tc.fallback
			pg := convert(t, doc, office.Options{}).Pages[0]
			if got := find(t, pg, "Haxg").y - 50; !near(got, tc.want, 0.005) {
				t.Errorf("first baseline %.3f below the top, want %.3f", got, tc.want)
			}
		})
	}
}

// TestBuilder_GivesBackWhatItMeasures checks that the measures of a
// slide's text, whose script changes at every character, keep no charge
// for the paragraphs they shape and drop: a run's width, a body's widest
// paragraph and the metrics of the runs a line draws. The fonts they draw
// with stay charged, once.
func TestBuilder_GivesBackWhatItMeasures(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	b := &builder{ctx: ctx, fonts: pinnedFonts(t), doc: &Document{}, metrics: map[string]faceEntry{}}
	rs := arial(20)
	ts := b.textStyle(&rs, 1)
	measure := func(s string) int64 {
		b.width(s, ts)
		b.contentWidth(&TextBody{Paragraphs: []Paragraph{para(s+"b", rs)}}, noFit, false)
		b.measureDrawn([]Run{{Text: s + "c", Style: rs}}, ts, 1)
		return mem.Held()
	}
	faces := measure("a中1あ")
	if held := measure(strings.Repeat("a中1あ", 200)); held != faces {
		t.Errorf("measuring the text left %d bytes charged past the fonts' %d", held-faces, faces)
	}
}
