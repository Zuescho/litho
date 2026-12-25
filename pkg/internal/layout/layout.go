package layout

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxPageSide is the largest page side [Layout] accepts, in points: the
// typeset model's bound (ISO 32000-1, Annex C.2, Table C.1).
const maxPageSide = 14400

// layout is [Layout].
func layout(ctx context.Context, root *Node, fonts *text.Fonts, opts Options) (*Result, error) {
	if root == nil || fonts == nil {
		return nil, fmt.Errorf("%w: nil root or font index", ErrInvalidOptions)
	}
	if err := checkPage(opts.Page, opts.FittedLimit); err != nil {
		return nil, err
	}
	turn := principalMode(root, opts)
	// A single page takes the principal writing mode.
	opts.PageModes = opts.PageModes && !opts.FitFirstPage
	switch {
	case opts.PageModes:
		opts = pageModeOptions(opts)
	case turn.Vertical():
		opts = turnedOptions(opts, turn)
	}
	if opts.PageAt != nil {
		// A pass after the first asks for the same pages again: each
		// index is asked once.
		opts.PageAt = memoPages(opts.PageAt)
	}
	first := opts.Page
	switch {
	case opts.PageFor != nil:
		first = opts.PageFor(PageInfo{})
	case opts.PageAt != nil:
		first = opts.PageAt(0)
	}
	if err := checkPage(first, opts.FittedLimit); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("laying out: %w", err)
	}
	// The engine charges the glyph runs of the lines it keeps with them
	// ([inlineState.chargeLine]), and the result what its pages hold
	// ([Result.hold]): the lines tried at each break go uncharged.
	ctx = limits.WithLayoutRuns(ctx)
	chains := prepareChains(ctx, root, fonts, opts)
	var e *engine
	var rb *box
	var seeds []wrapSeed
	defer func() { e.release() }()
	for pass := 0; ; pass++ {
		// A pass keeps nothing of the one before it but the wraps it
		// found: its boxes are dropped, and their charge given back,
		// before the next pass builds its own.
		e.release()
		e = nil
		var err error
		e, rb, err = layoutFlow(ctx, root, fonts, opts, first, seeds, chains, turn)
		if err != nil {
			return nil, err
		}
		found := e.bandWraps(rb, e.collectWordWraps(rb, e.collectWraps(rb, nil)))
		limit := maxWrapPasses
		if hasWordSeed(found) {
			limit += maxWordPasses
		}
		if sameWraps(found, seeds) || pass+1 >= limit {
			break
		}
		seeds = found
	}
	e.warnCutText(rb)
	e.placeSticky(rb, viewportBox(rb))
	e.spreadPages(rb)
	e.aligned = rb
	disp, links, canvas := e.paint(rb)
	if e.fitFixed(rb, disp) {
		e.dropDrawn()
		disp, links, canvas = e.paint(rb)
	}
	e.paintNotes()
	e.settleDrawn(disp)
	if e.err != nil {
		return nil, e.err
	}
	numbered := opts.LinesPlaced != nil && len(opts.CountLines) > 0 && e.turn == css.HorizontalTB
	if opts.Placed != nil || opts.Paginated != nil || numbered {
		n := e.pageCount(rb, disp)
		if opts.Placed != nil {
			opts.Placed(e.anchors(rb, n))
		}
		if numbered {
			opts.LinesPlaced(e.numberedLines(rb, n))
		}
		if opts.Paginated != nil {
			infos := make([]PageInfo, n)
			for k := range infos {
				infos[k] = e.infoOf(k)
			}
			opts.Paginated(infos)
		}
	}
	res := &Result{Structure: e.root, ContentWidth: e.overflowRight(rb), PositionChoices: e.choices, PositionOptions: e.options}
	if e.turn != css.HorizontalTB || opts.PageModes {
		// A turned flow overflows along the paper's height, which no
		// shrink to fit the paper's width answers.
		res.ContentWidth = 0
	}
	used := map[*typeset.StructElem]bool{}
	res.Pages = e.assemble(disp, canvas, rb, used)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("laying out: %w", err)
	}
	if e.err != nil {
		return nil, e.err
	}
	if len(res.Pages) > e.maxPages {
		return nil, fmt.Errorf("%w: %d, at most %d", limits.ErrTooManyPages, len(res.Pages), e.maxPages)
	}
	res.Anchors = e.anchors(rb, len(res.Pages))
	e.anchorsFound = res.Anchors
	res.Extents, res.TrailingSlack = e.extents(rb, len(res.Pages))
	if opts.MeasureContainers {
		res.Containers = containers(rb)
	}
	if len(opts.OverflowOf) > 0 {
		res.FlowOverflow = flowOverflow(rb, opts.OverflowOf)
	}
	e.links(res, links, used)
	typeset.PruneTree(e.root, used)
	dropPrunedDests(e.root, res)
	for _, w := range e.warnings {
		page := 0
		if w.y >= 0 {
			page = min(e.pageOf(w.y)+1, len(res.Pages))
		}
		res.Warnings = append(res.Warnings, typeset.Warning{Code: w.code, Effect: w.effect, Message: w.msg, Page: page})
		if opts.Logger != nil {
			opts.Logger.Debug("layout: "+warn.Message(w.msg), slog.String("code", w.code.String()), slog.Int("page", page))
		}
	}
	// The engine's boxes, lines and display list are garbage once the
	// pages are assembled: their charge is given back before the pages
	// are charged.
	e.release()
	if err := res.hold(limits.BudgetFrom(ctx)); err != nil {
		return nil, err
	}
	return res, nil
}

