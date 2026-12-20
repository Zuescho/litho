package odp

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestPageComments_AtTheirPoint reads a page's comments as their
// annotations write them: an officeooo:annotation at its svg:x and svg:y
// in the box of Impress's marker, an office:annotation at the box its
// svg:width and svg:height state, each with its author, date and
// paragraphs; one without text is left out, and without the option none
// is read.
func TestPageComments_AtTheirPoint(t *testing.T) {
	t.Parallel()
	ann := func(tag, x, y, txt string) string {
		return `<` + tag + ` svg:x="` + x + `" svg:y="` + y + `" svg:width="0.5cm" svg:height="0.5cm"><dc:creator>Ann</dc:creator><dc:date>2026-11-09T10:00:00</dc:date>` + txt + `</` + tag + `>`
	}
	f := flat{body: page(ann("officeooo:annotation", "1cm", "2cm", `<text:p>One</text:p><text:p>Two</text:p>`) +
		ann("office:annotation", "3cm", "4cm", `<text:p>Three</text:p>`) + ann("officeooo:annotation", "0cm", "0cm", `<text:p/>`))}
	data := []byte(strings.Replace(string(f.bytes()), `xmlns:loext=`, `xmlns:officeooo="http://openoffice.org/2009/office" xmlns:loext=`, 1))
	doc, _, err := readDocument(context.Background(), office.NewSource(data), nil, office.Options{Comments: models.CommentsAnnotations})
	if err != nil {
		t.Fatal(err)
	}
	cs := doc.Slides[0].Comments
	if len(cs) != 2 {
		t.Fatalf("%d comments, want two", len(cs))
	}
	if !nearRect(cs[0].At, typeset.Rect{X: cm(1), Y: cm(2), Width: markerWidth, Height: markerHeight}) || cs[0].Comment.Author != "Ann" || cs[0].Comment.Text != "One\nTwo" || cs[0].Comment.Date.IsZero() {
		t.Errorf("first comment at %+v: %+v", cs[0].At, cs[0].Comment)
	}
	if !nearRect(cs[1].At, rect(3, 4, 0.5, 0.5)) || cs[1].Comment.Text != "Three" {
		t.Errorf("second comment at %+v: %+v", cs[1].At, cs[1].Comment)
	}
	doc, _ = read(t, data)
	if len(doc.Slides[0].Comments) != 0 {
		t.Error("comments read without the option")
	}
}

// TestFormControls_FieldsOfTheirPage reads, when the conversion writes
// form fields, a page's draw:control as a field whose page part and face
// draw what LibreOffice prints of it; one that does not print is none.
// Without the option a control prints on the page and is no field.
func TestFormControls_FieldsOfTheirPage(t *testing.T) {
	t.Parallel()
	const formNS = `xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"`
	f := flat{body: page(`<office:forms ` + formNS + `><form:form><form:text form:name="T" form:id="c1" form:current-value="Ada"/>` +
		`<form:text form:name="N" form:id="c2" form:printable="false"/></form:form></office:forms>` +
		`<draw:control svg:x="1cm" svg:y="2cm" svg:width="4cm" svg:height="1cm" draw:control="c1"/>` +
		`<draw:control svg:x="1cm" svg:y="4cm" svg:width="4cm" svg:height="1cm" draw:control="c2"/>`)}
	doc, _, err := readDocument(context.Background(), office.NewSource(f.bytes()), nil, office.Options{FormFields: true})
	if err != nil {
		t.Fatal(err)
	}
	fs := doc.Slides[0].Fields
	if len(fs) != 1 || !nearRect(fs[0].Box, rect(1, 2, 4, 1)) || fs[0].Field.Kind != typeset.FieldText || fs[0].Field.Value != "Ada" {
		t.Fatalf("fields %+v", fs)
	}
	if wr, _, _ := fs[0].Face(context.Background(), fs[0].Box); wr.Width >= fs[0].Box.Width || len(fs[0].Page(context.Background(), fs[0].Box)) == 0 {
		t.Errorf("widget %+v, or no frame on the page", wr)
	}
	doc, _ = read(t, f.bytes())
	if fs := doc.Slides[0].Fields; len(fs) != 1 || fs[0].Face != nil || len(fs[0].Page(context.Background(), fs[0].Box)) == 0 {
		t.Errorf("without the option %+v, want the control printed on the page and no field", fs)
	}
}
