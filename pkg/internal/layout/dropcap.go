package layout

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// dropCapRise is the share of a drop cap's font ascent Writer adds above
// the letters' ink when it fits them in their lines (LibreOffice's
// SwDropCapCache::CalcFontSize extends the glyphs' rectangle by the
// ascent over 60), so the ink's top sits that far under the first line's
// top.
const dropCapRise = 1.0 / 60

// layoutDropCap lays the drop cap f out as Writer draws one ([css.InitialLetter]
// Writer), in the containing block cb of bc, the first line of its
// paragraph at lineTop, and returns its index in bc.
//
// Writer fits the letters between the first line's top and the baseline
// of the last line they span: the lines' pitch times the lines less one,
// plus the first line's ascent, its line gap included. The letters' ink
// above their baseline, plus a sixtieth of their font's ascent, takes
// that height, their baseline on the last line's, their descenders
// hanging below it. A drop cap of a whole word fits its whole ink, and
// rises by the ink under its baseline. The letters' origin sits on the
// line's start edge, and the lines beside them start at their advance,
// past the distance their end margin holds.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 sizes an 'H'
//     of Liberation Serif, Liberation Sans and DejaVu Sans 12 pt lines at
//     37.3, 57.9, 78.5; 35.6, 55.2, 74.8; 33.8, 52.6, 71.3 points over 2,
//     3 and 4 lines, the size this rule gives within 0.1 point; 'A', 'Q',
//     'g', 'T', 'W', 'j' and 'f' over 3 lines at 57.4, 57.3, 73.4, 57.9,
//     57.9, 57.3 and 54.0, their baselines on the third line's; 3 lines of
//     150 % spacing as 4 single ones, 3 exact lines of 0.6 cm at 71.0; the
//     word "Hgjpy" at 44.2, its baseline 9.55 points over the line's.
func (e *engine) layoutDropCap(f *box, cb cblock, bc *bfc, lineTop float64) int {
	root := paragraphOf(f)
	il := f.st.InitialLetter
	pitch, base := e.writerStrut(root.st, root.lang)
	lines := il.Size
	if n, ok := e.dropLines[f]; ok {
		lines = float64(n)
	}
	if f.st.WritingMode != css.HorizontalTB && lines >= 2 {
		// Writer enlarges the upright letters of a vertical drop cap
		// alone; litho keeps every one in line.
		e.warnOnce(warn.ContentUnsupported, warn.Approximated, "a drop cap in vertical text is drawn as the paragraph's first letters in line", lineTop)
		lines = 1
		if e.dropLines == nil {
			e.dropLines = map[*box]int{}
		}
		e.dropLines[f] = 1
	}
	want := float64((lines-1)*pitch) + base
	orig := f.st
	if f.node != nil && f.node.Style != nil {
		orig = f.node.Style
	}
	lay := func() {
		f.laidOut = true
		resolveEdges(f, cb.w)
		f.w = constrainWidth(f, e.shrinkToFit(f, cb.w), cb.w)
		f.x, f.y = cb.x+f.m[css.Left], lineTop+f.m[css.Top]
		e.layoutOwnContext(f, cb)
	}
	if !numeric.PositiveFinite(want) {
		lay()
		return e.addFloatRect(f, bc, true)
	}
	if lines < 2 {
		// A paragraph of one line keeps its letters in line: they stand
		// at the paragraph's size on its first baseline.
		e.resizeLetter(f, orig, e.fontSize(orig))
		lay()
		if len(f.lines) > 0 {
			first := f.lines[0]
			dy := f.contentY() + base - (first.y + first.baseline)
			for _, l := range f.lines {
				l.y += dy
			}
		}
		f.h = base
		f.shift(0, max(lineTop, bc.clearInitial())+f.m[css.Top]-f.y)
		return e.addFloatRect(f, bc, true)
	}
	// The ink grows with the font size: one measure at the paragraph's
	// size gives the size that fits.
	e.resizeLetter(f, orig, e.fontSize(orig))
	lay()
	ink, inked := ink{}, false
	if len(f.lines) > 0 {
		ink, inked = e.letterInk(f)
	}
	if !inked {
		return e.addFloatRect(f, bc, true)
	}
	if h := dropInk(ink, il.Word, e.faceMetrics(f.st, f.lang).Ascent); h > 0 {
		e.resizeLetter(f, orig, f.st.FontSize*want/h)
		lay()
		if len(f.lines) == 0 {
			return e.addFloatRect(f, bc, true)
		}
		ink, _ = e.letterInk(f)
	}
	rise := 0.0
	if il.Word {
		rise = ink.bottom
	}
	first := f.lines[0]
	dy := f.contentY() + want - rise - (first.y + first.baseline)
	for _, l := range f.lines {
		l.y += dy
	}
	f.h = want
	x, y := bc.placeBeside(f.float, f.marginW(), f.marginH(), max(lineTop, bc.clearInitial()), cb.x, cb.x+cb.w)
	f.shift(x+f.m[css.Left]-f.x, y+f.m[css.Top]-f.y)
	return e.addFloatRect(f, bc, true)
}

