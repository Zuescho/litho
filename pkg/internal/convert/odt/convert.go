package odt

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// Convert reads the ODT package src holds, or a flat .fodt document, and
// lays it out as a paged document, with the fonts of the index fonts. It
// returns ctx's error when ctx ends first, and the errors office.Options
// documents: office.ErrMalformed for a source that is not an
// OpenDocument text document, office.ErrEncrypted for an encrypted one
// opts.Password does not open (ODF 1.3, Part 2, 3.4),
// limits.ErrInputTooLarge past the package, XML or layout caps,
// limits.ErrTooManyPages past opts.MaxPages. The output depends on src,
// fonts' index and opts alone. See the package documentation for what is
// drawn.
func Convert(ctx context.Context, src io.Reader, fonts *text.Fonts, opts office.Options) (*typeset.Document, error) {
	// The instances of variable fonts the conversion draws belong to it.
	fonts = fonts.ForConversion()
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fonts == nil {
		return nil, fmt.Errorf("%w: no font index", typeset.ErrInvalidOptions)
	}
	if fonts.Len() == 0 {
		return nil, text.ErrNoFonts
	}
	// The readers add the SVG pictures they parse to the collector; laying
	// the pages out draws them, which may add warnings the reader never saw.
	ctx, drawings := svg.WithCollector(ctx)
	in, err := office.ReadSource(ctx, src, opts.Source())
	if err != nil {
		return nil, err
	}
	defer in.Close() //nolint:errcheck // a temp file left behind is the host's to clean; the conversion's result stands
	pkg, err := odf.OpenSource(ctx, in, odf.Options{Password: opts.Password, MaxParsed: opts.MaxParsedBytes})
	if err != nil {
		return nil, fmt.Errorf("opening the package: %w", err)
	}
	if !textMime(pkg.MimeType) {
		return nil, fmt.Errorf("%w: the document is %q, not a text document", office.ErrMalformed, warn.Shown(pkg.MimeType))
	}
	oneText(odf.Section(pkg.Content, "body"))
	body := textBody(odf.Section(pkg.Content, "body"), pkg.MimeType != "")
	if body == nil {
		return nil, fmt.Errorf("%w: the document has no office:text body", office.ErrMalformed)
	}
	b := &builder{
		ctx: ctx, pkg: pkg, styles: odf.NewStyles(pkg), shared: css.NewStyles(), fonts: fonts, symbols: office.NewSymbolCodes(),
		metricsCache: map[string][2]float64{}, warned: map[string]bool{}, pics: map[string]picResult{}, meta: map[*layout.Node]paraMeta{},
		tabsRelative:       configBool(pkg.Settings, "TabsRelativeToIndent", true),
		tabOverMargin:      configBool(pkg.Settings, "TabOverMargin", false),
		formerWrap:         configBool(pkg.Settings, "UseFormerTextWrapping", false),
		shrinkSpaces:       setBool(configSet(pkg.Settings), "JustifyLinesWithShrinking", false),
		compTrailingBlanks: setBool(configSet(pkg.Settings), "MsWordCompTrailingBlanks", false),
		ulTrailSpace:       setBool(configSet(pkg.Settings), "MsWordUlTrailSpace", false),
		noLineGap:          !externalLeading(pkg.Settings),
		cellLineSpacing:    cellLineSpacing(pkg.Settings),
		cellMarginOut:      cellMarginOut(pkg.Settings),
		printerMetrics:     printerMetrics(pkg.Settings),
		spaceMax:           !setBool(configSet(pkg.Settings), "AddParaTableSpacing", true),
		noTopAtStart:       !setBool(configSet(pkg.Settings), "AddParaTableSpacingAtStart", true),
		// A set of options that leaves IgnoreFirstLineIndentInNumbering out
		// ignores the indent; a document without options keeps it.
		ignoreFirstIndent: configSet(pkg.Settings) != nil && setBool(configSet(pkg.Settings), "IgnoreFirstLineIndentInNumbering", true),
		absoluteAlign:     odf.AbsoluteStartEnd(pkg),
	}
	b.holdTree()
	b.styles.SetDefaultGraphicColours(odf.LegacyShapeColours(pkg))
	fonts = b.loadEmbeddedFonts(fonts)
	b.fonts = fonts
	if b.err != nil {
		return nil, b.err
	}
	marks, err := resolveChanges(ctx, body, opts.TrackedChanges, b.rowTracked, b.warn)
	if err != nil {
		return nil, err
	}
	b.changeMarks = marks
	b.date = opts.PrintDate
	b.sourceFileName = opts.SourceFileName
	b.formFields = opts.FormFields
	b.updateIndexes = opts.UpdateIndexes
	b.single = opts.SinglePage
	b.derivedAlt, b.defaultLang = opts.DerivedAltText, opts.DefaultLang
	b.locale = opts.Locale
	b.pages = newPageFlow(b, opts)
	switch opts.Comments {
	case models.CommentsAnnotations:
		b.readComments(body)
	case models.CommentsMargin:
		b.marginComments = true
		b.readComments(body, odf.Section(pkg.Styles, "master-styles"))
	case models.CommentsHidden:
	}
	b.lines = b.readLineNumbers(odf.Section(pkg.Styles, "styles").Child(odf.NSText, "linenumbering-configuration"))
	root, first := b.document(body)
	if b.err != nil {
		return nil, b.err
	}
	if hasChapterField(pkg.Styles) {
		b.collectChapters(root)
	}
	var linesPlaced func([]layout.NumberedLine)
	var counted map[*layout.Node]bool
	if b.lines != nil {
		b.countLines(root)
		linesPlaced, counted = b.pages.linesPlaced, b.lines.counted
	}
	if root.Lang == "" {
		// A document whose default style states no language takes the one
		// most of its text states (layout.StatedLang), else the caller's.
		root.Lang = cmp.Or(layout.StatedLang(root), opts.DefaultLang)
	}
	if b.err != nil {
		return nil, b.err
	}
	if b.single {
		b.pages.warnWidths()
		if err := layout.OnePage(ctx, root); err != nil {
			return nil, err
		}
	}
	// The tree is finished: its paragraphs and spans styled alike share
	// one style.
	layout.ShareStyles(ctx, root, b.shared)
	b.releaseTree()
	b.releaseBody(body)
	fittedLimit := 0.0
	if b.single {
		fittedLimit = opts.FittedPageLimit()
	}
	var marginComments func(layout.PageInfo) []typeset.CommentMark
	if b.marginComments {
		marginComments = b.pages.marginComments
	}
	lay := func() (*layout.Result, error) {
		b.pages.reset()
		return layout.Layout(ctx, root, fonts, layout.Options{
			Page:           first,
			PageFor:        b.pages.pageFor,
			MarginContent:  b.pages.marginContent,
			MarginFront:    b.pages.marginFront,
			MarginComments: marginComments,
			Placed:         b.pages.placed,
			CountLines:     counted,
			LinesPlaced:    linesPlaced,
			FitFirstPage:   b.single,
			FittedLimit:    fittedLimit,
			Lang:           root.Lang,
			Fallback:       text.FallbackLibreOffice,
			Image:          b.loadPicture,
			NoLineGap:      b.noLineGap,
			CellSlackOut:   true, CellLineSpacing: b.cellLineSpacing, CellMarginOut: b.cellMarginOut,
			PrinterMetrics: b.printerMetrics,
			MaxPages:       opts.MaxPages,
			Logger:         opts.Logger,
		})
	}
	if len(b.tocs) > 0 {
		// The indexes hold their entries from the first layout on, their
		// page numbers blank: the entries move the text after them once,
		// and the layout that numbers them moves it no more.
		if b.updateTOCs(nil); b.err != nil {
			return nil, b.err
		}
	}
	// Each pass that lays the document out again drops the result before
	// it, which gives back what its pages hold.
	res, err := lay()
	if err != nil {
		return nil, err
	}
	if b.err != nil {
		return nil, b.err
	}
	if b.single && len(res.Pages) > 1 && fittedLimit > office.MaxPageSide {
		// The content passes 14,400 points: it is laid out again on the
		// tallest single page. A shorter document keeps the page it was
		// laid out on.
		b.pages.tall = true
		res.Release()
		if res, err = lay(); err != nil {
			return nil, err
		}
		if b.err != nil {
			return nil, b.err
		}
	}
	for pass := 0; pass < maxNotePasses && b.renumberNotes(res.Anchors); pass++ {
		// A footnote numbered on each page takes its page's number: the
		// document is laid out again with it.
		res.Release()
		if res, err = lay(); err != nil {
			return nil, err
		}
		if b.err != nil {
			return nil, b.err
		}
	}
	for pass := 0; b.chapters != nil && !b.single && pass < maxRunningHeadPasses && b.pages.relayout(); pass++ {
		// A chapter field made a header or footer taller than measured:
		// its page is laid out again on a box that holds it.
		res.Release()
		if res, err = lay(); err != nil {
			return nil, err
		}
		if b.err != nil {
			return nil, b.err
		}
	}
	// A table of contents is numbered from where the headings landed,
	// then laid out again until the numbers settle.
	for pass := 1; pass < maxIndexPasses && len(b.tocs) > 0 && b.updateTOCs(res); pass++ {
		if b.err != nil {
			return nil, b.err
		}
		res.Release()
		if res, err = lay(); err != nil {
			return nil, err
		}
	}
	if b.err != nil {
		return nil, b.err
	}
	if b.single && len(res.Pages) == 1 && b.placeOnSinglePage(res) {
		// The frames centred in the page or at its bottom moved to the
		// single page's: the document lays out again on a page that tall,
		// which a frame in its bottom margin then does not grow. Text a
		// moved frame pushes past it keeps the first layout.
		b.pages.height = res.Pages[0].Height
		again, err := lay()
		if err != nil {
			return nil, err
		}
		if b.err != nil {
			return nil, b.err
		}
		if len(again.Pages) == 1 {
			res.Release()
			res = again
		} else {
			again.Release()
		}
	}
	if b.single {
		if w := office.FirstPageOnly(res, opts.FittedPageLimit()); w != nil {
			b.warn("single-page", w.Code, w.Effect, w.Message)
		}
	}
	if checkSharedStyles && !b.shared.Intact() {
		return nil, errSharedStyleWritten
	}
	doc, err := b.assemble(res, opts, root.Lang)
	if err != nil {
		return nil, err
	}
	doc.Warnings = append(doc.Warnings, drawings.Take()...)
	return doc, nil
}

