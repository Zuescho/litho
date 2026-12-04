package formfield

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// The faces, sizes and places LibreOffice prints a form control's content
// in, as it prints a document without its form fields (exportFormFields
// false) and as the appearance of each field litho writes draws it: a
// text, combo box or list box line in Liberation Sans at 8 points, a
// drop-down list box's line in DejaVu Sans at 12 points, each [ODFControlPad]
// from the frame's left edge, one line centred on the frame's height, a
// list box's items [ODFListPitch] apart from its top.
//
// # Corpus evidence
//
//   - probe, odt: on gotenberg/gotenberg:9.4.1 with exportFormFields
//     false, a 141.7 by 17.1 point text field prints its value in
//     Liberation Sans 8 points 2.1 points right of its frame, its baseline
//     5.8 points above the frame's bottom, the face's ascent and descent
//     centred; a text area prints its value on one line, its line breaks
//     left out, centred alike; a combo box, a date and a formatted field
//     print alike; a drop-down list box prints its selected item in DejaVu
//     Sans 12 points, 4.4 points above the bottom of a 17.1 point frame; a
//     list box prints its items in Liberation Sans 8 points, the first
//     baseline 7.3 points below its top and the next 9.3 points apart,
//     each selected item white on a black bar; the frames are 0.2 point
//     black lines.
//   - libreoffice/odt: odfimport/dateFormFormats.odt: twelve date fields,
//     each /DA (0 0 0 rg /He 8 Tf) when LibreOffice writes its fields.
const (
	ODFControlSize = 8
	ODFDropSize    = 12
	ODFControlPad  = 2.1
	ODFListPitch   = 9.3
	ODFFrameWidth  = 0.2
)

// The faces of [ODFControlSize] and [ODFDropSize], and the ascent plus
// descent of each, as fractions of the em (hhea of Liberation Sans 2.1.5:
// 0.905 and 0.212; of DejaVu Sans 2.37: 0.928 and 0.236).
const (
	ODFControlFamily = "Liberation Sans"
	ODFDropFamily    = "DejaVu Sans"
	ODFControlLine   = 1.117
	ODFDropLine      = 1.164
)

// ODFMarkScale is the side of the square, or the diameter of the circle, a
// check box or a radio button prints at the top-left corner of its frame,
// as a fraction of the frame's shorter side.
//
// # Corpus evidence
//
//   - probe, odt: on gotenberg/gotenberg:9.4.1 with exportFormFields
//     false, a 0.4 cm (11.3 point) check box prints a black square of 8.5
//     points with a 0.6 point border at its frame's top-left corner, a
//     cross 1.5 points inside it when checked, 0.6 point thick; a radio
//     button prints a ring of 8.4 points, 0.6 point thick, and a dot of 6
//     points when selected; the control's form:label is drawn under an
//     empty clip, so nothing of it shows. A push button prints a grey (#c0c0c0) box
//     with its label centred. A control in a page header, and one whose
//     form:printable is false, print nothing.
const ODFMarkScale = 0.75

// ODFPrinted returns the PrintField attributes of the Form element of
// the control el, f the field [ODFField] reads from it: the field's
// own (Printed), pb for a push button or an image button
// (form:button and form:image, ODF 1.3, Part 3, 13.5), and tv, the role of a value shown as
// text, for a kind no field takes, which prints as its frame. A Form
// element that holds content and no widget needs a role (ISO 14289-1,
// 7.18.4), and these attributes are written only where the control
// becomes no widget.
//
// # Corpus evidence
//
//   - litho/odt form-controls, converted by LibreOffice on
//     gotenberg/gotenberg:9.4.1 with exportFormFields false and
//     nativePdfua PDF/UA-1: each of the 21 printed controls is a Figure
//     with a Layout BBox and Placement and neither Alt nor ActualText,
//     which veraPDF refuses under ISO 14289-1, 7.3; no Form element, no
//     PrintField attribute.
func ODFPrinted(el *odf.Element, f *typeset.Field) typeset.PrintField {
	pf := Printed(f)
	switch el.Name.Local {
	case "button", "image":
		pf.Role, pf.Checked = typeset.PrintPushButton, typeset.CheckUnset
	case "text", "textarea", "formatted-text", "date", "time", "number",
		"combobox", "listbox", "checkbox", "radio":
	default:
		pf.Role, pf.Checked = typeset.PrintText, typeset.CheckUnset
	}
	return pf
}

