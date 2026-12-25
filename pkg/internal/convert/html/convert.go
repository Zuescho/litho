package html

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/formula"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// layoutFunc is the layout engine [Convert] calls.
type layoutFunc func(ctx context.Context, root *layout.Node, fonts *text.Fonts, opts layout.Options) (*layout.Result, error)

// Convert lays the HTML document src out as a Document.
//
// It reads src to its end, at most o.MaxInputBytes bytes, and returns an
// error wrapping [limits.ErrInputTooLarge] past them; src is never closed. It
// returns an error wrapping [typeset.ErrInvalidOptions] for opts out of range or a
// nil fonts, [text.ErrNoFonts] when fonts indexed no face,
// [ErrTooManyElements] for a document of more than [MaxElements] elements,
// [ErrTooDeep] for one nested deeper than the parser follows,
// [css.ErrTooComplex] for a cascade past its work cap,
// [layout.ErrTooManyBoxes] for a layout past its box cap,
// [limits.ErrTooManyPages] when the layout needs more than o.MaxPages pages, and
// ctx's error when ctx ends first.
//
// The document always has at least one page. Its output depends on the
// bytes of src, opts, the files of opts.Resources it reads and the faces
// fonts indexed alone. See the package documentation for what is drawn.
func Convert(ctx context.Context, src io.Reader, fonts *text.Fonts, opts Options) (*typeset.Document, error) {
	return convert(ctx, src, fonts.ForConversion(), opts, layout.Layout)
}

// convert is [Convert] with the layout engine as a parameter, for tests.
func convert(ctx context.Context, src io.Reader, fonts *text.Fonts, opts Options, lay layoutFunc) (*typeset.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o, err := opts.withDefaults()
	if err != nil {
		return nil, err
	}
	ctx, o, done := requireResources(ctx, o)
	defer done()
	o.frames = newFrameSet(fonts, lay)
	o.account = newResourceAccount(o.ResourcesRead)
	out, err := convertChecked(ctx, src, fonts, o, lay)
	if failure := resourceFailure(ctx); failure != nil {
		// The context ended at a required resource: its error, not the
		// context's, is the conversion's.
		return nil, failure
	}
	return out, err
}

