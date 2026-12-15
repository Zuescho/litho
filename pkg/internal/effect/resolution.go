package effect

import (
	"context"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// pixelsPerSigma is the pixels a blur's standard deviation spans at the
// resolution [Plan] chooses: 5, where the error stops falling. See the
// package documentation for the measurement.
const pixelsPerSigma = 5

// MinScale is the fewest pixels a point an effect is drawn at: 1, 72
// pixels an inch. A page shown at its size on a screen of 96 pixels an
// inch then spreads a pixel of the effect over at most 1.33 pixels of
// the screen, so the result does not depend on how the viewer
// interpolates an enlarged picture.
const MinScale = 1.0

// MaxScale is the most pixels a point an effect is drawn at: 300 pixels
// an inch, the resolution of print and the one Chromium draws its
// filters at. Content that is not blurred, a reflection or a filtered
// picture, takes it; a blur of deviation under 1.2 points reaches it
// first and is drawn at fewer than 5 pixels a deviation.
const MaxScale = 300.0 / 72

// MaxPagePixels caps the pixels of every surface of one page together.
// Anti-DoS guard, not spec-mandated: 67,108,864 pixels hold eight pages
// of effects at 300 pixels an inch, more than a page holds; past it an
// effect falls back to its vector approximation, with a warning.
const MaxPagePixels = 1 << 26

// MaxDocumentPixels caps the pixels of every surface of one conversion's
// effects together. Anti-DoS guard, not spec-mandated: a page's bound,
// [MaxPagePixels], holds one page, and a deck of hundreds of slides of
// blurs would take it on each, about two seconds of work a slide. 536,870,912
// pixels are eight pages at the page's bound, about seventeen seconds, and
// 29 times the effects of the document that paints the most among the
// decks and Word documents measured; past it an effect falls back to its
// vector approximation, with a warning.
//
// # Corpus evidence
//
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx,
//     libreoffice/odp, litho/docx: 66 of 1,112 documents paint effects,
//     1.1 million pixels at the median, 7.6 million at the 90th
//     percentile; deck-photo-album paints the most, 18.4 million, and
//     hostile-effect-blurs reaches a page's bound in 2.1 seconds.
const MaxDocumentPixels = 1 << 29

// Caps names the bounds a refused [Page.Take] meets, for a warning.
func Caps() string {
	return fmt.Sprintf("%d pixels a page or %d a document", MaxPagePixels, MaxDocumentPixels)
}

// RecolorsCut is the warning of a conversion that drew recoloured
// pictures in their own colours once their copies reached
// [MaxDocumentPixels].
func RecolorsCut() string {
	return fmt.Sprintf("pictures recoloured past %d pixels a document are drawn in their own colours", MaxDocumentPixels)
}

// Resolution is the pixel grid [Plan] chooses for one effect: Scale
// pixels a point, W by H pixels. Reduced reports that the surface cap
// lowered the scale under the rule's.
type Resolution struct {
	Scale   float64
	W, H    int
	Reduced bool
}

// Plan returns the grid of an effect over w by h points whose blur has
// standard deviation sigma points, the smaller of two when it has two;
// 0 for content not blurred. The scale is 5 pixels a deviation, within
// [MinScale, MaxScale]; each side is rounded up to a whole pixel
// ([PixelSide]). When the grid would pass [MaxPixels], or a side 65,536
// pixels, the scale is lowered until it holds, and Reduced is set: the
// caller warns that the effect is approximated.
// It returns false for a side that is not positive and finite.
//
// The arithmetic rounds every product on its own, so the grid is the
// same on every machine.
func Plan(sigma, w, h float64) (Resolution, bool) {
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) || w > maxPixelCoordinate || h > maxPixelCoordinate {
		return Resolution{}, false
	}
	k := MaxScale
	if numeric.PositiveFinite(sigma) {
		k = min(max(pixelsPerSigma/sigma, MinScale), MaxScale)
	}
	r := Resolution{Scale: k}
	r.W, r.H = PixelSide(float64(w*k)), PixelSide(float64(h*k))
	if !fits(r.W, r.H) {
		f := min(math.Sqrt(MaxPixels/float64(float64(r.W)*float64(r.H))), maxSide/float64(r.W), maxSide/float64(r.H))
		r.Scale = float64(k * f)
		r.Reduced = true
		r.W, r.H = PixelSide(float64(w*r.Scale)), PixelSide(float64(h*r.Scale))
		for !fits(r.W, r.H) {
			r.Scale = float64(r.Scale * 0.99)
			r.W, r.H = PixelSide(float64(w*r.Scale)), PixelSide(float64(h*r.Scale))
		}
	}
	return r, true
}

// fits reports whether a grid of w by h pixels holds within [MaxPixels]
// and within the longest side [Fill] covers.
func fits(w, h int) bool {
	return w <= maxSide && h <= maxSide && int64(w)*int64(h) <= MaxPixels
}

// pixelSlack is how far past a whole number of pixels a side may reach and
// still round down to it. The sides of a box a converter computes differ
// in their last bits from one machine to another, where Go fuses a product
// with the sum after it and where it does not; a side within a few of
// those bits of a whole number of pixels would then round up on one and
// not on the other. The bitmap falls short of such a box by under 1/4096
// of a pixel.
const pixelSlack = 1.0 / 4096

// PixelSide returns a side of v pixels rounded up to a whole pixel, at
// least 1; a side within 1/4096 of a pixel past a whole number rounds
// down to it, so that a box whose sides differ in their last bits between
// machines takes the same pixels on each. Plan rounds its sides so.
func PixelSide(v float64) int {
	return numeric.ClampInt(math.Ceil(v-pixelSlack), 1, math.MaxInt)
}

// Page counts the pixels of the surfaces one page's effects take, against
// [MaxPagePixels], and, once bound to a conversion ([Page.Bind]), against
// the conversion's [MaxDocumentPixels] too. Its zero value is an empty
// page bound to none. A Page is not safe for concurrent use.
type Page struct {
	used int64
	doc  *limits.Budget
}

// Bind counts the pixels p takes against the effects of the conversion
// whose budget ctx carries ([limits.Budget.TakeEffectPixels]) as well. A
// page already bound stays bound; a context of no budget binds nothing.
func (p *Page) Bind(ctx context.Context) {
	if p.doc == nil {
		p.doc = limits.BudgetFrom(ctx)
	}
}

// Take accounts the pixels of r and reports true, or reports false
// without accounting them when they would pass [MaxPagePixels] or the
// conversion's [MaxDocumentPixels]: the caller then draws the effect's
// vector approximation and warns, naming [Caps].
func (p *Page) Take(r Resolution) bool {
	n := int64(r.W) * int64(r.H)
	if n <= 0 || p.used+n > MaxPagePixels {
		return false
	}
	if p.doc != nil && !p.doc.TakeEffectPixels(n, MaxDocumentPixels) {
		return false
	}
	p.used += n
	return true
}
