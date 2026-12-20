package slides

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestText_Bullets checks bullets and numbers against the places Impress
// gives them (p2.pptx and p6.pptx of the measurement decks: Arial 20 in a
// box at 28.35, 28.35), under Impress's bullet rules, the lines on
// PowerPoint's single spaced baselines ([powerPointSingleAscent]).
func TestText_Bullets(t *testing.T) {
	a20 := arial(20)
	bul := func(s string, ml, ind float64, b *Bullet) Paragraph {
		p := para(s, a20)
		p.MarginLeft, p.Indent, p.Bullet = ml, ind, b
		return p
	}
	dot := func() *Bullet { return &Bullet{Kind: BulletChar, Char: "•", Families: []string{"Arial"}} }
	num := func(f string, start int) *Bullet { return &Bullet{Kind: BulletNumber, Format: f, StartAt: start} }
	centred := bul("Centred", 36, -36, dot())
	centred.Align = css.AlignCenter
	sub := bul("Sub", 72, -36, num("alphaLcParenR", 0))
	sub.Level = 1
	for _, tc := range []struct {
		name  string
		paras []Paragraph
		want  [][3]any
	}{
		{
			"hanging",
			[]Paragraph{bul("One", 36, -36, dot()), bul("Two", 72, -18, dot()), bul("Four", 10, -36, dot())},
			[][3]any{{"•", 28.35, 47.2}, {"One", 64.35, 47.79}, {"•", 82.35, 71.2}, {"Two", 100.35, 71.79}, {"•", 28.35, 95.2}, {"Four", 64.35, 95.79}},
		},
		{
			"indents",
			[]Paragraph{bul("Three", 36, 0, dot()), bul("Four", 36, 10, dot()), centred},
			[][3]any{{"•", 64.35, 47.2}, {"Three", 71.35, 47.79}, {"Four", 74.35, 71.79}, {"•", 124.7, 95.2}, {"Centred", 160.7, 95.79}},
		},
		{
			"numbers",
			[]Paragraph{bul("N1", 36, -36, num("arabicPeriod", 0)), bul("N2", 36, -36, num("arabicPeriod", 0)), sub, bul("N3", 36, -36, num("arabicPeriod", 0)), bul("R", 36, -36, num("romanUcPeriod", 4))},
			[][3]any{{"1.", 28.35, 47.79}, {"2.", 28.35, 71.79}, {"a)", 64.35, 95.79}, {"3.", 28.35, 119.79}, {"IV.", 28.35, 143.79}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := deck(&Slide{Shapes: []*Shape{box(28.35, 28.35, 300, 300, tc.paras...)}})
			doc.ImpressBullets = true
			pg := convert(t, doc, office.Options{}).Pages[0]
			rs := runs(pg)
			for _, w := range tc.want {
				ok := false
				for _, r := range rs {
					if r.text == w[0].(string) && near(r.x, w[1].(float64), 0.3) && near(r.y, w[2].(float64), 0.3) {
						ok = true
					}
				}
				if !ok {
					t.Errorf("no %q at %v, %v in %v", w[0], w[1], w[2], rs)
				}
			}
		})
	}
}

