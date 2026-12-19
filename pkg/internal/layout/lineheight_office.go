package layout

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// exactAscent is the share of an exact or shrunk line height above the
// baseline: Writer puts the baseline four fifths of a fixed line height
// below the line's top, whatever the glyphs (LibreOffice's
// SwTextFormatter::CalcRealHeight).
const exactAscent = 0.8

// twips is the number of twentieths of a point in a point: Word rounds the
// height of a line it sizes from its runs to the nearest one, a
// measurement of Word (ECMA-376 Part 1, 17.3.1.33 states spacing in
// twentieths of a point and leaves the layout unit to the application).
//
// # Corpus evidence
//
//   - litho/docx paper-*: Word spaces Calibri 11 point lines at 259/240
//     14.50 points apart, where their natural height gives 14.493, and
//     Times New Roman 12 point lines 14.885 apart on average, where it
//     gives 14.893.
const twips = 20

// officeLine applies the Office line spacing of the block container to the
// line l built by the CSS rules: its LineRule and its MinLineHeight (see
// [css.LineRule]). The line's items share its baseline, which moves with
// them; a line under no Office rule and no minimum keeps its CSS box.
func (s *inlineState) officeLine(l *lineBox) {
	st := s.root.st
	least := 0.0
	if v := st.MinLineHeight; v > 0 && !math.IsInf(v, 1) {
		least = v
	}
	if st.LineRule == css.LineRuleCSS && least == 0 && st.WordRules == 0 {
		return
	}
	if st.WordRules >= wordPictureStrut {
		s.dropPictures(l)
	}
	// The runs a textAlignment moves grow the line as a raised run does.
	s.wordRunAlign(l)
	h, base := l.h, l.baseline
	switch st.LineRule {
	case css.LineRuleExact:
		h = s.e.lineHeight(st, s.root.lang)
		base = exactAscent * h
		if st.WriterLines {
			base = writerExactAscent(h)
		}
		if st.RunLine.Height > 0 {
			h, base = runLine(l, st.RunLine)
		} else if s.wordVertical() {
			base -= s.wordExactCentre(l)
		}
	case css.LineRuleExactFields, css.LineRuleExactFieldsBreak:
		h = s.e.lineHeight(st, s.root.lang)
		base = float64(exactAscent * h)
		if st.RunLine.Height > 0 {
			h, base = runLine(l, st.RunLine)
		}
		full := h
		if p := l.fieldPitch; p > 0 && p < h {
			base -= h - p
			h = p
		}
		if l.fieldBreak && st.LineRule == css.LineRuleExactFieldsBreak {
			h += full
		}
	case css.LineRuleCentred:
		h = s.e.lineHeight(st, s.root.lang)
		above, below, _ := s.naturalExtent(l)
		if p := st.GridPitch; p > 0 {
			// A line of a document grid takes the whole pitches its runs,
			// its pictures and its list label need, or its paragraph
			// mark's on an empty line.
			if up, down := s.gridExtent(l); up+down > 0 {
				h = max(h, float64(math.Ceil((up+down)/p-1e-6)*p))
			}
		}
		base = above + float64((h-above-below)/2)
		l.slack = gridSlack(h, above, below)
	case css.LineRuleMultiple:
		f := 1.0
		if st.LineHeight.Kind == css.Number && st.LineHeight.Value > 0 {
			f = clamp(st.LineHeight.Value)
		}
		above, below, text := s.naturalExtent(l)
		if f >= 1 && st.WordRules == 0 {
			below = s.picturesDescent(l, below)
		}
		// Writer adds the room of a proportional spacing above 100% for
		// the text of the line alone: an as-character picture taller than
		// the text keeps its height, the room going below it; below 100%
		// the whole line shrinks.
		room := float64((f - 1) * text)
		if st.WriterLines {
			room = writerRoom(text, f)
		}
		h = above + below + room
		base = above
		l.slack = max(room, 0)
		if f < 1 {
			h = f * (above + below)
			base = exactAscent * h
			if st.WriterLines {
				h = writerShrunk(above+below, text, f, s.paraLine)
				base = writerExactAscent(h)
			}
		}
	case css.LineRuleCSS:
		if st.WordRules > 0 {
			// Single spacing is the natural height of the runs.
			above, below, _ := s.naturalExtent(l)
			h, base = above+below, above
		}
	}
	if st.WordRules > 0 && !exactLines(st.LineRule) && st.LineRule != css.LineRuleCentred {
		// Word lays lines out in twentieths of a point.
		h = math.Round(h*twips) / twips
	}
	if h < least {
		l.slack = 0
		// An at least line height adds its room above the glyphs: the
		// baseline keeps its distance from the line's bottom, as Writer
		// spaces "at least" lines.
		base += least - h
		h = least
	}
	delta := base - l.baseline
	for _, it := range l.items {
		it.baseline += delta
	}
	for _, f := range l.frags {
		f.top += delta
		f.bottom += delta
	}
	l.h, l.baseline = h, base
	if s.writerVertical() {
		s.writerCentre(l)
	}
	if s.wordVertical() {
		s.wordCentre(l)
	}
}

