package docx

import (
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// maxLineCountBy caps the interval of the line numbers printed. Anti-DoS
// guard, not spec-mandated: it keeps the arithmetic in range; a document
// numbers every line or every fifth or tenth.
const maxLineCountBy = 100_000

// maxLineStart caps the number line numbering starts from. Anti-DoS guard,
// not spec-mandated: it keeps the count within a 32-bit int; a document
// starts from 0 or a page's first line number.
const maxLineStart = 1_000_000_000

// Word stands its line numbers off the text by a quarter of an inch, and
// by an eighth in a section of several columns, when the section states
// no distance (17.6.8 lnNumType distance).
//
// # Corpus evidence
//
//   - litho/docx sections-line-numbering: Word ends the numbers of a
//     section of one column 17.9 points left of the text, of a section
//     of two columns 8.9 points left.
const (
	lineNumberGap        = 18
	lineNumberColumnsGap = 9
)

// lineNumberBox is the width of the box a line number is right-aligned
// in, in points: wider than any number.
const lineNumberBox = 72

// lineNumbering is a section's line numbering (ECMA-376 Part 1, 17.6.8
// lnNumType): every countBy-th line numbered, counting from start + 1,
// restarted on each page, at each section or never, the numbers distance
// points left of the text.
type lineNumbering struct {
	countBy, start int
	distance       float64
	restart        string
	// right sets the numbers right of the text: the section reads right
	// to left (17.6.1 bidi).
	right bool
}

// parseLineNumbering returns the line numbering a section's properties
// sp ask for, nil for none, as for an lnNumType that states no countBy;
// columned reports a section of several columns, whose numbers stand
// closer to the text. Word stores the number the count starts at less
// one: a start of 0, the default, numbers the first line 1. A section
// that reads right to left (17.6.1 bidi) has its numbers right of the
// text.
//
// # Corpus evidence
//
//   - litho/docx sections-line-numbering: a continuous section of start
//     99 continues the count of the section before it, as restart
//     continuous asks, whatever its start.
//   - probe, docx: Word numbers the first line of a section of start 4
//     5, numbers no line of an lnNumType without countBy, stands the
//     numbers of three columns 8.9 points off the text like those of
//     two, and those of a bidi section 18.5 points right of the text.
func parseLineNumbering(sp *ooxml.Element, columned bool) *lineNumbering {
	e := sp.Child(w, "lnNumType")
	if e == nil {
		return nil
	}
	n := &lineNumbering{distance: lineNumberGap, restart: "newPage", right: sp.Child(w, "bidi") != nil && ooxml.Toggle(sp.Child(w, "bidi"))}
	if columned {
		n.distance = lineNumberColumnsGap
	}
	c, ok := ooxml.Int(attrOr(e, "countBy"))
	if !ok || c < 1 {
		// A count absent or of zero numbers no line.
		return nil
	}
	n.countBy = min(c, maxLineCountBy)
	if v, ok := ooxml.Int(attrOr(e, "start")); ok && v > 0 {
		n.start = min(v, maxLineStart)
	}
	if v, ok := ooxml.Twips(attrOr(e, "distance")); ok && v >= 0 {
		n.distance = min(v, measureLift)
	}
	switch r := attrOr(e, "restart"); r {
	case "newSection", "continuous":
		n.restart = r
	}
	return n
}

// countLines marks the paragraph blocks ns, of properties pp, numbered
// when the section being read numbers its lines: the paragraphs of the
// body, outside tables, text boxes, notes and text frames, unless the
// paragraph suppresses its numbers (17.3.1.34 suppressLineNumbers).
//
// # Corpus evidence
//
//   - litho/docx sink-contract: Word numbers every fifth line of the body,
//     headings included, and none of a table's.
//   - litho/docx sections-line-numbering: a paragraph of
//     suppressLineNumbers takes no number and is not counted.
func (d *document) countLines(s *story, pp paraProps, ns []blockNode) {
	if !d.inBody || s.part != d.main || d.nested > 0 || d.framePlaced(pp.framePr) || boolOf(pp.suppressLineNumber) {
		return
	}
	if !d.lineRead || d.lineSect != d.noteSect {
		d.lineSect, d.lineCfg, d.lineRead = d.noteSect, parseLineNumbering(d.noteSect, d.columned), true
	}
	if d.lineCfg == nil {
		return
	}
	if d.numbered == nil {
		d.numbered = map[*layout.Node]*lineNumbering{}
		d.counted = map[*layout.Node]bool{}
	}
	for _, b := range ns {
		d.numbered[b.node], d.counted[b.node] = d.lineCfg, true
	}
}

// lineMark is a line number to print: its text, the line's baseline and
// the left edge of its box, in page coordinates; right sets it
// left-aligned right of the text.
type lineMark struct {
	text         string
	baseline, at float64
	right        bool
}

// linesPlaced numbers the lines the layout placed (LinesPlaced): a count
// that restarts at each page under newPage, at each section under
// newSection, and runs on from the section before under continuous, every
// countBy-th line printed.
func (p *pages) linesPlaced(lines []layout.NumberedLine) {
	p.lineMarks = map[int][]lineMark{}
	var cur *lineNumbering
	n, page := 0, -1
	for _, l := range lines {
		cfg := p.d.numbered[l.Node]
		if cfg == nil {
			continue
		}
		switch {
		case cfg != cur && (cur == nil || cfg.restart != "continuous"):
			n = cfg.start
		case cfg.restart == "newPage" && l.Page != page:
			n = cfg.start
		}
		cur, page = cfg, l.Page
		n++
		if n%cfg.countBy == 0 {
			m := lineMark{text: strconv.Itoa(n), baseline: l.Baseline, at: l.Left - cfg.distance - lineNumberBox}
			if cfg.right {
				m.at, m.right = l.Right+cfg.distance, true
			}
			p.lineMarks[l.Page] = append(p.lineMarks[l.Page], m)
		}
	}
}

// lineNumberNodes returns the boxes of the line numbers of page index,
// right-aligned to their distance from the text, their baselines on their
// lines', in the document's default run properties and the Line Number
// character style (17.6.8: Word formats the numbers in that style).
func (p *pages) lineNumberNodes(index int) []*layout.Node {
	marks := p.lineMarks[index]
	if len(marks) == 0 {
		return nil
	}
	d := p.d
	props := d.styles.defRun
	if id := d.styles.styleByName("line number", "character"); id != "" {
		props = props.merge(new(d.styles.charStyle(id)))
	}
	block := d.blockStyle()
	rs := inlineOf(block)
	d.applyRun(&rs, props, 0)
	asc, desc, _ := d.lineMetrics(&rs)
	st := *block
	st.FontFamilies, st.FontSize, st.FontWeight, st.FontStyle, st.Color = rs.FontFamilies, rs.FontSize, rs.FontWeight, rs.FontStyle, rs.Color
	st.Position = css.Absolute
	st.Width = css.Pts(lineNumberBox)
	st.TextAlign = css.AlignRight
	st.WhiteSpace = css.Nowrap
	st.LineHeight = css.Pts((asc + desc) * rs.FontSize)
	text := d.share(&rs)
	out := make([]*layout.Node, 0, len(marks))
	for _, m := range marks {
		ns := st
		ns.Left = css.Pts(m.at)
		if m.right {
			ns.TextAlign = css.AlignLeft
		}
		ns.Top = css.Pts(m.baseline - float64(asc*rs.FontSize))
		out = append(out, &layout.Node{Kind: layout.Element, Style: d.share(&ns), Children: []*layout.Node{{Kind: layout.Text, Style: text, Text: m.text}}})
	}
	return out
}
