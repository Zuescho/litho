package slides

import (
	"cmp"
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/formula"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// The slide size of a document that gives none, Impress's 4:3 screen
// show, 28 by 21 centimetres.
const (
	defaultSlideWidth  = 793.7
	defaultSlideHeight = 595.28
)

// maxSlideShapes caps the shapes drawn on one slide, groups and their
// kids counted. Anti-DoS guard, not spec-mandated: a dense slide holds a
// few hundred shapes.
const maxSlideShapes = 1 << 14

// shapeCost is what one shape drawn costs the conversion's memory budget:
// its fragments, paths and structure element, which live until the
// document is written. The shapes of the model are read whole first, the
// XML they are read from is charged as it is parsed, and the glyphs of
// their text as they are laid out. The value is the most a drawn fragment
// was measured to hold, rounded up.
//
// # Corpus evidence
//
//   - litho/pptx hostile-shape-flood: the 16,384 shapes drawn of its one
//     slide, filled rectangles without text, hold 5.6 MB of live heap once
//     the document is built, 340 bytes a shape.
//   - litho/pptx deck-quarterly-report, deck-training, connectors: 152,
//     686 and 1,035 bytes of live heap a fragment, their glyphs included.
const shapeCost = 1 << 10

// maxGroupDepth caps the nesting of groups followed at
// [limits.MaxSourceGroupDepth], which says why: every level costs a stack
// frame, a transform and a group of the page.
const maxGroupDepth = limits.MaxSourceGroupDepth

// builder holds what one conversion shares.
type builder struct {
	// fieldCount counts the form fields of the pages, against
	// typeset.MaxFields.
	fieldCount int
	ctx        context.Context
	mem        *limits.Budget
	doc        *Document
	fonts      *text.Fonts
	opts       office.Options
	// symbols maps what the symbol runs draw back to their codes.
	symbols  *office.SymbolCodes
	lang     string
	warnings []typeset.Warning
	warned   map[string]bool
	// formulas lays the formulas out, nil until the first one.
	formulas *formula.Setter
	// metrics caches the font metrics of the faces the text matched.
	metrics map[string]faceEntry
	// drawn holds the line bounds drawnMetrics found, by the first run of
	// a paragraph and the size.
	drawn map[drawnKey]drawnBounds
	// runLines holds the line box of each run of the paragraph being
	// built that has been measured, a zero height for one that has not
	// ([builder.runLineBox]).
	runLines []lineBox
	// own holds, by run, the face that draws it whole (ownFace).
	own map[*Run]ownBounds
	// faces holds the faces faceOf matched.
	faces map[faceKey]*text.Face
	// shares holds the line shares of the faces lineShares matched.
	shares map[shareKey]lineShares
	// slide is the slide being drawn, number its number in the show,
	// hidden slides counted, and count the show's slides, for the fields.
	slide         *Slide
	number, count int
	// shapes counts the shapes drawn on the slide.
	shapes int
	// links collects the slide's links in slide coordinates.
	links []typeset.Link
	// pages maps each slide printed to its 1-based page number, the
	// handout page that holds it with handouts; targets maps each
	// destination a link of the pages leads to, to its slide.
	pages   map[*Slide]int
	targets map[*typeset.Dest]*Slide
	// autoScript moves the scripts of the body being laid out
	// automatically, as an OpenDocument text's.
	autoScript bool
	// warpedBody is set while a body warped to a shape is laid out.
	warpedBody bool
	// recode maps the characters the bullets of the body being laid out
	// draw to the text they stand for and the advance they read at, when
	// either differs from what is drawn.
	recode map[string]recoded
	// groupFit is the scaling of each ShrinkGroup of the slide being
	// drawn.
	groupFit map[int]fit
	// hatchTurn is the clockwise turn, in degrees, of the shape whose fill
	// is being drawn: a hatch keeps its angle on the page whatever the
	// shape's turn.
	hatchTurn float64
	// effectPixels counts the pixels of the effect bitmaps of the slide
	// being drawn.
	effectPixels effect.Page
	// outlines reads the glyph outlines of warped text.
	outlines text.Outlines
	// stackedBelow is how far the columns of the stacked body being laid
	// out run past their baselines ([builder.stackedLine]).
	stackedBelow float64
	// warped is what the warped text, the extruded walls and the form
	// controls of the slide being built hold, charged to the budget until
	// its page is handed over.
	warped int64
}

// warn records a warning once per code, effect and message.
func (b *builder) warn(code warn.Code, effect warn.Effect, msg string) {
	k := code.String() + "\x00" + effect.String() + "\x00" + msg
	if b.warned[k] {
		return
	}
	b.warned[k] = true
	b.warnings = append(b.warnings, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// Convert lays doc out as Impress prints a presentation, with the fonts of
// the index fonts, and returns the paged document: one page per slide at
// the slide size, hidden slides left out unless office.Options.HiddenSlides
// asks for them, a notes page per slide after the slides or in place of
// them as office.Options.Notes asks, or handout pages in place of the
// slide pages when office.Options.Handouts asks, the slides' names as the
// outline unless OmitOutline, the date and time fields showing PrintDate.
// PageWidth and PageHeight, when set, are the page size, the slide scaled
// to fit it and centred; Landscape turns a portrait page. It returns ctx's
// error when ctx ends first, typeset.ErrInvalidOptions for options out of
// range, Handouts other than 0, 1, 2, 3, 4, 6 or 9 or beside notes pages,
// or a nil fonts or doc, text.ErrNoFonts for an index without faces, and
// limits.ErrTooManyPages past the page cap. The output depends on doc,
// fonts' index and opts alone.
//
// # Pages
//
// Each slide prints its background, then its shapes in stacking order. A
// page of another size than the slide shows the slide scaled down to fit,
// never up, centred. The outline holds an entry per slide written, titled
// with the slide's name, and the same entries again after them when notes
// pages print after the slides, as Impress writes them. Notes pages
// printed alone take the slides' place: the outline entry of a slide and a
// link to it lead to its notes page. A notes page is the notes paper of
// the options, or its own size without one, with the notes page drawn at
// its top-left corner: a slide with notes in the
// notes master's boxes with its shapes, any other in Impress's default
// notes layout. A shape that jumps to a slide links to that slide's page.
// The structure tree holds a Sect
// per slide page and notes page: the paragraphs of its text as P, its tables as Table, its
// pictures as Figure.
//
// # Handouts
//
// A handout page holds Handouts slides, in show order, the last page what
// is left: the handout page size the document gives (the notes page size,
// else the default paper), its background, the slides laid out on it as
// Impress lays
// a handout out (see [handoutAreas]), each drawn as its slide page is,
// scaled into its rectangle, inside a hairline frame, then the handout
// master's shapes, a page number field showing the handout page's number.
// A handout page takes the orientation of the page the options print it
// on: turned, its slides are laid out again and its master's shapes moved
// (see [builder.handoutPage]); it is then scaled to fit as a slide is. The
// outline entry of a slide and a link to it lead to the
// handout page that holds it; the structure tree holds a Sect per slide,
// in show order.
//
// # Shapes
//
// A geometry shape is filled and stroked along the paths of its geometry,
// turned, sheared and mirrored about its box's centre; its text turns and
// shears with it but is not mirrored, a vertical flip turning it half a
// turn, as Impress draws it. Fills are solid, gradients, pictures
// stretched or tiled, clipped to the shape, and patterns; lines carry
// their dash, cap, join and arrowheads. A group maps its kids from its
// child space onto its box. A table's rows grow to the text of their
// cells.
//
// # Text
//
// Paragraphs are laid out in the shape's text rectangle less its insets,
// at the top, middle or bottom of it; a block anchored at the centre or
// the end is as wide as its widest line and sits there. A line is 1.2
// times the largest font size tall, the baseline the size below its top,
// as Impress spaces a PPTX text body; proportional spacing above 100% adds
// its room above the glyphs, below 100% shrinks the line and puts the
// baseline at four fifths of it; exact spacing keeps the descent and moves
// the baseline; a floor grows a shorter line to it. A body with
// FontLineSpacing takes its faces' ascent and descent instead, as Impress
// spaces an OpenDocument text body. The spacing before the first
// paragraph and after the last is dropped; the spacing between two
// paragraphs is the sum of the two, or the larger with
// MaxParagraphSpacing. A bullet sits at the first line's indent, the text
// at the left margin, or after the bullet when the indent leaves it no
// room; a symbol bullet is centred on the line's text height, and a symbol
// font's bullet draws in OpenSymbol as LibreOffice recodes it. Numbers
// count per level across the body. A text body that shrinks to fit tries
// Impress's scale levels in turn, font sizes rounded to whole points,
// until the text fits, the bodies of a shrink group taking the smallest
// scale any needs; a growing one stretches its box from its anchor; a
// stretched one scales its unwrapped text to fill its rectangle.
// Unwrapped lines wider than the text rectangle widen it, overflowing on
// the side the first paragraph's alignment leaves free; a clipped body
// leaves out the lines past its rectangle. Superscripts and subscripts are
// 58% of the size, moved by their face's share of the size they give up
// in OpenDocument text, by 30% up and 25% down in PresentationML text, or
// by the run's explicit rise. Date and time fields show the print date
// through their number format. A run that jumps to a slide links to that
// slide's page.
//
// # Not supported
//
// Vertical text is laid out horizontally and turned a quarter turn;
// upright East Asian text turns with it. A paragraph's lines all take the
// height of its largest font. Blurred text shadows, text glows, inner
// shadows, reflections and 3D effects are not drawn, as Impress prints
// none of them. A text rotated inside its shape and text highlighting are
// not drawn either.
func Convert(ctx context.Context, doc *Document, fonts *text.Fonts, opts office.Options) (*typeset.Document, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if opts.Comments == models.CommentsMargin {
		// LibreOffice prints a presentation unchanged with its comments
		// in the margin (see office.MarginNotes).
		return nil, fmt.Errorf("%w: a presentation prints no comments in the margin", typeset.ErrInvalidOptions)
	}
	if doc == nil || fonts == nil {
		return nil, fmt.Errorf("%w: no document or no font index", typeset.ErrInvalidOptions)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fonts.Len() == 0 {
		return nil, fmt.Errorf("laying the presentation out: %w", text.ErrNoFonts)
	}
	b := &builder{ctx: ctx, mem: limits.BudgetFrom(ctx), doc: doc, fonts: fonts, opts: opts, symbols: office.NewSymbolCodes(), lang: cmp.Or(doc.Meta.Lang, statedLang(doc), opts.DefaultLang), warned: map[string]bool{}, metrics: map[string]faceEntry{}}
	var shown []*Slide
	for _, s := range doc.Slides {
		if s != nil && (!s.Hidden || opts.HiddenSlides) {
			shown = append(shown, s)
		}
	}
	per := opts.Handouts
	if per != 0 && (!validHandouts(per) || opts.Notes != models.NotesHidden) {
		return nil, fmt.Errorf("%w: %d slides a handout page, notes view %d: 1, 2, 3, 4, 6 or 9, without notes pages", typeset.ErrInvalidOptions, per, opts.Notes)
	}
	// pageOf is the page a printed slide shows on: its own, or the
	// handout page that holds it.
	pageOf := func(i int) int {
		if per > 0 {
			return i/per + 1
		}
		return i + 1
	}
	b.pages = make(map[*Slide]int, len(shown))
	for i, s := range shown {
		if _, ok := b.pages[s]; !ok {
			b.pages[s] = pageOf(i)
		}
	}
	limit := opts.MaxPages
	if limit <= 0 {
		limit = layout.DefaultMaxPages
	}
	pages := len(shown)
	switch {
	case per > 0:
		pages = (len(shown) + per - 1) / per
	case opts.Notes == models.NotesAfterSlides:
		pages *= 2
	}
	if pages > limit {
		return nil, fmt.Errorf("%w: more than %d", limits.ErrTooManyPages, limit)
	}
	out := &typeset.Document{
		Metadata:  doc.Meta,
		Structure: &typeset.StructElem{Role: "Document", Lang: b.lang},
	}
	out.Metadata.Lang = b.lang
	// A slide's number is its place in the show, hidden slides counted,
	// from the document's first number, on its slide and on its notes
	// page alike.
	numberOf := func(s *Slide) int {
		n := 0
		if doc.FirstNumber != 0 {
			n = doc.FirstNumber - 1
		}
		for _, t := range doc.Slides {
			if t != nil {
				n++
			}
			if t == s {
				return n
			}
		}
		return n
	}
	for _, s := range doc.Slides {
		if s != nil {
			b.count++
		}
	}
	if opts.Sink != nil {
		opts.Sink.Expect(max(pages, 1))
	}
	// Every slide printed has its Sect, in show order, a page's slides in
	// order on it: a destination inside the document names the Sect of
	// the slide it leads to as its structure destination (ISO 14289-2,
	// 8.8). A destination to a slide not laid out yet gets its Sect when that
	// slide is.
	sects := make(map[*Slide]*typeset.StructElem, len(shown))
	waiting := map[*Slide][]*typeset.Dest{}
	// elems counts the structure elements of the pages laid out, the
	// Document element over them included; untagged is set once the sink
	// writes the document without tags, and no slide keeps its Sect.
	elems, untagged := int64(1), false
	add := func(pg *typeset.Page, held []*Slide, kids []*typeset.StructElem) error {
		if opts.Sink != nil && !untagged {
			elems += typeset.CountElems(kids...)
			tagged, err := opts.Sink.Elements(ctx, elems)
			if err != nil {
				return err
			}
			if !tagged {
				untagged = true
				out.Structure.Kids = nil
				for s := range sects {
					sects[s] = nil
				}
			}
		}
		for i, sect := range kids {
			if untagged {
				sect = nil
			} else {
				out.Structure.Kids = append(out.Structure.Kids, sect)
			}
			s := held[i]
			if _, ok := sects[s]; !ok {
				sects[s] = sect
			}
			for _, d := range waiting[s] {
				d.Elem = sect
			}
			delete(waiting, s)
		}
		for i := range pg.Links {
			d := pg.Links[i].Dest
			if d == nil || d.Elem != nil {
				continue
			}
			s := b.targets[d]
			if sect, ok := sects[s]; ok || s == nil {
				d.Elem = sect
				continue
			}
			waiting[s] = append(waiting[s], d)
		}
		return b.handOver(out, pg)
	}
	switch {
	case opts.Notes == models.NotesOnly:
		// The notes pages take the slides' place, as Impress exports
		// notes pages alone.
	case per > 0:
		for i := 0; i < len(shown); i += per {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			group := shown[i:min(i+per, len(shown))]
			pg, kids := b.handoutPage(i/per+1, group, numberOf)
			if err := add(pg, group, kids); err != nil {
				return nil, err
			}
		}
	default:
		for _, s := range shown {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			pg, sect := b.slidePage(s, numberOf(s))
			if err := add(pg, []*Slide{s}, []*typeset.StructElem{sect}); err != nil {
				return nil, err
			}
		}
	}
	if opts.Notes != models.NotesHidden {
		for _, s := range shown {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			pg, sect := b.notesPage(s, numberOf(s))
			if err := add(pg, []*Slide{s}, []*typeset.StructElem{sect}); err != nil {
				return nil, err
			}
		}
	}
	// A page cuts its drawing short when ctx ends during it: the last one
	// has no next page to check ctx before.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pages == 0 {
		// A deck that prints no slide prints one blank page of the slide
		// size, as Impress exports an empty show.
		w, h := b.pageSize(b.slideSize())
		if err := b.handOver(out, &typeset.Page{Width: w, Height: h}); err != nil {
			return nil, err
		}
	}
	if !opts.OmitOutline {
		dests := make([]typeset.Dest, len(shown))
		for i, s := range shown {
			dests[i] = typeset.Dest{Page: pageOf(i), Elem: sects[s]}
		}
		out.Outline = outline(doc.Slides, shown, dests)
		if opts.Notes == models.NotesAfterSlides {
			// Impress writes the bookmarks again for the notes pages, each
			// leading to its slide's page.
			out.Outline = append(out.Outline, out.Outline...)
		}
	}
	out.Warnings = b.warnings
	return out, nil
}

// outline returns the outline of the printed slides shown, the i-th
// leading to dests[i]: an entry per slide titled by its Bookmark, else by
// its outline title, and the slides of a section under an entry of the
// section's name that leads to its first printed slide. A section none of
// whose slides prints has no entry.
func outline(all, shown []*Slide, dests []typeset.Dest) []typeset.Outline {
	titles := outlineTitles(all)
	head := sectionHeads(all)
	var out []typeset.Outline
	var open *Slide
	for i, s := range shown {
		dest := dests[i]
		title := s.Bookmark
		if title == "" {
			title = titles[s]
		}
		entry := typeset.Outline{Title: title, Dest: dest}
		h := head[s]
		if h == nil {
			open = nil
			out = append(out, entry)
			continue
		}
		if h != open {
			out = append(out, typeset.Outline{Title: h.Section, Dest: dest})
			open = h
		}
		last := &out[len(out)-1]
		last.Kids = append(last.Kids, entry)
	}
	return out
}

// sectionHeads maps every slide in a section to the section's first slide.
func sectionHeads(all []*Slide) map[*Slide]*Slide {
	out := map[*Slide]*Slide{}
	var head *Slide
	for _, s := range all {
		if s == nil {
			continue
		}
		switch {
		case s.Section == "":
			head = nil
		case s.SectionStart || head == nil || head.Section != s.Section:
			head = s
		}
		if head != nil {
			out[s] = head
		}
	}
	return out
}

// dest returns a destination leading to the page the slide s prints on,
// nil when s does not print.
func (b *builder) dest(s *Slide) *typeset.Dest {
	pg, ok := b.pages[s]
	if !ok {
		return nil
	}
	d := &typeset.Dest{Page: pg}
	if b.targets == nil {
		b.targets = map[*typeset.Dest]*Slide{}
	}
	b.targets[d] = s
	return d
}

// handOver gives the page pg, laid out, to the sink of the options, and
// its glyphs back to the budget, or appends it to out without a sink.
func (b *builder) handOver(out *typeset.Document, pg *typeset.Page) error {
	b.symbols.Restore(pg)
	sink := b.opts.Sink
	if sink == nil {
		out.Pages = append(out.Pages, pg)
		return nil
	}
	if err := sink.Page(b.ctx, pg); err != nil {
		// The stream names the page it refuses.
		return err
	}
	b.mem.Release(typeset.TextHeld(pg) + b.warped)
	b.warped = 0
	return nil
}

// outlineTitles returns the outline title of every slide: its name, else
// "Slide n" for the n-th slide; a name an earlier slide already took gets
// " (2)", " (3)" and so on, as Impress keeps the page names of a
// presentation unique, hidden slides counted.
func outlineTitles(slides []*Slide) map[*Slide]string {
	out := make(map[*Slide]string, len(slides))
	seen := map[string]int{}
	n := 0
	for _, s := range slides {
		if s == nil {
			continue
		}
		n++
		t := s.Name
		if t == "" {
			t = fmt.Sprintf("Slide %d", n)
		}
		seen[t]++
		if k := seen[t]; k > 1 {
			t = fmt.Sprintf("%s (%d)", t, k)
		}
		out[s] = t
	}
	return out
}

// slideSize returns the slide size, Impress's default for a document that
// gives none, each side within the PDF's limits.
func (b *builder) slideSize() (float64, float64) {
	w, h := b.doc.Width, b.doc.Height
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
		w, h = defaultSlideWidth, defaultSlideHeight
	}
	return min(w, office.MaxPageSide), min(h, office.MaxPageSide)
}

// pageSize returns the page size a slide of size w by h prints on: the
// options' paper, else the slide's, turned to landscape when the options
// ask and it is portrait, or to portrait when they ask and it is landscape.
func (b *builder) pageSize(w, h float64) (float64, float64) {
	if b.opts.PageWidth > 0 && b.opts.PageHeight > 0 {
		w, h = b.opts.PageWidth, b.opts.PageHeight
	}
	if b.opts.Landscape && w < h || b.opts.Portrait && w > h {
		w, h = h, w
	}
	return w, h
}

// fitMatrix returns the transform that places a sheet of size w by h on a
// page of size pw by ph: scaled down to fit, never up, and centred.
func fitMatrix(w, h, pw, ph float64) typeset.Matrix {
	s := min(pw/w, ph/h, 1)
	return typeset.Matrix{A: s, D: s, E: (pw - float64(w*s)) / 2, F: (ph - float64(h*s)) / 2}
}

// slidePage draws the slide s, numbered n, on its page, and returns
// the page with the slide's structure element.
func (b *builder) slidePage(s *Slide, n int) (*typeset.Page, *typeset.StructElem) {
	sw, sh := b.slideSize()
	pw, ph := b.pageSize(sw, sh)
	content, links, sect := b.slideContent(s, n, sw, sh)
	pg := &typeset.Page{Width: pw, Height: ph}
	m := fitMatrix(sw, sh, pw, ph)
	if m == typeset.Identity {
		pg.Content = content
		pg.Links = links
	} else {
		pg.Content = []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: content}}
		for _, l := range links {
			l.Rect = transformRect(m, l.Rect)
			pg.Links = append(pg.Links, l)
		}
	}
	pg.Comments = b.commentMarks(s, m, sect)
	pg.Fields = b.fields(pg, s, m, sect)
	return pg, sect
}

