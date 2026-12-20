package docx

import (
	"context"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// formState is what the document knows of the form controls it makes
// fields (office.Options FormFields).
type formState struct {
	controls []*formfield.Control
	// open counts the controls being read: what a control holds is its
	// content, not a control of its own.
	open int
}

// fieldsOn reports whether the control being read becomes a field: the
// conversion writes fields, the story is not a header or a footer, whose
// content repeats on every page, and no control holds it.
func (d *document) fieldsOn() bool {
	return d.opts.FormFields && !d.inMargin && d.form.open == 0
}

// sdtField returns the field an inline content control (ECMA-376 Part 1,
// 17.5.2) becomes, from its properties pr and its content, false for a
// kind that holds no value a reader types or picks: a picture, a
// building block gallery, a group, a citation, a bibliography, an
// equation or a repeating section.
//
// A plain text control (17.5.2.44 text) and a rich text control, one that
// names no kind, are text fields, multiline when the text control says so
// (multiLine) or for rich text; a date picker (17.5.2.7 date) is a text
// field; a drop-down list (17.5.2.15 dropDownList) is a combo box, and a
// combo box (17.5.2.5 comboBox) an editable one, each with its items'
// display texts; the Office 2010 check box (w14:checkbox, MS-DOCX 2.6.1)
// is a check box. Its name is the control's tag (17.5.2.42), else its
// alias (17.5.2.1), which is also its description; a control whose
// content is locked (17.5.2.23 lock) is read-only. A control that shows
// its placeholder text (17.5.2.39 showingPlcHdr) holds no value.
//
// # Corpus evidence
//
//   - litho/docx content-controls-choice and content-controls-text,
//     converted by LibreOffice on gotenberg/gotenberg:9.4.1: every inline text, rich text and date
//     control becomes a text field, a drop-down list a combo box, a combo
//     box an editable one with its display texts as options, a check box
//     a check box; the alias is the field's /TU. LibreOffice names its
//     fields "Widget", "_2", "_3" and so on, from no source attribute.
//   - litho/docx form-fields-legacy, converted by LibreOffice on
//     gotenberg/gotenberg:9.4.1: no field.
func sdtField(pr *ooxml.Element, content *ooxml.Element) (typeset.Field, bool) {
	f := typeset.Field{Kind: typeset.FieldText}
	tag, alias := attrOr(pr.Child(w, "tag"), "val"), attrOr(pr.Child(w, "alias"), "val")
	f.Name, f.Description = tag, alias
	if f.Name == "" {
		f.Name = alias
	}
	switch attrOr(pr.Child(w, "lock"), "val") {
	case "sdtContentLocked", "contentLocked":
		f.ReadOnly = true
	}
	known := false
	for _, k := range pr.Kids() {
		switch {
		case k.Is(w, "text"):
			known = true
			v := attrOr(k, "multiLine")
			f.Multiline = v == "1" || v == "true" || v == "on"
		case k.Is(w, "date"):
			known = true
		case k.Is(w, "dropDownList"), k.Is(w, "comboBox"):
			known = true
			f.Kind = typeset.FieldCombo
			f.Editable = k.Is(w, "comboBox")
			for _, it := range k.Kids() {
				if it.Is(w, "listItem") {
					label := attrOr(it, "displayText")
					if label == "" {
						label = attrOr(it, "value")
					}
					f.Options = append(f.Options, label)
				}
			}
		case k.Is(ooxml.NSW14, "checkbox"):
			known = true
			f.Kind = typeset.FieldCheckBox
			v, _ := k.Child(ooxml.NSW14, "checked").AttrNS(ooxml.NSW14, "val")
			f.Checked = v == "1" || v == "true"
		case k.Is(w, "picture"), k.Is(w, "docPartObj"), k.Is(w, "docPartList"), k.Is(w, "group"),
			k.Is(w, "citation"), k.Is(w, "bibliography"), k.Is(w, "equation"),
			k.Local == "repeatingSection" || k.Local == "repeatingSectionItem":
			return f, false
		}
	}
	if !known {
		// A rich text control (17.5.2.31 richText, or no kind at all).
		f.Multiline = true
	}
	if f.Kind != typeset.FieldCheckBox && pr.Child(w, "showingPlcHdr") == nil {
		f.Value = runText(content)
	}
	return f, true
}

// maxControlText bounds the characters [runText] gathers from a control.
// Anti-DoS guard, not spec-mandated: a field holds at most
// typeset.MaxFieldText bytes.
const maxControlText = typeset.MaxFieldText / 4

// runText returns the text the runs under e show: their w:t, a tab for a
// w:tab and a line break for a w:br or w:cr, a paragraph's end a line
// break too; deleted text left out.
func runText(e *ooxml.Element) string {
	var b strings.Builder
	n := 0
	stack := []*ooxml.Element{e}
	for len(stack) > 0 && n < maxControlText {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		switch {
		case cur.Is(w, "t"):
			b.WriteString(cur.Text)
			n += len(cur.Text)
			continue
		case cur.Is(w, "tab"):
			b.WriteByte('\t')
		case cur.Is(w, "br"), cur.Is(w, "cr"):
			b.WriteByte('\n')
		case cur.Is(w, "del"), cur.Is(w, "rPr"), cur.Is(w, "pPr"), cur.Is(w, "instrText"):
			continue
		case cur.Is(w, "p") && cur != e && b.Len() > 0:
			b.WriteByte('\n')
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			stack = append(stack, cur.Children[i])
		}
		n++
	}
	return strings.ToValidUTF8(strings.TrimRight(b.String(), "\n"), "�")
}

// inlineControl builds an inline content control (17.5.2.30 sdt in a
// paragraph): its content, and, when the control becomes a field
// ([sdtField]), the node of the Role Form that holds it, which
// [formfield.Attach] turns into the field once laid out.
func (d *document) inlineControl(s *story, rp resolvedPara, ps *css.Style, lineMult float64, e *ooxml.Element, sink *inlineSink, depth int) {
	content := e.Child(w, "sdtContent")
	if bound := d.boundContent(e.Child(w, "sdtPr"), content); bound != nil {
		content = bound
	}
	var f typeset.Field
	ok := d.fieldsOn()
	if ok {
		f, ok = sdtField(e.Child(w, "sdtPr"), content)
		if ok && formfield.Bound(&f) {
			d.warn(warn.LimitReached, warn.Omitted, formfield.CutMessage)
		}
	}
	if !ok {
		d.inlines(s, rp, ps, lineMult, content, sink, depth+1)
		return
	}
	ctl := &formfield.Control{ID: formfield.NodeID(len(d.form.controls)), Field: f}
	if f.Kind == typeset.FieldCheckBox {
		ctl.Other = otherSymbol(e.Child(w, "sdtPr").Child(ooxml.NSW14, "checkbox"), f.Checked)
	}
	d.form.open++
	sink.openLink("")
	d.inlines(s, rp, ps, lineMult, content, sink, depth+1)
	d.form.open--
	d.closeControl(sink, ctl)
}

// closeControl ends the frame the control ctl's content was collected in
// and adds it as one inline element of the Role Form, the control a field
// when it holds content. The element carries the PrintField attributes of
// its field (formfield.Printed), which the backend writes when the field
// does not land and the element prints its content alone.
func (d *document) closeControl(sink *inlineSink, ctl *formfield.Control) {
	fr, reopen := sink.takeFrame()
	if fr == nil {
		return
	}
	defer sink.reopen(reopen)
	if len(fr.nodes) == 0 {
		return
	}
	st := *fr.nodes[0].Style
	st.Display = css.Inline
	if ctl.Field.FontSize == 0 {
		ctl.Field.FontSize = st.FontSize
	}
	if c := st.Color; c.A > 0 {
		ctl.Field.Color = typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A}
	}
	is := inlineOf(&st)
	sink.add(&layout.Node{Kind: layout.Element, Style: d.share(&is), Role: "Form", ID: ctl.ID, PrintField: formfield.Printed(&ctl.Field), Children: fr.nodes})
	d.form.controls = append(d.form.controls, ctl)
}

