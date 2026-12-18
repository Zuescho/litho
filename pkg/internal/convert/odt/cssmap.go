package odt

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// baseStyle returns the style every node starts from: CSS's initial
// values with the white space the converter already processed kept as it
// is (pre-wrap: ODF 1.3, Part 3, 6.1.2 collapses white space at import,
// and the converter does it), orphans and widows off, LibreOffice's
// default when a style sets neither, a word wider than its line broken
// where the line ends, as Writer breaks it, and Korean words kept whole.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, Korean paragraphs
//     under the Asian languages ko-KR and ja-JP alike wrap at their spaces
//     alone, never between two Hangul syllables, where Han text in the
//     same paragraphs breaks between any two ideographs.
func baseStyle() *css.Style {
	st := baseValue()
	return &st
}

// writerAutospace is the space Writer puts between an ideograph and a
// letter or digit of another script, in ems of the character before the
// boundary, unless the paragraph's style:text-autospace is none (ODF 1.3,
// Part 3, 20.402): the attribute's ideograph-alpha, Writer's default.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 prints
//     "日本語abc日本語" and "日本語123日本語" in Noto Sans CJK JP at 10.5 and
//     Liberation Serif at 12 points with 2.1 points after the ideographs
//     and 2.4 after the letters and digits, 4.0 after ideographs at 20
//     points, with and without the attribute ideograph-alpha; none under
//     none, nor beside a space, an ideographic full stop or brackets.
const writerAutospace = 0.2

// baseValue is [baseStyle] as a value, for a style built on the stack and
// then shared ([builder.share]).
func baseValue() css.Style {
	st := css.InitialValue()
	st.WhiteSpace = css.PreWrap
	st.OverflowWrap = css.BreakWord
	st.Orphans, st.Widows = 1, 1
	st.FontSize = defaultFontSize
	st.TabSize = css.Pts(defaultTabDistance)
	st.KeepHangul = true
	return st
}

// defaultTabDistance is the default tab stop distance when no style sets
// one, 1.25 cm, LibreOffice's default.
const defaultTabDistance = 1.25 * 72 / 2.54

// families returns the font family list of t. A part of a run in Asian
// text under an Asian family lists that family and the Noto CJK face
// LibreOffice draws the part with when no font serves it
// ([text.LibreOfficeAsianSubstitute]) alone: that face draws every
// character of the part it covers, the punctuation and spaces the part
// takes from around it included, never the western face. Other text lists
// the family of its script first, for a part in complex text; then the
// western family, the face LibreOffice substitutes for it when no font
// serves it ([text.LibreOfficeSubstitute], from its pitch and its
// generic family) and the generic family, then the asian and complex
// families, so Latin text in a missing western face takes the face
// LibreOffice substitutes for it, never the asian face, while the text
// stack's per-character fallback still finds the asian face for CJK text.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/abi11870-2.odt (Linux Libertine G, no
//     generic) prints in Noto Sans.
//   - libreoffice/docx: ooxmlexport/fdo73550.docx (Segoe UI, roman)
//     prints in Noto Serif.
//   - libreoffice/odt: odfexport/ruby-position.odt (Noto Sans CJK SC
//     Regular, which the image lacks, as the Asian family under Liberation
//     Serif) prints the U+02CB of its zh-CN annotation in Noto Sans CJK SC.
func (t textState) families() []string {
	var out []string
	seen := map[string]bool{}
	add := func(f string) {
		if f != "" && !seen[strings.ToLower(f)] {
			seen[strings.ToLower(f)] = true
			out = append(out, f)
		}
	}
	add(t.lead)
	// One return: a second one would keep the compiler from growing out
	// on the stack, and each call would allocate at every growth.
	if t.leadSubstitute != "" {
		add(t.leadSubstitute)
	} else {
		for i, f := range t.family {
			add(f)
			if i == 0 && f != "" {
				add(text.LibreOfficeSubstitute(f, t.fixed, odf.GenericFamily(t.generic)))
				add(odf.GenericFamily(t.generic))
			}
		}
		add(odf.GenericFamily(t.generic))
	}
	if len(out) == 0 {
		out = []string{"serif"}
	}
	return out
}

