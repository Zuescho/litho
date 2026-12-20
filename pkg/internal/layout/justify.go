package layout

import (
	"math"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// jcluster is one typographic character unit of a line in visual order,
// for justification: the glyphs [g0, g1] of a line item's run, or an atomic
// inline.
type jcluster struct {
	it     *lineItem
	g0, g1 int
	r      rune
	// sep reports a word separator, hang one that hangs at the line end.
	sep, hang bool
}

// justify spreads free points over the justification opportunities of l
// (CSS Text 3, 7.1 and 7.4) and reports whether it found one. The
// opportunities follow text-justify: inter-word puts one after each word
// separator; the Office modes as [opportunities] and [shares] say; auto,
// as Chromium does, adds one on each side of every
// character of the scripts that set no space between words, Han, kana
// and their punctuation (CSS Text 3, 7.4.1); inter-character puts one
// between every two typographic character units. The spaces that hang at
// the logical line end take none, wherever the bidi reordering put them,
// and nothing is added after the line's last unit.
func (s *inlineState) justify(l *lineBox, free float64) bool {
	return s.justifyAs(l, free, s.root.st.TextJustify)
}

// justifyCount returns the count of the justification opportunities of
// l under text-justify mode, as [inlineState.justify] finds them.
func justifyCount(l *lineBox, mode css.TextJustify) int {
	_, _, count := opportunities(lineClusters(l), mode)
	return count
}

// opportunities returns, for each cluster of cls, whether a justification
// opportunity follows it under text-justify mode, with their count. Under
// the Office modes a line with no word separator takes one between every
// two clusters.
func opportunities(cls []jcluster, mode css.TextJustify) ([]jcluster, []bool, int) {
	n := len(cls)
	// opp[k] reports an opportunity between clusters k and k+1.
	opp := make([]bool, n)
	count := 0
	for k := 0; k+1 < n; k++ {
		a, b := cls[k], cls[k+1]
		if a.hang || b.hang {
			continue
		}
		switch mode {
		case css.JustifyInterCharacter, css.JustifyDistributeCapped:
			opp[k] = true
		case css.JustifyInterWord:
			opp[k] = a.sep
		case css.JustifyAuto, css.JustifyNone, css.JustifyWordEastAsian, css.JustifyWordsElseCharacters:
			opp[k] = a.sep || isCJKIdeographOrSymbol(a.r) || isCJKIdeographOrSymbol(b.r)
		}
		if opp[k] {
			count++
		}
	}
	if count == 0 && mode == css.JustifyWordsElseCharacters {
		return opportunities(cls, css.JustifyInterCharacter)
	}
	return cls, opp, count
}

// shares returns the extra each opportunity of opp takes from free, and
// whether every extra is the same: an equal part, or under
// [css.JustifyDistributeCapped] the word separators' parts first, each at
// most [css.DistributeSpaceGrowth] times its separator's width, and the
// rest in equal parts, or under Word's modes ([wordEastAsian]) the
// separators' parts first, each at most [css.WordSpaceGrowth] times its
// separator's width, and the rest in equal parts to the opportunities
// beside an East Asian character.
func shares(cls []jcluster, opp []bool, count int, free float64, mode css.TextJustify) ([]float64, bool) {
	add := make([]float64, len(cls))
	even := free / float64(count)
	seps := 0
	if (mode == css.JustifyDistributeCapped || wordEastAsian(mode)) && free > 0 {
		for k := range cls {
			if opp[k] && cls[k].sep {
				seps++
			}
		}
	}
	if seps > 0 && wordEastAsian(mode) {
		if eastAsian := eastAsianOpportunities(cls, opp); eastAsian > 0 {
			return wordShares(cls, opp, add, free, seps, eastAsian), false
		}
		seps = 0
	}
	if seps == 0 {
		for k := range add {
			if opp[k] {
				add[k] = even
			}
		}
		return add, mode != css.JustifyDistributeCapped || free <= 0
	}
	part := free / float64(seps)
	given := 0.0
	for k := range cls {
		if opp[k] && cls[k].sep {
			add[k] = min(part, float64(css.DistributeSpaceGrowth*clusterWidth(cls[k])))
			given += add[k]
		}
	}
	if rest := free - given; rest > eps {
		each := rest / float64(count)
		for k := range add {
			if opp[k] {
				add[k] += each
			}
		}
	}
	return add, false
}

// wordEastAsian reports Word's justification modes, which share a line's
// free space as [css.JustifyWordEastAsian] says.
func wordEastAsian(mode css.TextJustify) bool {
	return mode == css.JustifyWordEastAsian || mode == css.JustifyWordsElseCharacters
}

// eastAsianOpportunities returns the count of the opportunities of opp
// beside an East Asian character.
func eastAsianOpportunities(cls []jcluster, opp []bool) int {
	n := 0
	for k := range cls {
		if opp[k] && (isCJKIdeographOrSymbol(cls[k].r) || k+1 < len(cls) && isCJKIdeographOrSymbol(cls[k+1].r)) {
			n++
		}
	}
	return n
}

// wordShares fills add with Word's shares of free over a line holding
// seps word separators and eastAsian opportunities beside an East Asian
// character ([css.JustifyWordEastAsian]): each separator takes an equal
// part, at most [css.WordSpaceGrowth] times its width, and the rest goes
// in equal parts to the East Asian opportunities.
func wordShares(cls []jcluster, opp []bool, add []float64, free float64, seps, eastAsian int) []float64 {
	part := free / float64(seps)
	given := 0.0
	for k := range cls {
		if opp[k] && cls[k].sep {
			add[k] = min(part, float64(css.WordSpaceGrowth*clusterWidth(cls[k])))
			given += add[k]
		}
	}
	if rest := free - given; rest > eps {
		each := rest / float64(eastAsian)
		for k := range cls {
			if opp[k] && (isCJKIdeographOrSymbol(cls[k].r) || k+1 < len(cls) && isCJKIdeographOrSymbol(cls[k+1].r)) {
				add[k] += each
			}
		}
	}
	return add
}

// clusterWidth returns the advance of the cluster c.
func clusterWidth(c jcluster) float64 {
	if c.it.text == nil {
		return c.it.w
	}
	gs := c.it.text.Glyphs
	hs := hscale(c.it.text)
	end := c.it.w
	if c.g1+1 < len(gs) {
		end = float64(gs[c.g1+1].X * hs)
	}
	return max(0, end-float64(gs[c.g0].X*hs))
}

// justifyAs is [inlineState.justify] under text-justify mode.
func (s *inlineState) justifyAs(l *lineBox, free float64, mode css.TextJustify) bool {
	if math.Abs(free) <= eps || mode == css.JustifyNone {
		return false
	}
	cls := lineClusters(l)
	if officeTabs(s.root.st) {
		cls = afterLastTab(l, cls, s.root.st.Direction == css.RTL)
	}
	cls, opp, count := opportunities(cls, mode)
	if count == 0 {
		return false
	}
	add, even := shares(cls, opp, count, free, mode)
	spreadExtras(l, cls, opp, add, even)
	return true
}

// spreadExtras adds add[k] after each cluster k of cls that opp marks,
// moving the glyphs, items and inline box fragments of l after it. even
// reports that every extra is the same.
func spreadExtras(l *lineBox, cls []jcluster, opp []bool, add []float64, even bool) {
	n := len(cls)
	// at holds where each opportunity lies before justification, with its
	// extra, for the inline box fragments: an edge moves by the extra of
	// the opportunities before it.
	type mark struct{ x, extra float64 }
	var at []mark
	for k := range n {
		if opp[k] {
			c := cls[k]
			x := c.it.x + c.it.w
			if c.it.text != nil && c.g1+1 < len(c.it.text.Glyphs) {
				x = c.it.x + float64(c.it.text.Glyphs[c.g1+1].X*hscale(c.it.text))
			}
			at = append(at, mark{x, add[k]})
		}
	}
	moved := func(x float64) float64 {
		m, d := 0, 0.0
		for _, a := range at {
			if a.x < x+eps {
				m++
				d += a.extra
			}
		}
		if even && m > 0 {
			// Equal parts move an edge by their count times one part.
			d = float64(float64(m) * at[0].extra)
		}
		return x + d
	}
	for _, f := range l.frags {
		f.x0, f.x1 = moved(f.x0), moved(f.x1)
	}
	// after[it][g] is the extra after glyph g of item it.
	after := map[*lineItem]map[int]float64{}
	for k := range n {
		if opp[k] {
			c := cls[k]
			if after[c.it] == nil {
				after[c.it] = map[int]float64{}
			}
			after[c.it][c.g1] += add[k]
		}
	}
	acc := 0.0
	for _, it := range l.items {
		it.x += acc
		local := 0.0
		if it.text != nil {
			// A scaled run keeps its positions unscaled.
			hs := hscale(it.text)
			for gi := range it.text.Glyphs {
				it.text.Glyphs[gi].X += local / hs
				local += after[it][gi]
			}
		} else {
			local = after[it][0]
		}
		it.w += local
		acc += local
	}
}

// closingPunct reports a fullwidth or ideographic closing punctuation or
// quotation mark, whose blank half Word narrows under
// css.Style.CompressPunctuation.
func closingPunct(r rune) bool {
	switch r {
	case '，', '。', '、', '；', '：', '？', '！', '）', '」', '』', '》', '〉', '】', '”', '’', '．':
		return true
	}
	return false
}

// narrowsBefore reports whether an opening quotation mark of rune r,
// advance adv and size points, not the first of its line, gives up the
// blank half before its glyph under css.Style.CompressPunctuation, as
// a closing punctuation gives up its own ([compressible]): one drawn at
// least nine tenths of an em wide.
//
// # Corpus evidence
//
//   - probe, docx: d72b-docx-open-quote-legacy, SimSun 10.5 points under
//     useFELayout with no compatibility mode: a line of 40 ems in a room
//     1.75, 3.5 or 5.25 points short, its one punctuation “ or ‘ of
//     SimSun (w:hint eastAsia) after an ideograph, keeps its 40th
//     character and draws the quotation mark 1.69 to 5.25 points left of
//     its natural place; after a fullwidth comma the pair narrows by 5.25
//     points; one that starts the line narrows not, the line breaking
//     before its 40th character. Short lines draw “ and ‘ full width
//     after an ideograph, a comma, a full stop or another quotation mark.
func narrowsBefore(r rune, adv, size float64) bool {
	return (r == '“' || r == '‘') && size > 0 && adv >= 0.9*size
}

// compressible reports whether a character of rune r, advance adv and
// size points narrows under css.Style.CompressPunctuation: a closing
// punctuation drawn at least nine tenths of an em wide, a quotation mark
// a Latin face draws proportional being none.
func compressible(r rune, adv, size float64) bool {
	return closingPunct(r) && size > 0 && adv >= 0.9*size
}

// punctRoom returns the room, in points, the compressible punctuation of
// characters [from, to) of p gives up: half an em of each, half an em in
// all at most, Word narrowing the punctuation of a line by no more.
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/page_layout/page_layout_big_file/A5.docx
//     and margin.docx, SimSun 10.5 points: Word ends 30 of their 36
//     lines one ideograph later than their natural widths allow, the
//     line needing 0.11 to 0.50 ems more room than it holds and holding
//     a fullwidth comma or full stop before its end.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/bullet/bullet-simple1.docx
//     and bullet-picture.docx, SimSun 9 points spaced 1.5: of the 66 lines
//     of these four documents and Unit1Translation.docx, a room of half
//     an em a punctuation and 0.5 to 0.65 ems a line breaks 64 as Word
//     does; a room of 0.45 ems a punctuation with no cap per line, or of
//     a whole em, breaks fewer.
func punctRoom(p *ifcPara, w []float64, from, to int) float64 {
	room, most := 0.0, 0.0
	for i := from; i < to; i++ {
		size := p.styleAt(i).FontSize
		if compressible(p.p.Rune(i), w[i], size) || i > from && narrowsBefore(p.p.Rune(i), w[i], size) {
			room += float64(size / 2)
			most = max(most, size/2)
		}
	}
	return min(room, most)
}

// pullsIn reports whether the punctuation that ends the line of
// characters [start, end) of p, over points past its end, stays inside
// it rather than hanging (css.Style.CompressPunctuation): when its own
// blank half does not hold the overflow, the compressible punctuation
// before it gives up the overflow, half an em of each at most, no cap a
// line applying.
//
// # Corpus evidence
//
//   - probe, docx: d72a-docx-hang-legacy, SimSun 10.5 points under
//     useFELayout with no compatibility mode: a line of 39 ideographs'
//     room holding two fullwidth commas and ending its 40th character
//     with 。 narrows each comma by 5.25 points and ends 。 at the
//     margin; with ” of Times New Roman, 4.66 points over, each comma by
//     2.25. With half an em more room Word narrows neither comma, 。
//     reaching past the margin by its blank half; with no comma, or a
//     quarter of an em more room and no comma, the mark hangs whole.
func pullsIn(p *ifcPara, start, end int, over float64, root *box) bool {
	if root == nil || !root.st.CompressPunctuation {
		return false
	}
	last := end - 1
	size := p.styleAt(last).FontSize
	if compressible(p.p.Rune(last), p.p.Advance(last), size) && over <= float64(size/2)+eps {
		return false
	}
	room := 0.0
	for i := start; i < last; i++ {
		if size := p.styleAt(i).FontSize; compressible(p.p.Rune(i), p.p.Advance(i), size) || i > start && narrowsBefore(p.p.Rune(i), p.p.Advance(i), size) {
			room += float64(size / 2)
		}
	}
	return room > 0 && over <= room+eps
}

// compressBreak returns where the line from start breaks when its
// punctuation may narrow (css.Style.CompressPunctuation), end being
// where it breaks at natural widths. The line takes more text when what
// it then holds past avail, the spaces and punctuation that hang aside,
// fits in the room the punctuation before its last character gives up
// ([punctRoom]). It takes none for a line holding a tab.
func (e *engine) compressBreak(p *ifcPara, w []float64, start, end int, x0, avail float64, root *box, org float64) int {
	if root.st.WordRules >= wordJustifiedCompression {
		return justifiedBreak(p, w, start, end, x0, avail, root)
	}
	most := 0.0
	for i := start; i < end; i++ {
		if p.infos[p.p.RunOf(i)].kind == runTab {
			return end
		}
		most = max(most, p.styleAt(i).FontSize/2)
	}
	more, fits := e.breakLineIn(p, w, start, x0, avail+most, root, org)
	if !fits || more <= end {
		return end
	}
	last := more
	for last > start && p.hangs(last-1) {
		last--
	}
	if last > start && p.hangsPunct(root, last-1) {
		last--
	}
	x := x0
	for i := start; i < more; i++ {
		if p.infos[p.p.RunOf(i)].kind == runTab {
			return end
		}
		if i < last {
			x += w[i]
		}
	}
	if last <= start || x-avail > punctRoom(p, w, start, last-1)+eps {
		return end
	}
	return more
}

// compress narrows the compressible punctuation of l before its last
// character, and the blank before an opening quotation mark that does
// not start it ([narrowsBefore]), by need points in all, in equal parts
// of at most half an em each (css.Style.CompressPunctuation), and
// reports whether it found any.
func (s *inlineState) compress(l *lineBox, need float64) bool {
	if s.root.st.WordRules >= wordJustifiedCompression {
		return s.compressJustified(l, need)
	}
	cls := lineClusters(l)
	last := len(cls) - 1
	for last >= 0 && cls[last].sep {
		last--
	}
	opp := make([]bool, len(cls))
	// half holds the most each narrowing gives up, at the cluster after
	// which it narrows: a closing punctuation's own, an opening quotation
	// mark's the one before it.
	half := make([]float64, len(cls))
	n := make([]float64, len(cls))
	count := 0
	for k := range max(last, 0) {
		c := cls[k]
		if c.it.text == nil || c.sep || c.g0 != c.g1 {
			continue
		}
		size := c.it.text.Size
		at := -1
		if compressible(c.r, clusterWidth(c), size) {
			at = k
		} else if k > 0 && narrowsBefore(c.r, clusterWidth(c), size) {
			at = k - 1
		}
		if at >= 0 {
			opp[at] = true
			half[at] += float64(size / 2)
			n[at]++
			count++
		}
	}
	if count == 0 {
		return false
	}
	add := make([]float64, len(cls))
	for k := range cls {
		if opp[k] {
			add[k] = -min(need/float64(count)*n[k], half[k])
		}
	}
	spreadExtras(l, cls, opp, add, false)
	return true
}

// wordJustifiedCompression is the first compatibility mode in which Word
// compresses punctuation by its Word 2013 rule (css.Style.WordRules):
// the justified lines alone, every fullwidth punctuation by at most a
// quarter of an em, after the spaces.
//
// # Corpus evidence
//
//   - probe, docx: cjk-compress-punct and cjk-compress-kana (identical
//     prints), compatibility mode 15, East Asian spacing on, MS Mincho 11
//     points: the justified lines take one or two characters more than
//     under doNotCompress (cjk-compress-none), their spaces narrowing to
//     about four fifths and each blank half of a fullwidth punctuation
//     (the closing ones' after the glyph, the opening ones' before it)
//     by an equal part, 0.75 to 2.5 points, the ideographs keeping their
//     11 points; a line that would take a further character at half an
//     em a blank half, but not at a quarter, does not; the lines that end
//     a paragraph and the left-aligned lines print as under doNotCompress.
//   - probe, docx: d71a-docx-compress-room-fe and d71c-docx-compress-need-fe,
//     mode 15 under useFELayout, left-aligned: no line takes more text.
const wordJustifiedCompression = 15

// openingPunct reports a fullwidth opening bracket or quotation mark,
// whose blank half before its glyph Word narrows on a justified line
// under its Word 2013 rule ([wordJustifiedCompression]).
func openingPunct(r rune) bool {
	switch r {
	case '（', '「', '『', '【', '〔', '《', '〈', '［', '｛', '“', '‘':
		return true
	}
	return false
}

// justifiedNarrows reports whether character i of p, not the first of
// its line (first), narrows on a justified line under Word's 2013 rule:
// a closing punctuation drawn at least nine tenths of an em wide, or an
// opening one so drawn that does not start the line.
func justifiedNarrows(r rune, adv, size float64, first bool) bool {
	if size <= 0 || adv < 0.9*size {
		return false
	}
	return closingPunct(r) || !first && openingPunct(r)
}

// justifiedRoom returns the room, in points, a justified line of
// characters [from, to) of p gives up under Word's 2013 rule
// ([wordJustifiedCompression]): its spaces' share of
// css.Style.JustifyShrink and a quarter of an em a narrowing
// punctuation, no cap a line applying.
func justifiedRoom(p *ifcPara, from, to int, root *box) float64 {
	room := 0.0
	for i := from; i < to; i++ {
		size := p.styleAt(i).FontSize
		switch r, adv := p.p.Rune(i), p.p.Advance(i); {
		case r == ' ':
			room += float64(root.st.JustifyShrink * adv)
		case justifiedNarrows(r, adv, size, i == from):
			room += float64(size / 4)
		}
	}
	return room
}

// justifiedBreak returns where the justified line from start breaks
// under Word's 2013 rule ([wordJustifiedCompression]), end being where it
// breaks at natural widths: at each next opportunity while the line then
// holds past avail no more than the room it gives up ([justifiedRoom]),
// its last character and what hangs aside not narrowing. A line that is
// not justified, or holds a tab, takes no more.
func justifiedBreak(p *ifcPara, w []float64, start, end int, x0, avail float64, root *box) int {
	if lineAlign(root.st, false) != css.AlignJustify {
		return end
	}
	n := p.p.Len()
	best := end
	for cand := end; cand < n; {
		next := cand + 1
		for next < n && !p.allowed(next) {
			next++
		}
		last := next
		for last > start && p.hangs(last-1) {
			last--
		}
		if last > start && p.hangsPunct(root, last-1) {
			last--
		}
		if last <= start {
			return best
		}
		x := x0
		for i := start; i < next; i++ {
			if p.infos[p.p.RunOf(i)].kind == runTab {
				return end
			}
			if i < last {
				x += w[i]
			}
		}
		if x-avail > justifiedRoom(p, start, last-1, root)+eps {
			return best
		}
		best, cand = next, next
	}
	return best
}

// compressJustified narrows l by need points under Word's 2013 rule
// ([wordJustifiedCompression]): its spaces first, each by its share of
// css.Style.JustifyShrink at most, then the blank halves of its fullwidth
// punctuation before its last character in equal parts of at most a
// quarter of an em each, and reports whether it found any to narrow. A
// line that is not justified narrows nothing.
func (s *inlineState) compressJustified(l *lineBox, need float64) bool {
	if lineAlign(s.root.st, false) != css.AlignJustify {
		return false
	}
	cls := lineClusters(l)
	last := len(cls) - 1
	for last >= 0 && cls[last].sep {
		last--
	}
	opp := make([]bool, len(cls))
	// space holds the most each space gives up, quarter the most each
	// punctuation's narrowing does at the cluster after which it narrows,
	// n their count there.
	space := make([]float64, len(cls))
	quarter := make([]float64, len(cls))
	n := make([]float64, len(cls))
	spaces, count := 0.0, 0
	for k := range max(last, 0) {
		c := cls[k]
		if c.it.text == nil || c.g0 != c.g1 {
			continue
		}
		if c.sep {
			if c.r == ' ' {
				space[k] = float64(s.root.st.JustifyShrink * clusterWidth(c))
				spaces += space[k]
				opp[k] = true
			}
			continue
		}
		size := c.it.text.Size
		at := -1
		switch {
		case closingPunct(c.r) && justifiedNarrows(c.r, clusterWidth(c), size, false):
			at = k
		case k > 0 && justifiedNarrows(c.r, clusterWidth(c), size, false):
			at = k - 1
		}
		if at >= 0 {
			opp[at] = true
			quarter[at] += float64(size / 4)
			n[at]++
			count++
		}
	}
	if count == 0 && spaces <= 0 {
		return false
	}
	fromSpaces := min(need, spaces)
	rest := need - fromSpaces
	add := make([]float64, len(cls))
	for k := range cls {
		if !opp[k] {
			continue
		}
		if space[k] > 0 {
			add[k] -= fromSpaces * space[k] / spaces
		}
		if n[k] > 0 && count > 0 {
			add[k] -= min(rest/float64(count)*n[k], quarter[k])
		}
	}
	spreadExtras(l, cls, opp, add, false)
	return true
}

// lineClusters returns the typographic character units of l in visual
// order: a run's glyphs grouped by the cluster each starts, an atomic
// inline as one unit.
func lineClusters(l *lineBox) []jcluster {
	var out []jcluster
	for _, it := range l.items {
		if it.tab {
			continue
		}
		if it.text == nil {
			if it.atomic != nil {
				out = append(out, jcluster{it: it, r: utf8.RuneError})
			}
			continue
		}
		first := len(out)
		gs := it.text.Glyphs
		for gi := 0; gi < len(gs); gi++ {
			start := gi
			for gi+1 < len(gs) && !gs[gi+1].HasText() {
				gi++
			}
			text := it.text.GlyphText(start)
			r, _ := utf8.DecodeRuneInString(text)
			out = append(out, jcluster{it: it, g0: start, g1: gi, r: r, sep: text == " " || text == "\u00a0"})
		}
		// The spaces that hang are the logically last separators: the
		// visually first ones of a right-to-left run.
		own := out[first:]
		drop := it.hang
		if it.rtl {
			for k := 0; k < len(own) && drop > 0; k++ {
				if own[k].sep {
					own[k].hang = true
					drop--
				}
			}
		} else {
			for k := len(own) - 1; k >= 0 && drop > 0; k-- {
				if own[k].sep {
					own[k].hang = true
					drop--
				}
			}
		}
	}
	return out
}

// isCJKIdeographOrSymbol reports a character of the scripts that set no
// space between words, around which Chromium justifies: CJK ideographs,
// radicals, strokes, kana, CJK symbols and punctuation, enclosed and
// compatibility forms, and fullwidth forms (Blink's
// Character::IsCJKIdeographOrSymbol).
func isCJKIdeographOrSymbol(r rune) bool {
	switch {
	case r >= 0x2E80 && r <= 0x2FDF, // CJK and Kangxi radicals
		r >= 0x2FF0 && r <= 0x303F,   // ideographic description, CJK symbols and punctuation
		r >= 0x3040 && r <= 0x30FF,   // hiragana, katakana
		r >= 0x3190 && r <= 0x31FF,   // kanbun, strokes, katakana extension
		r >= 0x3200 && r <= 0x33FF,   // enclosed CJK, compatibility
		r >= 0x3400 && r <= 0x4DBF,   // extension A
		r >= 0x4E00 && r <= 0x9FFF,   // unified ideographs
		r >= 0xF900 && r <= 0xFAFF,   // compatibility ideographs
		r >= 0xFE30 && r <= 0xFE4F,   // CJK compatibility forms
		r >= 0xFF00 && r <= 0xFFEF,   // halfwidth and fullwidth forms
		r >= 0x20000 && r <= 0x3FFFF: // supplementary ideographs
		return true
	}
	return false
}

// shrinkWordOverflow is the share of the word a shrinking justified line
// takes, with the space before it, that may reach past the line's end at
// natural spacing: Word moves a word onto a line by narrowing the spaces
// only when at least two thirds of it and its space fit unshrunk, a
// measurement of Word, which ECMA-376 leaves to the application (Part 1,
// 17.18.44 ST_Jc both).
//
// # Corpus evidence
//
//   - litho/docx paper-*: of 345 lines Word justifies in Calibri 11 points
//     across the paper matrix, a rule of at most 22% of each space and at
//     most a third of the word and its space past the end breaks 337 as
//     Word does; a 20% space limit alone breaks 286, LibreOffice's 25%
//     alone 254. Most of the 8 others are within the difference between
//     the advances Word places Calibri's glyphs at, up to 0.2 point a
//     glyph off the font's at 11 points, and Carlito's.
const shrinkWordOverflow = 1.0 / 3

// shrinkBreak returns where the justified line from start breaks when its
// word separators may shrink (css.Style.JustifyShrink), end being where it
// breaks at natural spacing. The line takes the next word when the part
// of it past avail fits in the room the separators give up, that is
// JustifyShrink of each, and is at most shrinkWordOverflow of the width
// of the word and the spaces before it, or under Writer's rules
// (css.Office.WriterLines) when Writer's weighing takes it
// ([writerShrinks]). It takes one word at most, and none from a line
// holding a tab. The separators that give up room are those inside the
// line, with the one before the next word when the line breaks at a
// separator; under Writer's rules that one always counts.
//
// # Corpus evidence
//
//   - probe, docx: cjk-justify (compatibility mode 15), justified lines
//     of Calibri 11 words and SimSun 11 ideographs, which break between
//     ideographs: Word takes one more ideograph that reaches 0.76 and
//     0.8 points past the line's end beside four 2.49-point spaces
//     ("B. lines grid, distribute:", "A. lines grid, both:"), and none
//     that reaches 2.72 or 2.75 past ("B. no grid, distribute:", "A. no
//     grid, both:"), more than the 2.19 their four spaces give up.
func (e *engine) shrinkBreak(p *ifcPara, w []float64, start, end int, x0, avail float64, root *box, org float64) int {
	spaces, space := 0, 0.0
	for i := start; i < end; i++ {
		if p.infos[p.p.RunOf(i)].kind == runTab {
			return end
		}
		if p.p.Rune(i) == ' ' {
			spaces++
			space = w[i]
		}
	}
	atSpace := false
	for i := end - 1; i >= start && p.p.Rune(i) == ' '; i-- {
		spaces--
		atSpace = true
	}
	if spaces <= 0 || space <= 0 {
		return end
	}
	// The separator the break follows comes inside the line with the next
	// word.
	give := spaces
	if atSpace || root.st.WriterLines {
		give++
	}
	more := float64(root.st.JustifyShrink * space * float64(give))
	end2, fits := e.breakLineIn(p, w, start, x0, avail+more, root, org)
	if !fits || end2 <= end {
		return end
	}
	next := end + 1
	for next < end2 && !p.allowed(next) {
		next++
	}
	for i := start; i < next; i++ {
		if p.infos[p.p.RunOf(i)].kind == runTab {
			return end
		}
	}
	last := next
	for last > end && p.hangs(last-1) {
		last--
	}
	from := end
	for from > start && p.p.Rune(from-1) == ' ' {
		from--
	}
	x, word := x0, 0.0
	for i := start; i < last; i++ {
		x += w[i]
		if i >= from {
			word += w[i]
		}
	}
	if root.st.WriterLines {
		if !writerShrinks(x-avail, word, space, spaces, p.endsAt(next)) {
			return end
		}
		return next
	}
	if x-avail > float64(shrinkWordOverflow*word)+eps {
		return end
	}
	return next
}

// endsAt reports whether only hanging spaces follow character i of p.
func (p *ifcPara) endsAt(i int) bool {
	for ; i < p.p.Len(); i++ {
		if !p.hangs(i) {
			return false
		}
	}
	return true
}

// writerExpansionWeight is the weight Writer gives the widening of a
// line's spaces against the narrowing that takes one more word on it.
//
// # Corpus evidence
//
//   - probe, odt: 5,287 justified paragraphs of Liberation Mono 10
//     points (2 to 16 spaces before a word of 1 to 12 letters, the
//     overflow in 0.1-point steps) printed with JustifyLinesWithShrinking
//     true, measured in Writer's advances: a weight of 1/1.7 with the
//     25% space limit takes or leaves the word as Writer does in 5,270;
//     the 17 others lie within the probe's 0.1-point step of the space
//     limit. Without the weighing the word is taken in 991 lines more
//     than Writer takes it.
const writerExpansionWeight = 1 / 1.7

// writerShrinks reports whether Writer takes one more word on a justified
// line by narrowing its spaces, the shrink limit being met
// (css.Style.JustifyShrink): over is how far the line with the word
// reaches past the line's end, word the width of the word and the space
// before it, space the width of a space and spaces the count of spaces
// between the line's words without it. Writer compares the narrowing,
// the ratio of a space to its narrowed width, with the widening of the
// line's spaces that leaving the word out needs, weighted by
// writerExpansionWeight, and narrows when the widening is not less. The
// line that ends its paragraph takes the word whenever the limit is met.
// LibreOffice writes JustifyLinesWithShrinking true when it saves a
// document of Word 2013's compatibility mode (MS-DOCX, 2.3.4
// compatibilityMode 15) as ODF, and false in a new document.
//
// # Corpus evidence
//
//   - libreoffice/odt layout/crashHyphen.fodt: the last line of a
//     justified paragraph in 14-point Liberation Sans keeps "behind;",
//     3.3 points past the line's end, by narrowing its 4 spaces from 3.89
//     to 3.03 points; nothing is hyphenated.
//   - probe, odt: 678 last lines of justified paragraphs of 2 to 20
//     spaces in Liberation Mono 10 points: 674 take the word whenever 25%
//     of their spaces give the room, whatever the weighing says; the 4
//     others lie within the probe's 0.075-point step of the limit.
func writerShrinks(over, word, space float64, spaces int, last bool) bool {
	if last {
		return true
	}
	n := float64(spaces)
	normal := space + (word-over)/n
	shrunk := space - over/(n+1)
	if shrunk <= 0 {
		return false
	}
	return 1+float64(writerExpansionWeight*(normal-space)/space) >= space/shrunk-eps
}
