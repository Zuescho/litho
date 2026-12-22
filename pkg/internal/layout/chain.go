package layout

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// This file flows the content of a chain of linked boxes
// (css.Office.Chain) from one link into the next, as Writer flows the text
// of linked frames. The chain's content, its first link's children, is
// laid out on its own as a document whose pages are the links' content
// boxes, each as wide and as tall as its link's; each link then paints
// its page of that layout in its content box, and lays none of its own
// children out.

// maxChainLinks bounds the links of every chain of a document together.
// Anti-DoS guard, not spec-mandated: a chain of linked text boxes runs over
// a handful of frames, a newsletter's over a few dozen.
const maxChainLinks = 1000

// autoLinkHeight is the height a link without a definite height lays its
// share of the chain's content out in before it takes the height of what
// it holds: the tallest page box [Layout] accepts, 200 inches.
const autoLinkHeight = maxPageSide

// chainEndID marks the end of a chain's content, whose anchor gives the
// height a link without a definite height holds.
const chainEndID = "\x00chain-end"

// chainLink is what a link of a chain paints: its page of the chain's
// content, and the height its content box takes when its style gives
// none.
type chainLink struct {
	frags []typeset.Fragment
	// links are the external links of the link's page, in its content
	// box's coordinates.
	links []typeset.Link
	auto  bool
	h     float64
	// kids are the elements of the content's structure tree that start on
	// the link's page, and flow the chain's state every link of it shares.
	kids []*typeset.StructElem
	flow *chainFlow
}

// chainFlow is what the links of one chain share.
type chainFlow struct {
	// links are the links that paint content, and depth the levels of the
	// structure tree of the content.
	links []*chainLink
	depth int
	// tagged reports that the content keeps the elements its own layout
	// gave it, hung from the links' ([engine.hangChains]).
	tagged bool
}

// chainBox is the box a layout made of a link that paints content, and the
// levels of the structure tree down to its element.
type chainBox struct {
	b     *box
	depth int
}

// hangChains hangs the structure the content of each chain got in its own
// layout from the elements of its links: every link holds the elements
// that start in it, and one that runs on into the next link, a paragraph
// the boxes break, stays whole under the link it starts in, as one element
// holds content of several pages (ISO 32000-1, 14.7.2). The content of a
// chain one of whose links has no grouping element of its own to hold
// blocks, or was not generated, or whose tree would nest too deep, hangs
// from the links' elements themselves.
func (e *engine) hangChains() {
	made := map[*chainFlow]int{}
	for _, cb := range e.chained {
		cb.b.chain.flow.tagged = false
		if el := cb.b.elem; el != nil && groupingRoles[el.Role] && cb.b.node.Role == el.Role && cb.depth+cb.b.chain.flow.depth <= maxStructDepth {
			made[cb.b.chain.flow]++
		}
	}
	for _, cb := range e.chained {
		if cl := cb.b.chain; made[cl.flow] == len(cl.flow.links) {
			cl.flow.tagged = true
			cb.b.elem.Kids = append(cb.b.elem.Kids, cl.kids...)
		}
	}
}

// startKids gives each of links the kids of root, the structure tree of
// the chain's content, whose first content its page paints.
func startKids(root *typeset.StructElem, links []*chainLink) {
	top := map[*typeset.StructElem]*typeset.StructElem{}
	for _, k := range root.Kids {
		stack := []*typeset.StructElem{k}
		for len(stack) > 0 {
			el := stack[len(stack)-1]
			stack = append(stack[:len(stack)-1], el.Kids...)
			top[el] = k
		}
	}
	first := map[*typeset.StructElem]*chainLink{}
	for _, cl := range links {
		forEachParent(cl.frags, 0, func(el *typeset.StructElem) {
			if k := top[el]; k != nil && first[k] == nil {
				first[k] = cl
			}
		})
	}
	for _, k := range root.Kids {
		if cl := first[k]; cl != nil {
			cl.kids = append(cl.kids, k)
		}
	}
}

// forEachParent calls f with the element of every leaf of frags that has
// one; depth bounds the groups it descends.
func forEachParent(frags []typeset.Fragment, depth int, f func(*typeset.StructElem)) {
	if depth > MaxVectorDepth {
		return
	}
	for _, fr := range frags {
		var el *typeset.StructElem
		switch v := fr.(type) {
		case *typeset.Text:
			el = v.Parent
		case *typeset.Image:
			el = v.Parent
		case *typeset.Path:
			el = v.Parent
		case *typeset.Group:
			forEachParent(v.Content, depth+1, f)
		}
		if el != nil {
			f(el)
		}
	}
}

