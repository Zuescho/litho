package docx

import (
	"cmp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// fontSlot is the w:rFonts slot a character of a run is set in (ECMA-376
// Part 1, 17.3.2.26): the run's ASCII, high ANSI or East Asian typeface.
// Complex script text takes the run's cs typeface by its w:cs and w:rtl
// alone ([document.complexStyle]).
type fontSlot uint8

const (
	slotASCII fontSlot = iota
	slotHAnsi
	slotEastAsia
)

// wordSlot returns the slot Word sets r in (MS-OI29500, 2.1.88, Part 1
// Section 17.3.2.26: its table of Unicode blocks), in a run whose
// w:rFonts hint is eastAsia (hint) and whose East Asian language is
// Chinese (chinese). Basic Latin, the right-to-left scripts and their
// presentation forms take the ASCII typeface; the Han, kana, Hangul and Yi
// blocks, CJK symbols and punctuation, the compatibility, small and
// fullwidth forms and every character past the Basic Multilingual Plane
// the East Asian one; the blocks the scripts share, from Latin-1 to the
// Dingbats and the Private Use Area, the high ANSI one, or the East Asian
// one under the hint (some Latin letters only in a Chinese run).
//
// # Corpus evidence
//
//   - litho/docx intl-cjk-layout, run-font-slots, styles-docdefaults: Word
//     draws each of the 26 spaces after an ideograph the references let
//     a run be read against in the run's ASCII face (Calibri, 2.49 at 11
//     points), not its East Asian one.
//   - openxmlsdk/docx: of the spaces between two ideographs in seven
//     references, 2,066 are drawn in Times New Roman, the ASCII face of
//     their runs; those drawn in SimSun are ideographic spaces or runs
//     whose ASCII face is SimSun.
//   - litho/docx para-text-alignment: Word sets the quotation marks “”
//     of runs of hint eastAsia, eastAsia SimSun and lang zh-CN in SimSun,
//     1 em wide, 42 glyphs to a line of 11 points.
//   - litho/docx run-font-slots: Word sets “quotes”, ‘ambiguous’ and the
//     quotation marks around 引号 of a run of hint eastAsia, ascii Courier
//     New and eastAsia Noto Sans CJK JP in its East Asian stand-in, MS
//     Mincho, the run's other punctuation in Courier New; ëéü of a run of
//     ascii Arial and hAnsi Cambria in Cambria; Hebrew without w:rtl in
//     the run's ASCII Arial.
//   - litho/docx intl-ruby: Word sets the ō, ó and ī of pinyin ruby of
//     hint eastAsia and lang zh-CN in an East Asian face, 2.75 wide at
//     5.5 points, the other letters in Calibri.
func wordSlot(r rune, hint, chinese bool) fontSlot {
	ea := func(on bool) fontSlot {
		if on {
			return slotEastAsia
		}
		return slotHAnsi
	}
	switch {
	case r < 0x80:
		return slotASCII
	case r < 0xa0:
		return slotHAnsi
	case r <= 0xff:
		return ea(hint && (latin1EastAsian(r) || chinese && latin1Chinese(r)))
	case r <= 0x2af, r >= 0x1e00 && r <= 0x1eff:
		return ea(hint && chinese)
	case r >= 0x3d0 && r <= 0x3ff:
		return slotHAnsi
	case r <= 0x4ff:
		return ea(hint)
	case r >= 0x590 && r <= 0x7bf:
		return slotASCII
	case r >= 0x1100 && r <= 0x11ff:
		return slotEastAsia
	case r >= 0x2000 && r <= 0x27bf, r >= 0x2e80 && r <= 0x2eff, r >= 0xe000 && r <= 0xf8ff:
		return ea(hint)
	case r >= 0x2f00 && r <= 0x2fff, r >= 0x3000 && r <= 0x4dbf, r >= 0x4e00 && r <= 0x9faf,
		r >= 0xa000 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7af, r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe6f, r >= 0xff00 && r <= 0xffef, r > 0xffff:
		return slotEastAsia
	case r >= 0xfb00 && r <= 0xfb1c:
		return ea(hint)
	case r >= 0xfb1d && r <= 0xfdff, r >= 0xfe70 && r <= 0xfefe:
		return slotASCII
	}
	return slotHAnsi
}

// latin1EastAsian reports the Latin-1 characters a hint of eastAsia sends
// to the East Asian typeface: ¡ ¤ § ¨ ª soft hyphen ¯ ° ± ² ³ ´ ¶ · ¸ ¹ º
// ¼ ½ ¾ ¿ × ÷.
func latin1EastAsian(r rune) bool {
	switch r {
	case 0xa1, 0xa4, 0xa7, 0xa8, 0xaa, 0xad, 0xaf, 0xd7, 0xf7:
		return true
	}
	return r >= 0xb0 && r <= 0xb4 || r >= 0xb6 && r <= 0xba || r >= 0xbc && r <= 0xbf
}

// latin1Chinese reports the accented Latin-1 letters of pinyin a hint of
// eastAsia sends to the East Asian typeface in a Chinese run: à á è é ê ì
// í ò ó ù ú ü.
func latin1Chinese(r rune) bool {
	switch r {
	case 0xe0, 0xe1, 0xe8, 0xe9, 0xea, 0xec, 0xed, 0xf2, 0xf3, 0xf9, 0xfa, 0xfc:
		return true
	}
	return false
}

// runSlots are the slots of a run whose typefaces differ from its ASCII
// typeface, the first of its font families ([document.families]).
type runSlots struct {
	hAnsi, eastAsia string
	hint, chinese   bool
	// enclosed sets the circled numbers ① to ⑳ in the East Asian slot, as
	// Word sets the number of a decimalEnclosedCircle label ([labelSlots]).
	enclosed bool
}

// slotsOf returns the slots of run properties props: none where every
// slot names the ASCII typeface, and none where the East Asian typeface is
// Times New Roman and the ASCII and high ANSI ones are equal, where Word
// sets every character in the ASCII one (MS-OI29500, 2.1.88).
func slotsOf(props runProps) runSlots {
	f := props.fonts
	ascii := strings.TrimSpace(cmp.Or(f.ascii, f.hAnsi))
	hAnsi, ea := strings.TrimSpace(f.hAnsi), strings.TrimSpace(f.eastAsia)
	if strings.EqualFold(ea, "Times New Roman") && strings.EqualFold(ascii, cmp.Or(hAnsi, ascii)) {
		return runSlots{}
	}
	var s runSlots
	if hAnsi != "" && !strings.EqualFold(hAnsi, ascii) {
		s.hAnsi = hAnsi
	}
	if ea != "" && !strings.EqualFold(ea, ascii) {
		s.eastAsia = ea
	}
	s.hint = f.hint == "eastAsia"
	s.chinese = langIs(props.langEastAsia, "zh")
	return s
}

// of returns the slot r is set in, the ASCII one for a slot that names
// the ASCII typeface.
func (s runSlots) of(r rune) fontSlot {
	sl := wordSlot(r, s.hint, s.chinese)
	if s.enclosed && r >= 0x2460 && r <= 0x2473 {
		sl = slotEastAsia
	}
	switch {
	case sl == slotHAnsi && s.hAnsi != "", sl == slotEastAsia && s.eastAsia != "":
		return sl
	}
	return slotASCII
}

// split reports whether a run of these slots may set its characters in
// more than one typeface.
func (s runSlots) split() bool {
	return s.hAnsi != "" || s.eastAsia != ""
}

// span returns the slot of the first character of t and the length in
// bytes of the characters after it of the same slot. A character that
// joins the one before it ([joinsPrevious]) stays in its slot, so a
// cluster is never parted between two typefaces.
func (s runSlots) span(t string) (fontSlot, int) {
	r, n := utf8.DecodeRuneInString(t)
	sl := s.of(r)
	for n < len(t) {
		r, k := utf8.DecodeRuneInString(t[n:])
		if !joinsPrevious(r) && s.of(r) != sl {
			break
		}
		n += k
	}
	return sl, n
}

// joinsPrevious reports a character shaped with the one before it: a
// combining mark, a joiner or non-joiner, a variation selector or an emoji
// modifier.
func joinsPrevious(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc, unicode.Variation_Selector) ||
		r == '‌' || r == '‍' || r >= 0x1f3fb && r <= 0x1f3ff
}