// TestText_PowerPointBullets locks how PowerPoint sets a character
// bullet: on its line's baseline, and, for a symbol font's code drawn in
// a face that stands in for it, at Office's advance, so that the text
// after a bullet wider than its indent starts where PowerPoint starts it
// and reads apart from the bullet where PowerPoint's reads apart.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/n83889.pptx sets its Wingdings 0xA7 bullets at
//     18.025 points on their lines' baselines, 8.26 points wide, the text
//     joined to them; sd/presLeftAlign.pptx sets an Arial bullet on its
//     line's baseline, 8.15 points before its text.
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/O12_templates
//     Stafftrain_TP10167128.potx sets its Wingdings 2 0x97 bullets at
//     22.35 points, 12.38 points wide, the text 8.55 points after them,
//     where OpenSymbol's glyph for the code advances a whole em.
func TestText_PowerPointBullets(t *testing.T) {
	p := para("One", arial(20))
	p.MarginLeft, p.Indent = 36, -36
	p.Bullet = &Bullet{Kind: BulletChar, Char: "•", Families: []string{"Arial"}}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{box(28.35, 28.35, 300, 300, p)}}), office.Options{}).Pages[0]
	if b, one := find(t, pg, "•"), find(t, pg, "One"); !near(b.y, one.y, 0.01) || !near(b.x, 28.35, 0.3) || !near(one.x, 64.35, 0.3) {
		t.Errorf("bullet at %.2f, %.2f, text at %.2f, %.2f; want both on the baseline", b.x, b.y, one.x, one.y)
	}

	// A Wingdings 2 0x97 at 28 points: Office advances it 0.554 em,
	// 15.51 points, and the text, the bullet wider than its indent of 10
	// points, starts there.
	p = para("Two", arial(28))
	p.MarginLeft, p.Indent = 10, -10
	p.Bullet = &Bullet{Kind: BulletChar, Char: "\uf097", Families: []string{"Wingdings 2"}}
	pg = convert(t, deck(&Slide{Shapes: []*Shape{box(0, 0, 300, 300, p)}}), office.Options{}).Pages[0]
	if two := find(t, pg, "Two"); !near(two.x, 15.51, 0.05) {
		t.Errorf("text at %.2f, want 15.51 past the bullet's start", two.x)
	}
	var lbl *typeset.Text
	var glyph *typeset.Path
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Text:
				if v.Parent != nil && v.Parent.Role == "Lbl" {
					lbl = v
				}
			case *typeset.Path:
				if v.Parent == nil && v.Fill != nil && lbl == nil {
					glyph = v
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(pg.Content)
	if lbl == nil || !lbl.Invisible || glyph == nil {
		t.Fatalf("bullet text %+v, glyph %v; want invisible text over the glyph's outline", lbl, glyph)
	}
	// OpenSymbol's glyph advances 1 em: the text reads 0.554 of it.
	if !near(lbl.HScale, 0.554, 0.002) {
		t.Errorf("bullet text scaled by %.3f, want 0.554", lbl.HScale)
	}
}

// TestText_PowerPointPictureBullet checks a picture bullet under
// PowerPoint's rules: seven tenths of the text size tall in whole
// hundredths of an inch, standing on the line's baseline.
func TestText_PowerPointPictureBullet(t *testing.T) {
	p := para("One", arial(20))
	p.MarginLeft, p.Indent = 36, -36
	p.Bullet = &Bullet{Kind: BulletPicture, Picture: tinyPicture(t)}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{box(28.35, 28.35, 300, 300, p)}}), office.Options{}).Pages[0]
	var img typeset.Rect
	var walk func([]typeset.Fragment, typeset.Matrix)
	walk = func(fs []typeset.Fragment, m typeset.Matrix) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Image:
				x0, y0 := apply(m, v.Rect.X, v.Rect.Y)
				x1, y1 := apply(m, v.Rect.X+v.Rect.Width, v.Rect.Y+v.Rect.Height)
				img = typeset.Rect{X: min(x0, x1), Y: min(y0, y1), Width: math.Abs(x1 - x0), Height: math.Abs(y1 - y0)}
			case *typeset.Group:
				tr := v.Transform
				if tr == (typeset.Matrix{}) {
					tr = typeset.Identity
				}
				walk(v.Content, then(tr, m))
			}
		}
	}
	walk(pg.Content, typeset.Identity)
	one := find(t, pg, "One")
	if !near(img.Height, 13.68, 0.01) || !near(img.Width, 13.68, 0.01) || !near(img.Y+img.Height, one.y, 0.05) || !near(img.X, 28.35, 0.3) {
		t.Errorf("bullet at %+v, text baseline %.2f; want 13.68 square on the baseline", img, one.y)
	}
}

