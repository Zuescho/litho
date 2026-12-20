package layout

import (
	"cmp"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// ditem is one node of the display list, in flow coordinates: a fragment,
// or a group of them under an opacity or a clip. A document paints one
// leaf per fragment, tens of thousands, held until the layout returns: a
// leaf holds no more than its place in the list, and a group's effects
// live in fx, allocated only for a group that has some.
type ditem struct {
	frag typeset.Fragment
	// y0 and y1 are the flow extent of the fragment; page, when not
	// negative, is the one page it paints on, else it paints on every page
	// it overlaps.
	y0, y1 float64
	page   int
	group  bool
	kids   []*ditem
	// fx holds the group's effects, nil for a leaf and for a group that
	// draws its content as it is: opacity 1, no clip, transform, blend,
	// mask or filter, not fixed.
	fx *groupFx
}

// noEffects is what a group with no [groupFx] draws with.
var noEffects = groupFx{opacity: 1}

// effects returns the group's effects, [noEffects] for a group without
// any; the caller reads the copy and writes through [ditem.setEffects].
func (d *ditem) effects() groupFx {
	if d.fx == nil {
		return noEffects
	}
	return *d.fx
}

// setEffects returns the group's effects to write, allocating them at
// [noEffects] for a group that had none.
func (d *ditem) setEffects() *groupFx {
	if d.fx == nil {
		fx := noEffects
		d.fx = &fx
	}
	return d.fx
}

// fixedGroup reports the group of a fixed box.
func (d *ditem) fixedGroup() bool {
	return d.fx != nil && d.fx.fixed
}

// groupFx is what a display list group draws its content through. Its
// flags come last, where they share one word.
type groupFx struct {
	// opacity, clip and transform are the group's, in flow coordinates;
	// transform is nil for none.
	opacity   float64
	clip      *typeset.Path
	transform *typeset.Matrix
	// mask is the soft mask of the group, nil for none.
	mask *typeset.SoftMask
	// filter is the filter list the group's content is drawn through as
	// one image, nil for none, box its element's border box.
	filter []css.Filter
	box    typeset.Rect
	// backdrop is the backdrop filter drawn under the group's content,
	// nil for none.
	backdrop *backdropFx
	// zoom is how much the groups around a filter group enlarge its
	// content on the page, 1 for none: its image is drawn that much finer.
	zoom float64
	// blend is the group's blend mode, isolate whether its content is an
	// isolated transparency group whatever it paints.
	blend   typeset.BlendMode
	isolate bool
	// flow reports, for a filter group, that no group around it moves it,
	// so its content is in flow coordinates.
	flow bool
	// fixed reports the group of a fixed box: its content is in the
	// coordinates of the first page and paints on every page (CSS 2.1,
	// 9.6.1), from the page from on: a fixed box anchored to the flow is
	// drawn from its anchor's page ([engine.anchorRect]), at most
	// maxFixedFrom. Its transform, when set, maps the engine's frame onto
	// the turned flow the box is laid out in, along which its copies move
	// from page to page.
	fixed bool
	// shift reports the group of a relatively positioned box in columns:
	// transform is its offset, which moves each of its fragments after
	// the columns cut it, so the cut clips them inside it.
	shift bool
	// root reports the innermost group of an element that forms a
	// Backdrop Root (Filter Effects 2, 3).
	root bool
	from uint16
}

// maxFixedFrom bounds the page a fixed box anchored to the flow is drawn
// from, which [groupFx] holds in 16 bits to stay in its size class. A
// box anchored past it is drawn from that page on, the pages before it
// keeping it too. Size guard, not spec-mandated: it lies past the default
// page cap of a conversion, and a document of that many pages anchoring a
// fixed box so far is not one real pages make.
const maxFixedFrom = math.MaxUint16

// openClip is a clip group open in the painter, for an overflow: hidden
// box.
type openClip struct {
	box  *box
	item *ditem
}

// frame is the painter state of one stacking context.
type frame struct {
	container *ditem
	open      []openClip
	root      *box
	// columns reports the frame of a column set of root, a multi-column
	// container: root's own clip applies outside, to the columns. set is
	// that column set.
	columns bool
	set     *colSet
	// escaped are the positioned boxes painted inside the column set
	// whose containing block lies outside root: root paints them outside
	// its columns.
	escaped []*box
	// dx and dy are the relative offset the column set paints at.
	dx, dy float64
}

// pendingLink is a link region in flow coordinates.
type pendingLink struct {
	lk   *link
	rect typeset.Rect
}

// painter turns the laid-out box tree into a display list in the painting
// order of CSS 2.1, Appendix E. It lives for one [engine.paint] call.
type painter struct {
	e      *engine
	top    *ditem
	frames []*frame
	links  []pendingLink
	// mono is the page a monolithic box being painted lands on, -1 for
	// none.
	mono int
	// dx and dy are the relative positioning offset in force (CSS 2.1,
	// 9.4.3).
	dx, dy float64
	// canvas is the box whose background paints the canvas.
	canvas *box
	// viewport is the box whose overflow applies to the viewport instead
	// of itself, nil for none.
	viewport *box
	// artifact reports a repeated table header or footer being painted:
	// its fragments hang from no structure element.
	artifact bool
	// capture, when not nil, collects the fragments emit would add to the
	// display list instead: a blurred text shadow draws its decorations'
	// copies into its bitmap.
	capture *[]typeset.Fragment
	// into, when not nil, is the group the borders being painted go
	// into instead of the box's own container: the clip that keeps a
	// fieldset's border from behind its legend.
	into *ditem
	// cuts reports, for each item of the line being painted, inline box
	// fragments that paint before it, nil for none: a decoration line
	// spanning several runs does not cross them (decoRun).
	cuts []bool
	// joinLine is the line whose joined Office underlines joins holds,
	// by glyph run ([painter.officeUnderline]).
	joinLine *lineBox
	joins    map[*lineItem]officeJoin
	// effectPixels counts the pixels of the Office text effects and the
	// blurred shadows drawn, against effect.MaxPagePixels.
	effectPixels effect.Page
	// crops caches the parts of raster images border images cut out.
	crops map[cropKey]*typeset.ImageSource
	// inTurn counts the units of turned flows being painted
	// ([painter.turnedUnit]).
	inTurn int
	// strip is the inline box fragment being painted, laid on the strip
	// of all its fragments for its border image; nil for none.
	strip *imageStrip
	// broken holds the leaders whose word break is painted
	// ([painter.leaderBreak]).
	broken map[*box]bool
	// inLine reports a line box being painted, lineOrder the place in
	// document order of the content it paints, its atomic inlines' and
	// their lines' included (see [painter.orderOf]).
	inLine    bool
	lineOrder int
	// only is the inline element of a group effect whose content the
	// line painter paints alone, nil for the content of no such element
	// ([painter.inlineUnit]). leads maps each such element to its first
	// inline box, which paints it.
	only  *box
	leads map[*Node]*box
	// maskRef is the inline box fragment whose mask layers are being
	// drawn ([painter.inlineMask]), nil for a box's own boxes.
	maskRef *maskRef
}

// paint returns the display list of the box tree rooted at root.
func (e *engine) paint(root *box) (*ditem, []pendingLink, *box) {
	p := &painter{e: e, top: &ditem{group: true}, mono: -1}
	p.frames = []*frame{{container: p.top, root: root}}
	p.canvas = canvasBox(root)
	p.viewport = viewportBox(root)
	p.context(root)
	return p.top, p.links, p.canvas
}

// canvasBox returns the box whose background paints the canvas (CSS 2.1,
// 14.2; CSS Backgrounds 3, 2.11.2): the root's, or for a root without one,
// its first child element's, which is the body of an HTML document, unless
// either has paint containment. A root that generates no box paints none.
func canvasBox(root *box) *box {
	if root.node != nil && root.st.Display == css.DisplayNone {
		return nil
	}
	kids := root.kids
	if root.tpart == partWrapper && root.tdata != nil {
		// A root table's background is on its table box, the wrapper
		// taking none (CSS 2.1, 17.4), and its first child element sits
		// in the anonymous row, row group and cell boxes around it
		// (17.2.1).
		t := root.tdata.table
		if hasBackground(t.st) {
			return t
		}
		if t.st.Contain&css.ContainPaint != 0 {
			return nil
		}
		kids = t.kids
		for n := 0; len(kids) > 0 && kids[0].anon && kids[0].tpart != partNone && n < maxTreeDepth; n++ {
			kids = kids[0].kids
		}
	}
	if hasBackground(root.st) {
		return root
	}
	if root.st.Contain&css.ContainPaint != 0 {
		return nil
	}
	for _, k := range kids {
		if k.anon || k.node == nil || k.inline || k.float != css.FloatNone {
			continue
		}
		if hasBackground(k.st) && k.st.Contain&css.ContainPaint == 0 {
			return k
		}
		break
	}
	return nil
}

// viewportBox returns the box whose overflow applies to the viewport
// (CSS Overflow 3, 3.3): the root's when it is not visible, else the first
// child element's, the body of an HTML document. That box does not clip
// its own content; the page area does.
func viewportBox(root *box) *box {
	if root.st.Overflow != css.OverflowVisible {
		return root
	}
	for _, k := range root.kids {
		if k.anon || k.node == nil || k.inline || k.float != css.FloatNone || k.abs {
			continue
		}
		if k.st.Overflow != css.OverflowVisible {
			return k
		}
		break
	}
	return nil
}

// clips reports whether the block a clips its content to its padding
// box: overflow hidden, unless its overflow went to the viewport (CSS
// 2.1, 11.1.1).
func (p *painter) clips(a *box) bool {
	return a.kind == kindBlock && a.parent != nil && (a.st.Overflow == css.OverflowHidden || a.clipExact) && a != p.viewport || clipsRect(a)
}

// hasBackground reports a style that paints a background.
func hasBackground(st *css.Style) bool {
	return st.BackgroundColor.A > 0 || st.HasBackgroundImage()
}

// cur returns the current frame.
func (p *painter) cur() *frame { return p.frames[len(p.frames)-1] }

// columnFrame returns the frame of the innermost column set being painted,
// nil outside columns.
func (p *painter) columnFrame() *frame {
	for _, f := range slices.Backward(p.frames) {
		if f.columns {
			return f
		}
	}
	return nil
}

// inColumns reports painting inside a column set, whose display list the
// columns cut by the extent of its items.
func (p *painter) inColumns() bool {
	for _, f := range p.frames {
		if f.columns {
			return true
		}
	}
	return false
}

// chain returns the overflow: hidden boxes that clip a fragment of b in the
// current stacking context, outermost first; content reports a fragment of
// b's content, which b's own clip covers.
func (p *painter) chain(b *box, content bool) []*box {
	root := p.cur().root
	if !content && b == root {
		return nil
	}
	var out []*box
	start := b
	if !content && b != nil {
		start = b.parent
		if b.abs {
			// An overflow clip applies to the descendants whose containing
			// block is the box or lies inside it (CSS 2.1, 11.1.1).
			out = rectClipsBetween(out, b.parent, b.cbBox, root)
			start = b.cbBox
		}
	}
	for a := start; a != nil; {
		if p.clips(a) && (a != root || !p.cur().columns) {
			out = append(out, a)
		}
		if a == root {
			break
		}
		if a.abs {
			out = rectClipsBetween(out, a.parent, a.cbBox, root)
			a = a.cbBox
		} else {
			a = a.parent
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// rectClipsBetween appends to out the boxes that clip clips among the
// ancestors of an absolutely positioned box its containing block cb
// skips, innermost first: from its parent, from, up to cb, cb and root
// excluded. Unlike an overflow
// clip, clip cuts every descendant of its box, fixed ones included, as
// clip-path does (CSS Masking 1, 6.1). The walk stops at root, the
// stacking context's, when cb lies above it, as the initial containing
// block of a fixed box does.
//
// # Corpus evidence
//
//   - wpt: css-masking/clip/clip-fixed-pos-transform-descendant-001.
//   - probe, html: Chromium 156 cuts a fixed box, and an absolute box
//     inside a static child, at the clip: rect() of an absolute ancestor,
//     and does not cut a fixed box at an absolute ancestor's overflow:
//     hidden.
func rectClipsBetween(out []*box, from, cb, root *box) []*box {
	for c := from; c != cb && c != nil && c != root; c = c.parent {
		if clipsRect(c) {
			out = append(out, c)
		}
	}
	return out
}

// sync opens and closes clip groups so the current container clips as
// chain asks, and returns that container.
func (p *painter) sync(chain []*box) *ditem {
	f := p.cur()
	k := 0
	for k < len(f.open) && k < len(chain) && f.open[k].box == chain[k] {
		k++
	}
	f.open = f.open[:k]
	for _, b := range chain[k:] {
		parent := f.container
		if len(f.open) > 0 {
			parent = f.open[len(f.open)-1].item
		}
		g := &ditem{group: true, fx: &groupFx{opacity: 1, clip: p.clipPath(b)}}
		if b.inColumn() {
			// The positioned boxes a monolithic box in columns clips move
			// to its column with it, inside its clip.
			ay, oy := ancestorOffsetY(b)
			g.page, g.y0 = pageMono, b.y+ay+oy+b.colPin()
		}
		parent.kids = append(parent.kids, g)
		f.open = append(f.open, openClip{box: b, item: g})
	}
	if len(f.open) > 0 {
		return f.open[len(f.open)-1].item
	}
	return f.container
}

// clipPath returns the padding box of b, its inner radii rounding it, the
// clip overflow: hidden applies (CSS 2.1, 11.1.1; CSS Backgrounds 3, 5.3).
// A box that clips both axes without being a scroll container clips at
// the edge and past it by the margin its overflow-clip-margin names, the
// corners rounded by the edge's radii grown by that margin (CSS Overflow
// 4, 3.2); a scroll container clips at its padding box whatever the
// margin names (CSS Overflow 3, 3.2: the property has no effect on
// overflow hidden or scroll). A box that clips one axis alone clips it at
// its padding box, square (CSS Overflow 3, 3.1.2), and leaves the other
// open.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 clips a box of
//     overflow-x: clip or overflow-y: clip at its padding box in that
//     axis alone, square under a border radius, and ignores its
//     overflow-clip-margin, on screen and in print; it ignores the
//     margin, content-box included, under overflow: hidden, and applies
//     it under overflow: clip, rounded.
func (p *painter) clipPath(b *box) *typeset.Path {
	// The clip stays where b's own relative offsets put it, whichever
	// relatively positioned descendant asks for it.
	ax, ay := ancestorOffset(b)
	ox, oy := offset(b)
	r := typeset.Rect{X: b.x + ax + ox, Y: b.y + ay + oy, Width: b.borderW(), Height: b.borderH()}
	if clipsRect(b) {
		c := clipRectOf(b, r)
		if b.st.Overflow == css.OverflowHidden {
			// One clip a box: where overflow and clip both apply, the
			// clip keeps within the border box, its corners square.
			c, _ = intersect(c, r) // an empty intersection clips everything, which the empty rectangle does
		}
		return &typeset.Path{Ops: rectOps(c), Fill: &typeset.Fill{}}
	}
	cx, cy := b.st.ClipsX(), b.st.ClipsY()
	if b.clipOpen && !cx && !cy {
		// An exact row's cell of css.Office.ExactOpenSides clips
		// vertically alone.
		cy = true
	}
	if cx != cy {
		pr, _ := insetRect(r, [4][2]float64{}, b.bd)
		// The open axis reaches past everything the layout placed: a
		// PDF clip is a bounded path.
		reach := float64(float64(p.e.seenPage+2) * (p.e.pageW + p.e.pageH))
		if cx {
			pr.Y, pr.Height = pr.Y-reach, pr.Height+float64(2*reach)
		} else {
			pr.X, pr.Width = pr.X-reach, pr.Width+float64(2*reach)
		}
		return &typeset.Path{Ops: rectOps(pr), Fill: &typeset.Fill{}}
	}
	radii := radiiOf(b, r.Width, r.Height)
	cm := b.st.OverflowClipMargin
	if !b.st.ClipOnly() {
		cm = css.ClipMargin{}
	}
	pr, pradii := r, radii
	switch cm.Box {
	case css.ClipPaddingBox:
		pr, pradii = insetRect(r, radii, b.bd)
	case css.ClipContentBox, css.ClipContentTopBottom:
		var d [4]float64
		for i := range d {
			d[i] = b.bd[i] + b.pd[i]
		}
		if cm.Box == css.ClipContentTopBottom {
			d[css.Left], d[css.Right] = b.bd[css.Left], b.bd[css.Right]
		}
		pr, pradii = insetRect(r, radii, d)
	case css.ClipBorderBox:
	}
	if m := cm.Margin; m > 0 {
		pr = typeset.Rect{X: pr.X - m, Y: pr.Y - m, Width: pr.Width + 2*m, Height: pr.Height + 2*m}
		for c := range pradii {
			if pradii[c] != [2]float64{} {
				pradii[c] = [2]float64{pradii[c][0] + m, pradii[c][1] + m}
			}
		}
	}
	return &typeset.Path{Ops: roundedRect(pr, pradii), Fill: &typeset.Fill{Rule: typeset.NonZero}}
}

// emit adds a fragment of box b to the display list. content reports a
// fragment of b's content, which b's own clip covers.
func (p *painter) emit(b *box, content bool, frag typeset.Fragment, y0, y1 float64, page int) {
	if p.capture != nil {
		*p.capture = append(*p.capture, frag)
		return
	}
	frag = ordered(frag, p.orderOf(b), 0)
	c := p.holder(b, content)
	if p.mono >= 0 {
		page = p.mono
	}
	if l := leaderAncestor(b); l != nil && !p.artifact {
		if t, ok := frag.(*typeset.Text); ok {
			p.leaderBreak(l, t, c, y0, y1, page)
		}
	}
	if p.artifact || inLeader(b) {
		frag = cloneFragment(frag)
		switch v := frag.(type) {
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
	d := &ditem{frag: frag, y0: y0, y1: y1, page: page}
	c.kids = append(c.kids, d)
	p.e.chargeEmitted(d)
}

// holder returns the container a fragment of box b goes into: the group
// [painter.into] names, else b's container under the clips that apply to
// it. content reports a fragment of b's content, which b's own clip
// covers.
func (p *painter) holder(b *box, content bool) *ditem {
	if p.into != nil {
		return p.into
	}
	return p.sync(p.chain(b, content))
}

// orderOf returns the place in document order of what b paints: the
// place of the first box of the line being painted, in document order,
// for all the content of that line, so that the order of a line's
// content as bidirectional text draws it (Unicode Bidirectional
// Algorithm, L2) is kept; else b's own.
func (p *painter) orderOf(b *box) int {
	if p.inLine {
		return p.lineOrder
	}
	return b.seq
}

// own sets the Order of c, the painter's own copy of a run of box b that
// it emits once, to what [ordered] would set it to, so that the display
// list keeps c rather than a second copy.
func (p *painter) own(c *typeset.Text, b *box) {
	if p.capture == nil && c.Parent != nil {
		c.Order = p.orderOf(b)
	}
}

// ordered returns frag with the Order of its fragments that hang from a
// structure element set to seq, the place of what paints it in document
// order ([painter.orderOf]), copied where it changes: a float, a
// positioned box and the content of a stacking context paint out of
// document order (CSS 2.1, Appendix E), and the structure tree reads an
// element's content in document order, the logical order (ISO 32000-1,
// 14.8.2.3.1). depth is the group nesting walked so far, bounded by
// [MaxVectorDepth].
func ordered(frag typeset.Fragment, seq, depth int) typeset.Fragment {
	switch v := frag.(type) {
	case *typeset.Text:
		if v.Parent != nil && v.Order != seq {
			c := *v
			c.Order = seq
			return &c
		}
	case *typeset.Image:
		if v.Parent != nil && v.Order != seq {
			c := *v
			c.Order = seq
			return &c
		}
	case *typeset.Path:
		if v.Parent != nil && v.Order != seq {
			c := *v
			c.Order = seq
			return &c
		}
	case *typeset.Group:
		if depth >= MaxVectorDepth {
			return frag
		}
		var content []typeset.Fragment
		for i, k := range v.Content {
			o := ordered(k, seq, depth+1)
			if o != k && content == nil {
				content = slices.Clone(v.Content)
			}
			if content != nil {
				content[i] = o
			}
		}
		if content != nil {
			c := *v
			c.Content = content
			return &c
		}
	}
	return frag
}

// orderOwned sets on frag, in place, the Order [ordered] sets on a copy,
// where frag and every fragment ordered reaches in it were made for one
// placement alone: a picture's fragments [engine.pictureFrag] returns,
// which [adopt] copied to hang them from their element. A second copy
// would double what a picture of many leaves holds, unaccounted.
func orderOwned(frag typeset.Fragment, seq, depth int) {
	switch v := frag.(type) {
	case *typeset.Text:
		if v.Parent != nil {
			v.Order = seq
		}
	case *typeset.Image:
		if v.Parent != nil {
			v.Order = seq
		}
	case *typeset.Path:
		if v.Parent != nil {
			v.Order = seq
		}
	case *typeset.Group:
		if depth >= MaxVectorDepth {
			return
		}
		for _, k := range v.Content {
			orderOwned(k, seq, depth+1)
		}
	}
}

// borderRect returns b's border box with the relative offset in force.
func (p *painter) borderRect(b *box) typeset.Rect {
	return typeset.Rect{X: b.x + p.dx, Y: b.y + p.dy, Width: b.borderW(), Height: b.borderH()}
}

// offset returns the relative positioning offset of b (CSS 2.1, 9.4.3),
// with that of the inline boxes it was split out of (CSS 2.1, 9.2.1.1: the
// translation of such an inline box also affects the block-level box it
// contains).
func offset(b *box) (float64, float64) {
	dx, dy := ownOffset(b)
	if b.host != nil {
		hx, hy := inlineOffset(b.host)
		dx, dy = dx+hx, dy+hy
	}
	return dx, dy
}

// ownOffset returns the relative positioning offset of b's own style. A
// row group, a row or a cell moves within its table, with the cells that
// originate in it; a column or a column group, to which position does not
// apply, does not move (CSS Position 3, 3.3).
func ownOffset(b *box) (float64, float64) {
	if b.st.Position == css.Sticky {
		return b.sticky()
	}
	if b.st.Position != css.Relative || b.kind == kindText || b.kind == kindBreak || b.tpart == partColumn || b.tpart == partColGroup {
		return 0, 0
	}
	cbw, cbh := 0.0, 0.0
	cb := relContainer(b)
	if cb != nil {
		cbw, cbh = cb.w, cb.h
	}
	top, bottom := b.st.Top, b.st.Bottom
	if !b.tpart.internal() && cb != nil && contentHeight(cb) {
		if top.HasPercent() {
			top = css.Dimension{}
		}
		if bottom.HasPercent() {
			bottom = css.Dimension{}
		}
	}
	if b.tpart.internal() {
		// A table part's percentage top or bottom resolves against the
		// height its parent specifies, not the one its rows give it, and
		// behaves as auto when the parent specifies none, as Chromium
		// lays it out; CSS Position 3, 3.1 resolves it against the
		// containing block's height.
		if b.parent != nil && b.parent.st.Height.Kind == css.Points {
			cbh = b.parent.st.Height.Value
		} else {
			if top.HasPercent() {
				top = css.Dimension{}
			}
			if bottom.HasPercent() {
				bottom = css.Dimension{}
			}
		}
	}
	dx, dy := 0.0, 0.0
	// With both insets of an axis set, the end one is ignored (CSS
	// Position 3, 3.1; CSS 2.1, 9.4.3): bottom in the block axis, and in
	// the inline axis right in a right-to-left containing block. A turned
	// flow is laid out with its block start on top and its line-left,
	// the inline start of a left-to-right line, on the left
	// ([engine.turnedStyle]), so the same rule holds in a vertical writing
	// mode: there the physical top and bottom insets are the ones this
	// frame calls left and right.
	rightWins := b.st.Right.Kind != css.Auto && cb != nil && cb.st.Direction == css.RTL
	switch {
	case b.st.Left.Kind != css.Auto && !rightWins:
		dx = resolve(b.st.Left, cbw)
	case b.st.Right.Kind != css.Auto:
		dx = -resolve(b.st.Right, cbw)
	}
	switch {
	case top.Kind != css.Auto:
		dy = resolve(top, cbh)
	case bottom.Kind != css.Auto:
		dy = -resolve(bottom, cbh)
	}
	return dx, dy
}

// relContainer returns the box whose content box the percentage insets
// of the relatively positioned box b resolve against: its nearest block
// container ancestor (CSS 2.1, 10.1), passing over inline boxes and over
// anonymous block boxes, which percentages ignore (9.2.1.1). A table
// part takes its parent.
func relContainer(b *box) *box {
	a := b.parent
	if b.tpart.internal() {
		return a
	}
	for a != nil && (a.anon || a.kind == kindInline) {
		a = a.parent
	}
	return a
}

// contentHeight reports a containing block cb whose height is not
// specified explicitly but depends on its content: an auto height on an
// in-flow block that no flex or grid container sizes and that is no
// table part. A percentage top or bottom of a relatively positioned box
// in it computes to auto (CSS 2.1, 9.3.2).
//
// # Corpus evidence
//
//   - wpt: css-position/position-relative-006 and -007 (top: -10000% and
//     calc(10px + 10%) in a block of min-height 100px) and -001 (top and
//     left 100% on an inline in a 100px block, with a block inside it)
//     draw as their references in Chromium 156.
func contentHeight(cb *box) bool {
	if cb.st.Height.Kind != css.Auto || cb.abs || cb.tpart != partNone || cb.kind != kindBlock {
		return false
	}
	if p := cb.parent; p != nil && (p.flex != nil || p.grid != nil) {
		return false
	}
	return !ratioSized(cb)
}

// ratioSized reports a box whose height its preferred aspect ratio gives.
func ratioSized(b *box) bool {
	r, _ := prefRatio(b)
	return r > 0
}

// ancestorOffset returns the relative positioning offsets b's position
// takes from its ancestors: those of its containing block chain, none for a
// fixed box on the page.
func ancestorOffset(b *box) (float64, float64) {
	dx, dy := 0.0, 0.0
	a := b.parent
	if b.abs {
		a = b.cbBox
	}
	for a != nil {
		ox, oy := offset(a)
		dx += ox
		dy += oy
		if a.abs {
			a = a.cbBox
		} else {
			a = a.parent
		}
	}
	return dx, dy
}

// floating paints the float, multi-column container or monolithic box f
// as one unit. A float inside relatively positioned inline boxes moves
// with them, as their descendant (CSS 2.1, 9.4.3). The positioned
// descendants of a float paint from the stacking context around it, which
// [painter.collect] lists them in (CSS 2.1, Appendix E, step 5).
func (p *painter) floating(f *box) {
	if f.parent != nil && f.parent.kind == kindInline {
		dx, dy := inlineOffset(f.parent)
		p.dx += dx
		p.dy += dy
		defer func() { p.dx -= dx; p.dy -= dy }()
	}
	p.unit(f, f.float == css.FloatNone || f.mc != nil)
}

// context paints b and its descendants as one unit: a stacking context, a
// float or an atomic inline (CSS 2.1, Appendix E), its positioned
// descendants in its own layers.
func (p *painter) context(b *box) { p.unit(b, true) }

// unit paints b and its descendants. own reports a box that paints the
// positioned descendants it holds: a positioned box with z-index auto does
// not, its stacking context lifts them (CSS 2.1, 9.9.1).
func (p *painter) unit(b *box, own bool) {
	if p.e.err != nil {
		return
	}
	dx, dy := offset(b)
	if b.kind == kindInline {
		// The line painter moves an inline box's fragments and content by
		// the offsets of the inline boxes around it: the unit starts from
		// the offsets of its block container.
		c := b.parent
		for c != nil && c.kind == kindInline {
			c = c.parent
		}
		if c != nil {
			ax, ay := ancestorOffset(c)
			ox, oy := offset(c)
			dx, dy = float64(ax+ox)-p.dx, float64(ay+oy)-p.dy
		}
	}
	udx, udy := p.dx, p.dy
	p.dx += dx
	p.dy += dy
	defer func() {
		if b.kind == kindInline {
			p.dx, p.dy = udx, udy
			return
		}
		p.dx -= dx
		p.dy -= dy
	}()
	pushed := 0
	push := func(g *ditem) {
		c := p.sync(p.chain(b, false))
		if pushed > 0 {
			c = p.cur().container
		}
		c.kids = append(c.kids, g)
		p.frames = append(p.frames, &frame{container: g, root: b})
		pushed++
	}
	defer func() { p.frames = p.frames[:len(p.frames)-pushed] }()
	if f := p.columnFrame(); f != nil && b != f.root && (p.dx != f.dx || p.dy != f.dy) {
		// Relative offsets apply to the fragments of a box after
		// fragmentation (CSS Fragmentation 3, 5.5): the box paints where
		// its column set does, and a group moves what the columns cut.
		m := typeset.Matrix{A: 1, D: 1, E: p.dx - f.dx, F: p.dy - f.dy}
		sdx, sdy := p.dx, p.dy
		p.dx, p.dy = f.dx, f.dy
		defer func() { p.dx, p.dy = sdx, sdy }()
		push(&ditem{group: true, fx: &groupFx{opacity: 1, transform: &m, shift: true}})
	}
	if b.inColumn() {
		// A monolithic or pinned box in columns moves to its column
		// whole; the positioned boxes it holds paint from its stacking
		// context.
		push(&ditem{group: true, page: pageMono, y0: b.y + p.dy + b.colPin()})
		own = own && b.isStackingContext()
	}
	if y0, y1, ok := p.turnedUnit(b); ok {
		g := &ditem{group: true, page: pageTurned}
		push(g)
		mono := p.mono
		p.inTurn++
		defer func() {
			p.inTurn--
			atExtent(g, y0, y1, mono, 0)
		}()
	}
	if b.fixed {
		savedMono := p.mono
		p.mono = -1
		defer func() { p.mono = savedMono }()
		fx := &groupFx{opacity: 1, fixed: true, from: uint16(min(max(b.anchorPage, 0), maxFixedFrom))}
		if turn, turned := frameTurn(b); turned {
			if inv, ok := invertMatrix(turn); ok {
				inv.E, inv.F = 0, 0
				fx.transform = &inv
				if t := innerTurner(b); t != nil {
					// The relative offsets of the boxes around the turned
					// flow move the flow's turn, on the page, and the
					// painter, in the flow: the box, which they do not
					// move (CSS 2.1, 9.4.3 and 10.1), takes both back.
					dx, dy := ancestorOffset(t)
					ix, iy := applyPoint(inv, dx, dy)
					sdx, sdy := p.dx, p.dy
					p.dx, p.dy = float64(p.dx+dx)-ix, float64(p.dy+dy)-iy
					defer func() { p.dx, p.dy = sdx, sdy }()
				}
			}
		}
		push(&ditem{group: true, fx: fx})
	}
	if b.pageAnchored {
		// A page-anchored box paints on its page alone, unclipped by the
		// page area: a group of one page with a transform paints up to
		// the page's edges.
		savedMono := p.mono
		p.mono = b.anchorPage
		defer func() { p.mono = savedMono }()
		id := typeset.Identity
		push(&ditem{group: true, page: b.anchorPage, fx: &groupFx{opacity: 1, transform: &id}})
	}
	m, has, visible := transformOf(b, p.borderRect(b))
	hidePlane := false
	if !visible {
		if !planeHidden(b, p.borderRect(b)) {
			return
		}
		has, hidePlane = false, true
	}
	op := 1.0
	if b.parent != nil && b.st.Opacity < 1 {
		op = min(max(clamp(b.st.Opacity), 0), 1)
		if op <= 0 {
			return
		}
	}
	blend, isolate := p.compositing(b)
	// effects reports that b pushed a group of its own effects.
	effects := false
	var bd *backdropFx
	if len(b.st.BackdropFilter) > 0 {
		if bd = p.backdropOf(b); bd != nil && blend != typeset.BlendNormal {
			// The element blends with its filtered backdrop inside the
			// group the backdrop starts, which composites with the page
			// by source-over (Filter Effects 2, 2.1).
			bd.blend, blend, isolate = blend, typeset.BlendNormal, true
		}
	}
	var clips []*typeset.Path
	var mask *typeset.SoftMask
	if b.parent != nil && b.isStackingContext() {
		var visible bool
		if clips, visible = p.clipPathOf(b); !visible {
			return
		}
		if b.kind == kindInline {
			mask = p.inlineMask(b)
		} else {
			mask = p.maskOf(b)
		}
	}
	if clipsRect(b) {
		c := clipRectOf(b, p.borderRect(b))
		if c.Width <= 0 || c.Height <= 0 {
			return
		}
		clips = append(clips, &typeset.Path{Ops: rectOps(c), Fill: &typeset.Fill{}})
	}
	if op < 1 || has || blend != typeset.BlendNormal || isolate || len(clips) > 0 || mask != nil {
		fx := &groupFx{opacity: op, blend: blend, isolate: isolate, mask: mask}
		if has {
			fx.transform = &m
		}
		if len(clips) > 0 {
			fx.clip = clips[0]
		}
		g := &ditem{group: true, fx: fx}
		push(g)
		for _, c := range clips[min(len(clips), 1):] {
			push(&ditem{group: true, fx: &groupFx{opacity: 1, clip: c}})
		}
		effects = true
	}
	if len(b.st.Filter) > 0 && b.parent != nil {
		// The filter applies to the element's rendering before its clip,
		// mask and opacity (Filter Effects 1, 6; CSS Masking 1, 4): the
		// innermost group. The root's applies to the root group, canvas
		// included ([rootGroup]).
		box := p.borderRect(b)
		if b.kind == kindInline {
			box, _ = p.inlineBounds(b) // an element on no line filters what its floats and blocks paint
		}
		p.e.filters = true
		push(&ditem{group: true, fx: &groupFx{opacity: 1, filter: b.st.Filter, box: box, flow: p.inFlow(), zoom: p.zoom()}})
		effects = true
	}
	if bd != nil {
		// The filtered backdrop is drawn inside the element's transform,
		// effects and clips, under its background (Filter Effects 2, 2.1):
		// the innermost group, which an empty mark opens so it reaches
		// every page the box does.
		bd.zoom = p.zoom()
		p.e.backdrops = true
		push(&ditem{group: true, fx: &groupFx{opacity: 1, backdrop: bd}})
		effects = true
		p.emit(b, false, &typeset.Group{}, bd.box.Y, bd.box.Y+bd.box.Height, -1)
	}
	if !effects && b.parent != nil && b.backdropRoot() && p.e.holdsBackdropFilter(b) {
		// A Backdrop Root whose effects push no group, one a
		// will-change makes, still bounds the backdrop of the backdrop
		// filters inside it (Filter Effects 2, 3): a plain group marks
		// it, in a document that has one to draw.
		push(&ditem{group: true, fx: &groupFx{opacity: 1}})
		effects = true
	}
	if effects && b.backdropRoot() {
		// The element is a Backdrop Root (Filter Effects 2, 3): what its
		// innermost group holds is the backdrop of the backdrop filters
		// inside it.
		p.cur().container.setEffects().root = true
	}
	if b.kind == kindInline {
		p.inlineUnit(b)
		return
	}
	if p.clips(b) && pushed == 0 {
		// The box's own clip is relative to the frame of its context: a
		// frame of its own keeps the chains short.
		push(&ditem{group: true})
	}
	if b.mc != nil {
		p.multicol(b)
		return
	}
	if b.tpart.internal() {
		p.tablePart(b)
		return
	}
	var blocks, floats, layers []*box
	p.collect(b, &blocks, &floats, &layers)
	var neg, zero, pos []*box
	if own {
		neg, zero, pos = p.stack(layers)
	}
	if hidePlane {
		p.planeParticipants(b, neg, zero, pos)
		return
	}
	if b == p.canvas || b.parent == nil {
		// The root's background, or the one it takes from its first
		// child, paints the canvas instead (CSS 2.1, 14.2).
		p.borders(b)
	} else {
		p.decorations(b)
	}
	p.linkBox(b)
	for _, c := range neg {
		p.lifted(c)
	}
	for _, k := range blocks {
		if p.e.err != nil {
			return
		}
		p.linkBox(k)
		if k == p.canvas {
			p.borders(k)
			continue
		}
		p.decorations(k)
	}
	for _, f := range floats {
		p.floating(f)
	}
	p.content(b)
	for _, k := range blocks {
		if p.e.err != nil {
			return
		}
		p.content(k)
	}
	// The outlines of the context's own content paint with it, before
	// its positioned descendants, as Chromium paints them: CSS 2.1,
	// Appendix E lets an implementation draw them in the steps above step
	// 10. Each box's outline comes after those of its descendants.
	p.outlines(blocks)
	p.outline(b)
	for _, c := range zero {
		p.lifted(c)
	}
	for _, c := range pos {
		p.lifted(c)
	}
}

// turnedUnit reports a box b that paints a unit of a turned flow, and
// returns the flow extent the unit has in the engine's frame, the frame
// the page and column cuts read: the turner of an orthogonal flow entered
// from the engine's frame, whose content is laid out off the cuts in
// turned coordinates (CSS Writing Modes 4, 7.3: its root is monolithic in
// the page's fragmentation), or an absolutely positioned box of a turned
// flow whose containing block lies in the engine's frame, laid out there
// whole ([engine.layoutAbs]). Every fragment the unit paints takes that
// extent ([atExtent]), so it lands on the page or in the column the unit's
// place on the page is in, not where its turned coordinates would put it.
func (p *painter) turnedUnit(b *box) (float64, float64, bool) {
	switch {
	case b.turner() && p.inTurn == 0:
		r := p.borderRect(b)
		m, _, ok := transformOf(b, r)
		if !ok {
			return 0, 0, false
		}
		r = boundsOf(m, r)
		return r.Y, r.Y + r.Height, true
	case b.abs && innerTurner(b) != nil && innerTurner(b.cbBox) == nil:
		turn, _ := frameTurn(b)
		r := boundsOf(turn, typeset.Rect{X: b.x, Y: b.y, Width: b.borderW(), Height: b.borderH()})
		_, dy := ancestorOffset(b)
		return r.Y + dy, r.Y + r.Height + dy, true
	}
	return 0, 0, false
}

// pageTurned is the page of the group of a unit of a turned flow, whose
// leaves carry the unit's extent ([painter.turnedUnit]); the group itself
// goes to the pages its leaves do.
const pageTurned = -3

// atExtent gives the leaves of the display item it, a unit of a turned
// flow ([painter.turnedUnit]), the flow extent y0 to y1 of the unit and
// the page mono, when not negative, or else the column or the page that
// extent is in; a fixed box's group keeps its own, as does a unit inside
// it, which has its own extent. depth bounds the groups walked.
func atExtent(it *ditem, y0, y1 float64, mono, depth int) {
	for _, k := range it.kids {
		switch {
		case !k.group:
			k.y0, k.y1, k.page = y0, y1, mono
			if mono < 0 {
				k.page = pageMono
			}
		case k.fixedGroup() || k.page == pageTurned || depth >= maxGroupDepth:
		default:
			if k.page == pageMono {
				k.y0 = y0
			}
			atExtent(k, y0, y1, mono, depth+1)
		}
	}
}

// inFlow reports that no open group moves its content off flow
// coordinates: none is transformed or fixed, and no column set paints it
// in its column flow, which the column cut moves to the columns'
// places, each on one page ([engine.cutColumns]).
func (p *painter) inFlow() bool {
	for _, f := range p.frames {
		if fx := f.container.effects(); fx.transform != nil || fx.fixed || f.columns {
			return false
		}
	}
	return true
}

// zoom returns how much the open groups' transforms enlarge their
// content: the product of each one's larger axis scale, within [1/64, 64].
func (p *painter) zoom() float64 {
	z := 1.0
	for _, f := range p.frames {
		if m := f.container.effects().transform; m != nil {
			z = float64(z * max(detmath.Hypot(m.A, m.B), detmath.Hypot(m.C, m.D)))
		}
	}
	if !(z > 0) {
		return 1
	}
	return min(max(z, 1.0/64), 64)
}

// stack sorts the layered descendants of a stacking context into its
// negative, zero and positive layers (CSS 2.1, Appendix E, steps 3, 8 and
// 9): a positioned box with z-index auto joins the zero layer and its own
// layered descendants join the context's.
func (p *painter) stack(layers []*box) (neg, zero, pos []*box) {
	var walk func([]*box, int)
	walk = func(ls []*box, depth int) {
		for _, c := range ls {
			switch z := c.zLevel(); {
			case c.isStackingContext() && z < 0:
				neg = append(neg, c)
			case c.isStackingContext() && z > 0:
				pos = append(pos, c)
			default:
				zero = append(zero, c)
			}
			if c.isStackingContext() || c.mc != nil || depth >= maxTreeDepth {
				continue
			}
			var blocks, floats, sub []*box
			if c.tpart.internal() {
				// The positioned boxes of a table part's cells paint with
				// their cells.
				p.collectParts(c, &sub)
			} else {
				p.collect(c, &blocks, &floats, &sub)
			}
			walk(sub, depth+1)
		}
	}
	walk(layers, 0)
	slices.SortStableFunc(neg, func(a, b *box) int { return cmp.Compare(a.zLevel(), b.zLevel()) })
	slices.SortStableFunc(pos, func(a, b *box) int { return cmp.Compare(a.zLevel(), b.zLevel()) })
	return neg, zero, pos
}

// lifted paints the layered box c from its stacking context, with the
// relative offsets its ancestors give it.
func (p *painter) lifted(c *box) {
	sdx, sdy := p.dx, p.dy
	p.dx, p.dy = ancestorOffset(c)
	p.unit(c, c.isStackingContext())
	p.dx, p.dy = sdx, sdy
}

// outlines paints the outlines of blocks, the in-flow blocks inside a box
// listed in tree order: each after those of its descendants, siblings in
// tree order. The box itself paints its own after them.
//
// CSS 2.1, Appendix E, step 10, and CSS UI 4, 5 leave the order of
// outlines open. Chromium paints a box's descendants' outlines before its
// own, on screen and in print, so where outlines overlap the ancestor's
// shows.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws a 4px black outline over the 4px
//     blue outline of a child of the same width, in a block and in a
//     multi-column container, the spanner's included.
//   - wpt: css-multicol/multicol-span-all-004, -007, -008, -009, -011 and
//     multicol-span-all-list-item-001 and -002 draw the container's
//     outline under its spanners' in test and reference alike when the
//     order is reversed, so they pass either way.
func (p *painter) outlines(blocks []*box) {
	if slices.ContainsFunc(blocks, func(k *box) bool { return k.tpart == partTable }) {
		var all []*box
		for _, k := range blocks {
			all = append(all, k)
			if k.tpart == partTable {
				all = tableOutlines(k, all, 0)
			}
		}
		blocks = all
	}
	if !slices.ContainsFunc(blocks, hasOutline) {
		return
	}
	var open []*box
	for _, k := range blocks {
		for len(open) > 0 && !insideOf(k, open[len(open)-1]) {
			p.outline(open[len(open)-1])
			open = open[:len(open)-1]
		}
		open = append(open, k)
	}
	for i := len(open) - 1; i >= 0; i-- {
		p.outline(open[i])
	}
}

// tableOutlines appends to out, in tree order, the row groups, rows and
// cells of the table part b that draw an outline and are not positioned,
// which paint their own: the outline applies to every element (CSS UI 4,
// 5.1), a table's parts included, as Chromium draws them.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws a 10px outline round a row group
//     and round a row of a table of separated borders, and a 6px one
//     round a cell, a relatively positioned cell and a row of a
//     collapsed table.
func tableOutlines(b *box, out []*box, depth int) []*box {
	if depth > maxTreeDepth {
		return out
	}
	for _, k := range b.kids {
		if !k.tpart.internal() || k.layered() || !k.laidOut {
			continue
		}
		if hasOutline(k) {
			out = append(out, k)
		}
		if k.tpart < partCell {
			out = tableOutlines(k, out, depth+1)
		}
	}
	return out
}

// hasOutline reports a box whose style asks for an outline.
func hasOutline(b *box) bool {
	o := b.st.Outline
	return o.Width > 0 && o.Style != css.BorderNone && o.Style != css.BorderHidden
}

// insideOf reports that k is a descendant of a.
func insideOf(k, a *box) bool {
	for c := k.parent; c != nil; c = c.parent {
		if c == a {
			return true
		}
	}
	return false
}

// collect lists, in tree order, the in-flow block-level descendants of b,
// the floats and the layered boxes among them, without entering floats,
// atomic inlines or layered boxes, which paint as units.
func (p *painter) collect(b *box, blocks, floats, layers *[]*box) {
	for _, k := range b.kids {
		switch {
		case !k.laidOut && k.kind != kindText && k.kind != kindInline && k.kind != kindBreak:
		case k.kind == kindInline && k.layered():
			// The first piece of an inline element of a group effect paints
			// the element; its other pieces and the blocks split out of it
			// paint with it.
			if p.lead(k) == k {
				*layers = append(*layers, k)
			}
		case k.kind != kindInline && effectHost(k) != nil:
		case k.kind == kindInline:
			p.collect(k, blocks, floats, layers)
		case k.inline:
			// An atomic inline paints with its line.
		case k.rubyAnn:
			// A ruby annotation paints after the line of its column.
		case k.isItem() && !k.layered():
			// A flex or grid item paints as an inline block does, with
			// its container's content (CSS Flexbox 1, 4.3; CSS Grid 1,
			// 6.3).
		case k.turner():
			// The turner of an orthogonal flow is a device of the layout
			// whose transform turns the flow, not a stacking context CSS
			// knows: its flow paints with the in-flow content around it,
			// under the positioned boxes of the stacking context, as one
			// unit, the way a float does (CSS 2.1, Appendix E, step 5).
			*floats = append(*floats, k)
		case k.layered():
			*layers = append(*layers, k)
		case k.float != css.FloatNone && k.mc == nil:
			// A float paints as a unit, but its positioned descendants
			// take part in the enclosing stacking context (CSS 2.1,
			// Appendix E, step 5).
			*floats = append(*floats, k)
			var bl, fl []*box
			p.collect(k, &bl, &fl, layers)
		case k.float != css.FloatNone || k.mc != nil:
			// A multi-column container paints its columns as a unit.
			*floats = append(*floats, k)
		case k.inColumn():
			// A monolithic or pinned box in columns paints as a unit in
			// its column; its positioned descendants stay in the stacking
			// context's layers, and follow the columns on their own.
			*floats = append(*floats, k)
			var bl, fl []*box
			p.collect(k, &bl, &fl, layers)
		case k.tpart == partTable:
			// A table paints its rows and cells itself (CSS 2.1, 17.5.1),
			// but for the positioned parts among them.
			*blocks = append(*blocks, k)
			p.collectParts(k, layers)
		case k.tpart.internal():
			p.collectParts(k, layers)
		default:
			*blocks = append(*blocks, k)
			if k.kind == kindBlock {
				p.collect(k, blocks, floats, layers)
			}
		}
	}
}

// collectParts lists the positioned row groups, rows and cells of the
// table part b, in tree order, without entering them or the cells.
func (p *painter) collectParts(b *box, layers *[]*box) {
	for _, k := range b.kids {
		switch {
		case !k.tpart.internal():
		case k.layered():
			*layers = append(*layers, k)
		case k.tpart < partCell:
			p.collectParts(k, layers)
		}
	}
}

// decorations paints the background and borders of b.
func (p *painter) decorations(b *box) {
	switch {
	case b.tpart == partTable:
		p.tableDecorations(b)
		return
	case b.tpart.internal():
		return
	}
	if b.hidden || b.kind == kindInline || b.kind == kindText {
		return
	}
	frags, columns := p.fragments(b)
	lg := renderedLegend(b)
	top := p.borderRect(b).Y
	for _, r := range frags {
		var cut *typeset.Rect
		if lg != nil && lg.laidOut && math.Abs(r.Y-top) < eps {
			// A fieldset draws its block-start border, its background
			// with it, centred on its legend, and no border behind the
			// legend (HTML Standard, 15.3.13).
			off, c := legendBorder(b, lg)
			r.Y, r.Height = r.Y+off, max(r.Height-off, 0)
			c.X, c.Y = c.X+p.dx, c.Y+p.dy
			cut = &c
		}
		paint := func() {
			radii := radiiOf(b, r.Width, r.Height)
			p.shadows(b, b.st, r, radii, b.bd, false)
			if p.widgetBase(b, r) {
				// A control drawn as its widget paints the widget in
				// place of its background and border.
				p.shadows(b, b.st, r, radii, b.bd, true)
				p.widgetParts(b, r)
				return
			}
			p.background(b, b.st, r, radii, b.bd, b.pd)
			p.shadows(b, b.st, r, radii, b.bd, true)
			if cut != nil {
				p.cutBorder(b, r, *cut, func() { p.border(b, b.st, r, radii, b.bd, [4]bool{true, true, true, true}) })
				return
			}
			p.border(b, b.st, r, radii, b.bd, [4]bool{true, true, true, true})
			p.widgetParts(b, r)
		}
		if columns {
			p.paintWhole(b, paint)
		} else {
			paint()
		}
	}
}

// borders paints the shadows and borders of b, whose background paints
// the canvas instead.
func (p *painter) borders(b *box) {
	if b.hidden || b.kind == kindInline || b.kind == kindText {
		return
	}
	r := p.borderRect(b)
	radii := radiiOf(b, r.Width, r.Height)
	p.shadows(b, b.st, r, radii, b.bd, false)
	p.shadows(b, b.st, r, radii, b.bd, true)
	p.border(b, b.st, r, radii, b.bd, [4]bool{true, true, true, true})
}

// content paints the inline content of b, its replaced content and its
// outside marker (CSS 2.1, Appendix E, step 7).
func (p *painter) content(b *box) {
	if b.tpart == partTable {
		p.tableContent(b)
		return
	}
	if b.kind == kindReplaced {
		p.replaced(b)
		return
	}
	if b.flex != nil || b.grid != nil {
		// Flex and grid items paint like inline blocks, in
		// order-modified document order, the order of the kids (CSS
		// Flexbox 1, 4.3; CSS Grid 1, 6.3).
		for _, k := range b.kids {
			if k.isItem() && k.laidOut && !k.layered() {
				p.context(k)
			}
		}
		return
	}
	p.marker(b)
	for i, l := range b.lines {
		if p.e.err != nil {
			return
		}
		var fl *firstLine
		if i == 0 {
			fl = p.e.firstLines[b]
		}
		p.line(l, fl)
	}
	p.chainContent(b)
}

// replaced paints the picture of the replaced box b in its content box,
// sized by object-fit and placed by object-position (CSS Images 3, 5.5
// and 5.6), the part outside the content box clipped.
func (p *painter) replaced(b *box) {
	if b.symbol && !b.hidden && b.w > 0 {
		r := typeset.Rect{X: b.contentX() + p.dx, Y: b.contentY() + p.dy, Width: b.w, Height: b.w}
		if path := symbolPath(b.st, r); path != nil {
			path.Parent = b.elem
			p.emit(b, false, ordered(path, p.orderOf(b), 0), r.Y, r.Y+r.Height, p.e.monoPage(r.Y, r.Height))
		}
		return
	}
	if b.hidden || b.picture == nil || b.w <= 0 || b.h <= 0 {
		return
	}
	box := typeset.Rect{X: b.contentX() + p.dx, Y: b.contentY() + p.dy, Width: b.w, Height: b.h}
	if b.picture.Embed != nil {
		p.embedded(b, box)
		return
	}
	var img typeset.Fragment
	var r typeset.Rect
	if b.turn != css.HorizontalTB {
		img, r = p.e.uprightPicture(b, box)
	} else {
		r = objectRect(b.st, objectPicture(b.st, b.picture, b.w, b.h), box)
		img = p.e.pictureFrag(b.picture, r, pictureParent(b))
	}
	if img == nil {
		return
	}
	if b.turn == css.HorizontalTB {
		p.vectorLinks(b, r, box)
	}
	orderOwned(img, p.orderOf(b), 0)
	page := p.e.monoPage(box.Y, box.Height)
	if r == box {
		p.emit(b, false, img, r.Y, r.Y+r.Height, page)
		return
	}
	if p.mono >= 0 {
		page = p.mono
	}
	g := &ditem{group: true, fx: &groupFx{opacity: 1, clip: &typeset.Path{Ops: rectOps(box), Fill: &typeset.Fill{}}}}
	g.kids = append(g.kids, &ditem{frag: img, y0: box.Y, y1: box.Y + box.Height, page: page})
	c := p.sync(p.chain(b, false))
	c.kids = append(c.kids, g)
}

// objectRect returns where the picture pic lands in the content box box,
// placed by the object-fit and object-position of st (CSS Images 3, 5.5 and
// 5.6): fill stretches it over the box, contain and cover scale it keeping
// its ratio, none keeps its intrinsic size, scale-down the smaller of none
// and contain.
func objectRect(st *css.Style, pic *Picture, box typeset.Rect) typeset.Rect {
	iw, ih := pic.Width, pic.Height
	if st.ObjectFit == css.FitFill || !numeric.Positive(iw) || !numeric.Positive(ih) {
		return box
	}
	contain := min(box.Width/iw, box.Height/ih)
	k := 1.0
	switch st.ObjectFit {
	case css.FitContain:
		k = contain
	case css.FitCover:
		k = max(box.Width/iw, box.Height/ih)
	case css.FitScaleDown:
		k = min(contain, 1)
	case css.FitNone, css.FitFill:
	}
	w, h := float64(iw*k), float64(ih*k)
	return typeset.Rect{
		X:     box.X + resolve(st.ObjectPosition[0], box.Width-w),
		Y:     box.Y + resolve(st.ObjectPosition[1], box.Height-h),
		Width: w, Height: h,
	}
}

// monoPage returns the page a monolithic piece of height h at flow
// position y paints on: the page it lands on, or -1 for every page it
// overlaps when it is taller than a page and overflows (CSS Fragmentation
// 3, 4.1).
func (e *engine) monoPage(y, h float64) int {
	p := e.pageOf(y + eps)
	if h > e.areaH(p)+eps {
		return -1
	}
	return p
}

// linkBox records the border box of a block-level or replaced box that
// starts a link as its link region.
func (p *painter) linkBox(b *box) {
	if b.link == nil || b.link.node != b.node || b.node == nil || b.inline || b.kind == kindInline {
		return
	}
	p.links = append(p.links, pendingLink{lk: b.link, rect: p.borderRect(b)})
}

// marker paints the outside marker of the list item b. The marker box is
// a child of the item (CSS Lists 3, 3.1) though it sits outside the
// item's border box, so the item's overflow clip cuts it like the rest of
// its content (CSS Overflow 3, 3): an outside marker of an item of
// overflow hidden or clip does not show, as Chromium draws it.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws no outside disc or decimal marker
//     of a list item of overflow hidden or clip, with or without columns;
//     it draws the inside marker of one.
//   - wpt: css-multicol/multicol-span-all-list-item-002 passes with the
//     marker of its overflow: hidden item drawn in test and reference
//     alike.
func (p *painter) marker(b *box) {
	m := b.outside
	if m == nil || !m.placed || b.hidden {
		return
	}
	// The marker prints on the page of its baseline, its line's: a marker
	// taller than its line reaches above the line's top, past a page cut
	// the line starts on. A baseline on a page's bottom edge is that
	// page's.
	pg := p.e.pageOf(m.baseline - metricSlack)
	if m.picture != nil {
		r := typeset.Rect{X: m.x + p.dx, Y: m.baseline - m.picture.Height + p.dy, Width: m.picture.Width, Height: m.picture.Height}
		if f := p.e.pictureFrag(m.picture, r, m.elem); f != nil {
			orderOwned(f, p.orderOf(b), 0)
			p.emit(b, true, f, r.Y, r.Y+r.Height, pg)
		}
		return
	}
	if m.symbol {
		p.symbolMarker(b, m)
		return
	}
	for _, t := range m.runs {
		if t.Color.A <= 0 || t.Face == nil {
			continue
		}
		c := *t
		c.Origin = typeset.Point{X: m.x + t.Origin.X + p.dx, Y: m.baseline + p.dy}
		c.Parent = m.elem
		p.own(&c, b)
		p.emit(b, true, &c, m.baseline-m.ascent, m.baseline, pg)
	}
}

// symbolMarker paints the symbol marker m of the list item b in the
// marker's colour: a disc fills its square's inscribed circle, a circle
// strokes it one pixel wide inside the square, a square fills the square,
// as Blink paints them.
func (p *painter) symbolMarker(b *box, m *markerBox) {
	mst := m.st
	if mst == nil {
		mst = b.st
	}
	r := m.sym
	r.X += p.dx
	r.Y += p.dy
	path := symbolPath(mst, r)
	if path == nil {
		return
	}
	path.Parent = m.elem
	p.emit(b, true, path, r.Y, r.Y+r.Height, p.e.pageOf(m.baseline-metricSlack))
}

// symbolPath returns the bullet of the symbol marker of style st in the
// square r, in the marker's colour: a disc fills its square's inscribed
// circle, a circle strokes it one pixel wide inside the square, a square
// fills the square, a disclosure triangle fills [disclosureOps], as Blink
// paints them; nil when the colour paints nothing.
func symbolPath(st *css.Style, r typeset.Rect) *typeset.Path {
	col, ok := colorOf(st.Color)
	if !ok {
		return nil
	}
	switch st.ListStyleType { //nolint:exhaustive // a symbol marker is a disc, a circle, a square or a disclosure triangle
	case css.DisclosureOpen, css.DisclosureClosed:
		return &typeset.Path{Ops: disclosureOps(st, r), Fill: &typeset.Fill{Color: col}}
	case css.Square:
		return &typeset.Path{Ops: rectOps(r), Fill: &typeset.Fill{Color: col}}
	case css.Circle:
		sw := min(css.Pt, r.Width/2)
		return &typeset.Path{Ops: circleOps(r.X+float64(r.Width/2), r.Y+float64(r.Height/2), (r.Width-sw)/2), Stroke: &typeset.Stroke{Color: col, Width: sw}}
	}
	return &typeset.Path{Ops: circleOps(r.X+float64(r.Width/2), r.Y+float64(r.Height/2), r.Width/2), Fill: &typeset.Fill{Color: col}}
}

// planeParticipants paints what a box b whose plane projects to no area
// still holds ([planeHidden]): its stacking layers neg, zero and pos, and
// the transformed atomic inlines of its lines, each drawn by its own
// matrix in b's 3D rendering context. Nothing else of b, which lies in its
// plane, is drawn.
func (p *painter) planeParticipants(b *box, neg, zero, pos []*box) {
	for _, l := range [][]*box{neg, zero, pos} {
		for _, c := range l {
			p.lifted(c)
		}
	}
	for _, l := range b.lines {
		page := p.e.pageOf(l.y + eps)
		for _, it := range l.items {
			if it.atomic == nil || !it.atomic.transformed() || it.box == nil {
				continue
			}
			ox, oy := inlineOffset(it.box.parent)
			p.dx += ox
			p.dy += oy
			saved := p.mono
			p.mono = page
			p.context(it.atomic)
			p.mono = saved
			p.dx -= ox
			p.dy -= oy
		}
	}
}

// line paints one line box: the backgrounds and borders of its inline
// boxes, its text, its decorations and its atomic inlines, and records its
// link regions. fl is the first formatted line when l is one, whose
// atomic inlines sit in the copies of their parents.
func (p *painter) line(l *lineBox, fl *firstLine) {
	if !p.inLine {
		order := 0
		for _, it := range l.items {
			if s := it.box.seq; s > 0 && (order == 0 || s < order) {
				order = s
			}
		}
		p.inLine, p.lineOrder = true, order
		defer func() { p.inLine, p.lineOrder = false, 0 }()
	}
	page := p.e.pageOf(l.y + eps)
	if l.overflows {
		page = -1
	}
	if p.mono >= 0 {
		page = p.mono
	}
	// The decorations of an inline box paint in tree order with the text,
	// just before its first item: over the text of earlier siblings, as
	// Blink paints them. A box with no item on the line paints first.
	first := map[*box]int{}
	parent := func(k *box) *box {
		if fl != nil {
			if q, ok := fl.parent[k]; ok {
				return q
			}
		}
		return k.parent
	}
	for i, it := range l.items {
		for k := it.box; k != nil; k = parent(k) {
			if _, ok := first[k]; !ok {
				first[k] = i
			}
			if k.kind != kindInline && k != it.box {
				break
			}
		}
	}
	before := make([][]*inlineFrag, max(len(l.items), 1))
	for _, f := range l.frags {
		at := first[f.box] // 0 for a box with no item on the line
		before[at] = append(before[at], f)
	}
	var cuts []bool
	for i, fs := range before {
		slices.SortStableFunc(fs, func(a, b *inlineFrag) int { return a.box.depth - b.box.depth })
		if i > 0 && slices.ContainsFunc(fs, fragPaints) {
			if cuts == nil {
				cuts = make([]bool, len(before))
			}
			cuts[i] = true
		}
	}
	saved := p.cuts
	p.cuts = cuts
	defer func() { p.cuts = saved }()
	var paintFrags func(fs []*inlineFrag)
	type span struct {
		rect typeset.Rect
		set  bool
	}
	var linkOrder []*link
	linkRects := map[*link]*span{}
	if p.only == nil {
		p.barRules(l, page)
		p.changeBar(l, page)
	}
	paintFrags = func(fs []*inlineFrag) {
		for _, f := range fs {
			if p.e.err != nil {
				return
			}
			if p.paints(effectOwner(f.box, parent)) {
				p.lineFrag(l, f, page)
			}
		}
	}
	paintFrags(before[0])
	mark := p.e.markItem(l)
	for i, it := range l.items {
		if p.e.err != nil {
			return
		}
		if i > 0 {
			paintFrags(before[i])
		}
		if it.box == nil || !p.paints(effectOwner(it.box, parent)) {
			continue
		}
		ox, oy := inlineOffset(it.box.parent)
		p.dx += ox
		p.dy += oy
		switch {
		case it.atomic != nil:
			saved := p.mono
			p.mono = page
			p.context(it.atomic)
			p.mono = saved
		case it.text != nil && !it.box.hidden:
			switch {
			case it != mark:
				p.text(it, l, page)
			case p.e.markJoins(it):
				p.text(markedItem(it, p.e.markSpace(it.box)), l, page)
			default:
				p.text(it, l, page)
				p.wordMark(it, l, page)
			}
		case it.tab && !it.box.hidden:
			p.tabDecorations(it, l, page)
		}
		p.dx -= ox
		p.dy -= oy
		if lk := it.box.link; lk != nil && lk.node != nil && isInlineLink(lk, it.box) {
			r := typeset.Rect{X: l.x + it.x + p.dx, Y: l.y + it.baseline - it.ascent + p.dy, Width: it.w, Height: it.ascent + it.descent}
			if it.atomic != nil {
				r = p.borderRect(it.atomic)
			}
			s, ok := linkRects[lk]
			if !ok {
				s = &span{}
				linkRects[lk] = s
				linkOrder = append(linkOrder, lk)
			}
			if !s.set {
				s.rect, s.set = r, true
			} else {
				s.rect = union(s.rect, r)
			}
		}
	}
	p.annotations(l, page)
	for _, lk := range linkOrder {
		if s := linkRects[lk]; s.rect.Width > 0 && s.rect.Height > 0 {
			p.links = append(p.links, pendingLink{lk: lk, rect: s.rect})
		}
	}
	if p.only == nil && p.capture == nil && !p.artifact {
		p.commentLines(l)
	}
}

// lineFrag paints the background and borders of the inline fragment f of
// line l.
func (p *painter) lineFrag(l *lineBox, f *inlineFrag, page int) {
	if f.box.hidden {
		return
	}
	ox, oy := inlineOffset(f.box)
	r := typeset.Rect{X: l.x + f.x0 + p.dx + ox, Y: l.y + f.top + p.dy + oy, Width: f.x1 - f.x0, Height: f.bottom - f.top}
	if r.Width <= 0 && r.Height <= 0 {
		return
	}
	if p.dy+oy != 0 && p.inColumns() {
		// The relative offset moves the fragment after the columns cut
		// the flow (CSS Fragmentation 3, 5.5): it paints in the column of
		// its line, where the line's text paints, however far it moves.
		g := &ditem{group: true, page: pageMono, y0: l.y + float64((f.top+f.bottom)/2)}
		c := p.sync(p.chain(f.box, false))
		c.kids = append(c.kids, g)
		p.frames = append(p.frames, &frame{container: g, root: f.box})
		defer func() { p.frames = p.frames[:len(p.frames)-1] }()
	}
	radii := radiiOf(f.box, r.Width, r.Height)
	sides := [4]bool{true, f.right, true, f.left}
	bd := f.box.bd
	pd := f.box.pd
	if !f.left {
		bd[css.Left], pd[css.Left] = 0, 0
		radii[css.TopLeft], radii[css.BottomLeft] = [2]float64{}, [2]float64{}
	}
	if !f.right {
		bd[css.Right], pd[css.Right] = 0, 0
		radii[css.TopRight], radii[css.BottomRight] = [2]float64{}, [2]float64{}
	}
	if (f.box.st.BorderImage.HasImage() || f.box.st.HasBackgroundImage() && !clones(f.box.st)) && (!f.left || !f.right) {
		// A border image, and the background images under
		// box-decoration-break: slice, span the inline box's fragments
		// as one strip.
		p.strip = p.imageStrip(f, r)
		defer func() { p.strip = nil }()
	}
	p.inlineFrag(f.box, r, radii, bd, pd, sides, page)
}

// fragPaints reports an inline box fragment that paints a background, a
// border or a shadow.
func fragPaints(f *inlineFrag) bool {
	st := f.box.st
	return hasBackground(st) || f.box.bd != [4]float64{} || len(st.BoxShadow) > 0 || st.BorderImage.HasImage()
}

// inlineOffset returns the relative positioning offsets of the inline box
// b and of the inline boxes it sits in (CSS 2.1, 9.4.3), which move its
// fragments and its content.
func inlineOffset(b *box) (float64, float64) {
	dx, dy := 0.0, 0.0
	for a := b; a != nil && a.kind == kindInline; a = a.parent {
		ox, oy := offset(a)
		dx += ox
		dy += oy
	}
	return dx, dy
}

// isInlineLink reports whether the link lk, which b sits in, starts at an
// inline-level box, so its regions follow the line fragments.
func isInlineLink(lk *link, b *box) bool {
	for a := b; a != nil; a = a.parent {
		if a.node == lk.node {
			return a.inline
		}
	}
	return false
}

// union returns the smallest rectangle holding a and b.
func union(a, b typeset.Rect) typeset.Rect {
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.Width, b.X+b.Width), max(a.Y+a.Height, b.Y+b.Height)
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// compositing returns the blend mode b composites its stacking context
// with and whether its content must be an isolated group: a stacking
// context is one when something inside it blends (CSS Compositing 1, 3.2
// and 3.3), as Chromium prints it, and need not be one otherwise, since
// isolation changes nothing that composites in normal mode. The root
// composites with the page alone, which ISO 32000-1, 11.4.7 already
// isolates.
//
// # Corpus evidence
//
//   - probe, html: Chromium writes a box of mix-blend-mode multiply as an
//     isolated transparency group painted under /BM /Multiply, its opacity
//     in the same graphics state; a stacking context made by isolation,
//     z-index or a transform holding it as one more isolated group; and a
//     box of isolation isolate holding nothing that blends as no group.
//   - probe, html: Chromium writes plus-lighter as an isolated group under
//     /BM /Normal, and parses no plus-darker.
func (p *painter) compositing(b *box) (typeset.BlendMode, bool) {
	if b.parent == nil || !b.isStackingContext() {
		return typeset.BlendNormal, false
	}
	return p.blendOf(b), blendsInside(b)
}

// blendOf returns the blend mode of b, a stacking context or an inline
// box that composites as a group.
func (p *painter) blendOf(b *box) typeset.BlendMode {
	m := b.st.MixBlendMode
	if m == css.BlendPlusLighter {
		// PDF has no additive blend mode (ISO 32000-1, 11.3.5).
		p.e.warnOnce(warn.CSSUnsupported, warn.Approximated, "mix-blend-mode plus-lighter is printed as normal, as Chromium prints it", -1)
		return typeset.BlendNormal
	}
	// css.BlendMode orders the sixteen modes as typeset does, after ISO
	// 32000-1, Tables 136 and 137.
	return typeset.BlendMode(m)
}

// blendsInside reports whether a box inside b blends with b's content: a
// stacking context or an inline box of a blend mode, which b's stacking
// context or b's inline group holds. The stacking contexts and the inline
// groups inside b are groups of their own, whose content blends within
// them.
func blendsInside(b *box) bool {
	for _, k := range b.kids {
		group := k.isStackingContext()
		if m := k.st.MixBlendMode; group && m != css.BlendNormal && m != css.BlendPlusLighter {
			return true
		}
		if !group && blendsInside(k) {
			return true
		}
	}
	return false
}

// inlineFrag paints the background and borders of one line fragment of an
// inline box (CSS 2.1, 8.6; box-decoration-break: slice).
func (p *painter) inlineFrag(b *box, r typeset.Rect, radii [4][2]float64, bd, pd [4]float64, sides [4]bool, page int) {
	saved := p.mono
	if p.mono < 0 {
		p.mono = page
	}
	p.shadows(b, b.st, r, radii, bd, false)
	p.background(b, b.st, r, radii, bd, pd)
	p.shadows(b, b.st, r, radii, bd, true)
	p.border(b, b.st, r, radii, bd, sides)
	p.mono = saved
}

// text paints the glyph run of item it of line l and its decorations
// (CSS Text Decoration 3, 2): underlines and overlines under the glyphs,
// line-throughs over them (CSS Text Decoration 3, 2.4 and CSS 2.1,
// appendix E).
func (p *painter) text(it *lineItem, l *lineBox, page int) {
	t := it.text
	if t.Face == nil {
		return
	}
	p.textEffects(it, l, page)
	p.textShadows(it, l, page)
	p.textDecorations(it, l, page, css.Underline|css.Overline, nil)
	c := *t
	c.Origin = typeset.Point{X: l.x + t.Origin.X + p.dx, Y: l.y + t.Origin.Y + p.dy}
	if it.word != nil {
		// The grid of Word's leaders starts at the sheet's left edge.
		pb := p.e.box(page)
		c.Glyphs = it.word.glyphs(c.Origin.X+pb.Bleed+pb.Margin[css.Left], it.w, hscale(t))
	}
	c.Parent = it.box.elem
	p.own(&c, it.box)
	if transposed(p.e.frameOf(it.box)) {
		mirrorRun(&c)
	}
	top, bottom := l.y+it.baseline-it.ascent, l.y+it.baseline+it.descent
	if !p.textPaint(it, l, page, &c, top, bottom) && !p.strokeText(it, l, page, &c, top, bottom) {
		switch {
		case c.Color.A > 0:
			p.emit(it.box, true, &c, top, bottom, page)
		case p.e.opts.BrowserRules:
			// Text in a transparent colour paints nothing and is still
			// the text of its element, which a reader reads and Chromium
			// writes: it is written in text rendering mode 3, neither
			// filled nor stroked (ISO 32000-1, 9.3.6), tagged as any text
			// (ISO 14289-1, 7.1). Mode 3 paints no colour, and the page
			// model takes no fully transparent one: the run states black.
			// Office text of no fill keeps the rules of its converter.
			c.Invisible, c.Stroke, c.Outline, c.Color = true, 0, nil, typeset.Color{A: 1}
			p.emit(it.box, true, &c, top, bottom, page)
		}
	}
	p.textOverEffects(it, l, page)
	p.emphasisMarks(it, l, page)
	p.textDecorations(it, l, page, css.LineThrough, nil)
}

// tabDecorations paints the decoration lines of the tab item it of line l
// that fills no leader, under Word's rules: Word underlines, overlines and
// strikes a tab across its whole width, as it does the other characters
// of its run (ECMA-376 Part 1, 17.3.2.40 u: the run's characters are
// underlined, a tab among them). Where a leader fills the tab, the
// leader's glyph run carries the decorations.
//
// # Corpus evidence
//
//   - poi/docx document/form_footnotes.docx: Word draws the underline of
//     the underlined spaces, empty text field and tab of "Other:" as one
//     line from the end of "Other: " to the tab's right stop.
func (p *painter) tabDecorations(it *lineItem, l *lineBox, page int) {
	if it.text != nil || it.box.st.WordRules == 0 || len(it.box.decos) == 0 || it.w <= eps {
		return
	}
	size := p.e.fontSize(it.box.st)
	if size <= 0 {
		return
	}
	t := *it
	t.text = &typeset.Text{Size: size}
	p.textDecorations(&t, l, page, css.Underline|css.Overline|css.LineThrough, nil)
}

// roundPx rounds v points to whole CSS pixels.
func roundPx(v float64) float64 { return float64(math.Round(v/css.Pt) * css.Pt) }

// decoShadow is a text shadow drawing the decorations of a glyph run: a
// copy of each moved by x and y, in color (CSS Text Decoration 3, 4: the
// shadow applies to the text and its decorations).
type decoShadow struct {
	x, y  float64
	color typeset.Color
}

// textDecorations paints the decoration lines of item it among which, or
// their shadow sh when not nil.
//
// With [Options.BrowserRules] each decoration takes its thickness from its
// decorating box, and an underline its position too, whatever the size
// and vertical alignment of the text inside, and the runs of one
// decorating box that touch draw one line (CSS Text Decoration 3, 2.5:
// one thickness and position on each line for the decorations of one
// decorating box). Chromium departs from that clause for overlines and
// line-throughs, which follow it: it draws them against each glyph run's
// own ascent, an overline grown up from one pixel below it, a line-through
// as far below it as the decorating box's strikeout lies below its own
// ascent. Off, as the Office converters leave it, each glyph run draws its
// own decorations at its own size.
//
// With [Options.BrowserRules] an underline lies as Blink places it for a
// face without an underline position, whatever the face's: half its
// unrounded thickness below the baseline, rounded up to whole pixels, at
// least one.
//
// # Corpus evidence
//
//   - probe, html: Chromium 9.0.0 draws the underline of every face tried,
//     Liberation Serif and Sans, DejaVu Sans and Ahem from 13 to 64px, at
//     that gap whatever the face's underline position.
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) draws a block's
//     underline as one line at the block's baseline across superscripts,
//     subscripts and larger text, each overline and line-through at the
//     glyph run's own height, all at the block's thickness; an Ahem
//     overline 1 to 30px thick at 16, 20, 40 and 50px ends one pixel
//     below the glyphs' top edge.
func (p *painter) textDecorations(it *lineItem, l *lineBox, page int, which css.TextDecoration, sh *decoShadow) {
	for _, d := range it.box.decos {
		lines := d.lines & which
		if lines == 0 {
			continue
		}
		g, ok := p.decoGeom(it, l, d, sh)
		if !ok {
			continue
		}
		start := p.decoStart(it, l, d)
		dl := decoLine{it: it, l: l, page: page, style: d.style, color: g.color, thick: g.thick, x0: start, x: it.x, w: it.w, office: d.office, unit: d.unit}
		if sh != nil {
			dl.dx, dl.dy = sh.x, sh.y
		}
		for _, line := range [...]css.TextDecoration{css.Underline, css.Overline, css.LineThrough} {
			if lines&line == 0 {
				continue
			}
			k := decoIndex(line)
			runs := []*lineItem{it}
			if sh == nil && p.blink() {
				// One line spans the runs of the decorating box that
				// touch: the first run draws an underline or overline under
				// the glyphs of all, the last a line-through over them.
				from, to, ok := p.decoRun(it, l, d, k, line == css.LineThrough)
				if !ok {
					continue
				}
				runs = l.items[from : to+1]
				lo, hi := runs[0].x, runs[0].x+runs[0].w
				for _, r := range runs {
					lo, hi = min(lo, r.x), max(hi, r.x+r.w)
				}
				dl.x, dl.w = lo, hi-lo
			}
			if writerInline(it.box) {
				lo, hi := l.writerDecoBounds()
				dl.x, dl.w = max(dl.x, lo), min(dl.x+dl.w, hi)-max(dl.x, lo)
			}
			dl.y, dl.under, dl.through = g.y[k], line == css.Underline, line == css.LineThrough
			dl.zigzag, dl.thick = false, g.thick
			if line == css.LineThrough && g.throughThick > 0 {
				dl.thick = g.throughThick
			}
			dl.x0 = start
			if j, ok := p.officeUnderline(it, l, d); ok && dl.under {
				// One line under the runs it joins, its pattern from the
				// first run's start.
				dl.x0 = j.start
				if j.moved {
					dl.y, dl.thick, dl.unit = it.baseline+j.top, j.thick, j.unit
				}
			}
			switch {
			case d.style == css.DecorationWavy && d.office == css.PowerPointWavyDouble && dl.under:
				// The strips hang from the underline's own top.
				dl.zigzag = true
			case d.style == css.DecorationWavy && (d.office == css.PowerPointWavy || d.office == css.PowerPointWavyHeavy) && dl.under:
				// The band is centred on the underline, rounded up.
				dl.zigzag = true
				dl.y -= wavyLift(float64(dl.unit), dl.thick)
			case d.style == css.DecorationWavy && it.box.st.ZigzagWave && dl.under && it.ulThick > 0:
				// The strip starts at the face's underline position and
				// is as tall as its underline thickness.
				dl.zigzag = true
				dl.y, dl.thick = it.baseline+it.ulPos, it.ulThick
			}
			dl.skip = nil
			if line != css.LineThrough {
				// Only underlines and overlines skip ink (CSS Text
				// Decoration 4, 2.10.5).
				dl.skip = runs
			}
			p.decoLine(dl)
		}
	}
}

// writerDecoBounds returns how far the decorations of line l reach
// under Writer's rules ([css.Office.WriterLines]), from its start: to the
// line box's edges, or to the content that runs past them, the spaces that
// hang at its end left out. Writer draws no decoration past the line under
// the spaces that end it, which litho hangs there.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/UnderlineTrailingSpace.fodt ends a
//     justified paragraph with 1,000 underlined spaces; LibreOffice
//     underlines 2.9 pt of them, where the line box ends the underline
//     the face's advances would run 2,917 pt past the page.
//   - probe, odt: through gotenberg/gotenberg:9.15.0, 100 and 200
//     underlined spaces after a word in start-, centre- and end-aligned
//     paragraphs 415 pt wide, MsWordCompTrailingBlanks false, underline
//     291 pt when they fit the line and 2.9 or 5.8 pt when they do not.
func (l *lineBox) writerDecoBounds() (lo, hi float64) {
	lo, hi = 0, l.w
	if len(l.items) == 0 {
		return lo, hi
	}
	x0, x1 := math.Inf(1), math.Inf(-1)
	for _, it := range l.items {
		x0, x1 = min(x0, it.x), max(x1, it.x+it.w)
	}
	if l.hangLeft {
		x0 += l.hangW
	} else {
		x1 -= l.hangW
	}
	return min(lo, x0), max(hi, x1)
}

// writerInline reports an inline box b laid out on lines of Writer's
// ([css.Office.WriterLines]), which its block container sets.
func writerInline(b *box) bool {
	for x := b; x != nil; x = x.parent {
		if x.st.WriterLines {
			return true
		}
		if x.st.Display != css.Inline {
			return false
		}
	}
	return false
}

// decoIndex returns the index of the decoration line among the positions
// of a [decoGeom].
func decoIndex(line css.TextDecoration) int {
	switch line {
	case css.Overline:
		return 1
	case css.LineThrough:
		return 2
	case css.Underline:
	}
	return 0
}

// decoGeom is where decoration d draws on a glyph run: its colour, its
// thickness and the tops of its underline, overline and line-through
// below the line top, and the line-through's own thickness where the
// decoration sets one apart, else 0.
type decoGeom struct {
	color        typeset.Color
	thick        float64
	y            [3]float64
	throughThick float64
}

// decoGeom returns where decoration d draws on item it of line l, false
// when it draws nothing.
func (p *painter) decoGeom(it *lineItem, l *lineBox, d deco, sh *decoShadow) (decoGeom, bool) {
	if transposed(p.e.frameOf(it.box)) {
		// The line is turned over across its middle (overRight): each
		// line is placed as on the line before the turn, then reflected
		// across the baseline it is measured from.
		u := *it
		u.ascent, u.descent = it.descent, it.ascent
		g, ok := p.flatDecoGeom(&u, l, d, sh)
		under := decoBaseline(it, l, d)
		g.y[0] = float64(2*under) - g.y[0] - g.thick
		g.y[1] = float64(2*it.baseline) - g.y[1] - g.thick
		through := g.thick
		if g.throughThick > 0 {
			through = g.throughThick
		}
		g.y[2] = float64(2*it.baseline) - g.y[2] - through
		return g, ok
	}
	return p.flatDecoGeom(it, l, d, sh)
}

// flatDecoGeom returns where decoration d draws on item it of line l,
// over side up, false when it draws nothing.
func (p *painter) flatDecoGeom(it *lineItem, l *lineBox, d deco, sh *decoShadow) (decoGeom, bool) {
	var g decoGeom
	col, ok := colorOf(d.color)
	if sh != nil {
		col, ok = sh.color, true
	}
	if !ok || col.A <= 0 {
		return g, false
	}
	size, k := it.text.Size, 1.0
	if own := min(max(clamp(it.box.st.FontSize), 0), maxFontSize); p.blink() && d.origin != nil && d.size != own && own > 0 {
		k = d.size / own
		size *= k
	}
	// auto is a tenth of the font size, at least one pixel; from-font is
	// the face's underline thickness (CSS Text Decoration 4, 2.4).
	thick := d.thick
	if thick == fromFont {
		thick = autoThickness
		if it.ulThick > 0 {
			thick = max(roundPx(it.ulThick*k), css.Pt)
		}
	}
	auto := thick == autoThickness
	if auto {
		thick = max(roundPx(size/10), css.Pt)
		if p.blink() {
			// Blink floors the tenth of the font size.
			thick = max(math.Floor(size/10/css.Pt)*css.Pt, css.Pt)
		}
	}
	if thick <= 0 {
		return g, false
	}
	g.color, g.thick = col, thick
	// The face's underline position, else a tenth of the font size,
	// rounded to the pixel grid as browsers draw it.
	pos := float64(size / 10)
	if it.ulThick > 0 {
		pos = float64(it.ulPos * k)
	}
	pos = roundPx(pos)
	switch {
	case d.under&css.UnderUnder != 0:
		// Under the decorating box's descent, a pixel below it as
		// Chromium draws it, the offset counted from there (CSS Text
		// Decoration 4, 2.7 and 2.8.1).
		pos = float64(it.descent * k)
		if d.origin != nil {
			pos = p.e.faceMetrics(d.origin.st, d.origin.lang).Descent
		}
		if p.blink() {
			pos += css.Pt
		}
		if d.hasOffset {
			pos += d.offset
		}
	case d.under&css.UnderFromFont != 0:
		// The face's underline position, the offset counted from there.
		if d.hasOffset {
			pos += d.offset
		}
	default:
		if p.blink() {
			// Blink's gap for a face without an underline position,
			// whatever the face's.
			t := thick / css.Pt
			if auto {
				t = size / 10 / css.Pt
			}
			pos = float64(max(math.Ceil(float64(t/2)-1e-9), 1) * css.Pt)
		}
		if d.hasOffset {
			pos = d.offset
		}
	}
	g.y[0] = it.baseline + pos
	if p.blink() {
		g.y[0] = decoBaseline(it, l, d) + pos
	}
	top := it.baseline - it.ascent
	g.y[1] = top
	if p.blink() {
		g.y[1] = top + css.Pt - thick
	}
	// Centred on the face's strikeout stroke, else a third of the font
	// size above the baseline, at the decorating box's size.
	mid := float64(size / 3)
	if it.stThick > 0 {
		ft := max(roundPx(it.stThick*k), css.Pt)
		mid = roundPx(it.stPos*k) - float64(ft/2)
	}
	g.y[2] = top + float64(it.ascent*k) - mid - float64(thick/2)
	if p.blink() {
		g.y[2] = blinkLineThrough(it.baseline, float64(it.ascent*k), size, thick, auto)
	}
	if d.throughThick > 0 {
		g.y[2], g.throughThick = it.baseline-d.through, d.throughThick
	}
	return g, true
}

// blinkLineThrough returns the top of the line-through Blink draws on a
// glyph run whose baseline lies at baseline, at the decorating box's
// ascent and font size, thick thick, auto for a thickness of auto. CSS
// Text Decoration 3, 2.1 leaves the position to the user agent: Blink
// ignores the face's strikeout metrics and centres the line two thirds of
// the ascent below the text top, the ascent in whole pixels, its own
// thickness unrounded (a tenth of the font size for auto), and snaps the
// line's top to the pixel grid.
//
// # Corpus evidence
//
//   - probe, html: gotenberg/gotenberg:9.10.3 Chromium draws the
//     line-through of Liberation Serif and DejaVu Sans at 9 to 60 px, 104
//     runs, at exactly this top; the faces' strikeout positions (420 and
//     530 units of 2048) would put it 1 to 6 px lower.
func blinkLineThrough(baseline, ascent, size, thick float64, auto bool) float64 {
	a := roundPx(ascent)
	resolved := thick
	if auto {
		resolved = size / 10
	}
	return baseline - a + roundPx(float64(2*a)/3-float64(resolved/2))
}

// decoRun returns the first and last indices in l's items of the runs
// that draw decoration line k of d with item it: it and the runs beside
// it that d decorates at the same place, in the same colour and moved by
// the same relative offset. It reports false when another run of them
// draws the line: the first for an underline or overline, the last for a
// line-through (last).
func (p *painter) decoRun(it *lineItem, l *lineBox, d deco, k int, last bool) (int, int, bool) {
	at := slices.Index(l.items, it)
	if at < 0 {
		return 0, -1, false
	}
	g, _ := p.decoGeom(it, l, d, nil)
	ox, oy := inlineOffset(it.box.parent)
	joins := func(a, b *lineItem) bool {
		if b.text == nil || b.text.Face == nil || b.box == nil || b.box.hidden {
			return false
		}
		if math.Abs(a.x+a.w-b.x) > metricSlack && math.Abs(b.x+b.w-a.x) > metricSlack {
			return false
		}
		bx, by := inlineOffset(b.box.parent)
		if bx != ox || by != oy || effectOwner(b.box, parentBox) != effectOwner(it.box, parentBox) {
			return false
		}
		for _, bd := range b.box.decos {
			if bd != d {
				continue
			}
			bg, ok := p.decoGeom(b, l, bd, nil)
			return ok && bg.color == g.color && bg.thick == g.thick && bg.y[k] == g.y[k]
		}
		return false
	}
	cut := func(i int) bool { return i < len(p.cuts) && p.cuts[i] }
	from, to := at, at
	for from > 0 && !cut(from) && joins(l.items[from], l.items[from-1]) {
		if !last {
			return 0, -1, false
		}
		from--
	}
	for to+1 < len(l.items) && !cut(to+1) && joins(l.items[to], l.items[to+1]) {
		if last {
			return 0, -1, false
		}
		to++
	}
	return from, to, true
}

// decoBaseline returns the baseline, below the line top, of the decorating
// box of d on line l: the line's for a block container, the inline box's
// own for an inline box, the baseline of item it when the box is not on
// the line.
func decoBaseline(it *lineItem, l *lineBox, d deco) float64 {
	o := d.origin
	if o == nil {
		return it.baseline
	}
	if o.kind != kindInline {
		return l.baseline
	}
	for _, f := range l.frags {
		if f.box == o || o.node != nil && f.box.node == o.node {
			return f.base
		}
	}
	return it.baseline
}

// decoStart returns the left edge, relative to the line box, of the first
// glyph run of line l that d decorates: a wavy line keeps its phase from
// there across the runs of other boxes.
func (p *painter) decoStart(it *lineItem, l *lineBox, d deco) float64 {
	x := it.x
	if d.origin == nil || !p.blink() {
		return x
	}
	for _, o := range l.items {
		if o.text == nil || o.x >= x {
			continue
		}
		for _, od := range o.box.decos {
			if od.origin == d.origin {
				x = o.x
				break
			}
		}
	}
	return x
}

// decoLine is one decoration line of item it of line l to paint: its top
// at y below the line top, thick points thick, in style and color, moved
// by dx and dy for a shadow, from x to x+w relative to the line box. under
// reports an underline; x0 is where a wavy line's phase starts, relative
// to the line box.
type decoLine struct {
	it         *lineItem
	l          *lineBox
	page       int
	style      css.DecorationStyle
	color      typeset.Color
	y, thick   float64
	x, w       float64
	dx, dy, x0 float64
	under      bool
	through    bool
	// zigzag draws a wavy line as PowerPoint does ([css.Office.ZigzagWave]),
	// thick then being the face's underline thickness.
	zigzag bool
	// office is the Office underline kind of the decorating box and unit
	// the length its pattern is measured in, 0 for thick
	// ([css.Office.OfficeUnderline]), in the flags' padding.
	office css.OfficeUnderline
	unit   float32
	// skip are the glyph runs whose ink the line skips, nil for none.
	skip []*lineItem
}

// decoLine paints one decoration line (CSS Text Decoration 3, 2.3): a
// double line adds a second one a thickness below (above for an overline
// or line-through, away from the glyphs for an underline), dotted and
// dashed lines are dashes of one and three thicknesses, a wavy line
// zigzags over twice the thickness. The clause leaves the patterns to the
// user agent: under BrowserRules dashed and wavy lines take Blink's
// ([blinkDashes], [blinkWave]).
func (p *painter) decoLine(dl decoLine) {
	it, l, thick, col := dl.it, dl.l, dl.thick, dl.color
	x0 := l.x + dl.x + p.dx + dl.dx
	w := dl.w
	if w <= 0 {
		return
	}
	top := l.y + dl.y + p.dy + dl.dy
	// band is the vertical extent of what the line draws, where it skips
	// the glyphs it crosses.
	b0, b1 := top, top+thick
	switch dl.style {
	case css.DecorationDouble:
		if dl.under {
			b1 = top + float64(3*thick)
		} else {
			b0 = top - 2*thick
		}
	case css.DecorationWavy:
		b0, b1 = top-thick, top+2*thick
		if dl.zigzag {
			b0, b1 = top, top+float64(2*zigzagUnit(thick))
			switch dl.office {
			case css.PowerPointWavyDouble:
				a := doubleWaveAmplitude(float64(dl.unit), thick)
				b0, b1 = top-a-zigzagGrid, top+a+zigzagGrid
			case css.PowerPointWavy:
				b0, b1 = top, top+wavyAmplitude(float64(dl.unit), thick)+zigzagGrid
			case css.PowerPointWavyHeavy:
				a, s := heavyWave(float64(dl.unit), thick)
				b0, b1 = top, top+a+s
			case css.OfficeUnderlineNone, css.WordDotted, css.PowerPointDotted, css.WordDash, css.PowerPointDash, css.WordDashLong, css.PowerPointDashLong, css.WordDotDash, css.PowerPointDotDash, css.WordDotDotDash, css.PowerPointDotDotDash:
			}
		}
		if p.blink() {
			w := blinkWave(thick, dl.under, dl.through)
			reach := float64(waveCrest*w.control) + float64(thick/2)
			b0, b1 = top+w.offset-reach, top+w.offset+reach
		}
	case css.DecorationSolid, css.DecorationDotted, css.DecorationDashed:
	}
	var keep [][2]float64
	if len(dl.skip) > 0 {
		s0, s1 := b0, b1
		if !dl.under && p.blink() {
			// Chromium tests the glyphs against the overline one pixel
			// above where it paints it.
			s0, s1 = s0-css.Pt, s1-css.Pt
		}
		if gaps := p.inkGaps(dl.skip, l, p.dx+dl.dx, p.dy+dl.dy, s0, s1); len(gaps) > 0 {
			keep = inkPieces(x0, x0+w, gaps)
			if len(keep) == 0 {
				return
			}
		}
	}
	emit := func(f typeset.Fragment) {
		p.emit(it.box, true, f, l.y+dl.dy, l.y+l.h+dl.dy, dl.page)
	}
	// rect fills the part of the line between y and y+h that skips no
	// glyph.
	rect := func(y, h float64) {
		if keep == nil {
			emit(&typeset.Path{Ops: rectOps(typeset.Rect{X: x0, Y: y, Width: w, Height: h}), Fill: &typeset.Fill{Color: col}})
			return
		}
		var ops []typeset.PathOp
		for _, k := range keep {
			ops = append(ops, rectOps(typeset.Rect{X: k[0], Y: y, Width: k[1] - k[0], Height: h})...)
		}
		emit(&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: col}})
	}
	// stroke strokes ops, clipped to the parts of the band that skip no
	// glyph.
	stroke := func(ops []typeset.PathOp, s *typeset.Stroke) {
		path := &typeset.Path{Ops: ops, Stroke: s}
		if keep == nil {
			emit(path)
			return
		}
		var clip []typeset.PathOp
		for _, k := range keep {
			clip = append(clip, rectOps(typeset.Rect{X: k[0], Y: b0 - thick, Width: k[1] - k[0], Height: b1 - b0 + 2*thick})...)
		}
		emit(&typeset.Group{Clip: &typeset.Path{Ops: clip}, Content: []typeset.Fragment{path}})
	}
	switch dl.style {
	case css.DecorationDouble:
		second := top + 2*thick
		if !dl.under {
			second = top - 2*thick
		}
		rect(top, thick)
		rect(second, thick)
	case css.DecorationDotted, css.DecorationDashed:
		dash := []float64{thick, thick}
		if dl.style == css.DecorationDashed {
			dash = []float64{3 * thick, 3 * thick}
			if p.blink() {
				dash = blinkDashes(w, thick)
			}
		}
		phase := 0.0
		if od := officeDashes(dl.office, float64(dl.unit), thick); dl.under && od != nil {
			dash = od
			phase = dashPhase(od, dl.x-dl.x0)
		}
		mid := top + float64(thick/2)
		stroke([]typeset.PathOp{
			{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x0, Y: mid}}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x0 + w, Y: mid}}},
		}, &typeset.Stroke{Color: col, Width: thick, Dash: dash, DashPhase: phase})
	case css.DecorationWavy:
		if p.blink() {
			bw := blinkWave(thick, dl.under, dl.through)
			ops := bw.ops(l.x+dl.x0+p.dx+dl.dx, x0, x0+w, top+bw.offset)
			if keep == nil {
				keep = [][2]float64{{x0, x0 + w}}
			}
			stroke(ops, &typeset.Stroke{Color: col, Width: thick})
			return
		}
		if dl.zigzag {
			origin := l.x + dl.x0 + p.dx + dl.dx
			ops := zigzagOps(origin, x0, x0+w, top, zigzagUnit(thick))
			switch dl.office {
			case css.PowerPointWavyDouble:
				a := doubleWaveAmplitude(float64(dl.unit), thick)
				ops = append(zigzagStripOps(origin, x0, x0+w, top-a-zigzagGrid, a, zigzagGrid), zigzagStripOps(origin, x0, x0+w, top, a, zigzagGrid)...)
			case css.PowerPointWavy:
				ops = zigzagStripOps(origin, x0, x0+w, top, wavyAmplitude(float64(dl.unit), thick), zigzagGrid)
			case css.PowerPointWavyHeavy:
				a, s := heavyWave(float64(dl.unit), thick)
				ops = zigzagStripOps(origin, x0, x0+w, top, a, s)
			case css.OfficeUnderlineNone, css.WordDotted, css.PowerPointDotted, css.WordDash, css.PowerPointDash, css.WordDashLong, css.PowerPointDashLong, css.WordDotDash, css.PowerPointDotDash, css.WordDotDotDash, css.PowerPointDotDotDash:
			}
			path := &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: col}}
			if keep == nil {
				emit(path)
				return
			}
			var clip []typeset.PathOp
			for _, k := range keep {
				clip = append(clip, rectOps(typeset.Rect{X: k[0], Y: b0, Width: k[1] - k[0], Height: b1 - b0})...)
			}
			emit(&typeset.Group{Clip: &typeset.Path{Ops: clip}, Content: []typeset.Fragment{path}})
			return
		}
		stroke(waveOps(l.x+dl.x0+p.dx+dl.dx, x0, x0+w, top+float64(thick/2), thick), &typeset.Stroke{Color: col, Width: thick})
	case css.DecorationSolid:
		rect(top, thick)
	}
}