// convertChecked is [convert] once the options are checked.
func convertChecked(ctx context.Context, src io.Reader, fonts *text.Fonts, o Options, lay layoutFunc) (*typeset.Document, error) {
	if fonts == nil {
		return nil, fmt.Errorf("%w: no font index", typeset.ErrInvalidOptions)
	}
	if fonts.Len() == 0 {
		return nil, text.ErrNoFonts
	}
	data, err := readCapped(src, o.MaxInputBytes)
	if err != nil {
		return nil, err
	}
	doc, mode, shadows, err := parseDocument(data)
	if err != nil {
		return nil, err
	}
	o.mode, o.shadows = mode, shadows
	// Every layout pass prepares the tree again, so it lives until the
	// document is assembled: its charge is given back as Convert returns.
	charged, err := chargeTree(ctx, doc, shadows, len(data))
	if err != nil {
		return nil, err
	}
	defer limits.BudgetFrom(ctx).Release(charged)
	p, res, err := prepareAndLayOut(ctx, doc, o, fonts, newPrintSetup(o), lay, nil)
	if err != nil {
		return nil, err
	}
	if s, again := p.refit(res); again {
		// The document is wider than its page area: lay it out again, its
		// styles too, since the viewport the media queries and the
		// viewport units measure changed (blink::LocalFrameView::
		// ForceLayoutForPagination).
		// An anchored box keeps the position option it took (CSS Anchor
		// Positioning 1, 5.4.1.1), as Chromium's second layout does.
		choices := res.PositionChoices
		keep := func(p *prepared) { p.layout.PositionChoices = choices }
		if p, res, err = prepareAndLayOut(ctx, doc, o, fonts, s, lay, keep); err != nil {
			return nil, err
		}
	}
	if res, err = layOutTargets(ctx, lay, p, res); err != nil {
		return nil, err
	}
	for n := 0; n < maxRoomLayouts && p.roomed(len(res.Pages)); n++ {
		if p, err = p.makeRoom(ctx, doc, len(res.Pages)); err != nil {
			return nil, err
		}
		if res, err = layOut(ctx, lay, p); err != nil {
			return nil, err
		}
		if res, err = layOutTargets(ctx, lay, p, res); err != nil {
			return nil, err
		}
	}
	out, err := p.assemble(res)
	if err != nil {
		return nil, err
	}
	out.Warnings = append(out.Warnings, o.frames.take()...)
	if p.singleCut(res) {
		// The content reached the tallest single page: what flowed past it
		// is left out with the first page, as a text document's is.
		out.Warnings = append(out.Warnings, office.SinglePageCut(p.o.fittedLimit()))
	}
	// A required resource that failed late in the layout ended ctx: the
	// pages are not charged, so nothing is held for a document never
	// returned.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := chargePages(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// makeRoom readies the next layout of [RoomContent] after one whose page
// count is pages (see [prepared.growRoom]), or returns an error when the
// bands leave the document no room. A grown margin may add pages, and move
// the last one: a band shown by the page count, on the last page or on every
// page but it, may then show on a page whose margin did not grow, and that
// page's margin grows too, in one more layout. A single page grows
// by what its margins grow, so the page area keeps the height the content
// measured: the document is prepared again on the taller paper, the bands
// keeping the room they measured.
func (p *prepared) makeRoom(ctx context.Context, doc *dom.Node, pages int) (*prepared, error) {
	if err := p.checkRoom(pages); err != nil {
		return nil, err
	}
	if !p.o.SinglePage || len(p.infos) == 0 {
		p.growRoom(pages)
		return p, nil
	}
	info := p.infos[0]
	before, after := p.pages.box(info), p.grown(info, pages)
	o := p.o
	grow := after.Margin[css.Top] - before.Margin[css.Top] + after.Margin[css.Bottom] - before.Margin[css.Bottom]
	o.PageHeight = min(o.PageHeight+grow, o.fittedLimit())
	q, err := prepareDoc(ctx, doc, o, p.fonts, p.setup)
	if err != nil {
		return nil, err
	}
	for i, s := range q.bands {
		s.need = p.bands[i].need
	}
	q.growRoom(pages)
	return q, nil
}

// layOut lays the prepared document p out with lay, with its fonts.
func layOut(ctx context.Context, lay layoutFunc, p *prepared) (*layout.Result, error) {
	res, err := lay(ctx, p.root, p.fonts, p.layout)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// readCapped reads src to its end, failing with [limits.ErrInputTooLarge] past max
// bytes.
func readCapped(src io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(src, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading the source: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: the source is longer than %d bytes", limits.ErrInputTooLarge, maxBytes)
	}
	return data, nil
}

// Decode returns the bytes of an HTML document as UTF-8, without a byte
// order mark: it reads data in the encoding of a byte order mark, else
// the one a <meta charset> or <meta http-equiv=Content-Type> in the first
// 1024 bytes names (HTML Standard, 13.2.3.2, the prescan), else UTF-8. The
// HTML Standard falls back on a locale-dependent legacy encoding;
// litho picks UTF-8, what every document written this century uses, so
// the output does not depend on where it runs. An invalid sequence reads
// as U+FFFD.
func Decode(data []byte) string {
	enc, name, certain := charset.DetermineEncoding(data, "")
	if !certain && name == "windows-1252" && !declaresCharset(data) {
		// DetermineEncoding's own fallback, not a declaration.
		enc = encoding.Nop
	}
	if enc != encoding.Nop && enc != nil {
		// The decoders replace what they cannot map and never fail on
		// bytes; a BOM is consumed by the decoder of its encoding.
		if out, err := enc.NewDecoder().Bytes(data); err == nil {
			data = out
		}
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if utf8.Valid(data) {
		return string(data)
	}
	return strings.ToValidUTF8(string(data), "�")
}

// declaresCharset reports whether the prescan window names a charset, the
// only way the prescan returns an encoding.
func declaresCharset(data []byte) bool {
	return bytes.Contains(bytes.ToLower(data[:min(len(data), 1024)]), []byte("charset"))
}

// prepared is a parsed and styled document ready for layout.
type prepared struct {
	root     *layout.Node
	layout   layout.Options
	meta     typeset.Metadata
	warnings []typeset.Warning
	headings []heading
	// o is the conversion's options, defaults set, setup how the page
	// boxes became the layout's and first the first page's box as the
	// @page rules give it, in points of the page.
	o     Options
	setup printSetup
	first layout.PageBox
	// svg collects the warnings of the SVG pictures, which the layout
	// decodes too.
	svg *svgState
	// res is the account of the resources the document and its frames
	// read, whose warnings join the document's once it is laid out.
	res *resourceAccount
	// pages resolves the page boxes and styles the layout asks for, fonts
	// and b lay out and fill the page-margin boxes, the headers and the
	// footers.
	pages *pageSetup
	// infos are the pages the layout laid out, in order, once it called
	// layout.Options.MarginContent for them.
	infos []layout.PageInfo
	// turns are the page-orientation of each page the layout laid out,
	// in order, nil when no @page rule turns a page.
	turns []css.PageTurn
	// bands are the bands of the options, in order, bandBoxes the styles
	// of the page-margin boxes they take, top then bottom, and room what
	// the margins RoomContent grows depend on.
	bands     []*bandState
	bandBoxes [2]*css.Style
	room      roomState
	// fonts is the conversion's font index: the one Convert received with
	// the document's @font-face faces ahead of it.
	fonts *text.Fonts
	b     *builder
}

// heading is an element of the content tree the outline lists (CSS
// Generated Content 3, 8): its node, its bookmark-level, its
// bookmark-label's text when labelled, and its bookmark-state.
type heading struct {
	node     *layout.Node
	level    int
	label    string
	labelled bool
	closed   bool
}

// parseDocument parses the HTML source data, running the insertion steps
// of the elements it inserts that change the tree, and returns the mode
// its DOCTYPE sets the document in (see [documentMode]) and the shadow
// trees its declarative shadow roots attach (see [attachShadows]).
func parseDocument(data []byte) (*dom.Node, css.DocumentMode, *css.Shadows, error) {
	src := Decode(data)
	doc, err := dom.Parse(strings.NewReader(src))
	if err != nil {
		// A strings.Reader never fails, so the parser fails only on its
		// own nesting cap.
		return nil, css.NoQuirks, nil, fmt.Errorf("%w: %w", ErrTooDeep, err)
	}
	shadows := attachShadows(doc)
	closeExclusiveDetails(doc)
	return doc, documentMode(src), shadows, nil
}

// prepareDoc cascades the stylesheets of the parsed document doc and
// builds its content tree and its bands, its pages laid out as setup
// says. fonts resolves the ex and ch units; nil takes their half-em
// fallback. It leaves doc as it is, so a second layout prepares it again.
func prepareDoc(ctx context.Context, doc *dom.Node, o Options, fonts *text.Fonts, setup printSetup) (*prepared, error) {
	if o.frames == nil {
		// A document prepared outside Convert lays its frames out alone,
		// with the fonts it was given.
		o.frames = newFrameSet(fonts, layout.Layout)
	}
	docURL := documentBase(o.BaseURL)
	if o.frame != nil {
		docURL = o.frame.base
	}
	scan, err := scanDocument(ctx, doc, o.shadows, docURL, o.elementCap())
	if err != nil {
		return nil, err
	}
	if scan.lang == "" {
		scan.lang, scan.meta.Lang = o.DefaultLang, o.DefaultLang
	}
	var res *resources
	if o.frame != nil {
		res = o.frame.res.forFrame()
		if !scan.based {
			scan.linkBase = o.frame.links
		}
	} else {
		res = newResources(o.Resources)
		if o.account != nil {
			res.resourceAccount = o.account
		} else {
			res.resourceAccount = newResourceAccount(o.ResourcesRead)
		}
	}
	res.svg.fonts = fonts
	res.svg.foreignImage = func(ctx context.Context, doc *dom.Node, u string) *foreignSet {
		io := svgImageOptions(o, res, u)
		p, err := prepareDoc(ctx, doc, io, res.svg.fonts, newPrintSetup(io))
		if err != nil {
			if ctx.Err() == nil {
				res.svg.foreign.add(typeset.Warning{Code: warningCode(err), Effect: warn.Omitted, Message: fmt.Sprintf("the foreign objects of the SVG image %s were left out: %v", shownURL(u), err)})
			}
			return nil
		}
		return p.b.foreign
	}
	res.client = o.HTTPClient
	res.stop = o.stop
	if o.frame == nil {
		res.pdf14 = o.Version == typeset.Version14
	}
	c := &collector{res: res, base: scan.resourceBase, logger: o.Logger, quirks: o.mode == css.Quirks}
	docSheets := func() []css.Sheet {
		sheets := c.stylesheets(ctx, o.UserStylesheets, scan.sheets, scan.shadowSheets)
		if scan.math {
			// MathML Core, 2.2.2: a document holding MathML holds the rules
			// of its user agent stylesheet, after HTML's.
			sheets = slices.Insert(sheets, 1, css.Sheet{Sheet: css.MathMLUserAgent(), Origin: css.UserAgent})
		}
		if o.OmitBackgrounds {
			sheets = append(sheets, exactColorsSheet(ctx))
		}
		return sheets
	}
	sheets := docSheets()
	// The bands are documents of their own, in no-quirks mode: they take
	// the source's sheets parsed in that mode, without the quirks mode
	// user agent sheet; the warnings of the second parse are the first's.
	bandSheets := sheets
	if o.mode == css.Quirks {
		if len(o.Bands) > 0 {
			before := len(c.warnings)
			c.quirks = false
			bandSheets = docSheets()
			c.quirks = true
			c.warnings = c.warnings[:before]
		}
		sheets = slices.Insert(slices.Clone(sheets), 1, css.Sheet{Sheet: css.QuirksUserAgent(), Origin: css.UserAgent})
	}

	media := css.Media{Type: o.Media, Features: o.MediaFeatures}
	media.Width, media.Height = paperArea(o)
	resolver := css.NewResolver(media, sheets)
	// The direction that decides whether the first page is a left or a
	// right one is not known before the cascade: the viewport takes a
	// left-to-right document's.
	first, _, err := pageBox(ctx, resolver, o, pageSel(0, false))
	if err != nil {
		return nil, err
	}
	// The fit of the first page sizes the viewport; its warning comes from
	// the fit of every page box below, against the conversion's own factor.
	unfit := setup
	setup, _ = setup.fitFactor(first)
	// The media features measure the paper's page area ([paperArea]) and
	// the viewport units the page area of the first page, the size and
	// margins @page sets (CSS Page 3, 3.1 and 5.1), both as the layout
	// sees them: scaled by the setup's factor, as Chromium's initial
	// containing block is
	// (blink::CalculateInitialContainingBlockSizeForPagination); a single
	// page sees what its paged print sees (see [singleViewport]).
	// Evaluate the media rules again when that changes anything.
	w, h := media.Width*setup.factor, media.Height*setup.factor
	vw, vh := areaOf(setup.pagedBox(first))
	if w != media.Width || h != media.Height || vw != w || vh != h {
		media.Width, media.Height = w, h
		media.ViewportWidth, media.ViewportHeight = vw, vh
		resolver = css.NewResolver(media, sheets)
	}

	faceSet, fontWarns := loadFontFaces(ctx, resolver.FontFaces(), res, fonts, o.Logger)
	if fonts != nil {
		fonts = fonts.WithFaces(faceSet)
		if scan.math {
			res.formulas = formula.NewSetter(fonts, o.Logger)
			res.formulas.BrowserRules = true
		}
	}
	computeOpts := css.ComputeOptions{Hints: frameHints(rootHints(scan), scan, o.frame), Lang: scan.lang, BaseURL: scan.resourceBase, FontUnits: fontUnits(ctx, fonts, scan.math), ContainerSize: setup.containers.size, PositionOption: setup.options.option, Mode: o.mode, Shadows: o.shadows}
	if o.AnimationsAtEnd {
		computeOpts.AnimationTime = css.AnimationsAtEnd
	}
	computed, err := resolver.Compute(ctx, doc, computeOpts)
	if err != nil {
		return nil, fmt.Errorf("computing styles: %w", err)
	}
	// namedFirst is the box of a first page the root's start page value
	// names, nil for none.
	var namedFirst *layout.PageBox
	firstName := ""
	if name := startPage(computed, scan.root); name != "" && resolver.HasNamedPages() {
		firstName = name
		// The first page takes the root's start page value (CSS Page 3,
		// 4.1), and the viewport units its page area: compute again when
		// that page's area is not the one assumed.
		named, _, err := pageBox(ctx, resolver, o, css.PageSelector{Name: name, First: true, Right: true, Index: 1})
		if err != nil {
			return nil, err
		}
		namedFirst = &named
		vw, vh := media.ViewportWidth, media.ViewportHeight
		if vw == 0 && vh == 0 {
			vw, vh = media.Width, media.Height
		}
		if nw, nh := areaOf(setup.pagedBox(named)); nw != vw || nh != vh {
			media.ViewportWidth, media.ViewportHeight = nw, nh
			resolver = css.NewResolver(media, sheets)
			if computed, err = resolver.Compute(ctx, doc, computeOpts); err != nil {
				return nil, fmt.Errorf("computing styles: %w", err)
			}
		}
	}
	rootStyle := computed.Style(scan.root)
	rtl := rootStyle != nil && rootStyle.Direction == css.RTL
	page, pageAt, pageWarns, err := pageBoxes(ctx, resolver, o, rtl)
	if err != nil {
		return nil, err
	}
	boxes := []layout.PageBox{page}
	if pageAt != nil {
		boxes = append(boxes, pageAt(1), pageAt(2))
	}
	setup, fitWarns := unfit.fitFactor(append(boxes, first)...)
	pageWarns = append(pageWarns, fitWarns...)
	sourceFirst := page
	if namedFirst != nil {
		// A document wider than its first page shrinks to fit that page's
		// area, the one its initial containing block takes (CSS Page 3,
		// 4.1 and 5.1), as Chromium shrinks it
		// (blink::CalculateOverflowShrinkForPrinting).
		sourceFirst = *namedFirst
	}
	page = setup.layoutBox(page)
	if at := pageAt; at != nil {
		pageAt = func(i int) layout.PageBox { return setup.layoutBox(at(i)) }
	}

	// The bands are built first: the source's builder records what their
	// cross-references read at their targets.
	env := bandEnv{o: o, scan: scan, sheets: bandSheets, media: media, res: res, c: c, opts: computeOpts, factor: setup.factor}
	bands, bandBoxes, bandWarns, err := buildBands(ctx, env, rootStyle)
	if err != nil {
		return nil, err
	}
	b := &builder{
		computed: computed, res: res, scan: scan, media: media,
		warned: map[string]bool{}, omitBackgrounds: o.OmitBackgrounds,
		counterStyles: resolver.CounterStyles(), derivedAlt: o.DerivedAltText,
		frames: o.frames, frameOpts: o, frameSelf: scan.docURL,
	}
	if o.frame != nil {
		b.frameChain, b.frameDepth, b.frameSelf = o.frame.chain, o.frame.depth, o.frame.url
	}
	// The page-margin boxes read these counters of the document as they
	// stand at the start of each page (CSS Page 3, 6.1).
	b.gcpm.track = resolver.MarginCounters()
	b.targets.use = bandTargetUse(resolver.TargetUse(), bands)
	lopts := layout.Options{
		Page:             page,
		PageAt:           pageAt,
		FitFirstPage:     setup.fitted > 0,
		FittedLimit:      setup.fitted,
		PixelFontMetrics: !o.FractionalFontMetrics,
		BrowserRules:     true,
		Mode:             o.mode,
		FeatureValues:    resolver.FontFeatureValues,
		PaletteValues:    resolver.FontPaletteValues,
		Lang:             scan.lang,
		Fallback:         text.FallbackChromium,
		Image:            res.picture,
		ClipSource:       b.clipSource,
		FilterSource:     b.filterSource,
		MaskSource:       b.maskSource,
		MaxPages:         o.MaxPages,
		Logger:           o.Logger,
		// The cascade charged the styles it computed for as long as
		// the document tree lives, which outlives the layout.
		ChargedStyle:      computed.Charged,
		MeasureContainers: computed.QueriesContainers(),
		Principal:         principalStyle(computed, scan.root),
	}
	b.foreignOpts, b.foreignFonts = lopts, fonts
	root, err := b.buildRoot(ctx, scan.root)
	if err != nil {
		return nil, err
	}
	if len(b.targets.refs) > 0 {
		b.resolveTargets()
	}
	resolveBandTargets(b, bands)
	// The cascade shares the styles of elements styled alike; the styles
	// the builder derives from them, generated content's among them, are
	// shared here.
	layout.ShareStyles(ctx, root, nil)
	if setup.fitted > 0 {
		if err := unbroken(ctx, root, firstName); err != nil {
			return nil, err
		}
	}

	p := &prepared{
		root:      root,
		layout:    lopts,
		meta:      scan.meta,
		headings:  b.headings,
		o:         o,
		setup:     setup,
		first:     sourceFirst,
		svg:       &res.svg,
		res:       res.resourceAccount,
		pages:     newPageSetup(ctx, resolver, o, rtl, rootStyle),
		fonts:     fonts,
		b:         b,
		bands:     bands,
		bandBoxes: bandBoxes,
	}
	if b.lines != nil {
		p.layout.FirstLine = b.lines
	}
	if rootStyle != nil && rootStyle.DarkScheme {
		// A root of a dark used colour scheme paints the canvas surface in
		// the scheme's Canvas colour (CSS Color Adjustment 1, 2.2), the
		// whole sheet, whether backgrounds print or not, as Chromium
		// prints it.
		p.layout.PageColor = css.CanvasColor(true)
	}
	if setup.fitted > 0 {
		p.layout.ViewportHeight = singleViewport(media)
		if o.PreferCSSPageSize && o.frame == nil {
			if p.layout.FittedFillsViewport, err = statesPageSize(ctx, resolver, firstName); err != nil {
				return nil, err
			}
		}
	}
	if o.frame == nil {
		// A frame's document has no pages: its @page rules apply to none.
		p.setupPages(ctx, resolver)
	}
	for _, w := range computed.Warnings() {
		p.warnings = append(p.warnings, typeset.Warning{Code: w.Code, Effect: w.Effect, Message: displayURL(w.Message)})
	}
	p.warnings = append(p.warnings, c.warnings...)
	p.warnings = append(p.warnings, fontWarns...)
	p.warnings = append(p.warnings, pageWarns...)
	p.warnings = append(p.warnings, b.warnings...)
	p.warnings = append(p.warnings, newWarnings(p.warnings, bandWarns)...)
	p.warnings = append(p.warnings, scriptWarning(scan.scripts)...)
	return p, nil
}

// assemble returns the document of the layout res: every page, or the
// first alone for a single page, each placed on its sheet (see
// [prepared.placement]), the links, the outline and the structure tree.
// The caller selects pages afterwards: a page keeps the number it was
// laid out with in what it shows.
func (p *prepared) assemble(res *layout.Result) (*typeset.Document, error) {
	keep := make([]int, 0, len(res.Pages))
	for k := range res.Pages {
		if k > 0 && p.o.SinglePage {
			break
		}
		keep = append(keep, k)
	}
	// at maps a page of the layout to its 1-based number in the output,
	// 0 for a page left out; places holds each kept page's placement.
	at := make([]int, len(res.Pages))
	places := make([]placement, len(res.Pages))
	for i, k := range keep {
		at[k] = i + 1
		places[k] = p.placement(res.Pages[k])
	}
	dest := func(d typeset.Dest) (typeset.Dest, bool) {
		if d.Page < 1 || d.Page > len(at) || at[d.Page-1] == 0 {
			return d, false
		}
		k := d.Page - 1
		d.Page = at[k]
		d.X, d.Y = places[k].point(d.X, d.Y)
		d.X, d.Y = turnPoint(p.turnOf(k), places[k].w, places[k].h, d.X, d.Y)
		return d, true
	}
	doc := &typeset.Document{
		Metadata:  p.meta,
		Structure: res.Structure,
		Warnings:  p.warnings,
	}
	culled := false
	for _, k := range keep {
		pg := turned(places[k].page(res.Pages[k]), p.turnOf(k))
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
		culled = cullPage(pg) || culled
		doc.Pages = append(doc.Pages, pg)
	}
	if !p.o.OmitOutline {
		anchors := make(map[string]typeset.Dest, len(res.Anchors))
		for id, d := range res.Anchors {
			if d, ok := dest(d); ok {
				anchors[id] = d
			}
		}
		doc.Outline = outline(p.headings, anchors)
	}
	if len(keep) < len(res.Pages) || culled {
		typeset.PruneStructure(doc)
	}
	if p.svg != nil {
		// The drawings are laid out: what drawing them at their laid-out
		// size added joins what parsing found.
		doc.Warnings = append(doc.Warnings, p.svg.images.Take()...)
		doc.Warnings = append(doc.Warnings, p.svg.inline.Take()...)
	}
	if p.res != nil {
		doc.Warnings = append(doc.Warnings, p.res.reduced.take()...)
	}
	if p.svg != nil {
		for _, w := range p.svg.foreign.take() {
			w.Message = displayURL(w.Message)
			doc.Warnings = append(doc.Warnings, w)
		}
	}
	if err := p.pages.err; err != nil {
		return nil, err
	}
	doc.Warnings = append(doc.Warnings, p.pages.warnings...)
	for _, w := range res.Warnings {
		w.Message = displayURL(w.Message)
		if w.Page > 0 && w.Page <= len(at) {
			w.Page = at[w.Page-1]
		}
		doc.Warnings = append(doc.Warnings, w)
	}
	return doc, nil
}

// scan is what one pass over the document finds before styling.
type scan struct {
	root *dom.Node
	// lang is the root element's language, "" for unknown.
	lang string
	meta typeset.Metadata
	// sheets lists the <style> and <link> elements in document order.
	sheets []*dom.Node
	// shadowSheets lists those of each shadow tree that has some, in the
	// order of [css.Shadows.Roots].
	shadowSheets []treeSheets
	// ids holds every id attribute and a[name] of the document.
	ids map[string]bool
	// defs holds the first SVG clipPath, mask, filter or shape element of
	// each id, the elements a clip-path, a mask, a filter or an
	// offset-path names by url() (CSS Masking 1, 5.1 and 6.2; Filter
	// Effects 1, 6; CSS Motion Path 1, 2.1).
	defs map[string]*dom.Node
	// resourceBase resolves resource references: the document's URL, or
	// the <base href> resolved against it when that is relative or an http
	// or https URL. linkBase resolves links, "" without a <base> in a
	// document that is not on the network.
	resourceBase, linkBase string
	// docURL is the document's own URL: [Options.BaseURL] when it is an
	// http or https URL, else [documentURL]; for a frame's document, the
	// URL its relative URLs resolve against.
	docURL string
	// based reports a <base href> that set the bases.
	based bool
	// math reports a MathML element in the document.
	math bool
	// scripts counts the scripts a browser would run on its own
	// ([scriptsOf]).
	scripts int
	// colorScheme is the content of the first <meta name=color-scheme>,
	// "" for none.
	colorScheme string
}

// scanDocument walks doc once, counting its elements against maxElements,
// [MaxElements] outside tests, and collecting the root, the metadata, the
// stylesheet elements, the ids and the base URL. docURL is the document's
// URL, see [documentBase].
func scanDocument(ctx context.Context, doc *dom.Node, shadows *css.Shadows, docURL string, maxElements int) (*scan, error) {
	s := &scan{ids: map[string]bool{}, defs: map[string]*dom.Node{}, resourceBase: docURL, docURL: docURL}
	if docURL != documentURL {
		// A document on the network resolves its links against its URL.
		s.linkBase = docURL
	}
	seenBase := false
	elements := 0
	var walkErr error
	walk(doc, func(n *dom.Node) bool {
		if n.Type != dom.ElementNode {
			return true
		}
		elements++
		if elements > maxElements {
			walkErr = fmt.Errorf("%w: more than %d elements", ErrTooManyElements, maxElements)
			return false
		}
		if elements%1024 == 0 {
			if err := ctx.Err(); err != nil {
				walkErr = err
				return false
			}
		}
		if id, ok := attr(n, "id"); ok && id != "" {
			s.ids[id] = true
			if _, seen := s.defs[id]; !seen && n.Namespace == "svg" && (n.Data == "clipPath" || n.Data == "mask" || n.Data == "filter" || svgShapes[n.Data]) {
				s.defs[id] = n
			}
		}
		if n.Namespace == "math" {
			s.math = true
		}
		s.scripts += scriptsOf(n)
		if n.Namespace == "svg" && n.Data == "style" {
			// An SVG style element of an HTML document is a style sheet of
			// the document (SVG 2, 6.3; CSSOM 1, 6.2), whose rules apply
			// outside its drawing too.
			s.sheets = append(s.sheets, n)
		}
		if n.Namespace != "" {
			return true
		}
		switch n.DataAtom { //nolint:exhaustive // every other element takes the default path
		case atom.Html:
			if s.root == nil {
				s.root = n
				s.lang = rootLanguage(n)
			}
		case atom.A:
			if name, ok := attr(n, "name"); ok && name != "" {
				s.ids[name] = true
			}
		case atom.Template:
			// A template's content is inert (HTML Standard, 4.12.3).
			return false
		case atom.Title:
			if s.meta.Title == "" {
				s.meta.Title = collapse(textContent(n))
			}
		case atom.Meta:
			s.metaElement(n)
		case atom.Base:
			if href, ok := attr(n, "href"); ok && !seenBase {
				// Only the first <base href> counts (HTML Standard,
				// 4.2.3).
				seenBase = true
				s.setBase(href)
			}
		case atom.Style, atom.Link:
			s.sheets = append(s.sheets, n)
		}
		return true
	})
	// The elements of the shadow trees count toward the cap; their style
	// sheets apply in their own tree (CSS Scoping 1, 3.1).
	for r := range shadows.Roots() {
		if walkErr != nil {
			break
		}
		ts := treeSheets{root: r}
		walk(r, func(n *dom.Node) bool {
			if n.Type != dom.ElementNode || walkErr != nil {
				return walkErr == nil
			}
			elements++
			if elements > maxElements {
				walkErr = fmt.Errorf("%w: more than %d elements", ErrTooManyElements, maxElements)
				return false
			}
			if n.Namespace == "math" {
				s.math = true
			}
			s.scripts += scriptsOf(n)
			if n.Namespace != "" {
				return true
			}
			switch n.DataAtom { //nolint:exhaustive // every other element holds nothing the scan reads
			case atom.Template:
				// A template's content is inert (HTML Standard, 4.12.3).
				return false
			case atom.Style, atom.Link:
				ts.sheets = append(ts.sheets, n)
			}
			return true
		})
		if len(ts.sheets) > 0 {
			s.shadowSheets = append(s.shadowSheets, ts)
		}
	}
	if walkErr != nil {
		return nil, walkErr
	}
	s.meta.Lang = s.lang
	if s.root == nil {
		// The parser always makes an html element: a document without one
		// is a litho bug, not an invalid input.
		return nil, errors.New("parsing the HTML source: no root element")
	}
	return s, nil
}

// treeSheets is a shadow tree's root and its <style> and <link> elements
// in tree order.
type treeSheets struct {
	root   *dom.Node
	sheets []*dom.Node
}

// rootHints returns the presentational hints of the document: HTML's,
// the background attribute's resolved against the document's base URL
// ([css.BackgroundAttributeHint]), and on the root the color-scheme a
// <meta name=color-scheme> gives (HTML Standard, 4.2.5.1, the page's
// supported color schemes; CSS Color Adjustment 1, 2.1), which the root's
// own color-scheme overrides.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 prints a page of
//     <meta name=color-scheme content=dark> as one of :root {
//     color-scheme: dark }.
func rootHints(s *scan) func(*dom.Node) []css.Declaration {
	var scheme css.Declaration
	if s.colorScheme != "" {
		scheme = css.Hint("color-scheme", s.colorScheme)
	}
	base := s.resourceBase
	return func(n *dom.Node) []css.Declaration {
		h := css.HTMLHints(n)
		if bg, ok := css.BackgroundAttributeHint(n, base); ok {
			h = append(h[:len(h):len(h)], bg)
		}
		if n == s.root && s.colorScheme != "" {
			h = append(h[:len(h):len(h)], scheme)
		}
		return h
	}
}

// metaElement reads the document metadata a <meta name> carries (HTML
// Standard, 4.2.5.1).
func (s *scan) metaElement(n *dom.Node) {
	name, _ := attr(n, "name")
	content, ok := attr(n, "content")
	if !ok {
		return
	}
	content = collapse(content)
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "color-scheme":
		if s.colorScheme == "" {
			s.colorScheme = content
		}
	case "author":
		if s.meta.Author == "" {
			s.meta.Author = content
		}
	case "description":
		if s.meta.Subject == "" {
			s.meta.Subject = content
		}
	case "keywords":
		if s.meta.Keywords == "" {
			s.meta.Keywords = content
		}
	}
}

// setBase records the document's base URL (HTML Standard, 4.2.3),
// resolved against the document's URL. A relative one moves the
// resources' base inside the resources root, and an http or https one
// moves it to the network; any other absolute one resolves links alone,
// since no other scheme is fetched.
func (s *scan) setBase(href string) {
	u := resolveRef(s.docURL, href)
	if u == "" {
		return
	}
	s.linkBase, s.based = u, true
	if !isAbsolute(u) || isNetworkURL(u) {
		s.resourceBase = u
	}
}

// isAbsolute reports a URL with a scheme or a host.
func isAbsolute(u string) bool {
	return strings.HasPrefix(u, "//") || hasScheme(u)
}

// hasScheme reports a URL that starts with a scheme (RFC 3986, 3.1).
func hasScheme(u string) bool {
	for i := 0; i < len(u); i++ {
		c := u[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		case c == ':':
			return i > 0
		default:
			return false
		}
	}
	return false
}

// walk visits n and its descendants in document order without recursion,
// skipping the descendants of a node for which visit returns false.
func walk(n *dom.Node, visit func(*dom.Node) bool) {
	stack := []*dom.Node{n}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !visit(cur) {
			continue
		}
		mark := len(stack)
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			stack = append(stack, c)
		}
		// Children pop in document order.
		for i, j := mark, len(stack)-1; i < j; i, j = i+1, j-1 {
			stack[i], stack[j] = stack[j], stack[i]
		}
	}
}

