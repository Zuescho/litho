package odt

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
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
