package docx

import (
	"context"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/formula"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/omml"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// understood lists the namespaces whose mc:Choice the converter reads
// (ECMA-376 Part 3, 10.2): the Word 2010 shapes, groups, drawing canvases
// and drawing extensions, DrawingML, and the cx1 and cx2 namespaces an
// Office 2016 chart's Choice requires, whose chart the converter draws
// rather than the Fallback picture, as Word does; any other Choice takes
// its Fallback.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo74401.docx: Word draws the triangle
//     of a canvas's Choice, its text in the triangle's lower half, where
//     the VML Fallback's text box sets the text at the top of the shape's
//     box.
var understood = []string{
	ooxml.NSW, ooxml.NSWPS, ooxml.NSWPG, nsWPC, ooxml.NSWP14, ooxml.NSW14, ooxml.NSA, ooxml.NSPic, ooxml.NSWP,
	"http://schemas.microsoft.com/office/drawing/2015/9/8/chartex",
	"http://schemas.microsoft.com/office/drawing/2015/10/21/chartex",
}

// settings are the document settings the converter reads (ECMA-376 Part
// 1, 17.15).
type settings struct {
	// defaultTab is the default tab stop interval in points (17.15.1.25).
	defaultTab float64
	// evenAndOdd selects distinct even page headers and footers
	// (17.10.1).
	evenAndOdd bool
	// gutterAtTop puts every section's gutter above its top margin
	// (17.15.1.49); mirrorMargins swaps the side margins of even pages
	// (17.15.1.57).
	gutterAtTop, mirrorMargins bool
	// lang, langEastAsia and langBidi are the languages of
	// w:themeFontLang (17.15.1.88): the document's, and those choosing
	// the East Asian and complex script theme fonts.
	lang, langEastAsia, langBidi string
	// compat is the Word version the document asks to be laid out as
	// (MS-DOCX, 2.3.4 compatibilityMode): 15 for Word 2013 and later, 0
	// when unset, which reads as an earlier version.
	compat int
	// balanceSpaces is set by balanceSingleByteDoubleByteWidth with
	// useFELayout (17.15.3.1, 17.15.3.3): [document.balancedSpaces].
	balanceSpaces bool
	// cellGrid is adjustLineHeightInTable (17.15.3.1): the lines of a
	// table cell lie on the section's line grid ([document.onGrid]).
	cellGrid bool
	// balanceWidth is balanceSingleByteDoubleByteWidth (17.15.3.1), with
	// or without useFELayout: [css.Style.WideLetterSpacing].
	balanceWidth bool
	// compressPunct is set by characterSpacingControl compressPunctuation
	// or compressPunctuationAndJapaneseKana (17.15.1.18), doNotCompress
	// being its default: [css.Style.CompressPunctuation].
	compressPunct bool
	// eastAsianLayout is useFELayout (17.15.3.3): Word lays East Asian
	// text out by its own rules, the space of [wordAutospace] among them.
	eastAsianLayout bool
	// addSpacing is set by doNotUseHTMLParagraphAutoSpacing
	// ([document.finish]).
	addSpacing bool
	// math are the math settings (22.1.2.62 mathPr).
	math omml.Settings
	// footnotePr and endnotePr are the document-wide note properties
	// (17.11.12, 17.11.5), nil for none.
	footnotePr, endnotePr *ooxml.Element
}

// document is one conversion's state: the package, its resolved parts
// and what the build collects.
type document struct {
	// rightVertical reports a rightVertical ruby built
	// ([document.uprightRubies]).
	rightVertical bool
	// stated is the language most of the document's runs state, taken when
	// its styles state none ([document.lang]); set once the tree is built.
	stated string
	// ctx is the conversion's context: a document lives for the one
	// [Convert] call that makes it.
	ctx context.Context
	// recolored remembers the pictures their blips recoloured.
	recolored ooxml.BlipMemo
	// shades holds the tiles of the pattern shadings the layout loads.
	shades shadeTiles
	// bound holds the custom XML data stores content controls bind to.
	bound bindings
	// wordChunks counts the WordprocessingML chunks imported
	// ([maxWordChunks]).
	wordChunks int
	// imported holds the document styles Word's import makes of the
	// HTML chunks imported so far, nil before the first
	// ([document.chunkCascade]).
	imported *importedStyles
	// outlines reads the glyph outlines of warped text.
	outlines text.Outlines
	pkg      *ooxml.Package
	main     string
	fonts    *text.Fonts
	opts     office.Options
	// fits holds what w:fitText makes of the runs it fits
	// ([document.fitTexts]), nil when none does.
	fits map[*ooxml.Element]fitRun
	// symbols maps what the symbol runs draw back to their codes.
	symbols *office.SymbolCodes
	// captions maps the drawing of a picture to the caption a paragraph
	// beside it gives it ([document.markCaptions]), nil when none does or
	// office.Options.DerivedAltText is off.
	captions  map[*ooxml.Element]string
	theme     *ooxml.Theme
	styles    *styleSheet
	numbering *numbering
	settings  settings
	// comments holds the comments of the text, nil when the conversion
	// leaves them out (office.Options.Comments).
	comments  *comments
	footnotes map[string]*ooxml.Element
	// footNotice is the footnote of type continuationNotice, nil for none
	// (17.11.6).
	footNotice *ooxml.Element
	// blankSeparator marks a footnote separator (17.11.23 separator) that
	// holds no separator mark and no text: Word draws no rule above the
	// notes ([footnoteRule]).
	blankSeparator bool
	endnotes       map[string]*ooxml.Element
	// footnotesPart and endnotesPart name the parts the notes come from,
	// whose relationships their hyperlinks and pictures resolve against.
	footnotesPart, endnotesPart string
	// linePitch is the line pitch in points of the document grid of the
	// section whose body is being built (17.6.5 docGrid of type lines or
	// linesAndChars), 0 for none.
	linePitch float64
	// charGrid is how the document grid of that section sets its
	// characters ([sectionCharGrid]).
	charGrid charGrid
	// charUnit is the width in points of the character a paragraph's
	// indents in character units count hundredths of (17.3.1.12 ind
	// leftChars): the document's default run size ([defaultCharUnit]
	// until the styles are read).
	charUnit float64

	warnings []typeset.Warning
	// formulas lays the equations out, nil until the first one.
	formulas *formula.Setter
	// effectPixels counts the pixels of the drawings' effects, against
	// effect.MaxPagePixels.
	effectPixels effect.Page
	warned       map[string]bool
	// err is the first error that ends the conversion met where a
	// construct is otherwise left out with a warning ([document.stop]).
	err error
	// tree charges the tree being built to the conversion's budget until
	// its styles are shared, nil after ([treeHold]).
	tree     *treeHold
	headings []heading
	// toc rebuilds the tables of contents of the body, nil unless
	// office.Options.UpdateIndexes is on and the body holds one
	// ([document.scanTOCs]).
	toc *tocs
	// refs resolves the STYLEREF fields, nil when no field names a style
	// ([document.scanStyleRefs]).
	refs *styleRefs
	// lineSect is the section properties lineCfg was read from, once
	// lineRead is set: the line numbering of the section being read, nil
	// for none ([document.countLines]). numbered maps each numbered
	// paragraph block to its section's numbering, counted holds them for
	// the layout.
	lineSect *ooxml.Element
	lineCfg  *lineNumbering
	lineRead bool
	numbered map[*layout.Node]*lineNumbering
	counted  map[*layout.Node]bool
	// hfRoots holds the parsed headers and footers by part name, nil for
	// a part that does not parse ([document.hfRoot]).
	hfRoots map[string]*ooxml.Element
	// nextID numbers the anchors the converter makes up.
	nextID int
	// pictures caches decoded pictures by part name.
	pictures map[string]*layout.Picture
	// lineFactors caches the ascent, descent and line gap of a font, as
	// factors of its size.
	lineFactors map[string][3]float64
	// fontClass maps a lower-cased family to its fallback face.
	fontClass map[string]string
	// fontAlt maps a lower-cased family to the alternate name its font
	// table entry gives it (ECMA-376 Part 1, 17.8.3.1 altName).
	fontAlt map[string]string
	// footnoteNumber and endnoteNumber count the footnotes and endnotes
	// numbered so far.
	footnoteNumber, endnoteNumber int
	// vertical reports that the text being built is set in vertical lines:
	// those of its section ([sectionWritingMode]) or of the table cell
	// that holds it ([cellTextDirection]).
	vertical bool
	// noteSect is the section properties of the section whose body is
	// being built, nil outside the body, and noteSects its index;
	// footSect and endSect the section the last footnote and endnote
	// were numbered in ([document.noteMark]).
	noteSect                     *ooxml.Element
	noteSects, footSect, endSect int
	// pageNotes are the footnotes numbered on each page, in document
	// order ([document.renumberNotes]).
	pageNotes []*pageNote
	// noteBuilds counts the times each note's body was built, one a
	// reference to it.
	noteBuilds    map[*ooxml.Element]int
	endnoteBodies []*layout.Node
	// nodes counts the layout nodes built, against [maxNodes].
	nodes int
	// pending collects the drawings of the section being read whose
	// position needs its page; inBody is set while the body is read and
	// nested counts the table cells, text boxes and notes being built,
	// whose drawings are not anchored to the page.
	pending []pendingAnchor
	// heightAnchors are the drawings of the body positioned from the page
	// at a height that depends on the page's, which a single page sets
	// once its content is laid out (see [heightAnchor]).
	heightAnchors []heightAnchor
	// page holds the page size and margins of the body section being
	// read, nil outside the body: what a drawing sized relative to the
	// page or its margins is sized from ([document.relativeSize]).
	page *section
	// columned reports that the body section being read sets its text in
	// more than one column.
	columned bool
	// columnBreaks collects the paragraphs of the section being read
	// that a column break starts.
	columnBreaks []*layout.Node
	// inlineGroups are the inline groups read, true for a VML one, and
	// liftedGroups those of placed frames that [document.liftFramedGroups]
	// raises on the section being read.
	inlineGroups map[*layout.Node]bool
	liftedGroups []liftedGroup
	inBody       bool
	nested       int
	// inCell counts the table cells being built, whose paragraphs'
	// frame properties are ignored.
	inCell int
	// cellPad is the left padding, in points, of the innermost table
	// cell being built.
	cellPad float64
	// inFixed is set while the cells of a table of fixed layout are
	// built: a table in them keeps its grid, never fitted to its cell
	// ([fitsText]).
	//
	// # Corpus evidence
	//
	//   - probe, docx: n01 and n02-docx-nested-tables W5 (modes 15 and
	//     14): Word prints an autofit table of no width and a grid of 2 by
	//     2500 twips in a 3000-twip cell of a fixed table 250 points wide,
	//     past the cell, where it fits the same grid to the cell of an
	//     autofit table (W1).
	inFixed bool
	// narrow is set while the cells of a fixed table's column widened
	// to its cell margins are built ([fixedFloor]): their text breaks
	// between its letters, a letter alone on a line.
	narrow bool
	// rubySize is the font size in points of the ruby text being built,
	// its w:hps, which every run of the w:rt takes ([document.ruby]); nil
	// outside ruby text and for a ruby that states none.
	rubySize *float64
	// combineWith holds, while a run is built, the runs after it that
	// share its two lines in one ([combinedRuns]); combined reports that
	// the run took them ([document.twoLines]).
	combineWith []*ooxml.Element
	combined    bool
	// runSeq counts the runs built, which places a run among them
	// ([document.recordRunRef]).
	runSeq int
	// inFloating counts the floating tables (17.4.58) being built, whose
	// page breaks are dropped ([document.run]).
	inFloating int
	// under is the shading the paragraph being built lies on: its own
	// (17.3.1.31 shd), else its table cell's (17.4.32 shd), nil for
	// none; it decides the colour of automatic text ([autoTextBackground]).
	under *css.Color
	// boxText is the colour of the automatic text of the text box being
	// built, from its shape's font reference ([document.boxTextColor]),
	// nil outside one or for none.
	boxText *css.Color
	// vmlTypes maps a VML shape type's id to its shape type number
	// (o:spt, Part 4, 14.1.2.20), for the shapes that name it.
	vmlTypes map[string]int
	// vmlTypeElems maps a VML shape type's id to its element, whose
	// textpath a shape of the type inherits.
	vmlTypeElems map[string]*ooxml.Element
	// inMargin is set while a header or footer is built; marginAnchors
	// collects its drawings positioned from the page.
	inMargin      bool
	marginAnchors []pendingAnchor
	// fromPara collects the drawings of the paragraph being built that
	// are positioned from its top ([document.paragraph]).
	fromPara []*layout.Node
	// background is the page background of every page, nil for none.
	background *css.Style
	// form gathers the form controls made fields.
	form formState
	// root is the main part's root, read before the parts it relates to
	// so that the marked view numbers the authors of its revisions
	// first; nil once the layout tree is built ([document.releaseRoot]),
	// and dropRoot gives back what the tree holds of the memory budget.
	root     *ooxml.Element
	dropRoot func(kept int64)
	// revisions rewrites each story part into the tracked-changes view.
	revisions *revisions
	// shared holds the styles of the tree's nodes: paragraphs, runs and
	// table parts share theirs from the moment the node is made
	// ([document.share]), the other nodes once the tree is finished
	// ([layout.ShareStyles]). A shared style is written no more.
	shared *css.Styles
}

// heading is a paragraph with an outline level, for the outline.
type heading struct {
	node  *layout.Node
	level int
}

// maxNodes caps the layout nodes the converter builds. Anti-DoS guard, not
// spec-mandated: it bounds the tree a document of [ooxml.MaxElements]
// elements expands to through fields, numbering and repeated headers.
const maxNodes = 4_000_000

// oneBody moves the content of every w:body of the document root after
// the first into the first, in order, as Word reads a main part of
// several bodies, where ECMA-376 Part 1, 17.2.2 allows one: one flow of
// paragraphs on the pages of one section. The body keeps one sectPr
// (17.6.17), the last a body holds; those of the bodies before it are
// dropped. A root of one body is left as it is.
//
// # Corpus evidence
//
//   - poi/docx document/MultipleBodyBug.docx: Word prints the paragraph
//     of each of its three bodies on one page, one line under the other.
func oneBody(root *ooxml.Element) {
	var first, sect *ooxml.Element
	bodies := 0
	for _, c := range root.Kids() {
		if c.Is(w, "body") {
			bodies++
			if first == nil {
				first = c
			}
		}
	}
	if bodies < 2 {
		return
	}
	var kids []*ooxml.Element
	keep := root.Children[:0]
	for _, c := range root.Children {
		if !c.Is(w, "body") {
			keep = append(keep, c)
			continue
		}
		if c == first {
			keep = append(keep, c)
		}
		for _, k := range c.Children {
			if k.Is(w, "sectPr") {
				sect = k
				continue
			}
			kids = append(kids, k)
		}
	}
	if sect != nil {
		kids = append(kids, sect)
	}
	clear(root.Children[len(keep):])
	root.Children = keep
	first.Children = kids
}

// load opens the package's main part and the parts it relates to.
func load(ctx context.Context, pkg *ooxml.Package, fonts *text.Fonts, opts office.Options) (*document, error) {
	main, err := pkg.MainPart(ctx)
	if err != nil {
		return nil, err
	}
	if ct := pkg.ContentType(main); ct != "" && !strings.Contains(ct, "wordprocessingml") {
		return nil, fmt.Errorf("%w: the main part is %s, not WordprocessingML", office.ErrMalformed, warn.Shown(ct))
	}
	d := &document{
		ctx: ctx, pkg: pkg, main: main, fonts: fonts, opts: opts, symbols: office.NewSymbolCodes(),
		warned: map[string]bool{}, pictures: map[string]*layout.Picture{}, lineFactors: map[string][3]float64{}, vmlTypes: map[string]int{}, vmlTypeElems: map[string]*ooxml.Element{},
		settings: settings{defaultTab: 36, math: omml.DefaultSettings()}, shared: css.NewStyles(), tree: &treeHold{mem: limits.BudgetFrom(ctx)},
		revisions: &revisions{view: opts.TrackedChanges, authors: map[string]int{}, marked: map[*ooxml.Element]bool{}, markEnd: map[*ooxml.Element]bool{}, markStart: map[*ooxml.Element]bool{}, moved: map[*ooxml.Element]bool{}},
	}
	if d.root, d.dropRoot, err = d.partReleasable(main); err != nil {
		return nil, fmt.Errorf("reading the main part: %w", err)
	}
	oneBody(d.root)
	// A package without a theme part takes Office's (ECMA-376 Part 1,
	// 20.1.6.10 leaves a missing theme to the application).
	d.theme = ooxml.OfficeTheme()
	d.readFontTable(nil)
	if name := pkg.RelatedPart(ctx, main, ooxml.RelTheme); name != "" {
		if root, err := d.part(name); err == nil {
			d.theme = ooxml.ParseTheme(root)
		} else if !isSoft(err) {
			return nil, err
		}
	}
	if name := pkg.RelatedPart(ctx, main, ooxml.RelSettings); name != "" {
		root, err := d.part(name)
		if err != nil && !isSoft(err) {
			return nil, err
		}
		d.readSettings(root)
	}
	var stylesRoot *ooxml.Element
	if name := pkg.RelatedPart(ctx, main, ooxml.RelStyles); name != "" {
		if stylesRoot, err = d.part(name); err != nil && !isSoft(err) {
			return nil, err
		}
	}
	d.styles = d.parseStyles(stylesRoot)
	var numRoot *ooxml.Element
	if name := pkg.RelatedPart(ctx, main, ooxml.RelNumbering); name != "" {
		if numRoot, err = d.part(name); err != nil && !isSoft(err) {
			return nil, err
		}
	}
	d.numbering = d.parseNumbering(pkg.RelatedPart(ctx, main, ooxml.RelNumbering), numRoot)
	var fontRoot *ooxml.Element
	fontPart := pkg.RelatedPart(ctx, main, ooxml.RelFontTable)
	if fontPart != "" {
		if fontRoot, err = d.part(fontPart); err != nil && !isSoft(err) {
			return nil, err
		}
	}
	d.readFontTable(fontRoot)
	if d.loadEmbeddedFonts(fontPart, fontRoot); d.err != nil {
		return nil, d.err
	}
	if opts.Comments != models.CommentsHidden {
		d.readComments()
	}
	d.footnotesPart = pkg.RelatedPart(ctx, main, ooxml.RelFootnotes)
	if d.footnotes, err = d.readNotes(d.footnotesPart, "footnote"); err != nil {
		return nil, err
	}
	d.endnotesPart = pkg.RelatedPart(ctx, main, ooxml.RelEndnotes)
	if d.endnotes, err = d.readNotes(d.endnotesPart, "endnote"); err != nil {
		return nil, err
	}
	return d, nil
}

// part parses the part name with the converter's markup compatibility,
// the revisions of a story part rewritten into the tracked-changes view
// ([revisions.resolve]).
func (d *document) part(name string) (*ooxml.Element, error) {
	root, _, err := d.partReleasable(name)
	return root, err
}

// partReleasable is [document.part] for a caller that drops the tree
// before the conversion ends: release gives back what the tree's
// elements hold of the memory budget, those the tracked-changes view
// made included, but kept of them, the elements the caller still holds
// ([ooxml.Package.ParseXMLReleasable]). It is never nil.
func (d *document) partReleasable(name string) (root *ooxml.Element, release func(kept int64), err error) {
	root, release, err = d.pkg.ParseXMLReleasable(d.ctx, name, understood)
	if err != nil {
		return nil, func(int64) {}, err
	}
	if root.Space == w {
		switch root.Local {
		case "document", "hdr", "ftr", "footnotes", "endnotes":
			d.revisions.resolve(root, 0)
			added := d.revisions.added
			d.revisions.added = 0
			mem := limits.BudgetFrom(d.ctx)
			if err := mem.ChargeUnits(added, limits.XMLElementCost, "XML trees"); err != nil {
				return nil, func(int64) {}, err
			}
			parsed := release
			release = func(kept int64) {
				// The view's elements are given back first, then the
				// parse's but those still held.
				back := max(added-max(kept, 0), 0)
				mem.Release(back * limits.XMLElementCost)
				parsed(kept - (added - back))
				added -= back
			}
		}
	}
	return root, release, nil
}

// stop records err as the document's error when it ends the conversion
// (see limits.Stops) and reports whether it does. A construct whose error
// does not stop the conversion is left out with a warning.
func (d *document) stop(err error) bool {
	if !limits.Stops(err) {
		return false
	}
	if d.err == nil {
		d.err = err
	}
	return true
}

// isSoft reports an error a secondary part may fail with and the
// conversion survive: the part is malformed or missing. A cap or a
// cancelled context stops the conversion.
func isSoft(err error) bool {
	return err != nil && (ooxml.IsMissing(err) || isMalformed(err))
}

// readSettings reads the settings part's root, w:settings.
func (d *document) readSettings(root *ooxml.Element) {
	d.settings.math = omml.ReadSettings(root.Child(ooxml.NSM, "mathPr"))
	if root == nil {
		return
	}
	d.settings.footnotePr, d.settings.endnotePr = root.Child(w, "footnotePr"), root.Child(w, "endnotePr")
	if v, ok := ooxml.Twips(attrOr(root.Child(w, "defaultTabStop"), "val")); ok && v > 0 {
		d.settings.defaultTab = v
	}
	if e := root.Child(w, "evenAndOddHeaders"); e != nil {
		d.settings.evenAndOdd = ooxml.Toggle(e)
	}
	if e := root.Child(w, "gutterAtTop"); e != nil {
		d.settings.gutterAtTop = ooxml.Toggle(e)
	}
	if e := root.Child(w, "mirrorMargins"); e != nil {
		d.settings.mirrorMargins = ooxml.Toggle(e)
	}
	if t := root.Child(w, "themeFontLang"); t != nil {
		d.settings.lang = attrOr(t, "val")
		d.settings.langEastAsia = attrOr(t, "eastAsia")
		d.settings.langBidi = attrOr(t, "bidi")
	}
	switch attrOr(root.Child(w, "characterSpacingControl"), "val") {
	case "compressPunctuation", "compressPunctuationAndJapaneseKana":
		d.settings.compressPunct = true
	}
	compat := root.Child(w, "compat")
	if b := compat.Child(w, "adjustLineHeightInTable"); b != nil {
		d.settings.cellGrid = ooxml.Toggle(b)
	}
	if b := compat.Child(w, "balanceSingleByteDoubleByteWidth"); b != nil {
		d.settings.balanceWidth = ooxml.Toggle(b)
	}
	if b, fe := compat.Child(w, "balanceSingleByteDoubleByteWidth"), compat.Child(w, "useFELayout"); b != nil && fe != nil {
		d.settings.balanceSpaces = ooxml.Toggle(b) && ooxml.Toggle(fe)
	}
	if e := compat.Child(w, "useFELayout"); e != nil {
		d.settings.eastAsianLayout = ooxml.Toggle(e)
	}
	if e := compat.Child(w, "doNotUseHTMLParagraphAutoSpacing"); e != nil {
		d.settings.addSpacing = ooxml.Toggle(e)
	}
	for _, c := range compat.Kids() {
		if c.Is(w, "compatSetting") && attrOr(c, "name") == "compatibilityMode" {
			if v, ok := ooxml.Int(attrOr(c, "val")); ok {
				d.settings.compat = v
			}
		}
	}
}

// readNotes reads the footnotes or endnotes part name into its notes by
// ID; the separators (types separator, continuationSeparator) are left
// out.
func (d *document) readNotes(name, kind string) (map[string]*ooxml.Element, error) {
	notes := map[string]*ooxml.Element{}
	if name == "" {
		return notes, nil
	}
	root, err := d.part(name)
	if err != nil {
		if isSoft(err) {
			d.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the %s part does not parse; its notes are left out", kind))
			return notes, nil
		}
		return nil, err
	}
	for _, n := range root.Kids() {
		if !n.Is(w, kind) {
			continue
		}
		if t := attrOr(n, "type"); t != "" && t != "normal" {
			if t == "continuationNotice" && kind == "footnote" && d.footNotice == nil {
				d.footNotice = n
			}
			if t == "separator" && kind == "footnote" {
				d.blankSeparator = blankSeparator(n)
			}
			continue
		}
		notes[attrOr(n, "id")] = n
	}
	return notes, nil
}

// blankSeparator reports a footnote separator note n (17.11.23
// separator) that holds no separator mark and no text: Word prints its
// content as it prints a note's, so such a note draws no rule above the
// notes, where it leaves the room of one.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo68787.docx: a separator note of one
//     empty paragraph, its w:separator run commented out, prints no rule
//     above its page's two notes, which stand where a rule's room leaves
//     them (774.3 points, as litho sets them under its rule).
func blankSeparator(n *ooxml.Element) bool {
	if n.Find(w, "separator") != nil || n.Find(w, "continuationSeparator") != nil {
		return false
	}
	var texts func(e *ooxml.Element, depth int) bool
	texts = func(e *ooxml.Element, depth int) bool {
		if depth > maxNesting {
			return false
		}
		if e.Is(w, "t") && strings.TrimSpace(e.Text) != "" || e.Is(w, "drawing") || e.Is(w, "pict") {
			return true
		}
		for _, k := range e.Kids() {
			if texts(k, depth+1) {
				return true
			}
		}
		return false
	}
	return !texts(n, 0)
}

// warn records a warning, once per effect and message.
func (d *document) warn(code warn.Code, effect warn.Effect, msg string) {
	key := code.String() + "\x00" + effect.String() + "\x00" + msg
	if d.warned[key] {
		return
	}
	d.warned[key] = true
	d.warnings = append(d.warnings, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// newID returns an anchor ID no document name can take.
func (d *document) newID(prefix string) string {
	d.nextID++
	return fmt.Sprintf("\x00%s%d", prefix, d.nextID)
}
