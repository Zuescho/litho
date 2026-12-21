package layout

import (
	"cmp"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// tableFormatter lays out a table wrapper box: its captions as blocks of
// the wrapper's width, and the table box between them (CSS 2.1, 17.4).
// When the table's first rows move to the next page, a caption above it
// stays where it is, as in Chromium: the break falls between the caption
// and the table box.
type tableFormatter struct{}

func (tableFormatter) layout(e *engine, w *box, cb cblock, bc *bfc, cursor float64, mc *marginState) float64 {
	td := w.tdata
	t := td.table
	td.hasBoxH = false
	if td.hasItemH {
		td.boxH, td.hasBoxH = max(td.itemH-e.captionsHeight(w, cb, cursor), 0), true
	}
	y := cursor
	for _, k := range w.kids {
		if e.err != nil {
			return y
		}
		if k != t {
			y = e.layoutBlock(k, cb, bc, y, mc, breakNone)
			continue
		}
		top := y + mc.strut.sum()
		mc.commit(top)
		e.layoutTable(t, cb, top)
		y = t.y + t.borderH()
	}
	return y
}

// captionsHeight returns the height the captions of the table wrapper w
// take, margins included, laid out off the page cuts in its content box
// cb from y: a flex or grid item's size counts them as the table box's
// padding (CSS Flexbox 1, 4).
//
// # Corpus evidence
//
//   - wpt: css-flexbox/table-as-item-stretch-cross-size and -2 and
//     table-as-item-flex-cross-size (captions of 10px and 20px around a
//     table stretched or flexed to 100px) draw a 100px square in
//     Chromium 156.
func (e *engine) captionsHeight(w *box, cb cblock, y float64) float64 {
	sum := 0.0
	e.noPaginate++
	defer func() { e.noPaginate-- }()
	for _, k := range w.kids {
		if k == w.tdata.table || e.err != nil {
			continue
		}
		mc := &marginState{kept: true}
		end := e.layoutBlock(k, cb, &bfc{}, y, mc, breakNone)
		end = e.pastMargin(end, mc.strut, false)
		sum += max(end-y, 0)
	}
	return sum
}

// wrapperCB returns the containing block kcb the box b gives its content,
// with the definite height of cb for an orthogonal flow root (see
// [cblock.avail]), but for a table wrapper box the height of cb, its own containing block:
// the table box's percentage height resolves against it (CSS 2.1, 17.4
// and 10.5), the wrapper's height being auto.
func wrapperCB(b *box, kcb, cb cblock) cblock {
	if b.ortho && cb.hDefinite {
		kcb.avail, kcb.availSet = cb.h, true
	}
	if b.tpart == partWrapper {
		kcb.h, kcb.hDefinite = cb.h, cb.hDefinite
		kcb.quirk = cb.quirk
	}
	return kcb
}

func (tableFormatter) intrinsic(e *engine, w *box) (float64, float64) {
	td := w.tdata
	t := td.table
	lo, hi := e.tableMinMax(td)
	edges := hEdges(t)
	if t.st.Width.Kind == css.Points {
		if wd, ok := specWidth(t, t.st.Width, 0); ok {
			lo = max(lo, wd+edges)
			hi = lo
		}
	}
	if t.st.MaxWidth.Kind == css.Points {
		if mx, ok := specWidth(t, t.st.MaxWidth, 0); ok {
			hi = max(min(hi, mx+edges), lo)
		}
	}
	if t.st.MinWidth.Kind == css.Points {
		if mn, ok := specWidth(t, t.st.MinWidth, 0); ok {
			lo, hi = max(lo, mn+edges), max(hi, mn+edges)
		}
	}
	if td.fixedLayout() && t.st.Width.Kind == css.Percent {
		// A fixed layout table of a percentage width asks for as much
		// room as there is: its max-content width is Chromium's largest
		// table width (TableLayoutAlgorithmFixed, kTableMaxWidth), so a
		// shrink-to-fit or flexed box around it fills what it is given.
		hi = max(hi, min(fixedPercentMaxWidth, maxLength))
	}
	capMin := e.captionMin(w)
	return max(lo, capMin), max(hi, lo, capMin)
}

// fixedPercentMaxWidth is the max-content width of a fixed layout table
// whose width is a percentage: Chromium's 1,000,000 CSS pixels, in
// points.
const fixedPercentMaxWidth = 1_000_000 * 0.75

// captionMin returns the widest min-content contribution of the captions
// of the wrapper w, which the table is at least as wide as (CSS 2.1,
// 17.5.2.2).
func (e *engine) captionMin(w *box) float64 {
	out := 0.0
	for _, k := range w.kids {
		if k.tpart == partCaption {
			lo, _ := e.contribution(k)
			out = max(out, lo)
		}
	}
	return out
}

// spacing returns the horizontal and vertical border spacing of td, 0 in
// the collapsing border model (CSS 2.1, 17.6.1).
func (td *tableData) spacing() (float64, float64) {
	if td.collapse {
		return 0, 0
	}
	sp := td.table.st.BorderSpacing
	return max(clamp(sp[0]), 0), max(clamp(sp[1]), 0)
}

// hSpacing returns the horizontal spacing the columns of td take in all:
// one spacing before, between and after the columns.
func (td *tableData) hSpacing() float64 {
	hs, _ := td.spacing()
	if td.nCols == 0 {
		return 0
	}
	n := 1
	for i := range td.nCols {
		if !td.colCollapsed(i) {
			n++
		}
	}
	return float64(n) * hs
}

// colCollapsed reports a column of td removed by visibility: collapse on
// it or its column group: it takes no width and no border spacing, as in
// Chromium (CSS 2.1, 17.5.5).
func (td *tableData) colCollapsed(i int) bool {
	if i < 0 || i >= len(td.cols) {
		return false
	}
	col := td.cols[i]
	return collapsed(col.col) || collapsed(col.group)
}

// rowCollapsed reports a row of td removed by visibility: collapse on it
// or its row group (CSS 2.1, 17.5.5).
func (td *tableData) rowCollapsed(r int) bool {
	row := td.rows[r]
	return collapsed(row.box) || collapsed(row.group)
}

// tableEdges resolves the padding and borders of the table box of td
// against cbw: in the collapsing model the table has no padding and its
// borders are half the outer collapsed ones (CSS 2.1, 17.6.2). A table box
// has no margins: its wrapper takes them.
func (e *engine) tableEdges(td *tableData, cbw float64) {
	t := td.table
	resolveEdges(t, cbw)
	t.m = [4]float64{}
	if td.collapse {
		t.pd = [4]float64{}
		t.bd = td.tableHalves()
	}
}

// cellEdges resolves the padding and borders of cell c of td against the
// table width cbw: in the collapsing model its borders are half its
// collapsed ones. Cells have no margins (CSS 2.1, 17.5).
func (td *tableData) cellEdges(c *box, cbw float64) {
	resolveEdges(c, cbw)
	c.m = [4]float64{}
	if td.collapse {
		c.bd = c.cell.half
	}
}

// fixedLayout reports whether td takes the fixed table layout algorithm
// (CSS 2.1, 17.5.2.1): table-layout fixed and a width other than auto.
func (td *tableData) fixedLayout() bool {
	st := td.table.st
	return st.TableLayout == css.TableFixed && st.Width.IsLength()
}

// colMeasure is what the automatic layout knows of one column (CSS 2.1,
// 17.5.2.2): its min- and max-content widths, the fixed width a column or
// cell sets, its percentage, and whether a cell starts in it.
type colMeasure struct {
	min, max float64
	fixed    float64
	hasFixed bool
	pct      float64
	occupied bool
}

// cellMeasure returns the outer min- and max-content widths of cell c,
// borders and padding included (CSS Tables 3, 3.9.1): a fixed width
// replaces the max-content width, never below the min-content one, and a
// max-width of a length caps both and the width, a min-width floors them.
//
// # Corpus evidence
//
//   - probe, html: Chromium draws a lone cell around 120px of content
//     100px wide for max-width 100px, 60px for max-width 60px, whatever
//     its overflow and vertical-align, and 120px for width 100px; one of
//     width 100px and max-width 60px 60px wide, alone or in a table.
func (e *engine) cellMeasure(td *tableData, c *box) (float64, float64) {
	cd := c.cell
	if cd.measured {
		return cd.min, cd.max
	}
	cd.measured = true
	lo, hi := formatterFor(c).intrinsic(e, c)
	td.cellEdges(c, 0)
	edges := hEdges(c)
	if c.st.MaxWidth.Kind == css.Points {
		// A max-width of a length caps the cell below its content and its
		// width, as Chromium caps it; CSS 2.1, 17.5.2 leaves the effect
		// of min-width and max-width on cells undefined.
		mx, _ := specWidth(c, c.st.MaxWidth, 0)
		lo, hi = min(lo, mx), min(hi, mx)
	}
	if k := c.st.MinWidth.Kind; k == css.Points || k == css.Calc {
		if mn, ok := specWidth(c, c.st.MinWidth, 0); ok {
			lo, hi = max(lo, mn), max(hi, mn)
		}
	}
	cd.min, cd.max = lo+edges, max(hi, lo)+edges
	if w, ok := cellFixed(c); ok {
		if c.node != nil && c.node.Quirks&QuirkyNowrap != 0 {
			// The table cell nowrap minimum width calculation quirk
			// (Quirks Mode Standard, 3.9).
			cd.min = max(cd.min, w)
		}
		cd.max = max(cd.min, w)
	}
	return cd.min, cd.max
}

// cellFixed returns the border box width a fixed width property of cell c
// asks for, its edges resolved, capped by a max-width of a length
// ([engine.cellMeasure]).
func cellFixed(c *box) (float64, bool) {
	if c.st.Width.Kind != css.Points {
		return 0, false
	}
	w, _ := specWidth(c, c.st.Width, 0)
	if c.st.MaxWidth.Kind == css.Points {
		mx, _ := specWidth(c, c.st.MaxWidth, 0)
		w = min(w, mx)
	}
	return w + hEdges(c), true
}

// measureColumns returns the measures of every column of td, memoized
// (CSS 2.1, 17.5.2.2): the cells spanning one column first, then the
// spanning cells, narrowest span first, spreading what their columns lack.
func (e *engine) measureColumns(td *tableData) []colMeasure {
	if td.measured {
		return td.cm
	}
	td.measured = true
	nc := td.nCols
	cm := make([]colMeasure, nc)
	for i, col := range td.cols {
		for _, b := range []*box{col.group, col.col} {
			if b == nil {
				continue
			}
			// A calc() mixing a percentage sizes the column as auto.
			switch b.st.Width.Kind {
			case css.Points:
				cm[i].fixed, cm[i].hasFixed = max(clamp(b.st.Width.Value), 0), true
			case css.Percent:
				cm[i].pct = max(clamp(b.st.Width.Value), 0)
			case css.Auto, css.None, css.Normal, css.Number, css.FlexContent, css.MinContent, css.MaxContent, css.FitContent, css.FitContentOf, css.Stretch, css.Calc:
			}
			if b.st.MinWidth.Kind == css.Points {
				// A column's or column group's min-width of a length is a
				// floor on each column it applies to, as Chromium honours
				// it; a percentage or calc() one counts for nothing.
				mw := max(clamp(b.st.MinWidth.Value), 0)
				cm[i].min, cm[i].max = max(cm[i].min, mw), max(cm[i].max, mw)
			}
		}
	}
	var spans []*box
	for _, c := range td.cells {
		if e.err != nil {
			return cm
		}
		cd := c.cell
		lo, hi := e.cellMeasure(td, c)
		cm[cd.col].occupied = true
		if cd.colSpan > 1 {
			spans = append(spans, c)
			continue
		}
		m := &cm[cd.col]
		m.min, m.max = max(m.min, lo), max(m.max, hi)
		if w, ok := cellFixed(c); ok {
			m.fixed, m.hasFixed = max(m.fixed, w), true
		}
		if c.st.Width.Kind == css.Percent {
			m.pct = max(m.pct, clamp(c.st.Width.Value))
		}
	}
	for i := range cm {
		if cm[i].hasFixed {
			cm[i].max = max(cm[i].min, cm[i].fixed)
		}
		cm[i].max = max(cm[i].max, cm[i].min)
	}
	hs, _ := td.spacing()
	slices.SortStableFunc(spans, func(a, b *box) int { return cmp.Compare(a.cell.colSpan, b.cell.colSpan) })
	for _, c := range spans {
		cd := c.cell
		cols := cm[cd.col : cd.col+cd.colSpan]
		inner := float64(float64(cd.colSpan-1) * hs)
		lo, hi := e.cellMeasure(td, c)
		sumMin, sumMax, sumPct := 0.0, 0.0, 0.0
		for _, m := range cols {
			sumMin, sumMax, sumPct = sumMin+m.min, sumMax+m.max, sumPct+m.pct
		}
		weights := func(ok func(colMeasure) bool) []float64 {
			w := make([]float64, len(cols))
			for i, m := range cols {
				if ok(m) {
					w[i] = max(m.max, eps)
				}
			}
			return w
		}
		all := func(colMeasure) bool { return true }
		if extra := lo - sumMin - inner; extra > eps {
			if sumPct > 0 {
				spreadMinByPercent(cols, lo-inner, sumPct, weights(func(m colMeasure) bool { return m.pct == 0 }))
			} else {
				grow(cols, weights(all), extra, func(m *colMeasure, d float64) { m.min += d })
			}
		}
		if extra := hi - sumMax - inner; extra > eps {
			grow(cols, weights(all), extra, func(m *colMeasure, d float64) { m.max += d })
		}
		if c.st.Width.Kind == css.Percent {
			if rest := clamp(c.st.Width.Value) - sumPct; rest > eps {
				w := weights(func(m colMeasure) bool { return m.pct == 0 })
				grow(cols, w, rest, func(m *colMeasure, d float64) { m.pct += d })
			}
		}
		for i := range cols {
			cols[i].max = max(cols[i].max, cols[i].min)
		}
	}
	for i := range cm {
		if td.colCollapsed(i) {
			cm[i] = colMeasure{}
		}
	}
	// Percentages past 100% in all are cut, the later columns first.
	total := 0.0
	for i := range cm {
		cm[i].pct = max(min(cm[i].pct, 1-total), 0)
		total += cm[i].pct
	}
	td.cm = cm
	return cm
}

// spreadMinByPercent raises the minimum widths of the columns cols, some
// of a percentage width, to hold a spanning cell of minimum width total,
// sumPct the columns' percentages summed: each percentage column takes its
// percentage of total, of their sum when no other column is spanned or
// when they pass 100%, scaled down so the other columns keep their
// minimum; the other columns share what is left in proportion to the
// weights w, their maximum widths. CSS 2.1, 17.5.2.2 and CSS Tables 3 leave
// the distribution to the user agent; this follows Chromium.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 gives the empty
//     columns of 90% and auto under a 331px nowrap cell spanning both
//     minimum widths of 298 and 32px, 30%, 30% and auto 99, 98 and 132px,
//     30% and 30% alone 165 each, 90% and 50% 213 and 117px, and 90%
//     beside an auto column holding 100px 230 and 100px.
//   - wpt: css/css-tables/table-colspan-percent-auto gives its 90% column
//     360 of 400px.
func spreadMinByPercent(cols []colMeasure, total, sumPct float64, w []float64) {
	others, hasOthers := 0.0, false
	for _, m := range cols {
		if m.pct == 0 {
			others += m.min
			hasOthers = true
		}
	}
	norm := sumPct
	if hasOthers {
		norm = max(sumPct, 1)
	}
	share := total
	if room := max(total-others, 0); hasOthers && float64(total*sumPct/norm) > room {
		share = float64(room * norm / sumPct)
	}
	sum := 0.0
	for i := range cols {
		if cols[i].pct > 0 {
			cols[i].min = max(cols[i].min, float64(share*cols[i].pct/norm))
		}
		sum += cols[i].min
	}
	if extra := total - sum; extra > eps && hasOthers {
		grow(cols, w, extra, func(m *colMeasure, d float64) {
			if m.pct == 0 {
				m.min += d
			}
		})
	}
}

// grow spreads extra over the columns cols in proportion to the weights w,
// equally when they are all zero, through add.
func grow(cols []colMeasure, w []float64, extra float64, add func(*colMeasure, float64)) {
	sum := 0.0
	for _, v := range w {
		sum += v
	}
	if sum <= 0 {
		for i := range cols {
			add(&cols[i], extra/float64(len(cols)))
		}
		return
	}
	for i := range cols {
		add(&cols[i], extra*w[i]/sum)
	}
}

// tableMinMax returns the minimum and maximum border box widths of the
// table of td, MIN and MAX of CSS 2.1, 17.5.2.2: its columns' widths, the
// spacing and its edges. A percentage column makes MAX large enough for
// it to get its share. A fixed layout table takes the widths its columns
// and first row set.
func (e *engine) tableMinMax(td *tableData) (float64, float64) {
	e.tableEdges(td, 0)
	base := td.hSpacing() + hEdges(td.table)
	if td.fixedLayout() {
		w := e.fixedWidths(td, 0)
		sum := 0.0
		for _, v := range w {
			sum += v
		}
		return sum + base, sum + base
	}
	cm := e.measureColumns(td)
	lo, hi := 0.0, 0.0
	pctSum, nonPct, fromPct := 0.0, 0.0, 0.0
	for _, m := range cm {
		lo += m.min
		hi += m.max
		if m.pct > 0 {
			pctSum += m.pct
			fromPct = max(fromPct, m.max/m.pct)
		} else {
			nonPct += m.max
		}
	}
	if pctSum > 0 && pctSum < 1 {
		fromPct = max(fromPct, nonPct/(1-pctSum))
	}
	hi = min(max(hi, fromPct), maxLength)
	return lo + base, max(hi, lo) + base
}

// tableWidth returns the border box width of the table of td in a
// containing block of width cbw with avail points for it (CSS 2.1,
// 17.5.2): its width property, at least MIN; an auto width takes the
// available width within MIN and MAX. min-width and max-width apply, and
// the captions' min-content widths count toward MIN.
func (e *engine) tableWidth(td *tableData, cbw, avail float64) float64 {
	t := td.table
	lo, hi := e.tableMinMax(td)
	e.tableEdges(td, cbw)
	edges := hEdges(t)
	capMin := e.captionMin(td.wrapper)
	lo = max(lo, capMin)
	hi = max(hi, lo)
	used := min(max(lo, avail), hi)
	if w, ok := specWidth(t, t.st.Width, cbw); ok {
		used = w + edges
		if td.fixedLayout() {
			ws := e.fixedWidths(td, w-td.hSpacing())
			sum := 0.0
			for _, v := range ws {
				sum += v
			}
			lo = max(sum+td.hSpacing()+edges, capMin)
		}
	}
	if mx, ok := specWidth(t, t.st.MaxWidth, cbw); ok {
		used = min(used, mx+edges)
	}
	if mn, ok := specWidth(t, t.st.MinWidth, cbw); ok {
		used = max(used, mn+edges)
	}
	return max(used, lo)
}

// stretchedTableWidth returns the border box width of the table of td
// stretched to room points, the width of its grid area less its margins,
// in a containing block of width cbw: room within its max-width, when its
// width is auto; 0 when its width is set, which [engine.tableWidth] then
// decides. CSS Grid 1, 6.2 stretches a grid item with no preferred aspect
// ratio under justify-self: normal, and CSS Tables 3 leaves a table no
// exception: Chromium stretches it, never below its min-content width
// (CSS 2.1, 17.5.2), which [engine.tableWidth] keeps.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) draws a table
//     of auto width in a 150 pixel grid area 150 pixels wide, one of
//     max-width 50px 50 pixels wide plus its borders, one of width 40px
//     40 pixels wide, and under justify-items: start its max-content
//     width.
func (e *engine) stretchedTableWidth(td *tableData, cbw, room float64) float64 {
	t := td.table
	if t.st.Width.Kind != css.Auto {
		return 0
	}
	w := room
	if mx, ok := specWidth(t, t.st.MaxWidth, cbw); ok {
		w = min(w, mx+hEdges(t))
	}
	return w
}

// wrapperWidth returns the width of the table wrapper w laid out in a
// containing block of width cbw with avail points for its margin box: the
// table box's border box width.
func (e *engine) wrapperWidth(w *box, cbw, avail float64) float64 {
	room := avail - nonAuto(w.m[css.Left], w.st.Margin[css.Left].Kind == css.Auto) - nonAuto(w.m[css.Right], w.st.Margin[css.Right].Kind == css.Auto)
	return e.tableWidth(w.tdata, cbw, max(room, 0))
}

// autoWidths spreads the content width avail over the columns of the
// automatic layout (CSS Tables 3, 3.9.3): between the min-content guess,
// the guess that gives percentage columns their share, the one that gives
// fixed columns their width too, and the max-content guess; past the last
// one, auto columns with content take the rest, then fixed, percentage and
// empty columns.
func autoWidths(cm []colMeasure, avail float64) []float64 {
	n := len(cm)
	out := make([]float64, n)
	if n == 0 {
		return out
	}
	var guess [4][]float64
	var total [4]float64
	for k := range guess {
		guess[k] = make([]float64, n)
	}
	for i, m := range cm {
		pctW := max(m.min, m.pct*avail)
		g := [4]float64{m.min, m.min, m.min, m.max}
		if m.pct > 0 {
			g[1], g[2], g[3] = pctW, pctW, pctW
		} else if m.hasFixed {
			g[2] = m.max
		}
		for k := range guess {
			guess[k][i] = g[k]
			total[k] += g[k]
		}
	}
	if avail <= total[0] {
		copy(out, guess[0])
		return out
	}
	for k := 1; k < 4; k++ {
		if avail <= total[k] {
			f := 0.0
			if d := total[k] - total[k-1]; d > 0 {
				f = (avail - total[k-1]) / d
			}
			for i := range out {
				out[i] = guess[k-1][i] + float64(f*(guess[k][i]-guess[k-1][i]))
			}
			return out
		}
	}
	copy(out, guess[3])
	extra := avail - total[3]
	kinds := []func(colMeasure) (bool, float64){
		func(m colMeasure) (bool, float64) { return m.pct == 0 && !m.hasFixed && m.occupied && m.max > 0, m.max },
		func(m colMeasure) (bool, float64) { return m.pct == 0 && !m.hasFixed && m.occupied, 1 },
		func(m colMeasure) (bool, float64) { return m.pct == 0 && m.hasFixed, max(m.max, eps) },
		func(m colMeasure) (bool, float64) { return m.pct > 0, m.pct },
		func(m colMeasure) (bool, float64) { return m.pct == 0 && !m.hasFixed, 1 },
		func(colMeasure) (bool, float64) { return true, 1 },
	}
	for _, kind := range kinds {
		sum := 0.0
		w := make([]float64, n)
		for i, m := range cm {
			if ok, v := kind(m); ok {
				w[i] = v
				sum += v
			}
		}
		if sum <= 0 {
			continue
		}
		for i := range out {
			out[i] += extra * w[i] / sum
		}
		return out
	}
	return out
}

// fixedWidths returns the column widths of the fixed layout of td with
// content columns' width avail, the spacing taken off (CSS 2.1, 17.5.2.1):
// a column's width, else
// the width of the first row's cell in it divided over the columns it
// spans; the other columns share what is left equally, and when every
// column sets its width the excess spreads in proportion. A cell width
// that is a calc() holding a percentage counts as auto.
//
// # Corpus evidence
//
//   - wpt: css-values/calc-width-table-fixed-1: Chromium 156's screenshot
//     draws a first-row cell of width calc(50% + 1px) in a 500px fixed
//     table exactly as one of width auto.
func (e *engine) fixedWidths(td *tableData, avail float64) []float64 {
	nc := td.nCols
	w := make([]float64, nc)
	set := make([]bool, nc)
	for i, col := range td.cols {
		for _, b := range []*box{col.group, col.col} {
			if b == nil {
				continue
			}
			switch b.st.Width.Kind {
			case css.Points:
				w[i], set[i] = max(clamp(b.st.Width.Value), 0), true
			case css.Percent:
				w[i], set[i] = max(resolve(b.st.Width, avail), 0), true
			case css.Auto, css.None, css.Normal, css.Number, css.FlexContent, css.MinContent, css.MaxContent, css.FitContent, css.FitContentOf, css.Stretch, css.Calc:
			}
		}
	}
	for _, c := range td.cells {
		cd := c.cell
		if cd.row != 0 || c.st.Width.Kind == css.Auto || c.st.Width.Kind == css.Calc {
			// A width mixing a length and a percentage sizes its column
			// as auto, as Chromium lays it out, where CSS Tables 3,
			// 3.9.3.1 counts it as two columns.
			continue
		}
		td.cellEdges(c, avail)
		cw, ok := specWidth(c, c.st.Width, avail)
		if !ok {
			continue
		}
		cw += hEdges(c)
		hs, _ := td.spacing()
		share := max(cw-float64(float64(cd.colSpan-1)*hs), 0) / float64(cd.colSpan)
		for x := cd.col; x < cd.col+cd.colSpan; x++ {
			if !set[x] {
				w[x], set[x] = share, true
			}
		}
	}
	sum, unset := 0.0, 0
	for i := range w {
		if set[i] {
			sum += w[i]
		} else {
			unset++
		}
	}
	rest := avail - sum
	switch {
	case unset > 0:
		for i := range w {
			if !set[i] {
				w[i] = max(rest, 0) / float64(unset)
			}
		}
	case rest > eps && sum > 0:
		for i := range w {
			w[i] += rest * w[i] / sum
		}
	case rest > eps && nc > 0:
		for i := range w {
			w[i] += rest / float64(nc)
		}
	}
	return w
}

// collapsed reports a row or column box with visibility: collapse, whose
// row or column is removed from the table (CSS 2.1, 17.5.5).
func collapsed(b *box) bool {
	return b != nil && b.st.Visibility == css.VisibilityCollapse
}

// columnWidths returns the used width of every column of td for a table
// content box of width w.
func (e *engine) columnWidths(td *tableData, w float64) []float64 {
	avail := max(w-td.hSpacing(), 0)
	var ws []float64
	if td.fixedLayout() {
		ws = e.fixedWidths(td, avail)
	} else {
		ws = autoWidths(e.measureColumns(td), avail)
	}
	for i := range td.cols {
		if td.colCollapsed(i) {
			ws[i] = 0
		}
	}
	return ws
}

// spanW returns the border box width of a cell spanning n columns from
// column c.
func (td *tableData) spanW(c, n int) float64 {
	hs, _ := td.spacing()
	return td.colX[c+n] - td.colX[c] - hs
}

// vaKind returns how a cell aligns vertically (CSS 2.1, 17.5.3): top,
// middle, bottom, or baseline for every other value.
func vaKind(st *css.Style) css.AlignKind {
	switch k := st.VerticalAlign.Kind; k {
	case css.AlignTop, css.Middle, css.AlignBottom:
		return k
	case css.Baseline, css.Sub, css.Super, css.TextTop, css.TextBottom, css.AlignLength:
	}
	return css.Baseline
}

// layoutTableOnce lays out the table box t in the containing block cb, the
// wrapper's content box, its border top at y: column widths (CSS 2.1,
// 17.5.2), row heights and cell alignment (17.5.3), then the rows down the
// pages, header and footer repeated where the table breaks.
func (e *engine) layoutTableOnce(t *box, cb cblock, y float64) {
	td := t.tdata
	t.laidOut = true
	e.tableEdges(td, cb.w)
	t.x, t.y = cb.x, y
	t.w = max(cb.w-hEdges(t), 0)
	hs, vs := td.spacing()
	nc, nr := td.nCols, len(td.rows)
	ws := e.columnWidths(td, t.w)
	td.colX = make([]float64, nc+1)
	td.colX[0] = hs
	for i, v := range ws {
		td.colX[i+1] = td.colX[i] + v + hs
		if td.colCollapsed(i) {
			td.colX[i+1] = td.colX[i]
		}
	}
	if td.collapse && nc > 0 {
		td.colX[0] = 0
		for i, v := range ws {
			td.colX[i+1] = td.colX[i] + v
		}
	}
	e.noPaginate++
	for _, c := range td.cells {
		if e.err != nil {
			break
		}
		e.layoutCell(td, c, t.w, -1)
	}
	e.noPaginate--
	if e.err != nil {
		return
	}
	rowH, base, hasBase := e.rowHeights(td, cb)
	if e.relayoutPercentCells(td, rowH, cb) {
		rowH, base, hasBase = e.rowHeights(td, cb)
	}
	td.rowBase, td.rowHasBase = base, hasBase
	end, pushed := e.placeRows(td, rowH, t.contentY())
	if pushed && e.relayout(y) {
		next := e.nextPage(y)
		if e.cols != nil && e.atPageTop(y) {
			next = e.cols.rowAfter(y, math.Inf(1))
		}
		t.y = next
		end, _ = e.placeRows(td, rowH, t.contentY())
	}
	rowH = td.rowH
	e.layoutTurnedSpans(td, t.w)
	for r, row := range td.rows {
		rb := row.box
		rb.laidOut = true
		rb.pd, rb.bd, rb.m = [4]float64{}, [4]float64{}, [4]float64{}
		rb.x = t.contentX() + td.colX[0]
		rb.w = max(td.colX[nc]-td.colX[0]-hs, 0)
		if nc == 0 {
			rb.w = max(t.w-2*hs, 0)
		}
		rb.h = rowH[r]
	}
	for _, c := range td.cells {
		cd := c.cell
		top := td.rows[cd.row].box
		last := td.rows[cd.row+cd.rowSpan-1].box
		h := last.y + last.h - top.y
		off := 0.0
		switch vaKind(c.st) {
		case css.AlignTop:
		case css.Middle:
			off = (h - cd.alignH) / 2
		case css.AlignBottom:
			off = h - cd.alignH
		case css.Baseline, css.Sub, css.Super, css.TextTop, css.TextBottom, css.AlignLength:
			if hasBase[cd.row] && cd.hasBase {
				off = base[cd.row] - cd.base
			}
		}
		if cd.split {
			off = cd.off
		}
		c.shift(0, top.y+max(off, 0)-c.y)
		c.insertStruts(top.y, cd.struts)
		c.y = top.y
		c.h = max(h-vEdges(c), 0)
		c.clipExact = td.exactCell(c)
		c.clipOpen = c.clipExact && td.rows[cd.row].box.st.ExactOpenSides
	}
	e.placeGroups(td)
	top := t.contentY()
	if nr > 0 {
		end = max(end, top)
	} else {
		end = top
		if nc > 0 {
			end += vs
		}
	}
	h := end - top
	if sh, ok := tableHeight(t, cb); ok {
		// The height is a minimum (CSS 2.1, 17.5.3), a table without a
		// row group's too, as Chromium sizes an empty table.
		h = max(h, sh)
	}
	t.h = max(h, 0)
	td.hasBaseline = nr > 0
	if nr > 0 {
		r0 := td.rows[0].box
		td.baseline = firstRowBaseline(td) - t.y
		if hasBase[0] && lineBaselined(td, 0) {
			td.baseline = r0.y + base[0] - t.y
		}
	}
	e.reach(t.y + t.borderH())
}

// lineBaselined reports a row r of td holding a cell aligned on the
// baseline of a line box or a row of its own, not one the bottom of its
// content stands for.
func lineBaselined(td *tableData, r int) bool {
	for _, c := range td.cells {
		if cd := c.cell; cd.row == r && cd.hasBase && !cd.synthBase && vaKind(c.st) == css.Baseline {
			return true
		}
	}
	return false
}

// firstRowBaseline returns the baseline of the first row of td when no
// cell of it is aligned on the baseline: the bottom content edge of the
// lowest cell in the row (CSS Tables 3, 3.10.2), its padding and its
// border, a collapsed half included, left out. A cell that spans rows
// counts for nothing, as Chromium aligns it; the bottom of the row
// stands when no other cell is in it.
//
// # Corpus evidence
//
//   - probe, html: Chromium aligns inline tables of one middle-aligned
//     cell holding a 10px box by the cell's content, whatever its bottom
//     border (10px or 20px, separate or collapsed) or padding; a row of
//     a 10px and a 30px cell by the lower content edge, a top-aligned
//     cell of height 40px by its stretched content edge; a row whose
//     40px cell spans two rows by its other, 10px cell.
func firstRowBaseline(td *tableData) float64 {
	r0 := td.rows[0].box
	y, found := 0.0, false
	for _, c := range td.cells {
		if c.cell.row != 0 || c.cell.rowSpan > 1 {
			continue
		}
		if b := c.contentY() + c.h; !found || b > y {
			y, found = b, true
		}
	}
	if !found {
		return r0.y + r0.h
	}
	return y
}

// layoutCell lays out the content of cell c of td at its column, below the
// table's top, for a table of content width cbw: its height and baseline
// are those of its content, and the table moves it into place. A fixedH
// of 0 or more is the definite content height the cell's percentage
// heights resolve against ([engine.relayoutPercentCells]). Measured
// before that, in a cell of a length height or a table of a height other
// than auto, a child scroll container of a percentage height counts its
// min-height alone, not its content, as Chromium sizes the cell; CSS
// Tables 3 leaves it open.
//
// # Corpus evidence
//
//   - probe, html: Chromium draws a 100px-tall cell holding a scroll
//     container of height 100% around 200px of content 100px tall, and
//     150px with a min-height of 150px; 200px tall for overflow visible,
//     hidden or clip, and for a cell of auto height. In a table of
//     height 100% (of an auto-height page) or 50% the cell is as tall as
//     the scroller's min-height, 100px; in a table of auto height, of a
//     cell of height 100% or of a row of height 100%, 200px, and a
//     scroller of height 50% and min-height 100px in a row of height
//     100px makes it 200px.
func (e *engine) layoutCell(td *tableData, c *box, cbw, fixedH float64) {
	cd := c.cell
	t := td.table
	c.laidOut = true
	td.cellEdges(c, cbw)
	c.x = t.contentX() + td.colX[cd.col]
	c.y = t.contentY()
	// The cell's border box is its columns' width, even below its
	// padding and borders, which the fixed layout does not count (CSS
	// 2.1, 17.5.2.1): its content box is then empty and its content
	// overflows, as Chromium draws it.
	c.w = td.spanW(cd.col, cd.colSpan) - hEdges(c)
	own := &bfc{}
	mc := &marginState{}
	_, _, quirkyCell := marginQuirks(c)
	mc.strut.quirkStart = quirkyCell
	kcb := cblock{x: c.contentX(), w: max(c.w, 0)}
	if fixedH >= 0 {
		kcb.h, kcb.hDefinite = fixedH, true
	} else if _, set := specHeight(c, c.st.Height, cblock{}); set || t.st.Height.Kind != css.Auto {
		kcb.shrinkScrollers = true
	}
	saved := e.enterClamp(c, kcb, c.contentY())
	end := formatterFor(c).layout(e, c, kcb, own, c.contentY(), mc)
	e.leaveClamp(saved)
	if quirkyCell {
		// A quirky container drops the quirky margins that adjoin the
		// start or the end of its content (HTML Standard, 15.3.3).
		mc.strut.quirky = 0
	}
	if e.opts.CellMarginOut {
		// Writer gives the cell's last paragraph or table its bottom
		// margin only under AddParaSpacingToTableCells
		// (SwFlowFrame::CalcAddLowerSpaceAsLastInTableCell).
		mc.strut = strut{}
	}
	end += mc.strut.sum()
	mc.commitEnd(end)
	end = max(end, own.bottom(), c.contentY())
	if sl, add := writerCellSlack(c, end); sl > 0 && e.opts.CellSlackOut {
		if !e.opts.CellLineSpacing {
			add = 0
		}
		end = max(end-sl+add, own.bottom(), c.contentY())
	}
	h := end - c.contentY()
	cd.contentEnd = end
	cd.alignH = h + vEdges(c)
	if sh, ok := specHeight(c, c.st.Height, cblock{}); ok {
		// A cell's height is a minimum of its row's (CSS 2.1, 17.5.3);
		// vertical-align places the content, not that height, in the
		// row, so a cell of a 50px height holding one line of text
		// centres the line under middle.
		h = max(h, sh)
	}
	c.h = h
	cd.natH = c.borderH()
	cd.base, cd.hasBase, cd.synthBase = 0, false, false
	if by, ok := firstBaseline(c); ok {
		cd.base, cd.hasBase = by-c.y, true
	} else if inFlowContent(c) {
		// A cell without a line box or a row has the bottom of its
		// content edge for baseline (CSS 2.1, 17.5.3).
		cd.base, cd.hasBase, cd.synthBase = end-c.y, true, true
	}
}

// writerCellSlack returns the room a proportional line spacing adds under
// the last line of the cell c, whose content ends at end, when that line
// is a Writer paragraph's ([css.Office.WriterLines]) and ends the cell,
// the paragraph's bottom margin alone after it, and the space Writer adds
// for that spacing in its place under [Options.CellLineSpacing]
// ([writerCellLineSpacing]): under [Options.CellSlackOut] Writer sizes a
// cell without the room, which hangs into the margin or the cell's
// padding.
//
// # Corpus evidence
//
//   - libreoffice/odt layout/footer-fly-table.fodt: the empty 11 pt
//     paragraphs at 150 % of a form's cells make rows of 18 pt, its
//     settings stating AddParaSpacingToTableCells alone.
//   - libreoffice/odt layout/abi11870-2.odt: the one-line cells of its
//     Legende table, paragraphs at 150 % with a 0.212 cm bottom margin
//     and 0.097 cm of padding, make rows 27.85 pt apart, a line at 100 %
//     and the margin, its settings stating AddParaSpacingToTableCells
//     alone.
//   - libreoffice/odt odfimport/incorrectsum.odt: cells of 12 pt lines at
//     115 % under AddParaLineSpacingToTableCells make rows 28.35 pt
//     apart, 2.05 pt more than at 100 %.
//   - probe, odt: through gotenberg/gotenberg:9.15.0, a one-cell table
//     of a 12 pt Liberation Serif paragraph at 150 % is as tall as at
//     100 % under settings that leave AddParaLineSpacingToTableCells out
//     or false, and 6.85 pt taller under AddParaSpacingToTableCells and
//     AddParaLineSpacingToTableCells true or without settings.
func writerCellSlack(c *box, end float64) (room, spacing float64) {
	// c.h is not yet the content's height: measure against end.
	saved := c.h
	c.h = end - c.contentY()
	l, p := trailingLine(c, true)
	c.h = saved
	if l == nil || !p.st.WriterLines {
		return 0, 0
	}
	return min(l.slack, l.h), writerCellLineSpacing(p.st)
}

// writerCellLineSpacing returns the space Writer adds under the last
// paragraph of a table cell, of style st, for its proportional line
// spacing above 100 %: the font size times the percent above 100 times
// [writerLineSpacingFactor], in whole twips (SwBorderAttrs::
// CalcLineSpacing_), whatever the paragraph's faces.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, a 20 pt paragraph
//     of Noto Sans, DejaVu Sans or Carlito at 150 % or 200 % ends its
//     cell 11.5 pt or 23 pt lower than at 100 % under
//     AddParaLineSpacingToTableCells, though the three faces' lines
//     differ in height.
func writerCellLineSpacing(st *css.Style) float64 {
	if st.LineRule != css.LineRuleMultiple || st.LineHeight.Kind != css.Number {
		return 0
	}
	prop := math.Round(st.LineHeight.Value * 100)
	if prop <= 100 {
		return 0
	}
	return math.Trunc(math.Round(st.FontSize*20)*(prop-100)*writerLineSpacingFactor/100) / 20
}

// writerLineSpacingFactor is the factor of a font's size Writer takes for
// the height of its line when it adds a proportional spacing under a
// table cell's last paragraph ([writerCellLineSpacing]).
const writerLineSpacingFactor = 1.15

// inFlowContent reports a box c holding a block-level box in its flow,
// neither absolutely positioned nor floated, an anonymous one counting by
// what it holds: an inline that makes no line box is collapsed white
// space. An empty cell takes no part in its row's baseline alignment, as
// Chromium aligns it.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 aligns a cell
//     holding a 40px block on the bottom of a 100px block in the next
//     cell, and a row of an empty cell of 50px bottom padding beside
//     that 40px cell is 50px tall.
//   - wpt: css/css-tables/table-cell-baseline-static-position, a cell
//     holding white space and an absolutely positioned box, which takes
//     no part.
func inFlowContent(c *box) bool {
	for _, k := range c.kids {
		if k.abs || k.float != css.FloatNone || k.kind == kindText || k.kind == kindInline || k.kind == kindBreak {
			continue
		}
		if !k.anon || inFlowContent(k) {
			return true
		}
	}
	return false
}

// tableHeight returns the content height the table box t asks for, a
// minimum its rows may exceed (CSS 2.1, 17.5.3; CSS Tables 3, 3.10.1):
// its height, held by its max-height and min-height, min-height winning
// (CSS 2.1, 10.7), or its min-height alone when its height is auto;
// false when it asks for none. CSS Tables 3 names neither min-height nor
// max-height: this follows Chromium, whose max-height never shrinks the
// rows.
//
// # Corpus evidence
//
//   - probe, html: Chromium draws tables of 10px content, border-box
//     sized, 100px tall for min-height 100px, 60px for height 150px and
//     max-height 60px, 120px for height 40px and min-height 120px,
//     100px for min-height 100px and max-height 60px, and a caption
//     outside the 100px; one of content-box sizing and min-height 100px
//     draws its content 100px tall.
//   - probe, html: Chromium 156 draws a 100px wide table of aspect-ratio
//     2 50px tall, and a cell of aspect-ratio 2 and width 100px at its
//     content's height.
func tableHeight(t *box, cb cblock) (float64, bool) {
	h, ok := specHeight(t, t.st.Height, cb)
	if td := t.tdata; td != nil && td.hasBoxH {
		// A flex or grid container sizes the item: the table box takes
		// that size, its height property aside (CSS Flexbox 1, 4).
		h, ok = max(td.boxH-vEdges(t), 0), true
	}
	if !ok {
		// A preferred aspect ratio gives the height of the table box
		// from its width (CSS Sizing 4, 4.2), as Chromium sizes it.
		h, ok = ratioHeight(t)
	}
	if ok {
		if mx, set := specHeight(t, t.st.MaxHeight, cb); set {
			h = min(h, mx)
		}
	}
	if mn, set := specHeight(t, t.st.MinHeight, cb); set && (!ok || mn > h) && mn > 0 {
		h, ok = mn, true
	}
	return h, ok
}

// relayoutPercentCells lays out again, at the height its rows give it, each
// cell of td with a child of a percentage height, when the table, the
// cell's row or the cell has a height of its own: the children's
// percentages then resolve against the cell's height, as Chromium lays
// them out (CSS Tables 3 leaves it open). A percentage height on the row
// or the cell of a table of auto height resolves to nothing and counts as
// none. It reports whether it laid one out again.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) draws a child
//     of height 100% and min-height 30px, scroll container or not, 30
//     pixels tall in a cell of height 100% or 50% beside a 60 pixel cell,
//     and in a row of height 100%, of a table of auto height; 60 pixels in
//     a cell of height 20px, in a table of height 80px whatever the row's
//     or the cell's height, and in a table of height 100% of a 100 pixel
//     block.
//   - wpt, css/css-tables/height-distribution/percentage-sizing-of-table-cell-children-006.html:
//     Chromium draws the 100% scroll container of a cell of height 100% at
//     its min-height.
func (e *engine) relayoutPercentCells(td *tableData, rowH []float64, cb cblock) bool {
	_, tableSet := specHeight(td.table, td.table.st.Height, cb)
	tableSet = tableSet || td.hasBoxH
	_, vs := td.spacing()
	again := false
	e.noPaginate++
	defer func() { e.noPaginate-- }()
	for _, c := range td.cells {
		cd := c.cell
		if e.err != nil || !percentKid(c) {
			continue
		}
		_, rowSet := specHeight(td.rows[cd.row].box, td.rows[cd.row].box.st.Height, cb)
		_, cellSet := specHeight(c, c.st.Height, cblock{})
		if !tableSet && !rowSet && !cellSet {
			continue
		}
		h := 0.0
		for r := cd.row; r < cd.row+cd.rowSpan && r < len(rowH); r++ {
			h += rowH[r]
		}
		h += float64(vs * float64(max(cd.rowSpan-1, 0)))
		e.layoutCell(td, c, td.table.w, max(h-vEdges(c), 0))
		again = true
	}
	return again
}

// percentKid reports a cell with an in-flow child of a percentage height.
func percentKid(c *box) bool {
	for _, k := range c.kids {
		if !k.abs && k.float == css.FloatNone && (k.st.Height.HasPercent() || k.st.MinHeight.HasPercent()) {
			return true
		}
	}
	return false
}

// rowHeights returns the height of every row of td (CSS 2.1, 17.5.3): its
// height property, at least its cells' and the room baseline alignment
// takes, with the excess of spanning cells and of the table's height
// spread over the rows; and every row's baseline below its top. A
// percentage height on a row or on a cell counts for nothing in a row's
// minimum (CSS Tables 3, 3.10.1): it resolves, as Chromium does, against
// the table's content height less the border spacing above the first row
// and below the last, when the table's height is not auto, and the
// table's excess over the rows' minimums grows the rows of a percentage
// up to it first, in row order; the percentages past 100% in all are
// cut, the later rows first. The rest goes to the rows of auto height,
// else to those of a fixed height, else to all, in proportion to their
// heights.
//
// # Corpus evidence
//
//   - probe, html: in tables 100px tall, Chromium draws rows of a 30%
//     cell and of 10px content 30px and 70px; of an 80% cell and of 40px
//     content 60px and 40px; of a 30% cell holding 50px and of 10px
//     content 50px each; of two 60% cells 60px and 40px; of two 50px rows
//     whose cells are 100% tall 50px each.
func (e *engine) rowHeights(td *tableData, cb cblock) ([]float64, []float64, []bool) {
	nr := len(td.rows)
	_, vs := td.spacing()
	rowH := make([]float64, nr)
	base := make([]float64, nr)
	below := make([]float64, nr)
	hasBase := make([]bool, nr)
	pct := make([]float64, nr)
	fixed := make([]bool, nr)
	exact := make([]bool, nr)
	tableH, tableSet := tableHeight(td.table, cb)
	for r, row := range td.rows {
		st := row.box.st
		if h, ok := specHeight(row.box, st.Height, cblock{}); ok {
			rowH[r] = h + td.leastBorders(r)
			fixed[r] = true
		}
		if td.exactRow(r) {
			exact[r] = true
		}
		if st.Height.Kind == css.Percent {
			pct[r] = max(clamp(st.Height.Value), 0)
		}
	}
	var spans []*box
	for _, c := range td.cells {
		cd := c.cell
		if cd.rowSpan > 1 {
			spans = append(spans, c)
			continue
		}
		switch c.st.Height.Kind {
		case css.Points:
			fixed[cd.row] = true
		case css.Percent:
			pct[cd.row] = max(pct[cd.row], clamp(c.st.Height.Value))
		case css.Auto, css.None, css.Normal, css.Number, css.FlexContent, css.MinContent, css.MaxContent, css.FitContent, css.FitContentOf, css.Stretch, css.Calc:
		}
		if exact[cd.row] {
			// An exact row clips its cells' content (css.Office.ExactHeight).
			continue
		}
		rowH[cd.row] = max(rowH[cd.row], cd.natH)
		if vaKind(c.st) == css.Baseline && cd.hasBase {
			// A cell's baseline may lie below its bottom (a line box
			// whose line-height is smaller than its font): the part
			// below the baseline is then negative, not zero.
			if !hasBase[cd.row] {
				below[cd.row] = cd.natH - cd.base
			}
			base[cd.row] = max(base[cd.row], cd.base)
			below[cd.row] = max(below[cd.row], cd.natH-cd.base)
			hasBase[cd.row] = true
		}
	}
	for r := range rowH {
		if hasBase[r] {
			rowH[r] = max(rowH[r], base[r]+below[r])
		}
	}
	if tableSet {
		left := 1.0
		for r := range pct {
			pct[r] = min(pct[r], max(left, 0))
			left -= pct[r]
		}
	} else {
		clear(pct)
	}
	slices.SortStableFunc(spans, func(a, b *box) int { return cmp.Compare(a.cell.rowSpan, b.cell.rowSpan) })
	for _, c := range spans {
		cd := c.cell
		if wordTurnedSpan(c) {
			// Its rows keep their heights: its lines take their length
			// from them ([engine.layoutTurnedSpans]).
			continue
		}
		hs := rowH[cd.row : cd.row+cd.rowSpan]
		have := float64(cd.rowSpan-1) * vs
		for _, h := range hs {
			have += h
		}
		if extra := cd.natH - have; extra > eps {
			td.spreadSpan(hs, exact[cd.row:cd.row+cd.rowSpan], extra)
		}
	}
	for r := range td.rows {
		if td.rowCollapsed(r) {
			rowH[r] = 0
		}
		if exact[r] {
			rowH[r], _ = specHeight(td.rows[r].box, td.rows[r].box.st.Height, cblock{})
		}
	}
	if tableSet && nr > 0 {
		total := float64(nr+1) * vs
		for _, h := range rowH {
			total += h
		}
		ref := max(tableH-2*vs, 0)
		extra := tableH - total
		for r := range rowH {
			if want := float64(pct[r]*ref) - rowH[r]; want > eps && extra > eps && !exact[r] && !td.rowCollapsed(r) {
				give := min(want, extra)
				rowH[r] += give
				extra -= give
			}
		}
		if extra > eps {
			lo, hi := td.headN, nr-td.footN
			if lo >= hi {
				lo, hi = 0, nr
			}
			td.spreadRows(rowH[lo:hi], pct[lo:hi], fixed[lo:hi], lo, extra)
		}
	}
	return rowH, base, hasBase
}

// spreadSpan gives the rows hs, which a cell spans, the height extra they
// lack to hold it, the exact ones aside: under Writer's and Word's rules
// ([tableData.spanLast]) the last of them takes it all, the rows above
// keeping the height of their own cells; otherwise the rows share it in
// proportion to their heights, as Chromium sizes them (CSS Tables 3,
// 3.7.3 leaves the distribution open).
//
// # Corpus evidence
//
//   - probe, docx: t1-docx-span-cut: Word prints a cell of 70 lines
//     merged down over rows of 3 lines (S, M) with the S row 37 pt tall,
//     its own lines and borders, the M row from 266.58 pt down to the
//     page's end and on to 433.65 pt of the next page; nested in a cell,
//     the same.
//   - probe, odt: Writer (Gotenberg 9.10.3) prints a cell of 30 lines
//     spanning two rows of 3 lines, of 2 and 6 lines, and spanning three
//     rows of 5, 1 and 2 lines with the rows above the last as tall as
//     their own lines, the last row holding the rest.
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) shares it in
//     proportion: rows of 2 and 6 lines beside 30 lines print 106 and
//     256 pt tall.
func (td *tableData) spreadSpan(hs []float64, exact []bool, extra float64) {
	if !td.spanLast {
		spreadFree(hs, exact, extra)
		return
	}
	for i := len(hs) - 1; i >= 0; i-- {
		if i < len(exact) && !exact[i] {
			hs[i] += extra
			return
		}
	}
}