// officeDashes returns the dash array, in points, of an underline of
// Office kind k, thick points thick: Word's patterns in points whatever
// the size and the thickness, PowerPoint's in units of its single
// underline's thickness, unit points, or of thick for a unit of 0. The
// pattern starts with a dash at the underline's start and is cut where
// the underline ends. It returns nil for a kind of no dash pattern.
//
// # Corpus evidence
//
//   - litho/docx: run-underline, custom-xml-binding: Word draws Calibri
//     11 dotted and dottedHeavy underlines as dots and gaps of 1.5
//     points, the first dot at the run's start, the last cut at its end.
//   - litho/pptx: text-character-format: PowerPoint draws Calibri 14
//     dotted and dottedHeavy underlines as dots and gaps of 0.72 points,
//     its single underline's thickness.
//   - openxmlsdk/pptx: O14ISOStrict uDottedHeavy_rprU_UnderlineDottedHeavy
//     prints its Calibri 18 dottedHeavy underline in dots and gaps of
//     1.44 points, its single underline's thickness, 2.16 thick.
//   - probe, docx: d59b-docx-underline-kinds: Word draws dashedHeavy
//     underlines in Calibri, Times New Roman and Arial at 8 to 28 points,
//     regular and bold, 1.25 to 3 points thick, as dashes of 4 points and
//     gaps of 2, 42 of 42 runs; litho/docx run-underline draws Calibri 11
//     dash the same.
//   - probe, pptx: p58-pptx-underline-kinds: PowerPoint draws Calibri 36
//     dash underlines as dashes of 6.48 points and gaps of 4.32, three and
//     two of its single underline's 2.16; litho/pptx text-character-format
//     draws Calibri 14 dash and dashHeavy as 2.16 and 1.44.
//   - litho/docx: run-underline: Word draws Calibri 11 dashLong and
//     dashLongHeavy as dashes of 8 points and gaps of 4.
//   - probe, pptx: p58-pptx-underline-kinds: PowerPoint draws dashLong and
//     dashLongHeavy at Calibri 12, 18, 36 and 54 points as dashes of seven
//     units of its single underline and gaps of four (54 points: 25.2 and
//     14.4); litho/pptx text-character-format at 14 points 5.04 and 2.88.
//   - litho/docx: run-underline: Word draws Calibri 11 dotDash and
//     dashDotHeavy as a dash of 3 points and a dot of 1, each followed by
//     a gap of 1.
//   - probe, pptx: p58-pptx-underline-kinds: PowerPoint draws dotDash and
//     dotDashHeavy at Calibri 12, 18, 36 and 54 points as a dash of three
//     units and a dot of one, each followed by a gap of two;
//     openxmlsdk/pptx O14ISOStrict main_rpr_u_dotdash at 44 points 8.64,
//     5.76, 2.88 and 5.76.
//   - litho/docx: run-underline: Word draws Calibri 11 dotDotDash and
//     dashDotDotHeavy as a dash of 2.25 points and two dots of 0.75, each
//     followed by a gap of 0.75: dotDash's period of 6 points in eight
//     steps.
//   - probe, pptx: p58-pptx-underline-kinds: PowerPoint draws dotDotDash
//     and dotDotDashHeavy at Calibri 12, 18, 36 and 54 points as a dash of
//     three units and two dots of one, each followed by a gap of two;
//     litho/pptx text-character-format at 14 points the same.
//   - probe, docx: u01-docx-underline-patterns: Word draws dotted (1.5,
//     1.5), dash (4, 2), dashLong (8, 4), dotDash (3, 1, 1, 1) and
//     dotDotDash (2.25, then 0.75 five times), and each of their heavy
//     kinds, at the same lengths in points under Calibri 8, 16 and 28 and
//     Times New Roman 16, regular and bold.
func officeDashes(k css.OfficeUnderline, unit, thick float64) []float64 {
	if unit <= 0 {
		unit = thick
	}
	switch k {
	case css.WordDotted:
		return []float64{1.5, 1.5}
	case css.PowerPointDotted:
		return []float64{unit, unit}
	case css.WordDash:
		return []float64{4, 2}
	case css.PowerPointDash:
		return []float64{3 * unit, 2 * unit}
	case css.WordDashLong:
		return []float64{8, 4}
	case css.PowerPointDashLong:
		return []float64{7 * unit, 4 * unit}
	case css.WordDotDash:
		return []float64{3, 1, 1, 1}
	case css.PowerPointDotDash:
		return []float64{3 * unit, 2 * unit, unit, 2 * unit}
	case css.WordDotDotDash:
		return []float64{2.25, 0.75, 0.75, 0.75, 0.75, 0.75}
	case css.PowerPointDotDotDash:
		return []float64{3 * unit, 2 * unit, unit, 2 * unit, unit, 2 * unit}
	case css.OfficeUnderlineNone, css.PowerPointWavyDouble, css.PowerPointWavy, css.PowerPointWavyHeavy:
	}
	return nil
}

