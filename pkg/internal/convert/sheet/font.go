package sheet

import (
	"context"
	"math"
	"strings"

	gofont "github.com/go-text/typesetting/font"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/officeface"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// The font of a cell no style names one for: Calc's default cell style,
// Liberation Sans 10 points, black.
const (
	defaultFamily   = "Liberation Sans"
	defaultFontSize = 10
)

// maxFontSize caps a cell's font size, in points. Anti-DoS guard, not
// spec-mandated: Excel stops at 409 points.
const maxFontSize = 1638

// font is a resolved cell font.
type font struct {
	families []string
	// substitute is [Font.Substitute].
	substitute string
	size       float64
	bold       bool
	italic     bool
	under      Underline
	strike     bool
	color      css.Color
	script     Script
	// excel sets a superscript or subscript as Excel does
	// ([font.scriptShape]).
	excel bool
	// theme marks a font of the theme's scheme ([Font.Theme]).
	theme bool
	// zoom, when positive, is the print scale the text is set at under
	// Excel's rules, which sets it in whole printer pixels ([font.apply]).
	zoom float64
}

// zeroFont reports a font that names nothing, which takes the default.
func zeroFont(f Font) bool {
	return len(f.Families) == 0 && f.Size == 0 && !f.Bold && !f.Italic && f.Underline == NoUnderline &&
		!f.Strike && f.Color.A == 0 && f.Script == Baseline
}

// resolveFont returns f with what it leaves zero taken from def, then
// from Calc's defaults.
func resolveFont(f, def Font) font {
	if zeroFont(f) {
		f = def
	}
	out := font{
		families: f.Families, substitute: f.Substitute, size: f.Size, bold: f.Bold, italic: f.Italic, under: f.Underline,
		strike: f.Strike, color: f.Color, script: f.Script, theme: f.Theme,
	}
	if len(out.families) == 0 {
		out.families, out.substitute = def.Families, def.Substitute
	}
	if len(out.families) == 0 {
		out.families = []string{defaultFamily}
	}
	if !numeric.Positive(out.size) {
		out.size = def.Size
	}
	if !numeric.Positive(out.size) {
		out.size = defaultFontSize
	}
	out.size = min(out.size, maxFontSize)
	if out.color.A == 0 {
		out.color = def.Color
	}
	if out.color.A == 0 {
		out.color = css.Color{A: 1}
	}
	return out
}

// overlay returns base with the run font r applied: what r names
// replaces base's.
func overlay(base font, r *Font) font {
	if r == nil {
		return base
	}
	out := base
	if len(r.Families) > 0 {
		out.families, out.substitute, out.theme = r.Families, r.Substitute, r.Theme
	}
	if r.Size > 0 {
		out.size = min(r.Size, maxFontSize)
	}
	out.bold, out.italic, out.under, out.strike, out.script = r.Bold, r.Italic, r.Underline, r.Strike, r.Script
	if r.Color.A > 0 {
		out.color = r.Color
	}
	return out
}

// scriptScale and the offsets are how Calc draws a superscript and a
// subscript: 58% of the size, raised 33% or lowered 33% (the "Automatic"
// position of SvxEscapementItem, DFLT_ESC_PROP and DFLT_ESC_AUTO).
const scriptScale = 0.58

// scriptShape returns how f draws a superscript or subscript: the share
// of its size it is set at and the share of its size its baseline moves
// up, negative for down. Under Excel's rules a script is set at two
// thirds of the size, a superscript raised half the size and a subscript
// lowered a fifth; Calc's are [scriptScale] and a third either way.
// ECMA-376 Part 1, 18.4.14 vertAlign names the position and leaves the
// size and the shift to the application.
//
// # Corpus evidence
//
//   - litho/xlsx: fonts prints a cell font of Calibri 11.04 superscript at
//     7.32 points (61 printer pixels of 92) raised 5.5 points, and of
//     subscript lowered 2.18; rich_text prints the runs of "H2O" and "mc2"
//     at 7.32 points, lowered 2.16 and raised 5.52 points; headers_footers_codes
//     and probe, xlsx, header scripts alike.
func (f font) scriptShape() (scale, shift float64) {
	switch {
	case f.script == Baseline:
		return 1, 0
	case f.excel && f.script == Superscript:
		return 2.0 / 3, 0.5
	case f.excel:
		return 2.0 / 3, -0.2
	case f.script == Superscript:
		return scriptScale, 0.33
	}
	return scriptScale, -0.33
}

// fontconfigAliases are the family names fontconfig reads as its generic
// families (fontconfig's 45-latin.conf and 49-sansserif.conf), which a
// book may name and LibreOffice resolves through fontconfig.
var fontconfigAliases = map[string]string{
	"sans":      "sans-serif",
	"serif":     "serif",
	"mono":      "monospace",
	"monospace": "monospace",
}

// substituteFamily is the face LibreOffice draws a family with that no
// installed font and no metric alias serves, in the pinned image.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf165180_date1904.xlsx (Aptos Narrow) and
//     sc/tdf134392.xlsx (FreeSans) print in Noto Sans.
const substituteFamily = "Noto Sans"

// ExcelSubstitute returns the face Excel prints family in when no
// installed font serves it: Arial for a family named in ASCII, and ""
// for one named in another script or for a Korean face of Windows by its
// English name ([text.OfficeEastAsianFamily]), an East Asian system face
// that Excel prints in itself and that falls back by script.
//
// # Corpus evidence
//
//   - litho/xlsx: fonts prints its cell of the family "No Such Font
//     Family" in Arial, "The" 18.95 points wide at 11 points as in its
//     Arial row.
//   - libreoffice/xlsx: sc/tdf134392.xlsx prints its cells of FreeSans in
//     Arial, the only face its reference embeds; poi/xlsx: 48495.xlsx,
//     whose Normal font is HelveticaNeue LightExt 10, in Arial, its
//     columns of 9.14 characters 56.26 points apart, Arial 10's digits of
//     46 printer pixels.
//   - poi/xlsx: 1_NoIden.xlsx prints its cells of 돋움 in Dotum, whose
//     columns Arial's digits would narrow.
func ExcelSubstitute(family string) string {
	for i := 0; i < len(family); i++ {
		if family[i] >= 0x80 {
			return ""
		}
	}
	if text.OfficeEastAsianFamily(family) {
		return ""
	}
	return "Arial"
}

// gothicEastAsianFamily is the face Excel prints the East Asian characters
// of a font in, whatever the theme's script fonts (a:font script="Jpan",
// "Hans" and the others) and the font record's charset say, unless its
// face is one of [minchoFaces]. Characters it lacks fall back further;
// Hangul takes the Korean face [text.FallbackExcel] links to MS Gothic or
// MS Mincho.
//
// # Corpus evidence
//
//   - litho/xlsx: dates_1900 prints the 年月日 and 令和 of its Calibri
//     cells of the minor scheme, under a theme whose Jpan face is 游ゴシック,
//     in MS Gothic.
//   - poi/xlsx: spreadsheet/49273.xlsx prints the simplified Chinese of
//     its cells named 宋体 (charset 134) in the minor scheme, under a theme
//     whose Hans face is 宋体, in MS Gothic, and the characters MS Gothic
//     lacks in Microsoft JhengHei; its rich run and cell named 宋体 outside
//     the scheme in SimSun. spreadsheet/55745.xlsx (宋体, charset 134),
//     51519.xlsx (宋体, charset 128) and 50299.xlsx (ＭＳ Ｐゴシック,
//     charset 128), all of the minor scheme under a theme whose Jpan face
//     is ＭＳ Ｐゴシック, print their Japanese and Chinese in MS Gothic.
//   - probe, xlsx: xlsx-cjk-theme prints the Japanese and the traditional
//     Chinese of its Calibri and Calibri Light cells of the minor and the
//     major scheme, charsets 0, 128, 134, 136 and 129 alike, in MS Gothic,
//     under a theme whose Jpan, Hant, Hans and Hang faces are 游ゴシック,
//     新細明體, 等线 and 맑은 고딕. xlsx-cjk-named prints those of its cells
//     named Calibri (charsets 0, 128, 134, 136 and 129), Arial, Britannic
//     Bold and No Such Face in MS Gothic, xlsx-cjk-faces those of Tahoma,
//     Segoe UI, Verdana, Microsoft Sans Serif and Aptos, and
//     xlsx-cjk-normal-simsun those of Calibri, Arial, Britannic Bold and No
//     Such Face under a Normal font of 宋体.
const gothicEastAsianFamily = "MS Gothic"

// minchoEastAsianFamily is the face Excel prints the East Asian characters
// of a font of one of [minchoFaces] in.
const minchoEastAsianFamily = "MS Mincho"

// minchoFaces are the faces, by their name in any case, whose East Asian
// characters Excel prints in [minchoEastAsianFamily], in the theme's
// scheme or outside it alike: the serif, monospaced and script faces
// measured. A face not listed takes [gothicEastAsianFamily]. The split
// follows no serif class of the face: Comic Sans MS, a sans-serif script
// face, and Lucida Sans Typewriter, a sans-serif monospaced one, take MS
// Mincho, so the list holds the faces measured and no others.
//
// # Corpus evidence
//
//   - probe, xlsx: xlsx-cjk-named prints the Japanese and the traditional
//     Chinese of its cells named Times New Roman in MS Mincho;
//     xlsx-cjk-faces those of Cambria, Georgia, Garamond, Book Antiqua,
//     Century, Courier New and Consolas; xlsx-cjk-faces2 those of
//     Constantia, Palatino Linotype, Bookman Old Style, Lucida Bright,
//     Bodoni MT, Rockwell, Century Schoolbook, Lucida Console, Lucida Sans
//     Typewriter and Comic Sans MS; xlsx-cjk-theme-tnr those of its cells
//     of a minor scheme whose Latin face is Times New Roman. The same
//     prints set those of Century Gothic, Franklin Gothic Medium, Gill Sans
//     MT, Corbel, Candara, Trebuchet MS, Arial Narrow, Impact, Arial Black
//     and Calibri Light in MS Gothic.
var minchoFaces = []string{
	"times new roman",
	"cambria",
	"georgia",
	"garamond",
	"book antiqua",
	"century",
	"courier new",
	"consolas",
	"constantia",
	"palatino linotype",
	"bookman old style",
	"lucida bright",
	"bodoni mt",
	"rockwell",
	"century schoolbook",
	"lucida console",
	"lucida sans typewriter",
	"comic sans ms",
}

// excelEastAsianFamily returns the face Excel prints the East Asian
// characters of f in: [minchoEastAsianFamily] for a face of
// [minchoFaces], [gothicEastAsianFamily] otherwise.
func (f font) excelEastAsianFamily() string {
	name := strings.TrimSpace(f.families[0])
	for _, m := range minchoFaces {
		if strings.EqualFold(name, m) {
			return minchoEastAsianFamily
		}
	}
	return gothicEastAsianFamily
}

// cssFamilies returns f's family list with fontconfig's aliases resolved,
// then the substitute of an unknown family: Excel's ([ExcelSubstitute])
// when excel is set, LibreOffice's otherwise, the face the style names
// ([Font.Substitute]) before [substituteFamily]. Under Excel's rules a
// font named in ASCII then takes the face of its East Asian characters
// ([font.excelEastAsianFamily]).
func (f font) cssFamilies(excel bool) []string {
	out := make([]string, 0, len(f.families)+3)
	for _, fam := range f.families {
		if g, ok := fontconfigAliases[strings.ToLower(strings.TrimSpace(fam))]; ok {
			fam = g
		}
		out = append(out, fam)
	}
	if excel && len(f.families) > 0 {
		if sub := ExcelSubstitute(f.families[0]); sub != "" {
			return append(out, sub, f.excelEastAsianFamily())
		}
	}
	if f.substitute != "" {
		out = append(out, f.substitute)
	}
	return append(out, substituteFamily)
}

// apply sets the font of st.
func (f font) apply(st *css.Style) {
	st.FontFamilies = f.cssFamilies(f.excel)
	st.FontSize = f.printedSize(f.size)
	st.FontWeight = 400
	if f.bold {
		st.FontWeight = 700
	}
	st.FontStyle = css.FontNormal
	if f.italic {
		st.FontStyle = css.FontItalic
	}
	st.Color = f.color
	st.TextDecoration = 0
	st.TextUnderlineOffset = css.Dimension{Kind: css.Auto}
	st.TextDecorationThickness = css.Dimension{Kind: css.Auto}
	switch f.under {
	case Single, SingleAccounting:
		st.TextDecoration |= css.Underline
		st.TextDecorationStyle = css.DecorationSolid
		if gap, thick, ok := f.excelUnderline(); ok {
			st.TextUnderlineOffset, st.TextDecorationThickness = css.Pts(gap), css.Pts(thick)
		}
	case Double, DoubleAccounting:
		st.TextDecoration |= css.Underline
		st.TextDecorationStyle = css.DecorationDouble
	case NoUnderline:
	}
	if f.strike {
		st.TextDecoration |= css.LineThrough
	}
	st.TextDecorationColor = f.color
	if f.script != Baseline {
		scale, shift := f.scriptShape()
		st.FontSize = f.printedSize(f.size * scale)
		st.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(f.size * shift)}
	}
}

