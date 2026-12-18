package odt

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxIndexPasses bounds the layouts a document with an updated index
// takes: 3. Anti-DoS guard, not spec-mandated: the second layout numbers
// the entries, a third one settles a table that moved its own headings
// to other pages, and a table that keeps moving them is left as the last
// pass drew it.
const maxIndexPasses = 3

// maxUpdatedIndexes caps the indexes of a document the update rebuilds;
// those past it print as stored, with a warning. Anti-DoS guard, not spec-mandated: a
// document holds a table of contents and an index of figures or two, and
// each rebuilt index reads every source paragraph on every pass.
const maxUpdatedIndexes = 32

// indexRoom reports whether the update rebuilds one more index, warning
// once of the first it leaves as stored.
func (b *builder) indexRoom() bool {
	if len(b.tocs) < maxUpdatedIndexes {
		return true
	}
	b.warn("index-count", warn.LimitReached, warn.Omitted, fmt.Sprintf("the document holds more than %d indexes to update; the rest print as stored", maxUpdatedIndexes))
	return false
}

// paraCost returns what the paragraph p of an index holds once built, in
// units of [limits.StyleCost]: every element of its markup becomes a node
// of a computed style of its own, the paragraph's a second one for its
// right tab, and its text is copied, a unit for each StyleCost bytes.
// Each index rebuilt builds its entries anew, so an entry template of
// many parts or of long spans costs that much for every entry.
//
// # Corpus evidence
//
//   - probe, odt: 10,000 caption index entries of the default template
//     hold 257 MiB built, about 26 KiB an entry of five elements.
func paraCost(p *odf.Element) int64 {
	units, text := int64(1), int64(0)
	stack := []*odf.Element{p}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		units++
		text += int64(len(cur.Text))
		stack = append(stack, cur.Children...)
	}
	return units + text/limits.StyleCost
}

// Kinds of updated index.
const (
	indexContents = iota // text:table-of-content
	indexCaptions        // text:illustration-index, text:table-index
)

// toc is an index of the body, a table of contents or a caption index,
// regenerated from the document before printing, as Writer does when
// asked to update its indexes.
type toc struct {
	kind int
	node *layout.Node
	// src is the index's source element (ODF 1.3, Part 3, 8.3.2, 8.4.2,
	// 8.5.2): what it takes entries from, and their templates.
	src *odf.Element
	ctx blockCtx
	// seq is the sequence a caption index lists and format how an entry
	// shows its caption (text:caption-sequence-format).
	seq, format string
	// sig is the entries the node holds, to tell a pass that changed
	// nothing.
	sig string
}

// indexSource is a paragraph an updated index may take an entry from, in
// document order: a heading, a paragraph holding index marks or a caption,
// a paragraph of a style an index names.
type indexSource struct {
	node *layout.Node
	// style is the paragraph's common style name.
	style string
	// heading is the paragraph's index in builder headings, -1 for none.
	heading int
	marks   []tocMark
	caps    []caption
}

// tocMark is a table of contents mark (ODF 1.3, Part 3, 8.1.3 to 8.1.5):
// the entry's text and outline level.
type tocMark struct {
	text  string
	level int
}

// caption is a sequence field of a paragraph (7.4.13): its name, the
// paragraph's text before it, its value and the text after it.
type caption struct {
	name, before, value, after string
}

// indexNeeds is what the body's updated indexes take entries from,
// beyond the headings: the paragraph styles the tables of contents name
// and the sequences the caption indexes list; any reports a body that
// holds an index the update rebuilds.
type indexNeeds struct {
	styles, seqs map[string]bool
	any          bool
}

