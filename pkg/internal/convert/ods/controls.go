package ods

import (
	"cmp"
	"context"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// control adds the draw:control el of the sheet (ODF 1.3, Part 3,
// 10.3.13) as LibreOffice prints the form element it names (13.5)
// ([reader.fieldControl]): its frame, mark, label and value on the page,
// as its styles say; at is its anchor cell, nil for a control of the
// sheet. When the conversion writes form fields (office.Options
// FormFields), a control of a kind a field takes becomes one. A control
// naming no element of the sheet's office:forms prints nothing, with a
// warning; one that does not print (form:printable false) prints nothing.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/move-cell-anchored-shapes.ods prints its 59.4 by
//     18.8 point push button as a #c0c0c0 box of its frame, "Push Button"
//     in DejaVu Sans 8 points centred across it, the baseline 2.7 points
//     below the frame's middle.
//   - libreoffice/ods: sc/tdf106181.ods prints its 124.3 by 45.9 point
//     check box as a white box of its frame, a square of 8.022 points
//     stroked 0.794 wide at 0.794 from the frame's left edge, centred on
//     its height, and "Check Box" in DejaVu Sans 8 points 11.991 from the
//     frame's left edge, clipped to the frame, the ✘ of OpenSymbol at
//     8.022 points at (0.85, 1.276) in the square.
//   - probe, ods: gotenberg/gotenberg:9.10.3 prints a sheet's text, list,
//     drop-down list, combo box, check box and push button controls with
//     exportFormFields false and true alike: each control's value or label
//     shows on the page, in its frame where its style draws one.
func (r *reader) control(ts *tableState, el *odf.Element, at *sheet.Anchor) {
	if at != nil && (ts.rowHidden || ts.colHidden(at.Column)) {
		return
	}
	if ts.formIDs == nil {
		ts.formIDs = odf.FormIndex(ts.forms)
	}
	fe := ts.formIDs[el.A(odf.NSDraw, "control")]
	if fe == nil {
		r.warn("form-controls", warn.FormWidgetOmitted, warn.Omitted, "form controls whose element the forms do not hold are not drawn")
		return
	}
	if fe.A(odf.NSForm, "printable") == "false" {
		return
	}
	r.fieldControl(ts, el, fe, at)
}

// fieldControl adds the draw:control el, which draws the form element fe,
// as LibreOffice prints it when it writes form fields
// ([formfield.LayerPage]): its frame, mark and label on the page, in the
// style its draw:style-name and draw:text-style-name state
// ([formfield.ODFLayerStyle]), and its value or checked mark
// ([formfield.LayerWidget]). When the conversion writes form fields, a
// kind a field takes ([formfield.ODFField]) becomes a field whose widget
// is the mark or the inside of the frame; otherwise the widget's drawing
// prints on the page with the rest. A push button prints alike and becomes
// no field; a kind no field takes and that is no push button prints
// nothing, with a warning. Where the field cannot be (a turned control,
// one a page cuts), the control prints whole. A text field, a combo box
// or a drop-down list box linked to a cell of its sheet shows that cell's
// text ([reader.linkedValue]).
func (r *reader) fieldControl(ts *tableState, el, fe *odf.Element, at *sheet.Anchor) {
	f, ok := formfield.ODFField(fe, r.fields)
	if ok {
		r.linkedValue(ts, fe, &f)
	}
	if ok && formfield.Bound(&f) {
		r.warn("form-field-limit", warn.LimitReached, warn.Omitted, formfield.CutMessage)
	}
	button := fe.Name.Local == "button"
	if !ok && !button {
		r.warn("form-controls", warn.FormWidgetOmitted, warn.Omitted, "form controls other than text, list, combo, check box, radio and push button controls are not drawn")
		return
	}
	dx, dy := 0.0, 0.0
	if at != nil {
		dx, dy = ts.colLeft(at.Column), ts.rowY
	}
	art, okArt := r.geometryArt(el, nil, nil, nil, dx, dy)
	if !okArt || art.logic == nil {
		return
	}
	fonts, st := r.fonts, formfield.ODFLayerStyle(r.styles, odf.ScopeContent, el)
	page := func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
		return formfield.LayerPage(ctx, fonts, fe, st, box)
	}
	widget := func(ctx context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment) {
		return formfield.LayerWidget(ctx, fonts, fe, &f, st, box)
	}
	// local draws the whole control in its unturned box: what stays on the
	// page and what its widget draws, the state it holds. A control resized
	// with its cells is drawn by it ([reader.place]).
	local := func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
		if !ok {
			return page(ctx, box)
		}
		return formfield.LayerFlat(ctx, fonts, fe, &f, st, box)
	}
	nb := *art.logic
	nb.local = local
	art.logic = &nb
	m := nb.lin
	m.E, m.F = nb.x, nb.y
	art.draw = func(ctx context.Context) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: local(ctx, typeset.Rect{Width: nb.w, Height: nb.h})}}
	}
	art.text = fe.A(odf.NSForm, "label")
	if ok {
		art.text = cmp.Or(f.Value, art.text)
		if r.formFields {
			r.fields++
			art.field = &ctrlField{f: f, page: page, widget: widget}
		}
	}
	r.place(ts, el, at, art)
}