// applyText sets the text properties t gives on st. inline adds what a
// run carries and a paragraph does not: its decorations, background,
// raise and shadow; a raised run is scaled as style:text-position asks.
func applyText(st *css.Style, t textState, inline bool) {
	if !t.noAutospace {
		st.TextAutospace = css.AutospaceIdeographAlpha | css.AutospaceIdeographNumeric
		st.TextAutospaceSize = writerAutospace
	}
	st.FontFamilies = t.families()
	st.FontSize = t.size
	if st.FontSize <= 0 {
		st.FontSize = defaultFontSize
	}
	st.FontWeight = t.weight
	if st.FontWeight == 0 {
		st.FontWeight = 400
	}
	st.FontStyle = css.FontNormal
	if t.italic {
		st.FontStyle = css.FontItalic
	}
	st.Color = css.Color{A: 1}
	if t.color != nil {
		st.Color = *t.color
	}
	st.TextTransform = t.transform
	st.FontVariant = css.VariantNormal
	if t.smallCaps {
		st.FontVariant = css.SmallCaps
	}
	st.LetterSpacing = css.Dimension{Kind: css.Normal}
	if t.letterSet {
		st.LetterSpacing = css.Pts(t.letter)
	}
	// Writer kerns text whose style:letter-kerning is true (ODF 1.3, Part
	// 3, 20.316), and in a flat document text no style sets it for
	// ([newTextState]).
	st.FontKerning = css.KerningNone
	if t.kern {
		st.FontKerning = css.KerningNormal
	}
	st.TextScale = 0
	if t.scale > 0 && t.scale != 1 {
		st.TextScale = t.scale
	}
	t.hyphen.apply(st)
	if !inline {
		return
	}
	if t.rel > 0 {
		st.FontSize = t.size * t.rel
		st.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(t.pos * t.size)}
	}
	st.BackgroundColor = t.background
	var deco css.TextDecoration
	var line *decoLine
	for _, d := range []struct {
		l   *decoLine
		bit css.TextDecoration
	}{{&t.under, css.Underline}, {&t.through, css.LineThrough}, {&t.over, css.Overline}} {
		if d.l.on {
			deco |= d.bit
			if line == nil {
				line = d.l
			}
		}
	}
	st.TextDecoration = deco
	if line != nil {
		st.TextDecorationStyle = line.style
		st.TextDecorationColor = st.Color
		if line.color != nil {
			st.TextDecorationColor = *line.color
		}
		if line.bold {
			st.TextDecorationThickness = css.Pts(math.Max(st.FontSize/10, 1))
		}
	}
	// A character border draws around the run's text, its spacing
	// between them, and casts its shadow (20.183, 20.240, 20.349).
	st.Border = t.border
	for i, pt := range t.padding {
		st.Padding[i] = css.Pts(pt)
	}
	st.BoxShadow = nil
	if t.boxShadow != nil {
		st.BoxShadow = *t.boxShadow
	}
	for _, sh := range st.BoxShadow {
		// Writer gives a character shadow its room beside the run, on
		// the sides it falls (see [layout] writerEdges).
		st.Margin[css.Left] = css.Pts(max(-sh.X, 0))
		st.Margin[css.Right] = css.Pts(max(sh.X, 0))
		st.Margin[css.Top] = css.Pts(max(-sh.Y, 0))
		st.Margin[css.Bottom] = css.Pts(max(sh.Y, 0))
	}
	st.TextShadow = nil
	if t.shadow != nil {
		st.TextShadow = []css.Shadow{*t.shadow}
	}
	if t.relief != "" {
		// Relief approximated as a shadow a quarter point away: embossed
		// lights the text from the top left, engraved from the bottom
		// right.
		off := 0.25 * st.FontSize / defaultFontSize
		if t.relief == "engraved" {
			off = -off
		}
		st.TextShadow = append(st.TextShadow, css.Shadow{X: off, Y: off, Color: textShadowColor})
	}
}