// spreadRows spreads the excess extra of a table's height over the rows
// hs, the rows of td from first: the rows of auto height, else those of
// a fixed height, else all of them, collapsed rows aside, in proportion
// to their heights.
func (td *tableData) spreadRows(hs, pct []float64, fixed []bool, first int, extra float64) {
	for _, pick := range []func(int) bool{
		func(i int) bool { return pct[i] == 0 && !fixed[i] },
		func(i int) bool { return pct[i] == 0 },
		func(int) bool { return true },
	} {
		var idx []int
		for i := range hs {
			if pick(i) && !td.rowCollapsed(first+i) {
				idx = append(idx, i)
			}
		}
		if len(idx) == 0 {
			continue
		}
		sub := make([]float64, len(idx))
		for k, i := range idx {
			sub[k] = hs[i]
		}
		spread(sub, extra)
		for k, i := range idx {
			hs[i] = sub[k]
		}
		return
	}
}

// spread adds extra to the heights hs in proportion to them, equally when
// they are all zero.
func spread(hs []float64, extra float64) {
	sum := 0.0
	for _, h := range hs {
		sum += h
	}
	for i := range hs {
		if sum > 0 {
			hs[i] += extra * hs[i] / sum
		} else {
			hs[i] += extra / float64(len(hs))
		}
	}
}

