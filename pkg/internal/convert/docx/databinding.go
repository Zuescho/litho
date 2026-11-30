package docx

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// relCustomXML and relCustomXMLProps are the relationship types of a
// custom XML data storage part and of its properties part (ECMA-376 Part
// 1, 15.2.4 and 15.2.5).
const (
	relCustomXML      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/customXml"
	relCustomXMLProps = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/customXmlProps"
)

// nsCustomXML is the namespace of a custom XML properties part (ECMA-376
// Part 1, 22.5).
const nsCustomXML = "http://schemas.openxmlformats.org/officeDocument/2006/customXml"

// maxBoundControls caps the data bindings a document evaluates. Anti-DoS
// guard, not spec-mandated: each walks one path of a data store, and a
// template binds a few dozen controls.
const maxBoundControls = 512

// maxBindingXPath caps the length of a binding's XPath expression and of
// its prefix mappings. Anti-DoS guard, not spec-mandated: Word writes a
// path of a few steps.
const maxBindingXPath = 2048

// maxBoundText caps the bytes of text a binding gathers from the node it
// selects. Anti-DoS guard, not spec-mandated: a bound control shows a
// value a person typed, a few words.
const maxBoundText = 64 << 10

// maxBindingVisits caps the store nodes the bindings of a document visit
// in all, the nodes their paths step over and those whose text they
// gather. Anti-DoS guard, not spec-mandated: each of [maxBoundControls]
// bindings may walk a whole store, and a template's few dozen controls
// select a few nodes of a small one.
const maxBindingVisits = 1 << 22

// bindings holds the custom XML data stores of a document, by item ID,
// read on the first binding, and the store nodes the bindings visited.
type bindings struct {
	read   bool
	parts  map[string]string
	trees  map[string]*ooxml.Element
	count  int
	visits int
	warned bool
}

// storeKey normalises a data store item ID: braces and case do not
// distinguish one (ECMA-376 Part 1, 22.5.2.1 itemID is a GUID).
func storeKey(id string) string {
	return strings.ToUpper(strings.Trim(strings.TrimSpace(id), "{}"))
}

// boundText returns the text the data binding of the content control
// properties pr selects (ECMA-376 Part 1, 17.5.2.6 dataBinding): the
// string value of the node its path selects in the custom XML data store
// its storeItemID names, false when the control has no binding, the store
// or the node is missing, or the path is not of the form Word writes
// ([parseBindingPath]). Word prints that value in place of the control's
// cached content when the document opens.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/customxml-two-data-stores.docx: Word
//     prints "ABC" and "HERUNTERLADEN" from two stores for two controls
//     whose cached text is "PLACEHOLDER IN DOC".
//   - litho/docx custom-xml-binding: Word prints "Northwind Traders" from
//     the store for a plain text control whose cached text is "Stale
//     cached name".
func (d *document) boundText(pr *ooxml.Element) (string, bool) {
	db := pr.Child(w, "dataBinding")
	if db == nil {
		return "", false
	}
	expr, mappings := attrOr(db, "xpath"), attrOr(db, "prefixMappings")
	if expr == "" || len(expr) > maxBindingXPath || len(mappings) > maxBindingXPath {
		return "", false
	}
	path, ok := parseBindingPath(expr, prefixMap(mappings))
	if !ok {
		return "", false
	}
	b := &d.bound
	if b.count >= maxBoundControls {
		if !b.warned {
			b.warned = true
			d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("content controls past %d show their cached text, not their bound data", maxBoundControls))
		}
		return "", false
	}
	b.count++
	tree := d.dataStore(attrOr(db, "storeItemID"))
	if tree == nil {
		return "", false
	}
	if b.visits >= maxBindingVisits {
		d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("content controls whose bindings read past %d data nodes show their cached text", maxBindingVisits))
		return "", false
	}
	left := maxBindingVisits - b.visits
	v, ok := path.value(tree, &left)
	b.visits = maxBindingVisits - left
	if left <= 0 {
		d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("content controls whose bindings read past %d data nodes show their cached text", maxBindingVisits))
		return "", false
	}
	return v, ok
}

