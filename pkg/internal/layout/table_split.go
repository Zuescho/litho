package layout

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// breakCand is a place a cell's content may break across pages: the top
// of a line box or of an in-flow block box (CSS Fragmentation 3, 4.1,
// class A and C break points). soft reports one that orphans, widows or
// break-before and break-after avoid argue against (4.3).
type breakCand struct {
	y    float64
	soft bool
}

// cellBreaks returns the break points inside the cell c, in flow order,
// at its tentative layout, and reports whether c holds a table. A nested
// table breaks between its rows and between the lines of the cells of a
// row, as a row of the outer table breaks
// ([tableData.splitRow]); a float, an inline block or a replaced box is
// monolithic here: nothing breaks inside it.
func cellBreaks(c *box) ([]breakCand, bool) {
	var out []breakCand
	nested := collectBreaks(c, &out, false, 0)
	slices.SortStableFunc(out, func(a, b breakCand) int { return cmp.Compare(a.y, b.y) })
	return out, nested
}

// collectBreaks adds the break points inside the block container b to
// out, every one soft when soft is set, and reports whether b holds a
// table.
func collectBreaks(b *box, out *[]breakCand, soft bool, depth int) bool {
	if depth > maxTreeDepth {
		return false
	}
	nested := false
	n := len(b.lines)
	orphans, widows := max(b.st.Orphans, 1), max(b.st.Widows, 1)
	for i, l := range b.lines {
		s := soft || i > 0 && (i < orphans || n-i < widows)
		*out = append(*out, breakCand{y: l.y, soft: s})
	}
	var prev *box
	for _, k := range b.kids {
		if k.inline || k.float != css.FloatNone || k.abs || !k.laidOut || (k.kind != kindBlock && k.kind != kindReplaced) {
			continue
		}
		s := soft || prev != nil && avoidsBetween(prev, k)
		*out = append(*out, breakCand{y: k.y, soft: s})
		if k.kind == kindBlock && k.tpart == partNone && !avoidsInside(k) {
			nested = collectBreaks(k, out, soft, depth+1) || nested
		}
		if k.kind == kindBlock && k.tpart == partWrapper {
			nested = true
			if !avoidsInside(k) {
				nestedRowBreaks(k, out, soft, depth+1)
			}
		}
		prev = k
	}
	return nested
}

// wholeSpans calls f with the vertical extent of each line box and each
// box that does not break inside the block container b: a replaced box, a
// float, a nested table, a block that avoids a break inside it.
func wholeSpans(b *box, f func(y0, y1 float64), depth int) {
	if depth > maxTreeDepth {
		return
	}
	for _, l := range b.lines {
		f(l.y, l.y+l.h)
	}
	for _, k := range b.kids {
		if k.inline || k.abs || !k.laidOut || k.kind != kindBlock && k.kind != kindReplaced {
			continue
		}
		if k.kind == kindReplaced || k.float != css.FloatNone || k.tpart != partNone || avoidsInside(k) {
			f(k.y, k.y+k.borderH())
			continue
		}
		wholeSpans(k, f, depth+1)
	}
}

// pieceBreak is the page break a strut opens in a cell that holds a
// table, in the cell's own coordinates: top is where the page piece
// starts and limit the end of the room for content, as [chooseCuts] took
// them. td is the table of the rows a strut meets, blank lets a page edge
// cut the blank height of a block, as [tableData.splitCells] says.
type pieceBreak struct {
	top, limit float64
	td         *tableData
	blank      bool
	// row is the row of td that [box.splitRow] broke at the cut, nil when
	// the cut runs between rows, and end where its piece above the cut
	// ends ([pieceEnd]). kept, when set, takes that end for the cell the
	// break opens in: the foot of its content above the cut is that of
	// the table piece the cut ends.
	row  *box
	end  float64
	kept *keptEnd
	// ix, when set, moves what the breaks move down lazily and reads the
	// break points of the cells around the cuts ([splitIndex]).
	ix *splitIndex
}

// insertStrut opens a gap of d in the box b at flow position cut: every
// line box and box at or below cut moves down, and every box that spans
// cut grows (CSS Fragmentation 3, 4.4: the content after a break
// continues on the next page). It returns what b grows by: d, unless pb
// is set and a row of a nested table spans cut. That row then breaks
// inside its cells as a row of the outer table breaks, each cell's
// content past its own break landing at cut + d, and grows by what its
// tallest cell needs ([box.splitRow]); what follows it moves down by that.
// Without pb, a nested table breaks only between its rows.
func (b *box) insertStrut(cut, d float64, pb *pieceBreak, depth int) float64 {
	if depth > maxTreeDepth {
		return d
	}
	if pb != nil && pb.ix != nil && lazyCapable(b) {
		return b.lazyStrut(cut, d, pb, depth)
	}
	var heads []placedRow
	var tq *pieceBreak
	if pb != nil && b.tpart == partTable && b.tdata != nil {
		q := *pb
		q.td, q.row = b.tdata, nil
		pb, tq = &q, &q
		var h float64
		heads, h = q.td.repeatHead(cut, d, q.limit-q.top)
		d += h
	}
	g := d
	var span *box
	if pb != nil {
		for _, k := range b.kids {
			if k.inline || k.abs || k.float != css.FloatNone || k.kind != kindBlock || k.y >= cut-eps || k.y+k.borderH() <= cut+eps {
				continue
			}
			switch {
			case k.tpart == partRow && pb.td != nil:
				span, g = k, k.splitRow(cut, d, pb, depth+1)
			case k.tpart == partNone || nestedGrid(k):
				span, g = k, k.insertStrut(cut, d, pb, depth+1)
			}
			if span != nil {
				break
			}
		}
	}
	b.h += g
	for _, l := range b.lines {
		if l.y < cut-eps {
			continue
		}
		l.y += g
		for _, it := range l.items {
			if it.atomic != nil {
				it.atomic.shift(0, g)
			}
		}
	}
	if b.outside != nil && b.outside.baseline >= cut-eps {
		b.outside.baseline += g
	}
	for _, k := range b.kids {
		switch {
		case k == span:
		case k.abs:
			if k.sy >= cut-eps {
				k.shift(0, g)
			}
		case k.inline && k.kind == kindInline:
			k.strutInline(cut, g)
		case k.inline:
			if (k.kind == kindText || k.kind == kindBreak) && k.anchorY >= cut-eps {
				k.anchorY += g
			}
		case k.kind == kindBlock || k.kind == kindReplaced:
			switch {
			case k.y >= cut-eps && pb != nil && pb.ix != nil && k.tpart == partRow:
				pb.ix.shiftRow(k, g)
			case k.y >= cut-eps:
				k.shift(0, g)
			case pb == nil && k.y+k.borderH() > cut+eps && k.float == css.FloatNone && k.kind == kindBlock && (k.tpart == partNone || nestedGrid(k)):
				k.insertStrut(cut, d, nil, depth+1)
			}
		case k.kind == kindText || k.kind == kindBreak:
			if k.anchorY >= cut-eps {
				k.anchorY += g
			}
		}
	}
	if tq != nil {
		g += b.splitSpans(cut, cut+d, tq, depth)
		tq.td.breakRuns(cut, cut+d, tq.end, tq.row, heads)
		if tq.kept != nil && tq.row != nil {
			tq.kept.y, tq.kept.set = max(tq.kept.y, tq.end), true
		}
	}
	return g
}

