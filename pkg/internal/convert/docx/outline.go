package docx

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxOutlineTitleRunes caps an outline entry's title. Anti-DoS guard, not
// spec-mandated: a heading's text is a line.
const maxOutlineTitleRunes = 512

// outline returns the bookmark tree of the headings, in document order,
// each nested under the closest preceding heading of a higher level: the
// outline levels of the paragraphs (17.3.1.20), as LibreOffice exports
// them. A heading that landed on no page or draws no text is left out.
func outline(headings []heading, anchors map[string]typeset.Dest) []typeset.Outline {
	type entry struct {
		o     typeset.Outline
		level int
		kids  []*entry
	}
	var roots, stack []*entry
	for _, h := range headings {
		dest, ok := anchors[h.node.ID]
		if !ok {
			continue
		}
		title := headingTitle(h.node)
		if title == "" {
			continue
		}
		e := &entry{o: typeset.Outline{Title: title, Dest: dest}, level: h.level}
		for len(stack) > 0 && stack[len(stack)-1].level >= h.level {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			roots = append(roots, e)
		} else {
			top := stack[len(stack)-1]
			top.kids = append(top.kids, e)
		}
		stack = append(stack, e)
	}
	// The tree is at most nine levels deep, one an outline level.
	var flatten func([]*entry) []typeset.Outline
	flatten = func(es []*entry) []typeset.Outline {
		if len(es) == 0 {
			return nil
		}
		out := make([]typeset.Outline, len(es))
		for i, e := range es {
			out[i] = e.o
			out[i].Kids = flatten(e.kids)
		}
		return out
	}
	return flatten(roots)
}

// headingTitle returns the text a heading's subtree draws, its marker's
// label first and a space after it, whitespace collapsed, at most
// [maxOutlineTitleRunes] characters.
//
// # Corpus evidence
//
//   - litho/docx numbering-headings: Word titles the bookmark of a heading
//     numbered "1.1" followed by a tab "1.1 Section heading 1.1".
func headingTitle(n *layout.Node) string { return nodeTitle(n, true) }

// nodeTitle returns the text n's subtree draws, whitespace collapsed, at
// most [maxOutlineTitleRunes] characters, its marker's label first when
// label is set.
func nodeTitle(n *layout.Node, label bool) string {
	var b strings.Builder
	stack := []*layout.Node{n}
	if label && n.Marker != nil {
		stack = append(stack, &layout.Node{Kind: layout.LineBreak}, n.Marker)
	}
	for len(stack) > 0 && b.Len() < 4*maxOutlineTitleRunes {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch cur.Kind {
		case layout.Text:
			b.WriteString(cur.Text)
		case layout.LineBreak:
			b.WriteByte(' ')
		case layout.Replaced:
			if cur.Style.Float != css.FloatNone || cur.Style.Position == css.Absolute {
				// An anchored picture's description is no more the
				// heading's title than an anchored drawing's text.
				continue
			}
			b.WriteString(cur.Alt)
		case layout.Element:
			if cur.Footnote != nil || cur != n && (cur.Style.Float != css.FloatNone || cur.Style.Position == css.Absolute) {
				// A note's body and an anchored drawing's text are not
				// the heading's title, as LibreOffice bookmarks it.
				continue
			}
			for _, v := range slices.Backward(cur.Children) {
				stack = append(stack, v)
			}
		}
	}
	s := strings.Join(strings.Fields(strings.NewReplacer("\u200b", "", "\u00a0", " ").Replace(b.String())), " ")
	if utf8.RuneCountInString(s) > maxOutlineTitleRunes {
		r := []rune(s)
		s = strings.TrimSpace(string(r[:maxOutlineTitleRunes]))
	}
	return s
}
