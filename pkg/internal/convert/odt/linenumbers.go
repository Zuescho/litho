package odt

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxLineIncrement caps the interval of the line numbers printed and the
// number a paragraph restarts them at. Anti-DoS guard, not spec-mandated:
// it keeps the arithmetic in range; a document numbers every line or
// every fifth.
const maxLineIncrement = 1_000_000

// lineNumberBox is the width of the box a line number is aligned in, in
// points: wider than any number.
const lineNumberBox = 72

// Writer's line numbering defaults where the configuration states none:
// every fifth line, half a centimetre from the text.
const (
	defaultLineIncrement = 5
	defaultLineOffset    = 0.5 / 2.54 * 72
)

// lineNumbers is the line numbering of a document (ODF 1.3, Part 3,
// 16.29 text:linenumbering-configuration): every increment-th line of
// the body's paragraphs numbered in format, offset points beside the
// text on the side position names, the count restarted on each page when
// restartPage is set; empty lines count when countEmpty is set.
type lineNumbers struct {
	increment               int
	offset                  float64
	position, format, style string
	restartPage, countEmpty bool
	off, empty              map[*layout.Node]bool
	restart                 map[*layout.Node]int
	counted                 map[*layout.Node]bool
	marks                   map[int][]lineMark
}

// lineMark is a line number to print: its text, the line's baseline and
// the left edge of its box, in page coordinates.
type lineMark struct {
	text           string
	baseline, left float64
	right          bool
}

// readLineNumbers returns the line numbering the configuration lc sets,
// nil when it numbers no line. The lines of text frames are not counted
// and no separator is printed between the numbers: a configuration that
// asks for either is warned of.
func (b *builder) readLineNumbers(lc *odf.Element) *lineNumbers {
	if lc.A(odf.NSText, "number-lines") != "true" {
		return nil
	}
	if lc.A(odf.NSText, "count-in-text-boxes") == "true" || lc.Child(odf.NSText, "linenumbering-separator").TextContent() != "" {
		b.warn("line-numbering", warn.ContentUnsupported, warn.Approximated, "line numbers leave out the lines of text frames and the separators between numbers")
	}
	n := &lineNumbers{
		increment: defaultLineIncrement, offset: defaultLineOffset, position: "left", format: "1",
		restartPage: lc.A(odf.NSText, "restart-on-page") == "true",
		countEmpty:  lc.A(odf.NSText, "count-empty-lines") != "false",
		style:       lc.A(odf.NSText, "style-name"),
		off:         map[*layout.Node]bool{}, empty: map[*layout.Node]bool{}, restart: map[*layout.Node]int{},
	}
	if v, err := intconv.Atoi(lc.A(odf.NSText, "increment")); err == nil && v >= 1 {
		n.increment = min(v, maxLineIncrement)
	}
	if v, ok := odf.Length(lc.A(odf.NSText, "offset")); ok && v >= 0 {
		n.offset = min(v, lineNumberBox)
	}
	if f := lc.A(odf.NSStyle, "num-format"); f != "" {
		n.format = f
	}
	switch p := lc.A(odf.NSText, "number-position"); p {
	case "right", "inner", "outer":
		n.position = p
	}
	return n
}

// noteParagraph records what the paragraph n of style name says of its
// lines: text:number-lines false leaves them out, text:line-number
// restarts the count at its first line (ODF 1.3, Part 3, 20.344, 20.343),
// and an empty paragraph's line counts only when the configuration counts
// empty lines.
func (b *builder) noteParagraph(n *layout.Node, name string, empty bool) {
	ln := b.lines
	if ln == nil || b.hf != nil {
		return
	}
	p := b.styles.Resolve(b.scope, odf.FamilyParagraph, name, odf.ParagraphProps)
	if p.Get("text:number-lines") == "false" || empty && !ln.countEmpty {
		ln.off[n] = true
		return
	}
	if v, err := intconv.Atoi(p.Get("text:line-number")); err == nil && v >= 1 {
		ln.restart[n] = min(v, maxLineIncrement)
	}
}

// countLines marks the paragraphs of the body root numbered: those of
// the text, its lists and sections, not those of tables, frames and
// notes, which Writer leaves out.
//
// # Corpus evidence
//
//   - probe, odt: Writer numbers a heading, the lines of a paragraph, an
//     empty paragraph and a list item, and none of a table's, of a text
//     frame's, of a note's or of a header's.
func (b *builder) countLines(root *layout.Node) {
	ln := b.lines
	ln.counted = map[*layout.Node]bool{}
	for _, n := range bodyBlocks(root) {
		if !ln.off[n] {
			ln.counted[n] = true
		}
	}
}

// linesPlaced numbers the lines the layout placed (LinesPlaced): the count
// runs through the document, restarts on each page under restart-on-page
// and at a paragraph's text:line-number, and every increment-th line is
// printed.
func (f *pageFlow) linesPlaced(lines []layout.NumberedLine) {
	ln := f.b.lines
	ln.marks = map[int][]lineMark{}
	n, page := 0, -1
	var para *layout.Node
	for _, l := range lines {
		if ln.restartPage && l.Page != page {
			n = 0
		}
		if l.Node != para {
			if v, ok := ln.restart[l.Node]; ok {
				n = v - 1
			}
		}
		para, page = l.Node, l.Page
		n++
		if n%ln.increment != 0 {
			continue
		}
		right := ln.position == "right" || ln.position == "inner" && l.Page%2 == 1 || ln.position == "outer" && l.Page%2 == 0
		m := lineMark{text: formatNumber(n, ln.format), baseline: l.Baseline, right: right, left: l.Left - ln.offset - lineNumberBox}
		if right {
			m.left = l.Right + ln.offset
		}
		ln.marks[l.Page] = append(ln.marks[l.Page], m)
	}
}

// lineNumberNodes returns the boxes of the line numbers of page index,
// aligned to their offset from the text, their baselines on their lines',
// in the default paragraph style's text properties and the
// configuration's character style.
func (f *pageFlow) lineNumberNodes(index int) []*layout.Node {
	ln := f.b.lines
	if ln == nil || len(ln.marks[index]) == 0 {
		return nil
	}
	b := f.b
	t := b.paraText("Standard")
	if ln.style != "" {
		t = b.spanText(t, ln.style)
	}
	asc, desc := b.faceMetrics(t)
	var out []*layout.Node
	for _, m := range ln.marks[index] {
		st := baseStyle()
		st.Display = css.Block
		applyText(st, t, false)
		st.Position = css.Absolute
		st.Width = css.Pts(lineNumberBox)
		st.TextAlign = css.AlignRight
		if m.right {
			st.TextAlign = css.AlignLeft
		}
		st.WhiteSpace = css.Nowrap
		st.LineHeight = css.Pts((asc + desc) * st.FontSize)
		st.Left = css.Pts(m.left)
		st.Top = css.Pts(m.baseline - float64(asc*st.FontSize))
		out = append(out, &layout.Node{Kind: layout.Element, Style: st, Children: []*layout.Node{b.run(m.text, t)}})
	}
	return out
}
