package text

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// testCJK builds a "Test CJK" face whose ideograph and fullwidth
// punctuation are one em wide, and whose ” is half an em, as the Japanese
// Noto CJK faces draw it proportional.
func testCJK() []byte {
	return fontbuild.TrueType{
		PostScriptName: "TestCJK",
		Family:         "Test CJK",
		Subfamily:      "Regular",
		NotdefAdvance:  1000,
		Glyphs: []fontbuild.Glyph{
			{Name: "han", Unicode: '漢', Advance: 1000},
			{Name: "open", Unicode: '「', Advance: 1000},
			{Name: "close", Unicode: '」', Advance: 1000},
			{Name: "comma", Unicode: '、', Advance: 1000},
			{Name: "colon", Unicode: '：', Advance: 1000},
			{Name: "quoteright", Unicode: '”', Advance: 500},
			{Name: "ideospace", Unicode: '\u3000', Advance: 1000, Empty: true},
		},
	}.Build()
}

func TestShape_TrimsAdjacentPunctuation(t *testing.T) {
	f := newTestFonts(t, fontFile{name: "cjk.ttf", data: testCJK()})
	s := Style{Families: []string{"Test CJK"}, Size: 10, Fallback: FallbackChromium}
	tests := []struct {
		text string
		want []float64
		trim bool
	}{
		{"漢」「漢", []float64{10, 10, 5, 10}, true},
		{"漢、「漢", []float64{10, 10, 5, 10}, true},
		{"漢：「漢", []float64{10, 10, 5, 10}, true},
		{"漢」」漢", []float64{10, 5, 10, 10}, true},
		{"「漢」漢", []float64{10, 10, 10, 10}, true},
		{"漢」「漢", []float64{10, 10, 10, 10}, false},
		// A closing quotation mark half an em wide is no fullwidth
		// punctuation: the opening one after it keeps its width, a closing
		// one before it is trimmed.
		{"漢”「漢", []float64{10, 5, 10, 10}, true},
		{"漢」”漢", []float64{10, 5, 5, 10}, true},
		{"漢」\u3000漢", []float64{10, 5, 10, 10}, true},
	}
	for _, tt := range tests {
		st := s
		st.NoSpacingTrim = !tt.trim
		p := shape(t, f, []ParagraphRun{{Text: tt.text, Style: st}}, ParagraphOptions{})
		for i, w := range tt.want {
			if math.Abs(p.Advance(i)-w) > 1e-6 {
				t.Errorf("%q: advance %d = %v, want %v", tt.text, i, p.Advance(i), w)
			}
		}
	}
}

// TestShape_TrimsByClassOutsideChromium locks that a run under another
// fallback rule is trimmed by the classes of CSS Text 4, 8.3 alone: a
// quotation mark of any width is a punctuation of its class, and a closing
// punctuation before an ideographic space keeps its width.
func TestShape_TrimsByClassOutsideChromium(t *testing.T) {
	f := newTestFonts(t, fontFile{name: "cjk.ttf", data: testCJK()})
	s := Style{Families: []string{"Test CJK"}, Size: 10}
	for _, tt := range []struct {
		text string
		want []float64
	}{
		{"漢”「漢", []float64{10, 5, 5, 10}},
		{"漢」\u3000漢", []float64{10, 10, 10, 10}},
		{"漢」」漢", []float64{10, 5, 10, 10}},
	} {
		p := shape(t, f, []ParagraphRun{{Text: tt.text, Style: s}}, ParagraphOptions{})
		for i, w := range tt.want {
			if math.Abs(p.Advance(i)-w) > 1e-6 {
				t.Errorf("%q: advance %d = %v, want %v", tt.text, i, p.Advance(i), w)
			}
		}
	}
}