// repeatHead returns the copies of the header rows of the nested table td
// placed at cut + d, where a break at cut through its body moves the rest
// of it, and the room they take above that rest: as a table of the page
// flow repeats its header group on every page it reaches, Writer and
// Chromium repeat a nested table's. A header that would fill half the
// room of a page, room, is not repeated.
//
// # Corpus evidence
//
//   - probe, odt: Writer (Gotenberg 9.10.3) prints a nested table's
//     repeated heading row at the top of each page its rows reach, its
//     body row breaking below it.
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) prints a nested
//     table's thead the same way.
func (td *tableData) repeatHead(cut, d, room float64) ([]placedRow, float64) {
	n := len(td.rows)
	if td.headN == 0 || td.headN >= n-td.footN {
		return nil, 0
	}
	first, last := td.rows[0].box, td.rows[td.headN-1].box
	end := td.rows[n-td.footN-1].box
	if cut < last.y+last.h-eps || cut >= end.y+end.h-eps {
		return nil, 0
	}
	_, vs := td.spacing()
	top := 0.0
	if td.collapse {
		// The copy's top border lies whole below the break, as a copy at
		// the top of a page of the flow does ([tableData.placeRows]).
		top = td.halfAbove(0)
	}
	h := top + last.y + last.h - first.y + vs
	if 2*h > room {
		return nil, 0
	}
	heads := make([]placedRow, td.headN)
	for r := range heads {
		heads[r] = placedRow{r: r, dy: cut + d + top - first.y}
	}
	return heads, h
}

// breakRuns ends the run of rows of the nested table td that a page break
// at cut runs through, as a page break ends the run of a table of the
// page flow ([tableData.placeRows]), and starts the next with the header
// copies heads, then the rows the break moved down to at. A row the break
// runs through, row, lands as two pieces: the one above the cut, down to
// end ([pieceEnd]), and the one from at, which paint their cells sliced or cloned at
// the cut as a split row of the page flow does ([painter.cellRect],
// [painter.collapsedBorders]). The run that the cut leaves whole is kept.
// The work is bounded by the rows of the run the cut runs through.
//
// # Corpus evidence
//
//   - poi/docx 60329.docx: Word closes the bordered box of a nested row it
//     breaks across pages with its bottom border at the foot of pages 1
//     and 2, and opens it with a border at the top of pages 2 and 3.
//   - probe, odt: Writer (Gotenberg 9.10.3) closes a split nested cell
//     with its bottom border and reopens it with its top border on the
//     next page, separated and collapsing models alike, the outer cell's
//     padding and border around it; a repeated nested heading row starts
//     the next page whole below the outer cell's top edges.
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) leaves a split nested
//     cell open at the cut (box-decoration-break: slice), and prints a
//     repeated nested thead with its collapsed top border whole below the
//     page's top.
func (td *tableData) breakRuns(cut, at, end float64, row *box, heads []placedRow) {
	for i := len(td.seqs) - 1; i >= 0; i-- {
		seq := td.seqs[i]
		j := -1
		for k, pr := range seq {
			if pr.dy != 0 {
				continue
			}
			if rb := td.rows[pr.r].box; rb == row && (!pr.piece || pr.y0 < cut-eps) || td.top(pr) >= cut-eps {
				j = k
				break
			}
		}
		if j < 0 {
			if len(seq) > 0 {
				return
			}
			continue
		}
		head := seq[:j:j]
		tail := make([]placedRow, 0, len(heads)+len(seq)-j+1)
		tail = append(tail, heads...)
		if pr := seq[j]; row != nil && td.rows[pr.r].box == row && td.top(pr) < cut-eps {
			above := pr
			if !above.piece {
				above = placedRow{r: pr.r, piece: true, y0: row.y, first: true}
			}
			above.y1, above.cutBottom = end, true
			head = append(head, above)
			tail = append(tail, placedRow{r: pr.r, piece: true, y0: at, y1: row.y + row.h, cutTop: true})
			j++
		}
		tail = append(tail, seq[j:]...)
		if len(head) == 0 {
			td.seqs[i] = tail
			return
		}
		td.seqs[i] = head
		td.seqs = slices.Insert(td.seqs, i+1, tail)
		return
	}
}

// keptEnd is the end of the table pieces a page break leaves above the
// cut inside a cell, set when the break runs through a table's row.
type keptEnd struct {
	y   float64
	set bool
}

// at returns the end the break leaves, cut when it ran through no row.
func (k keptEnd) at(cut float64) float64 {
	if k.set {
		return k.y
	}
	return cut
}

