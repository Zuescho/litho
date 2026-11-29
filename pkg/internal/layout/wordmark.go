package layout

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// endsCellParagraph reports, under [Options.CellMarks], a line of
// characters [start, end) of p that ends its paragraph or a forced line
// break in a block container laid out by Word's rules
// ([css.Style.WordRules]) inside a table cell ([enclosingCell]), and returns
// that cell's inline-start and inline-end padding. [engine.markItem]
// decides from it whether the line ends with a space.
func (e *engine) endsCellParagraph(root *box, p *ifcPara, start, end int) (float64, bool) {
	if !e.opts.CellMarks || root.st.WordRules == 0 || end <= start || end != p.p.Len() {
		return 0, false
	}
	c := enclosingCell(root)
	if c == nil {
		return 0, false
	}
	return c.pd[css.Left] + c.pd[css.Right], true
}

// enclosingCell returns the table cell the block container b lies in, with no
// float, positioned box or atomic inline between them, nil for none: the
// text of a box placed apart from the cell's flow is not the cell's.
func enclosingCell(b *box) *box {
	for a, depth := b.parent, 0; a != nil && depth <= maxTreeDepth; a, depth = a.parent, depth+1 {
		if a.st == nil {
			continue
		}
		if a.st.Display == css.TableCell {
			return a
		}
		if a.st.Float != css.FloatNone || a.st.Position == css.Absolute || a.st.Position == css.Fixed || a.inline {
			return nil
		}
	}
	return nil
}

// markSpace returns the glyph run of a space shaped in box b's style, its
// origin at the run's own start, nil when no face draws one. It is cached
// by style and language.
func (e *engine) markSpace(b *box) *typeset.Text {
	k := spaceKey{b.st, b.lang}
	if t, ok := e.paraMarks[k]; ok {
		return t
	}
	var mark *typeset.Text
	if e.fontSize(b.st) > 0 {
		dir := text.LeftToRight
		if b.st.Direction == css.RTL {
			dir = text.RightToLeft
		}
		mp, _, err := e.fonts.Shape(e.ctx, []text.ParagraphRun{{Text: " ", Style: e.textStyle(b.st, b.lang)}}, text.ParagraphOptions{Direction: dir})
		if err != nil {
			e.shapeFailed(err, "paragraph mark", -1)
		} else if mp.Len() > 0 {
			for _, sp := range mp.Line(0, mp.Len(), false).Spans {
				if sp.Text != nil && len(sp.Text.Glyphs) == 1 && sp.Text.Glyphs[0].GID != 0 {
					// The run is drawn from its origin; every mark of the
					// style shares its one glyph.
					t := *sp.Text
					t.Glyphs = []typeset.Glyph{{GID: sp.Text.Glyphs[0].GID, Text: " "}}
					mark = &t
					break
				}
			}
		}
	}
	e.paraMarks[k] = mark
	return mark
}

// markItem returns the item of line l after which a space is written to
// keep its last word apart for a reader that copies or searches the page,
// nil for none. The rule is ours, about readers of the page: a line that
// ends a paragraph or a forced break in a table cell takes the space when
// the cell's inline-start and inline-end padding together are narrower
// than the space's advance. That is the gap a line filling the cell
// leaves before the next cell's text, the neighbour's margins taken as
// the cell's own and no border counted, which only widens it; a wider
// gap already reads as a word break, and the space would cost every table
// for nothing. The space is the one Word writes after a paragraph or a
// break character (ECMA-376 Part 1, 17.3.1.29 and 17.3.3.1): in the
// line's last run, at the pen position past its last glyph, hanging past
// the line, in no part of fitting, alignment, justification or sizing.
// The item is the line's last when that is a glyph run of left-to-right
// text drawn upright; a line that ends with a picture, a tab,
// right-to-left text or no text takes none, nor does an empty line.
//
// # Corpus evidence
//
//   - poi/docx document/Bug66263-table.docx: cells of 0.5-point margins
//     set "SDT Cell 1" ending at 120.56 and "SDT Cell 2" from 121.55; Word
//     writes a space at the pen position after the first, in the run's
//     font and size and in the cell's marked content, where a reader
//     without it joins "1SDT".
//   - litho/docx tables-cell-margins-alignment, footnotes: Word ends every
//     paragraph of a cell, and a line a manual break ends, with one space
//     at its pen position in the size of the paragraph's last text.
func (e *engine) markItem(l *lineBox) *lineItem {
	if !l.mark || l.hangLeft {
		return nil
	}
	for i := len(l.items) - 1; i >= 0; i-- {
		it := l.items[i]
		if it.text == nil && it.atomic == nil && !it.tab {
			// An empty inline box closing at the line's end.
			continue
		}
		if it.text == nil || it.tab || it.rtl || it.word != nil || it.text.Upright || it.text.Invisible || it.box == nil || it.box.hidden {
			return nil
		}
		if l.cellPad >= e.spaceWidth(it.box.st, it.box.lang) {
			return nil
		}
		return it
	}
	return nil
}

// markJoins reports whether the space Word writes after item it is drawn
// in the item's own glyph run ([markedItem]): the mark's face and size are
// the run's, so one text object carries both, as Word writes them.
func (e *engine) markJoins(it *lineItem) bool {
	m := e.markSpace(it.box)
	return m != nil && m.Face == it.text.Face && m.Size == it.text.Size && it.text.Color.A > 0
}

// markedItem returns a copy of the item it whose glyph run ends with the
// mark's space glyph at the pen position past its last glyph; the run's
// positions are unscaled, its advance as laid out.
func markedItem(it *lineItem, mark *typeset.Text) *lineItem {
	t := *it.text
	t.Glyphs = make([]typeset.Glyph, len(it.text.Glyphs), len(it.text.Glyphs)+1)
	copy(t.Glyphs, it.text.Glyphs)
	t.Glyphs = append(t.Glyphs, typeset.Glyph{GID: mark.Glyphs[0].GID, X: float64(it.w / hscale(it.text)), Text: " "})
	c := *it
	c.text = &t
	return &c
}

// wordMark paints the space Word writes after the last item it of line l,
// at the pen position past its last glyph, in the item's structure
// element: a glyph run of its own that draws no ink and no decoration,
// for a mark of another face or size than the item's ([markJoins]).
func (p *painter) wordMark(it *lineItem, l *lineBox, page int) {
	mark := p.e.markSpace(it.box)
	if mark == nil || it.text.Color.A <= 0 {
		return
	}
	c := *mark
	c.Color = it.text.Color
	c.Origin = typeset.Point{X: l.x + it.x + it.w + p.dx, Y: l.y + it.text.Origin.Y + p.dy}
	c.Parent = it.box.elem
	if transposed(p.e.frameOf(it.box)) {
		mirrorRun(&c)
	}
	top, bottom := l.y+it.baseline-it.ascent, l.y+it.baseline+it.descent
	p.emit(it.box, true, &c, top, bottom, page)
}
