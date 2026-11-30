package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

func TestInlineEdges_EmptyPieces(t *testing.T) {
	// An inline box split by a block: its first piece draws no end edge
	// and makes no line; its last piece makes a line as tall as the box,
	// with no half-leading of its own (CSS 2.1, 9.2.1.1, 9.4.2 and
	// 10.8.1).
	sp := inlineSty(func(s *css.Style) {
		s.FontSize = px(4)
		s.Border[css.Right] = css.Border{Width: px(4), Style: css.Solid, Color: lime}
		s.Margin[css.Right] = css.Pts(px(-4))
	})
	small := func(s *css.Style) { s.FontSize = px(4) }
	tests := []struct {
		name string
		root *Node
	}{
		{"split by a block", doc(el(sty(width(4), bg(red), small), el(sp, txt(sp, " "), el(sty(small)), txt(sp, " "))))},
		{"empty", doc(el(sty(width(4), bg(red), small), el(sp)))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertPixels(t, run(t, tt.root, page(6, 6)), 1, `
				GGGG__
				GGGG__
				GGGG__
				GGGG__
				______
				______`)
		})
	}
}

// TestInlineEdges_ClonedPieces locks that each piece of an inline box split
// by a block draws its start and end edges when the box clones its
// decorations (CSS Fragmentation 3, 5.4), and only the outer ones when it
// slices them (CSS 2.1, 9.2.1.1).
func TestInlineEdges_ClonedPieces(t *testing.T) {
	tests := []struct {
		name  string
		brk   css.BoxDecorationBreak
		lines string
	}{
		{"clone", css.DecorationClone, "RKKR__\nRKKR__\nBBBBBB\nRKKR__\nRKKR__\n______"},
		{"slice", css.DecorationSlice, "RKK___\nRKK___\nBBBBBB\nKKR___\nKKR___\n______"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sp := inlineSty(func(s *css.Style) {
				s.FontSize = px(2)
				s.BoxDecorationBreak = tt.brk
				for _, side := range []css.Side{css.Left, css.Right} {
					s.Border[side] = css.Border{Width: px(1), Style: css.Solid, Color: red}
				}
			})
			small := func(s *css.Style) { s.FontSize = px(2) }
			root := doc(el(sty(width(6), small), el(sp, txt(sp, "X"), el(sty(height(1), bg(blue))), txt(sp, "X"))))
			assertPixels(t, run(t, root, page(6, 6)), 1, tt.lines)
		})
	}
}

// TestInlineEdges_ClonedAtLineBreaks locks that an inline box broken
// across lines draws its start and end edges on every line when it clones
// its decorations (CSS Fragmentation 3, 5.4): the line after a break
// starts with the start edge, and the line before it ends with the end
// edge after its content, past the line's end when it does not fit, as
// Chromium prints it; under slice, only the box's first and last lines
// draw them.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints a highlighted phrase over three
//     lines, a gradient tag over two and a nested pair over two with
//     their padding, borders, margins, radii and backgrounds on every
//     line, the end edge of a full line past the line's end; litho prints
//     them 7,421 of 176,800 pixels apart at 96 dpi, every line broken
//     where Chromium breaks it.
func TestInlineEdges_ClonedAtLineBreaks(t *testing.T) {
	tests := []struct {
		name  string
		brk   css.BoxDecorationBreak
		lines string
	}{
		{"clone", css.DecorationClone, "RKKKKR__\nRKKKKR__\nRKKKKR__\nRKKKKR__\n________"},
		{"slice", css.DecorationSlice, "RKKKK___\nRKKKK___\nKKKKR___\nKKKKR___\n________"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sp := inlineSty(func(s *css.Style) {
				s.FontSize = px(2)
				s.BoxDecorationBreak = tt.brk
				for _, side := range []css.Side{css.Left, css.Right} {
					s.Border[side] = css.Border{Width: px(1), Style: css.Solid, Color: red}
				}
			})
			small := func(s *css.Style) { s.FontSize = px(2) }
			root := doc(el(sty(width(8), small), el(sp, txt(sp, "XX XX"))))
			assertPixels(t, run(t, root, page(8, 5)), 1, tt.lines)
		})
	}
}

// A box that clones its decorations takes its cloned edges in its
// container's min-content width: the line before a soft wrap inside it
// ends with its end edges, the line after starts with its start edges,
// the space that hangs at the wrap left out but not the edges around it
// (CSS Fragmentation 3, 5.4; CSS Sizing 3, 5.1); a forced break inside it
// splits it alike, an empty fragment before the break keeping both edges.
//
// # Corpus evidence
//
//   - wpt: css/css-sizing/clone-intrinsic-size, which Chromium 156 prints
//     identical to its reference.
func TestInlineEdges_ClonedInMinContent(t *testing.T) {
	sp := func() *css.Style {
		return inlineSty(func(s *css.Style) {
			s.BoxDecorationBreak = css.DecorationClone
			s.Border[css.Left] = css.Border{Width: px(1), Style: css.Solid, Color: red}
			s.Border[css.Right] = css.Border{Width: px(2), Style: css.Solid, Color: red}
		})
	}
	minContent := func(s *css.Style) { s.Width = css.Dimension{Kind: css.MinContent} }
	tests := []struct {
		name string
		kids func() []*Node
		want float64
	}{
		// "aa" 20 plus edges 3, then the second box's start edge 1 and
		// end edge 2 around its hanging space.
		{"soft wrap", func() []*Node {
			a, b := sp(), sp()
			return []*Node{el(a, txt(a, "aa")), el(b, txt(b, " aa"))}
		}, 26},
		{"forced break", func() []*Node {
			a, b := sp(), sp()
			return []*Node{el(a, txt(a, "aa")), el(b, &Node{Kind: LineBreak, Style: b}, txt(b, "aa"))}
		}, 26},
		{"inside one box", func() []*Node {
			a := sp()
			return []*Node{el(a, txt(a, "aaa aaa"))}
		}, 33},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rb := boxes(t, doc(el(sty(minContent), tt.kids()...)), page(100, 100))
			if got := kid(t, rb, 0, 0).w / css.Pt; !near(got, tt.want) {
				t.Errorf("min-content width %v px, want %v", got, tt.want)
			}
		})
	}
}