// otherSymbol returns how a check box content control (MS-DOCX 2.6.1)
// draws the state it does not show: the symbol of w14:checkedState or
// w14:uncheckedState, a hexadecimal character code (MS-DOCX 2.6.3,
// ST_ShortHexNumber), in place of the shown symbol, in its face, when the
// face holds it; nothing when it does not. Word's defaults are U+2612 and
// U+2610.
func otherSymbol(cb *ooxml.Element, checked bool) func([]typeset.Fragment, typeset.Rect, *typeset.Measurer) []typeset.Fragment {
	state, def := "checkedState", rune(0x2612)
	if checked {
		state, def = "uncheckedState", 0x2610
	}
	r := def
	if v, ok := cb.Child(ooxml.NSW14, state).AttrNS(ooxml.NSW14, "val"); ok {
		if n, err := strconv.ParseUint(v, 16, 16); err == nil && n > 0 {
			r = rune(n) // fits rune: at most 16 bits, parsed above
		}
	}
	return func(shown []typeset.Fragment, _ typeset.Rect, m *typeset.Measurer) []typeset.Fragment {
		return swapGlyph(shown, r, m)
	}
}

// swapGlyph returns a copy of frags, the runs a symbol draws, whose first
// glyph draws r instead, in its run's face; nil when no run holds a glyph
// or the face lacks r.
func swapGlyph(frags []typeset.Fragment, r rune, m *typeset.Measurer) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(frags))
	done := false
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if !done && v != nil && len(v.Glyphs) > 0 {
				gid, ok := m.Glyph(v.Face, r)
				if !ok {
					return nil
				}
				t := *v
				t.DropGlyphs()
				t.Glyphs = make([]typeset.Glyph, 0, len(v.Glyphs))
				t.AddGlyph(gid, v.Glyphs[0].X, v.GlyphY(0), string(r))
				t.AppendGlyphs(v, 1, len(v.Glyphs))
				out = append(out, &t)
				done = true
				continue
			}
		case *typeset.Group:
			if !done && v != nil {
				if k := swapGlyph(v.Content, r, m); k != nil {
					g := *v
					g.Content = k
					out = append(out, &g)
					done = true
					continue
				}
			}
		}
		out = append(out, f)
	}
	if !done {
		return nil
	}
	return out
}

