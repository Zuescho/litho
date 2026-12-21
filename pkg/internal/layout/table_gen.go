package layout

import (
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// tablePart is a box's part in a table (CSS 2.1, 17.2).
type tablePart uint8

const (
	partNone tablePart = iota
	// partWrapper is the table wrapper box: the table box and its captions.
	partWrapper
	// partTable is the table box, which holds the grid.
	partTable
	// partCaption is a table caption, a block box of the wrapper.
	partCaption
	// partRowGroup, partRow and partCell make up the grid.
	partRowGroup
	partRow
	partCell
	// partColumn and partColGroup are the column boxes, which paint
	// backgrounds and borders but hold no content.
	partColumn
	partColGroup
)

// internal reports an internal table box, laid out and painted by its
// table.
func (p tablePart) internal() bool { return p >= partRowGroup }

// tabular reports a box that belongs inside a table: a caption or an
// internal table box (CSS 2.1, 17.2.1).
func (p tablePart) tabular() bool { return p >= partCaption }

// Origins of a collapsed border, by precedence (CSS 2.1, 17.6.2.1, rule
// 4): a cell's wins over a row's, then a row group's, a column's, a column
// group's and the table's.
const (
	originTable uint8 = iota
	originColGroup
	originColumn
	originRowGroup
	originRow
	originCell
)

// cborder is one resolved border of the collapsing border model.
type cborder struct {
	w      float64
	style  css.BorderStyle
	dash   css.BorderDash
	lines  css.BorderLines
	color  css.Color
	origin uint8
}

// visible reports a border that paints.
func (c cborder) visible() bool {
	_, ok := colorOf(c.color)
	return c.w > 0 && ok && c.style != css.BorderNone && c.style != css.BorderHidden
}

// styleRank orders border styles for conflict resolution (CSS 2.1,
// 17.6.2.1, rule 3): double wins over solid, dashed, dotted, ridge,
// outset, groove and inset, in that order; none loses to all.
func styleRank(s css.BorderStyle) int {
	switch s {
	case css.Double:
		return 8
	case css.Solid:
		return 7
	case css.Dashed:
		return 6
	case css.Dotted:
		return 5
	case css.Ridge:
		return 4
	case css.Outset:
		return 3
	case css.Groove:
		return 2
	case css.Inset:
		return 1
	case css.BorderNone, css.BorderHidden:
	}
	return 0
}

// beats reports whether a wins over b (CSS 2.1, 17.6.2.1, rules 2 to 4):
// the wider, then the better style, then the closer origin. A tie keeps b,
// the one met first, which is further up or left (rule 5).
func (a cborder) beats(b cborder) bool {
	if a.w != b.w {
		return a.w > b.w
	}
	if ra, rb := styleRank(a.style), styleRank(b.style); ra != rb {
		return ra > rb
	}
	return a.origin > b.origin
}

// resolver collects the borders that meet on one edge.
type resolver struct {
	best   cborder
	hidden bool
}

// add considers border bd of the given origin.
func (r *resolver) add(bd css.Border, origin uint8) {
	if bd.Style == css.BorderHidden {
		// Hidden suppresses every border at the edge (rule 1).
		r.hidden = true
		return
	}
	c := cborder{w: max(clamp(bd.Width), 0), style: bd.Style, dash: bd.Dash, lines: bd.Lines, color: bd.Color, origin: origin}
	if bd.Style == css.BorderNone {
		c.w = 0
	}
	if c.beats(r.best) {
		r.best = c
	}
}

// result returns the winning border.
func (r *resolver) result() cborder {
	if r.hidden {
		return cborder{}
	}
	return r.best
}

// tableCol is one column of the grid and the column and column group
// boxes that apply to it, nil for none.
type tableCol struct {
	col, group *box
}

// tableRow is one row of the grid and its row group.
type tableRow struct {
	box, group *box
}

// cellData is the grid slot of a cell and its measures.
type cellData struct {
	row, col, rowSpan, colSpan int
	// half holds half of the collapsed border on each side, indexed by
	// [css.Side], in the collapsing border model.
	half [4]float64
	// min and max are the outer min- and max-content widths.
	min, max float64
	measured bool
	// natH is the border box height of the content, base the baseline
	// offset from the border box top, at the tentative layout. An empty
	// cell has no baseline: it takes no part in its row's and aligns at
	// the top, as browsers do. synthBase reports a baseline that is the
	// bottom of the content, a cell's without a line box, which gives no
	// table its baseline.
	natH, base         float64
	hasBase, synthBase bool
	// alignH is the border box height of the content alone, without the
	// minimum the cell's height property sets: what vertical-align
	// places in the rows the cell spans.
	alignH float64
	// contentEnd is the bottom of the content at the tentative layout,
	// below its padding, in the coordinates of natH.
	contentEnd float64
	// split reports a cell of a row split across pages: off is its
	// alignment offset, and struts the gaps opened in its content at the
	// cuts, in order.
	split  bool
	off    float64
	struts []cellStrut
	// cuts are the page breaks through a cell spanning rows, in order:
	// each fragment of its box ends at a cut's end and the next starts at
	// its at ([painter.spanFragments]).
	cuts []spanCut
}

// spanCut is a page break through a cell spanning rows, in flow
// positions: the fragment above it ends at end, the next starts at at.
type spanCut struct {
	end, at float64
}

// cellStrut is a gap opened inside a cell where its row breaks across pages
// (CSS Fragmentation 3, 4.4): the content from at down, relative to the
// row top, moves down by d.
type cellStrut struct {
	at, d float64
}

// placedRow is a row as it lands in the flow: the row itself, or a copy of
// a header or footer row moved by dy. A row split across pages lands as
// pieces, one per page: piece reports one, y0 and y1 bound it, cutTop and
// cutBottom report the edges a page break cuts, which draw no border
// (box-decoration-break: slice), and first the piece that paints the
// cells' content.
type placedRow struct {
	r                 int
	dy                float64
	piece             bool
	y0, y1            float64
	cutTop, cutBottom bool
	first             bool
}

// top returns the top of the placed row.
func (td *tableData) top(p placedRow) float64 {
	if p.piece {
		return p.y0 + p.dy
	}
	return td.rows[p.r].box.y + p.dy
}

// bottom returns the bottom of the placed row.
func (td *tableData) bottom(p placedRow) float64 {
	if p.piece {
		return p.y1 + p.dy
	}
	rb := td.rows[p.r].box
	return rb.y + rb.h + p.dy
}

// tableData is the table model of one table (CSS 2.1, 17.5): its grid, its
// collapsed borders and where its rows landed.
type tableData struct {
	wrapper, table *box
	collapse       bool
	cols           []tableCol
	// colBoxes lists the column and column group boxes in tree order.
	colBoxes []*box
	// groups lists the row groups in visual order: the header group first
	// and the footer group last (CSS 2.1, 17.2).
	groups []*box
	rows   []tableRow
	cells  []*box
	nCols  int
	// grid maps each slot, row-major, to the index of its cell, -1 for an
	// empty slot.
	grid []int32
	// headN and footN are the rows of the header and footer groups, the
	// first and last rows of the grid.
	headN, footN int
	// tallKept is the height past which a row of the table, nested in a
	// cell, that avoids a break inside it breaks where it stands rather
	// than move to the next page first, 0 for none ([nestedRowBreaks]);
	// set, a top-level one does by [tableData.keptBreaksHere].
	tallKept float64
	// spanLast reports a table whose cells spanning rows give the height
	// their rows lack to the last of them ([tableData.spreadSpan]).
	spanLast bool
	// spansOverflow reports a table whose cells spanning rows, broken
	// across pages, overflow the last row they span rather than grow it,
	// as Chromium prints them ([tableData.cutSpans]): the rows keep the
	// heights they took before the breaks.
	//
	// # Corpus evidence
	//
	//   - probe, html: Chromium 156 (Gotenberg 9.10.3) prints a cell of 30
	//     lines spanning two rows, broken at the page's end, as tall as
	//     before the break, 364.2 pt over the two pages; its last line runs
	//     past its bottom border by the room the break left at the page's
	//     foot.
	spansOverflow bool
	// hl holds the collapsed border of every row edge, (rows + 1) by
	// columns, and vl of every column edge, rows by (columns + 1).
	hl, vl []cborder

	measured bool
	cm       []colMeasure

	// colX holds the left edge of every column relative to the table's
	// content box, and one past the last; in the collapsing model, the
	// grid lines the borders centre on.
	colX []float64
	// seqs lists the runs of rows painted together: a page's rows, copies
	// of the header and footer included, top to bottom.
	seqs [][]placedRow
	// rowH holds the height of every row as placed, a split row's
	// including the gaps its breaks open.
	rowH []float64
	// rowBase and rowHasBase hold every row's baseline below its top.
	rowBase    []float64
	rowHasBase []bool
	// baseline is the first row's baseline below the table box top.
	baseline    float64
	hasBaseline bool

	// itemH is the content height, captions included, that a flex or grid
	// container gives the wrapper as its item, when hasItemH. boxH is the
	// border box height the table box takes from it, less the captions,
	// when hasBoxH (CSS Flexbox 1, 4).
	itemH, boxH       float64
	hasItemH, hasBoxH bool
}

// cellAt returns the cell covering slot (r, c), nil for none.
func (td *tableData) cellAt(r, c int) *box {
	if r < 0 || r >= len(td.rows) || c < 0 || c >= td.nCols {
		return nil
	}
	i := td.grid[r*td.nCols+c] // fits int: r < len(rows) <= maxTableRows (65,534), nCols <= maxTableColumns (1000)
	if i < 0 {
		return nil
	}
	return td.cells[i]
}

// colTakesRoom reports whether a column no cell reaches keeps its track
// and its border spacing: when its column or column group gives it a
// width of a length above zero or a percentage, as Chromium keeps it. An
// auto, zero or calc() width drops it, and every column after it;
// min-width and max-width play no part. CSS Tables 3, 3.3.2 merges the
// tracks no cell spans with the one before them; Chromium keeps or drops
// them by their width instead.
//
// # Corpus evidence
//
//   - wpt, css/css-tables/col-definite-size-001.html,
//     col-definite-min-size-001.html and col-definite-max-size-001.html:
//     the pinned Chromium keeps trailing empty columns of width 100px,
//     also under a max-width of 0, 40px, 10% or calc(), and of width 50%
//     at no width; it drops those of a calc() width, of width 0, of auto
//     width, and of auto width with min-width 100px. It fails the three
//     tests, whose references drop the percentage columns and keep the
//     min-width ones.
func colTakesRoom(c tableCol) bool {
	for _, b := range []*box{c.group, c.col} {
		if b == nil {
			continue
		}
		switch w := b.st.Width; w.Kind { //nolint:exhaustive // the other kinds keep no column
		case css.Points:
			if w.Value > 0 {
				return true
			}
		case css.Percent:
			return true
		}
	}
	return false
}

// wrapperStyle returns the style of a table's wrapper box: the properties
// that place the table, its margins, position, float and breaks (CSS 2.1,
// 17.4); the table box takes the others.
func wrapperStyle(st *css.Style) *css.Style {
	w := *st
	w.Border = [4]css.Border{}
	w.BorderRadius = [4]css.Radius{}
	w.Padding = [4]css.Dimension{css.Pts(0), css.Pts(0), css.Pts(0), css.Pts(0)}
	w.BackgroundColor = css.Transparent
	w.ClearBackgroundImages()
	w.Width, w.Height = css.Dimension{}, css.Dimension{}
	w.MinWidth, w.MinHeight = css.Pts(0), css.Pts(0)
	w.MaxWidth, w.MaxHeight = css.Dimension{Kind: css.None}, css.Dimension{Kind: css.None}
	w.Overflow = css.OverflowVisible
	w.BoxSizing = css.ContentBox
	// The table box takes the preferred aspect ratio (CSS Sizing 4, 4.1).
	w.AspectRatio = css.AspectRatio{}
	return &w
}

// tableStyle returns the style of a table box: the table's own, without
// what its wrapper takes.
func tableStyle(st *css.Style) *css.Style {
	t := *st
	t.Margin = [4]css.Dimension{css.Pts(0), css.Pts(0), css.Pts(0), css.Pts(0)}
	t.Position = css.Static
	t.ZIndex = css.ZIndex{Auto: true}
	t.Transform = nil
	t.Float = css.FloatNone
	t.Clear = css.ClearNone
	t.Opacity = 1
	t.BreakBefore, t.BreakAfter, t.BreakInside = css.BreakAuto, css.BreakAuto, css.InsideAuto
	t.Top, t.Right, t.Bottom, t.Left = css.Dimension{}, css.Dimension{}, css.Dimension{}, css.Dimension{}
	return &t
}

// partStyle returns the style of an anonymous table box of display d
// inside a box of style parent (CSS 2.1, 17.2.1).
func partStyle(parent *css.Style, d css.Display) *css.Style {
	st := anonStyle(parent)
	st.Display = d
	return st
}

// anonPart returns an anonymous table box of part p and style st inside
// parent.
func (e *engine) anonPart(parent *box, st *css.Style, p tablePart) *box {
	e.boxes++
	if e.boxes > MaxBoxes {
		e.fail(fmt.Errorf("%w: more than %d", ErrTooManyBoxes, MaxBoxes))
	}
	b := &box{
		st: st, kind: kindBlock, anon: true, first: true, last: true, parent: parent,
		lang: parent.lang, elem: parent.elem, link: parent.link, depth: parent.depth + 1, tpart: p,
	}
	b.hidden = st.Visibility != css.Visible
	if p == partCell {
		b.cell = &cellData{}
	}
	return b
}

// genTable generates the boxes of a table element n of style st: a
// wrapper box holding the captions and the table box (CSS 2.1, 17.4).
func (e *engine) genTable(n *Node, st *css.Style, ctx genCtx, float css.Float) *box {
	if e.orthoTable(st, ctx) {
		return e.genOrthoTable(n, st, ctx, float)
	}
	w := e.newBox(n, e.shareStyle(wrapperStyle(st)), kindBlock, ctx)
	w.tpart = partWrapper
	w.float = float
	w.inline = float == css.FloatNone && st.Display == css.InlineTable
	cctx := e.enter(n, w, ctx)
	if w.float != css.FloatNone || w.inline {
		cctx.decos = ownDecos(w, st)
	}
	t := e.newBox(nil, e.shareStyle(tableStyle(st)), kindBlock, cctx)
	t.tpart = partTable
	t.parent = w
	tctx := cctx
	tctx.depth++
	var raw []*box
	ordinal := new(int)
	for _, c := range n.Children {
		if e.err != nil {
			break
		}
		raw = append(raw, e.genNode(c, t, tctx, ordinal)...)
	}
	e.buildTable(w, t, raw)
	return w
}

// orthoTable reports a table of style st whose writing mode is
// orthogonal to the flow ctx generates it in, under the browser rules: a
// vertical table in a horizontal flow, or a horizontal one in a vertical
// flow.
func (e *engine) orthoTable(st *css.Style, ctx genCtx) bool {
	if !e.opts.BrowserRules {
		return false
	}
	if ctx.vertical {
		return st.WritingMode == css.HorizontalTB
	}
	return st.WritingMode.Vertical()
}

// genOrthoTable generates a table of node n whose writing mode is
// orthogonal to its flow ([engine.orthoTable]) as the root of an
// orthogonal flow (CSS Writing Modes 4, 7.3, which any block container
// roots, a table wrapper box being one, CSS Tables 3, 2.1): a block box
// in the flow, taking the wrapper's place, margins, float and position,
// whose content is the table laid out in its own writing mode and turned
// onto the page as a vertical block's content is (wrapOrtho). The table
// then lays its rows along the block axis and its columns along the
// inline axis of its writing mode (CSS Tables 3, 3.1) as a horizontal
// table does along its own.
func (e *engine) genOrthoTable(n *Node, st *css.Style, ctx genCtx, float css.Float) *box {
	ost := wrapperStyle(st)
	ost.Display = css.FlowRoot
	if float == css.FloatNone && st.Display == css.InlineTable {
		ost.Display = css.InlineBlock
	}
	ist := *st
	ist.Display = css.Table
	ist.Margin = [4]css.Dimension{css.Pts(0), css.Pts(0), css.Pts(0), css.Pts(0)}
	ist.Float, ist.Clear, ist.Position = css.FloatNone, css.ClearNone, css.Static
	ist.Top, ist.Right, ist.Bottom, ist.Left = css.Dimension{}, css.Dimension{}, css.Dimension{}, css.Dimension{}
	ist.ZIndex = css.ZIndex{Auto: true}
	ist.Transform = nil
	if st.Width.Kind != css.Auto && !ctx.vertical {
		// A vertical table's width is the root's block size: the root takes it,
		// resolved against the root's containing block, and the table
		// fills the root (orthoFormatter).
		ost.Width = st.Width
		ist.Width = css.Dimension{Kind: css.Percent, Value: 1}
	}
	o := e.newBox(n, e.shareStyle(ost), kindBlock, ctx)
	o.id = ""
	o.float = float
	o.inline = float == css.FloatNone && st.Display == css.InlineTable
	ictx := ctx
	ictx.vertical, ictx.frame = st.WritingMode.Vertical(), st.WritingMode
	w := e.genTable(n, &ist, ictx, css.FloatNone)
	w.parent = o
	o.kids = []*box{w}
	e.wrapOrtho(o)
	return o
}

// genPart generates an internal table box or a caption of node n.
func (e *engine) genPart(n *Node, st *css.Style, ctx genCtx) *box {
	b := e.newBox(n, st, kindBlock, ctx)
	cctx := e.enter(n, b, ctx)
	if st.Display == css.TableCaption || st.Display == css.TableCell {
		b.tpart = partCaption
		if st.Display == css.TableCell {
			b.tpart = partCell
			b.cell = &cellData{}
		}
		e.genChildren(b, n.Children, cctx)
		return b
	}
	if st.Display == css.TableRow {
		b.tpart = partRow
		e.fixRow(b, e.genRaw(b, n.Children, cctx))
		return b
	}
	b.tpart = partRowGroup
	e.fixGroup(b, e.genRaw(b, n.Children, cctx))
	return b
}

// genColumn generates a column or column group box of node n inside
// parent. A column holds nothing, a column group only its columns (CSS
// 2.1, 17.2.1, rules 1.1 and 1.2).
func (e *engine) genColumn(n *Node, st *css.Style, ctx genCtx) *box {
	b := e.newBox(n, st, kindBlock, ctx)
	cctx := e.enter(n, b, ctx)
	b.tpart = partColumn
	if st.Display != css.TableColumnGroup {
		return b
	}
	b.tpart = partColGroup
	for _, c := range n.Children {
		if c == nil || c.Kind != Element || c.Style == nil || c.Style.Display != css.TableColumn || e.err != nil {
			continue
		}
		if cctx.depth >= maxTreeDepth {
			break
		}
		k := e.genColumn(c, c.Style, cctx)
		k.parent = b
		b.kids = append(b.kids, k)
	}
	return b
}

// genRaw generates the boxes of children inside b without fixing them up.
func (e *engine) genRaw(b *box, children []*Node, ctx genCtx) []*box {
	var out []*box
	ordinal := new(int)
	for _, c := range children {
		if e.err != nil {
			break
		}
		out = append(out, e.genNode(c, b, ctx, ordinal)...)
	}
	return out
}

// isSpace reports a text box of white space alone.
func isSpace(b *box) bool {
	return b.kind == kindText && strings.Trim(b.text, " \t\n\r\f") == ""
}

// dropSpaces removes the runs of white space between table boxes, and at
// the start and end of a tabular container (CSS 2.1, 17.2.1, rules 1.3 and
// 1.4), and gives back what the boxes it drops were charged.
func (e *engine) dropSpaces(kids []*box) []*box {
	var out []*box
	for i := 0; i < len(kids); {
		if !isSpace(kids[i]) {
			out = append(out, kids[i])
			i++
			continue
		}
		j := i
		for j < len(kids) && isSpace(kids[j]) {
			j++
		}
		before := i == 0 || kids[i-1].tpart.tabular()
		after := j == len(kids) || kids[j].tpart.tabular()
		if !before || !after {
			out = append(out, kids[i:j]...)
		} else {
			e.dropBoxes(j - i)
		}
		i = j
	}
	return out
}

// dropBoxes gives back the [boxCost] of n white space text boxes the
// table fix-up dropped. Nothing but the generated children being fixed up
// holds such a box, and they no longer list it: it is garbage.
func (e *engine) dropBoxes(n int) {
	c := int64(n) * boxCost
	e.mem.Release(c)
	e.held -= c
}

// adopt makes kids the children of the block container b: runs of table
// boxes get an anonymous table (CSS 2.1, 17.2.1, rule 3), then inline runs
// anonymous blocks.
func (e *engine) adopt(b *box, kids []*box) {
	for _, k := range e.wrapOrphans(b, kids, false) {
		k.parent = b
		b.kids = append(b.kids, k)
	}
	e.normalize(b)
}

// wrapOrphans wraps every run of captions and internal table boxes among
// the children kids of parent in an anonymous table, an inline-table when
// inline (CSS 2.1, 17.2.1, rule 3). The white space between two boxes of a
// run is dropped ([engine.dropBoxes]).
func (e *engine) wrapOrphans(parent *box, kids []*box, inline bool) []*box {
	found := false
	for _, k := range kids {
		found = found || k.tpart.tabular()
	}
	if !found {
		return kids
	}
	var out []*box
	for i := 0; i < len(kids); {
		if !kids[i].tpart.tabular() {
			out = append(out, kids[i])
			i++
			continue
		}
		var run []*box
		j := i
		for j < len(kids) {
			k := kids[j]
			if k.tpart.tabular() {
				run = append(run, k)
				j++
				continue
			}
			s := j
			for s < len(kids) && isSpace(kids[s]) {
				s++
			}
			if s > j && s < len(kids) && kids[s].tpart.tabular() {
				e.dropBoxes(s - j)
				j = s
				continue
			}
			break
		}
		d := css.Table
		if inline {
			d = css.InlineTable
		}
		w := e.anonPart(parent, e.shareStyle(partStyle(parent.st, d)), partWrapper)
		w.inline = inline
		t := e.anonPart(w, e.shareStyle(partStyle(parent.st, d)), partTable)
		e.buildTable(w, t, run)
		out = append(out, w)
		i = j
	}
	return out
}

// fixRow makes kids the children of row: cells as they are, every other
// run in an anonymous cell (CSS 2.1, 17.2.1, rule 2).
func (e *engine) fixRow(row *box, kids []*box) {
	kids = e.dropSpaces(kids)
	for i := 0; i < len(kids); {
		if kids[i].tpart == partCell {
			kids[i].parent = row
			row.kids = append(row.kids, kids[i])
			i++
			continue
		}
		j := i
		for j < len(kids) && kids[j].tpart != partCell {
			j++
		}
		c := e.anonPart(row, e.shareStyle(partStyle(row.st, css.TableCell)), partCell)
		e.adopt(c, kids[i:j])
		row.kids = append(row.kids, c)
		i = j
	}
}

// fixGroup makes kids the children of the row group g: rows as they are,
// every other run in an anonymous row (CSS 2.1, 17.2.1, rule 2).
func (e *engine) fixGroup(g *box, kids []*box) {
	kids = e.dropSpaces(kids)
	for i := 0; i < len(kids); {
		if kids[i].tpart == partRow {
			kids[i].parent = g
			g.kids = append(g.kids, kids[i])
			i++
			continue
		}
		j := i
		for j < len(kids) && kids[j].tpart != partRow {
			j++
		}
		r := e.anonPart(g, e.shareStyle(partStyle(g.st, css.TableRow)), partRow)
		e.fixRow(r, kids[i:j])
		g.kids = append(g.kids, r)
		i = j
	}
}

// spanOf returns a span from a node field: at least 1.
func spanOf(v int) int { return max(v, 1) }

// buildTable sorts the generated children raw of the table box t into
// captions, columns and row groups, wraps loose rows and content in
// anonymous row groups and rows (CSS 2.1, 17.2.1), places the cells in the
// grid (17.5) and resolves the collapsed borders (17.6.2).
func (e *engine) buildTable(w, t *box, raw []*box) {
	td := &tableData{wrapper: w, table: t, collapse: t.st.BorderCollapse == css.CollapseBorders}
	w.tdata, t.tdata = td, td
	if !e.opts.BrowserRules {
		if t.st.WordRules == 0 {
			td.tallKept = e.pageH
		}
		td.spanLast = true
	}
	td.spansOverflow = e.opts.BrowserRules
	t.parent = w
	raw = e.dropSpaces(raw)
	var captions, groups, pending, loose []*box
	flushLoose := func() {
		if len(loose) == 0 {
			return
		}
		r := e.anonPart(t, e.shareStyle(partStyle(t.st, css.TableRow)), partRow)
		e.fixRow(r, loose)
		pending = append(pending, r)
		loose = nil
	}
	flushRows := func() {
		flushLoose()
		if len(pending) == 0 {
			return
		}
		g := e.anonPart(t, e.shareStyle(partStyle(t.st, css.TableRowGroup)), partRowGroup)
		for _, r := range pending {
			r.parent = g
		}
		g.kids = pending
		groups = append(groups, g)
		pending = nil
	}
	for _, k := range raw {
		switch k.tpart {
		case partCaption:
			flushRows()
			captions = append(captions, k)
		case partColumn, partColGroup:
			flushRows()
			k.parent = t
			td.colBoxes = append(td.colBoxes, k)
		case partRowGroup:
			flushRows()
			groups = append(groups, k)
		case partRow:
			flushLoose()
			pending = append(pending, k)
		case partNone, partWrapper, partTable, partCell:
			loose = append(loose, k)
		}
	}
	flushRows()
	var head, foot *box
	var bodies []*box
	for _, g := range groups {
		switch {
		case head == nil && !g.anon && g.st.Display == css.TableHeaderGroup:
			head = g
		case foot == nil && !g.anon && g.st.Display == css.TableFooterGroup:
			foot = g
		default:
			bodies = append(bodies, g)
		}
	}
	if head != nil {
		td.groups = append(td.groups, head)
	}
	td.groups = append(td.groups, bodies...)
	if foot != nil {
		td.groups = append(td.groups, foot)
	}
	for _, g := range td.groups {
		g.parent = t
	}
	t.kids = td.groups
	w.kids = nil
	for _, side := range []css.CaptionSide{css.CaptionTop, css.CaptionBottom} {
		for _, c := range captions {
			if c.st.CaptionSide == side {
				c.parent = w
				w.kids = append(w.kids, c)
			}
		}
		if side == css.CaptionTop {
			w.kids = append(w.kids, t)
		}
	}
	e.placeCells(td, head, foot)
	if td.collapse {
		td.resolveBorders()
	}
}

// placeCells lays the rows of td's groups out in the grid and places every
// cell in the first free slot of its row, spanning the slots its spans ask
// for: a row span stops at the end of its row group, and a span that would
// overlap an earlier cell stops short of it.
func (e *engine) placeCells(td *tableData, head, foot *box) {
	tooLarge := func(what string) {
		e.warnOnce(warn.LimitReached, warn.Omitted, fmt.Sprintf("a table with more than %s: the rest left out", what), -1)
	}
	for _, g := range td.groups {
		kept := g.kids[:0]
		for _, r := range g.kids {
			if len(td.rows) >= maxTableRows {
				tooLarge(fmt.Sprintf("%d rows", maxTableRows))
				continue
			}
			kept = append(kept, r)
			td.rows = append(td.rows, tableRow{box: r, group: g})
		}
		g.kids = kept
		if g == head {
			td.headN = len(g.kids)
		}
		if g == foot {
			td.footN = len(g.kids)
		}
	}
	for _, cb := range td.colBoxes {
		add := func(col, group *box, span int) {
			for range span {
				if len(td.cols) >= maxTableColumns {
					tooLarge(fmt.Sprintf("%d columns", maxTableColumns))
					return
				}
				td.cols = append(td.cols, tableCol{col: col, group: group})
			}
		}
		switch {
		case cb.tpart == partColumn:
			add(cb, nil, spanOf(cb.node.Span))
		case len(cb.kids) == 0:
			add(nil, cb, spanOf(cb.node.Span))
		default:
			for _, c := range cb.kids {
				add(c, cb, spanOf(c.node.Span))
			}
		}
	}
	nr := len(td.rows)
	occ := make([][]int32, nr)
	free := func(r, c int) bool { return c >= len(occ[r]) || occ[r][c] < 0 }
	area := 0
	groupEnd := make([]int, nr)
	for i := nr - 1; i >= 0; i-- {
		groupEnd[i] = i
		if i+1 < nr && td.rows[i+1].group == td.rows[i].group {
			groupEnd[i] = groupEnd[i+1]
		}
	}
	for ri, row := range td.rows {
		col := 0
		kept := row.box.kids[:0]
		for _, c := range row.box.kids {
			for !free(ri, col) {
				col++
			}
			if col >= maxTableColumns {
				tooLarge(fmt.Sprintf("%d columns", maxTableColumns))
				continue
			}
			if len(td.cells) >= maxTableCells {
				tooLarge(fmt.Sprintf("%d cells", maxTableCells))
				continue
			}
			cs, rs := 1, 1
			if c.node != nil {
				cs, rs = spanOf(c.node.ColSpan), spanOf(c.node.RowSpan)
			}
			cs = min(cs, maxTableColumns-col)
			rs = min(rs, groupEnd[ri]-ri+1)
			for k := 1; k < cs; k++ {
				if !free(ri, col+k) {
					cs = k
					break
				}
			}
		rows:
			for k := 1; k < rs; k++ {
				for x := col; x < col+cs; x++ {
					if !free(ri+k, x) {
						rs = k
						break rows
					}
				}
			}
			if area+rs*cs > maxTableSlots { // fits int: rs <= maxTableRows (65,534), cs <= maxTableColumns (1000)
				tooLarge(fmt.Sprintf("%d slots", maxTableSlots))
				continue
			}
			area += rs * cs // fits int: rs <= maxTableRows (65,534), cs <= maxTableColumns (1000)
			if c.elem != nil && c.node != nil && c.elem.RowSpan > rs && (c.node.Role == "TD" || c.node.Role == "TH") {
				// The structure element counts the rows the cell covers,
				// its span clamped to its row group (HTML Standard,
				// 4.9.11).
				c.elem.RowSpan = rs
			}
			idx := int32(len(td.cells)) //nolint:gosec // fits int32: at most maxTableCells, checked above
			for r := ri; r < ri+rs; r++ {
				for len(occ[r]) < col+cs {
					occ[r] = append(occ[r], -1)
				}
				for x := col; x < col+cs; x++ {
					occ[r][x] = idx
				}
			}
			c.cell = &cellData{row: ri, col: col, rowSpan: rs, colSpan: cs}
			td.cells = append(td.cells, c)
			kept = append(kept, c)
			col += cs
		}
		row.box.kids = kept
	}
	nc := 0
	for _, o := range occ {
		nc = max(nc, len(o))
	}
	for i := len(td.cols) - 1; i >= nc; i-- {
		if colTakesRoom(td.cols[i]) {
			nc = i + 1
			break
		}
	}
	td.cols = td.cols[:min(len(td.cols), nc)]
	if nc > 0 && nr*nc > maxTableSlots { // fits int: nr <= maxTableRows (65,534), nc <= maxTableColumns (1000)
		// The grid is too large: keep the rows that fit.
		tooLarge(fmt.Sprintf("%d slots", maxTableSlots))
		keep := maxTableSlots / nc
		td.truncateRows(keep)
		nr = keep
	}
	td.nCols = nc
	for len(td.cols) < nc {
		td.cols = append(td.cols, tableCol{})
	}
	td.grid = make([]int32, nr*nc) // fits int: nr <= maxTableRows (65,534), nc <= maxTableColumns (1000)
	for i := range td.grid {
		td.grid[i] = -1
	}
	rtl := td.table.st.Direction == css.RTL
	if rtl {
		// The first column is the rightmost one (CSS 2.1, 17.5): the grid
		// is kept in visual order.
		for _, c := range td.cells {
			c.cell.col = nc - c.cell.col - c.cell.colSpan
		}
		for i, j := 0, len(td.cols)-1; i < j; i, j = i+1, j-1 {
			td.cols[i], td.cols[j] = td.cols[j], td.cols[i]
		}
	}
	for i, c := range td.cells {
		cd := c.cell
		for r := cd.row; r < cd.row+cd.rowSpan && r < nr; r++ {
			for x := cd.col; x < cd.col+cd.colSpan; x++ {
				td.grid[r*nc+x] = int32(i) // fits int32: at most maxTableCells
			}
		}
	}
}

// truncateRows keeps the first keep rows of td and the cells that start in
// them, their row spans cut at the last row kept.
func (td *tableData) truncateRows(keep int) {
	if keep >= len(td.rows) {
		return
	}
	for _, r := range td.rows[keep:] {
		r.box.kids = nil
		g := r.group
		kept := g.kids[:0]
		for _, k := range g.kids {
			if k != r.box {
				kept = append(kept, k)
			}
		}
		g.kids = kept
	}
	td.rows = td.rows[:keep]
	cells := td.cells[:0]
	for _, c := range td.cells {
		if c.cell.row < keep {
			c.cell.rowSpan = min(c.cell.rowSpan, keep-c.cell.row)
			cells = append(cells, c)
		}
	}
	td.cells = cells
	// The footer rows were the last ones: they are gone.
	td.headN = min(td.headN, keep)
	td.footN = 0
}

// firstCol reports whether column c starts its column group.
func (td *tableData) firstCol(c int) bool {
	return c == 0 || td.cols[c-1].group != td.cols[c].group
}

// lastCol reports whether column c ends its column group.
func (td *tableData) lastCol(c int) bool {
	return c == td.nCols-1 || td.cols[c+1].group != td.cols[c].group
}

// noRow stands for no row on one side of [tableData.hEdge].
const noRow = -2

// firstRow reports whether row r starts its row group.
func (td *tableData) firstRow(r int) bool {
	return r == 0 || td.rows[r-1].group != td.rows[r].group
}

// lastRow reports whether row r ends its row group.
func (td *tableData) lastRow(r int) bool {
	return r == len(td.rows)-1 || td.rows[r+1].group != td.rows[r].group
}

// hEdge resolves the collapsed border of column c between row above and
// row below (CSS 2.1, 17.6.2.1): -1 above is the table's top edge and the
// row count below its bottom edge; noRow on either side takes nothing
// from it, the side a page break cuts. The rows need not be adjacent: a
// copy of the header meets the row it repeats over.
func (td *tableData) hEdge(above, below, c int) cborder {
	n := len(td.rows)
	ca, cb := td.cellAt(above, c), td.cellAt(below, c)
	if ca != nil && ca == cb {
		return cborder{}
	}
	var r resolver
	col := td.cols[c]
	switch {
	case above == noRow:
	case above < 0:
		r.add(td.table.st.Border[css.Top], originTable)
		if col.group != nil {
			r.add(col.group.st.Border[css.Top], originColGroup)
		}
		if col.col != nil {
			r.add(col.col.st.Border[css.Top], originColumn)
		}
	default:
		if ca != nil && ca.cell.row+ca.cell.rowSpan-1 == above {
			r.add(ca.st.Border[css.Bottom], originCell)
		}
		r.add(td.rows[above].box.st.Border[css.Bottom], originRow)
		if td.lastRow(above) {
			r.add(td.rows[above].group.st.Border[css.Bottom], originRowGroup)
		}
	}
	if below >= n {
		r.add(td.table.st.Border[css.Bottom], originTable)
		if col.group != nil {
			r.add(col.group.st.Border[css.Bottom], originColGroup)
		}
		if col.col != nil {
			r.add(col.col.st.Border[css.Bottom], originColumn)
		}
	} else if below >= 0 {
		if cb != nil && cb.cell.row == below {
			r.add(cb.st.Border[css.Top], originCell)
		}
		r.add(td.rows[below].box.st.Border[css.Top], originRow)
		if td.firstRow(below) {
			r.add(td.rows[below].group.st.Border[css.Top], originRowGroup)
		}
	}
	return r.result()
}

// vEdge resolves the collapsed border, in the row of index row, of the
// grid line before column i, the column count for the last line (CSS
// 2.1, 17.6.2.1). Of two borders that tie on width, style and origin, the
// one of the cell further to the left wins in a left-to-right table and
// the one further to the right in a right-to-left one (rule 5): the
// resolver keeps the first it is given, so the right side goes first
// there. A turned table's grid lies in its flow's frame, whose left is
// the line-left, so the rule holds in a vertical writing mode too.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.10.3 resolves the
//     tie between two 20px solid cell borders of a right-to-left
//     collapsed table for the cell on the right, in horizontal-tb, and
//     for the cell at the inline start in vertical-rl and vertical-lr.
func (td *tableData) vEdge(row, i int) cborder {
	cl, cr := td.cellAt(row, i-1), td.cellAt(row, i)
	if cl != nil && cl == cr {
		return cborder{}
	}
	var r resolver
	rb, g := td.rows[row].box, td.rows[row].group
	before := func() {
		if i == 0 {
			r.add(td.table.st.Border[css.Left], originTable)
			r.add(g.st.Border[css.Left], originRowGroup)
			r.add(rb.st.Border[css.Left], originRow)
			return
		}
		if cl != nil && cl.cell.col+cl.cell.colSpan == i {
			r.add(cl.st.Border[css.Right], originCell)
		}
		if col := td.cols[i-1]; col.col != nil {
			r.add(col.col.st.Border[css.Right], originColumn)
		}
		if col := td.cols[i-1]; col.group != nil && td.lastCol(i-1) {
			r.add(col.group.st.Border[css.Right], originColGroup)
		}
	}
	after := func() {
		if i == td.nCols {
			r.add(td.table.st.Border[css.Right], originTable)
			r.add(g.st.Border[css.Right], originRowGroup)
			r.add(rb.st.Border[css.Right], originRow)
			return
		}
		if cr != nil && cr.cell.col == i {
			r.add(cr.st.Border[css.Left], originCell)
		}
		if col := td.cols[i]; col.col != nil {
			r.add(col.col.st.Border[css.Left], originColumn)
		}
		if col := td.cols[i]; col.group != nil && td.firstCol(i) {
			r.add(col.group.st.Border[css.Left], originColGroup)
		}
	}
	if td.table.st.Direction == css.RTL {
		after()
		before()
	} else {
		before()
		after()
	}
	return r.result()
}

// resolveBorders resolves every collapsed border of the grid and the half
// widths every cell takes on each side (CSS 2.1, 17.6.2).
func (td *tableData) resolveBorders() {
	nr, nc := len(td.rows), td.nCols
	if nc == 0 {
		return
	}
	td.hl = make([]cborder, (nr+1)*nc) // fits int: nr+1 <= 65,535 rows, nc <= maxTableColumns (1000)
	for j := 0; j <= nr; j++ {
		for c := range nc {
			td.hl[j*nc+c] = td.hEdge(j-1, j, c)
		}
	}
	td.vl = make([]cborder, nr*(nc+1)) // fits int: nr <= maxTableRows (65,534), nc+1 <= 1001
	for r := range nr {
		for i := 0; i <= nc; i++ {
			td.vl[r*(nc+1)+i] = td.vEdge(r, i)
		}
	}
	for _, c := range td.cells {
		cd := c.cell
		var h [4]float64
		for x := cd.col; x < cd.col+cd.colSpan; x++ {
			h[css.Top] = max(h[css.Top], td.hl[cd.row*nc+x].w/2)
			h[css.Bottom] = max(h[css.Bottom], td.hl[(cd.row+cd.rowSpan)*nc+x].w/2)
		}
		for r := cd.row; r < cd.row+cd.rowSpan; r++ {
			h[css.Left] = max(h[css.Left], td.vl[r*(nc+1)+cd.col].w/2)
			h[css.Right] = max(h[css.Right], td.vl[r*(nc+1)+cd.col+cd.colSpan].w/2)
		}
		if td.wordLines() {
			// The line below starts at the bottom of the cells' content
			// ([tableData.wordLines]).
			h[css.Bottom] = td.halfAbove(cd.row + cd.rowSpan)
		}
		cd.half = h
	}
}

// wordLines reports a table laid out by Word's rules (css.Style.WordRules)
// in the collapsing model, which draws the horizontal borders of a grid
// line apart from CSS (CSS 2.1, 17.6.2 centres each on the line): each
// starts at the line's top edge, the top of its widest border, and runs
// down from it, so the line's top edge is the bottom of the content of
// the cells above it, whatever the width of their own bottom borders.
//
// # Corpus evidence
//
//   - probe, docx: two rows of five touching cells whose top and bottom
//     borders are single 0.5, single 3, double 1.5, thickThinSmallGap 3
//     and single 6 points: Word prints every top border, and every border
//     between the rows and at the table's bottom, from one top edge, the
//     bottom of the taller cell's text, the row's text on one baseline
//     below the 6-point border.
func (td *tableData) wordLines() bool {
	return td.collapse && td.table.st.WordRules > 0
}

// tableHalves returns half of the table's outer collapsed borders, which
// are its border widths in the collapsing model (CSS 2.1, 17.6.2): the
// first row's for the left and right, the widest of the first row's top
// and the last row's bottom.
func (td *tableData) tableHalves() [4]float64 {
	var h [4]float64
	nr, nc := len(td.rows), td.nCols
	if nr == 0 || nc == 0 {
		for s := range 4 {
			if bs := td.table.st.Border[s].Style; bs != css.BorderNone && bs != css.BorderHidden {
				h[s] = max(clamp(td.table.st.Border[s].Width), 0) / 2
			}
		}
		return h
	}
	h[css.Left] = td.vl[0].w / 2
	h[css.Right] = td.vl[nc].w / 2
	for c := range nc {
		h[css.Top] = max(h[css.Top], td.hl[c].w/2)
		h[css.Bottom] = max(h[css.Bottom], td.hl[nr*nc+c].w/2)
	}
	return h
}