// tableOfContent builds a text:table-of-content (ODF 1.3, Part 3, 8.3):
// its saved index body, which [builder.updateTOCs] replaces once the
// headings' pages are known when the indexes are updated.
//
// The TOC element sits in a Sect of its own: an index is a section of the
// document, named and protected as a text:section is (8.3.1). The Sect
// also keeps the table where a reader of PDF 2.0 accepts it: in a frame,
// whose Figure holds a Sect but no TOC (ISO 32005, Table 5), and when a
// PDF 2.0 file writes the table as a Div, its entries not linking to their
// headings (ISO 14289-2, 8.2.5.8), whose Caption a Div straight under the
// Document may not hold (ISO 14289-2, 8.2.5.27).
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/abi11870-2.odt's table of contents, whose
//     entries do not link, left its Caption in a Div under the Document,
//     which veraPDF rejects under both clauses; in a Sect it passes.
//   - libreoffice/odt: layout/ToC-in-linked-frame-on-first-page-style.fodt
//     holds its table in a frame: a TOC straight under the frame's Figure
//     fails ISO 32005, Table 5 in veraPDF.
func (b *builder) tableOfContent(c *odf.Element, ctx blockCtx) []*layout.Node {
	st := baseStyle()
	st.Display = css.Block
	n := b.node(&layout.Node{Kind: layout.Element, Style: st, Role: "TOC"})
	n.Children = b.blocks(c.Child(odf.NSText, "index-body"), ctx)
	for _, k := range n.Children {
		tocRole(k, "TOCI")
	}
	if b.updateIndexes && b.indexRoom() {
		b.tocs = append(b.tocs, &toc{kind: indexContents, node: n, src: c.Child(odf.NSText, "table-of-content-source"), ctx: ctx})
	}
	sect := baseStyle()
	sect.Display = css.Block
	return []*layout.Node{b.node(&layout.Node{Kind: layout.Element, Style: sect, Role: "Sect", Children: []*layout.Node{n}})}
}

// captionIndex builds a text:illustration-index or text:table-index (ODF
// 1.3, Part 3, 8.4 and 8.5): its saved index body, which
// [builder.updateTOCs] replaces from the captions its sequence numbers
// when the indexes are updated. Without the update, or for an index of
// objects rather than captions (text:use-caption false), it prints as
// stored.
func (b *builder) captionIndex(c *odf.Element, ctx blockCtx) []*layout.Node {
	src := c.Child(odf.NSText, c.Name.Local+"-source")
	if !b.updateIndexes || src == nil || src.A(odf.NSText, "use-caption") == "false" || src.A(odf.NSText, "caption-sequence-name") == "" || !b.indexRoom() {
		return b.blocks(c.Child(odf.NSText, "index-body"), ctx)
	}
	st := baseStyle()
	st.Display = css.Block
	n := b.node(&layout.Node{Kind: layout.Element, Style: st})
	n.Children = b.blocks(c.Child(odf.NSText, "index-body"), ctx)
	b.tocs = append(b.tocs, &toc{
		kind: indexCaptions, node: n, src: src, ctx: ctx,
		seq: src.A(odf.NSText, "caption-sequence-name"), format: src.A(odf.NSText, "caption-sequence-format"),
	})
	return []*layout.Node{n}
}

// tocRole tags n, a paragraph of a table of contents, as role: an entry
// is a TOCI and the title a Caption, as a TOC holds only TOC, TOCI and
// Caption elements (ISO 32000-1, 14.8.4.3.2, Table 333; ISO 14289-1,
// 7.2). A node of another role, such as a section, keeps it.
func tocRole(n *layout.Node, role string) {
	if n.Role == "P" || (len(n.Role) == 2 && n.Role[0] == 'H') {
		n.Role = role
	}
}