// runLine returns the height and the baseline of the line l of a block
// container of css.Office.RunLine own (see [css.RunLine]): the tallest
// line box of the runs on it, its baseline above its bottom by the
// deepest of them; the atomic inlines on the line grow it by their
// extent, each where its baseline shift puts it, unless they set a line
// box of their own, which counts as a run's. A line holding no glyph run
// takes the line box of the forced break that ends it, else own. A run
// whose box sets no line box takes own.
//
// # Corpus evidence
//
//   - probe, odp: through gotenberg/gotenberg:9.10.3, Liberation Sans
//     paragraphs mixing 14 and 36 point text across wrapped lines and
//     breaks, single, 150%, a fixed 1.2 cm and at least 0.9 cm, with the
//     faces' metrics and font-independent alike: a line of 14 point text
//     is a 14 point line and a line holding 36 point text a 36 point
//     line, each fixed line 34.02 points tall on its deepest descent (the
//     lines step 34.0, 29.4 and 38.6 points), all within 0.2 points.
//   - probe, odp: 20 point text, two breaks, 44 point text: the empty
//     line between the breaks takes the size of the second break's run,
//     20 or 44 points, whatever the first break's size, the paragraph's
//     own size or the text around it.
//   - libreoffice/pptx: sd/n828390_2.pptx and sd/n828390_3.pptx set the
//     18 point second line of a paragraph whose first line ends in a 24
//     point run 23.1 points below the first, near a line of its own size
//     (22.0), where the paragraph's 24 points would set it 28.8 below.
//   - libreoffice/odp: sd-data/n828390_4.odp sets a 32 point line 33.3
//     points below a 20 point one.
func runLine(l *lineBox, own css.RunLine) (h, base float64) {
	height, depth := 0.0, 0.0
	runs := false
	for _, it := range l.items {
		if it.box == nil || it.atomic != nil && it.atomic.st.RunLine.Height <= 0 {
			continue
		}
		r := it.box.st.RunLine
		if r.Height <= 0 {
			r = own
		}
		height = max(height, r.Height)
		depth = max(depth, r.Height-r.Ascent)
		runs = true
	}
	if !runs {
		r := own
		if l.brk != nil && l.brk.st.RunLine.Height > 0 {
			r = l.brk.st.RunLine
		}
		height, depth = r.Height, r.Height-r.Ascent
	}
	base = height - depth
	below := depth
	for _, it := range l.items {
		if it.atomic == nil || it.atomic.st.RunLine.Height > 0 {
			continue
		}
		shift := it.baseline - l.baseline
		base = max(base, it.ascent-shift)
		below = max(below, it.descent+shift)
	}
	return base + below, base
}

// gridSlack returns the slack of a line of a document grid h tall whose
// runs reach above and below its baseline, centred in it: the room under
// its glyphs, half of what its natural height leaves, which may hang past
// a page's foot as the room an Office proportional spacing adds does
// ([lineBox.slack]), as Word keeps such a line on the page when its
// glyphs end above the foot.
//
// # Corpus evidence
//
//   - probe, docx: grid-cell, lines grid of 18, Calibri 10.5 (a natural
//     line of 12.81 points, 2.6 points of room under it): Word keeps a
//     table's last two lines, an empty paragraph and a line of text, on
//     the page when they end 0.48, 0.73, 1.23 and 2.23 points past the
//     foot, and moves the text line to the next page at 4.23; a paragraph
//     holding only a page break 4.23 points past moves too, and leaves a
//     blank page.
//   - probe, docx: rv-cell-grid, lines grid of 18, MS Mincho 10.5 (13.65,
//     2.17 of room): Word keeps an empty paragraph and a page-break
//     paragraph that end 0.7 points past the foot on each of its 11
//     pages.
func gridSlack(h, above, below float64) float64 {
	return max(float64((h-above-below)/2), 0)
}

// wordRunAlign moves the glyph runs on the baseline of the line l of a
// block container of css.Office.RunAlign top, center or bottom against
// one run of the line, as Word aligns the runs of a paragraph of that
// textAlignment (ECMA-376 Part 1, 17.3.1.39). Top raises each run by the
// difference of its ascent from that of the run that reaches highest,
// center by half the difference of its ascent less its descent, bottom
// lowers it by half the difference of its descent from that of the run
// that reaches lowest. Top aligns the faces' own ascents, without the
// room Word adds above an East Asian face's glyphs (text.Span Lead);
// bottom counts half the room Word adds below them, the same again;
// center the line's, where that room cancels. That run keeps its
// baseline, and a run moved counts in the line's height as a raised run
// does ([inlineState.naturalExtent]): its line box, the room around an
// East Asian face's glyphs included, may reach past the line's. A run
// shifted off the baseline, a superscript, stays where it is, and so
// does a line of an exact height.
//
// # Corpus evidence
//
//   - probe, docx: Calibri runs of 11, 20 and 32 points on one line: Word
//     raises the 11-point run 20.03 points under top (21 points of
//     Calibri's ascent of 0.952 em) and 7.25 under center (0.342 em,
//     half of 0.952 less the descent of 0.269), the 20-point run 11.53
//     and 4.00, and lowers the 11-point run 2.75 under bottom (half of
//     21 points of the descent: 2.82); the 32-point run and the line's
//     pitch stay.
//   - litho/docx para-text-alignment, Calibri 8, 11, 14 and 24 and SimSun
//     20 on lines of 259/240: under top Word raises the Calibri runs
//     15.3, 12.3 and 9.5 points against the 24-point one, and the SimSun
//     run 5.5, the difference of 0.952 em of 24 points and of SimSun's win
//     ascent, 0.859 em of 20 (5.67), not of Word's 1.009 em line ascent
//     (2.67); that line's baseline lies 2.9 points lower than the line
//     before puts it, the SimSun run's line box reaching 2.83 points above
//     the 24-point run's. Under center the runs rise 5.5, 4.5, 3.5 and
//     1.0, and the line keeps its height. Under bottom the Calibri runs
//     fall 2.2, 1.7 and 1.5 (half the descents' differences: 2.15, 1.75,
//     1.35) and the SimSun run 1.2 (half of 6.46 less 0.216 em of 20:
//     1.07).
//   - probe, docx: textalign-runs: under top MS Mincho 20 and SimSun 20
//     rise 5.5 points against Calibri 24 and Calibri 8, 11 and 14 15.25,
//     12.25 and 9.5; against MS Mincho 28, 16.5, 13.5 and 10.75, and MS
//     Mincho 20 6.75 (0.859 em of 28 less 0.859 em of 20).
//   - probe, docx: textalign-bottom, runs of 24, 16, 11 and 8 points
//     beside an H of 40 under bottom: Calibri falls 2.0, 3.2, 3.7 and 4.2
//     points against a Calibri H (half of Calibri's descent of 0.269 em:
//     2.15, 3.23, 3.9, 4.3), Times New Roman 1.7, 2.7, 3.2 and 3.5 (0.216
//     em: 1.73, 2.6, 3.13, 3.46), Arial 1.7, 2.5, 3.0 and 3.5 (0.212 em:
//     1.7, 2.54, 3.07, 3.39); MS Mincho, MS Gothic and SimSun 1.5, 2.5,
//     3.0 and 3.2 to 3.3 against an H of their face, 0.10 to 0.11 em of
//     the sizes' difference: half of Word's descent of 0.291 em less half
//     its 0.15 em of room, 0.108 em (1.73, 2.59, 3.13, 3.46). Against a
//     Calibri H, Times New Roman, Arial and the three East Asian faces
//     fall 2.5 to 2.7, 3.5, 4.0 and 4.2 to 4.5 (Times New Roman: 2.79,
//     3.65, 4.19, 4.51). The line's pitch stays: the runs' boxes stay
//     within the H's.
func (s *inlineState) wordRunAlign(l *lineBox) {
	st := s.root.st
	if st.RunAlign == css.RunAlignBaseline || st.WordRules == 0 || exactLines(st.LineRule) {
		return
	}
	// reach is how far a run reaches the way the runs align: up, from
	// its face's own ascent or the line's, or down, from its descent less
	// half the room below an East Asian face's glyphs.
	reach := func(it *lineItem) float64 {
		switch st.RunAlign {
		case css.RunAlignTop:
			return it.ascent - float64(it.lead)
		case css.RunAlignBottom:
			return it.descent - float64(float64(it.lead)/2)
		case css.RunAlignBaseline, css.RunAlignCenter:
		}
		return it.ascent
	}
	var tall *lineItem
	for _, it := range l.items {
		if it.text != nil && it.atomic == nil && math.Abs(it.baseline-l.baseline) <= eps && (tall == nil || reach(it) > reach(tall)) {
			tall = it
		}
	}
	if tall == nil {
		return
	}
	for _, it := range l.items {
		if it.text == nil || it.atomic != nil || math.Abs(it.baseline-l.baseline) > eps {
			continue
		}
		switch st.RunAlign {
		case css.RunAlignTop:
			it.baseline -= max(reach(tall)-reach(it), 0)
		case css.RunAlignCenter:
			it.baseline -= max(float64((tall.ascent-tall.descent-(it.ascent-it.descent))/2), 0)
		case css.RunAlignBottom:
			it.baseline += max(float64((reach(tall)-reach(it))/2), 0)
		case css.RunAlignBaseline:
		}
	}
}

