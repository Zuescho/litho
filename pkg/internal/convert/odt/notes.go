package odt

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// noteState is the notes of the document: the numbers given and the
// endnote bodies, laid out after the text.
type noteState struct {
	counts map[string]int
	// perPage are the footnotes numbered on each page, in document order
	// ([builder.renumberNotes]).
	perPage []*pageNote
	// inChapter counts the footnotes since the last heading of outline
	// level 1, a chapter's start (ODF 1.3, Part 3, 19.796
	// text:start-numbering-at chapter).
	inChapter int
	// chapterBase is added to inChapter in the chapter's numbers: a
	// section that restarts its footnotes sets it ([builder.sectionNotes]).
	chapterBase int
	ends        []*layout.Node
	// sections are the notes collected at the end of the sections being
	// built, innermost last ([builder.sectionNotes]).
	sections []*sectionNotes
}

// sectionNotes are the notes a section collects at its end: the note
// classes it collects and their bodies, in order.
type sectionNotes struct {
	classes map[string]bool
	bodies  []*layout.Node
}

// noteAnchorRaise and noteAnchorScale are the superscript a note citation
// takes in the text when its notes configuration names no character
// style: Writer's "Footnote Anchor", raised a third, 58% of the size.
const (
	noteAnchorRaise = 0.33
	noteAnchorScale = 0.58
)

// noteCallKind is the kind of ID a note's citation in the text takes
// ([builder.newID]), noteCallID the prefix of those IDs.
const (
	noteCallKind = "call"
	noteCallID   = "odt-" + noteCallKind + "-"
)

