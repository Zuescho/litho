package svg

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxFontSize is the largest font size the text package shapes at; a
// larger one is drawn at it. Overflow guard, not spec-mandated: see
// text.Style.Size.
const maxFontSize = 1000

// posCtx is the positioning attributes of a text or tspan element (SVG
// 1.1, 10.5): its x, y, dx and dy lists, and how many of its characters
// have been placed.
type posCtx struct {
	lists [4][]length
	n     int
}

// textChar is one character of a text element with the style of the
// element it sits in and the positioning elements it sits under, outermost
// first.
type textChar struct {
	r     rune
	st    *style
	chain []*posCtx
	keep  bool
	// pre marks a character under xml:space="preserve", never collapsed.
	pre bool
	// path is the path the character is set along, nil for none.
	path *textPath
	// link is the region of the a element the character sits in, nil
	// for none.
	link *region
}

// textCtx collects the characters of one text element.
type textCtx struct {
	chars []textChar
	over  bool
	// link is the region of the a element being collected, nil for none.
	link *region
}

// text draws a text element styled st (SVG 1.1, 10): its characters and
// those of its tspan and a descendants, white space handled as xml:space
// asks (10.15), positioned by the x, y, dx and dy lists of the elements
// they sit in (10.5), shaped run by run with the text package, and
// anchored chunk by chunk by text-anchor (10.9.1), or set along the path
// of a textPath (SVG 2, 11.8). textLength and rotate are not drawn.
func (r *renderer) text(n *html.Node, st *style, s sink) {
	if r.d.opts.Fonts == nil {
		r.d.warn(warn.TextNotLaidOut, warn.Omitted, "text is not drawn: no fonts are available")
		return
	}
	if st.clipPath != "" || st.grouped() {
		inner, done := r.open(s, n, st, nil)
		defer done()
		s = inner
	} else {
		s.alpha *= st.opacity
	}
	if s.alpha <= 0 {
		return
	}
	for _, p := range r.textPieces(n, st) {
		r.drawPiece(p, s)
	}
}

// textPieces collects, positions and shapes the characters of the text
// element n styled st, and returns its pieces anchored.
func (r *renderer) textPieces(n *html.Node, st *style) []*piece {
	tc := &textCtx{}
	r.collectText(n, st, nil, tc, attrNS(n, "xml", "space") == "preserve", 0, nil)
	if tc.over {
		r.d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("text past %d characters was left out", maxTextRunes))
	}
	collapseSpaces(tc.chars)
	return r.layoutText(tc.chars)
}

// textOutline returns the outlines of the glyphs of the text element n
// styled st, in its user space, to be filled with the nonzero rule: the
// shape text gives a clip path (SVG 1.1, 14.3.5). Characters that are not
// visible add nothing.
func (r *renderer) textOutline(n *html.Node, st *style) []typeset.PathOp {
	if r.d.opts.Fonts == nil {
		r.d.warn(warn.TextNotLaidOut, warn.Omitted, "text is not drawn: no fonts are available")
		return nil
	}
	var out []typeset.PathOp
	for _, p := range r.textPieces(n, st) {
		if !p.st.visible {
			continue
		}
		if p.path != nil {
			for _, g := range pathGlyphs(p) {
				out = append(out, transformOps(r.runOutline(g.run), g.m)...)
			}
			continue
		}
		for _, t := range p.runs {
			c := *t
			c.Origin = typeset.Point{X: p.x + t.Origin.X, Y: p.y + t.Origin.Y}
			out = append(out, r.runOutline(&c)...)
		}
	}
	return out
}

// attrNS returns the value of n's attribute key in namespace ns.
func attrNS(n *html.Node, ns, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == ns && a.Key == key {
			return a.Val
		}
	}
	return ""
}

