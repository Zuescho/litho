package odt

import (
	"context"
	"encoding/xml"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// controlsDoc holds a control of every kind the converter writes as a
// field, a button and a control that does not print.
func controlsDoc(t *testing.T) []byte {
	t.Helper()
	ctl := func(id, w, h string) string {
		return `<draw:control text:anchor-type="as-char" svg:width="` + w + `" svg:height="` + h + `" draw:control="` + id + `"/>`
	}
	forms := `<office:forms xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"><form:form form:name="F">` +
		`<form:text form:name="name" form:id="c1" form:current-value="Ada" form:title="Your name" form:max-length="20"/>` +
		`<form:textarea form:name="notes" form:id="c2" form:current-value="One&#10;Two"/>` +
		`<form:checkbox form:name="agree" form:id="c3" form:current-state="checked"/>` +
		`<form:radio form:name="color" form:id="c4" form:value="red"/>` +
		`<form:radio form:name="color" form:id="c5" form:value="blue" form:current-selected="true"/>` +
		`<form:listbox form:name="fruit" form:id="c6" form:size="3"><form:option form:label="Apple"/><form:option form:label="Banana" form:current-selected="true"/></form:listbox>` +
		`<form:listbox form:name="country" form:id="c7" form:dropdown="true"><form:option form:label="France" form:selected="true"/></form:listbox>` +
		`<form:combobox form:name="city" form:id="c8" form:current-value="Rome"><form:item form:label="Paris"/></form:combobox>` +
		`<form:date form:name="day" form:id="c9" form:current-value="2024-03-15" form:readonly="true"/>` +
		`<form:button form:name="go" form:id="c10" form:label="Go"/>` +
		`<form:text form:name="hidden" form:id="c11" form:printable="false"/>` +
		`<form:text form:name="empty" form:id="c12"/>` +
		`</form:form></office:forms>`
	body := forms + `<text:p>` + ctl("c1", "4cm", "0.6cm") + ctl("c2", "4cm", "1.5cm") + `</text:p>` +
		`<text:p>` + ctl("c3", "0.4cm", "0.4cm") + ctl("c4", "0.4cm", "0.4cm") + ctl("c5", "0.4cm", "0.4cm") + `</text:p>` +
		`<text:p>` + ctl("c6", "4cm", "1.6cm") + ctl("c7", "4cm", "0.6cm") + ctl("c8", "4cm", "0.6cm") + `</text:p>` +
		`<text:p>` + ctl("c9", "4cm", "0.6cm") + ctl("c10", "3cm", "0.8cm") + ctl("c11", "3cm", "0.6cm") + ctl("c12", "3cm", "0.6cm") + `</text:p>`
	return doc{body: body}.pack(t)
}

func TestConvertFormControlsAsFields(t *testing.T) {
	t.Parallel()
	d := convertDoc(t, controlsDoc(t), office.Options{FormFields: true})
	fields := d.Pages[0].Fields
	type got struct {
		kind    typeset.FieldKind
		name    string
		value   string
		checked bool
	}
	var have []got
	for _, f := range fields {
		have = append(have, got{f.Kind, f.Name, f.Value, f.Checked})
		if f.Parent == nil || f.Parent.Role != "Form" {
			t.Errorf("field %q hangs from %v, want a Form element", f.Name, f.Parent)
		}
		if !numeric.Positive(f.Rect.Width) || !numeric.Positive(f.Rect.Height) {
			t.Errorf("field %q has rectangle %v", f.Name, f.Rect)
		}
	}
	want := []got{
		{typeset.FieldText, "name", "Ada", false},
		{typeset.FieldText, "notes", "One\nTwo", false},
		{typeset.FieldCheckBox, "agree", "", true},
		{typeset.FieldRadio, "color", "", false},
		{typeset.FieldRadio, "color", "", true},
		{typeset.FieldList, "fruit", "Banana", false},
		{typeset.FieldCombo, "country", "France", false},
		{typeset.FieldCombo, "city", "Rome", false},
		{typeset.FieldText, "day", "03/15/24", false},
		{typeset.FieldText, "empty", "", false},
	}
	if !slices.Equal(have, want) {
		t.Fatalf("fields = %+v\nwant %+v", have, want)
	}
	if f := fields[0]; f.Description != "Your name" || f.MaxLen != 20 || len(f.Appearance) == 0 {
		t.Errorf("name field = %+v", f)
	}
	if !fields[1].Multiline || !fields[8].ReadOnly || !fields[7].Editable {
		t.Error("the text area, the read-only date or the combo box lost a flag")
	}
	if fields[4].OnState != "blue" || len(fields[3].Appearance) == 0 || len(fields[3].OffAppearance) == 0 {
		t.Errorf("radio buttons = %+v, %+v", fields[3], fields[4])
	}
	// The values moved into the fields: the page no longer draws them.
	for _, r := range runs(d.Pages[0]) {
		if r.text == "Ada" || r.text == "Rome" {
			t.Errorf("the page still draws %q", r.text)
		}
	}
}

// TestConvertFormControlsOff prints what each control shows without the
// option, as LibreOffice prints it without its form fields, and writes no
// field; with the option, the page and its fields draw the same runs in
// the same places.
func TestConvertFormControlsOff(t *testing.T) {
	t.Parallel()
	off := convertDoc(t, controlsDoc(t), office.Options{})
	if n := len(off.Pages[0].Fields); n != 0 {
		t.Errorf("%d fields without the option", n)
	}
	printed := map[string]run{}
	for _, r := range runs(off.Pages[0]) {
		printed[r.text] = r
	}
	for _, s := range []string{"Ada", "OneTwo", "Banana", "France", "Rome", "03/15/24", "Go"} {
		if _, ok := printed[s]; !ok {
			t.Errorf("%q is not printed: %v", s, printed)
		}
	}
	if r := printed["France"]; r.size != formfield.ODFDropSize {
		t.Errorf("the drop-down list box prints at %v points", r.size)
	}
	on := convertDoc(t, controlsDoc(t), office.Options{FormFields: true})
	pg := &typeset.Page{Content: on.Pages[0].Content}
	for _, f := range on.Pages[0].Fields {
		pg.Content = append(pg.Content, f.Appearance...)
	}
	for _, r := range runs(pg) {
		if p, ok := printed[r.text]; !ok || !near(p.x, r.x, 0.01) || !near(p.y, r.y, 0.01) || p.size != r.size {
			t.Errorf("with the option, %q at %+v, without it at %+v", r.text, r, p)
		}
	}
}

// TestControlElem_ManyControlsLinear finds the form element of each of
// many controls in time linear in the forms: one walk of the forms per
// control spends the controls times the forms, minutes for these.
func TestControlElem_ManyControlsLinear(t *testing.T) {
	t.Parallel()
	const n = 40_000
	form := &odf.Element{Name: xmlName(odf.NSForm, "form")}
	for i := range n {
		form.Children = append(form.Children, &odf.Element{
			Name: xmlName(odf.NSForm, "text"),
			Attr: []xml.Attr{xmlAttr(odf.NSForm, "id", "c"+strconv.Itoa(i))},
		})
	}
	forms := &odf.Element{Name: xmlName(odf.NSOffice, "forms"), Children: []*odf.Element{form}}
	textEl := &odf.Element{Name: xmlName(odf.NSOffice, "text"), Children: []*odf.Element{forms}}
	body := &odf.Element{Name: xmlName(odf.NSOffice, "body"), Children: []*odf.Element{textEl}}
	root := &odf.Element{Name: xmlName(odf.NSOffice, "document-content"), Children: []*odf.Element{body}}
	b := &builder{pkg: &odf.Package{Content: root}}
	start := time.Now()
	for i := range n {
		id := "c" + strconv.Itoa(i)
		ctl := &odf.Element{Name: xmlName(odf.NSDraw, "control"), Attr: []xml.Attr{xmlAttr(odf.NSDraw, "control", id)}}
		if el := b.controlElem(ctl); el != form.Children[i] {
			t.Fatalf("control %s found %v", id, el)
		}
	}
	if d := time.Since(start); d > testlimit.Duration(5*time.Second) {
		t.Errorf("finding %d controls took %v", n, d)
	}
}

// FuzzControls builds the layout tree of a flat document whose form
// controls become fields: every control the builder makes a field of has
// a node that holds content and an ID.
func FuzzControls(f *testing.F) {
	flat := []byte(`<office:document ` + nsDecl + ` xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"><office:body><office:text>` +
		`<office:forms><form:form><form:text form:name="a" form:id="c1" form:current-value="v" form:max-length="3"/>` +
		`<form:radio form:name="r" form:id="c2" form:current-selected="true"/>` +
		`<form:listbox form:name="l" form:id="c3" form:multiple="true"><form:option form:label="x" form:selected="true"/></form:listbox>` +
		`<form:date form:name="d" form:id="c4" form:current-value="20240315"/></form:form></office:forms>` +
		`<text:p><draw:control svg:width="2cm" svg:height="0.5cm" draw:control="c1"/><draw:control draw:control="c2"/>` +
		`<draw:control svg:width="2cm" svg:height="1cm" draw:control="c3"/><draw:control draw:control="c4"/></text:p>` +
		`</office:text></office:body></office:document>`)
	f.Add(flat)
	f.Add(flat[:len(flat)/2])
	f.Fuzz(func(t *testing.T, data []byte) {
		pkg, err := odf.Open(context.Background(), data, odf.Options{})
		if err != nil {
			return
		}
		body := odf.Section(pkg.Content, "body").Child(odf.NSOffice, "text")
		if body == nil {
			return
		}
		b := newFuzzBuilder(pkg)
		b.formFields = true
		b.document(body)
		for _, c := range b.controls {
			if c.ID == "" || c.Field.MaxLen < 0 || c.Field.MaxLen > typeset.MaxFieldText {
				t.Fatalf("control %+v", c)
			}
		}
	})
}

// formElems returns the Form elements of the tree under root, in
// preorder.
func formElems(root *typeset.StructElem) []*typeset.StructElem {
	var out []*typeset.StructElem
	stack := []*typeset.StructElem{root}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e == nil {
			continue
		}
		if e.Role == "Form" {
			out = append(out, e)
		}
		for _, k := range slices.Backward(e.Kids) {
			stack = append(stack, k)
		}
	}
	return out
}