// writerVertical reports a line laid out by Writer's rules
// ([css.Office.WriterLines]) in a vertical writing mode whose text stands
// upright ([engine.centralLine]).
func (s *inlineState) writerVertical() bool {
	return s.root.st.WriterLines && s.e.centralLine(s.root)
}

// writerCentre centres each glyph run of the vertical line l across it,
// as Writer sets vertical text: the middle of the run's ascent, line gap
// included, and descent on the middle of the line's natural height, the
// room an "at least" or a proportional spacing adds left aside. The
// upright glyphs of a run sit on the middle of their face's metrics
// ([centreUpright]), so every run of the line is centred on one axis,
// where a horizontal line aligns their baselines.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a tb-rl page of
//     lines in Liberation Sans 12 and 24, Liberation Serif 12 and 20 and
//     DejaVu Sans 20 beside Noto Sans CJK JP 12, 20 and 24 prints every
//     upright glyph centred on the line's middle and the baseline of every
//     sideways run (a - d) / 2 off it, a and d the run's ascent, line gap
//     included, and descent, within 0.07 points; a line of Latin alone
//     sits on its ascent as a horizontal line turned.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, the kana of a
//     tb-rl line holding a ruby are centred on the line its annotation
//     grows, 4.35 points right of the ruby's base, centred on its own.
func (s *inlineState) writerCentre(l *lineBox) {
	above, below, _ := s.naturalExtent(l)
	// The annotations of the line's rubies count in it: its runs are
	// centred on the line they grow, their bases on their own lines.
	over, under, _ := writerAnnotations(l)
	above += over
	below += under
	mid := float64((above - below) / 2)
	for _, it := range l.items {
		if it.text == nil || it.atomic != nil {
			continue
		}
		it.baseline += float64((it.ascent+max(it.gap, 0)-it.descent)/2) - mid
	}
}

// wordVertical reports a line laid out by Word's rules
// (css.Style.WordRules) in a vertical writing mode whose text stands
// upright ([engine.centralLine]).
func (s *inlineState) wordVertical() bool {
	return s.root.st.WordRules > 0 && s.e.centralLine(s.root)
}

// wordExactCentre returns how far the centre line of the vertical line
// l, laid out by Word's rules ([inlineState.wordMid]), lies below the
// line's baseline, negative above it, 0 for a line with no glyph run:
// Word puts that line, not the baseline, four fifths of an exact column
// from its start.
//
// # Corpus evidence
//
//   - probe, docx: vertical-page prints in Word the MS Mincho 10.5 point
//     columns of a tbRl section spaced exactly 20 and 12 points with
//     their ideographs' centres 16.0 and 9.5 points from the column's
//     start, under a lines grid and without one (the steps between
//     single, 1.5, exact and at least groups, 29.5 to 29.78 from 1.5 to
//     exact 20 and 13.5 from exact 12 to at least 20 points); litho put
//     them 12.08 and 5.68 points in, the alphabetic baseline four fifths
//     in.
func (s *inlineState) wordExactCentre(l *lineBox) float64 {
	mid, _, ok := wordMid(l)
	if !ok {
		return 0
	}
	return mid - l.baseline
}