// placeOnSinglePage moves the frames whose position depends on the
// page's height ([heightFrame]) to where they sit on the single page of
// res, and reports whether any moved. The page is as tall as the content
// laid out with the frames on their master page's page, so each still
// fits on it.
func (b *builder) placeOnSinglePage(res *layout.Result) bool {
	if len(b.heightFrames) == 0 || len(res.Pages) == 0 {
		return false
	}
	h := res.Pages[0].Height
	moved := false
	for _, hf := range b.heightFrames {
		moved = hf.moveTo(b, h) || moved
	}
	return moved
}

// checkSharedStyles makes a conversion fail with errSharedStyleWritten
// when a style was written after it was shared, which every node holding
// it would see. The package's tests set it.
var checkSharedStyles bool

// errSharedStyleWritten reports a style written after it was shared: a
// converter bug.
var errSharedStyleWritten = errors.New("a node's style was written after it was shared")

// share returns the style of the conversion equal to st, adopting a copy
// of st when there is none: st stays the caller's, the result is read
// and never written. A node holds the result from the moment it is made,
// and a converter that changes a node's style after copies the shared
// value, changes the copy and shares it again.
func (b *builder) share(st *css.Style) *css.Style {
	if b.tree == nil {
		return b.shared.ShareCopy(st)
	}
	held := b.shared.Len()
	shared := b.shared.ShareCopy(st)
	if b.shared.Len() > held {
		b.holdShared(shared)
	}
	return shared
}

