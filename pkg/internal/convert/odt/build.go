package odt

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// maxNodes bounds the layout nodes one document builds: 4,000,000.
// Anti-DoS guard, not spec-mandated: the XML caps bound the elements, but
// repeated table rows and columns multiply them; a 1,000-page report
// builds some 500,000 nodes.
const maxNodes = 4_000_000

// nodeCheckEvery is how many layout nodes the builder makes between two
// checks of its context.
const nodeCheckEvery = 4096

// builder turns the body of a text document into a layout tree.
type builder struct {
	// hiddenMarks holds the names of the hidden bookmarks open at the
	// text being built ([builder.hiddenMark]): their text prints nothing.
	hiddenMarks map[string]bool
	// comments holds the comments of the body, nil when the conversion
	// leaves them out (office.Options.Comments).
	comments *comments
	// heightFrames are the frames positioned from the page at a height
	// that depends on the page's, which a single page sets once its
	// content is laid out (see [heightFrame]).
	heightFrames []heightFrame
	// ctx is the context of the Convert call the builder serves: a
	// builder does not outlive it.
	ctx    context.Context
	pkg    *odf.Package
	styles *odf.Styles
	// shared holds the styles of the tree's nodes: paragraphs, runs and
	// table parts share theirs from the moment the node is made
	// ([builder.share]), the other nodes once the tree is finished
	// ([layout.ShareStyles]). A shared style is written no more.
	shared *css.Styles
	scope  odf.Scope
	fonts  *text.Fonts
	// symbols maps what the symbol runs and bullets draw back to their
	// codes.
	symbols *office.SymbolCodes
	// paraStyles holds the text and paragraph properties of each paragraph
	// style resolved so far ([builder.paraStyle]).
	paraStyles map[paraKey]paraResolved
	// resolved counts the paragraph styles resolved by folding their
	// chains, which tests bound.
	resolved int
	// spanStyles holds the text properties each text style resolved to
	// over the properties a span of it sat in ([builder.spanText]).
	spanStyles map[spanKey]textState
	// spansResolved counts the span styles resolved by folding their
	// chains, which tests bound.
	spansResolved int
	// metricsCache holds the faces' ascents and descents, by family list,
	// weight and slant.
	metricsCache map[string][2]float64

	// floats holds the geometry of the frames [builder.place] floats
	// beside their paragraph's text, which a paragraph without text
	// places at their offsets instead.
	floats map[*layout.Node]frameGeom
	// anchored holds the geometry of the frames [builder.place] places at
	// their offsets from their paragraph ([builder.anchorFrames]).
	anchored map[*layout.Node]frameGeom
	// runThrough holds the geometry of the run-through drawings
	// [builder.place] places across from their paragraph's column
	// ([builder.anchorFrames]).
	runThrough map[*layout.Node]frameGeom
	// linkAnchors holds the anchor of the drawings of a draw:a that state
	// none of their own: the link's ([builder.inlineFrame]).
	linkAnchors map[*odf.Element]string
	// cellStyle names the style of the table cell whose content is being
	// built, "" outside a cell ([builder.cellLayers]).
	cellStyle string
	// inCell reports that the content being built is a table cell's,
	// outside any text box or note in it.
	inCell bool
	// boxed counts the table cells, text boxes and notes being built, in
	// which a paragraph's frames keep floating.
	boxed int
	// textBoxes counts the text boxes the text being built lies in, and
	// boxW is the width of the innermost one's content box, 0 when it
	// states none.
	textBoxes int
	boxW      float64
	// marginComments prints the comments in the margin, those of the
	// headers and footers too.
	marginComments bool
	// topFrames holds the frames [builder.place] stands at the top of
	// their paragraph, the paragraph's text below them
	// ([builder.frameFirst]).
	topFrames map[*layout.Node]bool
	// chains maps the frames of chains of linked text boxes onto their
	// place in their chain, by frame name ([scanChains]).
	chains map[string]chainLink
	// frameNames holds the place and size of the first frame of the body
	// by each draw:name, lastFrame the name of the frame read last since
	// the last element of a text body that is no frame
	// ([builder.duplicateFrame]).
	frameNames map[string][4]int64
	lastFrame  string
	// data reads the data styles of table cells' values, built on first
	// use ([builder.cellValueText]), and localData the same under each
	// locale a value formats in ([builder.formatValue]), one entry a
	// locale numfmt knows.
	data      *odf.DataStyles
	localData map[models.Locale]*odf.DataStyles
	// body is the office:text being built, which table formulas find
	// other tables and user fields in, and calc computes those formulas,
	// built on first use ([builder.tableFormula]).
	body *odf.Element
	calc *tableCalc
	// locale is office.Options.Locale, which table values format in, and
	// the fields of text that states no language ([office.TextLocale]).
	locale models.Locale
	// drawStyles indexes the gradients, hatches and fill images, built on
	// first use ([builder.fillImage]).
	drawStyles *odf.DrawStyles

	warnings []typeset.Warning
	warned   map[string]bool
	headings []heading
	nextID   int
	nodes    int
	err      error
	// tree charges the tree being built to the conversion's budget until
	// its styles are shared, nil after ([treeHold]).
	tree *treeHold

	lists *listState
	notes *noteState
	pics  map[string]picResult
	// pdfErr is why the embedded PDF file decodePicture last met does not
	// draw, which picture records with the picture.
	pdfErr error
	// formulas reads and lays out the document's formulas.
	formulas odf.Formulas
	// adjusted remembers the pictures their graphic styles redrew.
	adjusted odf.Adjusted
	// pageOrigin is the first page body's top-left corner on its page,
	// which the offsets of a header's or footer's page-relative frames
	// are moved by.
	pageOrigin [2]float64
	pages      *pageFlow
	// hf is the header or footer being built, nil in the body: its page
	// number and count fields are computed.
	hf *hfFields
	// chapters follows the headings of the body's pages for the
	// text:chapter fields of headers and footers, nil when none holds
	// one.
	chapters *chapters
	// lines is the document's line numbering, nil when it numbers no line.
	lines *lineNumbers
	// tabsRelative is settings.xml's TabsRelativeToIndent: tab positions
	// count from the paragraph's indent, Writer's default.
	tabsRelative bool
	// tabOverMargin is settings.xml's TabOverMargin: a tab goes to its
	// stop past the paragraph's end ([css.Office.TabOverMargin]).
	tabOverMargin bool
	// formerWrap is settings.xml's UseFormerTextWrapping: the text of a
	// header or a footer wraps around the frames anchored in it
	// ([builder.place]).
	formerWrap bool
	// shrinkSpaces lets a justified line narrow its spaces to take one
	// more word, under settings.xml's JustifyLinesWithShrinking
	// ([writerJustifyShrink]).
	shrinkSpaces bool
	// compTrailingBlanks and ulTrailSpace are settings.xml's
	// MsWordCompTrailingBlanks and MsWordUlTrailSpace: the spaces that end
	// a line draw their decorations as Word does ([builder.trailingBlanks]).
	compTrailingBlanks, ulTrailSpace bool
	// spaceMax spaces two paragraphs by the larger of their margins, not
	// their sum, under settings.xml's AddParaTableSpacing false
	// ([builder.spacing]); noTopAtStart drops the top margin of the
	// block that starts a page, under AddParaTableSpacingAtStart false.
	spaceMax, noTopAtStart bool
	// marks are the kinds of index the body holds marks of
	// ([builder.indexMarks]), nil until read.
	marks map[string]bool
	// ignoreFirstIndent leaves a paragraph's first-line indent out of the
	// label of a list level in label-width-and-position mode, under
	// settings.xml's IgnoreFirstLineIndentInNumbering
	// ([builder.labelWidthPosition]).
	ignoreFirstIndent bool
	// noLineGap leaves each face's line gap out of the lines, as Writer
	// does when the settings leave its external leading out
	// ([externalLeading]).
	noLineGap bool
	// cellMarginOut leaves the bottom margin of a table cell's last block
	// out of the cell ([cellMarginOut]).
	cellMarginOut bool
	// cellLineSpacing adds under a table cell's last paragraph the space
	// Writer gives its proportional line spacing ([cellLineSpacing]).
	cellLineSpacing bool
	// plain is the shared [baseStyle] of the inline elements that set no
	// style of their own, nil until [builder.plainStyle] first shares it.
	plain *css.Style
	// printerMetrics lays the text out at Writer's printer metrics
	// ([printerMetrics]).
	printerMetrics bool
	// absoluteAlign reads fo:text-align start and end as left and right
	// in every writing mode ([odf.AbsoluteStartEnd]).
	absoluteAlign bool
	// changeMarks is how the marked view draws each tracked change, by
	// id, nil for the other views; openChanges are the ids of the
	// changes open where the builder is, innermost last.
	changeMarks map[string]changeMark
	openChanges []string
	// date is the conversion date, which the date and time fields that
	// are not fixed show; zero for none.
	date time.Time
	// sourceFileName is office.Options.SourceFileName, which the file name
	// fields show ([odf.FileName]).
	sourceFileName string
	// tocs are the tables of contents, regenerated once the layout
	// placed the headings.
	tocs []*toc
	// sources are the paragraphs the updated indexes take entries from,
	// in document order ([builder.recordSource]), and indexNeeds what
	// they take beyond the headings, nil until read.
	sources    []indexSource
	indexNeeds *indexNeeds
	// lineBreak is the line breaking rule of the paragraph being built,
	// which its runs take ([lineBreak]).
	lineBreak css.LineBreak
	// backdrop is the background colour the runs being built sit on, the
	// nearest of their paragraph's, cell's and header's or footer's, a
	// zero colour for the paper's ([builder.autoColor]).
	backdrop css.Color
	// scriptRuns records the runs of the paragraph being built, which
	// [builder.splitScripts] cuts by script; nil outside a paragraph.
	scriptRuns *[]scriptRun
	// lastSpan holds the text properties of the last text:span met in
	// the paragraph being built, nil before any: an empty paragraph's line
	// takes them.
	lastSpan *textState
	// meta records the paragraph blocks' spacing properties.
	meta map[*layout.Node]paraMeta
	// spaced maps each block [builder.spacing] spaced from the sibling
	// after it to that sibling: a list hands its items' blocks, spaced
	// within each item, up to every list it nests in.
	spaced map[*layout.Node]*layout.Node
	// listPath maps each block a list built to the lists it sits in,
	// innermost first, as each list appends itself once its items are
	// built, and listNums each list to its numbering, for the L elements
	// [builder.wrapLists] groups the blocks in.
	listPath map[*layout.Node][]int
	listNums []typeset.ListNumbering
	// formFields is office.Options FormFields, and controls the form
	// controls made fields ([builder.fieldControl]).
	formFields bool
	// updateIndexes is office.Options UpdateIndexes: the indexes are
	// rebuilt from the document, as Writer's update of every index
	// rebuilds them, rather than printed as stored.
	updateIndexes bool
	// single is office.Options SinglePage: the document lays out on one
	// page as tall as its content (see [pageFlow.singleBox]).
	single bool
	// captions maps the frame of a picture to the caption its caption
	// frame gives it ([captionOf]), nil when none does or
	// office.Options.DerivedAltText is off.
	captions map[*odf.Element]string
	// derivedAlt is office.Options DerivedAltText, and defaultLang its
	// DefaultLang, the language of a document that names none.
	derivedAlt  bool
	defaultLang string
	controls    []*formfield.Control
	// formIDs indexes the form elements by id for [builder.controlElem],
	// built on first use.
	formIDs map[string]*odf.Element
}

