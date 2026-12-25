package text

import (
	"slices"
	"strings"
	"unicode"
)

// wordFace is the vertical metrics, in em, Word lays the lines of a
// Microsoft face out with. anyFace applies them whatever face draws the
// family, the face itself included: the East Asian faces whose line Word
// sets 1.3 times their win line, whether or not a face of the family is
// installed.
type wordFace struct {
	ascent, descent float64
	// lead is the room, in em, Word adds above the glyphs of an East
	// Asian face and includes in ascent, the same again in descent
	// ([eastAsianAscent]).
	lead float64
	// halved holds the characters the stand-in draws twice as wide as
	// the face: Word sets them at half the stand-in's advance
	// ([halveAdvances]).
	halved string
	// column, when not 0, is the line Word sets a column of the face's
	// upright glyphs on, in em, against ascent plus descent in a
	// horizontal line.
	column  float64
	anyFace bool
}

// wordFaces maps the family key of a Microsoft face to the vertical metrics
// Word records for it, for the faces whose metric-compatible stand-in
// ([metricAliasGroups]) records others. A stand-in that records Word's own
// metrics has no entry: Carlito for Calibri, Liberation Sans for Arial,
// Liberation Serif for Times New Roman and Liberation Mono for Courier
// New.
//
// # Corpus evidence
//
//   - litho/docx paper-*: Word's PDFs record Cambria at an ascent of 0.950
//     em and a descent of 0.222 em, a line of 1.172 em; Caladea 1.001's
//     metrics make one of 1.15 em, and each Cambria heading sits 0.4 to
//     0.8 point off Word's. Caladea 1.002 records Cambria's.
//   - poi/docx document/heading123 and document/58067: Word spaces single
//     spaced Cambria 12 point lines 14.0 to 14.25 points apart, 14.06 on
//     average, 1.172 em.
//   - libreoffice/docx, openxmlsdk/docx, poi/docx, litho/docx: Word spaces
//     single spaced Calibri 11 point lines as Carlito's 1.2207 em, Arial
//     10 point lines as Liberation Sans's 1.15 em with its line gap, Times
//     New Roman 12 point lines as Liberation Serif's 1.15 em, Courier New
//     10 point lines 1.125 to 1.15 em apart as Liberation Mono's 1.133.
//   - libreoffice/docx ooxmlexport/FDO77715 and poi/docx
//     integration/stress012: Word spaces single spaced Georgia 11 point
//     lines 12.5 points apart (90 lines), 1.136 em, the usWinAscent and
//     usWinDescent of Georgia 5.59 (1878 and 449 of 2048); Gelasio's line
//     is 1.270 em.
//   - libreoffice/docx ooxmlexport/fdo73550 and ooxmlexport/fdo77129:
//     single spaced Segoe UI 11 point lines 14.5 and 14.75 points apart,
//     12 point ones 16.0 (three), 1.33 em, Segoe UI 5.62's 2210 and 514
//     of 2048; Selawik's line is 1.200 em.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/bookmark/bookmark:
//     Word spaces the lines of single spaced Lucida Console 10 point
//     paragraphs 10.0 points apart (229 lines), 1.0 em, Lucida Console
//     5.01's 1616 and 432 of 2048; DejaVu Sans Mono's line is 1.164 em.
//   - probe, docx: line-pitch-word, single spaced paragraphs of five
//     lines at 10, 11, 12 and 20 points printed by Word: Comic Sans MS
//     lines 1.393 em apart and the first line of a page 1.108 em below
//     its top, the win ascent and descent of the program the print embeds
//     (2257 and 597 of 2048, 1.102 and 0.292 em); Comic Relief's line is
//     1.395 em but its ascent 1.055, each baseline 0.5 point high at 10
//     points.
//   - probe, docx: line-pitch-word: Century Gothic lines 1.225 em apart
//     (12.25 points at 10, four of four; 24.5 at 20), the first line of a
//     page 1.004 em below its top, where the program the print embeds
//     records a win ascent and descent of 1989 and 451 of 2048, a line of
//     1.191 em: Word adds the rest above, its descent the win one. URW
//     Gothic's line is 1.200 em, its ascent 0.939.
//   - probe, docx: line-pitch-word: Century lines 1.202 em apart (12.0,
//     13.25, 14.44 and 24.07 points at 10, 11, 12 and 20), the win ascent
//     and descent of the program the print embeds, 2019 and 442 of 2048,
//     1.202 em; C059's line is 1.200 em but its ascent 0.937 where
//     Century's is 0.986.
//   - probe, docx: line-pitch-word: Century Schoolbook lines 1.202 em
//     apart, the first line of a page 0.991 em below its top at 20
//     points, the win ascent and descent of the program the print embeds,
//     2019 and 442 of 2048 (0.986 and 0.216 em); C059's ascent is 0.937,
//     each 20 point baseline 1.1 points high.
//   - probe, docx: line-pitch-word: Bookman Old Style lines 1.175 em apart
//     (11.75 points at 10, four of four; 23.5 at 20), where the program the
//     print embeds records a win ascent and descent of 1831 and 473 of
//     2048, a line of 1.125 em; the 20 point paragraph's first baseline
//     lies 33.77 points below the 12 point one's last, 12 of spacing after,
//     which puts the descent within 0.03 em of the win one and the rest
//     above. URW Bookman's line is 1.200 em.
//   - probe, docx: line-pitch-word: Arial Narrow lines 1.132 em apart
//     (11.31, 12.5, 13.63 and 22.63 points at 10, 11, 12 and 20), the first
//     line of a page 0.933 em below its top at 10 points, the win ascent
//     and descent of the program the print embeds, 1888 and 431 of 2048
//     (0.922 and 0.210 em); Nimbus Sans Narrow's line is 1.200 em.
//   - probe, docx: line-pitch-word: Lucida Sans Typewriter lines 1.175 em
//     apart (11.75 points at 10, four of four; 23.5 at 20, six of six),
//     the first line of a page 0.979 em below its top at 20 points, where
//     the program the print embeds records a win ascent and descent of
//     1900 and 420 of 2048, a line of 1.133 em: Word adds the rest above.
//     DejaVu Sans Mono's line is 1.164 em, its ascent 0.928.
//   - probe, docx: line-pitch-word: MS Mincho and MS Gothic lines 1.30 em
//     apart at 10, 11, 12 and 20 points, the first line of a page 1.008 em
//     below its top (MS Gothic 10), where the programs the print embeds
//     record a win ascent and descent of 220 and 36 of 256, a line of 1.0
//     em ([eastAsianAscent]). IPAMincho's line is 1.0 em, Noto Sans Mono
//     CJK JP's 1.45.
//   - probe, docx: korean-faces-word (compatibility mode 15), single
//     spaced paragraphs of five lines at 10, 11, 12 and 20 points printed
//     by Word: Batang, Gulim and Dotum lines 1.30 em apart (13.0 points at
//     10, 26.0 at 20), 1.3 times the win line of the programs the print
//     embeds (879 and 145 of 1024, 1.0 em), the first line of a page
//     1.008 em below its top (Batang and Dotum 10); Malgun Gothic lines
//     1.725 to 1.730 em apart (17.25, 19.0, 20.75 and 34.5 points), 1.3
//     times its win line (2229 and 495 of 2048, 1.330 em), the first line
//     1.283 em below the top. Batang, Gulim and Dotum 2.21, the same
//     faces, record that win line and an hhea line of 1.148 em with its
//     gap; Noto Sans CJK KR, which draws Malgun Gothic, 1.448 em.
var wordFaces = map[string]wordFace{
	familyKey("MS Mincho"):              {ascent: eastAsianAscent, descent: eastAsianDescent, lead: eastAsianLead, column: eastAsianColumn},
	familyKey("MS Gothic"):              {ascent: eastAsianAscent, descent: eastAsianDescent, lead: eastAsianLead},
	familyKey("Lucida Sans Typewriter"): {ascent: 1.175 - 420.0/2048, descent: 420.0 / 2048},
	familyKey("Arial Narrow"):           {ascent: 1888.0 / 2048, descent: 431.0 / 2048},
	familyKey("Bookman Old Style"):      {ascent: 1.175 - 473.0/2048, descent: 473.0 / 2048},
	familyKey("Century Schoolbook"):     {ascent: 2019.0 / 2048, descent: 442.0 / 2048},
	familyKey("Comic Sans MS"):          {ascent: 2257.0 / 2048, descent: 597.0 / 2048},
	familyKey("Century Gothic"):         {ascent: 1.225 - 451.0/2048, descent: 451.0 / 2048},
	familyKey("Century"):                {ascent: 2019.0 / 2048, descent: 442.0 / 2048},
	familyKey("Cambria"):                {ascent: 0.950, descent: 0.222},
	familyKey("Georgia"):                {ascent: 1878.0 / 2048, descent: 449.0 / 2048},
	familyKey("Segoe UI"):               {ascent: 2210.0 / 2048, descent: 514.0 / 2048},
	familyKey("Lucida Console"):         {ascent: 1616.0 / 2048, descent: 432.0 / 2048},
	familyKey("Microsoft JhengHei"):     {ascent: (2203 + 0.15*2724) / 2048, descent: (521 + 0.15*2724) / 2048, lead: 0.15 * 2724 / 2048, anyFace: true},
	familyKey("Yu Gothic"):              {ascent: (2017 + 0.15*2636) / 2048, descent: (619 + 0.15*2636) / 2048, lead: 0.15 * 2636 / 2048, anyFace: true},
	familyKey("PMingLiU"):               {ascent: (820 + 0.15*1024) / 1024, descent: (204 + 0.15*1024) / 1024, lead: 0.15, anyFace: true},
	familyKey("Malgun Gothic"):          {ascent: (2229 + 0.15*2724) / 2048, descent: (495 + 0.15*2724) / 2048, lead: 0.15 * 2724 / 2048, anyFace: true},
	familyKey("Batang"):                 {ascent: (879 + 0.15*1024) / 1024, descent: (145 + 0.15*1024) / 1024, lead: 0.15, anyFace: true},
	familyKey("Gulim"):                  {ascent: (879 + 0.15*1024) / 1024, descent: (145 + 0.15*1024) / 1024, lead: 0.15, anyFace: true},
	familyKey("Dotum"):                  {ascent: (879 + 0.15*1024) / 1024, descent: (145 + 0.15*1024) / 1024, lead: 0.15, anyFace: true},
	familyKey("SimSun"):                 {ascent: eastAsianAscent, descent: eastAsianDescent, lead: eastAsianLead, halved: "•"},
}

