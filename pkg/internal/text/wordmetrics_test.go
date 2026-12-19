package text

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// TestWordMetrics gives the line box of a stand-in for a Microsoft face
// the metrics Word lays that face out with, when the style asks for them,
// in a horizontal line and in a column of upright glyphs alike, MS
// Mincho's column stretched to its column line ([eastAsianColumn]), a
// sideways run of a vertical flow (Style.WordColumn) by its descent, and
// leaves every other face, and the named face itself, its own, but for
// the East Asian faces whose line Word sets whatever face draws them.
//
// # Corpus evidence
//
//   - probe, docx: vertical-page prints in Word the sideways lines of
//     MS Mincho and Calibri 10.5 points in its tbRl and btLr table cells
//     14.09 points apart on average, single and at least 8 points, 21.17
//     at 1.5 lines, as the columns of its tbRl section (14.10); litho
//     spaced them 13.65 and 20.45, Word's horizontal line.
func TestWordMetrics(t *testing.T) {
	t.Parallel()
	standIns := newTestFonts(t,
		fontFile{name: "caladea.ttf", data: familyFace("Caladea", "Regular", 400, false)},
		fontFile{name: "carlito.ttf", data: familyFace("Carlito", "Regular", 400, false)},
		fontFile{name: "gelasio.ttf", data: familyFace("Gelasio", "Regular", 400, false)},
		fontFile{name: "selawik.ttf", data: familyFace("Selawik", "Regular", 400, false)},
		fontFile{name: "mono.ttf", data: familyFace("DejaVu Sans Mono", "Book", 400, false)},
		fontFile{name: "uming.ttf", data: familyFace("AR PL UMing CN", "Light", 400, false)},
		fontFile{name: "comic.ttf", data: familyFace("Comic Relief", "Regular", 400, false)},
		fontFile{name: "gothic.ttf", data: familyFace("URW Gothic", "Book", 400, false)},
		fontFile{name: "c059.ttf", data: familyFace("C059", "Roman", 400, false)},
		fontFile{name: "bookman.ttf", data: familyFace("URW Bookman", "Light", 400, false)},
		fontFile{name: "narrow.ttf", data: familyFace("Nimbus Sans Narrow", "Regular", 400, false)},
		fontFile{name: "ipamincho.ttf", data: familyFace("IPAMincho", "Regular", 400, false)},
		fontFile{name: "monocjk.ttf", data: familyFace("Noto Sans Mono CJK JP", "Regular", 400, false)},
	)
	real := newTestFonts(t,
		fontFile{name: "cambria.ttf", data: familyFace("Cambria", "Regular", 400, false)},
		fontFile{name: "caladea.ttf", data: familyFace("Caladea", "Regular", 400, false)},
		fontFile{name: "batang.ttf", data: familyFace("Batang", "Regular", 400, false)},
	)
	tests := []struct {
		name   string
		f      *Fonts
		family string
		word   bool
		// ascent and descent are Word's in em, 0 for the face's own.
		ascent, descent float64
	}{
		{"cambria by caladea", standIns, "Cambria", true, 0.950, 0.222},
		{"not asked", standIns, "Cambria", false, 0, 0},
		{"georgia by gelasio", standIns, "Georgia", true, 1878.0 / 2048, 449.0 / 2048},
		{"segoe ui by selawik", standIns, "Segoe UI", true, 2210.0 / 2048, 514.0 / 2048},
		{"lucida console by dejavu sans mono", standIns, "Lucida Console", true, 1616.0 / 2048, 432.0 / 2048},
		{"simsun by ar pl uming cn", standIns, "SimSun", true, 258.4 / 256, 74.4 / 256},
		{"comic sans ms by comic relief", standIns, "Comic Sans MS", true, 2257.0 / 2048, 597.0 / 2048},
		{"century gothic by urw gothic", standIns, "Century Gothic", true, 1.225 - 451.0/2048, 451.0 / 2048},
		{"century by c059", standIns, "Century", true, 2019.0 / 2048, 442.0 / 2048},
		{"century schoolbook by c059", standIns, "Century Schoolbook", true, 2019.0 / 2048, 442.0 / 2048},
		{"bookman old style by urw bookman", standIns, "Bookman Old Style", true, 1.175 - 473.0/2048, 473.0 / 2048},
		{"arial narrow by nimbus sans narrow", standIns, "Arial Narrow", true, 1888.0 / 2048, 431.0 / 2048},
		{"lucida sans typewriter by dejavu sans mono", standIns, "Lucida Sans Typewriter", true, 1.175 - 420.0/2048, 420.0 / 2048},
		{"ms mincho by ipamincho", standIns, "MS Mincho", true, 258.4 / 256, 74.4 / 256},
		{"ms gothic by noto sans mono cjk jp", standIns, "ＭＳ ゴシック", true, 258.4 / 256, 74.4 / 256},
		{"yu gothic by any face", standIns, "Yu Gothic", true, (2017 + 0.15*2636) / 2048, (619 + 0.15*2636) / 2048},
		{"pmingliu by any face", standIns, "PMingLiU", true, (820 + 0.15*1024) / 1024, (204 + 0.15*1024) / 1024},
		{"微軟正黑體 by any face", standIns, "微軟正黑體", true, (2203 + 0.15*2724) / 2048, (521 + 0.15*2724) / 2048},
		{"游ゴシック by any face", standIns, "游ゴシック", true, (2017 + 0.15*2636) / 2048, (619 + 0.15*2636) / 2048},
		{"新細明體 by any face", standIns, "新細明體", true, (820 + 0.15*1024) / 1024, (204 + 0.15*1024) / 1024},
		{"calibri by carlito", standIns, "Calibri", true, 0, 0},
		{"caladea named", standIns, "Caladea", true, 0, 0},
		{"cambria installed", real, "Cambria", true, 0, 0},
		{"batang installed", real, "Batang", true, (879 + 0.15*1024) / 1024, (145 + 0.15*1024) / 1024},
		{"바탕 by batang", real, "바탕", true, (879 + 0.15*1024) / 1024, (145 + 0.15*1024) / 1024},
		{"malgun gothic by any face", standIns, "Malgun Gothic", true, (2229 + 0.15*2724) / 2048, (495 + 0.15*2724) / 2048},
		{"맑은 고딕 by any face", standIns, "맑은 고딕", true, (2229 + 0.15*2724) / 2048, (495 + 0.15*2724) / 2048},
	}
	// leads is the room in em Word adds above an East Asian face's
	// glyphs, by test; 0 for the others.
	leads := map[string]float64{
		"simsun by ar pl uming cn": 0.15, "ms mincho by ipamincho": 0.15, "ms gothic by noto sans mono cjk jp": 0.15,
		"yu gothic by any face": 0.15 * 2636 / 2048, "游ゴシック by any face": 0.15 * 2636 / 2048,
		"pmingliu by any face": 0.15, "新細明體 by any face": 0.15, "微軟正黑體 by any face": 0.15 * 2724 / 2048,
		"batang installed": 0.15, "바탕 by batang": 0.15,
		"malgun gothic by any face": 0.15 * 2724 / 2048, "맑은 고딕 by any face": 0.15 * 2724 / 2048,
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := style()
			st.Families = []string{tt.family}
			st.Size = 20
			st.WordMetrics = tt.word
			fc := tt.f.Match(st)
			want := fc.Metrics(20)
			if tt.ascent > 0 {
				want.Ascent, want.Descent, want.LineGap = tt.ascent*20, tt.descent*20, 0
			}
			got := fc.MetricsFor(st)
			if math.Abs(got.Ascent-want.Ascent) > 1e-9 || math.Abs(got.Descent-want.Descent) > 1e-9 || got.LineGap != want.LineGap {
				t.Errorf("metrics %+v, want %+v", got, want)
			}
			p := shape(t, tt.f, []ParagraphRun{{Text: "AB", Style: st}}, ParagraphOptions{})
			sp := p.Line(0, 2, false).Spans[0]
			if math.Abs(sp.Ascent-want.Ascent) > 1e-6 || math.Abs(sp.Descent-want.Descent) > 1e-6 {
				t.Errorf("span ascent %v descent %v, want %v and %v", sp.Ascent, sp.Descent, want.Ascent, want.Descent)
			}
			if lead := leads[tt.name] * 20; !tt.word && sp.Lead != 0 || tt.word && math.Abs(float64(sp.Lead)-lead) > 1e-5 {
				t.Errorf("span lead %v, want %v", sp.Lead, lead)
			}
			side := st
			side.WordColumn = true
			sideAscent, sideDescent := want.Ascent, want.Descent
			if strings.HasPrefix(tt.name, "ms mincho") {
				sideDescent = eastAsianColumn*20 - want.Ascent
			}
			p = shape(t, tt.f, []ParagraphRun{{Text: "AB", Style: side}}, ParagraphOptions{})
			if sp := p.Line(0, 2, false).Spans[0]; math.Abs(sp.Ascent-sideAscent) > 1e-6 || math.Abs(sp.Descent-sideDescent) > 1e-6 {
				t.Errorf("sideways column span ascent %v descent %v, want %v and %v", sp.Ascent, sp.Descent, sideAscent, sideDescent)
			}
			if strings.HasPrefix(tt.name, "ms mincho") {
				k := eastAsianColumn * 20 / (want.Ascent + want.Descent)
				want.Ascent, want.Descent = want.Ascent*k, want.Descent*k
			}
			up := st
			up.Orientation = OrientUpright
			p = shape(t, tt.f, []ParagraphRun{{Text: "AB", Style: up}}, ParagraphOptions{})
			if sp := p.Line(0, 2, false).Spans[0]; !sp.Text.Upright || sp.Lead != 0 || math.Abs(sp.Ascent-want.Ascent) > 1e-6 || math.Abs(sp.Descent-want.Descent) > 1e-6 {
				t.Errorf("upright span ascent %v descent %v, want %v and %v", sp.Ascent, sp.Descent, want.Ascent, want.Descent)
			}
		})
	}
}