// legacyField returns the field a legacy form field (17.16.5.20
// FORMTEXT, 17.16.5.19 FORMDROPDOWN, 17.16.5.18 FORMCHECKBOX) becomes,
// from its instruction and the w:ffData of its begin character (17.16.17),
// false for another field. Its name is ffData's w:name (17.16.27), its
// description the help text (17.16.21 helpText), a field that is not
// enabled (17.16.13 enabled) read-only. A text input's maximum length is
// w:maxLength (17.16.26); a drop-down's items are its w:listEntry
// (17.16.23) and its value the w:result-th item (17.16.30); a check box
// is checked by w:checked, else w:default (17.16.7, 17.16.10).
func legacyField(instr string, ff *ooxml.Element) (typeset.Field, bool) {
	var f typeset.Field
	switch strings.ToUpper(firstWord(instr)) {
	case "FORMTEXT":
		f.Kind = typeset.FieldText
		if v, err := intconv.Atoi(attrOr(ff.Child(w, "textInput").Child(w, "maxLength"), "val")); err == nil && v > 0 && v <= typeset.MaxFieldText {
			f.MaxLen = v
		}
	case "FORMDROPDOWN":
		f.Kind = typeset.FieldCombo
		dd := ff.Child(w, "ddList")
		for _, e := range dd.Kids() {
			if e.Is(w, "listEntry") {
				f.Options = append(f.Options, attrOr(e, "val"))
			}
		}
		if i, err := intconv.Atoi(attrOr(dd.Child(w, "result"), "val")); err == nil && i >= 0 && i < len(f.Options) {
			f.Value = f.Options[i]
		} else if len(f.Options) > 0 {
			f.Value = f.Options[0]
		}
	case "FORMCHECKBOX":
		f.Kind = typeset.FieldCheckBox
		cb := ff.Child(w, "checkBox")
		on := cb.Child(w, "checked")
		if on == nil {
			on = cb.Child(w, "default")
		}
		if on != nil {
			v, ok := on.Attr("val")
			f.Checked = !ok || v == "1" || v == "true" || v == "on"
		}
	default:
		return f, false
	}
	f.Name = attrOr(ff.Child(w, "name"), "val")
	f.Description = attrOr(ff.Child(w, "helpText"), "val")
	if ff != nil && ff.Child(w, "enabled") == nil {
		f.ReadOnly = true
	}
	return f, true
}