// wordMid returns the centre line of the vertical line l laid out by
// Word's rules, on which Word centres every run of a column: the middle
// of the em box of its largest upright run, or the middle of the ascent
// and descent of a sideways run that takes more room across the column
// than that run, the largest of them, which ref returns; false for a
// line with neither.
//
// # Corpus evidence
//
//   - probe, docx: vertical-mixed, printed by Word for the web, centres
//     the MS Mincho runs of 7 to 20 points of a tbRl column holding a
//     Calibri run of 10.5 to 28 points on the middle of the Calibri
//     run's ascent and descent, in the middle of the column: within
//     0.17 points auto, at least and exact, and in the middle of the
//     lines grid's column; litho put it 2.95 to 7.08 points toward the
//     column's end, on the ideographs' baseline. A column of Calibri
//     alone, one size or several, has the middle of its largest run's
//     ascent and descent where an MS Mincho column has its ideographs'
//     centre, four fifths of an exact column from its start (within
//     0.11 points), where litho put the baseline.
func wordMid(l *lineBox) (mid float64, ref *lineItem, ok bool) {
	var side *lineItem
	for _, it := range l.items {
		if it.text == nil || it.text.Upright || it.atomic != nil || it.tab || it.blank {
			continue
		}
		if side == nil || it.ascent+it.descent > side.ascent+side.descent {
			side = it
		}
	}
	up := l.upright
	switch {
	case side != nil && (up == nil || side.ascent+side.descent > up.ascent+up.descent):
		return side.baseline - float64((side.ascent-side.descent)/2), side, true
	case up != nil:
		return up.baseline + l.uprightMid, up, true
	}
	return 0, nil, false
}

// wordCentre centres each sideways glyph run of the vertical line l on
// its centre line ([wordMid]), as Word sets a column: the middle of the
// run's ascent and descent on the axis its ideographs stand on, whatever
// their size or the run's, where a horizontal line aligns their
// baselines; on a line without upright text, the runs of its largest
// run's face alone. Upright runs of the largest upright one's face, of
// any size, are centred on that line too
// ([inlineState.wordCentreUpright]).
//
// # Corpus evidence
//
//   - probe, docx: vert-sizes, printed by Word for the web, sets the
//     baseline of a 7 point Calibri label 2.45 to 2.55 points beside the
//     centre of the ideographs of its column, MS Mincho and SimSun of 9,
//     11, 14 and 20 points (Calibri's (a - d) / 2 at 7 points is 2.39,
//     a and d its ascent and descent); litho put it 3.40 to 7.61 points
//     off, on the ideographs' baseline.
//   - litho/docx: intl-vertical-text prints its Calibri 11 runs 3.75
//     points beside the centre of the MS Mincho 11 of their columns,
//     where litho put them 4.18 points off.
//   - probe, docx: vert-alignment-m15 (compatibility mode 15) prints the
//     same 3.75 points at 11 points, and vert-cell-box-m15 3.70 to 3.78
//     in its tbRlV, tbLrV and eaVert cells and boxes, where litho put
//     them 4.13 to 4.19 points off.
func (s *inlineState) wordCentre(l *lineBox) {
	mid, ref, ok := wordMid(l)
	if !ok {
		return
	}
	for _, it := range l.items {
		if it.text == nil || it.atomic != nil || it.tab {
			continue
		}
		if it.text.Upright {
			s.wordCentreUpright(l, it, mid)
			continue
		}
		if l.upright == nil && !oneProgram(it.text.Face, ref.text.Face) {
			// A line of sideways runs alone centres those of its
			// largest run's face.
			continue
		}
		it.baseline = mid + float64((it.ascent-it.descent)/2)
	}
}

// wordCentreUpright centres the upright run it of the vertical line l on
// mid, the line's centre line ([wordMid]), when it is of the face of the
// line's largest upright run: Word keeps one centre line down a column,
// where a horizontal line aligns the runs' baselines. Its em box splits
// as the largest run's does, scaled to its size. A combined run, and a
// run of another face, keep their baselines.
//
// # Corpus evidence
//
//   - probe, docx: vertical-mixed, printed by Word for the web, centres
//     the MS Mincho runs of 7, 10.5, 14, 20 and 28 points of each column
//     of a tbRl section within 0.02 points of one another, in pairs and
//     triples, auto, exact and at least, with and without a lines grid;
//     litho put the smaller runs 1.33 to 7.98 points off the largest,
//     on its baseline.
func (s *inlineState) wordCentreUpright(l *lineBox, it *lineItem, mid float64) {
	if l.upright == nil {
		return
	}
	big := l.upright.text
	if it.text.Combined || big.Size <= 0 || !oneProgram(it.text.Face, big.Face) {
		return
	}
	it.baseline = mid - l.uprightMid*it.text.Size/big.Size
}

// oneProgram reports two faces of one font program.
func oneProgram(a, b *typeset.Face) bool {
	return a == b || a != nil && b != nil && a.Key != "" && a.Key == b.Key
}

