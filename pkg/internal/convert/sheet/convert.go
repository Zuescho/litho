package sheet

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// FallbackWidth and FallbackHeight are the paper, in points, of a sheet
// whose file names none when the conversion names no default paper
// (office.Options.DefaultPage), and of the blank page a book that prints
// no cell prints: ISO 216 A4, the library's default paper and the paper
// LibreOffice falls back on in a locale that names none.
//
// # Corpus evidence
//
//   - litho/ods paper-grid-default-portrait and -landscape: a page layout
//     that names no size prints on 595.3 by 841.89 point pages, landscape
//     or not.
//   - litho/csv paper-table and libreoffice/csv: every CSV file prints on
//     595.3 by 841.89 point pages.
const (
	FallbackWidth  = 210 * 72 / 25.4
	FallbackHeight = 297 * 72 / 25.4
)

// builder holds what one conversion shares.
type builder struct {
	ctx   context.Context
	doc   *Document
	fonts *text.Fonts
	opts  office.Options
	// symbols maps what the symbol cells draw back to their codes.
	symbols  *office.SymbolCodes
	m        *measurer
	lang     string
	formats  map[string]*numfmt.Format
	warnings []typeset.Warning
	warned   map[string]bool
	// fieldCount counts the form fields of the book's pages, against
	// typeset.MaxFields.
	fieldCount int
	// untagged is set once the pages are written without tags: no page
	// keeps its structure.
	untagged bool
	// base is the bottom baseline without a standard row and ascent the
	// Default font's ascent, once baseSet ([builder.bottomBaseline]).
	base, ascent float64
	baseSet      bool
	// traces holds the arrows of the sheets' formula traces, made at the
	// first page of a sheet that has some ([builder.traceArrows]).
	traces *traceIndex
	// links resolves the links into the book once the pages are planned.
	links *sheetLinker
}

// newBuilder returns the builder of one conversion.
func newBuilder(ctx context.Context, doc *Document, fonts *text.Fonts, opts office.Options) *builder {
	b := &builder{
		ctx: ctx, doc: doc, fonts: fonts, opts: opts, symbols: office.NewSymbolCodes(), lang: cmp.Or(doc.Meta.Lang, opts.DefaultLang),
		formats: map[string]*numfmt.Format{}, warned: map[string]bool{},
	}
	b.m = newMeasurer(ctx, fonts, b.lang)
	b.m.fallback = b.fallback()
	return b
}

// fallback returns the font fallback rule of the program the book is
// printed as: Excel's, or LibreOffice's for Calc.
func (b *builder) fallback() text.Fallback {
	if b.doc.ExcelRules {
		return text.FallbackExcel
	}
	return text.FallbackLibreOffice
}

