package layout

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/hyphenation"
)

// lineWidths returns the content width of each line of the first block of
// root laid out at w px wide, in px.
func lineWidths(t *testing.T, root *Node, w float64) []float64 {
	t.Helper()
	rb := boxes(t, root, page(w, 100))
	var out []float64
	for _, l := range kid(t, rb, 0, 0).lines {
		out = append(out, contentWidth(l)/css.Pt)
	}
	return out
}

// CSS Text 3, 5.4: a soft hyphen is a hyphenation opportunity under
// hyphens manual and auto, and the line it ends shows the
// hyphenate-character; hyphens: none breaks no word there. A break whose
// hyphen overflows still ends a line nothing else ends.
func TestHyphens_SoftHyphen(t *testing.T) {
	tests := []struct {
		name  string
		set   func(*css.Style)
		width float64
		want  []float64
	}{
		// Ahem 10px: "aaa" and its hyphen, then "bbb".
		{"manual", nil, 45, []float64{40, 30}},
		{"auto", func(s *css.Style) { s.Hyphens = css.HyphensAuto }, 45, []float64{40, 30}},
		{"none", func(s *css.Style) { s.Hyphens = css.HyphensNone }, 45, []float64{60}},
		{"string", func(s *css.Style) { s.HyphenateCharacter = css.HyphenateCharacter{Given: true, Text: "--"} }, 55, []float64{50, 30}},
		{"empty string", func(s *css.Style) { s.HyphenateCharacter = css.HyphenateCharacter{Given: true} }, 45, []float64{30, 30}},
		{"overflowing hyphen", nil, 35, []float64{40, 30}},
		{"no break", nil, 65, []float64{60}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mods []func(*css.Style)
			if tt.set != nil {
				mods = append(mods, tt.set)
			}
			st := sty(mods...)
			got := lineWidths(t, doc(el(st, txt(st, "aaa­bbb"))), tt.width)
			if len(got) != len(tt.want) {
				t.Fatalf("lines %v, want %v", got, tt.want)
			}
			for i := range got {
				if !near(got[i], tt.want[i]) {
					t.Errorf("lines %v, want %v", got, tt.want)
				}
			}
		})
	}
}

// linesOf lays text out in Ahem 10px, in a block of language lang w px
// wide, under the browser rules or not, and returns its line widths.
func linesOf(t *testing.T, text, lang string, w float64, browser bool, mods ...func(*css.Style)) []float64 {
	t.Helper()
	st := sty(append([]func(*css.Style){func(s *css.Style) { s.Hyphens = css.HyphensAuto }}, mods...)...)
	root := doc(&Node{Kind: Element, Style: st, Lang: lang, Children: []*Node{txt(st, text)}})
	rb := boxesWith(t, root, Options{Page: page(w, 400), BrowserRules: browser})
	var out []float64
	for _, l := range kid(t, rb, 0, 0).lines {
		out = append(out, contentWidth(l)/css.Pt)
	}
	return out
}

