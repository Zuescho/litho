package odt

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// treeNodeCost is what one node of the layout tree costs the conversion's
// memory budget while the builder makes the tree: the layout.Node, 288
// bytes on a 64-bit platform, its slot in its parent's children and its
// share of what the builder keeps a paragraph (its entry in
// [builder.meta]).
//
// # Corpus evidence
//
//   - probe, odt: the tree of 20,000 plain paragraphs holds 321 bytes of
//     live heap a node, its nodes sharing their styles; trees of
//     paragraphs of a link and a tab, and of spans each of its own text
//     style, hold 849 and 2,968 a node with the styles charged apart
//     (TestTreeHold_CoversTheTree).
const treeNodeCost = 384

// treeHold is what the tree the builder makes holds of the conversion's
// memory budget, from the builder's start until the tree is finished and
// its styles shared ([builder.releaseTree]): its nodes ([treeNodeCost]),
// each style its table adopts and each style a node holds outside the
// table ([limits.StyleCost]). Once the tree is finished, the styles a
// node does not share are garbage, and the layout charges the boxes it
// makes of the nodes and the styles they hold, so the hold is given back
// before the layout starts.
type treeHold struct {
	mem  *limits.Budget
	held int64
	// adopted holds the styles the builder's table adopted while the hold
	// lasts; a node holding another style holds one of its own.
	adopted map[*css.Style]struct{}
	// fresh is the last style of its own a node was charged for: the
	// nodes a construct makes in a row often hold one style.
	fresh *css.Style
}

// holdTree starts charging the tree the builder makes to the conversion's
// budget.
func (b *builder) holdTree() {
	b.tree = &treeHold{mem: limits.BudgetFrom(b.ctx), adopted: map[*css.Style]struct{}{}}
}

// releaseTree gives back what the tree held and stops charging it.
func (b *builder) releaseTree() {
	if b.tree == nil {
		return
	}
	b.tree.mem.Release(b.tree.held)
	b.tree = nil
}

// chargeTree charges n bytes of the tree, recording the refusal.
func (b *builder) chargeTree(n int64, what string) {
	if err := b.tree.mem.Charge(n, what); err != nil {
		if b.err == nil {
			b.err = err
		}
		return
	}
	b.tree.held += n
}

// holdNode charges the node n, and its style when n holds one the
// builder's table did not adopt.
func (b *builder) holdNode(n *layout.Node) {
	b.chargeTree(treeNodeCost, "layout nodes")
	st := n.Style
	if st == nil || st == b.tree.fresh {
		return
	}
	if _, ok := b.tree.adopted[st]; ok {
		return
	}
	b.tree.fresh = st
	b.chargeTree(limits.StyleCost, "computed styles")
}

// holdShared charges st, a style the builder's table has just adopted.
func (b *builder) holdShared(st *css.Style) {
	b.tree.adopted[st] = struct{}{}
	b.chargeTree(limits.StyleCost, "computed styles")
}

// nodeLive is what a node of the content tree holds of the heap once the
// parse has ended, its strings aside: its element, its name, its attribute
// slots and its slot in its parent, an element counting as two nodes, its
// start and its end. The parse is charged [limits.XMLElementCost] a node,
// which covers the parse itself; a body dropped gives back this share
// alone, so the account never falls faster than the heap.
//
// # Corpus evidence
//
//   - probe, odt: the content trees of the odt-report-l, odt-report-m and
//     odt-report-s cost inputs, 103,955, 19,854 and 3,710 nodes, hold
//     106.5, 108.7 and 119.6 bytes of live heap a node beside their text.
const nodeLive = 96

