package layout

import (
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// This file lays out multi-column containers (CSS Multicol 1).
//
// A multi-column container is a fragmentation context (CSS Multicol 1, 2;
// CSS Fragmentation 3, 1): its content is laid out in one tall column of
// the column width, in coordinates of its own, the column flow, whose
// first column sits where the container's content starts. The column
// flow is cut into fragmentainers, the columns, by the same break logic
// that cuts the document into pages: while the content is laid out, the
// engine's page queries ([engine.pageOf], [engine.pageTop],
// [engine.areaH]) answer for the columns of the innermost container
// ([colCtx]), so line struts, monolithic pieces, break-before, break-after
// and break-inside, orphans and widows, tables and flex containers break
// at the columns exactly as they break at pages. Painting then cuts the
// display list of the content at the columns and moves each piece to its
// column's place, as the page assembly cuts the document at the pages.
//
// The columns of a column set form rows: a row holds column-count
// columns of one height side by side, and the content past the last one
// goes to overflow columns in the inline direction (CSS Multicol 1, 6.2),
// unless the container is itself fragmented: a row cut by the end of a
// page continues on the next page with a new row (CSS Multicol 1, 8.2 and
// CSS Fragmentation 3, 4). column-height and column-wrap: wrap start a new
// row below a full one (CSS Multicol 2, 3.3 and 3.4). A spanner,
// column-span: all, ends the column set before it and starts a new one
// after it (CSS Multicol 1, 5).

// minColumnHeight is the least height of a column: a container of no
// height still has columns one CSS pixel tall, so the content advances
// through a finite number of them, as Chromium clamps it.
const minColumnHeight = css.Pt

// maxColumns bounds the columns of one column set: past it the columns
// repeat the last one's place. Anti-DoS guard, not spec-mandated: the
// column flow of a long article over a thousand pages needs a few
// thousand columns.
const maxColumns = 1 << 16

// maxBalancePasses bounds the layouts of a column set that balancing its
// last row takes. Anti-DoS guard, not spec-mandated: each pass halves the
// range of heights the balanced height lies in, so thirty narrow a page
// height down to a millionth of a point.
const maxBalancePasses = 30

// balanceSlack is the precision of a balanced column height: a 64th of a
// CSS pixel, the layout unit of Chromium, which balances to it.
const balanceSlack = css.Pt / 64

// maxClimbPasses bounds the layouts that balancing takes climbing from
// the least height by the content's shortages before it halves the range.
// Anti-DoS guard, not spec-mandated: each climb moves one piece back into
// a column, and a few settle a row.
const maxClimbPasses = 8

// maxBalanceLayouts bounds the layouts of column content that balancing
// takes in one [Layout] call, nested containers included: past it the
// columns keep the heights found so far, with a warning. Anti-DoS guard,
// not spec-mandated: a container nested in another is balanced again in
// each of the outer one's passes, and a page of columns takes a few dozen.
const maxBalanceLayouts = 4000

// unbounded is the height of a column nothing limits: the content of an
// unfragmented container that balances is first laid out in one column
// that tall, to measure it.
const unbounded = maxLength

// mcolData is the multi-column layout of a container.
type mcolData struct {
	// n is the column count of a row, w the column width, gap the column
	// gap (CSS Multicol 1, 3.4 and 4.1).
	n      int
	w, gap float64
	// span is the content width, which an rtl container's columns run
	// across from its right edge.
	span float64
	rtl  bool
	// xs and ws are the offset from the content box's start edge and the
	// width of each column of a row whose columns differ in width
	// ([css.Columns.Tracks]), nil when they are alike; w is then the
	// widest, the width the column flow is laid out at, and gaps the gap
	// after each column.
	xs, ws, gaps []float64
	// sets are the column sets and spanners in order.
	sets []*colSet
}

// colSet is a column set of a container, or one of its spanners.
type colSet struct {
	kids    []*box
	spanner *box
	// frags are the columns, rows the rows they sit in, their positions
	// relative to the container's border box top, so they move with it.
	frags []colFrag
	rows  []colRow
}

// colFrag is one column: the top of its slice of the column flow and its
// height, the row it sits in and its index in the row. over is the column
// flow the slice holds past the column's height: a monolithic piece taller
// than what the column has left from its top, which overflows the column
// ([colCtx.overflow]). lead and tail are the room the cloned edges of
// the boxes crossing the column take at its top and at its end, which
// holds no column flow ([engine.enterClone]).
type colFrag struct {
	vtop, h    float64
	over       float64
	lead, tail float64
	row, col   int
}

// room returns the column flow the slice of f holds below its column's
// lead and above its tail, its overflow aside.
func (f colFrag) room() float64 { return max(f.h-f.lead-f.tail, 0) }

// end returns the column flow position the slice of f ends at, where the
// next column's starts.
func (f colFrag) end() float64 { return f.vtop + f.room() + f.over }

// colRow is a row of columns: its top, its columns' height, the height
// it takes in the container, how many columns hold content, and whether a
// row may follow it. stop, when not 0, is the column count a forced page
// break cut the row at.
type colRow struct {
	top, h, used float64
	cols         int
	next         bool
	first        int
	stop         int
}

// isMulticol reports a multi-column container: a block container, not a
// table, flex container or replaced box, with a column-count or a
// column-width other than auto (CSS Multicol 1, 2).
func isMulticol(b *box) bool {
	return b.kind == kindBlock && b.flex == nil && b.tpart == partNone && b.st.Columns.Multicol()
}

// columnGap returns the used column-gap of a container whose content box
// is w wide: normal is 1em (CSS Multicol 1, 4.1).
func (e *engine) columnGap(b *box, w float64) float64 {
	g := b.st.ColumnGap
	if g.Kind == css.Normal {
		return e.fontSize(b.st)
	}
	return max(resolve(g, w), 0)
}

// maxNotePasses bounds the layouts of a column set again for the footnote
// areas its calls change: 4. Anti-DoS guard, not spec-mandated: a page's
// footnotes settle in one or two passes.
const maxNotePasses = 4

// minColumnWidth is the used column-width of a column-width of 0: a CSS
// pixel.
const minColumnWidth = css.Pt

// columnLayout returns the used column count and width of a container
// whose content box is u wide, with a gap of g (CSS Multicol 1, 3.4).
func columnLayout(c *css.Columns, u, g float64) (int, float64) {
	u = max(u, 0)
	if c.Width.Kind != css.Points {
		n := max(c.Count, 1)
		return n, max((u-float64(float64(n-1)*g))/float64(n), 0)
	}
	// A column-width of 0 sizes as one pixel, the narrowest column
	// Chromium lays out: the pseudo-algorithm of CSS Multicol 1, 3.4
	// divides by it.
	w := max(clamp(c.Width.Value), minColumnWidth)
	fit := 1
	if w+g > 0 {
		fit = int(min(max(math.Floor((u+g)/(w+g)), 1), maxColumns)) // fits int: capped
	}
	n := fit
	if c.Count > 0 {
		n = min(c.Count, fit)
	}
	return n, max((u+g)/float64(n)-g, 0)
}

// colCtx is the fragmentation context of the column set being laid out:
// it answers the engine's page queries in the column flow's coordinates.
// It lives for the layout of its column set, within the [Layout] call of
// its engine.
type colCtx struct {
	e      *engine
	parent *colCtx
	// noPag is the engine's monolithic depth outside, restored while the
	// context asks the outer fragmentation context.
	noPag int
	n     int
	// limit is the flow position the container's height or max-height
	// ends at, +Inf for none; colH the column-height, 0 for auto; gap the
	// space between wrapped rows.
	limit float64
	colH  float64
	wrap  bool
	// capped reports a limit that only a max-height sets: the container's
	// height stays auto, the content's.
	capped bool
	gap    float64
	// start is where the set's first row starts, in the outer flow.
	start float64
	// balanceRow and balanceH override the height of one row, the one
	// balancing tries heights for; balanceRow is -1 for none.
	balanceRow int
	balanceH   float64
	// free lays the content out in columns nothing limits, to count the
	// columns its forced breaks make; forced is that count when it
	// exceeds the column count, 0 otherwise.
	free   bool
	forced int
	frags  []colFrag
	rows   []colRow
	// trim is the text-box-trim of the container, owner, which trims the
	// first and the last formatted line of each column (CSS Inline 3,
	// 6.2).
	trim  css.TextBoxTrim
	owner *box
	// cloneTop and cloneBottom are the top and bottom borders and padding
	// of a container of a specified height that clones its decorations,
	// which each fragment of it holds around its columns.
	cloneTop, cloneBottom float64
}

// target returns the columns a row holds before the next row starts.
func (c *colCtx) target() int { return max(c.n, c.forced) }

// outer runs f in the fragmentation context around c.
func (c *colCtx) outer(f func()) {
	e := c.e
	saved, savedN := e.cols, e.noPaginate
	e.cols, e.noPaginate = c.parent, c.noPag
	f()
	e.cols, e.noPaginate = saved, savedN
}

// newRow appends a row whose top is top in the outer flow and its first
// column.
func (c *colCtx) newRow(top float64) {
	r := len(c.rows)
	h := math.Inf(1)
	if c.colH > 0 {
		h = c.colH
	}
	paged := false
	c.outer(func() {
		if c.e.paginating() {
			// The fragment of a container of a specified height that
			// clones its decorations holds its bottom border and padding
			// below its columns (CSS Fragmentation 3, 5.4); one of auto
			// height leaves that room in the outer columns
			// ([engine.enterClone]).
			space := c.e.nextPage(top) - top - c.cloneBottom
			if space < h {
				h, paged = space, true
			}
		}
	})
	if rem := c.limit - top; rem < h {
		h, paged = rem, false
	}
	next := paged || c.wrap && c.colH > 0 && top+h+c.gap < c.limit
	switch {
	case c.free:
		h, next = unbounded, false
	case h <= 0:
		// A container of no height has nowhere to break: its content
		// stays in its first column and overflows it, as Chromium lays
		// it out.
		h, next = unbounded, false
	case r == c.balanceRow:
		h = min(h, c.balanceH)
	}
	if math.IsInf(h, 1) {
		h = unbounded
	}
	h = max(h, minColumnHeight)
	vtop := c.start
	if n := len(c.frags); n > 0 {
		vtop = c.frags[n-1].end()
	}
	c.rows = append(c.rows, colRow{top: top, h: h, next: next, first: len(c.frags)})
	c.frags = append(c.frags, c.cloned(colFrag{vtop: vtop, h: h, row: r}))
}

// grow appends the next column, reporting false past [maxColumns].
func (c *colCtx) grow() bool {
	n := len(c.frags)
	if n == 0 {
		c.newRow(c.start)
		return true
	}
	if n >= maxColumns || c.e.err != nil {
		return false
	}
	last := c.frags[n-1]
	row := c.rows[last.row]
	if (last.col+1 < c.target() && (row.stop == 0 || last.col+1 < row.stop)) || !row.next {
		c.frags = append(c.frags, c.cloned(colFrag{vtop: last.end(), h: last.h, row: last.row, col: last.col + 1}))
		return true
	}
	top := row.top + row.h + c.gap
	if !c.wrap || c.colH <= 0 {
		c.outer(func() { top = c.e.nextPage(row.top) })
		top += c.cloneTop
	}
	c.newRow(top)
	return true
}

// breakRow ends the row of columns that the column flow position y lies
// in, for a forced page break there, and returns the top of the first
// column of the row that starts on the next page: a page break inside
// columns ends the multicol fragment on its page, the columns resuming on
// the next one (CSS Fragmentation 3, 3.1, as Writer breaks a page inside a
// section of columns). y at the top of a row's first column breaks
// nothing. A row no row may follow, in a container the pages do not cut,
// breaks at the next column instead.
func (c *colCtx) breakRow(y float64) float64 {
	i := c.of(y)
	if i >= len(c.frags) {
		return c.top(i + 1)
	}
	if math.Abs(y-c.frags[i].vtop) < 1e-4 {
		if c.frags[i].col == 0 {
			return y
		}
		i--
	}
	f := c.frags[i]
	if !c.rows[f.row].next {
		return c.top(i + 1)
	}
	c.frags, c.rows = c.frags[:i+1], c.rows[:f.row+1]
	c.rows[f.row].stop = f.col + 1
	return c.top(i + 1)
}

// bottom returns the column flow position the last column ends at.
func (c *colCtx) bottom() float64 {
	return c.frags[len(c.frags)-1].end()
}

// of returns the column the column flow position y lies in.
func (c *colCtx) of(y float64) int {
	for len(c.frags) == 0 || c.bottom() <= y+eps {
		if !c.grow() {
			break
		}
	}
	if len(c.frags) == 0 {
		return 0
	}
	if last := c.bottom(); last <= y+eps {
		// Past the cap: the columns beyond are as tall as the last.
		h := c.frags[len(c.frags)-1].h
		return len(c.frags) + int(min((y+eps-last)/h, math.MaxInt32/2))
	}
	i := sort.Search(len(c.frags), func(i int) bool { return c.frags[i].vtop > y+eps+1e-9 }) - 1
	return max(i, 0)
}

// top returns the column flow position of the top of column i.
func (c *colCtx) top(i int) float64 {
	for i >= len(c.frags) {
		if !c.grow() {
			break
		}
	}
	if len(c.frags) == 0 {
		return c.start
	}
	if i < len(c.frags) {
		return c.frags[max(i, 0)].vtop
	}
	last := c.frags[len(c.frags)-1]
	return last.end() + float64(last.h*float64(i-len(c.frags)))
}

// height returns the height of column i.
func (c *colCtx) height(i int) float64 {
	c.top(i)
	if len(c.frags) == 0 {
		return minColumnHeight
	}
	return c.frags[min(max(i, 0), len(c.frags)-1)].room()
}

// overflow records that a monolithic piece whose top is at y ends at
// bottom, past the end of its column: the column's slice holds the whole
// piece, and the next column starts at its bottom, the columns grown past
// it given up. CSS Fragmentation 3, 4.4 lets a user agent slice such a
// piece; in columns Chromium does not, on screen as in print: it lets the
// piece overflow its column and starts the content after it at the top of
// the next column, and a box around it that ends before its bottom ends in
// its column.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) draws an
//     image, an inline image, an inline block and a box of overflow hidden
//     150 pixels tall in a column 100 pixels tall whole in the column whose
//     top they start at, overflowing it, and the block after them at the
//     top of the next column, in a screenshot and through its PDF route
//     alike (the overflow hidden box aside: the PDF route slices it).
//   - wpt, css/css-break/block-max-height-004.html: Chromium draws the
//     80 pixel image whole in the first 30 pixel column, with the bottom
//     border of its 40 pixel block, and the block's overflowing sibling
//     content from the top of the second column.
//   - wpt, css/css-break/tall-line-in-short-fragmentainer-001.html: an
//     inline block taller than its column draws whole in it.
func (c *colCtx) overflow(y, bottom float64) {
	i := c.of(y)
	if i >= len(c.frags) {
		return
	}
	f := &c.frags[i]
	if bottom <= f.end()+eps {
		return
	}
	f.over = bottom - f.vtop - f.room()
	row := f.row
	c.frags = c.frags[:i+1]
	c.rows = c.rows[:row+1]
}

// reach records that the content reached column flow position y: the
// outer context reaches the same place of the column's row.
func (c *colCtx) reach(y float64) {
	i := c.of(y)
	if i >= len(c.frags) || len(c.frags) == 0 {
		return
	}
	f := c.frags[i]
	oy := c.rows[f.row].top + f.lead + min(max(y-f.vtop, 0), f.room())
	c.outer(func() { c.e.reach(oy) })
}

// rowAfter returns the top of the first column of the row after the one
// the column flow position y lies in, when a piece h tall that avoids
// breaks inside it, or that cannot break (a line, a monolithic box), does
// not fit its column, and that column's row is cut
// by an outer fragmentainer it does not start at the top of: the next
// row starts at the top of the next outer fragmentainer, with taller
// columns. It returns y otherwise.
//
// CSS Fragmentation 3, 4.4 lets a piece that avoids breaks overflow a
// fragmentainer it starts at the top of. A column of a container nested
// below other content of an outer fragmentainer is no such start:
// Chromium moves the piece to the next outer fragmentainer.
//
// # Corpus evidence
//
//   - wpt, css/css-multicol/multicol-nested-022.html and -023: Chromium
//     draws a 100 pixel box that avoids breaks, in an inner container
//     50 pixels above the end of its outer column, at the top of the next
//     outer column.
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) prints such a
//     box, in a container 42 pixels above the end of the page area, at the
//     top of the next page.
//   - litho/html, multicol-article: Chromium prints the paragraph after the
//     spanner "Section 4", which ends less than a line above the end of
//     page 2, from the top of the columns of page 3, each line once.
func (c *colCtx) rowAfter(y, h float64) float64 {
	i := c.of(y)
	if i >= len(c.frags) {
		return y
	}
	f := c.frags[i]
	r := c.rows[f.row]
	if !r.next || h <= f.room()+eps {
		return y
	}
	fresh := true
	c.outer(func() { fresh = !c.e.paginating() || c.e.atPageTop(r.top) })
	if fresh {
		return y
	}
	n := c.target()
	if r.stop > 0 {
		n = r.stop
	}
	j := r.first + n
	top := c.top(j)
	if j >= len(c.frags) || c.frags[j].row == f.row || c.height(j) <= f.room()+eps {
		return y
	}
	return top
}

