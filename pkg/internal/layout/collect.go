package layout

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/formula"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// runKind says what one run of an inline paragraph stands for.
type runKind uint8

const (
	runText runKind = iota
	// runAtomic is an inline block or inline replaced box.
	runAtomic
	// runTab is a preserved tab, whose width depends on where it lands.
	runTab
	// runEmpty is an inline box with no content, kept for its edges.
	runEmpty
)

// runInfo is where one run of an inline paragraph comes from.
type runInfo struct {
	kind runKind
	// box is the text box, atomic box or empty inline box of the run.
	box *box
	ws  css.WhiteSpace
}

// posBox is an inline box opening or closing at a character position, or
// a float anchored there.
type posBox struct {
	pos int
	box *box
}

// ifcPara is one paragraph of an inline formatting context: the inline
// content between two forced breaks, shaped as one bidirectional
// paragraph.
type ifcPara struct {
	p *text.Paragraph
	// held is what the engine charged for p, its characters and its shaped
	// items, which [engine.releaseParas] gives back.
	held  int64
	runs  []text.ParagraphRun
	infos []runInfo
	n     int
	// opens lists the inline boxes opening before a character in tree
	// order, closes the ones closing after one, innermost first, and
	// floats the floats anchored before one.
	opens, closes, floats []posBox
	// abs lists the absolutely positioned boxes anchored before a
	// character, for their static position.
	abs []posBox
	// leaders lists the leaders of the paragraph at their characters.
	leaders []posBox
	// tabs records the stop each tab of an Office paragraph went to, by
	// character, for its leader.
	tabs map[int]tabChoice
	// forced reports a paragraph ended by a forced break, which makes a
	// line even when empty.
	forced bool
	// sizeless reports a paragraph holding text of font size 0, which
	// draws nothing yet makes the paragraph's line, strut and all: a line
	// box holding text is not empty (CSS 2.1, 9.4.2 and 10.8).
	sizeless bool
	// clear is the clear value of the line break that ends the paragraph:
	// the next line moves below the floats it names.
	clear css.Clear
	// brk is the line break that ends the paragraph, nil for none.
	brk *box
	// openAt and closeAt index opens and closes by position, openPos and
	// closePos by box.
	openAt, closeAt   map[int][]*box
	openPos, closePos map[*box]int
	// browser reports a paragraph laid out under [Options.BrowserRules].
	browser bool
	// trails lists the inline boxes that open before a text of white
	// space alone that collapses away and an absolutely positioned box
	// after it, nil for none: at a soft wrap after a collapsible space
	// such a box opens on the line the wrap ends ([ifcPara.trailsAt]).
	trails map[*box]bool
	// cloned reports an inline box that clones its decorations at line
	// breaks ([inlineClones]).
	cloned bool
	// cont lists the inline boxes that clone their decorations and that a
	// forced break before the paragraph split, outermost first: open at
	// its start. tail lists those the forced break that ends it splits,
	// open at its end.
	cont, tail []*box
	// wrapAt holds the positions after a kept space where a space of a
	// white-space that wraps collapsed away, nil for none
	// ([ifcPara.allowed]).
	wrapAt map[int]bool
	// autoAt holds the positions where a line broke by automatic
	// hyphenation, each with the lines in a row ending with a hyphen up
	// to it; nil for none ([engine.autoHyphen]).
	autoAt map[int]int
}

// trailsAt reports whether inline box b, opening at pos, opens on the line
// that a soft wrap at pos ends rather than on the next. Under
// BrowserRules, Blink keeps the start of an inline box on the line a wrap
// after a collapsible space ends when white space that collapses away and
// then an absolutely positioned box follow it there and its start takes
// no room; one followed by content, or by the absolute box alone, or one
// with a start margin, border or padding, opens on the next line. CSS
// Text 3, 5 leaves to the user agent the line an inline box boundary at
// a wrap goes to.
//
// # Corpus evidence
//
//   - wpt: css-position/position-absolute-in-inline-004, Chromium 156
//     takes the containing block of a relative span that opens after
//     "BBBB " with a collapsed space and an absolute box from the end of
//     the first line.
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 starts such a
//     span on the first line when a space or a newline separates its
//     start from an absolute box, also inside a nested inline, and on the
//     second when its first content is the absolute box, text, or a
//     collapsed space then an inline box, or when it has a start border.
func (p *ifcPara) trailsAt(b *box, pos int) bool {
	return p.trails[b] && pos > 0 && pos < p.n && p.collapsibleSpace(pos-1)
}