// dashPhase returns how far into dash pattern dash a line starts that
// lies at from the start of the pattern, 0 for none.
func dashPhase(dash []float64, at float64) float64 {
	var period float64
	for _, v := range dash {
		period += v
	}
	if !(at > 0) || !(period > 0) {
		return 0
	}
	return math.Mod(at, period)
}

// officeJoin is the underline a glyph run draws joined to the runs beside
// it ([css.Office.OfficeUnderlineLine]): start, the left edge of the line
// relative to the line box, where its pattern starts; top, its top below
// the baseline, thick, its thickness, in points, and unit the unit its
// pattern is measured in, which the run takes when moved reports them
// other than its own.
type officeJoin struct {
	origin            *box
	start, top, thick float64
	unit              float32
	moved             bool
}

// officeUnderline returns the underline item it of line l draws with
// decoration d joined to the runs beside it, false when it draws its own.
func (p *painter) officeUnderline(it *lineItem, l *lineBox, d deco) (officeJoin, bool) {
	if d.line == css.OfficeLineNone {
		return officeJoin{}, false
	}
	if p.joinLine != l {
		p.joinLine, p.joins = l, p.officeJoins(l)
	}
	j, ok := p.joins[it]
	return j, ok && j.origin == d.origin
}

// wordUnderlineGrid is the grid, in points, Word rounds the top and the
// thickness of an underline to.
const wordUnderlineGrid = 0.25

