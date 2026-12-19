package layout

import (
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

func TestLineBreak_Strictness(t *testing.T) {
	lb := func(v css.LineBreak) func(*css.Style) { return func(s *css.Style) { s.LineBreak = v } }
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []string
	}{
		// Three units a line: a small kana may start a line but under
		// strict.
		{"strict keeps small kana", sty(lb(css.LineBreakStrict)), "漢字漢ぁ漢", []string{"漢字", "漢ぁ漢"}},
		{"normal breaks before small kana", sty(lb(css.LineBreakNormal)), "漢字漢ぁ漢", []string{"漢字漢", "ぁ漢"}},
		{"auto breaks before the prolonged mark", sty(), "漢字漢ー漢", []string{"漢字漢", "ー漢"}},
		{"normal keeps iteration marks", sty(lb(css.LineBreakNormal)), "漢字漢々漢", []string{"漢字", "漢々漢"}},
		{"loose breaks before iteration marks", sty(lb(css.LineBreakLoose)), "漢字漢々漢", []string{"漢字漢", "々漢"}},
		{"no break after an opening bracket", sty(), "漢字「ー漢", []string{"漢字", "「ー漢"}},
		// keep-all closes the opportunities between CJK letters, the ones
		// line-break opens included (CSS Text 3, 5.3).
		{"keep-all keeps small kana", sty(lb(css.LineBreakNormal), func(s *css.Style) { s.WordBreak = css.KeepAll }), "漢字漢ぁ漢", []string{"漢字漢ぁ漢"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(30, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

func TestJustify_CJK(t *testing.T) {
	justify := func(j css.TextJustify) func(*css.Style) {
		return func(s *css.Style) { s.TextAlign, s.TextJustify = css.AlignJustify, j }
	}
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []float64
	}{
		// A 55px line of five 10px units and a sixth that wraps: auto
		// spreads the 5px left over the four gaps between ideographs.
		{"auto between ideographs", sty(justify(css.JustifyAuto)), "漢字漢字漢字", []float64{0, 11.25, 22.5, 33.75, 45}},
		{"inter-word leaves ideographs", sty(justify(css.JustifyInterWord)), "漢字漢字漢字", []float64{0, 10, 20, 30, 40}},
		{"inter-character between letters", sty(justify(css.JustifyInterCharacter)), "abcde f", []float64{0, 11.25, 22.5, 33.75, 45}},
		{"none", sty(justify(css.JustifyNone)), "漢字漢字漢字", []float64{0, 10, 20, 30, 40}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(55, 100))
			var xs []float64
			for _, r := range texts(res, 1) {
				if len(xs) >= 5 {
					break
				}
				for _, g := range r.run.Glyphs {
					if len(xs) < 5 {
						xs = append(xs, (r.x+g.X)/css.Pt)
					}
				}
			}
			for i := range tt.want {
				if i >= len(xs) || !near(xs[i], tt.want[i]) {
					t.Fatalf("glyphs at %v, want %v", xs, tt.want)
				}
			}
		})
	}
}

// TestLineBreak_HangPunctuation checks that an ideographic comma or full
// stop that ends a line and does not fit on it hangs past the line's end
// in a container of css.Office.HangPunctuation, where it would otherwise
// take the character before it to the next line.
//
// # Corpus evidence
//
//   - litho/odt: ja-line-break prints "すべての人間は、" on one line of
//     seven ideographs' width under style:punctuation-wrap hanging, the
//     comma past the line's end, and "すべての人間 / は、" under simple.
func TestLineBreak_HangPunctuation(t *testing.T) {
	hang := func(s *css.Style) { s.HangPunctuation = true }
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []string
	}{
		{"hangs a comma", sty(hang), "漢字漢、漢", []string{"漢字漢、", "漢"}},
		{"hangs a full stop at the end", sty(hang), "漢字漢。", []string{"漢字漢。"}},
		{"no hang without the flag", sty(), "漢字漢、漢", []string{"漢字", "漢、漢"}},
		{"hangs no other punctuation", sty(hang), "漢字漢）漢", []string{"漢字", "漢）漢"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(30, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_OverflowPunctuation checks that, in a container of
// css.Style.OverflowPunctuation, a fullwidth comma, full stop, colon or
// semicolon, a closing parenthesis, corner bracket or quotation mark
// that ends a line and does not fit on it hangs past the line's end,
// where it would otherwise take the character before it to the next
// line, and that Writer's css.Office.HangPunctuation hangs no colon,
// semicolon or bracket. The DOCX converter's overflowPunctuation holds
// Word's prints.
func TestLineBreak_OverflowPunctuation(t *testing.T) {
	overflow := func(s *css.Style) { s.OverflowPunctuation = true }
	hang := func(s *css.Style) { s.HangPunctuation = true }
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []string
	}{
		{"hangs a fullwidth comma", sty(overflow), "漢字漢，漢", []string{"漢字漢，", "漢"}},
		{"hangs a semicolon", sty(overflow), "漢字漢；漢", []string{"漢字漢；", "漢"}},
		{"hangs a colon", sty(overflow), "漢字漢：漢", []string{"漢字漢：", "漢"}},
		{"Writer hangs no semicolon", sty(hang), "漢字漢；漢", []string{"漢字", "漢；漢"}},
		{"hangs a closing parenthesis", sty(overflow), "漢字漢）漢", []string{"漢字漢）", "漢"}},
		{"hangs a corner bracket", sty(overflow), "漢字漢」漢", []string{"漢字漢」", "漢"}},
		{"hangs a closing quotation mark", sty(overflow), "漢字漢”漢", []string{"漢字漢”", "漢"}},
		{"hangs no opening bracket", sty(overflow), "漢字漢（漢", []string{"漢字漢", "（漢"}},
		{"Writer hangs no bracket", sty(hang), "漢字漢）漢", []string{"漢字", "漢）漢"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(30, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_PullIn checks that, in a container of
// css.Style.CompressPunctuation and css.Style.OverflowPunctuation, the
// punctuation that ends a line past its end stays inside when the
// punctuation before it gives up the overflow, and hangs when it cannot
// or its own blank half holds the overflow (see pullsIn).
func TestLineBreak_PullIn(t *testing.T) {
	both := func(s *css.Style) { s.CompressPunctuation, s.OverflowPunctuation, s.NoSpacingTrim = true, true, true }
	tests := []struct {
		name  string
		width float64
		text  string
		// at is the position of the first line's last glyph, in px.
		at float64
	}{
		{"two commas give an em", 50, "漢，漢，漢。漢", 40},
		{"one comma gives too little", 50, "漢，漢漢漢。漢", 50},
		{"own half holds the overflow", 55, "漢，漢，漢。漢", 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(both)
			res := run(t, doc(el(st, txt(st, tt.text))), page(tt.width, 100))
			got, _ := lineTexts(res, 1)
			if len(got) != 2 || got[1] != "漢" {
				t.Fatalf("lines %q, want the last ideograph alone on the second", got)
			}
			first := texts(res, 1)[0]
			gs := first.run.Glyphs
			if x := (first.x + gs[len(gs)-1].X) / css.Pt; math.Abs(x-tt.at) > 0.01 {
				t.Errorf("last glyph at %v px, want %v", x, tt.at)
			}
		})
	}
}

// TestLineBreak_CompressPunctuation checks that, in a container of
// css.Style.CompressPunctuation, a line takes the next ideograph when
// the fullwidth closing punctuation before its end gives up the room it
// lacks, half an em at most, and narrows that punctuation to fit; a line
// with no such punctuation, or lacking more, breaks at natural widths
// (see punctRoom).
func TestLineBreak_CompressPunctuation(t *testing.T) {
	// Word keeps adjacent punctuation full width.
	word := func(s *css.Style) { s.NoSpacingTrim = true }
	compress := func(s *css.Style) { s.CompressPunctuation, s.NoSpacingTrim = true, true }
	tests := []struct {
		name  string
		st    *css.Style
		width float64
		text  string
		want  []string
		// at is the position of the first line's last glyph, in px.
		at float64
	}{
		{"takes an ideograph", sty(compress), 35, "漢，漢漢漢", []string{"漢，漢漢", "漢"}, 25},
		{"natural without the flag", sty(word), 35, "漢，漢漢漢", []string{"漢，漢", "漢漢"}, 20},
		{"no punctuation", sty(compress), 35, "漢漢漢漢漢", []string{"漢漢漢", "漢漢"}, 20},
		{"lacking more than half an em", sty(compress), 34, "漢，漢漢漢", []string{"漢，漢", "漢漢"}, 20},
		{"half an em in all", sty(compress), 34, "漢，，漢漢", []string{"漢，，", "漢漢"}, 20},
		{"not from the last character", sty(compress), 35, "漢漢漢）漢", []string{"漢漢", "漢）漢"}, 10},
		{"from an opening quotation mark", sty(compress), 35, "漢“漢漢漢", []string{"漢“漢漢", "漢"}, 25},
		{"not from one that starts the line", sty(compress), 35, "“漢漢漢漢", []string{"“漢漢", "漢漢"}, 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(tt.width, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Fatalf("lines %q, want %q", got, tt.want)
			}
			first := texts(res, 1)[0]
			gs := first.run.Glyphs
			if x := (first.x + gs[len(gs)-1].X) / css.Pt; math.Abs(x-tt.at) > 0.01 {
				t.Errorf("last glyph at %v px, want %v", x, tt.at)
			}
		})
	}
}

// TestLineBreak_JustifiedCompression checks Word 2013's rule for
// css.Style.CompressPunctuation (css.Style.WordRules 15): a justified line
// takes more text while the blank halves of its fullwidth punctuation,
// a quarter of an em each, give up the room it lacks, an opening one's
// before its glyph too; a left-aligned line breaks at natural widths
// (see justifiedBreak).
func TestLineBreak_JustifiedCompression(t *testing.T) {
	justified := func(s *css.Style) {
		s.CompressPunctuation, s.NoSpacingTrim, s.WordRules, s.TextAlign = true, true, 15, css.AlignJustify
	}
	left := func(s *css.Style) { s.CompressPunctuation, s.NoSpacingTrim, s.WordRules = true, true, 15 }
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []string
	}{
		{"three commas give half an em", sty(justified), "漢，漢，漢，漢漢漢", []string{"漢，漢，漢，漢漢", "漢"}},
		{"left-aligned", sty(left), "漢，漢，漢，漢漢漢", []string{"漢，漢，漢，漢", "漢漢"}},
		{"one comma gives a quarter", sty(justified), "漢，漢漢漢漢漢漢", []string{"漢，漢漢漢漢漢", "漢"}},
		{"opening brackets give theirs", sty(justified), "漢（漢（漢漢漢漢漢", []string{"漢（漢（漢漢漢漢", "漢"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(75, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_KeepHangul checks that css.Office.KeepHangul keeps two
// Hangul syllables on one line, Korean breaking at its spaces alone,
// while ideographs still break between each other.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, Korean paragraphs
//     wrap at their spaces alone, Han text between any two ideographs.
//   - litho/ods: cjk-cells and litho/odp: cjk-slides wrap their Korean
//     articles at spaces alone.
func TestLineBreak_KeepHangul(t *testing.T) {
	keep := func(s *css.Style) { s.KeepHangul = true }
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []string
	}{
		{"breaks between syllables", sty(), "가나다라마", []string{"가나다", "라마"}},
		{"keeps syllables together", sty(keep), "가나다라마", []string{"가나다라마"}},
		{"breaks at a space", sty(keep), "가 나다라", []string{"가 ", "나다라"}},
		{"breaks ideographs", sty(keep), "漢字漢字漢", []string{"漢字漢", "字漢"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(30, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_KeepEmoji checks that css.Office.KeepEmoji keeps two
// emoji on one line, a skin tone modifier ending the first, two flags,
// an emoji with the letters before and after it and an emoji after a
// closing parenthesis, the run of them moving whole to the next line,
// while a space and a Han character before an emoji still break.
//
// # Corpus evidence
//
//   - probe, docx: Word sets "A " and ten 36 point emoji, 49.43 points
//     each, on a line 468 points wide as "A" alone, then nine emoji, then
//     the tenth before " Z": no break between two emoji, where UAX #14
//     fills the first line with emoji. It sets "Abcdef" and ten emoji
//     as "Abcdef" and seven emoji, and an emoji before "abc" on the line
//     of the letters (see text.EmojiJoins).
//   - probe, docx: Word breaks no line between two flags nor after ")"
//     before an emoji, and breaks between a Han character and an emoji.
func TestLineBreak_KeepEmoji(t *testing.T) {
	keep := func(s *css.Style) { s.KeepEmoji = true }
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []string
	}{
		{"breaks between emoji", sty(), "A \U0001F600\U0001F602\U0001F970", []string{"A \U0001F600\U0001F602", "\U0001F970"}},
		{"keeps emoji together", sty(keep), "A \U0001F600\U0001F602\U0001F970", []string{"A ", "\U0001F600\U0001F602\U0001F970"}},
		{"after a modifier", sty(keep), "A \U0001F44D\U0001F3FD\U0001F602", []string{"A ", "\U0001F44D\U0001F3FD\U0001F602"}},
		{"breaks after letters", sty(), "A ab\U0001F600\U0001F602", []string{"A ab", "\U0001F600\U0001F602"}},
		{"keeps letters and emoji", sty(keep), "A ab\U0001F600\U0001F602", []string{"A ", "ab\U0001F600\U0001F602"}},
		{"keeps emoji and letters", sty(keep), "A \U0001F600\U0001F602ab", []string{"A ", "\U0001F600\U0001F602ab"}},
		{"breaks between flags", sty(), "A \U0001F1EB\U0001F1F7\U0001F1EF\U0001F1F5", []string{"A \U0001F1EB\U0001F1F7", "\U0001F1EF\U0001F1F5"}},
		{"keeps flags together", sty(keep), "A \U0001F1EB\U0001F1F7\U0001F1EF\U0001F1F5", []string{"A ", "\U0001F1EB\U0001F1F7\U0001F1EF\U0001F1F5"}},
		{"breaks after a parenthesis", sty(), "A ()\U0001F600", []string{"A ()", "\U0001F600"}},
		{"keeps a parenthesis and an emoji", sty(keep), "A ()\U0001F600", []string{"A ", "()\U0001F600"}},
		{"breaks after Han", sty(keep), "A \u6F22\U0001F600\U0001F602", []string{"A \u6F22", "\U0001F600\U0001F602"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(40, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_KeepInWord checks that css.Office.KeepInWord keeps a
// closing parenthesis or bracket, a solidus, a question or an exclamation
// mark on one line with what follows it, the run moving whole to the next
// line, while a space or a hyphen after it still breaks.
func TestLineBreak_KeepInWord(t *testing.T) {
	keep := func(s *css.Style) { s.KeepInWord = true }
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []string
	}{
		{"breaks after a parenthesis", sty(), "A (b)+cd", []string{"A ", "(b)", "+cd"}},
		{"keeps a parenthesis with a sign", sty(keep), "A (b)+cd", []string{"A ", "(b)+cd"}},
		{"keeps a bracket with a parenthesis", sty(keep), "A [b](cd", []string{"A ", "[b](cd"}},
		{"breaks at a space after it", sty(keep), "A (b) cd", []string{"A ", "(b) ", "cd"}},
		{"breaks after a solidus", sty(), "A b/cd", []string{"A b/", "cd"}},
		{"keeps a solidus with a letter", sty(keep), "A b/cd", []string{"A ", "b/cd"}},
		{"keeps a question mark with a letter", sty(keep), "A b?cd", []string{"A ", "b?cd"}},
		{"keeps an exclamation mark with a letter", sty(keep), "A b!cd", []string{"A ", "b!cd"}},
		{"breaks after a hyphen", sty(keep), "A b-cd", []string{"A b-", "cd"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(40, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_ClusterAlone checks that css.Office.ClusterAlone sets a
// character too wide for its line alone on the line under overflow-wrap
// break-word, its space hanging after it, where an Office paragraph lets
// the word overflow.
func TestLineBreak_ClusterAlone(t *testing.T) {
	wrap := func(s *css.Style) { s.OverflowWrap = css.BreakWord }
	alone := func(s *css.Style) { s.OverflowWrap, s.ClusterAlone = css.BreakWord, true }
	tests := []struct {
		name string
		st   *css.Style
		want []string
	}{
		{"overflows by the word", sty(wrap), []string{"ab ", "cd"}},
		{"one character a line", sty(alone), []string{"a", "b ", "c", "d"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, "ab cd"))), page(1, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_HyphenBeforeDigit checks the opportunity Chromium opens
// after a hyphen-minus between an ASCII letter or digit and a digit, where
// UAX #14, LB25 keeps the hyphen with the number, under
// [Options.BrowserRules] alone.
func TestLineBreak_HyphenBeforeDigit(t *testing.T) {
	keepAll := sty(func(s *css.Style) { s.WordBreak = css.KeepAll })
	tests := []struct {
		name    string
		st      *css.Style
		text    string
		browser bool
		want    []string
	}{
		{"digits", sty(), "12-34-56", true, []string{"12-", "34-", "56"}},
		{"keep-all", keepAll, "12-34-56", true, []string{"12-", "34-", "56"}},
		{"after a letter", sty(), "a-12", true, []string{"a-", "12"}},
		{"minus sign", sty(), "%-12", true, []string{"%-12"}},
		{"office", sty(), "12-34-56", false, []string{"12-34-56"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Three Ahem letters a line.
			res := runWith(t, doc(el(tt.st, txt(tt.st, tt.text))), Options{Page: page(30, 100), BrowserRules: tt.browser})
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_WordHyphen checks the opportunity Word opens after a
// hyphen-minus before a letter or a digit, which UAX #14 closes, under
// Word's rules alone: between digits, after a letter, after a space and
// after a parenthesis.
func TestLineBreak_WordHyphen(t *testing.T) {
	word := sty(func(s *css.Style) { s.WordRules = 15 })
	tests := []struct {
		name string
		st   *css.Style
		text string
		want []string
	}{
		{"digits", word, "12-34-56", []string{"12-", "34-", "56"}},
		{"minus sign", word, "a -12", []string{"a -", "12"}},
		{"letter and digit", word, "ab-12", []string{"ab-", "12"}},
		{"parenthesis", word, "a(-12", []string{"a(-", "12"}},
		{"word-initial", word, "a -bc", []string{"a -", "bc"}},
		{"css minus sign", sty(), "a -12", []string{"a ", "-12"}},
		{"css digits", sty(), "12-34-56", []string{"12-34-56"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Three Ahem letters a line.
			res := run(t, doc(el(tt.st, txt(tt.st, tt.text))), page(30, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_WordHyphenLeastWidth keeps the hyphen between two digits
// whole in a box's min-content width under Word's rules, though a line
// breaks there: Word's autofit table does not narrow a column for it.
//
// # Corpus evidence
//
//   - poi/docx document/bib-chernigovka.netdo.ru_download_docs_17459.docx:
//     an autofit table of two columns whose text cells hold 102 year
//     ranges ("(1832-1898)"); Word breaks lines after their hyphens and
//     starts the text column at 145.6 points; with the break counted in
//     the cells' least width litho started it at 147.0, without it at
//     146.6, 545 of its lines then equal to Word's against 539.
func TestLineBreak_WordHyphenLeastWidth(t *testing.T) {
	st := sty(func(s *css.Style) {
		s.WordRules = 15
		s.Width = css.Dimension{Kind: css.MinContent}
	})
	n := el(st, txt(st, "12-34 a"))
	n.ID = "b"
	res := run(t, doc(n), page(100, 100))
	if got := res.Extents["b"].Width / css.Pt; !near(got, 50) {
		t.Errorf("min-content width %v, want 50", got)
	}
}

// TestLineBreak_WordKeepsASolidus checks that under Word's rules no line
// breaks after a solidus: an address too long for its line breaks where
// the line ends, as overflow-wrap breaks a long word.
func TestLineBreak_WordKeepsASolidus(t *testing.T) {
	word := func(s *css.Style) { s.WordRules, s.OverflowWrap = 15, css.BreakWord }
	css2 := func(s *css.Style) { s.OverflowWrap = css.BreakWord }
	tests := []struct {
		name string
		st   *css.Style
		want []string
	}{
		{"word breaks where the line ends", sty(word), []string{"ab/c", "def"}},
		{"css breaks after the solidus", sty(css2), []string{"ab/", "cdef"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, doc(el(tt.st, txt(tt.st, "ab/cdef"))), page(40, 100))
			got, _ := lineTexts(res, 1)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLineBreak_AtomicBesideNoBreakSpace breaks a line between U+00A0 and
// an inline-block on either side under browser rules (CSS Text 3, 5.1, as
// Chromium applies it to U+00A0 alone), and keeps U+202F glued.
func TestLineBreak_AtomicBesideNoBreakSpace(t *testing.T) {
	ib := func() *Node { return el(sty(display(css.InlineBlock), width(20), height(10))) }
	for _, tc := range []struct {
		name  string
		kids  func(*css.Style) []*Node
		lines int
	}{
		{"before the atomic inline", func(st *css.Style) []*Node { return []*Node{txt(st, "AB "), ib()} }, 2},
		{"after the atomic inline", func(st *css.Style) []*Node { return []*Node{ib(), txt(st, " CD")} }, 2},
		{"narrow no-break space", func(st *css.Style) []*Node { return []*Node{txt(st, "AB "), ib()} }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sty(width(30))
			rb := boxesWith(t, doc(el(st, tc.kids(st)...)), Options{Page: page(200, 200), BrowserRules: true})
			if got := len(kid(t, rb, 0, 0).lines); got != tc.lines {
				t.Errorf("%d lines, want %d", got, tc.lines)
			}
		})
	}
}