// index returns the column y lies in without adding columns, the first
// or the last one outside them.
func (c *colCtx) index(y float64) int {
	i := sort.Search(len(c.frags), func(i int) bool { return c.frags[i].vtop > y }) - 1
	return min(max(i, 0), len(c.frags)-1)
}

// multicolFormatter lays out the content of a multi-column container.
type multicolFormatter struct{}

// intrinsic returns the min- and max-content widths of a multi-column
// container: those of a column, at least the column-width, times the
// column count with the gaps between, as Chromium sizes it (CSS Multicol
// 1, 3.4, leaves them open).
func (multicolFormatter) intrinsic(e *engine, b *box) (float64, float64) {
	lo, hi := flowFormatter{}.intrinsic(e, b)
	c := &b.st.Columns
	if c.Width.Kind == css.Points {
		w := max(clamp(c.Width.Value), 0)
		lo = max(lo, w)
		hi = max(hi, lo)
	}
	n := 1
	switch {
	case len(c.Tracks) > 0:
		n = min(len(c.Tracks), maxColumns)
	case c.Count > 0:
		n = min(c.Count, maxColumns)
	}
	g := 0.0
	switch b.st.ColumnGap.Kind { //nolint:exhaustive // a percentage of an unknown width is 0
	case css.Normal:
		g = e.fontSize(b.st)
	case css.Points, css.Calc:
		g = max(clamp(b.st.ColumnGap.Resolve(0)), 0)
	}
	k := float64(n)
	return float64(lo*k) + float64(g*(k-1)), float64(hi*k) + float64(g*(k-1))
}