// powerPointJoin returns the top below the baseline, the thickness and
// the unit of the line PowerPoint draws under runs it joins
// ([css.OfficeLinePowerPoint]), from the means, each run counting by its
// width, of their single underlines' tops, of their lines' thicknesses
// and of their units, and the decoration d of the first run: the unit and
// the single top are the means on PowerPoint's grid; a heavy line
// ([css.OfficeLinePowerPointHeavy]) lies a unit above that top, one and a
// half units thick, rounded up for a solid line and down for another, and
// any other line is a unit thick.
//
// # Corpus evidence
//
//   - probe, pptx: u03-pptx-underline-mixed: under Calibri runs of 28 and
//     18 points (118.6 and 70.3 wide; single underlines 2.88 below the
//     baseline and 2.16 thick, and 2.16 and 1.44), and of 18 and 28 (76.7
//     and 109.0), PowerPoint draws one sng line 2.88 below and 2.16 thick,
//     one dash of 6.48 and 4.32 and one heavy line 3.6 thick: means of
//     2.61 and 1.89, and 2.58 and 1.86, rounded to 2.88 and 2.16. Under
//     18, 28 and 18 (50.1, 47.4 and 43.7) and 28 and 11 (118.6 and 88.1;
//     1.44 and 0.72 at 11), means of 2.40 and 1.68, and 2.27 and 1.55: one
//     line 2.16 below and 1.44 thick, dashes of 4.32 and 2.88, heavy 2.16;
//     12 of 12. The mean size, 24.4, would give 28's lines 1.44 thick.
func powerPointJoin(top, thick, unit float64, d deco) (float64, float64, float32) {
	snap := func(v float64) float64 { return float64(math.Round(v/zigzagGrid) * zigzagGrid) }
	u := max(snap(unit), zigzagGrid)
	top = snap(top)
	if d.line != css.OfficeLinePowerPointHeavy {
		if !(unit > 0) {
			return top, max(snap(thick), zigzagGrid), 0
		}
		return top, u, float32(u)
	}
	steps := float64(1.5 * math.Round(u/zigzagGrid))
	if d.style == css.DecorationSolid {
		steps = math.Ceil(steps)
	} else {
		steps = math.Floor(steps)
	}
	return top - u, float64(steps * zigzagGrid), float32(u)
}