// printedSize returns the size text of size points is set at: under
// Excel's rules, with a print scale ([font.zoom]), the size whose printed
// height at that scale is a whole number of printer pixels, the nearest
// ([excelPixel]), half a pixel rounding up; size otherwise.
//
// # Corpus evidence
//
//   - The Excel references of litho/xlsx, libreoffice/xlsx,
//     openxmlsdk/xlsx and poi/xlsx: of 14,409 cell texts and rich text
//     runs matched in their prints on sheets at 100%, 14,408 print at that
//     size: 7 at 6.96, 8 at 8.04, 9 at 9.00, 10 at 9.96 (1,359 runs), 11
//     at 11.04 (12,748 runs of 299 books), 12 at 12.00, 13 at 12.96, 14 at
//     14.04, 15 at 15.00, 16 at 15.96, 18 at 18.00, 20 at 20.04, 22 at
//     21.96, 24 at 24.00, 28 at 27.96 (the one other is the shrunk cell of
//     poi/xlsx ShrinkToFit.xlsx).
//   - litho/xlsx: scale_percent prints 14 points at 10, 50, 200 and 400%
//     at 1.44, 6.96, 27.96 and 56.04; poi/xlsx 45540_classic_Header.xlsx
//     10 points at 70, 80 and 90% at 6.96, 8.04 and 9.00; 47737.xlsx 10
//     points at 63% at 6.36 (52.5 pixels, up); the paper-fit sheets 11
//     points fitted to their papers at 4.08 to 11.04.
//   - poi/xlsx: 51519.xlsx, 200 columns of Calibri 11 on Letter, cuts its
//     third and fifth pages at the columns Excel cuts them at (48 and 179,
//     where text at 11 points cuts at 49 and 180).
//   - The headers and footers of the same references: &12 at 12.00, the
//     Normal 10 and 11 at 9.96 and 11.04, &14 at 14.04, and scaled with
//     the sheet (47737.xlsx &12 at 63%, 7.56; the paper-fit sheets).
//
// A cell shrunk to fit keeps the size it is shrunk to: poi/xlsx
// ShrinkToFit.xlsx prints at 2.16 points, which no stated size explains.
// Chart text is not cell text and keeps its own size: the charts of the
// same references print at 6.55, 6.58 and 10.66 points, off the grid.
func (f font) printedSize(size float64) float64 {
	if !f.excel || !numeric.Positive(f.zoom) {
		return size
	}
	return math.Round(size*f.zoom/excelPixel) * excelPixel / f.zoom
}