// layout lays out the content of the multi-column container b: its column
// sets in columns, its spanners across the container (CSS Multicol 1, 3
// to 6). The content of b's content box starts at cursor.
func (multicolFormatter) layout(e *engine, b *box, cb cblock, bc *bfc, cursor float64, mc *marginState) float64 {
	g := e.columnGap(b, cb.w)
	cols := b.st.Columns
	if len(cols.Tracks) > 0 {
		// Tracks that do not resolve lay out that many equal columns.
		cols.Count, cols.Width = min(len(cols.Tracks), maxColumns), css.Dimension{Kind: css.Auto}
	}
	n, w := columnLayout(&cols, cb.w, g)
	d := &mcolData{n: n, w: w, gap: g, span: cb.w, rtl: b.st.Direction == css.RTL}
	if xs, ws, gaps := columnTracks(b.st.Columns.Tracks, cb.w); xs != nil {
		d.n, d.w, d.xs, d.ws, d.gaps = len(xs), slices.Max(ws), xs, ws, gaps
		w = d.w
	}
	b.mc = d
	limit := math.Inf(1)
	if cb.hDefinite {
		limit = cursor + cb.h
	}
	if mh, ok := specHeight(b, b.st.MaxHeight, cblock{}); ok {
		limit = min(limit, cursor+mh)
	}
	kcb := cblock{x: cb.x, w: w, h: cb.h, hDefinite: cb.hDefinite}
	var sets []*colSet
	pieces := map[*box]*spanPiece{}
	if b.inlineKids {
		sets = []*colSet{{kids: b.kids}}
	} else {
		cur := &colSet{}
		for _, k := range spanFlow(b.kids, 0, pieces) {
			if isSpanner(k) {
				sets = append(sets, cur, &colSet{kids: []*box{k}, spanner: k})
				cur = &colSet{}
				continue
			}
			cur.kids = append(cur.kids, k)
		}
		sets = append(sets, cur)
	}
	y := cursor
	var smc *marginState
	for i, s := range sets {
		if e.err != nil {
			break
		}
		if s.spanner != nil {
			if smc == nil {
				// A spanner before any column content adjoins the
				// container's block-start edge (CSS Box 4, 3.3).
				smc = &marginState{kept: true, trimStart: mc.trimStart && !slices.ContainsFunc(d.sets, laysOut)}
			}
			y = e.layoutBlock(s.spanner, cb, bc, y, smc, breakNone)
			d.sets = append(d.sets, s)
			continue
		}
		if !hasFlow(s.kids, b.inlineKids) {
			// The set keeps its absolutely positioned boxes, which
			// [engine.layoutPositionedInColumns] lays out with no column
			// to break at.
			e.placeOutOfFlow(s.kids, kcb, y)
			d.sets = append(d.sets, s)
			continue
		}
		top := y
		if smc != nil {
			top = e.pastMargin(y, smc.strut, false)
		}
		sizePieces(s.kids, pieces, kcb)
		spanned := i+1 < len(sets)
		outer := e.cols == nil && e.foot != nil
		if outer {
			e.noteSpan(s, b, top, math.Inf(1))
		}
		end, empty := e.layoutColumnSet(b, s, kcb, top, limit, spanned)
		if outer {
			e.noteSpan(s, b, top, end)
		}
		if empty && spanned {
			// Nothing between two spanners, white space alone: their
			// margins adjoin and collapse.
			continue
		}
		if empty && smc != nil {
			// Nothing after the last spanner takes room: its bottom
			// margin stays pending for the container's end, where
			// margin-trim may truncate it (CSS Box 4, 3.3). The set keeps
			// its out-of-flow boxes.
			d.sets = append(d.sets, s)
			continue
		}
		if smc != nil {
			smc.commit(top)
			smc = nil
		}
		y = end
		d.sets = append(d.sets, s)
	}
	if smc != nil {
		mc.strut = smc.strut
	}
	return y
}