// sameFace reports two styles that ask for one face, at any size: one
// first family, weight and style.
func sameFace(a, b *css.Style) bool {
	if len(a.FontFamilies) == 0 || len(b.FontFamilies) == 0 {
		return len(a.FontFamilies) == len(b.FontFamilies) && a.FontWeight == b.FontWeight && a.FontStyle == b.FontStyle
	}
	return a.FontFamilies[0] == b.FontFamilies[0] && a.FontWeight == b.FontWeight && a.FontStyle == b.FontStyle
}

// officeJoins returns, by glyph run, the underlines of line l that join
// the runs beside them ([css.Office.OfficeUnderlineLine]): runs that touch,
// of one baseline and one Office underline kind, style, colour and rule,
// each set by the same rule, of one place, thickness and unit, or under
// OfficeLineWord of one face. Their line starts at the first run's left
// edge; under OfficeLineWord it lies at the mean of their tops and of
// their thicknesses, each run counting by its width, rounded to Word's
// quarter-point grid, at least a step thick; under OfficeLinePowerPoint
// and OfficeLinePowerPointHeavy its unit and single underline's top are
// the means of the runs', on PowerPoint's grid ([powerPointJoin]). It
// returns nil when no run joins another.
//
// # Corpus evidence
//
//   - probe, docx: u01-docx-underline-patterns: Word draws dash, dashLong
//     and dotDash under "Lin" and "ed HHxx" in two runs as one pattern
//     from the first run's start, and under "Lined" at Calibri 11 and
//     " HHxx" at 16 as one pattern across both runs, one line 1.5 points
//     below the baseline and 1.0 thick: Calibri's single underline at
//     their mean size counted by width, 14.03 points (11's 1.25 and 0.75,
//     16's 1.75 and 1.0).
//   - litho/docx: run-underline: Word draws one single underline 2.25
//     points below the baseline, 1.25 thick, under "large" at Calibri 24
//     (48.0 wide; 2.75 and 1.5 alone) and " run." at 11 (20.8; 1.25 and
//     0.75), the mean of 20.07 points.
//   - probe, pptx: u02-pptx-underline-patterns: PowerPoint draws dash,
//     dotDash and dashLong under "Under" and "line underline" in two runs
//     as under one run: one pattern from the first run's start.
//   - probe, pptx: u03-pptx-underline-mixed: PowerPoint draws sng, dash
//     and heavy under Calibri runs of 28 and 18, 18 and 28, 18, 28 and 18,
//     and 28 and 11 points as one line each, 12 of 12 ([powerPointJoin]).
func (p *painter) officeJoins(l *lineBox) map[*lineItem]officeJoin {
	type run struct {
		at         int
		it         *lineItem
		d          deco
		color      typeset.Color
		top, thick float64
	}
	powerPoint := func(l css.OfficeUnderlineLine) bool {
		return l == css.OfficeLinePowerPoint || l == css.OfficeLinePowerPointHeavy
	}
	join := func(i int, it *lineItem) (run, bool) {
		if it.text == nil || it.text.Face == nil || it.box == nil || it.box.hidden || transposed(p.e.frameOf(it.box)) {
			return run{}, false
		}
		for _, d := range it.box.decos {
			if d.lines&css.Underline == 0 || d.line == css.OfficeLineNone {
				continue
			}
			g, ok := p.decoGeom(it, l, d, nil)
			if !ok {
				return run{}, false
			}
			return run{at: i, it: it, d: d, color: g.color, top: g.y[0] - it.baseline, thick: g.thick}, true
		}
		return run{}, false
	}
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-6 }
	joins := func(a, b run) bool {
		if b.at < len(p.cuts) && p.cuts[b.at] {
			return false
		}
		if math.Abs(a.it.x+a.it.w-b.it.x) > metricSlack || !near(a.it.baseline, b.it.baseline) {
			return false
		}
		if a.d.line != b.d.line || a.d.office != b.d.office || a.d.style != b.d.style || a.color != b.color {
			return false
		}
		if near(a.top, b.top) && near(a.thick, b.thick) && a.d.unit == b.d.unit {
			return true
		}
		return (a.d.line == css.OfficeLineWord || powerPoint(a.d.line)) && sameFace(a.it.box.st, b.it.box.st)
	}
	var out map[*lineItem]officeJoin
	var group []run
	flush := func() {
		if len(group) < 2 {
			group = group[:0]
			return
		}
		j := officeJoin{start: group[0].it.x, top: group[0].top, thick: group[0].thick, unit: group[0].d.unit}
		var w, top, thick, unit float64
		for _, r := range group {
			j.start = min(j.start, r.it.x)
			if !near(r.top, j.top) || !near(r.thick, j.thick) || r.d.unit != j.unit {
				j.moved = true
			}
			w += r.it.w
			top += float64(r.top * r.it.w)
			thick += float64(r.thick * r.it.w)
			u := float64(r.d.unit)
			unit += float64(u * r.it.w)
			if r.d.line == css.OfficeLinePowerPointHeavy {
				// The mean runs over the single underlines' tops.
				top += float64(u * r.it.w)
			}
		}
		switch {
		case !j.moved || !(w > 0):
			j.moved = false
		case powerPoint(group[0].d.line):
			j.top, j.thick, j.unit = powerPointJoin(top/w, thick/w, unit/w, group[0].d)
		default:
			snap := func(v float64) float64 { return float64(math.Round(v/wordUnderlineGrid) * wordUnderlineGrid) }
			j.top, j.thick = snap(top/w), max(snap(thick/w), wordUnderlineGrid)
		}
		if out == nil {
			out = make(map[*lineItem]officeJoin, len(group))
		}
		for _, r := range group {
			j.origin = r.d.origin
			out[r.it] = j
		}
		group = group[:0]
	}
	for i, it := range l.items {
		r, ok := join(i, it)
		if !ok {
			flush()
			continue
		}
		if len(group) > 0 && !joins(group[len(group)-1], r) {
			flush()
		}
		group = append(group, r)
	}
	flush()
	return out
}

