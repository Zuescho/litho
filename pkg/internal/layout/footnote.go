package layout

import (
	"maps"
	"math"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxFootnotesPerPage bounds the footnote bodies one page's footnote area
// holds: 256. Anti-DoS guard, not spec-mandated: the area is laid out
// again for every footnote placed on its page, and a printed page holds a
// few footnotes; the bodies past the cap wait for the next page.
const maxFootnotesPerPage = 256

// footPage is the footnote area of one page (CSS GCPM 3, 3.4): the calls
// whose bodies it holds, in call order, and the height its margin box
// takes from the bottom of the page area, 0 when empty. end, when set, is
// the flow position the page's flow stops at: a footnote that found no
// room on the page closes it after the line of its call, endBy.
type footPage struct {
	calls []*box
	h     float64
	// notes are the note calls whose bodies the page's note area holds,
	// in call order, and nh the height the area takes from the top of
	// the page area, 0 when it is empty or out of the flow.
	notes []*box
	nh    float64
	end   float64
	endBy *box
	// split is the call of the last body the area holds when the page
	// shows only its first lines, down to cut in the area's layout, the
	// rest continuing on the next page ([FootnoteRule.Split]); cont is
	// the call of the first body when the page shows its lines from
	// contOff down its body, its first lines on the page before.
	split   *box
	cut     float64
	cont    *box
	contOff float64
	// notice is the height of the notice that ends the area of a page
	// whose last body continues ([FootnoteRule.Notice]), 0 for none.
	notice float64
}

// pendingNote is a footnote whose body waits for a later page than from.
type pendingNote struct {
	call *box
	from int
}

// footState is the footnotes of one layout: the areas by page, the bodies
// waiting for a page, and where each call's body went.
type footState struct {
	pages   []footPage
	pending []pendingNote
	// where maps a call to its body's page, -1 while it waits.
	where map[*box]int
	// disp is the painted footnote area of each page, by index, areas
	// the area's boxes and links its link regions, relative to the area,
	// and ndisp the painted note area with its offset in the page area.
	disp  map[int]*ditem
	areas map[int]*box
	links map[int][]pendingLink
	ndisp map[int]placedArea
	// contTop is the top of the body a page's area continues, by page,
	// in the area's painted layout.
	contTop map[int]float64
	// calls are every footnote call, in tree order.
	calls []*box
	// deferred maps a call in columns to the page that refused its body:
	// the column set laid out again does not offer it that page again.
	deferred map[*box]int
	// tried maps a call in columns to the page its body was placed on
	// though the page lacked the room, for the columns laid out again
	// around it to show whether the call stays on that page; forcing
	// places a body so.
	tried   map[*box]int
	forcing bool
	// sets maps a call laid out in columns to the container of the
	// outermost column set holding it, and colStyles caches the style an
	// area takes in such a container's columns ([FootnoteRule.Columns]).
	sets      map[*box]*box
	colStyles map[colStyleKey]*css.Style
	// spans maps an outermost column set to its container and the flow
	// positions it starts and ends at, the end +Inf while it is laid out
	// ([engine.ruleSet]).
	spans map[*colSet]colSpan
	// spanSeq counts the spans recorded, so a tie goes to the latest.
	spanSeq int
	// order maps a call to its index in calls, and memo keeps the heights
	// of the areas set in columns ([engine.measureArea]).
	order map[*box]int
	memo  map[areaMemoKey]float64
	// passes and relayouts count the layouts the areas set in columns
	// took to balance them, against [maxBalanceLayouts] and
	// [maxRelayouts].
	passes, relayouts int
}

// colStyleKey names the style of a footnote area of style area laid out in
// the columns of the container of style set.
type colStyleKey struct{ area, set, rule *css.Style }

// genFootnote generates the body of the footnote call b, whose node n
// carries it, out of the flow (CSS GCPM 3, 3.2).
func (e *engine) genFootnote(n *Node, b *box, ctx genCtx) {
	if n.Footnote == nil {
		return
	}
	ord := 0
	body := e.genNode(n.Footnote, b, ctx, &ord)
	if len(body) == 0 {
		return
	}
	b.fnBody = body[0]
	b.note = n.Footnote.Style != nil && n.Footnote.Style.Note != ""
	if len(body) > 1 {
		// An inline body split around a block: an anonymous block holds
		// its pieces.
		a := &box{st: e.anonOf(n.Footnote.Style), kind: kindBlock, anon: true, first: true, last: true, kids: body, lang: b.lang, elem: b.elem, depth: b.depth}
		for _, k := range body {
			k.parent = a
		}
		e.normalize(a)
		b.fnBody = a
	}
	if e.foot == nil {
		e.foot = &footState{where: map[*box]int{}}
	}
	e.foot.calls = append(e.foot.calls, b)
}

// footAt returns the footnote area of page p.
func (e *engine) footAt(p int) *footPage {
	f := e.foot
	if p < 0 || p > e.maxPages {
		return &footPage{}
	}
	for len(f.pages) <= p {
		f.pages = append(f.pages, footPage{})
	}
	return &f.pages[p]
}

// usableH returns the height of the slice of the flow page p shows, its
// page box being pb: the page area less its footnote area, up to where a
// footnote that found no room closed it (CSS GCPM 3, 3.4.2), top being
// the page's flow position.
func (e *engine) usableH(p int, pb PageBox, top float64) float64 {
	_, h := areaOf(pb)
	if e.foot == nil || p >= len(e.foot.pages) {
		return h
	}
	fp := &e.foot.pages[p]
	h = max(h-fp.h-fp.nh, 0)
	if fp.endBy != nil && fp.end > top {
		h = min(h, fp.end-top)
	}
	// A page always shows some flow, or the layout would never leave it.
	return max(h, 1)
}

// sliceH returns the height of the slice of the flow page k shows.
func (e *engine) sliceH(k int) float64 {
	if e.foot == nil {
		return e.areaH(k)
	}
	return e.pageTop(k+1) - e.pageTop(k)
}

// recut drops the page cuts after page p, which its footnote area moved:
// they resolve again as the layout reaches them.
func (g *geometry) recut(p int) {
	if !g.varies() || p < 0 || p >= len(g.boxes) {
		return
	}
	g.boxes, g.infos, g.tops = g.boxes[:p+1], g.infos[:p+1], g.tops[:p+1]
	g.tops = append(g.tops, g.tops[p]+g.e.usableH(p, g.boxes[p], g.tops[p]))
}

// areaStyle returns the style of the footnote area of page p: the page's
// @footnote style, else a block of the root's inherited properties.
func (e *engine) areaStyle(p int) *css.Style {
	if st := e.box(p).Footnote; st != nil {
		return st
	}
	if e.rootBox != nil {
		return e.anonOf(e.rootBox.st)
	}
	return css.Initial()
}

// layoutArea lays out the footnote area of page p holding the bodies of
// calls, styled st, at the origin, off the page cuts, and returns it.
func (e *engine) layoutArea(p int, calls []*box, st *css.Style) *box {
	if set := e.areaSet(p, calls); set != nil {
		st = e.columnedArea(st, set, e.ruleSet(p))
		// The area's own column set balances off the footnote state: its
		// trials neither place nor restore bodies. Its layouts count
		// against budgets of their own, as large as the flow's, so that
		// the page's columns keep theirs.
		f := e.foot
		passes, relayouts := e.balancePasses, e.relayouts
		e.foot, e.balancePasses, e.relayouts = nil, f.passes, f.relayouts
		defer func() {
			f.passes, f.relayouts = e.balancePasses, e.relayouts
			e.foot, e.balancePasses, e.relayouts = f, passes, relayouts
		}()
	}
	area := &box{st: st, kind: kindBlock, first: true, last: true, parent: e.rootBox}
	if e.rootBox != nil {
		area.lang, area.depth = e.rootBox.lang, e.rootBox.depth+1
	}
	for _, c := range calls {
		if c.fnBody != nil {
			c.fnBody.parent = area
			area.kids = append(area.kids, c.fnBody)
		}
	}
	e.normalize(area)
	e.noPaginate++
	e.layoutBlock(area, cblock{w: e.areaW(p)}, &bfc{}, 0, &marginState{}, breakNone)
	e.layoutPositioned(area)
	e.noPaginate--
	return area
}

// maxAreaMemo bounds the heights of footnote areas set in columns
// [engine.measureArea] keeps: 1,024. Anti-DoS guard, not spec-mandated: a
// page tries one list of bodies for each body it places, and a list past
// the cap is laid out each time it is measured.
const maxAreaMemo = 1024

// areaMemoCost is the memory one kept height takes: its key, the call
// indices of its list, and its map slot.
const areaMemoCost = 64

// areaMemoKey names a footnote area set in columns: its page area width,
// its style and the indices in [footState.calls] of its bodies' calls.
type areaMemoKey struct {
	w     float64
	st    *css.Style
	calls string
}

// measureArea returns the height of the footnote area of page p holding
// the bodies of calls, styled st, less the room a Writer paragraph leaves
// below its last line ([writerNoteSlack]). An area set in columns
// ([FootnoteRule.Columns]) balances its columns at each layout, and the
// columns of a page are laid out again for each body they place: its
// height is kept by its bodies and width.
func (e *engine) measureArea(p int, calls []*box, st *css.Style) float64 {
	f := e.foot
	if e.areaSet(p, calls) == nil {
		return e.areaHeightOf(p, calls, st)
	}
	if f.order == nil {
		f.order = make(map[*box]int, len(f.calls))
		for i, c := range f.calls {
			f.order[c] = i
		}
		e.charge(int64(len(f.calls))*areaMemoCost, "footnote areas")
	}
	b := make([]byte, 0, 4*len(calls))
	for _, c := range calls {
		i, ok := f.order[c]
		if !ok {
			return e.areaHeightOf(p, calls, st)
		}
		b = strconv.AppendInt(b, int64(i), 10)
		b = append(b, ' ')
	}
	k := areaMemoKey{e.areaW(p), st, string(b)}
	if h, ok := f.memo[k]; ok {
		return h
	}
	h := e.areaHeightOf(p, calls, st)
	if len(f.memo) < maxAreaMemo {
		if f.memo == nil {
			f.memo = map[areaMemoKey]float64{}
		}
		f.memo[k] = h
		e.charge(areaMemoCost+int64(len(b)), "footnote areas")
	}
	return h
}

// areaHeightOf lays out the footnote area of page p holding the bodies of
// calls, styled st, and returns its height as [engine.measureArea] does.
func (e *engine) areaHeightOf(p int, calls []*box, st *css.Style) float64 {
	a := e.layoutArea(p, calls, st)
	return areaHeight(a) - writerNoteSlack(a)
}

// areaSet returns the container of the column set whose columns the
// footnote area of page p holding the bodies of calls lays out in
// ([FootnoteRule.Columns]): the one holding the first call, nil for one
// column.
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf139336_ColumnsWithFootnoteDoNotOccupyEntirePage.docx:
//     Word prints the ten footnotes of a page of seven sections, of three,
//     one, three, one, two, three and two columns, in three columns of the
//     first section's widths and gap (x 59.0, 222.85 and 386.68 pt, its
//     14.1 pt gap where the other three-column sections leave 35.4),
//     notes 1 to 4, 5 to 8, then 9 and 10, a 0.75 pt rule between the
//     columns as that section draws, and one separator 144 pt long over
//     the first column.
func (e *engine) areaSet(p int, calls []*box) *box {
	if e.foot == nil || len(calls) == 0 {
		return nil
	}
	if r := e.box(p).FootnoteRule; r == nil || !r.Columns {
		return nil
	}
	return e.foot.sets[calls[0]]
}

// columnedArea returns the style st of a footnote area set in the columns
// of the container set: their count, widths, gaps, rule and direction,
// balanced (CSS Multicol 1, 6.1), whatever the container's own fill, by
// the container's Word rules.
//
// # Corpus evidence
//
//   - probe, docx: n1-docx-footnote-columns page 4, columns 100 and
//     353.55 pt wide with a rule: Word prints six notes as one of 4 lines
//     in the narrow column and five of 1 line in the wide one, an area 5
//     lines tall, its rule 61 pt from 724.45 pt down the page.
func (e *engine) columnedArea(st *css.Style, set, rule *box) *css.Style {
	f := e.foot
	k := colStyleKey{st, set.st, nil}
	if rule != nil {
		k.rule = rule.st
	}
	if c, ok := f.colStyles[k]; ok {
		return c
	}
	c := *st
	c.Columns = set.st.Columns
	c.Columns.Fill, c.Columns.SpanAll = css.FillBalance, false
	// The rule between the area's columns is the page's first section's.
	c.Columns.RuleStyle, c.Columns.RuleWidth, c.Columns.RuleColor = css.BorderNone, 0, css.Color{}
	if rule != nil {
		r := &rule.st.Columns
		c.Columns.RuleStyle, c.Columns.RuleWidth, c.Columns.RuleColor = r.RuleStyle, r.RuleWidth, r.RuleColor
	}
	c.ColumnGap, c.Direction = set.st.ColumnGap, set.st.Direction
	// The area balances unequal columns as the set's rules balance its
	// own (layoutColumnSet).
	c.WordRules = set.st.WordRules
	e.charge(limits.StyleCost, "computed styles")
	if len(f.colStyles) < maxAreaMemo {
		if f.colStyles == nil {
			f.colStyles = map[colStyleKey]*css.Style{}
		}
		f.colStyles[k] = &c
	}
	return &c
}

// ruleSet returns the container of the outermost column set the top of
// page p lies in, the page's first section, nil when the page starts
// outside column sets: Word draws the rule between the columns of a
// page's footnotes as that section draws its own, whatever the section of
// the calls, whose columns the area takes ([engine.columnedArea]).
//
// # Corpus evidence
//
//   - probe, docx: n2-docx-footnote-rule, printed by Word for the web:
//     page 1, a one-column section without a rule then a three-column
//     section with one calling the notes: the notes in three columns, no
//     rule; page 2, a two-column section with a rule and no notes then a
//     three-column section without one calling them: three columns, a
//     0.75 point rule at x 212.3 and 382.4; pages 3 to 5, the calling
//     section first, its rule.
func (e *engine) ruleSet(p int) *box {
	f := e.foot
	if f == nil || len(f.spans) == 0 {
		return nil
	}
	cols := e.cols
	e.cols = nil
	top := e.pageTop(p) + eps
	e.cols = cols
	var best colSpan
	for _, sp := range f.spans {
		// Sets laid out apart do not overlap; of a set laid out again
		// the last layout counts. The latest start wins a tie of nested
		// trials, and of spans that start and end together the one
		// recorded last, whatever order the map gives.
		if sp.start <= top && top < sp.end && (best.owner == nil || sp.start > best.start || sp.start == best.start && (sp.end < best.end || sp.end == best.end && sp.seq > best.seq)) {
			best = sp
		}
	}
	return best.owner
}

// colSpan is where an outermost column set of the container owner lies in
// the flow.
type colSpan struct {
	owner      *box
	start, end float64
	// seq orders the spans by when they were recorded.
	seq int
}

// noteSet records the container of the outermost column set the footnote
// call lies in, laid out in columns ([FootnoteRule.Columns]).
func (e *engine) noteSet(call *box) {
	c := e.cols
	for c.parent != nil {
		c = c.parent
	}
	if c.owner == nil || !isMulticol(c.owner) {
		return
	}
	if e.foot.sets == nil {
		e.foot.sets = map[*box]*box{}
	}
	e.foot.sets[call] = c.owner
}

// areaHeight returns the height of the margin box of the area a, laid out
// at the origin.
func areaHeight(a *box) float64 { return max(a.y+a.borderH()+a.m[css.Bottom], 0) }

// placeNote adds the body of call to the footnote area of page p, whose
// flow so far ends at bottom, and reports whether it went there; room
// reports that it lacked the room left on the page rather than the area's
// max-height. A later page, one the call is not on, takes a first body
// whatever its height (CSS GCPM 3, 3.8, footnote-policy: auto).
func (e *engine) placeNote(p int, call *box, bottom float64, later bool) (ok, room bool) {
	if call.note {
		return e.placeAreaNote(p, call, bottom, later)
	}
	f := e.foot
	fp := e.footAt(p)
	if len(fp.calls) >= maxFootnotesPerPage {
		return false, false
	}
	calls := append(slices.Clone(fp.calls), call)
	st := e.areaStyle(p)
	first := later && len(fp.calls) == 0
	_, ah := areaOf(e.box(p))
	if mh, ok := specMax(st.MaxHeight, ah); ok && !first {
		free := *st
		free.MaxHeight = css.Dimension{Kind: css.None}
		if e.layoutArea(p, calls, &free).h > mh+eps {
			return false, false
		}
	}
	h := e.shownH(fp, e.measureArea(p, calls, st)) + e.ruleRoom(p)
	used := max(bottom-e.pageTop(p), 0)
	if used+h+fp.nh > ah+eps && !(first && used <= eps) && !f.forcing {
		if !later && e.splitNote(p, call, calls, ah-used-fp.nh-e.ruleRoom(p)) {
			return true, false
		}
		return false, true
	}
	fp.calls, fp.h = calls, h
	e.foot.where[call] = p
	e.geom.recut(p)
	return true, false
}

// shownH returns the height of the footnote area of the page whose area fp
// is shows, h being the area's height ([engine.measureArea]): h less what
// an earlier page showed of its first body, cut where the page stops
// showing its last.
func (e *engine) shownH(fp *footPage, h float64) float64 {
	if fp.split != nil {
		h = fp.cut + fp.notice
	}
	if fp.cont != nil {
		h -= fp.contOff
	}
	return max(h, 0)
}

// writerNoteSlack returns the room a proportional line spacing adds below
// the last line of the footnote area a when a Writer paragraph
// ([css.Office.WriterLines]) ends it: Writer leaves it out of the area's
// height, the area's last glyphs ending on the body's bottom and the room
// hanging below it.
//
// # Corpus evidence
//
//   - libreoffice/odt layout/abi11870-2.odt: LibreOffice prints the last
//     note of a page, 10 pt at 150 % line spacing, with its glyphs ending
//     where the body's last line may end, 6.8 pt lower than a note area
//     holding that room.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, the styles of
//     layout/abi11870-2.odt with one note and a body of 39 lines print 27
//     body lines above the note, the note's line 20.45 pt tall at 741.1.
func writerNoteSlack(a *box) float64 {
	l, p := trailingLine(a, false)
	if l == nil || !p.st.WriterLines {
		return 0
	}
	return min(l.slack, l.h)
}

// splitNote places on page p the first lines of the body of call, laid
// out last among the bodies calls, that fit in the room the page leaves
// its footnote area, and the rest of it first on the next page, when the
// page's separator lets a body break ([FootnoteRule.Split]). It reports
// whether a line of the body fit.
//
// # Corpus evidence
//
//   - litho/docx footnotes: Word prints the first lines of a long
//     footnote at the bottom of its call's page and its last five lines
//     first on the next page, above the notes that page calls.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a paragraph whose
//     first line ends an A4 page and calls a footnote of thirteen lines
//     prints that line and the note's first three on the page, the rest
//     of the paragraph and the note's other ten lines on the next.
func (e *engine) splitNote(p int, call *box, calls []*box, room float64) bool {
	r := e.box(p).FootnoteRule
	fp := e.footAt(p)
	if r == nil || !r.Split || fp.split != nil || call.note || p+1 > e.maxPages {
		return false
	}
	if e.areaSet(p, calls) != nil || e.areaSet(p+1, []*box{call}) != nil {
		// The lines of a body set in columns lie in the column flow: it
		// moves whole.
		return false
	}
	notice := 0.0
	if n := r.Notice; n != nil && numeric.Finite(n.Height) {
		notice = max(n.Height, 0)
	}
	a := e.layoutArea(p, calls, e.areaStyle(p))
	top := call.fnBody.y
	if fp.cont == call {
		top += fp.contOff
	}
	cut := 0.0
	var walk func(b *box, depth int)
	walk = func(b *box, depth int) {
		if depth > maxTreeDepth {
			return
		}
		for _, l := range b.lines {
			if bot := l.y + l.h; bot > top+eps && bot-fp.shift()+notice <= room+eps {
				cut = max(cut, bot)
			}
		}
		for _, k := range b.kids {
			walk(k, depth+1)
		}
	}
	walk(call.fnBody, 0)
	if cut <= 0 || areaHeight(a) <= cut+eps {
		return false
	}
	fp.calls, fp.split, fp.cut, fp.notice = calls, call, cut, notice
	fp.h = e.shownH(fp, areaHeight(a)-writerNoteSlack(a)) + e.ruleRoom(p)
	e.foot.where[call] = p
	next := e.footAt(p + 1)
	next.calls = append([]*box{call}, next.calls...)
	next.cont, next.contOff = call, cut-call.fnBody.y
	next.h = e.shownH(next, e.measureArea(p+1, next.calls, e.areaStyle(p+1))) + e.ruleRoom(p+1)
	e.geom.recut(p)
	return true
}

// shift returns how far the area of the page fp is moves up: the height
// an earlier page showed of the body the page continues, else 0.
func (fp *footPage) shift() float64 {
	if fp.cont != nil {
		return fp.contOff
	}
	return 0
}

// specMax returns a max-height of points, a percentage of ref or a calc()
// sum of both, false for none.
func specMax(d css.Dimension, ref float64) (float64, bool) {
	switch d.Kind { //nolint:exhaustive // the other kinds set no maximum
	case css.Points, css.Percent, css.Calc:
		return resolve(d, ref), true
	}
	return 0, false
}

// unplace takes the body of call out of where an earlier layout of its
// line put it.
func (e *engine) unplace(call *box) {
	f := e.foot
	p, ok := f.where[call]
	if !ok {
		return
	}
	delete(f.where, call)
	if p < 0 {
		f.pending = slices.DeleteFunc(f.pending, func(n pendingNote) bool { return n.call == call })
		return
	}
	fp := e.footAt(p)
	if call.note {
		fp.notes = slices.DeleteFunc(fp.notes, func(c *box) bool { return c == call })
		fp.nh = 0
		if len(fp.notes) > 0 {
			fp.nh = e.noteRoom(e.layoutNoteArea(p, fp.notes, e.noteStyle(p)))
		}
		if fp.endBy == call {
			fp.endBy, fp.end = nil, 0
		}
		e.geom.recut(p)
		return
	}
	fp.calls = slices.DeleteFunc(fp.calls, func(c *box) bool { return c == call })
	if fp.endBy == call {
		fp.endBy, fp.end = nil, 0
	}
	if fp.split == call {
		fp.split, fp.cut, fp.notice = nil, 0, 0
		next := e.footAt(p + 1)
		next.calls = slices.DeleteFunc(next.calls, func(c *box) bool { return c == call })
		next.cont, next.contOff = nil, 0
		e.refoot(p + 1)
	}
	e.refoot(p)
	e.geom.recut(p)
}

// refoot measures again the footnote area of page p, which holds the
// bodies of its calls.
func (e *engine) refoot(p int) {
	fp := e.footAt(p)
	fp.h = 0
	if len(fp.calls) > 0 {
		fp.h = e.shownH(fp, e.measureArea(p, fp.calls, e.areaStyle(p))) + e.ruleRoom(p)
	}
}

// flushNotes places the bodies waiting for a page on page p, whose flow so
// far ends at bottom, in call order, until one does not fit.
func (e *engine) flushNotes(p int, bottom float64) {
	f := e.foot
	for len(f.pending) > 0 && e.err == nil {
		n := f.pending[0]
		if p <= n.from {
			return
		}
		if ok, _ := e.placeNote(p, n.call, bottom, true); !ok {
			return
		}
		f.pending = f.pending[1:]
	}
}

// noteLine places the bodies of the footnote calls of the line l, holding
// the characters [start, end) of p (CSS GCPM 3, 3.8, footnote-policy:
// auto): on the line's page when the area keeps within its max-height and
// the page has room for it, else on a later page, a body that lacks the
// room closing the line's page after the line.
func (e *engine) noteLine(p *ifcPara, start, end int, l *lineBox) {
	f := e.foot
	if f == nil || !e.paginating() {
		return
	}
	for _, o := range p.opens {
		call := o.box
		if c, ok := e.cloneOf[call]; ok {
			// The copy of a call on a first formatted line places the
			// call's body.
			call = c
		}
		if call.fnBody == nil || o.pos < start || o.pos >= end && (o.pos != end || end != p.n) {
			continue
		}
		if e.cols != nil {
			// A call in columns places its body on the page its column
			// lies on, as the line's bottom in the page flow.
			e.noteSet(call)
			e.inPages(l.y, l.y+l.h, func(top, bottom float64) { e.noteColumnCall(call, top, bottom) })
			continue
		}
		e.noteCall(call, l.y, l.y+l.h)
	}
}

// noteCall places the body of the footnote call call, whose line spans
// the flow positions top to bottom (CSS GCPM 3, 3.8, footnote-policy:
// auto), as [engine.noteLine] does.
func (e *engine) noteCall(call *box, top, bottom float64) {
	f := e.foot
	e.unplace(call)
	page := e.pageOf(top + eps)
	if len(f.pending) == 0 {
		ok, room := e.placeNote(page, call, bottom, false)
		if ok {
			return
		}
		if room {
			fp := e.footAt(page)
			if fp.endBy == nil {
				fp.end, fp.endBy = bottom, call
				e.geom.recut(page)
			}
		}
	}
	f.where[call] = -1
	f.pending = append(f.pending, pendingNote{call: call, from: page})
}

// noteColumnCall is [engine.noteCall] for a call in columns, its line
// spanning top to bottom in the page flow: a body the call's page refused
// waits for the next page whatever the columns laid out again leave, and
// the page goes on past the call's line, its columns filling the room the
// footnote area leaves.
func (e *engine) noteColumnCall(call *box, top, bottom float64) {
	f := e.foot
	e.unplace(call)
	page := e.pageOf(top + eps)
	if p, ok := f.tried[call]; ok && p != page {
		// The room the body took moved its call off its page: the body
		// waits for a later page, the call staying where the body left
		// it room.
		delete(f.tried, call)
		if f.deferred == nil {
			f.deferred = map[*box]int{}
		}
		f.deferred[call] = p
	}
	if p, ok := f.deferred[call]; !ok || p != page {
		// Bodies waiting from an earlier page go first; those a call
		// later in the columns left waiting on this page do not, since
		// laying the columns out again reaches this call before them.
		waiting := slices.ContainsFunc(f.pending, func(n pendingNote) bool { return n.from < page })
		if !waiting {
			ok, room := e.placeNote(page, call, bottom, false)
			if ok {
				delete(f.tried, call)
				return
			}
			if _, done := f.tried[call]; room && !done {
				// The columns laid out again in the room the area leaves
				// may move the call's line to a column where it fits.
				f.forcing = true
				ok, _ = e.placeNote(page, call, bottom, false)
				f.forcing = false
				if ok {
					if f.tried == nil {
						f.tried = map[*box]int{}
					}
					f.tried[call] = page
					return
				}
			}
		}
		if f.deferred == nil {
			f.deferred = map[*box]int{}
		}
		f.deferred[call] = page
	}
	f.where[call] = -1
	f.pending = append(f.pending, pendingNote{call: call, from: page})
}

// finishNotes places the bodies still waiting once the flow is laid out,
// on the pages after it, from the page after flowEnd's.
func (e *engine) finishNotes(flowEnd float64) {
	f := e.foot
	if f == nil {
		return
	}
	last := e.pageOf(max(flowEnd-eps, 0))
	for _, c := range f.calls {
		if _, ok := f.where[c]; !ok {
			// A call laid out off the page cuts, inside an inline block or
			// another footnote, has no page of its own: its body follows
			// the flow.
			f.where[c] = -1
			f.pending = append(f.pending, pendingNote{call: c, from: last})
		}
	}
	for p := last; len(f.pending) > 0 && p <= e.maxPages && e.err == nil; p++ {
		e.flushNotes(p, e.pageTop(p))
	}
}

// notePages returns the pages the footnote areas reach.
func (e *engine) notePages() int {
	if e.foot == nil {
		return 0
	}
	n := 0
	for p, fp := range e.foot.pages {
		if len(fp.calls) > 0 || len(fp.notes) > 0 {
			n = p + 1
		}
	}
	return n
}

// paintNotes lays out and paints the footnote area of every page that
// holds bodies.
func (e *engine) paintNotes() {
	f := e.foot
	if f == nil {
		return
	}
	f.disp, f.areas, f.links, f.contTop = map[int]*ditem{}, map[int]*box{}, map[int][]pendingLink{}, map[int]float64{}
	e.paintNoteAreas()
	for p, fp := range f.pages {
		if len(fp.calls) == 0 || e.err != nil {
			continue
		}
		area := e.layoutArea(p, fp.calls, e.areaStyle(p))
		if fp.cont != nil && fp.cont.fnBody != nil {
			f.contTop[p] = fp.cont.fnBody.y
		}
		pt := &painter{e: e, top: &ditem{group: true}, mono: -1}
		pt.frames = []*frame{{container: pt.top, root: area}}
		pt.context(area)
		f.disp[p], f.areas[p], f.links[p] = pt.top, area, pt.links
	}
}

// areaOrigin returns where the footnote area of page k, whose page box is
// pb, starts on its page, in the page area's coordinates: under the
// footnote separator and its spaces, as [engine.assembleNotes] places it.
func (e *engine) areaOrigin(k int, pb PageBox) float64 {
	_, ah := areaOf(pb)
	fp := &e.foot.pages[k]
	top := ah - fp.h - fp.shift()
	if r := pb.FootnoteRule; r != nil {
		top += r.SpaceAbove + r.Thickness + r.SpaceBelow
	}
	return top
}

// noteAnchors adds to out where the boxes with an ID inside the footnote
// areas landed, page by page, for a document of n pages, unless an
// earlier box took the ID.
func (e *engine) noteAnchors(out map[string]typeset.Dest, n int) {
	f := e.foot
	if f == nil {
		return
	}
	for k := range f.pages {
		area := f.areas[k]
		if area == nil || k >= n {
			continue
		}
		pb := e.assembledBox(k, e.fitH)
		top := e.areaOrigin(k, pb)
		var walk func(b *box, depth int)
		walk = func(b *box, depth int) {
			if depth > maxTreeDepth {
				return
			}
			if b.id != "" {
				if _, ok := out[b.id]; !ok {
					x, y, ok := b.anchorX, b.anchorY, b.anchorSet
					if !ok && b.laidOut && b.kind != kindInline && b.kind != kindText && b.kind != kindBreak {
						x, y, ok = b.x, b.y, true
					}
					if ok {
						out[b.id] = typeset.Dest{Page: k + 1, X: pb.Bleed + pb.Margin[css.Left] + clamp(x), Y: pb.Bleed + pb.Margin[css.Top] + top + max(clamp(y), 0)}
					}
				}
			}
			for _, c := range b.kids {
				walk(c, depth+1)
			}
		}
		walk(area, 0)
	}
}

// noteLinks adds the link regions of the footnote areas to the pages of
// res, internal targets resolved against res.Anchors.
func (e *engine) noteLinks(res *Result, used map[*typeset.StructElem]bool) {
	f := e.foot
	if f == nil {
		return
	}
	for k := range f.pages {
		if k >= len(res.Pages) {
			break
		}
		pb := e.assembledBox(k, e.fitH)
		top := e.areaOrigin(k, pb)
		for _, pl := range f.links[k] {
			r := pl.rect
			rect := typeset.Rect{X: pb.Bleed + pb.Margin[css.Left] + r.X, Y: pb.Bleed + pb.Margin[css.Top] + top + r.Y, Width: r.Width, Height: r.Height}
			if pl.lk.comment != nil {
				if !addComment(res.Pages[k], pl.lk, rect, used) {
					e.warnCommentCap()
				}
				continue
			}
			l, ok := e.resolveLink(pl)
			if !ok {
				continue
			}
			l.Rect = rect
			if l.Parent != nil {
				used[l.Parent] = true
			}
			res.Pages[k].Links = append(res.Pages[k].Links, l)
		}
	}
}

// assembleNotes adds the footnote area of page k to pg, whose page box is
// pb, at the bottom of the page area (CSS GCPM 3, 3.4.1), over the flow,
// under the footnote separator of pb and its spaces.
func (e *engine) assembleNotes(pg *typeset.Page, k int, pb PageBox, used map[*typeset.StructElem]bool) {
	f := e.foot
	if f == nil || k >= len(f.pages) {
		return
	}
	e.assembleNoteArea(pg, k, pb, used)
	d := f.disp[k]
	if d == nil {
		return
	}
	fp := &f.pages[k]
	lo, hi := math.Inf(-1), math.Inf(1)
	if fp.cont != nil {
		lo = f.contTop[k] + fp.contOff
	}
	if fp.split != nil {
		hi = fp.cut
	}
	if fp.split != nil || fp.cont != nil {
		// A body that breaks shows on each page the lines that page
		// holds of it, and writes no other.
		d = shownBetween(d, lo, hi)
	}
	frags := e.flatten(d, 1, false)
	for _, fr := range frags {
		markTree(fr, used)
	}
	_, ah := areaOf(pb)
	top := pb.Margin[css.Top] + ah - fp.h
	e.paintFootnoteRule(pg, pb, top)
	if r := pb.FootnoteRule; r != nil {
		top += r.SpaceAbove + r.Thickness + r.SpaceBelow
	}
	g := &typeset.Group{
		Transform: typeset.Matrix{A: 1, D: 1, E: pb.Margin[css.Left], F: top - fp.shift()},
		Opacity:   1,
		Content:   frags,
	}
	if fp.split != nil || fp.cont != nil {
		w := e.areaW(k)
		y0, y1 := max(lo, -ah), min(hi, 2*ah)
		g.Clip = &typeset.Path{Ops: rectOps(typeset.Rect{X: -w, Y: y0, Width: float64(3 * w), Height: max(y1-y0, 0)})}
	}
	pg.Content = append(pg.Content, g)
	if r := pb.FootnoteRule; fp.split != nil && r != nil && r.Notice != nil && len(r.Notice.Content) > 0 {
		pg.Content = append(pg.Content, &typeset.Group{
			Transform: typeset.Matrix{A: 1, D: 1, E: pb.Margin[css.Left], F: top - fp.shift() + fp.cut},
			Opacity:   1,
			Content:   slices.Clone(r.Notice.Content),
		})
	}
}

// shownBetween returns the display list d without the leaves whose middle
// lies outside the flow positions lo to hi: a line of a body that breaks
// between two lines goes to one page, though its glyphs reach past it.
func shownBetween(d *ditem, lo, hi float64) *ditem {
	if !d.group {
		if mid := (d.y0 + d.y1) / 2; mid >= lo && mid < hi {
			return d
		}
		return nil
	}
	kids := make([]*ditem, 0, len(d.kids))
	for _, k := range d.kids {
		if k = shownBetween(k, lo, hi); k != nil {
			kids = append(kids, k)
		}
	}
	c := *d
	c.kids = kids
	return &c
}

// inPages runs f with the flow positions top and bottom of the column
// flow, which lie in one column, mapped to the page flow around the
// column set, in that fragmentation context. Columns nested in columns
// are left alone.
func (e *engine) inPages(top, bottom float64, f func(top, bottom float64)) {
	c := e.cols
	if c == nil {
		f(top, bottom)
		return
	}
	if c.parent != nil || c.free {
		// The pass that counts the columns forced breaks make lays the
		// content out in columns no page limits: it places no body.
		return
	}
	i := c.of(top + eps)
	if i >= len(c.frags) {
		return
	}
	fr := c.frags[i]
	if fr.row >= len(c.rows) {
		return
	}
	r := c.rows[fr.row]
	ot := r.top + fr.lead + min(max(top-fr.vtop, 0), fr.room())
	ob := r.top + fr.lead + min(max(bottom-fr.vtop, 0), fr.room())
	c.outer(func() {
		if e.paginating() {
			f(ot, ob)
		}
	})
}

// noteSignature returns a value that changes when a footnote area changes
// height, for a column set to lay its content out again around it.
func (e *engine) noteSignature() float64 {
	if e.foot == nil {
		return 0
	}
	sig := 0.0
	for p, fp := range e.foot.pages {
		sig += float64(float64(p+1) * (fp.h + 2*fp.nh))
	}
	return sig
}

// footSnapshot is the footnote state of the bodies placed so far, which a
// column set's balancing passes restore before each trial: a trial's
// column height places and defers bodies the height finally chosen does
// not.
type footSnapshot struct {
	pages    []footPage
	pending  []pendingNote
	where    map[*box]int
	deferred map[*box]int
	tried    map[*box]int
}

// snapshotNotes returns the footnote state, nil without footnotes.
func (e *engine) snapshotNotes() *footSnapshot {
	f := e.foot
	if f == nil {
		return nil
	}
	s := &footSnapshot{
		pages: slices.Clone(f.pages), pending: slices.Clone(f.pending),
		where: maps.Clone(f.where), deferred: maps.Clone(f.deferred), tried: maps.Clone(f.tried),
	}
	for i := range s.pages {
		s.pages[i].calls = slices.Clone(s.pages[i].calls)
		s.pages[i].notes = slices.Clone(s.pages[i].notes)
	}
	return s
}

// restoreNotes puts the footnote state of s back, s taken while the layout
// was at the flow position y, and cuts the pages again from y's.
func (e *engine) restoreNotes(s *footSnapshot, y float64) {
	f := e.foot
	if s == nil || f == nil {
		return
	}
	f.pages = slices.Clone(s.pages)
	for i := range f.pages {
		f.pages[i].calls = slices.Clone(f.pages[i].calls)
		f.pages[i].notes = slices.Clone(f.pages[i].notes)
	}
	f.pending = slices.Clone(s.pending)
	f.where, f.deferred, f.tried = maps.Clone(s.where), maps.Clone(s.deferred), maps.Clone(s.tried)
	e.geom.recut(e.pageOf(y))
}

// noteSpan records that the outermost column set s of the container b runs
// from the flow position start to end ([engine.ruleSet]).
func (e *engine) noteSpan(s *colSet, b *box, start, end float64) {
	f := e.foot
	if f.spans == nil {
		f.spans = map[*colSet]colSpan{}
	}
	f.spanSeq++
	f.spans[s] = colSpan{b, start, end, f.spanSeq}
}
