package odt

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// maxDropLines caps the lines a drop cap spans. Anti-DoS guard, not
// spec-mandated: ODF 1.3, Part 3, 19.502 lets style:lines be any positive
// integer, Writer's dialog offers up to 10, and a letter as tall as more
// lines than a page holds draws nothing a reader gains.
const maxDropLines = 64

// maxDropChars caps the characters a drop cap holds. Anti-DoS guard, not
// spec-mandated: style:length (19.495) is any positive integer, Writer's
// dialog offers up to 10, and the letters are measured as one run.
const maxDropChars = 64

// dropCap makes the first characters of the paragraph content kids, whose
// runs are runs, the drop cap drop describes (ODF 1.3, Part 3, 17.6
// style:drop-cap): style:lines lines tall, of style:length characters or
// the first word, style:distance from the text, in the text style
// style:style-name laid over the run's. The letters float on the
// paragraph's start side, sized and placed as Writer draws them
// ([css.InitialLetter] Writer). A drop cap of one line, or of no
// characters, is no drop cap, and the paragraph keeps its letters in line,
// as Writer does.
func (b *builder) dropCap(kids []*layout.Node, runs []scriptRun, drop *odf.Element, rtl bool) []*layout.Node {
	lines, err := intconv.Atoi32(drop.A(odf.NSStyle, "lines"))
	if err != nil || lines < 2 {
		return kids
	}
	lines = min(lines, maxDropLines)
	word := drop.A(odf.NSStyle, "length") == "word"
	count := 1
	if v := drop.A(odf.NSStyle, "length"); v != "" && !word {
		n, err := intconv.Atoi32(v)
		if err != nil || n < 1 {
			return kids
		}
		count = min(n, maxDropChars)
	}
	byNode := make(map[*layout.Node]int, len(runs))
	for i, r := range runs {
		byNode[r.node] = i
	}
	r, _ := firstRun(kids, byNode, runs, 0)
	if r < 0 {
		return kids
	}
	run := &runs[r]
	if len(run.node.Children) != 1 || run.node.Children[0].Kind != layout.Text || run.node.Children[0].Text != run.text {
		// A run drawn through a symbol font's codes keeps its letters.
		return kids
	}
	letters, rest := cutDrop(run.text, count, word)
	if letters == "" || rest == "" && !slices.ContainsFunc(runs, func(o scriptRun) bool { return o.node != run.node && o.text != "" }) {
		// Letters that are the whole paragraph stand on its one line.
		return kids
	}
	t := run.t
	if parts, err := odf.SplitScripts(b.ctx, []string{letters}, rtl); err != nil {
		b.stop(err)
		return kids
	} else if len(parts) == 1 && len(parts[0]) > 0 {
		// The letters take the text properties of their first script.
		t = t.forScript(parts[0][0].Script)
	}
	if name := drop.A(odf.NSStyle, "style-name"); name != "" {
		t = b.spanText(t, name)
	}
	sv := baseValue()
	applyText(&sv, t, true)
	sv.Display = css.Block
	sv.Float = css.FloatLeft
	end := css.Right
	if rtl {
		sv.Float, end = css.FloatRight, css.Left
	}
	if d, ok := odf.Length(drop.A(odf.NSStyle, "distance")); ok && d > 0 {
		sv.Margin[end] = css.Pts(d)
	}
	sv.InitialLetter = css.InitialLetter{Size: float64(lines), Sink: lines, Writer: true, Word: word}
	st := b.share(&sv)
	letter := b.node(&layout.Node{Kind: layout.Element, Style: st, InitialLetter: true, Lang: t.langTag()})
	letter.Children = []*layout.Node{b.node(&layout.Node{Kind: layout.Text, Style: st, Text: letters})}
	run.text = rest
	run.node.Children[0].Text = rest
	out, _ := insertBefore(kids, run.node, letter, 0)
	return out
}

// firstRun returns the index in runs, which byNode indexes by node, of
// the first run of nodes in document order, in their inline boxes, that
// holds text, and whether a search should go on past nodes: -1 and false
// when something that shows comes first, as an as-character frame or
// white space, which hold no drop cap. Floating and positioned frames are
// out of the line and passed.
func firstRun(nodes []*layout.Node, byNode map[*layout.Node]int, runs []scriptRun, depth int) (int, bool) {
	for _, n := range nodes {
		if i, ok := byNode[n]; ok {
			switch {
			case runs[i].text == "":
				continue
			case strings.TrimSpace(runs[i].text) == "":
				return -1, false
			}
			return i, false
		}
		if n.Style != nil && (n.Style.Position == css.Absolute || n.Style.Float != css.FloatNone) {
			continue
		}
		if n.Kind == layout.Element && n.Style != nil && n.Style.Display == css.Inline && n.Footnote == nil && depth < odf.MaxDepth {
			if r, more := firstRun(n.Children, byNode, runs, depth+1); !more {
				return r, false
			}
			continue
		}
		return -1, false
	}
	return -1, true
}

// insertBefore returns nodes with add placed just before the node at,
// searched in nodes and their inline descendants, and whether at was
// found.
func insertBefore(nodes []*layout.Node, at, add *layout.Node, depth int) ([]*layout.Node, bool) {
	for i, n := range nodes {
		if n == at {
			out := make([]*layout.Node, 0, len(nodes)+1)
			out = append(append(append(out, nodes[:i]...), add), nodes[i:]...)
			return out, true
		}
		if depth < odf.MaxDepth && len(n.Children) > 0 {
			if kids, ok := insertBefore(n.Children, at, add, depth+1); ok {
				n.Children = kids
				return nodes, true
			}
		}
	}
	return nodes, false
}

// cutDrop splits s into the letters of a drop cap of count characters, or
// of its first word, and the rest. A character keeps the combining marks
// after it. A run that starts with white space has no drop cap.
func cutDrop(s string, count int, word bool) (letters, rest string) {
	if s == "" {
		return "", s
	}
	if r, _ := utf8.DecodeRuneInString(s); unicode.IsSpace(r) {
		return "", s
	}
	end := 0
	for n := 0; end < len(s); {
		r, size := utf8.DecodeRuneInString(s[end:])
		if word {
			if unicode.IsSpace(r) {
				break
			}
		} else if !unicode.Is(unicode.M, r) {
			if n == count {
				break
			}
			n++
		}
		end += size
	}
	return s[:end], s[end:]
}