// index builds the position indexes of p.
func (p *ifcPara) index() {
	p.openAt, p.closeAt = map[int][]*box{}, map[int][]*box{}
	p.openPos, p.closePos = map[*box]int{}, map[*box]int{}
	p.cloned = len(p.cont) > 0 || len(p.tail) > 0
	for _, o := range p.opens {
		p.openAt[o.pos] = append(p.openAt[o.pos], o.box)
		p.openPos[o.box] = o.pos
		p.cloned = p.cloned || inlineClones(o.box)
	}
	for _, c := range p.closes {
		p.closeAt[c.pos] = append(p.closeAt[c.pos], c.box)
		p.closePos[c.box] = c.pos
	}
}

// ifcData is the inline content of a block container, collected and shaped
// once.
type ifcData struct {
	paras []*ifcPara
	// boxes lists the boxes of the context in tree order, order their
	// indices in it.
	boxes []*box
	order map[*box]int
	// released reports paragraphs whose shaped text [engine.releaseShaped]
	// gave back: a layout that comes back to them shapes them again.
	released bool
}

// collector walks an inline formatting context in tree order, applying the
// white space processing of CSS Text 3, 4.1.1 across inline box boundaries
// and text-transform (CSS Text 3, 2.1).
type collector struct {
	e    *engine
	root *box
	d    *ifcData
	cur  *ifcPara
	// space reports that the last character kept is a collapsible space,
	// or that the paragraph has kept none: a collapsible space there is
	// removed.
	space bool
	// prev is the last character kept, for capitalize.
	prev rune
	// bidi lists the inline boxes open whose unicode-bidi opens explicit
	// formatting characters, outermost first.
	bidi []*bidiScope
	// firstOnly stops the walk at the first forced break, done once it
	// is met: the first line's paragraph is all a first line needs.
	firstOnly, done bool
	// open lists the inline boxes being walked, outermost first.
	open []*box
	// collapsed is where a text of white space alone last collapsed
	// away, with the count of the paragraph's opens before it, for
	// [ifcPara.trails].
	collapsed struct {
		para     *ifcPara
		n, opens int
	}
}

// ifcOf returns the inline content of b, collected and shaped on first
// use.
func (e *engine) ifcOf(b *box) *ifcData {
	if b.ifc != nil {
		if b.ifc.released {
			e.reshape(b, b.ifc)
		}
		return b.ifc
	}
	c := &collector{e: e, root: b, d: &ifcData{}, space: true}
	c.cur = &ifcPara{browser: e.opts.BrowserRules}
	for _, k := range b.kids {
		c.walk(k)
	}
	// The collapsible space that ends the block is removed at the end of
	// its last line (CSS Text 3, 4.1.2): it is left out before shaping,
	// so it neither kerns with the character before it nor counts in an
	// intrinsic size.
	c.trimSpace()
	c.d.paras = append(c.d.paras, c.cur)
	b.ifc = c.d
	c.d.order = make(map[*box]int, len(c.d.boxes))
	for i, k := range c.d.boxes {
		c.d.order[k] = i
	}
	for _, p := range c.d.paras {
		if e.err != nil {
			break
		}
		p.index()
		p.transformSpaces()
		e.shapePara(b, p)
	}
	if st := e.firstLineStyle(b); st != nil && e.err == nil {
		if e.firstLines == nil {
			e.firstLines = map[*box]*firstLine{}
		}
		e.firstLines[b] = e.buildFirstLine(b, st)
	}
	return b.ifc
}