// dataStore returns the parsed custom XML part of the data store id, read
// under the package's limits on size and depth, nil when the document has
// none or it cannot be read.
func (d *document) dataStore(id string) *ooxml.Element {
	b := &d.bound
	if !b.read {
		b.read = true
		b.parts = map[string]string{}
		b.trees = map[string]*ooxml.Element{}
		rels, err := d.pkg.Relationships(d.ctx, d.main)
		if err != nil {
			return nil
		}
		for _, r := range rels {
			if r.Type != relCustomXML || r.External || !d.pkg.Has(r.Target) {
				continue
			}
			props := d.pkg.RelatedPart(d.ctx, r.Target, relCustomXMLProps)
			if props == "" {
				continue
			}
			root, err := d.pkg.ParseXML(d.ctx, props, nil)
			if err != nil {
				continue
			}
			if item, ok := root.AttrNS(nsCustomXML, "itemID"); ok {
				if k := storeKey(item); b.parts[k] == "" {
					b.parts[k] = r.Target
				}
			}
		}
	}
	k := storeKey(id)
	part := b.parts[k]
	if part == "" {
		return nil
	}
	if tree, ok := b.trees[k]; ok {
		return tree
	}
	tree, err := d.pkg.ParseXML(d.ctx, part, nil)
	if err != nil {
		// A store that does not parse binds nothing: the controls keep
		// their cached text, as they print it.
		tree = nil
	}
	b.trees[k] = tree
	return tree
}

// prefixMap reads the prefix mappings of a data binding (ECMA-376 Part
// 1, 17.5.2.6 prefixMappings): space-separated xmlns:prefix='uri'
// declarations, quoted with ' or ".
func prefixMap(s string) map[string]string {
	ns := map[string]string{}
	for s != "" {
		i := strings.Index(s, "xmlns:")
		if i < 0 {
			break
		}
		s = s[i+len("xmlns:"):]
		eq := strings.IndexByte(s, '=')
		if eq <= 0 || eq+1 >= len(s) {
			break
		}
		prefix, q := strings.TrimSpace(s[:eq]), s[eq+1]
		if q != '\'' && q != '"' {
			break
		}
		end := strings.IndexByte(s[eq+2:], q)
		if end < 0 {
			break
		}
		ns[prefix] = s[eq+2 : eq+2+end]
		s = s[eq+2+end+1:]
	}
	return ns
}

// bindingStep is one step of a binding path: an element, or as the last
// step an attribute, by namespace and local name (any element for a
// wildcard), the conditions its predicates set, and the 1-based position
// among the siblings that match all of them an element step names, 0 for
// the first.
type bindingStep struct {
	space, local string
	any, attr    bool
	conds        []bindingCond
	index        int
}

// bindingCond is one condition of a predicate: the element's local name
// is local (name() and local-name()), or its attribute space:local holds
// value (@name='value').
type bindingCond struct {
	attr         bool
	space, local string
	value        string
}

// bindingPath is a parsed binding path ([parseBindingPath]).
type bindingPath []bindingStep

// parseBindingPath reads expr as the location paths Word and the
// template tools that fill its stores write for a data binding (ECMA-376
// Part 1, 17.5.2.6 xpath): an absolute path of child steps, each a
// qualified name or *, its predicates a positive integer or conditions
// joined by "and" (name()='p:n', local-name()='n', @p:a='v'), the last
// step possibly an attribute step:
//
//	/ns0:root[1]/ns0:customer[1]/ns0:name[1]
//	/ns0:root[1]/ns0:customer[1]/@id
//	/*[name()='f:fields']/*[name()='f:field' and @ref='subject']/@text
//
// A step's prefix resolves through ns; a name without one is in no
// namespace, as XPath 1.0, 2.3 reads it. name() compares the local part
// alone: the store's tree keeps no prefixes, and a template names an
// element by the prefix its store declares, which may bind another URI
// than the mappings'. false for any other expression, an unknown prefix,
// or past [maxBindingSteps] steps: such a binding keeps the control's
// cached text. Each step tests each child of the node before it once, so
// a walk costs at most the store's size.
func parseBindingPath(expr string, ns map[string]string) (bindingPath, bool) {
	var path bindingPath
	s := strings.TrimSpace(expr)
	for s != "" {
		if s[0] != '/' || len(path) >= maxBindingSteps || len(path) > 0 && path[len(path)-1].attr {
			return nil, false
		}
		s = s[1:]
		var st bindingStep
		if strings.HasPrefix(s, "@") {
			st.attr = true
			s = s[1:]
		}
		if !st.attr && strings.HasPrefix(s, "*") {
			st.any = true
			s = s[1:]
		} else {
			space, local, rest, ok := resolveName(s, ns)
			if !ok {
				return nil, false
			}
			st.space, st.local, s = space, local, rest
		}
		for strings.HasPrefix(s, "[") {
			if st.attr {
				return nil, false
			}
			end := strings.IndexByte(s, ']')
			if end < 0 {
				return nil, false
			}
			if !st.predicate(s[1:end], ns) {
				return nil, false
			}
			s = s[end+1:]
		}
		path = append(path, st)
	}
	return path, len(path) > 0
}

