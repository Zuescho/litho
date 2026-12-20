package odt

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

func TestConvert_TextAndStyles(t *testing.T) {
	cases := []struct {
		name string
		d    doc
		want string
	}{
		{"paragraphs", doc{body: `<text:p>One</text:p><text:p>Two</text:p>`}, "One\nTwo"},
		{"white space collapses", doc{body: `<text:p>  a   b
	c </text:p>`}, "a b c"},
		{"text:s keeps spaces", doc{body: `<text:p>a<text:s text:c="3"/>b</text:p>`}, "a   b"},
		{"line break", doc{body: `<text:p>a<text:line-break/>b</text:p>`}, "a\nb"},
		{"spans", doc{
			contentAuto: `<style:style style:name="T1" style:family="text"><style:text-properties fo:font-weight="bold"/></style:style>`,
			body:        `<text:p>x <text:span text:style-name="T1">bold</text:span> y</text:p>`,
		}, "x bold y"},
		{"hidden text", doc{
			contentAuto: `<style:style style:name="T1" style:family="text"><style:text-properties text:display="none"/></style:style>`,
			body:        `<text:p>a<text:span text:style-name="T1">HIDDEN</text:span>b</text:p>`,
		}, "ab"},
		{"fields show saved content", doc{body: `<text:p><text:date>2020-01-01</text:date> <text:author-name>Ann</text:author-name></text:p>`}, "2020-01-01 Ann"},
		{"soft page break ignored", doc{body: `<text:p>a</text:p><text:soft-page-break/><text:p>b</text:p>`}, "a\nb"},
		{"annotation left out", doc{body: `<text:p>a<office:annotation><dc:creator>x</dc:creator><text:p>NOTE</text:p></office:annotation>b</text:p>`}, "ab"},
		{"tracked deletion left out", doc{body: `<text:tracked-changes><text:changed-region text:id="c1"><text:deletion><text:p>GONE</text:p></text:deletion></text:changed-region></text:tracked-changes><text:p>kept<text:change text:change-id="c1"/></text:p>`}, "kept"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := convertDoc(t, tc.d.pack(t), office.Options{})
			if got := docText(d); got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConvert_TextProperties(t *testing.T) {
	cases := []struct {
		name  string
		props string
		check func(t *testing.T, l textLine)
	}{
		{"size in points", `fo:font-size="20pt"`, func(t *testing.T, l textLine) {
			if !near(l.size, 20, 0.01) {
				t.Errorf("size = %v, want 20", l.size)
			}
		}},
		{"superscript", `style:text-position="super 58%"`, func(t *testing.T, l textLine) {
			if !near(l.size, 12*0.58, 0.01) {
				t.Errorf("size = %v, want 6.96", l.size)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := doc{
				contentAuto: `<style:style style:name="T1" style:family="text"><style:text-properties ` + tc.props + `/></style:style>`,
				body:        `<text:p><text:span text:style-name="T1">X</text:span></text:p>`,
			}
			res := convertDoc(t, d.pack(t), office.Options{})
			ls := lines(res.Pages[0])
			if len(ls) != 1 {
				t.Fatalf("lines = %v", ls)
			}
			tc.check(t, ls[0])
		})
	}
}

func TestConvert_Errors(t *testing.T) {
	fonts := fixtureFonts(t)
	cases := []struct {
		name string
		data []byte
		opts office.Options
		want error
	}{
		{"not a package", []byte("hello"), office.Options{}, office.ErrMalformed},
		{"spreadsheet", []byte(`<office:document ` + nsDecl + ` office:mimetype="application/vnd.oasis.opendocument.spreadsheet"><office:body><office:spreadsheet/></office:body></office:document>`), office.Options{}, office.ErrMalformed},
		{"too large", doc{body: `<text:p>a</text:p>`}.pack(t), office.Options{MaxInputBytes: 10}, limits.ErrInputTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Convert(context.Background(), bytes.NewReader(tc.data), fonts, tc.opts)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConvert_FlatDocument(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?><office:document ` + nsDecl + ` office:mimetype="application/vnd.oasis.opendocument.text">` +
		`<office:automatic-styles><style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="10cm" fo:page-height="10cm" fo:margin-top="1cm" fo:margin-bottom="1cm" fo:margin-left="1cm" fo:margin-right="1cm"/></style:page-layout></office:automatic-styles>` +
		`<office:master-styles><style:master-page style:name="Standard" style:page-layout-name="pm1"/></office:master-styles>` +
		`<office:body><office:text><text:p>Flat</text:p></office:text></office:body></office:document>`
	d := convertDoc(t, []byte(src), office.Options{})
	if len(d.Pages) != 1 || !near(d.Pages[0].Width, 72/2.54*10, 0.01) {
		t.Fatalf("pages = %d, width %v", len(d.Pages), d.Pages[0].Width)
	}
	if got := docText(d); got != "Flat" {
		t.Errorf("text = %q", got)
	}
}

func TestConvert_Metadata(t *testing.T) {
	d := doc{
		body: `<text:p>a</text:p>`,
		meta: `<dc:title>T</dc:title><dc:creator>C</dc:creator><dc:description>D</dc:description><meta:keyword>k1</meta:keyword><meta:keyword>k2</meta:keyword><meta:creation-date>2020-01-01T00:00:00</meta:creation-date>`,
	}
	res := convertDoc(t, d.pack(t), office.Options{})
	m := res.Metadata
	if m.Title != "T" || m.Author != "C" || m.Subject != "D" || m.Keywords != "k1, k2" || m.Lang != "en-US" {
		t.Errorf("metadata = %+v", m)
	}
}

func TestConvert_Outline(t *testing.T) {
	d := doc{body: `<text:h text:outline-level="1">A</text:h><text:h text:outline-level="2">B</text:h><text:h text:outline-level="1">C</text:h>`}
	res := convertDoc(t, d.pack(t), office.Options{})
	if len(res.Outline) != 2 || res.Outline[0].Title != "A" || len(res.Outline[0].Kids) != 1 || res.Outline[0].Kids[0].Title != "B" {
		t.Fatalf("outline = %+v", res.Outline)
	}
	res = convertDoc(t, d.pack(t), office.Options{OmitOutline: true})
	if len(res.Outline) != 0 {
		t.Errorf("outline kept with OmitOutline: %+v", res.Outline)
	}
	var roles []string
	for _, k := range res.Structure.Kids {
		roles = append(roles, k.Role)
	}
	if got := strings.Join(roles, ","); got != "H1,H2,H1" {
		t.Errorf("structure roles = %s", got)
	}
}

func TestConvert_MisnamedTextBody(t *testing.T) {
	d := doc{body: `<text:p>Body text</text:p>`}
	content := strings.Replace(d.contentXML(), "<office:text>", "<office:texture-mode>", 1)
	content = strings.Replace(content, "</office:text>", "</office:texture-mode>", 1)
	flat := func(mime string) []byte {
		return []byte(strings.Replace(strings.Replace(content, "office:document-content", "office:document", 2),
			"<office:document ", `<office:document office:mimetype="`+mime+`" `, 1))
	}
	got := convertDoc(t, flat("application/vnd.oasis.opendocument.text"), office.Options{})
	if txt := docText(got); txt != "Body text" {
		t.Errorf("text = %q", txt)
	}
	if _, err := Convert(context.Background(), bytes.NewReader(flat("")), fixtureFonts(t), office.Options{}); !errors.Is(err, office.ErrMalformed) {
		t.Errorf("no media type: err = %v, want office.ErrMalformed", err)
	}
}

// TestConvert_UnknownElementWarningCode reports each unknown element
// under one fixed code, its name in the message, once per name.
func TestConvert_UnknownElementWarningCode(t *testing.T) {
	t.Parallel()
	res := convertDoc(t, doc{body: `<text:p>a</text:p><text:frobnicate/><text:widget/><text:frobnicate/>`}.pack(t), office.Options{})
	var msgs []string
	for _, w := range res.Warnings {
		if strings.HasPrefix(w.Message, "the element ") {
			if w.Code != warn.ContentUnsupported {
				t.Errorf("code %q, want %s", w.Code, warn.ContentUnsupported)
			}
			msgs = append(msgs, w.Message)
		}
	}
	if len(msgs) != 2 || !strings.Contains(msgs[0], "frobnicate") || !strings.Contains(msgs[1], "widget") {
		t.Errorf("warnings %q, want one for frobnicate and one for widget", msgs)
	}
}

// TestConvert_EveryTextRead prints the paragraphs of every office:text of
// the body in order, as LibreOffice prints a body of several texts, and
// joins a later text's forms and declarations to the first's.
func TestConvert_EveryTextRead(t *testing.T) {
	d := doc{body: `<text:p>one</text:p></office:text><office:text><text:p>two</text:p></office:text><office:text><text:p>three</text:p>`}
	for name, data := range map[string][]byte{"flat": d.flat(), "package": d.pack(t)} {
		if got, want := docText(convertDoc(t, data, office.Options{})), "one\ntwo\nthree"; got != want {
			t.Errorf("%s: text = %q, want %q", name, got, want)
		}
	}
	el := func(space, local string, kids ...*odf.Element) *odf.Element {
		return &odf.Element{Name: xml.Name{Space: space, Local: local}, Children: kids}
	}
	first := el(odf.NSOffice, "text", el(odf.NSOffice, "forms", el(odf.NSForm, "form")), el(odf.NSText, "p"))
	body := el(odf.NSOffice, "body", first, el(odf.NSOffice, "text", el(odf.NSOffice, "forms", el(odf.NSForm, "form")),
		el(odf.NSText, "variable-decls"), el(odf.NSText, "h")))
	oneText(body)
	if len(body.Children) != 1 || len(first.Children) != 4 || len(first.Children[0].Children) != 2 {
		t.Errorf("body of %d texts, first text of %d children, %d forms", len(body.Children), len(first.Children), len(first.Children[0].Children))
	}
}

// TestConvert_HiddenParagraph locks ODF 1.3, Part 3, 7.7.11: a paragraph
// holding a text:hidden-paragraph field whose saved text:is-hidden is true
// is not printed, wherever the field sits in its content; one whose field
// is not hidden prints.
func TestConvert_HiddenParagraph(t *testing.T) {
	body := `<text:p>one</text:p>` +
		`<text:p>GONE<text:hidden-paragraph text:condition="ooow:TRUE" text:is-hidden="true"/></text:p>` +
		`<text:h text:outline-level="1"><text:span>GONE<text:hidden-paragraph text:condition="ooow:TRUE" text:is-hidden="true"/></text:span></text:h>` +
		`<text:p>two<text:hidden-paragraph text:condition="ooow:x EQ 1"/></text:p>` +
		`<text:p>three<text:hidden-paragraph text:condition="ooow:FALSE" text:is-hidden="false"/></text:p>`
	d := convertDoc(t, doc{body: body}.pack(t), office.Options{})
	if got, want := docText(d), "one\ntwo\nthree"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

// TestConvert_Placeholder prints no text for a text:placeholder and keeps
// the room of its text in angle brackets, which Writer adds where the
// text has none, as LibreOffice prints it.
func TestConvert_Placeholder(t *testing.T) {
	body := `<text:p>P1<text:placeholder text:placeholder-type="text">&lt;Text one&gt;</text:placeholder>Q</text:p>` +
		`<text:p>P1<text:placeholder text:placeholder-type="table">Text one</text:placeholder>Q</text:p>`
	d := convertDoc(t, doc{body: body}.pack(t), office.Options{})
	if got, want := docText(d), "P1Q\nP1Q"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	var qs []float64
	for _, r := range runs(d.Pages[0]) {
		if r.text == "Q" {
			qs = append(qs, r.x)
		}
	}
	// 56.7 points of margin, 12.7 of P1 and 55.9 of <Text one>.
	if len(qs) != 2 || !near(qs[0], qs[1], 0.01) || !near(qs[0], 125.2, 0.5) {
		t.Errorf("Q at %v, want at 125.2 on both lines", qs)
	}
}

// TestConvert_CrossReferences links a bookmark, reference mark or
// sequence reference to its target (ODF 1.3, Part 3, 7.7.5, 7.7.6 and
// 7.7.8), on the page the target lands on; a reference to a name nothing
// carries and a note reference stay plain text.
func TestConvert_CrossReferences(t *testing.T) {
	body := `<text:p>Mark <text:reference-mark-start text:name="m1"/>marked<text:reference-mark-end text:name="m1"/>, bookmark <text:bookmark text:name="b1"/>here, figure <text:sequence text:ref-name="refFigure0" text:name="Figure" text:formula="ooow:Figure+1" style:num-format="1">1</text:sequence>.</text:p>` +
		`<text:p text:style-name="Break">Second page</text:p>` +
		`<text:p>A <text:reference-ref text:reference-format="text" text:ref-name="m1">marked</text:reference-ref>` +
		` B <text:bookmark-ref text:reference-format="page" text:ref-name="b1">1</text:bookmark-ref>` +
		` C <text:sequence-ref text:reference-format="value" text:ref-name="refFigure0">1</text:sequence-ref>` +
		` D <text:bookmark-ref text:reference-format="text" text:ref-name="nothere">gone</text:bookmark-ref>.</text:p>`
	d := doc{
		contentAuto: `<style:style style:name="Break" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`,
		body:        body,
	}
	res := convertDoc(t, d.pack(t), office.Options{})
	if len(res.Pages) != 2 {
		t.Fatalf("pages = %d", len(res.Pages))
	}
	var dests []int
	for _, l := range res.Pages[1].Links {
		if l.Dest == nil || l.Parent == nil || l.Parent.Role != "Link" {
			t.Errorf("link %+v: want an internal link under a Link element", l)
			continue
		}
		dests = append(dests, l.Dest.Page)
	}
	if fmt.Sprint(dests) != "[1 1 1]" {
		t.Errorf("reference link destinations = %v, want [1 1 1]", dests)
	}
	if got := pageText(res.Pages[1]); got != "Second page\nA marked B 1 C 1 D gone." {
		t.Errorf("page 2 = %q", got)
	}
}

// TestConvert_OutlineLabelOnItsOwnLine sets the number of a heading whose
// outline level is followed by a newline (loext:label-followed-by, the
// extension LibreOffice writes beside text:label-followed-by) on a line
// of its own, the text below; a tab follows it otherwise.
func TestConvert_OutlineLabelOnItsOwnLine(t *testing.T) {
	for _, tc := range []struct{ follow, want string }{
		{`text:label-followed-by="listtab" loext:label-followed-by="newline"`, "1\nTitle"},
		{`text:label-followed-by="space"`, "1 Title"},
	} {
		styles := `<text:outline-style style:name="Outline"><text:outline-level-style text:level="1" style:num-format="1">` +
			`<style:list-level-properties text:list-level-position-and-space-mode="label-alignment"><style:list-level-label-alignment ` + tc.follow + `/></style:list-level-properties>` +
			`</text:outline-level-style></text:outline-style>`
		d := convertDoc(t, doc{styles: styles, body: `<text:h text:outline-level="1">Title</text:h>`}.pack(t), office.Options{})
		if got := docText(d); got != tc.want {
			t.Errorf("%s: text %q, want %q", tc.follow, got, tc.want)
		}
	}
}
