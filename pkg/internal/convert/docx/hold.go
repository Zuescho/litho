package docx

import "github.com/gotenberg/litho/pkg/internal/limits"

// treeHold is what the tree the converter builds holds of the
// conversion's memory budget, from the document's load until the tree is
// finished and its styles shared ([document.releaseTree]): each style the
// document's table adopts ([limits.StyleCost]). The layout charges the
// styles its boxes hold once it lays the tree out, so the hold is given
// back before the layout starts.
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
	if err := d.tree.mem.Charge(limits.StyleCost, "computed styles"); err != nil {
		d.stop(err)
		return
	}
	d.tree.held += limits.StyleCost
}