func TestFormatNumber(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		format string
		n      int
		want   string
		ok     bool
	}{
		{"arabicPeriod", 3, "3.", true},
		{"arabicParenR", 12, "12)", true},
		{"arabicParenBoth", 1, "(1)", true},
		{"alphaLcPeriod", 28, "bb.", true},
		{"alphaUcParenR", 1, "A)", true},
		{"romanLcPeriod", 9, "ix.", true},
		{"romanUcPlain", 2024, "MMXXIV", true},
		{"hebrew2Minus", 4, "ד-", true},
		{"hebrew2Minus", 23, "תא-", true},
		{"thaiAlphaPeriod", 1000, "ฒฒฒฒฒฒ.", false},
		{"arabic1Minus", 4, "ث-", true},
		{"arabic2Minus", 4, "د-", true},
		{"thaiAlphaParenBoth", 4, "(ง)", true},
		{"thaiNumParenR", 14, "๑๔)", true},
		{"hindiAlphaPeriod", 4, "ई.", true},
		{"hindiAlpha1Period", 4, "घ.", true},
		{"hindiNumPeriod", 4, "४.", true},
		{"circleNumDbPlain", 4, "④", true},
		{"circleNumDbPlain", 11, "⑪", true},
		{"circleNumDbPlain", 21, "21", true},
		{"arabicDbPeriod", 4, "４．", true},
		{"arabicDbPlain", 12, "１２", true},
		{"ea1ChsPeriod", 4, "四.", true},
		{"ea1ChtPlain", 1, "一", true},
		{"ea1JpnChsDbPeriod", 4, "四．", true},
		{"ea1JpnKorPeriod", 9, "九.", true},
		{"ea1JpnKorPeriod", 10, "一○.", true},
		{"ea1ChtPlain", 20, "二○", true},
		{"circleNumWdBlackPlain", 11, "\uf08c", true},
		{"unknownScheme", 2, "2.", false},
	} {
		if got, ok := formatNumber(tc.format, tc.n); got != tc.want || ok != tc.ok {
			t.Errorf("formatNumber(%q, %d) = %q, %v; want %q, %v", tc.format, tc.n, got, ok, tc.want, tc.ok)
		}
	}
}

// TestText_SymbolBulletText checks that a recoded bullet draws OpenSymbol's
// glyph and reads as the Unicode character PowerPoint writes for it,
// whether the file writes the code or its private-use character, or as
// that private-use character under Impress's rules or where PowerPoint
// names no character (sd/bulletColor.pptx: a Wingdings "q").
func TestText_SymbolBulletText(t *testing.T) {
	for _, tc := range []struct {
		impress            bool
		char, family, text string
		name               string
	}{
		{false, "q", "Wingdings", "\u2751", "\u2751"},
		{false, "\uf071", "Wingdings", "\u2751", "\u2751"},
		{true, "q", "Wingdings", "\uf071", ""},
		{false, "q", "Wingdings 2", "\uf071", ""},
		{false, "n", "Wingdings", "\u25fc", "\u25fc"},
		{false, "\uf0fc", "Wingdings", "\u2713", "\u2713"},
		{false, "\u00d8", "Wingdings", "\u27a2", "\u27a2"},
		{false, "\uf0a8", "Wingdings", "\uf0a8", ""},
		{false, "\uf0b7", "Symbol", "\u2022", "\u2022"},
		{false, "\uf075", "Wingdings", "\u25c6", "\u25c6"},
	} {
		p := para("aaa", arial(18))
		p.MarginLeft, p.Indent = 18, -18
		p.Bullet = &Bullet{Kind: BulletChar, Char: tc.char, Families: []string{tc.family}}
		doc := deck(&Slide{Shapes: []*Shape{box(10, 10, 300, 100, p)}})
		doc.ImpressBullets = tc.impress
		out := convert(t, doc, office.Options{})
		pg := out.Pages[0]
		find(t, pg, tc.text)
		find(t, pg, "aaa")
		// Its Lbl reads as a character a reader can name, not the
		// private-use code.
		var lbl *typeset.StructElem
		var walk func(*typeset.StructElem)
		walk = func(e *typeset.StructElem) {
			if e.Role == "Lbl" && lbl == nil {
				lbl = e
			}
			for _, k := range e.Kids {
				walk(k)
			}
		}
		walk(out.Structure)
		if lbl == nil || lbl.ActualText == "" || []rune(lbl.ActualText)[0] >= 0xe000 && []rune(lbl.ActualText)[0] <= 0xf8ff {
			t.Errorf("Impress %v: bullet Lbl %+v", tc.impress, lbl)
		} else if tc.name != "" && lbl.ActualText != tc.name {
			t.Errorf("bullet Lbl reads %q, want %q", lbl.ActualText, tc.name)
		}
	}
}