// walk collects the box k and its descendants.
func (c *collector) walk(k *box) {
	if c.e.err != nil || c.done {
		return
	}
	c.d.boxes = append(c.d.boxes, k)
	switch {
	case k.float != css.FloatNone:
		c.cur.floats = append(c.cur.floats, posBox{pos: c.cur.n, box: k})
	case k.abs:
		if cl := c.collapsed; cl.para == c.cur && cl.n == c.cur.n {
			for i := cl.opens - 1; i >= 0 && c.cur.opens[i].pos == cl.n; i-- {
				if hasStartEdge(c.cur.opens[i].box) {
					break
				}
				if c.cur.trails == nil {
					c.cur.trails = map[*box]bool{}
				}
				c.cur.trails[c.cur.opens[i].box] = true
			}
		}
		c.cur.abs = append(c.cur.abs, posBox{pos: c.cur.n, box: k})
	case k.kind == kindText:
		n, para := c.cur.n, c.cur
		c.text(k)
		if c.cur == para && c.cur.n == n && n > 0 && c.e.opts.BrowserRules && collapses(k.st.WhiteSpace) && k.text != "" && strings.Trim(k.text, " \t\n\r\f") == "" {
			c.collapsed.para, c.collapsed.n, c.collapsed.opens = para, n, len(para.opens)
		}
	case k.kind == kindBreak:
		c.cur.clear, c.cur.brk = k.st.Clear, k
		c.breakPara()
		// A forced line break ends the word before it: capitalize starts
		// the word after it afresh (CSS Text 3, 2.1.1; UAX #29 breaks a
		// word at a line feed).
		c.prev = 0
	case k.kind == kindInline:
		start := c.cur.n
		startPara := c.cur
		c.cur.opens = append(c.cur.opens, posBox{pos: c.cur.n, box: k})
		c.openBidi(k)
		c.open = append(c.open, k)
		for _, kid := range k.kids {
			c.walk(kid)
		}
		c.open = c.open[:len(c.open)-1]
		if c.done {
			return
		}
		if c.cur == startPara && c.cur.n == start && hasInlineEdges(k) {
			// An empty inline box with no margin, border or padding makes
			// no line (CSS 2.1, 9.4.2).
			c.object(runEmpty, k)
		}
		c.closeBidi(k)
		c.cur.closes = append(c.cur.closes, posBox{pos: c.cur.n, box: k})
	default:
		if isLeader(k) {
			c.cur.leaders = append(c.cur.leaders, posBox{pos: c.cur.n, box: k})
		}
		c.object(runAtomic, k)
		c.space = false
		c.prev = 0
	}
	if k.marker && c.e.opts.BrowserRules {
		// The content's collapsible spaces after an inside marker are
		// removed, as at the start of a line: CSS Text 3, 4.1.1 keeps a
		// space after the marker's preserved one, and Chromium removes it.
		c.space = true
	}
}

// hasStartEdge reports whether the inline box b takes room at its start:
// a margin, border or padding on its start edge.
func hasStartEdge(b *box) bool {
	s := css.Left
	if b.st.Direction == css.RTL {
		s = css.Right
	}
	return edgeTakesRoom(b.st, s)
}

// edgeTakesRoom reports whether side s of style st has a margin, border
// or padding.
func edgeTakesRoom(st *css.Style, s css.Side) bool {
	if st.Margin[s].Kind != css.Auto && st.Margin[s].Value != 0 || st.Padding[s].Value != 0 {
		return true
	}
	bs := st.Border[s].Style
	return bs != css.BorderNone && bs != css.BorderHidden && st.Border[s].Width > 0
}

// hasInlineEdges reports whether the inline box b takes room at its
// start or end: a margin, border or padding on an edge it draws. A piece
// of an inline box split around a block draws its start edge only when
// it starts the box and its end edge only when it ends it (CSS 2.1,
// 9.2.1.1).
func hasInlineEdges(b *box) bool {
	st := b.st
	start, end := css.Left, css.Right
	if st.Direction == css.RTL {
		start, end = end, start
	}
	for _, s := range []css.Side{start, end} {
		if s == start && !b.first || s == end && !b.last {
			continue
		}
		if edgeTakesRoom(st, s) {
			return true
		}
	}
	return false
}

// object adds an object run for box b.
func (c *collector) object(kind runKind, b *box) {
	o := &text.Object{Tab: kind == runTab}
	switch {
	case b.ruby != nil:
		o.BreakAs = b.ruby.breakAs
	case c.stickyImage(b):
		o.BreakAs = noBreakSpace
	}
	c.addRun(text.ParagraphRun{Object: o}, runInfo{kind: kind, box: b, ws: b.st.WhiteSpace})
	c.cur.n++
}

// noBreakSpace is U+00A0 NO-BREAK SPACE, which UAX #14 classes GL: no
// break after it, and none before it but after a space, a hyphen or a
// break-after character (LB12, LB12a).
const noBreakSpace = '\u00a0'