// legacyResult starts the result of the legacy form field fl. A check
// box, which has no result, prints as a box whatever the options say, as
// Word prints one (see [legacyBox]), and becomes a field when the
// conversion writes them; a text input or a drop-down that becomes a field
// collects its result as the content of a control, which
// [document.endLegacy] closes. It reports whether it handled the result.
func (d *document) legacyResult(fl *field, st *css.Style, sink *inlineSink) bool {
	if fl.ff == nil {
		return false
	}
	f, ok := legacyField(fl.instr.String(), fl.ff)
	if !ok {
		return false
	}
	if formfield.Bound(&f) {
		d.warn(warn.LimitReached, warn.Omitted, formfield.CutMessage)
	}
	on := d.fieldsOn()
	ctl := &formfield.Control{ID: formfield.NodeID(len(d.form.controls)), Field: f}
	if f.Kind != typeset.FieldCheckBox {
		if !on {
			return false
		}
		fl.control = ctl
		d.form.open++
		sink.openLink("")
		return true
	}
	n := d.legacyBox(st, f.Checked)
	n.PrintField = formfield.Printed(&f)
	if on {
		ctl.Box = true
		ctl.Other = func(_ []typeset.Fragment, r typeset.Rect, _ *typeset.Measurer) []typeset.Fragment {
			return boxMark(r, !f.Checked)
		}
		n.ID = ctl.ID
		d.form.controls = append(d.form.controls, ctl)
	}
	sink.add(n)
	return true
}

// legacyBox returns the box a legacy check box (17.16.5.18 FORMCHECKBOX)
// prints in the run style st, as Word prints it: a square as wide as the
// text's size, its bottom 0.155 of the size below the baseline, set
// [checkBoxBefore] after the text before it and [checkBoxAfter] before
// the text after it, drawn as [boxMark] draws it. Its size (17.16.7) is
// ignored. The box is a Form element, whose PrintField attributes, a cb
// role and its state, the caller sets: the strokes carry no character,
// and the attributes are what tells a reader of the structure tree the
// box is checked (ISO 32000-1, 14.8.5.6, Table 348). Word measures the
// box as a character of its run: a line holding it alone is as tall as a
// line of its font, in every compatibility mode. The box and its square
// take the document's shared styles, so boxes of one run style hold two
// styles between them, not two each.
//
// # Corpus evidence
//
//   - poi/docx document/form_footnotes.docx: Word prints the paragraphs
//     of a cell holding one 10 point Times New Roman check box each 11.5
//     points apart, the pitch of the empty paragraphs between them, in a
//     document of no compatibility mode, where a line of pictures alone is
//     as tall as its pictures.
//   - libreoffice/docx ooxmlimport/n766477.docx: Word prints the checked
//     box of an 11 point Calibri paragraph as an 11 point square from
//     73.03, the paragraph starting at 72, its bottom 1.5 below the
//     baseline, and the text after it at 85.53.
//   - poi/docx document/checkboxes.docx: Word prints the boxes of 10
//     point Arial text as 9 point squares, the text after them 1.5
//     points past their right edge.
//   - litho/docx form-fields-legacy, poi/docx document/checkboxes.docx
//     and libreoffice/docx ooxmlexport/fdo53985.docx, converted by
//     LibreOffice on gotenberg/gotenberg:9.4.1 with exportFormFields
//     false and nativePdfua PDF/UA-1: no Form or Figure element, no
//     PrintField attribute and no text for a box or its state.
func (d *document) legacyBox(st *css.Style, checked bool) *layout.Node {
	size := st.FontSize
	box := *st
	box.Display = css.InlineBlock
	box.BoxSizing = css.BorderBox
	box.Width, box.Height = css.Pts(size), css.Pts(size)
	box.Border = [4]css.Border{}
	box.Margin[css.Bottom] = css.Pts(-0.155 * size)
	box.Margin[css.Left], box.Margin[css.Right] = css.Pts(checkBoxBefore), css.Pts(checkBoxAfter)
	box.CharacterBox = true
	ks := *st
	ks.Display = css.Block
	ks.Width, ks.Height = css.Pts(size), css.Pts(size)
	kid := &layout.Node{Kind: layout.Replaced, Style: d.share(&ks), Picture: &layout.Picture{
		Width: size, Height: size,
		Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment { return boxMark(r, checked) },
	}}
	return &layout.Node{Kind: layout.Element, Style: d.share(&box), Role: "Form", Children: []*layout.Node{kid}}
}