// newEngine returns the state of one layout of a page area of w by h
// points.
func newEngine(ctx context.Context, fonts *text.Fonts, opts Options, w, h float64) *engine {
	maxPages := opts.MaxPages
	if maxPages <= 0 {
		maxPages = DefaultMaxPages
	}
	return &engine{
		ctx: ctx, fonts: fonts, opts: opts, pageW: w, pageH: h, maxPages: maxPages, mem: limits.BudgetFrom(ctx),
		warned: map[string]bool{}, images: map[string]*Picture{},
		metrics: map[spaceKey]text.Metrics{}, spaces: map[spaceKey]float64{}, hyphens: map[spaceKey]*hyphenMark{}, paraMarks: map[spaceKey]*typeset.Text{}, emMarks: map[spaceKey]*emphasisMark{}, missing: map[rune]bool{},
		root:         &typeset.StructElem{Role: "Document", Lang: opts.Lang},
		backdropPage: -1,
	}
}

// pageCount returns the pages the flow of the root box rb and the display
// list d need. A fragment counts for the part of it its clips leave: the
// content an overflow: hidden box cuts off adds no page, while content
// overflowing its box below the root's bottom, a monolithic piece taller
// than a page included, takes the pages it reaches unless the viewport
// clips it. The root's bottom
// margin takes no page of its own: a margin at the end of the flow
// truncates (CSS Fragmentation 3, 5.2).
func (e *engine) pageCount(rb *box, d *ditem) int {
	bottom := rb.y + rb.borderH()
	n := e.pageOf(max(bottom-1e-3, 0)) + 1
	// A viewport whose overflow is not visible clips each page to its page
	// area: content overflowing a page takes no page of its own there (CSS
	// Overflow 3, 3.3).
	clipped := viewportBox(rb) != nil
	var walk func(it *ditem, lo, hi float64)
	walk = func(it *ditem, lo, hi float64) {
		for _, k := range it.kids {
			if k.group {
				klo, khi := lo, hi
				if fx := k.effects(); fx.clip != nil {
					if y0, y1, ok := pathSpan(fx.clip.Ops); ok {
						klo, khi = max(lo, y0), min(hi, y1)
					}
				}
				if khi > klo && !k.fixedGroup() {
					walk(k, klo, khi)
				}
				continue
			}
			y0 := max(k.y0, lo)
			if !(y0 < min(k.y1, hi) || k.y1 <= k.y0 && k.y0 >= lo && k.y0 < hi) {
				continue
			}
			if k.page >= 0 {
				// A piece placed on a page its clips end above shows
				// nothing there: the ink of a line pushed past the end of
				// a clipping box can reach back over the cut.
				if hi > e.pageTop(k.page)+eps {
					n = max(n, k.page+1)
				}
				continue
			}
			if clipped {
				n = max(n, e.pageOf(max(y0, 0))+1)
				continue
			}
			n = max(n, e.pageOf(max(min(k.y1, hi)-1e-3, y0, 0))+1)
		}
	}
	walk(d, math.Inf(-1), math.Inf(1))
	n = max(n, e.positionedPages(rb, clipped), e.notePages())
	return max(min(n, e.maxPages+1), 1)
}

// positionedPages returns the pages the border boxes of the absolutely
// positioned boxes under rb reach, painted or not. An absolutely positioned
// box adds its border box to the scrollable overflow of its containing
// block, and so of the root (CSS Overflow 3, 2.2), which the pages show
// whole, as Chromium prints it: a tall positioned box with nothing to paint
// still takes its pages. A fixed box is on every page already, and the boxes
// a clipping or transformed box holds are left to the display list, which
// knows where they paint. A page-anchored box takes its anchor page alone.
// With clipped, a viewport that clips each page, a
// box takes only the page its top is on.
func (e *engine) positionedPages(rb *box, clipped bool) int {
	n := 0
	var walk func(b *box)
	walk = func(b *box) {
		for _, k := range b.kids {
			if k.fixed || k.transformed() {
				continue
			}
			if k.pageAnchored && k.laidOut {
				// A page-anchored box lies on its anchor page whole, its
				// margins included: it takes that page and no other,
				// whatever its height in flow coordinates.
				n = max(n, k.anchorPage+1)
				continue
			}
			if k.abs && k.laidOut {
				end := k.y + k.borderH() - 1e-3
				if clipped {
					end = k.y
				}
				n = max(n, e.pageOf(max(end, k.y, 0))+1)
			}
			if clipsContent(k) || k.mc != nil {
				// The display list knows where a multi-column container's
				// positioned boxes paint, moved to their columns.
				continue
			}
			walk(k)
		}
	}
	walk(rb)
	return n
}

// pathSpan returns the vertical extent of the points of ops, false for no
// point.
func pathSpan(ops []typeset.PathOp) (float64, float64, bool) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, op := range ops {
		n := 1
		switch op.Kind {
		case typeset.CurveTo:
			n = 3
		case typeset.ClosePath:
			n = 0
		case typeset.MoveTo, typeset.LineTo:
		}
		for _, q := range op.P[:n] {
			lo, hi = min(lo, q.Y), max(hi, q.Y)
		}
	}
	return lo, hi, lo <= hi
}

