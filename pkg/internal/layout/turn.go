package layout

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// principalMode returns the principal writing mode of the document whose
// root is root, the one its pages are laid out in: the root's writing
// mode, or, as CSS Writing Modes 4, 8 asks of an HTML document under
// [Options.BrowserRules], its body's, the first element child of the
// root as [viewportBox] takes it. An Office converter states the writing
// mode of its pages on the root itself (ODF 1.3, Part 3, 20.404
// style:writing-mode of a page layout).
func principalMode(root *Node, opts Options) css.WritingMode {
	if root == nil || root.Kind != Element || root.Style == nil {
		return css.HorizontalTB
	}
	if !opts.BrowserRules {
		return root.Style.WritingMode
	}
	if body := principalChild(root); body != nil {
		return body.Style.WritingMode
	}
	return root.Style.WritingMode
}

// SetWritingMode gives the tree under root the writing modes an Office
// document states on its pages, frames and table cells, which their
// content takes: the root and every node of a horizontal style below it
// take wm, the writing mode of the pages (ODF 1.3, Part 3, 20.404
// style:writing-mode of a page layout; ECMA-376 Part 1, 17.6.20
// textDirection of a section), and the horizontal nodes inside a node of
// a vertical mode take that node's mode, so that their text stands in
// its lines as the mode says ([css.TextOrientation]). A node takes a copy
// of its style, made once a style and mode; no style is written. A
// horizontal wm leaves the root as it is. It stops early, leaving the
// rest of the tree as it was, when ctx is done. The caller calls it on a
// finished tree, before [ShareStyles].
func SetWritingMode(ctx context.Context, root *Node, wm css.WritingMode) {
	if root == nil {
		return
	}
	type key struct {
		st *css.Style
		wm css.WritingMode
	}
	var done map[key]*css.Style
	// set gives n the mode around it, mode, and returns the mode its
	// content takes.
	set := func(n *Node, mode css.WritingMode) css.WritingMode {
		st := n.Style
		switch {
		case st == nil:
		case st.WritingMode != css.HorizontalTB:
			return st.WritingMode
		case mode != css.HorizontalTB:
			t, ok := done[key{st, mode}]
			if !ok {
				c := *st
				c.WritingMode = mode
				t = &c
				if done == nil {
					done = map[key]*css.Style{}
				}
				done[key{st, mode}] = t
			}
			n.Style = t
		}
		return mode
	}
	// The walk keeps one frame a level, so that it allocates as deep as
	// the tree is, not as wide: a frame's next is the index of the next
	// of its node's children, then its marker and its footnote body.
	type frame struct {
		n    *Node
		wm   css.WritingMode
		next int
	}
	stack := []frame{{root, set(root, wm), 0}}
	for visited := 1; len(stack) > 0; {
		f := &stack[len(stack)-1]
		var k *Node
		switch i := f.next; {
		case i < len(f.n.Children):
			k = f.n.Children[i]
		case i == len(f.n.Children):
			k = f.n.Marker
		case i == len(f.n.Children)+1:
			k = f.n.Footnote
		default:
			stack = stack[:len(stack)-1]
			continue
		}
		f.next++
		if k == nil {
			continue
		}
		if visited++; visited%shareCheckEvery == 0 && ctx.Err() != nil {
			return
		}
		if len(stack) > maxTreeDepth {
			// A tree past the layout's depth bound is cut there by the
			// layout as well.
			continue
		}
		stack = append(stack, frame{k, set(k, f.wm), 0})
	}
}

// principalChild returns the element of the document whose root is root
// that CSS Writing Modes 4, 8 takes the principal writing mode from: the
// first element child of the root, the body of an HTML document, content
// the root generates (::before) aside; nil when there is none.
func principalChild(root *Node) *Node {
	for _, k := range root.Children {
		if k != nil && k.Kind == Element && k.Style != nil && !k.Generated {
			return k
		}
	}
	return nil
}

// turnedOptions returns opts for a document of the vertical writing mode
// wm, its principal writing mode: its flow is laid out as a horizontal one
// on pages turned a quarter turn, whose width is the height of the paper
// and whose margins are the paper's turned with them, and each page is
// turned back onto the paper once laid out ([engine.turnPage]). The
// initial containing block is the turned page area: the viewport height
// is the paper's width.
//
// A single page ([Options.FitFirstPage] with [Options.ViewportHeight], the
// height of the paper's page area, set) grows along the block axis, which
// a vertical writing mode makes horizontal (CSS Writing Modes 4, 3.1 and
// 8: the principal writing mode decides the page progression, right to
// left in vertical-rl, left to right in vertical-lr): the page keeps the
// paper's height, along which its lines run and wrap, and is as wide as
// its content. The turned page box is as wide as the paper is tall and as
// long as the box the converter gave for a single page, and the layout
// trims its first page to the content along that length, which is the
// paper's width once turned back. The initial containing block is the
// paper's page area turned: its height is the width of the paper's area.
func turnedOptions(opts Options, wm css.WritingMode) Options {
	single := opts.FitFirstPage && opts.ViewportHeight > 0
	turn := func(pb PageBox) PageBox { return turnBox(pb, wm) }
	if single {
		// The converter's box is as tall as a single page may be, its
		// page area the paper's ViewportHeight tall: the paper is that
		// area and the box's own top and bottom margins.
		paperH := float64(opts.ViewportHeight+opts.Page.Margin[css.Top]) + opts.Page.Margin[css.Bottom]
		turn = func(pb PageBox) PageBox {
			sheet := pb.Height
			pb.Height = paperH
			t := turnBox(pb, wm)
			t.Height = sheet
			return t
		}
		paper := opts.Page
		paper.Height = paperH
		w, _ := areaOf(paper)
		opts.ViewportHeight = w
	}
	opts.Page = turn(opts.Page)
	if at := opts.PageAt; at != nil {
		opts.PageAt = func(i int) PageBox { return turn(at(i)) }
	}
	if pf := opts.PageFor; pf != nil {
		opts.PageFor = func(info PageInfo) PageBox { return turn(pf(info)) }
	}
	if !single {
		// The viewport height and a first page fitted to its content
		// measure the paper's height, along which a turned flow sets its
		// lines: the initial containing block is the turned page area.
		opts.ViewportHeight, opts.FitFirstPage = 0, false
	}
	return opts
}