// needs returns what the body's indexes take entries from beyond the
// headings, read once from their sources: the styles of the tables of
// contents that use additional styles (text:use-index-source-styles,
// 8.3.2) and the sequences of the caption indexes.
func (b *builder) needs() indexNeeds {
	if b.indexNeeds != nil {
		return *b.indexNeeds
	}
	nd := indexNeeds{styles: map[string]bool{}, seqs: map[string]bool{}}
	b.indexNeeds = &nd
	stack := []*odf.Element{odf.Section(b.pkg.Content, "body")}
	for steps := 0; len(stack) > 0 && steps < odf.MaxElements; steps++ {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil || cur.IsText() {
			continue
		}
		if cur.Name.Space == odf.NSText {
			switch cur.Name.Local {
			case "table-of-content-source":
				nd.any = true
				if cur.A(odf.NSText, "use-index-source-styles") == "true" {
					for _, ss := range cur.All(odf.NSText, "index-source-styles") {
						for _, s := range ss.All(odf.NSText, "index-source-style") {
							nd.styles[s.A(odf.NSText, "style-name")] = true
						}
					}
				}
				continue
			case "illustration-index-source", "table-index-source":
				if name := cur.A(odf.NSText, "caption-sequence-name"); name != "" {
					nd.seqs[name], nd.any = true, true
				}
				continue
			}
		}
		stack = append(stack, cur.Children...)
	}
	return nd
}

// recordSource records the paragraph n, built from el of style name, as a
// source of the updated indexes when it is one: a heading (heading, the
// index in builder headings, else -1), a paragraph holding table of
// contents marks or a caption of a sequence an index lists, or a
// paragraph of a style a table of contents names. It gives n an ID to
// link to. Past [office.MaxIndexEntries] sources the rest are left out.
func (b *builder) recordSource(n *layout.Node, el *odf.Element, name string, heading int) {
	if !b.updateIndexes {
		return
	}
	nd := b.needs()
	if !nd.any {
		// A document without an index records nothing: it converts as
		// without the update.
		return
	}
	src := indexSource{node: n, style: b.commonStyle(name), heading: heading}
	scanSource(el, nd, &src)
	if heading < 0 && len(src.marks) == 0 && len(src.caps) == 0 && !nd.styles[src.style] {
		return
	}
	if len(b.sources) >= office.MaxIndexEntries {
		b.warn("index-entries", warn.LimitReached, warn.Omitted, fmt.Sprintf("the indexes take entries from %d paragraphs; the rest are left out", office.MaxIndexEntries))
		return
	}
	if n.ID == "" {
		n.ID = b.newID("ix")
	}
	b.sources = append(b.sources, src)
}

// scanSource reads the table of contents marks and the captions of the
// paragraph el into src: a text:toc-mark's string value, the text between
// a text:toc-mark-start and its end in the paragraph, and each
// text:sequence of a name nd lists with the text around it. A range's
// text is read as the stretch of the paragraph's text between its start
// and its end, the paragraph's end for one left open, so that a paragraph
// of many open ranges reads its text once.
func scanSource(el *odf.Element, nd indexNeeds, src *indexSource) {
	var text strings.Builder
	// from and to are where the text of each mark of src.marks starts and
	// ends in the paragraph's text, to -1 while its range is open; open
	// holds the marks of a range being read by their text:id, in order.
	var from, to []int
	open := map[string][]int{}
	var walk func(e *odf.Element, depth int)
	walk = func(e *odf.Element, depth int) {
		for _, c := range e.Children {
			if c.IsText() {
				text.WriteString(c.Text)
				continue
			}
			if c.Name.Space == odf.NSText {
				switch c.Name.Local {
				case "toc-mark":
					src.marks = append(src.marks, tocMark{text: c.A(odf.NSText, "string-value"), level: markLevel(c)})
					from, to = append(from, 0), append(to, 0)
					continue
				case "toc-mark-start":
					id := c.A(odf.NSText, "id")
					open[id] = append(open[id], len(src.marks))
					src.marks = append(src.marks, tocMark{level: markLevel(c)})
					from, to = append(from, text.Len()), append(to, -1)
					continue
				case "toc-mark-end":
					if ids := open[c.A(odf.NSText, "id")]; len(ids) > 0 {
						to[ids[0]] = text.Len()
						open[c.A(odf.NSText, "id")] = ids[1:]
					}
					continue
				case "sequence":
					if nd.seqs[c.A(odf.NSText, "name")] {
						src.caps = append(src.caps, caption{name: c.A(odf.NSText, "name"), before: text.String(), value: c.TextContent()})
					}
				case "note", "tracked-changes":
					continue
				}
			}
			if depth < odf.MaxDepth {
				walk(c, depth+1)
			}
		}
	}
	walk(el, 0)
	whole := text.String()
	for i := range src.caps {
		c := &src.caps[i]
		c.after = whole[min(len(c.before)+len(c.value), len(whole)):]
	}
	for i := range src.marks {
		if to[i] < 0 {
			to[i] = len(whole)
		}
		if to[i] > from[i] {
			src.marks[i].text = whole[from[i]:to[i]]
		}
		src.marks[i].text = entryText(src.marks[i].text)
	}
}