// splitSpans breaks each cell of the nested table box t that spans rows
// across a page break at cut, once the break has moved the rows below it
// to land: as a cell of one row breaks ([box.splitRow]), its content
// breaks at its last break point that fits the piece pb gives and what
// follows lands at land. A cell whose content then passes the last row it
// spans grows that row, the rows below it moving down, unless
// td.spansOverflow; splitSpans returns what the table grows by. A cell
// that spans rows grows to the bottom of its last row. Under Word's rules
// a cell that clones its decorations closes and opens at the cut, beside
// the piece of the row the cut runs through. The work is bounded by the
// table's cells and, for each that spans the cut, its lines and blocks.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) breaks a nested cell
//     of 30 lines spanning two rows between its lines at the page's end,
//     the second row and the rest of the cell's lines starting the next
//     page; the cell keeps the height it has unbroken (171.5 pt on page
//     1, 191.2 on page 2, 364 in all), its last line running 2 pt into
//     its bottom padding.
//   - probe, docx: t1-docx-span-cut V2: Word closes a nested cell merged
//     down over two rows with its bottom border at 710.73 pt, where the
//     page's end breaks it beside the second row, whose cell closes there
//     too, and opens both with their top borders at 73.53 pt on the next
//     page, 1 pt inside the outer cell's.
func (t *box) splitSpans(cut, land float64, pb *pieceBreak, depth int) float64 {
	td := pb.td
	grow := 0.0
	var cloned []*box
	defer func() {
		for _, c := range cloned {
			c.cell.cuts = append(c.cell.cuts, spanCut{end: pb.end, at: land})
		}
	}()
	for _, c := range td.cells {
		cd := c.cell
		if cd.rowSpan < 2 || c.y >= cut-eps || td.exactCell(c) {
			continue
		}
		lr := cd.row + cd.rowSpan - 1
		last := td.rows[lr].box
		if last.y+last.h <= cut+eps {
			continue
		}
		sc := td.spanCell(c, pb.blank, pb.ix)
		base := c.y
		if chooseCuts([]*splitCell{sc}, pb.top-base, pb.limit-base, true) {
			pe := base + pieceEnd([]*splitCell{sc}, pb.limit-base)
			if pb.kept != nil {
				// The cell's piece ends below what it keeps above the cut.
				pb.kept.y, pb.kept.set = max(pb.kept.y, pe), true
			}
			if sc.clone && td.table.st.WordRules > 0 {
				// Word closes the cell at the end of the piece of the row
				// the cut runs through and opens it where the rest lands,
				// the row breaking in two pieces there
				// ([tableData.breakRuns], [painter.spanFragments]).
				for r := cd.row; r <= lr && pb.row == nil; r++ {
					if rb := td.rows[r].box; rb.y < cut-eps && rb.y+rb.h > cut+eps {
						pb.row = rb
					}
				}
				pb.end = max(pb.end, pe)
				cloned = append(cloned, c)
			}
			if di := land - base + sc.head - sc.cut; di >= 0 {
				q := *pb
				q.limit -= sc.tail
				q.row, q.kept = nil, nil
				c.insertStrut(base+sc.cut, di, &q, depth+1)
			}
		}
		end := 0.0
		if pb.ix != nil {
			end = max(end, pb.ix.wholeEnd(c, 0, 0))
		} else {
			wholeSpans(c, func(_, y1 float64) { end = max(end, y1) }, 0)
		}
		need := end + c.pd[css.Bottom] + c.bd[css.Bottom] - (last.y + last.h)
		if need > eps && !td.exactRow(lr) && !td.spansOverflow {
			td.growRow(t, lr, need)
			grow += need
		}
		c.h = max(c.h, last.y+last.h-c.y-vEdges(c))
	}
	return grow
}

// spanCell returns the cell c of td, which spans rows, to break as
// [tableData.liveCells] returns the cells of one row, relative to its top.
func (td *tableData) spanCell(c *box, blank bool, ix *splitIndex) *splitCell {
	sc := &splitCell{c: c, blank: blank}
	sc.tail, sc.head = td.cloneEdges(c)
	sc.clone = td.clones(c)
	sc.closing = sc.clone && td.tallKept > 0
	if ix != nil {
		sc.ix, sc.tree, sc.base = ix, true, c.y
		sc.end = max(0, ix.wholeEnd(c, 0, 0)-c.y)
		sc.bottom = sc.end + c.pd[css.Bottom] + c.bd[css.Bottom]
		return sc
	}
	cands, nested := cellBreaks(c)
	for _, k := range cands {
		sc.cands = append(sc.cands, breakCand{y: k.y - c.y, soft: k.soft})
	}
	sc.live = nested
	wholeSpans(c, func(y0, y1 float64) {
		sc.whole = append(sc.whole, [2]float64{y0 - c.y, y1 - c.y})
		sc.end = max(sc.end, y1-c.y)
	}, 0)
	sc.bottom = sc.end + c.pd[css.Bottom] + c.bd[css.Bottom]
	return sc
}

// growRow makes row r of the table box t, whose data is td, by taller, the
// cells that end in it with it, and moves the rows below it, their row
// groups and the pieces of their split rows down by by; t grows by by.
func (td *tableData) growRow(t *box, r int, by float64) {
	row := td.rows[r].box
	bottom := row.y + row.h
	row.h += by
	for _, c := range td.cells {
		if c.cell.row+c.cell.rowSpan-1 == r {
			c.h += by
		}
	}
	for _, g := range td.groups {
		switch {
		case g.y >= bottom-eps:
			g.shift(0, by)
		case g.y+g.h > row.y+eps:
			g.h += by
			for _, k := range g.kids {
				if k.y >= bottom-eps {
					k.shift(0, by)
				}
			}
		}
	}
	for _, seq := range td.seqs {
		for i := range seq {
			if seq[i].piece && seq[i].y0 >= bottom-eps {
				seq[i].y0 += by
				seq[i].y1 += by
			}
		}
	}
	t.h += by
}