// ODFField returns the field the form control el becomes, the n-th
// control made a field, false for a kind no field takes: a push button, a
// hidden, image, grid, file, password or fixed-text control.
//
// # Corpus evidence
//
//   - probe, odt: on gotenberg/gotenberg:9.4.1, LibreOffice exports a
//     form:text, form:textarea, form:formatted-text and form:date as a
//     text field, the text area multiline; a form:checkbox as a check
//     box; the form:radio of one form:name as one radio button group with
//     the Radio and NoToggleToOff flags; a form:listbox as a list box, a
//     drop-down one as a combo box, a form:multiple one with MultiSelect;
//     a form:combobox as an editable combo box; form:readonly as ReadOnly.
//     The options are written by their labels. A second control of one
//     name takes the suffix _2. A control with form:printable false is
//     neither printed nor exported, a form:button is a push button, and a
//     control in a page header is neither printed nor exported. The /TU
//     of every field is its name, form:title set or not. The widget of a
//     control sits about 2 points inside its frame.
func ODFField(el *odf.Element, n int) (typeset.Field, bool) {
	f := typeset.Field{
		Name:        el.A(odf.NSForm, "name"),
		Description: el.A(odf.NSForm, "title"),
		FontSize:    ODFControlSize,
		ReadOnly:    el.A(odf.NSForm, "readonly") == "true" || el.A(odf.NSForm, "disabled") == "true",
		Required:    el.A(odf.NSForm, "input-required") == "true",
	}
	switch el.Name.Local {
	case "text", "textarea", "formatted-text", "date", "time", "number":
		f.Kind = typeset.FieldText
		f.Value = ODFValue(el)
		f.Multiline = el.Name.Local == "textarea"
		if v, err := intconv.Atoi(el.A(odf.NSForm, "max-length")); err == nil && v > 0 && v <= typeset.MaxFieldText {
			// form:max-length is a non-negative integer (ODF 1.3, Part 3,
			// 19.243); a count past what a field holds is no limit.
			f.MaxLen = v
		}
	case "combobox":
		f.Kind, f.Editable = typeset.FieldCombo, true
		f.Value = ODFValue(el)
		for _, it := range el.All(odf.NSForm, "item") {
			f.Options = append(f.Options, it.A(odf.NSForm, "label"))
		}
	case "listbox":
		f.Kind = typeset.FieldList
		if el.A(odf.NSForm, "dropdown") == "true" {
			f.Kind = typeset.FieldCombo
			f.FontSize = ODFDropSize
		}
		f.MultiSelect = f.Kind == typeset.FieldList && el.A(odf.NSForm, "multiple") == "true"
		for i, o := range el.All(odf.NSForm, "option") {
			label := o.A(odf.NSForm, "label")
			f.Options = append(f.Options, label)
			if ODFSelected(o) {
				f.Selected = append(f.Selected, i)
				if f.Value == "" {
					f.Value = label
				}
			}
		}
		if !f.MultiSelect {
			f.Selected = nil
		}
	case "checkbox":
		f.Kind, f.Checked = typeset.FieldCheckBox, odf.CheckedBox(el)
	case "radio":
		f.Kind, f.Checked = typeset.FieldRadio, ODFSelected(el)
		f.OnState = radioState(el, n)
	default:
		return f, false
	}
	return f, true
}

// ODFValue returns the value a text-like control shows: its
// form:current-value, else its form:value; a date (form:date, ODF 1.3,
// Part 3, 19.230) as LibreOffice's default short date of the en-US
// locale, MM/DD/YY, unless the control's Text property says how it shows.
func ODFValue(el *odf.Element) string {
	if el.Name.Local == "date" {
		for _, p := range el.Child(odf.NSForm, "properties").All(odf.NSForm, "property") {
			if p.A(odf.NSForm, "property-name") == "Text" {
				return p.A(odf.NSOffice, "string-value")
			}
		}
	}
	v, ok := el.Lookup(odf.NSForm, "current-value")
	if !ok {
		v = el.A(odf.NSForm, "value")
	}
	if el.Name.Local == "date" && v != "" {
		for _, pattern := range []string{"2006-01-02", "20060102"} {
			if t, err := time.Parse(pattern, v); err == nil {
				return t.Format("01/02/06")
			}
		}
	}
	return v
}