// blinkDashes returns the dash array of a dashed decoration line w long
// and thick thick, as Blink strokes it (StyledStrokeData): dashes of three
// thicknesses and gaps of two, or of two and one from 3px up; the gap
// stretched or shrunk so the line starts and ends on a whole dash; two
// dashes scaled to fit a line too short for more, and a solid line for one
// too short for two.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 draws 200px
//     dashed underlines of 1, 2, 3, 4, 6 and 8px as 40, 20, 23, 17, 11 and
//     9 dashes of 3, 6, 6, 8, 12 and 16px, the first and last at the ends.
func blinkDashes(w, thick float64) []float64 {
	t := thick / css.Pt
	length, gap := 3*t, 2*t
	if t >= 3 {
		length, gap = 2*t, t
	}
	n := w / css.Pt
	switch {
	case n <= 2*length:
		return nil
	case n <= float64(2*length)+gap:
		k := n / (float64(2*length) + gap)
		return []float64{float64(length*k) * css.Pt, float64(gap*k) * css.Pt}
	}
	fewer := math.Floor((n + gap) / (length + gap))
	shortGap := (n - float64(fewer*length)) / (fewer - 1)
	longGap := (n - float64((fewer+1)*length)) / fewer
	g := longGap
	if longGap <= 0 || math.Abs(shortGap-gap) < math.Abs(longGap-gap) {
		g = shortGap
	}
	return []float64{length * css.Pt, g * css.Pt}
}

