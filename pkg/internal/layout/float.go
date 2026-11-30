package layout

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// floatRect is the margin box of a placed float.
type floatRect struct {
	side           css.Float
	x0, y0, x1, y1 float64
	// wrap, when not css.FrameWrapThrough, makes the rectangle the
	// exclusion of a wrapped page-anchored box (framewrap.go): it narrows
	// the lines beside it by its mode, and floats and clearance ignore it.
	wrap css.FrameWrap
	// shape, when not nil, is the contour a float of
	// css.Office.WrapPolygon wraps along within the rectangle.
	shape *wordShape
	// word marks the exclusion of a float of css.Office.WordAnchor;
	// border is its border box, left, top, right and bottom; writer
	// marks one of css.WordAnchor.Writer.
	word, writer bool
	border       [4]float64
	// overflows marks the exclusion of a float of
	// css.Office.FloatOverflows, which [bfc.bottom] leaves out.
	overflows bool
	// initial marks the margin box of an initial letter
	// (initialletter.go).
	initial bool
	// area, when not nil, is the float area of a float with
	// shape-outside, from the rectangle's top left: the lines beside the
	// float wrap around it, clipped to the rectangle (CSS Shapes 1, 2).
	area *floatShape
}

// wordBandTrim is how much of the bottom of a line's band an exclusion of
// css.Office.WordAnchor may overlap without wrapping the line: Word
// measures a line against a drawing over its height less about three
// quarters of a point.
//
// # Corpus evidence
//
//   - litho/docx images-positioning: a line of 14.5 pt whose bottom
//     overlaps a picture by 0.2 pt runs beside it unwrapped.
//   - litho/docx images-wrap: beside the contours of wrapTight and
//     wrapThrough, the pieces of lines over a contour's upper half end
//     where the contour lies 2.5 to 3.1 pt below the line, its distB and
//     distT being 3.6 pt; over its lower half, 3.5 to 3.9 pt above.
const wordBandTrim = 0.75

// writerTouch is how far below a line's bottom Writer still finds a
// frame beside the line: a twip, Writer's rectangles overlapping when
// their edges meet (SwRect::Overlaps).
const writerTouch = 1.0 / twips

// wordBand returns the band [y, y+h) a line of height h at y is measured
// over against the exclusion f. Writer measures a line against a frame
// over its whole height and the twip below it ([writerTouch]).
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a 13.8 pt line whose
//     bottom a paragraph-anchored frame of right wrap overlaps by 0.2,
//     0.5, 0.8 or 1.2 pt prints right of the frame, and the line below a
//     frame of none wrap starts 0.07 pt under its bottom.
func (f floatRect) wordBand(y, h float64) (float64, float64) {
	if f.writer {
		return y, h + writerTouch
	}
	if f.word && h > wordBandTrim {
		return y, h - wordBandTrim
	}
	return y, h
}

// extentOver returns the left and right edges of the exclusion f over the
// band [y, y+h): its rectangle's, or its contour's part over the band;
// false when its contour leaves the band free.
func (f floatRect) extentOver(y, h float64) (float64, float64, bool) {
	if f.shape == nil {
		return f.x0, f.x1, true
	}
	return f.shape.extent(y, h)
}

// areaOver returns the left and right edges of the float area of f over
// the band [y, y+h), within its margin box; false when the area leaves
// the band free, which leaves the line beside it alone (CSS Shapes 1, 2).
func (f floatRect) areaOver(y, h float64) (float64, float64, bool) {
	if f.area == nil {
		return f.x0, f.x1, true
	}
	lo, hi, ok := f.area.extent(y-f.y0, y+max(h, 0)-f.y0)
	if !ok {
		return 0, 0, false
	}
	w := f.x1 - f.x0
	return f.x0 + min(max(lo, 0), w), f.x0 + min(max(hi, 0), w), true
}

// bfc is the state of one block formatting context: the floats placed in
// it (CSS 2.1, 9.4.1 and 9.5).
type bfc struct {
	floats []floatRect
	// cols and mcol, in the column flow of a container whose columns
	// differ in width, narrow the band of a column narrower than the flow
	// at its end edge.
	cols *colCtx
	mcol *mcolData
}

// overlaps reports whether f overlaps the band [y, y+h), a zero-height
// band being the line at y.
func (f floatRect) overlaps(y, h float64) bool {
	if h <= 1e-3 {
		return f.y0 <= y+eps && f.y1 > y+eps
	}
	return f.y0 < y+h-eps && f.y1 > y+eps
}

// band returns the left and right edges of the space beside the floats in
// the band [y, y+h), within the containing block edges left and right.
func (c *bfc) band(y, h, left, right float64) (float64, float64) {
	return c.bandFor(y, h, left, right, math.Inf(-1), false)
}

