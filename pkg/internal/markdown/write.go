package markdown

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/tagging"
	"github.com/gotenberg/litho/pkg/internal/typography"
)

// Page is one page the writer reads.
type Page struct {
	// Page is the page of the document.
	Page *document.Page
	// Index is its 0-based index in the document's page tree.
	Index int
}

// Content is what the writer reads of one page, as the caller extracted it.
type Content struct {
	// Shown is the text the page shows, extracted from the operations
	// [tagging.PageContent] holds.
	Shown typography.ShownText
	// Ranges is the byte range in that content of each operation the
	// glyphs' [typography.ShownText.PageOps] name.
	Ranges []content.ByteRange
	// Links are the page's links to a URI.
	Links []Link
	// Recognized is the text optical character recognition read on a page
	// that shows none, "" when there is none.
	Recognized string
}

// Link is a link annotation whose action opens a URI (ISO 32000-1, 12.6.4.7).
type Link struct {
	// Rect is the annotation's /Rect, in default user space.
	Rect [4]float64
	// URI is the target.
	URI string
}

// Options configures [Write].
type Options struct {
	// Artifacts keeps the running headers, footers and page numbers the
	// layout sets apart. A tagged document's artifacts are left out of the
	// pages' text by their extraction instead.
	Artifacts bool
}

// Reader extracts the content of the page at index i of those [Write] was given.
type Reader func(ctx context.Context, i int) (Content, error)

// Write returns the Markdown of pages, which are in document order. A
// document whose structure tree reaches the glyphs of pages is read through
// it, and any other through the structure [tagging.Layout] derives from the
// layout.
//
// A page's glyphs outweigh its text a hundred times, so Write holds those of
// one page at a time: it settles from the structure which content makes up each
// block, then reads the pages in order, each once wherever the structure places
// its content, and keeps their text alone ([passage]). The pages are read again
// only when nothing comes of that: for the layout, when the structure tree marks
// content but reaches no glyph, and for the page furniture, when the layout
// gives no other text. An error of read is returned as it is.
func Write(ctx context.Context, doc *document.Document, pages []Page, read Reader, opts Options) (string, error) {
	pageIndex := make(map[ast.PdfIndirectRef]int, len(pages))
	for i, p := range pages {
		pageIndex[p.Page.Ref] = i
	}

	root, err := structTree(ctx, doc, pageIndex)
	if err != nil {
		return "", err
	}
	if marksContent(root) {
		text, reached, err := writeTree(ctx, len(pages), root, read, opts)
		if err != nil || reached {
			return text, err
		}
	}
	return writeLayout(ctx, doc, pages, read, opts)
}

// writeTree renders root, whose content may name any of the pages, and reports
// whether it reaches a glyph of them.
func writeTree(ctx context.Context, pages int, root *node, read Reader, opts Options) (text string, reached bool, err error) {
	w := newWriter(ctx, pages, opts)
	body := w.blocks(root)
	for i := range pages {
		reaches, err := w.readPage(i, read)
		if err != nil {
			return "", false, err
		}
		reached = reached || reaches
	}
	text = joinBlocks(w.withLeftovers(body()))
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	return text, reached, nil
}

// writeLayout renders the structure the layout of pages gives. The running
// heads and feet of a document that shows nothing else are its content.
func writeLayout(ctx context.Context, doc *document.Document, pages []Page, read Reader, opts Options) (string, error) {
	layout, err := tagging.ReadLayout(ctx, nil, doc)
	if err != nil {
		return "", fmt.Errorf("reading the layout: %w", err)
	}
	text, err := writeElements(ctx, layout, pages, read, opts)
	if err != nil || text != "" {
		return text, err
	}
	kept, err := layout.KeepFurniture(ctx)
	if err != nil {
		return "", fmt.Errorf("reading the layout: %w", err)
	}
	if !kept {
		return "", nil
	}
	return writeElements(ctx, layout, pages, read, opts)
}