// symbolRule returns the rule a cell of a symbol font draws by: Excel's,
// which Word's stands for, or Calc's.
func (b *builder) symbolRule() symbolfont.Rule {
	if b.doc.ExcelRules {
		return symbolfont.RuleWord
	}
	return symbolfont.RuleLibreOffice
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

// Convert lays doc out as LibreOffice prints a spreadsheet, with the fonts
// of the index fonts, and returns the paged document. It honours
// office.Options: PageWidth and PageHeight and Landscape override every
// sheet's page setup, SinglePageSheets lays each sheet out on one page the
// size of its content, OmitOutline leaves the
// sheet outline out, PrintDate fills the date and time fields of the
// headers and footers, MaxPages caps the pages. It returns ctx's error
// when ctx ends first, typeset.ErrInvalidOptions for options out of range
// or a nil fonts or doc, text.ErrNoFonts for an index without faces, and
// limits.ErrTooManyPages past the page cap, blank pages aside under
// Excel's rules. The output depends on doc, fonts' index and opts alone.
//
// # Pages
//
// The sheets [Printed] selects print, in book order: every sheet that is
// not hidden without a selection. A sheet that does not print still feeds
// the formulas, charts and pivot tables of the sheets that do; a link to
// it is dropped, and the page counts of the headers and footers count the
// pages that print. A sheet prints each of its print areas, else its used
// range (the cells with a value, a fill or a border, and its drawings),
// cut into pages as Calc cuts it. Hidden rows and
// columns take no room. Columns fill a page's width less its margins at
// the print scale, rows its height, the repeated rows and columns taking
// their room from every page after the first; manual breaks start a page
// unless the sheet fits that direction to pages. A fit to pages finds the
// largest whole percent up to 100 at which the sheet fits, by Calc's
// bisection. Under Calc's rules a page of rows and columns that hold no
// value and no drawing is not printed; under Excel's every page up to the
// last that holds something prints, the blank ones too
// ([sheetPlan.lastPrinted]). When those pages of the book pass MaxPages,
// the pages that hold nothing are left out ([sheetPlan.contentPages]),
// with one warning saying how many: the page limit refuses a book for the
// pages that hold something alone. Pages number down then over, or over
// then down, from the sheet's first page number or on from the previous
// sheet, and the page count fields count the pages printed, as Calc
// numbers the pages it prints when it leaves empty ones out.
//
// # Cells
//
// A cell shows its value formatted by its number format, in its font,
// over its fill, inside its borders, a border shared with a neighbour
// drawn once with the heavier line. Text aligns left and values right by
// default; text that does not wrap overflows into the empty cells on the
// side its alignment leaves free and is clipped at the first cell with
// content; a number that does not fit its column shows "###", a General
// one first losing decimals. Rows without a custom height grow to their
// wrapped text. The sheet's conditional formats restyle the cells their
// rules hold for, paint colour scales, draw data bars and the icons of
// icon sets, as Calc does. The grid and the row and column headings print when the
// sheet asks for them, and pictures over the cells their anchors name.
//
// # Pivot tables
//
// A sheet's pivot tables are rebuilt from their source cells before the
// sheet is cut into pages, as Calc rebuilds them when it loads a
// workbook: the area the file saved the output in is emptied, and the
// output written in its place with Calc's captions ("Total Result",
// "(empty)", the field names), its frames and its DataPilot cell styles.
//
// # Not supported
//
// The conditional formatting rules whose formula is not computed are
// left out with a warning; right-to-left sheets are laid out left to
// right with a warning; text rotated by other than a quarter turn starts
// in the cell's corner, an approximation, with a warning; the accounting
// underlines draw as plain ones.
func Convert(ctx context.Context, doc *Document, fonts *text.Fonts, opts office.Options) (*typeset.Document, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if opts.Comments == models.CommentsMargin {
		// LibreOffice prints a spreadsheet unchanged with its comments
		// in the margin (see office.MarginNotes).
		return nil, fmt.Errorf("%w: a spreadsheet prints no comments in the margin", typeset.ErrInvalidOptions)
	}
	if doc == nil || fonts == nil {
		return nil, fmt.Errorf("%w: no document or no font index", typeset.ErrInvalidOptions)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fonts.Len() == 0 {
		return nil, fmt.Errorf("laying the spreadsheet out: %w", text.ErrNoFonts)
	}
	doc = withPrintSetup(doc, opts)
	b := newBuilder(ctx, doc, fonts, opts)
	elems := newElemAccount(limits.BudgetFrom(ctx), doc, opts.Sink)
	doc, err := b.applyFormulas(doc)
	if err != nil {
		return nil, err
	}
	if doc.Computed != nil {
		doc.Computed(doc)
		doc.Computed = nil
	}
	b.doc = doc
	if doc, err = b.applyPivots(doc); err != nil {
		return nil, err
	}
	b.doc = doc
	limit := opts.MaxPages
	if limit <= 0 {
		limit = layout.DefaultMaxPages
	}
	var plans []*sheetPlan
	var pages []*pagePlan
	// starts holds the index in pages of each plan's first page.
	var starts []int
	printed, err := printedSheets(doc, opts)
	if err != nil {
		return nil, err
	}
	// full counts the pages the book prints by its program's rule.
	var full int64
	for i, sh := range doc.Sheets {
		if !printed[i] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sp, err := b.planSheet(i, sh)
		if err != nil {
			return nil, err
		}
		plans = append(plans, sp)
		full += sp.full + int64(len(sp.notes))
		if full > int64(limit) && !doc.ExcelRules {
			return nil, fmt.Errorf("%w: more than %d", limits.ErrTooManyPages, limit)
		}
	}
	sparse := full > int64(limit)
	var held int64
	for _, sp := range plans {
		n, err := b.emitSheet(sp, sparse)
		if err != nil {
			return nil, err
		}
		held += n + int64(len(sp.notes))
		starts = append(starts, len(pages))
		pages = append(pages, sp.pages...)
		if len(pages) > limit {
			return nil, fmt.Errorf("%w: more than %d", limits.ErrTooManyPages, limit)
		}
	}
	if sparse {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the book prints %d pages by Excel's rule, more than %d; the %d that hold nothing are left out", full, limit, full-held))
	}
	// Page numbers: each sheet from its first page number, else on from
	// the previous sheet's last.
	n := 0
	for _, sp := range plans {
		if fp := sp.g.sh.Page.FirstPageNumber; fp > 0 {
			n = fp - 1
		}
		for _, p := range sp.pages {
			n++
			p.number = n
		}
	}
	out := &typeset.Document{
		Metadata:  doc.Meta,
		Structure: &typeset.StructElem{Role: "Document", Lang: b.lang},
	}
	out.Metadata.Lang = b.lang
	if opts.Sink != nil {
		opts.Sink.Expect(max(len(pages), 1))
		floor, err := structFloor(ctx, pages)
		if err != nil {
			return nil, err
		}
		if err := elems.expect(ctx, floor); err != nil {
			return nil, err
		}
	}
	links := &sheetLinker{doc: doc, pages: pages, waiting: map[int][]*typeset.Dest{}}
	b.links, b.untagged = links, elems.untagged
	for k, p := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pg, st, err := b.renderPage(p, k == 0 || pages[k-1].sp != p.sp, len(pages))
		if err != nil {
			return nil, err
		}
		if st != nil {
			if err := elems.add(ctx, st.Kids); err != nil {
				return nil, err
			}
			if elems.untagged && !b.untagged {
				// The pages laid out so far leave memory with their elements.
				b.untagged = true
				out.Structure.Kids = nil
				links.untag()
			}
		}
		if b.untagged {
			st = nil
		}
		links.table(tableOf(st))
		if st != nil {
			out.Structure.Kids = append(out.Structure.Kids, st.Kids...)
		}
		links.resolve(pg)
		if err := b.handOver(out, pg); err != nil {
			return nil, err
		}
	}
	for _, sp := range plans {
		if c := sp.g.cond; c != nil && c.eval != nil && c.eval.exhausted() {
			b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("sheet %s: conditional formats past %d formula steps are not applied", quote(sp.g.sh.Name), maxFormulaCells))
		}
	}
	tables := links.tables
	if len(pages) == 0 {
		// A book that prints no cell prints the first page of its first
		// sheet, the cells its styles paint, with the sheet's header and
		// footer and its outline entry, as LibreOffice does (see
		// blankBookPaper).
		w, h := b.opts.Paper(b.opts.DefaultPage(FallbackWidth, FallbackHeight))
		pg := &typeset.Page{Width: w, Height: h}
		if len(plans) > 0 {
			sp := plans[0]
			pg.Width, pg.Height = sp.width, sp.height
			// The first page of the first sheet prints, with what its
			// styles paint, else its first cell.
			p := sp.first
			if p == nil {
				p = &pagePlan{sp: sp}
			}
			if err := sp.checkRoom(int(math.Round(p.zoom() * 100))); err != nil {
				return nil, err
			}
			p.number = max(sp.g.sh.Page.FirstPageNumber, 1)
			r, st, err := b.renderPage(p, true, 1)
			if err != nil {
				return nil, err
			}
			pg = r
			if !doc.ExcelRules {
				blankBookPaper(pg, w, h)
			}
			tbl := tableOf(st)
			if tbl != nil {
				if err := elems.add(ctx, st.Kids); err != nil {
					return nil, err
				}
				out.Structure.Kids = append(out.Structure.Kids, st.Kids...)
			}
			if !opts.OmitOutline {
				out.Outline = []typeset.Outline{{Title: sp.g.sh.Name, Dest: typeset.Dest{Page: 1, Elem: tbl}}}
			}
		}
		if err := b.handOver(out, pg); err != nil {
			return nil, err
		}
	}
	if !opts.OmitOutline {
		// Every planned page is laid out and kept, in order: pages[k] is
		// page k+1.
		for i, sp := range plans {
			if len(sp.pages) == 0 {
				continue
			}
			// The entry names the sheet's first page that holds an
			// element: a blank page printed before it has none to be the
			// structure destination ISO 14289-2, 8.8 asks of an outline
			// entry. A sheet none of whose pages holds one keeps its
			// first page.
			k := starts[i]
			for j := k; j < k+len(sp.pages) && j < len(tables); j++ {
				if tables[j] != nil {
					k = j
					break
				}
			}
			out.Outline = append(out.Outline, typeset.Outline{Title: sp.g.sh.Name, Dest: typeset.Dest{Page: k + 1, Elem: tables[k]}})
		}
	}
	out.Warnings = b.warnings
	return out, nil
}

