package layout

import (
	"context"
	"fmt"
	"math"
	"sort"

	gofont "github.com/go-text/typesetting/font"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// eps absorbs the rounding of float sums when comparing positions.
const eps = 1e-6

// pendingWarning is a warning whose page is known once the layout ends:
// y is the flow position it lands at, negative for none.
type pendingWarning struct {
	code   warn.Code
	effect warn.Effect
	msg    string
	y      float64
	// once marks a warning recorded once a document ([engine.warnOnce],
	// a missing glyph), which a layout done again does not record again.
	once bool
}

// engine is the state of one [Layout] call. It is never shared between
// goroutines.
type engine struct {
	// ctx is the context of the [Layout] call, which the engine does not
	// outlive.
	ctx   context.Context
	fonts *text.Fonts
	opts  Options
	// pageW and pageH are the page area's size.
	pageW, pageH float64
	maxPages     int
	err          error
	warnings     []pendingWarning
	warned       map[string]bool
	boxes        int
	relayouts    int
	// ticks counts the boxes generated and laid out, for the context
	// check of [engine.tick].
	ticks int
	// seenPage is the highest page index the layout reached, for the
	// per-page context check.
	seenPage int
	// noPaginate counts the monolithic layouts in progress: inside one,
	// nothing moves to a next page.
	noPaginate int
	// floatCut ends the first page of the rows of the breaking float of
	// css.Office.WordAnchor being laid out ([engine.layoutWordFloat])
	// above that page's area bottom; its wrapper is nil otherwise.
	floatCut floatCut
	images   map[string]*Picture
	metrics  map[spaceKey]text.Metrics
	// fallbacks holds the font fallback rule of each style, under
	// LibreOffice's rule, nil before the first.
	fallbacks map[*css.Style]text.Fallback
	spaces    map[spaceKey]float64
	// hyphens caches the mark a hyphenated line ends with, by the style
	// and language of its soft hyphen.
	hyphens map[spaceKey]*hyphenMark
	// auto is the state of automatic hyphenation, nil until a word first
	// overflows a line under hyphens: auto ([engine.autoHyphen]).
	auto *autoHyphens
	// hyphenSteps counts the characters automatic hyphenation reads to
	// find the words around the lines' overflows: the work it costs,
	// which tests bound.
	hyphenSteps int
	// splitSteps counts the line boxes and boxes that the breaks of rows
	// whose cells hold tables read and move ([splitIndex]): the work they
	// cost, which tests bound.
	splitSteps int
	// paraMarks caches the space Word writes for a paragraph mark, by style
	// and language ([engine.markSpace]).
	paraMarks map[spaceKey]*typeset.Text
	// emMarks caches the emphasis mark of the text of a style and language.
	emMarks map[spaceKey]*emphasisMark
	// balance is the block whose lines text-wrap: balance narrows, while
	// it is laid out.
	balance balanceState
	// pretty is the block whose last lines text-wrap: pretty breaks
	// again, while it is laid out.
	pretty  prettyState
	missing map[rune]bool
	// firstLines holds the first formatted line of each inline formatting
	// context a ::first-line styles, by its block container, and cloneOf
	// the box each box of those lines stands for (firstline.go); nil
	// until one is built.
	firstLines map[*box]*firstLine
	cloneOf    map[*box]*box
	// outlines caches the parsed faces whose glyph outlines a text clip,
	// an underline that skips ink or an initial letter reads; letters the
	// styles of the initial letters, sized for their paragraphs
	// (initialletter.go).
	outlines map[*typeset.Face]*gofont.Face
	// palettes holds the text stack's form of each font-palette met, so
	// the runs of one value share one palette.
	palettes map[*css.FontPalette]*text.Palette
	letters  map[*box]*css.Style
	// dropLines holds the lines a Writer drop cap spans when its
	// paragraph has fewer lines than it asks ([engine.fitDropCaps]).
	dropLines map[*box]int

	root    *typeset.StructElem
	rootBox *box
	// pageFrags counts the fragments of every page as they are assembled.
	pageFrags []int
	// geom is where the pages cut the flow.
	geom geometry
	// turn is the vertical principal writing mode of a document whose
	// flow is laid out on turned pages (turn.go), HorizontalTB for one
	// laid out on the paper.
	turn css.WritingMode
	// rtlRoot reports a root laid out right to left, whose first page is
	// a left page.
	rtlRoot bool
	// flexPasses counts the layouts made to measure flex items, against
	// [maxFlexPasses].
	flexPasses int
	// marks are the page names and blank pages the forced breaks decided,
	// by page index (CSS Page 3, 4.1 and 4.2.3).
	marks []pageMark
	// groups are the page groups the layout has started, in the order
	// their boxes were laid out (CSS GCPM 3, 3.2).
	groups []pageGroup
	// clamp counts the lines of the line clamp container being laid out,
	// nil outside one (CSS Overflow 4, 6).
	clamp *clampState
	// leaders are the strings of the leaders laid out, by box.
	leaders map[*box]*leaderInfo
	// decimals caches the decimal separator of each language, for decimal
	// tab stops.
	decimals map[string]rune
	// foot is the footnotes' state, nil for a document without any.
	foot *footState
	// balancePasses counts the layouts balancing columns took, against
	// [maxBalanceLayouts].
	balancePasses int
	// anchorsFound are the anchors of the finished layout, which the
	// links resolve against.
	anchorsFound map[string]typeset.Dest
	// cols is the fragmentation context of the column set being laid out,
	// nil outside columns: the page queries answer for its columns.
	cols *colCtx
	// clips are the cloned edges of the boxes being laid out in columns,
	// or on pages under the browser rules ([engine.enterClone]), innermost
	// last.
	clips []cloneClip
	// wraps are the rectangles the wrapped page-anchored boxes took in the
	// previous pass, which the root's formatting context starts with
	// (framewrap.go).
	wraps []wrapSeed
	// frozen holds, by node, where the previous pass placed the floats of
	// css.Office.WordAnchor it seeded: they land there again
	// (wordanchor.go).
	frozen map[*Node]wrapSeed
	// chains maps the links of the chains of linked boxes to what each
	// paints (chain.go).
	chains map[*Node]*chainLink
	// chained are the boxes of the links that paint content.
	chained []chainBox
	// mem is the conversion's memory budget, nil for none; held is what
	// this engine charged it, released when the layout drops the engine.
	mem  *limits.Budget
	held int64
	// drawn is the part of held charged for the display list
	// (drawcost.go); pending what the painter emitted since its last
	// charge.
	drawn, pending int64
	// copied is what the copies the assembly of the pages made since its
	// last charge hold (drawcost.go).
	copied int64
	// owed is what the engine took over of the charges of the vector
	// pictures it placed (Picture.Held), each put back on release; taken
	// is the part of drawn it covers and handover the part the display
	// list has yet to count (drawcost.go).
	owed            []heldCharge
	taken, handover int64
	// shared holds the styles of the boxes the engine makes of its own
	// and what it charged for the styles its boxes hold (share.go).
	shared sharedStyles
	// turned maps a style to the copy of it the boxes inside an
	// orthogonal flow hold, its physical sides turned into the flow's
	// (writing.go), and each copy to itself.
	turned map[turnKey]*css.Style
	// reshaped counts the inline contents shaped again after their
	// release (release.go).
	reshaped int
	// filterPixels counts the pixels of the filtered elements drawn on
	// each page, against effect.MaxPagePixels; a fixed box's, repeated on
	// every page, count under -1.
	filterPixels map[int]*effect.Page
	// backdrops reports a document with a backdrop filter to draw; then
	// backdropLevels are the groups the display list is distributed or
	// flattened through, backdropPage the page a fixed box is repeated
	// on, backdropGround the canvas of a page in flow coordinates and
	// backdropCount the backdrop filters drawn on each page
	// (backdrop.go).
	backdrops      bool
	backdropLevels []backdropLevel
	// filters reports a document with a filtered element: the walk keeps
	// its levels too, which say what part of a filtered element's content
	// its page shows ([engine.filterWindow]).
	filters bool
	// anyBackdropFilter is 1 when the document's box tree holds a
	// backdrop filter, -1 when it holds none, 0 before it is known.
	anyBackdropFilter int8
	backdropPage      int
	backdropGround    func(page int) []typeset.Fragment
	backdropCount     map[int]int
	// anchors indexes the anchors of the layout, nil until a box anchored
	// to one is laid out; anchorBase holds the style each such box was
	// generated with, which its position options start from
	// (anchorpos.go).
	anchorIdx  *anchorIndex
	anchorBase map[*box]*css.Style
	// choices holds the position option each anchored box took, by its
	// generation order ([Result.PositionChoices]).
	choices map[int]int
	// options holds the position option each anchored box that took an
	// entry of its fallbacks took, by its node ([Result.PositionOptions]).
	options map[*Node]PositionOption
	// fitH is the height of the content of the first page under
	// [Options.FitFirstPage], set as the pages are assembled: the page
	// box the footnote area's links and anchors are placed on is the one
	// trimmed to it ([engine.assembledBox]).
	fitH float64
	// aligned is the root box laid out, from which the content of each
	// page aligned by [PageBox.AlignContent] is measured, and shifts the
	// measured shifts by page ([engine.pageAlignShift]).
	aligned *box
	shifts  map[int]float64
	// fixedH, when positive, is the height of the page area the fixed
	// boxes are laid out in: the first page's content under
	// [Options.FitFirstPage] ([engine.fitFixed]).
	fixedH float64
	// embeds maps the structure element of each replaced box of an
	// embedded document to its depth in the structure tree, or to -1 once
	// the painter hung the document's structure from it, which a second
	// paint does not hang again ([painter.embedded]); nil for none.
	embeds map[*typeset.StructElem]int
	// frameLeaves holds the group each frame's document paints as
	// ([painter.embedded]), so that a frame left out under too many groups
	// is named as one ([engine.fitLeaf]); nil for none.
	frameLeaves map[typeset.Fragment]bool
	// vectorLinks holds the Link elements made for the links of each
	// vector picture's box, so that a second paint tags its links in the
	// same elements ([painter.vectorLinks]); nil for none.
	vectorLinks map[*box][]*typeset.StructElem
}

// charge charges the conversion's budget n bytes for what, failing the
// layout when the budget refuses them.
func (e *engine) charge(n int64, what string) {
	if err := e.mem.Charge(n, what); err != nil {
		e.fail(fmt.Errorf("laying out: %w", err))
		return
	}
	e.held += n
}

// shape shapes runs and holds the paragraph's shaped items past those its
// characters pay for in the engine's own charge, which [engine.release]
// gives back with the rest.
func (e *engine) shape(runs []text.ParagraphRun, opts text.ParagraphOptions) (*text.Paragraph, text.Report, error) {
	p, rep, err := e.fonts.Shape(e.ctx, runs, opts)
	if err != nil {
		return nil, rep, err
	}
	e.held += p.TakeCharge()
	return p, rep, nil
}

// release gives back what the engine charged: its boxes are garbage once
// the layout drops it.
func (e *engine) release() {
	if e == nil {
		return
	}
	e.mem.Release(e.held - e.taken)
	e.held, e.taken, e.handover = 0, 0, 0
	for _, o := range e.owed {
		o.from.Add(o.n)
	}
	e.owed = nil
}

// fail records the first error; the layout unwinds once it is set.
func (e *engine) fail(err error) {
	if e.err == nil {
		e.err = err
	}
}

// shapeFailed settles an error of shaping the text a construct draws of
// its own, what (a list marker, a clamp's ellipsis, a tab leader): one
// that ends the conversion (see limits.Stops) fails the layout, any other
// leaves the text out with a warning at flow position y.
func (e *engine) shapeFailed(err error, what string, y float64) {
	if limits.Stops(err) {
		e.fail(fmt.Errorf("shaping %s: %w", what, err))
		return
	}
	e.warnOnce(warn.TextNotLaidOut, warn.Omitted, fmt.Sprintf("a %s is not drawn: %v", what, err), y)
}

// warn records a warning of the given effect at flow position y, negative
// for none.
func (e *engine) warn(code warn.Code, effect warn.Effect, msg string, y float64) {
	e.warnings = append(e.warnings, pendingWarning{code: code, effect: effect, msg: msg, y: y})
}

// warnOnce records a warning the first time its code, effect and message
// are met.
func (e *engine) warnOnce(code warn.Code, effect warn.Effect, msg string, y float64) {
	key := code.String() + "\x00" + effect.String() + "\x00" + msg
	if e.warned[key] {
		return
	}
	e.warned[key] = true
	e.warnings = append(e.warnings, pendingWarning{code: code, effect: effect, msg: msg, y: y, once: true})
}

// rollbackWarnings drops the warnings recorded since the n-th, which the
// layout about to be done again records again, and keeps the ones
// recorded once a document, which it does not: a warning is the same
// whether its content is laid out once or again.
func (e *engine) rollbackWarnings(n int) {
	kept := e.warnings[:n]
	for _, w := range e.warnings[n:] {
		if w.once {
			kept = append(kept, w)
		}
	}
	e.warnings = kept
}

// relayout reports whether one more layout pass fits the budget, counting
// it, and warns the first time it does not.
func (e *engine) relayout(y float64) bool {
	if e.relayouts >= maxRelayouts {
		e.warnOnce(warn.LimitReached, warn.Approximated, fmt.Sprintf("more than %d extra layout passes: later boxes keep their first layout", maxRelayouts), y)
		return false
	}
	e.relayouts++
	return true
}

// tick counts one box generated or laid out and checks the context every
// [ctxCheckEvery] of them.
func (e *engine) tick() {
	e.ticks++
	if e.ticks%ctxCheckEvery != 0 || e.err != nil {
		return
	}
	if err := e.ctx.Err(); err != nil {
		e.fail(fmt.Errorf("laying out: %w", err))
	}
}

// paginating reports whether placement honours page breaks.
func (e *engine) paginating() bool { return e.noPaginate == 0 }

// pageOf returns the 0-based page index of flow position y.
func (e *engine) pageOf(y float64) int {
	if e.cols != nil {
		return e.cols.of(y)
	}
	if y <= 0 {
		return 0
	}
	if g := &e.geom; g.varies() {
		for g.tops[len(g.tops)-1] <= y+eps {
			if !g.grow() {
				break
			}
		}
		if last := g.tops[len(g.tops)-1]; last <= y+eps {
			// Past the page cap: the pages beyond are as tall as the first.
			return len(g.boxes) + int(min((y+eps-last)/e.pageH, math.MaxInt32/2))
		}
		return sort.SearchFloat64s(g.tops, y+eps+1e-9) - 1
	}
	p := math.Floor((y + eps) / e.pageH)
	if p > float64(math.MaxInt32) {
		return math.MaxInt32
	}
	return int(p) // fits int: at most MaxInt32, checked above
}

// pageTop returns the flow position of the top of page p.
func (e *engine) pageTop(p int) float64 {
	if e.cols != nil {
		return e.cols.top(p)
	}
	if g := &e.geom; g.varies() {
		for p >= len(g.tops) {
			if !g.grow() {
				break
			}
		}
		if p < len(g.tops) {
			return g.tops[max(p, 0)]
		}
		last := len(g.tops) - 1
		return g.tops[last] + float64(float64(p-last)*e.pageH)
	}
	return float64(p) * e.pageH
}

// atPageTop reports whether y is the top of a page.
func (e *engine) atPageTop(y float64) bool {
	return math.Abs(y-e.pageTop(e.pageOf(y))) < 1e-4
}

// nextPage returns the top of the page after the one y lies on.
func (e *engine) nextPage(y float64) float64 { return e.pageTop(e.pageOf(y) + 1) }

// reach records that the layout reached flow position y, failing past the
// page cap and checking the context once per new page.
func (e *engine) reach(y float64) {
	if e.err != nil {
		return
	}
	if e.cols != nil {
		e.cols.reach(y)
		return
	}
	p := e.pageOf(y)
	if p >= e.maxPages {
		e.fail(fmt.Errorf("%w: more than %d", limits.ErrTooManyPages, e.maxPages))
		return
	}
	if p > e.seenPage {
		e.seenPage = p
		if err := e.ctx.Err(); err != nil {
			e.fail(fmt.Errorf("laying out: %w", err))
		}
	}
}

// fit returns where a monolithic piece of height h whose top would be at y
// lands: y itself, or the top of the next page when the piece would
// straddle a page cut and starts below a page top (CSS Fragmentation 3,
// 4.1). A piece taller than a page lands at a page top and overflows onto
// the pages after it, sliced at each cut as Chromium paints monolithic
// overflow; the content after it follows its full height. In columns, a
// column top in a row the page cuts below other content is no such page
// top: a piece taller than the column lands on the next row
// ([colCtx.rowAfter]).
func (e *engine) fit(y, h float64) float64 {
	if !e.paginating() || h <= 0 {
		return y
	}
	if e.cols == nil && e.pageClones() {
		y = e.clonedFit(y, h)
		e.reach(y + h - metricSlack)
		return y
	}
	if e.pageOf(y) != e.pageOf(y+h-metricSlack) {
		if !e.atPageTop(y) {
			y = e.nextPage(y)
		}
		if e.cols != nil {
			// The top of a column of a row the page cuts below other
			// content is no fresh start: a piece taller than the column
			// moves to the next row's taller columns ([colCtx.rowAfter]).
			y = e.cols.rowAfter(y, h)
		}
	}
	e.reach(y + h - metricSlack)
	return y
}

// fitWhole returns where a monolithic piece of height h whose top would
// be at y lands, as [engine.fit] does; in columns, a piece that reaches
// past the end of the column it lands in overflows that column whole
// ([colCtx.overflow]).
func (e *engine) fitWhole(y, h float64) float64 {
	y = e.fit(y, h)
	e.overflowColumn(y, h)
	return y
}

// overflowColumn records, in columns, a monolithic piece of height h at y
// that reaches past the end of its column ([colCtx.overflow]).
func (e *engine) overflowColumn(y, h float64) {
	if e.cols != nil && e.paginating() && h > 0 {
		e.cols.overflow(y, y+h)
	}
}

// clamp returns v bounded to [-maxLength, maxLength], 0 when it is not
// finite.
func clamp(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return min(max(v, -maxLength), maxLength)
}

// resolve returns the used value of a length, a percentage or a
// calculation of both d against ref, 0 for any other kind.
func resolve(d css.Dimension, ref float64) float64 {
	switch d.Kind { //nolint:exhaustive // the other kinds have no length
	case css.Points:
		if d.SizeCalc() {
			return clamp(d.Resolve(clamp(ref)))
		}
		return clamp(d.Value)
	case css.Percent:
		return clamp(d.Value * ref)
	case css.Calc:
		return clamp(d.Resolve(clamp(ref)))
	}
	return 0
}

// colorOf converts a computed colour, reporting false for one that paints
// nothing.
func colorOf(c css.Color) (typeset.Color, bool) {
	cl := func(v float64) float64 { return min(max(clamp(v), 0), 1) }
	out := typeset.Color{R: cl(c.R), G: cl(c.G), B: cl(c.B), A: cl(c.A)}
	return out, out.A > 0
}

// fontSize returns the style's font size bounded to what the text stack
// lays out, 0 for text that draws nothing.
func (e *engine) fontSize(st *css.Style) float64 {
	s := clamp(st.FontSize)
	if s <= 0 {
		return 0
	}
	if s > maxFontSize {
		e.warnOnce(warn.LimitReached, warn.Approximated, fmt.Sprintf("a font size above %d points was laid out at %d points", maxFontSize, maxFontSize), -1)
		return maxFontSize
	}
	return s
}

// serifFamilies is the list LibreOffice's fallback rule reads for the
// initial font-family, which has none. Read only.
var serifFamilies = []string{"serif"}

// fallback returns the font fallback rule of a run of style st: the one of
// [Options.Fallback], which for LibreOffice's carries the generic family
// of st's own families, read once per style.
func (e *engine) fallback(st *css.Style) text.Fallback {
	if e.opts.Fallback != text.FallbackLibreOffice {
		return e.opts.Fallback
	}
	if fb, ok := e.fallbacks[st]; ok {
		return fb
	}
	if e.fallbacks == nil {
		e.fallbacks = make(map[*css.Style]text.Fallback)
	}
	named := st.FontFamilies
	if named == nil {
		// The initial font-family is serif to LibreOffice.
		named = serifFamilies
	}
	fb := text.LibreOfficeFallback(named)
	e.fallbacks[st] = fb
	return fb
}

// familyLang returns the language the generic families of a run in
// language lang resolve in: lang under Chromium's fallback rule, which
// draws a generic family in the Noto CJK face of a language written in Han
// (see [text.BrowserFamilies]), "" under the others.
func (e *engine) familyLang(lang string) string {
	if e.opts.Fallback != text.FallbackChromium {
		return ""
	}
	return lang
}

// textStyle returns the text stack's style for st in language lang, its
// glyphs filled in st's -webkit-text-fill-color, which is its color unless
// it says otherwise (Compatibility Standard, 3.4.6.1).
func (e *engine) textStyle(st *css.Style, lang string) text.Style {
	c, _ := colorOf(st.TextFill())
	// A percentage of letter-spacing and word-spacing is one of the
	// element's own font size (CSS Text 4, letter-spacing and word-spacing).
	spacing := func(d css.Dimension) float64 {
		if d.Kind != css.Points && !d.HasPercent() {
			return 0
		}
		return min(max(clamp(d.Resolve(st.FontSize)), -maxSpacing), maxSpacing)
	}
	size := e.fontSize(st)
	if size <= 0 {
		size = 1
	}
	oblique := 0.0
	if st.FontStyle == css.FontOblique {
		oblique = min(max(st.FontObliqueAngle, -90), 90)
	}
	ts := text.Style{
		Families:           text.BrowserFamilies(st.FontFamilies, e.familyLang(lang)),
		Weight:             st.FontWeight,
		Italic:             st.FontStyle == css.FontItalic || oblique != 0,
		Oblique:            oblique,
		Stretch:            min(max(st.FontStretch, 0), maxFontStretch),
		NoSyntheticBold:    st.NoSynthesizeWeight,
		NoSyntheticItalic:  st.NoSynthesizeStyle,
		NoSpacingTrim:      st.NoSpacingTrim,
		PairTrim:           st.CompressPunctuation,
		CloseTrim:          st.WordRules >= wordJustifiedCompression,
		Autospace:          autospace(st, size),
		AutospaceAlpha:     st.TextAutospace&css.AutospaceIdeographAlpha != 0,
		AutospaceNumeric:   st.TextAutospace&css.AutospaceIdeographNumeric != 0,
		Size:               size,
		Lang:               lang,
		Fallback:           e.fallback(st),
		Color:              c,
		LetterSpacing:      spacing(st.LetterSpacing),
		WordSpacing:        spacing(st.WordSpacing),
		Scale:              textScale(st.TextScale),
		NoKerning:          st.FontKerning == css.KerningNone,
		WordMetrics:        st.WordRules > 0,
		OfficeEmoji:        st.OfficeEmoji,
		NonNegativeAdvance: st.NonNegativeAdvance,
		WideLetterSpacing:  st.WideLetterSpacing,
		GridSpace:          spacing(css.Pts(float64(st.GridSpace))),
		GridCell:           max(spacing(css.Pts(float64(st.GridCell))), 0),
		WordBold:           st.WordRules > 0,
		Stacked:            st.Stacked,
		WordColumn:         st.WordRules > 0 && st.WritingMode != css.HorizontalTB,
		Orientation:        e.orientation(st),
		PrinterMetrics:     e.opts.PrinterMetrics,
	}
	ts.Settings = e.fontSettings(st, &ts)
	return ts
}

// orientation returns how the text of st stands in its line: in
// vertical-rl and vertical-lr, by text-combine-upright and
// text-orientation (CSS Writing Modes 4, 9.1 and 5.1); in the sideways
// and horizontal writing modes, every character as in a horizontal line.
// An Office converter writes a vertical text that turns every character
// sideways in a sideways writing mode, where Word still sets a run of
// horizontal in vertical text (text-combine-upright: all) as one upright
// character: turned a quarter turn counter-clockwise against its line.
//
// # Corpus evidence
//
//   - probe, docx: vert-runs, printed by Word for the web, sets the vert
//     runs of 1 to 4 digits and Latin letters at 10.5 and 20 points in
//     tbRl cells across the page, reading left to right, and in btLr
//     cells upside down, each its face's line box along the line
//     between 東 and 京 or ab and cd, overlapping the lines beside it,
//     vertCompress alike; litho sets the 1,257 glyphs of those cells
//     within 2.0 points of Word's across the lines and 0.4 along them,
//     where it set the runs on their side, in line.
func (e *engine) orientation(st *css.Style) text.Orientation {
	if st.WritingMode != css.VerticalRL && st.WritingMode != css.VerticalLR {
		if st.WordRules > 0 && st.TextCombineUpright == css.CombineAll && st.WritingMode != css.HorizontalTB {
			return text.OrientCombine
		}
		return text.OrientNone
	}
	if st.TextCombineUpright == css.CombineAll {
		// text-combine-upright applies in vertical-rl and vertical-lr
		// whatever the text-orientation (CSS Writing Modes 4, 9.1).
		return text.OrientCombine
	}
	switch st.TextOrientation {
	case css.OrientUpright:
		return text.OrientUpright
	case css.OrientSideways:
		return text.OrientNone
	case css.OrientMixed:
		return text.OrientMixed
	}
	return text.OrientMixed
}

// fontSettings returns the font settings of st for its text style ts,
// nil when every one is at its default, as for most text: the features
// of the font properties, font-size-adjust, font-language-override,
// font-variation-settings, font-optical-sizing, font-variant-emoji and
// font-palette.
func (e *engine) fontSettings(st *css.Style, ts *text.Style) *text.FontSettings {
	a := st.FontSizeAdjust
	noOptical := st.FontOpticalSizing == css.OpticalSizingNone
	plain := !a.Set && st.FontLanguageOverride == "" && st.FontVariationSettings == nil && !noOptical && st.FontPalette == nil
	if plain && st.FontVariantEmoji == css.EmojiNormal && e.commonLigaturesOffAlone(st, ts) {
		return noCommonLigatures
	}
	features := e.fontFeatures(st, ts)
	if features == nil && plain {
		// The font-variant-emoji alone, which a run of a spreadsheet or of
		// a Word document may set, takes a shared settings value.
		if int(st.FontVariantEmoji) < len(emojiSettings) {
			return emojiSettings[st.FontVariantEmoji]
		}
	}
	fs := &text.FontSettings{
		Features: features, LanguageSystem: st.FontLanguageOverride, NoOpticalSizing: noOptical,
		Emoji: emojiVariant(st.FontVariantEmoji), Palette: e.palette(st.FontPalette),
	}
	for _, v := range st.FontVariationSettings {
		fs.Variations = append(fs.Variations, text.Variation{Tag: v.Tag, Value: v.Value})
	}
	if a.Set {
		fs.SizeAdjust = text.SizeAdjust{Metric: text.AdjustMetric(a.Metric), Value: a.Value}
		if a.FromFont {
			fs.SizeAdjust.Value = e.fonts.Aspect(*ts, fs.SizeAdjust.Metric)
		} else {
			fs.SizeAdjust.Zero = a.Value == 0
		}
	}
	return fs
}

// noCommonLigatures are the font settings of a style whose only setting
// off its default is font-variant-ligatures: no-common-ligatures, as every
// run of a PowerPoint text body is set: the features [engine.fontFeatures]
// returns for it. They are shared, never modified.
var noCommonLigatures = &text.FontSettings{Features: []text.Feature{{Tag: "liga"}, {Tag: "clig"}}}

// commonLigaturesOffAlone reports a style st, of text style ts, whose
// font features are those of no-common-ligatures and nothing else
// ([noCommonLigatures]): letter spacing under browser rules adds calt.
func (e *engine) commonLigaturesOffAlone(st *css.Style, ts *text.Style) bool {
	return st.FontVariantLigatures == css.LigaturesCommonOff && st.FontVariantAlternates.IsNormal() &&
		st.FontVariantEastAsian == 0 && st.FontVariantNumeric == 0 && len(st.FontFeatureSettings) == 0 &&
		st.FontVariantPosition == css.PositionNormal && !(e.opts.BrowserRules && ts.LetterSpacing != 0)
}

// emojiSettings are the font settings of a style whose only setting off
// its default is font-variant-emoji, by its value: nil for normal. They
// are shared, never modified.
var emojiSettings = [...]*text.FontSettings{
	css.EmojiNormal:  nil,
	css.EmojiText:    {Emoji: text.EmojiText},
	css.EmojiEmoji:   {Emoji: text.EmojiEmoji},
	css.EmojiUnicode: {Emoji: text.EmojiUnicode},
}

// emojiVariant returns the text stack's form of font-variant-emoji.
func emojiVariant(v css.VariantEmoji) text.EmojiVariant {
	switch v {
	case css.EmojiNormal:
		return text.EmojiNormal
	case css.EmojiText:
		return text.EmojiText
	case css.EmojiEmoji:
		return text.EmojiEmoji
	case css.EmojiUnicode:
		return text.EmojiUnicode
	}
	return text.EmojiNormal
}

// textScale returns the horizontal scale of the text stack for an Office
// text scale v: 0 for the natural width, else v within the bounds of
// typeset.Text.HScale.
func textScale(v float64) float64 {
	if v == 0 || v == 1 || math.IsNaN(v) {
		return 0
	}
	return min(max(v, typeset.MinHScale), typeset.MaxHScale)
}

// autospace returns the space text-autospace adds in st at size points:
// an eighth of an em, or Chromium's text-autospace-size (CSS Text 4, 8.2).
func autospace(st *css.Style, size float64) float64 {
	k := 0.125
	if st.TextAutospaceSize != 0 {
		k = min(max(st.TextAutospaceSize, -1), 1)
	}
	return k * size
}

// faceMetrics returns the vertical metrics of the first available font of
// st in language lang (CSS 2.1, 10.8.1), 0.8 and 0.2 em when the index has
// no face. The language counts where it picks the face of a generic
// family ([engine.familyLang]).
func (e *engine) faceMetrics(st *css.Style, lang string) text.Metrics {
	key := spaceKey{st: st, lang: e.familyLang(lang)}
	if m, ok := e.metrics[key]; ok {
		return m
	}
	size := e.fontSize(st)
	m := text.Metrics{Ascent: 0.8 * size, Descent: 0.2 * size, XHeight: size / 2}
	ts := e.textStyle(st, key.lang)
	if fc := e.fonts.Match(ts); fc != nil && size > 0 {
		m = fc.MetricsFor(ts)
		if e.opts.PixelFontMetrics {
			m = roundMetrics(m)
		}
	}
	if e.opts.NoLineGap {
		m.LineGap = 0
	}
	e.metrics[key] = m
	return m
}

// lineHeight returns the used line-height of st in language lang (CSS
// 2.1, 10.8.1): normal is the font's ascent, descent and line gap. With
// pixel font metrics a length or a number lands on Blink's layout unit
// ([blinkLength], [blinkLineHeight]).
func (e *engine) lineHeight(st *css.Style, lang string) float64 {
	if st.LineHeight.Kind == css.Points {
		v := max(clamp(st.LineHeight.Value), 0)
		if e.opts.PixelFontMetrics {
			return blinkLength(v)
		}
		return v
	}
	if st.LineHeight.Kind == css.Number {
		if e.opts.PixelFontMetrics {
			return blinkLineHeight(e.fontSize(st), max(clamp(st.LineHeight.Value), 0))
		}
		return max(clamp(st.LineHeight.Value)*e.fontSize(st), 0)
	}
	m := e.faceMetrics(st, lang)
	return m.Ascent + m.Descent + max(m.LineGap, 0)
}

// spaceKey is what the advance of a space depends on: the style and the
// language, which can pick another face.
type spaceKey struct {
	st   *css.Style
	lang string
}

// spaceWidth returns the advance of U+0020 SPACE in st, for tab stops.
func (e *engine) spaceWidth(st *css.Style, lang string) float64 {
	k := spaceKey{st, lang}
	if w, ok := e.spaces[k]; ok {
		return w
	}
	w := 0.25 * e.fontSize(st)
	if p, _, err := e.shape([]text.ParagraphRun{{Text: " ", Style: e.textStyle(st, lang)}}, text.ParagraphOptions{}); err == nil && p.Len() == 1 {
		w = p.Advance(0)
	}
	e.spaces[k] = w
	return w
}

// picture loads the image a style names, once per URL, warning when it
// fails.
func (e *engine) picture(url string, y float64) *Picture {
	if url == "" {
		return nil
	}
	if p, ok := e.images[url]; ok {
		return p
	}
	var pic *Picture
	if e.opts.Image == nil {
		e.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("image %q left out: no image loader", warn.ShownURL(url)), y)
	} else {
		p, err := e.opts.Image(e.ctx, url)
		switch {
		case err != nil:
			e.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("image %q left out: %v", warn.ShownURL(url), err), y)
		case !validPicture(p):
			e.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("image %q left out: no picture or no intrinsic size", warn.ShownURL(url)), y)
		default:
			pic = p
		}
	}
	e.images[url] = pic
	return pic
}