// hfFields is the page a header or footer is built for: its number,
// the page count, the number format and how many pages follow it.
type hfFields struct {
	number, count int
	format        string
	after         int
	// page is the 1-based page the part is laid out for, 0 while it is
	// measured, and footer reports a footer: what a text:chapter field
	// shows ([builder.chapterField]).
	page   int
	footer bool
	// front collects the part's drawings Writer paints in the
	// foreground ([builder.place]), and wraps those the body's text
	// wraps around ([pageFlow.hfExclusions]).
	front []*layout.Node
	wraps []hfWrap
	// geom is the part's placement, top the top of its box on the page
	// and pageW the page's width, which place a drawing against the page
	// ([hfFields.pagePlace]).
	geom       *hfGeom
	top, pageW float64
}

// heading is a text:h of the content tree, for the outline.
type heading struct {
	node  *layout.Node
	level int
	// label is the outline number the heading draws first, without the
	// tab, space or line feed after it, text its text: what a table of
	// contents entry shows. plain is the number without its level's
	// prefix and suffix.
	label, text, plain string
}

// warn records a warning once per construct: what is a fixed word that
// names it, never the document's data, which goes in msg. Several
// constructs share a code, each warned of once per effect.
func (b *builder) warn(what string, code warn.Code, effect warn.Effect, msg string) {
	b.warnEach(what, "", code, effect, msg)
}