// collectText appends the characters of the element n, styled st, under
// the positioning chain chain, set along path when it is not nil.
func (r *renderer) collectText(n *html.Node, st *style, chain []*posCtx, tc *textCtx, preserve bool, depth int, path *textPath) {
	if depth > maxDepth {
		return
	}
	pc := &posCtx{}
	for i, k := range [4]string{"x", "y", "dx", "dy"} {
		// A textPath has no positioning attributes (SVG 2, 11.8.1).
		if v, ok := attrOK(n, k); ok && n.Data != "textPath" {
			pc.lists[i], _ = parseLengthList(v, maxTextRunes)
		}
	}
	chain = append(chain[:len(chain):len(chain)], pc)
	if v := attrNS(n, "xml", "space"); v != "" {
		preserve = v == "preserve"
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == html.TextNode:
			for _, ch := range c.Data {
				if r.runes >= maxTextRunes {
					tc.over = true
					return
				}
				r.runes++
				switch ch {
				case '\n', '\r':
					if !preserve {
						continue
					}
					ch = ' '
				case '\t':
					ch = ' '
				}
				tc.chars = append(tc.chars, textChar{r: ch, st: st, chain: chain, keep: true, pre: preserve, path: path, link: tc.link})
			}
		case c.Type == html.ElementNode && c.Namespace == "svg" && (c.Data == "tspan" || c.Data == "a"):
			cs := r.d.computeStyle(c, st)
			if !cs.displayed {
				continue
			}
			outer := tc.link
			if c.Data == "a" {
				if g := r.anchorOf(c); g != nil {
					tc.link = g
				}
			}
			r.collectText(c, cs, chain, tc, preserve, depth+1, path)
			tc.link = outer
		case c.Type == html.ElementNode && c.Namespace == "svg" && c.Data == "textPath" && path == nil:
			cs := r.d.computeStyle(c, st)
			if !cs.displayed {
				continue
			}
			// A textPath that names no path draws nothing (SVG 2, 11.8.1).
			if tp := r.resolveTextPath(c, cs); tp != nil {
				r.collectText(c, cs, chain, tc, preserve, depth+1, tp)
			}
		}
	}
}

// collapseSpaces applies xml:space="default" (SVG 1.1, 10.15): runs of
// spaces collapse to one, and leading and trailing spaces go. Newlines
// were already removed and tabs turned into spaces as the characters were
// collected.
func collapseSpaces(chars []textChar) {
	prevSpace := true
	for i := range chars {
		if chars[i].pre {
			prevSpace = chars[i].r == ' '
			continue
		}
		if chars[i].r == ' ' {
			chars[i].keep = !prevSpace
			prevSpace = true
			continue
		}
		prevSpace = false
	}
	for i := len(chars) - 1; i >= 0; i-- {
		if !chars[i].keep {
			continue
		}
		if chars[i].r != ' ' || chars[i].pre {
			break
		}
		chars[i].keep = false
	}
}

// piece is a run of characters drawn together: one style, positioned at
// its first character.
type piece struct {
	text   []rune
	st     *style
	x, y   float64
	runs   []*typeset.Text
	width  float64
	chunk  int
	anchor anchor
	// path is the path the piece is set along, nil for none: x is then
	// its distance along the path from the path's start, and y its
	// distance off the path.
	path *textPath
	// ascent and descent are the largest extent of its faces above and
	// below the baseline; link is the region of the a element it sits
	// in, nil for none.
	ascent, descent float64
	link            *region
}