// labelSlots returns the slots of a list label of run properties props
// (its paragraph mark's, merged with its level's) and number format
// format. Word sets a label's characters as it sets a run's, with two
// differences:
//
//   - an East Asian slot the label leaves unnamed takes MS Mincho unless
//     the label's East Asian language is Chinese or Korean, where a run
//     sets those characters in its ASCII typeface;
//   - the numbers of decimalEnclosedCircle, ① to ⑳, are East Asian text,
//     whatever the hint (decimalEnclosedCircleChinese's are not).
//
// # Corpus evidence
//
//   - probe, docx: enclosed-face prints the 64 decimalEnclosedCircle
//     labels of Calibri, Arial, Times New Roman and MS Mincho, with and
//     without hint eastAsia and w:lang eastAsia ja-JP, in MS Mincho where
//     no East Asian typeface is named and in MS Gothic where it is, their
//     period in the ASCII typeface; the bullets ○, ※, Ⅰ and ★ under hint
//     eastAsia in MS Mincho where none is named, in MS Gothic where it is,
//     and without the hint in the high ANSI typeface (or a fallback where
//     it lacks the character); its running text in the same runs keeps ①
//     and ○ in Calibri under the hint.
//   - probe, docx: ea-numbering prints decimalEnclosedCircle ① to ⑳ in MS
//     Mincho, the run's East Asian typeface, and decimalEnclosedCircleChinese
//     ① and ② in Calibri, its ASCII and high ANSI one.
//   - litho/docx, libreoffice/docx, openxmlsdk/docx, poi/docx: no label
//     of East Asian text leaves its East Asian typeface unnamed, nor does
//     any run of East Asian text.
func labelSlots(props runProps, format string) runSlots {
	if strings.TrimSpace(props.fonts.eastAsia) == "" && !chineseOrKorean(props.langEastAsia) {
		props.fonts.eastAsia = "MS Mincho"
	}
	s := slotsOf(props)
	s.enclosed = format == "decimalEnclosedCircle"
	return s
}

