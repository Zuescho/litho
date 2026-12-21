package office

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// MaxAltText caps the bytes of the text a Figure's alt repeats.
// Anti-DoS guard, not spec-mandated: a text box shows a few paragraphs,
// and a reader is told the first few thousand characters of a longer
// one.
const MaxAltText = 4096

// ShownText returns the text of nodes, its white space collapsed and a
// space between blocks, at most [MaxAltText] bytes cut at a character:
// the alt of a Figure that shows text, such as a text box. A text node
// with an ActualText reads as it, not as the characters it draws: a
// symbol font's codes drawn in OpenSymbol are private-use characters,
// which no Alt may hold (ISO 14289-2, 8.4.3). A replaced node reads as
// its Alt, what a reader is told of it: the string a WordArt draws as
// outlines, a picture's description; the Figure's Alt stands for all it
// encloses (ISO 32000-1, 14.9.3), so a picture's description must not be
// lost to it.
func ShownText(nodes []*layout.Node) string {
	var sb strings.Builder
	stack := slices.Clone(nodes)
	slices.Reverse(stack)
	for len(stack) > 0 && sb.Len() < MaxAltText {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case n == nil:
		case n.Kind == layout.Text && n.ActualText != "":
			sb.WriteString(n.ActualText)
		case n.Kind == layout.Text:
			sb.WriteString(n.Text)
		case n.Kind == layout.Replaced:
			if n.Alt != "" {
				if sb.Len() > 0 {
					sb.WriteByte(' ')
				}
				// The text after it is another word: a caption beside
				// a picture reads apart from its description.
				sb.WriteString(n.Alt)
				sb.WriteByte(' ')
			}
		case n.Kind == layout.LineBreak:
			sb.WriteByte(' ')
		default:
			if n.Style != nil && n.Style.Display != css.Inline && sb.Len() > 0 {
				sb.WriteByte(' ')
			}
			for i := len(n.Children) - 1; i >= 0; i-- {
				stack = append(stack, n.Children[i])
			}
		}
	}
	out := strings.Join(strings.Fields(sb.String()), " ")
	for len(out) > MaxAltText {
		_, size := utf8.DecodeLastRuneInString(out)
		out = out[:len(out)-size]
	}
	return out
}

// LinkedBox makes n, a box a hyperlink holds, a Figure described by the
// text it shows when it is a Div of that text: a Link holds inline content
// alone, never a paragraph (ISO 32000-2, 14.8.4.4.2; ISO 32005, Table 5),
// and the link stays on the whole box as drawn.
func LinkedBox(n *layout.Node) {
	if n.Role != "Div" {
		return
	}
	n.Role = "Figure"
	if n.Alt == "" {
		n.Alt = ShownText(n.Children)
	}
}

// HasText reports whether nodes hold text other than white space: the text
// a box shows as text, which a reader reads in the box's structure. A
// replaced node, a picture or text drawn as outlines, holds none.
func HasText(nodes []*layout.Node) bool {
	stack := slices.Clone(nodes)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case n == nil:
		case n.Kind == layout.Text:
			if strings.TrimSpace(n.Text) != "" || strings.TrimSpace(n.ActualText) != "" {
				return true
			}
		case n.Kind != layout.Replaced:
			stack = append(stack, n.Children...)
		}
	}
	return false
}

// Caption returns the text of a caption as a picture's alt: its white
// space collapsed, at most [MaxAltText] bytes cut at a character.
func Caption(text string) string {
	out := strings.Join(strings.Fields(text), " ")
	for len(out) > MaxAltText {
		_, size := utf8.DecodeLastRuneInString(out)
		out = out[:len(out)-size]
	}
	return out
}

// FigureSequence reports whether a caption numbered by the sequence name
// can caption a picture: any name but those an application gives the
// captions of other things, a table, an equation or text (Word's labels
// Table and Equation, LibreOffice's Table and Text), compared without
// case. A Word SEQ field (ECMA-376 Part 1, 17.16.5, SEQ) and an
// OpenDocument text:sequence (ODF 1.3 Part 3, 7.4.13) name their sequence
// so.
func FigureSequence(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "table", "equation", "text":
		return false
	}
	return true
}