// rowUnit is a run of body rows placed on one page: rows a row-spanning
// cell joins, and rows the break properties keep together.
type rowUnit struct {
	lo, hi int
	h      float64
	// forced reports a forced page break before the unit.
	forced bool
}

// breakBefore returns the break-before value in force before row r: its
// own, or its row group's at the group's first row.
func (td *tableData) breakBefore(r int) (forced, avoid bool) {
	vals := []css.Break{td.rows[r].box.st.BreakBefore}
	if td.firstRow(r) {
		vals = append(vals, td.rows[r].group.st.BreakBefore)
	}
	if r > 0 {
		vals = append(vals, td.rows[r-1].box.st.BreakAfter)
		if td.lastRow(r - 1) {
			vals = append(vals, td.rows[r-1].group.st.BreakAfter)
		}
	}
	for _, v := range vals {
		forced = forced || isForced(v)
		avoid = avoid || v == css.BreakAvoid || v == css.BreakAvoidPage
	}
	return forced, avoid
}

// halfAbove and halfBelow return half the widest collapsed border on the
// edge above and below row r, 0 in the separated model.
func (td *tableData) halfAbove(r int) float64 {
	if !td.collapse || td.nCols == 0 {
		return 0
	}
	h := 0.0
	for c := range td.nCols {
		h = max(h, td.hl[r*td.nCols+c].w/2)
	}
	return h
}