// shiftPieces moves the pieces of the split rows of td down by dy, as a
// shift of the table moves its rows: a piece holds its bounds in the flow.
func (td *tableData) shiftPieces(dy float64) {
	if dy == 0 {
		return
	}
	for _, seq := range td.seqs {
		for i := range seq {
			if seq[i].piece {
				seq[i].y0 += dy
				seq[i].y1 += dy
			}
		}
	}
}

// splitRow breaks the row b of the nested table pb.td, which spans cut,
// for the page piece pb gives, as [tableData.splitCells] and
// [chooseCuts] break a row of the outer table: each cell breaks at its
// last break point whose content fits pb.limit and its content past it
// lands at cut + d, the cells that fit stay whole. It returns what the
// row grows by, the room its tallest cell needs. A row no cell of which
// keeps content above the break moves down whole to cut + d; one that
// fits stays, what follows it moving to cut + d.
func (b *box) splitRow(cut, d float64, pb *pieceBreak, depth int) float64 {
	td := pb.td
	r := slices.IndexFunc(td.rows, func(row tableRow) bool { return row.box == b })
	land := cut + d
	if r < 0 || !td.breaksInside(r) {
		g := land - b.y
		b.shift(0, g)
		return g
	}
	cells := td.liveCells(r, pb.blank, pb.ix)
	if !chooseCuts(cells, pb.top-b.y, pb.limit-b.y, true) {
		fits := true
		for _, sc := range cells {
			fits = fits && sc.end <= pb.limit-b.y+metricSlack
		}
		if fits {
			return max(land-(b.y+b.h), 0)
		}
		g := land - b.y
		b.shift(0, g)
		return g
	}
	pb.row, pb.end = b, b.y+pieceEnd(cells, pb.limit-b.y)
	grow := 0.0
	for _, sc := range cells {
		if !sc.has {
			continue
		}
		if di := land - b.y + sc.head - sc.cut; di >= 0 {
			// The tables inside the cell end their pieces above its
			// cloned bottom edges.
			q := *pb
			q.limit -= sc.tail
			var kept keptEnd
			q.kept = &kept
			sc.grown = sc.c.insertStrut(b.y+sc.cut, di, &q, depth+1)
			sc.kept = kept.at(b.y+sc.cut) - b.y
			grow = max(grow, sc.bottom+sc.grown-b.h)
		}
	}
	for _, sc := range cells {
		sc.c.h += grow - sc.grown
	}
	b.h += grow
	return grow
}

// strutInline moves the anchors of the inline box b and of what it holds
// at or below cut down by d, the blocks inside it as [box.insertStrut]
// does.
func (b *box) strutInline(cut, d float64) {
	if b.anchorY >= cut-eps {
		b.anchorY += d
	}
	for _, k := range b.kids {
		switch {
		case k.kind == kindInline:
			k.strutInline(cut, d)
		case k.float != css.FloatNone || k.abs:
			if k.y >= cut-eps || k.abs && k.sy >= cut-eps {
				k.shift(0, d)
			}
		case k.kind == kindText || k.kind == kindBreak:
			if k.anchorY >= cut-eps {
				k.anchorY += d
			}
		}
	}
}

// splitCell is a cell of a row being split across pages, its positions
// relative to the row top as the struts already opened leave them.
type splitCell struct {
	c *box
	// cands are the break points, end the bottom of the content and
	// bottom the bottom of the border box.
	cands       []breakCand
	end, bottom float64
	// cut is where the current break cuts the cell, valid when has.
	cut float64
	has bool
	// tail and head are the room a cell that clones its decorations at a
	// break keeps for its bottom border and padding before a cut, and for
	// its top ones after it; clone reports such a cell.
	tail, head float64
	clone      bool
	// closing reports a cell that clones its decorations in a table
	// under Writer's rules: its last line stays on a page only with the
	// cell's bottom border and padding under it ([chooseCuts]).
	closing bool
	// kept is the foot of the content the cell keeps above its cut: the
	// cut, or the end of the piece of a table the cut runs through.
	kept float64
	// whole are the spans of the cell's content nothing cuts through: its
	// line boxes and its monolithic boxes, relative to the row top. When
	// blank is set, a page edge outside them cuts the blank height of a
	// block (see [chooseCuts]).
	whole [][2]float64
	blank bool
	// live marks a cell that holds a table: a break opens its strut at
	// once ([splitCell.open]), top and limit holding the piece its cut
	// was chosen for, and grown what the strut grew the cell by.
	live              bool
	top, limit, grown float64
	// span marks a cell spanning rows that a break through one of them
	// cuts: rel is the top of its first row and from the top of the
	// fragment of it on the page, relative to the top of the row that
	// breaks ([tableData.spanPart]).
	span      bool
	rel, from float64
	// lazyFrom and lazyBy defer what [splitCell.open] moves: the break
	// points from lazyFrom on lie lazyBy below what cands holds. wholeIdx
	// indexes whole for [splitCell.slices], built when first needed.
	lazyFrom int
	lazyBy   float64
	wholeIdx *spanIndex
	// tree marks a cell whose break points ix reads from its content
	// around each cut ([splitCell.load]), base being the position its
	// positions are relative to.
	ix   *splitIndex
	tree bool
	base float64
}

// load reads the break points of the cell sc that a cut from top to limit
// chooses among, relative to the row top, from its content: those
// between them, and the first one below top when none is.
func (sc *splitCell) load(top, limit float64) {
	// A margin past both ends leaves the comparisons to chooseCuts.
	const margin = 1e-3
	var abs []breakCand
	sc.ix.cands(sc.c, 0, top-eps-margin+sc.base, limit+metricSlack+margin+sc.base, false, 0, &abs)
	slices.SortStableFunc(abs, func(a, b breakCand) int { return cmp.Compare(a.y, b.y) })
	sc.cands = sc.cands[:0]
	for _, k := range abs {
		sc.cands = append(sc.cands, breakCand{y: k.y - sc.base, soft: k.soft})
	}
	sc.lazyFrom, sc.lazyBy = len(sc.cands), 0
	if n := len(sc.cands); n == 0 || sc.cands[n-1].y < top-eps {
		if y := sc.ix.firstCand(sc.c, 0, limit+metricSlack+margin+sc.base, 0); !math.IsInf(y, 1) {
			sc.cands = append(sc.cands, breakCand{y: y - sc.base})
			sc.lazyFrom = len(sc.cands)
		}
	}
}

