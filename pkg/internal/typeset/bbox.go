package typeset

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// elemBox is the box an element's own content paints, in the default user
// space of the page it paints on.
type elemBox struct {
	x0, y0, x1, y1 float64
	// page is the index of the page, -1 once the content reaches a second
	// page or a run whose face gives no glyph box: the box is then not
	// known.
	page int
}

// union adds b to a, which is known once page is set.
func (a *elemBox) union(b elemBox) {
	switch {
	case b.page < 0 || a.page >= 0 && a.page != b.page:
		a.page = -1
	case a.page < 0:
	default:
		a.x0, a.y0 = math.Min(a.x0, b.x0), math.Min(a.y0, b.y0)
		a.x1, a.y1 = math.Max(a.x1, b.x1), math.Max(a.y1, b.y1)
	}
}

// bboxRoles are the elements written with a BBox layout attribute: the
// illustrations and the tables (ISO 32000-1, 14.8.5.4.3, Table 344; ISO
// 32000-2, 14.8.5.4.3, Table 378), which ISO 14289-2, 8.2.5.29 asks of a
// Figure. Immutable lookup table.
var bboxRoles = map[string]bool{"Figure": true, "Formula": true, "Table": true}

// measure records, for the element the leaf fragment f belongs to, the
// box f paints on the page: what the BBox of a Figure, a Formula or a
// Table around that element encloses. The box follows the transform in
// force and the translation folded into the coordinates; an artifact, or
// a stream that writes no marked content, records nothing.
func (p *pageWriter) measure(ctx context.Context, f Fragment) error {
	st := p.w.st
	if st == nil || p.bare {
		return nil
	}
	var parent *StructElem
	switch v := f.(type) {
	case *Text:
		parent = v.Parent
	case *Image:
		parent = v.Parent
	case *Path:
		parent = v.Parent
	}
	if parent == nil {
		return nil
	}
	t := multiply(Matrix{A: 1, D: 1, E: p.off.X, F: p.off.Y}, p.ctm)
	b := newBounds()
	known := true
	if v, ok := f.(*Text); ok {
		var err error
		if known, err = p.runBounds(ctx, &b, v, t); err != nil {
			return err
		}
	} else if _, err := p.bounds(ctx, &b, []Fragment{f}, t); err != nil {
		return err
	}
	if known && !(b.x1 >= b.x0 && b.y1 >= b.y0) {
		// It paints nothing: no box to add.
		return nil
	}
	box := elemBox{page: -1}
	if known {
		// The model's page space runs down from the top edge; the default
		// user space runs up from the bottom (ISO 32000-1, 8.3.2.3).
		box = elemBox{x0: b.x0, y0: p.height - b.y1, x1: b.x1, y1: p.height - b.y0, page: p.index}
	}
	if st.boxes == nil {
		st.boxes = map[*StructElem]elemBox{}
	}
	if old, ok := st.boxes[parent]; ok {
		old.union(box)
		box = old
	}
	st.boxes[parent] = box
	return nil
}

// runBounds adds to b the box of the run v under t, false when its face
// gives no glyph box: the face's glyph box at the run's first and last
// glyph positions, as [pageWriter.textBounds] places it at each glyph,
// spanned once in text space and mapped as one rectangle.
func (p *pageWriter) runBounds(ctx context.Context, b *bounds, v *Text, t Matrix) (bool, error) {
	if len(v.Glyphs) == 0 {
		return true, nil
	}
	run := newBounds()
	ok, err := p.textBounds(ctx, &run, v, Identity)
	if err != nil || !ok {
		return ok, err
	}
	if run.x1 >= run.x0 && run.y1 >= run.y0 {
		b.box(t, run.x0, run.y0, run.x1, run.y1)
	}
	return true, nil
}

// bboxes returns, at each element's index in order, the box of the content
// it and its descendants paint, gathered from the leaves up: in preorder an
// element comes after its parent, so one backward pass folds every
// element into its parent.
func (st *structState) bboxes() []elemBox {
	if len(st.boxes) == 0 {
		return nil
	}
	out := make([]elemBox, len(st.order))
	seen := make([]bool, len(st.order))
	for i := len(st.order) - 1; i >= 0; i-- {
		if own, ok := st.boxes[st.order[i]]; ok {
			if seen[i] {
				out[i].union(own)
			} else {
				out[i], seen[i] = own, true
			}
		}
		if pi := st.parents[i]; pi >= 0 && seen[i] {
			if seen[pi] {
				out[pi].union(out[i])
			} else {
				out[pi], seen[pi] = out[i], true
			}
		}
	}
	for i := range out {
		if !seen[i] {
			out[i].page = -1
		}
	}
	return out
}

// layoutBBox returns the Layout attribute object stating box as the BBox
// of an element that paints on one page (ISO 32000-1, 14.8.5.4.3, Table
// 344: the rectangle that encloses its visible content, for an element on
// a single page alone), nil for a box not known.
func layoutBBox(box elemBox) ast.PdfObject {
	if box.page < 0 || !numeric.Finite(box.x0+box.y0+box.x1+box.y1) {
		return nil
	}
	return ast.PdfDict{
		"O":    ast.PdfName("Layout"),
		"BBox": ast.PdfArray{pdfReal(math.Floor(box.x0*100) / 100), pdfReal(math.Floor(box.y0*100) / 100), pdfReal(math.Ceil(box.x1*100) / 100), pdfReal(math.Ceil(box.y1*100) / 100)},
	}
}