// stickyImage reports the replaced box b of an img element in the inline
// formatting context of a table cell of width auto in a document in quirks
// mode, which has no soft wrap opportunity before or after it (Quirks Mode
// Standard, 3.8). Chromium breaks there as before and after a no-break
// space, which still breaks after a space or a hyphen before the image,
// and the image's line breaks so too, not only its minimum content width.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 sizes the auto
//     cell of a 1px table in quirks mode 100px wide for two 50px img
//     elements, for two input elements of type image, for two object
//     elements showing a picture and for aaa, an img and bbb, and 50px for
//     two img elements a space parts, for aa- before an img, for two
//     inline-blocks and two svg elements, for an img in a div in the cell
//     and for a cell of a width; in limited-quirks and no-quirks mode
//     50px for each.
func (c *collector) stickyImage(b *box) bool {
	return b.kind == kindReplaced && b.node != nil && b.node.Quirks&StickyImage != 0 &&
		c.root.tpart == partCell && c.root.st.Width.Kind == css.Auto
}

// breakPara ends the current paragraph at a forced break.
func (c *collector) breakPara() {
	c.cur.forced = true
	var split []*box
	for _, b := range c.open {
		if inlineClones(b) {
			split = append(split, b)
		}
	}
	c.cur.tail = split
	c.d.paras = append(c.d.paras, c.cur)
	c.done = c.firstOnly
	c.cur = &ifcPara{browser: c.e.opts.BrowserRules, cont: split}
	c.reopenBidi()
	c.space = true
}

// collapses reports a white-space value whose spaces collapse.
func collapses(ws css.WhiteSpace) bool {
	return ws == css.WhiteSpaceNormal || ws == css.Nowrap || ws == css.PreLine || ws == css.PreLineNowrap
}

// wraps reports a white-space value that allows soft wrapping.
func wraps(ws css.WhiteSpace) bool {
	return ws == css.WhiteSpaceNormal || ws == css.PreWrap || ws == css.PreLine || ws == css.BreakSpaces
}

// keepsSpaces reports a white-space value whose spaces never hang at a line
// end: pre does not wrap, and break-spaces wraps them like any character
// (CSS Text 3, 4.1.3).
func keepsSpaces(ws css.WhiteSpace) bool {
	return ws == css.Pre || ws == css.BreakSpaces || ws == css.BreakSpacesNowrap
}

// text collects a text box: its characters after white space processing
// and text-transform.
func (c *collector) text(k *box) {
	if c.e.fontSize(k.st) <= 0 {
		c.cur.sizeless = c.cur.sizeless || strings.ContainsFunc(k.text, func(r rune) bool {
			// Document white space (CSS Text 3, 4.1) collapses away.
			return !collapses(k.st.WhiteSpace) || r != ' ' && r != '\t' && r != '\n' && r != '\r' && r != '\f'
		})
		return
	}
	ws := k.st.WhiteSpace
	s := transform(k.text, k.st.TextTransform, k.lang, &c.prev)
	style := c.e.textStyle(k.st, k.lang)
	var buf strings.Builder
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		str := buf.String()
		if k.st.FontVariant == css.VariantNormal {
			c.addRun(text.ParagraphRun{Text: str, Style: style}, runInfo{kind: runText, box: k, ws: ws})
			c.cur.n += utf8.RuneCountInString(str)
			buf.Reset()
			return
		}
		r, _ := utf8.DecodeRuneInString(str)
		plan := c.e.planCaps(k.st, style, r)
		for _, pc := range smallCaps(str, plan) {
			st := style
			if pc.small {
				st.Size = smallCapsSize(k.st, st.Size)
			}
			if pc.features != nil {
				fs := text.FontSettings{}
				if st.Settings != nil {
					fs = *st.Settings
				}
				fs.Features = append(slices.Clone(pc.features), fs.Features...)
				st.Settings = &fs
			}
			run := text.ParagraphRun{Text: pc.text, Style: st}
			if c.e.opts.BrowserRules {
				run.Extract = pc.source
			}
			c.addRun(run, runInfo{kind: runText, box: k, ws: ws})
			c.cur.n += utf8.RuneCountInString(pc.text)
		}
		buf.Reset()
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if collapses(ws) {
			switch {
			case r == '\n' && (ws == css.PreLine || ws == css.PreLineNowrap):
				flush()
				c.trimSpace()
				c.breakPara()
				if c.done {
					return
				}
			case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f':
				if !c.space {
					buf.WriteRune(' ')
					c.space = true
				} else if wraps(ws) && c.cur.n+buf.Len() > 0 {
					// The space collapses into the one before it, which
					// may not wrap: the wrap it allows stays (CSS Text 3,
					// 4.1.1, line breaking opportunities are determined
					// before white space collapses).
					if c.cur.wrapAt == nil {
						c.cur.wrapAt = map[int]bool{}
					}
					c.cur.wrapAt[c.cur.n+utf8.RuneCountInString(buf.String())] = true
				}
			case unicode.IsControl(r):
				buf.WriteRune(visibleControl(r))
				c.space = false
			default:
				buf.WriteRune(r)
				c.space = false
			}
			continue
		}
		switch {
		case r == '\r' || r == '\n':
			if r == '\r' && i+1 < len(rs) && rs[i+1] == '\n' {
				i++
			}
			flush()
			// A collapsible space after the break starts a line and is
			// removed (CSS Text 3, 4.1.2).
			c.breakPara()
			if c.done {
				return
			}
		case r == '\t':
			flush()
			c.object(runTab, k)
			c.space = false
		case r == '\f':
		case unicode.IsControl(r):
			buf.WriteRune(visibleControl(r))
			c.space = false
		default:
			buf.WriteRune(r)
			c.space = false
		}
	}
	flush()
}

