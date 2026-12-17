package layout

import "github.com/gotenberg/litho/pkg/internal/css"

// NumberedLine is a line box of a block [Options.CountLines] holds, as
// [Options.LinesPlaced] reports it.
type NumberedLine struct {
	// Node is the block the line belongs to.
	Node *Node
	// Page is the 0-based index of the page the line lands on.
	Page int
	// Baseline is the line's baseline, Left and Right the left and right
	// edges of the page area or of the column the line lies in, in page
	// coordinates: the edges a line number stands off from.
	Baseline, Left, Right float64
}

// numberedLines returns the line boxes of the blocks CountLines holds, in
// tree order, for a document of n pages; an anonymous block inside such
// a block counts as part of it. A hidden block's lines are left out, and
// so are those of a page [Options.PageModes] turns, as every line of a
// turned flow is.
func (e *engine) numberedLines(rb *box, n int) []NumberedLine {
	var out []NumberedLine
	var walk func(b *box, counted *Node, depth int)
	walk = func(b *box, counted *Node, depth int) {
		if depth > maxTreeDepth || b.hidden {
			return
		}
		if b.node != nil && !b.anon {
			counted = nil
			if e.opts.CountLines[b.node] {
				counted = b.node
			}
		}
		if counted != nil {
			x0, w := 0.0, -1.0
			for a := b.parent; a != nil; a = a.parent {
				if a.mc != nil {
					x0, w = a.contentX(), a.mc.w
					break
				}
			}
			for _, l := range b.lines {
				x, y := toFlow(b, x0, l.y+l.baseline)
				d := e.dest(x, y)
				if d.Page < 1 || d.Page > n || e.pageTurn(d.Page-1) != css.HorizontalTB {
					continue
				}
				right := w
				if right < 0 {
					pb := e.box(d.Page - 1)
					right = pb.Width - pb.Margin[css.Left] - pb.Margin[css.Right]
				}
				out = append(out, NumberedLine{Node: counted, Page: d.Page - 1, Baseline: d.Y, Left: d.X, Right: d.X + right})
			}
		}
		for _, k := range b.kids {
			walk(k, counted, depth+1)
		}
	}
	walk(rb, nil, 0)
	return out
}