// withPrintSetup returns doc with what opts prints of every sheet in place of
// what the sheet asks: its repeated rows, its grid lines and its headings. It
// returns doc itself when opts leaves them all to the sheets.
func withPrintSetup(doc *Document, opts office.Options) *Document {
	if opts.RepeatRows <= 0 && opts.GridLines == nil && opts.Headings == nil {
		return doc
	}
	set := *doc
	set.Sheets = make([]*Sheet, len(doc.Sheets))
	for i, sh := range doc.Sheets {
		s := *sh
		if opts.RepeatRows > 0 {
			s.Page.RepeatRows = &Range{LastRow: min(opts.RepeatRows, maxRows) - 1}
		}
		if opts.GridLines != nil {
			s.Page.GridLines = *opts.GridLines
		}
		if opts.Headings != nil {
			s.Page.Headings = *opts.Headings
		}
		set.Sheets[i] = &s
	}
	return &set
}

// blankBookPaper sets the size of the page pg a book that prints no cell
// prints to w by h, the conversion's default paper, its content left where
// the sheet's own paper put it from the top left corner: Calc lays that
// page out on the sheet's page style and prints it on the default paper.
// Excel prints no page for such a book, so a workbook read from XLSX
// keeps its sheet's paper.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf121716_EvenHeaderFooter.ods, two sheets
//     without a cell, the first on a Letter page style, prints one A4
//     page with the Letter page's header and footer.
//   - probe, ods: the same book with a 15 by 20 cm page style prints one
//     A4 page, its footer 2 cm above the bottom of the 20 cm page.
func blankBookPaper(pg *typeset.Page, w, h float64) {
	pg.Width, pg.Height = w, h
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
	limits.BudgetFrom(b.ctx).Release(typeset.TextHeld(pg))
	return nil
}