// assemble slices the display list into pages: each page paints the canvas,
// then the part of the flow its page area shows, translated to the page and
// clipped to the page area. used collects the structure elements the
// fragments hang from. It stops at the first page after the context ends,
// returning the pages before it.
func (e *engine) assemble(d *ditem, canvas, rb *box, used map[*typeset.StructElem]bool) []*typeset.Page {
	n := e.pageCount(rb, d)
	pages := make([]*typeset.Page, n)
	e.pageFrags = make([]int, n)
	free := map[typeset.Fragment]bool{}
	fitH := 0.0
	if e.opts.FitFirstPage {
		fitH = e.fittedHeight(rb, d)
	}
	e.fitH = fitH
	if e.backdrops {
		e.backdropGround = e.groundOf(canvas, rb, fitH)
		defer func() { e.backdropGround = nil }()
	}
	perPage := e.distribute(d, 0, n, used, free)
	e.chargeCopied(0, true)
	for k := range n {
		// A page is the unit between two checks of the context: its
		// margin content is laid out anew on each.
		if e.ctx.Err() != nil || e.err != nil {
			return pages[:k]
		}
		pb := e.assembledBox(k, fitH)
		pg := &typeset.Page{Width: pb.Width + 2*pb.Bleed, Height: pb.Height + 2*pb.Bleed, Fitted: e.opts.FittedLimit > 0}
		if c, ok := colorOf(e.opts.PageColor); ok {
			pg.Content = append(pg.Content, &typeset.Path{Ops: rectOps(typeset.Rect{Width: pg.Width, Height: pg.Height}), Fill: &typeset.Fill{Color: c}})
		}
		e.paintPageBackground(pg, pb)
		e.paintMarks(pg, pb)
		sheet := len(pg.Content)
		e.paintCanvas(pg, canvas, rb, pb, k)
		canvasEnd := len(pg.Content)
		e.paintFrame(pg, pb)
		var paper map[typeset.Fragment]bool
		info := e.infoOf(k)
		pg.Blank = info.Blank
		info.Width, info.Height = pb.Width, pb.Height
		turn := e.pageTurn(k)
		if turn != css.HorizontalTB {
			// The page-margin content is laid out on the paper, whose
			// width and height are the turned box's height and width.
			info.Width, info.Height = pb.Height, pb.Width
		}
		if e.opts.MarginContent != nil {
			mc := e.opts.MarginContent(info, n)
			if turn != css.HorizontalTB {
				paper = make(map[typeset.Fragment]bool, len(mc))
				for _, f := range mc {
					paper[f] = true
				}
			}
			pg.Content = append(pg.Content, mc...)
		}
		if e.opts.MarginComments != nil {
			for _, m := range e.opts.MarginComments(info) {
				if len(pg.Comments) >= typeset.MaxCommentMarksPerPage {
					e.warnCommentCap()
					break
				}
				m.Parent = nil
				pg.Comments = append(pg.Comments, m)
			}
		}
		if e.opts.MarginLinks != nil {
			for _, l := range e.opts.MarginLinks(info) {
				if l.Parent != nil {
					e.root.Kids = append(e.root.Kids, l.Parent)
					used[l.Parent] = true
				}
				pg.Links = append(pg.Links, l)
			}
		}
		top := e.pageTop(k)
		// The note area at the top of the page area pushes its slice of
		// the flow down.
		shift := e.noteShift(k)
		aligned := e.pageAlignShift(k)
		frags := perPage[k]
		flowStart := len(pg.Content)
		for i := 0; i < len(frags); {
			// A run of fragments is clipped to the page area, the slice of
			// the flow the page shows; a transformed box that lands on one
			// page alone, and a line or a replaced box, may paint past it,
			// up to the page's edges.
			j := i + 1
			for j < len(frags) && free[frags[j]] == free[frags[i]] {
				j++
			}
			clip := typeset.Rect{X: -pb.Margin[css.Left], Y: top, Width: pb.Width, Height: e.sliceH(k)}
			if e.opts.BrowserRules {
				// Across the page Blink cuts the slice at the page area
				// too: content overflowing into the side margins, a fixed
				// box's or an absolutely positioned one's, is not drawn
				// there. A word processor draws there.
				clip.X, clip.Width = 0, max(pb.Width-pb.Margin[css.Left]-pb.Margin[css.Right], 0)
			}
			if free[frags[i]] {
				clip = typeset.Rect{X: -pb.Margin[css.Left], Y: top - pb.Margin[css.Top], Width: pb.Width, Height: pb.Height}
			}
			pg.Content = append(pg.Content, &typeset.Group{
				Transform: typeset.Matrix{A: 1, D: 1, E: pb.Margin[css.Left], F: pb.Margin[css.Top] - top + shift + aligned},
				Clip:      &typeset.Path{Ops: rectOps(clip), Fill: &typeset.Fill{}},
				Opacity:   1,
				Content:   frags[i:j],
			})
			i = j
		}
		if rootGroup(rb) {
			flow := typeset.Matrix{A: 1, D: 1, E: pb.Margin[css.Left], F: pb.Margin[css.Top] - top + shift + aligned}
			content := append(slices.Clone(pg.Content[sheet:canvasEnd]), pg.Content[flowStart:]...)
			rest := slices.Clone(pg.Content[canvasEnd:flowStart])
			pg.Content = append(append(pg.Content[:sheet], e.rootGroupOf(rb, content, flow, k)), rest...)
		}
		e.assembleNotes(pg, k, pb, used)
		if e.opts.MarginFront != nil {
			front := e.opts.MarginFront(info)
			if turn != css.HorizontalTB && len(front) > 0 {
				if paper == nil {
					paper = make(map[typeset.Fragment]bool, len(front))
				}
				for _, f := range front {
					paper[f] = true
				}
			}
			pg.Content = append(pg.Content, front...)
		}
		if turn != css.HorizontalTB {
			e.turnPage(pg, pb, turn, sheet, paper)
			pb = paperBox(pb, turn)
		}
		trim(pg, pb, sheet)
		pages[k] = pg
	}
	return pages
}