// eastAsianColumn is the line Word sets a column of MS Mincho's upright
// glyphs on, in em: wider than the 1.3 em of its horizontal line
// ([eastAsianAscent]), at every size, ascent and descent in the same
// proportion.
//
// # Corpus evidence
//
//   - probe, docx: vert-pitch-sizes-m15 and vert-header-footer-m15
//     (compatibility mode 15) print in Word the single spaced columns of
//     a tbRl section of MS Mincho 13.44 points apart at 10 points, 14.79
//     at 11, 16.14 at 12 and 26.91 at 20, 1.344 to 1.346 em, the first
//     column's ink centred 713.75, 713.05, 712.50 and 707.25 points across
//     a page whose right margin is at 720; vert-header-footer, without a
//     settings part, the same 14.79. vert-autospace-control-m15 lays the
//     same face's horizontal lines 14.25 points apart, 1.3 em.
const eastAsianColumn = 1.345

// eastAsianAscent and eastAsianDescent are the line Word lays MS Mincho, MS
// Gothic and SimSun out on, in em: their usWinAscent and usWinDescent, 220
// and 36 of 256, with three tenths of their sum, the leading Word adds to
// an East Asian face, shared above and below, a line of 1.3 em.
//
// # Corpus evidence
//
//   - probe, docx: line-pitch-word, single spaced paragraphs of five lines
//     at 10, 11, 12 and 20 points printed by Word, without a document grid:
//     the lines of each East Asian face lie 1.3 times its win line apart,
//     MS Mincho, MS Gothic, SimSun and PMingLiU 1.30 em (win 1.0),
//     Microsoft JhengHei 1.729 (win 1.330), Yu Gothic 1.676 (win 1.287);
//     the first line of a page lies the win ascent plus 0.15 of the win
//     line below its top: MS Gothic 10 1.008 em (0.859 + 0.150), SimSun 12
//     1.007, Microsoft JhengHei 20 1.279 (1.076 + 0.200), PMingLiU 11
//     0.962 (0.801 + 0.150). Microsoft JhengHei (win 2203 and 521 of
//     2048), Yu Gothic (2017 and 619) and PMingLiU (820 and 204 of 1024)
//     take the same rule, whatever face draws them: no free face carries
//     their advances, and litho draws them in a fallback face, Noto Sans
//     at 1.445 em. A family named in its own script takes the entry of
//     its English name ([localizedFamilies]).
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/bullet/bullet-simple1:
//     on a document grid of 15.6 point lines Word sets the 14 point SimSun
//     title on two lines of the grid, its baseline 20.78 points below the
//     top of the 31.2 point line; the 1.3 em line centred in it puts the
//     baseline at 20.63, as the hhea line with its gap does: a grid cannot
//     tell the two apart. AR PL UMing CN, SimSun's stand-in, makes a line
//     of 1.053 em.
//   - openxmlsdk/docx v2FxTestFiles/ForTestCase/header.docx and
//     page_layout_big_file/Indent_Spacing.docx: Word's SimSun lines sit
//     1.6 to 6.7 points lower than UMing's line puts them.
const (
	eastAsianAscent  = 220.0/256 + eastAsianLead
	eastAsianDescent = 36.0/256 + eastAsianLead
	// eastAsianLead is the share of their win line, 1 em, Word adds above
	// and below the glyphs of MS Mincho, MS Gothic and SimSun.
	eastAsianLead = 0.15
)