// tableOf returns the element an outline entry or a link into a page
// names as its structure destination (ISO 32000-2, 12.3.2.3; ISO 14289-2,
// 8.8): the Table element among the kids of the page's structure root st,
// else, on a page that prints only drawings, its first Figure, that of a
// drawing carrying a link inside its Link element included; nil for none.
func tableOf(st *typeset.StructElem) *typeset.StructElem {
	if st == nil {
		return nil
	}
	for _, k := range st.Kids {
		if k.Role == "Table" {
			return k
		}
	}
	for _, k := range st.Kids {
		if k.Role == "Figure" {
			return k
		}
		if k.Role == "Link" {
			for _, f := range k.Kids {
				if f.Role == "Figure" {
					return f
				}
			}
		}
	}
	return nil
}

// paper returns the page size of a sheet: its own, as Excel prints it
// under Excel's rules ([excelPaper]), or the options' paper in its own
// orientation, turned to landscape when the options ask
// (office.Options.Paper). A paper the options give is the caller's size
// and is kept as given.
func (b *builder) paper(sh *Sheet) (float64, float64) {
	w, h := sh.Page.Width, sh.Page.Height
	switch {
	case !numeric.Positive(w) || !numeric.Positive(h):
		w, h = b.opts.DefaultPage(FallbackWidth, FallbackHeight)
	case b.doc.ExcelRules:
		w, h = excelPaper(w), excelPaper(h)
	}
	w, h = b.opts.Paper(w, h)
	return min(w, office.MaxPageSide), min(h, office.MaxPageSide)
}