// ODFSelected reports a form:option or form:radio that is selected:
// form:current-selected, else form:selected (ODF 1.3, Part 3, 19.254 and
// 19.267).
func ODFSelected(el *odf.Element) bool {
	if v, ok := el.Lookup(odf.NSForm, "current-selected"); ok {
		return v == "true"
	}
	return el.A(odf.NSForm, "selected") == "true"
}

// radioState returns the on state of a radio button, which names it in
// its group: its form:value, else its form:label, else its position among
// the controls.
func radioState(el *odf.Element, n int) string {
	for _, v := range []string{el.A(odf.NSForm, "value"), el.A(odf.NSForm, "label")} {
		if v != "" && v != "Off" {
			return v
		}
	}
	return "Choice_" + strconv.Itoa(n+1)
}

// ODFMark returns, for a check box or a radio button, the drawing of
// its on state (on) or its off state in a rectangle, the control's frame:
// a square with a cross, or a ring with a dot, of [ODFMarkScale] of the
// frame's shorter side at its top-left corner.
func ODFMark(kind typeset.FieldKind) func(on bool) func(r typeset.Rect) []typeset.Fragment {
	const line = 0.6
	return func(on bool) func(r typeset.Rect) []typeset.Fragment {
		return func(r typeset.Rect) []typeset.Fragment {
			s := float64(min(r.Width, r.Height) * ODFMarkScale)
			x0, y0 := r.X, r.Y
			black, white := typeset.Black, typeset.Color{R: 1, G: 1, B: 1, A: 1}
			if kind == typeset.FieldRadio {
				out := []typeset.Fragment{
					&typeset.Path{Ops: ellipseOps(x0, y0, x0+s, y0+s), Fill: &typeset.Fill{Color: black}},
					&typeset.Path{Ops: ellipseOps(x0+line, y0+line, x0+s-line, y0+s-line), Fill: &typeset.Fill{Color: white}},
				}
				if on {
					d := float64(s * 0.15)
					out = append(out, &typeset.Path{Ops: ellipseOps(x0+d, y0+d, x0+s-d, y0+s-d), Fill: &typeset.Fill{Color: black}})
				}
				return out
			}
			out := []typeset.Fragment{
				&typeset.Path{Ops: rectOps(x0, y0, s, s), Fill: &typeset.Fill{Color: black}},
				&typeset.Path{Ops: rectOps(x0+line, y0+line, s-2*line, s-2*line), Fill: &typeset.Fill{Color: white}},
			}
			if on {
				in := 1.5
				out = append(out, &typeset.Path{Ops: []typeset.PathOp{
					{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x0 + in, Y: y0 + in}}},
					{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x0 + s - in, Y: y0 + s - in}}},
					{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x0 + s - in, Y: y0 + in}}},
					{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x0 + in, Y: y0 + s - in}}},
				}, Stroke: &typeset.Stroke{Color: black, Width: line}})
			}
			return out
		}
	}
}

// rectOps returns the path of the rectangle at (x, y) of size w by h.
func rectOps(x, y, w, h float64) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + w, Y: y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + w, Y: y + h}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x, Y: y + h}}},
		{Kind: typeset.ClosePath},
	}
}