// TestShape_AlternateWidthsTrimNothing locks that a run turning palt or
// halt on is trimmed nothing, as Chromium draws it, and that turning them
// off, or another feature on, keeps the trim.
func TestShape_AlternateWidthsTrimNothing(t *testing.T) {
	f := newTestFonts(t, fontFile{name: "cjk.ttf", data: testCJK()})
	for _, tt := range []struct {
		features []Feature
		want     float64
	}{
		{nil, 5},
		{[]Feature{{Tag: "palt", Value: 1}}, 10},
		{[]Feature{{Tag: "halt", Value: 1}}, 10},
		{[]Feature{{Tag: "palt", Value: 1}, {Tag: "palt", Value: 0}}, 5},
		{[]Feature{{Tag: "liga", Value: 0}}, 5},
	} {
		s := Style{Families: []string{"Test CJK"}, Size: 10, Fallback: FallbackChromium, Settings: &FontSettings{Features: tt.features}}
		p := shape(t, f, []ParagraphRun{{Text: "漢」」漢", Style: s}}, ParagraphOptions{})
		if got := p.Advance(1); math.Abs(got-tt.want) > 1e-6 {
			t.Errorf("features %v: advance %v, want %v", tt.features, got, tt.want)
		}
	}
}

func TestInkClass(t *testing.T) {
	for _, tt := range []struct {
		x, adv float64
		want   punct
	}{
		{200, 1000, punctClose},
		{500, 1000, punctMiddle},
		{800, 1000, punctOpen},
		{100, 0, punctNone},
	} {
		if got := inkClass(tt.x, tt.adv); got != tt.want {
			t.Errorf("inkClass(%v, %v) = %v, want %v", tt.x, tt.adv, got, tt.want)
		}
	}
}

func TestShape_Autospace(t *testing.T) {
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "cjk.ttf", data: testCJK()})...)
	s := Style{Families: []string{"Test Sans", "Test CJK"}, Size: 10, Autospace: 1.25, AutospaceAlpha: true}
	p := shape(t, f, []ParagraphRun{{Text: "漢A、A漢", Style: s}}, ParagraphOptions{})
	// The ideograph before A and the A before it take the space; the
	// fullwidth comma, punctuation, takes none.
	want := []float64{11.25, 5, 10, 6.25, 10}
	for i, w := range want {
		if math.Abs(p.Advance(i)-w) > 1e-6 {
			t.Errorf("advance %d = %v, want %v", i, p.Advance(i), w)
		}
	}
	s.AutospaceAlpha = false
	if p = shape(t, f, []ParagraphRun{{Text: "漢A", Style: s}}, ParagraphOptions{}); p.Advance(0) != 10 {
		t.Errorf("advance without ideograph-alpha %v, want 10", p.Advance(0))
	}
}

// TestAutospace_NoIdeographAllocatesNothing leaves a paragraph without an
// ideograph untouched, without allocating, whatever its autospace.
func TestAutospace_NoIdeographAllocatesNothing(t *testing.T) {
	f := newTestFonts(t, sansFamily()...)
	s := Style{Families: []string{"Test Sans"}, Size: 10, Autospace: 2.5, AutospaceAlpha: true, AutospaceNumeric: true}
	p := shape(t, f, []ParagraphRun{{Text: "Latin text 123", Style: s}}, ParagraphOptions{})
	if n := testing.AllocsPerRun(10, p.autospace); n != 0 {
		t.Errorf("autospace allocates %v times on text without an ideograph, want 0", n)
	}
}

// TestAutospaced_WideLetters sets no autospace beside a wide or fullwidth
// letter or digit, which is set as an ideograph is: the fullwidth digit
// of 第１条 and the prolonged sound mark of グループ, which LibreOffice
// prints without one (litho/odt ja-ruby), take none, while a Latin
// letter and a digit do.
func TestAutospaced_WideLetters(t *testing.T) {
	st := Style{AutospaceAlpha: true, AutospaceNumeric: true}
	for _, tt := range []struct {
		a, b rune
		want bool
	}{
		{'第', '１', false}, {'１', '条', false}, {'グ', 'ー', false}, {'ー', 'プ', false},
		{'Ａ', '漢', false}, {'漢', 'A', true}, {'1', '漢', true},
	} {
		if got := autospaced(tt.a, tt.b, st); got != tt.want {
			t.Errorf("autospaced(%q, %q) = %t, want %t", tt.a, tt.b, got, tt.want)
		}
	}
}