// smallCapsScale is the size synthesised small capitals are drawn at, a
// fraction of the font size: Chromium's kSmallCapsFontSizeMultiplier, the
// 0.7 em browsers use for a face without small capitals.
const smallCapsScale = 0.7

// wordSmallCapsScale is the size Word draws the lowercase letters of a
// small capitals run at, a fraction of the font size, rounded to the
// nearest half point (css.Office.WordSmallCaps).
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf136588.docx: Word draws the small
//     capitals of a 20-point Arial run at 16 points.
//   - litho/docx run-effects: Word draws those of an 11-point Calibri run
//     at 9 points, 0.8 of 11 rounded to the half point.
//   - probe, docx: Word draws those of Arial runs of 9, 13, 15, 17 and 23
//     points at 7, 10.5, 12, 13.5 and 18.5 points: to the half point, not
//     the whole point.
const wordSmallCapsScale = 0.8

// smallCapsSize returns the size the synthesised small capitals of a
// box styled st, at size points, are drawn at.
func smallCapsSize(st *css.Style, size float64) float64 {
	if st.WordSmallCaps {
		return math.Round(float64(size*wordSmallCapsScale)*2) / 2
	}
	return size * smallCapsScale
}

// visibleControl returns the visible glyph a control character other than
// tab, line feed, carriage return and form feed draws as (CSS Text 3, 4.1:
// it must be rendered as a visible glyph): its Control Pictures symbol for
// the C0 controls and DEL, the replacement character for the C1 controls.
func visibleControl(r rune) rune {
	switch {
	case r < 0x20:
		return 0x2400 + r
	case r == 0x7f:
		return 0x2421
	}
	return unicode.ReplacementChar
}

// transformSpaces applies word-space-transform to the text runs of p (CSS
// Text 4, 4.3): under space, ideographic spaces and the zero width spaces
// between two characters become spaces; under ideographic-space, spaces
// and those zero width spaces become ideographic spaces. A zero width
// space at either end of the paragraph or beside an atomic inline marks no
// word boundary and stays. Each replacement keeps the character count.
func (p *ifcPara) transformSpaces() {
	found := false
	for i, r := range p.runs {
		if r.Object == nil && p.infos[i].box.st.WordSpaceTransform != css.WordSpaceNone {
			found = true
		}
	}
	if !found {
		return
	}
	// flat holds every character of p, 0 for an object, with its run.
	type char struct {
		r   rune
		run int
	}
	var flat []char
	for i, r := range p.runs {
		if r.Object != nil {
			flat = append(flat, char{0, i})
			continue
		}
		for _, c := range r.Text {
			flat = append(flat, char{c, i})
		}
	}
	boundary := func(k int) bool {
		return k > 0 && k < len(flat)-1 && flat[k-1].r != 0 && flat[k+1].r != 0 && flat[k-1].r != '\u200b' && flat[k+1].r != '\u200b'
	}
	out := make([][]rune, len(p.runs))
	for k, c := range flat {
		if p.runs[c.run].Object != nil {
			continue
		}
		r := c.r
		switch p.infos[c.run].box.st.WordSpaceTransform {
		case css.WordSpaceSpace:
			if r == '\u3000' || r == '\u200b' && boundary(k) {
				r = ' '
			}
		case css.WordSpaceIdeographic:
			if r == ' ' || r == '\u200b' && boundary(k) {
				r = '\u3000'
			}
		case css.WordSpaceNone:
		}
		out[c.run] = append(out[c.run], r)
	}
	for i := range p.runs {
		if p.runs[i].Object == nil {
			p.runs[i].Text = string(out[i])
		}
	}
}