// candY returns the position of the i-th break point of sc.
func (sc *splitCell) candY(i int) float64 {
	if i >= sc.lazyFrom {
		return sc.cands[i].y + sc.lazyBy
	}
	return sc.cands[i].y
}

// candAt returns the index of the first break point of sc at or below y,
// len(sc.cands) when none is: the break points lie in flow order, and the
// struts [splitCell.open] opens move a run of the last ones down together.
func (sc *splitCell) candAt(y float64) int {
	return sort.Search(len(sc.cands), func(i int) bool { return sc.candY(i) >= y })
}

// splitCells returns the cells of row r of td to split, aligned at their
// top or on the row's baseline: a cell broken across pages does not
// align in the middle or at the bottom. blank lets a page edge cut the
// blank height of a block in a cell, as Chromium cuts a row that does not
// fit what is left of its page.
func (td *tableData) splitCells(r int, blank bool) []*splitCell {
	var out []*splitCell
	for _, c := range td.cells {
		cd := c.cell
		if cd.row != r || cd.rowSpan > 1 || td.exactCell(c) {
			// An exact row clips what it cannot hold: nothing breaks. A
			// cell spanning rows breaks as [tableData.spanPart] says.
			continue
		}
		off := 0.0
		if vaKind(c.st) == css.Baseline && cd.hasBase && r < len(td.rowHasBase) && td.rowHasBase[r] {
			off = max(td.rowBase[r]-cd.base, 0)
		}
		cd.off = off
		sc := &splitCell{c: c, end: cd.contentEnd - c.y + off, bottom: cd.natH + off, blank: blank}
		sc.tail, sc.head = td.cloneEdges(c)
		sc.clone = td.clones(c)
		sc.closing = sc.clone && td.tallKept > 0
		cands, nested := cellBreaks(c)
		for _, k := range cands {
			sc.cands = append(sc.cands, breakCand{y: k.y - c.y + off, soft: k.soft})
		}
		sc.live = nested
		wholeSpans(c, func(y0, y1 float64) {
			sc.whole = append(sc.whole, [2]float64{y0 - c.y + off, y1 - c.y + off})
		}, 0)
		out = append(out, sc)
	}
	return out
}

// cloneEdges returns the room the cell c of td keeps for its bottom
// border and padding before a break and for its top ones after it when it
// clones its decorations at a break, none when it slices them.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) breaks a cell of
//     box-decoration-break: clone in the separated model with its 2pt
//     bottom border at the page's foot and its next lines below its top
//     border and 3pt padding on the next page; in the collapsing model it
//     clones the padding alone.
func (td *tableData) cloneEdges(c *box) (tail, head float64) {
	if c.st.BoxDecorationBreak == css.DecorationClone {
		// The CSS value: each piece runs to the page's end ([pieceEnd]).
		if td.collapse {
			return c.pd[css.Bottom], c.pd[css.Top]
		}
		return c.bd[css.Bottom] + c.pd[css.Bottom], c.bd[css.Top] + c.pd[css.Top]
	}
	if !td.clones(c) {
		return 0, 0
	}
	// Writer draws a split cell's borders whole on every page, its
	// content clear of them.
	k := 1.0
	if td.collapse {
		// A collapsed border's cell holds half of it; the cloned line
		// lies whole on the piece's side of the cut.
		k = 2
	}
	return float64(k*c.bd[css.Bottom]) + c.pd[css.Bottom], float64(k*c.bd[css.Top]) + c.pd[css.Top]
}

// clones reports a cell c of td that clones its decorations at a page
// break (css.DecorationCloneAll): its own value, or in the collapsing
// model the table's.
func (td *tableData) clones(c *box) bool {
	return c.st.BoxDecorationBreak == css.DecorationCloneAll || td.collapse && td.table.st.BoxDecorationBreak == css.DecorationCloneAll
}

// pieceEnd returns where the piece of a row whose cells break as cells
// say ends, relative to the row top, the page's room ending at limit: a
// row of cells that clone their decorations ends below the content each
// keeps above its cut and its bottom edges, or at the bottom of a cell
// that does not break, and the cut's line lies there; a row that slices
// them runs to the page's end.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlimport/tdf109053.docx: Word draws the bottom
//     border of a row it breaks across pages 0.3 pt below the last line
//     it keeps on page 1, 30 pt above the page's foot.
//   - poi/docx 60329.docx: Word closes the box of a nested row broken
//     across pages 0.3 pt below its last line on each page.
//   - probe, odt: Writer (Gotenberg 9.10.3) draws a split cell's bottom
//     border below its last kept line and its padding, top-level and
//     nested, 2 to 8 pt above the page's foot.
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) runs a split cell's
//     background to the page's foot.
func pieceEnd(cells []*splitCell, limit float64) float64 {
	end := 0.0
	for _, sc := range cells {
		if !sc.clone {
			return limit
		}
		if sc.has {
			end = max(end, sc.kept+sc.tail)
		} else {
			end = max(end, sc.bottom)
		}
	}
	return min(end, limit)
}