// TestConvertFormControlsPrintField gives the Form element of each control
// printed without its field the PrintField attributes of that field, so
// that a Form element holding content says what it shows (ISO 14289-1,
// 7.18.4).
func TestConvertFormControlsPrintField(t *testing.T) {
	t.Parallel()
	d := convertDoc(t, controlsDoc(t), office.Options{})
	var have []typeset.PrintField
	for _, e := range formElems(d.Structure) {
		have = append(have, e.PrintField)
	}
	text := typeset.PrintText
	want := []typeset.PrintField{
		{Role: text, Desc: "Your name"},
		{Role: text, Desc: "notes"},
		{Role: typeset.PrintCheckBox, Checked: typeset.CheckOn, Desc: "agree"},
		{Role: typeset.PrintRadio, Checked: typeset.CheckOff, Desc: "color"},
		{Role: typeset.PrintRadio, Checked: typeset.CheckOn, Desc: "color"},
		{Role: typeset.PrintList, Desc: "fruit"},
		{Role: text, Desc: "country"},
		{Role: text, Desc: "city"},
		{Role: text, Desc: "day"},
		{Role: typeset.PrintPushButton, Desc: "go"},
		{Role: text, Desc: "empty"},
	}
	if !slices.Equal(have, want) {
		t.Errorf("print fields = %+v\nwant %+v", have, want)
	}
}