// wrapScale returns how much wider than its cell Excel lays out the
// wrapped text of font f set at the printer's size: it breaks the lines
// where the text set at its own size breaks ([font.printedSize]).
//
// # Corpus evidence
//
//   - poi/xlsx: 52716.xlsx breaks its wrapped Calibri 11 addresses
//     where they break at 11 points ("benjamin.ach|zet@wzu.uni-",
//     "mann@biblio|thek.uni-"), not at the 11.04 points it prints them
//     at, and fits its rows to those lines.
func (f font) wrapScale() float64 {
	if !numeric.Positive(f.size) {
		return 1
	}
	return f.printedSize(f.size) / f.size
}

// excelUnderline returns where Excel draws the single underline of a cell
// font of a face whose underline Office was measured on
// ([officeface.Underline]): the top of the line below the baseline and its
// thickness, each rounded to Excel's printer grid of 600 dots an inch
// ([excelPixel]), at least one dot thick; ok is false under Calc's rules
// and for any other face, which keeps the face's own metrics.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/52716.xlsx, 56644.xlsx, 61605.xlsx, 59775.xlsx,
//     litho/xlsx: hyperlinks, fonts, theme_custom: Excel draws the
//     underline of Calibri 11 text 1.20 points below the baseline, 0.72
//     thick, of Calibri 12 1.32 below, 0.84 thick; litho drew Carlito's,
//     0.75 below, 0.75 thick.
//   - libreoffice/xlsx: sc/forum-mso-en4-145327.xlsx: Calibri 10, 1.08
//     below, 0.60 thick.
//   - poi/xlsx: spreadsheet/53282b.xlsx: Arial 11, 1.20 below, 0.84
//     thick; 51626.xlsx and libreoffice/xlsx sc/tdf111876.xlsx: Arial 10,
//     1.08 below, 0.72 thick; 50755_workday_formula_example.xlsx: Arial
//     10 bold italic, 1.08 below, 1.08 thick; Liberation Sans, Arial's
//     stand-in, records its line 67 units of 2048 below the baseline.
//   - poi/xlsx: spreadsheet/62629_toMerge.xlsx: Calibri 8, 0.96 below,
//     0.48 thick, where Calibri's line at 0.109 em puts it 0.84 below;
//     libreoffice/xlsx: sc/tdf130104_indent.xlsx: Times New Roman 10, 1.08
//     below, 0.48 thick; poi/xlsx: openxml4j/50154.xlsx: Verdana 10, 0.84
//     below, 0.60 thick.
func (f font) excelUnderline() (gap, thick float64, ok bool) {
	if !f.excel || len(f.families) == 0 {
		return 0, 0, false
	}
	return officeface.Underline(f.families[0], f.bold, f.size, excelPixel)
}