// ellipseOps returns the path of the ellipse inscribed in the rectangle from
// (x0, y0) to (x1, y1), four Bézier arcs.
func ellipseOps(x0, y0, x1, y1 float64) []typeset.PathOp {
	const k = 0.5522847498 // the control distance of a quarter circle, per radius
	cx, cy := float64((x0+x1)/2), float64((y0+y1)/2)
	rx, ry := float64((x1-x0)/2), float64((y1-y0)/2)
	pt := func(x, y float64) typeset.Point { return typeset.Point{X: x, Y: y} }
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{pt(cx+rx, cy)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(cx+rx, cy+float64(k*ry)), pt(cx+float64(k*rx), cy+ry), pt(cx, cy+ry)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(cx-float64(k*rx), cy+ry), pt(cx-rx, cy+float64(k*ry)), pt(cx-rx, cy)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(cx-rx, cy-float64(k*ry)), pt(cx-float64(k*rx), cy-ry), pt(cx, cy-ry)}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(cx+float64(k*rx), cy-ry), pt(cx+rx, cy-float64(k*ry)), pt(cx+rx, cy)}},
		{Kind: typeset.ClosePath},
	}
}

// buttonGrey is the face LibreOffice fills a push button with.
var buttonGrey = typeset.Color{R: 0xc0 / 255.0, G: 0xc0 / 255.0, B: 0xc0 / 255.0, A: 1}

// ODFFace returns what LibreOffice prints of the form control el in its
// frame box, as it prints a document without its form fields, f the
// field [ODFField] reads from el: a text, formatted, date, time or number
// field or a combo box its value, f's, on one line in [ODFControlFamily] at
// [ODFControlSize], [ODFControlPad] from the frame's left edge and
// centred on its height, a text area alike with its line breaks left
// out, a drop-down list box its value in [ODFDropFamily] at [ODFDropSize],
// a list box its items [ODFListPitch] apart, each selected one white on a
// black bar, each in a frame of [ODFFrameWidth]; a check box or a radio
// button its mark ([ODFMark]) in the state f holds; a push button a grey
// box with its label centred. A kind no field takes and that is no push
// button prints its empty frame. What lies outside box is cut. fonts
// lays the text out; with none, or a face that does not lay out, no text
// is drawn.
func ODFFace(ctx context.Context, fonts *text.Fonts, el *odf.Element, f *typeset.Field, box typeset.Rect) []typeset.Fragment {
	return faceContent(ctx, fonts, el, f, LayerStyle{}, box, true)
}

// faceContent returns [ODFFace]'s drawing of el, its frames left out
// unless framed, its values in the font and alignment st states.
func faceContent(ctx context.Context, fonts *text.Fonts, el *odf.Element, f *typeset.Field, st LayerStyle, box typeset.Rect, framed bool) []typeset.Fragment {
	var out []typeset.Fragment
	frame := func() {
		if framed {
			out = append(out, &typeset.Path{Ops: rectOps(box.X, box.Y, box.Width, box.Height), Stroke: &typeset.Stroke{Color: typeset.Black, Width: ODFFrameWidth}})
		}
	}
	line := func(s, family string, size float64, center bool) {
		l, ok := st.line(ctx, fonts, s, family, size, typeset.Black)
		if !ok {
			return
		}
		x := box.X + ODFControlPad
		switch {
		case center || st.Align == "center":
			x = box.X + float64((box.Width-l.Width)/2)
		case st.Align == "end" || st.Align == "right":
			x = box.X + box.Width - ODFControlPad - l.Width
		}
		out = append(out, place(l, x, box.Y+float64((box.Height-l.Ascent-l.Descent)/2)+l.Ascent)...)
	}
	switch el.Name.Local {
	case "text", "formatted-text", "date", "time", "number", "combobox":
		frame()
		line(f.Value, ODFControlFamily, ODFControlSize, false)
	case "textarea":
		frame()
		line(strings.ReplaceAll(f.Value, "\n", ""), ODFControlFamily, ODFControlSize, false)
	case "listbox":
		frame()
		if el.A(odf.NSForm, "dropdown") == "true" {
			line(f.Value, ODFDropFamily, ODFDropSize, false)
			break
		}
		for i, o := range el.All(odf.NSForm, "option") {
			top := box.Y + float64(float64(i)*ODFListPitch)
			if top >= box.Y+box.Height {
				break
			}
			color := typeset.Black
			if ODFSelected(o) {
				out = append(out, &typeset.Path{Ops: rectOps(box.X, top, box.Width, ODFListPitch), Fill: &typeset.Fill{Color: typeset.Black}})
				color = typeset.Color{R: 1, G: 1, B: 1, A: 1}
			}
			if l, ok := st.line(ctx, fonts, o.A(odf.NSForm, "label"), ODFControlFamily, ODFControlSize, color); ok {
				out = append(out, place(l, box.X+ODFControlPad, top+float64((ODFListPitch-l.Ascent-l.Descent)/2)+l.Ascent)...)
			}
		}
	case "checkbox", "radio":
		out = append(out, ODFMark(f.Kind)(f.Checked)(box)...)
	case "button":
		out = append(out, &typeset.Path{Ops: rectOps(box.X, box.Y, box.Width, box.Height), Fill: &typeset.Fill{Color: buttonGrey}})
		line(el.A(odf.NSForm, "label"), ODFControlFamily, ODFControlSize, true)
	default:
		frame()
	}
	if len(out) == 0 {
		return nil
	}
	return []typeset.Fragment{&typeset.Group{Opacity: 1, Clip: &typeset.Path{Ops: rectOps(box.X, box.Y, box.Width, box.Height)}, Content: out}}
}

