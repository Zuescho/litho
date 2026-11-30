package docx

import (
	"cmp"
	"slices"
	"sort"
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

// styleRefs resolves the STYLEREF fields of the headers and footers of a
// document (ECMA-376 Part 1, 17.16.5.59): the body paragraphs of the
// styles they name and where they landed once the body is laid out.
type styleRefs struct {
	// names holds the styles the fields name, lower-cased.
	names map[string]bool
	// paras are the body paragraphs of those styles, in document order.
	paras []refPara
	// anchors holds where each paragraph landed, by its node's ID, once
	// the body is laid out ([pages.place]); index holds the paragraphs of
	// each style by the pages they landed on, built from anchors when a
	// field first asks.
	anchors map[string]typeset.Dest
	index   map[string]*refIndex
}

// setAnchors records where the body's paragraphs landed in a layout.
func (r *styleRefs) setAnchors(anchors map[string]typeset.Dest) {
	r.anchors, r.index = anchors, nil
}

// refIndex is the paragraphs of one style that landed, by page, for the
// lookups of [styleRefs.onPage]: each field of each page asks, so that a
// scan of every paragraph a field costs the product of the fields, the
// pages and the paragraphs.
type refIndex struct {
	// byPage holds the paragraphs' pages and their indexes in
	// [styleRefs.paras], ordered by page then index; lastBefore[i] is the
	// greatest index among byPage[:i+1], firstAfter[i] the least among
	// byPage[i:].
	byPage                 []refAt
	lastBefore, firstAfter []int
	// first and last hold the first and the last paragraph on each page.
	first, last map[int]int
}

// refAt is a paragraph's page and its index in [styleRefs.paras].
type refAt struct{ page, i int }

// indexOf returns the index of the paragraphs of the style style.
func (r *styleRefs) indexOf(style string) *refIndex {
	if x, ok := r.index[style]; ok {
		return x
	}
	ref := styleRef{style: style}
	x := &refIndex{first: map[int]int{}, last: map[int]int{}}
	for i := range r.paras {
		p := &r.paras[i]
		if !ref.matches(*p) {
			continue
		}
		dest, ok := r.anchors[p.node.ID]
		if !ok {
			continue
		}
		x.byPage = append(x.byPage, refAt{page: dest.Page, i: i})
		if _, ok := x.first[dest.Page]; !ok {
			x.first[dest.Page] = i
		}
		x.last[dest.Page] = i
	}
	slices.SortStableFunc(x.byPage, func(a, b refAt) int { return cmp.Compare(a.page, b.page) })
	n := len(x.byPage)
	x.lastBefore, x.firstAfter = make([]int, n), make([]int, n)
	for k := range n {
		x.lastBefore[k] = x.byPage[k].i
		if k > 0 {
			x.lastBefore[k] = max(x.lastBefore[k], x.lastBefore[k-1])
		}
	}
	for k := n - 1; k >= 0; k-- {
		x.firstAfter[k] = x.byPage[k].i
		if k < n-1 {
			x.firstAfter[k] = min(x.firstAfter[k], x.firstAfter[k+1])
		}
	}
	if r.index == nil {
		r.index = map[string]*refIndex{}
	}
	r.index[style] = x
	return x
}

// refPara is a paragraph a STYLEREF field may show: its first block and
// its style's name and ID, lower-cased.
type refPara struct {
	node     *layout.Node
	name, id string
	// more are the runs of the same character style that follow node in
	// its paragraph with no other run between, which Word shows with it;
	// sink and seq place a run: its paragraph's sink and its rank among
	// the runs of the document ([document.recordRunRef]).
	more []*layout.Node
	sink *inlineSink
	seq  int
}

// styleRef is a STYLEREF instruction: the style it names, lower-cased,
// and its switches (17.16.5.59): \l the last paragraph of the style on
// the page, \n, \r and \w the paragraph's number instead of its text,
// \t that number without its text.
type styleRef struct {
	style                  string
	last, number, suppress bool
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
		case strings.HasPrefix(a, `\`):
		case r.style == "":
			r.style = strings.ToLower(strings.TrimSpace(a))
		}
	}
	return r, r.style != ""
}

// scanStyleRefs reads the styles the STYLEREF fields of the headers and
// footers name, and sets d.refs when one does. The headers and footers
// parsed are kept for the pages ([document.hfRoots]). A field of the body
// keeps its cached result, as Word prints the body's fields.
//
// # Corpus evidence
//
//   - litho/docx fields-page: Word prints the cached 99 of a body PAGE
//     field on page 1, and the cached results of its dirty and
//     SECTIONPAGES fields.
func (d *document) scanStyleRefs() {
	names := map[string]bool{}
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
// id or a run of character style id, when a STYLEREF field names its
// style: Word shows the text of a run of a character style as it shows a
// paragraph's.
//
// # Corpus evidence
//
//   - probe, docx: Word prints "strong word", a run of the character
//     style Strong, for a header's STYLEREF "Strong" on every page.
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

// recordRunRef records the run n of the character style id, of the
// paragraph collected in sink, for the STYLEREF fields that name the
// style. A run that follows one of the same style in the same paragraph,
// with no other run between, joins it: Word shows the text of the whole
// stretch of the style (17.16.5.59).
//
// # Corpus evidence
//
//   - probe, docx: over "Alpha " and a red "Beta", two adjacent runs of
//     the character style Strong, Word's header STYLEREF Strong shows
//     "Alpha Beta"; over "Delta", an Emph run and "Zeta" it shows "Delta";
//     over "Eta", a plain space and "Theta", "Eta"; over "Iota" ending its
//     paragraph and a next paragraph starting with a Strong run, "Iota".
func (d *document) recordRunRef(s *story, n *layout.Node, id string, sink *inlineSink) {
	r := d.refs
	if r == nil {
		return
	}
	name, lowID := d.styleKeys(id)
	if k := len(r.paras) - 1; k >= 0 {
		if last := &r.paras[k]; last.sink == sink && sink != nil && last.name == name && last.id == lowID && d.runSeq-last.seq <= 1 {
			if len(last.more) < maxStyleRefParas {
				last.more = append(last.more, n)
			}
			last.seq = d.runSeq
			return
		}
	}
	before := len(r.paras)
	d.recordStyleRef(s, n, id)
	if len(r.paras) > before {
		r.paras[before].sink, r.paras[before].seq = sink, d.runSeq
	}
}

// drawnText writes the text the run n draws, its spaces kept, to b.
func drawnText(b *strings.Builder, n *layout.Node) {
	if n.Kind == layout.Text {
		b.WriteString(n.Text)
	}
	for _, k := range n.Children {
		drawnText(b, k)
	}
}

// matches reports whether p is of the style ref names, by its name or
// its ID.
func (r styleRef) matches(p refPara) bool { return p.name == r.style || p.id == r.style }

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
//   - probe, docx: Word prints, over a page holding "Alpha" then "Beta",
//     "Alpha" for STYLEREF and "Beta" for STYLEREF \l; a cover page with
//     no heading takes the next page's first; a heading that wraps to
//     two lines grows its page's header and moves the body down.
func (r *styleRefs) onPage(ref styleRef, page int) (string, bool) {
	if r.anchors == nil {
		return "", false
	}
	x := r.indexOf(ref.style)
	hit, ok := x.first[page]
	if ref.last {
		hit, ok = x.last[page]
	}
	if !ok {
		// The last paragraph before the page, else the first after it.
		k := sort.Search(len(x.byPage), func(k int) bool { return x.byPage[k].page >= page })
		j := sort.Search(len(x.byPage), func(j int) bool { return x.byPage[j].page > page })
		switch {
		case k > 0:
			hit, ok = x.lastBefore[k-1], true
		case j < len(x.byPage):
			hit, ok = x.firstAfter[j], true
		}
	}
	if !ok {
		return "", false
	}
	p := &r.paras[hit]
	if ref.number || len(p.more) == 0 {
		return refText(p.node, ref), true
	}
	var b strings.Builder
	for _, m := range append([]*layout.Node{p.node}, p.more...) {
		drawnText(&b, m)
	}
	return strings.Join(strings.Fields(b.String()), " "), true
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