// laysOut reports a column set or a spanner that took room in its
// container: a set of absolutely positioned boxes alone takes none.
func laysOut(s *colSet) bool { return s.spanner != nil || len(s.frags) > 0 }

// hasFlow reports kids with content to lay out in columns: in-flow boxes,
// floats, or inline content.
func hasFlow(kids []*box, inline bool) bool {
	if inline {
		return len(kids) > 0
	}
	for _, k := range kids {
		if !k.abs {
			return true
		}
	}
	return false
}

// placeOutOfFlow records the static position of the absolutely positioned
// boxes of a column set with nothing else, at y.
func (e *engine) placeOutOfFlow(kids []*box, cb cblock, y float64) {
	for _, k := range kids {
		if k.abs {
			staticBlock(k, cb, y)
		}
	}
}

// layoutColumnSet lays out the column set s of the container b, its
// columns cb wide, from y in the outer flow, the container's height
// ending at limit, and returns where the set ends and whether it holds no
// content taking room. spanned reports a set
// a spanner follows, whose content balances whatever column-fill says
// (CSS Multicol 1, 6.1).
func (e *engine) layoutColumnSet(b *box, s *colSet, cb cblock, y, limit float64, spanned bool) (float64, bool) {
	st := &b.st.Columns
	ctx := &colCtx{e: e, parent: e.cols, noPag: e.noPaginate, n: b.mc.n, limit: limit, start: y, balanceRow: -1, capped: !cb.hDefinite, trim: b.st.TextBoxTrim, owner: b}
	if clones(b.st) && cb.hDefinite {
		ctx.cloneTop, ctx.cloneBottom = b.bd[css.Top]+b.pd[css.Top], b.bd[css.Bottom]+b.pd[css.Bottom]
	}
	if st.Height.Kind == css.Points {
		ctx.colH = max(clamp(st.Height.Value), minColumnHeight)
		ctx.wrap = st.Wrap()
		if b.st.RowGap.Kind != css.Normal {
			ctx.gap = max(resolve(b.st.RowGap, cb.w), 0)
		}
	}
	warnings := len(e.warnings)
	var end float64
	first := true
	var notes *footSnapshot
	pass := func(row int, h float64) []float64 {
		if !first {
			e.balancePasses++
		}
		first = false
		if row >= 0 {
			// A trial height leaves no body placed or waiting.
			e.restoreNotes(notes, y)
		}
		e.rollbackWarnings(warnings)
		ctx.balanceRow, ctx.balanceH = row, h
		ctx.frags, ctx.rows = nil, nil
		end = e.layoutColumns(b, s, cb, ctx)
		return ctx.consumed(b, s.kids, end, true)
	}
	sig := e.noteSignature()
	cons := pass(-1, 0)
	for range maxNotePasses {
		// A footnote a call in the columns placed or moved changes the
		// room the page leaves the columns: lay them out again.
		now := e.noteSignature()
		if now == sig || !e.relayout(y) {
			break
		}
		sig = now
		cons = pass(-1, 0)
	}
	notes = e.snapshotNotes()
	last := ctx.lastFrag(cons)
	r := ctx.frags[last].row
	row := ctx.rows[r]
	// The content fits a row when it ends in the row's columns, none of
	// which it overflows.
	fits := func() bool {
		l := ctx.lastFrag(cons)
		return ctx.frags[l].row == r && l < ctx.rows[r].first+ctx.target() && ctx.rowMax(cons, r) <= ctx.rows[r].h+eps
	}
	balance := (st.Fill != css.FillAuto || spanned || row.h >= unbounded) && ctx.colH <= 0 && row.top < limit && e.balanceBudget(y)
	if balance && (r > 0 || !fits()) {
		// More forced breaks than columns: the content balances over the
		// columns they make, the ones past the count overflowing the row
		// (CSS Multicol 1, 6.2).
		ctx.free = true
		free := pass(-1, 0)
		ctx.free = false
		if n := ctx.lastFrag(free) + 1; n > ctx.n {
			ctx.forced = n
		}
		cons = pass(-1, 0)
		last = ctx.lastFrag(cons)
		r = ctx.frags[last].row
		row = ctx.rows[r]
	}
	if balance && fits() {
		hi := row.h
		total := 0.0
		for i := row.first; i <= last; i++ {
			total += cons[i]
		}
		if hi >= unbounded {
			hi = total
		}
		// The search starts from the in-flow content shared out: an
		// absolutely positioned box adds no room of its own.
		flow := 0.0
		inFlow := ctx.consumed(b, s.kids, end, false)
		for i := row.first; i <= last && i < len(inFlow); i++ {
			flow += inFlow[i]
		}
		lo := min(flow, total) / float64(ctx.n)
		if b.mc.ws != nil && b.st.WordRules > 0 {
			// Columns of unequal widths: the content measured down the
			// narrowest takes less height across them all, about its share
			// of their widths, which the climb starts from, as Word
			// balances them to the least height that holds the content.
			across := 0.0
			for _, w := range b.mc.ws {
				across += w
			}
			if across > eps {
				lo = float64(min(flow, total)*slices.Min(b.mc.ws)) / across
			}
		}
		if t := tallestAvoid(s.kids, 0, false); t > lo {
			// A box that avoids breaks inside it fits a column when the
			// columns may be that tall: the content balances over columns
			// no shorter, as Chromium balances them (CSS Fragmentation 3,
			// 4.4: a break that violates no rule wins).
			lo = min(t, hi)
		}
		best := hi
		bestFits := row.h == hi
		// Climb from the least height as Chromium does, by the least
		// stretch that moves a piece back, so a height that fits below
		// one that does not is found; the halving search then narrows
		// what is left.
		failed := lo
		for range maxClimbPasses {
			if hi-lo < balanceSlack || !e.relayout(y) || !e.balanceBudget(y) {
				break
			}
			cons = pass(r, lo)
			if fits() {
				hi, best, bestFits = lo, lo, true
				break
			}
			failed = lo
			lo = min(lo+ctx.shortage(cons, r, lo), hi)
		}
		lo = failed
		for range maxBalancePasses {
			if hi-lo < balanceSlack || !e.relayout(y) || !e.balanceBudget(y) {
				break
			}
			mid := (lo + hi) / 2
			cons = pass(r, mid)
			if fits() {
				// The content may take less than mid in every column: the
				// height a piece needs to stay in a column is what moves
				// the cut, so the least height that fits is searched, not
				// read off.
				hi, best, bestFits = mid, mid, true
				continue
			}
			lo = mid
		}
		if g := math.Ceil((lo+eps)/balanceSlack) * balanceSlack; bestFits && g < best-eps && e.relayout(y) && e.balanceBudget(y) {
			// The least height that fits lies above lo, which does not, and
			// at most balanceSlack below best. Chromium balances in its
			// layout unit: its height is the first unit past lo when that
			// one fits.
			if cons = pass(r, g); fits() {
				best = g
			}
		}
		if !bestFits || ctx.rows[r].h != best || !fits() {
			cons = pass(r, best)
		}
		if used := ctx.rowMax(cons, r); bestFits && used < best-eps {
			// The search stops within balanceSlack above the least height
			// that fits; the content's own height is that height when it
			// fits too.
			if cons = pass(r, used); !fits() {
				cons = pass(r, best)
			}
		}
	}
	empty := end <= y+eps && ctx.rowMax(cons, 0) <= eps && len(ctx.rows) == 1
	return ctx.finish(b, s, cons, balance), empty
}