// oneLine lays s out on one line in family at size and color; false
// when s is empty or does not lay out.
func oneLine(ctx context.Context, fonts *text.Fonts, s, family string, size float64, color typeset.Color) (text.Line, bool) {
	return styledLine(ctx, fonts, s, text.Style{Families: []string{family}, Size: size, Weight: 400, Color: color})
}

// styledLine lays s out on one line in style; false when s is empty or
// does not lay out.
func styledLine(ctx context.Context, fonts *text.Fonts, s string, style text.Style) (text.Line, bool) {
	if fonts == nil || s == "" {
		return text.Line{}, false
	}
	ls, _, err := fonts.Layout(ctx, []text.Run{{Text: s, Style: style}}, 1<<16, text.Options{Whitespace: text.Preserve})
	if err != nil || len(ls) == 0 {
		return text.Line{}, false
	}
	return ls[0], true
}

// place returns the glyph runs of l, its baseline starting at (x, y).
func place(l text.Line, x, y float64) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(l.Runs))
	for _, run := range l.Runs {
		t := *run
		t.Origin = typeset.Point{X: x + run.Origin.X, Y: y}
		out = append(out, &t)
	}
	return out
}

// What LibreOffice prints of a form control of a sheet's or a slide's
// drawing layer when it writes form fields, in points: the frame filled
// white (a push button grey) and, for a text, list or combo control,
// stroked LayerFrameWidth black; a check box's square or a radio button's
// circle LayerMarkSide wide, stroked LayerMarkLine, LayerMarkLine from the
// frame's left edge and centred on its height, and the control's label in
// LayerLabelFamily at LayerLabelSize, LayerLabelGap right of the mark (a
// push button's from the frame's left edge), aligned as the control's
// text style aligns it, its line centred on the frame's height and cut at
// the frame. The field's widget is the mark, whose checked state is
// OpenSymbol's ✘ at LayerCrossX and LayerCrossY from the square's
// bottom-left corner or a dot of LayerDotRadius in the circle, or, for a
// text, list or combo control, the frame less LayerWidgetInset on every
// side, whose value LibreOffice leaves to the reader to draw.
//
// # Corpus evidence
//
//   - probe, odp and ods: with exportFormFields (the route's default) a
//     page prints a text field's 113.4 by 17 point frame as a white box
//     stroked 0.1 black, its widget 1.985 inside it with an empty
//     appearance; a check box as a white box and an 8.022 point square
//     stroked 0.794 at 0.794 from its left edge, centred on its height, its
//     widget the square, drawing the ✘ of OpenSymbol at 8.022 points from
//     (0.85, 1.276) when on; a radio button as a circle of the same box
//     and its form:label "Red" in DejaVu Sans 8 points from 11.991 points,
//     baseline 11.25 below the frame's top, its widget the circle with a
//     dot of radius 1.63 when on; a push button as a #c0c0c0 box and its
//     label "Submit" from the frame's left edge.
//   - libreoffice/ods: sc/move-cell-anchored-shapes.ods centres its push
//     button's label: its draw:text-style-name aligns to the centre.
const (
	LayerFrameWidth  = 0.1
	LayerMarkSide    = 8.022
	LayerMarkLine    = 0.794
	LayerLabelGap    = 3.175
	LayerLabelFamily = "DejaVu Sans"
	LayerLabelSize   = 8.0
	LayerCrossX      = 0.85
	LayerCrossY      = 1.276
	LayerDotRadius   = 1.63
	LayerWidgetInset = 1.985
)

