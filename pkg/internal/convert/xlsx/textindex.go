package xlsx

import (
	"math"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxIndexedParagraphs caps the paragraphs of a shape's text that a
// [textIndex] holds. Anti-DoS guard, not spec-mandated: a text box holds
// a few paragraphs, and the index costs a few bytes each for as long as
// the conversion runs, past what [maxShapeRunes] bounds, since an empty
// paragraph holds no character. Text of more paragraphs keeps to its box
// ([shapeText.clips]), laid out whole on each page that shows it.
const maxIndexedParagraphs = 1 << 16

// textIndex is where the paragraphs of a shape's text sit, laid out at
// one width: a number a paragraph, so that a page lays out only the
// paragraphs it shows ([shapeText.layout]) and a drawing whose text runs
// over many pages is not laid out whole on each. It holds at most
// [maxIndexedParagraphs] paragraphs.
//
// # Corpus evidence
//
//   - probe, xlsx: 4,000 one-row text boxes of 40 paragraphs each, their
//     text over 16 pages, print in 15 s where laying out each page's
//     text whole took 65 s; 200 boxes of 2,000 paragraphs over 22 pages
//     in 3.5 s where it took 74 s.
type textIndex struct {
	// width is the width the lines wrap at, avail the width they align
	// in.
	width, avail float64
	// at holds, for each paragraph and one past the last, how far below
	// the top of the text its lines start: the paragraph p takes at[p] to
	// at[p+1].
	at []float64
	// height is the height of the lines, which anchors the text.
	height float64
	// x0 and x1 are how far the lines reach across from the left inset,
	// y1 how far down from the top their last descent reaches.
	x0, x1, y1 float64
	// lines reports whether the text sets a line.
	lines bool
}

// textIndexCost is what a [textIndex] costs the budget beside its
// offsets, 8 bytes each.
const textIndexCost = 128

// indexed keeps the index of a shape's text, which the layout of any
// page may build or read.
type indexed struct {
	mu  sync.Mutex
	idx *textIndex
}

// get returns the index of the text laid out width wide, aligned in
// avail, nil when none is kept.
func (x *indexed) get(width, avail float64) *textIndex {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.idx != nil && x.idx.width == width && x.idx.avail == avail {
		return x.idx
	}
	return nil
}

// put keeps idx.
func (x *indexed) put(idx *textIndex) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.idx = idx
}

// band is the stretch of a text's lines a page needs, in the text's own
// coordinates, unturned: the paragraphs that reach from y0 to y1 are laid
// out, the others left out. all lays out every paragraph.
type band struct {
	y0, y1 float64
	all    bool
}

// everything is the band of a layout that sets every line, nothing that
// of one that sets none but the index's.
var (
	everything = band{all: true}
	nothing    = band{y0: math.Inf(1), y1: math.Inf(-1)}
)

// bandOf returns the band of a text whose lines map onto the page through
// m, for a page region that shows area, in the page's coordinates:
// everything when m does not invert or area is not finite.
func bandOf(area typeset.Rect, m typeset.Matrix) band {
	if !finiteRect(area) {
		return everything
	}
	inv, ok := invertMatrix(m)
	if !ok {
		return everything
	}
	b := newInk()
	b.box(inv, area.X, area.Y, area.X+area.Width, area.Y+area.Height)
	r, ok := b.rect()
	if !ok {
		return everything
	}
	return band{y0: r.Y, y1: r.Y + r.Height}
}

// finiteRect reports a rectangle of finite numbers.
func finiteRect(r typeset.Rect) bool {
	for _, v := range [4]float64{r.X, r.Y, r.Width, r.Height} {
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return false
		}
	}
	return true
}

// invertMatrix returns the inverse of m, false when it has none.
func invertMatrix(m typeset.Matrix) (typeset.Matrix, bool) {
	det := float64(m.A*m.D) - float64(m.B*m.C)
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return typeset.Matrix{}, false
	}
	a, b, c, d := m.D/det, -m.B/det, -m.C/det, m.A/det
	return typeset.Matrix{A: a, B: b, C: c, D: d, E: -(float64(m.E*a) + float64(m.F*c)), F: -(float64(m.E*b) + float64(m.F*d))}, true
}

// pad returns how far past its lines' box what a paragraph of the text
// draws reaches, up or down: the em above and the fifth below its
// baselines that a page tests a run by, the lines its glyphs are stroked
// with and its runs' effects; false for effects whose reach a shear or
// a preset leaves unbounded.
func (st *shapeText) pad() (float64, bool) {
	pad := 0.0
	for _, p := range st.paras {
		size := p.size
		for _, r := range p.runs {
			size = max(size, r.Style.Size)
		}
		reach := size
		for _, paint := range p.paint {
			if paint.stroked() {
				reach = max(reach, size+paint.line.Width)
			}
			fx := paint.fx
			if fx == nil {
				continue
			}
			if fx.Preset != nil {
				return 0, false
			}
			for _, sh := range [2]*css.OfficeShadow{fx.Shadow, fx.InnerShadow} {
				if sh == nil {
					continue
				}
				if sh.KX != 0 || sh.KY != 0 {
					return 0, false
				}
				reach = max(reach, math.Abs(sh.Dist)+effectRadius(sh.Blur)+float64(size*(1+math.Abs(sh.SY))))
			}
			if g := fx.Glow; g != nil {
				reach = max(reach, size+effectRadius(g.Radius))
			}
			if rf := fx.Reflection; rf != nil {
				if rf.KX != 0 || rf.KY != 0 {
					return 0, false
				}
				reach = max(reach, math.Abs(rf.Dist)+effectRadius(rf.Blur)+float64(size*(1+math.Abs(rf.SY))))
			}
			if bl := fx.Blur; bl != nil {
				reach = max(reach, size+effectRadius(bl.Radius))
			}
		}
		pad = max(pad, reach)
	}
	return pad, numeric.Finite(pad)
}