// wordMetrics returns the vertical metrics Word lays a line of fc out with
// at size points when style asks for them ([Style.WordMetrics]) and fc
// stands in for the Microsoft face style names: the first family of the
// style that fc is, or is a metric alias of, or whose entry applies to any
// face (wordFace anyFace), decides. ok is false when fc is the named face
// itself, unless its entry applies to any face, or Word records the
// stand-in's own metrics.
func (fc *Face) wordMetrics(style Style, size float64) (m Metrics, w wordFace, ok bool) {
	return fc.wordLine(style, size)
}

// wordColumn returns the metrics Word lays a column of the face's upright
// glyphs out with, at size points, when style asks for Word's metrics:
// those of [Face.wordMetrics], their ascent and descent stretched in
// proportion to the face's column line where Word records one.
func (fc *Face) wordColumn(style Style, size float64) (Metrics, bool) {
	m, w, ok := fc.wordLine(style, size)
	if column := w.column; ok && column > 0 {
		if line := m.Ascent + m.Descent; line > 0 {
			k := column * size / line
			m.Ascent, m.Descent = m.Ascent*k, m.Descent*k
		}
	}
	return m, ok
}

// wordLine returns the metrics of [Face.wordMetrics] and the entry of
// [wordFaces] they come from, the zero entry for none.
func (fc *Face) wordLine(style Style, size float64) (m Metrics, wf wordFace, ok bool) {
	if !style.WordMetrics || fc == nil {
		return Metrics{}, wordFace{}, false
	}
	if style.OfficeEmoji && fc.colourTables() != 0 {
		m = fc.Metrics(size)
		m.Ascent, m.Descent, m.LineGap = segoeEmojiAscent*size, segoeEmojiDescent*size, 0
		return m, wordFace{}, true
	}
	for _, f := range style.Families {
		key := familyKey(f)
		w, found := wordFaces[englishFamilyKey(key)]
		if !w.anyFace && slices.Contains(fc.keys, key) {
			return Metrics{}, wordFace{}, false
		}
		aliases := metricAliases[key]
		if !w.anyFace && !slices.ContainsFunc(fc.keys, func(k string) bool { return slices.Contains(aliases, k) }) {
			continue
		}
		if !found {
			return Metrics{}, wordFace{}, false
		}
		m = fc.Metrics(size)
		m.Ascent, m.Descent, m.LineGap = w.ascent*size, w.descent*size, 0
		return m, w, true
	}
	return Metrics{}, wordFace{}, false
}