// TestText_Autofit checks the scale levels a shrinking body takes and the
// growth of a growing one (p3.pptx, m3.fodp).
func TestText_Autofit(t *testing.T) {
	four := []Paragraph{para("L0", arial(20)), para("L1", arial(20)), para("L2", arial(20)), para("L3", arial(20))}
	shrink := box(28.35, 28.35, 150, 50, four...)
	shrink.Text.Autofit = AutofitShrink
	pg := convert(t, deck(&Slide{Shapes: []*Shape{shrink}}), office.Options{}).Pages[0]
	l0, l1 := find(t, pg, "L0"), find(t, pg, "L1")
	// The level of 62.5% and 80% spacing: 13 points on 12.48-point lines,
	// the first baseline on Arial's typographic share of the line, 13
	// hundredths of an inch down ([powerPointShrinksFromAbove]).
	if !near(l0.size, 13, 0.01) || !near(l1.y-l0.y, 12.48, 0.05) || !near(l0.y, 28.35+9.36, 0.1) {
		t.Errorf("shrunk to %.2f at %.2f, pitch %.2f", l0.size, l0.y, l1.y-l0.y)
	}
	// Empty paragraphs closing the body take no room in the fit, as
	// sd/font-scale.pptx prints.
	trailing := append(append([]Paragraph(nil), four...), Paragraph{Style: arial(20)}, Paragraph{Style: arial(20)})
	tail := box(28.35, 28.35, 150, 50, trailing...)
	tail.Text.Autofit = AutofitShrink
	pg = convert(t, deck(&Slide{Shapes: []*Shape{tail}}), office.Options{}).Pages[0]
	if r := find(t, pg, "L0"); !near(r.size, 13, 0.01) {
		t.Errorf("with empty closing paragraphs shrunk to %.2f, want 13", r.size)
	}
	// Empty lines keep their spacing as the fit scales the others, as
	// sd/autofitted-textbox-indent.odp prints: 18 points down to 11.
	ls := RunStyle{Families: []string{"Liberation Sans"}, Size: 18, Color: css.Color{A: 1}}
	gaps := box(28.35, 28.35, 300, 64.92, para("E0", ls), Paragraph{Style: ls}, Paragraph{Style: ls}, Paragraph{Style: ls}, para("E4", ls))
	gaps.Text.Autofit, gaps.Text.FontLineSpacing, gaps.Text.MaxParagraphSpacing = AutofitShrink, true, true
	pg = convert(t, deck(&Slide{Shapes: []*Shape{gaps}}), office.Options{}).Pages[0]
	if r := find(t, pg, "E0"); !near(r.size, 11, 0.01) {
		t.Errorf("with empty lines shrunk to %.2f, want 11", r.size)
	}
	for _, tc := range []struct {
		anchor Anchor
		box    typeset.Rect
	}{
		{AnchorTop, typeset.Rect{X: 28.35, Y: 28.35, Width: 150, Height: 96}},
		{AnchorBottom, typeset.Rect{X: 28.35, Y: 28.35 - 46, Width: 150, Height: 96}},
		{AnchorMiddle, typeset.Rect{X: 28.35, Y: 28.35 - 23, Width: 150, Height: 96}},
	} {
		grow := box(28.35, 28.35, 150, 50, four...)
		grow.Text.Autofit, grow.Text.Anchor = AutofitGrow, tc.anchor
		grow.Line = Line{Width: 1, Color: red}
		pg := convert(t, deck(&Slide{Shapes: []*Shape{grow}}), office.Options{}).Pages[0]
		var ps []placedPath
		paths(pg.Content, typeset.Identity, &ps)
		if len(ps) != 1 || !rectNear(ps[0].bounds(), tc.box, 0.05) {
			t.Errorf("anchor %d: grown box %+v, want %+v", tc.anchor, ps[0].bounds(), tc.box)
		}
		// PowerPoint sets a single spaced Arial 20 line 19.44 points
		// below the top ([powerPointSingleAscent]).
		if r := find(t, pg, "L0"); !near(r.y, tc.box.Y+19.44, 0.1) {
			t.Errorf("anchor %d: L0 at %.2f", tc.anchor, r.y)
		}
	}
}

