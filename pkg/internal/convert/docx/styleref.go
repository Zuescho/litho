package docx

import (
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxStyleRefParas caps the body paragraphs recorded for STYLEREF fields.
// Anti-DoS guard, not spec-mandated: a running head refers to the
// headings of a document, a few hundred in a long book; a paragraph past
// the cap is not found and the field keeps its cached result.
const maxStyleRefParas = 100_000

// styleRefs resolves the STYLEREF fields of a document (ECMA-376 Part 1,
// 17.16.5.59): the body paragraphs of the styles they name, where they
// landed once the body is laid out, and the fields of the body waiting
// for the paragraphs after them.
type styleRefs struct {
	// names holds the styles the fields name, lower-cased.
	names map[string]bool
	// paras are the body paragraphs of those styles, in document order.
	paras []refPara
	// anchors holds where each paragraph landed, by its node's ID, once
	// the body is laid out ([pages.place]).
	anchors map[string]typeset.Dest
	// body holds the fields of the body, resolved once the body is read.
	body []bodyRef
}

// refPara is a paragraph a STYLEREF field may show: its first block and
// its style's name and ID, lower-cased.
type refPara struct {
	node     *layout.Node
	name, id string
}

// bodyRef is a STYLEREF field of the body: the text node its result
// fills, what it asks and how many recorded paragraphs precede it.
type bodyRef struct {
	text   *layout.Node
	ref    styleRef
	before int
}

// styleRef is a STYLEREF instruction: the style it names, lower-cased,
// and its switches (17.16.5.59): \l the last paragraph of the style on
// the page, \n, \r and \w the paragraph's number instead of its text,
// \t that number without its text, \p "above" or "below".
type styleRef struct {
	style                         string
	last, number, suppress, place bool
}

// parseStyleRef reads a STYLEREF instruction, false for another field.
// The style is named by its name, as Word writes it, or by its ID.
func parseStyleRef(instr string) (styleRef, bool) {
	args := fieldArgs(instr)
	if len(args) < 2 || !strings.EqualFold(args[0], "STYLEREF") {
		return styleRef{}, false
	}
	var r styleRef
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == `\*` || a == `\#` || a == `\@`:
			i++
		case strings.EqualFold(a, `\l`):
			r.last = true
		case strings.EqualFold(a, `\n`), strings.EqualFold(a, `\r`), strings.EqualFold(a, `\w`):
			r.number = true
		case strings.EqualFold(a, `\t`):
			r.suppress = true
		case strings.EqualFold(a, `\p`):
			r.place = true
		case strings.HasPrefix(a, `\`):
		case r.style == "":
			r.style = strings.ToLower(strings.TrimSpace(a))
		}
	}
	return r, r.style != ""
}

// scanStyleRefs reads the styles the STYLEREF fields of the body and of
// the headers and footers name, and sets d.refs when one does. The
// headers and footers parsed are kept for the pages ([document.hfRoots]).
func (d *document) scanStyleRefs() {
	names := map[string]bool{}
	d.collectStyleRefs(d.root, names)
	rels, err := d.pkg.Relationships(d.ctx, d.main)
	if err != nil {
		// A package whose main part's relationships do not read has no
		// header to scan; the sections say so as they read them.
		d.stop(err)
	}
	for _, rel := range rels {
		if rel.External || rel.Type != ooxml.RelHeader && rel.Type != ooxml.RelFooter {
			continue
		}
		d.collectStyleRefs(d.hfRoot(rel.Target), names)
	}
	if len(names) > 0 {
		d.refs = &styleRefs{names: names}
	}
}

// hfRoot returns the parsed root of a header or footer part, nil when it
// does not parse, reading it once.
func (d *document) hfRoot(part string) *ooxml.Element {
	if r, ok := d.hfRoots[part]; ok {
		return r
	}
	if d.hfRoots == nil {
		d.hfRoots = map[string]*ooxml.Element{}
	}
	r, err := d.part(part)
	if err != nil {
		if !d.stop(err) {
			d.warn(warn.PartMalformed, warn.Omitted, "a header or footer does not parse and is left out")
		}
		r = nil
	}
	d.hfRoots[part] = r
	return r
}

// collectStyleRefs adds to names the styles the STYLEREF fields of the
// tree root name: complex fields (17.16.18), whose instruction may span
// several instrText runs, and simple ones (17.16.19).
func (d *document) collectStyleRefs(root *ooxml.Element, names map[string]bool) {
	if root == nil {
		return
	}
	var open []*strings.Builder
	stack := []*ooxml.Element{root}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e.Space == w {
			switch e.Local {
			case "fldChar":
				switch attrOr(e, "fldCharType") {
				case "begin":
					if len(open) < maxOpenFields {
						open = append(open, &strings.Builder{})
					}
				case "separate", "end":
					if len(open) > 0 {
						if r, ok := parseStyleRef(open[len(open)-1].String()); ok {
							names[r.style] = true
						}
						open[len(open)-1].Reset()
						if attrOr(e, "fldCharType") == "end" {
							open = open[:len(open)-1]
						}
					}
				}
				continue
			case "instrText":
				if len(open) > 0 && open[len(open)-1].Len() < 4096 {
					open[len(open)-1].WriteString(e.Text)
				}
				continue
			case "fldSimple":
				if r, ok := parseStyleRef(attrOr(e, "instr")); ok {
					names[r.style] = true
				}
			}
		}
		for i := len(e.Children) - 1; i >= 0; i-- {
			stack = append(stack, e.Children[i])
		}
	}
}

// styleKeys returns the names a paragraph of style id answers to,
// lower-cased: its name and its ID.
func (d *document) styleKeys(id string) (name, lowID string) {
	lowID = strings.ToLower(id)
	if st := d.styles.byID[id]; st != nil {
		name = strings.ToLower(st.name)
	}
	return name, lowID
}

// recordStyleRef records n, the first block of a body paragraph of style
// id, when a STYLEREF field names its style.
func (d *document) recordStyleRef(s *story, n *layout.Node, id string) {
	r := d.refs
	if r == nil || !d.inBody || s.part != d.main || d.nested != d.inCell || len(r.paras) >= maxStyleRefParas {
		return
	}
	name, lowID := d.styleKeys(id)
	if !r.names[name] && !r.names[lowID] {
		return
	}
	if n.ID == "" {
		n.ID = d.newID("r")
	}
	r.paras = append(r.paras, refPara{node: n, name: name, id: lowID})
}

// matches reports whether p is of the style ref names, by its name or
// its ID.
func (r styleRef) matches(p refPara) bool { return p.name == r.style || p.id == r.style }

// bodyStyleRef starts the result of a STYLEREF field of the body: a text
// node the paragraph of its style nearest before it fills once the body
// is read, else the nearest after it (17.16.5.59), as Word searches from
// the field to the document's start, then to its end. false keeps the
// cached result: outside the body, or for a locked field.
func (d *document) bodyStyleRef(s *story, instr string, locked bool) (*layout.Node, bool) {
	r := d.refs
	if r == nil || locked || s.fields != nil || !d.inBody || s.part != d.main {
		return nil, false
	}
	ref, ok := parseStyleRef(instr)
	if !ok {
		return nil, false
	}
	t := &layout.Node{Kind: layout.Text}
	r.body = append(r.body, bodyRef{text: t, ref: ref, before: len(r.paras)})
	return t, true
}

// resolveBody fills the STYLEREF results of the body. A field no
// paragraph answers shows nothing, as its cached result was dropped when
// it was read.
func (r *styleRefs) resolveBody() {
	for _, b := range r.body {
		var hit *refPara
		above := true
		for i := min(b.before, len(r.paras)) - 1; i >= 0; i-- {
			if b.ref.matches(r.paras[i]) {
				hit = &r.paras[i]
				break
			}
		}
		if hit == nil {
			above = false
			for i := b.before; i < len(r.paras); i++ {
				if b.ref.matches(r.paras[i]) {
					hit = &r.paras[i]
					break
				}
			}
		}
		switch {
		case hit == nil:
		case b.ref.place && above:
			b.text.Text = "above"
		case b.ref.place:
			b.text.Text = "below"
		default:
			b.text.Text = refText(hit.node, b.ref)
		}
	}
}

// onPage returns the text a STYLEREF field of a header or footer shows
// on page (1-based), false for none: the first paragraph of the style on
// the page, the last with \l; else the last one before the page; else the
// first one after it, as Word searches the current page, then towards the
// document's start, then towards its end (17.16.5.59).
//
// # Corpus evidence
//
//   - litho/docx sink-report: Word heads each page with its first
//     Heading 1, "Executive summary" on pages 1 and 2, "Financial
//     results" on 3 and 4, "Outlook" on 5: page 1 holds none and takes
//     the next one.
//   - litho/docx headers-content: the second section's header shows the
//     heading of its page, not the cached "Chapter title".
func (r *styleRefs) onPage(ref styleRef, page int) (string, bool) {
	if r.anchors == nil {
		return "", false
	}
	var before, on, after *refPara
	for i := range r.paras {
		p := &r.paras[i]
		if !ref.matches(*p) {
			continue
		}
		dest, ok := r.anchors[p.node.ID]
		if !ok {
			continue
		}
		switch {
		case dest.Page < page:
			before = p
		case dest.Page == page:
			if on == nil || ref.last {
				on = p
			}
		case after == nil:
			after = p
		}
	}
	hit := on
	if hit == nil {
		hit = before
	}
	if hit == nil {
		hit = after
	}
	if hit == nil {
		return "", false
	}
	return refText(hit.node, ref), true
}

// refText returns what a STYLEREF field shows of paragraph n: its text,
// or with \n, \r or \w its list label without the delimiters after it,
// and with \t only its digits and the delimiters between them.
func refText(n *layout.Node, ref styleRef) string {
	if !ref.number {
		return paraText(n)
	}
	if n.Marker == nil {
		return ""
	}
	label := strings.TrimRightFunc(nodeTitle(n.Marker, false), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	if ref.suppress {
		label = strings.TrimLeftFunc(label, func(r rune) bool { return !unicode.IsDigit(r) })
	}
	return label
}

// paraText returns the text a paragraph's subtree draws, whitespace
// collapsed, without its list label.
func paraText(n *layout.Node) string { return nodeTitle(n, false) }
