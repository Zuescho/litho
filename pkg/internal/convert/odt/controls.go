package odt

import (
	"context"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// controlElem returns the office:forms element a draw:control draws (ODF
// 1.3, Part 3, 10.3.13 draw:control and 13.5), the element whose form:id
// or xml:id names it; nil when none does.
func (b *builder) controlElem(c *odf.Element) *odf.Element {
	id := c.A(odf.NSDraw, "control")
	if id == "" {
		return nil
	}
	if b.formIDs == nil {
		b.formIDs = odf.FormIndex(odf.Section(b.pkg.Content, "body").Child(odf.NSOffice, "text").Child(odf.NSOffice, "forms"))
	}
	return b.formIDs[id]
}

// formControl builds the box of the draw:control c of geometry g (ODF 1.3,
// Part 3, 10.3.13): the frame, in its size, and what the control shows,
// as LibreOffice prints it (see [formfield.ODFControlSize] and [formfield.ODFMarkScale]). A
// control in a
// header or a footer, or one that does not print (form:printable false),
// keeps its room and prints nothing. When the conversion writes fields
// (office.Options FormFields), a control of the kinds [formfield.ODFField]
// lists joins b.controls, which [formfield.Attach] makes into fields once
// laid out, its box the node of the Role Form that holds what it shows.
func (b *builder) formControl(c *odf.Element, g frameGeom) *layout.Node {
	st := b.frameBox(g)
	st.Display = css.InlineBlock
	for i := range st.Padding {
		st.Padding[i] = css.Pts(0)
	}
	st.Border = [4]css.Border{}
	n := b.node(&layout.Node{Kind: layout.Element, Style: st, Role: "Form"})
	el := b.controlElem(c)
	if el == nil {
		b.warn("form-control", warn.FormWidgetOmitted, warn.Omitted, "a form control whose element the forms do not hold prints as its empty frame")
		frame(st)
		n.PrintField = typeset.PrintField{Role: typeset.PrintText}
		return n
	}
	if b.hf != nil || el.A(odf.NSForm, "printable") == "false" {
		return n
	}
	f, ok := formfield.ODFField(el, len(b.controls))
	if ok && formfield.Bound(&f) {
		b.warn("form-field-limit", warn.LimitReached, warn.Omitted, formfield.CutMessage)
	}
	n.PrintField = formfield.ODFPrinted(el, &f)
	var other func([]typeset.Fragment, typeset.Rect, *typeset.Measurer) []typeset.Fragment
	switch el.Name.Local {
	case "text", "formatted-text", "date", "time", "number", "combobox":
		frame(st)
		n.Children = b.controlLine(formfield.ODFValue(el), g, formfield.ODFControlFamily, formfield.ODFControlSize, formfield.ODFControlLine)
	case "textarea":
		frame(st)
		n.Children = b.controlLine(strings.ReplaceAll(formfield.ODFValue(el), "\n", ""), g, formfield.ODFControlFamily, formfield.ODFControlSize, formfield.ODFControlLine)
	case "listbox":
		frame(st)
		if el.A(odf.NSForm, "dropdown") == "true" {
			n.Children = b.controlLine(f.Value, g, formfield.ODFDropFamily, formfield.ODFDropSize, formfield.ODFDropLine)
			break
		}
		n.Children = b.listRows(el)
	case "checkbox", "radio":
		mark := formfield.ODFMark(f.Kind)
		on, off := mark(true), mark(false)
		if !f.Checked {
			on, off = off, on
		}
		n.Children = []*layout.Node{b.node(&layout.Node{Kind: layout.Replaced, Style: markStyle(g), Picture: &layout.Picture{
			Width: max(g.w, 1), Height: max(g.h, 1),
			Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment { return on(r) },
		}})}
		other = func(_ []typeset.Fragment, r typeset.Rect, _ *typeset.Measurer) []typeset.Fragment { return off(r) }
	case "button":
		st.BackgroundColor = css.Color{R: 0.753, G: 0.753, B: 0.753, A: 1}
		n.Children = b.controlLine(el.A(odf.NSForm, "label"), g, formfield.ODFControlFamily, formfield.ODFControlSize, formfield.ODFControlLine)
		n.Children[0].Style.TextAlign = css.AlignCenter
	default:
		frame(st)
		b.warn("form-control", warn.FormWidgetOmitted, warn.Omitted, "a form control of a kind litho does not draw prints as its empty frame")
	}
	if ok && b.formFields {
		ctl := &formfield.Control{ID: formfield.NodeID(len(b.controls)), Box: true, Field: f, Other: other}
		n.ID = ctl.ID
		b.controls = append(b.controls, ctl)
	}
	return n
}

// frame gives st the frame LibreOffice prints around a text or list
// control: a black line of [formfield.ODFFrameWidth] points.
func frame(st *css.Style) {
	bd := css.Border{Width: formfield.ODFFrameWidth, Style: css.Solid, Color: css.Color{A: 1}}
	st.Border = [4]css.Border{bd, bd, bd, bd}
}

// controlLine returns the text a control of geometry g shows on one
// line: s set in family at size, [formfield.ODFControlPad] from the frame's left edge,
// the face's ascent and descent, line of the em, centred on the frame's
// height. An empty s shows a no-break space, which draws nothing and gives
// the control content of its own, so the Form element of its node holds
// what a field takes.
func (b *builder) controlLine(s string, g frameGeom, family string, size, line float64) []*layout.Node {
	if s == "" {
		s = "\u00a0"
	}
	t := textState{size: size, weight: 400, family: [3]string{family, family, family}}
	st := baseStyle()
	applyText(st, t, false)
	st.Display = css.Block
	st.WhiteSpace = css.Pre
	st.LineHeight = css.Pts(size * line)
	st.Padding[css.Left] = css.Pts(formfield.ODFControlPad)
	st.Padding[css.Right] = css.Pts(formfield.ODFControlPad)
	st.Padding[css.Top] = css.Pts(max(0, (g.h-float64(size*line))/2))
	n := b.node(&layout.Node{Kind: layout.Element, Style: st})
	n.Children = []*layout.Node{b.run(s, t)}
	return []*layout.Node{n}
}

// listRows returns the items of the list box el, one a row of
// [formfield.ODFListPitch], each selected one white on black.
func (b *builder) listRows(el *odf.Element) []*layout.Node {
	opts := el.All(odf.NSForm, "option")
	rows := make([]*layout.Node, 0, len(opts))
	for _, o := range opts {
		label := o.A(odf.NSForm, "label")
		if label == "" {
			label = "\u00a0"
		}
		t := textState{size: formfield.ODFControlSize, weight: 400, family: [3]string{formfield.ODFControlFamily, formfield.ODFControlFamily, formfield.ODFControlFamily}}
		if formfield.ODFSelected(o) {
			t.color = &css.Color{R: 1, G: 1, B: 1, A: 1}
		}
		st := baseStyle()
		applyText(st, t, false)
		st.Display = css.Block
		st.WhiteSpace = css.Pre
		st.LineHeight = css.Pts(formfield.ODFListPitch)
		st.Padding[css.Left] = css.Pts(formfield.ODFControlPad)
		if formfield.ODFSelected(o) {
			st.BackgroundColor = css.Color{A: 1}
		}
		row := b.node(&layout.Node{Kind: layout.Element, Style: st})
		row.Children = []*layout.Node{b.run(label, t)}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return b.controlLine("", frameGeom{}, formfield.ODFControlFamily, formfield.ODFControlSize, formfield.ODFControlLine)
	}
	return rows
}

// markStyle returns the style of the drawing of a check box or a radio
// button of geometry g: a block that fills its frame.
func markStyle(g frameGeom) *css.Style {
	st := baseStyle()
	st.Display = css.Block
	st.Width, st.Height = css.Pts(max(g.w, 1)), css.Pts(max(g.h, 1))
	return st
}

// attachControls makes the controls of b into the form fields of the pages
// of res, warning of those that stay printed without a field, past the
// caps included. It fails as formfield.Attach does.
func (b *builder) attachControls(res *layout.Result) error {
	missed, capped, err := formfield.Attach(b.ctx, res, b.controls)
	if err != nil {
		return err
	}
	if missed > 0 && len(b.controls) > 0 {
		b.warn("form-field", warn.FormFieldOmitted, warn.Approximated, "a form control that spans pages or shows nothing is printed without its field")
	}
	if capped > 0 {
		b.warn("form-field-cap", warn.LimitReached, warn.Omitted, formfield.CapMessage)
	}
	return nil
}