// linkNode is one link met in the tree: its node, its place in the chain.
type linkNode struct {
	n     *Node
	index int
}

// prepareChains lays out the content of every chain of linked boxes of the
// tree rooted at root and returns what each link paints. A chain whose
// first link has no definite width lays its content out in its first link
// as any box does.
func prepareChains(ctx context.Context, root *Node, fonts *text.Fonts, opts Options) map[*Node]*chainLink {
	chains := map[string][]linkNode{}
	var names []string
	count := 0
	type item struct {
		n     *Node
		depth int
	}
	stack := []item{{root, 0}}
	for len(stack) > 0 && count < maxChainLinks {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := it.n
		if n == nil || it.depth >= maxTreeDepth {
			continue
		}
		if n.Kind == Element && n.Style != nil && n.Style.Chain != "" {
			name := n.Style.Chain
			if _, ok := chains[name]; !ok {
				names = append(names, name)
			}
			chains[name] = append(chains[name], linkNode{n: n, index: n.Style.ChainIndex})
			count++
		}
		for _, v := range slices.Backward(n.Children) {
			stack = append(stack, item{v, it.depth + 1})
		}
	}
	if len(names) == 0 {
		return nil
	}
	out := map[*Node]*chainLink{}
	for _, name := range names {
		links := chains[name]
		slices.SortStableFunc(links, func(a, b linkNode) int { return cmp.Compare(a.index, b.index) })
		layoutChain(ctx, links, fonts, opts, out)
	}
	return out
}

// layoutChain lays the content of the chain whose links are links, in
// order, out across them and records what each paints in out. Under
// [css.Style.WordRules] the last link holds all the content the links
// before it have no room for, laid out past its bottom: the link's box
// cuts what overflows it, as Word prints a chain of linked text boxes.
//
// # Corpus evidence
//
//   - litho/docx shapes-textboxes: Word sets the first of six paragraphs
//     in the first of two linked 158.4 by 100.8 point text boxes, the
//     second and third in the second box, and cuts the third after its
//     second line at that box's bottom; the PDF holds the rest of the
//     text under the cut.
func layoutChain(ctx context.Context, links []linkNode, fonts *text.Fonts, opts Options, out map[*Node]*chainLink) {
	first := links[0].n
	var boxes []PageBox
	var nodes []*Node
	w := 0.0
	for i, l := range links {
		if i > 0 && l.index == links[i-1].index {
			// A second link at the same place stays empty.
			out[l.n] = &chainLink{}
			continue
		}
		lw, ok := linkWidth(l.n.Style)
		switch {
		case ok:
			w = lw
		case i == 0:
			return
		}
		h, ok := linkHeight(l.n.Style)
		out[l.n] = &chainLink{auto: !ok}
		if len(boxes) > 0 && boxes[len(boxes)-1].Height == autoLinkHeight {
			// The links after one that grows to its content stay empty.
			continue
		}
		if !ok {
			h = autoLinkHeight
		}
		boxes = append(boxes, PageBox{Width: max(w, 1), Height: max(h, 1)})
		nodes = append(nodes, l.n)
	}
	if k := len(nodes) - 1; k >= 0 && nodes[k].Style.WordRules > 0 {
		// Word lays the content its last link has no room for out below
		// the link's bottom, where the link's box cuts it.
		boxes[k].Height = autoLinkHeight
	}
	st := *first.Style
	st.Office = css.Office{}
	st.Position, st.Float, st.Display = css.Static, css.FloatNone, css.Block
	st.Width, st.Height = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
	st.MinHeight, st.MaxHeight = css.Pts(0), css.Dimension{Kind: css.None}
	st.Margin, st.Padding, st.Border = [4]css.Dimension{}, [4]css.Dimension{}, [4]css.Border{}
	st.BackgroundColor = css.Color{}
	st.ClearBackgroundImages()
	st.BoxShadow, st.Transform, st.ZIndex = nil, nil, css.ZIndex{}
	st.Translate, st.Rotate, st.Scale = nil, nil, nil
	st.PageAnchor, st.AnchorPage, st.PageClamp = false, 0, false
	end := &Node{Kind: Element, Style: &css.Style{Display: css.Block, Height: css.Pts(0)}, ID: chainEndID}
	content := &Node{Kind: Element, Style: &st, Children: append(slices.Clone(first.Children), end)}
	sub := opts
	sub.Page = boxes[0]
	sub.PageFor, sub.MarginContent, sub.MarginFront, sub.MarginLinks, sub.Placed, sub.Paginated, sub.FitFirstPage, sub.PageGroups = nil, nil, nil, nil, nil, nil, false, false
	sub.PageAt = func(i int) PageBox { return boxes[min(i, len(boxes)-1)] }
	sub.MaxPages = len(boxes) + 1
	res, err := Layout(ctx, content, fonts, sub)
	if err != nil {
		// Content too long for the links' pages, or a page cap: the chain
		// paints what the first pass could not; its first link lays its
		// content out alone.
		if opts.Logger != nil {
			opts.Logger.Debug("layout: chain laid out in its first link", slog.Any("error", err))
		}
		delete(out, first)
		return
	}
	flow := &chainFlow{depth: structDepth(res.Structure)}
	for i, n := range nodes {
		if i >= len(res.Pages) {
			break
		}
		cl := out[n]
		cl.flow = flow
		if depthOf(res.Pages[i].Content) < MaxVectorDepth {
			cl.frags = res.Pages[i].Content
			for _, l := range res.Pages[i].Links {
				// A link to a place in the chain's own layout has no
				// page of the document to point at.
				if l.URI != "" {
					cl.links = append(cl.links, l)
				} else if l.Parent != nil {
					// A Link element holds a link annotation (ISO
					// 32000-1, 14.8.4.4.2), which this one loses.
					l.Parent.Role = "Span"
				}
			}
			if len(cl.frags) > 0 {
				flow.links = append(flow.links, cl)
			}
		}
		if cl.auto {
			cl.h = 0
			if d, ok := res.Anchors[chainEndID]; ok && d.Page == i+1 {
				cl.h = d.Y
			} else if ok && d.Page > i+1 {
				cl.h = autoLinkHeight
			}
		}
	}
	startKids(res.Structure, flow.links)
}