// textBody returns the office:text of office:body (ODF 1.3, Part 3,
// 3.3), else, as LibreOffice opens a text document whose body element is
// misnamed, the body's first element child when the media type, named,
// says a text document. nil when the body holds no such element.
func textBody(body *odf.Element, named bool) *odf.Element {
	if t := body.Child(odf.NSOffice, "text"); t != nil {
		return t
	}
	if body == nil || !named {
		return nil
	}
	for _, c := range body.Children {
		if !c.IsText() {
			return c
		}
	}
	return nil
}

// oneText moves the content of every office:text of office:body after
// the first into the first, in order, as LibreOffice reads a body of
// several texts, where ODF 1.3, Part 3, 3.3 allows one. The forms, field
// declarations and tracked changes of a later text join the first's
// element of the same name, so the readers that look them up find them
// all. A body of one text is left as it is.
//
// # Corpus evidence
//
//   - libreoffice/odt odfimport/background-image-link.fodt: LibreOffice
//     prints the paragraph of each of its two texts, one under the other.
func oneText(body *odf.Element) {
	if body == nil {
		return
	}
	var first *odf.Element
	texts := 0
	for _, c := range body.Children {
		if c.Is(odf.NSOffice, "text") {
			texts++
			if first == nil {
				first = c
			}
		}
	}
	if texts < 2 {
		return
	}
	keep := body.Children[:0]
	for _, c := range body.Children {
		if !c.Is(odf.NSOffice, "text") || c == first {
			keep = append(keep, c)
			continue
		}
		for _, k := range c.Children {
			if into := first.Child(k.Name.Space, k.Name.Local); into != nil && joinedInText(k) {
				into.Children = append(into.Children, k.Children...)
				continue
			}
			first.Children = append(first.Children, k)
		}
	}
	clear(body.Children[len(keep):])
	body.Children = keep
}