// maxEntryText caps the bytes of text an index entry takes from a mark or
// a caption. Anti-DoS guard, not spec-mandated: an entry is a line, and
// every index rebuilt copies its text, where a mark's string value or a
// caption's paragraph may be a whole document long. A heading's entry is
// its outline title, cut at [maxOutlineTitleRunes].
const maxEntryText = 4 * maxOutlineTitleRunes

// entryText returns the text of parts joined, its leading and trailing
// spaces dropped, cut to [maxEntryText] bytes at a character boundary
// before it is copied.
func entryText(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		if cut := maxEntryText - b.Len(); len(p) > cut {
			for cut > 0 && !utf8.RuneStart(p[cut]) {
				cut--
			}
			b.WriteString(p[:cut])
			break
		}
		b.WriteString(p)
	}
	return strings.TrimSpace(b.String())
}

// markLevel returns the outline level of a table of contents mark, 1
// when it states none (ODF 1.3, Part 3, 19.844.4).
func markLevel(c *odf.Element) int {
	if lv, err := intconv.Atoi(c.A(odf.NSText, "outline-level")); err == nil && lv > 0 {
		return min(lv, odf.MaxListLevels)
	}
	return 1
}

// sourcePage returns the page number the source node landed on in the
// layout res, in the number format of its page, "" for one that landed
// nowhere or before any layout, res nil.
func (b *builder) sourcePage(res *layout.Result, n *layout.Node) string {
	if res == nil {
		return ""
	}
	d, ok := res.Anchors[n.ID]
	if !ok || d.Page < 1 || d.Page > len(b.pages.entries) {
		return ""
	}
	e := b.pages.entries[d.Page-1]
	format := "1"
	if e.geom != nil {
		format = e.geom.format
	}
	return formatNumber(e.number, format)
}

// updateTOCs rebuilds every updated index from its sources and the pages
// the layout res put them on, or with blank page numbers for res nil, as Writer's index update does (ODF 1.3,
// Part 3, 8.3 to 8.6): the title of its title template, then one
// paragraph per entry, laid out by the entry template of its level. It
// reports whether any index changed.
func (b *builder) updateTOCs(res *layout.Result) bool {
	pages := make([]string, len(b.sources))
	for i, s := range b.sources {
		pages[i] = b.sourcePage(res, s.node)
	}
	changed := false
	budget := office.MaxIndexEntries
	for _, t := range b.tocs {
		// The entries are charged as the first pass builds them; a later
		// pass replaces them by as many.
		kids, sig, err := b.tocBody(t, pages, &budget, t.sig == "")
		if err != nil {
			b.stop(err)
			return false
		}
		if sig == t.sig {
			continue
		}
		t.sig = sig
		t.node.Children = kids
		changed = true
	}
	return changed
}

// entry is one entry of an updated index: its level, the chapter number
// and text it shows, its page, and the node it links to.
type entry struct {
	level             int
	label, text, page string
	target            *layout.Node
}

