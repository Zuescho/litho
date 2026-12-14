package layout

import (
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/hyphenation"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// softHyphen is U+00AD SOFT HYPHEN, a hyphenation opportunity a line
// ending there marks with the hyphenate-character (CSS Text 3, 5.4).
const softHyphen = '­'

// hyphenAuto is the hyphen hyphenate-character: auto picks, U+2010 HYPHEN
// when the font covers it and U+002D HYPHEN-MINUS when not, as Chromium
// does (CSS Text 4, 5.5 leaves the choice to the user agent).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) ends a line broken at a
//     soft hyphen with U+2010 in Liberation Serif and DejaVu Sans Mono, and
//     with the string hyphenate-character gives, nothing for "".
const hyphenAuto = '‐'

// hyphenMark is the hyphen a line broken at a soft hyphen ends with,
// shaped in the soft hyphen's style.
type hyphenMark struct {
	width float64
	spans []text.Span
}

// hyphenates reports a line break before character i of p that follows a
// soft hyphen whose hyphens is not none, or that automatic hyphenation
// chose: the line before it ends with the hyphenate-character.
func (p *ifcPara) hyphenates(i int) bool {
	if i <= 0 || i >= p.p.Len() {
		return false
	}
	if _, ok := p.autoAt[i]; ok {
		return true
	}
	return p.p.Rune(i-1) == softHyphen && p.styleAt(i-1).Hyphens != css.HyphensNone && p.infos[p.p.RunOf(i-1)].kind == runText
}

// hyphenRun returns the lines in a row up to the line break before
// character i of p that end with a hyphen: 0 when that break does not
// hyphenate, 1 for one at a soft hyphen.
func (p *ifcPara) hyphenRun(i int) int {
	if n, ok := p.autoAt[i]; ok {
		return n
	}
	if p.hyphenates(i) {
		return 1
	}
	return 0
}

// autoHyphens is the state automatic hyphenation keeps for a layout: the
// scratch a word is hyphenated in, and the languages whose patterns the
// conversion's budget was charged for.
type autoHyphens struct {
	scratch hyphenation.Scratch
	word    [hyphenation.MaxWord]rune
	points  []int
	charged map[*hyphenation.Language]bool
}

// The minimums Chromium keeps under hyphens: auto, whatever the language:
// two characters before the break and three after.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) breaks each word of
//     a page of text a language, set in a box one pixel wide under
//     hyphens: auto, in en-US, en-GB, de, fr, es, it, pt and nl: 1,183
//     breaks, none with fewer than two characters before or three after
//     it, where the patterns of de, fr, es, it and nl allow two after.
const (
	browserHyphenBefore = 2
	browserHyphenAfter  = 3
)

// autoHyphen returns where the line from start, which character i of p
// overflows at offset x in avail, breaks by automatic hyphenation (CSS
// Text 3, 5.4, hyphens: auto): the last hyphenation point of the word
// holding i, or ending just before it, that the hyphenate-character still
// fits after and that comes after the line's last soft wrap opportunity,
// last. Outside BrowserRules the words before it back to last are tried
// too, the last first, as Writer hyphenates the words of a run that
// joins them without a break opportunity, by underscores or slashes. It
// reports false when no word hyphenates there: a style other than
// hyphens: auto, a language without patterns, a word the patterns or the
// limits leave whole.
//
// Under BrowserRules the minimums are Chromium's, an English word that
// starts with a capital stays whole, and so does the last word of a
// paragraph, a word before a forced break not counted, unless it starts the
// line: a last word wider than its line takes a line of its own and breaks
// there, as Chromium prints it; a word holding an apostrophe
// is one word, which the patterns of a language that writes none leave
// whole. Otherwise an apostrophe ends a word, the minimums are the
// larger of the style's hyphenate-limit-chars and the language's, and
// the Office limits apply ([css.Office.HyphenateNoCaps],
// [css.Office.HyphenateNoLastWord], [css.Office.HyphenateLadder] of the
// block container root).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) leaves "Several",
//     "After", "Meanwhile", "Information" and "INFORMATION" whole in
//     en-US and en-GB and breaks "In-for-ma-ti-ons-tech-no-lo-gie",
//     "INFORMATIONSTECHNOLOGIE", "Ad-mi-nis-tra-tion" and "Di-versi" in
//     de, fr and it; it leaves "organization's", "informa1tion",
//     "naïveté", "aaa_information_x", "aaa.information" and
//     "example.com/information/technology" whole in en-US and breaks
//     "(in-for-ma-tion)", "in-for-ma-tion," and "l'ad-mi-nis-tra-tion"; on a
//     page of text a language, it leaves the last word of each paragraph
//     whole ("networks.", "modernisés.") where a hyphen would fit.
//   - probe, html: Chromium 156 (Gotenberg 9.10.3), in a column 120 px
//     wide, moves the last word wider than the column to a line of its
//     own and breaks it there ("a" then "internationaliza-tion", "a" then
//     "Donaudampf-schifffahrtsgesell-schaftskapitän"), a one-word
//     paragraph alike; leaves "organization" whole on the next line where
//     it fits, under hyphenate-limit-last always and none too, which it
//     does not read; and breaks a word before a br as any other ("aaaa
//     organi-zation").
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 breaks
//     "organi-zation's"; leaves words in capitals whole under
//     loext:hyphenation-no-caps and the last word of a paragraph under
//     loext:hyphenation-no-last-word; ends no two lines in a row with a
//     hyphen under fo:hyphenation-ladder-count 1; keeps four characters
//     before and after a break under fo:hyphenation-remain-char-count
//     and fo:hyphenation-push-char-count 4 ("esti-mated", "avail-ability").
//   - libreoffice/odt: layout/tdf123898.odt breaks
//     "Postleitzahl_BerichtendeStelle_mit_einem_X_am_Ende_" at "ei-nem"
//     and "En-de", the last words of the run whose hyphen fits, "Ende"
//     counting as long as the run under a word length of 5;
//     layout/Hyphenated-link.fodt breaks a link's address at
//     "hyphen-ate", between two slashes.
func (e *engine) autoHyphen(p *ifcPara, w []float64, start, last, i int, x, avail float64, root *box) (int, bool) {
	browser := e.opts.BrowserRules
	k := i
	if k >= p.p.Len() || !p.wordRune(k, browser) {
		k = i - 1
	}
	for k >= 0 && k >= start && k >= last {
		if !p.wordRune(k, browser) {
			if browser {
				return 0, false
			}
			k--
			continue
		}
		pos, ws, ok := e.wordHyphen(p, w, start, last, i, k, x, avail, root)
		if ok || browser {
			return pos, ok
		}
		k = ws - 1
	}
	return 0, false
}

// wordHyphen returns the last hyphenation point of the word holding
// character k of p that fits the line ([engine.autoHyphen]), and where
// the word starts. Under Writer's rules (css.Office.WriterLines) a letter
// outside the patterns' alphabet counts as one no pattern holds, as
// Writer's hyphenator reads it; a browser leaves such a word whole, as
// Chromium does.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, Writer breaks
//     "respon-sabilità", "mercole-dì" (Italian) and "vergüen-za",
//     "nicara-güense" (Spanish): the 13 words holding such a letter
//     that its narrow column breaks, each at a point the patterns give
//     around the letter.
func (e *engine) wordHyphen(p *ifcPara, w []float64, start, last, i, k int, x, avail float64, root *box) (pos, ws int, ok bool) {
	n := p.p.Len()
	browser := e.opts.BrowserRules
	// The scans stop one character past hyphenation.MaxWord: a longer word
	// stays whole, and reading it to its ends would cost each line the
	// length of the word. A word cut short returns where its scan stopped,
	// which autoHyphen steps back from as from a word start.
	ws = k
	for ws > 0 && k-ws <= hyphenation.MaxWord && p.wordRune(ws-1, browser) {
		ws--
	}
	e.hyphenSteps += k - ws
	if p.infos[p.p.RunOf(k)].kind != runText {
		return 0, ws, false
	}
	b := p.infos[p.p.RunOf(k)].box
	st := b.st
	if st.Hyphens != css.HyphensAuto {
		return 0, ws, false
	}
	we := k + 1
	for we < n && we-ws <= hyphenation.MaxWord && p.wordRune(we, browser) {
		we++
	}
	e.hyphenSteps += we - k
	if we-ws > hyphenation.MaxWord || browser && p.joined(ws, we) {
		return 0, ws, false
	}
	lang := hyphenation.For(b.lang)
	if lang == nil {
		code := warn.ContentUnsupported
		if browser {
			code = warn.CSSUnsupported
		}
		e.warnOnce(code, warn.Approximated, "automatic hyphenation breaks words of a language without hyphenation patterns at their soft hyphens alone", -1)
		return 0, ws, false
	}
	if e.auto == nil {
		e.auto = &autoHyphens{points: make([]int, 0, hyphenation.MaxWord), charged: map[*hyphenation.Language]bool{}}
	}
	a := e.auto
	word := a.word[:we-ws]
	upper := true
	for j := ws; j < we; j++ {
		info := p.infos[p.p.RunOf(j)]
		if info.kind != runText || info.box.st.Hyphens != css.HyphensAuto || info.box.lang != b.lang {
			return 0, ws, false
		}
		word[j-ws] = p.p.Rune(j)
		upper = upper && !unicode.IsLower(word[j-ws])
	}
	lim := st.HyphenateLimitChars
	var left, right int
	switch {
	case browser:
		if unicode.IsUpper(word[0]) && strings.HasPrefix(lang.Name(), "en") || p.lastWord(we) && !p.forced && ws > start {
			return 0, ws, false
		}
		left, right = browserHyphenBefore, browserHyphenAfter
	default:
		if st.HyphenateNoCaps && upper || st.HyphenateNoLastWord && p.lastWord(we) {
			return 0, ws, false
		}
		if root != nil && root.st.HyphenateLadder > 0 && p.hyphenRun(start) >= int(root.st.HyphenateLadder) {
			return 0, ws, false
		}
		left, right = lang.Minimums()
	}
	if lim.Word > 0 {
		length := p.wordLength(ws, we, browser, int(lim.Word))
		e.hyphenSteps += length
		if length < int(lim.Word) {
			return 0, ws, false
		}
	}
	if before := int(lim.Before); before > 0 {
		left = max(left, before)
		if browser {
			left = before
		}
	}
	if after := int(lim.After); after > 0 {
		right = max(right, after)
		if browser {
			right = after
		}
	}
	if !a.charged[lang] {
		a.charged[lang] = true
		e.charge(lang.Size(), "hyphenation patterns")
	}
	a.points = lang.Hyphenate(a.points[:0], word, left, right, !browser && root != nil && root.st.WriterLines, &a.scratch)
	for q := len(a.points) - 1; q >= 0; q-- {
		at := ws + a.points[q]
		if at <= start || at <= last || at > i || !p.p.GraphemeStart(at) || !p.p.ClusterStart(at) {
			continue
		}
		xp := x
		for j := at; j < i; j++ {
			xp -= w[j]
		}
		hw := 0.0
		if m := e.hyphen(p.infos[p.p.RunOf(at-1)].box); m != nil {
			hw = m.width
		}
		if xp+hw <= avail+eps {
			if p.autoAt == nil {
				p.autoAt = map[int]int{}
			}
			p.autoAt[at] = p.hyphenRun(start) + 1
			return at, ws, true
		}
	}
	return 0, ws, false
}

// wordRune reports whether character i of p belongs to a word automatic
// hyphenation reads: a letter, a mark, a digit or a soft hyphen, which
// leave the word whole unless the patterns spell it with them, and under
// browser rules an apostrophe between two letters.
func (p *ifcPara) wordRune(i int, browser bool) bool {
	r := p.p.Rune(i)
	if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == softHyphen {
		return true
	}
	return browser && (r == '\'' || r == '’') && i > 0 && i+1 < p.p.Len() && unicode.IsLetter(p.p.Rune(i-1)) && unicode.IsLetter(p.p.Rune(i+1))
}

// wordLength returns the characters of the word [ws, we) that a minimum
// word length counts, read up to most: under browser rules the word
// itself; otherwise the word with the letters, digits and connectors such
// as "_" joined to it, one word by UAX #29 (WB13a, WB13b), as Writer
// counts it. Reading past most would tell a minimum of most nothing and
// cost each line the length of the joined text.
func (p *ifcPara) wordLength(ws, we int, browser bool, most int) int {
	if browser {
		return we - ws
	}
	joins := func(i int) bool {
		return p.wordRune(i, false) || unicode.Is(unicode.Pc, p.p.Rune(i))
	}
	n := we - ws
	for ws > 0 && n < most && joins(ws-1) {
		ws--
		n++
	}
	for we < p.p.Len() && n < most && joins(we) {
		we++
		n++
	}
	return n
}

// joined reports whether the word [ws, we) shares the text between two
// soft wrap opportunities with another word, joined by a character such
// as "_", "." or "/": Chromium hyphenates that text whole or not at all,
// and the patterns spell none of those characters. Punctuation before or
// after the word alone, as in "(word)," leaves it free. A run longer than
// hyphenation.MaxWord around the word counts as joined.
func (p *ifcPara) joined(ws, we int) bool {
	for j, k := ws-1, 0; j >= 0 && !p.allowed(j+1) && !unicode.IsSpace(p.p.Rune(j)); j, k = j-1, k+1 {
		if k >= hyphenation.MaxWord || p.wordRune(j, true) {
			return true
		}
	}
	for j, k := we, 0; j < p.p.Len() && !p.allowed(j) && !unicode.IsSpace(p.p.Rune(j)); j, k = j+1, k+1 {
		if k >= hyphenation.MaxWord || p.wordRune(j, true) {
			return true
		}
	}
	return false
}

// lastWord reports whether no letter or digit follows character end of p:
// the word before end is the paragraph's last.
func (p *ifcPara) lastWord(end int) bool {
	for j := end; j < p.p.Len(); j++ {
		if r := p.p.Rune(j); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// hyphen returns the mark a line ending at the soft hyphen of box b ends
// with, nil for none: an empty hyphenate-character, or one no face draws.
func (e *engine) hyphen(b *box) *hyphenMark {
	k := spaceKey{b.st, b.lang}
	if m, ok := e.hyphens[k]; ok {
		return m
	}
	s := b.st.HyphenateCharacter.Text
	ts := e.textStyle(b.st, b.lang)
	if !b.st.HyphenateCharacter.Given {
		s = "-"
		if fc := e.fonts.Match(ts); fc != nil && e.fonts.Covers(fc.Family(), false, hyphenAuto) {
			s = string(hyphenAuto)
		}
	}
	var m *hyphenMark
	if s != "" && e.fontSize(b.st) > 0 {
		dir := text.LeftToRight
		if b.st.Direction == css.RTL {
			dir = text.RightToLeft
		}
		mp, _, err := e.fonts.Shape(e.ctx, []text.ParagraphRun{{Text: s, Style: ts}}, text.ParagraphOptions{Direction: dir})
		if err != nil {
			e.shapeFailed(err, "hyphen", -1)
		} else if mp.Len() > 0 {
			ml := mp.Line(0, mp.Len(), false)
			m = &hyphenMark{width: ml.Width, spans: ml.Spans}
		}
	}
	e.hyphens[k] = m
	return m
}

// hyphenWidth returns the advance of the mark a line broken before
// character i of p ends with, 0 when the break does not hyphenate.
func (e *engine) hyphenWidth(p *ifcPara, i int) float64 {
	if !p.hyphenates(i) {
		return 0
	}
	if m := e.hyphen(p.infos[p.p.RunOf(i-1)].box); m != nil {
		return m.width
	}
	return 0
}