// The room Word leaves before and after a legacy check box, in points
// ([legacyBox]).
const (
	checkBoxBefore = 1.025
	checkBoxAfter  = 1.5
)

// boxMark draws a legacy check box in r as Word prints one: its square
// stroked 0.75 point wide along r's edges, and when checked both its
// diagonals, 0.5 point wide, from the square's top corners to 0.25 point
// past the opposite bottom ones.
//
// # Corpus evidence
//
//   - poi/docx document/checkboxes.docx, libreoffice/docx
//     ooxmlimport/n766477.docx: Word strokes a 9 point box as "x y 9 9
//     re" at 0.75 point and its diagonals at 0.5 from (x, y+9) to
//     (x+9.25, y-0.25) and from (x+9.25, y+9) to (x, y-0.25), in PDF
//     space.
func boxMark(r typeset.Rect, checked bool) []typeset.Fragment {
	square := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: r.X, Y: r.Y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X + r.Width, Y: r.Y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X + r.Width, Y: r.Y + r.Height}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X, Y: r.Y + r.Height}}},
		{Kind: typeset.ClosePath},
	}
	out := []typeset.Fragment{&typeset.Path{Ops: square, Stroke: &typeset.Stroke{Color: typeset.Black, Width: 0.75}}}
	if checked {
		const past = 0.25
		cross := []typeset.PathOp{
			{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: r.X, Y: r.Y}}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X + r.Width + past, Y: r.Y + r.Height + past}}},
			{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: r.X + r.Width + past, Y: r.Y}}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{{X: r.X, Y: r.Y + r.Height + past}}},
		}
		out = append(out, &typeset.Path{Ops: cross, Stroke: &typeset.Stroke{Color: typeset.Black, Width: 0.5}})
	}
	return out
}

// endLegacy closes the control the result of the legacy form field fl
// was collected in, its value the text the result shows.
func (d *document) endLegacy(fl *field, sink *inlineSink) {
	ctl := fl.control
	fl.control = nil
	d.form.open--
	// The comment ranges open in the result close into it first, so that
	// its text is read whole, and open again after the control.
	defer sink.reopen(sink.closeAbove())
	if fr := sink.innermost(); fr != nil && ctl.Field.Kind == typeset.FieldText {
		var b strings.Builder
		for _, n := range fr.nodes {
			b.WriteString(office.ShownText([]*layout.Node{n}))
		}
		ctl.Field.Value = strings.TrimRight(b.String(), " ")
	}
	d.closeControl(sink, ctl)
}

// attachControls makes the controls of d into the form fields of the
// pages of res, warning of those that stay printed without a field, past
// the caps included. It fails as formfield.Attach does.
func (d *document) attachControls(res *layout.Result) error {
	missed, capped, err := formfield.Attach(d.ctx, res, d.form.controls)
	if err != nil {
		return err
	}
	if missed > 0 {
		d.warn(warn.FormFieldOmitted, warn.Approximated, "a form control that spans pages or shows nothing is printed without its field")
	}
	if capped > 0 {
		d.warn(warn.LimitReached, warn.Omitted, formfield.CapMessage)
	}
	return nil
}