// excelEmoji is the font setting of cell text under Excel's rules: emoji
// drawn as text, in a face of outlines where one covers them, as
// font-variant-emoji: text draws them (CSS Fonts 4, 6.12). Shared, never
// modified.
//
// # Corpus evidence
//
//   - litho/xlsx: intl_scripts: Excel prints the emoji of a cell in Segoe
//     UI Emoji outlines, in the text colour, where Word and PowerPoint
//     print the same font's colour layers.
var excelEmoji = &text.FontSettings{Emoji: text.EmojiText}

// textStyle returns the text stack's style of f under fallback, Excel's
// rules for [text.FallbackExcel] (see [builder.fallback]).
func (f font) textStyle(lang string, fallback text.Fallback) text.Style {
	w := 400
	if f.bold {
		w = 700
	}
	scale, _ := f.scriptShape()
	size := f.printedSize(f.size * scale)
	ts := text.Style{
		Families: text.BrowserFamilies(f.cssFamilies(f.excel || fallback == text.FallbackExcel), ""),
		Weight:   w,
		Italic:   f.italic,
		Size:     size,
		Lang:     lang,
		Fallback: fallback,
		Color:    typeset.Color{R: f.color.R, G: f.color.G, B: f.color.B, A: f.color.A},
		// Calc draws cell text without the font's kerning.
		NoKerning: true,
	}
	if fallback == text.FallbackExcel {
		ts.Settings = excelEmoji
	}
	return ts
}