// chineseOrKorean reports an East Asian language of Chinese or Korean
// text, whose default East Asian typeface no print shows.
func chineseOrKorean(lang *string) bool {
	return langIs(lang, "zh") || langIs(lang, "ko")
}

// langIs reports whether the BCP 47 tag lang names the language code, in
// any case, without allocating.
func langIs(lang *string, code string) bool {
	if lang == nil || len(*lang) < len(code) || !strings.EqualFold((*lang)[:len(code)], code) {
		return false
	}
	return len(*lang) == len(code) || (*lang)[len(code)] == '-' || (*lang)[len(code)] == '_'
}

// slotNodes returns the text nodes of t in style st, one per stretch of
// characters of one slot ([runSlots.span]), each in its slot's typeface.
func (d *document) slotNodes(st *css.Style, t string, s runSlots) []*layout.Node {
	var out []*layout.Node
	var hSt, eaSt *css.Style
	for t != "" {
		sl, n := s.span(t)
		ns := st
		switch sl {
		case slotHAnsi:
			if hSt == nil {
				hSt = d.slotStyle(st, s.hAnsi)
			}
			ns = hSt
		case slotEastAsia:
			if eaSt == nil {
				eaSt = d.slotStyle(st, s.eastAsia)
			}
			ns = eaSt
		case slotASCII:
		}
		out = append(out, &layout.Node{Kind: layout.Text, Style: ns, Text: t[:n]})
		t = t[n:]
	}
	return out
}

// slotStyle returns the style of st whose first family is face.
func (d *document) slotStyle(st *css.Style, face string) *css.Style {
	own := *st
	own.FontFamilies = append([]string{face}, st.FontFamilies...)
	return d.share(&own)
}