// predicate reads the content of one predicate of the step st: a
// positive integer, its position, or conditions joined by "and".
func (st *bindingStep) predicate(p string, ns map[string]string) bool {
	p = strings.TrimSpace(p)
	if p != "" && p[0] >= '0' && p[0] <= '9' {
		if st.index != 0 || len(p) > 8 {
			return false
		}
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
			n = n*10 + int(c-'0')
		}
		st.index = n
		return n >= 1
	}
	for part := range strings.SplitSeq(p, " and ") {
		if len(st.conds) >= maxBindingConds {
			return false
		}
		lhs, lit, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return false
		}
		value, ok := literal(strings.TrimSpace(lit))
		if !ok {
			return false
		}
		switch lhs = strings.TrimSpace(lhs); {
		case lhs == "name()" || lhs == "local-name()":
			_, local, _ := strings.Cut(value, ":")
			if !strings.Contains(value, ":") {
				local = value
			}
			if !isNCName(local) || lhs == "local-name()" && local != value {
				return false
			}
			st.conds = append(st.conds, bindingCond{local: local})
		case strings.HasPrefix(lhs, "@"):
			space, local, rest, ok := resolveName(lhs[1:], ns)
			if !ok || rest != "" {
				return false
			}
			st.conds = append(st.conds, bindingCond{attr: true, space: space, local: local, value: value})
		default:
			return false
		}
	}
	return true
}

// maxBindingConds caps the conditions of one step. Anti-DoS guard, not
// spec-mandated: a template names an element and one attribute.
const maxBindingConds = 8

// literal returns the string an XPath literal quoted with ' or " holds.
func literal(s string) (string, bool) {
	if len(s) < 2 || s[0] != s[len(s)-1] || s[0] != '\'' && s[0] != '"' || strings.IndexByte(s[1:len(s)-1], s[0]) >= 0 {
		return "", false
	}
	return s[1 : len(s)-1], true
}

// resolveName reads the qualified name at the start of s and returns its
// namespace, through ns, its local part and what follows it.
func resolveName(s string, ns map[string]string) (space, local, rest string, ok bool) {
	n := qnameLen(s)
	if n == 0 {
		return "", "", "", false
	}
	qn := s[:n]
	if prefix, l, found := strings.Cut(qn, ":"); found {
		uri, known := ns[prefix]
		if !known {
			return "", "", "", false
		}
		return uri, l, s[n:], true
	}
	return "", qn, s[n:], true
}

// maxBindingSteps caps the steps of a binding path. Anti-DoS guard, not
// spec-mandated: Word writes a step per level of a store a few levels
// deep.
const maxBindingSteps = 256

// qnameLen returns the length of the qualified name at the start of s: a
// name, or two joined by one colon; 0 for none.
func qnameLen(s string) int {
	n, colon, start := 0, false, true
	for n < len(s) {
		r, size := utf8.DecodeRuneInString(s[n:])
		switch {
		case r == ':' && !colon && !start:
			colon, start = true, true
		case unicode.IsLetter(r) || r == '_' || !start && (unicode.IsDigit(r) || r == '-' || r == '.'):
			start = false
		default:
			return nameEnd(n, start)
		}
		n += size
	}
	return nameEnd(n, start)
}

// nameEnd returns n, or 0 when the name ends where a part should start:
// on a colon, or before any character.
func nameEnd(n int, start bool) int {
	if start {
		return 0
	}
	return n
}

// isNCName reports a name without a colon that starts as a name does.
func isNCName(s string) bool {
	return s != "" && !strings.Contains(s, ":") && qnameLen(s) == len(s)
}

// matches reports whether the element e passes the step st's test and
// conditions.
func (st *bindingStep) matches(e *ooxml.Element) bool {
	if !st.any && (e.Space != st.space || e.Local != st.local) {
		return false
	}
	for _, c := range st.conds {
		if !c.attr {
			if e.Local != c.local {
				return false
			}
			continue
		}
		if v, ok := e.AttrNS(c.space, c.local); !ok || v != c.value {
			return false
		}
	}
	return true
}

