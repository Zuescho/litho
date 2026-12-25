package markdown

import (
	"sort"
	"strings"
)

// mark is the Markdown delimiter pair of an inline role.
type mark struct {
	open, close string
	// code marks a code span: its text is written as it reads, unescaped,
	// and holds no other mark (CommonMark, 6.1).
	code bool
}

// span is a run of the glyphs of a block that a mark wraps: [from, to) in
// the glyphs of the run.
type span struct {
	from, to int
	mark     mark
}

// interval is a span placed in the text of the block, [start, end) in bytes.
type interval struct {
	start, end int
	mark       mark
}

// nests reports whether iv either holds or sits within each interval of
// placed it overlaps: Markdown delimiters nest but cannot cross, and a code
// span holds text alone (CommonMark, 6.1).
func nests(placed []interval, iv interval) bool {
	for _, p := range placed {
		if iv.start >= p.end || p.start >= iv.end {
			continue
		}
		inside := iv.start >= p.start && iv.end <= p.end
		outside := iv.start <= p.start && iv.end >= p.end
		switch {
		case !inside && !outside:
			return false
		case inside && p.mark.code, outside && iv.mark.code:
			return false
		}
	}
	return true
}

// render writes text with the marks of placed around their intervals,
// escaping the text outside code spans.
func render(text string, placed []interval) string {
	type edge struct {
		at    int
		open  bool
		depth int // the interval's length, so outer marks open first and close last
		order int // the interval's place, which breaks a tie of depth
		mark  mark
	}
	edges := make([]edge, 0, 2*len(placed))
	for i, iv := range placed {
		edges = append(edges,
			edge{at: iv.start, open: true, depth: iv.end - iv.start, order: i, mark: iv.mark},
			edge{at: iv.end, open: false, depth: iv.end - iv.start, order: i, mark: iv.mark})
	}
	sort.SliceStable(edges, func(a, b int) bool {
		ea, eb := edges[a], edges[b]
		if ea.at != eb.at {
			return ea.at < eb.at
		}
		if ea.open != eb.open {
			return !ea.open // close the marks ending here before opening others
		}
		if ea.depth != eb.depth {
			return ea.open == (ea.depth > eb.depth)
		}
		return ea.open == (ea.order < eb.order)
	})
	var sb strings.Builder
	pos, inCode := 0, 0
	write := func(to int) {
		if inCode > 0 {
			sb.WriteString(text[pos:to])
		} else {
			sb.WriteString(escapeInline(text[pos:to]))
		}
		pos = to
	}
	for _, e := range edges {
		write(e.at)
		if e.open {
			sb.WriteString(e.mark.open)
			if e.mark.code {
				inCode++
			}
			continue
		}
		sb.WriteString(e.mark.close)
		if e.mark.code {
			inCode--
		}
	}
	write(len(text))
	return sb.String()
}

// linkDestination writes uri as a link destination (CommonMark, 6.3): in
// angle brackets when it holds a space, a parenthesis or a control
// character.
func linkDestination(uri string) string {
	if !strings.ContainsFunc(uri, func(r rune) bool { return r <= ' ' || r == '(' || r == ')' || r == '<' || r == '>' }) {
		return uri
	}
	return "<" + strings.NewReplacer("<", "%3C", ">", "%3E", "\n", "%0A", "\r", "%0D").Replace(uri) + ">"
}

// collapse reads every run of white space in s as one space, and trims it.
func collapse(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// inlineEscaper escapes the characters that open or close Markdown inline
// constructs (CommonMark, 2.4).
var inlineEscaper = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", `*`, `\*`, `_`, `\_`, `[`, `\[`, `]`, `\]`, `<`, `\<`,
)

func escapeInline(s string) string {
	return inlineEscaper.Replace(s)
}

// escapeLineStart escapes what would make the start of a paragraph's text
// read as another block: a heading, a block quote, a list item, a thematic
// break or a fenced code block (CommonMark, 4 and 5).
func escapeLineStart(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '#', '>', '=', '~', '|':
		return `\` + s
	case '-', '+':
		if len(s) == 1 || s[1] == ' ' || s[1] == s[0] {
			return `\` + s
		}
	}
	i := 0
	for i < len(s) && i < 9 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i < len(s) && (s[i] == '.' || s[i] == ')') && (i+1 == len(s) || s[i+1] == ' ') {
		return s[:i] + `\` + s[i:]
	}
	return s
}

// unescape removes the backslashes [escapeInline] and [escapeLineStart] add.
func unescape(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}