// fields returns the form fields of the slide s on its page, placed by
// m, each widget's Form element under sect, and adds to pg what each
// control prints on the page, under a P element before its Form element.
// At most [typeset.MaxFieldsPerPage] a page and [typeset.MaxFields] a
// document, with a warning past them: a control past them prints its page
// part alone; a field of no size is left out. What each control draws is
// charged to the budget as it is drawn, until the page is handed over; a
// refusal leaves the rest out and stops the conversion, which reports it.
func (b *builder) fields(pg *typeset.Page, s *Slide, m typeset.Matrix, sect *typeset.StructElem) []typeset.Field {
	var out []typeset.Field
	wrap := func(frags []typeset.Fragment) []typeset.Fragment {
		if len(frags) == 0 || m == typeset.Identity {
			return frags
		}
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: frags}}
	}
	charge := func(frags ...[]typeset.Fragment) bool {
		cost := int64(0)
		for _, f := range frags {
			cost += typeset.ContentCost(f)
		}
		if err := b.mem.Charge(cost, "form controls"); err != nil {
			return false
		}
		b.warped += cost
		return true
	}
	for _, sf := range s.Fields {
		if sf.Page != nil {
			page := sf.Page(b.ctx, sf.Box)
			if !charge(page) {
				return out
			}
			p := &typeset.StructElem{Role: "P"}
			if adopted(page, p) {
				sect.Kids = append(sect.Kids, p)
			}
			pg.Content = append(pg.Content, wrap(page)...)
		}
		if sf.Face == nil {
			continue
		}
		if len(out) >= typeset.MaxFieldsPerPage || b.fieldCount >= typeset.MaxFields {
			b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a slide holds more than %d form fields or the presentation more than %d; the rest are left out", typeset.MaxFieldsPerPage, typeset.MaxFields))
			continue
		}
		wr, on, off := sf.Face(b.ctx, sf.Box)
		if !charge(on, off) {
			return out
		}
		r := transformRect(m, wr)
		if !numeric.PositiveFinite(r.Width) || !numeric.PositiveFinite(r.Height) || !numeric.Finite(r.X) || !numeric.Finite(r.Y) {
			continue
		}
		form := &typeset.StructElem{Role: "Form"}
		sect.Kids = append(sect.Kids, form)
		f := sf.Field
		f.Rect, f.Parent, f.Appearance = r, form, wrap(on)
		if f.Kind == typeset.FieldCheckBox || f.Kind == typeset.FieldRadio {
			f.OffAppearance = wrap(off)
		}
		out = append(out, f)
		b.fieldCount++
	}
	return out
}

