package sheet

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// fieldOf makes the drawing d, a form control of box rc on the sheet, the
// form field of the page when one of regs holds it whole and it is not
// laid out from the right: what stays on the page under its widget, in
// the coordinates of the page's cells, and the elements of the control:
// the Form element of its widget, which holds the widget alone (ISO
// 14289-1, 7.18.4), after a P element of what stays on the page, its
// caption, when anything does. The field waits in b.fields until the page places it. It returns
// false, drawing nothing, for a control no region holds whole, one
// Field.Widget refuses, or one past [typeset.MaxFieldsPerPage] on the
// page or [typeset.MaxFields] in the book, each past the caps with a
// warning; shown reports a control a region shows part of.
func (b *pageBuilder) fieldOf(d *Drawing, rc typeset.Rect, regs []*region) (frags []typeset.Fragment, elems []*typeset.StructElem, ok, shown bool) {
	g := b.g
	for _, rg := range regs {
		x := rg.x0 + rc.X - g.layoutColX(rg.cols.first)
		y := rg.y0 + rc.Y - g.layoutRowY(rg.rows.first)
		if x < rg.x0+rg.w && y < rg.y0+rg.h && x+rc.Width > rg.x0 && y+rc.Height > rg.y0 {
			shown = true
		}
		const slack = 0.01
		if rg.rtl || x < rg.x0-slack || y < rg.y0-slack || x+rc.Width > rg.x0+rg.w+slack || y+rc.Height > rg.y0+rg.h+slack {
			continue
		}
		if len(b.fields) >= typeset.MaxFieldsPerPage || b.fieldCount >= typeset.MaxFields {
			b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a page holds more than %d form fields or the book more than %d; the rest print without their field", typeset.MaxFieldsPerPage, typeset.MaxFields))
			return nil, nil, false, true
		}
		box := typeset.Rect{X: x, Y: y, Width: rc.Width, Height: rc.Height}
		wr, on, off, ok := d.Field.Widget(b.ctx, box)
		if !ok || !numeric.PositiveFinite(wr.Width) || !numeric.PositiveFinite(wr.Height) {
			return nil, nil, false, true
		}
		form := &typeset.StructElem{Role: "Form"}
		var page []typeset.Fragment
		if d.Field.Page != nil {
			page = d.Field.Page(b.ctx, box)
			if p := (&typeset.StructElem{Role: "P"}); adopt(page, p) {
				elems = append(elems, p)
			}
		}
		elems = append(elems, form)
		f := d.Field.Field
		f.Rect, f.Parent = wr, form
		f.Appearance = on
		if f.Kind == typeset.FieldCheckBox || f.Kind == typeset.FieldRadio {
			f.OffAppearance = off
		}
		b.fields = append(b.fields, f)
		b.fieldCount++
		return page, elems, true, true
	}
	return nil, nil, false, shown
}

// placeFields returns the fields of the page's cells on the page: each
// rectangle and appearance scaled by zoom z and moved by (ox, oy), as the
// cells are.
func placeFields(fields []typeset.Field, z, ox, oy float64) []typeset.Field {
	m := typeset.Matrix{A: z, D: z, E: ox, F: oy}
	group := func(frags []typeset.Fragment) []typeset.Fragment {
		if len(frags) == 0 {
			return nil
		}
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: frags}}
	}
	for i := range fields {
		f := &fields[i]
		f.Rect = typeset.Rect{X: float64(f.Rect.X*z) + ox, Y: float64(f.Rect.Y*z) + oy, Width: f.Rect.Width * z, Height: f.Rect.Height * z}
		f.Appearance, f.OffAppearance = group(f.Appearance), group(f.OffAppearance)
	}
	return fields
}