// TestNumbers checks how numbered paragraphs count: per level and format,
// a start of 0 continuing, the same start continuing, another start
// restarting.
func TestNumbers(t *testing.T) {
	p := func(level, start int, format string) Paragraph {
		return Paragraph{Level: level, Runs: []Run{{Text: "x"}}, Bullet: &Bullet{Kind: BulletNumber, Format: format, StartAt: start}}
	}
	for _, tc := range []struct {
		name  string
		paras []Paragraph
		want  []int
	}{
		{"continue", []Paragraph{p(0, 0, "arabicPeriod"), p(0, 0, "arabicPeriod"), p(0, 0, "arabicPeriod")}, []int{1, 2, 3}},
		{"same-start", []Paragraph{p(0, 3, "arabicPeriod"), p(0, 3, "arabicPeriod")}, []int{3, 4}},
		{"zero-continues", []Paragraph{p(0, 3, "arabicPeriod"), p(0, 0, "arabicPeriod")}, []int{3, 4}},
		{"restart", []Paragraph{p(0, 1, "arabicPeriod"), p(0, 1, "arabicPeriod"), p(0, 7, "arabicPeriod")}, []int{1, 2, 7}},
		{"format", []Paragraph{p(0, 0, "arabicPeriod"), p(0, 0, "alphaLcParenR")}, []int{1, 1}},
		{"levels", []Paragraph{p(0, 0, "arabicPeriod"), p(1, 0, "arabicPeriod"), p(1, 0, "arabicPeriod"), p(0, 0, "arabicPeriod"), p(1, 0, "arabicPeriod")}, []int{1, 1, 2, 2, 1}},
	} {
		got := numbers(tc.paras)
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Errorf("%s: numbers %v, want %v", tc.name, got, tc.want)
				break
			}
		}
	}
}

// TestText_SavedFit checks that a body with SavedFit takes the scale its
// file saved, overflowing or not, and never computes one.
func TestText_SavedFit(t *testing.T) {
	four := []Paragraph{para("L0", arial(20)), para("L1", arial(20)), para("L2", arial(20)), para("L3", arial(20))}
	for _, tc := range []struct {
		name  string
		scale float64
		size  float64
	}{{"none saved", 0, 20}, {"half", 0.5, 10}} {
		s := box(28.35, 28.35, 150, 50, four...)
		s.Text.Autofit, s.Text.SavedFit, s.Text.FontScale = AutofitShrink, true, tc.scale
		pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
		if r := find(t, pg, "L0"); !near(r.size, tc.size, 0.01) {
			t.Errorf("%s: %.2f points, want %.2f", tc.name, r.size, tc.size)
		}
	}
}

// TestText_PowerPointRoundsBullet checks that under a saved font scale a
// bullet takes its text's rounded size: 28 points at 55% print 15, not
// 15.4.
func TestText_PowerPointRoundsBullet(t *testing.T) {
	p := para("One", arial(28))
	p.MarginLeft, p.Indent = 36, -36
	p.Bullet = &Bullet{Kind: BulletChar, Char: "•", Families: []string{"Arial"}}
	s := box(28.35, 28.35, 300, 300, p)
	s.Text.Autofit, s.Text.SavedFit, s.Text.FontScale = AutofitShrink, true, 0.55
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	if b, one := find(t, pg, "•"), find(t, pg, "One"); !near(one.size, 15, 0.01) || !near(b.size, 15, 0.01) {
		t.Errorf("bullet at %.2f points, text at %.2f; want both at 15", b.size, one.size)
	}
}

