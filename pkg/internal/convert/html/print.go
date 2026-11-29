package html

import (
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxShrink is the most a document wider than its page area is shrunk to
// fit it: 1.5, Blink's printingMaximumShrinkFactor
// (third_party/blink/renderer/core/frame/settings.json5). Content wider
// still is laid out at 1.5 times the area and clipped.
const maxShrink = 1.5

// shrinkSlack is the overflow, in points of layout, below which a document
// counts as fitting its page area: a sixty-fourth of a CSS pixel, Blink's
// layout unit, so rounding never lays a document out twice.
const shrinkSlack = 0.75 / 64

// printSetup is how the page boxes the @page rules give, in points of the
// page, become the boxes the layout engine cuts the flow with.
//
// Chromium lays the content of a page out in its page area multiplied by
// the pagination scale factor and paints it divided by that factor
// (blink::PrintContext::BeginPrintMode,
// blink::CalculateInitialContainingBlockSizeForPagination,
// blink::TargetScaleForPage): the factor starts at 1 / scale and grows by
// the shrink-to-fit ratio of a document wider than its area
// (blink::LocalFrameView::ForceLayoutForPagination). litho multiplies the
// whole page box by the factor, margins included, and draws the laid out
// page divided by it, so the margins come out as the page box has them.
type printSetup struct {
	// factor is the layout's points per point of the page.
	factor float64
	// containers are the sizes of the containers for size queries the
	// last layout measured, which the cascade's size queries and
	// container query units read; nil before a layout measured any.
	containers containerSizes
	// options are the position options the last layout chose, which the
	// cascade's elements with position options hold; nil before a layout
	// chose any a style inherits from.
	options positionOptions
	// fitted is the largest side of a single page, sized from its content
	// ([Options.FittedLimit]), 0 for a paged document, whose page sides
	// stay within [maxPageSide].
	fitted float64
}

// newPrintSetup returns the setup of a first layout under o.
func newPrintSetup(o Options) printSetup {
	s := printSetup{factor: 1 / o.Scale}
	if o.SinglePage {
		s.fitted = o.fittedLimit()
	}
	return s
}

// side returns the largest page side the setup lays out on, in points:
// a single page's bound, else [maxPageSide].
func (s printSetup) side() float64 {
	if s.fitted > 0 {
		return s.fitted
	}
	return maxPageSide
}

// pagedBox returns the box the layout engine lays the page b out on in a
// paged print: b multiplied by the factor.
func (s printSetup) pagedBox(b layout.PageBox) layout.PageBox {
	b.Width *= s.factor
	b.Height *= s.factor
	b.Bleed *= s.factor
	for i := range b.Margin {
		b.Margin[i] *= s.factor
	}
	return b
}

// layoutBox returns the box the layout engine lays the page b out on: the
// paged box, which a single page makes as tall as [printSetup.singleSheet]
// with its bleed, so that the flow runs on in one column the layout then
// trims to its content (layout.Options.FitFirstPage).
func (s printSetup) layoutBox(b layout.PageBox) layout.PageBox {
	b = s.pagedBox(b)
	if s.fitted > 0 {
		b.Height = s.singleSheet() - float64(2*b.Bleed)
	}
	return b
}

// singleSheet returns the height, in points of the layout, of the sheet a
// single page is laid out on before it is trimmed: the bound of a single
// page multiplied by the factor, so that the page drawn divided by it
// stays within the bound, and at most the bound, the tallest page the
// layout engine lays out.
func (s printSetup) singleSheet() float64 {
	return float64(s.fitted * min(s.factor, 1))
}

// fitFactor returns the setup with its factor lowered, with a warning, so
// that the page boxes boxes, in points of the page, stay within the PDF
// page limit once multiplied.
func (s printSetup) fitFactor(boxes ...layout.PageBox) (printSetup, []typeset.Warning) {
	side := 0.0
	for _, b := range boxes {
		side = max(side, b.Width, b.Height)
	}
	if side <= 0 || side*s.factor <= s.side() {
		return s, nil
	}
	limit := s.side() / side
	w := typeset.Warning{Code: warn.PageSetupUnsupported, Effect: warn.Approximated, Message: fmt.Sprintf(
		"the page of %v points a side cannot be laid out %.3g times larger, past the PDF page limit; it is laid out %.3g times larger", side, s.factor, limit)}
	s.factor = limit
	return s, []typeset.Warning{w}
}

// refit returns the setup of a second layout when the first, res, laid
// the document out wider than its page area, false when it fits: the
// factor grown by the overflow ratio, at most [maxShrink], as Chromium
// shrinks such a document (blink::CalculateOverflowShrinkForPrinting). A
// single page shrinks as the pages do, and its height follows the shrunk
// layout.
func (p *prepared) refit(res *layout.Result) (printSetup, bool) {
	s := p.setup
	lw, _ := areaOf(s.layoutBox(p.first))
	wider := res.ContentWidth-lw > shrinkSlack
	if !numeric.Positive(lw) || !wider {
		return s, false
	}
	if p.o.NoShrinkToFit {
		return s, false
	}
	s.factor *= min(res.ContentWidth/lw, maxShrink)
	return s, true
}

// placement is where a laid out page lands on its sheet: scaled by s,
// moved by ox and oy, on a sheet of w by h points.
type placement struct {
	s, ox, oy, w, h float64
}

// placement returns where the laid out page lp lands. The page box it
// was laid out on, divided by the factor, is the source page. With
// [Options.PreferCSSPageSize] the sheet is the source page. Otherwise the sheet is the paper, turned to the source page's
// orientation, and the source page is scaled down to fit it, never up,
// and centred on it, as Chromium prints without preferCSSPageSize
// (blink::TargetPageBorderBoxLogicalRect,
// blink::PageBoxDefaultSizeWithSourceOrientation). A single page's sheet
// is as tall as the page it is trimmed to, drawn at that scale, and as
// wide as the paper in its orientation without preferCSSPageSize, or, in
// a vertical writing mode, where the page grows sideways, as wide as the
// page. A sheet
// side is at most the PDF page limit.
func (p *prepared) placement(lp *typeset.Page) placement {
	f := p.setup.factor
	sw, sh := lp.Width/f, lp.Height/f
	tw, th := sw, sh
	single := p.setup.fitted > 0
	if !p.o.PreferCSSPageSize {
		tw, th = p.o.PageWidth, p.o.PageHeight
		if single {
			th = sh
			if verticalRoot(p.root) {
				// The page grows sideways: its width is its content's.
				tw = sw
			}
		} else if !nearly(sw, sh) && (tw > th) != (sw > sh) {
			tw, th = th, tw
		}
	}
	fit := min(1, tw/sw, th/sh)
	if fit > 1-1e-9 {
		fit = 1
	}
	if single {
		th = sh * fit
	}
	pl := placement{s: fit / f, ox: (tw - float64(sw*fit)) / 2, oy: (th - float64(sh*fit)) / 2, w: min(tw, p.setup.side()), h: min(th, p.setup.side())}
	if math.Abs(pl.ox) < 1e-6 {
		pl.ox = 0
	}
	if math.Abs(pl.oy) < 1e-6 {
		pl.oy = 0
	}
	if nearly(pl.s, 1) {
		pl.s = 1
	}
	return pl
}

// nearly reports a and b equal to a billionth.
func nearly(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*max(math.Abs(a), math.Abs(b), 1)
}

// identity reports a placement that changes nothing.
func (pl placement) identity() bool {
	return pl.s == 1 && pl.ox == 0 && pl.oy == 0
}

// page returns the laid out page lp placed on its sheet: its content in a
// group under the placement's transform, clipped to the source page, its
// links moved with it.
func (pl placement) page(lp *typeset.Page) *typeset.Page {
	out := &typeset.Page{Width: pl.w, Height: pl.h, Content: lp.Content, Links: lp.Links, TrimBox: lp.TrimBox, BleedBox: lp.BleedBox, Fitted: lp.Fitted}
	if pl.identity() {
		return out
	}
	for _, b := range []**typeset.Rect{&out.TrimBox, &out.BleedBox} {
		if *b != nil {
			r := pl.rect(**b)
			*b = &r
		}
	}
	src := typeset.Rect{Width: lp.Width, Height: lp.Height}
	out.Content = []typeset.Fragment{&typeset.Group{
		Transform: typeset.Matrix{A: pl.s, D: pl.s, E: pl.ox, F: pl.oy},
		Clip:      &typeset.Path{Ops: rectPath(src), Fill: &typeset.Fill{}},
		Opacity:   1,
		Content:   lp.Content,
	}}
	out.Links = make([]typeset.Link, len(lp.Links))
	for i, l := range lp.Links {
		l.Rect = pl.rect(l.Rect)
		out.Links[i] = l
	}
	return out
}

// rect returns r placed.
func (pl placement) rect(r typeset.Rect) typeset.Rect {
	return typeset.Rect{X: float64(r.X*pl.s) + pl.ox, Y: float64(r.Y*pl.s) + pl.oy, Width: r.Width * pl.s, Height: r.Height * pl.s}
}

// point returns the position x, y placed.
func (pl placement) point(x, y float64) (float64, float64) {
	return float64(x*pl.s) + pl.ox, float64(y*pl.s) + pl.oy
}

// rectPath returns the path of the rectangle r.
func rectPath(r typeset.Rect) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: r.X, Y: r.Y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X + r.Width, Y: r.Y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X + r.Width, Y: r.Y + r.Height}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X, Y: r.Y + r.Height}}},
		{Kind: typeset.ClosePath},
	}
}

