package docx

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// story is one flow of text being built: the body, a header or footer, a
// note. It carries what spans paragraphs: the complex fields open and a
// page break deferred to the next paragraph.
type story struct {
	// part is the part the story's relationships resolve against.
	part string
	// fields gives the values of the page fields in a header or footer,
	// nil in the body, where they show their cached result.
	fields *fieldValues
	// open is the stack of complex fields being read (17.16.18).
	open []*field
	// breakNext defers a page break that ended a paragraph to the next
	// one, as LibreOffice imports it; breakColumn says it was a column
	// break.
	breakNext, breakColumn bool
	// stray holds the breaks met outside a run since the last paragraph,
	// which the next paragraph opens with ([withLeadingBreaks]).
	stray []*ooxml.Element
	// note is the note a footnoteRef or endnoteRef run inside a note body
	// numbers, "" outside one.
	note string
	// noteID is the anchor ID the note's footnoteRef or endnoteRef run
	// takes, noteBack the link back to its call; noteRef records that the
	// run was met.
	noteID, noteBack string
	noteRef          bool
	// noteTexts collects the text nodes of the note's number its
	// footnoteRef runs draw, which a footnote numbered per page rewrites
	// ([document.renumberNotes]).
	noteTexts []*layout.Node
}

// fieldValues are the page fields of one page (17.16.5: PAGE and
// NUMPAGES): the page's number, the page count, and the section's page
// number format; sectionPages the pages of the page's section
// (17.16.5.53 SECTIONPAGES). sheet is the page's 1-based place in the
// document, which
// STYLEREF searches from (17.16.5.59), 0 while a header is measured.
type fieldValues struct {
	page, pages, sheet, sectionPages int
	format                           string
}

// cond is what a table style's conditional formatting adds to the
// paragraphs of a cell (17.7.6), nil outside tables.
type cond struct {
	ppr paraProps
	rpr runProps
}

// paraInfo is what the post-pass over a container's paragraphs needs.
type paraInfo struct {
	style             string
	before, after     float64
	contextual        bool
	borders           map[string]*borderSpec
	indLeft, indRight float64
	// autoBefore and autoAfter mark spacing Word sizes itself
	// (17.3.1.33 beforeAutospacing, afterAutospacing), and list the
	// numbering instance the paragraph is an item of, nil for none: see
	// [document.finish].
	autoBefore, autoAfter bool
	list                  *numInstance
	// fromPara is the drawings of the paragraph positioned from its top,
	// which [document.finish] measures from above its space before.
	fromPara []*layout.Node
	// frame is the properties of the text frame of the body the paragraph
	// belongs to, nil for none ([document.placeFrame]), and textDir the
	// paragraph's text direction (17.3.1.41).
	frame   *ooxml.Element
	textDir string
	// shaded marks a paragraph of a shading (17.3.1.31 shd).
	shaded bool
}

// blockNode is a block-level node with the paragraph data the post-pass
// reads, nil info for a table or anything else.
type blockNode struct {
	node *layout.Node
	info *paraInfo
	// frame holds the paragraphs of the text frame node places, nil for
	// any other block.
	frame *frameGroup
}

// blocks builds the block-level content of a container element (w:body,
// w:tc, w:hdr, w:txbxContent, w:footnote...): paragraphs, tables and the
// content controls and revisions wrapping them.
func (d *document) blocks(s *story, c *cond, parent *ooxml.Element, depth int) []blockNode {
	var out []blockNode
	d.blocksInto(s, c, parent, depth, &out)
	return out
}

// blocksInto appends the block-level content of parent to out. A page
// break that ends a paragraph moves the block after it, a table as a
// paragraph (17.3.3.1 br type page).
//
// # Corpus evidence
//
//   - poi/docx integration/stress003.docx: a paragraph holding only a
//     page break, then a table: Word prints the table at the top of the
//     next page (its 17th), and every page after it starts a block later
//     than a conversion that keeps the table on the page of the break.
func (d *document) blocksInto(s *story, c *cond, parent *ooxml.Element, depth int, out *[]blockNode) {
	if depth > maxNesting {
		d.warn(warn.LimitReached, warn.Omitted, "content nested too deep is left out")
		return
	}
	kids := mergeDeleted(parent.Kids())
	if d.opts.DerivedAltText {
		d.markCaptions(kids)
	}
	for i, e := range kids {
		if e.Space != w || d.ctx.Err() != nil {
			continue
		}
		switch e.Local {
		case "p":
			pc := c
			if c != nil && endsDeleted(kids, i) {
				pc = nil
			}
			if d.tocHere(s) && d.tocBlock(s, pc, e, depth, out) {
				continue
			}
			for _, b := range d.paragraph(s, pc, e, depth) {
				d.addBlock(out, b)
			}
		case "tbl":
			if d.tocHere(s) && d.toc.open != nil {
				// A table inside a table of contents' stored result goes
				// with it.
				continue
			}
			if s.breakNext && d.inCell == 0 {
				// A page break ending the paragraph before moves the table,
				// which would otherwise hand it to its first cell's
				// paragraph, where it moves nothing.
				d.breakBlock(out, s.breakColumn)
				s.breakNext, s.breakColumn = false, false
			}
			n := d.table(s, e, depth+1)
			if n != nil {
				d.addTable(out, blockNode{node: n}, e)
			}
		case "sdt":
			d.blocksInto(s, c, e.Child(w, "sdtContent"), depth+1, out)
		case "customXml", "ins", "moveTo", "smartTag":
			d.blocksInto(s, c, e, depth+1, out)
		case "altChunk":
			d.altChunk(s, c, e, depth, out)
		case "commentRangeStart", "commentRangeEnd":
			// A range marker between paragraphs: the next paragraph opens
			// the range, or the last one closed it.
			if d.comments != nil && e.Local == "commentRangeStart" {
				d.comments.start(attrOr(e, "id"), nil)
			} else if d.comments != nil {
				d.comments.end(attrOr(e, "id"), nil)
			}
		case "br":
			// A break outside a run, which the schema does not allow: the
			// next paragraph opens with it ([withLeadingBreaks]).
			if len(s.stray) < maxStrayBreaks {
				s.stray = append(s.stray, e)
			}
		}
	}
}

// endsDeleted reports a paragraph kids[i] of a cell whose mark a tracked
// deletion removes and that no paragraph follows in the cell, so it has
// none to join ([mergeDeleted]): Word prints it without the table style's
// properties, as a paragraph outside the table.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/TC-table-DnD-move.docx: the rows of a
//     table of Table Grid (no space after, single lines) whose cells'
//     text and marks were moved away print 23 points tall, an empty line
//     of the document's defaults (8 points after, lines 1.08 times their
//     height) and the border, where the rows the text moved to are 14.
func endsDeleted(kids []*ooxml.Element, i int) bool {
	return markDeleted(kids[i]) && !slices.ContainsFunc(kids[i+1:], func(k *ooxml.Element) bool { return k.Is(w, "p") })
}

// maxStrayBreaks caps the breaks outside a run one paragraph takes in.
// Anti-DoS guard, not spec-mandated: such breaks are a producer's slip,
// a few in a row.
const maxStrayBreaks = 64

// withLeadingBreaks returns a copy of the paragraph p that opens with the
// breaks brs, met outside any run before it, in a run of their own after
// its properties, and whose own breaks outside a run stand in runs of
// their own where they are. The schema allows w:br only in a run
// (17.3.3.1); Word reads one between paragraphs, or between a cell's
// start and its first paragraph, as a break of the paragraph that
// follows, and one among a paragraph's runs as a break there: a text
// wrapping break moves the text after it a line down, and a page break
// before an empty paragraph leaves that paragraph's line on the page it
// ends.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlimport/tdf108714.docx: a page break between
//     a paragraph and an empty one, then a paragraph of text, prints the
//     text at the top of the next page; a text wrapping break between a
//     paragraph and a table, two at the start of its cell and one before
//     its paragraph's run print the cell's text four lines (67.9 points)
//     below where a paragraph after the first would start.
func withLeadingBreaks(p *ooxml.Element, brs []*ooxml.Element) *ooxml.Element {
	kids := make([]*ooxml.Element, 0, len(p.Children)+1)
	at := 0
	if len(p.Children) > 0 && p.Children[0].Is(w, "pPr") {
		kids = append(kids, p.Children[0])
		at = 1
	}
	if len(brs) > 0 {
		kids = append(kids, &ooxml.Element{Space: w, Local: "r", Children: brs})
	}
	for _, c := range p.Children[at:] {
		if c.Is(w, "br") {
			c = &ooxml.Element{Space: w, Local: "r", Children: []*ooxml.Element{c}}
		}
		kids = append(kids, c)
	}
	return &ooxml.Element{Space: p.Space, Local: p.Local, Attrs: p.Attrs, Children: kids}
}

// addBlock appends the block b to out: a paragraph of a text frame of the
// body joins the frame that ends out when their properties are the same
// (17.3.1.11), or starts a new frame, placed by [document.placeFrame].
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf124423.docx: Word draws the border of a
//     frame of two empty paragraphs and no width as wide as the column
//     from the frame's x, and that of a frame of one empty paragraph a few
//     points wide.
//   - libreoffice/docx layout/tdf135035.docx: in a section of three
//     columns, a frame of two empty paragraphs is as wide as a column, and
//     the one word of a frame of one paragraph breaks at the column's
//     width.
func (d *document) addBlock(out *[]blockNode, b blockNode) {
	if b.info == nil || b.info.frame == nil {
		*out = append(*out, b)
		return
	}
	if n := len(*out); n > 0 {
		if g := (*out)[n-1].frame; g != nil && sameFrame(g.pr, b.info.frame) {
			g.members = append(g.members, b)
			if st := (*out)[n-1].node.Style; st.Width.Kind != css.Points && d.page != nil {
				// A frame of several paragraphs without a width is as
				// wide as its column.
				st.Width = css.Pts(d.page.columnWidth())
			}
			return
		}
	}
	*out = append(*out, blockNode{node: d.placeFrame(b.info.frame, b.info.textDir), frame: &frameGroup{pr: b.info.frame, members: []blockNode{b}}})
}

// addTable appends the table b, built from tbl, to out: a table whose
// first cell's first paragraph has the properties of the text frame that
// ends out is part of that frame, as Word prints it (17.3.1.11).
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo60957-2.docx: Word prints a table
//     whose cell paragraph repeats the frame properties of the paragraphs
//     before and after it inside their frame, between them.
func (d *document) addTable(out *[]blockNode, b blockNode, tbl *ooxml.Element) {
	if n := len(*out); n > 0 {
		f := tbl.Child(w, "tr").Child(w, "tc").Child(w, "p").Child(w, "pPr").Child(w, "framePr")
		if g := (*out)[n-1].frame; g != nil && sameFrame(g.pr, f) {
			g.members = append(g.members, b)
			return
		}
	}
	*out = append(*out, b)
}

// breakClear returns the style of a text wrapping break, w:br of type
// textWrapping, whose w:clear is clear (ECMA-376 Part 1, 17.3.3.1 and
// 17.18.3 ST_BrClear): the line after it starts below the floating
// objects on the side it names, left, right or both for all; st itself
// for none.
//
// # Corpus evidence
//
//   - litho/docx breaks-symbols: Word starts the line after a break of
//     clear left, and of clear all, below the picture floating at the left
//     of the text before it.
func (d *document) breakClear(st *css.Style, clear string) *css.Style {
	var c css.Clear
	switch clear {
	case "left":
		c = css.ClearLeft
	case "right":
		c = css.ClearRight
	case "all":
		c = css.ClearBoth
	default:
		return st
	}
	cs := *st
	cs.Clear = c
	return d.share(&cs)
}

// maxNesting caps the nesting of tables, content controls and text boxes
// the converter follows. Anti-DoS guard, not spec-mandated: well under
// [ooxml.MaxDepth], and Word nests tables at most a few levels.
const maxNesting = 64