// LayerMarkBox returns the box of a check box's square or a radio
// button's circle in the frame box.
func LayerMarkBox(box typeset.Rect) typeset.Rect {
	return typeset.Rect{X: box.X + LayerMarkLine, Y: box.Y + float64((box.Height-LayerMarkSide)/2), Width: LayerMarkSide, Height: LayerMarkSide}
}

// LayerPage returns what LibreOffice prints on the page of the form
// control el of a drawing layer, in its frame box, when it writes form
// fields (see [LayerFrameWidth]), in the style st the control's styles
// state ([ODFLayerStyle]): the frame filled with its background colour,
// white by default (a push button grey), and stroked in its border's
// colour unless its border is none; the label in its font and aligned as
// its text style says. A push button, which becomes no field, prints
// alike.
//
// # Corpus evidence
//
//   - probe, ods and odp: gotenberg/gotenberg:9.10.3 with exportFormFields
//     prints a text field of fo:border none as a white box without a
//     stroke, of fo:border "0.06cm solid #ff0000" stroked red at the
//     width of every frame, of fo:background-color #ffff00 and border
//     none as a yellow box without a stroke, a push button of that
//     background yellow; draw:fill and draw:fill-color fill nothing.
//   - libreoffice/ods: sc/tdf121963.ods prints its nine text and
//     formatted fields of fo:border none as white boxes without a stroke,
//     and sc/shapes_foreground_background.fods its drop-down list box
//     alike.
func LayerPage(ctx context.Context, fonts *text.Fonts, el *odf.Element, st LayerStyle, box typeset.Rect) []typeset.Fragment {
	base, label := layerPage(ctx, fonts, el, st, box)
	return append(base, label...)
}

// LayerFlat returns what LibreOffice prints of the form control el of a
// drawing layer, in its frame box, when the conversion writes no form
// fields: [LayerPage] with what the widget of f draws ([LayerWidget]) in
// the state f holds, the mark of a check box or a radio button before its
// label, so the page reads in the order it shows; [LayerPage] alone for
// nil f, a control that becomes no field.
func LayerFlat(ctx context.Context, fonts *text.Fonts, el *odf.Element, f *typeset.Field, st LayerStyle, box typeset.Rect) []typeset.Fragment {
	base, label := layerPage(ctx, fonts, el, st, box)
	if f != nil {
		_, on, off := LayerWidget(ctx, fonts, el, f, st, box)
		if !f.Checked && (f.Kind == typeset.FieldCheckBox || f.Kind == typeset.FieldRadio) {
			on = off
		}
		base = append(base, on...)
	}
	return append(base, label...)
}