// liveCells returns the cells of row r of td to split, as
// [tableData.splitCells] does, from the row as placed: a nested table's
// rows are placed before the outer row breaks. A cell's content ends at
// the bottom of its last line or monolithic box.
func (td *tableData) liveCells(r int, blank bool, ix *splitIndex) []*splitCell {
	row := td.rows[r].box
	var out []*splitCell
	for _, c := range row.kids {
		if c.tpart != partCell || c.cell == nil || c.cell.rowSpan != 1 || td.exactCell(c) {
			continue
		}
		sc := &splitCell{c: c, blank: blank}
		sc.tail, sc.head = td.cloneEdges(c)
		sc.clone = td.clones(c)
		sc.closing = sc.clone && td.tallKept > 0
		if ix != nil {
			sc.ix, sc.tree, sc.base = ix, true, row.y
			sc.end = max(0, ix.wholeEnd(c, 0, 0)-row.y)
			sc.bottom = sc.end + c.pd[css.Bottom] + c.bd[css.Bottom]
			out = append(out, sc)
			continue
		}
		cands, nested := cellBreaks(c)
		for _, k := range cands {
			sc.cands = append(sc.cands, breakCand{y: k.y - row.y, soft: k.soft})
		}
		sc.live = nested
		wholeSpans(c, func(y0, y1 float64) {
			sc.whole = append(sc.whole, [2]float64{y0 - row.y, y1 - row.y})
			sc.end = max(sc.end, y1-row.y)
		}, 0)
		sc.bottom = sc.end + c.pd[css.Bottom] + c.bd[css.Bottom]
		out = append(out, sc)
	}
	return out
}

// chooseCuts picks where each cell of cells breaks for a page piece of the
// row from top to limit, relative to the row top: the last break point
// whose content above fits and that orphans and widows allow (CSS 2.1,
// 13.3.3). A cell whose content fits does not break; a closing cell's
// content fits only with its bottom border and padding under it. moveAll
// lets a cell with no such break point move its whole content to the
// next piece;
// without it, as at the top of a page, the last break point that fits
// serves even against orphans and widows. It reports whether some cell keeps content
// in the piece; when none does, no cell breaks. A cell that lets a page
// edge cut a blank height breaks at limit when no line and no monolithic
// box runs through it.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) prints a table cell
//     holding two 1in blocks, 3px below the top of a 2in page area, with
//     189px of the second block on that page and its last 3px on the
//     next, as it prints the same blocks in a div.
//   - wpt: CSS2/pagination/rowgroup-page-break-inside-avoid-2-print and
//     -8-print break so in Chromium, test and reference alike.
//   - wpt, CSS2/pagination/rowgroup-page-break-inside-avoid-7-print.html:
//     Chromium fills the page with the first row of a row group of
//     page-break-inside: avoid taller than a page and the first block of
//     its second row, cut at the page edge.
//   - wpt, CSS2/pagination/table-page-break-inside-avoid-6-print.html:
//     Chromium keeps the rows of a table of page-break-inside: avoid
//     taller than a page on the page of its caption, cut at its edge.
//   - probe, odt: Writer (Gotenberg 9.10.3) prints a kept row of a cell
//     of 3pt padding and 2pt border holding 40 lines of 12pt on pages of
//     260pt of body as 19, 20 and 1 lines: the 21st line of page 2 would
//     end 3pt above the page's bottom, its padding and border past it.
func chooseCuts(cells []*splitCell, top, limit float64, moveAll bool) bool {
	kept := false
	for _, sc := range cells {
		sc.has = false
		end := sc.end
		if sc.closing {
			end += sc.tail
		}
		if end <= limit+metricSlack {
			continue
		}
		limit := limit - sc.tail
		top := top
		if sc.span {
			// A cell spanning rows from above keeps on the page what it
			// holds beside them.
			top = min(top, sc.from)
		}
		sc.top, sc.limit = top, limit
		if sc.tree {
			sc.load(top, limit)
		}
		first := sc.candAt(top - eps)
		if first == len(sc.cands) {
			continue
		}
		firstY := sc.candY(first)
		hard, soft := -1, -1
		for i := first + 1; i < len(sc.cands); i++ {
			y := sc.candY(i)
			if y > limit+metricSlack {
				break
			}
			if y <= firstY+eps {
				continue
			}
			soft = i
			if !sc.cands[i].soft {
				hard = i
			}
		}
		switch {
		case sc.blank && limit > firstY+eps && sc.slices(limit):
			// The page edge runs through the blank height of a block, past
			// the content above it: the block breaks there and nothing
			// moves (CSS Fragmentation 3, 4.1), as Chromium breaks it.
			sc.cut, sc.has = limit, true
			kept = true
		case hard >= 0:
			sc.cut, sc.has = sc.candY(hard), true
			kept = true
		case moveAll:
			// Orphans and widows rather move the content whole.
			sc.cut, sc.has = firstY, true
		case soft >= 0:
			sc.cut, sc.has = sc.candY(soft), true
			kept = true
		}
		sc.kept = sc.cut
	}
	if !kept {
		for _, sc := range cells {
			sc.has = false
		}
	}
	return kept
}

// slices reports whether y runs through none of the spans of sc that do
// not break.
func (sc *splitCell) slices(y float64) bool {
	if sc.tree {
		return !sc.ix.crosses(sc.c, 0, y+sc.base, 0)
	}
	if len(sc.whole) <= spanScanMax {
		for _, w := range sc.whole {
			if w[0] < y-eps && w[1] > y+eps {
				return false
			}
		}
		return true
	}
	if sc.wholeIdx == nil {
		sc.wholeIdx = newSpanIndex(sc.whole)
	}
	return !sc.wholeIdx.crosses(y)
}

// spanScanMax is the most spans [splitCell.slices] reads one by one; past
// it, a page cut of a long cell would read them all at every page, and an
// index answers in a search.
const spanScanMax = 32

// spanIndex answers which spans a position runs through: the spans sorted
// by their top, and the lowest bottom among the first k of them.
type spanIndex struct {
	top, bottom []float64
}