// finish applies what depends on neighbouring paragraphs: the spacing
// between them, the larger of the space after one and before the next as
// Word spaces paragraphs (which the margins collapsing gives), or their
// sum in a document that sets doNotUseHTMLParagraphAutoSpacing (ECMA-376
// Part 1, 17.15.3; Part 4 states only the automatic spacing it
// fixes), the contextual spacing that drops it between paragraphs of one
// style (17.3.1.9), and the borders paragraphs with the same borders
// share (17.3.1.24: the group draws one box, the between border inside
// it).
//
// Automatic spacing follows Word where it departs from the 14 points
// [spacingOf] gives (17.3.1.33 leaves the amount to the application, as
// HTML would space the paragraph): none before the first paragraph of the
// document or of a table cell, which flowStart marks, and none between two
// items of one list, as HTML gives a list item no margin.
//
// The paragraphs' styles are shared: a paragraph whose spacing or borders
// its neighbours change takes a changed copy, shared in turn.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo71834.docx: Word sets the first line
//     of the document, a list item spaced automatically, on the top margin,
//     and every later line 14 points higher than with the space.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/ParaPr/paraspace.docx:
//     the same for a first paragraph outside a list.
//   - libreoffice/docx layout/tdf117982.docx: the first paragraph of a
//     cell, spaced automatically, starts at the cell's top.
//   - poi/docx document/delins.docx: the items of one list, spaced
//     automatically, follow each other at their line pitch, 13.75 points
//     of Times New Roman 10; 14 points more separate the last item of a
//     list from the next paragraph or the first item of another list.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/complexDocx/complexity_-_part_2.docx,
//     which sets doNotUseHTMLParagraphAutoSpacing: Word sets a Heading 1
//     of 6 points before 12 points below a Text paragraph of 6 points
//     after.
//   - probe, docx: spacing-html-off.docx (no compatibility mode) and
//     spacing-html-off-mode15.docx (mode 15), printed by Word for the
//     web, both under doNotUseHTMLParagraphAutoSpacing: 30 points
//     between a paragraph of 12 after and one of 18 before, 12 between
//     6 after and 6 before; spacing-html-on.docx, without the setting,
//     18 and 6.
func (d *document) finish(bs []blockNode, flowStart bool) []*layout.Node {
	out := make([]*layout.Node, 0, len(bs))
	var list *layout.Node
	// filled is the space after the paragraph before that its shading
	// fills, and joined marks a paragraph before whose shading runs on
	// into this one's ([shadedGap]).
	filled, joined := 0.0, false
	// prevAfter is the space after the paragraph before kept as its
	// margin.
	prevAfter := 0.0
	for i, b := range bs {
		if b.frame != nil {
			// A frame's paragraphs start a flow of their own.
			b.node.Children = d.finish(b.frame.members, true)
		}
		// Consecutive list items share an L structure element (ISO
		// 32000-1, 14.8.4.3.3), a block with no box of its own.
		switch {
		case b.node.Role != "LI":
			list = nil
			out = append(out, b.node)
		case list == nil:
			// The list's numbering is its first item's ([document.number]
			// leaves it on the item).
			ls := listOf(b.node.Style)
			list = &layout.Node{Kind: layout.Element, Style: d.share(&ls), Role: "L", Numbering: b.node.Numbering, Children: []*layout.Node{b.node}}
			out = append(out, list)
		default:
			list.Children = append(list.Children, b.node)
		}
		info := b.info
		if info == nil {
			filled, prevAfter, joined = 0, 0, false
			continue
		}
		var prev, next *paraInfo
		if i > 0 {
			prev = bs[i-1].info
		}
		if i+1 < len(bs) {
			next = bs[i+1].info
		}
		before, after := info.before, info.after
		if info.autoBefore && (i == 0 && flowStart || prev != nil && sameList(prev, info)) {
			before = 0
		}
		if info.autoAfter && next != nil && sameList(info, next) {
			after = 0
		}
		if info.contextual && prev != nil && prev.style == info.style {
			before = 0
		}
		if info.contextual && next != nil && next.style == info.style {
			after = 0
		}
		// Two paragraphs a forced break parts share no spacing: the
		// layout drops the margin before the break and keeps the one
		// after it.
		parted := forcedBreak(b.node)
		// The space after a paragraph whose shading fills it is its
		// padding, and the next paragraph's space before keeps only what
		// passes it, as its own padding, so that the two still space the
		// paragraphs by the larger of them.
		if d.settings.addSpacing && prev != nil && !parted {
			// The margins collapse to the larger: the space after the
			// paragraph before, kept as its margin or its padding, is
			// added to this one's space before.
			before += prevAfter + filled
		}
		before = max(before-filled, 0)
		d.measureFromTop(info.fromPara, before)
		// The part of the space before past the shading above is
		// painted in this paragraph's.
		lead := 0.0
		if joined {
			lead, before = before, 0
		}
		fill := 0.0
		joined = shadedGap(info, next) && !forcedBreak(bs[i+1].node)
		if joined {
			fill, after = after, 0
		}
		filled, prevAfter = fill, after
		st := *b.node.Style
		st.Margin[css.Top], st.Margin[css.Bottom] = css.Pts(before), css.Pts(after)
		if len(info.borders) > 0 {
			if prev != nil && sameBorders(prev, info) {
				st.Border[css.Top] = css.Border{}
				if b := info.borders["between"]; b != nil {
					st.Border[css.Top] = b.Border
				}
				st.Padding[css.Top] = css.Pts(0)
			}
			if next != nil && sameBorders(info, next) {
				st.Border[css.Bottom] = css.Border{}
				st.Padding[css.Bottom] = css.Pts(0)
			}
		}
		if lead > 0 {
			st.Padding[css.Top] = css.Pts(st.Padding[css.Top].Value + lead)
		}
		if fill > 0 {
			st.Padding[css.Bottom] = css.Pts(st.Padding[css.Bottom].Value + fill)
		}
		if st.Margin != b.node.Style.Margin || st.Border != b.node.Style.Border || st.Padding != b.node.Style.Padding {
			b.node.Style = d.share(&st)
		}
	}
	return out
}

// forcedBreak reports a block whose break-before forces a page or a
// column break (CSS Fragmentation 3, 3.1): a page break, a paragraph's
// pageBreakBefore, a column break.
func forcedBreak(n *layout.Node) bool {
	if n == nil || n.Style == nil {
		return false
	}
	switch n.Style.BreakBefore {
	case css.Page, css.LeftPage, css.RightPage, css.Column:
		return true
	case css.BreakAuto, css.BreakAvoid, css.BreakAvoidPage, css.BreakAvoidColumn:
	}
	return false
}

// shadedGap reports a shaded paragraph a whose shading fills the space
// down to the next paragraph b: Word paints the shading of a paragraph
// followed by another shaded one over its space after, and the shading
// of b over the part of b's space before that passes it, so that
// consecutive shaded paragraphs read as one band. Shaded paragraphs of
// one border group ([sameBorders]) share their band the same way; a
// paragraph of borders of its own keeps its shading inside them, and
// [document.finish] fills nothing across a forced break.
//
// # Corpus evidence
//
//   - litho/docx para-borders-shading: Word paints the shading of each of
//     sixteen consecutive shaded paragraphs, spaced 8 points after, from
//     the top of its first line to the top of the next one's, whatever
//     their colours and patterns; the last one's ends 4.25 points under
//     its text, where its space after begins.
//   - probe, docx: shading-bands.docx, printed by Word for the web: a
//     blue paragraph of 8 points after followed by a green one of 20
//     before paints blue over the first 8 points and green over the 12
//     past them; two shaded paragraphs of the same top and bottom
//     borders draw one box shaded through the 8 points between them; a
//     shaded paragraph followed by a plain one, or by a bordered one,
//     paints neither space.
func shadedGap(a, b *paraInfo) bool {
	if !a.shaded || b == nil || !b.shaded || b.frame != a.frame {
		return false
	}
	if len(a.borders) == 0 && len(b.borders) == 0 {
		return true
	}
	return len(a.borders) > 0 && sameBorders(a, b)
}

// sameList reports two paragraphs that are items of one list, one
// numbering instance (17.9.15).
func sameList(a, b *paraInfo) bool {
	return a.list != nil && a.list == b.list
}

// listOf returns the style of the block grouping list items styled like
// item: their inherited text properties and no box of its own.
func listOf(item *css.Style) css.Style {
	st := inlineOf(item)
	st.Display = css.Block
	st.TabStops = nil
	return st
}

// sameBorders reports two paragraphs that share their border group: the
// same borders, their ST_Border values included, and indents (17.3.1.24:
// identical border settings), whatever CSS style each value draws in.
//
// # Corpus evidence
//
//   - litho/docx para-borders-shading: Word draws the adjacent paragraphs
//     bordered single and thick, both 1.5 points, as two boxes 8 points
//     apart, their spacing, and so the dashed, dotDash and dotDotDash
//     ones.
func sameBorders(a, b *paraInfo) bool {
	if len(a.borders) != len(b.borders) || a.indLeft != b.indLeft || a.indRight != b.indRight {
		return false
	}
	for k, v := range a.borders {
		o := b.borders[k]
		if o == nil || *o != *v {
			return false
		}
	}
	return true
}

// resolvedPara is a paragraph's properties after the style hierarchy:
// document defaults, table style, paragraph style, numbering, direct
// formatting (17.7.2).
type resolvedPara struct {
	pp      paraProps
	run     runProps // the run properties the paragraph's runs start from
	mark    runProps // the paragraph mark's, for empty lines and labels
	styleID string
	num     *numInstance
	ilvl    int
}

// resolvePara resolves the properties of a paragraph with direct
// properties direct inside the conditional formatting c.
func (d *document) resolvePara(direct *paraProps, c *cond) resolvedPara {
	ss := d.styles
	styleID := direct.style
	if st, ok := ss.byID[styleID]; !ok || st.typ != "paragraph" {
		styleID = ss.defaultPara
	}
	sp, sr := ss.paraStyle(styleID)
	pp := ss.defPara
	run := ss.defRun
	if c != nil {
		pp = pp.merge(&c.ppr)
		run = run.merge(&c.rpr)
	}
	pp = pp.merge(&sp)
	run = run.merge(&sr)
	rp := resolvedPara{styleID: styleID}
	// The numbering a paragraph names directly, else its style's.
	numID, ilvl := sp.numID, sp.ilvl
	if direct.numID != nil {
		numID = direct.numID
	}
	if direct.ilvl != nil {
		ilvl = direct.ilvl
	}
	if numID != nil && *numID != 0 {
		if ni := d.instance(*numID); ni != nil {
			rp.num = ni
			if ilvl != nil {
				rp.ilvl = *ilvl
			}
			pp = pp.merge(ni.levelOf(rp.ilvl).ppr)
		}
	}
	pp = pp.merge(direct)
	// An indent in character units counts the characters of the
	// section's document grid ([charGrid]).
	if u := d.charGrid.char; u > 0 {
		for _, f := range []struct{ dst, hund **float64 }{{&pp.indLeft, &pp.leftChars}, {&pp.indRight, &pp.rightChars}, {&pp.firstLine, &pp.firstChars}} {
			if *f.hund != nil {
				*f.dst = new(float64(**f.hund*u) / 100)
			}
		}
	}
	// A spacing in lines counts the lines of the section's document grid
	// ([spacingLines]).
	if d.linePitch > 0 {
		for _, f := range []struct{ dst, lines **float64 }{{&pp.before, &pp.beforeLines}, {&pp.after, &pp.afterLines}} {
			if *f.lines != nil {
				*f.dst = new(spacingLines(**f.lines, d.linePitch))
			}
		}
	}
	rp.pp = pp
	rp.run = run
	rp.mark = run.merge(pp.mark)
	if rp.mark.style != "" {
		rp.mark = run.merge(new(ss.charStyle(rp.mark.style))).merge(pp.mark)
	}
	return rp
}

