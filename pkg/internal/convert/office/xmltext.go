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

// over returns the counted strings' excess over the elements' share and
// what is charged already.
func (c *TextCharge) over() int64 {
	return c.text - c.elements*limits.XMLElementCost - c.charged
}
