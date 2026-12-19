package docx

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// autospace returns the text-autospace of a paragraph of the properties
// pp: Word puts a space between East Asian text and Latin letters unless
// autoSpaceDE is off, and between East Asian text and digits unless
// autoSpaceDN is off, both on when no level states them (ECMA-376 Part
// 1, 17.3.1.2 and 17.3.1.3), in a document Word spaces
// ([document.eastAsianSpacing]).
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/columns/columns1.docx
//     and page_layout/page_layout_big_file/column2.docx, the same text,
//     of zh-CN defaults: Word sets 778 boundaries between Han and ASCII
//     digits or letters 2.75 to 2.87 points apart in the first, whose
//     paragraphs state nothing, and 748 at 0.00 to 0.06 in the second,
//     whose paragraphs turn autoSpaceDE and autoSpaceDN off.
//   - poi/docx integration/stress019.docx: Word spaces katakana and
//     hiragana from Latin letters and digits as Han.
func (d *document) autospace(pp paraProps) css.TextAutospace {
	if !d.eastAsianSpacing() {
		return 0
	}
	var a css.TextAutospace
	if pp.autoSpaceDE == nil || *pp.autoSpaceDE {
		a |= css.AutospaceIdeographAlpha
	}
	if pp.autoSpaceDN == nil || *pp.autoSpaceDN {
		a |= css.AutospaceIdeographNumeric
	}
	return a
}

// overflowPunctuation reports whether the punctuation that ends a line of
// a paragraph of the properties pp hangs past its end when it does not
// fit ([css.Style.OverflowPunctuation]): under useFELayout (ECMA-376 Part
// 1, 17.15.3.3) in a compatibility mode before Word 2013's (MS-DOCX, 2.3.4
// compatibilityMode), and from that mode under Word's East Asian spacing
// unless punctuation compresses (17.15.1.18), unless overflowPunct is off
// (17.3.1.21), on when no level states it.
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/page_layout/page_layout_big_file/pageBorders.docx,
//     doNotCompress, no paragraph stating overflowPunct: Word ends a
//     justified SimSun 12-point line with a fullwidth comma drawn whole
//     past the right margin, 517.34 against 505.30 points, the text
//     before it justified to the margin.
//   - openxmlsdk/docx bullet/bullet-simple1.docx: a line ending in a
//     fullwidth semicolon takes it although it needs 1.03 ems more than
//     the line holds.
//   - probe, docx: d70a-docx-compress-room and
//     d70b-docx-compress-room-nocompress, without useFELayout: Word moves
//     a fullwidth comma, full stop, semicolon, closing bracket or closing
//     corner bracket that would end a line 0.45 em past it to the next
//     line with the ideograph before it, under compressPunctuation and
//     doNotCompress alike; d71a-docx-compress-room-fe and
//     d71b-docx-compress-room-nocompress-fe, the same under useFELayout in
//     compatibility mode 15, left-aligned, move them too.
//   - probe, docx: cjk-compress-none, compatibility mode 15 under Word's
//     East Asian spacing without useFELayout, MS Mincho 11 points: the
//     justified lines end with 。 and 】 drawn from 539.9 points, past
//     the margin at 540, the text before them justified to it; the
//     left-aligned lines move the ideograph before the punctuation to the
//     next line, which the layout's rule for this mode follows. Under
//     compressPunctuation (cjk-compress-punct) no line hangs: the
//     justified ones narrow their punctuation to take it or move it.
func (d *document) overflowPunctuation(pp paraProps) bool {
	on := d.settings.eastAsianLayout && d.settings.compat < 15 || d.word2013EastAsian() && !d.settings.compressPunct
	return on && (pp.overflowPunct == nil || *pp.overflowPunct)
}

// word2013EastAsian reports a document of Word 2013's compatibility mode
// or later under Word's East Asian spacing ([document.eastAsianSpacing]),
// whose justified lines hang and compress punctuation by Word 2013's rule
// and whose kerned runs trim adjacent punctuation.
func (d *document) word2013EastAsian() bool {
	return d.settings.compat >= 15 && d.eastAsianSpacing()
}