// langTag returns the BCP 47 tag of t's language and country, "" for none.
func (t textState) langTag() string {
	if t.lang == "" || t.lang == "zxx" || t.lang == "none" {
		return ""
	}
	if t.country != "" && t.country != "none" {
		return t.lang + "-" + t.country
	}
	return t.lang
}

// faceMetrics returns the ascent with the line gap and the descent of the
// face t selects, over its font size, as LibreOffice measures a font: the
// external leading counts above the ascent, unless the document's
// settings leave it out ([externalLeading]). Liberation Serif's without
// fonts or a face.
func (b *builder) faceMetrics(t textState) (ascent, descent float64) {
	const fallbackAscent, fallbackDescent = 0.933, 0.216
	if b.fonts == nil {
		return fallbackAscent, fallbackDescent
	}
	key := strings.Join(t.families(), ",") + "|" + strconv.Itoa(t.weight) + "|" + strconv.FormatBool(t.italic)
	if m, ok := b.metricsCache[key]; ok {
		return m[0], m[1]
	}
	const size = 100
	ascent, descent = fallbackAscent, fallbackDescent
	if fc := b.fonts.Match(text.Style{Families: text.BrowserFamilies(t.families(), ""), Weight: max(t.weight, 100), Italic: t.italic, Size: size}); fc != nil {
		m := fc.Metrics(size)
		gap := m.LineGap
		if b.noLineGap {
			gap = 0
		}
		if a, d := (m.Ascent+gap)/size, m.Descent/size; a > 0 && a < 10 && d >= 0 && d < 10 {
			ascent, descent = a, d
		}
	}
	b.metricsCache[key] = [2]float64{ascent, descent}
	return ascent, descent
}

// escapedRoom returns the room a run of Writer's automatic escapement
// (ODF 1.3, Part 3, 20.374, "super" and "sub") leaves within the line of
// its full-size font: below a superscript, which rises until its ascent
// meets the full-size ascent ([builder.raise]), and above a subscript,
// the full-size ascent and descent less the run's own, (1 - its relative
// size) of them. Writer sizes the line of an escaped run by the full-size
// font, so a line of such runs alone is as tall as one of the font.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/footnote-collect-at-end-of-section.fodt
//     prints a paragraph holding two 58% superscript note citations of a
//     12-point Liberation Serif paragraph 13.8 points tall, its rule 2.86
//     points under it.
func (b *builder) escapedRoom(t textState) float64 {
	asc, desc := b.faceMetrics(t)
	return max(float64((asc+desc)*t.size)*(1-t.rel), 0)
}

// raise returns the baseline shift of a run in Writer's automatic
// escapement (ODF 1.3, Part 3, 20.374, "super" and "sub"): a superscript
// rises until its ascent meets the full-size ascent, a subscript drops
// until its descent meets the full-size descent.
func (b *builder) raise(t textState) float64 {
	asc, desc := b.faceMetrics(t)
	if t.auto > 0 {
		return asc * t.size * (1 - t.rel)
	}
	return -desc * t.size * (1 - t.rel)
}

// lineRatio returns the height of a line of the face t selects in
// LibreOffice's measure, ascent, descent and line gap, over its font size;
// 1.15, Liberation Serif's, without fonts.
func (b *builder) lineRatio(t textState) float64 {
	const fallback = 1.15
	if b.fonts == nil {
		return fallback
	}
	asc, desc := b.faceMetrics(t)
	if r := asc + desc; r > 0 {
		return r
	}
	return fallback
}