// newSpanIndex indexes the spans w.
func newSpanIndex(w [][2]float64) *spanIndex {
	s := slices.Clone(w)
	slices.SortFunc(s, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	idx := &spanIndex{top: make([]float64, len(s)), bottom: make([]float64, len(s))}
	for i, v := range s {
		idx.top[i], idx.bottom[i] = v[0], v[1]
		if i > 0 {
			idx.bottom[i] = max(v[1], idx.bottom[i-1])
		}
	}
	return idx
}

// crosses reports whether y runs through a span: one whose top lies above
// it and whose bottom below it, by more than eps each.
func (idx *spanIndex) crosses(y float64) bool {
	n := sort.Search(len(idx.top), func(i int) bool { return idx.top[i] >= y-eps })
	return n > 0 && idx.bottom[n-1] > y+eps
}

// open opens the strut that moves the content of sc from its cut to at,
// relative to the row top. A cell that holds no table records it, to
// open at the cell's final place; one that holds a table opens it in
// place, the rows of its tables breaking for the piece chosen, and reads
// its break points again.
func (sc *splitCell) open(at float64) {
	d := at + sc.head - sc.cut
	cd := sc.c.cell
	if sc.live && d >= 0 {
		// A break at the page edge moves nothing, but a nested table's
		// header still repeats below it.
		base := sc.c.y - cd.off - sc.rel
		var kept keptEnd
		g := sc.c.insertStrut(base+sc.cut, d, &pieceBreak{top: base + sc.top, limit: base + sc.limit, blank: sc.blank, kept: &kept, ix: sc.ix}, 0)
		sc.kept = kept.at(base+sc.cut) - base
		sc.end += g
		sc.bottom += g
		cd.contentEnd += g
		cd.natH += g
		if sc.ix != nil {
			// The next cut reads the break points around it.
			sc.tree, sc.base = true, base
			return
		}
		cands, _ := cellBreaks(sc.c)
		sc.cands = sc.cands[:0]
		for _, k := range cands {
			sc.cands = append(sc.cands, breakCand{y: k.y - base, soft: k.soft})
		}
		sc.lazyFrom, sc.lazyBy = 0, 0
		sc.whole, sc.wholeIdx = sc.whole[:0], nil
		wholeSpans(sc.c, func(y0, y1 float64) {
			sc.whole = append(sc.whole, [2]float64{y0 - base, y1 - base})
		}, 0)
		return
	}
	if d <= 0 {
		return
	}
	cd.struts = append(cd.struts, cellStrut{at: sc.cut - sc.rel, d: d})
	// The break points at or below the cut move down by d: the last ones,
	// moved together with those the cuts above moved.
	from := sc.candAt(sc.cut - eps)
	for i := sc.lazyFrom; i < from; i++ {
		sc.cands[i].y += sc.lazyBy
	}
	for i := from; i < sc.lazyFrom; i++ {
		sc.cands[i].y += d
	}
	sc.lazyFrom, sc.lazyBy = max(from, sc.lazyFrom), sc.lazyBy+d
	sc.end += d
	sc.bottom += d
}

// nestedRowBreaks adds the tops of the rows of the table whose wrapper is
// w, but its first, to out: a nested table breaks between its rows. A row
// that avoids a break before it argues against the break. The break
// points of the cells of each body row that may break follow its top, soft in a row that avoids a break inside it: such a row
// moves to the next page whole when it fits there, and breaks inside when
// it does not (CSS Fragmentation 3, 4.4).
//
// # Corpus evidence
//
//   - poi/docx 60329.docx: Word ends page 1 inside the "Secondary" row of
//     a nested table, after the third item of its cell, and page 2 inside
//     the "Secondary, Immunogenicity" row, between two lines of one
//     paragraph: three pages.
//   - probe, odt: Writer (Gotenberg 9.10.3) breaks a nested row of 15 and
//     of 30 lines between its lines at the page end, the cells of the
//     row that fit staying whole; one of 60 lines breaks on every page
//     it reaches; one that does not break across pages moves to the next
//     page whole, where it fits.
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) prints the same
//     tables the same way; a row of break-inside: avoid taller than a
//     page moves to the next page, then breaks.
func nestedRowBreaks(w *box, out *[]breakCand, soft bool, depth int) {
	for _, t := range w.kids {
		if t.tpart != partTable || t.tdata == nil {
			continue
		}
		td := t.tdata
		for i, r := range td.rows {
			if r.box == nil || !r.box.laidOut {
				continue
			}
			if i > 0 {
				prev := td.rows[i-1].box
				// A break right below the header group leaves it alone.
				s := soft || prev != nil && avoidsBetween(prev, r.box) || avoidsInside(t) || i == td.headN
				*out = append(*out, breakCand{y: r.box.y, soft: s})
			}
			if !td.breaksInside(i) {
				continue
			}
			s := soft || (avoidsInside(r.box) || avoidsInside(t)) && !td.breaksKept(r.box)
			for _, c := range r.box.kids {
				if c.tpart == partCell && c.cell != nil && c.cell.rowSpan == 1 && !td.exactCell(c) {
					start := len(*out)
					collectBreaks(c, out, s, depth+1)
					// A break before the cell's first content, its first
					// block and its first line alike, leaves only the row's
					// top edge above it: the row's top stands for it.
					if start < len(*out) {
						first := (*out)[start].y
						for _, k := range (*out)[start+1:] {
							first = min(first, k.y)
						}
						kept := (*out)[:start]
						for _, k := range (*out)[start:] {
							if k.y > first+eps {
								kept = append(kept, k)
							}
						}
						*out = kept
					}
				}
			}
		}
	}
}

// breaksKept reports a row of the nested table td that avoids a break
// inside it and is taller than a page: under Writer's rules it breaks
// where it stands, as a row that may break does, where Chromium moves it
// to the next page first ([tableData.tallKept]).
//
// # Corpus evidence
//
//   - probe, odt: Writer (Gotenberg 9.10.3) breaks a nested row of 40
//     lines that does not break across pages on the page it starts on,
//     whatever room it finds there: 0 to 18 lines of text above the
//     table on a 260 pt page area leave 17 to 1 of its lines on page 1.
//     A nested row of that kind that fits a page moves to the next page
//     whole.
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) moves a nested row of
//     break-inside: avoid taller than a page to the next page, then
//     breaks it.
func (td *tableData) breaksKept(row *box) bool {
	return td.tallKept > 0 && row.h > td.tallKept+eps
}

// breaksInside reports a row r of td that a page break may run through:
// a body row, not a header or footer row, nor one of an exact height.
func (td *tableData) breaksInside(r int) bool {
	return r >= td.headN && r < len(td.rows)-td.footN && !td.exactRow(r)
}