// layoutColumns lays the content of the column set s of b out in the
// columns of ctx, and returns the column flow position after it.
func (e *engine) layoutColumns(b *box, s *colSet, cb cblock, ctx *colCtx) float64 {
	saved, savedN := e.cols, e.noPaginate
	e.cols, e.noPaginate = ctx, 0
	defer func() { e.cols, e.noPaginate = saved, savedN }()
	ctx.of(ctx.start)
	own := &bfc{}
	if b.mc.xs != nil {
		own.cols, own.mcol = ctx, b.mc
	}
	mc := &marginState{kept: true}
	var end float64
	if b.inlineKids {
		end = e.layoutInline(b, cb, own, ctx.start, mc)
	} else {
		kids := b.kids
		b.kids = s.kids
		end = e.layoutBlockKids(b, cb, own, ctx.start, mc)
		b.kids = kids
	}
	end = e.pastMargin(end, mc.strut, false)
	mc.commitEnd(end)
	end = max(end, own.bottom())
	e.reach(end)
	e.noPaginate++
	e.layoutMonolithicAbs(s.kids, 0, false)
	e.noPaginate--
	return end
}

// monolithicAbs reports an absolutely positioned box that cannot break: a
// replaced box or one with size containment (CSS Fragmentation 3, 4.1).
// It stays whole in the column its top is in, which balancing makes tall
// enough for it, as Chromium balances columns around it.
func monolithicAbs(k *box) bool {
	return k.abs && !k.fixed && (k.kind == kindReplaced || k.st.Containment()&css.ContainSize != 0)
}

// layoutMonolithicAbs lays out the monolithic absolutely positioned boxes
// among kids and their descendants, and the breakable ones whose
// containing block is among them, for balancing to measure: Chromium
// balances the columns over what those take too. in reports kids inside
// such a containing block.
func (e *engine) layoutMonolithicAbs(kids []*box, depth int, in bool) {
	for _, k := range kids {
		if e.err != nil || depth > maxTreeDepth {
			return
		}
		if monolithicAbs(k) || in && k.abs && !k.fixed && k.st.Position == css.Absolute {
			if k.staticSet {
				e.layoutAbs(k)
			}
			continue
		}
		if k.mc == nil && !k.abs {
			e.layoutMonolithicAbs(k.kids, depth+1, in || holdsAbs(k))
		}
	}
}

// tallestAvoid returns the tallest border box among kids and their
// descendants that avoids a column break inside it (CSS Fragmentation 3,
// 3.2), the absolutely positioned boxes of in-flow containing blocks
// included, as [colCtx.consumed] counts them. in reports kids inside such
// a containing block. Under [css.Style.WriterLines] a run of sibling
// paragraphs each avoiding a break after it, and the one it keeps with,
// counts whole as well ([writerKeepRun]).
func tallestAvoid(kids []*box, depth int, in bool) float64 {
	t := writerKeepRun(kids)
	for _, k := range kids {
		if depth > maxTreeDepth {
			break
		}
		if !k.laidOut || k.fixed || k.mc != nil || k.abs && (!in || k.st.Position != css.Absolute) {
			continue
		}
		if v := k.st.BreakInside; v == css.InsideAvoid || v == css.InsideAvoidColumn {
			t = max(t, k.borderH())
			continue
		}
		t = max(t, tallestAvoid(k.kids, depth+1, in || holdsAbs(k)))
	}
	return t
}

// writerKeepRun returns the tallest run among the sibling boxes kids of
// Writer paragraphs ([css.Style.WriterLines]) that each keep with the
// next (break-after: avoid, ODF 1.3, Part 3, 20.255 fo:keep-with-next),
// the box they keep with included: their border boxes and the margins
// between them. Writer balances a section's columns no shorter than such
// a run, which it keeps in one column.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/bnc800714.fodt prints a paragraph holding
//     a frame, kept with the next, and that next paragraph in the first of
//     three balanced columns.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, six one-line
//     paragraphs in three balanced columns print two lines a column; with
//     the first two keeping with the next, three lines in the first
//     column and three in the second; two paragraphs, the first keeping
//     with the next, both in the first column.
func writerKeepRun(kids []*box) float64 {
	t, run := 0.0, 0.0
	for i, k := range kids {
		if !k.laidOut || k.abs || k.fixed || !k.st.WriterLines {
			run = 0
			continue
		}
		if run > 0 {
			run += k.m[css.Top] + k.borderH()
			t = max(t, run)
		}
		v := k.st.BreakAfter
		if (v == css.BreakAvoid || v == css.BreakAvoidColumn) && i+1 < len(kids) {
			if run == 0 {
				run = k.borderH()
			}
			run += k.m[css.Bottom]
			continue
		}
		run = 0
	}
	return t
}

// holdsAbs reports a box that is the containing block of its absolutely
// positioned descendants (CSS 2.1, 10.1; CSS Transforms 1, 2; Filter
// Effects 1, 3; Filter Effects 2, 2.1).
func holdsAbs(k *box) bool {
	return k.st.Position != css.Static || k.st.HasTransform() && k.kind == kindBlock || holds3D(k) || filterHolds(k) || willHold(k, false) || containHolds(k)
}

// consumed returns how much of each column the content of the container
// b, its lines or its kids, ending at
// end, takes: the bottom of the last piece in it, from its top. A box
// counts in the column it ends in, its lines and its boxes in theirs; with
// abs, a monolithic absolutely positioned box counts whole in the column
// its top is in.
func (c *colCtx) consumed(b *box, kids []*box, end float64, abs bool) []float64 {
	out := make([]float64, len(c.frags))
	add := func(i int, bottom float64) {
		if i >= 0 && i < len(out) {
			f := c.frags[i]
			out[i] = max(out[i], bottom-f.vtop+f.lead+f.tail)
		}
	}
	lines := func(k *box) {
		for _, l := range k.lines {
			// A Writer line ([css.Office.WriterLines]) that starts
			// within eps above a column's top is laid out in that column
			// ([colCtx.of]) and counts there: its whole-twip heights put
			// line tops on a balanced column's top.
			top := l.top()
			if k.st.WriterLines {
				top += eps + 1e-9
			}
			i := c.index(top)
			add(i, l.y+l.h)
			for _, it := range l.items {
				if a := it.atomic; a != nil && a.laidOut {
					// An atomic inline sticking out of its line box takes
					// its column's room too.
					add(i, a.y+a.borderH())
				}
			}
		}
	}
	if b.inlineKids {
		// The container's own lines are its content.
		lines(b)
	}
	var walk func(k *box, depth int, in bool)
	walk = func(k *box, depth int, in bool) {
		if abs && monolithicAbs(k) && k.laidOut {
			add(c.index(k.y+eps), k.y+k.borderH())
			return
		}
		if abs && in && k.abs && !k.fixed && k.st.Position == css.Absolute && k.laidOut {
			// A breakable box takes the room of each column it runs
			// through.
			top, bot := k.y, k.y+k.borderH()
			for i := c.index(top + eps); i < len(out) && c.frags[i].vtop < bot-eps; i++ {
				add(i, min(bot, c.frags[i].vtop+c.frags[i].room()))
			}
			if last := len(c.frags) - 1; last >= 0 && bot > c.frags[last].vtop+c.frags[last].room()+eps {
				// Past the last column the box overflows the row.
				add(last, bot)
			}
			return
		}
		if !k.laidOut && k.kind != kindInline || k.abs || k.fixed || depth > maxTreeDepth {
			return
		}
		if k.kind == kindInline {
			for _, kk := range k.kids {
				walk(kk, depth+1, in || holdsAbs(k))
			}
			return
		}
		if k.kind == kindText || k.kind == kindBreak {
			return
		}
		top, bot := k.y, k.y+k.borderH()
		add(c.index(max(bot-eps, top)), bot)
		if k.mc != nil {
			for _, s := range k.mc.sets {
				for _, r := range s.rows {
					t := k.y + r.top
					add(c.index(t), t+r.used)
				}
			}
			return
		}
		lines(k)
		for _, kk := range k.kids {
			walk(kk, depth+1, in || holdsAbs(k))
		}
	}
	for _, k := range kids {
		walk(k, 0, false)
	}
	if len(out) > 0 && end > c.start+eps {
		add(c.index(end-eps), end)
	}
	return out
}

