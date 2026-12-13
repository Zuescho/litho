package docx

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// autospace returns the text-autospace of a paragraph of the properties
// pp: Word puts a space between East Asian text and Latin letters unless
// autoSpaceDE is off, and between East Asian text and digits unless
// autoSpaceDN is off, both on when no level states them (ECMA-376 Part
// 1, 17.3.1.2 and 17.3.1.3). It sets neither in a document that bypasses
// Word's East Asian layout, one whose compatibility settings leave out
// useFELayout (17.15.3.3).
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/columns/columns1.docx
//     and page_layout/page_layout_big_file/column2.docx, the same text,
//     under useFELayout: Word sets 778 boundaries between Han and ASCII
//     digits or letters 2.75 to 2.87 points apart in the first, whose
//     paragraphs state nothing, and 748 at 0.00 to 0.06 in the second,
//     whose paragraphs turn autoSpaceDE and autoSpaceDN off.
//   - litho/docx para-text-alignment, of compatibility mode 15 without
//     useFELayout: Word sets "中文English混排123数字" alike in a paragraph
//     of autoSpaceDE and autoSpaceDN on and one of both off, no boundary
//     wider than 0.25 points.
//   - poi/docx integration/stress019.docx: Word spaces katakana and
//     hiragana from Latin letters and digits as Han.
func (d *document) autospace(pp paraProps) css.TextAutospace {
	if !d.settings.eastAsianLayout {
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