// excelPaper returns a paper side of v points as Excel prints it: in whole
// printer pixels, the nearest. ECMA-376 Part 1, 18.3.1.63 names a paper by
// its code; the rounding is Excel's, measured.
//
// # Corpus evidence
//
//   - litho/xlsx: the paper-grid references print A4 on 595.32 by 841.92
//     points (4,961 by 7,016 pixels, 210 by 297 mm being 4,960.6 by
//     7,015.7), A5 on 419.52 by 595.32, A3 on 1,190.52 by 841.92, JIS B5
//     on 515.88 by 728.52; headers_footers_codes fits 48 rows of 121
//     pixels on its A4 page with 1-inch margins, 5,808 of the 5,816
//     pixels left, where 841.89 points would leave 5,815.75.
func excelPaper(v float64) float64 {
	return math.Round(v/excelPixel) * excelPixel
}

// excelCentring is how much further up and left than the middle of its
// area Excel centres a page's cells (ECMA-376 Part 1, 18.3.1.70
// horizontalCentered and verticalCentered): it centres the cells and the
// grid line that closes them, [excelGridLine] more, in the area less the
// grid line's room ([sheetPlan.docArea]), at any print scale.
//
// # Corpus evidence
//
//   - probe, xlsx: five A4 sheets of six rows of Calibri 11, centred both
//     ways, down, across, both ways with grid lines and not at all, print
//     their text 1.00 point higher and 0.97 left of the middle of their
//     areas in Excel for the web where centred.
//   - litho/xlsx: margins_centering centres its rows 1 point higher than
//     the middle of the area.
const excelCentring = excelGridLine

// excelMargin returns a page margin of v points as Excel prints it: in
// whole printer pixels, the nearest, so that rows filling the room the
// margins leave to the pixel all print on the page. ECMA-376 Part 1,
// 18.3.1.62 gives the margins in inches; the rounding is Excel's,
// measured.
//
// # Corpus evidence
//
//   - probe, xlsx: three A4 sheets of Calibri 11 rows whose margins leave
//     36 rows of 121 printer pixels and 7, 8 and 9 pixels more, the bottom
//     margin written to a millionth of an inch, print 35, 36 and 36 rows
//     a page in Excel for the web: 36 rows and the grid line's 8 pixels
//     fill the second sheet's room exactly.
func excelMargin(v float64) float64 {
	return math.Round(v/excelPixel) * excelPixel
}