// joinedInText reports a child of office:text that holds a list the
// document has one of: its forms, its field declarations and its tracked
// changes.
func joinedInText(el *odf.Element) bool {
	if el.Is(odf.NSOffice, "forms") {
		return true
	}
	if el.Name.Space != odf.NSText {
		return false
	}
	switch el.Name.Local {
	case "sequence-decls", "variable-decls", "user-field-decls", "dde-connection-decls", "tracked-changes":
		return true
	}
	return false
}

// textMime reports the media types of a text document (ODF 1.3, Part 3,
// Appendix C): a text document, its template, a master document, and a
// flat document that names none.
func textMime(m string) bool {
	switch m {
	case "", odf.MimeText, odf.MimeTextTemplate, odf.MimeTextMaster, odf.MimeTextWeb:
		return true
	}
	return false
}

// configNS is the namespace of settings.xml's configuration items (ODF
// 1.3, Part 3, 3.10).
const configNS = "urn:oasis:names:tc:opendocument:xmlns:config:1.0"

// configBool returns the boolean configuration item name of settings,
// def when absent.
func configBool(settings *odf.Element, name string, def bool) bool {
	if settings == nil {
		return def
	}
	stack := []*odf.Element{odf.Section(settings, "settings")}
	for steps := 0; len(stack) > 0 && steps < odf.MaxNodes; steps++ {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if cur.Is(configNS, "config-item") && cur.A(configNS, "name") == name {
			return strings.TrimSpace(cur.TextContent()) == "true"
		}
		for _, c := range cur.Children {
			if !c.IsText() {
				stack = append(stack, c)
			}
		}
	}
	return def
}

