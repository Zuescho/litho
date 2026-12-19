package slides

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// eastAsianFace returns the East Asian typeface of rs (a:ea) when it is
// not its Latin one (a:latin), "" otherwise: the face PowerPoint sets
// the run's East Asian characters in ([eastAsianChar]).
func eastAsianFace(rs *RunStyle) string {
	i := int(rs.EastAsian) - 1
	if i <= 0 || i >= len(rs.Families) {
		return ""
	}
	return rs.Families[i]
}

// eastAsianChar reports whether PowerPoint sets r in a run's East Asian
// typeface rather than its Latin one: the ideographs, kana, Hangul, CJK
// punctuation and fullwidth forms, the enclosed alphanumerics, box
// drawing, geometric shapes, miscellaneous symbols and dingbats, and the
// Latin-1 symbols Word sets in the East Asian typeface under its East
// Asian hint; the curly quotation marks in Chinese and Japanese text
// (quotes). Spaces, Latin, Greek and Cyrillic letters, dashes, the
// ellipsis, bullets, arrows and mathematical operators keep the Latin
// typeface.
//
// # Corpus evidence
//
//   - probe, pptx: font-slots-slides, printed by PowerPoint for the web,
//     runs of a:latin Courier New, a:ea MS Gothic, a:cs Comic Sans MS and
//     a:sym Wingdings at 9 points, horizontal and eaVert, of lang en-US,
//     zh-CN and ja-JP: MS Gothic draws 中, かな, 、。「」, ＡＢ１２！,
//     §°±×÷, ①②⑴, ■□○●, ☆★♪ and ✓❶, and ‘’“” in zh-CN and ja-JP;
//     Courier New draws the spaces between ideographs, digits, ASCII
//     punctuation, αβγабв, –—―, …•, ←→∑√≠ and ‘’“” in en-US; a fallback
//     draws what Courier New lacks (‐ ⇒ ∀ in Cambria Math, ‥ ※ in MS
//     Mincho), never MS Gothic.
func eastAsianChar(r rune, quotes bool) bool {
	switch {
	case r < 0xa1:
		return false
	case r <= 0xff:
		return latin1EastAsian(r)
	case r == '‘', r == '’', r == '“', r == '”':
		return quotes
	}
	return r >= 0x1100 && r <= 0x11ff || r >= 0x2460 && r <= 0x27bf ||
		r >= 0x2e80 && r <= 0xa4cf || r >= 0xa960 && r <= 0xa97f || r >= 0xac00 && r <= 0xd7ff ||
		r >= 0xf900 && r <= 0xfaff || r >= 0xfe30 && r <= 0xfe4f || r >= 0xff00 && r <= 0xffef ||
		r >= 0x20000 && r <= 0x3ffff
}

// latin1EastAsian reports the Latin-1 symbols set in the East Asian
// typeface ([eastAsianChar]): those Word sets in it under its East Asian
// hint (MS-OI29500, 2.1.88).
func latin1EastAsian(r rune) bool {
	switch r {
	case 0xa1, 0xa4, 0xa7, 0xa8, 0xaa, 0xad, 0xaf, 0xd7, 0xf7:
		return true
	}
	return r >= 0xb0 && r <= 0xb4 || r >= 0xb6 && r <= 0xba || r >= 0xbc && r <= 0xbf
}

// quotesEastAsian reports whether a run of language lang sets the curly
// quotation marks in its East Asian typeface: Chinese and Japanese text.
func quotesEastAsian(lang string) bool {
	return langIs(lang, "zh") || langIs(lang, "ja")
}

// langIs reports whether the BCP 47 tag lang names the language code, in
// any case.
func langIs(lang, code string) bool {
	if len(lang) < len(code) || !strings.EqualFold(lang[:len(code)], code) {
		return false
	}
	return len(lang) == len(code) || lang[len(code)] == '-' || lang[len(code)] == '_'
}

// hasEastAsian reports whether t holds a character set in the East Asian
// typeface ([eastAsianChar]).
func hasEastAsian(t string, quotes bool) bool {
	for _, r := range t {
		if eastAsianChar(r, quotes) {
			return true
		}
	}
	return false
}

// eastAsianSpan returns whether the first character of t is set in the
// East Asian typeface and the length in bytes of the characters after it
// set in the same one. A character that joins the one before it stays
// with it, so a cluster is never parted between two typefaces.
func eastAsianSpan(t string, quotes bool) (bool, int) {
	r, n := utf8.DecodeRuneInString(t)
	ea := eastAsianChar(r, quotes)
	for n < len(t) {
		r, k := utf8.DecodeRuneInString(t[n:])
		if !joinsPrevious(r) && eastAsianChar(r, quotes) != ea {
			break
		}
		n += k
	}
	return ea, n
}

// joinsPrevious reports a character shaped with the one before it: a
// combining mark, a joiner or non-joiner, a variation selector or an emoji
// modifier.
func joinsPrevious(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc, unicode.Variation_Selector) ||
		r == '‌' || r == '‍' || r >= 0x1f3fb && r <= 0x1f3ff
}

// slotNodes returns the text nodes of t in style st, a run of style rs
// and language lang, when the run sets some of its characters in an East
// Asian typeface of its own ([eastAsianChar]): one node a stretch of
// characters of one typeface, the East Asian ones in a style led by that
// face. It returns nil for a run whose characters are all set in its
// Latin typeface.
func slotNodes(st *css.Style, t string, rs *RunStyle, lang string) []*layout.Node {
	face := eastAsianFace(rs)
	if face == "" {
		return nil
	}
	quotes := quotesEastAsian(lang)
	if !hasEastAsian(t, quotes) {
		return nil
	}
	var out []*layout.Node
	var eaSt *css.Style
	for t != "" {
		ea, n := eastAsianSpan(t, quotes)
		ns := st
		if ea {
			if eaSt == nil {
				own := *st
				own.FontFamilies = append([]string{face}, st.FontFamilies...)
				eaSt = &own
			}
			ns = eaSt
		}
		out = append(out, &layout.Node{Kind: layout.Text, Style: ns, Text: t[:n]})
		t = t[n:]
	}
	return out
}
