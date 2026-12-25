package odp

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// The caps of one presentation.
const (
	// maxSlides bounds the draw:page elements read: 10,000. Anti-DoS
	// guard, not spec-mandated: a lecture deck holds a few hundred slides,
	// and every slide is a page of the output.
	maxSlides = 10_000
	// maxShapes bounds the shapes one document reads, its masters'
	// counted once per slide that shows them: 200,000. Anti-DoS guard, not
	// spec-mandated: a dense slide holds a few hundred shapes, and each
	// costs a few hundred bytes of the model.
	maxShapes = 200_000
	// maxGroupDepth bounds the nesting of draw:g groups and draw:a links
	// read at [limits.MaxSourceGroupDepth], which says why: the builder
	// walks them recursively, and each becomes a group of the page.
	maxGroupDepth = limits.MaxSourceGroupDepth
	// maxParagraphs bounds the paragraphs one document reads: 500,000.
	// Anti-DoS guard, not spec-mandated: a slide holds a few dozen, and
	// notes a few more.
	maxParagraphs = 500_000
	// maxRuns bounds the runs of one paragraph: 10,000. Anti-DoS guard,
	// not spec-mandated: text:s and text:span elements can each start a
	// run, and a paragraph of a slide holds a few dozen.
	maxRuns = 10_000
	// maxTableCells bounds the cells of one table read, repetitions
	// expanded: 100,000. Anti-DoS guard, not spec-mandated: a table on a
	// slide shows a few hundred cells at most.
	maxTableCells = 100_000
)

// The slide sizes of a document that names none: Impress's default 16:9
// slide, 28 cm by 15.75 cm, the size LibreOffice gives a new presentation.
const (
	defaultSlideWidth  = 28 * 72 / 2.54
	defaultSlideHeight = 15.75 * 72 / 2.54
)

// reader reads one presentation into the slide model.
type reader struct {
	ctx context.Context
	// paraFolds counts the paragraphs whose layers were folded
	// ([reader.paraLayers]), which tests bound.
	paraFolds int
	pkg       *odf.Package
	// annotate reads the pages' comments as their annotations write them
	// (office.Options Comments); comments counts those read, against
	// typeset.MaxComments.
	annotate bool
	comments int
	// formFields makes the pages' form controls fields (office.Options
	// FormFields): pageForms indexes the forms of the page being read,
	// pageFields gathers its controls, fields counts the fields.
	formFields bool
	pageForms  map[string]*odf.Element
	pageFields []slides.FormField
	fields     int
	// absoluteAlign reads fo:text-align start and end as left and right
	// in every writing mode ([odf.AbsoluteStartEnd]).
	absoluteAlign bool
	// fieldBreakLine adds an empty line after a line break that follows a
	// wrapped hyperlink ([slides.TextBody.FieldBreakLine]): the
	// presentation's settings do not set IgnoreBreakAfterMultilineField.
	fieldBreakLine bool
	// inFontwork marks the text of a Fontwork shape being read: Impress
	// substitutes its missing faces by their declared generic family.
	inFontwork bool
	fonts      *text.Fonts
	styles     *odf.Styles
	draw       *odf.DrawStyles
	data       *odf.DataStyles
	builtin    *odf.Styles
	// builtinPres holds the built-in presentation styles, nil until a
	// placeholder needs them.
	builtinPres *odf.Styles
	warnings    []typeset.Warning
	warned      map[string]bool
	err         error
	steps       int
	shapes      int
	paras       int
	pics        map[string]*picResult
	// pdfErr is why the embedded PDF file decodePicture last met does not
	// draw, which picture records with the picture.
	pdfErr error
	// layers maps a draw:layer name to its draw:display (ODF 1.3, Part 3,
	// 10.2.3 and 19.153): always, screen, printer or none.
	layers map[string]string
	// footers, headers and dates are the presentation's declarations
	// (10.9.3.2 to 10.9.3.6) by presentation:name.
	footers, headers map[string]string
	dates            map[string]*odf.Element
	// pageNames maps a page's draw:name, and the name Impress shows for
	// it, to its 1-based position; pageCount is the number of pages read.
	pageNames map[string]int
	pageCount int
	// formulas reads and lays out the presentation's formulas.
	formulas odf.Formulas
	// adjusted remembers the pictures their graphic styles redrew.
	adjusted odf.Adjusted
	// locale is office.Options.Locale, and docLang the language the
	// presentation states, "" for none: a date or time field formats in
	// the language of its text, else in the locale ([office.TextLocale]).
	locale  models.Locale
	docLang string
	// sourceFileName is office.Options.SourceFileName, which the file name
	// fields show ([odf.FileName]).
	sourceFileName string
}