// warnEach records a warning once per construct, key and effect: once per
// element name for a construct of elements of any name.
func (b *builder) warnEach(what, key string, code warn.Code, effect warn.Effect, msg string) {
	k := what + "\x00" + key + "\x00" + effect.String()
	if b.warned[k] {
		return
	}
	b.warned[k] = true
	b.warnings = append(b.warnings, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// stop records err as the builder's error when it ends the conversion (see
// limits.Stops) and reports whether it does. A construct whose error does
// not stop the conversion is left out with a warning.
func (b *builder) stop(err error) bool {
	if !limits.Stops(err) {
		return false
	}
	if b.err == nil {
		b.err = err
	}
	return true
}

// node counts a new node against [maxNodes], recording the error.
func (b *builder) node(n *layout.Node) *layout.Node {
	b.nodes++
	if b.nodes > maxNodes && b.err == nil {
		b.err = fmt.Errorf("%w: more than %d layout nodes", limits.ErrInputTooLarge, maxNodes)
	}
	if b.nodes%nodeCheckEvery == 0 && b.err == nil {
		b.err = b.ctx.Err()
	}
	if b.tree != nil {
		b.holdNode(n)
	}
	return n
}

// newID returns a fresh anchor ID for a node the converter refers to.
func (b *builder) newID(kind string) string {
	b.nextID++
	return "odt-" + kind + "-" + strconv.Itoa(b.nextID)
}

// blockCtx is what a block knows of its container.
type blockCtx struct {
	// list is the list the block sits in, nil outside one.
	list *listCtx
	// item is the list item whose first paragraph takes its label, nil
	// outside a list or once the label is placed; indent is the item
	// whose level indents every paragraph of it.
	item, indent *itemCtx
	// defStyle is the paragraph style of a paragraph that names none: a
	// note's default style in a note body, "" elsewhere.
	defStyle string
	// depth is the nesting of the content, against odf.MaxDepth.
	depth int
}

// blocks builds the block content of el's children (ODF 1.3, Part 3, 5:
// the text body's paragraphs, headings, lists, tables, sections and
// indexes).
func (b *builder) blocks(el *odf.Element, ctx blockCtx) []*layout.Node {
	var out []*layout.Node
	if ctx.depth > odf.MaxDepth || b.err != nil {
		return nil
	}
	ctx.depth++
	for _, c := range el.Children {
		if b.err != nil {
			return out
		}
		out = append(out, b.block(c, &ctx)...)
	}
	b.spacing(out)
	return out
}

// wrapLists groups the runs of nodes a list built, those whose list path
// is deeper than depth, into L elements, the ones a nested list built in
// an L of their own inside their list's (ISO 32000-1, 14.8.4.3.3: an L
// holds its LI elements and the lists nested in them). It runs once
// Writer's spacing is applied, so that it spaces the paragraphs of a list
// and those around it as siblings: an L is a block with no box of its
// own, whose margins collapse with its first and last child's. The
// builders of the containers of blocks call it once they have done with
// their blocks as siblings: the body, a section, a table cell, a text box
// or a shape, a note, a header or a footer.
func (b *builder) wrapLists(nodes []*layout.Node, depth int) []*layout.Node {
	if len(b.listPath) == 0 {
		return nodes
	}
	var out []*layout.Node
	for i := 0; i < len(nodes); {
		path := b.listPath[nodes[i]]
		if len(path) <= depth {
			out = append(out, nodes[i])
			i++
			continue
		}
		id := path[len(path)-1-depth]
		j := i + 1
		for j < len(nodes) {
			if p := b.listPath[nodes[j]]; len(p) <= depth || p[len(p)-1-depth] != id {
				break
			}
			j++
		}
		st := baseValue()
		st.Display = css.Block
		out = append(out, &layout.Node{Kind: layout.Element, Style: b.share(&st), Role: "L", Numbering: b.listNums[id], Children: b.wrapLists(nodes[i:j], depth+1)})
		i = j
	}
	return out
}

// paraMeta is what the spacing of sibling paragraphs needs to know of a
// paragraph block.
type paraMeta struct {
	style      string
	contextual bool
	join       bool
	// lead is the paragraph's style:line-spacing in points, 0 for none,
	// the room [builder.lineRule] adds above its first line.
	lead float32
}

// commonStyle returns the common paragraph style of the style name: the
// parent of an automatic style, which carries a paragraph's direct
// formatting, else name. Writer's contextual spacing compares these
// (ODF 1.3, Part 3, 16.2: an automatic style is the formatting of the
// paragraph, not a style of its own).
func (b *builder) commonStyle(name string) string {
	if st := b.styles.Style(b.scope, odf.FamilyParagraph, name); st != nil && st.Auto && st.Parent != "" {
		return st.Parent
	}
	return name
}

// spacing applies Writer's vertical spacing to the sibling blocks kids:
// the space between two paragraphs is the bottom margin of the first plus
// the top margin of the second, not the larger of them as CSS collapses
// margins (Writer's default, the AddParaTableSpacing option on), or the
// larger of them under that option off ([builder.spaceMax]); none of it
// when contextual spacing is on for two paragraphs of one style (ODF 1.3,
// Part 3, 20.315); and two paragraphs of the same borders and padding
// that join their borders draw one box (20.318, style:join-border). The
// space moves onto the next sibling's top, where CSS cannot collapse it.
// A section is spaced by its edge paragraphs: the space between a
// paragraph and the section after it is the space between that paragraph
// and the section's first paragraph, and it lands on that paragraph's top
// ([spacingEdge]); contextual spacing does not reach across the section's
// edge.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/tdf133507_contextualSpacingSection.odt,
//     under AddParaTableSpacing false, prints one 2 cm space between the
//     last paragraph of a section and the paragraph after it, both of 2 cm
//     margins above and below, contextual spacing on and one style.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, paragraphs of 1 cm
//     above and 0.5 cm below print 1.5 cm apart, 1 cm apart under
//     AddParaTableSpacing false; paragraphs of one style, 1.5 cm above and
//     below with contextual spacing, print 3 cm apart (1.5 cm under the
//     option off) across the start and the end of a section, and with no
//     space between them inside it.
//
// A pair of blocks is spaced once: the blocks of a nested list come up
// through each list around it, and spacing them again at each level would
// cost the list's depth for each block and take the leading off a
// paragraph's top padding once a level.
func (b *builder) spacing(kids []*layout.Node) {
	for i := 1; i < len(kids); i++ {
		prev, cur := kids[i-1], kids[i]
		if b.spaced[prev] == cur {
			continue
		}
		if b.spaced == nil {
			b.spaced = map[*layout.Node]*layout.Node{}
		}
		b.spaced[prev] = cur
		if !inFlowBlock(prev) || !inFlowBlock(cur) {
			continue
		}
		pe, pcross := spacingEdge(prev, css.Bottom)
		ce, ccross := spacingEdge(cur, css.Top)
		pb, ct := pe.Style.Margin[css.Bottom], ce.Style.Margin[css.Top]
		if pb.Kind != css.Points || ct.Kind != css.Points {
			continue
		}
		pm, pok := b.meta[pe]
		cm, cok := b.meta[ce]
		within := pok && cok && !pcross && !ccross
		same := within && pm.style == cm.style
		bottom, top := pb.Value, ct.Value
		if same && pm.contextual {
			bottom = 0
		}
		if same && cm.contextual {
			top = 0
		}
		if forced(cur.Style.BreakBefore) || forced(prev.Style.BreakAfter) || forced(ce.Style.BreakBefore) || forced(pe.Style.BreakAfter) {
			// The bottom margin ends the page before a forced break;
			// Writer keeps the top margin of the paragraph that starts the
			// next, unless the settings drop the space at a page's top.
			bottom = 0
			if b.noTopAtStart {
				top = 0
			}
		}
		space := top + bottom
		if b.spaceMax {
			space = max(top, bottom)
		}
		ps, cs := *pe.Style, *ce.Style
		if within && pm.join && cm.join && joinable(&ps, &cs) {
			ps.Border[css.Bottom], cs.Border[css.Top] = css.Border{}, css.Border{}
			ps.Padding[css.Bottom], cs.Padding[css.Top] = css.Pts(0), css.Pts(0)
		}
		ps.Margin[css.Bottom] = css.Pts(0)
		cs.Margin[css.Top] = css.Pts(space)
		lead := min(pm.lead, cm.lead)
		if !within {
			lead = 0
		}
		if cok && (forced(cur.Style.BreakBefore) || forced(prev.Style.BreakAfter) || forced(ce.Style.BreakBefore) || forced(pe.Style.BreakAfter)) {
			// A page's first line takes no leading above it.
			lead = cm.lead
		}
		if lead > 0 && cs.Padding[css.Top].Kind == css.Points {
			// The leading under the paragraph before stands for as much
			// of this one's above its first line.
			cs.Padding[css.Top] = css.Pts(max(cs.Padding[css.Top].Value-float64(lead), 0))
		}
		pe.Style, ce.Style = b.share(&ps), b.share(&cs)
	}
}

// dropLead takes off the leading [builder.lineRule] adds above the first
// line of the first in-flow block of kids, which starts a page: Writer
// sets a page's first line at its top ([paraLead]).
func (b *builder) dropLead(kids []*layout.Node) {
	for _, k := range kids {
		if !inFlowBlock(k) {
			continue
		}
		e, _ := spacingEdge(k, css.Top)
		m, ok := b.meta[e]
		if !ok || m.lead <= 0 || e.Style.Padding[css.Top].Kind != css.Points {
			return
		}
		st := *e.Style
		st.Padding[css.Top] = css.Pts(max(st.Padding[css.Top].Value-float64(m.lead), 0))
		e.Style = b.share(&st)
		return
	}
}

// spacingEdge returns the block of n whose margin on side, css.Top or
// css.Bottom, Writer's spacing reads: n itself, or, when n is a section,
// or a list group a section holds, that ends on side with no margin,
// border or padding of its own, its first or last in-flow block, the same
// way down. crossed reports a section crossed on the way.
func spacingEdge(n *layout.Node, side css.Side) (edge *layout.Node, crossed bool) {
	for depth := 0; depth < odf.MaxDepth; depth++ {
		st := n.Style
		if n.Kind != layout.Element || n.Role != "Sect" && n.Role != "L" || st.Columns.Count > 1 ||
			!noLength(st.Margin[side]) || !noLength(st.Padding[side]) || st.Border[side].Width > 0 {
			return n, crossed
		}
		var next *layout.Node
		for k := range n.Children {
			c := n.Children[k]
			if side == css.Bottom {
				c = n.Children[len(n.Children)-1-k]
			}
			if inFlowBlock(c) {
				next = c
				break
			}
		}
		if next == nil {
			return n, crossed
		}
		crossed = crossed || n.Role == "Sect"
		n = next
	}
	return n, crossed
}

// markedIndex returns the index body of c, a text:alphabetical-index or
// text:bibliography (ODF 1.3, Part 3, 8.8 and 8.9), as Writer prints it
// once it updates the document's indexes: a document that holds no mark
// of its kind (text:alphabetical-index-mark, -mark-start, a concordance
// file, text:bibliography-mark) leaves the index its title alone. An
// index whose document holds marks keeps the entries it saved.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/ooo77837-1.odt holds a bibliography and
//     an alphabetical index of saved entries and no mark: LibreOffice
//     prints their titles, "References" and "Main index", alone.
//   - libreoffice/odt: odfimport/BibliographyEntryField.odt holds one
//     bibliography mark and prints the saved entry.
func (b *builder) markedIndex(c *odf.Element) *odf.Element {
	body := c.Child(odf.NSText, "index-body")
	if body == nil || b.indexMarks()[c.Name.Local] {
		return body
	}
	title := &odf.Element{Name: body.Name, Attr: body.Attr}
	title.Children = body.All(odf.NSText, "index-title")
	return title
}

// indexMarks returns the kinds of index, by element name, the document's
// body holds marks of, read once.
func (b *builder) indexMarks() map[string]bool {
	if b.marks != nil {
		return b.marks
	}
	b.marks = map[string]bool{}
	stack := []*odf.Element{odf.Section(b.pkg.Content, "body")}
	for steps := 0; len(stack) > 0 && steps < odf.MaxNodes; steps++ {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil || cur.IsText() {
			continue
		}
		if cur.Name.Space == odf.NSText {
			switch cur.Name.Local {
			case "alphabetical-index-mark", "alphabetical-index-mark-start", "alphabetical-index-auto-mark-file":
				b.marks["alphabetical-index"] = true
			case "bibliography-mark":
				b.marks["bibliography"] = true
			}
		}
		stack = append(stack, cur.Children...)
	}
	return b.marks
}

// noLength reports a vertical margin or padding of no length.
func noLength(d css.Dimension) bool {
	return d.Value == 0 && d.Fraction == 0 && (d.Kind == css.Points || d.Kind == css.Auto)
}

// forced reports a forced page or column break.
func forced(br css.Break) bool {
	return br == css.Page || br == css.LeftPage || br == css.RightPage || br == css.Column
}

// inFlowBlock reports a block box in the normal flow: not floated, of
// static or relative position (CSS 2.1, 9.3.1), as is a paragraph that
// holds the drawings anchored to it.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/MadeByLO7.odt anchors a run-through
//     shape to the paragraph before its second heading; LibreOffice
//     spaces the two by the paragraph's 2.47 mm below and the heading's
//     4.23 mm above, as it spaces the third heading.
func inFlowBlock(n *layout.Node) bool {
	st := n.Style
	return n.Kind == layout.Element && st.Float == css.FloatNone && (st.Position == css.Static || st.Position == css.Relative) &&
		(st.Display == css.Block || st.Display == css.ListItem || st.Display == css.Table)
}

// joinable reports two paragraphs whose boxes join: equal borders, drawn
// or not, equal padding and equal side margins. Writer joins on the box,
// not on its lines: two paragraphs of padding alone lose the padding
// between them.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, two paragraphs of
//     one style, 1 cm of padding above and no border, print their
//     baselines 19.45 pt apart, a line and its spacing, side by side and
//     in one list item; the same paragraphs one list level apart, of
//     other side margins, print 47.8 pt apart, the padding kept.
func joinable(a, c *css.Style) bool {
	return a.Border == c.Border && a.Padding == c.Padding &&
		a.Margin[css.Left] == c.Margin[css.Left] && a.Margin[css.Right] == c.Margin[css.Right]
}

// block builds one child of a text body.
func (b *builder) block(c *odf.Element, ctx *blockCtx) []*layout.Node {
	if c.Name.Local != "" && !c.Is(odf.NSDraw, "frame") {
		b.lastFrame = ""
	}
	switch c.Name.Space {
	case odf.NSText:
		switch c.Name.Local {
		case "p", "h":
			n := b.paragraph(c, c.Name.Local == "h", ctx)
			if n == nil {
				return nil
			}
			return []*layout.Node{n}
		case "list":
			return b.list(c, ctx)
		case "numbered-paragraph":
			return b.numberedParagraph(c, ctx)
		case "section":
			return b.section(c, *ctx)
		case "table-of-content":
			return b.tableOfContent(c, *ctx)
		case "alphabetical-index", "bibliography":
			if !b.updateIndexes {
				return b.blocks(c.Child(odf.NSText, "index-body"), *ctx)
			}
			return b.blocks(b.markedIndex(c), *ctx)
		case "illustration-index", "table-index":
			return b.captionIndex(c, *ctx)
		case "object-index", "user-index":
			return b.blocks(c.Child(odf.NSText, "index-body"), *ctx)
		case "index-title":
			return b.blocks(c, *ctx)
		case "tracked-changes", "sequence-decls", "variable-decls", "user-field-decls",
			"dde-connection-decls", "alphabetical-index-auto-mark-file", "soft-page-break":
			return nil
		case "change-start", "change-end":
			// A change of the marked view may open or close between
			// paragraphs.
			b.changeMark(c)
			return nil
		case "change", "bookmark", "bookmark-start", "bookmark-end":
			// Change marks and bookmarks between paragraphs carry no
			// text; a hidden bookmark may open or close there.
			if c.Name.Local == "bookmark-end" {
				delete(b.hiddenMarks, c.A(odf.NSText, "name"))
			} else {
				b.hiddenMark(c)
			}
			return nil
		}
	case odf.NSTable:
		if c.Name.Local == "table" {
			return b.table(c, *ctx)
		}
	case odf.NSDraw:
		// A frame anchored to the page or a paragraph sits among the body's
		// blocks.
		return b.blockFrame(c, *ctx)
	case odf.NSOffice:
		if c.Name.Local == "annotation-end" && b.comments != nil {
			// A range ending between paragraphs ends with the last one.
			if ce := b.comments.byName[c.A(odf.NSOffice, "name")]; ce != nil {
				b.comments.open = slices.DeleteFunc(b.comments.open, func(o *commentEntry) bool { return o == ce })
			}
			return nil
		}
		if c.Name.Local == "annotation" || c.Name.Local == "forms" {
			return nil
		}
	}
	if !c.IsText() && c.Name.Local != "" {
		b.warnEach("unknown-element", c.Name.Local, warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("the element %s is not drawn", warn.Shown(c.Name.Local)))
	}
	return nil
}

// paraStyleName returns the paragraph style a text:p or text:h names,
// the default paragraph style "Standard" when it names none, as Writer
// reads it.
func (b *builder) paraStyleName(el *odf.Element) string {
	if n := el.A(odf.NSText, "style-name"); n != "" {
		return n
	}
	return "Standard"
}

// maxParaStyles bounds the resolved paragraph styles a conversion
// remembers. Anti-DoS guard, not spec-mandated: a document names few
// paragraph styles, each in few cell styles, and one past the bound is
// resolved again each time it is used, as before it was remembered.
const maxParaStyles = 1024

// paraKey names what the properties of a paragraph style resolve from:
// the style, the scope its name is looked up in and the style of the
// table cell the paragraph lies in, "" outside a cell.
type paraKey struct {
	scope      odf.Scope
	cell, name string
}

// paraResolved is the text and paragraph properties a paragraph style
// resolves to.
type paraResolved struct {
	text textState
	para paraState
}

// paraStyle returns the text and paragraph properties of the paragraph
// style name ([builder.paraText], [builder.paraProps]), resolved once for
// each style, scope and cell style: they are a function of these alone,
// the styles of the document being read-only once loaded, so a style
// chain 64 deep is folded once and not once a paragraph. A span's
// properties are not remembered so: they fold over its paragraph's.
// The pointers and slices the result holds are shared with every
// paragraph of the style, as they are between the layers a fold copies,
// and no builder writes through them.
func (b *builder) paraStyle(name string) (textState, paraState) {
	k := paraKey{scope: b.scope, cell: b.cellStyle, name: name}
	if r, ok := b.paraStyles[k]; ok {
		return r.text, r.para
	}
	r := paraResolved{text: b.paraText(name), para: b.paraProps(name)}
	if len(b.paraStyles) < maxParaStyles {
		if b.paraStyles == nil {
			b.paraStyles = map[paraKey]paraResolved{}
		}
		b.paraStyles[k] = r
	}
	return r.text, r.para
}

// paraText returns the text properties of the paragraph style name.
func (b *builder) paraText(name string) textState {
	b.resolved++
	t := b.foldText(newTextState(b.pkg.Flat), b.styles.Default(odf.FamilyParagraph, odf.TextProps), percentIgnored)
	for _, l := range b.cellLayers(name, odf.TextProps) {
		t = b.foldText(t, l, percentIgnored)
	}
	t.base = [3]float64{t.size, t.scripts[0].size, t.scripts[1].size}
	for _, st := range b.styles.Chain(b.scope, odf.FamilyParagraph, name) {
		t = b.foldText(t, st.Props(odf.TextProps), stylePercent(st))
	}
	for _, l := range b.builtinLayers(name, odf.TextProps) {
		t = b.foldText(t, l, percentOfBelow)
	}
	return t
}

// cellLayers returns the property elements of kind, text or paragraph
// properties, of the style of the table cell being built, in merge
// order, for a paragraph of the style name in it: Writer sets a cell's
// text and paragraph properties (ODF 1.3 Part 3, 16.4) on the paragraphs
// of the cell whose common style is the default one, Standard, or none,
// below their automatic style; a paragraph of another common style takes
// none of them. Nil outside a cell.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/fdo60842.odt sets Liberation Sans 12 on
//     cell styles; LibreOffice prints the unstyled paragraphs of the
//     cells in it.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a cell style of
//     Liberation Sans bold 8 pt, aligned to the end, prints an unstyled
//     paragraph so, one of an automatic style of 20 pt in Liberation Sans
//     bold 20 pt, a run of italic in Liberation Sans bold italic, and a
//     paragraph of a common style of 20 pt Liberation Serif, aligned to
//     the start, in Liberation Serif regular 20 pt at the start.
func (b *builder) cellLayers(name, kind string) []odf.Props {
	if b.cellStyle == "" {
		return nil
	}
	common := name
	if st := b.styles.Style(b.scope, odf.FamilyParagraph, name); st != nil && st.Auto {
		common = st.Parent
	}
	if common != "" && common != "Standard" {
		return nil
	}
	var out []odf.Props
	for _, st := range b.styles.Chain(b.scope, odf.FamilyCell, b.cellStyle) {
		if p := st.Props(kind); !p.Empty() {
			out = append(out, p)
		}
	}
	return out
}

// paraProps returns the paragraph properties of the paragraph style name.
func (b *builder) paraProps(name string) paraState {
	p := paraState{joinBorder: true}
	if cell := b.cellLayers(name, odf.ParagraphProps); len(cell) > 0 {
		p = foldPara(p, b.styles.Default(odf.FamilyParagraph, odf.ParagraphProps))
		for _, l := range cell {
			p = foldPara(p, l)
		}
		for _, st := range b.styles.Chain(b.scope, odf.FamilyParagraph, name) {
			p = foldPara(p, st.Props(odf.ParagraphProps))
		}
	} else {
		for _, l := range b.styles.Layers(b.scope, odf.FamilyParagraph, name, odf.ParagraphProps) {
			p = foldPara(p, l)
		}
	}
	for _, l := range b.builtinLayers(name, odf.ParagraphProps) {
		p = foldPara(p, l)
	}
	return p
}

// paragraph builds a text:p or text:h (ODF 1.3, Part 3, 5.1): a block of
// its paragraph style holding its inline content, a heading's outline
// level giving it its structure role, a list item's label first.
func (b *builder) paragraph(el *odf.Element, isHeading bool, ctx *blockCtx) *layout.Node {
	if hiddenParagraph(el) {
		return nil
	}
	name := b.paraStyleName(el)
	if ctx.defStyle != "" && el.A(odf.NSText, "style-name") == "" {
		name = ctx.defStyle
	}
	if isHeading && el.A(odf.NSText, "style-name") == "" {
		// Writer gives a heading without a style the heading style of
		// its outline level.
		name = "Heading_20_" + strconv.Itoa(max(b.outlineLevel(el, name), 1))
	}
	t, p := b.paraStyle(name)
	var outline *odf.ListLevel
	if ctx.indent != nil {
		p = ctx.indent.indent(p, b.styles.Chain(b.scope, odf.FamilyParagraph, name))
	} else if isHeading {
		outline = b.outlineIndents(el, name)
		if outline != nil {
			item := &itemCtx{lvl: outline, style: b.styles.Outline.Name}
			p = item.indent(p, b.styles.Chain(b.scope, odf.FamilyParagraph, name))
		}
	}
	// The paragraph's style is built here and shared once its children
	// are made: n and its line breaks hold it from then on.
	sv := baseValue()
	st := &sv
	applyText(st, t, false)
	b.applyPara(st, p, t)
	if outline != nil {
		st.TabStops = listTab(st.TabStops, outline, p.margin[css.Left])
		b.labelPositionIndent(st, outline)
	}
	n := b.node(&layout.Node{Kind: layout.Element, Role: "P", Lang: t.langTag()})
	n.ID = b.paragraphID(el)
	b.meta[n] = paraMeta{style: b.commonStyle(name), contextual: p.contextual, join: p.joinBorder, lead: float32(paraLead(p))}
	t.noAutospace = p.autospace == "none"
	ws := &wsState{space: true}
	var kids []*layout.Node
	outer, outerBreak, outerSpan := b.scriptRuns, b.lineBreak, b.lastSpan
	var runs []scriptRun
	b.scriptRuns, b.lineBreak, b.lastSpan = &runs, st.LineBreak, nil
	outerBack := b.backdrop
	if p.background.A > 0 {
		b.backdrop = p.background
	}
	b.inline(el, t, &kids, ws, ctx.depth)
	b.backdrop = outerBack
	lastSpan := b.lastSpan
	b.scriptRuns, b.lastSpan = outer, outerSpan
	if p.dropCap != nil {
		kids = b.dropCap(kids, runs, p.dropCap, strings.HasPrefix(p.writing, "rl"))
	}
	kids = b.splitScripts(kids, runs, strings.HasPrefix(p.writing, "rl"))
	kids = b.trailingBlanks(kids, st.TextAlign, endAligned(st.TextAlign, strings.HasPrefix(p.writing, "rl")))
	if b.comments != nil {
		kids = b.wrapComments(kids, 0)
	}
	b.lineBreak = outerBreak
	if st.TextAlign == css.AlignJustify && slices.ContainsFunc(runs, func(r scriptRun) bool { return hasArabic(r.text) }) {
		b.warn("kashida", warn.ContentUnsupported, warn.Approximated, "justified Arabic text is stretched at its spaces, without kashida")
	}
	b.anchorFrames(kids, st, 0)
	if !hasText(kids) && b.floatCount(kids) > 1 {
		b.pinFloats(kids, p)
	}
	kids, top := b.frameFirst(kids, st)
	// An empty paragraph keeps a line; a line break that ends the
	// paragraph opens an empty last line, as Writer draws it. Either
	// line break takes the paragraph's style.
	lineBreak := visible(kids[top:]) == 0 || kids[len(kids)-1].Kind == layout.LineBreak
	if b.lines != nil {
		b.noteParagraph(n, name, visible(kids[top:]) == 0)
	}
	for _, k := range kids {
		if k.Style.Position == css.Absolute && k.Kind != layout.Text || lineBreak && st.Position == css.Absolute {
			// A run-through frame anchored to the paragraph is placed from
			// the paragraph's corner: the paragraph is its containing
			// block.
			st.Position = css.Relative
			break
		}
	}
	if lastSpan != nil && visible(kids) == 0 {
		// Writer sets an empty paragraph's line in the text properties
		// at its start, which its last empty span gives.
		applyText(st, *lastSpan, false)
	}
	n.Style = b.share(st)
	if lineBreak {
		kids = append(kids, b.node(&layout.Node{Kind: layout.LineBreak, Style: n.Style}))
	}
	n.Children = kids
	if isHeading {
		level := b.outlineLevel(el, name)
		if level > 0 {
			n.Role = "H" + strconv.Itoa(min(level, 6))
			if n.ID == "" {
				n.ID = b.newID("h")
			}
			h := heading{node: n, level: level, text: headingTitle(n)}
			if level == 1 && b.notes != nil {
				b.notes.inChapter, b.notes.chapterBase = 0, 0
			}
			// A heading that is a list header takes no number and leaves
			// the outline counters as they are (ODF 1.3, Part 3, 5.1.2
			// text:is-list-header); so does the labelled first paragraph
			// of a list item, which its list numbers ([listedHeading]).
			if listedHeading(ctx.item) {
				h.label = ctx.item.label
			} else if el.A(odf.NSText, "is-list-header") != "true" {
				if lbl, follow := b.outlineLabel(level); lbl != "" {
					kids := make([]*layout.Node, 0, 2+len(n.Children))
					switch {
					case outline != nil && widthAndPosition(outline):
						kids = append(kids, b.positionedLabel(lbl, t, outline, n.Style))
					case follow == "\n":
						kids = append(kids, b.run(lbl, t), b.node(&layout.Node{Kind: layout.LineBreak, Style: n.Style}))
					default:
						kids = append(kids, b.run(lbl+follow, t))
					}
					n.Children = append(kids, n.Children...)
					h.label = lbl
					h.plain = b.plainOutlineNumber(level, lbl)
				}
			}
			b.headings = append(b.headings, h)
			b.recordSource(n, el, name, len(b.headings)-1)
		}
	} else {
		b.recordSource(n, el, name, -1)
	}
	if ctx.item != nil {
		ctx.item.attach(b, n, t)
		ctx.item = nil
	}
	return n
}

// outlineIndents returns the outline level of the heading el, of
// paragraph style name, whose indents Writer lays over the heading's: a
// level of the outline style (ODF 1.3, Part 3, 16.34), numbered or not,
// nil for none. In the label-alignment mode its fo:margin-left and
// fo:text-indent place the heading's lines, and its list tab stop the
// text after the label, as a list level places an item's. In the label
// width and position mode its text:space-before and text:min-label-width
// move the heading's lines in ([builder.labelPositionIndent]).
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/IsLegal.fodt: the level 2 headings,
//     of a 1.27 cm text indent and a list tab stop at 3.81 cm, print
//     their labels 1.27 cm and their text 3.81 cm from the margin.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, headings of an
//     outline whose levels set a 3 cm margin, a -1 cm text indent and a
//     list tab stop at 4 cm print an unnumbered level's text 2 cm from
//     the margin, a numbered level's label at 2 cm and text at 4 cm.
func (b *builder) outlineIndents(el *odf.Element, name string) *odf.ListLevel {
	os := b.styles.Outline
	level := b.outlineLevel(el, name)
	if os == nil || level < 1 || level > odf.MaxListLevels || el.A(odf.NSText, "is-list-header") == "true" {
		return nil
	}
	return os.Levels[level-1]
}

// widthAndPosition reports a list level in the label width and position
// mode, the default of text:list-level-position-and-space-mode (ODF 1.3,
// Part 3, 19.880) and the only mode of files written before ODF 1.2.
func widthAndPosition(lvl *odf.ListLevel) bool {
	return lvl.Props.Get("text:list-level-position-and-space-mode") != "label-alignment"
}

// labelPositionIndent sets the first-line indent of a heading of style st
// whose outline level lvl is in the label width and position mode, the
// level's space before and min-label-width already in its start margin
// ([itemCtx.indent]): its first line starts min-label-width before the
// margin, at the paragraph's first-line indent past the space before, as
// a list item's label does ([builder.labelWidthPosition]); a numbered
// level's label leaves the indent out when the settings ignore it for
// numbered paragraphs ([builder.ignoreFirstIndent]). The label then sits
// in a box that reaches where the text starts ([builder.positionedLabel]).
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, outline headings
//     of a 1 cm space before and a 2 cm, 1 cm or no min-label-width print
//     their labels 1 cm past the margin, their text at the label's start
//     plus min-label-width or 0.3 cm past a wider label, and their later
//     lines at the space before plus min-label-width; an unnumbered level
//     of a 0.5 cm space before and 1 cm min-label-width, in a paragraph of
//     a 1 cm margin and a 0.5 cm indent, starts its first line at 2 cm and
//     its later lines at 2.5 cm.
func (b *builder) labelPositionIndent(st *css.Style, lvl *odf.ListLevel) {
	if !widthAndPosition(lvl) {
		return
	}
	mlw, _ := odf.Length(lvl.Props.Get("text:min-label-width"))
	indent := 0.0
	numbered := lvl.El.A(odf.NSStyle, "num-format") != "" || lvl.El.A(odf.NSStyle, "num-prefix") != "" || lvl.El.A(odf.NSStyle, "num-suffix") != ""
	if st.TextIndent.Kind == css.Points && (!numbered || !b.ignoreFirstIndent) {
		indent = st.TextIndent.Value
	}
	st.TextIndent = css.Pts(indent - max(mlw, 0))
}

// positionedLabel returns the label lbl of a heading in the text
// properties t, its outline level lvl in the label width and position
// mode: an inline box padded at its end to min-label-width, or to the
// label's width and text:min-label-distance when the label is wider (ODF
// 1.3, Part 3, 19.880), the heading's text following it. Padding grows
// no line, as the label grows none of Writer's. para is the heading's
// paragraph style, whose direction sets the end.
func (b *builder) positionedLabel(lbl string, t textState, lvl *odf.ListLevel, para *css.Style) *layout.Node {
	mlw, _ := odf.Length(lvl.Props.Get("text:min-label-width"))
	mld, _ := odf.Length(lvl.Props.Get("text:min-label-distance"))
	st := baseStyle()
	applyText(st, t, false)
	st.Display = css.Inline
	w := b.textWidth(lbl, st)
	end := css.Right
	if para.Direction == css.RTL {
		end = css.Left
	}
	st.Padding[end] = css.Pts(max(mlw, w+max(mld, 0)) - w)
	return b.node(&layout.Node{Kind: layout.Element, Style: st, Children: []*layout.Node{b.run(lbl, t)}})
}

// listTab returns the tab stops of a paragraph whose start margin
// is margin with the list tab stop of the label-alignment level lvl in
// place of the stops before it, the text after a label followed by a tab
// going there (text:list-tab-stop-position of
// style:list-level-label-alignment, ODF 1.3 Part 3, 17.20, measured from
// the start of the paragraph's area), past the stop at the indent of a
// hanging first line.
func listTab(stops []css.TabStop, lvl *odf.ListLevel, margin float64) []css.TabStop {
	lp := lvl.Props
	v, ok := odf.Length(lp.Get("text:list-tab-stop-position"))
	if f := lp.Get("text:label-followed-by"); !ok || f != "" && f != "listtab" || v-margin <= 0 {
		return stops
	}
	out := []css.TabStop{{Pos: v - margin}}
	for _, s := range stops {
		if s.Pos > v-margin {
			out = append(out, s)
		}
	}
	return out
}

// listedHeading reports a heading that is the first paragraph of the
// labelled list item item: Writer labels it from its list alone, prints
// no outline number before it and leaves the outline counters as they
// are, the heading belonging to that list and not to the outline's.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/abi11870-2.odt: the headings of its list
//     L1 print "1." to "3." alone, where litho printed both labels.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, two level 1
//     headings in list items of a list of format "[I]" print "[I]XX" and
//     "[II]YY", and the next level 1 heading outside the list prints the
//     outline's "1.ZZ".
func listedHeading(item *itemCtx) bool {
	return item != nil && !item.header && !item.placed && (item.label != "" || item.pic != nil)
}

// hiddenParagraph reports a text:p or text:h that a hidden paragraph
// field hides: a text:hidden-paragraph in its inline content whose
// text:is-hidden, the result of its condition the document saved, is
// true (ODF 1.3, Part 3, 7.7.11). One such field hides the paragraph
// whatever the others say. Writer prints no hidden paragraph, its frames
// and line breaks included. Fields inside a frame, a note or an
// annotation belong to their own paragraphs and are not read.
//
// # Corpus evidence
//
//   - libreoffice/odt layout/U-min.fodt, layout/fly_hidden_paragraph.fodt,
//     layout/hidden-para-as-char-fly.fodt,
//     layout/hidden-para-follow-frame.fodt: Writer's PDF holds none of the
//     paragraphs whose field has text:is-hidden="true", and the paragraph
//     of U-min.fodt whose field states no text:is-hidden prints.
func hiddenParagraph(el *odf.Element) bool {
	for _, c := range el.Children {
		switch {
		case c.IsText():
		case c.Is(odf.NSText, "hidden-paragraph"):
			if c.A(odf.NSText, "is-hidden") == "true" {
				return true
			}
		case c.Name.Space == odf.NSText && c.Name.Local != "note":
			// Spans, links, ruby and meta hold the paragraph's own
			// content. The parser bounds the depth (odf.MaxDepth).
			if hiddenParagraph(c) {
				return true
			}
		}
	}
	return false
}

// paragraphID returns the xml:id of a paragraph, which text:a and
// bookmark references may name, "" for none.
func (b *builder) paragraphID(el *odf.Element) string {
	return el.A(odf.NSXML, "id")
}

// outlineLevel returns a heading's outline level: text:outline-level,
// else its style's style:default-outline-level, else 1 (ODF 1.3, Part 3,
// 19.844.4: a text:h without a level is at level 1).
func (b *builder) outlineLevel(el *odf.Element, style string) int {
	if lv, err := intconv.Atoi(el.A(odf.NSText, "outline-level")); err == nil {
		return max(min(lv, odf.MaxListLevels), 0)
	}
	v := b.styles.Inherited(b.scope, odf.FamilyParagraph, style, func(s *odf.Style) (string, bool) {
		if s.OutlineLevel > 0 {
			return strconv.Itoa(s.OutlineLevel), true
		}
		return "", false
	})
	if lv, err := intconv.Atoi(v); err == nil {
		return lv
	}
	return 1
}

// visible counts the nodes of kids that take room on the paragraph's
// lines: everything but the empty anchors bookmarks leave and the
// positioned and floating frames, beside which Writer keeps the
// paragraph's empty line.
func visible(kids []*layout.Node) int {
	n := 0
	for _, k := range kids {
		if k.Style != nil && (k.Style.Position == css.Absolute || k.Style.Float != css.FloatNone) {
			continue
		}
		if k.Kind != layout.Element || len(k.Children) > 0 || k.Footnote != nil || k.Style.Display != css.Inline {
			n++
		}
	}
	return n
}

// wsState is the white-space processing of one paragraph (ODF 1.3, Part
// 3, 6.1.2): space reports that the last character emitted is a space, or
// that the paragraph has not started, so the next white space collapses
// away.
type wsState struct {
	space bool
}

// collapse returns s with its white space collapsed as ODF 1.3, Part 3,
// 6.1.2 asks: each run of space, tab, carriage return and line feed is
// one space, none at the start of the paragraph.
func (ws *wsState) collapse(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !ws.space {
				sb.WriteByte(' ')
				ws.space = true
			}
			continue
		}
		sb.WriteRune(r)
		ws.space = false
	}
	return sb.String()
}