// lineBand returns the left and right edges of the space beside the
// floats in the band [y, y+h) a line box takes, within left and right: a
// float with shape-outside narrows it by its float area alone (CSS Shapes
// 1, 2), which leaves boxes that are not lines alone.
func (c *bfc) lineBand(y, h, left, right float64) (float64, float64) {
	return c.bandFor(y, h, left, right, math.Inf(-1), true)
}

// bandFor returns the space beside the floats in the band [y, y+h),
// within left and right, that ends past from, of a line box when lines
// is set.
func (c *bfc) bandFor(y, h, left, right, from float64, lines bool) (float64, float64) {
	if c.cols != nil && c.mcol != nil && len(c.cols.frags) > 0 {
		f := c.cols.frags[min(c.cols.of(y+eps), len(c.cols.frags)-1)]
		right = max(right-c.mcol.shrink(f.col), left)
	}
	return c.floatBandFrom(y, h, left, right, from, lines)
}

// bandFrom returns the left and right edges of the space beside the
// floats in the band [y, y+h) a line box takes, within left and right,
// that ends past from: a piece of a band the floats of
// css.FrameWrapBoth cut.
func (c *bfc) bandFrom(y, h, left, right, from float64) (float64, float64) {
	return c.bandFor(y, h, left, right, from, true)
}

// wordCut reports whether a float of css.FrameWrapBoth of a Word drawing
// (css.Office.WordAnchor, not Writer's) or a Word header area cuts the
// band [y, y+h).
func (c *bfc) wordCut(y, h float64) bool {
	for _, f := range c.floats {
		if f.wrap == css.FrameWrapBoth && f.word && !f.writer && f.overlaps(f.wordBand(y, h)) {
			return true
		}
	}
	return false
}

// hasBoth reports whether a float of css.FrameWrapBoth is among c's.
func (c *bfc) hasBoth() bool {
	for _, f := range c.floats {
		if f.wrap == css.FrameWrapBoth {
			return true
		}
	}
	return false
}

// floatBand returns the left and right edges of the space beside the
// floats alone in the band [y, y+h), within left and right.
func (c *bfc) floatBand(y, h, left, right float64, lines bool) (float64, float64) {
	return c.floatBandFrom(y, h, left, right, math.Inf(-1), lines)
}

// floatBandFrom returns the left and right edges of the space beside the
// floats in the band [y, y+h), within left and right, that ends past
// from: the floats of css.FrameWrapBoth cut the band into pieces, the
// first ending past from taken. Without a piece left, both edges are at
// the right edge of the band. With lines set, a float with shape-outside
// narrows the band by its float area.
func (c *bfc) floatBandFrom(y, h, left, right, from float64, lines bool) (float64, float64) {
	l, r, both := c.floatEdges(y, h, left, right, lines)
	r = max(r, l)
	if both {
		if pl, pr, ok := c.split(y, h, l, r, from); ok {
			return pl, pr
		}
		return r, r
	}
	return l, r
}

// floatEdges returns the edges the floats in the band [y, y+h) leave of
// left and right, l past r where they leave no space at all, and whether
// a float of css.FrameWrapBoth is among them, which they leave out.
func (c *bfc) floatEdges(y, h, left, right float64, lines bool) (l, r float64, both bool) {
	l, r = left, right
	for _, f := range c.floats {
		if by, bh := f.wordBand(y, h); !f.overlaps(by, bh) {
			continue
		}
		if f.wrap == css.FrameWrapBoth {
			both = true
			continue
		}
		if f.wrap != css.FrameWrapThrough {
			x0, x1, ok := f.extentOver(f.wordBand(y, h))
			if !ok {
				continue
			}
			g := f
			g.x0, g.x1 = x0, x1
			l, r = g.wrapBand(l, r)
			continue
		}
		x0, x1 := f.x0, f.x1
		if lines && f.area != nil {
			var ok bool
			if x0, x1, ok = f.areaOver(y, h); !ok {
				continue
			}
		}
		if f.side == css.FloatLeft {
			l = max(l, x1)
		} else {
			r = min(r, x0)
		}
	}
	return l, r, both
}

// crossed reports whether the floats in the band [y, y+h) leave no space
// at all within left and right: a left float's edge past a right one's.
func (c *bfc) crossed(y, h, left, right float64) bool {
	l, r, _ := c.floatEdges(y, h, left, right, false)
	return l > r+eps
}

// narrowed reports whether a float narrows the band [y, y+h) within left
// and right.
func (c *bfc) narrowed(y, h, left, right float64) bool {
	l, r := c.floatBand(y, h, left, right, false)
	return l > left+eps || r < right-eps
}

