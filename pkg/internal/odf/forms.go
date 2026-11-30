package odf

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// FormIndex maps each form:id and xml:id of the form elements under forms,
// an office:forms element (ODF 1.3, Part 3, 13.2), to the first element
// that carries it, in the order a depth-first walk from the last child
// meets them: the element a draw:control's draw:control attribute names
// (10.3.13). One walk serves every control: a walk per control would cost
// the controls times the forms. A nil forms gives an empty index.
func FormIndex(forms *Element) map[string]*Element {
	out := map[string]*Element{}
	stack := []*Element{forms}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if cur.Name.Space == NSForm {
			for _, id := range []string{cur.A(NSForm, "id"), cur.A(NSXML, "id")} {
				if _, seen := out[id]; id != "" && !seen {
					out[id] = cur
				}
			}
		}
		for _, k := range cur.Children {
			if !k.IsText() {
				stack = append(stack, k)
			}
		}
	}
	return out
}

// CheckedBox reports a form:checkbox that is checked: form:current-state,
// else form:state (ODF 1.3, Part 3, 19.255 and 19.268).
func CheckedBox(el *Element) bool {
	if v, ok := el.Lookup(NSForm, "current-state"); ok {
		return v == "checked"
	}
	return el.A(NSForm, "state") == "checked"
}

// maxAnnotationSpaces bounds the spaces one text:s of an annotation
// writes. Anti-DoS guard, not spec-mandated: text:c is an unbounded count,
// and a comment holds a few sentences.
const maxAnnotationSpaces = 10_000

// AnnotationText returns the text of an office:annotation's paragraphs
// (ODF 1.3, Part 3, 14.1), one a line, its lists' paragraphs included: a
// text:s as its spaces, a text:tab as a tab and a text:line-break as a
// line feed (6.1). Its dc:creator and dc:date are not text.
func AnnotationText(e *Element) string {
	var paras []string
	var walk func(*Element, int)
	walk = func(el *Element, depth int) {
		if depth > MaxDepth {
			return
		}
		for _, k := range el.Children {
			switch {
			case k.Is(NSText, "p"), k.Is(NSText, "h"):
				var sb strings.Builder
				annotationRun(k, &sb, depth+1)
				paras = append(paras, sb.String())
			case k.Is(NSText, "list"), k.Is(NSText, "list-item"), k.Is(NSText, "list-header"):
				walk(k, depth+1)
			}
		}
	}
	walk(e, 0)
	return strings.Join(paras, "\n")
}

// annotationRun writes the inline content of el to sb.
func annotationRun(el *Element, sb *strings.Builder, depth int) {
	if depth > MaxDepth {
		return
	}
	for _, k := range el.Children {
		switch {
		case k.IsText():
			sb.WriteString(k.Text)
		case k.Is(NSText, "s"):
			n := 1
			if v, err := intconv.Atoi(k.A(NSText, "c")); err == nil && v > 1 {
				n = min(v, maxAnnotationSpaces)
			}
			sb.WriteString(strings.Repeat(" ", n))
		case k.Is(NSText, "tab"):
			sb.WriteByte('\t')
		case k.Is(NSText, "line-break"):
			sb.WriteByte('\n')
		case k.Name.Space == NSText:
			annotationRun(k, sb, depth+1)
		}
	}
}