// spanText returns t with the text properties of the text style name laid
// over it, its chain from the farthest (the text family has no default
// style that would reset the paragraph's). A size in percent of a common
// text style multiplies its chain's size, which starts from the default
// paragraph style's ([stylePercent]).
//
// The result is a function of t, the scope and the style name alone: the
// fold reads the document's styles and font declarations, read-only once
// loaded, and writes nothing else. So it is kept by all three, and a span
// of a style over the same properties takes it without folding the chain
// again: the spans of the paragraphs of one style, which share their
// paragraph's resolved properties ([builder.paraStyle]), fold a text style
// once. The key holds a pointer equal only to itself: a state holding
// equal values behind another pointer costs a fold and changes nothing.
// The pointers and slices of the result are shared with every span that
// takes it, as they are between the layers a fold copies, and no builder
// writes through them.
func (b *builder) spanText(t textState, name string) textState {
	t.chain = t.base
	k := spanKey{scope: b.scope, name: name, over: t}
	if r, ok := b.spanStyles[k]; ok {
		return r
	}
	b.spansResolved++
	for _, st := range b.styles.Chain(b.scope, odf.FamilyText, name) {
		t = b.foldText(t, st.Props(odf.TextProps), stylePercent(st))
	}
	if len(b.spanStyles) < maxSpanStyles {
		if b.spanStyles == nil {
			b.spanStyles = map[spanKey]textState{}
		}
		b.spanStyles[k] = t
	}
	return t
}