// dropInk returns the height Writer fits in a drop cap's lines for the ink
// b of its letters, in font units of their size: the ink above the
// baseline and a sixtieth of the font's ascent asc, or the whole ink for a
// whole word.
func dropInk(b ink, word bool, asc float64) float64 {
	if word {
		return b.bottom - b.top
	}
	return -b.top + float64(dropCapRise*asc)
}

// writerStrut returns the pitch of the lines of a Writer paragraph of style
// st that hold its own text alone, and the distance from a line's top to
// its baseline, by the rules [inlineState.officeLine] lays a line out with.
func (e *engine) writerStrut(st *css.Style, lang string) (pitch, base float64) {
	m := e.faceMetrics(st, lang)
	above, below := m.Ascent+max(m.LineGap, 0), m.Descent
	switch st.LineRule {
	case css.LineRuleExact, css.LineRuleExactFields, css.LineRuleExactFieldsBreak:
		pitch = e.lineHeight(st, lang)
		base = exactAscent * pitch
	case css.LineRuleMultiple:
		f := 1.0
		if st.LineHeight.Kind == css.Number && st.LineHeight.Value > 0 {
			f = clamp(st.LineHeight.Value)
		}
		pitch, base = f*(above+below), above
		if f < 1 {
			base = exactAscent * pitch
		}
	case css.LineRuleCSS, css.LineRuleCentred:
		pitch = e.lineHeight(st, lang)
		base = above + float64((pitch-above-below)/2)
	}
	if v := st.MinLineHeight; v > pitch && numeric.PositiveFinite(v) {
		base += v - pitch
		pitch = v
	}
	return pitch, base
}

// fitDropCaps reports whether the Writer drop cap of the paragraph b, its
// inline formatting context d laid out, spans more lines than b has, and
// then records the lines it spans in the next layout: Writer lets a drop
// cap span the lines its paragraph has, and keeps the letters of a
// paragraph of one line in line.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 sizes a
//     3-line drop cap of a 2-line paragraph as a 2-line one, and prints a
//     3-line drop cap of a 1-line paragraph as the paragraph's letters.
//   - libreoffice/odt layout/drop_asian_word.fodt: a 3-line drop cap of
//     the one word of its paragraph prints in line.
func (e *engine) fitDropCaps(b *box, d *ifcData) bool {
	n := len(b.lines)
	for _, p := range d.paras {
		for _, f := range p.floats {
			il := f.box.st.InitialLetter
			if !f.box.initial || !il.Writer || !f.box.laidOut {
				continue
			}
			lines := il.Size
			if v, ok := e.dropLines[f.box]; ok {
				lines = float64(v)
			}
			if float64(n) >= lines || lines < 2 {
				continue
			}
			if e.dropLines == nil {
				e.dropLines = map[*box]int{}
			}
			e.dropLines[f.box] = max(n, 1)
			return true
		}
	}
	return false
}

// inlineDropCap sets the Writer drop cap f, float at of bc, that its
// paragraph keeps in line ([engine.fitDropCaps]) on the baseline of the
// paragraph's first line, at y: the line's glyphs may set it lower than
// the paragraph's own font would.
func (e *engine) inlineDropCap(f *box, at int, bc *bfc, y float64) {
	if f == nil || !f.st.InitialLetter.Writer || len(f.lines) == 0 {
		return
	}
	if n, ok := e.dropLines[f]; !ok || n > 1 {
		return
	}
	first := f.lines[0]
	dy := y - (first.y + first.baseline)
	if math.Abs(dy) <= eps {
		return
	}
	f.shift(0, dy)
	if at >= 0 && at < len(bc.floats) {
		bc.floats[at].y0 += dy
		bc.floats[at].y1 += dy
	}
}