// fieldLocale returns the locale the date or time field of a run of
// style st formats in, "" for the formats of en-US: the language of its
// text, else the locale ([office.TextLocale]).
func (r *reader) fieldLocale(st slides.RunStyle) models.Locale {
	return office.TextLocale(r.locale, cmp.Or(st.Lang, r.docLang))
}

// nameShapes maps the draw:name of every drawing shape el holds, groups
// and links walked, but not its notes, to the page n, a name already
// taken keeping its first page.
func (r *reader) nameShapes(el *odf.Element, n, depth int) {
	if depth > maxGroupDepth {
		return
	}
	for _, k := range el.Children {
		if k.IsText() || k.Is(odf.NSPresentation, "notes") || k.Name.Space != odf.NSDraw {
			continue
		}
		if name := k.A(odf.NSDraw, "name"); name != "" {
			if _, dup := r.pageNames[name]; !dup {
				r.pageNames[name] = n
			}
		}
		if k.Is(odf.NSDraw, "g") || k.Is(odf.NSDraw, "a") {
			r.nameShapes(k, n, depth+1)
		}
	}
}

// newReader returns a reader of pkg.
func newReader(ctx context.Context, pkg *odf.Package, fonts *text.Fonts) *reader {
	r := &reader{
		ctx: ctx, pkg: pkg, fonts: fonts,
		styles: odf.NewStyles(pkg), draw: odf.NewDrawStyles(pkg), data: odf.NewDataStyles(pkg),
		builtin: builtinStyles(ctx), absoluteAlign: odf.AbsoluteStartEnd(pkg),
		warned: map[string]bool{}, pics: map[string]*picResult{}, layers: map[string]string{},
		footers: map[string]string{}, headers: map[string]string{}, dates: map[string]*odf.Element{},
	}
	for _, l := range odf.Section(pkg.Styles, "master-styles").Child(odf.NSDraw, "layer-set").All(odf.NSDraw, "layer") {
		if name := l.A(odf.NSDraw, "name"); name != "" {
			r.layers[name] = l.A(odf.NSDraw, "display")
		}
	}
	r.fieldBreakLine = !ignoresFieldBreak(pkg.Settings)
	return r
}

// ignoresFieldBreak reports whether the presentation's settings set
// IgnoreBreakAfterMultilineField true (ODF 1.3, Part 3, 3.10 settings, an
// item of LibreOffice's): without it Impress adds an empty line after a
// line break that follows a hyperlink that wrapped.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf148966-withoutflag.odp, whose settings lack
//     the item, sets the line after the break 105.56 points, two lines of
//     52.78, below the hyperlink's last; sd/tdf148966-withflag.odp, which
//     sets it true, 52.78.
//   - probe, odp: without the item a break after a hyperlink wrapped on
//     two or four lines adds an empty line at single, 150% and fixed
//     spacing, and one more after two breaks; after a hyperlink on one
//     line, after a wrapped one that text follows on its line, and at the
//     paragraph's end it adds none.
func ignoresFieldBreak(settings *odf.Element) bool {
	v, ok := odf.ConfigItem(settings, "IgnoreBreakAfterMultilineField")
	return ok && strings.TrimSpace(v) == "true"
}