func (td *tableData) halfBelow(r int) float64 { return td.halfAbove(r + 1) }

// placeRows sets the top of every row of td, from start, the content top
// of the table box, and returns the bottom of the table's content. A row
// that does not fit what is left of a page breaks inside its cells at a
// line boundary (CSS Fragmentation 3, 4.4, as Chromium and WeasyPrint
// break table rows): each cell's content after its break continues at the
// top of the row's piece on the next page, under a copy of the header
// group, and the page it leaves ends with a copy of the footer group. A
// row that avoids breaks inside it, or whose content has no line that
// fits, moves to the next page whole instead, as do the runs of rows
// rowUnits keeps together. A row with nothing to break at, taller than a
// page area, lands at a page top and overflows onto the pages below,
// sliced at each cut, the rows after it following its full height. pushed
// reports that the first rows would leave the header alone on the
// table's first page: the caller moves the table to the next page. The
// heights as placed, a split row's gaps included, land in td.rowH.
func (e *engine) placeRows(td *tableData, rowH []float64, start float64) (float64, bool) {
	nr := len(td.rows)
	_, vs := td.spacing()
	gap := vs
	td.seqs = nil
	for _, c := range td.cells {
		c.cell.split, c.cell.struts, c.cell.cuts = false, nil, nil
	}
	rowH = slices.Clone(rowH)
	td.rowH = rowH
	var seq []placedRow
	y := start + vs
	if td.collapse {
		y = start
	}
	if nr == 0 {
		return start, false
	}
	headN, footN := td.headN, td.footN
	paginate := e.paginating()
	sumH := func(lo, hi int) float64 {
		s := 0.0
		for r := lo; r < hi; r++ {
			s += rowH[r]
		}
		if hi > lo {
			s += float64(float64(hi-lo-1) * gap)
		}
		return s
	}
	if td.collapse {
		gap = 0
	}
	headH, footH := sumH(0, headN), sumH(nr-footN, nr)
	lastTop := y
	place := func(lo, hi int) {
		for r := lo; r < hi; r++ {
			if td.rowCollapsed(r) {
				// A collapsed row takes no border spacing either: it
				// sits on the bottom of the row above (CSS 2.1, 17.5.5).
				td.rows[r].box.y = y
				if r > 0 {
					td.rows[r].box.y = y - gap
				}
				seq = append(seq, placedRow{r: r})
				continue
			}
			lastTop = y
			td.rows[r].box.y = y
			seq = append(seq, placedRow{r: r})
			y += rowH[r] + gap
		}
		e.reach(y)
	}
	units := e.rowUnits(td, rowH, gap, max(e.pageH-headH-footH-2*vs, 0))
	repeat := paginate && len(units) > 0
	repeatHead := repeat && headN > 0
	repeatFoot := repeat && footN > 0
	footNeed := func(u rowUnit) float64 {
		if td.collapse {
			if footN > 0 {
				return footH + td.halfBelow(nr-1)
			}
			if td.wordLines() && u.hi < nr {
				return td.breakRoom(u.hi-1, false)
			}
			return td.halfBelow(u.hi - 1)
		}
		if footN > 0 {
			return footH + vs
		}
		return 0
	}
	contStart := func(u rowUnit, head bool) float64 {
		switch {
		case head && td.collapse:
			return td.halfAbove(0) + headH
		case head:
			return vs + headH + vs
		case td.collapse && td.wordLines() && u.lo > 0:
			return td.breakRoom(u.lo, true)
		case td.collapse:
			return td.halfAbove(u.lo)
		}
		return vs
	}
	if headH+footH > e.pageH/2 {
		// Copies that would fill half the page area leave too little room
		// for the rows they repeat over.
		repeatHead, repeatFoot = false, false
	}
	type footCopy struct {
		seq, at int
		top     float64
	}
	var foots []footCopy
	place(0, headN)
	headTop := td.rows[0].box.y
	if paginate && headN > 0 && td.clonesHead() && !e.atPageTop(td.table.y) {
		// A header group of cells that clone their decorations, which
		// the page cuts split rather than move, and that does not fit
		// what is left of the page moves the table to the next page, as
		// Writer moves a table whose repeated heading does not fit.
		if end := y - gap; end > e.pageTop(e.pageOf(headTop)+1)+eps && end-td.table.y <= e.pageH+eps {
			return y, true
		}
	}
	page := e.pageOf(y)
	onPage := 0
	// endPage ends the current page: a copy of the footer group at top,
	// then the run of rows, and the next page starts with a copy of the
	// header group when head.
	endPage := func(top float64, foot, head bool) {
		if foot {
			foots = append(foots, footCopy{seq: len(td.seqs), at: len(seq), top: top})
			for r := nr - footN; r < nr; r++ {
				seq = append(seq, placedRow{r: r})
			}
		}
		td.seqs = append(td.seqs, seq)
		seq = nil
		page++
		if head {
			p := e.pageTop(page)
			copyTop := p + vs
			if td.collapse {
				copyTop = p + td.halfAbove(0)
			}
			for r := range headN {
				seq = append(seq, placedRow{r: r, dy: copyTop - headTop})
			}
		}
	}
	// split places the one-row unit u from y, broken across pages at line
	// boundaries inside its cells. Unless force, it places nothing and
	// reports false when no cell keeps a line on the current page.
	split := func(u rowUnit, force bool) bool {
		r := u.lo
		rowTop := y
		cells := td.splitCells(r, e.opts.BrowserRules)
		// The cells that hold a table break in place, through an index
		// that moves the rest of their content lazily and reads it around
		// each cut, until the row is done.
		var ix *splitIndex
		for _, sc := range cells {
			if sc.live {
				if ix == nil {
					ix = newSplitIndex()
					defer func() {
						ix.flush()
						e.splitSteps += ix.steps
					}()
				}
				sc.ix = ix
			}
		}
		own := len(cells)
		cells = append(cells, td.spanParts(r, rowTop, e.opts.BrowserRules)...)
		// holds reports a cell whose bottom the row's bottom follows: its
		// own, and one spanning rows that ends in it and grows it.
		holds := func(i int) bool {
			cd := cells[i].c.cell
			return i < own || !td.spansOverflow && cd.row+cd.rowSpan-1 == r
		}
		// jumps is the room the cuts skipped between the end of a piece's
		// page and the top of the next piece, under a copy of the header:
		// a row sliced at a cut keeps its height below them.
		jumps := 0.0
		bottom := func() float64 {
			b := rowH[r] + jumps
			for i, sc := range cells {
				if holds(i) {
					b = max(b, sc.bottom)
				}
			}
			return b
		}
		pieceTop, cutTop, first := rowTop, false, true
		for e.err == nil {
			pb := e.rowsBottom(td, page)
			if rowTop+bottom()+footNeed(u) <= pb+eps {
				break
			}
			end := pb
			if repeatFoot {
				end -= footNeed(u)
			}
			if !chooseCuts(cells, pieceTop-rowTop, end-rowTop, first && !force) {
				if first && !force {
					return false
				}
				// Nothing fits: the content overflows this page.
				page++
				e.reach(e.pageTop(page))
				continue
			}
			at := e.pageTop(page + 1)
			if repeatHead {
				at += contStart(u, true)
			}
			inner := at
			if repeatHead && td.collapse {
				inner += td.edgeHalf(headN - 1)
			}
			for _, sc := range cells {
				if sc.has {
					if sc.span {
						sc.c.cell.split, sc.c.cell.off = true, 0
					}
					sc.open(inner - rowTop)
				}
			}
			y1 := end
			if !repeatFoot {
				y1 = max(rowTop+pieceEnd(cells, end-rowTop), pieceTop)
			}
			for _, sc := range cells[own:] {
				if sc.has {
					sc.c.cell.cuts = append(sc.c.cell.cuts, spanCut{end: y1, at: at})
				}
			}
			jumps += max(at-end, 0)
			seq = append(seq, placedRow{r: r, piece: true, y0: pieceTop, y1: y1, cutTop: cutTop, cutBottom: true, first: first})
			endPage(end+gap, repeatFoot, repeatHead)
			pieceTop, cutTop, first = at, true, false
			e.reach(at)
		}
		h := bottom()
		rowH[r] = h
		td.rows[r].box.y = rowTop
		pr := placedRow{r: r}
		if !first {
			pr = placedRow{r: r, piece: true, y0: pieceTop, y1: rowTop + h, cutTop: true}
			for _, sc := range cells[:own] {
				sc.c.cell.split = true
			}
		}
		// A cell spanning rows below this one that the breaks grew grows
		// the last of them.
		for _, sc := range cells[own:] {
			cd := sc.c.cell
			last := cd.row + cd.rowSpan - 1
			if last <= r || td.spansOverflow || td.exactRow(last) {
				continue
			}
			below := h
			for k := r + 1; k <= last; k++ {
				below += gap + rowH[k]
			}
			if need := sc.bottom - below; need > eps {
				rowH[last] += need
			}
		}
		seq = append(seq, pr)
		lastTop = max(pieceTop, rowTop+h-metricSlack)
		y = rowTop + h + gap
		e.reach(y)
		onPage = 1
		return true
	}
	for k, u := range units {
		if e.err != nil {
			return y, false
		}
		if paginate {
			page = max(page, e.pageOf(lastTop))
			need := u.h + footNeed(u)
			pb := e.rowsBottom(td, page)
			canBreak := onPage > 0 || k == 0 && (headN > 0 || !e.atPageTop(td.table.y))
			single := u.hi-u.lo == 1
			fits := y+need <= pb+eps
			if k == 0 && !fits && !u.forced && e.cols != nil && e.atPageTop(td.table.y) && e.cols.rowAfter(td.table.y, y-td.table.y+need) > td.table.y {
				// The top of a column of a row the page cuts below other
				// content is no fresh start: a first row that does not fit
				// the column moves the table to the next row of columns
				// ([colCtx.rowAfter]).
				return y, true
			}
			if k == 0 && headN == 0 && !fits && !u.forced && e.keepsFirstRow(td) {
				// The first rows of a breaking float stay where it stands,
				// past the end of the page, and the next ones start the
				// next page.
				place(u.lo, u.hi)
				endPage(y, false, false)
				if k+1 < len(units) {
					y = e.pageTop(page) + contStart(units[k+1], false)
				}
				onPage = 0
				continue
			}
			// A forced break before the first body row is the table's own
			// unless a header group precedes it: then it falls between
			// the header group and the body (CSS 2.1, 13.3.1).
			forced := u.forced && (k > 0 || headN > 0)
			// A row group that avoids breaks inside it and does not fit
			// what is left of the page starts the next one, even when it
			// is taller than a page and breaks there anyway (CSS
			// Fragmentation 3, 4.4). A forced break inside it ends what
			// has to fit.
			groupMoves := false
			if g := td.rows[u.lo].group; canBreak && !forced && td.firstRow(u.lo) && avoidsInside(g) {
				end := u.lo
				for end+1 < nr-footN && td.rows[end+1].group == g {
					if f, _ := td.breakBefore(end + 1); f {
						break
					}
					end++
				}
				groupMoves = y+sumH(u.lo, end+1)+footNeed(u) > pb+eps
			}
			kept := td.avoidsSplit(u.lo) && (fits || !td.keptBreaksHere(u.lo, y, pb-footNeed(u), e.rowsBottom(td, page+1)-e.pageTop(page+1)-contStart(u, repeatHead), u.h))
			if !fits && single && !forced && canBreak && !groupMoves && !kept && !td.leastMoves(u.lo, y, pb) && split(u, false) {
				continue
			}
			brk := forced || canBreak && !fits || groupMoves
			if brk && !forced && k == 0 && !e.atPageTop(td.table.y) && y-td.table.y+need <= e.pageH+eps {
				return y, true
			}
			if brk {
				endPage(y, repeatFoot && onPage > 0, false)
				p := e.pageTop(page)
				if repeatHead && contStart(u, true)+need <= e.pageH+eps {
					copyTop := p + vs
					if td.collapse {
						copyTop = p + td.halfAbove(0)
					}
					for r := range headN {
						seq = append(seq, placedRow{r: r, dy: copyTop - headTop})
					}
					y = p + contStart(u, true)
				} else {
					y = p + contStart(u, false)
				}
				onPage = 0
				td.cutSpans(u.lo, p, y, rowH, gap, e.opts.BrowserRules)
			}
			if single && y+u.h+footNeed(u) > e.rowsBottom(td, page)+eps {
				split(u, true)
				continue
			}
		}
		place(u.lo, u.hi)
		if paginate {
			// A run taller than the page overflows onto the pages below.
			lastTop = max(lastTop, y-gap-metricSlack)
		}
		onPage += u.hi - u.lo
	}
	if footN > 0 {
		place(nr-footN, nr)
		for _, f := range foots {
			dy := f.top - td.rows[nr-footN].box.y
			s := td.seqs[f.seq]
			for i := f.at; i < len(s); i++ {
				s[i].dy = dy
			}
		}
	}
	td.seqs = append(td.seqs, seq)
	last := td.rows[nr-1].box
	end := last.y + rowH[nr-1] + vs
	if td.collapse {
		end = last.y + rowH[nr-1]
	}
	return end, false
}