// releaseBody drops the body text, the office:text the layout tree is
// built from, once the tree is finished, and gives back the share of the
// memory budget its nodes held ([nodeLive]): the layout and its passes
// read the layout tree, and the headers and footers they build read the
// styles. It keeps what a header or a footer may still read: the forms a
// control names and the declarations of the document's fields. The text
// stays charged, since the layout tree keeps strings that share its
// bytes.
//
// Some constructs read the body again while the pages are laid out: the
// indexes, rebuilt after each layout, and a table formula, which reads
// the body's tables and fields. A document whose body or master pages
// hold an index to update, or whose master pages hold a table formula,
// keeps its body. What the updated indexes take entries from is read
// before the drop ([builder.needs]).
func (b *builder) releaseBody(text *odf.Element) {
	if text == nil || len(b.tocs) > 0 || mastersReadBody(odf.Section(b.pkg.Styles, "master-styles")) {
		return
	}
	if b.updateIndexes {
		b.needs()
	}
	// The body's formulas are computed: no formula reads the body again.
	b.calc = nil
	kids := text.Children
	n := 0
	for i, k := range kids {
		if keptInBody(k) {
			kids[n], kids[i] = kids[i], kids[n]
			n++
		}
	}
	dropped := odf.Element{Children: kids[n:]}
	b.forgetBody(&dropped)
	var after func()
	if bodyReleased != nil {
		after = bodyReleased(&dropped)
	}
	b.pkg.DropContentShare(&dropped, nodeLive)
	clear(kids[n:])
	text.Children = kids[:n]
	if after != nil {
		after()
	}
}

// forgetBody lets go of the elements under root, the body's children
// [builder.releaseBody] drops, that the builder's tables keep: the
// anchors of linked drawings, the comments and the captions are looked up
// by the element being built, and the body is built no more. The tables
// keep the entries of the headers and footers.
func (b *builder) forgetBody(root *odf.Element) {
	// An entry is set just before the drawing it anchors is built.
	b.linkAnchors = nil
	var byElem map[*odf.Element]*commentEntry
	if b.comments != nil {
		byElem = b.comments.byElem
		for _, ce := range byElem {
			// The comments' elements serve their reading alone.
			ce.el = nil
		}
	}
	if len(byElem) == 0 && len(b.captions) == 0 {
		return
	}
	stack := slices.Clone(root.Children)
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		delete(byElem, e)
		delete(b.captions, e)
		stack = append(stack, e.Children...)
	}
}

// keptInBody reports a child of office:text that a header or a footer
// may still read once the body is dropped: the forms its controls name
// (ODF 1.3, Part 3, 13.2 office:forms) and the declarations of the
// document's fields (7.4.1, 7.4.12, 7.4.13 and 7.4.14).
func keptInBody(el *odf.Element) bool {
	switch {
	case el.Is(odf.NSOffice, "forms"):
		return true
	case el.Name.Space != odf.NSText:
		return false
	}
	switch el.Name.Local {
	case "sequence-decls", "variable-decls", "user-field-decls", "dde-connection-decls":
		return true
	}
	return false
}

// mastersReadBody reports master pages, the master-styles element ms,
// whose headers and footers read the body while the pages are laid out:
// one holding a table formula or an index.
func mastersReadBody(ms *odf.Element) bool {
	if ms == nil {
		return false
	}
	stack := []*odf.Element{ms}
	for steps := 0; len(stack) > 0 && steps < odf.MaxElements; steps++ {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.IsText() {
			continue
		}
		if cur.Name.Space == odf.NSText {
			switch cur.Name.Local {
			case "table-of-content", "alphabetical-index", "bibliography", "illustration-index", "table-index", "object-index", "user-index":
				return true
			}
		}
		if _, ok := cur.Lookup(odf.NSTable, "formula"); ok {
			return true
		}
		stack = append(stack, cur.Children...)
	}
	// Master pages past the walk's bound are not known not to read it.
	return len(stack) > 0
}

// bodyReleased, when set by a test, is called with the element holding
// the body's children [builder.releaseBody] drops before it drops them,
// and what it returns once they are dropped.
var bodyReleased func(dropped *odf.Element) func()