// TestOfficeEmoji checks that a glyph of a colour face in a run that asks
// for Office's emoji advances as Segoe UI Emoji does, its drawing centred,
// and takes Segoe UI Emoji's ascent and descent with Word's metrics alone;
// a glyph of another face, and every glyph of a run that does not ask,
// keep their own.
func TestOfficeEmoji(t *testing.T) {
	f := emojiFonts(t)
	for _, tc := range []struct {
		name         string
		office, word bool
		adv, ascent  float64
	}{
		{"not asked", false, true, 10, 0},
		{"PowerPoint", true, false, 13.73, 0},
		{"Word", true, true, 13.73, 10.79},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Style{Families: []string{"Test Sans"}, Size: 10, Fallback: FallbackFontconfig, OfficeEmoji: tc.office, WordMetrics: tc.word}
			p := shape(t, f, []ParagraphRun{{Text: "A⌚B", Style: s}}, ParagraphOptions{})
			if got := p.Advance(1); math.Abs(got-tc.adv) > 0.01 {
				t.Errorf("emoji advance %.3f, want %.3f", got, tc.adv)
			}
			plain := shape(t, f, []ParagraphRun{{Text: "A⌚B", Style: Style{Families: s.Families, Size: 10, Fallback: FallbackFontconfig}}}, ParagraphOptions{})
			if p.Advance(0) != plain.Advance(0) || p.Advance(2) != plain.Advance(2) {
				t.Errorf("letters advance %v and %v, want %v and %v", p.Advance(0), p.Advance(2), plain.Advance(0), plain.Advance(2))
			}
			found := false
			for _, sp := range p.Line(0, 3, false).Spans {
				if sp.Start != 1 || sp.Text == nil {
					continue
				}
				found = true
				// The drawing starts half the added advance in.
				if x := sp.Text.Glyphs[0].X; math.Abs(x-(tc.adv-10)/2) > 0.01 {
					t.Errorf("emoji drawn at %.3f in its piece, want %.3f", x, (tc.adv-10)/2)
				}
				if tc.ascent > 0 && (math.Abs(sp.Ascent-tc.ascent) > 0.01 || math.Abs(sp.Descent-2.51) > 0.01) {
					t.Errorf("emoji ascent %.2f descent %.2f, want %.2f and 2.51", sp.Ascent, sp.Descent, tc.ascent)
				}
				if tc.ascent == 0 && math.Abs(sp.Ascent-10.79) < 0.01 {
					t.Errorf("emoji ascent %.2f, want the face's own", sp.Ascent)
				}
			}
			if !found {
				t.Error("no piece holds the emoji alone")
			}
		})
	}
}