// paragraph builds a w:p: one block per piece its page breaks cut it into
// (a page break inside a paragraph splits it, as LibreOffice imports it),
// numbered as a list item when its numbering says so.
//
// # Corpus evidence
//
//   - libreoffice/docx layout/fdo48718-1.docx: the paragraph of a logo
//     positioned in front of the text keeps its empty line.
func (d *document) paragraph(s *story, c *cond, p *ooxml.Element, depth int) []blockNode {
	if len(s.stray) > 0 || p.Child(w, "br") != nil {
		p = withLeadingBreaks(p, s.stray)
		s.stray = nil
	}
	d.holdNodes(paraNodeCost)
	direct := d.parseParaProps(p.Child(w, "pPr"))
	rp := d.resolvePara(direct, c)
	pp := rp.pp
	if pp.mark != nil && boolOf(pp.mark.vanish) && len(p.Children) <= 1 {
		// A hidden paragraph mark on an empty paragraph hides it.
		return nil
	}
	if pp.shading != nil {
		under := d.under
		d.under = pp.shading
		defer func() { d.under = under }()
	}
	base, lineMult := d.paraStyle(pp, rp.mark)
	// st is the paragraph's style before what each piece changes: its runs
	// derive theirs from it.
	st := d.share(&base)
	sink := &inlineSink{para: st}
	if d.comments != nil {
		d.comments.resume(sink)
	}
	d.revisions.bound(p, st, sink, true)
	outer := d.fromPara
	d.fromPara = nil
	d.fitTexts(rp, st, lineMult, p)
	d.inlines(s, rp, st, lineMult, p, sink, depth)
	fromPara := d.fromPara
	d.fromPara = outer
	d.revisions.bound(p, st, sink, false)
	segs := sink.finish()
	var out []blockNode
	tocRecorded := false
	breaksOnly := true
	for _, seg := range segs {
		if len(seg.nodes) > 0 || seg.id != "" {
			breaksOnly = false
		}
	}
	for i, seg := range segs {
		if len(segs) > 1 && len(seg.nodes) == 0 && seg.id == "" {
			if i == len(segs)-1 {
				// A page break ending the paragraph moves the next one.
				s.breakNext, s.breakColumn = true, seg.column
				break
			}
			if i == 0 && !s.breakNext && !breaksOnly {
				// Nor does a page break opening it leave an empty line,
				// unless a break before it already moves it or the
				// paragraph holds nothing else: then it keeps its empty
				// line.
				continue
			}
		}
		// The piece's style is built here and shared once the piece is
		// made: n holds it from then on.
		bst := *st
		pst := &bst
		n := &layout.Node{Kind: layout.Element, Role: "P", ID: seg.id}
		// A hard page break drops the space before the text it moves, as
		// LibreOffice lays DOCX documents out.
		hardBreak := i > 0 || s.breakNext
		column := i > 0 && seg.column || i == 0 && s.breakNext && s.breakColumn
		switch {
		case hardBreak && i == 0 && d.framePlaced(pp.framePr):
			// A break before a paragraph of a text frame moves the frame:
			// an empty block before it carries the break, which Word
			// prints on the page or in the column the break opens, where
			// a break inside the frame's float would move nothing.
			d.breakBlock(&out, column)
		case hardBreak && column:
			// A column break is a page break in a section of one column
			// (17.18.3 ST_BrType column); the section's properties, at its
			// end, say which.
			d.columnBreaks = append(d.columnBreaks, n)
		case hardBreak:
			pst.BreakBefore = css.Page
		}
		if boolOf(pp.pageBreakBefore) {
			pst.BreakBefore = css.Page
		}
		s.breakNext, s.breakColumn = false, false
		if i == 0 && rp.num != nil {
			d.number(n, pst, rp, st)
		}
		if i == 0 {
			d.recordStyleRef(s, n, rp.styleID)
		}
		if d.toc != nil && !tocRecorded {
			// A table of contents points at the first piece built.
			d.recordTOCSource(s, n, rp, direct, p)
			tocRecorded = true
		}
		kids := d.directionRows(seg.nodes, sink, st)
		if !hasLine(kids) {
			// An empty paragraph keeps one line, as tall as its mark's text
			// would be, spaced as its lines are, and draws nothing a
			// reader would extract: a line break in the mark's font. One
			// holding only floating or positioned drawings keeps its line
			// too, as Writer gives every paragraph one.
			ms := inlineOf(pst)
			d.applyRun(&ms, rp.mark, lineMult)
			pst.FontFamilies, pst.FontSize, pst.FontWeight, pst.FontStyle = ms.FontFamilies, ms.FontSize, ms.FontWeight, ms.FontStyle
			kids = append(kids, &layout.Node{Kind: layout.LineBreak, Style: d.share(&ms)})
		} else if i == len(segs)-1 && endsWithBreak(kids) {
			// A line break ending the paragraph leaves the mark a line of
			// its own, as Word prints it (17.3.3.1 br), where a CSS line
			// break ends the last line.
			ms := inlineOf(pst)
			d.applyRun(&ms, rp.mark, lineMult)
			kids = append(kids, &layout.Node{Kind: layout.LineBreak, Style: d.share(&ms)})
		}
		n.Children = kids
		if sink.positioned {
			pst.Position = css.Relative
		}
		if pp.outline != nil && *pp.outline < 9 {
			lvl := *pp.outline
			if lvl < 6 {
				n.Role = "H" + strconv.Itoa(lvl+1)
			}
			if n.ID == "" {
				n.ID = d.newID("h")
			}
			d.headings = append(d.headings, heading{node: n, level: lvl + 1})
		}
		d.frame(n, pst, pp)
		info := &paraInfo{style: rp.styleID, contextual: boolOf(pp.contextual), borders: pp.borders, shaded: pp.shading != nil}
		if d.settings.addSpacing {
			// doNotUseHTMLParagraphAutoSpacing turns automatic spacing
			// off: the paragraph keeps the spacing it states
			// ([spacingOf]).
			pp.beforeAuto, pp.afterAuto = nil, nil
		}
		info.before, info.after = spacingOf(pp)
		info.autoBefore, info.autoAfter, info.list = boolOf(pp.beforeAuto), boolOf(pp.afterAuto), rp.num
		if d.framePlaced(pp.framePr) {
			info.frame, info.textDir = pp.framePr, pp.textDir
		}
		info.fromPara = holding(seg.nodes, fromPara)
		if hardBreak {
			info.before = 0
		}
		// The spacing between paragraphs alone, which [document.finish]
		// changes where its neighbours ask it to.
		pst.Margin[css.Top], pst.Margin[css.Bottom] = css.Pts(info.before), css.Pts(info.after)
		n.Style = d.share(pst)
		if pp.indLeft != nil {
			info.indLeft = *pp.indLeft
		}
		if pp.indRight != nil {
			info.indRight = *pp.indRight
		}
		out = append(out, blockNode{node: n, info: info})
	}
	d.countLines(s, pp, out)
	return out
}

// breakBlock appends to out an empty block that a page break, or a column
// break when column is set, moves (17.18.3 ST_BrType).
func (d *document) breakBlock(out *[]blockNode, column bool) {
	cs := d.blockOf()
	n := &layout.Node{Kind: layout.Element}
	if column {
		d.columnBreaks = append(d.columnBreaks, n)
	} else {
		cs.BreakBefore = css.Page
	}
	n.Style = d.share(&cs)
	*out = append(*out, blockNode{node: n})
}

// measureFromTop moves the drawings ns, positioned from the top of a
// paragraph whose space before is before points, up by that space: Word
// measures a vertical offset from the paragraph (ECMA-376 Part 1,
// 20.4.3.5 ST_RelFromV paragraph; VML's default) from above the
// paragraph's space before, where the layout places the drawing from the
// paragraph's first line.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/behinddoc.docx: a group of offset
//     33.15 pt from a paragraph spaced 40 pt before, first on its page,
//     prints its top at 104 pt, the top margin (70.85 pt) plus the
//     offset, 40 pt above where the paragraph's text starts.
//   - libreoffice/docx ooxmlimport/groupshape-line.docx: a VML group
//     50.4 pt from a paragraph spaced 100 pt before prints its line
//     at 108 pt, 43.2 pt of margin, 50.4 and the line's 14.4 in the
//     group.
func (d *document) measureFromTop(ns []*layout.Node, before float64) {
	if before == 0 {
		return
	}
	for _, n := range ns {
		st := *n.Style
		switch {
		case st.WordAnchor.Set && !st.WordAnchor.FromPage:
			st.WordAnchor.Y -= before
		case st.Position == css.Absolute && st.Top.Kind == css.Points:
			st.Top.Value -= before
		default:
			continue
		}
		n.Style = d.share(&st)
	}
}

// holding returns the nodes of set found in the trees ns.
func holding(ns, set []*layout.Node) []*layout.Node {
	if len(set) == 0 {
		return nil
	}
	var out []*layout.Node
	stack := slices.Clone(ns)
	for len(stack) > 0 && len(out) < len(set) {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if slices.Contains(set, n) {
			out = append(out, n)
			continue
		}
		stack = append(stack, n.Children...)
	}
	return out
}

// absoluteTab returns the style of the absolute position tab c in a run
// of style rs (17.3.3.23 ptab): a tab to the left edge, the middle or the
// right edge of the margins or of the paragraph's indents, whatever the
// paragraph's tab stops, with its leader.
//
// # Corpus evidence
//
//   - poi/docx: document/bug57031.docx prints "Page 1 of 14" after a right
//     tab to the margin ending at the right margin, where the footer
//     style's centre stop would put it in the middle.
//   - libreoffice/docx: ooxmlexport/fdo67013.docx and openxmlsdk/docx
//     footer_header/footer_header-fisrt.docx end their footers' text at
//     the right margin the same way.
//   - litho/docx para-tabs: a centre tab to the margin centres its text
//     on 306 points with a dot leader to a right one, and a right tab to
//     the indents ends its text at the right indent, 468 points.
func (d *document) absoluteTab(rs *css.Style, c *ooxml.Element) *css.Style {
	ts := *rs
	ts.AbsoluteTab = css.AbsoluteTab{Set: true, Margin: attrOr(c, "relativeTo") != "indent", Leader: tabLeader(attrOr(c, "leader"))}
	switch attrOr(c, "alignment") {
	case "center":
		ts.AbsoluteTab.Align = css.TabCenter
	case "right":
		ts.AbsoluteTab.Align = css.TabRight
	}
	return d.share(&ts)
}

// spacingOf returns the space before and after a paragraph in points
// (17.3.1.33); automatic spacing takes the 14 points of HTML paragraphs,
// as Word and LibreOffice size it. In a document that sets
// doNotUseHTMLParagraphAutoSpacing the caller drops the automatic
// spacing, which Word does not apply there (ECMA-376 Part 4 states 5
// points before and 10 after; Word prints none), and keeps the amount
// the paragraph states beside it.
//
// # Corpus evidence
//
//   - probe, docx: spacing-html-off.docx and spacing-html-off-mode15.docx,
//     printed by Word for the web: under doNotUseHTMLParagraphAutoSpacing,
//     three paragraphs stating 0 before and 0 after with
//     beforeAutospacing and afterAutospacing follow each other and the
//     paragraph after them at their line pitch, 14.5 points, with no
//     space; without the setting (spacing-html-on.docx) 14 points
//     separate each.
//   - probe, docx: spacing-auto-stated.docx, printed by Word for the
//     web: under the setting, two paragraphs stating 5 points before and
//     after beside beforeAutospacing and afterAutospacing stand 24.5
//     points apart, their 14.5-point line pitch and the 10 points they
//     state between them, and 19.5 points from their neighbours stating
//     0; one stating 24 points stands 38.5 points from each neighbour.
//     Without the setting (spacing-auto-stated-on.docx) 28.5 points
//     part every pair, the automatic 14 points whatever is stated.
func spacingOf(pp paraProps) (float64, float64) {
	var before, after float64
	if pp.before != nil {
		before = *pp.before
	}
	if pp.after != nil {
		after = *pp.after
	}
	if boolOf(pp.beforeAuto) {
		before = 14
	}
	if boolOf(pp.afterAuto) {
		after = 14
	}
	return before, after
}

// hasContent reports whether nodes draw something on a line.
func hasContent(nodes []*layout.Node) bool {
	for _, n := range nodes {
		switch n.Kind {
		case layout.Text:
			if n.Text != "" {
				return true
			}
		case layout.LineBreak, layout.Replaced:
			return true
		case layout.Element:
			if n.Footnote != nil || n.Style != nil && (n.Style.Display != css.Inline || n.Style.Float != css.FloatNone || n.Style.Position == css.Absolute) {
				return true
			}
			if hasContent(n.Children) {
				return true
			}
		}
	}
	return false
}

// endsWithBreak reports nodes whose last content is a line break.
//
// # Corpus evidence
//
//   - poi/docx integration/stress006: Word prints a paragraph of one run
//     holding a text wrapping break as two Times New Roman 12 point lines.
func endsWithBreak(nodes []*layout.Node) bool {
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		switch {
		case n.Kind == layout.LineBreak:
			return true
		case n.Kind == layout.Text && n.Text == "":
			continue
		case n.Kind == layout.Element && n.Style != nil && n.Style.Display == css.Inline && n.Footnote == nil:
			if !hasContent(n.Children) {
				continue
			}
			return endsWithBreak(n.Children)
		}
		return false
	}
	return false
}

// hasLine reports nodes that make a line box of their own: content
// ([hasContent]) other than floats and absolutely positioned boxes,
// which take no room in the line.
func hasLine(nodes []*layout.Node) bool {
	for _, n := range nodes {
		if n.Style != nil && (n.Style.Float != css.FloatNone || n.Style.Position == css.Absolute) {
			continue
		}
		if hasContent([]*layout.Node{n}) {
			return true
		}
	}
	return false
}