// lineNarrowed reports whether a float narrows the band [y, y+h) a line
// box takes within left and right, by its float area when it has
// shape-outside.
func (c *bfc) lineNarrowed(y, h, left, right float64) bool {
	l, r := c.floatBand(y, h, left, right, true)
	return l > left+eps || r < right-eps
}

// officeOnly reports whether the floats over the band [y, y+h) are all
// exclusions of css.Office.WordAnchor or css.Office.FrameWrap boxes, one
// at least.
func (c *bfc) officeOnly(y, h float64) bool {
	n := 0
	for _, f := range c.floats {
		if by, bh := f.wordBand(y, h); !f.overlaps(by, bh) {
			continue
		}
		if !f.word && f.wrap == css.FrameWrapThrough {
			return false
		}
		n++
	}
	return n > 0
}

// officeOver reports an exclusion of css.Office.WordAnchor, or an area
// of [PageBox.Exclusions], that the band [y, y+h) a line takes overlaps.
func (c *bfc) officeOver(y, h float64) bool {
	for _, f := range c.floats {
		if f.word && f.overlaps(f.wordBand(y, h)) {
			return true
		}
	}
	return false
}

// officeStartsIn reports an exclusion of css.Office.WordAnchor, or an
// area of [PageBox.Exclusions], that starts below the top of the band
// [y, y+h) a line takes and overlaps it.
func (c *bfc) officeStartsIn(y, h float64) bool {
	for _, f := range c.floats {
		if f.word && f.y0 > y+eps && f.overlaps(f.wordBand(y, h)) {
			return true
		}
	}
	return false
}

// lineBelow returns where a line that does not fit in the band [y, y+h)
// tries next: [shapeStep] lower while a float with shape-outside overlaps
// the band, else the lowest bottom of the floats overlapping it, +Inf
// when none does.
func (c *bfc) lineBelow(y, h float64) float64 {
	next := c.below(y, h)
	for _, f := range c.floats {
		if f.area != nil && f.overlaps(y, h) && f.y1 > y+eps {
			next = min(next, y+shapeStep)
		}
	}
	return next
}

// hasArea reports whether a float of c has shape-outside.
func (c *bfc) hasArea() bool {
	for _, f := range c.floats {
		if f.area != nil {
			return true
		}
	}
	return false
}

// shapeTries returns how many more places a line may try beside the
// floats of c with shape-outside, one a [shapeStep] down each float's
// height, at most [maxShapeTries].
func (c *bfc) shapeTries() int {
	n := 0
	for _, f := range c.floats {
		if f.area != nil {
			n += int(min(math.Ceil((f.y1-f.y0)/shapeStep), maxShapeTries)) + 1 // fits int: at most maxShapeTries
		}
	}
	return min(n, maxShapeTries)
}

// below returns the lowest bottom of the floats overlapping the band
// [y, y+h) that lies below y, +Inf when none does: the next place content
// that does not fit beside them can try.
func (c *bfc) below(y, h float64) float64 {
	next := math.Inf(1)
	for _, f := range c.floats {
		by, bh := y, h
		if f.writer {
			by, bh = f.wordBand(y, h)
		}
		if f.overlaps(by, bh) && f.y1 > y+eps {
			next = min(next, f.y1)
		}
	}
	return next
}

// hasOfficeExclusion reports whether c holds the exclusion of a float
// of css.Office.WordAnchor or of a wrapped page-anchored box. A paragraph
// such an exclusion pushes down starts where its first line lands, not
// where CSS would put its block: ECMA-376 Part 1, 17.3.1 and 20.4 say
// nothing of where a wrapped paragraph's box begins, and Word places the
// paragraph, its heading bookmark's destination included, at the line.
//
// # Corpus evidence
//
//   - litho/docx images-wrap: in Word's reference, the outline entry of
//     the heading "wrapSquare largest", beside a wrapSquare drawing,
//     points at x 172, y 400 (PDF space), the top of the heading's first
//     line beside the drawing (text at x 174.6, top 397.4), not the
//     left margin at x 72.
func (c *bfc) hasOfficeExclusion() bool {
	for _, f := range c.floats {
		if f.word || f.wrap != css.FrameWrapThrough {
			return true
		}
	}
	return false
}

// place returns where a float of margin box w by h goes in a containing
// block whose content spans left to right, no higher than minY, following
// the rules of CSS 2.1, 9.5.1: no higher than an earlier float, as high as
// possible, then as far left (or right) as possible, moving down past the
// floats until it fits or none is left beside it.
func (c *bfc) place(side css.Float, w, h, minY, left, right float64) (float64, float64) {
	y := minY
	for _, f := range c.floats {
		if f.wrap == css.FrameWrapThrough && !f.initial {
			y = max(y, f.y0)
		}
	}
	return c.placeBeside(side, w, h, y, left, right)
}