// TestOfficeEmoji_AsText checks that an emoji of the Emoji_Presentation
// property that a text face draws, in a run that asks for Office's emoji
// and for the text presentation, advances as Segoe UI Emoji's do, its
// drawing centred, its piece taking Segoe's line with Word's metrics, as
// does a character of text presentation by default that VS16 follows,
// while one alone keeps its advance.
func TestOfficeEmoji_AsText(t *testing.T) {
	f := emojiFonts(t)
	asText := &FontSettings{Emoji: EmojiText}
	s := Style{Families: []string{"Test Sans"}, Size: 10, Fallback: FallbackFontconfig, OfficeEmoji: true, WordMetrics: true, Settings: asText}
	p := shape(t, f, []ParagraphRun{{Text: "A\u231a\u263aB", Style: s}}, ParagraphOptions{})
	if got := p.Advance(1); math.Abs(got-13.73) > 0.01 {
		t.Errorf("watch advance %.3f, want 13.73", got)
	}
	if got := p.Advance(2); math.Abs(got-8) > 0.01 {
		t.Errorf("smile advance %.3f, want the face's 8", got)
	}
	selected := shape(t, f, []ParagraphRun{{Text: "A\u263a\ufe0fB", Style: s}}, ParagraphOptions{})
	if got := selected.Advance(1) + selected.Advance(2); math.Abs(got-13.73) > 0.01 {
		t.Errorf("smile and VS16 advance %.3f, want 13.73", got)
	}
	plain := s
	plain.OfficeEmoji = false
	q := shape(t, f, []ParagraphRun{{Text: "A\u231a\u263aB", Style: plain}}, ParagraphOptions{})
	if got := q.Advance(1); math.Abs(got-8) > 0.01 {
		t.Errorf("watch advance %.3f outside Office's emoji, want the face's 8", got)
	}
	found := false
	for _, sp := range p.Line(0, 4, false).Spans {
		if sp.Start != 1 || sp.Text == nil {
			continue
		}
		found = true
		if x := sp.Text.Glyphs[0].X; math.Abs(x-(13.73-8)/2) > 0.01 {
			t.Errorf("watch drawn at %.3f in its piece, want %.3f", x, (13.73-8)/2)
		}
		if math.Abs(sp.Ascent-10.79) > 0.01 || math.Abs(sp.Descent-2.51) > 0.01 {
			t.Errorf("watch ascent %.2f descent %.2f, want 10.79 and 2.51", sp.Ascent, sp.Descent)
		}
	}
	if !found {
		t.Error("no piece holds the watch")
	}
}