// TestText_BulletAboveItsLine checks that a bullet four times its text's
// size, which reaches above its line's top and so above its text body's,
// is not cut there.
func TestText_BulletAboveItsLine(t *testing.T) {
	p := para("One", arial(18))
	p.MarginLeft, p.Indent = 22.5, -22.5
	p.Bullet = &Bullet{Kind: BulletChar, Char: "•", Families: []string{"Arial"}, Scale: 4}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{box(100, 100, 300, 30, p)}}), office.Options{}).Pages[0]
	var top float64
	found := false
	var walk func([]typeset.Fragment, typeset.Matrix, float64)
	walk = func(fs []typeset.Fragment, m typeset.Matrix, clipTop float64) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Text:
				if v.Parent != nil && v.Parent.Role == "Lbl" {
					_, y := apply(m, v.Origin.X, v.Origin.Y)
					top, found = clipTop, true
					if y-0.6*72 < clipTop {
						t.Errorf("bullet of baseline %.2f cut at %.2f", y, clipTop)
					}
				}
			case *typeset.Group:
				tr := v.Transform
				if tr == (typeset.Matrix{}) {
					tr = typeset.Identity
				}
				inner := then(tr, m)
				ct := clipTop
				if v.Clip != nil {
					ct = clipMinY(v.Clip, inner, ct)
				}
				walk(v.Content, inner, ct)
			}
		}
	}
	walk(pg.Content, typeset.Identity, math.Inf(-1))
	if !found {
		t.Fatalf("no bullet; clip top %.2f", top)
	}
}

// clipMinY returns the larger of floor and the top of the clip path c
// mapped by m.
func clipMinY(c *typeset.Path, m typeset.Matrix, floor float64) float64 {
	y0 := math.Inf(1)
	for _, op := range c.Ops {
		if op.Kind == typeset.ClosePath {
			continue
		}
		_, y := apply(m, op.P[0].X, op.P[0].Y)
		y0 = min(y0, y)
	}
	return max(floor, y0)
}

// TestText_LabelBox checks a bullet in a label box: it sits the label
// width before the first line, which starts at the indent, left of the
// wrapped lines when the indent is negative, as Impress lays out an
// OpenDocument list item.
func TestText_LabelBox(t *testing.T) {
	p := Paragraph{Runs: []Run{{Text: "First words wrap onto a second line", Style: arial(20)}}, Style: arial(20)}
	p.MarginLeft, p.Indent, p.LabelWidth = 90, -28, 28
	p.Bullet = &Bullet{Kind: BulletChar, Char: "x", Families: []string{"Arial"}, Scale: 1}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{box(100, 100, 260, 200, p)}}), office.Options{}).Pages[0]
	if r := find(t, pg, "x"); !near(r.x, 100+90-28-28, 0.05) {
		t.Errorf("bullet at %.2f, want %.2f", r.x, 100+90-28-28.0)
	}
	if r := find(t, pg, "First"); !near(r.x, 100+90-28, 0.05) {
		t.Errorf("first line at %.2f, want %.2f", r.x, 100+90-28.0)
	}
	var wrapped run
	for _, r := range runs(pg) {
		if r.y > find(t, pg, "First").y+1 {
			wrapped = r
			break
		}
	}
	if !near(wrapped.x, 190, 0.05) {
		t.Errorf("wrapped line %q at %.2f, want 190", wrapped.text, wrapped.x)
	}
}

// TestWingdingsCircle checks the Wingdings codes of the circled number
// schemes, and the circle of each number of the ea-numbering probe as
// PowerPoint prints it.
func TestWingdingsCircle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		format string
		n      int
		want   rune
		ok     bool
	}{
		{"circleNumWdBlackPlain", 1, 0xF08C, true},
		{"circleNumWdBlackPlain", 4, 0xF08F, true},
		{"circleNumWdWhitePlain", 1, 0xF081, true},
		{"circleNumWdWhitePlain", 10, 0xF08A, true},
		{"circleNumWdWhitePlain", 11, 0xF081, true},
		{"circleNumWdWhitePlain", 0, 0, false},
		{"circleNumDbPlain", 1, 0, false},
	} {
		if got, ok := wingdingsCircle(tc.format, tc.n); got != tc.want || ok != tc.ok {
			t.Errorf("wingdingsCircle(%q, %d) = %U, %v; want %U, %v", tc.format, tc.n, got, ok, tc.want, tc.ok)
		}
	}
	at := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 99, 100, 101, 1000, 10000}
	printed := []rune{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 1, 2, 3, 4, 5, 9, 10, 1, 10, 10}
	for i, n := range at {
		if got, _ := wingdingsCircle("circleNumWdBlackPlain", n); got != 0xF08B+printed[i] {
			t.Errorf("black circle of %d is %U, want %U", n, got, 0xF08B+printed[i])
		}
		if got, _ := wingdingsCircle("circleNumWdWhitePlain", n); got != 0xF080+printed[i] {
			t.Errorf("white circle of %d is %U, want %U", n, got, 0xF080+printed[i])
		}
	}
}