// layoutText positions and shapes the kept characters and returns their
// pieces anchored.
func (r *renderer) layoutText(chars []textChar) []*piece {
	var pieces []*piece
	var cur *piece
	x, y := 0.0, 0.0
	chunk := 0
	var path *textPath
	flush := func() {
		if cur == nil {
			return
		}
		r.shapePiece(cur)
		x += cur.width
		pieces = append(pieces, cur)
		cur = nil
	}
	// leave ends the run on path: the run is anchored at its start, and
	// what follows continues where its text ends, the path's end at most.
	leave := func() {
		flush()
		if path == nil {
			return
		}
		switch path.anchor {
		case anchorMiddle:
			path.shift = -x / 2
		case anchorEnd:
			path.shift = -x
		case anchorStart:
		}
		d := min(max(path.start+path.shift+x, 0), path.length)
		if pt, _, ok := path.at(d); ok {
			x, y = pt.X, pt.Y
		}
		path = nil
	}
	first := true
	for i := range chars {
		c := &chars[i]
		if !c.keep {
			continue
		}
		if c.path != path {
			leave()
			if c.path != nil {
				path, x, y = c.path, 0, 0
				chunk++
			}
		}
		var v [4]float64
		var has [4]bool
		for k := range 4 {
			for _, pc := range slices.Backward(c.chain) {
				if pc.n < len(pc.lists[k]) {
					v[k], has[k] = pc.lists[k][pc.n].resolve(r.lc(c.st), [4]axis{axisX, axisY, axisX, axisY}[k]), true
					break
				}
			}
		}
		for _, pc := range c.chain {
			pc.n++
		}
		if path != nil {
			// Along a path, x is a distance along it and y has no
			// meaning (SVG 2, 11.8.3).
			has[1] = false
		}
		moved := has[0] || has[1] || has[2] || has[3]
		if moved || cur == nil || !sameText(cur.st, c.st) || cur.link != c.link {
			flush()
		}
		if (has[0] || has[1]) && path == nil {
			if !first {
				chunk++
			}
		}
		first = false
		if has[0] {
			x = v[0]
		}
		if has[1] {
			y = v[1]
		}
		x += v[2]
		y += v[3]
		if cur == nil {
			cur = &piece{st: c.st, x: x, y: y, chunk: chunk, anchor: c.st.anchor, path: path, link: c.link}
		}
		cur.text = append(cur.text, c.r)
	}
	leave()
	r.anchor(pieces)
	return pieces
}

// sameText reports whether two styles draw text alike, so that their
// characters shape as one run, with the kerning and ligatures across them
// that a split would lose.
func sameText(a, b *style) bool {
	if a == b {
		return true
	}
	return slices.Equal(a.families, b.families) && a.fontSize == b.fontSize && a.weight == b.weight &&
		a.italic == b.italic && a.lang == b.lang && samePaint(a.fill, b.fill) && samePaint(a.stroke, b.stroke) &&
		a.fillOpacity == b.fillOpacity && a.strokeOpacity == b.strokeOpacity && a.strokeWidth == b.strokeWidth &&
		a.visible == b.visible && a.color == b.color && a.opacity == b.opacity
}

// samePaint reports whether two paints are the same.
func samePaint(a, b paint) bool {
	if a.kind != b.kind || a.color != b.color || a.url != b.url || (a.fallback == nil) != (b.fallback == nil) {
		return false
	}
	return a.fallback == nil || *a.fallback == *b.fallback
}

// anchor shifts each text chunk by its text-anchor (SVG 1.1, 10.9.1): the
// anchor of a chunk's first character decides, and the chunk's advance is
// from its first piece's start to its last piece's end.
func (r *renderer) anchor(pieces []*piece) {
	for i := 0; i < len(pieces); {
		if pieces[i].path != nil {
			// A path anchors its own run.
			i++
			continue
		}
		j := i
		for j < len(pieces) && pieces[j].chunk == pieces[i].chunk && pieces[j].path == nil {
			j++
		}
		a := pieces[i].anchor
		if a != anchorStart {
			w := pieces[j-1].x + pieces[j-1].width - pieces[i].x
			if a == anchorMiddle {
				w /= 2
			}
			for _, p := range pieces[i:j] {
				p.x -= w
			}
		}
		i = j
	}
}

// textStyle returns the text package style of an element styled st,
// drawn under the fallback rule fb.
func textStyle(st *style, fb text.Fallback) text.Style {
	familyLang := ""
	if fb == text.FallbackChromium {
		familyLang = st.lang
	}
	return text.Style{
		Families: text.BrowserFamilies(st.families, familyLang),
		Weight:   st.weight,
		Italic:   st.italic,
		Size:     min(st.fontSize, maxFontSize),
		Lang:     st.lang,
		Fallback: fb,
		Color:    typeset.Black,
	}
}