// TestOfficeEmoji_BoldStrokes checks that an emoji of a bold Office run
// drawn as text is stroked a 35th of the size wide, as Word strokes Segoe
// UI Emoji, which has no bold face, while the letters of the run and the
// emoji of a regular run are not.
func TestOfficeEmoji_BoldStrokes(t *testing.T) {
	f := emojiFonts(t)
	asText := &FontSettings{Emoji: EmojiText}
	for _, tc := range []struct {
		name   string
		weight int
		want   float64
	}{
		{"bold", 700, 10.0 / 35},
		{"regular", 400, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Style{Families: []string{"Test Sans"}, Size: 10, Weight: tc.weight, Fallback: FallbackFontconfig, OfficeEmoji: true, WordMetrics: true, Settings: asText}
			p := shape(t, f, []ParagraphRun{{Text: "A\u231aB", Style: s}}, ParagraphOptions{})
			for _, sp := range p.Line(0, 3, false).Spans {
				if sp.Text == nil {
					continue
				}
				want := 0.0
				if sp.Start == 1 {
					want = tc.want
				}
				if math.Abs(sp.Text.Stroke-want) > 1e-9 {
					t.Errorf("piece at %d stroked %.4f, want %.4f", sp.Start, sp.Text.Stroke, want)
				}
			}
		})
	}
}

