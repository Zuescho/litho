package layout

import (
	"math"
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// rubyCol is one column of a ruby container (CSS Ruby 1, 2.3): a base and
// the annotation paired with it, laid out as one atomic inline of its
// ruby's inline box. The base and the annotation are blocks of one line
// each, as wide as the wider of the two.
type rubyCol struct {
	// container is the inline box of the ruby the column belongs to.
	container *box
	// base is the anonymous block of the base's content, ann the
	// annotation's block, nil for a base without one.
	base, ann *box
	// breakAs is the first character of the base, which the column breaks
	// as in its line (text.Object BreakAs), 0 for a base without one.
	breakAs rune
	// inStart and inEnd are the room the base leaves at the column's
	// left and right edges once aligned, which bounds the overhang.
	inStart, inEnd float64
	// over and under report annotations over or under the base, its own
	// or those of a ruby nested in it, overTop the top of the em boxes
	// of those over it and underBottom the bottom of those under it,
	// below the column's top.
	over, under          bool
	overTop, underBottom float64
	// baseAbove and baseBelow are the base's line extent above and below
	// its baseline, which the line holding the column grows to hold
	// before the annotations over and under it (rubyRoom).
	baseAbove, baseBelow float64
	// textAbove and textBelow are the extent of the base's content, the em
	// boxes of its text, above and below its baseline: the room above and
	// under them is room an annotation of the line before or after may
	// take.
	textAbove, textBelow float64
	// raised reports a column of [css.Office.RubyRaised], whose box spans
	// the base's glyph runs and its raised annotation, and counts in its
	// line's height as a glyph run does.
	raised bool
}

// genRuby generates the boxes of a ruby container n of style st (CSS Ruby
// 1, 2): its inline box, holding one column for each base and the
// annotation that follows it. A run of children that are not annotations
// is a base (HTML Standard, 15.3.4); white space alone between an
// annotation and the next base, and at the container's start and end, is
// dropped (CSS Ruby 1, 2.5.1); an annotation with no base before it pairs
// with an empty base. node is the ruby's element, nil for the anonymous
// ruby a block ruby holds.
func (e *engine) genRuby(node *Node, st *css.Style, ctx genCtx) []*box {
	rb := e.newBox(node, st, kindInline, ctx)
	rb.inline = true
	cctx := ctx
	if node != nil {
		cctx = e.enter(node, rb, ctx)
	}
	rb.decos = cctx.decos
	var children []*Node
	if node != nil {
		children = node.Children
	}
	return []*box{e.rubyColumns(rb, children, cctx)}
}

// rubyColumns adds to the ruby inline box rb the columns of children, and
// returns rb.
func (e *engine) rubyColumns(rb *box, children []*Node, ctx genCtx) *box {
	var base []*Node
	content := false
	flush := func(ann *Node) {
		if !content && ann == nil {
			return
		}
		col := e.rubyColumn(rb, base, ann, ctx)
		col.parent = rb
		rb.kids = append(rb.kids, col)
		base, content = nil, false
	}
	for _, c := range children {
		if e.err != nil {
			break
		}
		switch {
		case isAnnotation(c):
			flush(c)
		case c.Kind == Text && strings.Trim(c.Text, " \t\n\r\f") == "" && !content:
			// Inter-segment and leading white space (CSS Ruby 1, 2.5.1).
		case c.Kind == Element && c.Style != nil && c.Style.Display == css.DisplayNone:
			// An rp, hidden, separates nothing.
			if content {
				base = append(base, c)
			}
		default:
			base = append(base, c)
			content = true
		}
	}
	flush(nil)
	return rb
}

// isAnnotation reports a child of a ruby container that is a ruby
// annotation box: an in-flow element of display ruby-text.
func isAnnotation(n *Node) bool {
	return n.Kind == Element && n.Style != nil && n.Style.Display == css.RubyText &&
		n.Style.Float == css.FloatNone && !isAbs(n.Style)
}

// rubyColumn returns the column of the ruby inline box rb that pairs the
// base nodes base with the annotation ann, nil for none.
func (e *engine) rubyColumn(rb *box, base []*Node, ann *Node, ctx genCtx) *box {
	cst := *e.anonOf(rb.st)
	cst.Display = css.InlineBlock
	cst.TextIndent = css.Dimension{}
	cst.TextIndentHanging, cst.TextIndentEachLine = false, false
	cst.WhiteSpace = nowrapOf(cst.WhiteSpace)
	colSt := e.shareStyle(&cst)
	ctx, tagged := e.rubyElem(base, ann, ctx)
	col := e.newBox(nil, colSt, kindBlock, ctx)
	col.inline, col.anon = true, true
	r := &rubyCol{container: rb, breakAs: firstRune(base)}
	col.ruby = r
	bst := cst
	bst.Display = css.Block
	bctx := ctx
	if tagged && !heldByRB(base) {
		bctx = e.structChild(ctx, "RB")
	}
	b := e.newBox(nil, e.shareStyle(&bst), kindBlock, bctx)
	b.anon, b.rubyLine = true, true
	e.genChildren(b, base, bctx)
	b.parent = col
	r.base = b
	col.kids = append(col.kids, b)
	if ann != nil {
		ast := *ann.Style
		ast.TextIndent = css.Dimension{}
		ast.TextIndentHanging, ast.TextIndentEachLine = false, false
		switch {
		case !besideBase(rb.st):
			ast.WhiteSpace = nowrapOf(ast.WhiteSpace)
		case ast.TextOrientation == css.OrientSideways:
			// A column of sideways text is its one line turned a quarter
			// turn clockwise about its top left corner.
			ast.WhiteSpace = nowrapOf(ast.WhiteSpace)
			ast.Transform = []css.TransformFunc{{Kind: css.TransformRotate, V: [6]float64{math.Pi / 2}}}
			ast.TransformOrigin = [2]css.Dimension{css.Pts(0), css.Pts(0)}
			ast.RubyAlign = css.RubyStart
		default:
			// An upright column holds a character a line, besideRuby
			// stacking the lines an em apart.
			ast.WhiteSpace, ast.LineBreak = css.PreWrap, css.LineBreakAnywhere
			ast.Width = css.Pts(ast.FontSize)
			ast.RubyAlign = css.RubyStart
		}
		a := e.newBox(ann, e.shareStyle(&ast), kindBlock, ctx)
		a.rubyLine, a.rubyAnn = true, true
		an := ann
		if !tagged && ann.Role == "RT" {
			// An annotation outside a Ruby element is a Span: ISO 32000-1,
			// 14.8.4.4.2 puts an RT inside a Ruby alone.
			own := *ann
			own.Role = "Span"
			an = &own
		}
		actx := e.enter(an, a, ctx)
		actx.decos = ownDecos(a, a.st)
		e.genChildren(a, ann.Children, actx)
		a.parent = col
		r.ann = a
		col.kids = append(col.kids, a)
	}
	return col
}

// nowrapOf returns the white-space value that keeps ws's handling of
// spaces and does not wrap: a ruby base and its annotation hold one line.
func nowrapOf(ws css.WhiteSpace) css.WhiteSpace {
	switch ws { //nolint:exhaustive // the other values do not wrap already
	case css.WhiteSpaceNormal:
		return css.Nowrap
	case css.PreWrap:
		return css.Pre
	case css.PreLine:
		return css.PreLineNowrap
	case css.BreakSpaces:
		return css.BreakSpacesNowrap
	}
	return ws
}

// firstRune returns the first character of the text of nodes that is not
// white space, 0 for none.
func firstRune(nodes []*Node) rune {
	for _, n := range nodes {
		if n.Kind == Element && n.Style != nil && n.Style.Display == css.DisplayNone {
			continue
		}
		if n.Kind == Text {
			for _, r := range n.Text {
				if !unicode.IsSpace(r) {
					return r
				}
			}
		}
		if r := firstRune(n.Children); r != 0 {
			return r
		}
	}
	return 0
}

// layoutRuby lays the ruby column a out (CSS Ruby 1, 3): its base and its
// annotation each on one line as wide as the wider of the two, the
// annotation's em box against the base's, over or under it as
// ruby-position says (4.1). The column's box spans the base's line and
// the annotation's em box, so that the line holding the column grows to
// hold the annotation where its half-leading does not, as Chromium lays
// a ruby out: its annotation's em box sits on the em box of the base's
// first available font, split as the font's typographic ascender and
// descender split it, and counts in the line's height for that em box
// alone. A ruby of [css.Office.WriterLines] sets the annotation's line box
// on the base's, as Writer does.
//
// # Corpus evidence
//
//   - litho/odt: ja-ruby prints, through gotenberg/gotenberg:9.10.3, the
//     6 point annotations' descent on the 12 point bases' ascent, 15.65
//     points above their baseline in Noto Sans CJK JP.
func (e *engine) layoutRuby(a *box, lcb cblock) {
	a.laidOut = true
	resolveEdges(a, lcb.w)
	r := a.ruby
	_, w := e.intrinsic(r.base)
	beside := besideBase(r.container.st) && r.ann != nil
	if r.ann != nil && !beside {
		_, aw := e.intrinsic(r.ann)
		w = max(w, aw)
	}
	a.w = w
	a.x, a.y = a.m[css.Left], a.m[css.Top]
	e.noPaginate++
	e.layoutOwnContext(a, cblock{w: w})
	natural := w
	if beside && r.container.st.WriterLines {
		// The base spreads over the room the annotation would take in a
		// line less the column's own width.
		m := e.columnFace(r.ann)
		if field := lineLength(r.ann) - (m.Ascent + m.Descent + max(m.LineGap, 0)); field > w+eps {
			w = field
			a.w = w
			e.layoutOwnContext(a, cblock{w: w})
		}
	}
	e.noPaginate--
	m := e.faceMetrics(a.st, a.lang)
	var bl float64
	top, bottom := r.base.y, r.base.y+r.base.h
	if y, ok := firstBaseline(r.base); ok && len(r.base.lines) > 0 {
		bl = y
		l := r.base.lines[0]
		top, bottom = min(top, l.y), max(bottom, l.y+l.h)
		if last := r.base.lines[len(r.base.lines)-1]; last != l {
			bottom = max(bottom, last.y+last.h)
		}
	} else {
		// An empty base takes its ruby's strut.
		lh := e.lineHeight(a.st, a.lang)
		up, _ := e.leading(lh - m.Ascent - m.Descent)
		bl = r.base.y + m.Ascent + up
		top, bottom = r.base.y, r.base.y+lh
	}
	r.baseAbove, r.baseBelow = bl-top, bottom-bl
	r.textAbove, r.textBelow = baseText(r.base, bl, m.Ascent, m.Descent)
	r.inStart, r.inEnd = lineInsets(r.base, w)
	emTop, emBottom := bl-m.EmAscent, bl+m.EmDescent
	// A ruby nested in the base sets its own annotations against its
	// base: this one sits beyond them (CSS Ruby 1, 2.4), and the line
	// holding this column makes room for them.
	inTop, inBottom := math.Inf(1), math.Inf(-1)
	for _, l := range r.base.lines {
		for _, it := range l.items {
			if in := it.atomic; in != nil && in.ruby != nil {
				if in.ruby.over {
					inTop = min(inTop, in.y+in.ruby.overTop)
				}
				if in.ruby.under {
					inBottom = max(inBottom, in.y+in.ruby.underBottom)
				}
			}
		}
	}
	overTop, underBottom := inTop, inBottom
	if beside && !r.container.st.WriterLines {
		e.wordBesideRuby(a, r, bl)
		return
	}
	if beside {
		e.besideRuby(a, r, natural, bl)
		return
	}
	if st := r.container.st; st.RubyRaised && r.ann != nil && len(r.ann.lines) > 0 {
		e.raiseRuby(a, r, bl, float64(st.RubyRaise))
		return
	}
	if ann := r.ann; ann != nil && len(ann.lines) > 0 {
		am := e.faceMetrics(ann.st, ann.lang)
		abl, _ := firstBaseline(ann)
		// The ruby's ruby-position places its annotations, whatever an
		// annotation sets, as Chromium reads it (CSS Ruby 1, 4.1 lets
		// it apply to the annotation).
		over, under := am.EmAscent, am.EmDescent
		if r.container.st.WriterLines {
			// Writer sets the annotation's line on the base's line: its
			// line box against the base's, ascent and descent.
			emTop, emBottom = top, bottom
			al := ann.lines[0]
			over, under = abl-al.y, al.y+al.h-abl
		}
		if r.container.st.RubyPosition == css.RubyUnder {
			want := max(emBottom, inBottom) + over
			ann.shift(0, want-abl)
			underBottom = want + under
		} else {
			want := min(emTop, inTop) - under
			ann.shift(0, want-abl)
			overTop = want - over
		}
	}
	r.over, r.under = !math.IsInf(overTop, 1), !math.IsInf(underBottom, -1)
	if r.over {
		top = min(top, overTop)
	}
	if r.under {
		bottom = max(bottom, underBottom)
	}
	r.overTop, r.underBottom = overTop-top, underBottom-top
	a.y = top
	a.h = max(bottom-top, 0)
	a.baseline, a.hasBaseline = bl-top, true
}

// raiseRuby places the annotation of the ruby column a, laid out and
// with its base's baseline at bl below its top, raise points above the
// base's baseline, as Word places a phonetic guide (ECMA-376 Part 1,
// 17.3.3 hpsRaise), and sizes the column to the base's glyph runs and the
// annotation's above that baseline: the line holding it counts it as a
// glyph run of that extent ([inlineState.naturalExtent]).
//
// # Corpus evidence
//
//   - litho/docx: intl-ruby, in Word's print (compatibility mode 15),
//     sets each guide's baseline hpsRaise/2 points above its base's: 10
//     points at hpsRaise 20, 23 at 46. Its lines of 259/240 holding 11
//     point bases under 5.5 point MS Mincho guides raised 10 points put
//     their baselines 15.55 points below their tops, the guide's ascent
//     of 1.009 em over the raise, and space the next line as a line of
//     that ascent and the base's descent, 1.079 times their sum (the
//     line after the first 28.25 points lower, 28.23 by the rule); the
//     24 point base under a 10 point guide raised 23 points, 33.09.
//   - poi/docx: document/61470.docx, on a grid of 18 point lines, sets an
//     11 point base under a guide raised 10 points on two pitches, its
//     baseline 24.28 points below the line's top (24.18 by the rule):
//     the guide counts in the line's height. integration/stress019.docx
//     (compatibility mode 14) raises its 5 point guides 9 points.
//   - probe, docx: ruby-faces.docx, printed by Word for the web
//     (compatibility mode 15): a guide of hpsRaise 0 sits on its base's
//     baseline and leaves its line as tall as a plain one (13.5 points
//     from the plain line before, as between plain lines); one of
//     hpsRaise 60 sits 30 points up and its line 38.3 points below the
//     plain line before (litho 38.2).
func (e *engine) raiseRuby(a *box, r *rubyCol, bl, raise float64) {
	ann := r.ann
	abl, _ := firstBaseline(ann)
	ann.shift(0, bl-raise-abl)
	up := 0.0
	for _, it := range ann.lines[0].items {
		if it.text != nil && !it.blank {
			up = max(up, it.ascent+max(it.gap, 0))
		}
	}
	if up == 0 {
		up = e.faceMetrics(ann.st, ann.lang).Ascent
	}
	above, below := max(r.textAbove, raise+up), r.textBelow
	r.raised = true
	r.over, r.under = false, false
	r.overTop, r.underBottom = 0, 0
	a.y = bl - above
	a.h = above + below
	a.baseline, a.hasBaseline = above, true
}

// besideBase reports a ruby of style st whose annotations stand beside
// their bases, an upright column after each: css.RubyInterCharacter in a
// horizontal writing mode, and outside Writer's lines in a sideways one,
// whose lines are horizontal ones turned, as Word turns a tbRl table
// cell. In an upright vertical mode the annotation stands over the base,
// as Writer and Word set it.
//
// # Corpus evidence
//
//   - probe, docx: rv-cell.docx, printed by Word for the web: in a tbRl
//     cell, rightVertical guides of 1 to 18 kana stand as in horizontal
//     text turned a quarter turn, the column across the line after the
//     condensed base, the lines further apart for longer columns.
func besideBase(st *css.Style) bool {
	if st.RubyPosition != css.RubyInterCharacter {
		return false
	}
	switch st.WritingMode {
	case css.HorizontalTB:
		return true
	case css.SidewaysRL, css.SidewaysLR:
		return !st.WriterLines
	case css.VerticalRL, css.VerticalLR:
	}
	return false
}

// besideRuby sets the annotation of the ruby column a, laid out under its
// base, as a column after the base's last character, and sizes the
// column to the em boxes of the base's text, its baseline at bl. An
// upright annotation stacks its characters an em apart, each em box in
// its cell, spread as [spreadGap] says; a sideways one is its line
// turned a quarter turn, its baseline on the base's end. The column
// stands in the middle of the em boxes of the base's text, from their
// top when longer; w wide with its base alone, the ruby column takes the
// annotation's line height after it, wherever the alignment put the base
// ([css.RubyAlign] over the room the annotation would take in a line less
// that height), and counts nothing in the line's height. Writer draws an
// upright column a fifteenth of its em into the base's last cell.
//
// # Corpus evidence
//
//   - probe, odt: ic-horizontal.fodt, through gotenberg/gotenberg:9.15.0,
//     sets 1 to 18 kana of 6 points beside bases of 1 to 6 ideographs at
//     10.5, 14 and 20 points 6 points apart, at x 0.4 points short of the
//     base's end, the text after the ruby 8.7 points later than without
//     it (Noto Sans CJK's line height at 6 points), the line no taller;
//     the column centred on the base's line (first baseline 2.3 points
//     above the base's for one kana at 10.5 points, 6.5 at 20), from its
//     top when longer (6.9, 11.0 and 17.95 points above); a column wider
//     in a line than the base and the column (b2g6 at 10.5 points) moves
//     the base 3.15 points on under center alignment, the text after it
//     where it was. litho sets every case within 0.1 points.
//   - litho/odt: ruby-align-position sets HyperText Markup Language and
//     i18n sideways beside HTML and international, their baselines on the
//     base's end; HTML 18.8 points on under center and 37.5 under right,
//     the text after it where it is under left; とう spread 38.7 and
//     22.35 points apart over 東京都 at 12 points under distribute-letter
//     and distribute-space, と where it stands unspread, 2.7 points below
//     the base's ascent.
func (e *engine) besideRuby(a *box, r *rubyCol, w, bl float64) {
	ann := r.ann
	am := e.columnFace(ann)
	textTop, textBottom := bl-r.textAbove, bl+r.textBelow
	end := a.w - r.inEnd
	if ann.st.TextOrientation == css.OrientSideways {
		y := max(textTop, (textTop+textBottom-lineLength(ann))/2)
		abl, _ := firstBaseline(ann)
		ann.shift(end+abl-ann.y-ann.x, y-ann.y)
	} else {
		em := e.fontSize(ann.st)
		dx := end - ann.x
		if r.container.st.WriterLines {
			dx -= em / 15
		}
		ann.shift(dx, 0)
		length := float64(em * float64(len(ann.lines)))
		y := max(textTop, (textTop+textBottom-length)/2)
		gap := em
		if col := w + am.Ascent + am.Descent + max(am.LineGap, 0); col > length+eps {
			gap += spreadGap(len(ann.lines), r.container.st.RubyAlign, col-length)
		}
		for i, l := range ann.lines {
			l.y = y + float64(float64(i)*gap) + am.EmAscent - l.baseline
		}
		ann.y, ann.h = y, length+float64(float64(max(len(ann.lines)-1, 0))*(gap-em))
	}
	r.over, r.under = false, false
	r.overTop, r.underBottom = 0, 0
	r.inStart, r.inEnd = 0, 0
	// The line counts the base as the text it is, without the leading of
	// its own line.
	r.baseAbove, r.baseBelow = r.textAbove, r.textBelow
	a.w = w + am.Ascent + am.Descent + max(am.LineGap, 0)
	a.y = textTop
	a.h = max(textBottom-textTop, 0)
	a.baseline, a.hasBaseline = r.textAbove, true
}

// wordBesideRuby sets the annotation of the ruby column a as Word sets
// a rightVertical phonetic guide (ECMA-376 Part 1, 17.18.73
// ST_RubyAlign): an upright column after the base, its characters an em
// apart, centred between the base's text ascent and descent over the
// baseline bl, each character's ascent and descent centred in its em; a
// tone mark after a letter takes no cell ([toneLine]).
// The column stands the annotation's left margin after the base, as the
// Word converter sets it, and the text after the ruby as far after the
// column. The line holds the ruby as reaching above the baseline by the
// larger of the base's ascent and half the column, and below it by the
// rest of the column, the base's descent at least.
//
// # Corpus evidence
//
//   - probe, docx: rv-horizontal.docx, printed by Word for the web
//     (compatibility mode 15): guides at half of bases of 10.5, 14 and 20
//     points stand 5, 7 and 10 points apart, the baseline of a one-kana
//     guide 2.0, 2.5 and 3.75 points above the base's, each kana more
//     raising the first half an em; after a 10.5-point line 13.5 points
//     apart, the line after a ruby of 2, 3, 4 and 6 kana stands 13.5,
//     15.0, 20.0 and 25.5 points lower, and the ruby line of 6 kana 18.25
//     points below the line before it; hpsRaise 0 to 40 moves nothing.
//   - litho/docx: intl-ruby, とうきょう of 5.5 points beside 東京 of 11
//     points, its baselines 13.0 points above to 9.0 below the base's.
//   - probe, docx: ruby-tones.docx, printed by Word for the web: in
//     SimSun, ㄇㄚ with ˊ, ˇ or ˋ beside 麻, 馬 and 罵 of 10.5 points
//     stand where ㄇㄚ alone stand beside 媽, the mark 3.0 points right
//     of the column and 3.25 above ㄚ's baseline; at 20 points, 6.0 and
//     6.75. ˙ before ㄇㄚ takes a cell of its own.
func (e *engine) wordBesideRuby(a *box, r *rubyCol, bl float64) {
	ann := r.ann
	em := e.fontSize(ann.st)
	am := e.columnFace(ann)
	end := a.w - r.inEnd
	ann.shift(end+ann.m[css.Left]-ann.x, 0)
	cells := 0
	for i, l := range ann.lines {
		if i == 0 || !toneLine(l) {
			cells++
		}
	}
	length := float64(em * float64(cells))
	y := bl - float64((r.textAbove-r.textBelow+length)/2)
	cell := 0
	var prev *lineBox
	for i, l := range ann.lines {
		if i > 0 && toneLine(l) {
			// A tone mark takes no cell: it stands beside the letter
			// before it, right of the column and raised.
			l.x += float64(0.6 * em)
			l.y = prev.y + prev.baseline - float64(em*2/3) - l.baseline
			continue
		}
		l.y = y + float64(float64(cell)*em) + float64((em+am.Ascent-am.Descent)/2) - l.baseline
		cell++
		prev = l
	}
	ann.y, ann.h = y, length
	r.over, r.under = false, false
	r.overTop, r.underBottom = 0, 0
	r.inStart, r.inEnd = 0, 0
	up := max(r.textAbove, length/2)
	down := max(r.textBelow, length-up)
	r.baseAbove, r.baseBelow = up, down
	a.w = end + 2*ann.m[css.Left] + em
	a.y = bl - up
	a.h = up + down
	a.baseline, a.hasBaseline = up, true
}

// toneLine reports a line of an upright column holding a bopomofo tone
// mark alone, the second, third or fourth tone's (U+02CA, U+02C7,
// U+02CB): Word sets it beside the letter before it
// ([engine.wordBesideRuby]).
func toneLine(l *lineBox) bool {
	tone := false
	for _, it := range l.items {
		if it.text == nil || it.blank {
			continue
		}
		for i := range it.text.Glyphs {
			switch it.text.GlyphText(i) {
			case "\u02ca", "\u02c7", "\u02cb":
				tone = true
			case "":
			default:
				return false
			}
		}
	}
	return tone
}

// spreadGap returns the room Writer adds between every two of the n
// characters of an upright column shorter than its ruby is wide, by free
// points: all of it under css.RubyDistributeLetter, its nth part under
// css.RubyDistributeSpace, none under the other alignments. The column
// keeps its first character where it stood unspread.
func spreadGap(n int, align css.RubyAlign, free float64) float64 {
	switch {
	case n > 1 && align == css.RubyDistributeLetter:
		return free / float64(n-1)
	case n > 1 && align == css.RubyDistributeSpace:
		return free / float64(n)
	}
	return 0
}

// columnFace returns the metrics of the face of the first text of the
// annotation ann, those of its own style for one with no text.
func (e *engine) columnFace(ann *box) text.Metrics {
	for _, l := range ann.lines {
		for _, it := range l.items {
			if it.text != nil && !it.blank && it.box != nil {
				return e.faceMetrics(it.box.st, ann.lang)
			}
		}
	}
	return e.faceMetrics(ann.st, ann.lang)
}

// lineLength returns the length of the content of the lines of b set end
// to end.
func lineLength(b *box) float64 {
	n := 0.0
	for _, l := range b.lines {
		if len(l.items) == 0 {
			continue
		}
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, it := range l.items {
			lo, hi = min(lo, it.x), max(hi, it.x+it.w)
		}
		n += hi - lo
	}
	return n
}

// baseText returns the extent of the content of the ruby base b above and
// below its baseline bl: the em boxes of the items of its lines, ascent
// and descent, the strut of its ruby, for a base without any.
func baseText(b *box, bl, ascent, descent float64) (float64, float64) {
	above, below := math.Inf(-1), math.Inf(-1)
	for _, l := range b.lines {
		for _, it := range l.items {
			above = max(above, bl-(l.y+it.baseline-it.ascent))
			below = max(below, l.y+it.baseline+it.descent-bl)
		}
	}
	if math.IsInf(above, -1) {
		return ascent, descent
	}
	return above, below
}

// lineInsets returns the room the one line of block b leaves at the left
// and the right of width w, 0 and 0 for a block of another line count.
func lineInsets(b *box, w float64) (float64, float64) {
	if len(b.lines) != 1 || len(b.lines[0].items) == 0 {
		return 0, 0
	}
	l := b.lines[0]
	left, right := l.items[0].x, 0.0
	for _, it := range l.items {
		left = min(left, it.x)
		right = max(right, it.x+it.w)
	}
	return max(left, 0), max(w-right, 0)
}

// rubyAlign returns the offset of the content of l, a line of a ruby
// base or annotation, free points narrower than its column, after it
// spreads the room as ruby-align says (CSS Ruby 1, 4.2): start, centre,
// over the justification opportunities alone (space-between) or with
// half as much at each end (space-around), centred where the content has
// no opportunity. Chromium caps the room at each end of space-around at
// the font size of the content. Word's alignments, which no CSS value
// sets, put the content at the end (css.RubyEnd) or spread the room
// between every two characters, Latin letters as ideographs, alone
// (css.RubyDistributeLetter) or with half as much at each end and no cap
// (css.RubyDistributeSpace).
//
// # Corpus evidence
//
//   - litho/docx: intl-ruby, in Word's print, ends 東京 under a wider
//     とうきょう of right alignment at the annotation's end (190.58 and
//     185.08 points, both ending at 212.58); under distributeSpace
//     spreads pīnyīn (16.9 points) over 拼音 (22) 0.85 points a
//     character, half of it at each end, and the 12 point base HTML
//     (28.6 points) under a 58.2 point annotation 7.2 points a letter.
//   - poi/docx: integration/stress019.docx, in Word's print, spreads two
//     5 point characters over a 54 point base 22 points apart, 11 from
//     each end, and over a 30 point base 10 apart, 5 from each end.
func (s *inlineState) rubyAlign(l *lineBox, free float64, ltr bool) float64 {
	st := s.root.st
	center := float64(free / 2)
	mode, most := css.JustifyAuto, s.e.fontSize(st)
	switch st.RubyAlign {
	case css.RubyStart, css.RubyEnd:
		if ltr == (st.RubyAlign == css.RubyStart) {
			return 0
		}
		return free
	case css.RubyCenter:
		return center
	case css.RubySpaceBetween, css.RubyDistributeLetter:
		if st.RubyAlign == css.RubyDistributeLetter {
			mode = css.JustifyInterCharacter
		}
		if s.justifyAs(l, free, mode) {
			return 0
		}
		return center
	case css.RubyDistributeSpace:
		mode, most = css.JustifyInterCharacter, math.Inf(1)
	case css.RubySpaceAround:
	}
	n := justifyCount(l, mode)
	if n == 0 {
		return center
	}
	inset := min(free/float64(n+1)/2, most)
	if s.justifyAs(l, free-2*inset, mode) {
		return inset
	}
	return center
}

// rubyOverhang sets the overhang of the ruby column a, character i of
// p: an annotation wider than its base hangs over the text beside the
// column by up to half the annotation's font size on each side, within
// the room the base leaves on that side, as Chromium lays it out (CSS
// Ruby 1, 4.3, ruby-overhang: auto, leaves the amount to the user
// agent). The text beside it must be a text run at most as large as the
// ruby's, with no inline box opening or closing in between; another
// column takes none.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 lays a 60px
//     annotation over a 20px base out alike under ruby-overhang: none and
//     spaces, beside spaces, brackets, middle dots and letters.
func (e *engine) rubyOverhang(p *ifcPara, i int, a *box) {
	r := a.ruby
	if r.ann == nil || len(r.ann.lines) == 0 || len(r.base.lines) == 0 {
		// An annotation over an empty base hangs over nothing.
		return
	}
	half := e.fontSize(r.ann.st) / 2
	size := e.fontSize(r.container.st)
	beside := func(j, at int) bool {
		if j < 0 || j >= p.p.Len() {
			return false
		}
		info := p.infos[p.p.RunOf(j)]
		if info.kind != runText || e.fontSize(info.box.st) > size+eps {
			return false
		}
		for _, o := range p.opens {
			if o.pos == at && o.box != r.container {
				return false
			}
		}
		for _, c := range p.closes {
			if c.pos == at && c.box != r.container {
				return false
			}
		}
		return true
	}
	start, end := css.Left, css.Right
	if a.st.Direction == css.RTL {
		start, end = end, start
	}
	room := [4]float64{css.Left: r.inStart, css.Right: r.inEnd}
	if a.st.RubyOverhang != css.RubyOverhangAuto {
		// The annotation hangs over the spaces beside the column alone,
		// as far as they reach: under none as under spaces, as Chromium
		// lays none out.
		var before, after float64
		for j := i - 1; beside(j, j+1); j-- {
			w, whole := overhangSpace(p.p.Rune(j), false)
			before += float64(w * p.p.Advance(j))
			if !whole {
				break
			}
		}
		for j := i + 1; beside(j, j); j++ {
			w, whole := overhangSpace(p.p.Rune(j), true)
			after += float64(w * p.p.Advance(j))
			if !whole {
				break
			}
		}
		a.m[start] = -min(before, room[start])
		a.m[end] = -min(after, room[end])
		return
	}
	if beside(i-1, i) {
		a.m[start] = -min(half, room[start])
	}
	if beside(i+1, i+1) {
		a.m[end] = -min(half, room[end])
	}
}

// tabOverhang returns how much of the advance w of the preserved tab i
// of p the annotations of the ruby columns beside it hang over under
// ruby-overhang: spaces, and none, which Chromium lays out alike: as far
// as the room the base leaves on that side, at most the tab's advance.
// Chromium sets the tab stops as if no annotation hung over a tab, then
// hangs it: the caller measures the next tab stops past the advance this
// takes away.
//
// # Corpus evidence
//
//   - wpt: css-ruby/ruby-overhang-spaces-013 and
//     ruby-overhang-spaces-align-002, Chromium 156 lays a 60px annotation
//     over a 20px base between two tabs of tab-size 1ic out as the base
//     between two ideographic spaces, the tab after the column ending
//     where it would without the overhang.
func (e *engine) tabOverhang(p *ifcPara, i int, w float64) float64 {
	room := 0.0
	for _, j := range [2]int{i - 1, i + 1} {
		if j < 0 || j >= p.p.Len() {
			continue
		}
		info := p.infos[p.p.RunOf(j)]
		a := info.box
		if info.kind != runAtomic || a.ruby == nil || a.ruby.ann == nil || len(a.ruby.ann.lines) == 0 || len(a.ruby.base.lines) == 0 || a.st.RubyOverhang == css.RubyOverhangAuto {
			continue
		}
		at := max(i, j)
		touches := true
		for _, list := range [2][]posBox{p.opens, p.closes} {
			for _, o := range list {
				if o.pos == at && o.box != a.ruby.container {
					touches = false
				}
			}
		}
		if !touches {
			continue
		}
		// The tab lies after the column when j is before it, on the
		// column's end side.
		after := j < i
		if (a.st.Direction == css.RTL) != after {
			room += a.ruby.inEnd
		} else {
			room += a.ruby.inStart
		}
	}
	return min(room, w)
}

// overhangSpace returns the share of the advance of r, a character beside
// a ruby column, an annotation under ruby-overhang: spaces hangs over,
// and whether the annotation may hang on past it; after reports a
// character after the column. The draft of CSS Ruby 1, 5.1 lets it hang
// over preserved white space, the no-break space and the other space
// separators, half of a fullwidth opening punctuation after the column
// and of a closing one before it, the halves its glyph leaves blank, and
// a quarter of a fullwidth middle dot on either side.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 lays a 60px
//     annotation over a 20px base between two characters and two spaces,
//     no-break spaces, ideographic spaces or thin spaces out as wide as
//     the annotation and the two characters, two no-break spaces on a
//     side alike; with U+FF08 after the column or U+FF09 before it, 10px
//     wider than without it; with U+30FB on each side, 20px wider.
func overhangSpace(r rune, after bool) (float64, bool) {
	switch {
	case r == '\t' || r == '\u00A0' || unicode.Is(unicode.Zs, r):
		return 1, true
	case r == '\u30FB' || r == '\uFF65':
		return 0.25, false
	case after && unicode.Is(unicode.Ps, r) && fullwidth(r), !after && unicode.Is(unicode.Pe, r) && fullwidth(r):
		return 0.5, false
	}
	return 0, false
}

// fullwidth reports a character of the CJK Symbols and Punctuation block
// or of the fullwidth forms of the Halfwidth and Fullwidth Forms block,
// whose punctuation takes a whole em.
func fullwidth(r rune) bool {
	return r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFF60
}

// newRubyBox returns the inline box of an anonymous ruby container of
// style st.
func (e *engine) newRubyBox(st *css.Style, ctx genCtx) *box {
	rb := e.newBox(nil, st, kindInline, ctx)
	rb.inline, rb.anon = true, true
	rb.decos = ctx.decos
	return rb
}

// annotations paints the ruby annotations of the columns on line l after
// the line's content, as Chromium paints them: the text of a line reads
// before its annotations.
func (p *painter) annotations(l *lineBox, page int) {
	for _, it := range l.items {
		a := it.atomic
		if a == nil || a.ruby == nil || a.ruby.ann == nil || !a.ruby.ann.laidOut || !p.paints(effectOwner(it.box, parentBox)) {
			continue
		}
		ox, oy := inlineOffset(it.box.parent)
		p.dx += ox
		p.dy += oy
		saved := p.mono
		p.mono = page
		p.context(a.ruby.ann)
		p.mono = saved
		p.dx -= ox
		p.dy -= oy
	}
}

// rubyRoom grows the line l, and returns by how much, by what the annotations over its ruby
// columns need past room, the room above it, and by what the annotations
// under the line before it, reaching under past it, need past the room
// above l's content. CSS Ruby 1, 3.6 leaves the amount to the user agent
// so long as lines of the same ruby do not overlap; litho lays the line
// out as Chromium does, on screen and in print: an annotation over a
// ruby takes the line's own half-leading, the room under the previous
// line's content and annotations, and the margins and padding before a
// block's first line, and the line grows by the rest; an annotation under
// a ruby takes its line's half-leading, then the room above the next
// line's content and annotations, and the next line moves down by the
// rest; a border takes nothing. litho counts the room within one block:
// the last line of the block before it gives none. A line of
// [css.Office.WriterLines] grows as [inlineState.writerRubyRoom] says.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1, 20px Ahem at
//     line heights of 20, 24, 30 and 40px with 10px and 16px annotations,
//     on screen and through its PDF route: a line of 24px holding a 10px
//     annotation under its base is followed 30px lower by the next line
//     (the annotation reaches 8px under the line, the next line's
//     half-leading takes 2px); two such lines in a row are 30px apart; a
//     line with an annotation under it followed by a line with one over
//     it is 40px from it; an annotation over a line takes the half-leading
//     under the line before it, ruby or not.
//   - probe, html: the same Chromium screen grows the first line of a
//     block of 24px lines under a 10px annotation by 8px less its top
//     padding, with a top border of 2px as without one.
func (s *inlineState) rubyRoom(l *lineBox, room, under float64) float64 {
	if s.root.st.WriterLines && !s.root.rubyLine {
		return s.writerRubyRoom(l, room)
	}
	grow := s.rubyGrowth(l, room, under)
	if grow <= eps {
		return 0
	}
	l.h += grow
	l.baseline += grow
	for _, it := range l.items {
		it.baseline += grow
	}
	for _, f := range l.frags {
		f.top += grow
		f.bottom += grow
		f.base += grow
	}
	return grow
}

// writerRubyRoom grows the line l of Writer's rules for its ruby
// annotations, and returns by how much it grows above: the annotations
// over it take the room a proportional spacing leaves under the line
// before it in the paragraph, room, and the line grows by the rest; the
// annotations under it grow it; and a proportional spacing adds its share
// of that growth below the line, which is room for the next line's
// annotations ([css.LineRuleMultiple]).
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a one-line
//     paragraph at 200% whose 12 point line holds a 6 point annotation
//     takes 17.38 + 8.69 points and twice as much again below it; a
//     heading's margin above it gives the annotation no room.
//   - litho/odt: ja-ruby sets the second line of a paragraph at 200%,
//     whose annotation takes the room the first line's spacing leaves,
//     43.5 points below the first, and the line after it 34.8 points
//     below; a line of a 20 point base under its annotation, or over
//     one, adds 37.65 points below.
func (s *inlineState) writerRubyRoom(l *lineBox, room float64) float64 {
	over, below, under := writerAnnotations(l)
	l.annOver, l.annUnder = 0, 0
	grow := max(over-max(room, 0), 0)
	extra := 0.0
	if st := s.root.st; st.LineRule == css.LineRuleMultiple && st.LineHeight.Kind == css.Number && st.LineHeight.Value > 1 {
		extra = float64((clamp(st.LineHeight.Value) - 1) * (grow + under))
	}
	l.h += grow + below + extra
	l.slack += extra
	l.endRoom = l.slack
	if grow <= eps {
		return 0
	}
	l.baseline += grow
	for _, it := range l.items {
		it.baseline += grow
	}
	for _, f := range l.frags {
		f.top += grow
		f.bottom += grow
		f.base += grow
	}
	return grow
}

// writerAnnotations returns how far the ruby annotations of the line l
// of Writer's rules reach above its top and below its content, the room
// a proportional spacing adds left out, measured against the line
// Writer's spacing made of the bases' lines ([inlineState.officeLine]),
// not against the line the CSS rules made first; and how far the
// annotations under the bases reach below them.
func writerAnnotations(l *lineBox) (over, below, under float64) {
	for _, it := range l.items {
		if a := it.atomic; a != nil && a.ruby != nil {
			over = max(over, it.ascent-it.baseline)
			below = max(below, it.baseline+it.descent-(l.h-l.slack))
			under = max(under, it.descent-a.ruby.baseBelow)
		}
	}
	return over, below, under
}

// rubyGrowth returns how much rubyRoom grows the line l, given room and
// under.
func (s *inlineState) rubyGrowth(l *lineBox, room, under float64) float64 {
	if s.root.rubyLine {
		// A ruby nested in a base: the column holding it makes the room.
		return 0
	}
	if s.root.st.WriterLines {
		return max(l.annOver-max(room, 0), 0)
	}
	return max(l.annOver-max(room, 0), 0) + max(under-l.startRoom, 0)
}

// lowerLetter moves the initial letter f, float at of the formatting
// context, down by grow, the room its first line grows by for the ruby
// annotations over it: the letter's cap height sits on the line's, which
// moves down with its content (CSS Inline 3, 4.5.4), as Chromium places
// it.
//
// # Corpus evidence
//
//   - wpt: css-inline/initial-letter/initial-letter-block-position-drop-over-ruby,
//     a 3-line letter beside a first line of 24px that a 10px annotation
//     over its ruby grows by 8px starts 8px lower.
func (s *inlineState) lowerLetter(f *box, at int, grow float64) {
	if f == nil || grow <= eps {
		return
	}
	f.shift(0, grow)
	if at >= 0 && at < len(s.bc.floats) {
		s.bc.floats[at].y0 += grow
		s.bc.floats[at].y1 += grow
	}
}

// rubyEnd returns how much the block of the inline formatting context
// grows past its last line for the annotations under that line, which
// reach under past it by under: they take the block's end padding, not
// its border, as Chromium lays a block out (rubyRoom).
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 grows a block of
//     24px lines of 20px Ahem whose last line holds a 10px annotation
//     under its base by 8px with no end padding, by 4px with 4px, by none
//     with 8px or 20px, and by 8px with a 10px end border and no padding;
//     a margin under the block takes nothing.
func (s *inlineState) rubyEnd(under float64) float64 {
	if s.root.rubyLine || under <= eps {
		return 0
	}
	return max(under-s.root.pd[css.Bottom], 0)
}

// rubyElem returns the context a column of the base nodes base and the
// annotation ann generates in: in a tagged document, a Ruby structure
// element of its own when the column has both, since ISO 14289-2,
// 8.2.5.23 gives a Ruby the children RB, RT or RB, RP, RT, RP alone, and
// the context unchanged otherwise. tagged reports the Ruby made.
func (e *engine) rubyElem(base []*Node, ann *Node, ctx genCtx) (genCtx, bool) {
	if ctx.elem == nil || ann == nil || firstRune(base) == 0 || ctx.structDepth+2 >= maxStructDepth {
		return ctx, false
	}
	return e.structChild(ctx, "Ruby"), true
}

// structChild returns ctx with a new structure element of role as its
// element, the last kid of ctx's.
func (e *engine) structChild(ctx genCtx, role string) genCtx {
	el := &typeset.StructElem{Role: role}
	ctx.elem.Kids = append(ctx.elem.Kids, el)
	ctx.elem = el
	ctx.structDepth++
	return ctx
}

// heldByRB reports a base whose content RB elements hold: the nodes
// that draw are elements of role RB alone.
func heldByRB(base []*Node) bool {
	held := false
	for _, n := range base {
		switch {
		case n.Kind == Element && n.Role == "RB":
			held = true
		case n.Kind == Text && strings.Trim(n.Text, " \t\n\r\f") == "",
			n.Kind == Element && n.Style != nil && n.Style.Display == css.DisplayNone:
		default:
			return false
		}
	}
	return held
}