// placeBeside returns where a box of margin box w by h goes beside the
// floats, no higher than y, as [bfc.place] places a float but for the rule
// that keeps a float no higher than an earlier one: an initial letter is
// no float (CSS Inline 3, 4.9.3).
func (c *bfc) placeBeside(side css.Float, w, h, y, left, right float64) (float64, float64) {
	for range len(c.floats) + 1 {
		l, r := c.band(y, max(h, eps), left, right)
		x := l
		if side != css.FloatLeft {
			x = r - w
		}
		if w <= r-l+eps || (!c.narrowed(y, max(h, eps), left, right) && !c.collides(y, max(h, eps), x, x+w)) {
			return x, y
		}
		next := c.below(y, max(h, eps))
		if math.IsInf(next, 1) {
			break
		}
		y = next
	}
	if side == css.FloatLeft {
		return left, y
	}
	return right - w, y
}

// collides reports whether a float placed in the band [y, y+h) overlaps
// the horizontal span [x0, x1): a float of the formatting context outside
// the containing block still bars a wider float from overlapping it (CSS
// 2.1, 9.5.1, rules 2, 3 and 7).
func (c *bfc) collides(y, h, x0, x1 float64) bool {
	for _, f := range c.floats {
		if f.overlaps(y, h) && f.x0 < x1-eps && f.x1 > x0+eps {
			return true
		}
	}
	return false
}

// clearTo returns the position below the floats a clear value clears
// (CSS 2.1, 9.5.2), -Inf when it clears none.
func (c *bfc) clearTo(cl css.Clear) float64 {
	y := math.Inf(-1)
	for _, f := range c.floats {
		if f.wrap != css.FrameWrapThrough {
			continue
		}
		if cl == css.ClearBoth || (cl == css.ClearLeft && f.side == css.FloatLeft) || (cl == css.ClearRight && f.side == css.FloatRight) {
			y = max(y, f.y1)
		}
	}
	return y
}

// clearWordTo returns the position below the exclusions of Word's
// anchored drawings ([floatRect.word]) that a text wrapping break of clear
// cl clears, -Inf when it clears none: the line after the break restarts
// below the floating objects on the side it names (ECMA-376 Part 1,
// 17.18.3 ST_BrClear). A drawing is on the left when its middle lies left
// of mid, the middle of the containing block, and on the right otherwise.
//
// # Corpus evidence
//
//   - litho/docx breaks-symbols: Word starts the line after a break of
//     clear left below the square-wrapped picture at the left margin, and
//     the line after a break of clear all below the one at the right.
func (c *bfc) clearWordTo(cl css.Clear, mid float64) float64 {
	y := math.Inf(-1)
	for _, f := range c.floats {
		if !f.word {
			continue
		}
		left := float64(f.x0+f.x1)/2 < mid
		if cl == css.ClearBoth || (cl == css.ClearLeft && left) || (cl == css.ClearRight && !left) {
			y = max(y, f.y1)
		}
	}
	return y
}

// clearFloatTo returns the position below the floats the clear value of
// a float clears, as [bfc.clearTo] does but for the initial letters: they
// are no floats, and the clear of a float ignores them (CSS Inline 3,
// 7.9.3).
func (c *bfc) clearFloatTo(cl css.Clear) float64 {
	y := math.Inf(-1)
	for _, f := range c.floats {
		if f.initial || f.wrap != css.FrameWrapThrough {
			continue
		}
		if cl == css.ClearBoth || (cl == css.ClearLeft && f.side == css.FloatLeft) || (cl == css.ClearRight && f.side == css.FloatRight) {
			y = max(y, f.y1)
		}
	}
	return y
}

// besideInitial returns the bottom of the initial letters of side that a
// float of that side starting at y would sit beside, -Inf for none: such
// a float clears the letter (CSS Inline 3, 7.9.3). Chromium clears the
// letters of the float's own side alone.
//
// # Corpus evidence
//
//   - wpt: css-inline/initial-letter/initial-letter-float-004 (a left
//     float on the second line of a 3-line left letter goes below it) and
//     -005 (a right float of clear: left stays on the second line beside
//     it) draw their references in Chromium 156's screenshots.
func (c *bfc) besideInitial(side css.Float, y float64) float64 {
	out := math.Inf(-1)
	for _, f := range c.floats {
		if f.initial && f.side == side && f.y0 <= y+eps && f.y1 > y+eps {
			out = max(out, f.y1)
		}
	}
	return out
}

// bottom returns the lowest float margin edge, -Inf without floats, the
// floats of css.Office.FloatOverflows left out.
func (c *bfc) bottom() float64 {
	y := math.Inf(-1)
	for _, f := range c.floats {
		if f.wrap == css.FrameWrapThrough && !f.overflows {
			y = max(y, f.y1)
		}
	}
	return y
}