// paraStyle returns the style of a paragraph block from its resolved
// properties and the run properties of its mark, and the proportional line
// spacing its runs scale (0 for none). In a right-to-left paragraph
// (17.3.1.6 bidi) Word reads left and right, of the indents and of the
// justification alike, as its start and end. A justified paragraph of a
// section whose document grid snaps characters to its cells keeps its
// lines unjustified.
//
// # Corpus evidence
//
//   - probe, docx: grid-snap and grid-line-heights, justified paragraphs
//     of MS Mincho and Calibri on a snapToChars grid, that of snapToGrid 0
//     too: Word ends their lines where their last cell or letter ends,
//     524.3 to 535.2 points against a margin at 540, every cell of a line
//     20.785 points apart; a linesAndChars grid's lines are justified
//     (grid-lac-pos, 11.14 points apart against 11.00 in a left-aligned
//     paragraph).
//   - litho/docx intl-rtl-hebrew: a right-to-left paragraph of jc left
//     prints flush against the right margin (its lines end at 504.4).
//   - libreoffice/docx ooxmlexport/endingSectionProps.docx: a
//     right-to-left paragraph of jc left prints flush right, 190.3 to
//     the right margin at 466.6.
//   - libreoffice/docx ooxmlexport/fdo72560.docx: a right-to-left
//     paragraph of jc right prints flush left, at the margin (56.8).
func (d *document) paraStyle(pp paraProps, mark runProps) (css.Style, float64) {
	sv := d.blockOf()
	st := &sv
	lineMult := 0.0
	rule := css.LineRuleCSS
	if pp.line != nil {
		kind := "auto"
		if pp.lineRule != nil {
			kind = *pp.lineRule
		}
		switch kind {
		case "exact":
			st.LineHeight = css.Pts(max(1, *pp.line*ooxml.TwipPt))
			rule = css.LineRuleExact
		case "atLeast":
			st.MinLineHeight = max(0, *pp.line*ooxml.TwipPt)
		default:
			// 240ths of a line (17.18.48, ST_LineSpacingRule auto).
			if m := *pp.line / 240; m > 0 && math.Abs(m-1) > 0.001 {
				lineMult = min(m, 10)
				rule = css.LineRuleMultiple
			}
		}
	}
	st.TextAutospace = d.autospace(pp)
	st.OverflowPunctuation = d.overflowPunctuation(pp)
	d.applyRun(st, mark, lineMult)
	// Exact and proportional spacing place the lines as Writer does
	// (css.LineRule): an exact height with the baseline at four fifths of
	// it, a multiple of the natural height. Single spacing keeps the
	// face's normal line height, which is Writer's single line. The runs
	// keep their proportional line height, for the empty lines sized from
	// them.
	st.LineRule = rule
	st.RunAlign = runAlign(pp.textAlign)
	if rule == css.LineRuleMultiple {
		st.LineHeight = css.Dimension{Kind: css.Number, Value: lineMult}
	}
	if d.onGrid() && rule != css.LineRuleExact && (pp.snapToGrid == nil || *pp.snapToGrid) {
		d.snapLines(st, d.linePitch, lineMult)
	}
	st.TextDecoration = 0
	st.BackgroundColor = css.Transparent
	st.VerticalAlign = css.VerticalAlign{}
	st.TextShadow = nil
	rtl := boolOf(pp.bidi)
	if rtl {
		st.Direction = css.RTL
	}
	left, right := 0.0, 0.0
	if pp.indLeft != nil {
		left = *pp.indLeft
	}
	if pp.indRight != nil {
		right = *pp.indRight
	}
	start, end := css.Left, css.Right
	if rtl {
		start, end = css.Right, css.Left
	}
	st.Margin[start], st.Margin[end] = css.Pts(left), css.Pts(right)
	if pp.firstLine != nil {
		st.TextIndent = css.Pts(*pp.firstLine)
	}
	st.TextAlign = css.AlignStart
	if pp.jc != nil {
		switch *pp.jc {
		case "center":
			st.TextAlign = css.AlignCenter
		case "right", "end":
			st.TextAlign = css.AlignEnd
		case "both":
			// Word leaves the lines of a section that snaps characters to
			// its grid's cells as they fall (snapToChars).
			if d.charGrid.cell == 0 {
				st.TextAlign = css.AlignJustify
				// Word 2013's mode shares a line's room between its spaces
				// and its ideographs its own way; the modes before it are
				// not measured.
				if d.settings.compat >= 15 {
					st.TextJustify = css.JustifyWordEastAsian
				}
			}
		case "lowKashida", "mediumKashida", "highKashida", "thaiDistribute":
			st.TextAlign = css.AlignJustify
		case "distribute":
			// Word justifies every line, the last one too, at its spaces,
			// and a line of one word between its characters.
			st.TextAlign = css.AlignJustify
			st.TextAlignLast = css.AlignJustify
			st.TextJustify = css.JustifyWordsElseCharacters
		case "left":
			st.TextAlign = css.AlignLeft
			if rtl {
				// Word reads left in a right-to-left paragraph as its
				// start, as it reads the left indent (17.3.1.13).
				st.TextAlign = css.AlignStart
			}
		}
	}
	if boolOf(pp.keepNext) {
		st.BreakAfter = css.BreakAvoidPage
	}
	if boolOf(pp.keepLines) {
		st.BreakInside = css.InsideAvoidPage
	}
	st.Orphans, st.Widows = 1, 1
	if pp.widow == nil || *pp.widow {
		st.Orphans, st.Widows = 2, 2
	}
	boxed := false
	for name, b := range pp.borders {
		var side css.Side
		switch name {
		case "top":
			side = css.Top
		case "bottom":
			side = css.Bottom
		case "left":
			side = css.Left
		case "right":
			side = css.Right
		default:
			continue
		}
		if b.Style == css.BorderNone {
			continue
		}
		st.Border[side] = singleLine3D(b.Border)
		strokeBorders(st)
		st.Padding[side] = css.Pts(b.space)
		boxed = true
		if side == css.Left || side == css.Right {
			// Side borders sit outside the indents, their space and width
			// taken from the margin (17.3.4).
			st.Margin[side] = css.Pts(st.Margin[side].Value - b.space - b.Width)
		}
	}
	if pp.shading != nil {
		st.BackgroundColor = *pp.shading
		if pp.pattern != "" {
			setShadePattern(st, pp.pattern)
		}
		boxed = true
	}
	if boxed {
		// Word's box of a bordered or shaded paragraph reaches past its
		// indents on the left and the right ([boxGapLeft]).
		st.Padding[css.Left] = css.Pts(st.Padding[css.Left].Value + boxGapLeft)
		st.Margin[css.Left] = css.Pts(st.Margin[css.Left].Value - boxGapLeft)
		st.Padding[css.Right] = css.Pts(st.Padding[css.Right].Value + boxGapRight)
		st.Margin[css.Right] = css.Pts(st.Margin[css.Right].Value - boxGapRight)
	}
	if len(pp.borders) > 0 {
		// Writer draws a bordered paragraph's border whole on every page
		// it spans.
		st.BoxDecorationBreak = css.DecorationCloneAll
	}
	// Word measures tab stops from the margin, the layout from the
	// paragraph's content box: a stop moves left by the start indent, and
	// one before the content box is dropped. A hanging indent is a stop of
	// its own (17.3.1.37). The slice is never nil, so that the paragraph
	// lays its tabs out the Office way.
	if pp.tabsCut {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a paragraph's tab stops past %d are left out", maxTabStops))
	}
	stops := make([]css.TabStop, 0, len(pp.tabs)+1)
	for _, t := range pp.tabs {
		s := t.stop
		s.Pos -= left
		if s.Pos < 0 {
			continue
		}
		stops = append(stops, s)
	}
	if pp.firstLine != nil && *pp.firstLine < 0 {
		stops = append(stops, css.TabStop{Pos: 0})
	}
	sortStops(stops)
	st.TabStops = stops
	return sv, lineMult
}

// sortStops sorts tab stops by position, insertion sort over a short list.
func sortStops(s []css.TabStop) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j].Pos < s[j-1].Pos; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// number makes the paragraph n a list item of its numbering: its ordinal
// and its label as a marker (17.9). The label of a hanging indent followed
// by a tab sits in a marker box as wide as the hanging indent, aligned on
// the number position by its lvlJc, the text at the indent; any other
// label opens the first line, followed by its suffix, as LibreOffice
// draws a label followed by a space. An empty label followed by a tab
// over a hanging indent keeps its marker box, so the text still starts at
// the indent; it draws no picture bullet. Without a hanging indent an
// empty label takes no room.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlimport/tdf101626.docx, a U+00AD bullet, prints "-".
//   - probe, docx: items of an empty lvlText, a tab suffix and a hanging
//     indent of 18 points from 108 print their text at 108 at 6, 11, 20
//     and 36 points; of a picture bullet and an empty lvlText, no bullet
//     and the text at 108.
//   - libreoffice/docx ooxmlexport/decimal-numbering-no-leveltext.docx:
//     an empty lvlText of no indent prints its item's text at the
//     paragraph's start.
//
// pst is the style n takes, st the paragraph's: number writes pst.
func (d *document) number(n *layout.Node, pst *css.Style, rp resolvedPara, st *css.Style) {
	label, ordinal := rp.num.next(rp.ilvl)
	lv := rp.num.levelOf(rp.ilvl)
	hang := 0.0
	if st.TextIndent.Kind == css.Points && st.TextIndent.Value < 0 {
		hang = -st.TextIndent.Value
	}
	if label == "" && (lv.suffix != "tab" || hang <= 0) {
		return
	}
	// A soft hyphen in a label prints as a hyphen, as LibreOffice draws a
	// bullet made of one: a label never breaks, so the hyphen is not
	// optional there.
	label = strings.ReplaceAll(label, "\u00ad", "-")
	mr := rp.mark
	mr.underline = nil
	mr = mr.merge(lv.rpr)
	mv := inlineOf(st)
	ms := &mv
	d.applyRun(ms, mr, 0)
	ms.LineHeight = st.LineHeight
	// slots are the typefaces of the label's characters ([labelSlots]);
	// a label of a symbol face keeps the mark's faces.
	var slots runSlots
	if fam := d.families(mr); len(fam) > 0 {
		if mapped, drop := mapSymbolText(label, fam[0]); drop {
			label = mapped
			ms.FontFamilies = d.families(rp.mark)
			// The label's line stands as tall as Word sets it in the
			// symbol face it names.
			ms.LabelAscent, _ = symbolfont.OfficeAscent(fam[0])
		} else {
			slots = labelSlots(mr, lv.format)
		}
	}
	// A label of one slot takes its typeface; one of more is a text node
	// per slot.
	split := false
	if slots.split() && label != "" {
		switch sl, n := slots.span(label); {
		case n < len(label):
			split = true
		case sl == slotHAnsi:
			ms.FontFamilies = append([]string{slots.hAnsi}, ms.FontFamilies...)
		case sl == slotEastAsia:
			ms.FontFamilies = append([]string{slots.eastAsia}, ms.FontFamilies...)
		}
	}
	pst.Display = css.ListItem
	n.Role = "LI"
	n.ListValue = max(ordinal, 1)
	n.Numbering = numberingSystem(lv.format, label)
	switch lv.jc {
	case "center":
		ms.TextAlign = css.AlignCenter
	case "right", "end":
		ms.TextAlign = css.AlignEnd
	default:
		ms.TextAlign = css.AlignStart
	}
	labelW := func() float64 { return d.textWidth(label, ms) }
	labelKids := func(shared *css.Style, text string) []*layout.Node {
		return []*layout.Node{{Kind: layout.Text, Style: shared, Text: text}}
	}
	if split {
		labelW = func() float64 {
			// Measured a stretch at a time, ms building no node, which
			// would keep it on the heap.
			w := 0.0
			for t := label; t != ""; {
				sl, n := slots.span(t)
				ts := ms
				switch sl {
				case slotHAnsi:
					ts = d.slotStyle(ms, slots.hAnsi)
				case slotEastAsia:
					ts = d.slotStyle(ms, slots.eastAsia)
				case slotASCII:
				}
				w += d.textWidth(t[:n], ts)
				t = t[n:]
			}
			return w
		}
		labelKids = func(shared *css.Style, text string) []*layout.Node {
			return d.slotNodes(shared, text, slots)
		}
	}
	if lv.pic != nil && label != "" {
		pw, pk := bulletPicture(lv, ms)
		labelW = func() float64 { return pw }
		labelKids = func(shared *css.Style, text string) []*layout.Node {
			suffix := strings.TrimPrefix(text, label)
			out := []*layout.Node{pk}
			if suffix != "" {
				out = append(out, &layout.Node{Kind: layout.Text, Style: shared, Text: suffix})
			}
			return out
		}
	}
	if hang > 0 && lv.suffix == "tab" {
		// The marker box spans the hanging indent: the label aligned on the
		// number position, the text at the indent on every line.
		pst.ListStylePosition = css.Outside
		pst.TextIndent = css.Pts(0)
		ms.Width = css.Pts(hang)
		ms.Display = css.Inline
		if ms.TextAlign == css.AlignStart && st.Margin[css.Left].Kind == css.Points {
			// A label wider than the hanging indent pushes the text to the
			// next tab stop past its end, the paragraph's own or a default
			// one counted from the margin, as LibreOffice sets it.
			// The indent: the content edge, inside a bordered or shaded
			// paragraph's box.
			ml := st.Margin[css.Left].Value + st.Padding[css.Left].Value + st.Border[css.Left].Width
			if end := ml - hang + labelW(); end > ml+0.01 {
				pst.TextIndent = css.Pts(nextTabStop(st, end) - ml)
			}
		}
		shared := d.share(ms)
		n.Marker = &layout.Node{Kind: layout.Element, Style: shared, Children: labelKids(shared, label)}
		return
	}
	suffix := "\t"
	switch lv.suffix {
	case "space":
		suffix = " "
	case "nothing":
		suffix = ""
	}
	pst.ListStylePosition = css.Inside
	shared := d.share(ms)
	kids := labelKids(shared, label+suffix)
	if suffix == " " && d.settings.compat >= 14 {
		// Word 2010 and later set the space after a label in Arial, in
		// the label's size, weight and slant, whatever its typeface.
		//
		// # Corpus evidence
		//
		//   - litho/docx numbering-suffix-alignment, numbering-headings and
		//     sections-page-numbers (compatibilityMode 15) and
		//     libreoffice/docx ooxmlexport/chtoutline (14): every space
		//     after a label prints in Arial or Arial Bold, 0.278 em wide,
		//     after labels of Calibri, Cambria Bold and PMingLiU.
		//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/bookmark/bookmark.docx
		//     (no compatibilityMode): the space prints in the label's Times
		//     New Roman.
		kids = append(labelKids(shared, label), &layout.Node{Kind: layout.Text, Style: d.slotStyle(shared, "Arial"), Text: suffix})
	}
	n.Marker = &layout.Node{Kind: layout.Element, Style: shared, Children: kids}
}

// bulletPicture returns the width and the node of the picture bullet of
// level lv in a label of style ms: its picture, as tall as the label's
// size less 2 points and as wide as its shape's proportions give, its
// bottom on the baseline (17.9.10 lvlPicBulletId).
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlimport/tdf106606.docx: Word prints the picture
//     bullet of a 234.75 by 281.25 point shape 7.5 by 9 points in an
//     11-point list and 38.5 by 46 points in a 48-point one, its bottom on
//     the baseline, at the number position.
func bulletPicture(lv *level, ms *css.Style) (float64, *layout.Node) {
	h := max(ms.FontSize-2, 1)
	pw := h * lv.picRatio
	ps := inlineStyle(ms)
	ps.Display = css.Inline
	ps.Width, ps.Height = css.Pts(pw), css.Pts(h)
	ps.VerticalAlign = css.VerticalAlign{}
	ps.LineHeight = css.Dimension{Kind: css.Normal}
	// The picture's own size is the bullet's: a marker lays its content
	// out at its intrinsic size.
	pic := *lv.pic
	pic.Width, pic.Height = pw, h
	return pw, &layout.Node{Kind: layout.Replaced, Style: ps, Picture: &pic}
}