// warn records a warning once per construct: what is a fixed word that
// names it, or one with the name of the element or style it reports, never
// other data of the document, which goes in msg. Several constructs share
// a code, each warned of once per effect.
func (r *reader) warn(what string, code warn.Code, effect warn.Effect, msg string) {
	k := what + "\x00" + effect.String()
	if r.warned[k] {
		return
	}
	r.warned[k] = true
	r.warnings = append(r.warnings, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// chartWarning returns the construct a chart's warning of code is warned
// of once as: its missing values, or the rest of what it does not draw.
func chartWarning(code warn.Code) string {
	if code == warn.ChartNoCache {
		return "chart-no-cache"
	}
	return "chart-unsupported"
}

// tickSteps is how many reading steps pass between two checks of ctx.
const tickSteps = 1024

// stop records err as the reader's error when it ends the conversion (see
// limits.Stops) and reports whether it does. A construct whose error does
// not stop the conversion is left out with a warning.
func (r *reader) stop(err error) bool {
	if !limits.Stops(err) {
		return false
	}
	if r.err == nil {
		r.err = err
	}
	return true
}

// tick checks ctx every [tickSteps] steps, and reports whether reading
// goes on.
func (r *reader) tick() bool {
	if r.err != nil {
		return false
	}
	r.steps++
	if r.steps%tickSteps == 0 {
		if err := r.ctx.Err(); err != nil {
			r.err = err
			return false
		}
	}
	return true
}

// document reads the office:presentation body (ODF 1.3, Part 3, 10.2.4
// and 10.9): the declarations, then each draw:page in order with its
// master page.
func (r *reader) document(body *odf.Element) *slides.Document {
	// Impress wraps Korean at its spaces alone.
	doc := &slides.Document{Meta: r.metadata(), KeepHangulWords: true}
	if doc.Meta.Lang == "" {
		// A presentation whose metadata names no language states the
		// language of its text in its default graphic style, which the
		// text of every shape takes unless its own style says otherwise.
		doc.Meta.Lang = odf.Lang(r.styles.Default(odf.FamilyGraphic, odf.TextProps))
	}
	r.docLang = doc.Meta.Lang
	var pages []*odf.Element
	for _, el := range body.Children {
		switch {
		case el.Is(odf.NSDraw, "page"):
			pages = append(pages, el)
		case el.Is(odf.NSPresentation, "footer-decl"):
			if n := el.A(odf.NSPresentation, "name"); n != "" {
				r.footers[n] = el.TextContent()
			}
		case el.Is(odf.NSPresentation, "header-decl"):
			if n := el.A(odf.NSPresentation, "name"); n != "" {
				r.headers[n] = el.TextContent()
			}
		case el.Is(odf.NSPresentation, "date-time-decl"):
			if n := el.A(odf.NSPresentation, "name"); n != "" {
				r.dates[n] = el
			}
		case el.Is(odf.NSPresentation, "show"):
			r.warn("custom-show", warn.ContentUnsupported, warn.Approximated, "custom slide shows are not applied: every slide prints in document order")
		}
	}
	first := r.masterOf(nil)
	if len(pages) > 0 {
		first = r.masterOf(pages[0])
	}
	doc.Width, doc.Height = r.pageSize(first)
	doc.NotesWidth, doc.NotesHeight = r.notesSize(first)
	r.notesMaster(doc, first)
	r.pageCount = min(len(pages), maxSlides)
	r.pageNames = map[string]int{}
	for i, pg := range pages[:r.pageCount] {
		for _, name := range []string{pg.A(odf.NSDraw, "name"), slideName(pg.A(odf.NSDraw, "name"), i+1)} {
			if _, dup := r.pageNames[name]; !dup && name != "" {
				r.pageNames[name] = i + 1
			}
		}
	}
	// A link may name a shape: it goes to the page that holds it, as
	// Impress's "Go to page or object" action does (ODF 1.3, Part 3,
	// 19.414 presentation:action show); a page's own name comes first.
	for i, pg := range pages[:r.pageCount] {
		r.nameShapes(pg, i+1, 0)
	}
	for i, pg := range pages {
		if i >= maxSlides {
			r.warn("too-many-slides", warn.LimitReached, warn.Omitted, fmt.Sprintf("slides past %d are not read", maxSlides))
			break
		}
		if !r.tick() {
			return doc
		}
		doc.Slides = append(doc.Slides, r.slide(pg, i+1))
	}
	return doc
}

// masterOf returns the master page a draw:page names (ODF 1.3, Part 3,
// 19.194 draw:master-page-name), else the document's first, which
// Impress gives a page that names none or one it lacks; nil for a
// document without one.
func (r *reader) masterOf(pg *odf.Element) *odf.MasterPage {
	if pg != nil {
		if mp := r.styles.Master(pg.A(odf.NSDraw, "master-page-name")); mp != nil {
			return mp
		}
	}
	if len(r.styles.Masters) > 0 {
		return r.styles.Masters[0]
	}
	return nil
}

// pageSize returns the slide size of a master page: its page layout's
// fo:page-width and fo:page-height (ODF 1.3, Part 3, 16.5 and 20.215),
// Impress's default where it gives none. A layout of no size takes the
// printer's paper, A4 in the layout's orientation.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/invalidCxAndCyAttribute.odp, 0 cm by 0 cm
//     portrait, prints 595.28 by 841.89 points.
func (r *reader) pageSize(mp *odf.MasterPage) (float64, float64) {
	w, h := defaultSlideWidth, defaultSlideHeight
	if mp == nil {
		return w, h
	}
	if pl := r.styles.PageLayouts[mp.PageLayout]; pl != nil {
		pw, okW := odf.Length(pl.Page.Get("fo:page-width"))
		ph, okH := odf.Length(pl.Page.Get("fo:page-height"))
		if okW && okH && (pw <= 0 || ph <= 0) {
			// A layout of no size takes the printer's paper.
			if pl.Page.Get("style:print-orientation") == "landscape" {
				return a4Height, a4Width
			}
			return a4Width, a4Height
		}
		if okW && pw > 0 {
			w = pw
		}
		if okH && ph > 0 {
			h = ph
		}
	}
	return w, h
}

// The A4 paper, 21 cm by 29.7 cm.
const (
	a4Width  = 21 * 72 / 2.54
	a4Height = 29.7 * 72 / 2.54
)

// notesSize returns the notes page size of a master page: the page
// layout its presentation:notes names (ODF 1.3, Part 3, 16.19), 0 by 0
// when it has none.
func (r *reader) notesSize(mp *odf.MasterPage) (float64, float64) {
	if mp == nil {
		return 0, 0
	}
	notes := mp.El.Child(odf.NSPresentation, "notes")
	pl := r.styles.PageLayouts[notes.A(odf.NSStyle, "page-layout-name")]
	if pl == nil {
		return 0, 0
	}
	w, okW := odf.Length(pl.Page.Get("fo:page-width"))
	h, okH := odf.Length(pl.Page.Get("fo:page-height"))
	if !okW || !okH || w <= 0 || h <= 0 {
		return 0, 0
	}
	return w, h
}

// notesMaster reads the notes page of the master page mp (ODF 1.3, Part
// 3, 16.19 presentation:notes) into the notes layout of doc: its
// draw:page-thumbnail as the slide's box, its frame of
// presentation:class notes as the notes text's, and its shapes of no
// class as the shapes every notes page draws. Its header, footer,
// date-time and page-number placeholders are left out: Impress prints
// none of them on a notes page whose settings it was not given.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf112557.odp prints no date of its notes master
//     on its notes pages.
func (r *reader) notesMaster(doc *slides.Document, mp *odf.MasterPage) {
	if mp == nil {
		return
	}
	notes := mp.El.Child(odf.NSPresentation, "notes")
	if notes == nil {
		return
	}
	box := func(el *odf.Element) typeset.Rect {
		x, _ := odf.Length(el.A(odf.NSSVG, "x"))
		y, _ := odf.Length(el.A(odf.NSSVG, "y"))
		w, _ := odf.Length(el.A(odf.NSSVG, "width"))
		h, _ := odf.Length(el.A(odf.NSSVG, "height"))
		return typeset.Rect{X: x, Y: y, Width: max(w, 0), Height: max(h, 0)}
	}
	var decorations, frame []*odf.Element
	for _, el := range notes.Children {
		class := el.A(odf.NSPresentation, "class")
		switch {
		case el.Is(odf.NSDraw, "page-thumbnail"):
			doc.NotesSlideBox = box(el)
		case el.Is(odf.NSDraw, "frame") && class == "notes":
			doc.NotesTextBox = box(el)
			frame = []*odf.Element{el}
		case class == "" && !el.IsText():
			decorations = append(decorations, el)
		}
	}
	pc := &pageCtx{scope: odf.ScopeStyles, mp: mp, master: true}
	doc.NotesShapes = r.shapeList(decorations, pc, 0)
	// The notes box is a placeholder the master hides on its own: read it
	// as a page reads its shapes.
	doc.NotesFrame = r.shapeList(frame, &pageCtx{scope: odf.ScopeStyles, mp: mp}, 0)
	doc.NotesMasterAlways = true
}

// defaultSlidePrefix starts the name Impress shows for a page the user did
// not name, "Slide" and the page's position.
const defaultSlidePrefix = "Slide "

// slideName returns the name Impress shows for the n-th slide, named name
// in the file: "Slide n" for no name, for "page" and the number n, which
// is how Impress stores a page the user did not name (sd's API names), and
// for any name that starts with "Slide ", which Impress takes for one it
// showed and numbers again; else the name.
//
// # Corpus evidence
//
//   - probe, odp: the bookmarks of the pinned LibreOffice for a deck of
//     pages named on purpose. "page4" in fourth place and "page08" in
//     eighth read "Slide 4" and "Slide 8"; "page7" in first place,
//     "page13" in fifteenth and "page12x" keep their names. "Slide 9" in
//     second place, "Slide x", "Slide 07" and "Slide 10 end" read "Slide"
//     and their position. "Slides", "Slide", "slide 2" and "Page 12" keep
//     their names.
func slideName(name string, n int) string {
	shown := fmt.Sprintf("%s%d", defaultSlidePrefix, n)
	if name == "" || strings.HasPrefix(name, defaultSlidePrefix) {
		return shown
	}
	digits, ok := strings.CutPrefix(name, "page")
	if !ok || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return name
	}
	// A number past int's range names no position.
	if v, err := intconv.Atoi(digits); err == nil && v == n {
		return shown
	}
	return name
}

// slide reads one draw:page (ODF 1.3, Part 3, 10.2.4): its drawing-page
// style's visibility and background (17.25), the master page's shapes
// that show through, its own shapes, its title and its notes.
func (r *reader) slide(pg *odf.Element, n int) *slides.Slide {
	s := &slides.Slide{Name: slideName(pg.A(odf.NSDraw, "name"), n)}
	mp := r.masterOf(pg)
	dp := r.styles.Resolve(odf.ScopeContent, odf.FamilyDrawingPage, pg.A(odf.NSDraw, "style-name"), odf.DrawingPageProps)
	var mdp odf.Props
	if mp != nil {
		mdp = r.styles.Resolve(odf.ScopeStyles, odf.FamilyDrawingPage, mp.El.A(odf.NSDraw, "style-name"), odf.DrawingPageProps)
	}
	s.Hidden = dp.Get("presentation:visibility") == "hidden"
	if dp.Get("presentation:background-visible") != "false" {
		// A page's own fill replaces the master's background; none, or no
		// fill at all, shows the master's (20.232).
		if f := dp.Get("draw:fill"); f != "" && f != "none" {
			s.Background = r.fill(dp, "none")
		} else {
			s.Background = r.fill(mdp, "none")
		}
	}
	pc := &pageCtx{scope: odf.ScopeContent, mp: mp, background: s.Background, number: n}
	pc.decls(r, pg, dp)
	if mp != nil && dp.Get("presentation:background-objects-visible") != "false" {
		mc := *pc
		mc.scope, mc.master = odf.ScopeStyles, true
		s.Shapes = r.shapeList(mp.El.Children, &mc, 0)
	}
	r.pageForms, r.pageFields = nil, nil
	if forms := pg.Child(odf.NSOffice, "forms"); forms != nil {
		r.pageForms = odf.FormIndex(forms)
	}
	s.Shapes = append(s.Shapes, r.shapeList(pg.Children, pc, 0)...)
	s.Fields, r.pageFields = r.pageFields, nil
	if r.annotate {
		s.Comments = r.pageComments(pg)
	}
	s.Title = r.title(pg, pc)
	if notes := pg.Child(odf.NSPresentation, "notes"); notes != nil {
		s.Notes, s.NotesFill, s.NotesLine = r.notes(notes, pc)
		s.HasNotes = hasElements(notes)
	}
	return s
}

// hasElements reports an element holding an element: a page's notes
// with a thumbnail or a frame, which Impress prints as a notes page with
// its boxes, where a page without notes prints its slide alone in the
// default layout.
//
// # Corpus evidence
//
//   - probe, odp: a flat presentation of three pages, the first without
//     presentation:notes, the second with a thumbnail and an empty notes
//     placeholder, the third with a notes frame alone, prints with notes
//     pages the first slide large at the page's top, the second at its
//     thumbnail's box, the third's notes frame without the slide.
func hasElements(el *odf.Element) bool {
	for _, k := range el.Children {
		if !k.IsText() {
			return true
		}
	}
	return false
}

// title returns the text of the page's title placeholder (ODF 1.3, Part
// 3, 19.393 presentation:class title), its lines joined by spaces.
func (r *reader) title(pg *odf.Element, pc *pageCtx) string {
	for _, el := range pg.Children {
		if !el.Is(odf.NSDraw, "frame") || el.A(odf.NSPresentation, "class") != "title" || el.A(odf.NSPresentation, "placeholder") == "true" {
			continue
		}
		var parts []string
		for _, p := range r.textBody(el.Child(odf.NSDraw, "text-box"), r.shapeStyle(el, pc), pc).Paragraphs {
			var b strings.Builder
			for _, run := range p.Runs {
				if run.Break {
					b.WriteByte(' ')
				}
				b.WriteString(run.Text)
			}
			if t := strings.Join(strings.Fields(b.String()), " "); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// notes reads a page's presentation:notes (ODF 1.3, Part 3, 16.19): the
// paragraphs of its notes placeholder (presentation:class notes), else
// of the text frames it holds, which a converted document writes without
// a class, with the fill and line of the notes placeholder's style.
//
// # Corpus evidence
//
//   - litho/odp: notes-pages' notes frames, of no style in a document of
//     no styles, print on a filled and outlined box in white, the
//     default graphic style's fill, line and text colour.
func (r *reader) notes(notes *odf.Element, pc *pageCtx) ([]slides.Paragraph, slides.Fill, slides.Line) {
	nc := *pc
	var out, other []slides.Paragraph
	var fill slides.Fill
	var line slides.Line
	for _, el := range notes.Children {
		if !el.Is(odf.NSDraw, "frame") || el.A(odf.NSPresentation, "placeholder") == "true" {
			continue
		}
		box := el.Child(odf.NSDraw, "text-box")
		if box == nil {
			continue
		}
		ss := r.shapeStyle(el, &nc)
		body := r.textBody(box, ss, &nc)
		if el.A(odf.NSPresentation, "class") == "notes" {
			if out == nil {
				fill, line = r.fill(ss.graphic, "solid"), r.line(ss.graphic)
			}
			out = append(out, body.Paragraphs...)
		} else {
			other = append(other, body.Paragraphs...)
		}
	}
	if len(out) == 0 {
		out = other
	}
	return out, fill, line
}

// metadata reads meta.xml's office:meta (ODF 1.3, Part 3, 4): the title,
// the creator, the subject, else the description, the keywords, the
// generator and the language; never a date.
func (r *reader) metadata() typeset.Metadata {
	var m typeset.Metadata
	meta := odf.Section(r.pkg.Meta, "meta")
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
	m.Lang = get(odf.NSDC, "language")
	return m
}