// TestConvertFormControlsCutToWhatAFieldHolds converts a list of more
// options than a PDF field holds, and a control named by a page of text,
// into fields cut to the caps, with a warning, rather than failing.
func TestConvertFormControlsCutToWhatAFieldHolds(t *testing.T) {
	t.Parallel()
	var options strings.Builder
	for i := range typeset.MaxFieldOptions + 100 {
		fmt.Fprintf(&options, `<form:option form:label="o%d"/>`, i)
	}
	name := strings.Repeat("n", 3*typeset.MaxFieldText)
	forms := `<office:forms xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"><form:form form:name="F">` +
		`<form:listbox form:name="` + name + `" form:id="c1" form:size="3">` + options.String() + `</form:listbox>` +
		`</form:form></office:forms>`
	body := forms + `<text:p><draw:control text:anchor-type="as-char" svg:width="4cm" svg:height="1.6cm" draw:control="c1"/></text:p>`
	d := convertDoc(t, doc{body: body}.pack(t), office.Options{FormFields: true})
	if len(d.Pages[0].Fields) != 1 {
		t.Fatalf("%d fields", len(d.Pages[0].Fields))
	}
	f := d.Pages[0].Fields[0]
	if len(f.Options) != typeset.MaxFieldOptions || len(f.Name) != typeset.MaxFieldText {
		t.Errorf("%d options, a name of %d bytes", len(f.Options), len(f.Name))
	}
	if !slices.ContainsFunc(d.Warnings, func(w typeset.Warning) bool { return w.Code == warn.LimitReached }) {
		t.Errorf("warnings %+v", d.Warnings)
	}
}
