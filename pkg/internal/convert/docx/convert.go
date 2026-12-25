package docx

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// Convert reads the DOCX package src holds and lays it out as a paged
// document, with the fonts of the index fonts. It returns ctx's error when
// ctx ends first, and the errors office.Options documents:
// typeset.ErrInvalidOptions for options out of range or a nil fonts,
// text.ErrNoFonts for an index without faces, office.ErrEncrypted for an
// encrypted package opts.Password does not open (missing, wrong, or a
// scheme offcrypto does not read), office.ErrMalformed for a package that
// is not a WordprocessingML document or a compound file that cannot be read, limits.ErrInputTooLarge past a size cap and
// limits.ErrTooManyPages past the page cap. The output depends on src,
// fonts' index and opts alone.
func Convert(ctx context.Context, src io.Reader, fonts *text.Fonts, opts office.Options) (*typeset.Document, error) {
	// The instances of variable fonts the conversion draws belong to it;
	// the families resolve as Office resolves them.
	fonts = fonts.ForConversion().WithOfficeFamilies()
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if fonts == nil {
		return nil, fmt.Errorf("%w: no font index", typeset.ErrInvalidOptions)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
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
	// A compound file is an encrypted package (MS-OFFCRYPTO, 2.3.4.4)
	// opened with the password.
	pkg, err := ooxml.OpenSource(ctx, in, opts.Password, opts.MaxParsedBytes)
	if err != nil {
		return nil, fmt.Errorf("opening the package: %w", err)
	}
	d, err := load(ctx, pkg, fonts, opts)
	if err != nil {
		return nil, err
	}
	doc, err := d.convert()
	if err != nil {
		return nil, err
	}
	doc.Warnings = append(doc.Warnings, drawings.Take()...)
	return doc, nil
}

// convert builds the layout tree, lays it out and assembles the document.
func (d *document) convert() (*typeset.Document, error) {
	root := d.root
	if !root.Is(w, "document") {
		return nil, fmt.Errorf("%w: the main part is not a w:document", office.ErrMalformed)
	}
	d.background = d.pageBackground(root.Child(w, "background"))
	d.scanStyleRefs()
	if d.opts.UpdateIndexes {
		d.scanTOCs(root.Child(w, "body"))
	}
	secs := d.body(root)
	// A refused charge records its refusal and cancels the context: the
	// refusal names the cause.
	if d.err != nil {
		return nil, d.err
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	tree := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	sectEnd := d.endnotesAtSectionEnd()
	from := 0
	for i, s := range secs {
		var extra []*layout.Node
		to := min(max(s.endnotes, from), len(d.endnoteBodies))
		if i == len(secs)-1 {
			to = len(d.endnoteBodies)
		}
		if to > from && (i == len(secs)-1 || sectEnd && !s.noEndnote) {
			extra = d.endnoteBlocks(d.endnoteBodies[from:to])
			from = to
		}
		tree.Children = append(tree.Children, d.sectionNode(s, extra))
	}
	single := d.opts.SinglePage
	fittedLimit := 0.0
	if single {
		fittedLimit = d.opts.FittedPageLimit()
	}
	if single {
		if err := layout.OnePage(d.ctx, tree); err != nil {
			return nil, err
		}
	}
	if d.sourceLang() == "" {
		// A document whose styles state no language takes the one most
		// of its runs state (layout.StatedLang).
		d.stated = layout.StatedLang(tree)
	}
	// Each section is laid out in its writing mode (17.6.20
	// textDirection), on pages turned a quarter turn when it is vertical,
	// and the content of a turned table cell or text box in the cell's or
	// the box's.
	pageModes := d.sectionModes(tree, secs)
	if d.rightVertical {
		d.uprightRubies(tree)
	}
	// The tree is finished: its paragraphs and runs styled alike share
	// one style.
	layout.ShareStyles(d.ctx, tree, d.shared)
	d.releaseTree()
	d.releaseRoot(secs)
	pg := d.newPages(secs)
	for _, s := range secs {
		if err := s.checkRoom(d.opts); err != nil {
			return nil, err
		}
	}
	first := pg.box(layout.PageInfo{Name: secs[0].name})
	var linesPlaced func([]layout.NumberedLine)
	if d.counted != nil {
		linesPlaced = pg.linesPlaced
	}
	var marginComments func(layout.PageInfo) []typeset.CommentMark
	if d.opts.Comments == models.CommentsMargin {
		marginComments = pg.marginComments
	}
	lay := func() (*layout.Result, error) {
		return layout.Layout(d.ctx, tree, d.fonts, layout.Options{
			Page:           first,
			PageFor:        pg.box,
			Placed:         pg.place,
			CountLines:     d.counted,
			LinesPlaced:    linesPlaced,
			MarginContent:  pg.margins,
			MarginComments: marginComments,
			FitFirstPage:   single,
			FittedLimit:    fittedLimit,
			Lang:           d.lang(),
			Image:          d.loadShade,
			MaxPages:       d.opts.MaxPages,
			CellMarks:      true,
			PageModes:      pageModes,
			Logger:         d.opts.Logger,
		})
	}
	// Each pass that lays the document out again drops the result before
	// it, which gives back what its pages hold.
	res, err := lay()
	if err != nil {
		return nil, err
	}
	if d.err != nil {
		return nil, d.err
	}
	for pass := 0; len(d.pageNotes) > 0 && pass < maxNotePasses && d.renumberNotes(res.Anchors); pass++ {
		// A footnote numbered on each page takes its page's number: the
		// document is laid out again with it.
		res.Release()
		if res, err = lay(); err != nil {
			return nil, err
		}
		if d.err != nil {
			return nil, d.err
		}
	}
	for pass := 0; d.refs != nil && !single && pass < maxRunningHeadPasses && pg.relayout(); pass++ {
		// A running head made a header or footer taller than measured:
		// its page is laid out again on a box that holds it.
		res.Release()
		if res, err = lay(); err != nil {
			return nil, err
		}
		if d.err != nil {
			return nil, d.err
		}
	}
	// A table of contents is numbered from where the headings landed,
	// then laid out again until the numbers settle.
	for pass := 1; d.toc != nil && pass < maxIndexPasses && d.updateTOCPages(pg, res); pass++ {
		res.Release()
		if res, err = lay(); err != nil {
			return nil, err
		}
		if d.err != nil {
			return nil, d.err
		}
	}
	if single && len(res.Pages) > 1 && fittedLimit > office.MaxPageSide {
		// The content passes 14,400 points: it is laid out again on the
		// tallest single page. A shorter document keeps the page it was
		// laid out on.
		pg.tall = true
		res.Release()
		if res, err = lay(); err != nil {
			return nil, err
		}
		if d.err != nil {
			return nil, d.err
		}
	}
	if single && len(res.Pages) == 1 && d.placeOnSinglePage(res) {
		// The drawings positioned from the page's middle or bottom moved
		// to the single page's: the document lays out again on a page that
		// tall, which a drawing in its bottom margin then does not grow.
		// Text a moved drawing pushes past it keeps the first layout.
		pg.height = res.Pages[0].Height
		again, err := lay()
		if err != nil {
			return nil, err
		}
		if d.err != nil {
			return nil, d.err
		}
		if len(again.Pages) == 1 {
			res.Release()
			res = again
		} else {
			again.Release()
		}
	}
	if single {
		if w := office.FirstPageOnly(res, d.opts.FittedPageLimit()); w != nil {
			d.warn(w.Code, w.Effect, w.Message)
		}
	}
	if checkSharedStyles && !d.shared.Intact() {
		return nil, errSharedStyleWritten
	}
	return d.assemble(res)
}

// placeOnSinglePage moves the drawings whose position depends on the
// page's height ([heightAnchor]) to where they sit on the single page of
// res, and reports whether any moved. The page is as tall as the content
// laid out with the drawings on the first section's page, so each still
// fits on it.
func (d *document) placeOnSinglePage(res *layout.Result) bool {
	if len(d.heightAnchors) == 0 || len(res.Pages) == 0 {
		return false
	}
	h := res.Pages[0].Height
	moved := false
	for _, ha := range d.heightAnchors {
		moved = ha.moveTo(d, h) || moved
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
func (d *document) share(st *css.Style) *css.Style {
	if d.tree == nil {
		return d.shared.ShareCopy(st)
	}
	held := d.shared.Len()
	shared := d.shared.ShareCopy(st)
	if d.shared.Len() > held {
		d.holdShared()
	}
	return shared
}

// endnoteBlocks returns the endnote bodies, laid out after the text under a
// short rule, as LibreOffice prints a DOCX document's endnotes.
func (d *document) endnoteBlocks(bodies []*layout.Node) []*layout.Node {
	rule := d.blockStyle()
	rule.Width = css.Dimension{Kind: css.Percent, Value: 0.25}
	rule.Border[css.Top] = css.Border{Width: 0.5, Style: css.Solid, Color: css.Color{A: 1}}
	rule.Margin[css.Top], rule.Margin[css.Bottom] = css.Pts(12), css.Pts(6)
	out := make([]*layout.Node, 0, 1+len(bodies))
	out = append(out, &layout.Node{Kind: layout.Element, Style: rule})
	return append(out, bodies...)
}

// endnotesAtSectionEnd reports a document whose endnotes print at the end
// of each section (17.11.21 pos, sectEnd, in the document's endnote
// properties): a section's endnotes follow its text, those of a section
// that suppresses its own (noEndnote) the next section's, and those of the
// last section the document's end. Any other placement prints every
// endnote at the document's end.
//
// # Corpus evidence
//
//   - litho/docx endnotes: under sectEnd Word prints the first section's
//     three endnotes on its page, after its text under the separator; the
//     endnote of the second section, of noEndnote, with the third
//     section's at the document's end.
func (d *document) endnotesAtSectionEnd() bool {
	v, _ := d.settings.endnotePr.Child(w, "pos").Attr("val")
	return v == "sectEnd"
}

// lang returns the document's language: the default run language of its
// styles, else its theme font language, else the language most of its
// runs state once the document is built (d.stated), else the caller's
// default.
func (d *document) lang() string {
	if l := d.sourceLang(); l != "" {
		return l
	}
	if d.stated != "" {
		return d.stated
	}
	return d.opts.DefaultLang
}

// sourceLang returns the language the document states for itself: the
// default run language of its styles, else its theme font language; ""
// for none.
func (d *document) sourceLang() string {
	if l := d.styles.defRun.lang; l != nil && *l != "" {
		return *l
	}
	return d.settings.lang
}

// assemble returns the document of the layout res: every page with its
// links, the outline, the metadata and the warnings. The caller selects
// pages afterwards. With a sink in the options, each page goes to it
// once its links are resolved, and the document holds no page.
func (d *document) assemble(res *layout.Result) (*typeset.Document, error) {
	heights := office.PageHeights(res.Pages, d.opts.Comments)
	dest := func(dd typeset.Dest) (typeset.Dest, bool) {
		ok := dd.Page >= 1 && dd.Page <= len(res.Pages)
		if ok && heights != nil {
			dd.X, dd.Y = office.MarginPoint(dd.X, dd.Y, heights[dd.Page-1])
		}
		return dd, ok
	}
	var notes *office.MarginNotes
	if heights != nil {
		notes = office.NewMarginNotes(d.ctx, d.fonts, d.marginFace(), marginSize)
		notes.Prepare(res.Pages)
	}
	cp, err := d.pkg.CoreProperties(d.ctx)
	if err != nil {
		return nil, err
	}
	subject := cp.Subject
	if subject == "" {
		subject = cp.Description
	}
	lang := cp.Language
	if lang == "" {
		lang = d.lang()
	}
	padTableRows(res.Structure)
	if err := d.attachControls(res); err != nil {
		return nil, err
	}
	doc := &typeset.Document{
		Metadata:  typeset.Metadata{Title: cp.Title, Author: cp.Creator, Subject: subject, Keywords: cp.Keywords, Lang: lang},
		Structure: res.Structure,
		Warnings:  d.warnings,
	}
	sink := d.opts.Sink
	if sink != nil {
		sink.Expect(len(res.Pages))
		// Without tags, the elements leave memory with the pages.
		tagged, err := sink.Elements(d.ctx, typeset.CountElems(res.Structure))
		if err != nil {
			return nil, err
		}
		if !tagged {
			doc.Structure, res.Structure = nil, nil
		}
	}
	for k, pg := range res.Pages {
		d.symbols.Restore(pg)
		links := pg.Links[:0:0]
		for _, l := range pg.Links {
			if l.Dest != nil {
				dd, ok := dest(*l.Dest)
				if !ok {
					continue
				}
				l.Dest = &dd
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
		if err := sink.Page(d.ctx, pg); err != nil {
			// The stream names the page it refuses.
			return nil, err
		}
		res.Pages[k] = nil
	}
	if !d.opts.OmitOutline {
		anchors := make(map[string]typeset.Dest, len(res.Anchors))
		for id, a := range res.Anchors {
			if a, ok := dest(a); ok {
				anchors[id] = a
			}
		}
		doc.Outline = outline(d.headings, anchors)
	}
	doc.Warnings = append(doc.Warnings, res.Warnings...)
	if notes != nil {
		doc.Warnings = append(doc.Warnings, notes.Warnings()...)
	}
	return doc, nil
}

// marginSize is the size of the text of a comment printed in the margin
// before the page's scale: Word's Comment Text style.
const marginSize = 10

// marginFace returns the face of the text of a comment printed in the
// margin: the document's default Latin face (17.7.5), Calibri when it
// states none or names a theme font.
func (d *document) marginFace() string {
	if f := d.styles.defRun.fonts.ascii; f != "" {
		return f
	}
	return "Calibri"
}