// TestShape_SeparatorsAsSpaces locks that under the Chromium fallback rule
// U+2028 and U+2029 are drawn as the face's space and offer no line
// break, though the face holds a glyph of its own for each and UAX #14
// makes them mandatory breaks; under the other rules they break.
func TestShape_SeparatorsAsSpaces(t *testing.T) {
	data := fontbuild.TrueType{
		PostScriptName: "TestSep",
		Family:         "Test Sep",
		Subfamily:      "Regular",
		NotdefAdvance:  1000,
		Glyphs: []fontbuild.Glyph{
			{Name: "V", Unicode: 'V', Advance: 600},
			{Name: "space", Unicode: ' ', Advance: 250, Empty: true},
			{Name: "ls", Unicode: ' ', Advance: 900},
			{Name: "ps", Unicode: ' ', Advance: 900},
		},
	}.Build()
	f := newTestFonts(t, fontFile{name: "sep.ttf", data: data})
	for _, fb := range []Fallback{FallbackChromium, 0} {
		s := Style{Families: []string{"Test Sep"}, Size: 10, Fallback: fb}
		p := shape(t, f, []ParagraphRun{{Text: "V V V", Style: s}}, ParagraphOptions{})
		for _, i := range []int{1, 3} {
			wantBrk := Break(NoBreak)
			if fb != FallbackChromium {
				wantBrk = BreakMandatory
			} else if got := p.Advance(i); math.Abs(got-2.5) > 1e-6 {
				t.Errorf("separator %d advance %v, want the space's 2.5", i, got)
			}
			if got := p.Break(i + 1); got != wantBrk {
				t.Errorf("fallback %v: break after separator %d is %v, want %v", fb, i, got, wantBrk)
			}
		}
	}
}

// TestShape_WideLetterSpacing spaces a double-byte character twice under
// Style.WideLetterSpacing (see wideCluster): the ideograph, the fullwidth
// comma and a quotation mark drawn one em wide take 2 points of a 1-point
// spacing, the Latin letter and a quotation mark drawn half an em wide 1.
func TestShape_WideLetterSpacing(t *testing.T) {
	quotes := fontbuild.TrueType{
		PostScriptName: "TestQuotes",
		Family:         "Test Quotes",
		Subfamily:      "Regular",
		NotdefAdvance:  1000,
		Glyphs:         []fontbuild.Glyph{{Name: "quoteleft", Unicode: '“', Advance: 1000}},
	}.Build()
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "cjk.ttf", data: testCJK()}, fontFile{name: "q.ttf", data: quotes})...)
	s := Style{Families: []string{"Test Sans", "Test CJK", "Test Quotes"}, Size: 10, LetterSpacing: 1}
	const text = "漢A、”“"
	plain := shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{})
	s.WideLetterSpacing = true
	wide := shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{})
	for i, extra := range []float64{1, 0, 1, 0, 1} {
		if got, want := wide.Advance(i), plain.Advance(i)+extra; math.Abs(got-want) > 1e-6 {
			t.Errorf("character %d advance %v, want %v", i, got, want)
		}
	}
}

// TestShape_GridSpace spaces every character once under Style.GridSpace,
// a double-byte one under WideLetterSpacing included, past what its
// letter spacing gives it.
func TestShape_GridSpace(t *testing.T) {
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "cjk.ttf", data: testCJK()})...)
	s := Style{Families: []string{"Test Sans", "Test CJK"}, Size: 10, LetterSpacing: 1, WideLetterSpacing: true}
	const text = "漢A 、"
	plain := shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{})
	s.GridSpace = 0.75
	grid := shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{})
	for i := range len([]rune(text)) {
		if got, want := grid.Advance(i), plain.Advance(i)+0.75; math.Abs(got-want) > 1e-6 {
			t.Errorf("character %d advance %v, want %v", i, got, want)
		}
	}
}

// TestShape_GridCell sets a wide or fullwidth character in the whole cells
// of Style.GridCell its advance needs, its drawing centred, and leaves a
// Latin letter and a space alone.
func TestShape_GridCell(t *testing.T) {
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "cjk.ttf", data: testCJK()})...)
	s := Style{Families: []string{"Test Sans", "Test CJK"}, Size: 10}
	const text = "漢A 、"
	plain := shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{})
	for _, tc := range []struct {
		cell float64
		want []float64
	}{
		{6, []float64{12, plain.Advance(1), plain.Advance(2), 12}},
		{10, []float64{10, plain.Advance(1), plain.Advance(2), 10}},
		{9.96, []float64{19.92, plain.Advance(1), plain.Advance(2), 19.92}},
		{12, []float64{12, plain.Advance(1), plain.Advance(2), 12}},
	} {
		st := s
		st.GridCell = tc.cell
		grid := shape(t, f, []ParagraphRun{{Text: text, Style: st}}, ParagraphOptions{})
		for i, want := range tc.want {
			if got := grid.Advance(i); math.Abs(got-want) > 1e-6 {
				t.Errorf("cell %v: character %d advance %v, want %v", tc.cell, i, got, want)
			}
		}
	}
	glyphs := []shapedGlyph{{advance: 10}}
	snapToCells(glyphs, []rune("漢"), 6, 10)
	if g := glyphs[0]; g.advance != 12 || g.xoff != 1 {
		t.Errorf("advance %v offset %v, want 12 and 1", g.advance, g.xoff)
	}
}