// dropTopAtStart drops the top margin of the first in-flow block of
// kids, a page group's blocks, which starts a page: Writer leaves the
// space above the block that starts a page out under the settings'
// AddParaTableSpacingAtStart false, on the first page and after a forced
// break alike; an unforced break truncates it under either setting.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/tdf133507_contextualSpacingSection.odt
//     and odfimport/ooo77837-1.odt state AddParaTableSpacingAtStart false
//     and print their first line at the top of the page area, under a
//     paragraph margin of 2 cm and a heading's.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a paragraph of 1 cm
//     above prints 1 cm low on the first page and after a page break, and
//     at the top under AddParaTableSpacingAtStart false; on a page an
//     unforced break starts, at the top under either.
func (b *builder) dropTopAtStart(kids []*layout.Node) {
	for _, k := range kids {
		if !inFlowBlock(k) {
			continue
		}
		e, _ := spacingEdge(k, css.Top)
		if e.Style.Margin[css.Top].Kind == css.Points && e.Style.Margin[css.Top].Value != 0 {
			st := *e.Style
			st.Margin[css.Top] = css.Pts(0)
			e.Style = b.share(&st)
		}
		return
	}
}

// configSettings is the name of the configuration item set of
// settings.xml that holds a document's compatibility options.
const configSettings = "ooo:configuration-settings"

// configSet returns the configuration item set of the compatibility
// options of settings, nil when it has none.
func configSet(settings *odf.Element) *odf.Element {
	if settings == nil {
		return nil
	}
	for _, s := range odf.Section(settings, "settings").All(configNS, "config-item-set") {
		if s.A(configNS, "name") == configSettings {
			return s
		}
	}
	return nil
}

// cellLineSpacing reports whether Writer adds the space of a proportional
// line spacing under a table cell's last paragraph, in place of the room
// it leaves out ([layout.Options.CellLineSpacing]): under the settings
// AddParaSpacingToTableCells and AddParaLineSpacingToTableCells, both
// true in a document that states no compatibility options and false
// when a set of options leaves them out (SwXMLImport::
// SetConfigurationSettings).
//
// # Corpus evidence
//
//   - libreoffice/odt layout/abi11870-2.odt: its settings leave
//     AddParaLineSpacingToTableCells out, and its Legende table's rows
//     of 150 % lines print 27.85 pt apart, as at 100 %.
//   - probe, odt: through gotenberg/gotenberg:9.15.0, those rows print
//     6.85 pt further apart with the item added true or the settings
//     removed, and so does a one-cell table of a 12 pt paragraph at
//     150 %; under AddParaSpacingToTableCells false or left out with
//     AddParaLineSpacingToTableCells true the cell is as tall as at
//     100 %.
func cellLineSpacing(settings *odf.Element) bool {
	set := configSet(settings)
	return setBool(set, "AddParaSpacingToTableCells", set == nil) && setBool(set, "AddParaLineSpacingToTableCells", set == nil)
}

// cellMarginOut reports whether Writer leaves the bottom margin of a table
// cell's last paragraph or table out of the cell
// ([layout.Options.CellMarginOut]): when the document states
// AddParaSpacingToTableCells false or a set of compatibility options that
// leaves it out (SwFlowFrame::CalcAddLowerSpaceAsLastInTableCell,
// SwXMLImport::SetConfigurationSettings).
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, a one-cell table
//     whose paragraph has a 0.5 cm bottom margin ends 0.5 cm higher under
//     a set of options that leaves the item out than under the item true
//     or without settings.
func cellMarginOut(settings *odf.Element) bool {
	set := configSet(settings)
	return set != nil && !setBool(set, "AddParaSpacingToTableCells", false)
}

// externalLeading reports whether Writer adds each face's external
// leading, its line gap, above the ascent of the lines of the document
// whose settings are settings: when the document states no compatibility
// options, or states AddExternalLeading true. A set of options that leaves
// AddExternalLeading out reads it as false, as Writer reads the settings
// of documents written before the option existed.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/ooo32780-1.odt, odfimport/ooo77837-1.odt
//     and layout/tab-over-margin.odt state AddExternalLeading false and
//     print their 12-point Liberation Serif lines 13.3 points apart, the
//     face's ascent and descent, where documents that state it true print
//     them 13.8 points apart.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a document whose
//     options leave AddExternalLeading out or state it false prints
//     Liberation Serif and Liberation Sans lines without the line gap, in
//     a package and in flat XML alike; one that states it true, or has no
//     settings, prints the gap. UnxForceZeroExtLeading changes nothing.
func externalLeading(settings *odf.Element) bool {
	set := configSet(settings)
	if set == nil {
		return true
	}
	return setBool(set, "AddExternalLeading", false)
}