// clonesHead reports whether a cell of the header group of td clones its
// decorations at every break (css.DecorationCloneAll), as Writer's cells
// do, the table's own value deciding in the collapsing border model.
func (td *tableData) clonesHead() bool {
	if td.collapse {
		return td.table.st.BoxDecorationBreak == css.DecorationCloneAll
	}
	for _, c := range td.cells {
		if c.cell.row < td.headN && c.st.BoxDecorationBreak == css.DecorationCloneAll {
			return true
		}
	}
	return false
}

// keptBreaksHere reports a row r of td that avoids breaks inside it,
// h tall, that breaks where it stands under Writer's rules
// ([tableData.tallKept]) when its top lands at y and the page's room ends
// at end, fresh being the room it would find on the next page: when it
// is taller than that room and the next page would hold at most one more
// line of each of its cells than this one. Otherwise it moves to the next
// page first.
//
// # Corpus evidence
//
//   - probe, odt: Writer (Gotenberg 9.10.3) breaks a table's first or
//     second row of keep-together, of 12pt lines and taller than a page,
//     where it stands when the page holds at least the lines of a full
//     page less one, and moves it to the next page otherwise: bodies of
//     200 to 700pt, rows just over and twice a page, content above in
//     2pt steps, the switch between 0 and 26pt of content above, one line
//     of room apart in every case.
//   - probe, odt: a kept row that a cell spanning rows makes taller than
//     a page, whose own lines fit where it stands, breaks there.
func (td *tableData) keptBreaksHere(r int, y, end, fresh, h float64) bool {
	if td.tallKept == 0 || h <= fresh+eps {
		return false
	}
	gain := 0
	for _, sc := range td.splitCells(r, false) {
		// count returns the break points, one a position, that room
		// keeps the content above. Writer counts those of the page the
		// row starts on without the cell's bottom edges, those of a fresh
		// page with them.
		count := func(room float64) int {
			n, last := 0, 0.0
			for _, k := range sc.cands {
				if k.y > last+eps && k.y <= room+metricSlack {
					n, last = n+1, k.y
				}
			}
			if sc.end <= room+metricSlack {
				n++
			}
			return n
		}
		gain = max(gain, count(fresh-sc.tail)-count(end-y))
	}
	return gain <= 1
}