// lastFrag returns the last column with content in cons, 0 for none.
func (c *colCtx) lastFrag(cons []float64) int {
	for i, con := range slices.Backward(cons) {
		if con > eps {
			return i
		}
	}
	return 0
}

// rowMax returns the most any column of row r takes in cons.
func (c *colCtx) rowMax(cons []float64, r int) float64 {
	m := 0.0
	for i := c.rows[r].first; i < len(cons) && c.frags[i].row == r; i++ {
		m = max(m, cons[i])
	}
	return m
}

// finish records the columns and rows of the column set s of b, laid out
// in ctx with cons taken of each column, and returns where the set ends
// in the outer flow: the bottom of its last row, which takes the height
// of its columns when they are balanced or their height is fixed, the
// height of its tallest content otherwise.
func (c *colCtx) finish(b *box, s *colSet, cons []float64, balanced bool) float64 {
	last := c.lastFrag(cons)
	lr := c.frags[last].row
	s.rows = s.rows[:0]
	s.frags = s.frags[:0]
	for r := 0; r <= lr; r++ {
		row := c.rows[r]
		row.used = row.h
		if r == lr && !balanced && (math.IsInf(c.limit, 1) || c.capped) && c.colH <= 0 {
			// Filled columns under no height or a max-height alone: the
			// container's auto height is that of its tallest column (CSS
			// Multicol 1, 7.1 fills them sequentially; CSS 2.1, 10.6.3).
			row.used = min(c.rowMax(cons, r), row.h)
		}
		if r == lr && (row.h >= unbounded || c.rowMax(cons, r) <= eps && math.IsInf(c.limit, 1) && c.colH <= 0) {
			// A row of no content takes no room, whatever the least
			// height of its columns.
			row.used = c.rowMax(cons, r)
		}
		if !math.IsInf(c.limit, 1) {
			row.used = max(min(row.used, c.limit-row.top), 0)
		}
		lastCol := row.first
		for i := row.first; i < len(c.frags) && c.frags[i].row == r && i <= last; i++ {
			// The flow runs through every column of a row content follows:
			// a box cut at a column holds content in the columns it
			// crosses, though it counts in the one it ends in alone.
			if cons[i] > eps || r < lr {
				lastCol = i
			}
		}
		row.cols = lastCol - row.first + 1
		row.top -= b.y
		s.rows = append(s.rows, row)
	}
	for _, f := range c.frags[:last+1] {
		f.vtop -= b.y
		s.frags = append(s.frags, f)
	}
	lrow := s.rows[len(s.rows)-1]
	return b.y + lrow.top + lrow.used
}

// columnX returns the offset of column col of a row from the first
// column's left edge: columns run left to right, right to left in an rtl
// container (CSS Multicol 1, 2).
func (d *mcolData) columnX(col int) float64 {
	if d.xs != nil {
		x, w := d.track(col)
		if d.rtl {
			return d.span - x - w
		}
		return x
	}
	step := float64(float64(col) * (d.w + d.gap))
	if d.rtl {
		return d.span - d.w - step
	}
	return step
}

// track returns the offset from the start edge and the width of column
// col of a row of columns of different widths; an overflow column past
// the last repeats the last one's width and gap.
func (d *mcolData) track(col int) (float64, float64) {
	n := len(d.xs)
	if col < n {
		return d.xs[max(col, 0)], d.ws[max(col, 0)]
	}
	return d.xs[n-1] + float64(float64(col-n+1)*(d.ws[n-1]+d.gapAfter(n-1))), d.ws[n-1]
}

// gapAfter returns the gap after column col of a row of columns of
// different widths: the last column and the overflow columns past it take
// the gap before the last one.
func (d *mcolData) gapAfter(col int) float64 {
	n := len(d.gaps)
	switch {
	case col >= 0 && col < n-1:
		return d.gaps[col]
	case n > 1:
		return d.gaps[n-2]
	}
	return 0
}

// shrink returns how much narrower column col is than the column flow.
func (d *mcolData) shrink(col int) float64 {
	if d.xs == nil {
		return 0
	}
	_, w := d.track(col)
	return max(d.w-w, 0)
}

// columnTracks resolves the columns of different widths of tracks in a
// content box u wide: each column's offset from the start edge, its width
// and the gap after it (see [css.ColumnTrack]). It returns nil for no
// tracks, or tracks with a width not greater than 0, a gap below 0, or a
// length that is not finite, which lay out as equal columns.
func columnTracks(tracks []css.ColumnTrack, u float64) (xs, ws, gaps []float64) {
	if len(tracks) == 0 {
		return nil, nil, nil
	}
	tracks = tracks[:min(len(tracks), maxColumns)]
	sum, gapSum := 0.0, 0.0
	for i, t := range tracks {
		if math.IsNaN(t.Width) || math.IsInf(t.Width, 0) || t.Width <= 0 || math.IsNaN(t.Gap) || math.IsInf(t.Gap, 0) || t.Gap < 0 {
			return nil, nil, nil
		}
		sum += t.Width
		if i+1 < len(tracks) {
			gapSum += t.Gap
		}
	}
	room := max(u-gapSum, 0)
	xs, ws, gaps = make([]float64, len(tracks)), make([]float64, len(tracks)), make([]float64, len(tracks))
	x := 0.0
	for i, t := range tracks {
		xs[i], ws[i] = x, room*t.Width/sum
		if i+1 < len(tracks) {
			gaps[i] = t.Gap
		}
		x += ws[i] + gaps[i]
	}
	return xs, ws, gaps
}

// shiftOf returns how far column i of s moves its slice of the column
// flow: to its row and its place in the row.
func (d *mcolData) shiftOf(s *colSet, i int) (float64, float64) {
	f := s.frags[min(max(i, 0), len(s.frags)-1)]
	r := s.rows[min(f.row, len(s.rows)-1)]
	return d.columnX(f.col), r.top + f.lead - f.vtop
}

// fragOf returns the column of s the column flow position y of the
// container b lies in, the first or the last one outside them.
func (s *colSet) fragOf(b *box, y float64) int {
	i := sort.Search(len(s.frags), func(i int) bool { return b.y+s.frags[i].vtop > y }) - 1
	return min(max(i, 0), len(s.frags)-1)
}

// setOf returns the column set of the container b that holds its
// descendant d, nil when d sits in a spanner or b lays out no columns.
func setOf(b, d *box) *colSet {
	if b.mc == nil {
		return nil
	}
	k := d
	for k != nil && k.parent != b {
		k = k.parent
	}
	if k == nil {
		return nil
	}
	if b.inlineKids && len(b.mc.sets) > 0 {
		return b.mc.sets[0]
	}
	for _, s := range b.mc.sets {
		if s.spanner != nil {
			continue
		}
		if slices.Contains(s.kids, k) {
			return s
		}
	}
	return nil
}

// toFlow maps the position (x, y) of the descendant d, in the column flows
// of the multi-column containers around it, to the document's flow.
func toFlow(d *box, x, y float64) (float64, float64) {
	for a := d.parent; a != nil; a = a.parent {
		if a.mc == nil {
			continue
		}
		s := setOf(a, d)
		if s == nil || len(s.frags) == 0 {
			continue
		}
		dx, dy := a.mc.shiftOf(s, s.fragOf(a, y))
		x, y = x+dx, y+dy
		d = a
	}
	return x, y
}