// distribute returns the fragments of the container it per page, groups
// rebuilt on each page they reach, depth the groups already open. free
// collects the top-level groups of transformed boxes that land on one page
// and the top-level fragments placed on one page.
func (e *engine) distribute(it *ditem, depth, n int, used map[*typeset.StructElem]bool, free map[typeset.Fragment]bool) map[int][]typeset.Fragment {
	out := map[int][]typeset.Fragment{}
	e.pushBackdropLevel(backdropLevel{it: it, pages: out, flow: depth == 0})
	defer e.popBackdropLevel()
	for _, k := range it.kids {
		if k.group && k.fixedGroup() {
			e.repeat(k, depth, n, used, out)
			continue
		}
		if e.err != nil {
			return out
		}
		if k.group {
			sub := e.distribute(k, depth+1, n, used, free)
			if len(sub) > 1 {
				// The group is rebuilt on each page it reaches.
				e.chargeCopied(int64(len(sub)-1)*groupCopyCost, false)
			}
			for _, p := range slices.Sorted(mapKeys(sub)) {
				frags := sub[p]
				if depth+1 >= maxGroupDepth {
					e.warnOnce(warn.LimitReached, warn.Approximated, fmt.Sprintf("opacity and clipping nested deeper than %d levels painted without the inner groups", maxGroupDepth), -1)
					out[p] = append(out[p], frags...)
					continue
				}
				if e.admit(p) {
					if k.effects().backdrop != nil {
						frags = e.backdropped(k, frags, p)
					}
					if fx := k.effects(); len(fx.filter) > 0 {
						var band *typeset.Rect
						if fx.flow {
							band = &typeset.Rect{Y: e.pageTop(p), Height: e.sliceH(p)}
						}
						frags = e.filtered(k, frags, band, p)
					}
					g := groupOf(k, frags)
					if depth == 0 && k.effects().transform != nil && len(sub) == 1 {
						free[g] = true
					}
					out[p] = append(out[p], g)
				}
			}
			continue
		}
		p0, p1 := k.page, k.page
		if k.page < 0 {
			p0 = e.pageOf(max(k.y0, 0))
			p1 = e.pageOf(max(k.y1-1e-3, k.y0, 0))
		}
		p0, p1 = max(p0, 0), min(p1, n-1)
		for p := p0; p <= p1; p++ {
			if !e.admitN(p, fragNodes(k.frag)) {
				continue
			}
			f := e.fitLeaf(k.frag, depth)
			if f == nil {
				continue
			}
			if p1 > p0 {
				f = cloneFragment(f)
				e.chargeCopied(copyCost(f), false)
			}
			markTree(f, used)
			if depth == 0 && k.page >= 0 {
				// A line or a replaced box sits on one page whole (CSS
				// Fragmentation 3, 4.4), so its ink overflow, an
				// underline or a glyph below the line box, paints into
				// the page margin with it, as browsers print it.
				free[f] = true
			}
			out[p] = append(out[p], f)
		}
	}
	return out
}

// groupOf returns the group of the display list group it, holding content.
// A box of opacity below 1 or of a blend mode is composited as a whole
// (CSS Color 4, 4.1; CSS Compositing 1, 3.2): its content is one isolated
// transparency group (ISO 32000-1, 11.4), as every stacking context is in
// CSS Compositing 1, 3.3, unless the content is one object, whose own
// alpha and blend mode composite alike and cost no form XObject. A group
// that holds something blending is isolated whatever it paints.
//
// # Corpus evidence
//
//   - probe, html: Chromium writes every box of opacity 0.5 as an isolated
//     transparency group form painted under /ca 0.5, one filled rectangle
//     or one line of text included.
func groupOf(it *ditem, content []typeset.Fragment) *typeset.Group {
	fx := it.effects()
	g := &typeset.Group{Transform: groupTransform(it), Clip: fx.clip, Opacity: fx.opacity, Blend: fx.blend, Content: content}
	if fx.isolate || fx.mask != nil || (fx.opacity < 1 || fx.blend != typeset.BlendNormal) && !oneObject(content) {
		g.Transparency = &typeset.TransparencyGroup{Isolated: true, Mask: fx.mask}
	}
	return g
}

// oneObject reports content that paints one object: a path that fills or
// strokes, or an image, alone or in groups that move or clip it and
// composite it plainly. Constant alpha applied to it equals that alpha
// applied to a group of it. A path filled and stroked paints its stroke
// over its fill, and the glyphs of a text run can overlap: viewers
// composite each on its own.
//
// # Corpus evidence
//
//   - probe, html: poppler shows the overlap of the fill and the stroke of
//     one B operator at alpha 0.5 as (127, 63, 191), blue over red over
//     white, and two overlapping glyphs of one text object at alpha 0.5
//     as (63, 63, 255): neither as one object.
func oneObject(content []typeset.Fragment) bool {
	// TODO: one copy with oneObject in pkg/internal/svg/render.go; typeset could hold it.
	for len(content) == 1 {
		g, ok := content[0].(*typeset.Group)
		if !ok {
			switch v := content[0].(type) {
			case *typeset.Path:
				return v.Fill == nil || v.Stroke == nil
			case *typeset.Image:
				return true
			}
			return false
		}
		if g.Transparency != nil || g.Blend != typeset.BlendNormal {
			return false
		}
		content = g.Content
	}
	return false
}

// groupTransform returns the transform of the group it: none for a fixed
// box's, whose transform says how its copies move ([groupFx]).
func groupTransform(it *ditem) typeset.Matrix {
	if m := it.effects().transform; m != nil && !it.fixedGroup() {
		return *m
	}
	return typeset.Identity
}