// snapLines lays the lines of the paragraph style st on a document grid
// whose line pitch is pitch (17.6.5 docGrid, type lines), as Word does: a
// line of the grid is the pitch, so a proportional spacing mult (not 0)
// counts pitches (17.3.1.33 line, in 240ths of a line), and a line takes
// the larger of that and the whole pitches its natural height needs, the
// height of its tallest run or picture, or of its paragraph mark on an
// empty line, which the layout measures ([css.Office.GridPitch]). The
// glyphs are centred in the line.
//
// # Corpus evidence
//
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/format/format-paragrapsimple.docx,
//     a grid of 15.6 points, prints Calibri 10.5 single lines 15.6 points
//     apart, each baseline 11.53 below its line's top, and lines of
//     spacing 600 (2.5 lines) 39 points apart, the baseline 23.35 below
//     the top: centred glyphs give 11.39 and 23.09.
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/ParaPr/parabidi.docx
//     prints a Cambria Bold 16 heading of spacing 416 on the same grid on
//     a line of two pitches, 31.2 points, its baseline 21.4 below the
//     top, where centred glyphs give 21.43; 1.733 pitches would not hold
//     its 18.75 points.
//   - libreoffice/docx: ooxmlexport/cjklist34.docx, a grid of 18 points,
//     prints 12 point lines 18 points apart.
//   - probe, docx: on a grid of 15.6 points, Calibri 10.5 lines of spacing
//     276 print 18.0 apart, of 360 23.5 apart, of 180 one pitch apart, and
//     exact lines of 20 points 20 apart; a line holding a 26-point run is
//     three pitches tall, the run's baseline where centring puts it.
//   - libreoffice/docx: ooxmlimport/image-hyperlink.docx, a grid of 18
//     points, prints a 150-point inline picture on a line of nine
//     pitches, its top 6 points below the line's.
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/bookmark/bookmark-pic.docx
//     prints a 96-point inline picture on a grid of 15.6 points on a line
//     the picture grows, the lines after it below it.
func (d *document) snapLines(st *css.Style, pitch, mult float64) {
	st.LineRule = css.LineRuleCentred
	st.LineHeight = css.Pts(max(1, mult) * pitch)
	st.GridPitch = pitch
}

// boxGapLeft and boxGapRight are the room in points by which Word's box
// of a bordered or shaded paragraph (17.3.1.24 pBdr, 17.3.1.31 shd)
// reaches past its left and right indents: its shading and its top and
// bottom borders run that far out, and a left or right border lies its
// space attribute and that room outside the indent, whatever the
// border's style and width. Its top and bottom borders keep their space
// alone from the text.
//
// # Corpus evidence
//
//   - litho/docx para-borders-shading: Word prints the inner edge of the
//     left and right borders of 20 styles at sz 12 to 24 and space 4 at
//     66.53 and 545.73 points around text from 72 to 540, of a single sz 4
//     border of space 0 at 142.55 and 469.70 around indents at 144 and
//     468, and the shading of eleven paragraphs without a border from
//     70.53 to 541.73.
//   - openxmlsdk/docx O14ISOStrict/Word/right-Right_Paragraph_Border-val-threeDEmboss.docx:
//     a threeDEmboss and threeDEngrave border of sz 24 and space 4 has
//     its inner edges at 66.53 and 545.73.
//   - litho/docx footnotes-formats-sections: the bottom border of the
//     separator note's paragraph, at the margins 72 and 540, runs from
//     70.53 to 541.73.
//   - poi/docx document/52288.docx: a shaded paragraph between margins at
//     90 and 522 shades 88.55 to 523.73.
const (
	boxGapLeft  = 1.5
	boxGapRight = 1.7
)

// nextTabStop returns the first tab stop of the paragraph style st past x,
// a position from the start of its containing block: a left, centre,
// right or decimal stop of its own, else the next multiple of its default
// interval.
func nextTabStop(st *css.Style, x float64) float64 {
	for _, ts := range st.TabStops {
		if ts.Align != css.TabBar && ts.Pos > x+0.01 {
			return ts.Pos
		}
	}
	dist := 36.0
	if st.TabSize.Kind == css.Points && st.TabSize.Value > 0 {
		dist = st.TabSize.Value
	}
	return dist * (math.Floor(x/dist+1e-9) + 1)
}

// textWidth returns the advance of s set in the style st, 0 when it
// cannot be shaped.
func (d *document) textWidth(s string, st *css.Style) float64 {
	if d.fonts == nil || s == "" {
		return 0
	}
	ts := text.Style{Families: text.BrowserFamilies(st.FontFamilies, ""), Weight: st.FontWeight, Italic: st.FontStyle != css.FontNormal, Size: st.FontSize}
	p, _, err := d.fonts.Shape(d.ctx, []text.ParagraphRun{{Text: s, Style: ts}}, text.ParagraphOptions{})
	if err != nil || p.Len() == 0 {
		return 0
	}
	return p.Line(0, p.Len(), false).Width
}

// inlineSink collects a paragraph's inline nodes, cut into segments at its
// page breaks.
type inlineSink struct {
	segs []*segment
	cur  *segment
	// links collects the nodes of the open hyperlinks and comment ranges,
	// innermost last.
	links []*linkFrame
	// positioned is set when a drawing is positioned from the paragraph,
	// which then becomes its containing block.
	positioned bool
	// changed is set while the nodes of a run the marked view marked are
	// added: they draw a change bar (layout.Node ChangeBar).
	changed bool
	// para is the style of the paragraph the nodes are collected for,
	// which a comment range's element takes ([inlineSink.addComment]).
	para *css.Style
	// runRTL holds whether each element of a run [inlineSink.markRun]
	// marked reads right to left.
	runRTL map[*layout.Node]bool
	// markCall is the Link of a note reference whose mark is the run
	// after it, which [inlineSink.add] makes the Link.
	markCall *layout.Node
}

// segment is one piece of a paragraph between page breaks.
type segment struct {
	nodes []*layout.Node
	id    string
	// column is set when a column break, not a page break, starts it.
	column bool
}

// linkFrame is a hyperlink or a comment's range being collected.
type linkFrame struct {
	href string
	// comment is the comment whose range the frame collects, nil for a
	// hyperlink.
	comment *commentEntry
	nodes   []*layout.Node
}

// add appends n to the open hyperlink, else the current segment.
func (k *inlineSink) add(n *layout.Node) {
	if call := k.markCall; call != nil {
		k.markCall = nil
		if n.Kind == layout.Element && n.Role == "" && n.ID == "" && n.Href == "" && n.Footnote == nil && office.HasText(n.Children) {
			// The mark's run becomes the Link, in its own style: a
			// Link around it would raise a superscript mark twice.
			n.Role, n.ID, n.Href, n.Footnote = call.Role, call.ID, call.Href, call.Footnote
		} else {
			k.add(call)
		}
	}
	if k.changed {
		n.ChangeBar = true
	}
	if len(k.links) > 0 {
		f := k.links[len(k.links)-1]
		f.nodes = append(f.nodes, n)
		return
	}
	if k.cur == nil {
		k.cur = &segment{}
		k.segs = append(k.segs, k.cur)
	}
	k.cur.nodes = append(k.cur.nodes, n)
}

// pageBreak starts a new segment, after a column break when column. An
// open comment range closes before the break and opens again after it, so
// its text stays on its side of the break; the frames inside it close and
// open with it.
func (k *inlineSink) pageBreak(column bool) {
	var reopen []*linkFrame
	if slices.ContainsFunc(k.links, func(f *linkFrame) bool { return f.comment != nil }) {
		reopen = k.closeFrom(0)
	}
	defer k.reopen(reopen)
	if k.cur == nil {
		k.cur = &segment{}
		k.segs = append(k.segs, k.cur)
	}
	k.cur = &segment{column: column}
	k.segs = append(k.segs, k.cur)
}

// anchor names the current segment, for a bookmark.
func (k *inlineSink) anchor(id string) bool {
	if k.cur == nil {
		k.cur = &segment{}
		k.segs = append(k.segs, k.cur)
	}
	if k.cur.id == "" && len(k.cur.nodes) == 0 {
		k.cur.id = id
		return true
	}
	return false
}

// openLink starts collecting a hyperlink.
func (k *inlineSink) openLink(href string) { k.links = append(k.links, &linkFrame{href: href}) }

// closeLink ends the innermost hyperlink and adds it as a Link element.
// The comment ranges opened inside it close with it and open again after
// it.
func (k *inlineSink) closeLink() {
	for i := len(k.links) - 1; i >= 0; i-- {
		if k.links[i].comment == nil {
			k.reopen(k.closeFrom(i)[1:])
			return
		}
	}
}

// takeFrame pops the innermost frame that is no comment's range, a
// hyperlink's or a control's, for its caller to add, and returns it with
// the comment frames opened inside it, which it closes into it first: the
// caller opens them again ([inlineSink.reopen]) once it added the frame's
// element. nil when no such frame is open.
func (k *inlineSink) takeFrame() (*linkFrame, []*linkFrame) {
	for i := len(k.links) - 1; i >= 0; i-- {
		if k.links[i].comment != nil {
			continue
		}
		above := k.closeFrom(i + 1)
		f := k.links[i]
		k.links = k.links[:i]
		return f, above
	}
	return nil, nil
}

// closeAbove closes the comment frames opened inside the innermost frame
// that is no comment's range, into it, and returns them for the caller to
// open again ([inlineSink.reopen]); nil when there is no such frame.
func (k *inlineSink) closeAbove() []*linkFrame {
	for i := len(k.links) - 1; i >= 0; i-- {
		if k.links[i].comment == nil {
			return k.closeFrom(i + 1)
		}
	}
	return nil
}

// inFrame reports whether a hyperlink's or a control's frame is open.
func (k *inlineSink) inFrame() bool {
	return slices.ContainsFunc(k.links, func(f *linkFrame) bool { return f.comment == nil })
}

// innermost returns the innermost frame that is no comment's range, nil
// for none.
func (k *inlineSink) innermost() *linkFrame {
	for i := len(k.links) - 1; i >= 0; i-- {
		if k.links[i].comment == nil {
			return k.links[i]
		}
	}
	return nil
}

// openComment starts collecting the range of comment ce.
func (k *inlineSink) openComment(ce *commentEntry) {
	k.links = append(k.links, &linkFrame{comment: ce})
}

// closeComment ends the range of comment ce and adds it as an Annot
// element. The frames opened inside it close with it and open again after
// it, as overlapping ranges nest.
func (k *inlineSink) closeComment(ce *commentEntry) {
	i := slices.IndexFunc(k.links, func(f *linkFrame) bool { return f.comment == ce })
	if i < 0 {
		return
	}
	k.reopen(k.closeFrom(i)[1:])
}

// closeFrom closes the frames from index i up, innermost first, and
// returns them in their order.
func (k *inlineSink) closeFrom(i int) []*linkFrame {
	closed := slices.Clone(k.links[i:])
	for len(k.links) > i {
		f := k.links[len(k.links)-1]
		k.links = k.links[:len(k.links)-1]
		k.closeFrame(f)
	}
	return closed
}

// reopen opens frames like those given, empty, in their order.
func (k *inlineSink) reopen(frames []*linkFrame) {
	for _, f := range frames {
		k.links = append(k.links, &linkFrame{href: f.href, comment: f.comment})
	}
}

// closeFrame adds the nodes f collected, popped from the frames, as a
// Link element, or as the Annot element of its comment's range.
func (k *inlineSink) closeFrame(f *linkFrame) {
	if len(f.nodes) == 0 {
		return
	}
	if f.comment != nil {
		k.addComment(f)
		return
	}
	for _, n := range f.nodes {
		office.LinkedBox(n)
	}
	k.add(&layout.Node{Kind: layout.Element, Style: wrapperStyle(f.nodes[0].Style), Href: f.href, Role: "Link", Children: f.nodes})
}

// wrapperStyle returns the inline style of an element wrapping runs, a
// hyperlink or a comment's range, from the style of its first run ps:
// its font and line, without the run's decorations, which each run draws
// itself. A decoration of the wrapper would propagate to every run inside
// (CSS Text Decoration 3, 2.1) and draw over the runs' own: twice under
// an underlined run, once under a run that has none.
func wrapperStyle(ps *css.Style) *css.Style {
	st := inlineOf(ps)
	st.TextDecoration = 0
	return &st
}

// addComment adds the nodes of the comment frame f in Annot elements
// carrying its comment, one for each run of nodes in the line: a drawing
// placed out of the line, absolutely or floating, stays outside them, as
// it is laid out without the comment.
func (k *inlineSink) addComment(f *linkFrame) {
	var run []*layout.Node
	flush := func() {
		if len(run) == 0 {
			return
		}
		// The element takes its paragraph's style, as the paragraph's own
		// inline box has it: its runs sit on their line, and their
		// superscripts and subscripts rise and drop, as without it.
		st := wrapperStyle(run[0].Style)
		if k.para != nil {
			st = inlineStyle(k.para)
		}
		k.add(&layout.Node{Kind: layout.Element, Style: st, Role: "Annot", Comment: f.comment.c, Children: run})
		f.comment.covered = true
		run = nil
	}
	for _, n := range f.nodes {
		if st := n.Style; st != nil && (st.Float != css.FloatNone || st.Position == css.Absolute || st.Position == css.Fixed) {
			flush()
			k.add(n)
			continue
		}
		run = append(run, n)
	}
	flush()
}