// lineRule sets the line spacing of a paragraph block st from the
// paragraph's line spacing p, its text properties being t (ODF 1.3, Part
// 3, 20.315 fo:line-height, 20.317 style:line-height-at-least and 20.318
// style:line-spacing), with Writer's rules (see [css.LineRule]): a
// percentage multiplies the line's natural height, the room added below
// the glyphs; a length makes every line that tall, the baseline at four
// fifths; at least is a minimum over single spacing, the room above the
// glyphs; a leading adds its room below each line and above the first. A
// paragraph that sets no line height is single spaced, 100%: Writer sizes
// it as it sizes a proportional spacing, not by CSS's normal line height,
// which splits the font's line gap above and below the glyphs and makes
// the paragraph's font a strut of every line. Every rule sizes the
// natural height of a line as Writer does (see [css.Office.WriterLines]).
//
// # Corpus evidence
//
//   - probe, odt: two lines of 12pt Liberation Serif with a 0.5 cm
//     style:line-spacing take 2 x 28 pt plus 14.2 pt.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, paragraphs setting
//     no line height and paragraphs at fo:line-height 100% print their
//     lines at the same baselines, a line of 8 point text in a 24 point
//     paragraph and a line holding a picture alone included.
func (b *builder) lineRule(st *css.Style, p paraState, t textState) {
	st.WriterLines = true
	switch p.line {
	case lineNormal:
		st.LineRule = css.LineRuleMultiple
		st.LineHeight = css.Dimension{Kind: css.Number, Value: 1}
	case lineProportional:
		st.LineRule = css.LineRuleMultiple
		st.LineHeight = css.Dimension{Kind: css.Number, Value: p.lineVal}
	case lineFixed:
		st.LineRule = css.LineRuleExact
		st.LineHeight = css.Pts(writerTwips(p.lineVal))
	case lineAtLeast:
		st.LineRule = css.LineRuleMultiple
		st.LineHeight = css.Dimension{Kind: css.Number, Value: 1}
		st.MinLineHeight = writerTwips(p.lineVal)
	case lineSpacing:
		// Writer adds the leading below the glyphs of each line, and once
		// more above the paragraph's first line, less the leading of the
		// paragraph before ([builder.spacing]).
		lead := paraLead(p)
		st.LineRule = css.LineRuleMultiple
		st.LineHeight = css.Dimension{Kind: css.Number, Value: 1 + lead/math.Max(b.lineRatio(t)*t.size, 1)}
		st.Padding[css.Top] = css.Pts(writerTwips(p.padding[css.Top]) + lead)
	}
}

// paraLead returns the leading of the paragraph spacing p, its
// style:line-spacing in whole twips, in points; 0 for any other spacing.
//
// Between two paragraphs Writer leaves the larger of their leadings, not
// their sum: the one under the last line of the first, grown to the
// second's when that is larger. A paragraph that starts a page, the
// first of the body or after a forced break, takes none above its first
// line.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, Liberation Serif 12
//     point paragraphs (276 twips a line) of style:line-spacing 0.2 and
//     0.5 cm in turn print their lines 389 and 559 twips apart, a
//     paragraph of 0.2 cm after one of 0.5 cm and the reverse 559, two of
//     0.2 cm 389, a plain paragraph after one of 0.2 cm and one of 0.2 cm
//     after a plain paragraph 389; a paragraph of 0.2 or 0.5 cm that
//     starts the body or follows a page break has its first baseline
//     where a plain paragraph's is.
func paraLead(p paraState) float64 {
	if p.line != lineSpacing {
		return 0
	}
	return writerTwips(max(p.lineVal, 0))
}

