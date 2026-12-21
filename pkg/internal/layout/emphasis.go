package layout

import (
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// emphasisMark is an emphasis mark shaped at half its text's size (CSS
// Text Decoration 3, 3.1): its glyph runs from its start, its advance,
// and its em box.
type emphasisMark struct {
	spans               []text.Span
	width               float64
	emAscent, emDescent float64
	// word holds the geometry of a mark Word draws ([wordMarkOf]), nil
	// for a mark set by CSS's rules.
	word *wordMark
}

// emphasis returns the emphasis mark of the text of box b, nil for none.
func (e *engine) emphasis(b *box) *emphasisMark {
	st := b.st
	if st.TextEmphasisMark == "" {
		return nil
	}
	k := spaceKey{st, b.lang}
	if m, ok := e.emMarks[k]; ok {
		return m
	}
	var m *emphasisMark
	ts := e.textStyle(st, b.lang)
	ts.Size = e.fontSize(st) / 2
	wm := wordMarkOf(st)
	if wm != nil {
		ts.Size = e.fontSize(st)
		ts.Families = []string{wm.face}
	}
	ts.LetterSpacing, ts.WordSpacing = 0, 0
	if ts.Size > 0 {
		runs := []text.ParagraphRun{{Text: st.TextEmphasisMark, Style: ts}}
		opts := text.ParagraphOptions{Direction: text.LeftToRight}
		var mp *text.Paragraph
		var err error
		if wm != nil {
			// Word's face for the mark is Word's choice, not the
			// document's: a missing one is no family the document set
			// its text in ([text.Substitutions]).
			mp, _, err = e.fonts.Unrecorded().Shape(e.ctx, runs, opts)
			if err == nil {
				e.held += mp.TakeCharge()
			}
		} else {
			mp, _, err = e.shape(runs, opts)
		}
		if err != nil {
			e.shapeFailed(err, "emphasis mark", -1)
		} else if mp.Len() > 0 {
			ml := mp.Line(0, mp.Len(), false)
			// The em box is that of the face that draws the mark.
			m = &emphasisMark{spans: ml.Spans, width: ml.Width, emAscent: 0.8 * ts.Size, emDescent: 0.2 * ts.Size, word: wm}
			if wm != nil {
				m.width = float64(wm.centre * ts.Size)
			}
			for _, sp := range ml.Spans {
				if sp.Text != nil && sp.EmAscent+sp.EmDescent > 0 {
					m.emAscent, m.emDescent = sp.EmAscent, sp.EmDescent
					break
				}
			}
		}
	}
	e.emMarks[k] = m
	return m
}

// takesMark reports whether the character r takes an emphasis mark: not
// a separator (Zs, Zl, Zp), a control or format character (Cc, Cf) or
// punctuation (P*) (CSS Text Decoration 3, 3.1), as Chromium draws them.
// Word's marks ([wordMark]) go over punctuation too.
func takesMark(r rune) bool {
	return !unicode.In(r, unicode.Z, unicode.Cc, unicode.Cf, unicode.P)
}

// emphasisExtent returns how far the emphasis marks of item it reach
// above (over) or below its baseline: the mark's em box against the em
// box of its text's first available font, as Chromium sets marks, and 0,
// false for an item without marks.
func (s *inlineState) emphasisExtent(it *lineItem) (float64, bool, bool) {
	if it.text == nil || it.box.st.TextEmphasisMark == "" {
		return 0, false, false
	}
	m := s.e.emphasis(it.box)
	if m == nil {
		return 0, false, false
	}
	if w := m.word; w != nil && !it.text.Upright {
		return float64(w.reach * it.text.Size), !w.under, true
	}
	if it.text.Upright {
		// Upright glyphs stand on the central line of their face's
		// ascent and descent (uprightShift): the marks sit against their
		// em box, half the font size either side of it.
		half, rise := float64(it.text.Size/2), float64((it.ascent-it.descent)/2)
		if it.box.st.TextEmphasisPosition == css.EmphasisUnder {
			return half - rise + m.emAscent + m.emDescent, false, true
		}
		return half + rise + m.emAscent + m.emDescent, true, true
	}
	em := s.e.faceMetrics(it.box.st, it.box.lang)
	if it.box.st.TextEmphasisPosition == css.EmphasisUnder {
		return em.EmDescent + m.emAscent + m.emDescent, false, true
	}
	return em.EmAscent + m.emAscent + m.emDescent, true, true
}

// markRuns returns the glyph runs of the emphasis marks of item it: one
// mark centred over or under each typographic character unit that takes
// one, its em box against the text's (CSS Text Decoration 3, 3.1 to
// 3.5), their origins relative to the item's line box; nil for none.
func (e *engine) markRuns(it *lineItem) []typeset.Text {
	t := it.text
	if t == nil || len(t.Glyphs) == 0 {
		return nil
	}
	m := e.emphasis(it.box)
	if m == nil {
		return nil
	}
	st := it.box.st
	em := e.faceMetrics(st, it.box.lang)
	base := it.baseline - em.EmAscent - m.emDescent
	if st.TextEmphasisPosition == css.EmphasisUnder {
		base = it.baseline + em.EmDescent + m.emAscent
	}
	if w := m.word; w != nil {
		base = it.baseline - w.rise(t.Size)
	}
	hs := hscale(t)
	// An upright glyph's X holds its vertical origin past its pen: the
	// first glyph's, at the run's start, is taken off every one.
	vo := 0.0
	if t.Upright {
		base, vo = e.uprightMarkBase(it, m), t.Glyphs[0].X
	}
	// The units of the run: a cluster starts at a glyph that carries its
	// characters and ends where the next one starts.
	var centres []float64
	gs := t.Glyphs
	for i := 0; i < len(gs); {
		j := i + 1
		for j < len(gs) && !gs[j].HasText() {
			j++
		}
		r, _ := utf8.DecodeRuneInString(t.GlyphText(i))
		if gs[i].HasText() && (takesMark(r) || m.word != nil && unicode.IsPunct(r)) {
			x0, x1 := float64(gs[i].X*hs)-vo, it.w
			if j < len(gs) {
				x1 = float64(gs[j].X*hs) - vo
			}
			centres = append(centres, (x0+x1)/2)
		}
		i = j
	}
	if len(centres) == 0 {
		return nil
	}
	var out []typeset.Text
	for _, sp := range m.spans {
		if sp.Text == nil {
			continue
		}
		c := *sp.Text
		c.DropGlyphs()
		// The capacity is a hint: past int, the glyphs grow as appended.
		size, _ := intconv.Mul(len(centres), len(sp.Text.Glyphs))
		c.Glyphs = make([]typeset.Glyph, 0, size)
		for _, x := range centres {
			at := len(c.Glyphs)
			c.AppendGlyphs(sp.Text, 0, len(sp.Text.Glyphs))
			for k := at; k < len(c.Glyphs); k++ {
				c.Glyphs[k].X += x - float64(m.width/2) + sp.X
			}
		}
		c.Origin = typeset.Point{X: t.Origin.X, Y: base}
		c.Parent = nil
		if t.Upright && transposed(e.frameOf(it.box)) {
			// The line is turned over across its middle (overRight): the
			// marks are reflected across the baseline with the text.
			c.Origin.Y = float64(2*it.baseline) - base
			mirrorRun(&c)
		}
		out = append(out, c)
	}
	return out
}

// emphasisMarks paints the emphasis marks of item it of line l in
// text-emphasis-color. A mark is decoration: it paints as an artifact,
// and a reader takes the text without it.
func (p *painter) emphasisMarks(it *lineItem, l *lineBox, page int) {
	color, _ := colorOf(it.box.st.TextEmphasisColor)
	if color.A <= 0 {
		return
	}
	m := p.e.emphasis(it.box)
	for _, c := range p.e.markRuns(it) {
		c.Origin = typeset.Point{X: l.x + c.Origin.X + p.dx, Y: l.y + c.Origin.Y + p.dy}
		c.Color = color
		top := c.Origin.Y - m.emAscent
		p.emit(it.box, true, &c, top, top+m.emAscent+m.emDescent, page)
	}
}

// uprightMarkBase returns the baseline the emphasis marks of item it, a
// run of upright glyphs, are set on: each mark's em box against the em
// box of the text, which stands on the central line of the face's ascent
// and descent (CSS Text Decoration 3, 3.5; uprightShift), over it or under
// it as text-emphasis-position asks, the marks shaped upright and
// centred on that line of their own.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 sets the marks of
//     a vertical-rl line of Noto Sans CJK JP, Liberation Sans and DejaVu
//     Sans at 12 to 23 px with their em box against the text's, the line
//     growing by the mark's size.
func (e *engine) uprightMarkBase(it *lineItem, m *emphasisMark) float64 {
	a, d := it.ascent, it.descent
	if transposed(e.frameOf(it.box)) {
		// overRight swapped them with the line.
		a, d = d, a
	}
	half, rise := float64(it.text.Size/2), float64((a-d)/2)
	mark := float64((m.emAscent + m.emDescent) / 2)
	ownRise := float64((m.emAscent - m.emDescent) / 2)
	b := it.baseline
	centre := b - rise - half - mark
	if it.box.st.TextEmphasisPosition == css.EmphasisUnder {
		centre = b - rise + half + mark
	}
	return centre + ownRise
}