// measurer measures strings in cell fonts, caching the widths.
type measurer struct {
	ctx   context.Context
	fonts *text.Fonts
	lang  string
	// fallback is the font fallback rule cell text is measured with.
	fallback text.Fallback
	// cache holds the width and the line height of each text measured, by
	// its font's key.
	cache map[measureKey]float64
	// lineCache holds the line measures of each font.
	lineCache map[lineKey]float64
	// keys holds the key of each font measured ([font.key]), so a cell
	// does not write its font's key again.
	keys map[fontID]string
	// prints holds the print table of each font ([measurer.printTable]).
	prints map[string]*printTable
	// hashes is the longest run of "#" a cell was filled with
	// ([pageBuilder.excelHashes]).
	hashes string
}

// measureKey is a text and the key of its font.
type measureKey struct {
	font, text string
}

// fontID tells fonts apart by what [font.key] reads, a font's families by
// the list's first element and length: two lists of one backing array and
// length are one list. Fonts apart here may share a key.
type fontID struct {
	families *string
	n        int
	size     float64
	bold     bool
	italic   bool
	script   bool
	excel    bool
	zoom     float64
}

// maxMeasureCache caps the cached widths. Anti-DoS guard, not
// spec-mandated: a cache that reaches it is emptied and fills again, so
// it keeps the widths measured last, which the next cells ask for.
const maxMeasureCache = 1 << 16

// remember caches v, the measure of k. A full cache is emptied first: the
// cell being laid out measures its text more than once, and a width a
// value fits by is measured again for its box ([pageBuilder.display]).
func (m *measurer) remember(k measureKey, v float64) {
	if len(m.cache) >= maxMeasureCache {
		clear(m.cache)
	}
	m.cache[k] = v
}

// newMeasurer returns a measurer of text in fonts. It keeps no line it
// shapes, only measures: its lines' glyph runs are laid out uncharged
// ([limits.WithLayoutRuns]) and each paragraph gives its items back once
// measured ([text.Paragraph.Release]).
func newMeasurer(ctx context.Context, fonts *text.Fonts, lang string) *measurer {
	return &measurer{ctx: limits.WithLayoutRuns(ctx), fonts: fonts, lang: lang, cache: map[measureKey]float64{}, lineCache: map[lineKey]float64{}, keys: map[fontID]string{}, prints: map[string]*printTable{}}
}

// key returns f.key(), written once for each font.
func (m *measurer) key(f font) string {
	id := fontID{n: len(f.families), size: f.size, bold: f.bold, italic: f.italic, script: f.script != Baseline, excel: f.excel, zoom: f.zoom}
	if len(f.families) > 0 {
		id.families = &f.families[0]
	}
	if k, ok := m.keys[id]; ok {
		return k
	}
	k := f.key()
	if len(m.keys) < maxMeasureCache {
		m.keys[id] = k
	}
	return k
}

// key returns the cache key of f.
func (f font) key() string {
	var b strings.Builder
	b.WriteString(strings.Join(f.families, ","))
	if f.substitute != "" {
		b.WriteByte(',')
		b.WriteString(f.substitute)
	}
	b.WriteByte('|')
	b.WriteString(strings.TrimRight(strings.TrimRight(formatSize(f.size), "0"), "."))
	if f.excel && f.zoom > 0 {
		b.WriteString("|z")
		b.WriteString(formatSize(f.zoom))
	}
	if f.bold {
		b.WriteString("|b")
	}
	if f.italic {
		b.WriteString("|i")
	}
	if f.script != Baseline {
		b.WriteString("|s")
		if f.excel {
			b.WriteString("x")
		}
	}
	return b.String()
}

// width returns the advance of s set in f on one line.
func (m *measurer) width(f font, s string) float64 {
	if s == "" {
		return 0
	}
	k := measureKey{font: m.key(f), text: s}
	if w, ok := m.cache[k]; ok {
		return w
	}
	w := m.runsWidth([]text.ParagraphRun{{Text: s, Style: f.textStyle(m.lang, m.fallback)}})
	m.remember(k, w)
	return w
}