// wave is the curve of a wavy decoration line: one cubic Bézier a
// wavelength, both control points at its middle, control above and below
// its axis, the axis offset from the line's top.
type wave struct {
	length, control, offset float64
}

// waveCrest is how far a [wave] reaches from its axis, as a fraction of
// its control distance: the extremum of 3t(1-t)(1-2t), at t = (3-√3)/6.
const waveCrest = 0.28867513459481287

// blinkWave returns the wave of a decoration line thick thick, as Blink
// draws it (MakeWave): a wavelength of 1 + 2·round(2t + 0.5) pixels and a
// control distance of 0.5 + round(3t + 0.5) for a thickness of t pixels,
// at least 1; the axis half a pixel below the line's top, moved a
// thickness and a pixel down for an underline and up for an overline.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 draws wavy
//     underlines of 1, 2, 3, 4 and 6px with wavelengths of 7, 11, 15, 19
//     and 27px and crests 2.4, 4.2, 5.8, 7.7 and 11.1px apart, the first
//     half wave below its axis.
func blinkWave(thick float64, under, through bool) wave {
	t := max(1, thick/css.Pt)
	w := wave{
		length:  (1 + float64(2*math.Round(float64(2*t)+0.5))) * css.Pt,
		control: (0.5 + math.Round(float64(3*t)+0.5)) * css.Pt,
		offset:  0.5 * css.Pt,
	}
	switch {
	case through:
	case under:
		w.offset += thick + css.Pt
	default:
		w.offset -= thick + css.Pt
	}
	return w
}