// entries returns the entries of the index t from the sources, whose
// pages are pages, at most budget of them, which it lowers.
func (b *builder) entries(t *toc, pages []string, budget *int) []entry {
	var out []entry
	add := func(e entry) bool {
		if *budget <= 0 {
			b.warn("index-entries", warn.LimitReached, warn.Omitted, fmt.Sprintf("the indexes hold more than %d entries; the rest are left out", office.MaxIndexEntries))
			return false
		}
		*budget--
		out = append(out, e)
		return true
	}
	if t.kind == indexCaptions {
		for i, s := range b.sources {
			for _, c := range s.caps {
				if c.name != t.seq {
					continue
				}
				// caption-sequence-format (19.725): the whole caption, its
				// category and number, or the text after them.
				text := entryText(c.before, c.value, c.after)
				switch t.format {
				case "category-and-value":
					text = entryText(c.before, c.value)
				case "caption":
					text = entryText(strings.TrimLeft(c.after, " :.-\u2013\u2014\t"))
				}
				if !add(entry{level: 1, text: text, page: pages[i], target: s.node}) {
					return out
				}
			}
		}
		return out
	}
	maxLevel := odf.MaxListLevels
	if lv, err := intconv.Atoi(t.src.A(odf.NSText, "outline-level")); err == nil && lv > 0 {
		maxLevel = lv
	}
	useOutline := t.src.A(odf.NSText, "use-outline-level") != "false"
	useMarks := t.src.A(odf.NSText, "use-index-marks") != "false"
	styles := map[string]int{}
	if t.src.A(odf.NSText, "use-index-source-styles") == "true" {
		for _, ss := range t.src.All(odf.NSText, "index-source-styles") {
			lv, err := intconv.Atoi(ss.A(odf.NSText, "outline-level"))
			if err != nil || lv < 1 || lv > maxLevel {
				continue
			}
			for _, s := range ss.All(odf.NSText, "index-source-style") {
				styles[s.A(odf.NSText, "style-name")] = lv
			}
		}
	}
	for i, s := range b.sources {
		switch {
		case s.heading >= 0 && useOutline:
			h := b.headings[s.heading]
			if h.level <= maxLevel && !add(entry{level: h.level, label: h.label, text: h.text, page: pages[i], target: s.node}) {
				return out
			}
		case s.heading < 0 && styles[s.style] > 0:
			if !add(entry{level: styles[s.style], text: headingTitle(s.node), page: pages[i], target: s.node}) {
				return out
			}
		}
		if !useMarks {
			continue
		}
		for _, m := range s.marks {
			if m.level <= maxLevel && !add(entry{level: m.level, text: m.text, page: pages[i], target: s.node}) {
				return out
			}
		}
	}
	return out
}

// tocBody returns the paragraphs of the index t and their signature, the
// pages of the sources being pages, its entries counted against budget.
// With charge set it charges each paragraph to the conversion's budget
// before it builds it, and fails once the budget is spent.
func (b *builder) tocBody(t *toc, pages []string, budget *int, charge bool) ([]*layout.Node, string, error) {
	var sig strings.Builder
	var paras []*odf.Element
	title, titleStyle := "", ""
	if t.kind == indexContents {
		// Without a title template Writer titles the table "Table of
		// Contents" in its "Contents Heading" style.
		title, titleStyle = "Table of Contents", "Contents_20_Heading"
	}
	if tt := t.src.Child(odf.NSText, "index-title-template"); tt != nil {
		title, titleStyle = strings.TrimSpace(tt.TextContent()), tt.A(odf.NSText, "style-name")
	}
	mem := limits.BudgetFrom(b.ctx)
	add := func(p *odf.Element) error {
		if charge {
			if err := mem.ChargeUnits(paraCost(p), limits.StyleCost, "index entries"); err != nil {
				return err
			}
		}
		paras = append(paras, p)
		return nil
	}
	if title != "" {
		if err := add(para(titleStyle, &odf.Element{Text: title})); err != nil {
			return nil, "", err
		}
		sig.WriteString(title)
	}
	templates := map[int]*odf.Element{}
	defStyle := "Contents_20_"
	switch t.kind {
	case indexContents:
		for _, tm := range t.src.All(odf.NSText, "table-of-content-entry-template") {
			if lv, err := intconv.Atoi(tm.A(odf.NSText, "outline-level")); err == nil {
				templates[lv] = tm
			}
		}
	case indexCaptions:
		kind := strings.TrimSuffix(t.src.Name.Local, "-source")
		templates[1] = t.src.Child(odf.NSText, kind+"-entry-template")
		defStyle = "Illustration_20_Index_20_"
		if kind == "table-index" {
			defStyle = "Table_20_index_20_"
		}
	}
	for _, e := range b.entries(t, pages, budget) {
		tm := templates[e.level]
		style := defStyle + strconv.Itoa(e.level)
		if tm != nil && tm.A(odf.NSText, "style-name") != "" {
			style = tm.A(odf.NSText, "style-name")
		}
		if err := add(para(style, b.tocEntry(tm, e)...)); err != nil {
			return nil, "", err
		}
		sig.WriteString("\x00" + e.label + e.text + "\x01" + e.page)
	}
	ctx := t.ctx
	out := make([]*layout.Node, 0, len(paras))
	for i, p := range paras {
		role := "TOCI"
		if i == 0 && title != "" {
			role = "Caption"
		}
		for _, k := range b.block(p, &ctx) {
			if t.kind == indexContents {
				tocRole(k, role)
			}
			out = append(out, k)
		}
	}
	b.spacing(out)
	b.rightTabs(out)
	return out, sig.String(), nil
}