// CSS Text 3, 5.4: under hyphens: auto a word of a language with
// patterns breaks at its last hyphenation point that fits, the line
// ending with the hyphenate-character; "information" is
// in-for-ma-tion in US English.
func TestHyphens_Auto(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		lang    string
		width   float64
		browser bool
		mods    []func(*css.Style)
		want    []float64
	}{
		{"office", "information", "en-US", 75, false, nil, []float64{60, 60}},
		{"office wider", "information", "en-US", 85, false, nil, []float64{80, 40}},
		{"manual", "information", "en-US", 75, false, []func(*css.Style){func(s *css.Style) { s.Hyphens = css.HyphensManual }}, []float64{110}},
		{"no patterns", "information", "da", 75, false, nil, []float64{110}},
		{"no language", "information", "", 75, false, nil, []float64{110}},
		{"digit", "informat1on", "en-US", 75, false, nil, []float64{110}},
		{"word limit", "information", "en-US", 75, false, []func(*css.Style){func(s *css.Style) { s.HyphenateLimitChars.Word = 12 }}, []float64{110}},
		{"before limit", "information", "en-US", 75, false, []func(*css.Style){func(s *css.Style) { s.HyphenateLimitChars.Before = 3 }}, []float64{60, 60}},
		{"after limit", "information", "en-US", 85, false, []func(*css.Style){func(s *css.Style) { s.HyphenateLimitChars.After = 5 }}, []float64{60, 60}},
		{"no caps", "INFORMATION aaa", "en-US", 75, false, []func(*css.Style){func(s *css.Style) { s.HyphenateNoCaps = true }}, []float64{110, 30}},
		{"caps", "INFORMATION aaa", "en-US", 75, false, nil, []float64{60, 60, 30}},
		{"no last word", "information", "en-US", 75, false, []func(*css.Style){func(s *css.Style) { s.HyphenateNoLastWord = true }}, []float64{110}},
		{"ladder", "information information", "en-US", 95, false, []func(*css.Style){func(s *css.Style) { s.HyphenateLadder = 1 }}, []float64{80, 40, 80, 40}},
		{"no ladder", "information information", "en-US", 95, false, nil, []float64{80, 80, 90}},
		{"joined words", "aaa_information_x", "en-US", 105, false, nil, []float64{100, 80}},
		{"browser", "information aaa", "en-US", 75, true, nil, []float64{60, 60, 30}},
		{"browser last word", "aaa information", "en-US", 115, true, nil, []float64{30, 110}},
		{"browser last word wider than the line", "aaa information", "en-US", 75, true, nil, []float64{30, 60, 60}},
		{"browser one word", "information", "en-US", 75, true, nil, []float64{60, 60}},
		{"browser capital", "Information aaa", "en-US", 75, true, nil, []float64{110, 30}},
		{"browser German capital", "Information aaa", "de", 75, true, nil, []float64{60, 60, 30}},
		{"browser joined words", "aaa_information_x", "en-US", 105, true, nil, []float64{170}},
		{"browser punctuation", "(information), aaa", "en-US", 75, true, nil, []float64{70, 80, 30}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := linesOf(t, tt.text, tt.lang, tt.width, tt.browser, tt.mods...)
			if len(got) != len(tt.want) {
				t.Fatalf("lines %v, want %v", got, tt.want)
			}
			for i := range got {
				if !near(got[i], tt.want[i]) {
					t.Errorf("lines %v, want %v", got, tt.want)
				}
			}
		})
	}
}

// Under the browser rules a word before a forced break is no paragraph's
// last: it breaks where its hyphen fits, as Chromium breaks "aaaa organi-"
// before a br.
func TestHyphens_BrowserWordBeforeABreak(t *testing.T) {
	st := sty(func(s *css.Style) { s.Hyphens = css.HyphensAuto })
	root := doc(&Node{Kind: Element, Style: st, Lang: "en-US", Children: []*Node{txt(st, "aaa information"), br(st), txt(st, "x")}})
	rb := boxesWith(t, root, Options{Page: page(115, 400), BrowserRules: true})
	var got []float64
	for _, l := range kid(t, rb, 0, 0).lines {
		got = append(got, contentWidth(l)/css.Pt)
	}
	if want := []float64{100, 60, 10}; len(got) != len(want) || !near(got[0], want[0]) || !near(got[1], want[1]) || !near(got[2], want[2]) {
		t.Errorf("lines %v, want %v", got, want)
	}
}

// A word far longer than the hyphenator reads, broken a character a line
// by overflow-wrap, costs each line the characters around its overflow
// up to hyphenation.MaxWord, not the whole word: and text joined by
// connectors costs a minimum word length no more than the minimum.
func TestHyphens_LongWordReadsBoundedAroundEachLine(t *testing.T) {
	const n = 4_000
	tests := []struct {
		name string
		text string
		mods []func(*css.Style)
	}{
		{"word", strings.Repeat("a", n), nil},
		{"joined", strings.Repeat("a_", n/2), []func(*css.Style){func(s *css.Style) { s.HyphenateLimitChars.Word = 5 }}},
	}
	for _, tt := range tests {
		for _, browser := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s browser %v", tt.name, browser), func(t *testing.T) {
				mods := append([]func(*css.Style){func(s *css.Style) {
					s.Hyphens = css.HyphensAuto
					s.OverflowWrap = css.BreakWord
				}}, tt.mods...)
				st := sty(mods...)
				root := doc(&Node{Kind: Element, Style: st, Lang: "en-US", Children: []*Node{txt(st, tt.text)}})
				pb := page(10, 400)
				e := newEngine(context.Background(), ahem(t), Options{Page: pb, BrowserRules: browser}, pb.Width, pb.Height)
				e.layoutRoot(e.generate(root))
				if e.err != nil {
					t.Fatalf("layout: %v", e.err)
				}
				if most := 4 * (hyphenation.MaxWord + 2) * n; e.hyphenSteps > most {
					t.Errorf("%d characters read %d, want at most %d", n, e.hyphenSteps, most)
				}
			})
		}
	}
}