// ops returns the curves of w from x0 to x1 about the axis at mid, whole
// wavelengths counted from origin, where a wave starts on its axis bound
// down: the caller clips them to x0 and x1.
func (w wave) ops(origin, x0, x1, mid float64) []typeset.PathOp {
	first := 0
	if x0 > origin {
		first = numeric.ClampInt((x0-origin)/w.length, 0, maxWaveSegments)
	}
	x := origin + float64(float64(first)*w.length)
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: mid}}}}
	for n := 0; n < maxWaveSegments && x < x1; n++ {
		c := x + float64(w.length/2)
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: c, Y: mid + w.control}, {X: c, Y: mid - w.control}, {X: x + w.length, Y: mid}}})
		x += w.length
	}
	return ops
}

// zigzagUnit returns the unit of a PowerPoint wave for a face whose
// underline is thick points thick: that thickness rounded to a hundredth
// of an inch, at least one.
//
// # Corpus evidence
//
//   - probe, pptx: Calibri 12, 18, 36 and 54 points, whose underline is
//     0.0654 em thick, print wavy underlines in units of 0.72, 1.44, 2.16
//     and 3.6 points.
func zigzagUnit(thick float64) float64 {
	return float64(max(math.Round(thick/zigzagGrid), 1) * zigzagGrid)
}

// zigzagGrid is PowerPoint's grid of a hundredth of an inch, in points.
const zigzagGrid = 0.72

// doubleWaveAmplitude returns how far each strip of a PowerPoint wavyDbl
// underline zigzags down and up ([css.PowerPointWavyDouble]): its unit,
// the single underline's thickness unit points or else thick, less a
// grid step, at least a step.
//
// # Corpus evidence
//
//   - probe, pptx: p58-pptx-underline-kinds: PowerPoint draws Calibri 12,
//     18, 36 and 54 wavyDbl underlines as two strips 0.72 points thick
//     zigzagging by 0.72, 0.72, 1.44 and 2.88 points, their single
//     underlines 0.72, 1.44, 2.16 and 3.6 thick; the lower strip's top at
//     the single underline's top, the upper one 1.44, 1.44, 2.16 and 3.6
//     points higher.
//   - openxmlsdk/pptx: O14ISOStrict main_rpr_u_wavydbl prints its Calibri
//     44 run's strips zigzagging by 2.16 points every 2.16, 0.72 thick,
//     under a single underline 2.88 thick.
func doubleWaveAmplitude(unit, thick float64) float64 {
	if unit <= 0 {
		unit = thick
	}
	return max(unit-zigzagGrid, zigzagGrid)
}

// wavyAmplitude returns how far the strip of a PowerPoint wavy underline
// zigzags down and up ([css.PowerPointWavy]): twice its unit, the single
// underline's thickness unit points or else thick, less a grid step, the
// strip one step thick over a band of two units.
//
// # Corpus evidence
//
//   - probe, pptx: u02-pptx-underline-patterns: PowerPoint draws Calibri
//     12, 14, 18, 36 and 54 wavy underlines as one strip 0.72 points thick
//     zigzagging by 0.72, 0.72, 2.16, 3.6 and 6.48 points at 45 degrees,
//     over bands of 1.44, 1.44, 2.88, 4.32 and 7.2, their single
//     underlines 0.72, 0.72, 1.44, 2.16 and 3.6 thick; litho/pptx
//     text-character-format draws its Calibri 14 wavy strip 1.44 tall.
//   - openxmlsdk/pptx: O14ISOStrict uWavy_rprU_UnderlineWavy prints its
//     Calibri 18 wave 2.88 points tall.
func wavyAmplitude(unit, thick float64) float64 {
	if unit <= 0 {
		unit = thick
	}
	return max(float64(2*zigzagUnit(unit))-zigzagGrid, zigzagGrid)
}

// heavyWave returns how far the strip of a PowerPoint wavyHeavy underline
// zigzags down and up and how thick it is ([css.PowerPointWavyHeavy]),
// from its unit, the single underline's thickness unit points or else
// thick, of t grid steps: a strip of half the unit rounded up, at least
// two steps, over a band of two units, at least a step taller than the
// strip.
//
// # Corpus evidence
//
//   - probe, pptx: u02-pptx-underline-patterns: PowerPoint draws Calibri
//     12, 14, 18, 36 and 54 wavyHeavy underlines as strips 1.44, 1.44,
//     1.44, 1.44 and 2.16 points thick zigzagging by 0.72, 0.72, 1.44,
//     2.88 and 5.04 at 45 degrees, over single underlines of 1, 1, 2, 3
//     and 5 steps of 0.72.
//   - probe, pptx: u03-pptx-underline-mixed: at Calibri 10, 20, 24, 28,
//     44 and 60 points, over single underlines of 1, 2, 2, 3, 4 and 5
//     steps, strips of 1.44, 1.44, 1.44, 1.44, 1.44 and 2.16 zigzagging
//     by 0.72, 1.44, 1.44, 2.88, 4.32 and 5.04, their bands starting where
//     the wavy underline's do at each size, 6 of 6.
func heavyWave(unit, thick float64) (amp, strip float64) {
	if unit <= 0 {
		unit = thick
	}
	t := math.Round(zigzagUnit(unit) / zigzagGrid)
	s := max(math.Ceil(t/2), 2)
	band := max(2*t, s+1)
	return float64((band - s) * zigzagGrid), float64(s * zigzagGrid)
}

// wavyLift returns how far above the single underline's top the band of
// a PowerPoint wavy underline starts ([css.PowerPointWavy]): half its unit,
// the single underline's thickness unit points or else thick, rounded up
// to the grid, which centres the band of two units on the single line.
//
// # Corpus evidence
//
//   - probe, pptx: u02-pptx-underline-patterns: the bands of Calibri 12,
//     14, 18, 36 and 54 wavy underlines start 1, 1, 1, 2 and 3 steps of
//     0.72 above the single underline's top at each size (2, 2, 3, 6 and
//     8 steps below the baseline), over single underlines of 1, 1, 2, 3
//     and 5 steps, 5 of 5; wavyHeavy's band starts at the same place.
func wavyLift(unit, thick float64) float64 {
	if unit <= 0 {
		unit = thick
	}
	return float64(math.Ceil(math.Round(zigzagUnit(unit)/zigzagGrid)/2) * zigzagGrid)
}

// zigzagOps returns the outline of a PowerPoint wave from x0 to x1, its
// phase starting at origin: a strip u tall whose top lies at top where
// the phase is an even number of units from origin and u lower an odd
// number, straight between.
//
// # Corpus evidence
//
//   - probe, pptx: PowerPoint prints a wavy underline as one filled
//     polygon whose top edge steps a unit along and a unit down, then up,
//     from the start of the run at the top of the band, its bottom edge a
//     unit below it, the band two units tall.
//   - openxmlsdk/pptx: O14ISOStrict/PowerPoint/uWavy_rprU_UnderlineWavy
//     prints its Calibri 18 run's wave 2.88 points tall.
func zigzagOps(origin, x0, x1, top, u float64) []typeset.PathOp {
	return zigzagStripOps(origin, x0, x1, top, u, u)
}

// zigzagStripOps returns the outline of a zigzag strip from x0 to x1, its
// phase starting at origin: strip tall, its top at top where the phase is
// an even number of amp from origin and amp lower an odd number, straight
// between.
func zigzagStripOps(origin, x0, x1, top, amp, strip float64) []typeset.PathOp {
	at := func(x float64) float64 {
		t := math.Mod((x-origin)/amp, 2)
		if t < 0 {
			t += 2
		}
		if t > 1 {
			t = 2 - t
		}
		return top + float64(t*amp)
	}
	xs := []float64{x0}
	k := 0
	if x0 > origin {
		k = numeric.ClampInt((x0-origin)/amp, 0, maxWaveSegments)
	}
	for n := 0; n < maxWaveSegments; n, k = n+1, k+1 {
		v := origin + float64(float64(k)*amp)
		if v >= x1 {
			break
		}
		if v > x0 {
			xs = append(xs, v)
		}
	}
	xs = append(xs, x1)
	ops := make([]typeset.PathOp, 0, 2*len(xs)+1)
	for i, x := range xs {
		kind := typeset.LineTo
		if i == 0 {
			kind = typeset.MoveTo
		}
		ops = append(ops, typeset.PathOp{Kind: kind, P: [3]typeset.Point{{X: x, Y: at(x)}}})
	}
	for i := len(xs) - 1; i >= 0; i-- {
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: xs[i], Y: at(xs[i]) + strip}}})
	}
	return append(ops, typeset.PathOp{Kind: typeset.ClosePath})
}

// waveOps returns the zigzag of a wavy line from x0 to x1 about mid, its
// vertices thick above and below mid every two thicknesses from origin,
// where it starts on mid: the runs of one decorating box drawn from one
// origin join into one wave. The last vertex moves back to x1.
func waveOps(origin, x0, x1, mid, thick float64) []typeset.PathOp {
	step := 2 * thick
	at := func(k int) (float64, float64) {
		switch {
		case k == 0:
			return origin, mid
		case k%2 == 1:
			return origin + float64(float64(k)*step), mid - thick
		}
		return origin + float64(float64(k)*step), mid + thick
	}
	// y returns the wave's height at x, between vertices k and k+1.
	y := func(x float64, k int) float64 {
		ax, ay := at(k)
		bx, by := at(k + 1)
		return ay + (by-ay)*(x-ax)/(bx-ax)
	}
	first := 0
	if x0 > origin {
		first = numeric.ClampInt((x0-origin)/step, 0, maxWaveSegments)
	}
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x0, Y: y(x0, first)}}}}
	for k, n := first+1, 0; n < maxWaveSegments; k, n = k+1, n+1 {
		vx, vy := at(k)
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: min(vx, x1), Y: vy}}})
		if vx >= x1 {
			break
		}
	}
	return ops
}

// maxWaveSegments bounds the segments of one wavy decoration line. Anti-DoS
// guard, not spec-mandated: a line item is at most a page wide, and 10,000
// segments draw a wave of one-point thickness 20,000 points long.
const maxWaveSegments = 10_000

// markerExtent returns the height the outside marker of the list item b
// takes at the top of its content when b has no line box to put it
// beside: the line it sets ([engine.markerLine]); 0 when b has a first
// line or no outside marker. b's content is at least that tall,
// which keeps its margins from collapsing through it. CSS Lists 3, 3.1
// leaves the place of a marker without a line to the user agent; this is
// Chromium's.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) draws the square of an
//     empty list item in Ahem 20px/40px centred in a 40px line at the
//     item's top and makes the item 40px tall; an item holding only a 5px
//     block is 40px tall too, the block at its top; one of list-style:
//     none stays 0px tall. A 15px image marker of an empty item stands on
//     the baseline of the line: at Ahem 40px/80px its bottom is 52px
//     below the item's top, and the item is 80px tall.
func (e *engine) markerExtent(b *box) float64 {
	if b.outside == nil {
		return 0
	}
	if _, ok := markerBaseline(b); ok {
		return 0
	}
	above, below := e.markerLine(b)
	return above + below
}

// markerLine returns the heights above and below its baseline of the line
// the outside marker of b sets when b has no line: the strut of the
// marker's style, its half-leading split as a line's is, grown above to
// hold a picture standing on the baseline.
func (e *engine) markerLine(b *box) (float64, float64) {
	mst := b.outside.st
	if mst == nil {
		mst = b.st
	}
	mt := e.faceMetrics(mst, b.lang)
	lh := e.lineHeight(mst, b.lang)
	up, _ := e.leading(lh - mt.Ascent - mt.Descent)
	above := mt.Ascent + up
	below := lh - above
	if p := b.outside.picture; p != nil {
		above = max(above, p.Height)
	}
	return above, below
}

// placeMarker lays out the outside marker of the list item b next to its
// first line box (CSS 2.1, 12.5): its end edge on the item's content edge,
// its baseline on the first line's.
func (e *engine) placeMarker(b *box) {
	m := b.outside
	if m == nil {
		return
	}
	rtl := b.st.Direction == css.RTL
	baseline, ok := markerBaseline(b)
	if m.picture != nil {
		gap := float64(e.fontSize(b.st) / 2)
		m.width = m.picture.Width + gap
		m.ascent = m.picture.Height
		if !ok {
			above, _ := e.markerLine(b)
			baseline = b.contentY() + above
		}
		left, right := e.markerEdges(b)
		m.x = left - m.width
		if rtl {
			m.x = right + gap
		}
		if m.boxW != 0 {
			m.x = markerX(b, m, m.picture.Width)
		}
		m.baseline, m.placed = baseline, true
		return
	}
	mst := m.st
	if mst == nil {
		mst = b.st
	}
	if m.runs == nil {
		style := e.textStyle(mst, b.lang)
		// The marker text runs in the item's direction: a right-to-left
		// item's suffix and its space come left of the number, between it
		// and the content, as Chromium draws them. Under
		// [Options.BrowserRules] the style is the ::marker's, whose own
		// direction sets the base direction of its isolated text (CSS
		// Pseudo 4, 3.2; CSS Lists 3, 3.1.1).
		dir := text.LeftToRight
		if rtl && !e.opts.BrowserRules || e.opts.BrowserRules && mst.Direction == css.RTL {
			dir = text.RightToLeft
		}
		runs := []text.ParagraphRun{{Text: m.text, Style: style}}
		if m.parts != nil {
			runs = make([]text.ParagraphRun, len(m.parts))
			for i, pt := range m.parts {
				runs[i] = text.ParagraphRun{Text: pt.text, Style: e.textStyle(pt.st, b.lang)}
			}
		}
		para, _, err := e.shape(runs, text.ParagraphOptions{Direction: dir})
		if err != nil {
			e.shapeFailed(err, "list marker", b.contentY())
			return
		}
		pl := para.Line(0, para.Len(), false)
		m.width = pl.Width
		for _, sp := range pl.Spans {
			if sp.Text != nil {
				m.runs = append(m.runs, sp.Text)
			}
		}
	}
	mt := e.faceMetrics(mst, b.lang)
	m.ascent = mt.Ascent
	if !ok {
		above, _ := e.markerLine(b)
		baseline = b.contentY() + above
	}
	if m.symbol {
		left, right := e.markerEdges(b)
		m.sym = e.symbolRect(b, mst, mt.Ascent, baseline, left, right)
		m.x, m.baseline, m.placed = m.sym.X, baseline, true
		return
	}
	left, right := e.markerEdges(b)
	m.x = left - m.width
	if rtl {
		m.x = right
	}
	if m.boxW != 0 {
		m.x = markerX(b, m, m.width)
	}
	m.baseline, m.placed = baseline, true
}

// ancestorOffsetY returns the vertical relative offsets of b's ancestors
// and of b itself.
func ancestorOffsetY(b *box) (float64, float64) {
	_, ay := ancestorOffset(b)
	_, oy := offset(b)
	return ay, oy
}