// shapePiece shapes p with the text package and records its glyph runs
// and advance.
func (r *renderer) shapePiece(p *piece) {
	if !numeric.Positive(p.st.fontSize) || len(p.text) == 0 {
		return
	}
	str := string(p.text)
	if !utf8.ValidString(str) {
		str = strings.ToValidUTF8(str, "�")
	}
	para, _, err := r.d.opts.Fonts.Shape(r.ctx, []text.ParagraphRun{{Text: str, Style: textStyle(p.st, r.d.opts.Fallback)}}, text.ParagraphOptions{})
	if err != nil {
		r.d.warn(warn.TextNotLaidOut, warn.Omitted, fmt.Sprintf("text was left out: %v", err))
		return
	}
	// The paragraph is dropped once its line is read: its items' charge
	// goes back, the line's glyph runs keeping theirs.
	defer para.Release()
	line := para.Line(0, para.Len(), false)
	for _, sp := range line.Spans {
		p.ascent, p.descent = max(p.ascent, sp.Ascent), max(p.descent, sp.Descent)
		if sp.Text != nil {
			t := *sp.Text
			p.runs = append(p.runs, &t)
		}
	}
	p.width = line.Width
}

// drawPiece draws the glyph runs of p with its fill, then its stroke (SVG
// 1.1, 10.10), each run stroked first under a paint-order that asks for
// it (SVG 2, 13.8). A stroke of the fill's colour and opacity, solid, strokes
// the glyph runs themselves, which keeps the text one object; any other
// stroke, a gradient's included, strokes the glyphs' outlines as paths.
func (r *renderer) drawPiece(p *piece, s sink) {
	st := p.st
	if !st.visible || len(p.runs) == 0 {
		return
	}
	box := bbox{}
	box.add(typeset.Point{X: p.x, Y: p.y - st.fontSize})
	box.add(typeset.Point{X: p.x + p.width, Y: p.y + float64(st.fontSize/4)})
	fill, ok := r.flatPaint(st.fill, st, box, "text fill")
	if st.fill.kind == paintNone {
		ok = false
	}
	fill.A *= st.fillOpacity * s.alpha
	ok = ok && fill.A > 0
	stroke, strokeSh := r.strokeOf(st, box)
	var outline *typeset.Fill
	if strokeSh != nil {
		outline = withAlpha(strokeSh, s.alpha)
		if outline == nil {
			stroke = nil
		}
	} else {
		stroke = strokeAlpha(stroke, s.alpha)
	}
	strokeW := 0.0
	if ok && stroke != nil && strokeSh == nil && len(stroke.Dash) == 0 && stroke.Color == fill {
		strokeW, stroke = stroke.Width, nil
	}
	if !ok && stroke == nil {
		return
	}
	paint := func(c typeset.Text, s sink) {
		c.Color = fill
		if strokeW > 0 {
			c.Stroke = min(max(c.Stroke, strokeW), c.Size)
		}
		if ok && !st.strokeFirst {
			r.emit(s, &c)
		}
		if stroke != nil {
			r.strokeRun(&c, stroke, outline, s)
		}
		if ok && st.strokeFirst {
			r.emit(s, &c)
		}
	}
	if p.path != nil {
		for _, g := range pathGlyphs(p) {
			gs := s.with(g.m)
			r.mark(gs, bbox{x0: g.run.Origin.X, y0: -p.ascent, x1: -g.run.Origin.X, y1: p.descent, ok: true}, p.link)
			paint(*g.run, gs)
		}
		return
	}
	r.mark(s, bbox{x0: p.x, y0: p.y - p.ascent, x1: p.x + p.width, y1: p.y + p.descent, ok: true}, p.link)
	for _, t := range p.runs {
		c := *t
		c.Origin = typeset.Point{X: p.x + t.Origin.X, Y: p.y + t.Origin.Y}
		paint(c, s)
	}
}

// strokeRun strokes the glyph outlines of the run t with stroke, or fills
// the outline of that stroke with outline when the stroke paints a
// gradient.
func (r *renderer) strokeRun(t *typeset.Text, stroke *typeset.Stroke, outline *typeset.Fill, s sink) {
	ops := r.runOutline(t)
	if len(ops) == 0 {
		return
	}
	if outline != nil {
		if o := strokeOutline(ops, stroke); len(o) > 0 {
			r.emitPaint(s, &typeset.Path{Ops: o, Fill: outline})
		}
		return
	}
	r.emit(s, &typeset.Path{Ops: ops, Stroke: stroke})
}