// linkWidth returns the content width of a link from its style, false
// when the style gives none in points.
func linkWidth(st *css.Style) (float64, bool) {
	if st.Width.Kind != css.Points {
		return 0, false
	}
	w := st.Width.Value
	if st.BoxSizing == css.BorderBox {
		w -= st.Border[css.Left].Width + st.Border[css.Right].Width + pts(st.Padding[css.Left]) + pts(st.Padding[css.Right])
	}
	return w, w > 0
}

// linkHeight returns the content height of a link from its style, false
// when the style gives none in points.
func linkHeight(st *css.Style) (float64, bool) {
	if st.Height.Kind != css.Points {
		return 0, false
	}
	h := st.Height.Value
	if st.BoxSizing == css.BorderBox {
		h -= st.Border[css.Top].Width + st.Border[css.Bottom].Width + pts(st.Padding[css.Top]) + pts(st.Padding[css.Bottom])
	}
	return h, h > 0
}

// pts returns the length d in points, 0 for anything else.
func pts(d css.Dimension) float64 {
	if d.Kind == css.Points {
		return d.Value
	}
	return 0
}

// chainContent paints the share of its chain's content the link b holds
// in its content box, with its external links. The leaves of a tagged
// chain ([engine.hangChains]) keep the elements and the order the content's
// own layout gave them.
func (p *painter) chainContent(b *box) {
	if b.chain == nil || len(b.chain.frags) == 0 || b.hidden {
		return
	}
	x, y := b.contentX()+p.dx, b.contentY()+p.dy
	g := &typeset.Group{Opacity: 1, Transform: typeset.Matrix{A: 1, D: 1, E: x, F: y}, Content: b.chain.frags}
	page := p.e.monoPage(y, b.h)
	tagged := b.chain.flow.tagged && !p.artifact && p.capture == nil && !inLeader(b)
	if tagged {
		if p.mono >= 0 {
			page = p.mono
		}
		c := p.holder(b, true)
		d := &ditem{frag: g, y0: y, y1: y + b.h, page: page}
		c.kids = append(c.kids, d)
		p.e.chargeEmitted(d)
	} else {
		g.Content = adopt(b.chain.frags, b.elem, 0)
		orderOwned(g, p.orderOf(b), 0)
		p.emit(b, true, g, y, y+b.h, page)
	}
	for _, l := range b.chain.links {
		r := typeset.Rect{X: x + l.Rect.X, Y: y + l.Rect.Y, Width: l.Rect.Width, Height: l.Rect.Height}
		lk := &link{href: l.URI}
		if tagged {
			lk.elem, lk.contents, lk.described = l.Parent, l.Contents, true
		}
		p.links = append(p.links, pendingLink{lk: lk, rect: r})
	}
}

