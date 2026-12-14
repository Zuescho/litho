package layout

import (
	"math"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// splitIndex follows the content of the cells of one row of a table while
// the row breaks across pages, so that a page cut costs what lies near
// it, not the rest of the cell. A cell that holds a table opens each
// break in place ([splitCell.open]): what the break moves down, the
// content below it, moves lazily, the boxes keeping their old positions
// and the index what they lie below them by, until the cut reaches them
// or the row is done ([splitIndex.flush]); and the break points of a cut
// are read from the content around it, not from the whole cell again.
//
// The index holds a few words for each box of the cells that holds boxes
// and for each line box and box of the boxes the breaks run through,
// which [boxCost] covers.
type splitIndex struct {
	lazy map[*box]*lazyFlow
	// order lists the boxes of lazy as first broken, which flush settles
	// in turn: a box moves by the same sums at every run.
	order []*box
	flows map[*box]*flowInfo
	// steps counts the line boxes and boxes the index reads and moves: the
	// work the breaks cost, which tests bound.
	steps int
}

// newSplitIndex returns an empty index.
func newSplitIndex() *splitIndex {
	return &splitIndex{lazy: map[*box]*lazyFlow{}, flows: map[*box]*flowInfo{}}
}

// lazyFlow is the content of a box that breaks have opened in, moving
// lazily: the line boxes from line and the boxes from kid lie by below
// where they stand, with everything they hold. The line boxes from
// lineSet to line, and the boxes from kidSet to kid, stand where they lie
// and may still lie below a later break; those before lie above every
// break to come.
type lazyFlow struct {
	lineSet, line int
	kidSet, kid   int
	by            float64
	// last is the highest cut opened so far: the breaks of one row run
	// down the page.
	last float64
	// drift is what the box moved by without its content
	// ([splitIndex.shiftRow]): its content stands where the box stood.
	drift float64
	// lineLow and kidLow hold, for each index, the highest position a
	// later break compares with among the line boxes or the boxes from it
	// on, relative to the box's top, as they stood when the box was first
	// broken: the boxes there have not moved since but all together.
	lineLow, kidLow []float64
}

// flowInfo is what the index reads of a box's content once: the boxes
// [collectBreaks] reads, in order, the floats [wholeSpans] reads besides,
// whether the line boxes and those boxes lie one below the other, and the
// boxes whose content leaves their border box, which a read visits
// wherever it looks.
type flowInfo struct {
	flow, floats       []int32
	loose              []int32
	stackLines, stackK bool
	// lo and hi bound the content relative to the box's top: break
	// points, line boxes and border boxes.
	lo, hi float64
}

// lazyCapable reports a box whose content a break may move lazily: a block
// of the flow or a cell. The parts of a table move eagerly.
func lazyCapable(b *box) bool {
	return b.kind == kindBlock && !b.inline && (b.tpart == partNone || b.tpart == partCell)
}

// kidLow returns the highest position the breaks of [box.insertStrut]
// compare with to move the box k of b, +Inf for one they never move.
func kidLow(k *box) float64 {
	switch {
	case k.abs:
		return k.sy
	case k.inline && k.kind == kindInline:
		return inlineLow(k)
	case k.inline:
		if k.kind == kindText || k.kind == kindBreak {
			return k.anchorY
		}
		return math.Inf(1)
	case k.kind == kindBlock || k.kind == kindReplaced:
		return k.y
	case k.kind == kindText || k.kind == kindBreak:
		return k.anchorY
	}
	return math.Inf(1)
}

// inlineLow returns the highest position [box.strutInline] compares with
// in the inline box b.
func inlineLow(b *box) float64 {
	low := b.anchorY
	for _, k := range b.kids {
		switch {
		case k.kind == kindInline:
			low = min(low, inlineLow(k))
		case k.abs:
			low = min(low, max(k.y, k.sy))
		case k.float != css.FloatNone:
			low = min(low, k.y)
		case k.kind == kindText || k.kind == kindBreak:
			low = min(low, k.anchorY)
		}
	}
	return low
}

// inlineHigh returns the lowest position [box.strutInline] compares with
// in the inline box b: a break below it moves nothing there.
func inlineHigh(b *box) float64 {
	high := b.anchorY
	for _, k := range b.kids {
		switch {
		case k.kind == kindInline:
			high = max(high, inlineHigh(k))
		case k.float != css.FloatNone || k.abs:
			high = max(high, k.y)
			if k.abs {
				high = max(high, k.sy)
			}
		case k.kind == kindText || k.kind == kindBreak:
			high = max(high, k.anchorY)
		}
	}
	return high
}

// lazyOf returns the lazy flow of b, made when b is first broken.
func (ix *splitIndex) lazyOf(b *box) *lazyFlow {
	if lf := ix.lazy[b]; lf != nil {
		return lf
	}
	lf := &lazyFlow{lineLow: make([]float64, len(b.lines)+1), kidLow: make([]float64, len(b.kids)+1)}
	lf.lineLow[len(b.lines)] = math.Inf(1)
	for i := len(b.lines) - 1; i >= 0; i-- {
		lf.lineLow[i] = min(lf.lineLow[i+1], b.lines[i].y-b.y)
	}
	lf.kidLow[len(b.kids)] = math.Inf(1)
	for i := len(b.kids) - 1; i >= 0; i-- {
		lf.kidLow[i] = min(lf.kidLow[i+1], kidLow(b.kids[i])-b.y)
	}
	ix.steps += len(b.lines) + len(b.kids)
	lf.last = math.Inf(-1)
	ix.lazy[b] = lf
	ix.order = append(ix.order, b)
	return lf
}

// settleLine moves the line box l by dy, its atomic inlines with it.
func settleLine(l *lineBox, dy float64) {
	if dy == 0 {
		return
	}
	l.y += dy
	for _, it := range l.items {
		if it.atomic != nil {
			it.atomic.shift(0, dy)
		}
	}
}

// settleKid moves the box k down by dy, as a break above all of it moves
// it ([box.insertStrut]).
func settleKid(k *box, dy float64) {
	if dy == 0 {
		return
	}
	switch {
	case k.abs:
		k.shift(0, dy)
	case k.inline && k.kind == kindInline:
		k.strutInline(math.Inf(-1), dy)
	case k.inline:
		if k.kind == kindText || k.kind == kindBreak {
			k.anchorY += dy
		}
	case k.kind == kindBlock || k.kind == kindReplaced:
		k.shift(0, dy)
	case k.kind == kindText || k.kind == kindBreak:
		k.anchorY += dy
	}
}

// flush moves every lazily moving box and line box to where it lies.
func (ix *splitIndex) flush() {
	for _, b := range ix.order {
		ix.settle(b, ix.lazy[b])
	}
	ix.order = ix.order[:0]
	clear(ix.lazy)
	clear(ix.flows)
}

// settle moves the lazily moving line boxes and boxes of b to where they
// lie: all of them stand where they lie from then on.
func (ix *splitIndex) settle(b *box, lf *lazyFlow) {
	for i := lf.line; i < len(b.lines); i++ {
		settleLine(b.lines[i], lf.by)
	}
	for i := lf.kid; i < len(b.kids); i++ {
		settleKid(b.kids[i], lf.by)
	}
	ix.steps += len(b.lines) - lf.line + len(b.kids) - lf.kid
	lf.line, lf.kid = len(b.lines), len(b.kids)
}

// above reports a box k of a block that a break at cut, and every break
// below it, leaves where it stands: [box.insertStrut] neither moves it nor
// opens the break inside it.
func above(k *box, cut float64) bool {
	switch {
	case k.abs:
		return k.sy < cut-eps
	case k.inline && k.kind == kindInline:
		return inlineHigh(k) < cut-eps
	case k.inline:
		return k.kind != kindText && k.kind != kindBreak || k.anchorY < cut-eps
	case k.kind == kindBlock || k.kind == kindReplaced:
		if k.y >= cut-eps {
			return false
		}
		opens := k.float == css.FloatNone && k.kind == kindBlock && (k.tpart == partNone || nestedGrid(k))
		return !opens || k.y+k.borderH() <= cut+eps
	case k.kind == kindText || k.kind == kindBreak:
		return k.anchorY < cut-eps
	}
	return true
}

// lazyStrut opens a gap of d in the block or cell b at cut for the page
// piece pb, as [box.insertStrut] does, moving what lies below lazily.
func (b *box) lazyStrut(cut, d float64, pb *pieceBreak, depth int) float64 {
	ix := pb.ix
	lf := ix.lazyOf(b)
	if cut < lf.last {
		// A break above one opened before: read the whole box again.
		ix.settle(b, lf)
		lf.lineSet, lf.kidSet = 0, 0
	}
	lf.last = cut
	// The line boxes and boxes that may lie above the cut stand where they
	// lie from now on.
	top := b.y - lf.drift + lf.by
	for lf.line < len(b.lines) && top+lf.lineLow[lf.line] < cut-eps {
		settleLine(b.lines[lf.line], lf.by)
		lf.line++
		ix.steps++
	}
	for lf.kid < len(b.kids) && top+lf.kidLow[lf.kid] < cut-eps {
		settleKid(b.kids[lf.kid], lf.by)
		lf.kid++
		ix.steps++
	}
	for lf.lineSet < lf.line && b.lines[lf.lineSet].y < cut-eps {
		lf.lineSet++
	}
	for lf.kidSet < lf.kid && above(b.kids[lf.kidSet], cut) {
		lf.kidSet++
	}
	g := d
	var span *box
	for _, k := range b.kids[lf.kidSet:lf.kid] {
		ix.steps++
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
	b.h += g
	for _, l := range b.lines[lf.lineSet:lf.line] {
		ix.steps++
		if l.y >= cut-eps {
			settleLine(l, g)
		}
	}
	if b.outside != nil && b.outside.baseline >= cut-eps {
		b.outside.baseline += g
	}
	for _, k := range b.kids[lf.kidSet:lf.kid] {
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
			if k.y >= cut-eps {
				k.shift(0, g)
			}
		case k.kind == kindText || k.kind == kindBreak:
			if k.anchorY >= cut-eps {
				k.anchorY += g
			}
		}
	}
	lf.by += g
	return g
}

// shiftRow moves the row b of a nested table down by dy, as [box.shift]
// does, the content of its cells lazily: a break moves the rows below it
// on every page it opens, and their cells' content moves once, when a
// later break reaches it or the row is done.
func (ix *splitIndex) shiftRow(b *box, dy float64) {
	if dy == 0 {
		return
	}
	b.y += dy
	b.sy += dy
	b.anchorY += dy
	ix.steps++
	for _, c := range b.kids {
		if c.inline || !lazyCapable(c) || c.outside != nil {
			if c.kind == kindBlock || c.kind == kindReplaced {
				c.shift(0, dy)
			}
			continue
		}
		lf := ix.lazy[c]
		if lf != nil && (lf.line > 0 || lf.kid > 0) {
			// Part of the content stands where it lies: it all moves
			// together from now on.
			ix.settle(c, lf)
			delete(ix.lazy, c)
			lf = nil
		}
		if lf == nil {
			lf = ix.lazyOf(c)
		}
		c.y += dy
		c.sy += dy
		c.anchorY += dy
		lf.drift += dy
		lf.by += dy
		ix.steps++
	}
}

// lineY returns where the i-th line box of b lies, b's content standing
// off above where it lies.
func (ix *splitIndex) lineY(b *box, i int, off float64) float64 {
	y := b.lines[i].y + off
	if lf := ix.lazy[b]; lf != nil && i >= lf.line {
		y += lf.by
	}
	return y
}

// kidOff returns how far above where it lies the i-th box of b stands,
// with what it holds, b's content standing off above.
func (ix *splitIndex) kidOff(b *box, i int, off float64) float64 {
	if lf := ix.lazy[b]; lf != nil && i >= lf.kid {
		return off + lf.by
	}
	return off
}

// info returns what the index reads of b's content, read once.
func (ix *splitIndex) info(b *box, off float64, depth int) *flowInfo {
	if fi := ix.flows[b]; fi != nil {
		return fi
	}
	fi := &flowInfo{stackLines: true, stackK: true, lo: 0, hi: b.borderH()}
	top := b.y + off
	prevEnd := math.Inf(-1)
	for i, l := range b.lines {
		y := ix.lineY(b, i, off)
		if y < prevEnd-eps {
			fi.stackLines = false
		}
		prevEnd = y + l.h
		fi.lo, fi.hi = min(fi.lo, y-top), max(fi.hi, y+l.h-top)
	}
	ix.steps += len(b.lines)
	prevEnd = math.Inf(-1)
	for i, k := range b.kids {
		ix.steps++
		if k.inline || k.abs || !k.laidOut || k.kind != kindBlock && k.kind != kindReplaced {
			continue
		}
		ko := ix.kidOff(b, i, off)
		y := k.y + ko
		if k.float != css.FloatNone {
			fi.floats = append(fi.floats, int32(i))
		} else {
			fi.flow = append(fi.flow, int32(i))
			if y < prevEnd-eps {
				fi.stackK = false
			}
			prevEnd = y + k.borderH()
		}
		lo, hi := 0.0, k.borderH()
		if depth < maxTreeDepth && (len(k.kids) > 0 || len(k.lines) > 0) {
			ki := ix.info(k, ko, depth+1)
			lo, hi = ki.lo, ki.hi
		}
		if lo < -eps || hi > k.borderH()+eps {
			fi.loose = append(fi.loose, int32(i))
		}
		fi.lo, fi.hi = min(fi.lo, y-top+lo), max(fi.hi, y-top+hi)
	}
	if len(b.kids) == 0 && len(b.lines) <= 1 {
		// A leaf is read again cheaply; keep only what holds boxes.
		return fi
	}
	ix.flows[b] = fi
	return fi
}

// flowRange returns the indices into fi.flow of the boxes of b that may
// hold content between lo and hi, b's content standing off above: those
// whose border box reaches into it when they lie one below the other, all
// of them otherwise.
func (ix *splitIndex) flowRange(b *box, fi *flowInfo, off, lo, hi float64) (int, int) {
	if !fi.stackK {
		return 0, len(fi.flow)
	}
	y := func(j int) float64 {
		i := int(fi.flow[j])
		return b.kids[i].y + ix.kidOff(b, i, off)
	}
	// The last box that starts above lo may reach into it.
	from := max(sort.Search(len(fi.flow), func(j int) bool { return y(j) >= lo })-1, 0)
	to := sort.Search(len(fi.flow), func(j int) bool { return y(j) > hi })
	return from, max(to, from)
}

// lineRange returns the line boxes of b that start between lo and hi, b's
// content standing off above, or all of them when they do not lie one
// below the other.
func (ix *splitIndex) lineRange(b *box, fi *flowInfo, off, lo, hi float64) (int, int) {
	if !fi.stackLines {
		return 0, len(b.lines)
	}
	from := sort.Search(len(b.lines), func(i int) bool { return ix.lineY(b, i, off) >= lo })
	to := sort.Search(len(b.lines), func(i int) bool { return ix.lineY(b, i, off) > hi })
	return from, max(to, from)
}

// cands adds to out the break points of the block container b between lo
// and hi, as [collectBreaks] adds them all, b's content standing off
// above where it lies.
func (ix *splitIndex) cands(b *box, off, lo, hi float64, soft bool, depth int, out *[]breakCand) {
	if depth > maxTreeDepth {
		return
	}
	fi := ix.info(b, off, depth)
	n := len(b.lines)
	orphans, widows := max(b.st.Orphans, 1), max(b.st.Widows, 1)
	from, to := ix.lineRange(b, fi, off, lo, hi)
	for i := from; i < to; i++ {
		ix.steps++
		y := ix.lineY(b, i, off)
		if y < lo || y > hi {
			continue
		}
		s := soft || i > 0 && (i < orphans || n-i < widows)
		*out = append(*out, breakCand{y: y, soft: s})
	}
	visit := func(j int) {
		ix.steps++
		i := int(fi.flow[j])
		k := b.kids[i]
		ko := ix.kidOff(b, i, off)
		if y := k.y + ko; y >= lo && y <= hi {
			s := soft || j > 0 && avoidsBetween(b.kids[fi.flow[j-1]], k)
			*out = append(*out, breakCand{y: y, soft: s})
		}
		if k.kind == kindBlock && k.tpart == partNone && !avoidsInside(k) {
			ix.cands(k, ko, lo, hi, soft, depth+1, out)
		}
		if k.kind == kindBlock && k.tpart == partWrapper && !avoidsInside(k) {
			ix.rowCands(k, ko, lo, hi, soft, depth+1, out)
		}
	}
	from, to = ix.flowRange(b, fi, off, lo, hi)
	for j := from; j < to; j++ {
		visit(j)
	}
	for _, i := range fi.loose {
		if j, ok := slices.BinarySearch(fi.flow, i); ok && (j < from || j >= to) {
			visit(j)
		}
	}
}

// rowCands adds to out the break points of the table whose wrapper is w
// between lo and hi, as [nestedRowBreaks] adds them all.
func (ix *splitIndex) rowCands(w *box, off, lo, hi float64, soft bool, depth int, out *[]breakCand) {
	for _, t := range w.kids {
		if t.tpart != partTable || t.tdata == nil {
			continue
		}
		td := t.tdata
		from, to := ix.rowRange(td, off, lo, hi)
		for i := from; i < to; i++ {
			ix.steps++
			r := td.rows[i]
			if r.box == nil || !r.box.laidOut {
				continue
			}
			if y := r.box.y + off; i > 0 && y >= lo && y <= hi {
				prev := td.rows[i-1].box
				s := soft || prev != nil && avoidsBetween(prev, r.box) || avoidsInside(t) || i == td.headN
				*out = append(*out, breakCand{y: y, soft: s})
			}
			if !td.breaksInside(i) {
				continue
			}
			s := soft || (avoidsInside(r.box) || avoidsInside(t)) && !td.breaksKept(r.box)
			for _, c := range r.box.kids {
				if c.tpart != partCell || c.cell == nil || c.cell.rowSpan != 1 || td.exactCell(c) {
					continue
				}
				// A break before the cell's first content leaves only the
				// row's top edge above it: the row's top stands for it.
				first := ix.firstCand(c, off, math.Inf(-1), depth+1)
				start := len(*out)
				ix.cands(c, off, max(lo, first+eps), hi, s, depth+1, out)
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

// rowRange returns the rows of td that may hold content between lo and
// hi, the table standing off above where it lies: from the last row that
// starts above lo to the last that starts at or above hi, every row when
// the cells of a row leave it.
func (ix *splitIndex) rowRange(td *tableData, off, lo, hi float64) (int, int) {
	n := len(td.rows)
	for _, r := range td.rows {
		if r.box == nil {
			return 0, n
		}
	}
	y := func(i int) float64 { return td.rows[i].box.y + off }
	if !sort.SliceIsSorted(td.rows, func(a, b int) bool { return y(a) < y(b) }) {
		return 0, n
	}
	from := max(sort.Search(n, func(i int) bool { return y(i) >= lo })-1, 0)
	to := sort.Search(n, func(i int) bool { return y(i) > hi })
	return from, max(to, from)
}

// firstCand returns the highest break point of the block container b at
// or below lo, +Inf when none is, b's content standing off above.
func (ix *splitIndex) firstCand(b *box, off, lo float64, depth int) float64 {
	best := math.Inf(1)
	if depth > maxTreeDepth {
		return best
	}
	fi := ix.info(b, off, depth)
	from, _ := ix.lineRange(b, fi, off, lo, math.Inf(1))
	for i := from; i < len(b.lines); i++ {
		ix.steps++
		if y := ix.lineY(b, i, off); y >= lo {
			best = min(best, y)
			if fi.stackLines {
				break
			}
		}
	}
	visit := func(j int) {
		ix.steps++
		i := int(fi.flow[j])
		k := b.kids[i]
		ko := ix.kidOff(b, i, off)
		if y := k.y + ko; y >= lo {
			best = min(best, y)
		}
		if k.kind == kindBlock && k.tpart == partNone && !avoidsInside(k) {
			best = min(best, ix.firstCand(k, ko, lo, depth+1))
		}
		if k.kind == kindBlock && k.tpart == partWrapper && !avoidsInside(k) {
			best = min(best, ix.firstRowCand(k, ko, lo, depth+1))
		}
	}
	from, _ = ix.flowRange(b, fi, off, lo, math.Inf(1))
	to := len(fi.flow)
	for j := from; j < len(fi.flow); j++ {
		i := int(fi.flow[j])
		if fi.stackK && b.kids[i].y+ix.kidOff(b, i, off) > best {
			// The boxes below start below what was found.
			to = j
			break
		}
		visit(j)
	}
	for _, i := range fi.loose {
		if j, ok := slices.BinarySearch(fi.flow, i); ok && (j < from || j >= to) {
			visit(j)
		}
	}
	return best
}

// firstRowCand returns the highest break point at or below lo of the
// table whose wrapper is w, as [nestedRowBreaks] adds them.
func (ix *splitIndex) firstRowCand(w *box, off, lo float64, depth int) float64 {
	best := math.Inf(1)
	for _, t := range w.kids {
		if t.tpart != partTable || t.tdata == nil {
			continue
		}
		td := t.tdata
		from, _ := ix.rowRange(td, off, lo, math.Inf(1))
		for i := from; i < len(td.rows); i++ {
			ix.steps++
			r := td.rows[i]
			if r.box == nil || !r.box.laidOut {
				continue
			}
			y := r.box.y + off
			if y > best {
				break
			}
			if i > 0 && y >= lo {
				best = min(best, y)
			}
			if !td.breaksInside(i) {
				continue
			}
			for _, c := range r.box.kids {
				if c.tpart != partCell || c.cell == nil || c.cell.rowSpan != 1 || td.exactCell(c) {
					continue
				}
				first := ix.firstCand(c, off, math.Inf(-1), depth+1)
				if !math.IsInf(first, 1) {
					best = min(best, ix.firstCand(c, off, max(lo, math.Nextafter(first+eps, math.Inf(1))), depth+1))
				}
			}
		}
	}
	return best
}

// crosses reports whether y runs through a line box or a box that does
// not break inside it, as [wholeSpans] lists them, in the block container
// b, whose content stands off above where it lies.
func (ix *splitIndex) crosses(b *box, off, y float64, depth int) bool {
	if depth > maxTreeDepth {
		return false
	}
	fi := ix.info(b, off, depth)
	runs := func(y0, y1 float64) bool { return y0 < y-eps && y1 > y+eps }
	if fi.stackLines {
		if i := sort.Search(len(b.lines), func(i int) bool { return ix.lineY(b, i, off) >= y-eps }) - 1; i >= 0 {
			ix.steps++
			if ly := ix.lineY(b, i, off); runs(ly, ly+b.lines[i].h) {
				return true
			}
		}
	} else {
		for i, l := range b.lines {
			ix.steps++
			if ly := ix.lineY(b, i, off); runs(ly, ly+l.h) {
				return true
			}
		}
	}
	check := func(i int) bool {
		ix.steps++
		k := b.kids[i]
		ko := ix.kidOff(b, i, off)
		ky := k.y + ko
		if k.kind == kindReplaced || k.float != css.FloatNone || k.tpart != partNone || avoidsInside(k) {
			return runs(ky, ky+k.borderH())
		}
		return ix.crosses(k, ko, y, depth+1)
	}
	from, to := ix.flowRange(b, fi, off, y-eps, y+eps)
	for j := from; j < to; j++ {
		if check(int(fi.flow[j])) {
			return true
		}
	}
	for _, i := range fi.floats {
		if check(int(i)) {
			return true
		}
	}
	for _, i := range fi.loose {
		if j, ok := slices.BinarySearch(fi.flow, i); ok && (j < from || j >= to) && check(int(i)) {
			return true
		}
	}
	return false
}

// wholeEnd returns the lowest bottom of the line boxes and the boxes that
// do not break inside them of the block container b, as [wholeSpans]
// lists them, -Inf for none, b's content standing off above.
func (ix *splitIndex) wholeEnd(b *box, off float64, depth int) float64 {
	end := math.Inf(-1)
	if depth > maxTreeDepth {
		return end
	}
	fi := ix.info(b, off, depth)
	if fi.stackLines {
		if n := len(b.lines); n > 0 {
			ix.steps++
			end = ix.lineY(b, n-1, off) + b.lines[n-1].h
		}
	} else {
		for i, l := range b.lines {
			ix.steps++
			end = max(end, ix.lineY(b, i, off)+l.h)
		}
	}
	of := func(i int) float64 {
		ix.steps++
		k := b.kids[i]
		ko := ix.kidOff(b, i, off)
		if k.kind == kindReplaced || k.float != css.FloatNone || k.tpart != partNone || avoidsInside(k) {
			return k.y + ko + k.borderH()
		}
		return ix.wholeEnd(k, ko, depth+1)
	}
	for j := len(fi.flow) - 1; j >= 0; j-- {
		i := int(fi.flow[j])
		if k := b.kids[i]; fi.stackK && k.y+ix.kidOff(b, i, off)+k.borderH() < end {
			// The boxes above end above what was found.
			break
		}
		end = max(end, of(i))
	}
	for _, i := range fi.floats {
		end = max(end, of(int(i)))
	}
	for _, i := range fi.loose {
		end = max(end, of(int(i)))
	}
	return end
}