// naturalExtent returns the extent of l above and below its baseline as
// Writer measures a line's natural height: the face ascent plus its line
// gap of each glyph run and of the container's strut above, the descents
// below, each run where its baseline shift puts it, and the margin boxes
// of the atomic inlines. text is the height the glyph runs and the strut
// alone take, the atomic inlines left out. Under css.Style.WordRules a
// run's text effects add the room Word gives them
// ([officefx.WordRunReach]), which the proportional spacing scales with
// the glyphs'; under css.Style.WordRules
// the strut counts only on an empty line and, from mode 15, on a line of
// pictures alone, as Word measures a line; before mode 15 such a line is
// its pictures' height, which a proportional spacing does not scale. Under
// css.Style.WordRules a run of spaces counts for nothing, so a line of
// spaces alone is an empty line, and the outside label of a list item's
// first line counts above the baseline ([inlineState.wordMarkerAbove]),
// not in the text's height.
// Under css.Style.WordRules a character box (css.Office.CharacterBox) is
// a glyph run of its face, and a phonetic guide set as a column beside its
// base ([engine.wordBesideRuby]) is text as long as the column: above the
// baseline by its reach, below it by the rest of its length past the
// line's ascent, so that a proportional spacing scales it. Under
// css.Office.WriterLines the strut counts on an empty line alone,
// and in text on a line of pictures alone (see [writerStrut]), and each
// glyph run and the strut take Writer's whole twips ([writerRun]).
// Under css.Style.WordRules the text's height counts each glyph run at
// the baseline: a run raised or lowered (ECMA-376 Part 1, 17.3.2.24
// position) grows the line by its shift, which a proportional spacing
// does not scale.
//
// # Corpus evidence
//
//   - litho/docx run-position-spacing: on lines of 259/240, a line of
//     Calibri 11 holding a run raised 6 points and one lowered 6 points
//     has its baseline 6.02 points further below the line before than a
//     plain line has, and the line after 5.97 points further below it;
//     scaling the shifts with the glyphs put that line 6.95 points down.
//   - libreoffice/docx ooxmlimport/bnc773061.docx (a 20 point line
//     holding runs raised 10 and lowered 5 points, single spaced) and
//     openxmlsdk/docx v2FxTestFiles/wordprocessing/bookmark/bookmark.docx
//     (a 72 point run raised 24 points beside a 96 point one) keep
//     their baselines within 0.25 points either way.
//   - probe, docx: ruby-spacing.docx, printed by Word for the web
//     (compatibility mode 15): 東京 of 10.5 points beside a column of 4
//     kana of 5 points, on lines of 240, 259, 360 and 480 twentieths,
//     puts the line after it 20.0, 21.5, 30.25 and 40.25 points lower,
//     plain lines stepping 13.5, 14.75, 20.25 and 27.25; 6 kana, 25.5,
//     28.0, 40.75 and 55.75.
//   - litho/docx: intl-ruby, とうきょう of 5.5 points beside 東京 of 11
//     points on a line of 259 twentieths that also holds guides raised
//     over their bases, sets the line after it 37.75 points lower.
func (s *inlineState) naturalExtent(l *lineBox) (above, below, text float64) {
	st := s.root.st
	m := s.e.faceMetrics(st, s.root.lang)
	above, below = m.Ascent+max(m.LineGap, 0), m.Descent
	if st.WriterLines {
		above, below = writerRun(m.Ascent, m.Descent, m.LineGap)
	}
	textAbove, textBelow := above, below
	runs, atomics := lineContent(l, st.WriterLines)
	switch {
	case st.WordRules > 0:
		if runs || atomics && st.WordRules < wordPictureStrut {
			above, below = 0, 0
			textAbove, textBelow = 0, 0
		}
	case st.WriterLines:
		strut, textStrut := writerStrut(runs, atomics)
		if !strut {
			above, below = 0, 0
		}
		if !textStrut {
			textAbove, textBelow = 0, 0
		}
	}
	if st.WordRules > 0 {
		if a, ok := s.wordMarkerAbove(true); ok {
			// The label raises the line; a proportional spacing scales
			// the room of its text alone.
			above = max(above, a)
		}
	}
	// colUp and colLen are the reach above the baseline and the length of
	// the longest Word column beside its base ([engine.wordBesideRuby]).
	var colUp, colLen float64
	for _, it := range l.items {
		shift := it.baseline - l.baseline
		textShift := shift
		if st.WordRules > 0 {
			textShift = 0
		}
		up, down := it.ascent, it.descent
		switch {
		case it.blank:
			continue
		case it.text != nil && it.atomic == nil:
			up += max(it.gap, 0)
			if st.WriterLines {
				up, down = s.writerItem(it)
			}
			if st.WordRules > 0 {
				a, b := officefx.WordRunReach(it.box.st.TextEffects, it.text.Size, it.descent)
				up, down = up+a, down+b
				// Word's emphasis marks reach past the glyphs ([wordMark]).
				if ext, over, ok := s.emphasisExtent(it); ok && over {
					up = max(up, ext)
				} else if ok {
					down = max(down, ext)
				}
			}
			if st.WriterLines || wordBorderedLines(st) {
				a, b := s.runEdges(it.box)
				up, down = up+a, down+b
			}
			textAbove = max(textAbove, up-textShift)
			textBelow = max(textBelow, down+textShift)
		case it.atomic == nil:
			continue
		case st.WordRules > 0 && it.atomic.st.CharacterBox:
			// A character box counts as a glyph run of its face, its own
			// margin box left out.
			m := s.e.faceMetrics(it.atomic.st, s.root.lang)
			up, down = m.Ascent+max(m.LineGap, 0), m.Descent
			textAbove = max(textAbove, up-textShift)
			textBelow = max(textBelow, down+textShift)
		case st.WordRules > 0 && it.atomic.ruby != nil && besideBase(it.atomic.ruby.container.st):
			colUp, colLen = max(colUp, up-shift), max(colLen, up+down)
			continue
		case st.WordRules > 0 && it.atomic.ruby != nil && it.atomic.ruby.raised:
			// A column of a raised annotation counts as a glyph run of
			// its extent ([engine.raiseRuby]).
			textAbove = max(textAbove, up)
			textBelow = max(textBelow, down)
		case st.WriterLines && it.atomic.ruby != nil:
			// A ruby column counts its base's line, which is text: the
			// room of its annotations is added over and under the line
			// once it is spaced ([inlineState.writerRubyRoom]).
			up, down = it.atomic.ruby.baseAbove, it.atomic.ruby.baseBelow
			textAbove = max(textAbove, up-shift)
			textBelow = max(textBelow, down+shift)
		}
		above = max(above, up-shift)
		below = max(below, down+shift)
	}
	if colLen > 0 {
		// A column is text: it reaches above the baseline as far as it
		// reaches, and below it by the rest of its length past the line's
		// ascent.
		above, textAbove = max(above, colUp), max(textAbove, colUp)
		below, textBelow = max(below, colLen-above), max(textBelow, colLen-textAbove)
	}
	return above, below, textAbove + textBelow
}

// wordBorderedLines reports a block container laid out by Word's rules
// whose lines are single spaced or wider, a proportional spacing of at
// least 1 or none: the run borders of its lines grow them
// ([inlineState.runEdges]). A line spaced closer or at an exact height is
// left as its spacing makes it, the border reaching past it.
//
// # Corpus evidence
//
//   - libreoffice/docx layout/hidden-para-separator.docx: Word prints a
//     line of 0.9 lines holding runs of a 0.5-point border at the
//     baseline the line has without them, the borders past its top.
//   - openxmlsdk/docx O14ISOStrict/Word/rPr-bdr-Text_Border-val_dotDash_color_auto.docx:
//     on lines of 1.15, a bordered run grown by its border raises layout
//     from 0.792 to 0.898.
func wordBorderedLines(st *css.Style) bool {
	if st.WordRules == 0 {
		return false
	}
	switch st.LineRule {
	case css.LineRuleCSS:
		return true
	case css.LineRuleMultiple:
		return st.LineHeight.Kind != css.Number || st.LineHeight.Value >= 1
	case css.LineRuleExact, css.LineRuleExactFields, css.LineRuleExactFieldsBreak, css.LineRuleCentred:
	}
	return false
}