// avoidsSplit reports a row of td that avoids breaks inside it (CSS
// Fragmentation 3, 3.2). A row group or a table that avoids them moves
// whole when it fits a page, rowUnits and the block flow see to that;
// one taller than a page breaks inside anyway, its rows too.
func (td *tableData) avoidsSplit(r int) bool {
	return avoidsInside(td.rows[r].box)
}

// leastMoves reports a row r of td laid out by Word's rules
// (css.Style.WordRules) whose least height, its stated height, does not
// fit the room from its top y to the page's end pb: Word moves such a row
// to the next page whole rather than split it, where it splits a row of
// a smaller least height, or of none, that holds more lines than fit
// (ECMA-376 Part 1, 17.4.81 trHeight, hRule atLeast).
//
// # Corpus evidence
//
//   - probe, docx: a row of four 11-point lines and a least height of 45
//     points moves whole where 42.5 points (three lines) or 15.6 (one
//     line) are left; one of a least height of 15 points, or of none,
//     splits after the two lines that fit.
func (td *tableData) leastMoves(r int, y, pb float64) bool {
	st := td.rows[r].box.st
	if td.table.st.WordRules == 0 || st.Height.Kind != css.Points || st.ExactHeight {
		return false
	}
	return y+st.Height.Value+td.leastBorders(r) > pb+eps
}