// finish closes the open hyperlinks and returns the segments, at least
// one.
func (k *inlineSink) finish() []*segment {
	if call := k.markCall; call != nil {
		k.markCall = nil
		k.add(call)
	}
	k.closeFrom(0)
	if len(k.segs) == 0 {
		k.segs = append(k.segs, &segment{})
	}
	return k.segs
}

// inlines builds the inline content of parent, a w:p or an element nested
// in one (17.3.2, 17.16, 17.13).
func (d *document) inlines(s *story, rp resolvedPara, ps *css.Style, lineMult float64, parent *ooxml.Element, sink *inlineSink, depth int) {
	if depth > maxNesting {
		return
	}
	kids := parent.Kids()
	for i := 0; i < len(kids); i++ {
		e := kids[i]
		switch {
		case e.Is(w, "r"):
			was := sink.changed
			sink.changed = was || d.revisions.changed(e)
			n := combinedRuns(kids[i:])
			d.combineWith, d.combined = kids[i+1:i+n], false
			d.run(s, rp, ps, lineMult, e, sink, depth)
			if d.combined {
				i += n - 1
			}
			d.combineWith, d.combined = nil, false
			sink.changed = was
		case e.Is(w, "hyperlink"):
			href := d.hyperlink(s, e)
			sink.openLink(href)
			d.inlines(s, rp, ps, lineMult, e, sink, depth+1)
			sink.closeLink()
		case e.Is(w, "fldSimple"):
			d.simpleField(s, rp, ps, lineMult, e, sink, depth)
		case e.Is(w, "sdt"):
			d.inlineControl(s, rp, ps, lineMult, e, sink, depth)
		case e.Is(w, "ins"), e.Is(w, "moveTo"), e.Is(w, "smartTag"), e.Is(w, "customXml"), e.Is(w, "dir"), e.Is(w, "bdo"):
			// Insertions print as the final text, as LibreOffice prints a
			// document with its changes shown (17.13.5).
			d.inlines(s, rp, ps, lineMult, e, sink, depth+1)
		case e.Is(w, "bookmarkStart"):
			name := attrOr(e, "name")
			if name == "" || name == "_GoBack" {
				continue
			}
			if !sink.anchor(name) {
				// The anchor is a node of its own, charged as a run is; its
				// style is final, so it takes the document's shared one.
				d.holdNodes(runNodeCost)
				st := inlineOf(ps)
				sink.add(&layout.Node{Kind: layout.Element, Style: d.share(&st), ID: name})
			}
		case e.Is(ooxml.NSM, "oMath"), e.Is(ooxml.NSM, "oMathPara"):
			d.math(rp, ps, lineMult, e, sink)
		case d.comments != nil && e.Is(w, "commentRangeStart"):
			if d.commentsHere(s) {
				d.comments.start(attrOr(e, "id"), sink)
			}
		case d.comments != nil && e.Is(w, "commentRangeEnd"):
			if d.commentsHere(s) {
				d.comments.end(attrOr(e, "id"), sink)
			}
		}
	}
}

// hyperlink returns the target of a w:hyperlink (17.16.22): its external
// relationship, else "#" and its anchor.
func (d *document) hyperlink(s *story, e *ooxml.Element) string {
	if id, ok := e.AttrNS(ooxml.NSR, "id"); ok {
		if rel, ok := d.pkg.RelationshipByID(d.ctx, s.part, id); ok && rel.External {
			href := rel.Target
			if a := attrOr(e, "anchor"); a != "" {
				href += "#" + a
			}
			return href
		}
	}
	if a := attrOr(e, "anchor"); a != "" {
		return "#" + a
	}
	return ""
}

// run builds a w:r (17.3.2.25): its text, tabs, breaks, symbols, fields,
// note references and drawings, in the run's style.
func (d *document) run(s *story, rp resolvedPara, ps *css.Style, lineMult float64, r *ooxml.Element, sink *inlineSink, depth int) {
	d.nodes++
	d.runSeq++
	d.holdNodes(runNodeCost)
	if d.nodes > maxNodes {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the document builds more than %d nodes; the rest is left out", maxNodes))
		return
	}
	props, charStyle := d.runPropsOf(s, rp, r)
	hidden := boolOf(props.vanish)
	rs := inlineOf(ps)
	d.applyRun(&rs, props, lineMult)
	runDirection(&rs, props)
	runBorder(&rs, props.border)
	rs.ClusterAlone = d.narrow
	fit, fitted := d.fits[r]
	if fitted {
		applyFit(&rs, fit)
	}
	st := d.share(&rs)
	var lang string
	if props.lang != nil {
		lang = *props.lang
	}
	if boolOf(props.twoLines) && !hidden && !s.hiding() && d.twoLines(s, rp, r, props, ps, lineMult, st, lang, sink) {
		return
	}
	if boolOf(props.combine) && !d.vertical && !hidden && !s.hiding() && d.turnedRun(r, props, ps, st, lang, sink) {
		return
	}
	el := &layout.Node{Kind: layout.Element, Style: st}
	var buf runPieces
	// csSt is the style of the text of a run marked cs or rtl, complex
	// script throughout, made at its first ([document.complexStyle]).
	var csSt *css.Style
	// spaced is the style of the runs of spaces Word balances
	// ([document.balancedSpaces]), made at the first.
	var spaced *css.Style
	// slots are the typefaces of the run's characters ([wordSlot]); hSt
	// and eaSt the styles of its high ANSI and East Asian text, made at
	// the first.
	slots := slotsOf(props)
	var hSt, eaSt *css.Style
	forced := boolOf(props.cs) || boolOf(props.rtl)
	// flushAs makes the text buffered so far text nodes, set by mark.
	flushAs := func(mark func(tn *layout.Node)) {
		if buf.Len() > 0 {
			t := buf.String()
			if props.langEastAsia != nil && hasCJK(t) {
				el.Lang = *props.langEastAsia
			} else if el.Lang == "" {
				el.Lang = lang
			}
			t = strings.ToValidUTF8(t, "�")
			if forced && csSt == nil {
				csSt = d.complexStyle(ps, props, lineMult)
			}
			if !forced || csSt == st && props.langBidi == nil {
				if extra, ok := d.balancedSpaces(props, st); ok && strings.Contains(t, "  ") {
					if spaced == nil {
						sp := *st
						sp.WordSpacing = css.Pts(extra)
						spaced = d.share(&sp)
					}
					for _, tn := range d.balancedText(t, st, spaced) {
						mark(tn)
						el.Children = append(el.Children, tn)
					}
					buf.Reset()
					return
				}
				tn := &layout.Node{Kind: layout.Text, Style: st, Text: t}
				mark(tn)
				el.Children = append(el.Children, tn)
				buf.Reset()
				return
			}
			tn := &layout.Node{Kind: layout.Text, Style: csSt, Text: t}
			mark(tn)
			if props.langBidi != nil && *props.langBidi != "" {
				// Complex script text takes the run's bidi language
				// (17.3.2.20 lang bidi).
				tn = &layout.Node{Kind: layout.Element, Style: csSt, Lang: *props.langBidi, Children: []*layout.Node{tn}}
			}
			el.Children = append(el.Children, tn)
			buf.Reset()
		}
	}
	flush := func() {
		flushAs(func(tn *layout.Node) { office.SymbolNode(tn, d.fonts, symbolfont.RuleWord, d.symbols) })
	}
	emit := func() {
		flush()
		if len(el.Children) > 0 {
			if charStyle != "" {
				d.recordRunRef(s, el, charStyle, sink)
			}
			sink.markRun(el, props, ps)
			sink.add(el)
			el = &layout.Node{Kind: layout.Element, Style: st}
		}
	}
	for _, c := range r.Kids() {
		// shown is the display text of a button field an instrText holds
		// ([buttonText]), set in the run as its text is.
		var shown string
		switch {
		case c.Is(w, "fldChar"):
			emit()
			d.fieldChar(s, c, st, lang, sink)
			continue
		case c.Is(w, "instrText"):
			if f := s.top(); f != nil && !f.result {
				shown = f.read(c.Text)
			}
			if shown == "" {
				continue
			}
		}
		if hidden || s.hiding() {
			continue
		}
		switch {
		case c.Is(w, "t"), shown != "":
			t := shown
			if t == "" {
				t = wordText(c)
			}
			if forced || !slots.split() {
				buf.add(t)
				break
			}
			// Each character is set in the typeface of its slot.
			for len(t) > 0 {
				sl, n := slots.span(t)
				var own *css.Style
				switch sl {
				case slotASCII:
					buf.add(t[:n])
					t = t[n:]
					continue
				case slotHAnsi:
					if hSt == nil {
						hSt = d.slotStyle(st, slots.hAnsi)
					}
					own = hSt
				case slotEastAsia:
					if eaSt == nil {
						eaSt = d.slotStyle(st, slots.eastAsia)
					}
					own = eaSt
				}
				flush()
				runStyle := st
				st = own
				buf.add(t[:n])
				flush()
				st = runStyle
				t = t[n:]
			}
		case c.Is(w, "tab"):
			buf.addByte('\t')
		case c.Is(w, "ptab"):
			flush()
			el.Children = append(el.Children, &layout.Node{Kind: layout.Text, Style: d.absoluteTab(&rs, c), Text: "\t"})
		case c.Is(w, "br"):
			switch attrOr(c, "type") {
			case "page", "column":
				if d.inFloating > 0 && attrOr(c, "type") == "page" {
					// Word sets a floating table's text past a page
					// break as if there were none.
					break
				}
				emit()
				sink.pageBreak(attrOr(c, "type") == "column")
			default:
				flush()
				el.Children = append(el.Children, &layout.Node{Kind: layout.LineBreak, Style: d.breakClear(st, attrOr(c, "clear"))})
			}
		case c.Is(w, "cr"):
			flush()
			el.Children = append(el.Children, &layout.Node{Kind: layout.LineBreak, Style: st})
		case c.Is(w, "sym"):
			code, font := symCode(c)
			if code == "" {
				break
			}
			recodes := symbolfont.Recodes(font)
			if font == "" {
				buf.add(symbol(c))
				break
			}
			if recodes && !office.SymbolDrawn(code, font, d.fonts, symbolfont.RuleWord) {
				// A symbol font's code no face draws keeps its Latin-1
				// character in the run's font: set in its own font it
				// would fall to a face that holds no glyph for it. It
				// advances as the font's glyph, and its text is the code,
				// as Word writes it.
				flush()
				runStyle := st
				stand := symbol(c)
				if adv, ok := symbolfont.OfficeAdvance(font, []rune(code)[0]); ok {
					if w := d.textWidth(stand, st); w > 0 {
						// The stand-in is scaled to the advance, which
						// gives its glyph the width its text is read at.
						own := *st
						own.TextScale = float64(adv*st.FontSize) / w * cmp.Or(st.TextScale, 1)
						st = d.share(&own)
					}
				}
				buf.add(stand)
				flushAs(func(tn *layout.Node) { office.SymbolStandIn(tn, code, font, d.symbols) })
				st = runStyle
				break
			}
			// The symbol is set in the font w:sym names, not the run's
			// (17.3.3.30): a symbol font's code is drawn and read as that
			// font's ([office.SymbolNode]).
			if !recodes {
				code = symbol(c)
			}
			flush()
			own := *st
			own.FontFamilies = append([]string{font}, st.FontFamilies...)
			runStyle := st
			st = d.share(&own)
			buf.add(code)
			flush()
			st = runStyle
		case c.Is(w, "noBreakHyphen"):
			buf.addRune('\u2011')
		case c.Is(w, "softHyphen"):
			buf.addRune('\u00ad')
		case c.Is(w, "footnoteReference"), c.Is(w, "endnoteReference"):
			emit()
			d.noteCall(s, c, st, sink)
		case d.comments != nil && c.Is(w, "commentReference"):
			if d.commentsHere(s) {
				emit()
				d.comments.reference(attrOr(c, "id"), ps, sink, s.fields != nil)
			}
		case c.Is(w, "footnoteRef"), c.Is(w, "endnoteRef"):
			// The number opening a note's text is raised unless its style
			// places it, as LibreOffice draws a note's anchor.
			emit()
			ns := st
			if props.vertAlign == nil && props.position == nil {
				raised := inlineOf(st)
				d.applyRun(&raised, props.merge(&runProps{vertAlign: new("superscript")}), lineMult)
				ns = d.share(&raised)
			}
			num := &layout.Node{Kind: layout.Text, Style: ns, Text: s.note}
			s.noteTexts = append(s.noteTexts, num)
			ref := &layout.Node{Kind: layout.Element, Style: ns, Children: []*layout.Node{num}}
			if s.noteID != "" && !s.noteRef {
				// The note's number links back to its call, as LibreOffice
				// exports a note.
				ref.ID, ref.Href, ref.Role, s.noteRef = s.noteID, s.noteBack, "Link", true
			}
			sink.add(ref)
		case c.Is(w, "drawing"):
			emit()
			d.drawing(s, c, st, sink, depth)
		case c.Is(w, "pict"), c.Is(w, "object"):
			emit()
			d.vml(s, c, st, sink, depth)
		case c.Is(w, "ruby"):
			emit()
			d.ruby(s, rp, ps, lineMult, c, sink, depth)
		}
	}
	if fitted && fit.last && fit.spacing > 0 && buf.Len() > 0 {
		// The last character of fitted text takes no spacing.
		t := buf.String()
		_, n := utf8.DecodeLastRuneInString(t)
		buf.Reset()
		buf.add(t[:len(t)-n])
		flush()
		spread := st
		own := *st
		own.LetterSpacing = css.Dimension{Kind: css.Normal}
		st = d.share(&own)
		buf.add(t[len(t)-n:])
		flush()
		st = spread
	}
	emit()
}

