package office

import "github.com/gotenberg/litho/pkg/internal/limits"

// textChargeStep is how many bytes of text past the elements' share an
// XML parse reads between two charges of the memory budget.
const textChargeStep = 64 << 10

// TextCharge charges a conversion's memory budget for the text an XML
// parse keeps, its character data and attribute values, beyond what the
// elements' own charge covers. [limits.XMLElementCost] counts an element
// with its text and attributes, so a part whose strings average that much
// an element costs nothing more; past it, each byte costs one, the bytes of
// a string the tree keeps. A part of few elements holding long strings is
// charged its strings, not its element count.
//
// A TextCharge counts one parse and is not safe for concurrent use.
type TextCharge struct {
	mem      *limits.Budget
	elements int64
	text     int64
	charged  int64
}

// NewTextCharge returns a TextCharge of one parse charging mem, which may
// be nil.
func NewTextCharge(mem *limits.Budget) *TextCharge {
	return &TextCharge{mem: mem}
}

// Element counts one more node the parse keeps, which the parser charges
// [limits.XMLElementCost] itself.
func (c *TextCharge) Element() { c.elements++ }

// Add counts n more bytes of strings the parse keeps, charging their excess
// over the elements' share once it reaches a step. It fails with the
// budget's refusal.
func (c *TextCharge) Add(n int) error {
	c.text += int64(n)
	if c.over() < textChargeStep {
		return nil
	}
	return c.Settle()
}

// Settle charges whatever excess the counted strings hold over the
// elements' share, at the parse's end. It fails with the budget's refusal.
func (c *TextCharge) Settle() error {
	over := c.over()
	if over <= 0 {
		return nil
	}
	if err := c.mem.ChargeUnits(over, 1, "XML text"); err != nil {
		return err
	}
	c.charged += over
	return nil
}

// Charged returns what the parse's strings were charged.
func (c *TextCharge) Charged() int64 { return c.charged }

// over returns the counted strings' excess over the elements' share and
// what is charged already.
func (c *TextCharge) over() int64 {
	return c.text - c.elements*limits.XMLElementCost - c.charged
}

// Hold returns what the parse holds of the budget once it has ended, its
// charge charged: the elements' and the strings' charges together.
func (c *TextCharge) Hold(charged int64) *TreeHold {
	return &TreeHold{mem: c.mem, held: charged, nodes: c.elements, text: c.text}
}

// TreeHold is what one parsed XML tree holds of a conversion's memory
// budget while its nodes are dropped, part or all of it. The strings of a
// dropped node may live on in the model, which keeps character data and
// attribute values without charging them again, so the hold never falls
// below the bytes of every string the parse made: it keeps the larger of
// the live nodes' share ([limits.XMLElementCost] each) and those bytes, as
// a parse of the live nodes holding every string would be charged, and
// never more than the parse charged.
//
// A TreeHold is not safe for concurrent use.
type TreeHold struct {
	mem   *limits.Budget
	held  int64
	nodes int64
	text  int64
}

// Nodes returns the nodes of the tree the hold counts live.
func (h *TreeHold) Nodes() int64 { return h.nodes }

// Drop gives back what the hold no longer needs once n more of its nodes
// are garbage.
func (h *TreeHold) Drop(n int64) {
	h.nodes = max(h.nodes-n, 0)
	keep := max(h.nodes*limits.XMLElementCost, h.text)
	if keep >= h.held {
		return
	}
	h.mem.Release(h.held - keep)
	h.held = keep
}