// printerMetrics reports whether Writer lays out the text of the document
// whose settings are settings at the metrics of its printer
// ([layout.Options.PrinterMetrics]): when the document states compatibility
// options without PrinterIndependentLayout high-resolution, that is, leaves
// it out or states it low-resolution or disabled. A document that states
// no options is laid out independently of the printer.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, a 40-letter word that
//     Writer breaks at the width of a line, in Liberation Sans at 10
//     points, starts its second line at 40 advances times 0.996 under
//     options that leave PrinterIndependentLayout out or state it
//     low-resolution or disabled, and at 40 advances under options that
//     state it high-resolution or under no options.
//   - libreoffice/odt: odfimport/fdo53210.odt, odfimport/ooo32780-1.odt and
//     odfimport/ooo77837-1.odt state it disabled; odfimport/fdo60842.odt,
//     odfimport/chained-boxes-in-min-height-cells.fodt,
//     odfexport/UnderlineTrailingSpace.fodt and layout/crashHyphen.fodt
//     leave it out.
func printerMetrics(settings *odf.Element) bool {
	set := configSet(settings)
	if set == nil {
		return false
	}
	for _, c := range set.All(configNS, "config-item") {
		if c.A(configNS, "name") == "PrinterIndependentLayout" {
			return strings.TrimSpace(c.TextContent()) != "high-resolution"
		}
	}
	return true
}

// setBool returns the boolean configuration item name of the item set
// set, def when set is nil or holds no such item.
func setBool(set *odf.Element, name string, def bool) bool {
	if set == nil {
		return def
	}
	for _, c := range set.All(configNS, "config-item") {
		if c.A(configNS, "name") == name {
			return strings.TrimSpace(c.TextContent()) == "true"
		}
	}
	return def
}

// document builds the root of the layout tree from office:text: the body's
// blocks grouped by the master page they lie on, each group a named page
// with its page layout's columns, then the endnotes. It returns the root
// and the first page's box. The drawings before the first block of the
// flow wait for it: a frame is no flow content, and the first paragraph
// or table names the first page's master page, the page the frames are
// placed on.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/tdf122607.odt holds a page-anchored frame
//     before a paragraph of the First Page master.
func (b *builder) document(body *odf.Element) (*layout.Node, layout.PageBox) {
	rootStyle := baseStyle()
	rootStyle.Display = css.Block
	root := &layout.Node{Kind: layout.Element, Style: rootStyle, Role: "Document"}
	root.Lang = b.paraText("Standard").langTag()
	b.chains = scanChains(body)
	b.body = body
	var group *layout.Node
	ctx := blockCtx{}
	open := func(master string, restart int) {
		inst := b.pages.start(master, restart)
		st := baseStyle()
		st.Display = css.Block
		st.Page = inst.name
		if group != nil {
			st.BreakBefore = css.Page
		}
		if mp := inst.master; mp != nil {
			if pl := b.styles.PageLayouts[mp.PageLayout]; pl != nil {
				b.columns(st, pl.Page.Child("style:columns"), b.currentAreaWidth(), true)
			}
		}
		group = &layout.Node{Kind: layout.Element, Style: st}
		root.Children = append(root.Children, group)
	}
	// frames holds the drawings before the first block of the flow.
	var frames []*odf.Element
	flush := func() {
		for _, f := range frames {
			group.Children = append(group.Children, b.block(f, &ctx)...)
		}
		frames = nil
	}
	for _, c := range body.Children {
		if b.err != nil {
			break
		}
		if master, restart, ok := b.masterOf(c); ok {
			open(master, restart)
		} else if group == nil && !c.IsText() && blockLike(c) {
			if c.Name.Space == odf.NSDraw {
				frames = append(frames, c)
				continue
			}
			open("", 0)
		}
		if group == nil {
			// Declarations before the first block.
			continue
		}
		flush()
		group.Children = append(group.Children, b.block(c, &ctx)...)
	}
	if b.err != nil {
		// The passes below walk every block built: a conversion that
		// stops, cancelled or refused, skips them.
		return root, layout.PageBox{}
	}
	if group == nil {
		open("", 0)
	}
	flush()
	for _, g := range root.Children {
		b.spacing(g.Children)
		b.dropLead(g.Children)
		if b.noTopAtStart {
			b.dropTopAtStart(g.Children)
		}
		g.Children = b.wrapLists(g.Children, 0)
	}
	if en := b.endnotes(); en != nil {
		group.Children = append(group.Children, en)
	}
	// The flow takes its first page's writing mode, and the content of a
	// turned frame or table cell the frame's or the cell's.
	layout.SetWritingMode(b.ctx, root, b.pages.mode)
	g := b.pages.geom(b.pages.instances[0].master, false, true)
	b.pageOrigin = [2]float64{g.box.Margin[css.Left], g.box.Margin[css.Top]}
	return root, g.box
}

