package odt

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// trailingBlanks takes the decorations off the spaces that end a line of
// kids, the paragraph's children, before a line break or the paragraph's
// end, under settings.xml's MsWordCompTrailingBlanks, in a paragraph of
// alignment align that is not justified; end reports a paragraph aligned
// to its end. Writer gives such spaces a portion of their own, a hole,
// which draws no underline, overline or line-through and no background;
// under MsWordUlTrailSpace it draws its decorations under one space. So
// the first trailing space keeps the decorations it shares with the
// letter before it, and a line of spaces alone keeps its decorations
// under its first two spaces, under its first alone when end-aligned or
// without MsWordUlTrailSpace. litho hangs the spaces of an end-aligned
// line past its end, where the layout draws no decoration, and keeps the
// decorations of spaces after a tab, where Writer keeps them under two.
//
// In a justified paragraph Writer underlines every trailing space while
// half the width of the line's text before them plus their own width
// stays under k times the line's width, k between 0.4885 and 0.4903, and
// else one or two spaces. litho does not build that rule: the layout
// draws the decorations of a justified line's trailing spaces up to the
// line box's end alone, as it does every line under
// [css.Office.WriterLines].
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, start-, centre-
//     and end-aligned paragraphs of Liberation Sans 10.5 pt print no
//     underline, overline, line-through or highlight under 5 to 200
//     trailing spaces after a word, nor under 20 before a line break; an
//     underlined run of a word and 20 spaces prints its underline under
//     the word and one space; underlined paragraphs of spaces alone print
//     it under two spaces start- or centre-aligned, under one end-aligned
//     or without MsWordUlTrailSpace; with MsWordCompTrailingBlanks false
//     every trailing space that fits the line is underlined.
func (b *builder) trailingBlanks(kids []*layout.Node, align css.TextAlign, end bool) []*layout.Node {
	if !b.compTrailingBlanks || align == css.AlignJustify {
		return kids
	}
	// The runs of each line, in order, a line break closing one; content
	// other than a run of text stops the spaces that end the line.
	root := &layout.Node{Children: kids}
	line := make([]leaf, 0, 8)
	var lines [][]leaf
	var walk func(n *layout.Node, depth int)
	walk = func(n *layout.Node, depth int) {
		for i, k := range n.Children {
			switch {
			case k.Kind == layout.LineBreak:
				lines = append(lines, line)
				line = make([]leaf, 0, 8)
			case k.Style != nil && (k.Style.Position == css.Absolute || k.Style.Float != css.FloatNone):
			case textRun(k):
				line = append(line, leaf{n, i})
			case k.Kind == layout.Element && len(k.Children) > 0 && depth < odf.MaxDepth:
				walk(k, depth+1)
			case k.Kind == layout.Element && k.Footnote == nil && k.Style != nil && k.Style.Display == css.Inline:
				// An anchor or another empty inline box takes no room.
			default:
				line = append(line, leaf{nil, 0})
			}
		}
	}
	walk(root, 0)
	lines = append(lines, line)
	keepAlone := 1
	if b.ulTrailSpace && !end {
		keepAlone = 2
	}
	repl := map[*layout.Node][]*layout.Node{}
	for _, line := range lines {
		// Count the trailing spaces back to the line's last other content.
		last := len(line) - 1
		for last >= 0 && line[last].parent != nil && strings.Trim(leafText(line[last]), " ") == "" {
			last--
		}
		keep := 0
		switch {
		case last < 0:
			keep = keepAlone
		case line[last].parent == nil || strings.HasSuffix(strings.TrimRight(leafText(line[last]), " "), "\t"):
			continue
		case b.ulTrailSpace && sameDecorations(line, last):
			keep = 1
		}
		from := max(last, 0)
		for _, lf := range line[from:] {
			if lf.parent == nil {
				continue
			}
			run := lf.parent.Children[lf.i]
			s := run.Children[0].Text
			cut := 0
			if lf == line[from] && last >= 0 {
				cut = len(strings.TrimRight(s, " "))
				if cut == len(s) {
					continue
				}
			}
			k := min(keep, len(s)-cut)
			keep -= k
			cut += k
			if cut == len(s) || bare(run.Style) {
				continue
			}
			var parts []*layout.Node
			if cut > 0 {
				parts = append(parts, b.cloneRun(run, s[:cut], run.Style))
			}
			st := *run.Style
			st.TextDecoration, st.BackgroundColor = 0, css.Color{}
			repl[run] = append(parts, b.cloneRun(run, s[cut:], b.share(&st)))
		}
	}
	if len(repl) == 0 {
		return kids
	}
	var rewrite func(n *layout.Node, depth int)
	rewrite = func(n *layout.Node, depth int) {
		var out []*layout.Node
		for i, k := range n.Children {
			if r, ok := repl[k]; ok {
				if out == nil {
					out = append(make([]*layout.Node, 0, len(n.Children)+1), n.Children[:i]...)
				}
				out = append(out, r...)
				continue
			}
			if depth < odf.MaxDepth && len(k.Children) > 0 && k.Kind == layout.Element {
				rewrite(k, depth+1)
			}
			if out != nil {
				out = append(out, k)
			}
		}
		if out != nil {
			n.Children = out
		}
	}
	rewrite(root, 0)
	return root.Children
}

// leaf is a child of a paragraph's line: the run at index i of parent,
// or other content when parent is nil.
type leaf struct {
	parent *layout.Node
	i      int
}

// sameDecorations reports the first space that ends line drawn in the
// decorations of the letter before it, the last of the run at index last.
func sameDecorations(line []leaf, last int) bool {
	if strings.HasSuffix(leafText(line[last]), " ") {
		return true
	}
	if last+1 >= len(line) {
		return false
	}
	a, b := line[last].run().Style, line[last+1].run().Style
	return a.TextDecoration == b.TextDecoration && a.TextDecorationStyle == b.TextDecorationStyle && a.TextDecorationColor == b.TextDecorationColor
}

// run returns the run lf.
func (lf leaf) run() *layout.Node {
	return lf.parent.Children[lf.i]
}

// leafText returns the text of the run lf.
func leafText(lf leaf) string {
	return lf.run().Children[0].Text
}

// textRun reports n a run [builder.runNode] made: an inline box of one
// text node in its own style.
func textRun(n *layout.Node) bool {
	return n.Kind == layout.Element && len(n.Children) == 1 && n.Children[0].Kind == layout.Text && n.Children[0].Style == n.Style && n.Style != nil
}

// bare reports a style that draws nothing under or across its text.
func bare(st *css.Style) bool {
	return st.TextDecoration == 0 && st.BackgroundColor.A == 0
}

// cloneRun returns a copy of the run n holding the text s in the style
// st.
func (b *builder) cloneRun(n *layout.Node, s string, st *css.Style) *layout.Node {
	c, t := *n, *n.Children[0]
	t.Text, t.Style = s, st
	c.Style, c.Children = st, []*layout.Node{b.node(&t)}
	return b.node(&c)
}

// endAligned reports the alignment align of a paragraph, rtl when it runs
// right to left, setting its lines against their end.
func endAligned(align css.TextAlign, rtl bool) bool {
	return align == css.AlignEnd || align == css.AlignRight && !rtl || align == css.AlignLeft && rtl
}