// note appends a text:note (ODF 1.3, Part 3, 6.3): its citation in the
// text, a superscript in the citation style the notes configuration
// names, and its body, a footnote laid out at the bottom of the page the
// citation lands on, or an endnote laid out after the text, as
// text:notes-configuration's footnotes-position says. A number set in
// a hanging first-line indent sits on a line of its paragraph's height.
//
// # Corpus evidence
//
//   - libreoffice/odt odfexport/footnote-collect-at-end-of-section.fodt:
//     LibreOffice prints the 10 pt notes of a hanging indent 11.55 pt
//     apart, as it prints 10 pt paragraphs; a number box of normal line
//     height spaced them 11.72 pt.
//   - libreoffice/odt layout/abi11870-2.odt: LibreOffice prints the 10 pt
//     notes of a hanging indent and 150 % line spacing 20.5 pt apart; a
//     number box laid out on a line of that spacing spaced them 27.3 pt.
func (b *builder) note(c *odf.Element, t textState, out *[]*layout.Node, ws *wsState, depth int) {
	if b.notes == nil {
		b.notes = &noteState{counts: map[string]int{}}
	}
	class := c.A(odf.NSText, "note-class")
	if class != "endnote" {
		class = "footnote"
	}
	cfg := b.styles.Notes[class]
	b.notes.counts[class]++
	count := b.notes.counts[class]
	restart := ""
	if class == "footnote" {
		b.notes.inChapter++
		restart = cfg.A(odf.NSText, "start-numbering-at")
		if restart == "chapter" {
			count = b.notes.inChapter + b.notes.chapterBase
		}
	}
	cit := c.Child(odf.NSText, "note-citation")
	label := cit.A(odf.NSText, "label")
	if label == "" && restart != "page" && restart != "chapter" {
		// The number the document saved stands, unless the count restarts
		// on each page, which this layout's pages decide, or at each
		// chapter, which Writer counts again from the chapter's start
		// whatever the document saved ([builder.renumberNotes]).
		label = strings.TrimSpace(cit.TextContent())
	}
	var pn *pageNote
	if label == "" && restart == "page" {
		start, _ := intconv.Atoi(cfg.A(odf.NSText, "start-value"))
		pn = &pageNote{prefix: cfg.A(odf.NSStyle, "num-prefix"), suffix: cfg.A(odf.NSStyle, "num-suffix"), format: cfg.A(odf.NSStyle, "num-format"), start: max(-intconv.MaxCountStart, min(start, intconv.MaxCountStart))}
		if pn.format == "" {
			pn.format = "1"
		}
	}
	if label == "" {
		// An absent or unreadable text:start-value counts from 0, Atoi's
		// result on an error.
		start, _ := intconv.Atoi(cfg.A(odf.NSText, "start-value"))
		start = max(-intconv.MaxCountStart, min(start, intconv.MaxCountStart))
		format := cfg.A(odf.NSStyle, "num-format")
		if format == "" {
			// Writer numbers footnotes in arabic and endnotes in lower-case
			// roman numerals.
			format = "1"
			if class == "endnote" {
				format = "i"
			}
		}
		label = cfg.A(odf.NSStyle, "num-prefix") + formatNumber(count+start, format) + cfg.A(odf.NSStyle, "num-suffix")
	}
	at := t
	at.under, at.through, at.over = decoLine{}, decoLine{}, decoLine{}
	if name := cfg.A(odf.NSText, "citation-body-style-name"); name != "" && b.styles.Style(b.scope, odf.FamilyText, name) != nil {
		at = b.spanText(at, name)
	} else {
		at.pos, at.rel, at.auto = noteAnchorRaise, noteAnchorScale, 1
	}
	call := b.run(label, at)
	ws.space = false

	// The number in the note area takes the text properties of the
	// note's first paragraph, then the citation style the configuration
	// names for it.
	bodyEl := c.Child(odf.NSText, "note-body")
	para := b.notePara(cfg, class)
	for _, p := range bodyEl.Children {
		if p.Is(odf.NSText, "p") || p.Is(odf.NSText, "h") {
			if p.A(odf.NSText, "style-name") != "" {
				para = b.paraStyleName(p)
			}
			break
		}
	}
	bt := b.paraText(para)
	if name := cfg.A(odf.NSText, "citation-style-name"); name != "" {
		bt = b.spanText(bt, name)
	}
	saved := b.hf
	b.hf = nil
	restore := b.comments.apart()
	b.boxed++
	cell := b.cellStyle
	b.cellStyle = ""
	body := b.blocks(bodyEl, blockCtx{depth: depth, defStyle: b.notePara(cfg, class)})
	b.cellStyle = cell
	b.boxed--
	restore()
	b.hf = saved
	prefix := b.run(label, bt)
	if pn != nil {
		pn.texts = append(textNodes(call), textNodes(prefix)...)
		b.notes.perPage = append(b.notes.perPage, pn)
	}
	// The call links to its note's number and the number back to the
	// call, as Writer exports a note.
	callID, noteID := b.newID(noteCallKind), b.newID("note")
	call.ID, call.Href = callID, "#"+noteID
	if pn != nil {
		pn.call = callID
	}
	prefix.ID, prefix.Href = noteID, "#"+callID
	// Each link is a Link element, as ISO 14289-1, 7.18.1 asks of every
	// link annotation (ISO 32000-1, 14.8.4.4.2).
	for _, l := range []*layout.Node{call, prefix} {
		if l.Kind == layout.Element && l.Role == "" {
			l.Role = "Link"
		}
	}
	if len(body) > 0 && body[0].Style.Display != css.Table && body[0].Style.TextIndent.Value < 0 {
		// Writer sets the number in a hanging first-line indent and
		// starts the text at the paragraph's indent, as a list label.
		// The number is an inline box padded at its end to the indent: it
		// sits on one of the paragraph's lines and grows none, where a box
		// of its own would take a line of the paragraph's spacing.
		ps := baseStyle()
		applyText(ps, bt, false)
		ps.Display = css.Inline
		end := css.Right
		if body[0].Style.Direction == css.RTL {
			end = css.Left
		}
		ps.Padding[end] = css.Pts(max(-body[0].Style.TextIndent.Value-b.textWidth(label, ps), 0))
		prefix = b.node(&layout.Node{Kind: layout.Element, Style: ps, Children: []*layout.Node{prefix}})
	}
	if len(body) > 0 && body[0].Style.Display != css.Table {
		body[0].Children = append([]*layout.Node{prefix}, body[0].Children...)
	} else {
		body = append([]*layout.Node{b.node(&layout.Node{Kind: layout.Element, Style: blockOf(bt), Children: []*layout.Node{prefix}})}, body...)
	}
	bst := baseStyle()
	bst.Display = css.Block
	nb := b.node(&layout.Node{Kind: layout.Element, Style: bst, Role: "Note", Children: b.wrapLists(body, 0)})
	for i := len(b.notes.sections) - 1; i >= 0; i-- {
		if sn := b.notes.sections[i]; sn.classes[class] {
			sn.bodies = append(sn.bodies, nb)
			*out = append(*out, call)
			return
		}
	}
	if class == "endnote" || cfg.A(odf.NSText, "footnotes-position") == "document" {
		b.notes.ends = append(b.notes.ends, nb)
		*out = append(*out, call)
		return
	}
	call.Footnote = nb
	*out = append(*out, call)
}