// trimSpace removes the collapsible space that ends the current paragraph,
// before a preserved segment break (CSS Text 3, 4.1.1).
func (c *collector) trimSpace() {
	p := c.cur
	if len(p.runs) == 0 {
		return
	}
	last := len(p.runs) - 1
	r := &p.runs[last]
	if r.Object != nil || !collapses(p.infos[last].ws) || !strings.HasSuffix(r.Text, " ") {
		return
	}
	r.Text = strings.TrimSuffix(r.Text, " ")
	p.n--
	for _, list := range []*[]posBox{&p.opens, &p.closes, &p.floats, &p.abs} {
		for i := range *list {
			(*list)[i].pos = min((*list)[i].pos, p.n)
		}
	}
}

// transform applies text-transform t in language lang to s; prev is the
// character before s, for capitalize, and is updated.
func transform(s string, t css.TextTransform, lang string, prev *rune) string {
	// The language only changes how a case mapping maps: the tag is read
	// for those alone, a parse costing allocations every run would pay.
	tag := func() language.Tag {
		if lang != "" {
			if tg, err := language.Parse(lang); err == nil {
				return tg
			}
		}
		return language.Und
	}
	switch t {
	case css.Uppercase:
		s = cases.Upper(tag()).String(s)
	case css.Lowercase:
		s = cases.Lower(tag()).String(s)
	case css.TransformNone:
	case css.MathAuto:
		// A text of one character found in the italic mappings is drawn as
		// its mathematical italic form (MathML Core, 4.2).
		if r, size := utf8.DecodeRuneInString(s); size == len(s) && size > 0 {
			if it, ok := formula.ItalicForm(r); ok {
				s = string(it)
			}
		}
	case css.Capitalize:
		// The first typographic letter unit of each word is titlecased;
		// letters, digits and apostrophes continue a word (CSS Text 3,
		// 2.1.1).
		var b strings.Builder
		for _, r := range s {
			p := *prev
			inWord := unicode.IsLetter(p) || unicode.IsDigit(p) || p == '\'' || p == '’' || unicode.Is(unicode.Mn, p)
			if unicode.IsLetter(r) && !inWord {
				b.WriteRune(unicode.ToTitle(r))
			} else {
				b.WriteRune(r)
			}
			*prev = r
		}
		return b.String()
	}
	if r, size := utf8.DecodeLastRuneInString(s); size > 0 {
		*prev = r
	}
	return s
}

// shapePara shapes paragraph p of the inline formatting context of b.
func (e *engine) shapePara(b *box, p *ifcPara) {
	if len(p.runs) == 0 {
		return
	}
	opts := text.ParagraphOptions{Direction: text.LeftToRight}
	if b.st.Direction == css.RTL {
		opts.Direction = text.RightToLeft
	}
	if b.st.UnicodeBidi == css.Plaintext {
		opts.Direction = text.DirectionAuto
	}
	before := e.held
	e.charge(int64(p.n)*paraRuneCost, "shaped paragraphs")
	para, rep, err := e.shape(p.runs, opts)
	if err != nil {
		e.fail(fmt.Errorf("shaping text: %w", err))
		return
	}
	p.p, p.held = para, e.held-before
	var fresh []rune
	for _, r := range rep.MissingGlyphs {
		if !e.missing[r] {
			e.missing[r] = true
			fresh = append(fresh, r)
		}
	}
	if len(fresh) > 0 {
		e.warnings = append(e.warnings, pendingWarning{code: warn.MissingGlyph, effect: warn.Omitted, msg: fmt.Sprintf("no font covers %q: drawn as the font's missing-glyph box", string(fresh)), y: -1, once: true})
	}
	if len(rep.MissingEmoji) > 0 {
		e.warnOnce(warn.MissingGlyph, warn.Omitted, "no font covers some emoji: drawn blank", -1)
	}
	e.warnDefaultInstances(rep)
}

// warnDefaultInstances reports the variable faces a shaping report says
// were drawn at their default instance.
func (e *engine) warnDefaultInstances(rep text.Report) {
	for _, d := range rep.DefaultInstances {
		code := warn.ContentUnsupported
		if d.Limit {
			code = warn.LimitReached
		}
		e.warnOnce(code, warn.Approximated, fmt.Sprintf("the variable font of %q draws at its default instance: %s", d.Family, d.Reason), -1)
	}
}