// runPropsOf returns the properties of the run r in a paragraph of the
// resolved properties rp: its paragraph's, its character style's and its
// own, merged in that order, and the id of the character style it takes.
func (d *document) runPropsOf(s *story, rp resolvedPara, r *ooxml.Element) (runProps, string) {
	direct := d.parseRunProps(r.Child(w, "rPr"))
	props := rp.run
	if direct.style != "" && s.inTOC() && d.styles.isHyperlink(direct.style) {
		// LibreOffice imports a table of contents as an index whose
		// entries link without the Hyperlink character style: they print
		// in the entry's paragraph style.
		direct.style = ""
	}
	if direct.style != "" {
		props = props.merge(new(d.styles.charStyle(direct.style)))
	}
	props = props.merge(direct)
	if d.rubySize != nil {
		props = props.merge(&runProps{size: d.rubySize, sizeCs: d.rubySize, spacing: new(0.0)})
	}
	return props, direct.style
}

// combinedRuns returns how many runs from the first of kids Word sets as
// one two lines in one: the first and the runs right after it whose own
// eastAsianLayout states combine and the first's w:id (ECMA-376 Part 1,
// 17.3.2.10: runs of one id are one layout); 1 for a run that states no
// id or no combine.
//
// # Corpus evidence
//
//   - probe, docx: combine-sizes (compatibility mode 15), printed by Word
//     for the web: 二行 and a bold 合一文, two runs of one id, print as
//     one block of 二行合 over 一文 in one pair of brackets, 合 bold; two
//     plain runs of one id alike, at 9, 11, 14 and 20 points.
func combinedRuns(kids []*ooxml.Element) int {
	id, ok := combineID(kids[0])
	if !ok {
		return 1
	}
	n := 1
	for n < len(kids) && kids[n].Is(w, "r") {
		if next, ok := combineID(kids[n]); !ok || next != id {
			break
		}
		n++
	}
	return n
}

// combineID returns the w:id of the run e's own eastAsianLayout when it
// states combine on, false otherwise.
func combineID(e *ooxml.Element) (string, bool) {
	if !e.Is(w, "r") {
		return "", false
	}
	l := e.Child(w, "rPr").Child(w, "eastAsianLayout")
	if l == nil {
		return "", false
	}
	id, ok := l.Attr("id")
	v, on := l.Attr("combine")
	if !ok || !on || !ooxml.OnOff(v, true) {
		return "", false
	}
	return id, true
}

// twoLinesDrop returns how far below the line's baseline Word sets the
// baseline of the second of two lines in one at size points: the East
// Asian face's descent at that size, MS Mincho's and SimSun's 36/256 em,
// to the nearest half point. The first line's baseline stands half the
// size above the line's.
//
// # Corpus evidence
//
//   - probe, docx: combine-sizes (compatibility mode 15), printed by Word
//     for the web, sets runs of eastAsianLayout combine at 9, 11, 14 and
//     20 points, in MS Mincho and SimSun alike, as two lines of half the
//     size, their baselines 4.5, 5.5, 7.0 and 10.0 points above the
//     line's and 1.5, 1.5, 2.0 and 3.0 below it; in a tbRl section the
//     two columns stand 6.0, 7.0, 9.0 and 13.0 apart.
//   - litho/docx: intl-cjk-layout prints its runs at 11 points as two
//     lines of 5.5 points in MS Mincho, their baselines 5.5 points above
//     and 1.5 below the line's.
//   - probe, docx: vert-horizontal-in-vertical-m15 sets "二行で一行" at
//     11 points in a tbRl section as two columns of 5.5 points 7.0 apart,
//     the first, "二行で", at the right.
func twoLinesDrop(size float64) float64 {
	return float64(math.Round(float64(size*twoLinesDescent)*2) / 2)
}

// twoLinesDescent is the descent, in ems, of the East Asian faces Word
// sets two lines in one in ([twoLinesDrop]).
const twoLinesDescent = 36.0 / 256

// twoLinesBrackets are the characters Word sets around two lines in one
// (17.18.8 ST_CombineBrackets), by the value that names them, in the
// run's East Asian face at its full size.
//
// # Corpus evidence
//
//   - probe, docx: combine-sizes (compatibility mode 15), printed by Word
//     for the web: combineBrackets round, square, angle and curly as "("
//     and ")", "[" and "]", "<" and ">", "{" and "}" in MS Mincho, or
//     SimSun, the runs' East Asian face, at 9, 11, 14 and 20 points,
//     each half an em wide; none, and no attribute, as nothing.
//   - litho/docx: intl-cjk-layout prints round, square and curly about
//     the two lines at the run's full size, in Calibri where Word lacks
//     the run's East Asian face, Noto Sans CJK SC.
var twoLinesBrackets = map[string][2]string{
	"round":  {"(", ")"},
	"square": {"[", "]"},
	"angle":  {"<", ">"},
	"curly":  {"{", "}"},
}

// twoLines builds the run r of eastAsianLayout combine (ECMA-376 Part 1,
// 17.3.2.10) as Word sets two lines in one: its text cut in two, the first
// half the longer by a character when the count is odd, each at half the
// run's size, the first over the second as a ruby's annotation over its
// base, from the start of both ([twoLinesDrop]), between
// the brackets combineBrackets names at the run's full size, in its East
// Asian face ([twoLinesBrackets]). In a vertical line the first stands at the right.
// The run's text, in its order, is the actual text a reader reads. st is
// the run's style. The runs after it that share its layout
// ([document.combineWith]) join it, each piece in its own style; it
// reports taking them in [document.combined]. It reports false, building
// nothing, for a run of anything but text or of a single character.
func (d *document) twoLines(s *story, rp resolvedPara, r *ooxml.Element, props runProps, ps *css.Style, lineMult float64, st *css.Style, lang string, sink *inlineSink) bool {
	// Each run of the layout gives its text, at half its own size in its
	// own style.
	type piece struct {
		runes []rune
		style *css.Style
	}
	var pieces []piece
	total := 0
	var hs css.Style
	for k, run := range append([]*ooxml.Element{r}, d.combineWith...) {
		var text strings.Builder
		for _, c := range run.Kids() {
			switch {
			case c.Is(w, "rPr"):
			case c.Is(w, "t"):
				text.WriteString(wordText(c))
			default:
				return false
			}
		}
		half := props
		if k > 0 {
			half, _ = d.runPropsOf(s, rp, run)
		}
		size := st.FontSize / 2
		half.size, half.sizeCs = &size, &size
		own := inlineOf(ps)
		d.applyRun(&own, half, lineMult)
		own.TextCombineUpright = css.CombineNone
		if k == 0 {
			hs = own
		}
		runes := []rune(strings.ToValidUTF8(text.String(), "�"))
		pieces = append(pieces, piece{runes: runes, style: d.share(&own)})
		total += len(runes)
	}
	if total < 2 {
		return false
	}
	d.combined = true
	if props.langEastAsia != nil {
		lang = *props.langEastAsia
	}
	// lines cuts the pieces' text at cut into the first line's nodes and
	// the second's.
	cut := (total + 1) / 2
	var lines [2][]*layout.Node
	var all []rune
	at := 0
	for _, p := range pieces {
		all = append(all, p.runes...)
		if n := min(max(cut-at, 0), len(p.runes)); n > 0 {
			lines[0] = append(lines[0], &layout.Node{Kind: layout.Text, Style: p.style, Text: string(p.runes[:n])})
		}
		if n := min(max(cut-at, 0), len(p.runes)); n < len(p.runes) {
			lines[1] = append(lines[1], &layout.Node{Kind: layout.Text, Style: p.style, Text: string(p.runes[n:])})
		}
		at += len(p.runes)
	}
	rs := hs
	rs.Display = css.Ruby
	rs.RubyAlign = css.RubyStart
	drop := twoLinesDrop(st.FontSize)
	rs.RubyRaised, rs.RubyRaise = true, float32(float64(st.FontSize/2)+drop)
	rs.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(-drop)}
	ts := hs
	ts.Display = css.RubyText
	ruby := &layout.Node{Kind: layout.Element, Style: d.share(&rs), Lang: lang, Children: append(lines[1],
		&layout.Node{Kind: layout.Element, Style: d.share(&ts), Role: "RT", Children: lines[0]},
	)}
	// A reader reads the run's text in its order, which the ruby's base
	// before its annotation is not.
	el := &layout.Node{Kind: layout.Element, Style: st, Lang: lang}
	var pair [2]string
	bracketed := false
	if props.brackets != nil {
		pair, bracketed = twoLinesBrackets[*props.brackets]
	}
	bs := st
	if ea := props.fonts.eastAsia; bracketed && ea != "" {
		own := *st
		own.FontFamilies = append([]string{ea}, st.FontFamilies...)
		bs = d.share(&own)
	}
	if bracketed {
		el.Children = append(el.Children, &layout.Node{Kind: layout.Text, Style: bs, Text: pair[0]})
	}
	el.Children = append(el.Children, ruby)
	if bracketed {
		el.Children = append(el.Children, &layout.Node{Kind: layout.Text, Style: bs, Text: pair[1]})
	}
	el.ActualText = pair[0] + string(all) + pair[1]
	sink.markRun(el, props, ps)
	sink.add(el)
	return true
}

// turnedRun builds the run r of eastAsianLayout vert (ECMA-376 Part 1,
// 17.3.2.10) in a horizontal line as Word sets it: its text turned a
// quarter turn counter-clockwise, its first character at the bottom, in
// a box as wide as the run's line and as tall as its text, its middle
// on the middle of the line's text; vertCompress changes nothing. st is
// the run's style. It reports false, building nothing, for a run of
// anything but text.
//
// # Corpus evidence
//
//   - probe, docx: vert-in-horizontal, 12, 2026 and 縦中横 in Calibri and
//     MS Mincho at 11 and 20 points, with and without vertCompress: Word
//     draws each run turned counter-clockwise (text matrix 0 1 -1 0), its
//     characters an advance apart up the page, the first lowest; the run
//     takes 13.91 points of the line for Calibri 11 (1.26 em) and 14.91
//     for MS Mincho 11 (1.36 em); its middle lies 3.5 to 3.7 points over
//     the baseline at 11 points and 6.8 to 7.0 at 20, where litho's
//     vertical-align middle puts it 1.2 lower at 11; vertCompress prints
//     the same.
//   - litho/docx intl-cjk-layout: "12" of vert and "34" of vert and
//     vertCompress print turned in their horizontal line.
func (d *document) turnedRun(r *ooxml.Element, props runProps, ps, st *css.Style, lang string, sink *inlineSink) bool {
	var text strings.Builder
	for _, c := range r.Kids() {
		switch {
		case c.Is(w, "rPr"):
		case c.Is(w, "t"):
			text.WriteString(wordText(c))
		default:
			return false
		}
	}
	if text.Len() == 0 {
		return false
	}
	ts := *st
	ts.TextCombineUpright = css.CombineNone
	bs := ts
	bs.Display = css.InlineBlock
	bs.WritingMode = css.SidewaysLR
	bs.VerticalAlign = css.VerticalAlign{Kind: css.Middle}
	el := &layout.Node{Kind: layout.Element, Style: d.share(&bs), Lang: lang, Children: []*layout.Node{
		{Kind: layout.Text, Style: d.share(&ts), Text: strings.ToValidUTF8(text.String(), "\uFFFD")},
	}}
	sink.markRun(el, props, ps)
	sink.add(el)
	return true
}