// leastBorders returns what the least height of row r of td grows by
// from the borders above and below it: Word measures a row's least
// height between its borders, under Word's rules in the collapsing model
// ([tableData.wordLines]), where CSS measures it across them, from the
// middle of the grid line above to the middle of the one below (CSS 2.1,
// 17.6.2). An exact row keeps its height.
//
// # Corpus evidence
//
//   - probe, docx: rows of a 900-twip least height under 2.25-point
//     outer and 0.75-point inside borders, in compatibility modes 15 and
//     11: Word prints 45.00 points between each row's borders, the rows'
//     text 45.75 apart.
//   - poi/docx document/form_footnotes.docx: the 903-twip row H prints
//     45.24 points between its borders.
func (td *tableData) leastBorders(r int) float64 {
	if !td.wordLines() || td.rows[r].box.st.ExactHeight {
		return 0
	}
	return td.halfAbove(r) + td.halfBelow(r)
}

// breakRoom returns how far the border a table laid out by Word's rules
// repeats at a page break between rows reaches past row r's own share of
// the grid line ([tableData.wordLines], css.Office.BreakBorders): over
// the row's top at the head of a page when top, under its bottom at the
// foot of one otherwise. The border runs from the page's top edge, or
// from the bottom of the row's content, at its whole width.
//
// # Corpus evidence
//
//   - probe, docx: a table of 2.25-point outer and 0.75-point inside
//     borders, in compatibility modes 15 and 11, crossing a page: Word
//     prints the 2.25-point bottom border under the last row of the page
//     and the top border from the next page's top edge, the first row's
//     text 2.25 points below it.
//   - poi/docx document/form_footnotes.docx: the 2.25-point borders of
//     the rows' tblPrEx are drawn at 669.24 on page 1 and from 36.00 on
//     page 2.
func (td *tableData) breakRoom(r int, top bool) float64 {
	w := 0.0
	for c := range td.nCols {
		w = max(w, td.breakEdge(r, c, top).w)
	}
	h := td.halfBelow(r)
	if top {
		h = td.halfAbove(r)
	}
	return max(w-h, 0)
}