// warnCutText records a warning for each kind of Office box that cuts
// text it has no room for: a box that clips at its content box's top
// and bottom (css.ClipContentTopBottom), a text box of a fixed height or
// a link of a chain of linked text boxes, holding text whose letters lie
// below its content box's bottom, or below the bottom edge of the page a
// box anchored to a page is drawn on,
// up to more than a third of their font size above the baseline
// ([hiddenText]), so that they are hidden or cut through their middle.
// The cut is the source application's, which prints the box the same way;
// the warning says the text is not in the PDF. Descenders and the foot
// of letters reaching past the bottom are not reported, nor spaces.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/LinkedTextBoxes.docx: the last of its
//     linked text boxes runs past the page's bottom edge, where its last
//     three lines fall, which Word fits above it.
//   - openxmlsdk/docx O15Conformance/WD/CommentExTest/.../Comment042.docx:
//     its two text boxes of 56.25 points cut a dozen lines each, as Word
//     prints them.
//   - libreoffice/docx ooxmlexport/dml-textshape.docx: its 8-point labels
//     pass their boxes' bottom by 0.4 points, their descenders alone, and
//     read whole.
func (e *engine) warnCutText(root *box) {
	type item struct {
		b     *box
		depth int
		// page is the page of the nearest page-anchored box around b,
		// -1 for none.
		page int
	}
	var chained, fixed bool
	stack := []item{{root, 0, -1}}
	for len(stack) > 0 && (!chained || !fixed) {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		b := it.b
		if b == nil || it.depth >= maxTreeDepth {
			continue
		}
		if b.pageAnchored {
			it.page = b.anchorPage
		}
		if b.st != nil && b.st.ClipOnly() && b.st.OverflowClipMargin.Box == css.ClipContentTopBottom && !b.hidden {
			cut := b.contentY() + b.h
			if p := it.page; p >= 0 && e.paginating() {
				// A box anchored to a page, drawn on that page alone,
				// loses what runs past its bottom edge too; a box in the
				// flow is drawn on each page it crosses.
				pb := e.box(p)
				cut = min(cut, e.pageTop(p)-pb.Margin[css.Top]+pb.Height)
			}
			switch {
			case b.chain != nil && !chained:
				if y, ok := textBelow(b.chain.frags, cut-b.contentY(), 0); ok {
					chained = true
					e.warnOnce(warn.TextNotLaidOut, warn.Omitted, "the last box of a chain of linked text boxes leaves out the text it has no room for", b.contentY()+y)
				}
			case b.chain == nil && !fixed:
				if y, ok := linesBelow(b, cut); ok {
					fixed = true
					e.warnOnce(warn.TextNotLaidOut, warn.Omitted, "a text box of a fixed height leaves out the text it has no room for", y)
				}
			}
			continue
		}
		for _, k := range slices.Backward(b.kids) {
			stack = append(stack, item{k, it.depth + 1, it.page})
		}
	}
}

// linesBelow returns the flow position of the baseline of the first line
// under the box b whose text or inline box cut hides, false for none: text
// as [hiddenText] says, an inline box whose upper half lies below cut.
func linesBelow(b *box, cut float64) (float64, bool) {
	type item struct {
		b     *box
		depth int
	}
	stack := []item{{b, 0}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.b == nil || it.b.hidden || it.depth >= maxTreeDepth {
			continue
		}
		for _, l := range it.b.lines {
			y := l.y + l.baseline
			for _, li := range l.items {
				if li.text != nil && hiddenText(li.text, y, cut) || li.atomic != nil && y-float64(li.ascent/2) > cut+eps {
					return y, true
				}
			}
		}
		for _, k := range slices.Backward(it.b.kids) {
			stack = append(stack, item{k, it.depth + 1})
		}
	}
	return 0, false
}

// textBelow returns the baseline, in the coordinates of frags, of the
// first text of frags that cut hides ([hiddenText]), false for none;
// depth bounds the groups it descends.
func textBelow(frags []typeset.Fragment, cut float64, depth int) (float64, bool) {
	if depth >= MaxVectorDepth {
		return 0, false
	}
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if hiddenText(v, v.Origin.Y, cut) {
				return v.Origin.Y, true
			}
		case *typeset.Group:
			if v.Transform.A != 1 || v.Transform.B != 0 || v.Transform.C != 0 || v.Transform.D != 1 {
				continue
			}
			if y, ok := textBelow(v.Content, cut-v.Transform.F, depth+1); ok {
				return y + v.Transform.F, true
			}
		}
	}
	return 0, false
}

// hiddenText reports whether a cut at cut hides the letters of the run t
// whose baseline lies at baseline: the cut lies a third of t's font size
// or more above the baseline, through or above the middle of a lowercase
// letter, and t draws a character other than a space.
func hiddenText(t *typeset.Text, baseline, cut float64) bool {
	if baseline-t.Size/3 <= cut+eps {
		return false
	}
	for i := range t.Glyphs {
		if strings.TrimSpace(t.GlyphText(i)) != "" {
			return true
		}
	}
	return false
}