// adopted makes parent the structure element of the text of frags and
// reports whether any is; their paths stay artifacts.
func adopted(frags []typeset.Fragment, parent *typeset.StructElem) bool {
	found := false
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			v.Parent, found = parent, true
		case *typeset.Group:
			if adopted(v.Content, parent) {
				found = true
			}
		}
	}
	return found
}

// commentMarks returns the comment marks of the slide s on its page,
// placed by m, each a point at its marker's box, moved onto the slide
// when the file places it past an edge, which belongs to an Annot element
// under sect. At most [typeset.MaxCommentMarksPerPage], with a warning
// past them.
func (b *builder) commentMarks(s *Slide, m typeset.Matrix, sect *typeset.StructElem) []typeset.CommentMark {
	var out []typeset.CommentMark
	sw, sh := b.slideSize()
	for _, c := range s.Comments {
		if len(out) >= typeset.MaxCommentMarksPerPage {
			b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a slide holds more than %d comments; the annotations of the rest are left out", typeset.MaxCommentMarksPerPage))
			break
		}
		box := c.At
		box.X = max(0, min(box.X, sw-box.Width))
		box.Y = max(0, min(box.Y, sh-box.Height))
		at := transformRect(m, box)
		if c.Comment == nil || !numeric.PositiveFinite(at.Width) || !numeric.PositiveFinite(at.Height) || !numeric.Finite(at.X) || !numeric.Finite(at.Y) {
			continue
		}
		annot := &typeset.StructElem{Role: "Annot"}
		sect.Kids = append(sect.Kids, annot)
		out = append(out, typeset.CommentMark{Comment: c.Comment, At: at, Parent: annot})
	}
	return out
}

// slideContent draws the slide s, numbered n, w by h, in slide
// coordinates: its background and shapes, its links and its structure
// element.
func (b *builder) slideContent(s *Slide, n int, w, h float64) ([]typeset.Fragment, []typeset.Link, *typeset.StructElem) {
	b.slide, b.number, b.shapes, b.links = s, n, 0, nil
	b.effectPixels = effect.Page{}
	b.effectPixels.Bind(b.ctx)
	b.groupFit = b.groupFits(s.Shapes)
	sect := &typeset.StructElem{Role: "Sect"}
	var out []typeset.Fragment
	area := typeset.Rect{Width: w, Height: h}
	out = append(out, b.fill(&s.Background, area, rectOps(area), shape.FillNorm)...)
	for _, sp := range s.Shapes {
		if err := b.ctx.Err(); err != nil {
			break
		}
		out = append(out, b.shape(sp, typeset.Identity, 0, sect)...)
	}
	return out, b.links, sect
}
