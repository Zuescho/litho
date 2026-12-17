package layout

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// errFilterUnsupported reports a filter list the layout cannot apply, and
// errNoFilter one that names no filter element, which applies no filter
// (Filter Effects 1, 6).
var (
	errFilterUnsupported = errors.New("filter not applied")
	errNoFilter          = errors.New("filter names no filter element")
)

// FilterRef is the SVG filter element a filter list names, resolved for
// the element it filters (Filter Effects 1, 7).
type FilterRef struct {
	// Region is where the filter draws, in the layout's coordinates; one
	// without area draws nothing.
	Region typeset.Rect
	// Sigma is the smallest standard deviation of the filter's blurs, in
	// points, 0 for none: it sets the resolution of the element's image.
	Sigma float64
	// Skipped, when not nil, says why the filter is not applied: the
	// element is drawn unfiltered, with a warning.
	Skipped error
	// Apply filters s, the element's rendering on a grid in the layout's
	// coordinates, and returns the result: a new surface of s's size and
	// grid, which the caller releases.
	Apply func(ctx context.Context, s *effect.Surface) (*effect.Surface, error)
}

// filterRefs resolves the url() entries of fs for an element whose border
// box is box, nil at the other entries. A url that names no filter
// element ignores the whole list, as Filter Effects 1, 6 says and
// Chromium prints: the error wraps errNoFilter.
//
// # Corpus evidence
//
//   - probe, html: Chromium prints a box of filter: url(#missing) as its
//     vector fill, no image.
func (e *engine) filterRefs(fs []css.Filter, box typeset.Rect) ([]*FilterRef, error) {
	refs := make([]*FilterRef, len(fs))
	for i, f := range fs {
		if f.Kind != css.FilterURL {
			continue
		}
		var ref *FilterRef
		found := false
		if e.opts.FilterSource != nil {
			ref, found = e.opts.FilterSource(e.ctx, f.URL, box)
		}
		if !found || ref == nil {
			return nil, errNoFilter
		}
		if ref.Skipped != nil {
			return nil, fmt.Errorf("%w: %w", errFilterUnsupported, ref.Skipped)
		}
		refs[i] = ref
	}
	return refs, nil
}

// chromiumSigma returns the standard deviation in points of the three box
// blurs Chromium draws a Gaussian of deviation sigma points with: the
// width Filter Effects 1, 9.14 derives from sigma at 300 pixels an inch,
// whose deviation is a little smaller; 0 when the boxes are narrower than
// 2 pixels and blur nothing.
func chromiumSigma(sigma float64) float64 {
	d := skiaBoxWidth(float64(sigma * chromiumScale))
	if d < 2 {
		return 0
	}
	return math.Sqrt(boxVariance(d)) / chromiumScale
}

// filterReach returns how far the filter list fs spreads content past its
// own bounds, in points, and the smallest deviation of its blur()
// functions, 0 for none: a blur spreads by three deviations, a drop
// shadow by its offset and three deviations (see dropShadow).
func filterReach(fs []css.Filter) (reach, sigma float64) {
	for _, f := range fs {
		switch f.Kind { //nolint:exhaustive // the colour functions spread nothing
		case css.FilterBlur:
			s := chromiumSigma(clamp(f.Amount))
			if s > 0 {
				reach += float64(3*s) + 1
				if sigma == 0 || s < sigma {
					sigma = s
				}
			}
		case css.FilterDropShadow:
			sh := f.Shadow
			reach += max(math.Abs(clamp(sh.X)), math.Abs(clamp(sh.Y))) + float64(3*chromiumSigma(clamp(sh.Blur))) + 1
		}
	}
	return reach, sigma
}

