package docx

import "github.com/gotenberg/litho/pkg/internal/limits"

// paraNodeCost and runNodeCost are what a paragraph and a run of the
// layout tree cost the conversion's memory budget while the converter
// builds the tree: the nodes each makes, their slots in their parents'
// children, a run's text and what the converter keeps a paragraph beside
// its nodes. A table's cells are charged by the paragraphs and runs they
// hold.
//
// # Corpus evidence
//
//   - probe, docx: the tree of 20,000 empty paragraphs holds 683 bytes of
//     live heap a paragraph; of 20,000 plain runs, twenty a paragraph,
//     618 bytes a run, a paragraph's share included; of a table of
//     10,000 rows of two cells, each a paragraph of one run, 1,332 bytes
//     a cell (TestTreeHold_CoversTheTree).
const (
	paraNodeCost = 768
	runNodeCost  = 640
)

// treeHold is what the tree the converter builds holds of the
// conversion's memory budget, from the document's load until the tree is
// finished and its styles shared ([document.releaseTree]): each paragraph
// ([paraNodeCost]) and run ([runNodeCost]) built and each style the
// document's table adopts ([limits.StyleCost]). The layout charges the
// boxes it makes of the nodes and the styles they hold once it lays the
// tree out, so the hold is given back before the layout starts.
type treeHold struct {
	mem  *limits.Budget
	held int64
}

// releaseTree gives back what the tree held and stops charging it.
func (d *document) releaseTree() {
	if d.tree == nil {
		return
	}
	d.tree.mem.Release(d.tree.held)
	d.tree = nil
}

// holdShared charges a style the document's table has just adopted,
// recording the refusal.
func (d *document) holdShared() {
	d.chargeTree(limits.StyleCost, "computed styles")
}

// holdNodes charges cost bytes of nodes while the tree is held, recording
// the refusal; it does nothing once the tree is released.
func (d *document) holdNodes(cost int64) {
	if d.tree != nil {
		d.chargeTree(cost, "layout nodes")
	}
}

// chargeTree charges n bytes of the tree, recording the refusal.
func (d *document) chargeTree(n int64, what string) {
	if err := d.tree.mem.Charge(n, what); err != nil {
		d.stop(err)
		return
	}
	d.tree.held += n
}