// para returns a text:p of the style name holding kids.
func para(style string, kids ...*odf.Element) *odf.Element {
	p := &odf.Element{Name: xmlName(odf.NSText, "p"), Children: kids}
	if style != "" {
		p.Attr = append(p.Attr, xmlAttr(odf.NSText, "style-name", style))
	}
	return p
}

// tocEntry returns the content of the entry e from the entry template tm
// (ODF 1.3, Part 3, 8.6.4 to 8.6.10): the chapter number, the text, the
// tab stop, the page number and the literal spans, linked to the entry's
// source between the link start and end; nil tm takes Writer's default,
// chapter, text, a right tab with dots, page.
func (b *builder) tocEntry(tm *odf.Element, e entry) []*odf.Element {
	parts := []*odf.Element{
		{Name: xmlName(odf.NSText, "index-entry-link-start")},
		{Name: xmlName(odf.NSText, "index-entry-chapter")},
		{Name: xmlName(odf.NSText, "index-entry-text")},
		{Name: xmlName(odf.NSText, "index-entry-tab-stop"), Attr: []xml.Attr{xmlAttr(odf.NSStyle, "type", "right"), xmlAttr(odf.NSStyle, "leader-char", ".")}},
		{Name: xmlName(odf.NSText, "index-entry-page-number")},
		{Name: xmlName(odf.NSText, "index-entry-link-end")},
	}
	if tm != nil {
		parts = tm.Children
	}
	var out []*odf.Element
	var link *odf.Element
	add := func(el *odf.Element) {
		if link != nil {
			link.Children = append(link.Children, el)
		} else {
			out = append(out, el)
		}
	}
	span := func(style, s string) *odf.Element {
		if s == "" {
			return nil
		}
		el := &odf.Element{Name: xmlName(odf.NSText, "span"), Children: []*odf.Element{{Text: s}}}
		if style != "" {
			el.Attr = append(el.Attr, xmlAttr(odf.NSText, "style-name", style))
		}
		return el
	}
	for i, p := range parts {
		if p.IsText() || p.Name.Space != odf.NSText {
			continue
		}
		var el *odf.Element
		style := p.A(odf.NSText, "style-name")
		switch p.Name.Local {
		case "index-entry-link-start":
			link = &odf.Element{Name: xmlName(odf.NSText, "a"), Attr: []xml.Attr{xmlAttr(odf.NSXLink, "href", "#"+e.target.ID)}}
			if style != "" {
				link.Attr = append(link.Attr, xmlAttr(odf.NSText, "style-name", style))
			}
			out = append(out, link)
		case "index-entry-link-end":
			link = nil
		case "index-entry-chapter":
			el = span(style, chapterNumber(e.label, textFollows(parts[i+1:])))
		case "index-entry-text":
			el = span(style, e.text)
		case "index-entry-page-number":
			el = span(style, e.page)
		case "index-entry-span":
			el = span(style, p.TextContent())
		case "index-entry-tab-stop":
			el = &odf.Element{Name: xmlName(odf.NSText, "tab")}
		}
		if el != nil {
			add(el)
		}
	}
	return out
}