// filtered returns the content frags of the display list group it, whose
// box has a filter list, as Chromium prints a filtered element: one image
// of the content at the effect engine's resolution with every function
// of the list applied in order (Filter Effects 1, 6 and 13.1), an
// artifact; then the content's tagged fragments again, painting nothing,
// so the element's text extracts and its structure keeps its content
// (see hiddenTagged). band, when
// not nil, is the part of the flow page shows: the image covers no more
// of it than the filter reaches past. A list holding a url() that
// names no filter element leaves the content unfiltered (see filterRefs);
// one naming a filter of a primitive the engine has not, or one the
// page's effect pixels cannot hold, too, with a warning.
//
// # Corpus evidence
//
//   - probe, html: Chromium prints an element with any filter list, an
//     identity one such as invert(0) or blur(0) included, as one RGB
//     image with a soft mask at 300 pixels an inch, its content gone: no
//     text extracts and no link annotation is left.
func (e *engine) filtered(it *ditem, frags []typeset.Fragment, band *typeset.Rect, page int) []typeset.Fragment {
	if e.filterPixels == nil {
		e.filterPixels = map[int]*effect.Page{}
	}
	pixels := e.filterPixels[page]
	if pixels == nil {
		pixels = &effect.Page{}
		pixels.Bind(e.ctx)
		e.filterPixels[page] = pixels
	}
	fx := it.effects()
	img, err := e.filterImage(fx.filter, frags, fx.box, e.filterWindow(band, page), max(fx.zoom, 1.0/64), pixels)
	switch {
	case err == nil:
	case errors.Is(err, errNoFilter):
		return frags
	case limits.Stops(err):
		e.fail(fmt.Errorf("drawing a filter: %w", err))
		return frags
	case errors.Is(err, errFilterUnsupported):
		e.warnOnce(warn.CSSUnsupported, warn.Approximated, fmt.Sprintf("an element is drawn unfiltered: %v", err), -1)
		return frags
	default:
		e.warnOnce(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("an element is drawn unfiltered: %v", err), -1)
		return frags
	}
	var out []typeset.Fragment
	if img != nil {
		out = append(out, img)
	}
	out = append(out, hiddenTagged(frags, 0)...)
	return out
}

// filterWindow returns the part of a filtered element's content that page
// p can show, in the coordinates of that content, nil when it is not
// known. band, when not nil, is the slice of the flow the page shows, for
// content in flow coordinates. Otherwise the levels of the walk say how
// the groups around the element move its content onto the page: the page
// box, margins and bleed included, mapped back through them bounds what
// the page can show of it. A transform that enlarges content far past
// the page, as a child near the eye plane of a perspective does, then
// leaves the element's image no larger than the page needs, so its grid
// keeps whole pixels a CSS pixel and its edges land where the unfiltered
// element's would (see [cssPixelGrid]).
func (e *engine) filterWindow(band *typeset.Rect, p int) *typeset.Rect {
	if band != nil || p < 0 || e.cols != nil || e.pageTurn(p) != css.HorizontalTB {
		return band
	}
	levels := e.backdropLevels
	if len(levels) == 0 || !levels[0].flow {
		return nil
	}
	onPage := typeset.Identity
	for i := range levels {
		onPage = mul(onPage, levels[i].transform())
	}
	fromPage, ok := invertMatrix(onPage)
	if !ok {
		return nil
	}
	pb := e.assembledBox(p, e.fitH)
	// The page's slice of the flow may move down by its note area and its
	// alignment; the window grows by both rather than follow them.
	slack := math.Abs(e.noteShift(p)) + math.Abs(e.pageAlignShift(p)) + pb.Bleed
	page := typeset.Rect{
		X: -pb.Margin[css.Left] - pb.Bleed, Y: e.pageTop(p) - pb.Margin[css.Top] - slack,
		Width: pb.Width + 2*pb.Bleed, Height: pb.Height + 2*slack,
	}
	w := boundsOf(fromPage, page)
	if !numeric.Finite(w.X) || !numeric.Finite(w.Y) || !numeric.Finite(w.Width) || !numeric.Finite(w.Height) {
		return nil
	}
	return &w
}