// maxSpanStyles bounds the text style resolutions a conversion keeps.
// Anti-DoS guard, not spec-mandated: a document names few text styles,
// used in few paragraph styles, and a resolution past the bound is folded
// each time it is used, as before it was kept. An entry holds two text
// states, 1.5 KB: at most about 2 MB a conversion.
const maxSpanStyles = 1024

// spanKey names what a text style resolves from: the style, the scope its
// name is looked up in and the text properties of what the span sits in.
type spanKey struct {
	scope odf.Scope
	name  string
	over  textState
}

// run returns the inline node of the text s in the text properties t.
func (b *builder) run(s string, t textState) *layout.Node {
	if t.outline {
		b.warn("text-outline", warn.ContentUnsupported, warn.Approximated, "outlined text is drawn filled")
	}
	if t.relief != "" {
		b.warn("text-relief", warn.ContentUnsupported, warn.Approximated, "embossed and engraved text is approximated by a grey shadow")
	}
	changed := len(b.openChanges) > 0
	if changed {
		markText(&t, b.changeMarks[b.openChanges[len(b.openChanges)-1]])
	}
	n := b.runNode(s, t, changed)
	if b.scriptRuns != nil {
		*b.scriptRuns = append(*b.scriptRuns, scriptRun{node: n, text: s, t: t, changed: changed})
	}
	return n
}

// autoColor reports a run of the automatic colour t that Writer prints
// white: the background it sits on, its own character background, else
// the nearest of its paragraph's, cell's and header's or footer's, is
// dark ([office.LibreOfficeDark]); on a light or no background it prints
// black.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/tdf104254_noHeaderWrapping.odt sets its
//     header line of the automatic colour on a paragraph background of
//     #bf819e; LibreOffice prints it white.
//   - libreoffice/odt: layout/i94666.odt and odfimport/space.odt print
//     text of the automatic colour on dark backgrounds white.
func (b *builder) autoColor(t textState) bool {
	bg := b.backdrop
	if t.background.A > 0 {
		bg = t.background
	}
	return office.LibreOfficeDark(bg)
}