// value walks the path from root, the store's document element, and
// returns the string value of the node it selects: an attribute's value,
// or an element's text and its descendants' in document order, at most
// [maxBoundText] bytes. false when no node matches a step. Each node it
// visits takes one from left, and it stops where left runs out.
func (p bindingPath) value(root *ooxml.Element, left *int) (string, bool) {
	if root == nil || len(p) == 0 {
		return "", false
	}
	cur := []*ooxml.Element{root}
	var last *ooxml.Element
	for _, st := range p {
		if st.attr {
			if v, ok := last.AttrNS(st.space, st.local); ok {
				return v, true
			}
			return "", false
		}
		var pick *ooxml.Element
		seen := 0
		for _, e := range cur {
			if *left--; *left <= 0 {
				return "", false
			}
			if st.matches(e) {
				seen++
				if st.index == 0 || seen == st.index {
					pick = e
					break
				}
			}
		}
		if pick == nil {
			return "", false
		}
		last, cur = pick, pick.Children
	}
	var b strings.Builder
	gatherText(last, &b, 0, left)
	return strings.ToValidUTF8(b.String(), ""), true
}

// gatherText appends the text of e and of its descendants to b, in
// document order, while b holds less than [maxBoundText] bytes and left
// is above 0, taking one from it a node.
func gatherText(e *ooxml.Element, b *strings.Builder, depth int, left *int) {
	if depth > maxNesting || b.Len() >= maxBoundText || *left <= 0 {
		return
	}
	*left--
	if len(e.Children) == 0 {
		b.WriteString(e.Text[:min(len(e.Text), maxBoundText-b.Len())])
		return
	}
	for _, k := range e.Children {
		gatherText(k, b, depth+1, left)
	}
}

// boundContent returns the content a content control whose properties
// are pr shows in place of its cached content when its data binding
// selects a value ([document.boundText]): one run of that text, in the
// run properties of the cached content's first run, without the
// placeholder's character style when the control shows its placeholder
// (17.5.2.39 showingPlcHdr). A drop-down list or a combo box shows the
// display text of the item whose value the store holds. A plain text
// control, one of no kind, a drop-down list and a combo box take their
// data; a date, a picture and the other kinds keep their cached content,
// which Word formats when it stores the value. nil keeps the cached
// content.
func (d *document) boundContent(pr, content *ooxml.Element) *ooxml.Element {
	if pr == nil {
		return nil
	}
	for _, k := range []string{"date", "picture", "docPartObj", "docPartList", "group", "citation", "bibliography", "equation", "richText"} {
		if pr.Child(w, k) != nil {
			return nil
		}
	}
	text, ok := d.boundText(pr)
	if !ok {
		return nil
	}
	for _, k := range []string{"dropDownList", "comboBox"} {
		for _, it := range pr.Child(w, k).Kids() {
			if it.Is(w, "listItem") && attrOr(it, "value") == text {
				if disp, ok := it.Attr("displayText"); ok {
					text = disp
				}
				break
			}
		}
	}
	run := &ooxml.Element{Space: w, Local: "r"}
	if rpr := firstRunProps(content); rpr != nil {
		if pr.Child(w, "showingPlcHdr") != nil {
			rpr = withoutChild(rpr, "rStyle")
		}
		run.Children = append(run.Children, rpr)
	}
	run.Children = append(run.Children, &ooxml.Element{Space: w, Local: "t", Text: text})
	return &ooxml.Element{Space: w, Local: "sdtContent", Children: []*ooxml.Element{run}}
}

// firstRunProps returns the run properties of the first run under e, nil
// for none.
func firstRunProps(e *ooxml.Element) *ooxml.Element {
	var found *ooxml.Element
	var walk func(e *ooxml.Element, depth int) bool
	walk = func(e *ooxml.Element, depth int) bool {
		if e == nil || depth > maxNesting {
			return false
		}
		if e.Is(w, "r") {
			found = e.Child(w, "rPr")
			return true
		}
		for _, k := range e.Kids() {
			if walk(k, depth+1) {
				return true
			}
		}
		return false
	}
	walk(e, 0)
	return found
}

// withoutChild returns a copy of e without its children named local.
func withoutChild(e *ooxml.Element, local string) *ooxml.Element {
	c := *e
	c.Children = nil
	for _, k := range e.Children {
		if !k.Is(w, local) {
			c.Children = append(c.Children, k)
		}
	}
	return &c
}
