package svg

import (
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// rule is one style rule of a style sheet: a selector list and its
// declarations in source order.
type rule struct {
	sel   *css.Selector
	decls []declaration
}

// declaration is one property declaration as written.
type declaration struct {
	prop      string
	value     string
	important bool
}

// StyleSheet is a parsed style sheet whose rules apply to drawings through
// [Options.Sheets]. It is immutable, and safe to share between drawings
// and goroutines.
type StyleSheet struct {
	rules []rule
	// from is the style element the sheet was read from, which a drawing
	// holding it reads as its own.
	from *html.Node
}

// ParseStyleSheet parses the style sheet src of the style element from,
// at most the rules one drawing keeps.
func ParseStyleSheet(src string, from *html.Node) *StyleSheet {
	return &StyleSheet{rules: parseSheet(src, maxStyleRules, nil), from: from}
}

// Len returns the number of rules of the sheet.
func (s *StyleSheet) Len() int { return len(s.rules) }

// parseSheet splits a style sheet into its style rules (CSS Syntax 3,
// 5.3.3), at most limit of them. At-rules are dropped with their blocks:
// @media, @import and @font-face style nothing an SVG drawing needs here.
// dropped, unless nil, is called with the lower-case name of each, @
// included.
// A rule whose selector the selector engine refuses is dropped (CSS Syntax
// 3, 9).
func parseSheet(src string, limit int, dropped func(name string)) []rule {
	src = stripComments(src)
	var out []rule
	i := 0
	for i < len(src) && len(out) < limit {
		for i < len(src) && (isWSP(src[i]) || src[i] == ';') {
			i++
		}
		if i >= len(src) {
			break
		}
		// CDO and CDC tokens are skipped at the top level (CSS Syntax 3,
		// 5.4.1).
		if strings.HasPrefix(src[i:], "<!--") {
			i += 4
			continue
		}
		if strings.HasPrefix(src[i:], "-->") {
			i += 3
			continue
		}
		at := src[i] == '@'
		if at && dropped != nil {
			end := i + 1
			for end < len(src) && (src[end] == '-' || 'a' <= src[end]|0x20 && src[end]|0x20 <= 'z') {
				end++
			}
			dropped(strings.ToLower(src[i:end]))
		}
		open := scanTo(src, i, '{', ';')
		if open >= len(src) {
			break
		}
		if src[open] == ';' {
			// An at-rule without a block, such as @import.
			i = open + 1
			continue
		}
		end := matchBrace(src, open)
		prelude := strings.TrimSpace(src[i:open])
		body := src[open+1 : min(end, len(src))]
		i = end + 1
		if at {
			continue
		}
		sel, ok := css.ParseSelector(prelude)
		if !ok {
			continue
		}
		out = append(out, rule{sel: sel, decls: parseDeclarations(body)})
	}
	return out
}

// stripComments removes /* */ comments outside strings.
func stripComments(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' || c == '\'' {
			j := endString(s, i)
			b.WriteString(s[i:j])
			i = j - 1
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				break
			}
			i += end + 3
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// endString returns the index just past the string that starts at i.
func endString(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case q, '\n':
			return j + 1
		}
	}
	return len(s)
}

// scanTo returns the index of the first of a or b at or after i outside
// strings and parentheses, len(s) when there is none.
func scanTo(s string, i int, a, b byte) int {
	depth := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '"' || c == '\'':
			i = endString(s, i)
			continue
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case depth == 0 && (c == a || c == b):
			return i
		}
		i++
	}
	return len(s)
}

// matchBrace returns the index of the brace closing the one at open,
// len(s) when the block runs to the end.
func matchBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '"', '\'':
			i = endString(s, i) - 1
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

// parseDeclarations parses a declaration list, a rule's block or a style
// attribute (CSS Style Attributes, 3): name: value pairs separated by
// semicolons, each optionally !important. Property names are ASCII
// case-insensitive; an invalid declaration is dropped.
func parseDeclarations(s string) []declaration {
	s = stripComments(s)
	var out []declaration
	i := 0
	for i < len(s) {
		end := scanTo(s, i, ';', '}')
		part := s[i:min(end, len(s))]
		i = end + 1
		name, value, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		value = strings.TrimSpace(value)
		imp := false
		if k := strings.LastIndexByte(value, '!'); k >= 0 && strings.EqualFold(strings.TrimSpace(value[k+1:]), "important") {
			imp = true
			value = strings.TrimSpace(value[:k])
		}
		if name == "" || value == "" {
			continue
		}
		out = append(out, declaration{prop: name, value: value, important: imp})
	}
	return out
}

// styleText returns the text of a style element: its text and CDATA
// children joined.
func styleText(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return b.String()
}

// stylesWithin returns the style elements of root's tree, of any
// namespace, the content of its foreign objects included, as far as
// [maxDepth] and [maxElements] reach.
func stylesWithin(root *html.Node) map[*html.Node]bool {
	type item struct {
		n     *html.Node
		depth int
	}
	out := map[*html.Node]bool{}
	stack := []item{{root, 0}}
	for count := 0; len(stack) > 0 && count <= maxElements; count++ {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.n.Type == html.ElementNode && it.n.Data == "style" {
			out[it.n] = true
		}
		if it.depth >= maxDepth {
			continue
		}
		for c := it.n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode {
				stack = append(stack, item{c, it.depth + 1})
			}
		}
	}
	return out
}

// eachOuter calls f with the rules of each sheet of [Options.Sheets] that
// applies to the drawing, in order, as far as [maxStyleRules] reaches.
func (d *Document) eachOuter(f func([]rule)) {
	room := maxStyleRules
	for _, sh := range d.opts.Sheets {
		if room <= 0 {
			return
		}
		if sh == nil || d.own[sh.from] {
			continue
		}
		rs := sh.rules[:min(len(sh.rules), room)]
		f(rs)
		room -= len(rs)
	}
}
