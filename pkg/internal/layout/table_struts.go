package layout

import (
	"sort"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// strutRun is a run of gaps opened one after the other in a box, as
// [box.insertStrut] opens one without a piece break: at[k] is where the
// k-th opens, in the flow positions the gaps before it leave, d[k] what it
// opens. The run answers, for a position the box held before the run, how
// many of its gaps move it and by how much, so that a box takes the whole
// run in one pass over its content instead of one pass a gap.
type strutRun struct {
	at, d []float64
	// sum[k] is what the first k gaps open together; reach[k] the highest
	// position, before the run, that the (k+1)-th gap starts at or below
	// among the first k+1: a position moves with the first k gaps when it
	// lies at or below reach[k-1].
	sum, reach []float64
}

// newStrutRun returns the run of the gaps at and d, in order.
func newStrutRun(at, d []float64) *strutRun {
	n := len(at)
	r := &strutRun{at: at, d: d, sum: make([]float64, n+1), reach: make([]float64, n)}
	for k := range n {
		r.sum[k+1] = r.sum[k] + d[k]
		// The gap opens at at[k] in the positions the gaps before it
		// leave: at at[k] - sum[k] before the run.
		o := at[k] - r.sum[k]
		if k > 0 {
			o = max(o, r.reach[k-1])
		}
		r.reach[k] = o
	}
	return r
}

// moves returns how many of the run's gaps move a position y the box held
// before the run: a gap moves what lies at or below where it opens, and a
// position the k-th gap leaves above lies above every later one, which
// opens lower.
func (r *strutRun) moves(y float64) int {
	return sort.Search(len(r.reach), func(k int) bool { return y < r.reach[k]-eps })
}

// shiftOf returns what the run moves a position y the box held before it
// by.
func (r *strutRun) shiftOf(y float64) float64 {
	return r.sum[r.moves(y)]
}

// insertStruts opens in b the gaps struts holds, as [cellData.struts]
// keeps them: each at relative to base, in the flow positions the gaps
// before it leave. It does what [box.insertStrut] without a piece break
// does for each gap in turn, in one pass over b's content: every line box
// and box below a gap moves down by what the gaps above it open, and every
// box that spans gaps grows by them and takes them in turn.
func (b *box) insertStruts(base float64, struts []cellStrut) {
	if len(struts) == 0 {
		return
	}
	at := make([]float64, len(struts))
	d := make([]float64, len(struts))
	for k, s := range struts {
		at[k], d[k] = base+s.at, s.d
	}
	b.takeStruts(newStrutRun(at, d), 0)
}

// takeStruts opens the run r in b, every gap of which b spans, in order.
func (b *box) takeStruts(r *strutRun, depth int) {
	if depth > maxTreeDepth {
		return
	}
	for _, d := range r.d {
		b.h += d
	}
	for _, l := range b.lines {
		g := r.shiftOf(l.y)
		if g == 0 {
			continue
		}
		l.y += g
		for _, it := range l.items {
			if it.atomic != nil {
				it.atomic.shift(0, g)
			}
		}
	}
	if b.outside != nil {
		b.outside.baseline += r.shiftOf(b.outside.baseline)
	}
	for _, k := range b.kids {
		switch {
		case k.abs:
			k.shift(0, r.shiftOf(k.sy))
		case k.inline && k.kind == kindInline:
			k.strutsInline(r)
		case k.inline:
			if k.kind == kindText || k.kind == kindBreak {
				k.anchorY += r.shiftOf(k.anchorY)
			}
		case k.kind == kindBlock || k.kind == kindReplaced:
			j := r.moves(k.y)
			k.shift(0, r.sum[j])
			if k.float != css.FloatNone || k.kind != kindBlock || k.tpart != partNone && !nestedGrid(k) {
				continue
			}
			// The gaps from the first that leaves the box's top above it
			// open inside it while its bottom lies below them.
			m := j
			bottom := k.y + k.borderH()
			for m < len(r.at) && bottom > r.at[m]+eps {
				bottom += r.d[m]
				m++
			}
			if m > j {
				k.takeStruts(newStrutRun(r.at[j:m], r.d[j:m]), depth+1)
			}
		case k.kind == kindText || k.kind == kindBreak:
			k.anchorY += r.shiftOf(k.anchorY)
		}
	}
}

// strutsInline opens the run r in the inline box b as [box.strutInline]
// opens each gap.
func (b *box) strutsInline(r *strutRun) {
	b.anchorY += r.shiftOf(b.anchorY)
	for _, k := range b.kids {
		switch {
		case k.kind == kindInline:
			k.strutsInline(r)
		case k.abs:
			k.shift(0, r.shiftOf(max(k.y, k.sy)))
		case k.float != css.FloatNone:
			k.shift(0, r.shiftOf(k.y))
		case k.kind == kindText || k.kind == kindBreak:
			k.anchorY += r.shiftOf(k.anchorY)
		}
	}
}