// writerTwips returns the length v, in points, in whole twips, rounded:
// Writer keeps a paragraph's fixed, minimum and added line height, its
// spacing above and below and its padding, and a table cell's padding,
// in twips, whatever unit the file states them in. The vertical lengths
// are taken so; the horizontal ones are left as the file states them.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, Liberation Serif 12
//     point paragraphs of fo:line-height, style:line-height-at-least,
//     style:line-spacing, fo:margin-top and fo:margin-bottom of 0.50 to
//     0.99 cm and 13 other lengths in cm, mm, in and pt (0.212 cm, 4.45
//     mm, 0.2125 in, 17.03 pt): every line pitch and every space between
//     paragraphs is the length in whole twips, rounded, in 315 of 315
//     (0.62 cm, 351.496 twips, gives 351; 0.65 cm, 368.504 twips, gives
//     369; 17.03 pt gives 341).
//   - probe, odt: table cells and bordered paragraphs of fo:padding 0.100
//     to 0.200 cm, 0.04 in, 0.0417 in, 1.3 mm and 2.65 pt: each row and
//     each paragraph is its line and twice the padding in whole twips,
//     rounded, in 50 of 50 (0.04 in, 57.6 twips, pads 58).
//   - litho/odt: paper-* sets Arial 10 point table rows of fo:padding
//     0.04 in 374 twips apart: 248 for the line at 108%, 58 above and
//     below, 10 for the border.
func writerTwips(v float64) float64 {
	return math.Round(v*20) / 20
}

// textAligns maps fo:text-align (ODF 1.3, Part 3, 20.216; XSL 1.0, 7.16.9)
// to css: start and end follow the paragraph's writing mode, start the
// right edge of a right-to-left paragraph, and a paragraph that sets no
// alignment is aligned start. A document LibreOffice or OpenOffice.org
// wrote reads start and end as left and right ([odf.AbsoluteStartEnd]).
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/tdf131812.odt, written by LibreOfficeDev
//     7.0: start and left print at the left margin, end and right at the
//     right one.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a document naming no
//     generator prints right-to-left paragraphs aligned start, and those
//     that set no alignment, at the right margin, aligned end at the left
//     one, left, right and center as they say.
var textAligns = map[string]css.TextAlign{
	"start": css.AlignStart, "end": css.AlignEnd, "left": css.AlignLeft,
	"right": css.AlignRight, "center": css.AlignCenter, "justify": css.AlignJustify,
}

// absoluteAligns are [textAligns]'s start and end in a document that
// reads them as left and right.
var absoluteAligns = map[string]css.TextAlign{"start": css.AlignLeft, "end": css.AlignRight}

// lineControl returns the widows and orphans of a paragraph of p, at
// least 1 each, as fo:widows and fo:orphans state them: 1 and 1 in a table
// cell, where Writer splits a row between any two lines of its cells.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/C4_must_start_on_p1.fodt sets fo:orphans 2
//     in its default style; LibreOffice prints the first line of a
//     three-line cell paragraph at the foot of page 1, one line where
//     two do not fit, and the other two on page 2.
func (b *builder) lineControl(p paraState) (widows, orphans int) {
	if b.inCell {
		return 1, 1
	}
	return max(p.widows, 1), max(p.orphans, 1)
}

// writerJustifyShrink is the share of a space Writer lets a justified line
// narrow to take one more word under settings.xml's
// JustifyLinesWithShrinking, the only word spacing option the document
// states; Writer then also weighs the narrowing against the widening
// leaving the word out needs ([layout] takes that rule under
// css.Office.WriterLines). ODF leaves the line breaking of justified text
// to the application (ODF 1.3, Part 3, 20.216 fo:text-align).
//
// # Corpus evidence
//
//   - probe, odt: 5,287 justified paragraphs of 2 to 16 spaces in
//     Liberation Mono 10 points: the overflow Writer takes is at most
//     0.243 to 0.248 of a space times the spaces of the line with the
//     word, 25% within the 0.1-point steps of the probe.
//   - libreoffice/odt layout/crashHyphen.fodt: 4 spaces of 3.89 points
//     narrow to 3.03 to keep a word 3.3 points past the line's end.
const writerJustifyShrink = 0.25

