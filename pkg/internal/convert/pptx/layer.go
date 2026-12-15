package pptx

import (
	"fmt"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// layer is one sheet of the placeholder hierarchy (ECMA-376 Part 1,
// 19.3.1.36 ph and 19.2.1 the slide masters, layouts and slides): a slide,
// its layout, its master, or a notes slide and its notes master. A layout
// or master is read once and shared by the slides that chain to it.
type layer struct {
	part   string
	root   *ooxml.Element
	tree   *ooxml.Element
	parent *layer
	sc     scope
	// phs are the placeholder shapes of the layer's shape tree.
	phs []*ooxml.Element
	// title, body and other are a master's text styles (19.3.1.51
	// txStyles: titleStyle, bodyStyle, otherStyle); a notes master's
	// notesStyle is its body and other style.
	title, body, other *ooxml.Element
	// showMasterSp is false when the layer hides its master's shapes
	// (19.3.1.38 sld and 19.3.1.39 sldLayout showMasterSp).
	showMasterSp bool
	// phIdx indexes phs for find, built on its first lookup.
	phIdx *phIndex
}

// phIndex holds, for each type, index and type with index, the first
// placeholder of a layer that has it, so that a slide of n placeholders on
// a layout of n finds each in constant time rather than in a scan of the
// layout's n.
type phIndex struct {
	byTypeIdx map[phKey]*ooxml.Element
	byType    map[string]*ooxml.Element
	byIdx     map[phIdxKey]*ooxml.Element
}

// phIdxKey is a placeholder's index as find compares it: the indexes of two
// placeholders match when both lack one or both have the same.
type phIdxKey struct {
	has bool
	idx int
}

// phKey is a placeholder's type and index.
type phKey struct {
	typ string
	idx phIdxKey
}

// idxKey returns p's index as find compares it.
func (p placeholder) idxKey() phIdxKey {
	if !p.hasIdx {
		return phIdxKey{}
	}
	return phIdxKey{has: true, idx: p.idx}
}

// index returns l's placeholder index, building it on first use.
func (l *layer) index() *phIndex {
	if l.phIdx != nil {
		return l.phIdx
	}
	x := &phIndex{byTypeIdx: map[phKey]*ooxml.Element{}, byType: map[string]*ooxml.Element{}, byIdx: map[phIdxKey]*ooxml.Element{}}
	for _, k := range l.phs {
		q, _ := phOf(k)
		first(x.byTypeIdx, phKey{q.typ, q.idxKey()}, k)
		first(x.byType, q.typ, k)
		first(x.byIdx, q.idxKey(), k)
	}
	l.phIdx = x
	return x
}

// first keeps k under key unless an earlier placeholder holds it.
func first[K comparable](m map[K]*ooxml.Element, key K, k *ooxml.Element) {
	if _, ok := m[key]; !ok {
		m[key] = k
	}
}

// newLayer reads the shape tree, the placeholders and the flags of root.
func newLayer(part string, root *ooxml.Element, parent *layer) *layer {
	l := &layer{part: part, root: root, parent: parent, showMasterSp: boolAttr(root, "showMasterSp", true)}
	l.tree = root.Child(nsP, "cSld").Child(nsP, "spTree")
	for _, k := range l.tree.Kids() {
		if _, ok := phOf(k); ok {
			l.phs = append(l.phs, k)
		}
	}
	return l
}

// master returns the slide, notes or handout master part, read once.
func (r *reader) master(part string) (*layer, error) {
	if l, ok := r.layers[part]; ok {
		return l, nil
	}
	root, err := r.pkg.ParseXML(r.ctx, part, understood)
	if err != nil {
		return nil, err
	}
	if !root.Is(nsP, "sldMaster") && !root.Is(nsP, "notesMaster") && !root.Is(nsP, "handoutMaster") {
		return nil, fmt.Errorf("%w: %s is not a master", errNotPresentationPart, warn.Shown(part))
	}
	l := newLayer(part, root, nil)
	l.sc = scope{theme: r.themeOf(part), cmap: readColorMap(root.Child(nsP, "clrMap"), defaultColorMap)}
	if ts := root.Child(nsP, "txStyles"); ts != nil {
		l.title, l.body, l.other = ts.Child(nsP, "titleStyle"), ts.Child(nsP, "bodyStyle"), ts.Child(nsP, "otherStyle")
	}
	if ns := root.Child(nsP, "notesStyle"); ns != nil {
		l.body, l.other = ns, ns
	}
	r.own(l)
	r.layers[part] = l
	return l, nil
}

// layout returns the slide layout part with its master, read once.
func (r *reader) layout(part string) (*layer, error) {
	if l, ok := r.layers[part]; ok {
		return l, nil
	}
	root, err := r.pkg.ParseXML(r.ctx, part, understood)
	if err != nil {
		return nil, err
	}
	if !root.Is(nsP, "sldLayout") {
		return nil, fmt.Errorf("%w: %s is not a slide layout", errNotPresentationPart, warn.Shown(part))
	}
	mpart := r.related(part, relSlideMaster)
	if mpart == "" {
		return nil, fmt.Errorf("%w: layout %s relates no master", errNotPresentationPart, warn.Shown(part))
	}
	m, err := r.master(mpart)
	if err != nil {
		return nil, err
	}
	l := newLayer(part, root, m)
	l.sc = scope{theme: m.sc.theme, cmap: overrideColorMap(root, m.sc.cmap)}
	r.own(l)
	r.layers[part] = l
	return l, nil
}

// overrideColorMap returns the colour mapping of a slide, layout or notes
// slide: its p:clrMapOvr's a:overrideClrMapping over base, base for
// a:masterClrMapping or none (19.3.1.7 clrMapOvr).
func overrideColorMap(root *ooxml.Element, base colorMap) colorMap {
	return readColorMap(root.Child(nsP, "clrMapOvr").Child(ooxml.NSA, "overrideClrMapping"), base)
}

// masterOf returns the master at the top of l's chain.
func (l *layer) masterOf() *layer {
	for l.parent != nil {
		l = l.parent
	}
	return l
}

// placeholder is a shape's placeholder reference (ECMA-376 Part 1,
// 19.3.1.36 ph): its type, "obj" when the file names none, and its index.
type placeholder struct {
	typ    string
	idx    int
	hasIdx bool
	// typed reports a type the file names; skip an index of 4294967295,
	// which no layout or master placeholder answers.
	typed, skip bool
}

// phOf returns the placeholder reference of a shape element, false for a
// shape that is no placeholder.
func phOf(el *ooxml.Element) (placeholder, bool) {
	for _, nv := range el.Kids() {
		if len(nv.Local) < 4 || nv.Local[:2] != "nv" || nv.Local[len(nv.Local)-2:] != "Pr" {
			continue
		}
		ph := nv.Child(nsP, "nvPr").Child(nsP, "ph")
		if ph == nil {
			return placeholder{}, false
		}
		p := placeholder{typ: attr(ph, "type")}
		p.typed = p.typ != ""
		if !p.typed {
			p.typ = "obj"
		}
		if v, ok := ph.Attr("idx"); ok {
			if n, err := strconv.ParseUint(v, 10, 32); err == nil {
				p.idx, p.hasIdx = int(n), true // fits int: at most 2^32-1, parsed as 32 bits
				p.skip = n == 1<<32-1
			}
		}
		return p, true
	}
	return placeholder{}, false
}

// class groups placeholder types that stand in for one another when a
// layout or master lacks the exact type, as PowerPoint and LibreOffice
// match them: the titles, the bodies and content placeholders, and each
// of the others alone.
func (p placeholder) class() string {
	switch p.typ {
	case "title", "ctrTitle":
		return "title"
	case "body", "subTitle", "obj", "chart", "tbl", "clipArt", "dgm", "media", "pic":
		return "body"
	}
	return p.typ
}

// find returns the placeholder shape of l that p inherits from (ECMA-376
// Part 1, 19.3.1.36), nil for none, by Impress's priorities: the same type
// and index, the same type, then for a centred title the title, for a
// subtitle or an object a body, with the same index and without, then
// the same index alone, which a placeholder of the index 4294967295 skips.
// A placeholder of no type that the slide matches by index takes the
// layout placeholder's type first (inherited).
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf120028's body placeholder of an index its layout lacks,
//     on a layout of a title and a subtitle, inherits nothing: its text
//     prints left-aligned and black, not as the subtitle's centred grey.
func (l *layer) find(p placeholder) *ooxml.Element {
	if l == nil {
		return nil
	}
	second := ""
	switch p.typ {
	case "ctrTitle":
		second = "title"
	case "subTitle", "obj":
		second = "body"
	}
	x := l.index()
	key := p.idxKey()
	// A placeholder of the index 4294967295 matches no index.
	sameIdx := !p.skip
	if k := x.byTypeIdx[phKey{p.typ, key}]; sameIdx && k != nil {
		return k
	}
	if k := x.byType[p.typ]; k != nil {
		return k
	}
	if second != "" {
		if k := x.byTypeIdx[phKey{second, key}]; sameIdx && k != nil {
			return k
		}
		if k := x.byType[second]; k != nil {
			return k
		}
	}
	if sameIdx {
		return x.byIdx[key]
	}
	return nil
}

// inherited returns the chain of shapes el inherits from in layer l: el,
// then its layout's placeholder, then that one's master placeholder. A
// placeholder its layout has no placeholder for inherits nothing, not even
// from the master; its text still takes the master's text style for its
// type (textBody). A placeholder of the index 4294967295, which no index
// matches, inherits from the first placeholder of its type, or of the
// type standing for it, in its layout, else in its master, as PowerPoint
// prints it. A placeholder without a type that its layout has one of the
// same index for takes that one's type.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd-data/n759180's body placeholder of idx 4294967295, on a
//     layout of a title, a footer and a slide number, prints at its own box
//     and inset.
//   - poi/pptx: slideshow/layouts.pptx's title placeholder of idx
//     4294967295 and no xfrm, on a blank layout, prints at the master
//     title's place, in its style.
func inherited(l *layer, el *ooxml.Element) []*ooxml.Element {
	chain := []*ooxml.Element{el}
	p, ok := phOf(el)
	if !ok {
		return chain
	}
	if p.skip {
		// Matched by its type alone, in its layout, else in its master.
		for up := l.parent; up != nil; up = up.parent {
			if k := up.find(p); k != nil {
				return append(chain, inherited(up, k)...)
			}
		}
		return chain
	}
	if !p.typed && p.hasIdx && l.parent != nil {
		if k := l.parent.index().byIdx[p.idxKey()]; k != nil {
			q, _ := phOf(k)
			p.typ = q.typ
		}
	}
	for up := l.parent; up != nil; up = up.parent {
		k := up.find(p)
		if k == nil {
			break
		}
		chain = append(chain, k)
		if q, ok := phOf(k); ok {
			p = q
		}
	}
	return chain
}

// styleFor returns the master text style a text body of placeholder p
// takes (19.3.1.51 txStyles): the title style for the titles, the body
// style for the bodies and content placeholders, the other style for the
// other placeholders; none for a shape that is no placeholder, whose text
// takes the presentation's default text style alone, as Impress prints
// it.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/tdf151008_eaVertAnchor's text boxes, of no size of their
//     own on a master whose other style sets 15.12 points, print at the
//     default text style's 18 points, upright or vertical.
func (l *layer) styleFor(p placeholder, isPh bool) *ooxml.Element {
	m := l.masterOf()
	switch {
	case !isPh:
		return nil
	case p.class() == "title":
		return m.title
	case p.class() == "body":
		return m.body
	}
	return m.other
}