// attr returns the value of n's attribute key, in no namespace.
func attr(n *dom.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// textContent returns the text of n's descendants in document order.
func textContent(n *dom.Node) string {
	var b strings.Builder
	walk(n, func(c *dom.Node) bool {
		if c.Type == dom.TextNode {
			b.WriteString(c.Data)
		}
		return true
	})
	return b.String()
}

// collapse trims s and collapses its runs of ASCII whitespace to one
// space (HTML Standard, 2.3, strip and collapse ASCII whitespace).
func collapse(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r'
	}), " ")
}

// fontUnitSize is the font size fontUnits measures at: the ratios do not
// depend on it.
const fontUnitSize = 100

// fontUnits returns the [css.ComputeOptions.FontUnits] of fonts, with the
// scale-downs of the MATH table of each face when math is set, for a
// document holding MathML: the
// x-height, cap height and ascent of the face a style selects in a
// language, the advance of its "0", and the advance of its "水" when it
// maps one (CSS Values 4, 6.1.1), nil without fonts. The language picks
// the face of a generic family as the layout picks it, so the units
// measure the face the text is drawn in.
func fontUnits(ctx context.Context, fonts *text.Fonts, math bool) func(*css.Style, string) css.FontUnits {
	if fonts == nil {
		return nil
	}
	// The units measure a face; they print nothing.
	fonts = fonts.Unrecorded()
	return func(st *css.Style, lang string) css.FontUnits {
		ts := text.Style{Families: text.BrowserFamilies(st.FontFamilies, lang), Weight: st.FontWeight, Italic: st.FontStyle != css.FontNormal, Size: fontUnitSize, Lang: lang, Fallback: text.FallbackChromium}
		fc := fonts.Match(ts)
		if fc == nil {
			return css.FontUnits{}
		}
		m := fc.Metrics(fontUnitSize)
		u := css.FontUnits{XHeight: m.XHeight / fontUnitSize, CapHeight: m.CapHeight / fontUnitSize, Ascent: m.Ascent / fontUnitSize}
		u.Zero, u.ZeroMeasured = advance(ctx, fonts, ts, "0")
		u.ZeroMeasured = u.ZeroMeasured && fc.Covers('0')
		if fc.Covers('水') {
			u.Ideograph, u.IdeographMeasured = advance(ctx, fonts, ts, "水")
		}
		if math {
			u.Math, u.ScriptPercentScaleDown, u.ScriptScriptPercentScaleDown = mathScaleDowns(ctx, fc)
		}
		return u
	}
}

// advance returns the advance of s, one character, in style ts, as a
// fraction of the font size; false when it does not shape to one glyph.
func advance(ctx context.Context, fonts *text.Fonts, ts text.Style, s string) (float64, bool) {
	p, _, err := fonts.Shape(ctx, []text.ParagraphRun{{Text: s, Style: ts}}, text.ParagraphOptions{})
	if err != nil || p.Len() != 1 {
		return 0, false
	}
	return p.Advance(0) / fontUnitSize, true
}