// layerPage returns [LayerPage]'s drawing of el: its frame and mark, then
// its label.
func layerPage(ctx context.Context, fonts *text.Fonts, el *odf.Element, st LayerStyle, box typeset.Rect) ([]typeset.Fragment, []typeset.Fragment) {
	white := typeset.Color{R: 1, G: 1, B: 1, A: 1}
	fill := white
	if st.Fill != nil {
		fill = *st.Fill
	}
	frame := rectOps(box.X, box.Y, box.Width, box.Height)
	textLeft := box.X
	var out []typeset.Fragment
	switch el.Name.Local {
	case "checkbox", "radio":
		out = append(out, &typeset.Path{Ops: frame, Fill: &typeset.Fill{Color: fill}})
		m := LayerMarkBox(box)
		ops := rectOps(m.X, m.Y, m.Width, m.Height)
		if el.Name.Local == "radio" {
			ops = ellipseOps(m.X, m.Y, m.X+m.Width, m.Y+m.Height)
		}
		out = append(out, &typeset.Path{Ops: ops, Stroke: &typeset.Stroke{Color: typeset.Black, Width: LayerMarkLine}})
		textLeft = m.X + m.Width + LayerLabelGap
	case "button":
		if st.Fill == nil {
			fill = buttonGrey
		}
		out = append(out, &typeset.Path{Ops: frame, Fill: &typeset.Fill{Color: fill}})
	default:
		p := &typeset.Path{Ops: frame, Fill: &typeset.Fill{Color: fill}}
		if !st.NoBorder {
			border := typeset.Black
			if st.Border != nil {
				border = *st.Border
			}
			p.Stroke = &typeset.Stroke{Color: border, Width: LayerFrameWidth}
		}
		return append(out, p), nil
	}
	l, ok := st.line(ctx, fonts, el.A(odf.NSForm, "label"), LayerLabelFamily, LayerLabelSize, typeset.Black)
	if !ok {
		return out, nil
	}
	x := textLeft
	switch st.Align {
	case "center":
		x += float64((box.X + box.Width - textLeft - l.Width) / 2)
	case "end", "right":
		x = box.X + box.Width - l.Width
	}
	base := box.Y + float64((box.Height-l.Ascent-l.Descent)/2) + l.Ascent
	clip := &typeset.Path{Ops: rectOps(textLeft, box.Y, box.X+box.Width-textLeft, box.Height)}
	return out, []typeset.Fragment{&typeset.Group{Opacity: 1, Clip: clip, Content: place(l, x, base)}}
}

// LayerStyle is what the styles of a form control of a drawing layer say
// of its face ([ODFLayerStyle]); the zero value states nothing.
type LayerStyle struct {
	// NoBorder reports a frame drawn without a stroke, fo:border none.
	NoBorder bool
	// Border is the colour of the frame's stroke, Fill the frame's
	// background colour; nil for the default.
	Border, Fill *typeset.Color
	// Family, Size, Bold, Italic and Color are the font of the control's
	// text, its label and its value; "", 0, false and nil for the default.
	Family       string
	Size         float64
	Bold, Italic bool
	Color        *typeset.Color
	// Align is the fo:text-align of the control's text, "" for start.
	Align string
}

// ODFLayerStyle returns the style of the draw:control el in the styles of
// scope: the fo:border and fo:background-color of its graphic style
// (draw:style-name, ODF 1.3, Part 3, 20.183 and 20.175), and the font and
// alignment of its text style (draw:text-style-name, 19.204). The font is
// the text style's own properties, style:font-name or fo:font-family,
// fo:font-size, fo:font-weight, fo:font-style and fo:color: neither the
// style it inherits from nor the default paragraph style gives one, as
// LibreOffice reads a control's font.
//
// # Corpus evidence
//
//   - probe, ods and odp: gotenberg/gotenberg:9.10.3 prints a text
//     field's value in DejaVu Sans Bold 12 blue, centred, under a text
//     style of fo:font-size 12pt, bold, fo:color #0000ff and fo:text-align
//     center, in Liberation Serif Italic 10 against the end of the frame
//     under one of style:font-name Liberation Serif, 10pt, italic and
//     end; and in DejaVu Sans 8, centred, under a text style stating only
//     center whose parent states 11pt, in a document whose default
//     paragraph style states 14pt Liberation Serif.
func ODFLayerStyle(styles *odf.Styles, scope odf.Scope, el *odf.Element) LayerStyle {
	var st LayerStyle
	if styles == nil {
		return st
	}
	if name := el.A(odf.NSDraw, "style-name"); name != "" {
		g := styles.Resolve(scope, odf.FamilyGraphic, name, odf.GraphicProps)
		if b, ok := g.Lookup("fo:border"); ok {
			st.NoBorder, st.Border = borderOf(b)
		}
		if c, ok := odf.ParseColor(g.Get("fo:background-color")); ok {
			st.Fill = colorOf(c)
		}
	}
	name := el.A(odf.NSDraw, "text-style-name")
	if name == "" {
		return st
	}
	st.Align = styles.Resolve(scope, odf.FamilyParagraph, name, odf.ParagraphProps).Get("fo:text-align")
	ps := styles.Style(scope, odf.FamilyParagraph, name)
	if ps == nil || ps.El == nil {
		return st
	}
	tp := ps.El.Child(odf.NSStyle, "text-properties")
	if tp == nil {
		return st
	}
	if fn := tp.A(odf.NSStyle, "font-name"); fn != "" {
		if ff, ok := styles.Fonts[fn]; ok {
			st.Family = ff.Family
		} else {
			st.Family = fn
		}
	} else if fam := tp.A(odf.NSFO, "font-family"); fam != "" {
		st.Family = odf.Unquote(fam)
	}
	if l, ok := odf.Length(tp.A(odf.NSFO, "font-size")); ok && l > 0 && l <= maxControlFontSize {
		st.Size = l
	}
	switch tp.A(odf.NSFO, "font-weight") {
	case "bold", "600", "700", "800", "900":
		st.Bold = true
	}
	st.Italic = tp.A(odf.NSFO, "font-style") == "italic" || tp.A(odf.NSFO, "font-style") == "oblique"
	if c, ok := odf.ParseColor(tp.A(odf.NSFO, "color")); ok {
		st.Color = colorOf(c)
	}
	return st
}