// forces reports a break value that forces a break at the fragmentainer
// being laid out: a page break, and in columns a column break too; a page
// break inside columns ends their row on its page (CSS Fragmentation 3,
// 3.1, see [colCtx.breakRow]).
func (e *engine) forces(v css.Break) bool {
	return isForced(v) || e.cols != nil && v == css.Column
}

// flowStart returns where the flow of the fragmentation context starts: a
// forced break there breaks nothing.
func (e *engine) flowStart() float64 {
	if e.cols != nil {
		return e.cols.start
	}
	return 0
}

// layoutPositionedInColumns lays out the absolutely positioned boxes inside
// the multi-column container b, each column set's in its columns, so they
// break at the columns as the flow does (CSS Fragmentation 3, 5.4: an
// absolutely positioned box in a fragmentation context fragments with
// it); the spanners' boxes in the outer flow.
func (e *engine) layoutPositionedInColumns(b *box) {
	for _, s := range b.mc.sets {
		if e.err != nil {
			return
		}
		if s.spanner != nil || len(s.frags) == 0 {
			for _, k := range s.kids {
				if k.abs && !k.staticSet {
					e.layoutPositioned(k)
					continue
				}
				e.layoutPositionedBox(k)
			}
			continue
		}
		ctx := &colCtx{e: e, parent: e.cols, noPag: e.noPaginate, n: b.mc.n, limit: math.Inf(1), balanceRow: -1, owner: b}
		for _, f := range s.frags {
			f.vtop += b.y
			ctx.frags = append(ctx.frags, f)
		}
		for _, r := range s.rows {
			r.top += b.y
			r.next = false
			ctx.rows = append(ctx.rows, r)
		}
		ctx.start = ctx.frags[0].vtop
		saved, savedN := e.cols, e.noPaginate
		e.cols, e.noPaginate = ctx, 0
		for _, k := range s.kids {
			if e.err != nil {
				break
			}
			if k.abs && !k.staticSet {
				k.laidOut = false
				continue
			}
			e.layoutPositionedBox(k)
		}
		e.cols, e.noPaginate = saved, savedN
		// The columns the positioned boxes reach past the content's are
		// overflow columns of the set (CSS Multicol 1, 8.1), which
		// painting cuts them at.
		for _, f := range ctx.frags[len(s.frags):] {
			f.vtop -= b.y
			s.frags = append(s.frags, f)
		}
	}
}

// escapeColumns lays out the absolutely positioned box k, whose
// containing block lies outside the column flow of c's container, and the
// positioned boxes inside it, in the fragmentation context around that
// container: a box is positioned as though the flow were continuous, then
// fragments in the flow of its containing block (CSS Position 3, 3.5.3;
// CSS Fragmentation 3, 5.5), and the container's columns fragment its
// content, not the container (CSS Multicol 1, 2). Its static position
// moves to the place its column paints at. A containing block outside
// several nested containers takes the box out of each.
//
// The containing block the container itself generates holds the box
// outside the columns too: Chromium lays the box out against the
// container, overflowing it, on screen and in print.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) draws a box
//     200 pixels tall in a relatively positioned two-column container 100
//     pixels tall at its offsets, overflowing the container, uncut, and a
//     fixed box at its static position in the second column, in a
//     screenshot and through its PDF route alike.
//   - probe, html: Chromium 156 cuts a box whose containing block is a
//     multi-column container nested in another by the outer columns, at
//     the inner column its static position lies in.
func (e *engine) escapeColumns(k *box, c *colCtx) {
	if len(c.frags) > 0 {
		// The columns of c, the positioned boxes' included, place the
		// static position: one at a column's end stays there, after the
		// content before it, rather than at the top of the next column.
		f := c.frags[c.index(k.sy-eps)]
		k.sx += c.owner.mc.columnX(f.col)
		k.sy += c.rows[f.row].top + f.lead - f.vtop
	}
	c.outer(func() { e.layoutPositionedBox(k) })
}

// holdsInside reports a containing block box h strictly inside the box
// m: nil, the initial containing block, is inside none.
func holdsInside(h, m *box) bool {
	return h != nil && insideOf(h, m)
}

// layoutContextIn lays out the content of the block b, which establishes
// a formatting context, its border box top at top, and returns that top.
// CSS Fragmentation 3, 4.1 lets a user agent take a scroll container, or a
// box of overflow: hidden and a definite height, as monolithic, and 4.4
// lets it slice one that does not fit rather than lose content off the
// fragmentainer. Blink slices such a box across the columns when it prints,
// whatever the media type, as it slices it across pages, and keeps it
// whole only in a viewport that scrolls, which a page never is: litho
// slices it under the browser rules. Off the browser rules, as the Office
// converters lay out, a clipping box stays whole in its column. A monolithic box's content is laid out without
// breaks, and it moves to the next column when it straddles a cut,
// overflowing one it is taller than. Under the browser rules the root of
// an orthogonal flow is monolithic in pages and columns alike, as
// Chromium fragments it: its content is laid out off the cuts across the
// axis they cut (CSS Writing Modes 4, 7.3; CSS Fragmentation 3, 4.1), and
// the root moves to the next
// page or column whole.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) prints a
//     vertical-rl, vertical-lr or sideways-rl block 204 pixels tall whose
//     top lies 100 pixels above the end of a page at the top of the next
//     page, uncut, and moves one that straddles the end of a column of a
//     balanced two-column container to the next column.
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) prints boxes
//     of overflow hidden, auto, scroll and overflow-x hidden, of a height
//     and of none, taller than the column they start in, sliced across
//     the columns of a two-column container, their clip, borders, rounded
//     corners and positioned children following the slices, and slices
//     them across pages too, under the print and the screen media types
//     alike; its scrolling viewport keeps them whole in one column.
func (e *engine) layoutContextIn(b *box, cb cblock, top float64) float64 {
	whole := b.ortho && e.opts.BrowserRules && b.parent != nil
	scroller := (b.st.Overflow != css.OverflowVisible && !b.st.ClipOnly() || b.st.ScrollContainer()) && !e.opts.BrowserRules
	b.monoCol = e.cols != nil && b.parent != nil && (scroller || whole) && !isMulticol(b)
	if !b.monoCol && !whole {
		e.layoutOwnContext(b, cb)
		return top
	}
	e.noPaginate++
	e.layoutOwnContext(b, cb)
	e.noPaginate--
	if y := e.fitWhole(top, b.borderH()); y != top {
		b.shift(0, y-top)
		return y
	}
	return top
}

// isSpanner reports an in-flow block-level box with column-span: all (CSS
// Multicol 1, 5.1).
func isSpanner(k *box) bool {
	return k.st.Columns.SpanAll && !k.inline && !k.abs && k.float == css.FloatNone && k.kind != kindText && k.kind != kindBreak && k.kind != kindInline
}

// holdsSpanner reports a block in the column flow with a spanner among its
// in-flow descendants of the same block formatting context. A transformed
// block holds none: Chromium lays a column-span: all box inside one out in
// the columns, departing from CSS Multicol 1, 6.1, under which a transform,
// which makes no formatting context, would not stop it spanning.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) draws the WPT
//     test multicol-span-all-017, a 200px tall column-span: all box inside
//     a transform: scale(1) block, as its reference: the box runs down
//     two 100px columns.
func holdsSpanner(k *box, depth int) bool {
	if k.kind != kindBlock || k.inline || k.abs || k.float != css.FloatNone || k.inlineKids || k.establishesBFC() || k.st.FlexOrGrid() || k.st.HasTransform() || depth > maxTreeDepth {
		return false
	}
	for _, kk := range k.kids {
		if isSpanner(kk) || holdsSpanner(kk, depth+1) {
			return true
		}
	}
	return false
}