// applyPara sets the paragraph properties p gives on the block st, whose
// text properties t are already set. A right-to-left paragraph runs
// right to left with its margins mirrored.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a right-to-left
//     paragraph of fo:margin-left 50 mm, fo:margin-right 10 mm and
//     fo:text-indent 20 mm sets its lines 50 mm from the right margin and
//     10 mm from the left one, its first line indented on the right; its
//     fo:padding-left and fo:border-left stay on the left, under no
//     generator and under LibreOffice 7.6 alike.
func (b *builder) applyPara(st *css.Style, p paraState, t textState) {
	st.Display = css.Block
	rtl := strings.HasPrefix(p.writing, "rl")
	for i := range st.Margin {
		st.Margin[i] = css.Pts(p.margin[i])
		st.Padding[i] = css.Pts(p.padding[i])
	}
	for _, i := range [2]css.Side{css.Top, css.Bottom} {
		st.Margin[i] = css.Pts(writerTwips(p.margin[i]))
		st.Padding[i] = css.Pts(writerTwips(p.padding[i]))
	}
	if rtl {
		// Writer gives fo:margin-left to the start of a right-to-left
		// paragraph, its right, and fo:margin-right to its left, its
		// padding and borders staying where they are.
		st.Margin[css.Left], st.Margin[css.Right] = st.Margin[css.Right], st.Margin[css.Left]
	}
	st.HyphenateLadder = uint8(p.ladder) //nolint:gosec // at most maxHyphenLadder, 255
	st.Border = p.border
	strokeBorders(st)
	st.WriterIndents = true
	st.TabOverMargin = b.tabOverMargin
	st.TextIndent = css.Pts(p.indent)
	if a, ok := textAligns[p.align]; ok {
		st.TextAlign = a
		if a, ok := absoluteAligns[p.align]; ok && b.absoluteAlign {
			st.TextAlign = a
		}
	}
	st.TextAlignLast = css.AlignAuto
	if st.TextAlign == css.AlignJustify {
		// fo:text-align-last applies to a justified paragraph alone; its
		// last line is start-aligned otherwise (20.217).
		switch p.alignLast {
		case "justify":
			st.TextAlignLast = css.AlignJustify
		case "center":
			st.TextAlignLast = css.AlignCenter
		default:
			st.TextAlignLast = css.AlignStart
		}
		if b.shrinkSpaces {
			st.JustifyShrink = writerJustifyShrink
		}
	}
	b.lineRule(st, p, t)
	if p.keepNext {
		st.BreakAfter = css.BreakAvoid
	}
	if p.keepTogether {
		st.BreakInside = css.InsideAvoid
	}
	st.Widows, st.Orphans = b.lineControl(p)
	st.BreakBefore = pageBreak(p.breakBefore, st.BreakBefore)
	if br := pageBreak(p.breakAfter, css.BreakAuto); br != css.BreakAuto {
		st.BreakAfter = br
	}
	st.BackgroundColor = p.background
	if p.bgImage != nil {
		b.backgroundImage(st, p.bgImage)
	}
	st.BoxShadow = p.shadow
	if hasBorder(st.Border) {
		// Writer draws a bordered paragraph whole on each page it spans:
		// the bottom border before the cut, the top one after it.
		st.BoxDecorationBreak = css.DecorationCloneAll
	}
	st.TabStops = b.tabStops(p.tabs, p.margin[css.Left])
	if p.indent < 0 && (len(st.TabStops) == 0 || st.TabStops[0].Pos > 0) {
		// A hanging first line tabs to the paragraph's indent first.
		st.TabStops = append([]css.TabStop{{Pos: 0}}, st.TabStops...)
	}
	if p.tabDist > 0 {
		st.TabSize = css.Pts(p.tabDist)
	}
	if rtl {
		st.Direction = css.RTL
	}
	st.LineBreak = lineBreak(p)
	st.HangPunctuation = p.punctWrap != "simple"
}