// maxControlFontSize caps a control's font size at 999 points.
// Anti-DoS guard, not spec-mandated: LibreOffice's font sizes stop at 999.9
// points, and a larger size lays a single line no frame shows.
const maxControlFontSize = 999

// borderOf reads a fo:border (XSL 1.0, 7.31.3): whether it is none, and
// its colour, nil when it names none.
func borderOf(v string) (bool, *typeset.Color) {
	var c *typeset.Color
	for _, tok := range strings.Fields(v) {
		switch tok {
		case "none", "hidden":
			return true, nil
		}
		if rgb, ok := odf.ParseColor(tok); ok {
			c = colorOf(rgb)
		}
	}
	return false, c
}

// colorOf returns the typeset colour of c.
func colorOf(c odf.Color) *typeset.Color {
	return &typeset.Color{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255, A: 1}
}

// line lays s out on one line in the font st states, else in family at
// size and color.
func (st LayerStyle) line(ctx context.Context, fonts *text.Fonts, s, family string, size float64, color typeset.Color) (text.Line, bool) {
	if st.Family != "" {
		family = st.Family
	}
	if st.Size > 0 {
		size = st.Size
	}
	if st.Color != nil && color == typeset.Black {
		color = *st.Color
	}
	weight := 400
	if st.Bold {
		weight = 700
	}
	return styledLine(ctx, fonts, s, text.Style{Families: []string{family}, Size: size, Weight: weight, Italic: st.Italic, Color: color})
}

// LayerWidget returns the widget of the field f of the form control el of
// a drawing layer, in its frame box, and what it draws on and off (see
// [LayerFrameWidth]): a text, list or combo control's value as LibreOffice
// prints it without fields ([ODFFace]), less its frame, in the font and
// alignment st states.
func LayerWidget(ctx context.Context, fonts *text.Fonts, el *odf.Element, f *typeset.Field, st LayerStyle, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment) {
	switch f.Kind {
	case typeset.FieldCheckBox:
		m := LayerMarkBox(box)
		l, ok := oneLine(ctx, fonts, "✘", "OpenSymbol", LayerMarkSide, typeset.Black)
		if !ok {
			return m, nil, nil
		}
		return m, place(l, m.X+LayerCrossX, m.Y+LayerMarkSide-LayerCrossY), nil
	case typeset.FieldRadio:
		m := LayerMarkBox(box)
		cx, cy := m.X+float64(m.Width/2), m.Y+float64(m.Height/2)
		return m, []typeset.Fragment{&typeset.Path{Ops: ellipseOps(cx-LayerDotRadius, cy-LayerDotRadius, cx+LayerDotRadius, cy+LayerDotRadius), Fill: &typeset.Fill{Color: typeset.Black}}}, nil
	case typeset.FieldText, typeset.FieldList, typeset.FieldCombo:
	}
	in := typeset.Rect{X: box.X + LayerWidgetInset, Y: box.Y + LayerWidgetInset, Width: max(box.Width-2*LayerWidgetInset, 1), Height: max(box.Height-2*LayerWidgetInset, 1)}
	return in, faceContent(ctx, fonts, el, f, st, box, false), nil
}