// spanPiece is a piece of a block a spanner splits: the block it is cut
// from, the pieces before it, and whether it is the last.
type spanPiece struct {
	orig *box
	prev []*box
	last bool
}

// spanFlow returns kids with every block that holds a spanner replaced by
// its pieces and the spanners between them (CSS Multicol 1, 5.1: a
// spanner splits the boxes around it, as Chromium lays them out). pieces
// records each piece.
func spanFlow(kids []*box, depth int, pieces map[*box]*spanPiece) []*box {
	var out []*box
	for _, k := range kids {
		if !isSpanner(k) && holdsSpanner(k, depth) {
			out = append(out, splitBlock(k, depth, pieces)...)
			continue
		}
		out = append(out, k)
	}
	return out
}

// splitBlock returns the pieces of the block w, which holds a spanner, and
// the spanners between them. Each piece is a copy of w holding the boxes
// between two spanners: the first keeps w's top edges, the last its bottom
// ones (box-decoration-break: slice), and the pieces share w's specified
// height in order, the last taking what the others leave.
func splitBlock(w *box, depth int, pieces map[*box]*spanPiece) []*box {
	items := spanFlow(w.kids, depth+1, pieces)
	var groups [][]*box
	var out []*box
	cur := []*box{}
	var seq []*box
	for _, k := range items {
		if isSpanner(k) {
			groups = append(groups, cur)
			seq = append(seq, nil, k)
			cur = []*box{}
			continue
		}
		cur = append(cur, k)
	}
	groups = append(groups, cur)
	seq = append(seq, nil)
	var made []*box
	g := 0
	for _, k := range seq {
		if k != nil {
			out = append(out, k)
			continue
		}
		c := *w
		st := *w.st
		c.st = &st
		c.kids = groups[g]
		c.mc = nil
		if g > 0 {
			st.Margin[css.Top], st.Padding[css.Top] = css.Pts(0), css.Pts(0)
			st.Border[css.Top].Width = 0
			c.id, c.outside = "", nil
			st.BreakBefore = css.BreakAuto
		}
		if g < len(groups)-1 {
			st.Margin[css.Bottom], st.Padding[css.Bottom] = css.Pts(0), css.Pts(0)
			st.Border[css.Bottom].Width = 0
			st.BreakAfter = css.BreakAuto
		}
		pieces[&c] = &spanPiece{orig: w, prev: slices.Clone(made), last: g == len(groups)-1}
		made = append(made, &c)
		out = append(out, &c)
		g++
	}
	return out
}

// sizePieces sets the heights of the pieces among kids, about to be laid
// out: a piece of a block of specified height takes what the pieces
// before it left of its content height, at most when another follows,
// exactly when it is the last. The borders and padding of a piece take
// none of it: the height is the block's content height (CSS 2.1, 10.5).
//
// # Corpus evidence
//
//   - wpt, css/css-multicol/multicol-span-all-children-height-006.html:
//     Chromium ends a 250px block with 20px borders that a spanner splits
//     after 200px of content 50px below the spanner, before its bottom
//     border.
func sizePieces(kids []*box, pieces map[*box]*spanPiece, cb cblock) {
	for _, k := range kids {
		pc := pieces[k]
		if pc == nil {
			continue
		}
		h, ok := specHeight(pc.orig, pc.orig.st.Height, cb)
		if !ok {
			continue
		}
		for _, p := range pc.prev {
			h -= p.h
		}
		h = max(h, 0)
		if pc.last {
			k.st.Height = css.Pts(h)
			if k.st.BoxSizing == css.BorderBox {
				k.st.Height = css.Pts(h + vEdges(k))
			}
			continue
		}
		k.st.Height = css.Dimension{Kind: css.Auto}
		k.st.MaxHeight = css.Pts(h)
	}
}

// balanceBudget reports whether balancing may lay out column content once
// more, warning the first time it may not.
func (e *engine) balanceBudget(y float64) bool {
	if e.balancePasses < maxBalanceLayouts {
		return true
	}
	e.warnOnce(warn.LimitReached, warn.Approximated, fmt.Sprintf("more than %d layouts to balance columns: later columns keep their unbalanced heights", maxBalanceLayouts), y)
	return false
}

// cloneEdges grows the block b of a specified height, hSet, whose
// box-decoration-break is clone, by its top and bottom borders and padding
// at each column break it crosses: each fragment holds them whole (CSS
// Fragmentation 3, 5.4). A height of box-sizing: border-box is the sum of
// the fragments' border boxes, as Chromium sizes it: the content gives up
// the room the cloned edges take, and the box does not grow. At page
// breaks the box stays sliced, as Chromium prints it.
//
// # Corpus evidence
//
//   - wpt, css/css-page/monolithic-overflow-031-print.html: Chromium
//     prints the box sliced at the page break.
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) lays a cloned
//     box of 10px borders in 100px columns as 100 and 100px fragments for
//     height: 160px, and for height: 200px with box-sizing: border-box;
//     as 100, 100 and 50px fragments for 250px border-box.
func (e *engine) cloneEdges(b *box, hSet bool) {
	if !hSet || !clones(b.st) || !e.paginating() || e.cols == nil || b.st.BoxSizing == css.BorderBox {
		return
	}
	base, edges := b.h, vEdges(b)
	for range maxFitPasses {
		k := e.pageOf(b.y+b.borderH()-1e-3) - e.pageOf(b.y)
		want := base + float64(float64(k)*edges)
		if k <= 0 || want <= b.h+eps {
			return
		}
		b.h = want
	}
}

// pinToColumn pins the in-flow block k, laid out in columns after
// siblings whose content reached column reached (-1 for none), to that
// column when a negative margin pulled k's top back into an earlier
// column's slice of the column flow: k paints as a unit in column
// reached, as far above its top as k's top lies above that column's
// slice, when k ends within the column ([box.colPin]). It returns the
// column the content reached once k is placed.
//
// CSS Fragmentation 3, 2 lays the flow out in order, each fragmentainer
// taking up where the one before it stopped, and does not say where a box
// a negative margin pulls back across a break lies. Chromium keeps it in
// the fragmentainer the content before it reached, above that
// fragmentainer's top, on screen as in print.
//
// # Corpus evidence
//
//   - wpt, css/css-break/overflowed-block-with-no-room-after-000.html:
//     Chromium draws the block 30 pixels above the top of the second
//     column.
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) draws a block
//     pulled 40 pixels back by its top margin, a run of blocks after it,
//     and a block pulled back 30 pixels after a sliced 80 pixel block in
//     70 pixel columns in the second column, above its top, in the order
//     of the flow.
func (e *engine) pinToColumn(k *box, reached int) int {
	if e.cols == nil || !e.paginating() {
		return reached
	}
	bottom := max(k.y, k.y+k.borderH()-1e-3)
	if top := e.pageOf(k.y + eps); reached > top {
		start := e.pageTop(reached)
		if k.y+k.borderH()-start <= e.areaH(reached)+eps {
			k.setColPin(start - k.y)
			return reached
		}
	}
	return max(reached, e.pageOf(bottom))
}

// shortage returns how much taller the columns of row r, h tall, must grow
// for the content laid out in them, cons taken of each, to move: the least
// a column overflows by, or the room the first piece past the row's
// columns takes, at least [balanceSlack].
func (c *colCtx) shortage(cons []float64, r int, h float64) float64 {
	s := math.Inf(1)
	first := c.rows[r].first
	for i := first; i < len(cons) && c.frags[i].row == r; i++ {
		if cons[i] > h+eps {
			s = min(s, cons[i]-h)
		}
		if i >= first+c.target() && cons[i] > eps {
			s = min(s, cons[i])
			break
		}
	}
	if math.IsInf(s, 1) {
		s = h / float64(max(c.n, 1))
	}
	return max(s, balanceSlack)
}