// lineBreak returns the line breaking rule of the paragraph p: Writer's
// list of the characters a line does not start with under
// style:line-break strict, which is also its default, CSS's strict rule
// (CSS Text 3, 5.3: no break before a small kana or a prolonged sound
// mark), and none under normal, CSS's loose rule nearest it (ODF 1.3,
// Part 3, 20.334).
//
// # Corpus evidence
//
//   - litho/odt: ja-line-break: under strict, and under neither
//     attribute, Writer starts no line with 、, 。, ）, っ, ュ, ー or 々;
//     under normal, a line starts with each of them. Loose keeps 、, 。
//     and ） off a line's start.
func lineBreak(p paraState) css.LineBreak {
	if p.lineBreak == "normal" {
		return css.LineBreakLoose
	}
	return css.LineBreakStrict
}

// pageBreak maps fo:break-before and fo:break-after (ODF 1.3, Part 3,
// 20.191 and 20.192): page breaks the page, column the column. even-page
// and odd-page break the page and insert no blank page, as Writer prints
// them: a chapter starts on a right page through its master page's
// style:page-usage or an odd page number ([pageFlow.pageSide]).
//
// # Corpus evidence
//
//   - probe, odt: headings of fo:break-before odd-page or even-page, in a
//     common or an automatic style, and paragraphs of fo:break-after
//     odd-page, each start a new page in LibreOffice 26.8, numbered on
//     with no page left out ("Page 2 of 4" after a title page), with
//     skipped empty pages or kept.
func pageBreak(v string, cur css.Break) css.Break {
	switch v {
	case "page", "even-page", "odd-page":
		return css.Page
	case "column":
		return css.Column
	}
	return cur
}

// tabTypes maps style:type of a style:tab-stop (ODF 1.3, Part 3,
// 19.502) to its alignment.
var tabTypes = map[string]css.TabAlign{"left": css.TabLeft, "center": css.TabCenter, "right": css.TabRight, "char": css.TabDecimal}