// repeat adds the content of the fixed group it, laid out on the first
// page, to every one of the n pages of out, moved to each page's place in
// the flow (CSS 2.1, 9.6.1). The copies after the first are artifacts.
func (e *engine) repeat(it *ditem, depth, n int, used map[*typeset.StructElem]bool, out map[int][]typeset.Fragment) {
	if depth+1 >= maxGroupDepth {
		e.warnOnce(warn.LimitReached, warn.Omitted, fmt.Sprintf("opacity and clipping nested deeper than %d levels painted without the inner groups", maxGroupDepth), -1)
		return
	}
	leaves := countLeaves(it)
	from := 0
	if it.fx != nil {
		from = int(it.fx.from)
	}
	for p := from; p < n; p++ {
		if e.err != nil {
			return
		}
		if e.pageFrags[p]+leaves > maxPageFragments {
			e.warnOnce(warn.LimitReached, warn.Omitted, fmt.Sprintf("a page of more than %d fragments was cut short", maxPageFragments), e.pageTop(p))
			continue
		}
		e.pageFrags[p] += leaves
		move := typeset.Matrix{A: 1, D: 1, F: e.pageTop(p)}
		if t := it.fx.transform; t != nil {
			// The copy moves down the engine's frame, which the turned
			// flow the box is laid out in sees along its own axes.
			move.E, move.F = float64(t.C*move.F), float64(t.D*move.F)
		}
		e.pushBackdropLevel(backdropLevel{move: move})
		saved := e.backdropPage
		e.backdropPage = p
		frags := e.flatten(it, depth+1, p > from)
		e.backdropPage = saved
		e.popBackdropLevel()
		if p == from {
			for _, f := range frags {
				markTree(f, used)
			}
		} else {
			// Each page past the first paints copies of the box's
			// fragments that hang from no structure element.
			e.chargeCopied(groupCopyCost+copiedCost(frags), false)
		}
		out[p] = append(out[p], &typeset.Group{
			Transform: move,
			Opacity:   1,
			Content:   frags,
		})
	}
}

// countLeaves returns the fragments of the group it, its subgroups'
// included.
func countLeaves(it *ditem) int {
	n := 0
	for _, k := range it.kids {
		if k.group {
			n += countLeaves(k)
		} else {
			n += fragNodes(k.frag)
		}
	}
	return n
}

// flatten returns the fragments of the group it whatever their page, its
// subgroups rebuilt; with artifact set, copies that hang from no structure
// element.
func (e *engine) flatten(it *ditem, depth int, artifact bool) []typeset.Fragment {
	var out []typeset.Fragment
	e.pushBackdropLevel(backdropLevel{it: it, flat: &out})
	defer e.popBackdropLevel()
	for _, k := range it.kids {
		if k.group {
			if depth+1 >= maxGroupDepth {
				out = append(out, e.flatten(k, depth+1, artifact)...)
				continue
			}
			frags := e.flatten(k, depth+1, artifact)
			if k.effects().backdrop != nil {
				frags = e.backdropped(k, frags, e.backdropPage)
			}
			if len(k.effects().filter) > 0 {
				frags = e.filtered(k, frags, nil, -1)
			}
			out = append(out, groupOf(k, frags))
			continue
		}
		f := e.fitLeaf(k.frag, depth)
		if f == nil {
			continue
		}
		if artifact {
			f = cloneFragment(f)
			switch v := f.(type) {
			case *typeset.Text:
				v.Parent = nil
			case *typeset.Image:
				v.Parent = nil
			case *typeset.Path:
				v.Parent = nil
			case *typeset.Group:
				v.Content = adopt(v.Content, nil, 0)
			}
		}
		out = append(out, f)
	}
	return out
}

// markTree records the structure elements the fragments of f hang from.
func markTree(f typeset.Fragment, used map[*typeset.StructElem]bool) {
	if g, ok := f.(*typeset.Group); ok {
		for _, k := range g.Content {
			markTree(k, used)
		}
		return
	}
	markUsed(f, used)
}

// admit counts one more fragment on page p and reports whether it fits
// [maxPageFragments].
func (e *engine) admit(p int) bool { return e.admitN(p, 1) }

// admitN counts n more fragments on page p and reports whether they fit
// [maxPageFragments].
func (e *engine) admitN(p, n int) bool {
	if e.pageFrags[p]+n > maxPageFragments {
		e.warnOnce(warn.LimitReached, warn.Omitted, fmt.Sprintf("a page of more than %d fragments was cut short", maxPageFragments), e.pageTop(p))
		return false
	}
	e.pageFrags[p] += n
	return true
}