// filterImage draws frags filtered by fs as an image, nil when the
// filter leaves nothing to see. box is the element's border box. window,
// when not nil, is what the page can show of the content: the image
// covers no more of it than the filter reaches past. zoom is how much the
// page enlarges the content: the resolution is chosen for the content as
// the page shows it. pixels counts the page's filter pixels.
func (e *engine) filterImage(fs []css.Filter, frags []typeset.Fragment, box typeset.Rect, window *typeset.Rect, zoom float64, pixels *effect.Page) (*typeset.Image, error) {
	refs, err := e.filterRefs(fs, box)
	if err != nil {
		return nil, err
	}
	b, ok := typeset.NewMeasurer(e.ctx).Bounds(frags)
	if !ok {
		b = typeset.Rect{X: box.X, Y: box.Y}
	}
	reach, sigma := filterReach(fs)
	// A point more holds the ink a glyph puts past its advance.
	reach++
	x0, y0, x1, y1 := b.X-reach, b.Y-reach, b.X+b.Width+reach, b.Y+b.Height+reach
	for _, ref := range refs {
		if ref == nil {
			continue
		}
		r := ref.Region
		x0, y0, x1, y1 = min(x0, r.X-reach), min(y0, r.Y-reach), max(x1, r.X+r.Width+reach), max(y1, r.Y+r.Height+reach)
		if s := ref.Sigma; s > 0 && (sigma == 0 || s < sigma) {
			sigma = s
		}
	}
	if window != nil {
		y0, y1 = max(y0, window.Y-reach), min(y1, window.Y+window.Height+reach)
		if window.Width > 0 {
			x0, x1 = max(x0, window.X-reach), min(x1, window.X+window.Width+reach)
		}
	}
	// The region starts and ends on whole CSS pixels, so a last bit of
	// the bounds does not move it (see cssPixelGrid).
	x0, y0 = float64(math.Floor(x0/css.Pt)*css.Pt), float64(math.Floor(y0/css.Pt)*css.Pt)
	x1, y1 = float64(math.Ceil(x1/css.Pt)*css.Pt), float64(math.Ceil(y1/css.Pt)*css.Pt)
	if !(x1 > x0) || !(y1 > y0) {
		return nil, nil
	}
	res, ok := effect.Plan(float64(sigma*zoom), float64((x1-x0)*zoom), float64((y1-y0)*zoom))
	if !ok {
		return nil, nil
	}
	res.Scale = float64(res.Scale * zoom)
	if res.Reduced {
		e.warnOnce(warn.LimitReached, warn.Approximated, fmt.Sprintf("a filtered element past %d pixels is drawn at a lower resolution", effect.MaxPixels), -1)
	}
	res = cssPixelGrid(res, x1-x0, y1-y0)
	if !pixels.Take(res) {
		return nil, fmt.Errorf("%w: past %s of filters", errFilterUnsupported, effect.Caps())
	}
	grid := effect.Grid{X: x0, Y: y0, Scale: res.Scale}
	ss, err := effect.Paint(e.ctx, []effect.Content{{Fragments: frags, Transform: typeset.Identity, Grid: grid, W: res.W, H: res.H}})
	if err != nil {
		return nil, err
	}
	s := ss[0]
	defer func() { s.Release() }()
	for i, f := range fs {
		var next *effect.Surface
		var err error
		if f.Kind == css.FilterURL {
			next, err = refs[i].Apply(e.ctx, s)
		} else {
			next, err = applyFilter(e.ctx, s, f, effect.EdgeNone)
		}
		if err != nil {
			return nil, err
		}
		if next != s {
			s.Release()
			s = next
		}
	}
	return effect.Encode(e.ctx, s)
}

// cssPixelGrid returns res at a whole number of pixels a CSS pixel, over
// w by h points: the largest at or under its scale, and at least one. An
// edge of the content on a whole CSS pixel then falls between two of the
// image's pixels, so the image paints nothing past it, as the element's
// own vector edge would not, and two contents that differ only past such
// an edge draw the same pixels. A grid that would pass the surface cap
// stays as res. A grid the surface cap lowered snaps too, down to one
// pixel a CSS pixel: a lower whole number keeps the edges sharp where a
// fraction blurs them all.
func cssPixelGrid(res effect.Resolution, w, h float64) effect.Resolution {
	n := max(math.Floor(float64(res.Scale*css.Pt)), 1)
	k := n / css.Pt
	out := effect.Resolution{Scale: k, W: numeric.ClampInt(math.Ceil(float64(w*k)-1e-9), 1, math.MaxInt), H: numeric.ClampInt(math.Ceil(float64(h*k)-1e-9), 1, math.MaxInt)}
	if out.W > maxFilterSide || out.H > maxFilterSide || int64(out.W)*int64(out.H) > effect.MaxPixels {
		return res
	}
	return out
}

// maxFilterSide is the longest side of a filtered element's image, in
// pixels: the longest side package effect covers. Anti-DoS guard, not
// spec-mandated: 65,536 pixels outrun any page.
const maxFilterSide = 1 << 16

// applyFilter applies the filter function f to the RGBA surface s, in
// place or into a new surface it returns (Filter Effects 1, 13.1); a
// blur reads past s's edge by edge.
func applyFilter(ctx context.Context, s *effect.Surface, f css.Filter, edge effect.Edge) (*effect.Surface, error) {
	a := max(clamp(f.Amount), 0)
	k := s.Grid.Scale
	lut := func(t effect.TransferFunc, alpha bool) error {
		tab := t.Table()
		if alpha {
			return effect.Transfer(ctx, s, &effect.IdentityLUT, &effect.IdentityLUT, &effect.IdentityLUT, &tab)
		}
		return effect.Transfer(ctx, s, &tab, &tab, &tab, &effect.IdentityLUT)
	}
	switch f.Kind {
	case css.FilterBlur:
		return s, boxBlur(ctx, s, chromiumSigma(a), edge)
	case css.FilterBrightness:
		return s, lut(effect.BrightnessTransfer(a), false)
	case css.FilterContrast:
		return s, lut(effect.ContrastTransfer(a), false)
	case css.FilterInvert:
		return s, lut(effect.InvertTransfer(a), false)
	case css.FilterOpacity:
		return s, lut(effect.OpacityTransfer(a), true)
	case css.FilterGrayscale:
		return s, effect.ColorMatrix(ctx, s, effect.GrayscaleMatrix(a))
	case css.FilterSepia:
		return s, effect.ColorMatrix(ctx, s, effect.SepiaMatrix(a))
	case css.FilterSaturate:
		return s, effect.ColorMatrix(ctx, s, effect.SaturateMatrix(a))
	case css.FilterHueRotate:
		return s, effect.ColorMatrix(ctx, s, effect.HueRotateMatrix(clamp(f.Amount)))
	case css.FilterDropShadow:
		return dropShadow(ctx, s, f.Shadow, k)
	case css.FilterURL:
	}
	return s, nil
}