// turnOf returns the page-orientation of page k of the layout, upright
// when no @page rule turns a page.
func (p *prepared) turnOf(k int) css.PageTurn {
	if k < 0 || k >= len(p.turns) {
		return css.TurnUpright
	}
	return p.turns[k]
}

// turned returns the page pg turned on its sheet as t asks (CSS Page 3,
// 7.3): a quarter turn anticlockwise or clockwise, the sheet's sides
// swapped, its content, links, trim and bleed boxes turned with it, as
// Chromium prints a turned page, its content turned in place rather than
// the page given a /Rotate.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints a 400 by 300 pixel page of
//     page-orientation rotate-left on a 224.88 by 300 point sheet of
//     rotation 0, its text reading upward from the bottom left, and one of
//     rotate-right reading downward from the top right; upright prints as
//     the page is laid out.
func turned(pg *typeset.Page, t css.PageTurn) *typeset.Page {
	if t == css.TurnUpright {
		return pg
	}
	w, h := pg.Width, pg.Height
	out := *pg
	out.Width, out.Height = h, w
	out.Content = []typeset.Fragment{&typeset.Group{Transform: turnMatrix(t, w, h), Opacity: 1, Content: pg.Content}}
	out.Links = make([]typeset.Link, len(pg.Links))
	for i, l := range pg.Links {
		l.Rect = turnRect(t, w, h, l.Rect)
		out.Links[i] = l
	}
	for _, b := range []**typeset.Rect{&out.TrimBox, &out.BleedBox} {
		if *b != nil {
			r := turnRect(t, w, h, **b)
			*b = &r
		}
	}
	return &out
}