// printedWidth returns the advance of s set in f on one line as Excel
// measures it on the printer it lays a printed sheet out for: the size
// rounded to whole printer pixels, each character's advance at that size
// rounded to a pixel. Excel decides by it whether a value fits its cell
// (ECMA-376 Part 1, 18.3.1.13 col leaves the measure to the application).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf165503.xlsx fills a 57.24 point column of
//     Calibri 11 with "#" for 01/03/2021, 53.76 points on the printer
//     (eight digits of 47 pixels, two slashes of 36), 53.29 at the font's
//     own advances, against 53.4 points between the cell's insets; the
//     "#" are set 46 pixels apart.
//   - poi/xlsx: 59106.xlsx fills a 57.24 point column for 02/29/2016 and
//     prints 03/09/2016 in a 58.8 point one.
//   - poi/xlsx: 48539.xlsx prints the General 0.785398163 as 0.7853982 in
//     a 59.64 point column of Calibri 11: nine digits of 47 pixels fit, ten
//     at the font's own 5.58 points would.
//   - libreoffice/xlsx: sc/orderOfCNumFmtElements.xlsx prints 103994.5272
//     as 103994.527 in a 59.16 point column of Arial 10: ten digits of 46
//     pixels, nine at the font's own 5.56 points.
func (m *measurer) printedWidth(f font, s string) float64 {
	if s == "" {
		return 0
	}
	t := m.printTable(f)
	if w, ok := t.width(s); ok {
		return w
	}
	ts := f.textStyle(m.lang, m.fallback)
	ts.Size = t.size
	w := 0.0
	if p, _, err := m.fonts.Shape(m.ctx, []text.ParagraphRun{{Text: s, Style: ts}}, text.ParagraphOptions{}); err == nil {
		defer p.Release()
		for i := range p.Len() {
			w += float64(math.Round(p.Advance(i)/excelPixel) * excelPixel)
		}
	}
	return w
}

// printedAdvance returns the advance of r in f at the size Excel's
// printer sets f in, unrounded, false when the face of f has no glyph
// for it.
func (m *measurer) printedAdvance(f font, r rune) (float64, bool) {
	return m.printTable(f).advance(r)
}

// printTable returns the advances Excel's printer sets the characters of
// f at, read once from the face of f.
func (m *measurer) printTable(f font) *printTable {
	// The table rounds the size to the printer's grid itself, at the
	// sheet's own scale.
	f.zoom = 0
	k := m.key(f)
	if t, ok := m.prints[k]; ok {
		return t
	}
	ts := f.textStyle(m.lang, m.fallback)
	t := &printTable{size: math.Round(ts.Size/excelPixel) * excelPixel}
	if fc := m.fonts.Match(ts); fc != nil {
		if gf := fc.GlyphFace(limits.BudgetFrom(m.ctx)); gf != nil && gf.Upem() > 0 {
			t.face, t.scale = gf, t.size/float64(gf.Upem())
		}
	}
	for r := rune(0); r < printASCII; r++ {
		t.ascii[r] = t.read(r)
	}
	if len(m.prints) < maxPrintTables {
		m.prints[k] = t
	}
	return t
}

// printASCII is how many runes from U+0000 a print table holds in an
// array; the others it reads on demand into a bounded map.
const printASCII = 128

// maxPrintTables caps the print tables a conversion keeps, one a font
// and size of its value cells, and maxPrintRunes the runes past ASCII a
// table keeps. Anti-DoS guards, not spec-mandated: a book uses a few
// fonts for its values, and a value's characters are digits, signs,
// separators and the letters of month names; a rune past the bound is
// measured by shaping.
const (
	maxPrintTables = 256
	maxPrintRunes  = 1024
)

// printTable holds the advances of the characters of one font at the size
// Excel's printer sets it in: what Excel's measure of a value sums, each
// rounded to a printer pixel, with no kerning or ligature. A table belongs
// to one conversion.
type printTable struct {
	size  float64
	face  *gofont.Face
	scale float64
	// ascii holds the advances of the runes below printASCII, negative
	// for a rune the face has no glyph for.
	ascii [printASCII]float64
	// more holds the advances of the runes past ASCII read so far.
	more map[rune]float64
}

// read returns the advance of r at the table's size, -1 when the face has
// no glyph for it.
func (t *printTable) read(r rune) float64 {
	if t.face == nil {
		return -1
	}
	gid, ok := t.face.NominalGlyph(r)
	if !ok {
		return -1
	}
	return float64(float64(t.face.HorizontalAdvance(gid)) * t.scale)
}