// chapterNumber returns what an entry's chapter number shows (ODF 1.3,
// Part 3, 8.6.5): the heading's number with its prefix and suffix, and a
// space after it when the entry's text comes next and the number does not
// end with a space or a tab, as Writer separates the two.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/abi11870-2.odt: Writer prints "1.
//     Übersetzung" for a heading numbered " 1." in label width and
//     position mode, which draws "1.Übersetzung" in the body.
//   - probe, odt: gotenberg/gotenberg:9.10.3 with updateIndexes prints
//     "[1. Level" for headings of suffix "." followed by a tab, a space or
//     nothing and in label width and position mode, "[1. Level" for suffix
//     ". ", and "[1.|Level" when a span "|" comes between the number and
//     the text.
func chapterNumber(label string, textNext bool) string {
	if textNext && label != "" && !strings.HasSuffix(label, " ") && !strings.HasSuffix(label, "\t") {
		return label + " "
	}
	return label
}

// textFollows reports that the next element of an entry template's rest
// is its text, text:index-entry-text.
func textFollows(rest []*odf.Element) bool {
	for _, p := range rest {
		if p.IsText() || p.Name.Space != odf.NSText {
			continue
		}
		return p.Name.Local == "index-entry-text"
	}
	return false
}

// rightTabs gives each entry paragraph of kids a right tab stop at its
// end edge, dotted, for the tab Writer sets there: the page area's width
// less the paragraph's end margin. A stop is measured from the
// paragraph's content box (see [builder.tabStops]), so the paragraph's
// start margin comes off too: an entry of an indented level ends its
// page number at the same edge as the entries of level 1.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/abi11870-2.odt: the entries of levels 2
//     and 3, indented 0.499 and 0.998 cm, end their page numbers at the
//     page area's right edge, as level 1's do.
//
// The entries of one level share their paragraph style, so each style
// gains its stop once and its entries share the result ([builder.share]).
func (b *builder) rightTabs(kids []*layout.Node) {
	area := b.areaWidth()
	done := map[*css.Style]*css.Style{}
	for _, n := range kids {
		if !hasRightTab(n) {
			continue
		}
		if st, ok := done[n.Style]; ok {
			n.Style = st
			continue
		}
		st := *n.Style
		pos := area - st.Margin[css.Right].Value - st.Margin[css.Left].Value
		stops := []css.TabStop{}
		for _, s := range st.TabStops {
			if s.Pos < pos {
				stops = append(stops, s)
			}
		}
		stops = append(stops, css.TabStop{Pos: pos, Align: css.TabRight, Leader: css.TabLeaderDots})
		st.TabStops = stops
		shared := b.share(&st)
		done[n.Style] = shared
		n.Style = shared
	}
}

// hasRightTab reports a paragraph built from an entry with a right tab:
// one whose content holds a tab character.
func hasRightTab(n *layout.Node) bool {
	stack := []*layout.Node{n}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.Kind == layout.Text && strings.Contains(cur.Text, "\t") {
			return true
		}
		stack = append(stack, cur.Children...)
	}
	return false
}

// areaWidth returns the width of the first page's area.
func (b *builder) areaWidth() float64 {
	if len(b.pages.instances) == 0 {
		return defaultPageWidth - 2*defaultPageMargin
	}
	g := b.pages.geom(b.pages.instances[0].master, false, true)
	return g.box.Width - g.box.Margin[css.Left] - g.box.Margin[css.Right]
}