// MetricsFor returns the face's vertical metrics at the size of style, as
// [Face.Metrics] does, or, when style asks for Word's metrics
// ([Style.WordMetrics]) and the face stands in for a Microsoft face the
// style names, the ones Word lays that face's lines out with.
func (fc *Face) MetricsFor(style Style) Metrics {
	if m, _, ok := fc.wordMetrics(style, style.Size); ok {
		return m
	}
	if style.settings().SizeAdjust.Value > 0 {
		return fc.Metrics(style.Size * adjustFactor(&style, fc, fc.parsedFace(nil)))
	}
	return fc.Metrics(style.Size)
}

// segoeEmojiAdvance is the advance, in em, of most glyphs of Segoe UI
// Emoji, the face Word and PowerPoint draw emoji in: 2812 units of 2048.
// A colour face stands in for it in an Office run ([Style.OfficeEmoji]).
//
// # Corpus evidence
//
//   - probe, docx: Word draws twenty emoji at 9, 12 and 36 points in
//     Segoe UI Emoji, fifteen of them advancing 1.373 ems (12.36, 16.48
//     and 49.43 points), the thumb, the fire, the globe, the pizza and the
//     bulb 1.233, 1.092, 1.303, 1.092 and 1.022; the keycaps and the
//     coloured heart and smile 1.373 at 24 points. The embedded program's
//     hmtx gives 2812 units to 87 glyphs, the most of any advance. Noto
//     Color Emoji advances 2550 units, 1.245 ems: the line of twenty ends
//     12.7 points short at 9 points, 17.3 at 12, where 1.373 ems ends it
//     10.3 and 13.4 points long, and each of the fifteen falls in place.
//   - probe, pptx: PowerPoint lays out the same lines at the same
//     advances, 316.22 points for the twenty at 12 points where Word's
//     take 316.15, and draws each emoji as a bitmap.
//   - probe, docx: Word centres the drawing in the advance: a 36 point
//     smile inks from 4.47 to 44.72 points of its 49.43; Noto's from 2.53
//     to 41.53 of 44.82.
const segoeEmojiAdvance = 2812.0 / 2048