// planSheet returns how the sheet sh prints. The builder's context stops
// it.
func (b *builder) planSheet(i int, sh *Sheet) (*sheetPlan, error) {
	g := newGrid(b.ctx, b.doc, sh)
	if g.largeMerges > 0 {
		b.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("sheet %s merges more than %d cells into one; such a merge is drawn as its first cell", quote(sh.Name), maxMergeCells))
	}
	g.need, g.overflowBudget = b.textNeed(g), maxOverflowCells
	if g.cond != nil && !b.opts.PrintDate.IsZero() {
		g.cond.setToday(b.opts.PrintDate)
	}
	sp := &sheetPlan{g: g, idx: i, zoom: 1, single: b.opts.SinglePageSheets, repeatRows: b.opts.RepeatRows, scale: sh.Page.Scale, fitW: sh.Page.FitWidth, fitH: sh.Page.FitHeight}
	if fit := b.opts.FitToPages; fit != (office.PageFit{}) {
		sp.scale, sp.fitW, sp.fitH, sp.fitted = 0, fit.Wide, fit.Tall, true
	}
	margin := sh.Page.Margin
	if !sp.single {
		// Those of a page the size of its content are added to it below.
		margin, sp.asked = b.opts.Margins.Apply(margin), b.opts.Margins.Set
	}
	if b.doc.ExcelRules && sh.Page.Headings {
		g.headW, g.headH = b.excelHeadings(g, sp.single)
	}
	sp.width, sp.height = b.paper(sh)
	for k, m := range margin {
		sp.margin[k] = min(max(m, 0), maxSide)
		if b.doc.ExcelRules {
			sp.margin[k] = excelMargin(sp.margin[k])
		}
	}
	// Margins of the file that leave no room shrink to leave one point;
	// those the caller asks for fail the conversion ([sheetPlan.checkRoom]).
	if !sp.asked[css.Left] && !sp.asked[css.Right] && sp.margin[css.Left]+sp.margin[css.Right] >= sp.width-1 {
		sp.margin[css.Left], sp.margin[css.Right] = 0, 0
	}
	if !sp.asked[css.Top] && !sp.asked[css.Bottom] && sp.margin[css.Top]+sp.margin[css.Bottom] >= sp.height-1 {
		sp.margin[css.Top], sp.margin[css.Bottom] = 0, 0
	}
	if !sp.single {
		b.growMargins(sp)
		g.colCap = sp.columnCap()
	}
	if err := b.optimalHeights(g); err != nil {
		return nil, err
	}
	if n, why := unevaluated(g); n > 0 {
		b.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("sheet %s: %d conditional formatting rules are not applied (%s)", quote(sh.Name), n, strings.Join(why, ", ")))
	}
	if err := sp.plan(b.ctx); err != nil {
		return nil, err
	}
	if sp.fitted && sp.unfit() {
		b.warn(warn.PageSetupUnsupported, warn.Approximated, fmt.Sprintf("sheet %s prints on more pages than the fit asked for: it needs less than the smallest scale, %d%%", quote(sh.Name), minZoom))
	}
	if sp.single {
		if _, err := sp.emit(b.ctx, false); err != nil {
			return nil, err
		}
		if len(sp.pages) > 0 {
			// LibreOffice's SinglePageSheets export sizes the page to the
			// printed cells alone, without the file's margins, header or
			// footer. The margins the caller asks for go around the cells.
			sp.pages = sp.pages[:1]
			limit := b.opts.FittedPageLimit()
			if sp.cutSingle(limit) {
				b.warnings = append(b.warnings, office.SinglePageCut(limit))
			}
			if err := sp.growSingle(b.opts.Margins.Apply([4]float64{}), limit); err != nil {
				return nil, err
			}
		}
		sp.full = int64(len(sp.pages))
	}
	if err := b.notePages(sp); err != nil {
		return nil, err
	}
	return sp, nil
}

// emitSheet makes the pages of the sheet of sp ([sheetPlan.emit]),
// reporting cells past [maxSheetPages] left out, and returns how many of
// the pages its program prints hold something. A sheet on one page keeps
// the page [builder.planSheet] made.
func (b *builder) emitSheet(sp *sheetPlan, sparse bool) (int64, error) {
	if sp.single {
		return sp.full, nil
	}
	held, err := sp.emit(b.ctx, sparse)
	if err != nil {
		return 0, err
	}
	if sp.capped {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("sheet %s has more than %d pages; the rest are left out", quote(sp.g.sh.Name), maxSheetPages))
	}
	return held, nil
}