// runNode returns the inline node of the text s in the text properties t,
// marked as changed text when changed.
func (b *builder) runNode(s string, t textState, changed bool) *layout.Node {
	sv := baseValue()
	applyText(&sv, t, true)
	if t.color == nil && b.autoColor(t) {
		sv.Color = css.Color{R: 1, G: 1, B: 1, A: 1}
	}
	sv.LineBreak = b.lineBreak
	if t.auto != 0 {
		sv.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(b.raise(t))}
		// Automatic escapement keeps the run inside the full-size line:
		// Writer's line does not grow for it, so its inline box takes no
		// height.
		sv.LineHeight = css.Pts(0)
		// Writer measures the run as tall as its full-size font, ascent
		// above the baseline and descent below: the room the smaller
		// glyphs leave on their far side is padding, which a Writer line
		// counts ([builder.escapedRoom]).
		side := css.Bottom
		if t.auto < 0 {
			side = css.Top
		}
		sv.Padding[side] = css.Pts(b.escapedRoom(t))
	}
	st := b.share(&sv)
	n := b.node(&layout.Node{Kind: layout.Element, Style: st, Lang: t.langTag(), ChangeBar: changed})
	tn := &layout.Node{Kind: layout.Text, Style: st, Text: s}
	office.SymbolNode(tn, b.fonts, symbolfont.RuleLibreOffice, b.symbols)
	n.Children = []*layout.Node{b.node(tn)}
	return n
}