// nestedGrid reports a box of a nested table that a strut opened between
// two of its rows grows: its wrapper, its table box, a row group. Its rows
// below the strut move down whole.
func nestedGrid(b *box) bool {
	return b.tpart == partWrapper || b.tpart == partTable || b.tpart == partRowGroup
}

// spanParts returns the cells of td spanning rows that row r, whose top
// lands at rowTop, is one of, to break with its own cells where a page
// cuts the row ([tableData.spanPart]): such a cell breaks between its
// lines at the page's end and the rows beside it stay where they stand,
// as a row breaks inside its cells (CSS Fragmentation 3, 4.4).
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf128959.docx: Word keeps the three rows
//     beside a merged cell of three rows on page 1 and breaks the merged
//     cell's paragraph between its lines at the page's end, the last row
//     continuing on page 2.
//   - probe, odt: Writer (Gotenberg 9.10.3) prints a cell of 30 and of 60
//     lines spanning two rows of 3 lines with both rows on page 1, the
//     cell broken at each page's end, the last row holding the rest; with
//     a first row of 24 lines, both cells break at the page's end and the
//     second row follows the first on page 2; with a heading row, its
//     copy heads each page.
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) prints the same tables
//     with the rows at the heights it shares out, the row the page's end
//     runs through sliced there, the spanning cell broken between its
//     lines beside it.
func (td *tableData) spanParts(r int, rowTop float64, blank bool) []*splitCell {
	var out []*splitCell
	for _, c := range td.cells {
		cd := c.cell
		if cd.rowSpan < 2 || cd.row > r || cd.row+cd.rowSpan <= r || td.exactCell(c) || wordTurnedSpan(c) {
			// A cell turning its text by Word's rules breaks nowhere: its
			// lines lie on its first page ([engine.layoutTurnedSpans]).
			continue
		}
		top := rowTop
		if cd.row < r {
			top = td.rows[cd.row].box.y
		}
		from := top
		if n := len(cd.cuts); n > 0 {
			from = cd.cuts[n-1].at
		}
		out = append(out, td.spanPart(c, top-rowTop, from-rowTop, blank))
	}
	return out
}

// spanPart returns the cell c of td, which spans rows, to break as
// [tableData.splitCells] returns the cells of one row, its positions
// relative to a row rel below the top of its first row and the struts
// earlier breaks opened in it applied; from is the top of its fragment on
// the page, relative to the same row.
func (td *tableData) spanPart(c *box, rel, from float64, blank bool) *splitCell {
	cd := c.cell
	sc := &splitCell{c: c, blank: blank, span: true, rel: rel, from: from}
	sc.tail, sc.head = td.cloneEdges(c)
	sc.clone = td.clones(c)
	sc.closing = sc.clone && td.tallKept > 0
	// at maps a position y below the cell's top to the row's, past the
	// struts opened above it.
	at := func(y float64) float64 { return y + rel }
	if len(cd.struts) > 0 {
		pos, d := make([]float64, len(cd.struts)), make([]float64, len(cd.struts))
		for k, st := range cd.struts {
			pos[k], d[k] = st.at, st.d
		}
		run := newStrutRun(pos, d)
		at = func(y float64) float64 { return y + run.shiftOf(y) + rel }
	}
	cands, nested := cellBreaks(c)
	for _, k := range cands {
		sc.cands = append(sc.cands, breakCand{y: at(k.y - c.y), soft: k.soft})
	}
	sc.live = nested
	wholeSpans(c, func(y0, y1 float64) {
		a := at(y0 - c.y)
		sc.whole = append(sc.whole, [2]float64{a, a + y1 - y0})
		sc.end = max(sc.end, a+y1-y0)
	}, 0)
	sc.bottom = max(sc.end+c.pd[css.Bottom]+c.bd[css.Bottom], at(cd.natH))
	return sc
}

// cutSpans breaks each cell of td spanning rows across the grid line above
// row r, where a page whose room ends at limit ends and row r starts the
// next page at at: as a row breaks inside its cells, the cell's content
// breaks at its last break point that fits ([chooseCuts]) and what
// follows lands at at, beside row r. Unless td.spansOverflow, the last row
// the cell spans grows to hold it, rowH holding the rows' heights and gap
// the spacing between them. The work is bounded by the table's cells and,
// for each that spans the line, its lines and blocks.
func (td *tableData) cutSpans(r int, limit, at float64, rowH []float64, gap float64, blank bool) {
	for _, c := range td.cells {
		cd := c.cell
		last := cd.row + cd.rowSpan - 1
		if cd.rowSpan < 2 || cd.row >= r || last < r {
			// A cell of exact rows moves its lines too: they show past
			// the rows on the next page.
			continue
		}
		top := td.rows[cd.row].box.y
		if wordTurnedSpan(c) {
			// Its lines lie on its first page ([engine.layoutTurnedSpans]):
			// the cut ends its box under the rows above r and grows none.
			end := td.rows[r-1].box.y + rowH[r-1]
			cd.cuts = append(cd.cuts, spanCut{end: end, at: at})
			continue
		}
		from := top
		if n := len(cd.cuts); n > 0 {
			from = cd.cuts[n-1].at
		}
		sc := td.spanPart(c, 0, from-top, blank)
		cells := []*splitCell{sc}
		// The rows moved: the cell breaks at the last break point that
		// fits, against orphans and widows if it must.
		if !chooseCuts(cells, from-top, limit-top, false) {
			continue
		}
		cd.split, cd.off = true, 0
		end := top + pieceEnd(cells, limit-top)
		sc.open(at - top)
		cd.cuts = append(cd.cuts, spanCut{end: end, at: at})
		if td.spansOverflow || td.exactRow(last) || last >= len(rowH) {
			continue
		}
		bottom := at
		for k := r; k <= last; k++ {
			bottom += rowH[k]
			if k > r {
				bottom += gap
			}
		}
		if need := top + sc.bottom - bottom; need > eps {
			rowH[last] += need
		}
	}
}