// advance returns the unrounded advance of r, false when the face has no
// glyph for it or r shapes with its neighbours (simplePrintRune).
func (t *printTable) advance(r rune) (float64, bool) {
	if r >= 0 && r < printASCII {
		a := t.ascii[r]
		return a, a >= 0
	}
	if !simplePrintRune(r) {
		return 0, false
	}
	if a, ok := t.more[r]; ok {
		return a, a >= 0
	}
	if len(t.more) >= maxPrintRunes {
		return 0, false
	}
	if t.more == nil {
		t.more = map[rune]float64{}
	}
	a := t.read(r)
	t.more[r] = a
	return a, a >= 0
}

// width returns the printed width of s, each advance rounded to a
// printer pixel, false when a character needs shaping.
func (t *printTable) width(s string) (float64, bool) {
	px := 0.0
	for _, r := range s {
		if r < 0x20 && r != '\t' {
			// A control character draws nothing.
			continue
		}
		a, ok := t.advance(r)
		if !ok {
			return 0, false
		}
		px += math.Round(a / excelPixel)
	}
	return float64(px * excelPixel), true
}

// simplePrintRune reports a rune past ASCII that a face sets alone, with
// its own advance: Latin, Greek and Cyrillic letters and the general
// punctuation, currency and letter-like symbols a number format writes.
// Other scripts may join or reorder and are shaped.
func simplePrintRune(r rune) bool {
	return r < 0x0300 || (r >= 0x0370 && r < 0x0483) || (r >= 0x2000 && r < 0x2190)
}

// runsWidth returns the widest line of the runs.
func (m *measurer) runsWidth(runs []text.ParagraphRun) float64 {
	p, _, err := m.fonts.Shape(m.ctx, runs, text.ParagraphOptions{})
	if err != nil {
		// A text that cannot be shaped measures nothing, as an empty one:
		// the page that draws it reports the failure, a cancelled ctx
		// included.
		return 0
	}
	defer p.Release()
	return p.MaxContent()
}

// textLineHeight returns the height of a line of the text s in the font
// f: the font's own, or the tallest of the faces the text falls back to
// for the characters the font lacks, as Calc's edit engine sets a line to
// its tallest portion.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf130104_indent.xlsx, rows of Calibri 10 point text and
//     Chinese text without a height of their own, prints them 15.65
//     points apart, the line of Noto Sans CJK's 14.5 points and the
//     padding, where its Latin rows are 12.75.
func (m *measurer) textLineHeight(f font, s string) float64 {
	h := m.lineHeight(f)
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return h
	}
	k := measureKey{font: m.key(f), text: "h\x00" + s}
	if v, ok := m.cache[k]; ok {
		return v
	}
	p, _, err := m.fonts.Shape(m.ctx, []text.ParagraphRun{{Text: s, Style: f.textStyle(m.lang, m.fallback)}}, text.ParagraphOptions{})
	if err == nil {
		defer p.Release()
		for _, sp := range p.Line(0, p.Len(), false).Spans {
			h = max(h, sp.Ascent+sp.Descent)
		}
	}
	m.remember(k, h)
	return h
}

// lineHeight returns the height of a line of f: its face's ascent plus
// descent, as Calc sizes a cell's text line.
func (m *measurer) lineHeight(f font) float64 {
	k := lineKey{'h', m.key(f)}
	if h, ok := m.lineCache[k]; ok {
		return h
	}
	ts := f.textStyle(m.lang, m.fallback)
	h := ts.Size * 1.2
	if fc := m.fonts.Match(ts); fc != nil {
		mt := fc.Metrics(ts.Size)
		if a := mt.Ascent + mt.Descent; a > 0 {
			h = a
		}
	}
	if len(m.lineCache) < maxMeasureCache {
		m.lineCache[k] = h
	}
	return h
}

// digit returns the advance of the widest digit of f, in font sizes, half
// one for a face without digits.
func (m *measurer) digit(f font) float64 {
	// The share is the same at any scale.
	f.zoom = 0
	k := lineKey{'w', m.key(f)}
	if w, ok := m.lineCache[k]; ok {
		return w
	}
	w := 0.0
	if fc := m.fonts.Match(f.textStyle(m.lang, m.fallback)); fc != nil {
		if gf := fc.GlyphFace(limits.BudgetFrom(m.ctx)); gf != nil && gf.Upem() > 0 {
			for r := '0'; r <= '9'; r++ {
				if gid, ok := gf.NominalGlyph(r); ok {
					w = max(w, float64(gf.HorizontalAdvance(gid))/float64(gf.Upem()))
				}
			}
		}
	}
	if !numeric.Positive(w) {
		w = 0.5
	}
	if len(m.lineCache) < maxMeasureCache {
		m.lineCache[k] = w
	}
	return w
}