// breakEdge returns the border of column c a table laid out by Word's
// rules repeats at a page break between rows: over row r, the first of
// the page, when top, under it, the last of the page, otherwise
// (css.Office.BreakBorders of the cell there). A cell that spans rows
// across the break repeats none.
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/Framework_for_KPIs_TP10203699.dotx:
//     a vertically merged cell with a 0.5-point top border that continues
//     onto page 2 prints no border there, the row's text where it would
//     be without one.
func (td *tableData) breakEdge(r, c int, top bool) cborder {
	cell := td.cellAt(r, c)
	if cell == nil || top && cell.cell.row != r || !top && cell.cell.row+cell.cell.rowSpan-1 != r {
		return cborder{}
	}
	var res resolver
	if top {
		res.add(cell.st.BreakBorders[0], originCell)
	} else {
		res.add(cell.st.BreakBorders[1], originCell)
	}
	return res.result()
}

// edgeHalf returns half the widest collapsed border below row above of td
// where a copy of the header group meets the piece of a row split across
// pages, whose cut top adds no border.
func (td *tableData) edgeHalf(above int) float64 {
	h := 0.0
	for c := range td.nCols {
		h = max(h, td.hEdge(above, noRow, c).w/2)
	}
	return h
}

// rowUnits groups the body rows of td into the units placement keeps
// whole: rows joined by break-before or break-after avoid between them, or
// by break-inside avoid on their row group, as long as the unit stays
// within room (CSS Fragmentation 3, 3.1 and 3.2). Rows a row-spanning cell
// joins break between them when paginating, the spanning cell breaking
// between its lines at the cut ([tableData.spanParts]); off the page cuts
// they stay one unit.
func (e *engine) rowUnits(td *tableData, rowH []float64, gap, room float64) []rowUnit {
	lo, hi := td.headN, len(td.rows)-td.footN
	reach := make([]int, len(td.rows))
	for r := range reach {
		reach[r] = r
	}
	for _, c := range td.cells {
		cd := c.cell
		reach[cd.row] = max(reach[cd.row], cd.row+cd.rowSpan-1)
	}
	height := func(a, b int) float64 {
		s := float64(b-a-1) * gap
		for r := a; r < b; r++ {
			s += rowH[r]
		}
		return s
	}
	var units []rowUnit
	for r := lo; r < hi; {
		end := r
		for x := r; x <= end && x < hi; x++ {
			end = max(end, reach[x])
		}
		end = min(end, hi-1)
		if e.paginating() {
			end = r
		}
		forced, _ := td.breakBefore(r)
		units = append(units, rowUnit{lo: r, hi: end + 1, h: height(r, end+1), forced: forced})
		r = end + 1
	}
	if !e.paginating() {
		return units
	}
	var out []rowUnit
	for _, u := range units {
		if n := len(out); n > 0 {
			prev := &out[n-1]
			_, avoid := td.breakBefore(u.lo)
			g := td.rows[u.lo].group
			inside := g == td.rows[prev.hi-1].group && avoidsInside(g)
			if !u.forced && (avoid || inside) && height(prev.lo, u.hi) <= room {
				prev.hi = u.hi
				prev.h = height(prev.lo, u.hi)
				continue
			}
		}
		out = append(out, u)
	}
	return out
}

// placeGroups sets the boxes of the row groups and the columns of td once
// the rows are placed: a row group spans its rows, a column or column
// group its columns from the first row to the last (CSS 2.1, 17.5.1).
func (e *engine) placeGroups(td *tableData) {
	t := td.table
	nr, nc := len(td.rows), td.nCols
	hs, _ := td.spacing()
	for _, g := range td.groups {
		g.pd, g.bd, g.m = [4]float64{}, [4]float64{}, [4]float64{}
		g.laidOut = true
		g.x, g.w = t.contentX()+td.colX[0], 0
		if nc > 0 {
			g.w = max(td.colX[nc]-td.colX[0]-hs, 0)
		}
		g.y, g.h = t.contentY(), 0
		first, last := -1, -1
		for r, row := range td.rows {
			if row.group == g {
				if first < 0 {
					first = r
				}
				last = r
			}
		}
		if first >= 0 {
			a, b := td.rows[first].box, td.rows[last].box
			g.y, g.h = a.y, max(b.y+b.h-a.y, 0)
		}
	}
	if nr == 0 || nc == 0 {
		return
	}
	top := td.rows[0].box.y
	bottom := td.rows[nr-1].box.y + td.rows[nr-1].box.h
	span := func(b *box, a, z int) {
		b.pd, b.bd, b.m = [4]float64{}, [4]float64{}, [4]float64{}
		b.laidOut = true
		b.x = t.contentX() + td.colX[a]
		b.w = max(td.colX[z+1]-td.colX[a]-hs, 0)
		b.y, b.h = top, max(bottom-top, 0)
	}
	for _, cb := range td.colBoxes {
		a, z := -1, -1
		for i, col := range td.cols {
			if col.col == cb || col.group == cb || col.col != nil && col.col.parent == cb {
				if a < 0 {
					a = i
				}
				z = i
			}
		}
		if a >= 0 {
			span(cb, a, z)
		}
		for _, k := range cb.kids {
			for i, col := range td.cols {
				if col.col == k {
					span(k, i, i)
					break
				}
			}
		}
	}
}

// exactRow reports a row of td exactly as tall as its height, its cells'
// content clipped (css.Office.ExactHeight).
func (td *tableData) exactRow(r int) bool {
	if r < 0 || r >= len(td.rows) {
		return false
	}
	st := td.rows[r].box.st
	return st.ExactHeight && st.Height.Kind == css.Points
}

// wordTurnedSpan reports a cell laid out by Word's rules that spans rows
// and turns its text a quarter turn ([css.SidewaysRL],
// [css.SidewaysLR]): its content takes no part in its rows' heights
// ([engine.layoutTurnedSpans]).
func wordTurnedSpan(c *box) bool {
	wm := c.st.WritingMode
	return c.cell.rowSpan > 1 && c.ortho && c.st.WordRules > 0 && (wm == css.SidewaysRL || wm == css.SidewaysLR)
}

// layoutTurnedSpans lays out again each cell of td that turns its text
// across rows it spans by Word's rules ([wordTurnedSpan]), once the rows
// are placed, at the length Word gives its lines: the height of the
// rows it spans that lie on the page its first row does, which is the
// whole of them on one page. Its text then wraps onto further lines
// across the cell, which neither grows its rows nor reaches past the
// page; the part of the cell past a page break holds none of it. Its
// content keeps to the top of that length under every vertical
// alignment but center and bottom, which place it in that length.
//
// # Corpus evidence
//
//   - probe, docx: turned-merged, printed by Word for the web, sets the
//     MS Mincho 10.5 point text of tbRl and btLr cells merged down 2, 5
//     and 12 rows of auto (13.27 points), at least 20 and exact 20
//     point rows in lines as long as the merged height holds (2 and 3
//     characters over 2 rows, 5 to 9 over 5, 14 to 23 over 12), its
//     longer texts on further lines across the cell, overflowing it,
//     every row at its own height; merged down 40 rows from 4 inches
//     down a page, its 120 characters on 4 lines of 39 (37 under a
//     repeated header row), the height of the 34 rows on that page, and
//     nothing on the next, with and without cantSplit. litho laid the
//     lines at the first row's height, a character a line, running off
//     the page, and grew auto rows to the text's length.
func (e *engine) layoutTurnedSpans(td *tableData, cbw float64) {
	paginate := e.paginating()
	e.noPaginate++
	defer func() { e.noPaginate-- }()
	for _, c := range td.cells {
		if e.err != nil {
			return
		}
		if !wordTurnedSpan(c) {
			continue
		}
		cd := c.cell
		top := td.rows[cd.row].box.y
		page := e.pageOf(top)
		end := top
		for r := cd.row; r < cd.row+cd.rowSpan && r < len(td.rows); r++ {
			rb := td.rows[r].box
			if td.rowCollapsed(r) {
				continue
			}
			if paginate && r > cd.row && e.pageOf(rb.y) != page {
				break
			}
			end = rb.y + td.rowH[r]
		}
		if paginate {
			// A row the page's end cuts gives the lines no more than
			// what is left of the page.
			end = min(end, e.pageTop(page+1))
		}
		last := min(cd.row+cd.rowSpan, len(td.rows)) - 1
		cut := end < td.rows[last].box.y+td.rowH[last]-eps
		e.layoutCell(td, c, cbw, max(end-top-vEdges(c), 0))
		cd.struts = nil
		if cut {
			off := 0.0
			switch vaKind(c.st) {
			case css.Middle:
				off = (end - top - cd.alignH) / 2
			case css.AlignBottom:
				off = end - top - cd.alignH
			case css.AlignTop, css.Baseline, css.Sub, css.Super, css.TextTop, css.TextBottom, css.AlignLength:
			}
			cd.split, cd.off = true, max(off, 0)
		}
	}
}

// exactCell reports a cell of td whose rows are all exact
// (css.Office.ExactHeight): it clips its content at its bottom.
func (td *tableData) exactCell(c *box) bool {
	cd := c.cell
	for r := cd.row; r < cd.row+cd.rowSpan; r++ {
		if !td.exactRow(r) {
			return false
		}
	}
	return cd.rowSpan > 0
}

// spreadFree spreads extra over the heights hs whose exact flag is false,
// in proportion to them; it changes nothing when none is free.
func spreadFree(hs []float64, exact []bool, extra float64) {
	var idx []int
	for i := range hs {
		if i < len(exact) && !exact[i] {
			idx = append(idx, i)
		}
	}
	if len(idx) == len(hs) {
		spread(hs, extra)
		return
	}
	if len(idx) == 0 {
		return
	}
	sub := make([]float64, len(idx))
	for k, i := range idx {
		sub[k] = hs[i]
	}
	spread(sub, extra)
	for k, i := range idx {
		hs[i] = sub[k]
	}
}