// wordEmojiBold is what the font size is divided by for the width of
// the line Word strokes an emoji of a bold run with, in its fill colour:
// Segoe UI Emoji has no bold face. An Office run's emoji drawn as text in
// another face, whose emoji outlines rarely have a bold design, is
// stroked so.
//
// # Corpus evidence
//
//   - probe, docx: Word draws the smile and the party popper of a bold
//     run of w:color C00000 at 24 points in text rendering mode 2 with a
//     line 0.68571 points wide, 24/35, the smile inking 27.72 points
//     across where the regular run's inks 26.88; it strokes the colour
//     layers of a bold 12 point run at 0.343 points.
//   - probe, docx: DejaVu Sans Bold's smile, which draws the bold run's
//     smile, inks 21.00 points across at 24 points, as DejaVu Sans's.
const wordEmojiBold = 35.0

// segoeEmojiAscent and segoeEmojiDescent are the ascent and descent, in
// em, of Segoe UI Emoji's lines in Word: its OS/2 usWinAscent and
// usWinDescent, 2210 and 514 units of 2048 ([Style.OfficeEmoji]).
//
// # Corpus evidence
//
//   - probe, docx: Word's PDF embeds Segoe UI Emoji with winAscent 2210
//     and winDescent 514. Its first line, of 9 point emoji, sets the
//     baseline 9.78 points below the top margin, where Calibri's ascent
//     sets 8.57; lines of emoji at 12 points are 25.25 points apart with
//     8 points after each paragraph and lines of 1.0792, 17.25 points,
//     1.332 ems; 36 point lines of emoji 51.25 apart, 1.319 ems. Segoe's
//     2724 units give 1.330.
//   - probe, pptx: PowerPoint keeps its lines of emoji 1.2 sizes apart,
//     28.84 points at 24 points, 14.42 at 12, as it spaces text alone.
const (
	segoeEmojiAscent  = 2210.0 / 2048
	segoeEmojiDescent = 514.0 / 2048
)

// segoeAdvances sets the advance of every glyph of glyphs that advances
// to w, its drawing moved by half the change so it stays centred: a
// colour face's glyphs standing in for Segoe UI Emoji's
// ([segoeEmojiAdvance]). A flag, a glyph whose cluster in text starts
// with a regional indicator, keeps its own advance: Segoe UI Emoji draws
// no flag, but the two letters it stands for.
//
// # Corpus evidence
//
//   - probe, docx: Word draws the flags of France and Japan at 24 points
//     as the letters F, R, J and P, 0.30 to 0.46 ems each, 0.82 ems a
//     flag; Noto Color Emoji's flags advance 1.245 ems.
//   - litho/pptx: text-complex-scripts prints in PowerPoint the flag of
//     France at 24 points 20.99 points wide, 0.88 ems.
func segoeAdvances(glyphs []shapedGlyph, text []rune, w float64) {
	for k := range glyphs {
		g := &glyphs[k]
		if g.advance <= 0 {
			continue
		}
		if c := g.cluster(); c < len(text) && isRegionalIndicator(text[c]) {
			continue
		}
		g.xoff += float64((w - g.advance) / 2)
		g.advance = w
	}
}