// renderPage draws the page p, first reporting the first page of its
// sheet, total the document's page count.
func (b *builder) renderPage(p *pagePlan, first bool, total int) (*typeset.Page, *typeset.StructElem, error) {
	sp := p.sp
	if p.notes != nil {
		pg := &typeset.Page{Width: sp.width, Height: sp.height}
		pg.Content = append(b.margins(p, first, p.number, total, sp.width, sp.height), p.notes.Content...)
		var st *typeset.StructElem
		if p.noteTags != nil {
			st = &typeset.StructElem{Kids: []*typeset.StructElem{p.noteTags}}
		}
		return pg, st, nil
	}
	pb := &pageBuilder{builder: b, g: sp.g, p: p}
	frags, links, st, err := pb.build()
	if err != nil {
		return nil, nil, err
	}
	z := p.zoom()
	ox, oy := cellsOrigin(p, pb.dataW, pb.dataH)
	pg := &typeset.Page{Width: sp.width, Height: sp.height, Fitted: sp.single}
	if !sp.single {
		pg.Content = append(pg.Content, b.margins(p, first, p.number, total, sp.width, sp.height)...)
	}
	grow := 0.0
	clipW, clipH := pb.dataW, pb.dataH
	if !sp.g.doc.ExcelRules {
		grow = pb.borderOverhang()
		clipW, clipH = clipW+2*grow, clipH+2*grow
	} else if numeric.Positive(z) {
		// Excel's clip holds the band of the rule that closes the last
		// column and row, in the grid line's room ([excelGridLine]).
		clipW, clipH = clipW+excelGridLine/z, clipH+excelGridLine/z
	}
	pg.Content = append(pg.Content, &typeset.Group{
		Transform: typeset.Matrix{A: z, D: z, E: ox, F: oy},
		Clip:      &typeset.Path{Ops: rectOps(-grow, -grow, clipW, clipH), Fill: &typeset.Fill{}},
		Opacity:   1,
		Content:   frags,
	})
	for _, l := range links {
		l.Rect = typeset.Rect{X: float64(l.Rect.X*z) + ox, Y: float64(l.Rect.Y*z) + oy, Width: l.Rect.Width * z, Height: l.Rect.Height * z}
		pg.Links = append(pg.Links, l)
	}
	pg.Comments = placeMarks(pb.marks, z, ox, oy, sp.g.mirrored())
	pg.Fields = placeFields(pb.fields, z, ox, oy)
	return pg, st, nil
}

// cellsOrigin returns where the cells of the page p start, in page
// points from the paper's top-left corner, for cells of dataW by dataH
// sheet points, headings included: the top-left margin corner, moved by
// the header's room under Calc's rules and by the centring the page
// setup asks.
func cellsOrigin(p *pagePlan, dataW, dataH float64) (ox, oy float64) {
	sp := p.sp
	ps := &sp.g.sh.Page
	z := p.zoom()
	areaW := sp.width - sp.margin[css.Left] - sp.margin[css.Right]
	areaH := sp.height - sp.margin[css.Top] - sp.margin[css.Bottom]
	ox, oy = sp.margin[css.Left], sp.margin[css.Top]
	// The header's and the footer's room in the margins shrinks with the
	// print scale, as Calc adds their height in zoomed units to the page
	// margins (ScPrintFunc::GetDocPageSize): the cells start that much
	// higher, and the room below them grows as much. Excel keeps the
	// margins whole (sheetPlan.docArea).
	hf := &sp.g.sh.HeaderFooter
	if z != 1 && !sp.single && !sp.g.doc.ExcelRules {
		if !sp.asked[css.Top] && headerShown(hf, false) && ps.HeaderTop >= 0 && ps.HeaderTop < sp.margin[css.Top] {
			shrink := float64((sp.margin[css.Top] - ps.HeaderTop) * (1 - z))
			oy -= shrink
			areaH += shrink
		}
		if !sp.asked[css.Bottom] && headerShown(hf, true) && ps.FooterBottom >= 0 && ps.FooterBottom < sp.margin[css.Bottom] {
			areaH += float64((sp.margin[css.Bottom] - ps.FooterBottom) * (1 - z))
		}
	}
	if sp.asked[css.Top] {
		_, top := sp.band(css.Top, z)
		oy += top - sp.margin[css.Top]
		areaH -= top - sp.margin[css.Top]
	}
	if sp.asked[css.Bottom] {
		_, bottom := sp.band(css.Bottom, z)
		areaH -= bottom - sp.margin[css.Bottom]
	}
	// Excel centres the cells with the grid line that closes them in the
	// area less the grid line's room ([excelCentring]).
	centring := 0.0
	if sp.g.doc.ExcelRules {
		centring = excelCentring
	}
	switch {
	case ps.CenterHorizontally:
		ox += float64((areaW-float64(dataW*z))/2) - centring
	case sp.g.mirrored():
		// The columns run from the area's right edge ([grid.mirrored]).
		ox += areaW - float64(dataW*z)
	}
	if ps.CenterVertically {
		oy += float64((areaH-float64(dataH*z))/2) - centring
	}
	if !sp.single && !sp.g.doc.ExcelRules {
		ox, oy = calcOrigin(ox, z), calcOrigin(oy, z)
	}
	return ox, oy
}