// exactLines reports a line rule that makes every line LineHeight tall:
// [css.LineRuleExact] and the field rules built on it.
func exactLines(r css.LineRule) bool {
	return r == css.LineRuleExact || r == css.LineRuleExactFields || r == css.LineRuleExactFieldsBreak
}

// runEdges returns the padding and border widths above and below the
// glyph runs of inline box b, b's and those of the inline boxes around it,
// which grow a line under css.Office.WriterLines as Writer grows a line by
// the spacing and the border of a character border (ODF 1.3, Part 3,
// 20.183 fo:border and 20.240 fo:padding on text properties), and in a
// container laid out by Word's rules at single spacing or wider
// ([wordBorderedLines]) as Word grows a line by a run border and its
// space (ECMA-376 Part 1, 17.3.2.4 bdr), where CSS leaves an inline box's
// vertical edges out of the line's height (CSS 2.1, 10.8.1).
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/charborder.odt prints a paragraph whose
//     text has a 0.45 cm character padding and a 1.05 point border 2 * (0.45
//     cm + 1.05 pt) taller than its text, and a line holding a run of 0.4
//     cm top and 0.3 cm bottom padding with a 1.05 point top and a 3 point
//     bottom border with its run's border box from the line's top.
//   - probe, docx: Word prints a line holding a run of a 3-point border
//     and a 4-point space 14 points taller than a plain Calibri 11 line,
//     the border's outer edges on the line's top and bottom, on a line of
//     its own and mid-paragraph alike; a 0.5-point border of no space
//     grows its line by a point.
func (s *inlineState) runEdges(b *box) (above, below float64) {
	if b != nil && b.kind == kindText {
		b = s.parentInline(b)
	}
	for ; b != nil && b != s.root; b = s.parentInline(b) {
		pd, bd, m := edgesOf(b, 0)
		above += max(m[css.Top], 0) + pd[css.Top] + bd[css.Top]
		below += max(m[css.Bottom], 0) + pd[css.Bottom] + bd[css.Bottom]
	}
	return above, below
}

// gridExtent returns the extent of l above and below its baseline that
// decides how many pitches a line of a document grid takes
// ([css.Office.GridPitch]): that of its glyph runs, its atomic inlines
// and the list label it opens ([inlineState.wordMarkerAbove]), each where
// its baseline shift puts it, as Word sizes a line by what it holds; on a
// line holding none of them, that of its block container's font, the
// paragraph mark's. A run is measured in the container's face at the
// run's size, the face the paragraph's line is measured in: the run's own
// face may be a stand-in of other metrics, a fallback face for its script
// among them, whose height would grow lines Word lays out in the face the
// document names. A run of spaces counts for nothing. A ruby column
// counts its base and its raised annotation ([engine.raiseRuby]), one
// placed by the CSS rules nothing.
//
// # Corpus evidence
//
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/page_layout/page_layout_big_file/Indent_Spacing.docx
//     prints 11.5 and 12 point Chinese text, which the fixture fonts draw
//     in a fallback face taller than a pitch, on lines of one pitch of a
//     15.6-point grid.
//   - poi/docx: integration/stress019.docx prints 12-point ruby bases
//     with 5-point annotations raised 9 points on lines of one 18-point
//     pitch (17.5 points of ascent and descent); document/61470.docx an
//     11-point base under a 5.5-point annotation raised 10 points on two
//     (18.75).
//   - probe, docx: on a grid of 15.6 points, Word prints the lines of
//     36-point text in a paragraph whose mark is 48 points three pitches
//     apart, its last line too, and an empty paragraph of a 48-point mark
//     four pitches tall.
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/cover_page/coverpage3.docx
//     prints the 36-point lines of a cover text box whose paragraph marks
//     are 48 points 46.8 points apart, three pitches of 15.6.
func (s *inlineState) gridExtent(l *lineBox) (above, below float64) {
	st := s.root.st
	size := s.e.fontSize(st)
	if size <= 0 {
		return 0, 0
	}
	m := s.e.faceMetrics(st, s.root.lang)
	up, down := m.Ascent/size, m.Descent/size
	held := false
	for _, it := range l.items {
		shift := it.baseline - l.baseline
		switch {
		case it.atomic != nil && (it.atomic.ruby == nil || it.atomic.ruby.raised):
			above = max(above, it.ascent-shift)
			below = max(below, it.descent+shift)
			held = true
		case it.atomic == nil && it.text != nil && !it.blank:
			above = max(above, float64(up*it.text.Size)-shift)
			below = max(below, float64(down*it.text.Size)+shift)
			held = true
		}
	}
	if !held {
		above, below = m.Ascent, m.Descent
	}
	if a, ok := s.wordMarkerAbove(false); ok {
		above = max(above, a)
	}
	return above, below
}

// writerStrut reports whether the font of a block container under
// css.Office.WriterLines counts in the natural height of a line holding
// glyph runs (runs) and atomic inlines (atomics), as Writer sizes a
// paragraph's line: on an empty line alone. textStrut reports whether it
// counts in the height of the line's text, which a proportional spacing
// scales: on a line holding no glyph run, so a line of pictures alone
// takes the room of a line of the container's font.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, .fodt paragraphs
//     setting no line height, in Liberation Serif, DejaVu Sans and
//     Carlito at 8, 12 and 24 points: lines 9.2, 13.8 and 27.6 points
//     apart in Liberation Serif, 9.3, 14 and 27.95 in DejaVu Sans, 9.75,
//     14.65 and 29.3 in Carlito, the first baseline 7.5, 11.2 and 22.4
//     points below the top margin in Liberation Serif, its ascent and its
//     whole line gap, 0.5 points lower than half the gap would put it at
//     24 points.
//   - probe, odt: a Liberation Serif 24 point paragraph whose text is all
//     8 points spaces its lines 9.2 points apart, as an 8 point paragraph
//     does, the 24 point font adding nothing; the same at fo:line-height
//     100%, and 115% adds 15% of 9.2 points.
//   - probe, odt: a 12 point line holding a 24 point run puts the
//     baseline 22.4 points below the line's top and the next line 5.2
//     points below it, the 24 point run's ascent and descent; a
//     DejaVu Sans or Carlito run in a Liberation Serif line takes the
//     tallest ascent and the deepest descent of the two faces.
//   - probe, odt: a picture 0.2 cm tall alone in a Liberation Serif
//     12 point paragraph makes its line 5.7 points tall, at fo:line-height
//     100% too, where the font's line is 13.8; at 115% the line takes
//     2.07 points more below the picture, 15% of the font's line. A 2 cm
//     picture alone ends its line at its bottom, followed by a space it
//     takes the font's 2.6 point descent more.
//   - probe, odt: an empty paragraph, the paragraphs of a table's cells,
//     of a list's items and of a header are 13.8 points tall in
//     Liberation Serif 12 points; a superscript at 58% grows no line.
func writerStrut(runs, atomics bool) (strut, textStrut bool) {
	return !runs && !atomics, !runs
}

