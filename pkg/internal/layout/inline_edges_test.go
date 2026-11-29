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