// descent returns the descent of a line of f, the part of
// [measurer.lineHeight] below the baseline.
func (m *measurer) descent(f font) float64 {
	k := lineKey{'d', m.key(f)}
	if d, ok := m.lineCache[k]; ok {
		return d
	}
	ts := f.textStyle(m.lang, m.fallback)
	d := ts.Size * 0.2
	if fc := m.fonts.Match(ts); fc != nil {
		if mt := fc.Metrics(ts.Size); mt.Ascent+mt.Descent > 0 {
			d = mt.Descent
		}
	}
	if len(m.lineCache) < maxMeasureCache {
		m.lineCache[k] = d
	}
	return d
}

// printedLine returns the line GDI gives f on Excel's printer, in points:
// its face's ascent and descent each rounded to a printer pixel at f's
// size in whole pixels, and its line gap truncated, as the standard row
// sums them (xlsx standardRow).
func (m *measurer) printedLine(f font) float64 {
	// The line rounds the size to the printer's grid itself, at the
	// sheet's own scale.
	f.zoom = 0
	k := lineKey{'p', m.key(f)}
	if h, ok := m.lineCache[k]; ok {
		return h
	}
	ts := f.textStyle(m.lang, m.fallback)
	h := m.lineHeight(f)
	if fc := m.fonts.Match(ts); fc != nil {
		mt := fc.Metrics(1)
		em := math.Round(ts.Size / excelPixel)
		if px := math.Round(float64(mt.Ascent*em)) + math.Round(float64(mt.Descent*em)) + math.Floor(float64(mt.LineGap*em)+1e-9); px > 0 {
			h = px * excelPixel
		}
	}
	if len(m.lineCache) < maxMeasureCache {
		m.lineCache[k] = h
	}
	return h
}

// screenLine returns the line GDI gives f on a screen of 96 pixels an
// inch, in pixels, with the 2 pixels of a cell's insets: its face's ascent
// and descent each rounded to a pixel at f's size in whole pixels, and its
// line gap truncated, as the standard row sums them (xlsx standardRow).
func (m *measurer) screenLine(f font) float64 {
	k := lineKey{'s', m.key(f)}
	if h, ok := m.lineCache[k]; ok {
		return h
	}
	ts := f.textStyle(m.lang, m.fallback)
	em := math.Round(float64(ts.Size * 96 / 72))
	h := 2 + math.Round(float64(m.lineHeight(f)*96/72))
	if fc := m.fonts.Match(ts); fc != nil {
		mt := fc.Metrics(1)
		if px := math.Round(float64(mt.Ascent*em)) + math.Round(float64(mt.Descent*em)) + math.Floor(float64(mt.LineGap*em)+1e-9); px > 0 {
			h = 2 + px
		}
	}
	if len(m.lineCache) < maxMeasureCache {
		m.lineCache[k] = h
	}
	return h
}

// fittedRow returns the row Excel fits to a line of f, in screen pixels,
// where [excelFittedRows] lists f's first family at its size and another
// face draws it; false otherwise.
func (m *measurer) fittedRow(f font) (float64, bool) {
	if f.bold || f.italic || len(f.families) == 0 {
		return 0, false
	}
	family := strings.ToLower(strings.TrimSpace(f.families[0]))
	px, ok := excelFittedRows[excelFace{family, f.size}]
	if !ok {
		return 0, false
	}
	if fc := m.fonts.Match(f.textStyle(m.lang, m.fallback)); fc != nil && strings.EqualFold(fc.Family(), family) {
		return 0, false
	}
	return px, true
}

// served reports a font a face serves: one that falls through to
// [substituteFamily] without asking for it is not, and its measures are
// not the ones of the face the book names, whatever face draws it.
func (m *measurer) served(f font) bool {
	ts := f.textStyle(m.lang, m.fallback)
	f.substitute = ""
	ts.Families = text.BrowserFamilies(f.cssFamilies(false), "")
	fc := m.fonts.Match(ts)
	return fc != nil && (fc.Family() != substituteFamily || (len(f.families) > 0 && strings.EqualFold(strings.TrimSpace(f.families[0]), substituteFamily)))
}

// lineGap returns the line gap of f's face at f's size: the external
// leading GDI adds above a line's ascent, which Excel sets above the text
// of a cell and of a header part ([pageBuilder.excelShift]).
func (m *measurer) lineGap(f font) float64 {
	k := lineKey{'g', m.key(f)}
	if g, ok := m.lineCache[k]; ok {
		return g
	}
	g := 0.0
	ts := f.textStyle(m.lang, m.fallback)
	if fc := m.fonts.Match(ts); fc != nil {
		g = max(fc.Metrics(ts.Size).LineGap, 0)
	}
	if len(m.lineCache) < maxMeasureCache {
		m.lineCache[k] = g
	}
	return g
}

// lineKey keys [measurer.lineCache]: which measure of a line, and the
// font's key ([measurer.key]), so that a lookup builds no string.
type lineKey struct {
	measure byte
	font    string
}

// formatSize writes a font size for a cache key.
func formatSize(v float64) string {
	return strconvFloat(v)
}