// TestShape_PairTrimKeepsAfterIdeographicSpace trims an opening
// punctuation after an ideographic space by class, and keeps it full
// width under Style.PairTrim, which trims it after another punctuation
// still, an opening quotation mark excepted.
func TestShape_PairTrimKeepsAfterIdeographicSpace(t *testing.T) {
	f := newTestFonts(t, fontFile{name: "cjk.ttf", data: testCJK()})
	s := Style{Families: []string{"Test CJK"}, Size: 10}
	tests := []struct {
		text string
		pair bool
		want float64
	}{
		{"漢　「漢", false, 5},
		{"漢　「漢", true, 10},
		{"漢、「漢", true, 5},
		{"漢、“漢", false, 5},
		{"漢、“漢", true, 10},
	}
	for _, tt := range tests {
		st := s
		st.PairTrim = tt.pair
		p := shape(t, f, []ParagraphRun{{Text: tt.text, Style: st}}, ParagraphOptions{})
		if got := p.Advance(2); math.Abs(got-tt.want) > 1e-6 {
			t.Errorf("%q pair %v: advance of 「 %v, want %v", tt.text, tt.pair, got, tt.want)
		}
	}
}

// TestShape_CloseTrimTrimsTheClosingSide takes the blank half a closing
// and an opening punctuation lose from the closing one under
// Style.CloseTrim, the opening one keeping its width, and trims a pair of
// closing punctuation as by class.
func TestShape_CloseTrimTrimsTheClosingSide(t *testing.T) {
	f := newTestFonts(t, fontFile{name: "cjk.ttf", data: testCJK()})
	s := Style{Families: []string{"Test CJK"}, Size: 10}
	tests := []struct {
		text         string
		close        bool
		first, after float64
	}{
		{"漢。「漢", false, 10, 5},
		{"漢。「漢", true, 5, 10},
		{"漢」、漢", true, 5, 10},
		{"漢「（漢", true, 10, 5},
	}
	for _, tt := range tests {
		st := s
		st.CloseTrim = tt.close
		p := shape(t, f, []ParagraphRun{{Text: tt.text, Style: st}}, ParagraphOptions{})
		if got := p.Advance(1); math.Abs(got-tt.first) > 1e-6 {
			t.Errorf("%q close %v: advance of the first punctuation %v, want %v", tt.text, tt.close, got, tt.first)
		}
		if got := p.Advance(2); math.Abs(got-tt.after) > 1e-6 {
			t.Errorf("%q close %v: advance of the second punctuation %v, want %v", tt.text, tt.close, got, tt.after)
		}
	}
}

// TestShape_WordBold widens an ideograph of a run in synthetic bold by
// 1/256 of its size under Style.WordBold, and leaves a Latin letter, a
// fullwidth comma and a regular run alone.
func TestShape_WordBold(t *testing.T) {
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "cjk.ttf", data: testCJK()})...)
	s := Style{Families: []string{"Test Sans", "Test CJK"}, Size: 25.6, Weight: 700}
	const text = "漢A、漢"
	plain := shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{})
	s.WordBold = true
	bold := shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{})
	for i, extra := range []float64{0.1, 0, 0, 0.1} {
		if got, want := bold.Advance(i), plain.Advance(i)+extra; math.Abs(got-want) > 1e-6 {
			t.Errorf("character %d advance %v, want %v", i, got, want)
		}
	}
	s.Weight = 400
	regular := shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{})
	s.WordBold = false
	if got, want := regular.Advance(0), shape(t, f, []ParagraphRun{{Text: text, Style: s}}, ParagraphOptions{}).Advance(0); got != want {
		t.Errorf("regular ideograph advance %v, want %v", got, want)
	}
}