// linkedValue sets the value of the field f of the form element fe, a
// text-like field, a combo box or a drop-down list box, to the text of the
// cell its form:linked-cell names on the sheet being read (ODF 1.3, Part
// 3, 19.236), as Calc shows a control bound to a cell; a drop-down list
// box selecting by its items (form:list-linkage-type selection, the
// default, 19.239) shows the item whose label is that text, and none when
// no item has it. A cell of another sheet, and a list box linked by
// index, keep the value the form element states.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/shapes_foreground_background.fods prints its
//     drop-down list box, linked to the empty cell E2, without a value,
//     though its item 12 is form:current-selected.
//   - probe, ods: gotenberg/gotenberg:9.10.3 prints a drop-down list box
//     linked to a cell holding "Beta" as Beta, though its item Alpha is
//     form:current-selected, one linked to an empty cell without a value,
//     and a text field linked to a cell holding "Cell text" as Cell text
//     over its form:current-value; with exportFormFields false and true.
func (r *reader) linkedValue(ts *tableState, fe *odf.Element, f *typeset.Field) {
	link, ok := fe.Lookup(odf.NSForm, "linked-cell")
	if !ok || ts.table == nil {
		return
	}
	dropdown := fe.Is(odf.NSForm, "listbox") && f.Kind == typeset.FieldCombo
	switch {
	case dropdown:
		if lt := fe.A(odf.NSForm, "list-linkage-type"); lt != "" && lt != "selection" {
			return
		}
	case f.Kind != typeset.FieldText && f.Kind != typeset.FieldCombo:
		return
	}
	if name := linkTable(link); name != "" && name != ts.sh.Name {
		return
	}
	at, ok := cellRef(link)
	if !ok || at.whole {
		return
	}
	v := ts.cellText(at.row, at.col)
	if !dropdown {
		f.Value = v
		return
	}
	f.Value, f.Selected = "", nil
	for _, o := range f.Options {
		if o == v && v != "" {
			f.Value = o
			break
		}
	}
}

// linkTable returns the table name of a cell address (ODF 1.3, Part 3,
// 9.2.1), unquoted, "" when it names none.
func linkTable(s string) string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "$")
	i := strings.LastIndexByte(s, '.')
	if i <= 0 {
		return ""
	}
	name := strings.TrimPrefix(s[:i], "$")
	if len(name) >= 2 && name[0] == '\'' && name[len(name)-1] == '\'' {
		name = strings.ReplaceAll(name[1:len(name)-1], "''", "'")
	}
	return name
}

// cellText returns the text of the cell at row and col of the table being
// read: its paragraphs joined by line ends, "" for an empty cell or one
// past the table. The table's rows, row groups and header rows included,
// are indexed once, each row's repetition counted, up to [maxRows].
func (ts *tableState) cellText(row, col int) string {
	if ts.rowIndex == nil {
		ts.rowIndex = []rowSpan{}
		n := 0
		var walk func(el *odf.Element, depth int)
		walk = func(el *odf.Element, depth int) {
			if depth > maxGroupDepth {
				return
			}
			for _, c := range el.Children {
				if n >= maxRows {
					return
				}
				switch {
				case c.Is(odf.NSTable, "table-row"):
					ts.rowIndex = append(ts.rowIndex, rowSpan{start: n, el: c})
					n += repeat(c, "number-rows-repeated", maxRows)
				case c.Is(odf.NSTable, "table-rows"), c.Is(odf.NSTable, "table-header-rows"), c.Is(odf.NSTable, "table-row-group"):
					walk(c, depth+1)
				}
			}
		}
		walk(ts.table, 0)
	}
	i := sort.Search(len(ts.rowIndex), func(i int) bool { return ts.rowIndex[i].start > row }) - 1
	if i < 0 {
		return ""
	}
	n := 0
	for _, c := range ts.rowIndex[i].el.Children {
		if !c.Is(odf.NSTable, "table-cell") && !c.Is(odf.NSTable, "covered-table-cell") {
			continue
		}
		k := repeat(c, "number-columns-repeated", maxColumns)
		if col < n+k {
			var lines []string
			for _, p := range c.All(odf.NSText, "p") {
				lines = append(lines, p.TextContent())
			}
			return strings.Join(lines, "\n")
		}
		n += k
		if n >= maxColumns {
			break
		}
	}
	return ""
}

// rowSpan is a table:table-row of a table and the index of its first
// row.
type rowSpan struct {
	start int
	el    *odf.Element
}