// pageModeOptions returns opts for a document whose pages state the
// writing mode of their flow ([Options.PageModes]): each page box of a
// vertical writing mode is turned as [turnBox] turns it, its page laid
// out as a horizontal one and turned back onto the paper once laid out
// ([engine.turnPage]); a page box of horizontal-tb is the paper as it is.
func pageModeOptions(opts Options) Options {
	turn := func(pb PageBox) PageBox {
		if pb.WritingMode.Vertical() {
			return turnBox(pb, pb.WritingMode)
		}
		return pb
	}
	opts.Page = turn(opts.Page)
	if at := opts.PageAt; at != nil {
		opts.PageAt = func(i int) PageBox { return turn(at(i)) }
	}
	if pf := opts.PageFor; pf != nil {
		opts.PageFor = func(info PageInfo) PageBox { return turn(pf(info)) }
	}
	return opts
}

// pageTurn returns the writing mode page p turns its flow by onto the
// paper: its box's under [Options.PageModes], the document's principal
// one otherwise; HorizontalTB for a page laid out on the paper as it is.
func (e *engine) pageTurn(p int) css.WritingMode {
	if !e.opts.PageModes {
		return e.turn
	}
	return e.box(p).WritingMode
}

// turnBox returns the page box pb of the paper as the flow of a document
// of the vertical writing mode wm lays out on it: its sides turned as
// [turnSides] turns a box's.
func turnBox(pb PageBox, wm css.WritingMode) PageBox {
	t := pb
	t.Width, t.Height = pb.Height, pb.Width
	from := turnSides(wm)
	for i := range 4 {
		t.Margin[i] = pb.Margin[from[i]]
	}
	return t
}

// paperBox returns the page box of the paper a turned page box pb was
// made of.
func paperBox(pb PageBox, wm css.WritingMode) PageBox {
	t := pb
	t.Width, t.Height = pb.Height, pb.Width
	from := turnSides(wm)
	for i := range 4 {
		t.Margin[from[i]] = pb.Margin[i]
	}
	return t
}

// turnMatrix maps the page box pb as a turned flow lays it out onto the
// paper: a quarter turn clockwise, which puts the top of the flow on the
// right of the paper, counter-clockwise in sideways-lr, or reflected
// across the diagonal in vertical-lr ([transposed]).
func turnMatrix(pb PageBox, wm css.WritingMode) typeset.Matrix {
	if transposed(wm) {
		return typeset.Matrix{B: 1, C: 1}
	}
	if wm == css.SidewaysLR {
		return typeset.Matrix{B: -1, C: 1, F: pb.Width}
	}
	return typeset.Matrix{B: 1, C: -1, E: pb.Height}
}

// turnPoint returns the point (x, y) of the sheet of the turned page box
// pb, bleed included, on the paper's sheet.
func turnPoint(pb PageBox, wm css.WritingMode, x, y float64) (float64, float64) {
	if transposed(wm) {
		return y, x
	}
	if wm == css.SidewaysLR {
		return y, pb.Width + float64(2*pb.Bleed) - x
	}
	return pb.Height + float64(2*pb.Bleed) - y, x
}

// turnRect returns the rectangle r of the sheet of the turned page box pb
// on the paper's sheet.
func turnRect(pb PageBox, wm css.WritingMode, r typeset.Rect) typeset.Rect {
	x0, y0 := turnPoint(pb, wm, r.X, r.Y)
	x1, y1 := turnPoint(pb, wm, r.X+r.Width, r.Y+r.Height)
	return typeset.Rect{X: min(x0, x1), Y: min(y0, y1), Width: math.Abs(x1 - x0), Height: math.Abs(y1 - y0)}
}

// turnPage turns the page pg, laid out on the page box pb turned for the
// writing mode wm, onto the paper: the sheet's background and marks
// before index from, drawn on the turned sheet, and the content from that
// index on, drawn on the turned page box, go into groups that turn them,
// but the page-margin content in paper, laid out on the paper itself; the
// page takes the paper's size.
func (e *engine) turnPage(pg *typeset.Page, pb PageBox, wm css.WritingMode, from int, paper map[typeset.Fragment]bool) {
	sheet := pb
	sheet.Width, sheet.Height = pb.Width+float64(2*pb.Bleed), pb.Height+float64(2*pb.Bleed)
	out := make([]typeset.Fragment, 0, len(pg.Content))
	if from > 0 {
		out = append(out, &typeset.Group{Transform: turnMatrix(sheet, wm), Opacity: 1, Content: pg.Content[:from:from]})
	}
	m := turnMatrix(pb, wm)
	for i := from; i < len(pg.Content); {
		if paper[pg.Content[i]] {
			out = append(out, pg.Content[i])
			i++
			continue
		}
		j := i + 1
		for j < len(pg.Content) && !paper[pg.Content[j]] {
			j++
		}
		out = append(out, &typeset.Group{Transform: m, Opacity: 1, Content: pg.Content[i:j:j]})
		i = j
	}
	pg.Content = out
	pg.Width, pg.Height = pg.Height, pg.Width
}