// hasArabic reports a text holding an Arabic letter, which Writer
// stretches with kashida in a justified paragraph, where litho widens the
// spaces alone.
//
// # Corpus evidence
//
//   - litho/odt: ar-rtl prints the lines of its justified Arabic
//     paragraph with kashida glyphs inserted between joined letters.
func hasArabic(s string) bool {
	for _, r := range s {
		if r >= 0x0600 && unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// scriptRun is a run [builder.run] made in the paragraph being built: its
// node, its text and its text properties.
type scriptRun struct {
	node    *layout.Node
	text    string
	t       textState
	changed bool
}

// splitScripts cuts the runs of a paragraph, made in runs and laid in
// kids, at each change of script, rtl when the paragraph runs right to
// left: each part draws in the text properties of its script (ODF 1.3,
// Part 3, 20.270 to 20.281; [odf.Scripts]). The script of a character
// depends on the paragraph's text around it, across runs.
func (b *builder) splitScripts(kids []*layout.Node, runs []scriptRun, rtl bool) []*layout.Node {
	if !rtl && !slices.ContainsFunc(runs, func(r scriptRun) bool { return odf.MayMixScripts([]string{r.text}, false) }) {
		return kids
	}
	byNode := make(map[*layout.Node]int, len(runs))
	for i, r := range runs {
		byNode[r.node] = i
	}
	var order []int
	var find func(nodes []*layout.Node, depth int)
	find = func(nodes []*layout.Node, depth int) {
		for _, n := range nodes {
			if i, ok := byNode[n]; ok {
				order = append(order, i)
			} else if depth < odf.MaxDepth {
				find(n.Children, depth+1)
			}
		}
	}
	find(kids, 0)
	texts := make([]string, len(order))
	for k, i := range order {
		texts[k] = runs[i].text
	}
	parts, err := odf.SplitScripts(b.ctx, texts, rtl)
	if err != nil {
		b.stop(err)
		return kids
	}
	if parts == nil {
		return kids
	}
	split := make(map[*layout.Node][]*layout.Node, len(order))
	for k, i := range order {
		r := runs[i]
		if len(parts[k]) == 1 && parts[k][0].Script == odf.Western {
			continue
		}
		nodes := make([]*layout.Node, 0, len(parts[k]))
		for _, p := range parts[k] {
			nodes = append(nodes, b.runNode(p.Text, r.t.forScript(p.Script), r.changed))
		}
		split[r.node] = nodes
	}
	var rewrite func(nodes []*layout.Node, depth int) []*layout.Node
	rewrite = func(nodes []*layout.Node, depth int) []*layout.Node {
		var out []*layout.Node
		for i, n := range nodes {
			if repl, ok := split[n]; ok {
				if out == nil {
					out = append(make([]*layout.Node, 0, len(nodes)+len(repl)), nodes[:i]...)
				}
				out = append(out, repl...)
				continue
			}
			if depth < odf.MaxDepth && len(n.Children) > 0 {
				n.Children = rewrite(n.Children, depth+1)
			}
			if out != nil {
				out = append(out, n)
			}
		}
		if out == nil {
			return nodes
		}
		return out
	}
	return rewrite(kids, 0)
}

// inline appends the inline content of el's children, in the text
// properties t, to out (ODF 1.3, Part 3, 6).
func (b *builder) inline(el *odf.Element, t textState, out *[]*layout.Node, ws *wsState, depth int) {
	if depth > odf.MaxDepth || b.err != nil {
		return
	}
	depth++
	for _, c := range el.Children {
		if c.IsText() {
			if t.hidden || len(b.hiddenMarks) > 0 {
				continue
			}
			if s := ws.collapse(c.Text); s != "" {
				*out = append(*out, b.run(s, t))
			}
			continue
		}
		b.inlineElement(c, t, out, ws, depth)
	}
}

// hiddenMark opens the bookmark c when LibreOffice hides it, its
// loext:hidden true and its loext:condition empty: the text up to its
// bookmark-end prints nothing. A condition is not evaluated: the text it
// would hide prints.
//
// # Corpus evidence
//
//   - libreoffice/odt odfexport/tdf101856_overlapped.odt: LibreOffice
//     prints "Inner bookmark()" for a hidden bookmark around " hidden
//     text by inner bookmark ", inside a bookmark that is not hidden.
func (b *builder) hiddenMark(c *odf.Element) {
	name := c.A(odf.NSText, "name")
	if !c.Is(odf.NSText, "bookmark-start") || name == "" || c.A(odf.NSLOExt, "hidden") != "true" || c.A(odf.NSLOExt, "condition") != "" {
		return
	}
	if b.hiddenMarks == nil {
		b.hiddenMarks = map[string]bool{}
	}
	b.hiddenMarks[name] = true
}

// inlineElement appends one inline element.
func (b *builder) inlineElement(c *odf.Element, t textState, out *[]*layout.Node, ws *wsState, depth int) {
	switch c.Name.Space {
	case odf.NSText:
		switch c.Name.Local {
		case "span":
			st := b.spanText(t, c.A(odf.NSText, "style-name"))
			b.lastSpan = &st
			b.inline(c, st, out, ws, depth)
		case "s":
			count := 1
			if v, err := intconv.Atoi(c.A(odf.NSText, "c")); err == nil && v > 1 {
				count = min(v, maxSpaces)
			}
			if !t.hidden && len(b.hiddenMarks) == 0 {
				*out = append(*out, b.run(strings.Repeat(" ", count), t))
			}
			ws.space = false
		case "tab":
			if !t.hidden && len(b.hiddenMarks) == 0 {
				*out = append(*out, b.run("\t", t))
			}
			ws.space = false
		case "line-break":
			st := baseValue()
			applyText(&st, t, true)
			*out = append(*out, b.node(&layout.Node{Kind: layout.LineBreak, Style: b.share(&st)}))
			ws.space = true
		case "a":
			b.link(c, t, out, ws, depth)
		case "note":
			b.note(c, t, out, ws, depth)
		case "bookmark", "bookmark-start", "reference-mark", "reference-mark-start":
			if name := c.A(odf.NSText, "name"); name != "" {
				*out = append(*out, b.anchor(name))
			}
			b.hiddenMark(c)
		case "bookmark-end":
			delete(b.hiddenMarks, c.A(odf.NSText, "name"))
		case "reference-mark-end", "soft-page-break", "toc-mark", "toc-mark-start",
			"toc-mark-end", "alphabetical-index-mark", "alphabetical-index-mark-start",
			"alphabetical-index-mark-end", "user-index-mark", "user-index-mark-start",
			"user-index-mark-end", "change":
		case "change-start", "change-end":
			b.changeMark(c)
			if n := b.changeBound(c); n != nil {
				*out = append(*out, n)
			}
		case "page-number", "page-count", "page-continuation":
			b.pageField(c, t, out, ws, depth)
		case "date", "time":
			if v, ok := b.dateField(c, t.langTag()); ok {
				*out = append(*out, b.run(v, t))
				ws.space = false
				return
			}
			b.inline(c, t, out, ws, depth)
		case "file-name":
			if v, ok := odf.FileName(c, b.sourceFileName); ok {
				*out = append(*out, b.run(v, t))
				ws.space = false
				return
			}
			b.inline(c, t, out, ws, depth)
		case "hidden-text":
			if c.A(odf.NSText, "is-hidden") != "true" {
				b.inline(c, t, out, ws, depth)
			}
		case "hidden-paragraph":
		case "bookmark-ref", "reference-ref", "sequence-ref":
			b.crossReference(c, t, out, ws, depth)
		case "sequence":
			if name := c.A(odf.NSText, "ref-name"); name != "" {
				*out = append(*out, b.anchor(name))
			}
			b.inline(c, t, out, ws, depth)
		case "ruby":
			b.ruby(c, t, out, ws, depth)
		case "conditional-text":
			b.inline(c, t, out, ws, depth)
		case "chapter":
			b.chapterField(c, t, out, ws, depth)
		case "placeholder":
			b.placeholder(c, t, out, ws)
		default:
			// Every other field, text:date, text:author-name, text:title,
			// text:chapter, variables, sequences, references and the
			// rest, shows the content the document saved (ODF 1.3, Part
			// 3, 7).
			b.inline(c, t, out, ws, depth)
		}
	case odf.NSDraw:
		b.inlineFrame(c, out, ws, depth)
	case odf.NSOffice:
		// office:annotation and office:annotation-end draw nothing; they
		// mark where a comment sits when the comments are written.
		if b.comments != nil && (c.Name.Local == "annotation" || c.Name.Local == "annotation-end") {
			b.commentMark(c, out)
		}
	case odf.NSTable, odf.NSForm:
	default:
		b.inline(c, t, out, ws, depth)
	}
}

// placeholder appends a text:placeholder (ODF 1.3, Part 3, the
// text:placeholder element) as LibreOffice prints it: the room of its
// text in angle brackets, which Writer adds where the text has none, and
// nothing drawn in it. LibreOffice also makes a placeholder of the text
// type a text form field when it writes fields; litho does not.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice's PDF draws no text for placeholders of
//     the five types, "<Text one>", "<Tbl>", "<Frame>", "<Image>" and
//     "<Obj>", and sets the text after each 62.2, 33.1, 47.9, 45.8 and
//     32.3 points right of the text before; the form field of one saved
//     as "No brackets" holds "<No brackets>".
func (b *builder) placeholder(c *odf.Element, t textState, out *[]*layout.Node, ws *wsState) {
	s := c.TextContent()
	if s == "" || t.hidden || len(b.hiddenMarks) > 0 {
		return
	}
	if !strings.HasPrefix(s, "<") || !strings.HasSuffix(s, ">") || len(s) < 2 {
		s = "<" + s + ">"
	}
	n := b.runNode(s, t, false)
	st := *n.Style
	st.Visibility = css.Hidden
	hidden := b.share(&st)
	n.Style = hidden
	for _, k := range n.Children {
		k.Style = hidden
	}
	*out = append(*out, n)
	ws.space = false
}

// rubySize is the font size of ruby text whose style sets none: 6
// points, the size of Writer's Rubies character style, whatever the size
// of its base.
const rubySize = 6

// ruby appends a text:ruby (ODF 1.3, Part 3, 6.4) as a CSS ruby (CSS
// Ruby 1, 2): its base in line, its annotation in the text style
// text:ruby-text names, Writer's 6 points by default, above the base, or
// below it under style:ruby-position below (20.343). The narrower of the
// base and the annotation spreads over the other as style:ruby-align says
// (20.342), as Word spreads it: centred by default, from the start under
// left, to the end under right, the room shared between every two of its
// characters under distribute-letter and with half a share at each end
// under distribute-space, Latin letters as ideographs. Writer sets the
// annotation's line on the base's line and widens the base to an
// annotation wider than it, overhanging nothing (css.Office.WriterLines on
// the ruby). The ruby is tagged Ruby, its base RB and its annotation RT
// (ISO 32005, Table 5), and the annotation is read after its base. A base
// does not break across lines.
//
// # Corpus evidence
//
//   - litho/odt: ja-ruby prints its ruby text at 6 points over 12 and 20
//     point bases, centred on the base, "びょうどう" widening "平等" by 3
//     points on each side, the ruby's descent on the base's ascent (15.65
//     points above a 12 point Noto Sans CJK base line).
//   - litho/odt: ruby-align-position sets the narrower of base and
//     annotation at the start, the centre and the end, spread between
//     its characters, and with half a share at each end under left,
//     center, right, distribute-letter and distribute-space, above and
//     below the base: とう over 東京都 at 110.80, 122.80, 134.80, 110.80
//     and 140.79, 116.80 and 134.79; 東京 under とうきょう at 68.80,
//     71.80, 74.80, 68.80 and 86.79, 70.30 and 85.29.
func (b *builder) ruby(c *odf.Element, t textState, out *[]*layout.Node, ws *wsState, depth int) {
	base := make([]*layout.Node, 0, 1)
	b.inline(c.Child(odf.NSText, "ruby-base"), t, &base, ws, depth)
	rt := c.Child(odf.NSText, "ruby-text")
	annot := ""
	if rt != nil {
		annot = strings.TrimSpace(rt.TextContent())
	}
	if annot == "" || len(base) == 0 || t.hidden {
		*out = append(*out, base...)
		return
	}
	rs := t
	rs.size, rs.scripts[0].size, rs.scripts[1].size = rubySize, rubySize, rubySize
	rs.under, rs.through, rs.over = decoLine{}, decoLine{}, decoLine{}
	if name := rt.A(odf.NSText, "style-name"); name != "" {
		rs = b.spanText(rs, name)
	}
	props := b.styles.Resolve(b.scope, odf.FamilyRuby, c.A(odf.NSText, "style-name"), odf.RubyProps)
	annotNodes := b.scriptParts(annot, rs)
	cs := baseValue()
	applyText(&cs, t, false)
	cs.Display = css.Ruby
	switch props.Get("style:ruby-align") {
	case "left":
		cs.RubyAlign = css.RubyStart
	case "right":
		cs.RubyAlign = css.RubyEnd
	case "distribute-letter":
		cs.RubyAlign = css.RubyDistributeLetter
	case "distribute-space":
		cs.RubyAlign = css.RubyDistributeSpace
	default:
		cs.RubyAlign = css.RubyCenter
	}
	switch {
	case props.Get("loext:ruby-position") == "inter-character":
		cs.RubyPosition = css.RubyInterCharacter
	case props.Get("style:ruby-position") == "below":
		cs.RubyPosition = css.RubyUnder
	}
	cs.RubyOverhang = css.RubyOverhangNone
	cs.WriterLines = true
	cs.Margin[css.Left] = css.Pts(rubyAutospace(*out, base, t))
	// The annotation's block takes the annotation's font, so that no
	// strut of the body's size lowers its line.
	ts := baseValue()
	applyText(&ts, rs, false)
	ts.Display = css.RubyText
	ts.WhiteSpace = css.Pre
	ts.RubyPosition, ts.RubyAlign = cs.RubyPosition, cs.RubyAlign
	ts.WriterLines = true
	if cs.RubyPosition == css.RubyInterCharacter && sidewaysRuby(annot) {
		// Writer sets the annotation's one line sideways.
		ts.TextOrientation = css.OrientSideways
		b.restyle(annotNodes, func(st *css.Style) { st.WhiteSpace = css.Pre })
	}
	base = append(base, b.node(&layout.Node{Kind: layout.Element, Style: b.share(&ts), Role: "RT", Children: annotNodes}))
	*out = append(*out, b.node(&layout.Node{Kind: layout.Element, Style: b.share(&cs), Children: base}))
}

// sidewaysRuby reports an annotation Writer sets sideways beside its
// base: one that holds a letter of the Latin, Greek or Cyrillic script or
// a digit.
func sidewaysRuby(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// restyle applies set to the styles of nodes and their descendants.
func (b *builder) restyle(nodes []*layout.Node, set func(*css.Style)) {
	for _, n := range nodes {
		if n.Style != nil {
			st := *n.Style
			set(&st)
			n.Style = b.share(&st)
		}
		b.restyle(n.Children, set)
	}
}

// rubyAutospace returns the space Writer puts before a ruby whose nodes
// base follow the nodes before in a paragraph of text properties t: the
// autospace of the ideograph before it from the letter or digit its base
// starts with ([writerAutospace]), in ems of the ideograph's size, 0
// for none. Writer puts none between a base's last character and the
// text after the ruby.
//
// # Corpus evidence
//
//   - litho/odt: ruby-align-position, in LibreOffice's print, sets
//     "HTML" and "international" under their annotations 2.4 points after
//     the 12 point ideographs before them, whatever the alignment, and the
//     ideograph after each 0.05 points or less after the ruby's end.
func rubyAutospace(before, base []*layout.Node, t textState) float64 {
	if t.noAutospace {
		return 0
	}
	prev := lastText(before)
	next := firstText(base)
	if prev == nil || next == nil || prev.Style == nil {
		return 0
	}
	a, _ := utf8.DecodeLastRuneInString(prev.Text)
	z, _ := utf8.DecodeRuneInString(next.Text)
	if !text.Autospaced(a, z, true, true) {
		return 0
	}
	return writerAutospace * prev.Style.FontSize
}

// lastText returns the last text node of nodes and their descendants, nil
// for none.
func lastText(nodes []*layout.Node) *layout.Node {
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.Kind == layout.Text && n.Text != "" {
			return n
		}
		if t := lastText(n.Children); t != nil {
			return t
		}
	}
	return nil
}

// firstText returns the first text node of nodes and their descendants,
// nil for none.
func firstText(nodes []*layout.Node) *layout.Node {
	for _, n := range nodes {
		if n.Kind == layout.Text && n.Text != "" {
			return n
		}
		if t := firstText(n.Children); t != nil {
			return t
		}
	}
	return nil
}

// scriptParts returns the run nodes of the text s in the text properties
// t, each part of a script in its script's.
func (b *builder) scriptParts(s string, t textState) []*layout.Node {
	parts := [][]odf.ScriptPart{{{Text: s, Script: odf.Western}}}
	if p, err := odf.SplitScripts(b.ctx, []string{s}, false); err == nil && p != nil {
		parts = p
	}
	nodes := make([]*layout.Node, 0, len(parts[0]))
	for _, p := range parts[0] {
		nodes = append(nodes, b.runNode(p.Text, t.forScript(p.Script), false))
	}
	return nodes
}

// maxSpaces bounds the spaces one text:s inserts: 10,000. Anti-DoS guard,
// not spec-mandated: a page line holds a few hundred.
const maxSpaces = 10_000

// anchor returns an empty inline node carrying the link target name.
func (b *builder) anchor(name string) *layout.Node {
	return b.node(&layout.Node{Kind: layout.Element, Style: b.plainStyle(), ID: name})
}

// plainStyle returns [baseStyle] shared ([builder.share]), one value for
// every link and anchor of the document: an updated index of thousands of
// entries holds one style for their links, not one each.
func (b *builder) plainStyle() *css.Style {
	if b.plain == nil {
		st := baseValue()
		b.plain = b.share(&st)
	}
	return b.plain
}

// link appends a text:a (ODF 1.3, Part 3, 6.1.8): its content as a link
// to xlink:href, a "#name" reference staying inside the document.
func (b *builder) link(c *odf.Element, t textState, out *[]*layout.Node, ws *wsState, depth int) {
	href := b.pkg.LinkTarget(c.A(odf.NSXLink, "href"))
	t = b.spanText(t, c.A(odf.NSText, "style-name"))
	var kids []*layout.Node
	b.inline(c, t, &kids, ws, depth)
	if href == "" {
		*out = append(*out, kids...)
		return
	}
	if strings.HasPrefix(href, "#") {
		// Writer's references to headings and frames name them
		// "#name|outline"; the name is the target.
		if i := strings.LastIndexByte(href, '|'); i > 0 {
			href = href[:i]
		}
	}
	n := b.node(&layout.Node{Kind: layout.Element, Style: b.plainStyle(), Href: href, Role: "Link", Children: kids})
	*out = append(*out, n)
}

// crossReference appends a text:bookmark-ref, text:reference-ref or
// text:sequence-ref (ODF 1.3, Part 3, 7.7.6, 7.7.5 and 7.7.8): the content
// the document saved, a link to the bookmark, reference mark or sequence
// field its text:ref-name names, as Writer exports a cross-reference. A
// name nothing in the document carries links nowhere.
//
// # Corpus evidence
//
//   - libreoffice/odt odfexport/CrossRefHeadingBookmark.fodt,
//     odfexport/referencelanguage.odt: Writer's PDF links each of the 18
//     references, bookmark and sequence references, every reference
//     format among them, to the page of its target.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, Writer links a
//     reference-ref, the text of a bookmark-ref and a sequence-ref of
//     category and value; it leaves unlinked the page of a bookmark, of a
//     sequence and of a note, a sequence-ref of value alone in another
//     document, and every note-ref, which this converter does not link.
func (b *builder) crossReference(c *odf.Element, t textState, out *[]*layout.Node, ws *wsState, depth int) {
	var kids []*layout.Node
	b.inline(c, t, &kids, ws, depth)
	name := c.A(odf.NSText, "ref-name")
	if name == "" || len(kids) == 0 {
		*out = append(*out, kids...)
		return
	}
	*out = append(*out, b.node(&layout.Node{Kind: layout.Element, Style: baseStyle(), Href: "#" + name, Role: "Link", Children: kids}))
}

// changeMark opens or closes, at a text:change-start or text:change-end
// (ODF 1.3, Part 3, 5.5.7), the change of the marked view whose mark the
// runs between are drawn with ([builder.run]); the other views have
// rewritten the text already ([resolveChanges]).
func (b *builder) changeMark(c *odf.Element) {
	id := c.A(odf.NSText, "change-id")
	if _, ok := b.changeMarks[id]; !ok {
		return
	}
	b.openChanges = slices.DeleteFunc(b.openChanges, func(s string) bool { return s == id })
	if c.Name.Local == "change-start" {
		b.openChanges = append(b.openChanges, id)
	}
}

// pageField appends a text:page-number, text:page-count or
// text:page-continuation (ODF 1.3, Part 3, 7.3.4, 7.5.18 and 7.3.5): in
// a header or footer the number of the page it is drawn on, moved by
// text:page-adjust and a text:select-page of previous or next, in the
// page layout's number format, else the content the document saved. A
// number past the last page is empty, and so is a continuation to the
// next page on the last page, as Writer prints them.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a footer of a
//     three-page document prints a page number of page-adjust 1 or of
//     select-page next as 2 and 3 on pages 1 and 2 and empty on page 3,
//     one of page-adjust 5 empty on every page, ones of page-adjust -1
//     or select-page previous as 0, 1 and 2; a continuation of
//     select-page next prints its string on pages 1 and 2 alone, one of
//     select-page previous on every page.
//   - libreoffice/odt: layout/U-min.fodt prints its one page with an
//     empty footer of page-adjust 1.
func (b *builder) pageField(c *odf.Element, t textState, out *[]*layout.Node, ws *wsState, depth int) {
	if b.hf == nil {
		b.inline(c, t, out, ws, depth)
		return
	}
	step := 0
	switch c.A(odf.NSText, "select-page") {
	case "next":
		step = 1
	case "previous":
		step = -1
	}
	if c.Name.Local == "page-continuation" {
		if step <= b.hf.after {
			*out = append(*out, b.run(c.A(odf.NSText, "string-value"), t))
			ws.space = false
		}
		return
	}
	n := b.hf.number
	if c.Name.Local == "page-count" {
		n = b.hf.count
	} else {
		if adj, err := intconv.Atoi(c.A(odf.NSText, "page-adjust")); err == nil {
			step += max(-intconv.MaxCountStart, min(adj, intconv.MaxCountStart))
		}
		if step > b.hf.after {
			return
		}
		n += step
	}
	format := c.A(odf.NSStyle, "num-format")
	if format == "" {
		format = b.hf.format
	}
	if c.Name.Local == "page-count" && c.A(odf.NSStyle, "num-format") == "" {
		format = "1"
	}
	*out = append(*out, b.run(formatNumber(n, format), t))
	ws.space = false
}

// section builds a text:section (ODF 1.3, Part 3, 5.4.1): a block of its
// section style, its columns, background and margins, left out when
// text:display is none.
func (b *builder) section(c *odf.Element, ctx blockCtx) []*layout.Node {
	if c.A(odf.NSText, "display") == "none" || c.A(odf.NSText, "condition") != "" && c.A(odf.NSText, "is-hidden") == "true" {
		return nil
	}
	st := baseStyle()
	st.Display = css.Block
	props := b.styles.Resolve(b.scope, odf.FamilySection, c.A(odf.NSText, "style-name"), odf.SectionProps)
	if v := props.Get("fo:background-color"); v != "" {
		if col, ok := odf.ParseColor(v); ok {
			st.BackgroundColor = cssColor(col)
		}
	}
	for i, s := range []string{"fo:margin-top", "fo:margin-right", "fo:margin-bottom", "fo:margin-left"} {
		if pt, ok := odf.Length(props.Get(s)); ok {
			st.Margin[i] = css.Pts(pt)
		}
	}
	b.columns(st, props.Child("style:columns"), b.currentAreaWidth()-st.Margin[css.Left].Value-st.Margin[css.Right].Value, false)
	n := b.node(&layout.Node{Kind: layout.Element, Style: st, Role: "Sect", ID: c.A(odf.NSText, "name")})
	collected := b.sectionNotes(c.A(odf.NSText, "style-name"))
	n.Children = b.wrapLists(b.blocks(c, ctx), 0)
	if collected != nil {
		n.Children = append(n.Children, collected()...)
	}
	return []*layout.Node{n}
}

// columns sets the style:columns of a section, or a page when page is
// set (ODF 1.3, Part 3, 17.12): the count, the gap and the separator.
// Columns that state fo:column-gap are Writer's automatic columns: of
// equal widths, that gap apart, the style:column widths and indents set
// aside. Columns that state none take their style:column widths and
// indents.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/section-columns-separator.fodt states a
//     0.6 cm fo:column-gap over columns indented 0.248 cm each side;
//     LibreOffice prints two equal columns 0.6 cm apart.
//   - libreoffice/odt: layout/many-paragraphs-per-page-in-6-columns.odt
//     prints its six page columns 129.65 pt apart, equal columns of its
//     0.078 in gap, its first column's start indent of 0 aside.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, two section columns
//     of rel-widths 1 and 2 print equal under a 1 cm fo:column-gap and
//     0.25 cm indents, 1 cm apart; equal under a gap of 0 cm and 0.5 cm
//     indents, touching; a third and two thirds wide, 1 cm apart, under
//     no fo:column-gap and 0.5 cm indents.
func (b *builder) columns(st *css.Style, cols *odf.Element, width float64, page bool) {
	if cols == nil {
		return
	}
	count, err := intconv.Atoi(cols.A(odf.NSFO, "column-count"))
	if err != nil || count < 2 {
		return
	}
	st.Columns.Count = min(count, maxColumns)
	st.Columns.Width = css.Dimension{Kind: css.Auto}
	gap, automatic := odf.Length(cols.A(odf.NSFO, "column-gap"))
	kids := cols.All(odf.NSStyle, "column")
	if len(kids) > 0 && !automatic {
		// Each style:column carries its own spacing: the gap is the end
		// indent of one plus the start indent of the next.
		end, _ := odf.Length(kids[0].A(odf.NSFO, "end-indent"))
		start := 0.0
		if len(kids) > 1 {
			start, _ = odf.Length(kids[1].A(odf.NSFO, "start-indent"))
		}
		if end+start > 0 {
			gap = end + start
		}
		if tracks, first, last, ok := b.columnTracks(kids, width); ok {
			applyColumnTracks(st, tracks, first, last)
		}
	}
	st.ColumnGap = css.Pts(max(gap, 0))
	if sep := cols.Child(odf.NSStyle, "column-sep"); sep != nil && sep.A(odf.NSStyle, "style") != "none" {
		w, ok := odf.Length(sep.A(odf.NSStyle, "width"))
		if !ok {
			w = 0.75
		}
		st.Columns.RuleWidth = w
		st.Columns.RuleStyle = css.Solid
		switch sep.A(odf.NSStyle, "style") {
		case "dotted":
			st.Columns.RuleStyle = css.Dotted
		case "dashed":
			st.Columns.RuleStyle = css.Dashed
		}
		st.Columns.RuleColor = css.Color{A: 1}
		if c, ok := odf.ParseColor(sep.A(odf.NSStyle, "color")); ok {
			st.Columns.RuleColor = cssColor(c)
		}
		st.Columns.Separator = columnSeparator(sep, page)
	}
}

// columnSeparator returns how Writer draws the style:column-sep sep (ODF
// 1.3, Part 3, 17.14) of the columns of a page, when page is set, or of a
// section: between every two columns, those that hold no text too, its
// style:height share of the columns' height, 100 % when absent, at the
// top, the middle or the bottom of it as style:vertical-align says; the
// columns of a page are as tall as the page's body.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/colored-sections-separators.fodt holds
//     one line in the first of two section columns; LibreOffice draws the
//     separator one line tall beside the empty second column.
//   - libreoffice/odt: layout/many-paragraphs-per-page-in-6-columns.odt
//     fills one of the six page columns of its last page with four
//     lines; LibreOffice draws the five separators the whole height of
//     the page's body.
//   - libreoffice/odt: odfexport/section-columns-separator.fodt draws its
//     separator of style:height 50 % and style:vertical-align bottom over
//     the lower half of its section's columns.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, three section
//     columns of a 50 % separator print it over the top, middle or bottom
//     half of the columns' height as style:vertical-align says; three
//     columns holding one line in the first print both separators one
//     line tall.
func columnSeparator(sep *odf.Element, page bool) css.ColumnSeparator {
	out := css.ColumnSeparator{Every: true, Page: page}
	if v, ok := odf.Percent(sep.A(odf.NSStyle, "height")); ok && v > 0 && v < 1 {
		out.Share = v
	}
	switch sep.A(odf.NSStyle, "vertical-align") {
	case "middle":
		out.Place = 0.5
	case "bottom":
		out.Place = 1
	}
	return out
}

// currentAreaWidth returns the width of the page area of the master page
// the body being built is on: the content width of what fills it. A
// section in a frame or a table cell is narrower; the column tracks are
// shares of the width, which the engine lays out on the container it
// finds.
func (b *builder) currentAreaWidth() float64 {
	pg := b.currentGeom()
	return pg.box.Width - pg.box.Margin[css.Left] - pg.box.Margin[css.Right]
}

// columnTracks returns the columns kids, the style:column elements of a
// style:columns (ODF 1.3, Part 3, 17.13), in a container whose content is
// width wide: each column takes its style:rel-width share of the width
// less its fo:start-indent and fo:end-indent, the gap after it being its
// end indent and the next one's start indent; first and last are the
// first column's start indent and the last one's end indent. ok is false
// when a column's share does not read as a finite, non-negative number.
func (b *builder) columnTracks(kids []*odf.Element, width float64) (tracks []columnTrack, first, last float64, ok bool) {
	rel := make([]float64, len(kids))
	sum := 0.0
	for i, k := range kids {
		v, err := strconv.ParseFloat(strings.TrimSuffix(k.A(odf.NSStyle, "rel-width"), "*"), 64)
		if err != nil || !numeric.NonNegative(v) || math.IsInf(v, 0) {
			return nil, 0, 0, false
		}
		rel[i] = v
		sum += v
	}
	if sum <= 0 {
		return nil, 0, 0, false
	}
	starts, ends := make([]float64, len(kids)), make([]float64, len(kids))
	for i, k := range kids {
		starts[i], _ = odf.Length(k.A(odf.NSFO, "start-indent"))
		ends[i], _ = odf.Length(k.A(odf.NSFO, "end-indent"))
	}
	for i := range kids {
		t := columnTrack{Width: max(float64(rel[i]/sum*width)-starts[i]-ends[i], 0)}
		if i+1 < len(kids) {
			t.Gap = ends[i] + starts[i+1]
		}
		tracks = append(tracks, t)
	}
	return tracks, starts[0], ends[len(ends)-1], true
}

// maxColumns bounds the columns of a section or page: 99, Writer's own
// limit.
const maxColumns = 99