// writeElements renders the elements of layout. None reaches over two pages, so
// each page is classified, read and written before the next.
func writeElements(ctx context.Context, layout *tagging.Layout, pages []Page, read Reader, opts Options) (string, error) {
	w := newWriter(ctx, len(pages), opts)
	var body []block
	for i, p := range pages {
		elements, err := layout.Page(ctx, p.Index)
		if err != nil {
			return "", fmt.Errorf("reading the layout: %w", err)
		}
		blocks := w.blocks(classifiedTree(elements, i))
		if _, err := w.readPage(i, read); err != nil {
			return "", err
		}
		body = append(body, blocks()...)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return joinBlocks(w.withLeftovers(body)), nil
}

// marksContent reports whether the tree names content.
func marksContent(n *node) bool {
	if n == nil {
		return false
	}
	return n.content != nil || slices.ContainsFunc(n.kids, marksContent)
}

// block is a Markdown block and the index of the page its first glyph sits
// on, -1 when it holds none.
type block struct {
	text string
	page int
}

// blocksFunc returns the blocks of an element once the pages are read. What
// makes one asks for the text the blocks hold ([writer.passage]), in the order
// the document reads, and what it returns writes them.
type blocksFunc func() []block

// noBlocks is the [blocksFunc] of an element that writes nothing.
func noBlocks() []block { return nil }

// writer renders nodes as Markdown blocks. It is made for one call of [Write]
// and holds its ctx.
type writer struct {
	ctx  context.Context
	opts Options
	// visits holds, per page, what the blocks ask of it, in the order the
	// document reads. Each glyph is written once, by the first that asks.
	visits [][]visit
	// left holds, per page, the blocks of the text none asked for.
	left [][]block
}

func newWriter(ctx context.Context, pages int, opts Options) *writer {
	return &writer{ctx: ctx, opts: opts, visits: make([][]visit, pages), left: make([][]block, pages)}
}

// headingLevels maps the heading roles to a Markdown heading level (ISO
// 32000-1, Table 334; ISO 32000-2, 14.8.4.3.2 adds H and Title).
var headingLevels = map[string]int{
	"Title": 1, "H": 1, "H1": 1, "H2": 2, "H3": 3, "H4": 4, "H5": 5, "H6": 6,
}

// paragraphRoles are the block-level roles whose content reads as one
// paragraph (ISO 32000-1, 14.8.4.3 and 14.8.4.4).
var paragraphRoles = map[string]bool{
	"P": true, "Caption": true, "TOCI": true, "BibEntry": true, "Lbl": true,
}

// blockRoles are the roles that start a block of their own wherever they sit.
var blockRoles = map[string]bool{
	"L": true, "LI": true, "LBody": true, "Table": true, "TR": true, "TH": true, "TD": true,
	"THead": true, "TBody": true, "TFoot": true, "Figure": true, "BlockQuote": true,
	"TOC": true, "Index": true, roleArtifact: true,
}

// inlineMarks are the inline-level roles Markdown writes with a delimiter
// (ISO 32000-1, 14.8.4.4; ISO 32000-2 adds Strong and Em).
var inlineMarks = map[string]mark{
	"Strong": {open: "**", close: "**"},
	"Em":     {open: "*", close: "*"},
	"Code":   {open: "`", close: "`", code: true},
}

// inlineRoles are the inline-level roles whose content joins the text around
// it (ISO 32000-1, Table 338 and 14.8.4.4).
var inlineRoles = map[string]bool{
	"Span": true, "Strong": true, "Em": true, "Code": true, "Link": true, "Quote": true,
	"Reference": true, "Note": true, "Annot": true, "Sub": true, "Ruby": true, "RB": true,
	"RT": true, "RP": true, "Warichu": true, "WT": true, "WP": true, "Formula": true,
}

func isBlock(n *node) bool {
	_, heading := headingLevels[n.role]
	return heading || paragraphRoles[n.role] || blockRoles[n.role]
}

// holdsBlock reports whether a descendant of n is a block.
func holdsBlock(n *node) bool {
	return slices.ContainsFunc(n.kids, func(k *node) bool { return isBlock(k) || holdsBlock(k) })
}

// blocks renders n.
func (w *writer) blocks(n *node) blocksFunc {
	if w.ctx.Err() != nil {
		return noBlocks
	}
	if level, ok := headingLevels[n.role]; ok && !holdsBlock(n) {
		return w.textBlock(n, strings.Repeat("#", level)+" ")
	}
	switch {
	case n.role == roleArtifact:
		if w.opts.Artifacts {
			return w.textBlock(n, "")
		}
		w.leaveOut(n)
		return noBlocks
	case paragraphRoles[n.role] && !holdsBlock(n):
		return w.textBlock(n, "")
	case n.role == "L":
		return w.list(n)
	case n.role == "Table":
		return w.table(n)
	case n.role == "Figure" && n.alt != "":
		w.leaveOut(n)
		return func() []block {
			return []block{{text: "![" + escapeInline(collapse(n.alt)) + "]()", page: firstPage(n)}}
		}
	case n.role == "BlockQuote":
		quoted := w.container(n)
		return func() []block {
			blocks := quoted()
			for i := range blocks {
				blocks[i].text = prefixLines(blocks[i].text, "> ", ">")
			}
			return blocks
		}
	}
	return w.container(n)
}

// container renders the kids of n in order. Content and inline elements
// between two blocks form a paragraph, and so does each kid that holds no
// block.
func (w *writer) container(n *node) blocksFunc {
	var pending []*node
	var parts []blocksFunc
	flush := func() {
		if len(pending) > 0 {
			parts = append(parts, w.textBlock(&node{kids: pending}, ""))
			pending = nil
		}
	}
	for _, kid := range n.kids {
		switch {
		case kid.role == "" || inlineRoles[kid.role]:
			pending = append(pending, kid)
		case !isBlock(kid) && !holdsBlock(kid):
			flush()
			parts = append(parts, w.textBlock(kid, ""))
		default:
			flush()
			parts = append(parts, w.blocks(kid))
		}
	}
	flush()
	return func() []block {
		blocks := make([]block, 0, len(parts))
		for _, part := range parts {
			blocks = append(blocks, part()...)
		}
		return blocks
	}
}

// textBlock renders the content of n as one block led by prefix, none when
// it reads as no text.
func (w *writer) textBlock(n *node, prefix string) blocksFunc {
	p := w.passage(n)
	return func() []block {
		text, page := p.inline()
		if text == "" {
			return nil
		}
		if prefix == "" {
			text = escapeLineStart(text)
		}
		return []block{{text: prefix + text, page: page}}
	}
}

// listItem is an item of a list: its label and its blocks.
type listItem struct {
	label  string
	blocks []block
}

// list renders an L element (ISO 32000-1, 14.8.4.3.3).
func (w *writer) list(n *node) blocksFunc {
	// part is what one kid of the list holds.
	type part struct {
		nested bool
		label  *passage
		blocks blocksFunc
	}
	parts := make([]part, 0, len(n.kids))
	for _, kid := range n.kids {
		if kid.role == "L" {
			parts = append(parts, part{nested: true, blocks: w.list(kid)})
			continue
		}
		var it part
		rest := &node{role: "LBody"}
		for _, p := range itemParts(kid) {
			if p.role == "Lbl" && it.label == nil {
				it.label = w.passage(p)
				continue
			}
			rest.kids = append(rest.kids, p)
		}
		if holdsBlock(rest) {
			it.blocks = w.container(rest)
		} else {
			it.blocks = w.textBlock(rest, "")
		}
		parts = append(parts, it)
	}
	return func() []block {
		var items []listItem
		for _, p := range parts {
			if p.nested && len(items) > 0 {
				// A list set straight in a list continues the item before it.
				last := &items[len(items)-1]
				last.blocks = append(last.blocks, p.blocks()...)
				continue
			}
			var it listItem
			if p.label != nil {
				it.label, _ = p.label.inline()
			}
			it.blocks = p.blocks()
			if len(it.blocks) > 0 || it.label != "" {
				items = append(items, it)
			}
		}
		return listBlocks(n.numbering, items)
	}
}

// listBlocks writes items as one block, none without an item. numbering is the
// list's /ListNumbering, "" when it states none.
func listBlocks(numbering string, items []listItem) []block {
	if len(items) == 0 {
		return nil
	}
	ordered, orderedKnown := numberingOrdered(numbering)
	if !orderedKnown {
		if items[0].label != "" {
			ordered = orderedLabel.MatchString(unescape(items[0].label))
		} else if len(items[0].blocks) > 0 {
			if m := listMarker.FindString(items[0].blocks[0].text); m != "" {
				ordered = orderedLabel.MatchString(strings.TrimSpace(unescape(m)))
			}
		}
	}
	start := 1
	if ordered && items[0].label != "" {
		if digits := leadingDigits.FindString(unescape(items[0].label)); digits != "" {
			if v, err := intconv.Atoi(digits); err == nil && v < 1_000_000_000 {
				start = v
			}
		}
	}

	var lines []string
	page := -1
	for i, it := range items {
		marker := "- "
		if ordered {
			marker = strconv.Itoa(start+i) + ". "
		}
		indent := strings.Repeat(" ", len(marker))
		if len(it.blocks) == 0 {
			lines = append(lines, strings.TrimRight(marker, " "))
			continue
		}
		if page < 0 {
			page = it.blocks[0].page
		}
		for j, b := range it.blocks {
			text := b.text
			if j == 0 && it.label == "" {
				// The layout leaves an item's marker in its text.
				text = escapeLineStart(listMarker.ReplaceAllString(text, ""))
			}
			if j == 0 {
				lines = append(lines, marker+prefixLines(text, indent, "")[len(indent):])
			} else {
				lines = append(lines, prefixLines(text, indent, ""))
			}
		}
	}
	return []block{{text: strings.Join(lines, "\n"), page: page}}
}

// itemParts returns the parts of a list item: the kids of an LI, or the item
// itself when the list holds an element of another type.
func itemParts(n *node) []*node {
	if n.role == "LI" {
		return n.kids
	}
	return []*node{n}
}

// numberingOrdered reads a /ListNumbering value (ISO 32000-1, Table 347):
// whether it numbers the items, and whether it says.
func numberingOrdered(numbering string) (ordered, known bool) {
	switch numbering {
	case "Decimal", "UpperRoman", "LowerRoman", "UpperAlpha", "LowerAlpha":
		return true, true
	case "Disc", "Circle", "Square":
		return false, true
	}
	return false, false
}

var (
	// listMarker matches the marker that leads a list item's text, as
	// Markdown escaping leaves it: a bullet, or a number or a letter closed
	// by a period or a parenthesis.
	listMarker = regexp.MustCompile(`^(?:\\?[-*+•◦▪▫‣⁃●○■□–—·]|\\?\(?[0-9]{1,9}\\?[.)]|\\?\(?[A-Za-z]\\?[.)])\s+`)
	// orderedLabel matches a label that numbers its item.
	orderedLabel  = regexp.MustCompile(`^\(?(?:[0-9]{1,9}|[A-Za-z]|[ivxlcdmIVXLCDM]{1,8})[.)]?$`)
	leadingDigits = regexp.MustCompile(`[0-9]{1,9}`)
)

// tableCell is a cell of a row: an element, or content set straight in the
// row, which is a cell only when it shows a glyph.
type tableCell struct {
	node *node
	text *passage
}

// table renders a Table element as a GitHub Flavored Markdown table, its
// first row the header row.
func (w *writer) table(n *node) blocksFunc {
	var rows [][]tableCell
	var collect func(*node)
	collect = func(n *node) {
		for _, kid := range n.kids {
			if kid.role != "TR" {
				collect(kid)
				continue
			}
			row := make([]tableCell, len(kid.kids))
			for i, cell := range kid.kids {
				row[i] = tableCell{node: cell, text: w.passage(cell)}
			}
			rows = append(rows, row)
		}
	}
	collect(n)
	return func() []block { return tableBlocks(rows) }
}

// tableBlocks writes the rows of a table as one block, none when no row has a
// cell.
func tableBlocks(cells [][]tableCell) []block {
	var rows [][]string
	page := -1
	for _, cells := range cells {
		var row []string
		for _, cell := range cells {
			if c := cell.node.content; c != nil && !c.shows {
				continue
			}
			text, p := cell.text.inline()
			if page < 0 {
				page = p
			}
			row = append(row, strings.ReplaceAll(text, "|", `\|`))
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	cols := 0
	for _, row := range rows {
		cols = max(cols, len(row))
	}
	var sb strings.Builder
	writeRow := func(cells []string) {
		sb.WriteByte('|')
		for i := range cols {
			cell := ""
			if i < len(cells) {
				cell = cells[i]
			}
			sb.WriteString(" " + cell + " |")
		}
		sb.WriteByte('\n')
	}
	writeRow(rows[0])
	sb.WriteString("|" + strings.Repeat(" --- |", cols) + "\n")
	for _, row := range rows[1:] {
		writeRow(row)
	}
	return []block{{text: strings.TrimSuffix(sb.String(), "\n"), page: page}}
}

// firstPage returns the page of the first glyph n holds, -1 when it holds
// none, once the pages are read.
func firstPage(n *node) int {
	if n.content != nil && n.content.shows {
		return n.content.page
	}
	for _, kid := range n.kids {
		if p := firstPage(kid); p >= 0 {
			return p
		}
	}
	return -1
}

// withLeftovers places, after the blocks of each page, the text of the page
// no block holds: content the structure does not reach, such as a form
// XObject's text in an untagged page or a tagged page's artifacts, and the
// text recognized on a scanned page, before the text of its annotations.
func (w *writer) withLeftovers(body []block) []block {
	var out []block
	next := 0
	flushThrough := func(page int) {
		for ; next <= page && next < len(w.left); next++ {
			out = append(out, w.left[next]...)
		}
	}
	for _, b := range body {
		if b.page >= 0 {
			flushThrough(b.page - 1)
		}
		out = append(out, b)
	}
	flushThrough(len(w.left) - 1)
	return out
}

// leftovers returns a paragraph for each line of the text of page index i
// that no block holds: the glyphs of page that used does not mark.
func (w *writer) leftovers(i int, page Content, used []bool) []block {
	var indices []int
	for k, u := range used {
		if !u {
			indices = append(indices, k)
		}
	}
	text := page.Recognized
	if len(indices) > 0 {
		text = strings.TrimRight(text+"\n"+page.Shown.TextOf(w.ctx, indices), "\n")
	}
	var out []block
	for line := range strings.SplitSeq(text, "\n") {
		if line = collapse(line); line != "" {
			out = append(out, block{text: escapeLineStart(escapeInline(line)), page: i})
		}
	}
	return out
}

// joinBlocks joins blocks with a blank line between them.
func joinBlocks(blocks []block) string {
	texts := make([]string, len(blocks))
	for i, b := range blocks {
		texts[i] = b.text
	}
	out := strings.Join(texts, "\n\n")
	if out != "" {
		out += "\n"
	}
	return out
}

// prefixLines prefixes each line of text, and a blank line with blank.
func prefixLines(text, prefix, blank string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = blank
		} else {
			lines[i] = prefix + line
		}
	}
	return strings.Join(lines, "\n")
}