// mapKeys returns the keys of m, for sorting.
func mapKeys(m map[int][]typeset.Fragment) func(func(int) bool) {
	return func(yield func(int) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// cloneFragment returns a copy of a fragment painted on several pages.
func cloneFragment(f typeset.Fragment) typeset.Fragment {
	switch v := f.(type) {
	case *typeset.Path:
		c := *v
		return &c
	case *typeset.Image:
		c := *v
		return &c
	case *typeset.Text:
		c := *v
		return &c
	case *typeset.Group:
		c := *v
		return &c
	}
	return f
}

// markUsed records the structure element f hangs from.
func markUsed(f typeset.Fragment, used map[*typeset.StructElem]bool) {
	switch v := f.(type) {
	case *typeset.Text:
		if v.Parent != nil {
			used[v.Parent] = true
		}
	case *typeset.Image:
		if v.Parent != nil {
			used[v.Parent] = true
		}
	case *typeset.Path:
		if v.Parent != nil {
			used[v.Parent] = true
		}
	}
}

// paintCanvas paints the canvas background of page k, pg, whose page box
// is pb, from the box canvas (CSS 2.1, 14.2) over the page box's border
// box, the page area, not its margins (CSS Page 3, 3.1). Its image is
// sized and positioned in the background origin box of the root rb, as if
// painted for the root alone (CSS Backgrounds 3, 2.11.2), the root's
// slice of the flow on the page moved as its content is. A fixed image is
// positioned in the viewport, on paper the page area.
//
// On a page a vertical writing mode turns, the canvas stands upright on
// the paper: the background's positioning area, size, position and
// repetition are physical (CSS Backgrounds 3, 3.6 to 3.9), and the root's
// box sits where CSS Writing Modes 4, 3.1 puts a vertical flow, its block
// start on the paper's right in vertical-rl and left in vertical-lr. So the
// canvas is painted in the paper's frame, turned back about the page
// area's centre, and the page's turn sets it upright, as [engine.uprightLayer]
// stands a box's image. Chromium's print can depart from this on a root
// narrower than the page; the clause is kept.
func (e *engine) paintCanvas(pg *typeset.Page, canvas, rb *box, pb PageBox, k int) {
	if canvas == nil {
		return
	}
	w, h := areaOf(pb)
	whole := typeset.Rect{X: pb.Margin[css.Left], Y: pb.Margin[css.Top], Width: w, Height: h}
	upright := func(r typeset.Rect) typeset.Rect { return r }
	cx, cy := whole.X+float64(whole.Width/2), whole.Y+float64(whole.Height/2)
	turn := e.pageTurn(k)
	turned := turn != css.HorizontalTB
	if turned {
		upright = func(r typeset.Rect) typeset.Rect { return uprightRect(turn, cx, cy, r) }
	}
	mark := len(pg.Content)
	e.paintPageLayers(pg, canvas.st, upright(whole), func(l *css.BackgroundLayer) typeset.Rect {
		return upright(e.canvasArea(l, rb, pb, whole, k))
	})
	if turned && len(pg.Content) > mark {
		content := slices.Clone(pg.Content[mark:])
		pg.Content = append(pg.Content[:mark], &typeset.Group{Transform: uprightTurn(turn, cx, cy), Opacity: 1, Content: content})
	}
}

// canvasArea returns the rectangle of page k, in the flow's frame, that
// positions the canvas layer l: the background origin box of the root rb
// as the page shows the root's slice, or whole, the page area, for a
// fixed layer or a root without a box.
func (e *engine) canvasArea(l *css.BackgroundLayer, rb *box, pb PageBox, whole typeset.Rect, k int) typeset.Rect {
	if rb == nil || !rb.laidOut || rb.borderW() <= 0 || rb.borderH() <= 0 || l.Attachment == css.AttachFixed {
		return whole
	}
	r := typeset.Rect{X: pb.Margin[css.Left] + rb.x, Y: pb.Margin[css.Top] - e.pageTop(k) + e.noteShift(k) + e.pageAlignShift(k) + rb.y, Width: rb.borderW(), Height: rb.borderH()}
	switch l.Origin {
	case css.BorderEdge, css.TextEdge:
	case css.PaddingEdge:
		r, _ = insetRect(r, [4][2]float64{}, rb.bd)
	case css.ContentEdge:
		r, _ = insetRect(r, [4][2]float64{}, addSides(rb.bd, rb.pd))
	}
	return r
}

// paintPageLayers paints the background of st over the rectangle whole
// of the page pg: its colour, then its layers from the bottom one up,
// each positioned in the area areaOf returns for it. A layer that blends
// with the layers or the colour beneath it blends inside one isolated
// group holding the background (CSS Compositing 1, 9.1).
//
// Chromium's print departs from the clause on the canvas: it prints the
// root's layers unblended, while its screen blends them. The clause is
// kept.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws html { background:
//     linear-gradient(90deg, #f00, #00f), #0f0; background-blend-mode:
//     multiply } black on screen and as the unblended gradient in print.
func (e *engine) paintPageLayers(pg *typeset.Page, st *css.Style, whole typeset.Rect, areaOf func(*css.BackgroundLayer) typeset.Rect) {
	modes := layerBlends(st)
	var out []typeset.Fragment
	if c, ok := colorOf(st.BackgroundColor); ok {
		out = append(out, &typeset.Path{Ops: rectOps(whole), Fill: &typeset.Fill{Color: c}})
	}
	for i := st.BackgroundLayerCount() - 1; i >= 0; i-- {
		l := st.BackgroundLayer(i)
		if !l.HasImage() {
			continue
		}
		blend := typeset.BlendNormal
		if modes != nil {
			blend = modes[i]
		}
		if g := e.pageLayer(&l, areaOf(&l), whole, blend); g != nil {
			out = append(out, g)
		}
	}
	if modes != nil && len(out) > 0 {
		out = []typeset.Fragment{&typeset.Group{Transform: typeset.Identity, Opacity: 1, Transparency: &typeset.TransparencyGroup{Isolated: true}, Content: out}}
	}
	pg.Content = append(pg.Content, out...)
}

// pageLayer returns the group painting the image or gradient of the
// background layer l over the rectangle whole, positioned in area and
// composited under blend; nil when it paints nothing.
func (e *engine) pageLayer(l *css.BackgroundLayer, area, whole typeset.Rect, blend typeset.BlendMode) *typeset.Group {
	g := &typeset.Group{Transform: typeset.Identity, Opacity: 1, Blend: blend, Clip: &typeset.Path{Ops: rectOps(whole), Fill: &typeset.Fill{}}}
	switch {
	case l.Gradient != nil:
		for _, pa := range e.gradientTiles(l, area, whole, -1) {
			g.Content = append(g.Content, pa)
		}
	case l.Image != "":
		pic := e.picture(l.Image, -1)
		if pic == nil {
			return nil
		}
		// A vector picture or a gradient draws its own fragments
		// ([Picture.Vector], [Picture.Gradient]).
		for _, t := range e.tiles(l, pic, area, whole, -1) {
			if f := e.pictureFrag(pic, t, nil); f != nil {
				g.Content = append(g.Content, f)
			}
		}
	}
	if len(g.Content) == 0 {
		return nil
	}
	if blend != typeset.BlendNormal && !oneObject(g.Content) {
		g.Transparency = &typeset.TransparencyGroup{Isolated: true}
	}
	return g
}

// paintPageBackground paints the page box's own background on pg, under
// the canvas (CSS Page 3, page backgrounds and painting order): its colour
// over the whole page, its layers positioned in the page box's area, the
// page inside its margins, which has no border or padding. A root
// element that generates no box leaves the page blank, background
// included, as browsers print it.
//
// # Corpus evidence
//
//   - wpt css/css-page/root-element-display-none-print.html: the page of a
//     root of display: none matches a blank reference, page background
//     included.
func (e *engine) paintPageBackground(pg *typeset.Page, pb PageBox) {
	st := pb.Background
	if st == nil || (e.rootBox != nil && e.rootBox.node != nil && e.rootBox.st.Display == css.DisplayNone) {
		return
	}
	whole := typeset.Rect{Width: pg.Width, Height: pg.Height}
	w, h := areaOf(pb)
	area := typeset.Rect{X: pb.Bleed + pb.Margin[css.Left], Y: pb.Bleed + pb.Margin[css.Top], Width: w, Height: h}
	if in := pb.BackgroundInset; in != nil {
		area = typeset.Rect{X: pb.Bleed + in[css.Left], Y: pb.Bleed + in[css.Top], Width: pb.Width - in[css.Left] - in[css.Right], Height: pb.Height - in[css.Top] - in[css.Bottom]}
		if !numeric.Positive(area.Width) || !numeric.Positive(area.Height) {
			return
		}
		whole = area
	}
	e.paintPageLayers(pg, st, whole, func(l *css.BackgroundLayer) typeset.Rect {
		if l.Attachment == css.AttachFixed {
			// A fixed background is positioned in the viewport, which on
			// paper is the page box (CSS Backgrounds 3, 3.5; CSS Page 3,
			// 3.3).
			return typeset.Rect{X: pb.Bleed, Y: pb.Bleed, Width: pb.Width, Height: pb.Height}
		}
		return area
	})
}

// dest converts a flow position to a destination, on the paper of a
// turned flow.
func (e *engine) dest(x, y float64) typeset.Dest {
	d := e.flowDest(x, y)
	if turn := e.pageTurn(d.Page - 1); turn != css.HorizontalTB {
		d.X, d.Y = turnPoint(e.box(d.Page-1), turn, d.X, d.Y)
	}
	return d
}

// flowDest converts a flow position to a destination on the sheet the
// flow is laid out on.
func (e *engine) flowDest(x, y float64) typeset.Dest {
	p := e.pageOf(y)
	pb := e.box(p)
	return typeset.Dest{Page: p + 1, X: pb.Bleed + pb.Margin[css.Left] + x, Y: pb.Bleed + pb.Margin[css.Top] + y - e.pageTop(p) + e.pageAlignShift(p)}
}

// anchors returns where the first box of every node with an ID landed, in
// tree order, for a document of n pages.
func (e *engine) anchors(rb *box, n int) map[string]typeset.Dest {
	out := map[string]typeset.Dest{}
	var walk func(*box)
	walk = func(b *box) {
		if b.id != "" {
			if _, ok := out[b.id]; !ok {
				x, y, ok := b.anchorX, b.anchorY, b.anchorSet
				if !ok && b.laidOut && b.kind != kindInline && b.kind != kindText && b.kind != kindBreak {
					x, y, ok = b.x, b.y, true
				}
				if ok {
					x, y = toFlow(b, x, y)
					d := e.dest(clamp(x), max(clamp(y), 0))
					if b.elem != e.root {
						// The root is no destination worth naming, and a
						// converter that merges several layouts drops it.
						d.Elem = b.elem
					}
					if d.Page <= n {
						out[b.id] = d
					}
				}
			}
		}
		for _, k := range b.kids {
			walk(k)
		}
	}
	walk(rb)
	e.noteAnchors(out, n)
	return out
}

// links adds the link regions to the pages of res, cut at the page cuts,
// internal targets resolved against res.Anchors.
func (e *engine) links(res *Result, links []pendingLink, used map[*typeset.StructElem]bool) {
	for _, pl := range links {
		if pl.lk.comment != nil {
			e.commentRegion(res, pl, used)
			continue
		}
		l, ok := e.resolveLink(pl)
		if !ok {
			continue
		}
		r := pl.rect
		p0, p1 := e.pageOf(max(r.Y, 0)), e.pageOf(max(r.Y+r.Height-1e-3, 0))
		for p := p0; p <= p1 && p < len(res.Pages); p++ {
			rect, ok := e.pageRect(p, r)
			if !ok {
				continue
			}
			l.Rect = rect
			if l.Parent != nil {
				used[l.Parent] = true
			}
			res.Pages[p].Links = append(res.Pages[p].Links, l)
		}
	}
	e.noteLinks(res, used)
}

// pageRect returns the part of r, a region in flow coordinates, on page
// p, in page coordinates: false when r does not reach the page.
func (e *engine) pageRect(p int, r typeset.Rect) (typeset.Rect, bool) {
	top := e.pageTop(p)
	pb := e.box(p)
	y0, y1 := max(r.Y, top), min(r.Y+r.Height, top+e.sliceH(p))
	if y1 <= y0 {
		return typeset.Rect{}, false
	}
	rect := typeset.Rect{X: pb.Bleed + pb.Margin[css.Left] + r.X, Y: pb.Bleed + pb.Margin[css.Top] + y0 - top + e.pageAlignShift(p), Width: r.Width, Height: y1 - y0}
	if turn := e.pageTurn(p); turn != css.HorizontalTB {
		rect = turnRect(pb, turn, rect)
	}
	return rect, true
}

// resolveLink returns the link of the region pl, its rectangle unset, its
// internal target resolved against the anchors e.anchors found; false for
// an empty region or a target no element names, which it warns about.
//
// Under [Options.BrowserRules] the fragment selects the part of the
// document the HTML Standard says it does (7.4.6.4, "select the indicated
// part"): the element with that ID, else the top of the document for the
// empty fragment and for one that reads "top" in any ASCII case. The top
// of the document is the top left corner of its first page, with no
// structure element: no element is the document's top. Off, a link names
// an element or nothing.
//
// A link of a frame's document to a place the frame shows goes to that
// place on the page ([frameTarget]).
//
// # Corpus evidence
//
//   - litho/html color-scheme: Chromium links "#top", which no element of
//     the page carries, to [page 1 /XYZ 0 841.92 0], the paper's corner.
//   - probe, html: Chromium sends "#", "#top", "#TOP" and "#Top" from page
//     2 to [page 1 /XYZ 0 792 0] and writes no link for "#missing"; with an
//     element of ID "TOP" on page 2, "#TOP" goes to the element and "#top"
//     to the corner of page 1; an anchor of name "top" takes "#top".
func (e *engine) resolveLink(pl pendingLink) (typeset.Link, bool) {
	r := pl.rect
	if !numeric.Positive(r.Width) || !numeric.Positive(r.Height) {
		return typeset.Link{}, false
	}
	href := pl.lk.href
	if to := pl.lk.to; to != nil {
		d := e.dest(clamp(to.X), max(clamp(to.Y), 0))
		d.Elem = pl.lk.toElem
		return typeset.Link{Dest: &d, Parent: pl.lk.elem, Contents: pl.lk.describe()}, true
	}
	if strings.HasPrefix(href, "#") && e.opts.OuterFragments {
		return typeset.Link{URI: href, Parent: pl.lk.elem, Contents: pl.lk.describe()}, true
	}
	if id, ok := strings.CutPrefix(href, "#"); ok {
		var d typeset.Dest
		found := false
		if id != "" {
			if d, found = e.anchorsFound[id]; !found {
				d, found = e.opts.Targets[id]
			}
		}
		if !found && e.opts.BrowserRules && (id == "" || strings.EqualFold(id, "top")) {
			d, found = typeset.Dest{Page: 1}, true
		}
		if !found {
			// The text prints; the target the link names is not in the
			// source either, so nothing of the source is missing.
			e.warnOnce(warn.LinkUnresolved, warn.Approximated, fmt.Sprintf("link to %q left out: no element has that ID", warn.ShownURL(href)), r.Y)
			return typeset.Link{}, false
		}
		return typeset.Link{Dest: &d, Parent: pl.lk.elem, Contents: pl.lk.describe()}, true
	}
	return typeset.Link{URI: href, Parent: pl.lk.elem, Contents: pl.lk.describe()}, true
}

// dropPrunedDests clears the element of every anchor and link destination
// of res that [typeset.PruneTree] dropped from the tree under root: the destination keeps
// its page position alone.
func dropPrunedDests(root *typeset.StructElem, res *Result) {
	kept := map[*typeset.StructElem]bool{}
	stack := []*typeset.StructElem{root}
	for len(stack) > 0 {
		el := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		kept[el] = true
		stack = append(stack, el.Kids...)
	}
	for id, d := range res.Anchors {
		if d.Elem != nil && !kept[d.Elem] {
			d.Elem = nil
			res.Anchors[id] = d
		}
	}
	for _, pg := range res.Pages {
		for i, l := range pg.Links {
			if l.Dest != nil && l.Dest.Elem != nil && !kept[l.Dest.Elem] {
				d := *l.Dest
				d.Elem = nil
				pg.Links[i].Dest = &d
			}
		}
	}
}

// layoutFlow lays the tree rooted at root out on pages whose first is first,
// the rectangles of seeds kept clear as the wrapped boxes of the previous
// pass ask (framewrap.go), the links of chains painting what chains
// holds for them (chain.go), its flow turned onto the paper when turn is
// vertical (turn.go), and returns the engine and the root box.
func layoutFlow(ctx context.Context, root *Node, fonts *text.Fonts, opts Options, first PageBox, seeds []wrapSeed, chains map[*Node]*chainLink, turn css.WritingMode) (*engine, *box, error) {
	areaW, areaH := areaOf(first)
	e := newEngine(ctx, fonts, opts, areaW, areaH)
	// A pass that fails gives back what its engine charged: the caller
	// keeps no engine to release.
	fail := func(err error) (*engine, *box, error) {
		e.release()
		return nil, nil, err
	}
	e.turn = turn
	e.wraps, e.chains = seeds, chains
	for _, s := range seeds {
		if s.node != nil {
			if e.frozen == nil {
				e.frozen = map[*Node]wrapSeed{}
			}
			e.frozen[s.node] = s
		}
	}
	e.geom.init(e, first)
	e.rtlRoot = root.Style != nil && root.Style.Direction == css.RTL
	rb := e.generate(root)
	if e.err != nil {
		return fail(e.err)
	}
	e.anonymize(rb)
	if e.foot != nil && !e.geom.varies() {
		// Footnote areas shorten the slices of the flow the pages show.
		e.geom = geometry{}
		e.geom.init(e, first)
	}
	if name := pageStart(rb); name != "" {
		// The first page's type is the root's start page value (CSS Page
		// 3, 4.1): its box, and the flow's width, follow it.
		e.mark(0, name, false, nil)
		if opts.PageFor != nil {
			first = opts.PageFor(e.infoOf(0))
			if err := checkPage(first, e.opts.FittedLimit); err != nil {
				return fail(err)
			}
			e.pageW, e.pageH = areaOf(first)
			e.geom = geometry{}
			e.geom.init(e, first)
		}
	}
	e.rootBox = rb
	e.layoutRoot(rb)
	e.layoutPositioned(rb)
	e.finishNotes(rb.y + rb.borderH())
	if e.err != nil {
		return fail(e.err)
	}
	return e, rb, nil
}

// memoPages returns at, asked once per index.
func memoPages(at func(int) PageBox) func(int) PageBox {
	seen := map[int]PageBox{}
	return func(i int) PageBox {
		if pb, ok := seen[i]; ok {
			return pb
		}
		pb := at(i)
		seen[i] = pb
		return pb
	}
}