// segoeTextAdvances sets the advance of every glyph of glyphs whose
// cluster in text starts with a character of the Emoji_Presentation
// property (UTS #51, Annex A), or with one the emoji presentation
// selector follows (VS16, U+FE0F), to w, its drawing moved by half the
// change, and reports whether it set one: the glyphs of a face drawing
// an Office run's emoji as text, which Word draws as Segoe UI Emoji's
// outlines at Segoe's advances ([segoeEmojiAdvance]) and line.
//
// # Corpus evidence
//
//   - probe, docx: Word draws the smile and the party popper of runs of
//     stated colours C00000, 000000 and accent1 4472C4, and of a run
//     shaded 3060C0, as one Segoe UI Emoji glyph each in the run's colour,
//     33.02, 32.90, 33.02 and 32.89 points apart at 24 points, where the
//     colour layers of a run of automatic colour lie 33.02 apart: 1.373
//     ems. The baselines of the six paragraphs lie 42.77 and 43.00 points
//     apart, as Segoe's line spaces them, whichever way the emoji draw.
//   - probe, docx: in a run of w:color C00000 Word draws U+2764 and
//     U+263A, text by default, each followed by U+FE0F, as Segoe UI Emoji
//     glyphs 33.02 points apart at 24 points, on a baseline 43.00 points
//     below the paragraph before, as the smiles of the paragraphs around.
func segoeTextAdvances(glyphs []shapedGlyph, text []rune, w float64) bool {
	set := false
	for k := range glyphs {
		g := &glyphs[k]
		c := g.cluster()
		if g.advance > 0 && c < len(text) && (unicode.Is(emojiPresentation, text[c]) || c+1 < len(text) && text[c+1] == variationEmoji) {
			g.xoff += float64((w - g.advance) / 2)
			g.advance = w
			set = true
		}
	}
	return set
}

// halveAdvances halves the advance of every glyph of glyphs whose
// cluster in text is one character of chars, its drawing moved back by
// half the change: the characters a stand-in draws twice as wide as the
// Microsoft face it stands for ([wordFace] halved).
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/page_layout/page_layout_big_file/Indent_Spacing.docx:
//     Word draws • in SimSun at 11.5 points 5.75 wide, half an em, on
//     every line of the name 乔• 吉拉德; AR PL UMing CN advances it a full
//     em.
func halveAdvances(glyphs []shapedGlyph, text []rune, chars string) {
	for k := range glyphs {
		g := &glyphs[k]
		c := g.cluster()
		if g.advance > 0 && c < len(text) && g.clusterLen() == 1 && strings.ContainsRune(chars, text[c]) {
			g.xoff -= float64(g.advance / 4)
			g.advance /= 2
		}
	}
}

// wordBoldWidening is the share of its size by which Word widens an
// ideograph it emboldens with a stroke ([Style.WordBold]).
const wordBoldWidening = 1.0 / 256

// widenBold adds [wordBoldWidening] of size to the advance of the last
// glyph of every cluster of glyphs whose character in text is an
// ideograph.
//
// # Corpus evidence
//
//   - probe, docx: d71f-docx-bold-simsun-sizes, SimSun bold drawn with a
//     stroke against regular: Word moves the ideographs of a line by 0.24
//     point steps, 4 over 29 gaps at 9 points, 5 at 10.5, 6 at 12, 7
//     over 24 and 1 over 4 at 16, 6 over 17 and 4 over 11 at 22, each
//     within one step of 1/256 of the size a gap (4.3, 5.0, 5.7, 6.3 and
//     1.0, 6.1 and 3.9 steps); d70f-docx-bold-simsun, 5 over 29 at 10
//     (4.7).
func widenBold(glyphs []shapedGlyph, text []rune, size float64) {
	for k := range glyphs {
		c := glyphs[k].cluster()
		last := k == len(glyphs)-1 || glyphs[k+1].cluster() != c
		if last && c < len(text) && unicode.Is(unicode.Han, text[c]) {
			glyphs[k].advance += float64(size * wordBoldWidening)
		}
	}
}