// tabStops reads a style:tab-stops element (ODF 1.3, Part 3, 17.8) of a
// paragraph whose start indent is indent: the stops in increasing
// position, measured from the start of the paragraph's content box, its
// indent, which the layout measures them from. Writer counts the
// positions from the paragraph's indent when the document sets
// TabsRelativeToIndent, its default, and from the page area's edge
// otherwise, a stop before the indent then left out. The slice is never
// nil: a paragraph lays its tabs out the Office way, its custom stops
// first, then the multiples of TabSize.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/tdf117187.odt: the text after the tabs of
//     its paragraphs indented by 2.09 cm prints where LibreOffice prints
//     it once the stops count from the indent once.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, the text after a
//     tab to a left stop at 3 cm in a paragraph indented by 2 cm prints
//     5 cm from the page area's edge; with a first line indent of -1 cm,
//     the text after the first line's tab prints at the indent, 2 cm.
//   - libreoffice/odt: layout/tdf117245.odt: the item text after "2)" of
//     its paragraphs of a -1 in first line indent prints at their 1 in
//     indent, not on their right stop.
func (b *builder) tabStops(ts *odf.Element, indent float64) []css.TabStop {
	out := []css.TabStop{}
	if b.tabsRelative {
		indent = 0
	}
	for _, t := range ts.All(odf.NSStyle, "tab-stop") {
		pos, ok := odf.Length(t.A(odf.NSStyle, "position"))
		if !ok || pos < 0 {
			continue
		}
		if pos < indent {
			continue
		}
		if len(out) >= maxTabStops {
			b.warn("tab stops", warn.LimitReached, warn.Omitted, fmt.Sprintf("a paragraph's tab stops past %d are left out", maxTabStops))
			break
		}
		stop := css.TabStop{Pos: pos - indent, Align: tabTypes[t.A(odf.NSStyle, "type")]}
		switch t.A(odf.NSStyle, "leader-text") {
		case ".", "…":
			stop.Leader = css.TabLeaderDots
		case "-":
			stop.Leader = css.TabLeaderHyphens
		case "_":
			stop.Leader = css.TabLeaderUnderscore
		case "·":
			stop.Leader = css.TabLeaderMiddleDots
		case "", " ":
			if t.A(odf.NSStyle, "leader-text") == " " || t.A(odf.NSStyle, "leader-style") == "none" {
				break
			}
			switch t.A(odf.NSStyle, "leader-style") {
			case "dotted":
				stop.Leader = css.TabLeaderDots
			case "dash", "long-dash", "dot-dash", "dot-dot-dash":
				stop.Leader = css.TabLeaderHyphens
			case "solid":
				stop.Leader = css.TabLeaderUnderscore
			}
		default:
			// A leader character the contract has no value for fills
			// with the nearest: dots.
			stop.Leader = css.TabLeaderDots
			b.warn("tab-leader", warn.ContentUnsupported, warn.Approximated, "a tab leader character other than . - _ · is drawn as dots")
		}
		out = append(out, stop)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Pos < out[j-1].Pos; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// maxTabStops bounds the tab stops of one paragraph: 64. Anti-DoS guard,
// not spec-mandated: Writer's ruler holds a few dozen, and the layout
// scans them per tab.
const maxTabStops = 64

// backgroundImage sets the background picture a style:background-image
// names on st (ODF 1.3, Part 3, 17.3): its repeat and position.
func (b *builder) backgroundImage(st *css.Style, bi *odf.Element) {
	href := bi.A(odf.NSXLink, "href")
	if href == "" {
		if bi.Child(odf.NSOffice, "binary-data") != nil {
			b.warn("background-binary", warn.ContentUnsupported, warn.Omitted, "an inline background picture is not drawn")
		}
		return
	}
	st.BackgroundImage = pictureURL(href)
	switch bi.A(odf.NSStyle, "repeat") {
	case "no-repeat":
		st.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
	case "stretch":
		st.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
		st.BackgroundSize = css.BackgroundSize{Kind: css.SizeExplicit, Width: css.Dimension{Kind: css.Percent, Value: 1}, Height: css.Dimension{Kind: css.Percent, Value: 1}}
	}
	if pos := strings.Fields(bi.A(odf.NSStyle, "position")); len(pos) > 0 {
		at := map[string]float64{"left": 0, "top": 0, "center": 0.5, "right": 1, "bottom": 1}
		for _, p := range pos {
			v, ok := at[p]
			if !ok {
				continue
			}
			switch p {
			case "top", "bottom":
				st.BackgroundPosition[1] = css.Dimension{Kind: css.Percent, Value: v}
			case "left", "right":
				st.BackgroundPosition[0] = css.Dimension{Kind: css.Percent, Value: v}
			default:
				st.BackgroundPosition = [2]css.Dimension{{Kind: css.Percent, Value: v}, {Kind: css.Percent, Value: v}}
			}
		}
	}
}

// textWidth returns the advance of s set in st's font, 0 without fonts.
func (b *builder) textWidth(s string, st *css.Style) float64 {
	if b.fonts == nil || s == "" {
		return 0
	}
	ts := text.Style{Families: text.BrowserFamilies(st.FontFamilies, ""), Weight: st.FontWeight, Italic: st.FontStyle != css.FontNormal, Size: st.FontSize, Fallback: text.LibreOfficeFallback(st.FontFamilies), PrinterMetrics: b.printerMetrics}
	p, _, err := b.fonts.Shape(b.ctx, []text.ParagraphRun{{Text: s, Style: ts}}, text.ParagraphOptions{})
	if err != nil || p.Len() == 0 {
		// A label that does not shape is measured as nothing: the layout
		// shapes it again and reports what fails.
		return 0
	}
	return p.Line(0, p.Len(), false).Width
}