// notePara returns the default paragraph style of a note class's bodies:
// text:default-style-name of its configuration, else Writer's "Footnote"
// or "Endnote".
func (b *builder) notePara(cfg *odf.Element, class string) string {
	if n := cfg.A(odf.NSText, "default-style-name"); n != "" {
		return n
	}
	if class == "endnote" {
		return "Endnote"
	}
	return "Footnote"
}

// blockOf returns a block of the text properties t.
func blockOf(t textState) *css.Style {
	st := baseStyle()
	applyText(st, t, false)
	st.Display = css.Block
	return st
}

// endnotes returns the block of the endnotes, laid out on a page of their
// own after the text as Writer does, nil when there are none.
func (b *builder) endnotes() *layout.Node {
	if b.notes == nil || len(b.notes.ends) == 0 {
		return nil
	}
	st := baseStyle()
	st.Display = css.Block
	st.BreakBefore = css.Page
	return b.node(&layout.Node{Kind: layout.Element, Style: st, Children: b.notes.ends})
}

// sectionNotes starts collecting the notes of the section of style name,
// for the note classes its section properties hold a
// text:notes-configuration of (ODF 1.3 Part 3, 16.29.3 and 17.11: Writer
// collects such notes at the end of the section), and returns the
// function that stops and returns the blocks to set after the section's
// text: the separator of the page layout's footnotes, then the notes. It
// returns nil when the section collects nothing.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/footnote-collect-at-end-of-section.fodt
//     prints the two footnotes of each of its two sections under the
//     section's line, a 0.5 point rule a quarter of the area wide 2.85
//     points below that line and the notes 2.85 points below the rule,
//     the second section's line right after the first's notes; each rule
//     filled and stroked at 0.1 pt, which raises the page's layout from
//     0.544 to 0.995.
func (b *builder) sectionNotes(name string) func() []*layout.Node {
	st := b.styles.Style(b.scope, odf.FamilySection, name)
	if st == nil || st.El == nil {
		return nil
	}
	classes := map[string]bool{}
	restart, from := false, 0
	for _, pr := range st.El.All(odf.NSStyle, "section-properties") {
		for _, cfg := range pr.All(odf.NSText, "notes-configuration") {
			if c := cfg.A(odf.NSText, "note-class"); c == "endnote" {
				classes[c] = true
			} else {
				classes["footnote"] = true
				if v, err := intconv.Atoi(cfg.A(odf.NSText, "start-value")); err == nil {
					restart, from = true, max(-intconv.MaxCountStart, min(v, intconv.MaxCountStart))
				}
			}
		}
	}
	if len(classes) == 0 {
		return nil
	}
	if b.notes == nil {
		b.notes = &noteState{counts: map[string]int{}}
	}
	if restart {
		// A section that restarts its footnotes numbers its first one with
		// its text:start-value, counted from 1 where the document's count
		// starts from 0: Writer's chapter count starts again there.
		main, _ := intconv.Atoi(b.styles.Notes["footnote"].A(odf.NSText, "start-value"))
		b.notes.inChapter = 0
		b.notes.chapterBase = from - 1 - max(-intconv.MaxCountStart, min(main, intconv.MaxCountStart))
	}
	sn := &sectionNotes{classes: classes}
	b.notes.sections = append(b.notes.sections, sn)
	return func() []*layout.Node {
		b.notes.sections = b.notes.sections[:len(b.notes.sections)-1]
		if len(sn.bodies) == 0 {
			return nil
		}
		r := b.pageRule()
		rule := baseStyle()
		rule.Display = css.Block
		rule.Width = css.Dimension{Kind: css.Percent, Value: r.Width}
		rule.Margin[css.Top], rule.Margin[css.Bottom] = css.Pts(r.SpaceAbove), css.Pts(r.SpaceBelow)
		col := r.Color
		if col.A == 0 {
			col = css.Color{A: 1}
		}
		rule.Border[css.Top] = css.Border{Width: r.Thickness, Style: r.Line, Color: col}
		if r.Outlined && r.Line == css.Solid && r.Thickness > 0 {
			// Writer fills the rule and strokes its outline at a hairline:
			// a block of its colour whose four sides are each stroked at
			// the thinnest stroke, the room it takes unchanged.
			const half = css.MinBorderStroke / 2
			rule.Height = css.Pts(r.Thickness)
			rule.BackgroundColor = col
			rule.Border = [4]css.Border{}
			for i := range rule.Border {
				rule.Border[i] = css.Border{Width: half, Style: css.Solid, Color: col}
			}
			rule.Margin[css.Top], rule.Margin[css.Bottom] = css.Pts(r.SpaceAbove-half), css.Pts(r.SpaceBelow-half)
			strokeBorders(rule)
		}
		switch r.Align {
		case css.AlignCenter:
			rule.Margin[css.Left], rule.Margin[css.Right] = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
		case css.AlignRight:
			rule.Margin[css.Left] = css.Dimension{Kind: css.Auto}
		case css.AlignLeft, css.AlignStart, css.AlignEnd, css.AlignJustify, css.AlignJustifyAll, css.AlignAuto:
			// footnoteRule sets left, centre or right alone.
		}
		return append([]*layout.Node{b.node(&layout.Node{Kind: layout.Element, Style: rule})}, sn.bodies...)
	}
}