// dropShadow returns s over its drop shadow sh (Filter Effects 1, 13.1):
// s's alpha moved by the shadow's offsets, blurred, in its colour. The
// blur's deviation is the third length itself, as feDropShadow's
// stdDeviation takes it, not half of it as a box shadow's: Chromium draws
// it so.
//
// # Corpus evidence
//
//   - probe, html: the edge of Chromium's drop-shadow(10px 10px 4px)
//     fits a Gaussian of deviation 4px (root mean square 2.6 levels) and
//     not one of 2px (20.9).
func dropShadow(ctx context.Context, s *effect.Surface, sh css.Shadow, k float64) (*effect.Surface, error) {
	col, ok := colorOf(sh.Color)
	if !ok {
		return s, nil
	}
	cov, err := effect.AlphaOf(ctx, s)
	if err != nil {
		return nil, err
	}
	defer cov.Release()
	if err := effect.Offset(ctx, cov, float64(clamp(sh.X)*k), float64(clamp(sh.Y)*k)); err != nil {
		return nil, err
	}
	if err := boxBlur(ctx, cov, chromiumSigma(max(clamp(sh.Blur), 0)), effect.EdgeNone); err != nil {
		return nil, err
	}
	out, err := effect.Tint(ctx, cov, effect.ColorOf(col))
	if err != nil {
		return nil, err
	}
	if err := effect.Composite(ctx, out, s, effect.Over); err != nil {
		out.Release()
		return nil, err
	}
	return out, nil
}

// boxBlur blurs s by the three box blurs whose deviation is nearest sigma
// points at s's scale, reading past its edge by edge; nothing for 0.
func boxBlur(ctx context.Context, s *effect.Surface, sigma float64, edge effect.Edge) error {
	if !(sigma > 0) {
		return nil
	}
	kern := effect.BoxKernel(boxWidth(float64(sigma*s.Grid.Scale)), 3)
	return effect.Blur(ctx, s, kern, kern, edge)
}

// hiddenTagged returns the fragments of frags that hang from a structure
// element, painting nothing: a text run as invisible text, in text
// rendering mode 3, which neither fills nor strokes (ISO 32000-1, 9.3.6);
// a picture or a path inside an empty clip, a clipping path of no area
// ("x y m x y l h W n"), which leaves nothing to paint (8.5.4). A group
// keeps its transform and clip and loses its opacity, blend mode and
// transparency group: nothing in it paints, and no transparency is
// written for it. The fragments keep their marked-content sequences and
// their structure: what the filtered image shows stays real content.
func hiddenTagged(frags []typeset.Fragment, depth int) []typeset.Fragment {
	var out []typeset.Fragment
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if v.Parent != nil {
				c := *v
				c.Invisible, c.Stroke, c.Outline = true, 0, nil
				out = append(out, &c)
			}
		case *typeset.Image:
			if v.Parent != nil {
				out = append(out, unpainted(v))
			}
		case *typeset.Path:
			if v.Parent != nil {
				out = append(out, unpainted(v))
			}
		case *typeset.Group:
			if depth >= maxGroupDepth {
				continue
			}
			if kids := hiddenTagged(v.Content, depth+1); len(kids) > 0 {
				out = append(out, &typeset.Group{Transform: v.Transform, Clip: v.Clip, Opacity: 1, Content: kids})
			}
		}
	}
	return out
}

// unpainted returns f inside an empty clip: a group whose clipping path,
// one point at the origin, has no area.
func unpainted(f typeset.Fragment) typeset.Fragment {
	clip := &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo},
		{Kind: typeset.LineTo},
		{Kind: typeset.ClosePath},
	}, Fill: &typeset.Fill{}}
	return &typeset.Group{Transform: typeset.Identity, Clip: clip, Opacity: 1, Content: []typeset.Fragment{f}}
}