// ruby builds a w:ruby (ECMA-376 Part 1, 17.3.3.25): the runs of its
// w:rubyBase in line, those of its w:rt as their annotation over them,
// laid out as a CSS ruby (CSS Ruby 1, 2) in the font of the base's first
// run. The narrower of the base and the
// annotation spreads over the other as w:rubyAlign says (17.3.3.26,
// 17.18.73 ST_RubyAlign), as Word spreads it: centred by default and
// under center, from the start under left, to the end under right, the
// room shared between every two of its characters under distributeLetter
// and with half a share at each end under distributeSpace, Latin letters
// as ideographs. Under rightVertical the annotation stands as an upright
// column after its condensed base, on the base's line
// ([css.RubyInterCharacter], [rightVerticalCondense]). The runs of the
// annotation take the size w:hps states (17.3.3, Phonetic Guide Text
// Font Size), whatever their own w:sz says; those of the base keep their
// own sizes, which w:hpsBaseText repeats, and no letter spacing of their
// own. The
// annotation's baseline sits the raise [rubyRaise] returns above the
// base's, and the line holds it as a run raised so far
// ([css.Office.RubyRaised]).
//
// # Corpus evidence
//
//   - poi/docx: integration/stress019.docx prints its ruby text of runs
//     of 12 points at the w:hps of 5 points.
//   - litho/docx: intl-ruby prints its annotations over their bases,
//     centred under center, spread under distributeLetter and
//     distributeSpace, from the start under left, to the end under
//     right, each guide's baseline hpsRaise/2 above its base's (10 and
//     23 points).
//   - poi/docx: document/61470.docx prints a ruby nested in a run.
//   - probe, docx: ruby-faces.docx, printed by Word for the web
//     (compatibility mode 15): guide runs of 3 point letter spacing print
//     as wide as without it, かんじ 15 points at 5 points.
func (d *document) ruby(s *story, rp resolvedPara, ps *css.Style, lineMult float64, c *ooxml.Element, sink *inlineSink, depth int) {
	collect := func(e *ooxml.Element) []*layout.Node {
		if e == nil {
			return nil
		}
		sub := &inlineSink{para: ps}
		d.inlines(s, rp, ps, lineMult, e, sub, depth+1)
		var out []*layout.Node
		for _, seg := range sub.finish() {
			out = append(out, seg.nodes...)
		}
		return out
	}
	base := collect(c.Child(w, "rubyBase"))
	if len(base) == 0 {
		return
	}
	pr := c.Child(w, "rubyPr")
	outer := d.rubySize
	if v, ok := ooxml.Measure(attrOr(pr.Child(w, "hps"), "val"), 0.5); ok && v > 0 {
		d.rubySize = new(min(v, maxFontSize))
	}
	annot := collect(c.Child(w, "rt"))
	d.rubySize = outer
	if len(annot) == 0 {
		for _, n := range base {
			sink.add(n)
		}
		return
	}
	align := css.RubyCenter
	switch attrOr(pr.Child(w, "rubyAlign"), "val") {
	case "distributeLetter":
		align = css.RubyDistributeLetter
	case "distributeSpace":
		align = css.RubyDistributeSpace
	case "left":
		align = css.RubyStart
	case "right":
		align = css.RubyEnd
	}
	beside := attrOr(pr.Child(w, "rubyAlign"), "val") == "rightVertical"
	var condense, guide float64
	if beside {
		guide = guideSize(annot)
		condense = rightVerticalCondense(guide)
	}
	// The ruby takes its base's first run's font, whose em box the
	// annotation sits on.
	rs := inlineOf(ps)
	if base[0].Style != nil {
		rs = inlineOf(base[0].Style)
	}
	rs.Display = css.Ruby
	rs.RubyAlign = align
	rs.RubyRaised, rs.RubyRaise = true, float32(rubyRaise(pr, rs.FontSize))
	if beside {
		rs.RubyPosition = css.RubyInterCharacter
		d.restyle(base, func(st *css.Style) { st.LetterSpacing = css.Pts(st.LetterSpacing.Value - condense) })
		d.rightVertical = true
	}
	ts := rs
	ts.Display = css.RubyText
	if beside {
		// The column's characters stand an em of the guide apart.
		ts.FontSize = guide
		ts.Margin[css.Left] = css.Pts(condense - 0.25)
	}
	// The annotation is an RT, so that its runs tag inside it and not as
	// Spans of the Ruby (ISO 32005, Table 5).
	base = append(base, &layout.Node{Kind: layout.Element, Style: d.share(&ts), Role: "RT", Children: annot})
	sink.add(&layout.Node{Kind: layout.Element, Style: d.share(&rs), Children: base})
}

// rightVerticalCondense returns by how many points Word condenses each
// character of the base of a rightVertical phonetic guide of size guide:
// a fifth of the guide's size, in whole half-points. The guide's column
// stands that less a quarter point after the base, and the text after the
// ruby as far after the column.
//
// # Corpus evidence
//
//   - probe, docx: rv-horizontal.docx, printed by Word for the web
//     (compatibility mode 15): bases of 10.5, 14 and 20 points under
//     guides of 5, 7 and 10 points step 9.5, 12.5 and 18 points a
//     character, the column 0.5 to 0.75, 1.25 and 1.75 points after the
//     base and the text after it as far after the column.
//   - litho/docx: intl-ruby steps 東京 of 11 points 10 points a character
//     under a guide of 5.5 points.
func rightVerticalCondense(guide float64) float64 {
	return math.Round(guide*2/5) / 2
}

// guideSize returns the font size of the first run of the guide annot, 0
// for none.
func guideSize(annot []*layout.Node) float64 {
	for _, n := range annot {
		if n.Style != nil && n.Style.FontSize > 0 && n.Kind == layout.Text {
			return n.Style.FontSize
		}
		if size := guideSize(n.Children); size > 0 {
			return size
		}
	}
	return 0
}

// uprightRubies sets the rightVertical rubies of tree that a section of
// upright vertical text holds as Word sets them there: over their bases,
// which keep their spacing, as other rubies in vertical text
// ([document.ruby]). It runs once the writing modes are set
// ([document.sectionModes]); a turned table cell keeps them beside their
// bases.
//
// # Corpus evidence
//
//   - probe, docx: rv-tbrl.docx, printed by Word for the web: in a tbRl
//     section, 東京 of 10.5 points steps 10.5 points a character under
//     guides of 1 to 18 kana of 5 points, which stand right of its
//     column, centred along it.
func (d *document) uprightRubies(n *layout.Node) {
	st := n.Style
	if st == nil || st.Display != css.Ruby || st.RubyPosition != css.RubyInterCharacter {
		for _, k := range n.Children {
			d.uprightRubies(k)
		}
		return
	}
	if st.WritingMode != css.VerticalRL && st.WritingMode != css.VerticalLR {
		return
	}
	rs := *st
	rs.RubyPosition = css.RubyOver
	n.Style = d.share(&rs)
	var guide float64
	for _, k := range n.Children {
		if k.Style != nil && k.Style.Display == css.RubyText {
			ts := *k.Style
			ts.Margin[css.Left] = css.Dimension{}
			k.Style = d.share(&ts)
			guide = ts.FontSize
		}
	}
	condense := rightVerticalCondense(guide)
	for _, k := range n.Children {
		if k.Style == nil || k.Style.Display != css.RubyText {
			d.restyle([]*layout.Node{k}, func(st *css.Style) { st.LetterSpacing = css.Pts(st.LetterSpacing.Value + condense) })
		}
	}
}

// restyle applies set to the styles of nodes and their descendants.
func (d *document) restyle(nodes []*layout.Node, set func(*css.Style)) {
	for _, n := range nodes {
		if n.Style != nil {
			st := *n.Style
			set(&st)
			n.Style = d.share(&st)
		}
		d.restyle(n.Children, set)
	}
}

// rubyRaise returns the raise in points of the phonetic guide of the
// w:rubyPr pr over a base of size points (ECMA-376 Part 1, 17.3.3,
// Distance Between Phonetic Guide Text and Phonetic Guide Base Text): its
// w:hpsRaise, in half-points, or without one 2 half-points below the
// w:hpsBaseText, the base's size where that is missing too, as Word's
// dialog writes it; Word raises a guide by whole points, the half-point
// of an odd value dropped.
//
// # Corpus evidence
//
//   - probe, docx: ruby-lines.docx, printed by Word for the web
//     (compatibility mode 15): a guide of hpsRaise 19 sits 9 points above
//     its 10.5 point base on every spacing, hpsRaise 30 and 38 15 and 19
//     points above theirs.
//   - probe, docx: ruby-faces.docx, same print: hpsRaise 0 puts the guide
//     on the base's baseline, 60 30 points up, and a ruby stating no
//     hpsRaise over a 10.5 point base, hpsBaseText 21, sits 9 up.
//   - litho/docx: intl-ruby, hpsRaise 20 and 46 under hpsBaseText 22 and
//     48, 10 and 23 points up.
func rubyRaise(pr *ooxml.Element, size float64) float64 {
	raise, ok := ooxml.Measure(attrOr(pr.Child(w, "hpsRaise"), "val"), 0.5)
	if !ok {
		if v, ok := ooxml.Measure(attrOr(pr.Child(w, "hpsBaseText"), "val"), 0.5); ok && v > 0 {
			size = v
		}
		raise = size - 1
	}
	return min(math.Floor(max(raise, 0)), maxFontSize)
}

// symbol returns the character of a w:sym (17.3.3.30): its char in its
// font, symbol fonts mapped to Unicode.
func symbol(c *ooxml.Element) string {
	code, font := symCode(c)
	if code == "" {
		return ""
	}
	s, _ := mapSymbolText(code, font)
	return s
}

// symCode returns the character code of a w:sym (17.3.3.30), its char
// attribute, and the font it names; the code is "" when char is no
// character.
func symCode(c *ooxml.Element) (code, font string) {
	v, err := strconv.ParseUint(attrOr(c, "char"), 16, 21)
	if err != nil || v == 0 || !utf8.ValidRune(rune(v)) { //nolint:gosec // at most 21 bits, parsed above
		return "", ""
	}
	return string(rune(v)), attrOr(c, "font") //nolint:gosec // at most 21 bits, parsed above
}

// runPieces gathers the text of a run's pieces. A piece alone is kept as
// the string it is, which a text element shares with the part's tree;
// only a second piece copies them into one, so a run's text is not held
// twice, once in the tree and once in the layout's text node.
type runPieces struct {
	one  string
	more strings.Builder
}

// add appends s.
func (t *runPieces) add(s string) {
	if t.one == "" && t.more.Len() == 0 {
		t.one = s
		return
	}
	t.spill()
	t.more.WriteString(s)
}

// addByte appends c.
func (t *runPieces) addByte(c byte) {
	t.spill()
	t.more.WriteByte(c) //nolint:errcheck,gosec // a strings.Builder never fails
}

// addRune appends r.
func (t *runPieces) addRune(r rune) {
	t.spill()
	t.more.WriteRune(r) //nolint:errcheck,gosec // a strings.Builder never fails
}

// spill moves a piece held alone into the builder.
func (t *runPieces) spill() {
	if t.one != "" {
		t.more.WriteString(t.one)
		t.one = ""
	}
}

// Len returns the bytes gathered.
func (t *runPieces) Len() int { return len(t.one) + t.more.Len() }

// String returns the text gathered.
func (t *runPieces) String() string {
	if t.one != "" {
		return t.one
	}
	return t.more.String()
}

// Reset empties t.
func (t *runPieces) Reset() {
	t.one = ""
	t.more.Reset()
}

// wordText returns the text of a w:t element t as Word reads it: without
// the white space at its edges unless t keeps it with xml:space
// "preserve" (ECMA-376 Part 1, 17.3.3.31 t; XML 1.0, 2.10), and each line
// end inside it a space. A w:t holds no break: a line break is a w:br or
// a w:cr (17.3.3.1, 17.3.3.4), and Word sets the line end of the text, a
// carriage return and a line feed both read as one line feed (XML 1.0,
// 2.11), as a space on the line.
//
// # Corpus evidence
//
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/SDT/SDT.docx prints the
//     runs "SDT " and " Run", which keep no white space, as "SDTRun".
//   - poi/docx: document/Bug60341.docx prints the footer runs "Page " and
//     "of " as "Page1of1".
//   - libreoffice/docx: ooxmlimport/tdf108806.docx prints a w:t holding a
//     carriage return and a line feed between two sentences on one line,
//     the two sentences a space apart in its text.
func wordText(t *ooxml.Element) string {
	s := t.Text
	if v, ok := t.AttrNS(xmlNS, "space"); !ok || v != "preserve" {
		s = strings.Trim(s, " \t\r\n")
	}
	if strings.ContainsAny(s, "\r\n") {
		s = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
	}
	return s
}

// xmlNS is the namespace of the xml prefix (Namespaces in XML 1.0, 3).
const xmlNS = "http://www.w3.org/XML/1998/namespace"

// runAlign returns how the runs of a paragraph of textAlignment val lie on
// their lines (ECMA-376 Part 1, 17.3.1.39; css.Office.RunAlign): top and
// center and bottom as they say, auto, baseline and any other value on
// the baseline.
//
// # Corpus evidence
//
//   - probe, docx: Calibri runs of 11, 20 and 32 points on one line: Word
//     keeps the 32-point run's baseline and the line's pitch under every
//     value, raises the 11-point run 20.03 points under top and 7.25
//     under center, and lowers it 2.75 under bottom; auto prints as
//     baseline.
func runAlign(val *string) css.RunAlign {
	if val == nil {
		return css.RunAlignBaseline
	}
	switch *val {
	case "top":
		return css.RunAlignTop
	case "center":
		return css.RunAlignCenter
	case "bottom":
		return css.RunAlignBottom
	}
	return css.RunAlignBaseline
}

// onGrid reports whether the lines of the paragraph being built lie on
// the section's line grid (17.6.5 docGrid): there is one, and the
// paragraph is outside a table cell or the document sets
// adjustLineHeightInTable (17.15.3.1), which puts the lines of cells on
// it too. A cell's characters keep to the character grid either way.
//
// # Corpus evidence
//
//   - probe, docx: grid-cell (compatibility mode 15, no
//     adjustLineHeightInTable), six lines of MS Mincho 10.5 in a one-cell
//     table under a lines grid of 18 and under a linesAndChars grid of 18
//     with charSpace 2048: Word sets them 13.5 to 14.5 points apart, off
//     the grid, in a tbRl, a btLr and a horizontal cell alike, and the
//     lines before and after the table 18 apart; under linesAndChars the
//     cell's characters take the grid's widened pitch, as in the body.
//   - probe, docx: rv-cell-grid and rv-cell, a tbRl cell of ruby lines
//     of MS Mincho 10.5, 14 and 20 with a lines grid of 18 and without:
//     Word sets every column of the eleven pages at the same x in both,
//     14.0 points apart for the 10.5-point lines.
func (d *document) onGrid() bool {
	return d.linePitch > 0 && (d.inCell == 0 || d.settings.cellGrid)
}