// eastAsianSpacing reports whether Word puts its East Asian spacing in
// the document: under useFELayout (17.15.3.3), when the document states
// no run defaults (rPrDefault), which Word fills with its own, or when
// its run defaults name an East Asian face (rFonts eastAsia). Other run
// defaults, even empty, turn it off without useFELayout, whatever
// language they state or Latin face they name, and an East Asian face
// named through the theme (eastAsiaTheme) too; the runs' fonts, hints and
// languages, themeFontLang and characterSpacingControl do not decide it.
//
// # Corpus evidence
//
//   - probe, docx: d63a- and d63b-docx-autospace-gate, printed by Word for
//     the web, without run defaults: every case spaced, Han to Latin 2.75
//     points at 10.5, SimSun, Noto Sans CJK SC and MS Mincho with and
//     without hint eastAsia, with and without useFELayout.
//   - probe, docx: d64a- to d64g-docx-autospace (one setting a file, the
//     runs zh-CN, no useFELayout): spaced without run defaults, with
//     doNotCompress, compressPunctuation or themeFontLang en-US; unspaced
//     (gaps under 0.6 points) with run defaults of eastAsia en-US, or of
//     theme fonts and no language.
//   - probe, docx: d66a- to d66f-docx-autospace-defaults (no useFELayout):
//     unspaced, gaps under 0.25 points, with run defaults that are empty,
//     of a size alone, of eastAsia zh-CN, ja-JP or ko-KR, or of lang
//     zh-CN alone; d64a, the same file without run defaults, is spaced.
//   - probe, docx: d68d- to d68f-docx-autospace-fe (d64e, d66a and d66c
//     under useFELayout): spaced, Han to Latin 2.75 points at 11 and
//     10.5, with run defaults of eastAsia en-US, of a size alone and of
//     eastAsia zh-CN alike.
//   - probe, docx: autospace-d66d-eastasia-mincho and
//     autospace-d66d-ascii-calibri (compatibility mode 15), d66d with
//     rFonts eastAsia MS Mincho, or ascii Calibri alone, added to its run
//     defaults: Word for the web spaces the first, 中文 to English 2.75
//     points at 11 (76.03 to 78.78), and not the second, whose lines
//     print as d66d's.
//   - probe, docx: vert-autospace-control-m15, run defaults of ascii
//     Calibri and eastAsia MS Mincho: spaced, 2.75 at 11.
//   - litho/docx para-text-alignment and intl-cjk-layout, of run defaults
//     and no useFELayout: Word spaces no boundary between Han and Latin
//     text, none over 0.25 points; the 14 corpus documents under
//     useFELayout (columns1.docx, A4.docx, stress019.docx, chtoutline.docx
//     and the rest), all of zh-CN, zh-TW or ja-JP run defaults, are spaced.
func (d *document) eastAsianSpacing() bool {
	return d.settings.eastAsianLayout || d.styles == nil || !d.styles.runDefaults || d.styles.eastAsianDefaults
}

// wordAutospace returns the space, in points, Word puts between East
// Asian text and a Latin letter or digit in text of size points: a
// quarter of the size rounded up to a quarter point, which for sizes in
// half points is the size rounded up to a whole point, over 4. The space
// takes no part in a boundary beside a space, punctuation, symbols or
// fullwidth letters and digits.
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/columns/columns1.docx,
//     page_layout/page_layout_big_file/A4.docx, A5.docx, margin.docx:
//     826 boundaries of SimSun 10.5 points between Han and ASCII digits or
//     letters, 90 % of them 2.75 to 2.87 points apart, a quarter of the
//     size being 2.625.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/page_layout/page_layout_big_file/pageBorders.docx:
//     SimSun 12 points 3.00 apart on the lines that are not justified;
//     Indent_Spacing.docx, SimSun and Times New Roman 11.5 points, 3.00;
//     field/Field-more_field.docx and libreoffice/docx
//     ooxmlexport/chtoutline.docx, 18 points, 4.50.
//   - openxmlsdk/docx, poi/docx: no space beside fullwidth digits and
//     letters (183 boundaries), ASCII brackets, full stops, hyphens and
//     colons (65), symbols such as bullets, box lines and circled digits
//     (510), nor between a Han character and the space after it.
func wordAutospace(size float64) float64 {
	return math.Ceil(size-autospaceSlack) / 4
}

// autospaceSlack keeps a whole size that is off by a rounding error from
// being rounded up a further point.
const autospaceSlack = 1e-6