// writerSixths is the number of steps a point is split into when Writer
// measures a face: sixths of a twip, a measurement of LibreOffice (the
// grid its font metrics land on before they are taken in whole twips).
const writerSixths = twips * 6

// writerRun returns the extent above and below the baseline of a glyph
// run of a face whose ascent, descent and line gap at the run's size are
// ascent, descent and gap, in points, as Writer sizes a line by it: each
// metric is taken in sixths of a twip, rounded; the run's height is its
// ascent and descent in whole twips, rounded half up, the line gap
// rounded to whole twips on its own and added above; above is the
// ascent in whole twips with the gap, below the rest of the height. A
// line is the tallest above and the deepest below of what it holds.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 1,692 single-spaced
//     paragraphs of three lines, each at the top of its page: Liberation
//     Serif, Sans and Mono, DejaVu Sans and Serif, Carlito, Caladea, Noto
//     Sans and Serif from 6 to 72 points in half points, Liberation
//     Serif, Liberation Sans, DejaVu Sans and Carlito bold, italic and
//     both from 6 to 24 points, and lines holding two faces from 8 to 24
//     points. Every first baseline below the top margin and every line
//     pitch is the rule's, to the twip, in all 1,692; rounding the
//     metrics' sum to whole twips gets 1,375 pitches right, and no pixel
//     grid of a device from 72 to 3,000 dpi gets them all.
//   - probe, odt: Liberation Serif 10 points, 231 twips where the
//     metrics sum to 229.98; DejaVu Sans 12 points, 280 twips where they
//     sum to 279.38; Liberation Mono 25 and 57 points, 567 and 1,291
//     twips where they sum to 566.41 and 1,291.41.
//   - probe, odt: a line holding Liberation Serif and Liberation Sans,
//     DejaVu Sans and Liberation Serif, or Liberation Sans and Carlito at
//     one size takes the larger ascent and the larger descent of the
//     two, 51 of 51.
func writerRun(ascent, descent, gap float64) (above, below float64) {
	a, d, g := writerSteps(ascent), writerSteps(descent), writerSteps(max(gap, 0))
	up := writerWhole(a)
	return float64(up+writerWhole(g)) / twips, float64(writerWhole(a+d)-up) / twips
}

// writerItem returns the extent of the glyph run it above and below the
// baseline under Writer's rules ([writerRun]), from the metrics of its
// box's face. The shaper hands a run's metrics in 26.6 fixed point of
// its shaping unit, up to a fiftieth of a twip off at large sizes, which
// moves a metric across a sixth of a twip; the face's own metrics are
// taken where they are the run's to that precision, and the run's
// otherwise, as for a run a fallback face draws.
func (s *inlineState) writerItem(it *lineItem) (above, below float64) {
	a, d, g := it.ascent, it.descent, it.gap
	if it.box != nil {
		m := s.e.faceMetrics(it.box.st, s.root.lang)
		if math.Abs(m.Ascent-a) < writerShaped && math.Abs(m.Descent-d) < writerShaped && math.Abs(max(m.LineGap, 0)-max(g, 0)) < writerShaped {
			a, d, g = m.Ascent, m.Descent, m.LineGap
		}
	}
	return writerRun(a, d, g)
}

// writerShaped is how far, in points, a run's metrics from the shaper may
// lie from its face's for [inlineState.writerItem] to take the face's:
// past the 26.6 rounding of the coarsest shaping unit, a sixty-fourth of
// a point, and well under any difference between two faces.
const writerShaped = 0.05

// writerSteps returns v, in points, in Writer's sixths of a twip,
// rounded half up.
func writerSteps(v float64) float64 {
	// The nudge keeps a value that falls on a half step in exact
	// arithmetic on it after the float multiplication.
	return math.Floor(float64(v*writerSixths) + 0.5 + 1e-7)
}

// writerWhole returns the sixths of a twip s in whole twips, rounded
// half up.
func writerWhole(s float64) float64 {
	return math.Floor((s + 3) / 6)
}

// writerRoom returns the room a proportional spacing f of 1 or more adds
// to a line whose text is text points tall under Writer's rules: the
// spaced height in whole twips, rounded down, less the text's height.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 252 paragraphs of
//     21 lines in Liberation Serif, Liberation Sans and DejaVu Sans at 8
//     to 24 points and fo:line-height 100 to 300%: every pitch is the
//     single-spaced pitch in twips times the percentage, rounded down to
//     a whole twip (Liberation Serif 10 points at 103%: 237 twips, where
//     231 times 1.03 is 237.93). Paragraphs at 101 to 140% in Liberation
//     Serif and DejaVu Sans at 10, 12 and 13 points agree, 48 of 48.
func writerRoom(text, f float64) float64 {
	if f <= 1 {
		return 0
	}
	t := float64(text * twips)
	// The nudge keeps a product that is whole in exact arithmetic whole
	// after the float multiplication (1.15 is not exact in binary).
	return max(float64(math.Floor(float64(t*f)+1e-6))-t, 0) / twips
}