// blockLike reports a body child that lays out: a paragraph, list, table,
// section, index or frame.
func blockLike(c *odf.Element) bool {
	switch c.Name.Space {
	case odf.NSText:
		switch c.Name.Local {
		case "p", "h", "list", "numbered-paragraph", "section", "table-of-content",
			"alphabetical-index", "illustration-index", "table-index", "object-index",
			"user-index", "bibliography":
			return true
		}
	case odf.NSTable:
		return c.Name.Local == "table"
	case odf.NSDraw:
		return true
	}
	return false
}

// maxMasterSearch bounds the elements searched for the first paragraph
// of a body child: 64. Anti-DoS guard, not spec-mandated: a list's or
// section's first paragraph sits a few levels down.
const maxMasterSearch = 64

// masterOf returns the master page a body child starts, with its page
// number restart: the style:master-page-name of its first paragraph's or
// its table's style (ODF 1.3, Part 3, 20.307), and the
// style:page-number of its paragraph or table properties (20.321).
func (b *builder) masterOf(c *odf.Element) (string, int, bool) {
	stack := []*odf.Element{c}
	for steps := 0; len(stack) > 0 && steps < maxMasterSearch; steps++ {
		cur := stack[0]
		stack = stack[1:]
		var st *odf.Style
		var kind string
		switch {
		case cur.Is(odf.NSText, "p"), cur.Is(odf.NSText, "h"):
			st = b.styles.Style(b.scope, odf.FamilyParagraph, b.paraStyleName(cur))
			kind = odf.ParagraphProps
		case cur.Is(odf.NSTable, "table"):
			st = b.styles.Style(b.scope, odf.FamilyTable, cur.A(odf.NSTable, "style-name"))
			kind = odf.TableProps
		case cur.Is(odf.NSText, "list"), cur.Is(odf.NSText, "list-item"), cur.Is(odf.NSText, "section"),
			cur.Is(odf.NSText, "list-header"), cur.Is(odf.NSText, "numbered-paragraph"):
			for _, k := range cur.Children {
				if !k.IsText() {
					stack = append(stack, k)
				}
			}
			continue
		default:
			continue
		}
		if st == nil || !st.HasMasterPage || st.MasterPage == "" {
			return "", 0, false
		}
		restart := 0
		if n, err := intconv.Atoi(st.Props(kind).Get("style:page-number")); err == nil && n > 0 {
			restart = min(n, intconv.MaxCountStart)
		}
		return st.MasterPage, restart, true
	}
	return "", 0, false
}