// TestOfficeEmoji_FlagKeepsItsAdvance checks that a flag of a colour face
// in a run that asks for Office's emoji keeps the face's advance, where
// another emoji of the face takes Segoe UI Emoji's.
func TestOfficeEmoji_FlagKeepsItsAdvance(t *testing.T) {
	var png1 bytes.Buffer
	if err := png.Encode(&png1, image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	bitmap := fontbuild.BitmapGlyph{PNG: png1.Bytes(), Width: 4, Height: 4, Top: 4, Advance: 4}
	cblc, cbdt := fontbuild.ColorBitmaps(4, map[uint16]fontbuild.BitmapGlyph{1: bitmap, 2: bitmap, 3: bitmap})
	colour := fontbuild.TrueType{
		PostScriptName: "TestFlagEmoji", Family: "Test Flag Emoji", Subfamily: "Regular", NotdefAdvance: 1000,
		Glyphs: []fontbuild.Glyph{
			{Name: "F", Unicode: 0x1F1EB, Advance: 1000, Empty: true},
			{Name: "R", Unicode: 0x1F1F7, Advance: 1000, Empty: true},
			{Name: "watch", Unicode: 0x231A, Advance: 1000, Empty: true},
		},
		Extra: map[string][]byte{"CBLC": cblc, "CBDT": cbdt},
	}.Build()
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "flag.ttf", data: colour})...)
	s := Style{Families: []string{"Test Flag Emoji"}, Size: 10, Fallback: FallbackFontconfig, OfficeEmoji: true}
	p := shape(t, f, []ParagraphRun{{Text: "\U0001F1EB\U0001F1F7\u231a", Style: s}}, ParagraphOptions{})
	plain := s
	plain.OfficeEmoji = false
	own := shape(t, f, []ParagraphRun{{Text: "\U0001F1EB\U0001F1F7", Style: plain}}, ParagraphOptions{})
	if flag, want := p.Advance(0)+p.Advance(1), own.Advance(0)+own.Advance(1); flag != want || flag == 0 {
		t.Errorf("flag advance %.3f, want the face's %.3f", flag, want)
	}
	if got := p.Advance(2); math.Abs(got-13.73) > 0.01 {
		t.Errorf("watch advance %.3f, want 13.73", got)
	}
}

// TestShapesTogether_OfficeEmojiPresentation checks that two Office runs
// that differ in colour and emoji presentation, as a Word run of a stated
// colour beside one of automatic colour, shape as one piece, while two
// other runs that differ in emoji presentation do not.
func TestShapesTogether_OfficeEmojiPresentation(t *testing.T) {
	asText := &FontSettings{Emoji: EmojiText}
	a := Style{Families: []string{"Test Sans"}, Size: 10, OfficeEmoji: true, Settings: asText, Color: typeset.Color{R: 1, A: 1}}
	b := Style{Families: []string{"Test Sans"}, Size: 10, OfficeEmoji: true, Color: typeset.Color{A: 1}}
	if !shapesTogether(a, b) {
		t.Error("Office runs of two emoji presentations shape apart, want together")
	}
	a.OfficeEmoji, b.OfficeEmoji = false, false
	if shapesTogether(a, b) {
		t.Error("runs of two emoji presentations shape together, want apart")
	}
	b.Settings = &FontSettings{Emoji: EmojiText, Features: []Feature{{Tag: "smcp", Value: 1}}}
	a.OfficeEmoji, b.OfficeEmoji = true, true
	if shapesTogether(a, b) {
		t.Error("Office runs of two feature sets shape together, want apart")
	}
}

// TestHalveAdvances halves the advance of a glyph of one of the given
// characters, its drawing moved back by a quarter of the advance, and
// leaves the others, and a cluster of more than one character, alone.
func TestHalveAdvances(t *testing.T) {
	t.Parallel()
	text := []rune("中•中•́")
	glyphs := []shapedGlyph{
		{advance: 20, packed: packGlyph(1, 0, 1)},
		{advance: 20, packed: packGlyph(2, 1, 1)},
		{advance: 20, packed: packGlyph(1, 2, 1)},
		{advance: 20, packed: packGlyph(2, 3, 2)},
	}
	halveAdvances(glyphs, text, "•")
	for k, want := range [][2]float64{{20, 0}, {10, -5}, {20, 0}, {20, 0}} {
		if g := glyphs[k]; g.advance != want[0] || g.xoff != want[1] {
			t.Errorf("glyph %d: advance %v offset %v, want %v and %v", k, g.advance, g.xoff, want[0], want[1])
		}
	}
}