// writerShrunk returns the height of a line whose single-spaced height
// is single and whose text is text points tall, at a proportional spacing
// f under 1, under Writer's rules (LibreOffice's
// SwTextFormatter::CalcRealHeight, PropLineSpacingShrinksFirstLine): the
// first line of a paragraph takes f of its height, rounded down to a
// whole twip; every other line its height less 1 - f of its text's,
// that share rounded down to a whole twip. A spacing under 50% counts as
// 50%. Either line has its baseline at four fifths of its height
// ([writerExactAscent]).
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, paragraphs of three
//     lines at 50 to 99% in Liberation Serif and DejaVu Sans at 10, 12
//     and 13 points, each at a page top: every first baseline and every
//     step between baselines as this rule gives, 60 pages of 60
//     (Liberation Serif 12 point, 276 twips single, at 60%: the first
//     line 165 twips with its baseline at 132, the next 166 with its
//     baseline at 132, so the lines step 165 then 166).
func writerShrunk(single, text, f float64, first bool) float64 {
	f = max(f, 0.5)
	n := math.Round(single * twips)
	if first {
		// The nudge keeps a product that is whole in exact arithmetic
		// whole after the float multiplication.
		return float64(math.Floor(float64(n*f)+1e-6)) / twips
	}
	t := float64(text * twips)
	return (n - float64(math.Floor(float64(t*(1-f))+1e-6))) / twips
}

// writerExactAscent returns the baseline of a line of a fixed height h,
// in points, under Writer's rules: four fifths of the height in twips,
// rounded down to a whole twip (LibreOffice's
// SwTextFormatter::CalcRealHeight).
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, Liberation Serif 12
//     point paragraphs of fo:line-height 0.50 to 0.99 cm and 13 other
//     lengths in cm, mm, in and pt: the first baseline 226 twips below
//     the top margin at 283 twips (0.8 times 283 is 226.4), 244 at 306
//     and 249 at 312, in 63 of 63.
func writerExactAscent(h float64) float64 {
	return float64(math.Floor(float64(exactAscent*h*twips)+1e-6)) / twips
}

// picturesDescent returns the extent below the baseline of a line l
// whose natural extent below it is below, as Writer measures a line of
// pictures alone at a proportional spacing of 100% or more: the deepest
// descent of its atomic inlines, the container's font left out, so a
// picture on the baseline ends the line. A line holding a glyph run, a
// space included, keeps below. A picture shorter than the font's ascent
// is not measured.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a 108 point
//     as-character picture alone in a Carlito 11 point paragraph, or on a
//     line of its own between line breaks, makes the line 108 points tall
//     at 100%, 109.07 at 108% and 114.7 at 150%, the room of the text
//     alone added; the 2.9 point descent counts only when
//     a space follows the picture. A 1 cm picture between line breaks in
//     Liberation Serif 12 point loses the 2.6 point descent at 100%, 115%
//     and 200% alike.
//   - litho/odt paper-margins-none-a4-landscape: the caption under the
//     picture of each paper document sits 3 points higher than the
//     descent would put it, which keeps the last line on the first page.
func (s *inlineState) picturesDescent(l *lineBox, below float64) float64 {
	runs, atomics := lineContent(l, false)
	if runs || !atomics {
		return below
	}
	below = 0
	for _, it := range l.items {
		if it.atomic != nil {
			below = max(below, it.descent+it.baseline-l.baseline)
		}
	}
	return below
}

// wordPictureStrut is the first Word compatibility mode that sizes a line
// of pictures alone with its paragraph mark's font and sits the pictures'
// bottoms at the font's descent, a measurement of Word.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/128197_compat14 and 128197_compat15:
//     the same paragraph of 36 point text and a 2 point tall shape on a
//     line of its own at 276/240; Word 2010's mode draws the shape's
//     line 2 points tall, Word 2013's as tall as a 36 point text line.
//   - litho/docx paper-*: Word ends the line of a 108 point picture alone,
//     over a Calibri 11 point mark at 259/240, 1.1 points below the
//     picture, the room the proportional spacing adds, where the picture
//     on the baseline would leave the mark's 2.95 point descent too.
const wordPictureStrut = 15

// dropPictures moves the atomic inlines of a line holding no glyph run
// down by the descent of the container's font, so their bottoms sit at
// it, as Word places the pictures of such a line from mode 15.
func (s *inlineState) dropPictures(l *lineBox) {
	runs, atomics := lineContent(l, false)
	if runs || !atomics {
		return
	}
	d := s.e.faceMetrics(s.root.st, s.root.lang).Descent
	for _, it := range l.items {
		if it.atomic != nil {
			it.baseline += d
		}
	}
}

// lineContent reports whether l holds a glyph run and an atomic inline;
// under writer, Writer's rules, a ruby column is text, not an atomic
// inline, and otherwise a character box (css.Office.CharacterBox) is.
func lineContent(l *lineBox, writer bool) (runs, atomics bool) {
	for _, it := range l.items {
		switch {
		case writer && it.atomic != nil && it.atomic.ruby != nil:
			runs = true
		case !writer && it.atomic != nil && it.atomic.st.CharacterBox:
			runs = true
		case it.atomic != nil:
			atomics = true
		case it.text != nil && len(it.text.Glyphs) > 0 && !it.blank:
			runs = true
		}
	}
	return runs, atomics
}

// lineSpaces reports whether the characters start to end of paragraph p
// are spaces (U+0020) alone, a run Word does not measure when it sizes a
// line: spaces set larger than the text around them leave the line as
// tall as the text, and a line of such spaces alone is as tall as its
// paragraph mark.
//
// # Corpus evidence
//
//   - probe, docx: Word prints Calibri 11 lines holding three 24-point
//     spaces between words or at their end 13.5 points apart, as plain
//     lines, a paragraph of three 24-point spaces alone 13.3 points tall,
//     and a line holding a 24-point letter 25.75 points below the line
//     before it.
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/mixed_features/webappdis.docx
//     prints lines holding 12-point runs of spaces among 10-point Arial
//     text 11.5 points apart, the Arial line.
func lineSpaces(p *text.Paragraph, start, end int) bool {
	if p == nil || start >= end || end > p.Len() {
		return false
	}
	for i := start; i < end; i++ {
		if p.Rune(i) != ' ' {
			return false
		}
	}
	return true
}