// turnMatrix maps a w by h page onto its sheet turned by t: anticlockwise,
// (x, y) to (y, w - x); clockwise, to (h - y, x).
func turnMatrix(t css.PageTurn, w, h float64) typeset.Matrix {
	switch t {
	case css.TurnLeft:
		return typeset.Matrix{B: -1, C: 1, F: w}
	case css.TurnRight:
		return typeset.Matrix{B: 1, C: -1, E: h}
	case css.TurnUpright:
	}
	return typeset.Identity
}

// turnPoint returns the point x, y of a w by h page on its sheet turned
// by t.
func turnPoint(t css.PageTurn, w, h, x, y float64) (float64, float64) {
	m := turnMatrix(t, w, h)
	return float64(m.A*x) + float64(m.C*y) + m.E, float64(m.B*x) + float64(m.D*y) + m.F
}

// turnRect returns the rectangle r of a w by h page on its sheet turned by
// t.
func turnRect(t css.PageTurn, w, h float64, r typeset.Rect) typeset.Rect {
	x0, y0 := turnPoint(t, w, h, r.X, r.Y)
	x1, y1 := turnPoint(t, w, h, r.X+r.Width, r.Y+r.Height)
	return typeset.Rect{X: min(x0, x1), Y: min(y0, y1), Width: math.Abs(x1 - x0), Height: math.Abs(y1 - y0)}
}