// TestNumberFamilies checks that a number in a bullet face falls back to
// its run's faces, each once.
func TestNumberFamilies(t *testing.T) {
	t.Parallel()
	got := numberFamilies([]string{"Calibri Light"}, []string{"Noto Sans CJK JP", "Calibri Light", "Noto Sans Thai"})
	if want := []string{"Calibri Light", "Noto Sans CJK JP", "Noto Sans Thai"}; !slices.Equal(got, want) {
		t.Errorf("families %v, want %v", got, want)
	}
}

// TestText_NumberLabelFaces checks that a label of no ASCII character
// draws in its text's East Asian face, though its bullet face and its
// text's Latin face have the character, and that the ASCII full stop
// after an ideograph draws in the bullet face (probe, pptx: ea-numbering).
func TestText_NumberLabelFaces(t *testing.T) {
	label := func(format string) map[string]string {
		p := para("一二三", RunStyle{Families: []string{"Carlito", "Noto Sans CJK JP"}, EastAsian: 2, Size: 18})
		p.MarginLeft, p.Indent = 36, -36
		p.Bullet = &Bullet{Kind: BulletNumber, Format: format, Families: []string{"Carlito"}}
		pg := convert(t, deck(&Slide{Shapes: []*Shape{box(10, 10, 300, 100, p)}}), office.Options{}).Pages[0]
		faces := map[string]string{}
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					for gi := range v.Glyphs {
						if v.GlyphText(gi) != "" && v.Face != nil {
							faces[v.GlyphText(gi)] = v.Face.Key
						}
					}
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(pg.Content)
		return faces
	}
	f := label("circleNumDbPlain")
	if f["①"] == "" || f["①"] != f["一"] {
		t.Errorf("① in %q, want the text's face %q", f["①"], f["一"])
	}
	f = label("ea1ChsPeriod")
	if f["."] == "" || f["."] == f["一"] {
		t.Errorf("full stop in %q, want the bullet face, not the text's %q", f["."], f["一"])
	}
}

// TestText_ComplexScriptLabelFaces checks that a complex script label
// draws in its text's complex script face, not the bullet face, and that
// a Devanagari label's full stop draws in its text's Latin face (probe,
// pptx: ea-punct-face).
func TestText_ComplexScriptLabelFaces(t *testing.T) {
	label := func(format string) map[string]string {
		p := para("text", RunStyle{Families: []string{"Carlito", "Liberation Sans"}, ComplexScript: 2, Size: 18})
		p.MarginLeft, p.Indent = 36, -36
		p.Bullet = &Bullet{Kind: BulletNumber, Format: format, Families: []string{"Noto Sans CJK JP"}}
		pg := convert(t, deck(&Slide{Shapes: []*Shape{box(10, 10, 300, 100, p)}}), office.Options{}).Pages[0]
		faces := map[string]string{}
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					for gi := range v.Glyphs {
						if v.GlyphText(gi) != "" && v.Face != nil {
							faces[v.GlyphText(gi)] = v.Face.Key
						}
					}
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(pg.Content)
		return faces
	}
	f := label("thaiAlphaPeriod")
	if f["."] == "" || f["."] == f["t"] || strings.Contains(f["."], "CJK") {
		t.Errorf("full stop after ก in %q, want the complex script face, not the Latin %q or the bullet face", f["."], f["t"])
	}
	f = label("hindiAlphaPeriod")
	if f["."] == "" || f["."] != f["t"] {
		t.Errorf("full stop after अ in %q, want the Latin face %q", f["."], f["t"])
	}
}