// calcOrigin returns where Calc starts a page's cells, v page points from
// the paper's edge at zoom z: Calc adds the margin and the header's room in
// twips, unzoomed, and truncates the sum to whole 1/100 mm
// (ScPrintFunc::PrintPage, nStartX and nStartY, sc/source/ui/view
// printfun.cxx), as it truncates the rows and columns ([calcPrinted]).
//
// # Corpus evidence
//
//   - probe, ods: margins of 17.77 points (355 twips) and of 1.2345 cm
//     (700 twips) under a header of 0.777 cm (441 twips), converted by
//     Gotenberg 9.4.1, start the cells at 626, 1,234 and 2,012 hundredths
//     of a millimetre from the paper's edge (their border line one
//     hundredth further out): the twips' sums truncated, where the
//     lengths read straight in hundredths would start them at 627 and
//     1,235.
func calcOrigin(v, z float64) float64 {
	if !numeric.Positive(v) || !numeric.Positive(z) {
		return v
	}
	return float64(z * math.Floor(v/z*2540/72+1e-6) * 72 / 2540)
}

// borderOverhang returns how far the page's cell borders reach past the
// edges of its cells: each line's ends and half its width. Calc draws a
// border on the edge of the printed cells whole, its outer half too, so
// the page's clip grows that far.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/pivot-table-median.ods and
//     sc/tdf124651_simplePivotTable.ods print the 2-point frame of their
//     pivot tables on the first and last row's edge, both halves of the
//     line.
func (b *pageBuilder) borderOverhang() float64 {
	reach := 0.0
	for _, f := range b.borderPaths {
		p, ok := f.(*typeset.Path)
		if !ok || p.Stroke == nil || !numeric.Finite(p.Stroke.Width) || len(p.Ops) == 0 {
			continue
		}
		half := min(max(p.Stroke.Width, 0), maxBorderWidth) / 2
		x0, y0 := p.Ops[0].P[0].X, p.Ops[0].P[0].Y
		x1, y1 := x0, y0
		for _, op := range p.Ops {
			x0, x1 = min(x0, op.P[0].X), max(x1, op.P[0].X)
			y0, y1 = min(y0, op.P[0].Y), max(y1, op.P[0].Y)
		}
		// A straight line's width spreads across it alone: its ends
		// already reach past the corners as far as it is drawn.
		hx, hy := half, half
		if y0 == y1 {
			hx = 0
		}
		if x0 == x1 {
			hy = 0
		}
		reach = max(reach, hx-x0, hy-y0, x1+hx-b.dataW, y1+hy-b.dataH)
	}
	if !numeric.Finite(reach) {
		return 0
	}
	return min(reach, maxBorderWidth)
}
