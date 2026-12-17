package layout

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestTurn_VerticalRoot lays a document whose root is vertical-rl out on
// pages turned a quarter turn (CSS Writing Modes 4, 8: the principal
// writing mode is the root's): its block flow runs from the right edge of
// the paper to the left one and breaks onto the next page there, as
// Chromium prints it, on pages of the paper's size.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) prints fifteen
//     paragraphs of a vertical-rl root on five 5 by 3 inch pages, each
//     page's first line at its right margin.
func TestTurn_VerticalRoot(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	kid := func(c css.Color) *Node { return el(sty(wm, width(2), bg(c))) }
	root := el(sty(wm), el(sty(wm), kid(lime), kid(blue), kid(lime), kid(blue)))
	res := runWith(t, root, Options{Page: page(6, 4), BrowserRules: true})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	if pg := res.Pages[0]; pg.Width != px(6) || pg.Height != px(4) {
		t.Errorf("page of %v by %v, want the paper's", pg.Width, pg.Height)
	}
	assertPixels(t, res, 1, `
		GGBBGG
		GGBBGG
		GGBBGG
		GGBBGG`)
	assertPixels(t, res, 2, `
		____BB
		____BB
		____BB
		____BB`)
}

// TestTurn_OfficeVerticalRoot lays a document whose root an Office
// converter styles vertical-rl out on turned pages without the browser
// rules, the root's own writing mode deciding, as a page layout of
// style:writing-mode tb-rl asks (ODF 1.3, Part 3, 20.404); a document
// whose root is horizontal and whose first child is vertical keeps its
// pages, the body rule of CSS Writing Modes 4, 8 being HTML's. The
// Office converters state sizes in the text's own axes: a height is a
// block size.
func TestTurn_OfficeVerticalRoot(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	kid := func(c css.Color) *Node { return el(sty(wm, height(2), bg(c))) }
	root := el(sty(wm), kid(lime), kid(blue), kid(lime), kid(blue))
	res := runWith(t, root, Options{Page: page(6, 4)})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		GGBBGG
		GGBBGG
		GGBBGG
		GGBBGG`)
	flat := el(sty(), el(sty(wm, height(1), bg(lime))))
	if res := runWith(t, flat, Options{Page: page(6, 4)}); len(res.Pages) != 1 || res.Pages[0].Width != px(6) {
		t.Errorf("a horizontal root turned its pages")
	}
}

// TestTurn_PageModes lays each named page out in the writing mode its
// page box states ([Options.PageModes]), as a word processor lays each
// section in its own text direction: the vertical-rl section's block
// flow runs from the right edge of a turned page, the horizontal one
// after it down a page of the paper as it is, whatever the root's mode.
//
// # Corpus evidence
//
//   - litho/docx: intl-vertical-text prints in Word its tbRl section on a
//     landscape page in columns from the right, and the lrTb section after
//     it on a portrait page in horizontal lines.
func TestTurn_PageModes(t *testing.T) {
	t.Parallel()
	named := func(name string) func(*css.Style) { return func(s *css.Style) { s.Page = name } }
	section := func(mode css.WritingMode, name string, c css.Color) *Node {
		st := sty(named(name))
		st.WritingMode = mode
		return el(st, el(sty(height(2), bg(c))))
	}
	for _, rootMode := range []css.WritingMode{css.VerticalRL, css.HorizontalTB} {
		root := el(sty(func(s *css.Style) { s.WritingMode = rootMode }),
			section(css.VerticalRL, "v", lime), section(css.HorizontalTB, "h", blue), section(css.VerticalRL, "v2", lime))
		pf := func(info PageInfo) PageBox {
			pb := page(6, 4)
			if info.Name != "h" {
				pb.WritingMode = css.VerticalRL
			}
			return pb
		}
		res := runWith(t, root, Options{Page: pf(PageInfo{Name: "v"}), PageFor: pf, PageModes: true})
		if len(res.Pages) != 3 {
			t.Fatalf("root %v: %d pages, want 3", rootMode, len(res.Pages))
		}
		for i, pg := range res.Pages {
			if pg.Width != px(6) || pg.Height != px(4) {
				t.Errorf("root %v: page %d of %v by %v, want the paper's", rootMode, i+1, pg.Width, pg.Height)
			}
		}
		assertPixels(t, res, 1, `
			____GG
			____GG
			____GG
			____GG`)
		assertPixels(t, res, 2, `
			BBBBBB
			BBBBBB
			______
			______`)
		assertPixels(t, res, 3, `
			____GG
			____GG
			____GG
			____GG`)
	}
}

// TestTurn_PageModesVerticalLR lays a page of vertical-lr out under
// [Options.PageModes] without the browser rules as a word processor lays
// a section of text direction tbLrV out: its lines stack from the left
// margin, and its glyph runs are reflected back so that they read top to
// bottom.
//
// # Corpus evidence
//
//   - probe, docx: vert-other-directions prints in Word its tbLrV section
//     on a landscape page in a column at the left margin, 74.2 to 84.6
//     points across, read top to bottom from the top margin, the
//     ideographs upright and the Latin on its side; vert-other-directions-m15,
//     in compatibility mode 15, in columns at 74.2 to 84.6 and 89.0 to
//     99.0, the second to the right of the first.
func TestTurn_PageModesVerticalLR(t *testing.T) {
	t.Parallel()
	lr := func(s *css.Style) { s.WritingMode = css.VerticalLR; s.Page = "lr" }
	flat := func(s *css.Style) { s.Page = "h" }
	red := sty(lr, font(2), fg(red))
	root := el(sty(), el(sty(flat), el(sty(height(2), bg(blue)))), el(sty(lr, font(2)), txt(red, "XX XXX")))
	pf := func(info PageInfo) PageBox {
		pb := page(6, 7)
		if info.Name == "lr" {
			pb.WritingMode = css.VerticalLR
		}
		return pb
	}
	res := runWith(t, root, Options{Page: pf(PageInfo{Name: "h"}), PageFor: pf, PageModes: true})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 2, `
		RRRR__
		RRRR__
		RRRR__
		RRRR__
		__RR__
		__RR__
		______`)
	for _, r := range texts(res, 2) {
		if strings.TrimSpace(r.text) != "" && !r.run.Mirror {
			t.Errorf("run %q not reflected back", r.text)
		}
	}
}

// TestSetWritingMode checks that SetWritingMode gives a tree the writing
// mode of its pages and of its turned boxes: horizontal nodes, a marker's
// included, take a copy of their style in the mode around them, one copy
// a style and mode, a box of another vertical mode passing its own to its
// content, and no style is written.
func TestSetWritingMode(t *testing.T) {
	t.Parallel()
	shared := sty()
	own := sty(func(s *css.Style) { s.WritingMode = css.SidewaysLR })
	item := el(sty(), txt(shared, "a"))
	item.Marker = el(sty(), txt(shared, "1."))
	cell := el(own, el(shared, txt(shared, "c")))
	root := el(sty(), el(shared, txt(shared, "b")), cell, item)
	SetWritingMode(context.Background(), root, css.VerticalRL)
	if shared.WritingMode != css.HorizontalTB {
		t.Fatalf("a style was written")
	}
	var walk func(n *Node, want css.WritingMode)
	copies := map[*css.Style]bool{}
	walk = func(n *Node, want css.WritingMode) {
		if n.Style.WritingMode != want {
			t.Errorf("node %q of writing mode %v, want %v", n.Text, n.Style.WritingMode, want)
		}
		if n.Kind == Text {
			copies[n.Style] = true
		}
		for _, k := range n.Children {
			walk(k, want)
		}
		if n.Marker != nil {
			walk(n.Marker, want)
		}
	}
	walk(root.Children[0], css.VerticalRL)
	walk(item, css.VerticalRL)
	walk(cell, css.SidewaysLR)
	if root.Style.WritingMode != css.VerticalRL {
		t.Errorf("root of writing mode %v, want vertical-rl", root.Style.WritingMode)
	}
	// The texts of the shared style hold one copy of it a writing mode.
	if len(copies) != 2 {
		t.Errorf("%d copies of the shared text style, want 2", len(copies))
	}
	flat := el(sty(), el(own, el(shared, txt(shared, "d"))))
	SetWritingMode(context.Background(), flat, css.HorizontalTB)
	if flat.Style.WritingMode != css.HorizontalTB || flat.Children[0].Children[0].Style.WritingMode != css.SidewaysLR {
		t.Errorf("a horizontal page did not keep its root and turn the box's content")
	}
}

// TestTurn_VerticalLRRoot lays a vertical-lr root out on pages reflected
// across their diagonal: its block flow runs from the left edge of the
// paper to the right one, the lines of vertical-lr stacking left to right
// (CSS Writing Modes 4, 3.1), and its glyph runs are reflected back so
// that they read as text set top to bottom.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) draws the first column
//     of a vertical-lr root at the left margin, 8px from the left and top
//     edges of an 800 by 600 window.
func TestTurn_VerticalLRRoot(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalLR }
	kid := func(c css.Color) *Node { return el(sty(wm, width(2), bg(c))) }
	root := el(sty(wm), el(sty(wm), kid(lime), kid(blue), kid(lime), kid(blue)))
	res := runWith(t, root, Options{Page: page(6, 4), BrowserRules: true})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		GGBBGG
		GGBBGG
		GGBBGG
		GGBBGG`)
	assertPixels(t, res, 2, `
		BB____
		BB____
		BB____
		BB____`)
	text := el(sty(wm), el(sty(wm), txt(sty(wm), "X")))
	runs := texts(runWith(t, text, Options{Page: page(20, 20), BrowserRules: true}), 1)
	if len(runs) != 1 || !runs[0].run.Mirror {
		t.Errorf("%d runs, want one reflected", len(runs))
	}
}