// pageRule returns the separator of the footnotes of the page being built,
// Writer's default rule when it names none.
func (b *builder) pageRule() *layout.FootnoteRule {
	if g := b.currentGeom(); g != nil && g.box.FootnoteRule != nil {
		return g.box.FootnoteRule
	}
	return footnoteRule(odf.Props{})
}

// pageNote is a footnote numbered on each page (ODF 1.3, Part 3, 19.796
// text:start-numbering-at page): its call's ID, the text nodes that draw
// its number, and the configuration's prefix, suffix, format and start.
type pageNote struct {
	call, prefix, suffix, format string
	texts                        []*layout.Node
	start                        int
}

// maxNotePasses caps the layouts that renumber the footnotes numbered on
// each page. Anti-DoS guard, not spec-mandated: a number set once its
// page is known moves a call to another page rarely; a second layout
// settles it.
const maxNotePasses = 2

// renumberNotes numbers the footnotes numbered on each page from where
// their calls landed, anchors the layout's: the notes whose calls share a
// page count from the start value on that page, in document order. It
// reports whether a number changed, which calls for another layout.
//
// # Corpus evidence
//
//   - probe, odt: Writer numbers the footnotes of three pages under
//     text:start-numbering-at page 1 and 2, 1 and 2, then 1, and under
//     chapter 1, 2 and 3 then 1 and 2 after a heading of outline level 1,
//     whatever their saved citations say.
func (b *builder) renumberNotes(anchors map[string]typeset.Dest) bool {
	if b.notes == nil {
		return false
	}
	changed := false
	page, k := -1, 0
	for _, pn := range b.notes.perPage {
		dest, ok := anchors[pn.call]
		if !ok {
			continue
		}
		if dest.Page != page {
			page, k = dest.Page, 0
		}
		k++
		label := pn.prefix + formatNumber(k+pn.start, pn.format) + pn.suffix
		for _, t := range pn.texts {
			if t.Text != label {
				t.Text, changed = label, true
			}
		}
	}
	return changed
}

// textNodes returns the text nodes of the tree n.
func textNodes(n *layout.Node) []*layout.Node {
	if n.Kind == layout.Text {
		return []*layout.Node{n}
	}
	var out []*layout.Node
	for _, k := range n.Children {
		out = append(out, textNodes(k)...)
	}
	return out
}