// assemble returns the document of the layout res: every page with its
// links, the outline of the headings, the metadata and the warnings. The
// caller selects pages afterwards. With a sink in the options, each page
// goes to it once its links are resolved, and the document holds no page.
func (b *builder) assemble(res *layout.Result, opts office.Options, lang string) (*typeset.Document, error) {
	heights := office.PageHeights(res.Pages, opts.Comments)
	dest := func(d typeset.Dest) (typeset.Dest, bool) {
		ok := d.Page >= 1 && d.Page <= len(res.Pages)
		if ok && heights != nil {
			d.X, d.Y = office.MarginPoint(d.X, d.Y, heights[d.Page-1])
		}
		return d, ok
	}
	var notes *office.MarginNotes
	if heights != nil {
		notes = office.NewMarginNotes(b.ctx, b.fonts, marginFace, marginSize)
		notes.Prepare(res.Pages)
	}
	doc := &typeset.Document{Metadata: b.metadata(lang), Structure: res.Structure}
	if err := b.attachControls(res); err != nil {
		return nil, err
	}
	sink := opts.Sink
	if sink != nil {
		sink.Expect(len(res.Pages))
		// Without tags, the elements leave memory with the pages.
		tagged, err := sink.Elements(b.ctx, typeset.CountElems(res.Structure))
		if err != nil {
			return nil, err
		}
		if !tagged {
			doc.Structure, res.Structure = nil, nil
		}
	}
	for k, pg := range res.Pages {
		b.symbols.Restore(pg)
		links := pg.Links[:0:0]
		for _, l := range pg.Links {
			if l.Dest != nil {
				d, ok := dest(*l.Dest)
				if !ok {
					continue
				}
				l.Dest = &d
			}
			links = append(links, l)
		}
		pg.Links = links
		if notes != nil {
			if err := notes.Page(k, pg); err != nil {
				return nil, err
			}
		}
		if sink == nil {
			doc.Pages = append(doc.Pages, pg)
			continue
		}
		// The page leaves the layout's result once handed over: the sink
		// writes it and keeps none of its fragments.
		if err := sink.Page(b.ctx, pg); err != nil {
			// The stream names the page it refuses.
			return nil, err
		}
		res.Pages[k] = nil
	}
	if !opts.OmitOutline {
		doc.Outline = outline(b.headings, res.Anchors, dest)
	}
	doc.Warnings = append(doc.Warnings, b.warnings...)
	doc.Warnings = append(doc.Warnings, res.Warnings...)
	if notes != nil {
		doc.Warnings = append(doc.Warnings, notes.Warnings()...)
	}
	return doc, nil
}

// The face and size the text of a comment printed in the margin is set
// in before the page's scale: the face of Writer's default paragraph
// style, in which the probe's comments print (see office.MarginNotes).
const (
	marginFace = "Liberation Serif"
	marginSize = 12
)

// metadata reads meta.xml's office:meta (ODF 1.3, Part 3, 4): the title,
// the creator, the subject, else the description, the keywords, the
// generator and the language; never a date.
func (b *builder) metadata(lang string) typeset.Metadata {
	m := typeset.Metadata{Lang: lang}
	meta := odf.Section(b.pkg.Meta, "meta")
	if meta == nil {
		return m
	}
	get := func(space, local string) string {
		return strings.Join(strings.Fields(meta.Child(space, local).TextContent()), " ")
	}
	m.Title = get(odf.NSDC, "title")
	m.Author = get(odf.NSDC, "creator")
	if m.Author == "" {
		m.Author = get(odf.NSMeta, "initial-creator")
	}
	m.Subject = get(odf.NSDC, "subject")
	if m.Subject == "" {
		m.Subject = get(odf.NSDC, "description")
	}
	var kw []string
	for _, k := range meta.All(odf.NSMeta, "keyword") {
		if s := strings.TrimSpace(k.TextContent()); s != "" {
			kw = append(kw, s)
		}
	}
	m.Keywords = strings.Join(kw, ", ")
	m.Creator = get(odf.NSMeta, "generator")
	if l := get(odf.NSDC, "language"); l != "" {
		m.Lang = l
	}
	return m
}
