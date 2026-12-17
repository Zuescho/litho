package compliance

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// messageOf returns the message of the first violation of rule in vs, and
// whether vs holds one, after [statedMessage] has checked its context.
func messageOf(t *testing.T, vs []Violation, rule Rule) (string, bool) {
	t.Helper()
	for _, v := range vs {
		if v.Rule == rule {
			return statedMessage(t, v), true
		}
	}
	return "", false
}

// TestHeaderMessages pins the header and offset the file header rules state,
// as veraPDF prints them.
//
// # Corpus evidence
//
//   - verapdf: "File header %PDF-1.7 (offset = 9)" for a file whose first
//     line is "SomeData", "File header  %PDF-1.4 (offset = 1)" for a leading
//     space, "File header %PDF-1.7    (offset = 0)" for trailing blanks.
func TestHeaderMessages(t *testing.T) {
	tests := []struct {
		name, buf, profile, want string
	}{
		{"later version", "%PDF-2.0\n%\xe2\xe3\xcf\xd3\n", "PDF/A-2b", "File header %PDF-2.0 (offset = 0) starts at non-zero offset or does not match the pattern %PDF-1.n, where 'n' is a single digit number between 0 and 7"},
		{"line before", "SomeData\n%PDF-1.7\n%\xe2\xe3\xcf\xd3\n", "PDF/A-2b", "File header %PDF-1.7 (offset = 9) starts at non-zero offset or does not match the pattern %PDF-1.n, where 'n' is a single digit number between 0 and 7"},
		{"leading space", " %PDF-1.4\n%\xe2\xe3\xcf\xd3\n", "PDF/A-1b", "File header  %PDF-1.4 (offset = 1) starts at non-zero offset or does not match the pattern %PDF-n.m"},
		{"trailing blanks", "%PDF-1.7   \n%\xe2\xe3\xcf\xd3\n", "PDF/A-4", "File header %PDF-1.7    (offset = 0) starts at non-zero offset or does not match the pattern %PDF-2.n, where 'n' is a single digit number between 0 and 9"},
		{"binary on the line", "%PDF-1.4\xff\n%\xe2\xe3\xcf\xd3\n", "PDF/A-2b", ""},
		{"no line end in the bytes read", "%PDF-2.0", "PDF/A-2b", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := messageOf(t, checkHeaderBytes([]byte(tc.buf), tc.profile), fileHeaderRule(tc.profile))
			if !ok {
				t.Fatal("no header violation")
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestIdentificationMessages pins the pdfaid and pdfuaid values the
// identification rules state.
func TestIdentificationMessages(t *testing.T) {
	ctx := context.Background()
	pdfa := func(props string) string {
		return `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" ` + props + `/></rdf:RDF></x:xmpmeta>`
	}
	tests := []struct {
		name, xmp, profile string
		part               int
		rule               Rule
		want               string
	}{
		{"part 1 at PDF/A-3", pdfa(`pdfaid:part="1" pdfaid:conformance="B"`), "PDF/A-3b", 3, Rule_19005_3_6_6_4_t02, `The "part" property of the PDF/A Identification Schema is 1 instead of 3 for PDF/A-3 conforming file`},
		{"part absent", pdfa(`pdfaid:conformance="B"`), "PDF/A-2b", 2, Rule_19005_2_6_6_4_t02, `The "part" property of the PDF/A Identification Schema is null instead of 2 for PDF/A-2 conforming file`},
		{"part not a number", pdfa(`pdfaid:part="two" pdfaid:conformance="B"`), "PDF/A-2b", 2, Rule_19005_2_6_6_4_t02, ""},
		{"rev absent", pdfa(`pdfaid:part="4"`), "PDF/A-4", 4, Rule_19005_4_6_7_3_t05, `The value of "pdfaid:rev" (null) is not "2020"`},
		{"rev wrong", pdfa(`pdfaid:part="4" pdfaid:rev="2019"`), "PDF/A-4", 4, Rule_19005_4_6_7_3_t05, `The value of "pdfaid:rev" (2019) is not "2020"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var vs []Violation
			xmpCheckPDFAIdentification(ctx, []byte(tc.xmp), tc.profile, tc.part, &vs)
			got, ok := messageOf(t, vs, tc.rule)
			if !ok {
				t.Fatalf("no violation of the rule in %v", vs)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}

	ua := func(props string) []byte {
		return []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/" ` + props + `/></rdf:RDF></x:xmpmeta>`)
	}
	got, _ := messageOf(t, checkPDFUAIdentificationIn(ctx, ua(`pdfuaid:part="1"`), "PDF/UA-2"), Rule_14289_2_5_t02)
	if want := `The "part" property of the PDF/UA Identification Schema is 1 instead of 2 for PDF/UA-2 conforming file`; got != want {
		t.Errorf("PDF/UA-2 part: got %q, want %q", got, want)
	}
	got, _ = messageOf(t, checkPDFUAIdentificationIn(ctx, ua(`pdfuaid:part="2"`), "PDF/UA-2"), Rule_14289_2_5_t05)
	if want := `The value of "pdfuaid:rev" (null) is not "2024"`; got != want {
		t.Errorf("PDF/UA-2 rev: got %q, want %q", got, want)
	}
}

// TestCatalogFlagMessages pins the MarkInfo and ViewerPreferences values
// the catalog flag rules state.
//
// # Corpus evidence
//
//   - verapdf, litho/pdf: "MarkInfo = null, Marked = null" for a catalog
//     with no /MarkInfo, "MarkInfo = dictionary(size = 1), Marked = false"
//     for << /Marked false >>, and the same forms for DisplayDocTitle.
func TestCatalogFlagMessages(t *testing.T) {
	ctx := context.Background()
	const markInfo = "MarkInfo dictionary is not present in the document catalog, or Marked entry is set to false or is not present in the MarkInfo dictionary (MarkInfo = %s, Marked = %s)"
	const viewer = "ViewerPreferences dictionary is not present in the document Catalog, or DisplayDocTitle key is set to false or is not present in the ViewerPreferences dictionary (ViewerPreferences = %s, DisplayDocTitle = %s)"
	tests := []struct {
		name  string
		entry ast.PdfObject
		inner ast.PdfName
		want  [2]string
	}{
		{"absent", nil, "", [2]string{"null", "null"}},
		{"no flag", ast.PdfDict{"Other": ast.PdfInt(1)}, "", [2]string{"dictionary(size = 1)", "null"}},
		{"flag false", nil, "false", [2]string{"dictionary(size = 3)", "false"}},
		{"flag by reference", nil, "ref", [2]string{}},
		{"dictionary by reference", ast.PdfIndirectRef{ObjectNum: 9}, "", [2]string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			build := func(key ast.PdfName) ast.PdfDict {
				catalog := ast.PdfDict{}
				switch {
				case tc.inner == "false":
					catalog[key] = ast.PdfDict{"Other": ast.PdfInt(1), "Marked": ast.PdfBool(false), "DisplayDocTitle": ast.PdfBool(false)}
				case tc.inner == "ref":
					catalog[key] = ast.PdfDict{"Marked": ast.PdfIndirectRef{ObjectNum: 9}, "DisplayDocTitle": ast.PdfIndirectRef{ObjectNum: 9}}
				case tc.entry != nil:
					catalog[key] = tc.entry
				}
				return catalog
			}
			want := func(format string) string {
				if tc.want[0] == "" {
					return ""
				}
				return fmt.Sprintf(format, tc.want[0], tc.want[1])
			}

			var vs []Violation
			checkMarkInfo(ctx, nopDoc(), build("MarkInfo"), "PDF/UA-1", 0, &vs)
			if got, _ := messageOf(t, vs, markInfoRule("PDF/UA-1", 0)); got != want(markInfo) {
				t.Errorf("MarkInfo: got %q, want %q", got, want(markInfo))
			}
			vs = checkDisplayDocTitle(ctx, nopDoc(), build("ViewerPreferences"), "PDF/UA-1")
			if got, _ := messageOf(t, vs, displayDocTitleRule("PDF/UA-1")); got != want(viewer) {
				t.Errorf("ViewerPreferences: got %q, want %q", got, want(viewer))
			}
		})
	}
}

// TestInfoKeysMessage pins the key ISO 19005-4, 6.1.3 t5 states: one key
// alone, since the parsed dictionary keeps no key order.
func TestInfoKeysMessage(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name, info, want string
	}{
		{"one key", "<< /Producer (Acme) >>", "Document information dictionary is present and contains Producer key(s), but allowed only ModDate"},
		{"two keys", "<< /ModDate (D:20200101000000Z) /Creator (Acme) >>", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, cat := objsDocPDF(t, "<< /Type /Catalog >>", tc.info)
			doc.Index.Trailer["Info"] = ast.PdfIndirectRef{ObjectNum: 2}
			got, ok := messageOf(t, checkInfoDictPart4(ctx, doc, cat), Rule_19005_4_6_1_3_t05)
			if !ok {
				t.Fatal("no t5 violation")
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestEntryValues pins the values the entry helpers give the message of a
// rule: what veraPDF prints for an entry written in place, null for an
// absent one, and nothing for one behind a reference.
func TestEntryValues(t *testing.T) {
	d := ast.PdfDict{
		"S":    ast.PdfName("JavaScript"),
		"Ref":  ast.PdfIndirectRef{ObjectNum: 3},
		"CA":   ast.PdfReal(0.5),
		"ca":   ast.PdfInt(0),
		"Dict": ast.PdfDict{"A": ast.PdfInt(1), "B": ast.PdfInt(2)},
	}
	tests := []struct {
		name  string
		value any
		want  string
		ok    bool
	}{
		{"name", nameEntryValue(d, "S"), "JavaScript", true},
		{"absent name", nameEntryValue(d, "Tabs"), "null", true},
		{"name by reference", nameEntryValue(d, "Ref"), "", false},
		{"real", directNumberValue(d["CA"]), "0.5", true},
		{"integer", directNumberValue(d["ca"]), "0", true},
		{"number by reference", directNumberValue(d["Ref"]), "", false},
		{"dictionary", directDictValue(d["Dict"]), "dictionary(size = 2)", true},
		{"dictionary by reference", directDictValue(d["Ref"]), "", false},
		{"namespace", documentNamespaceValue(""), "http://iso.org/pdf/ssn", true},
		{"PDF 2.0 namespace", documentNamespaceValue(pdf2NamespaceURI), pdf2NamespaceURI, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := argumentText(tc.value)
			if ok != tc.ok || got != tc.want {
				t.Errorf("got %q, %v, want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestAnnotFlagValues pins the flag values of the annotation flag rules:
// F, then the Print, Hidden, Invisible and NoView bits, and ToggleNoView
// for the six-argument rules.
//
// # Corpus evidence
//
//   - verapdf: "F = 0, Print = 0, Hidden = 0, Invisible = 0, NoView = 0"
//     for an annotation with /F 0.
func TestAnnotFlagValues(t *testing.T) {
	tests := []struct {
		name  string
		obj   ast.PdfObject
		flags int64
		n     int
		want  string
	}{
		{"print only", ast.PdfInt(4), 4, 5, "4 1 0 0 0"},
		{"hidden and noview", ast.PdfInt(34), 34, 5, "34 0 1 0 1"},
		{"toggle", ast.PdfInt(260), 260, 6, "260 1 0 0 0 1"},
		{"by reference", ast.PdfIndirectRef{ObjectNum: 4}, 4, 5, ""},
		{"negative", ast.PdfInt(-1), -1, 5, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var texts []string
			for _, v := range annotFlagValues(tc.obj, tc.flags, tc.n) {
				text, ok := argumentText(v)
				if !ok {
					texts = nil
					break
				}
				texts = append(texts, text)
			}
			if got := strings.Join(texts, " "); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestXMPPredefinedTypeValue pins the predefined type the XMP value type
// rules state: the catalog's for a property it defines, null for one it
// does not.
//
// # Corpus evidence
//
//   - verapdf: "XMP property does not correspond to type seq propername"
//     for a dc:creator that is no Seq, and "type null" for a property of a
//     namespace no schema defines.
func TestXMPPredefinedTypeValue(t *testing.T) {
	const dc = "http://purl.org/dc/elements/1.1/"
	unknown := []string{xmpUnknownPropertyDetail}
	tests := []struct {
		name, ns, prop string
		details        []string
		want           string
		ok             bool
	}{
		{"predefined", dc, "creator", []string{"observed=Simple expected=Seq"}, "seq propername", true},
		{"undefined", "http://example.com/ns/", "x", unknown, "null", true},
		{"catalog and litho disagree", dc, "creator", unknown, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := argumentText(xmpPredefinedTypeValue(2, tc.ns, tc.prop, tc.details))
			if ok != tc.ok || got != tc.want {
				t.Errorf("got %q, %v, want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestConformanceMessages pins the pdfaid:conformance value the conformance
// rules state, in the message of the profile validated against.
//
// # Corpus evidence
//
//   - verapdf: "is B instead of \"A\" for PDF/A-2a conforming file" and
//     "is null instead of \"B\" for PDF/A-1b conforming file", and "is B
//     instead of null for PDF/A-4 conforming file".
func TestConformanceMessages(t *testing.T) {
	ctx := context.Background()
	packet := func(props string) string {
		return `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" ` + props + `/></rdf:RDF></x:xmpmeta>`
	}
	tests := []struct {
		name, xmp, profile string
		part               int
		rule               Rule
		want               string
	}{
		{"wrong level", packet(`pdfaid:part="2" pdfaid:conformance="B"`), "PDF/A-2a", 2, Rule_19005_2_6_6_4_t03, `The "conformance" property of the PDF/A Identification Schema is B instead of "A" for PDF/A-2a conforming file`},
		{"absent", packet(`pdfaid:part="1"`), "PDF/A-1b", 1, Rule_19005_1_6_7_11_t03, `The "conformance" property of the PDF/A Identification Schema is null instead of "B" for PDF/A-1b conforming file`},
		{"plain part 4", packet(`pdfaid:part="4" pdfaid:rev="2020" pdfaid:conformance="B"`), "PDF/A-4", 4, Rule_19005_4_6_7_3_t03, `The "conformance" property of the PDF/A Identification Schema is B instead of null for PDF/A-4 conforming file`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var vs []Violation
			xmpCheckPDFAIdentification(ctx, []byte(tc.xmp), tc.profile, tc.part, &vs)
			for i := range vs {
				vs[i].flavour = tc.profile
			}
			got, ok := messageOf(t, vs, tc.rule)
			if !ok {
				t.Fatalf("no violation of %v in %v", tc.rule, vs)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestXMPDateValue pins the form the Info and XMP date rules state an XMP
// date in: the instant in UTC, to the millisecond.
func TestXMPDateValue(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"2015-03-10T17:19:21+01:00", "2015-03-10T16:19:21.000Z", true},
		{"2022-11-18T10:42:46.729+03", "2022-11-18T07:42:46.729Z", true},
		{"2024-01-15T10:30:00Z", "2024-01-15T10:30:00.000Z", true},
		{"2024-01-15T10:30:00.5-05:00", "2024-01-15T15:30:00.500Z", true},
		{"2024-01-15T10:30:00.1234Z", "", false},
		{"2024-01-15T10:30:00", "", false},
		{"2024-01-15", "", false},
		{"", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, ok := argumentText(xmpDateValue(tc.in))
			if ok != tc.ok || got != tc.want {
				t.Errorf("got %q, %v, want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestGlyphWidthMessage pins the widths the glyph width rules state: the
// font program's, then the font dictionary's.
//
// # Corpus evidence
//
//   - verapdf: "Glyph width 556.15234375 in the embedded font program is
//     not consistent with the Widths entry of the font dictionary (value
//     550)" for an advance of 1139 in an em of 2048.
func TestGlyphWidthMessage(t *testing.T) {
	faults := newGlyphFaults(Rule_19005_2_6_2_11_5_t01)
	faults.addWidth(65, 1139*1000.0/2048, 550, "char %d", 65)
	faults.addWidth(65, 1, 2, "char %d again", 65)
	got, _ := messageOf(t, faults.violations(), Rule_19005_2_6_2_11_5_t01)
	const want = "Glyph width 556.15234375 in the embedded font program is not consistent with the Widths entry of the font dictionary (value 550)"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestCIDSystemInfoValues pins the CIDSystemInfo values the CIDFont and
// CMap compatibility rules state.
//
// # Corpus evidence
//
//   - verapdf: "CIDSystemInfo Ordering = Korea1, CMap Ordering = Korea1,
//     CIDSystemInfo Registry = adobe, CMap Registry = Adobe, CIDSystemInfo
//     Supplement = 2, CMap Supplement = 2" for a Registry written in lower
//     case.
func TestCIDSystemInfoValues(t *testing.T) {
	got := cidSystemInfoValues(context.Background(), nopDoc(), ast.PdfDict{
		"Registry": ast.PdfString("adobe"),
		"Ordering": ast.PdfName("Korea1"),
	})
	want := [3]any{"adobe", unstated{}, nil}
	if got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	v := Violation{Rule: Rule_19005_2_6_2_11_3_1_t01, values: []any{"Korea1", "Korea1", "adobe", "Adobe", int64(2), int64(2)}}
	const msg = "CIDSystemInfo entries the CIDFont and CMap dictionaries of a Type 0 font are not compatible (CIDSystemInfo Ordering = Korea1, CMap Ordering = Korea1, CIDSystemInfo Registry = adobe, CMap Registry = Adobe, CIDSystemInfo Supplement = 2, CMap Supplement = 2)"
	if m := statedMessage(t, v); m != msg {
		t.Errorf("got %q, want %q", m, msg)
	}
}

// TestXMPEncodingMessage pins the encoding the XMP encoding rule states: a
// UTF-16 one by name, null for a packet whose encoding cannot be read, and
// none for UTF-32.
//
// # Corpus evidence
//
//   - verapdf: "The XMP package uses encoding UTF-16BE different from
//     UTF-8", and "encoding null" for a packet that is not well-formed.
func TestXMPEncodingMessage(t *testing.T) {
	const format = "The XMP package uses encoding %s different from UTF-8"
	tests := []struct {
		name string
		vs   []Violation
		want string
	}{
		{"UTF-16", xmpEncodingRule(2, "UTF-16BE"), fmt.Sprintf(format, "UTF-16BE")},
		{"UTF-32", xmpEncodingRule(2, "UTF-32BE"), ""},
		{"not well-formed", xmpPacketSerializationValidity([]byte("<x:xmpmeta"), 2), fmt.Sprintf(format, "null")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := messageOf(t, tc.vs, Rule_19005_2_6_6_2_1_t05)
			if !ok || got != tc.want {
				t.Errorf("got %q, %v, want %q", got, ok, tc.want)
			}
		})
	}
}

// TestUnmappedTypeMessage pins the type the unmapped structure type rules
// state: the element's /S, and none under PDF/UA-2, whose message states
// the namespace with it.
//
// # Corpus evidence
//
//   - verapdf: "Non-standard structure type FENote is not mapped to a
//     standard type" under PDF/UA-1 and PDF/A-1a.
func TestUnmappedTypeMessage(t *testing.T) {
	ctx := context.Background()
	doc, _ := objsDocPDF(t,
		"<< /Type /Catalog /StructTreeRoot 2 0 R >>",
		"<< /Type /StructTreeRoot /K 3 0 R >>",
		"<< /Type /StructElem /S /Panel /P 2 0 R >>",
	)
	root, err := document.ResolveDict(ctx, doc, ast.PdfIndirectRef{ObjectNum: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ profile, want string }{
		{"PDF/A-2a", "Non-standard structure type Panel is not mapped to a standard type"},
		{"PDF/UA-2", ""},
	} {
		var vs []Violation
		checkUnmappedStructTypes(ctx, doc, root, tc.profile, &vs)
		got, ok := messageOf(t, vs, roleMapNonStandardRule(tc.profile))
		if !ok || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", tc.profile, got, ok, tc.want)
		}
	}
}

// TestAnnotationKeyMessages pins the keys the annotation colour and Widget
// action rules state.
//
// # Corpus evidence
//
//   - verapdf: "C present = true) or interior color (IC present = false)",
//     and "A Widget annotation contains AA key(s)".
func TestAnnotationKeyMessages(t *testing.T) {
	ctx := context.Background()
	vs := checkAnnotColorArrays(ctx, nopDoc(), ast.PdfDict{"C": ast.PdfArray{ast.PdfInt(1), ast.PdfInt(0), ast.PdfInt(0)}}, "", false, "annot")
	const colour = "Annotation's color (C present = true) or interior color (IC present = false) is used without specifying RGB-based destination output profile"
	if got, _ := messageOf(t, vs, Rule_19005_1_6_5_3_t03); got != colour {
		t.Errorf("colour: got %q, want %q", got, colour)
	}
	for _, tc := range []struct {
		a, aa bool
		want  string
	}{
		{false, true, "A Widget annotation contains AA key(s)"},
		{true, false, "A Widget annotation contains A key(s)"},
		{true, true, ""},
	} {
		v := Violation{Rule: Rule_19005_2_6_4_1_t01, values: []any{widgetActionKeysValue(tc.a, tc.aa)}}
		if got := statedMessage(t, v); got != tc.want {
			t.Errorf("A=%v AA=%v: got %q, want %q", tc.a, tc.aa, got, tc.want)
		}
	}
}

// TestRenderingIntentMessage pins the intent the rendering intent rules
// state: the name as written.
//
// # Corpus evidence
//
//   - verapdf: "A rendering intent with non-standard value BadIntent is
//     used".
func TestRenderingIntentMessage(t *testing.T) {
	const want = "A rendering intent with non-standard value BadIntent is used"
	vs := checkRenderingIntent(context.Background(), nopDoc(), ast.PdfDict{"RI": ast.PdfName("BadIntent")}, "", 2, 1, "GS0")
	if got, _ := messageOf(t, vs, Rule_19005_2_6_2_6_t01); got != want {
		t.Errorf("ExtGState: got %q, want %q", got, want)
	}
	vs = checkInlineImageIntent([]content.Operation{{Operator: "BI", Operands: []ast.PdfObject{ast.PdfDict{"Intent": ast.PdfName("BadIntent")}}}}, 2, 1)
	if got, _ := messageOf(t, vs, Rule_19005_2_6_2_6_t01); got != want {
		t.Errorf("inline image: got %q, want %q", got, want)
	}
}

// TestLangMessage pins the value the Language-Tag rules state: the /Lang
// text as written, and "" for an empty one.
//
// # Corpus evidence
//
//   - verapdf: "Value -pt of the Lang entry is not a Language-Tag" and
//     "Value \"\" of the Lang entry is not a Language-Tag".
func TestLangMessage(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ lang, want string }{
		{"(-pt)", "Value -pt of the Lang entry is not a Language-Tag"},
		{"()", `Value "" of the Lang entry is not a Language-Tag`},
	} {
		doc, cat := objsDocPDF(t,
			"<< /Type /Catalog /Lang (en) /StructTreeRoot 2 0 R >>",
			"<< /Type /StructTreeRoot /K 3 0 R >>",
			"<< /Type /StructElem /S /P /P 2 0 R /Lang "+tc.lang+" >>",
		)
		got, ok := messageOf(t, validateStructureLangs(ctx, doc, cat, Rule_14289_1_7_2_t29), Rule_14289_1_7_2_t29)
		if !ok || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", tc.lang, got, ok, tc.want)
		}
	}
}

// TestStreamRealLength pins the real length the stream length rules state:
// the data up to the EOL before endstream, and -1 for an endstream at the
// start of the data.
//
// # Corpus evidence
//
//   - verapdf: "Actual length of the stream (5 byte(s)) does not match the
//     value of the Length key in the Stream dictionary (6 byte(s))", and
//     "(-1 byte(s))" against a /Length 0 for an empty stream.
func TestStreamRealLength(t *testing.T) {
	tests := []struct {
		name      string
		win       string
		winStart  int64
		dataStart int64
		want      int64
	}{
		{"LF", "abcde\nendstream", 100, 100, 5},
		{"CRLF", "abcde\r\nendstream", 100, 100, 5},
		{"CR", "abcde\rendstream", 100, 100, 5},
		{"window after the data start", "de\nendstream", 103, 100, 5},
		{"empty", "endstream", 100, 100, -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			esRel := strings.Index(tc.win, "endstream")
			if got := streamRealLength([]byte(tc.win), tc.winStart, esRel, tc.dataStart); got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

// TestTrueTypeEncodingMessage pins the arguments the non-symbolic TrueType
// encoding rule states under ISO 19005-1, and that the later parts, whose
// message also judges the differences, state none.
//
// # Corpus evidence
//
//   - verapdf: "(Encoding = WinAnsiEncoding, Encoding entry contains a
//     Differences = true)" and "(Encoding = null, ...= false)" at PDF/A-1b.
func TestTrueTypeEncodingMessage(t *testing.T) {
	ctx := context.Background()
	const format = "A non-symbolic TrueType font encoding does not define a correct mapping to the Adobe Glyph List (Encoding = %s, Encoding entry contains a Differences = %s)"
	tests := []struct {
		name    string
		font    ast.PdfDict
		profile string
		want    string
	}{
		{"no Encoding", ast.PdfDict{}, "PDF/A-1b", fmt.Sprintf(format, "null", "false")},
		{"named", ast.PdfDict{"Encoding": ast.PdfName("Identity")}, "PDF/A-1b", fmt.Sprintf(format, "Identity", "false")},
		{"Differences", ast.PdfDict{"Encoding": ast.PdfDict{"BaseEncoding": ast.PdfName("WinAnsiEncoding"), "Differences": ast.PdfArray{ast.PdfInt(32), ast.PdfName("space")}}}, "PDF/A-1b", fmt.Sprintf(format, "WinAnsiEncoding", "true")},
		{"later part", ast.PdfDict{}, "PDF/A-2b", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rule := trueTypeEncodingNonSymbolicRule(tc.profile)
			got, ok := messageOf(t, checkTrueTypeEncoding(ctx, nopDoc(), tc.font, "F1", 1, tc.profile), rule)
			if !ok || got != tc.want {
				t.Errorf("got %q, %v, want %q", got, ok, tc.want)
			}
		})
	}
}

// TestHeaderByteValues pins the bytes the binary comment rule states.
//
// # Corpus evidence
//
//   - verapdf: "(first four bytes = 76, 73, 84, 72)" for a comment of text,
//     and "0, 0, 0, 0" for a comment line shorter than four bytes.
func TestHeaderByteValues(t *testing.T) {
	tests := []struct {
		name, comment, want string
	}{
		{"text", "LITH", "76, 73, 84, 72"},
		{"short line", "\xf6\xe4\xfc\n", "0, 0, 0, 0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := Violation{Rule: Rule_19005_2_6_1_2_t02, values: headerByteValues([]byte(tc.comment))}
			want := "Binary comment in the file header is missing or does not start with 4 bytes with byte values above 127 (first four bytes = " + tc.want + ")"
			if got := statedMessage(t, v); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// TestStreamFilterMessage pins the filter the stream filter rule states:
// the name as written.
//
// # Corpus evidence
//
//   - verapdf: "Unknown or not permitted Stream filter Flatedecode is used".
func TestStreamFilterMessage(t *testing.T) {
	stream := ast.PdfStream{Dict: ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("Flatedecode")}}}
	vs := nonStandardFiltersAt(context.Background(), nopDoc(), 4, stream, 2, "PDF/A-2b")
	const want = "Unknown or not permitted Stream filter Flatedecode is used"
	if got, _ := messageOf(t, vs, Rule_19005_2_6_1_7_2_t01); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestNumericLimitMessages pins the values the implementation limit rules
// state: the integer, the real and the string length found.
//
// # Corpus evidence
//
//   - verapdf: "Integer value 2147483648 out of range", "Real value 40000.5
//     out of range" and "String length (32768) exceeded 32767".
func TestNumericLimitMessages(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		obj     ast.PdfObject
		profile string
		rule    Rule
		want    string
	}{
		{"integer", ast.PdfInt(2147483648), "PDF/A-2b", Rule_19005_2_6_1_13_t01, "Integer value 2147483648 out of range"},
		{"integer past 2^53", ast.PdfInt(1 << 60), "PDF/A-2b", Rule_19005_2_6_1_13_t01, ""},
		{"real", ast.PdfReal(40000.5), "PDF/A-1b", Rule_19005_1_6_1_12_t02, "Real value 40000.5 out of range"},
		{"string", ast.PdfString(strings.Repeat("H", 32768)), "PDF/A-2b", Rule_19005_2_6_1_13_t03, "String length (32768) exceeded 32767"},
		{"Unicode string", ast.PdfString("\xfe\xff" + strings.Repeat("H", 32768)), "PDF/A-2b", Rule_19005_2_6_1_13_t03, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			vs := checkObjectNumericLimits(ctx, tc.obj, "object 1", PDFAPart(tc.profile), tc.profile, nil)
			got, ok := messageOf(t, vs, tc.rule)
			if !ok || got != tc.want {
				t.Errorf("got %q, %v, want %q", got, ok, tc.want)
			}
		})
	}
}

// TestCatalogVersionAndSubtypeMessages pins the PDF/A-4 /Version and the
// embedded file /Subtype the rules state.
//
// # Corpus evidence
//
//   - verapdf: "The Version key with value 1.6 does not match the pattern
//     2.n", and "MIME type null of an embedded file is missing or invalid".
func TestCatalogVersionAndSubtypeMessages(t *testing.T) {
	const version = "The Version key with value 1.6 does not match the pattern 2.n, where 'n' is a single digit number between 0 and 9"
	if got, _ := messageOf(t, checkVersionPart4(ast.PdfDict{"Version": ast.PdfName("1.6")}), Rule_19005_4_6_1_12_t01); got != version {
		t.Errorf("Version: got %q, want %q", got, version)
	}
	ctx := context.Background()
	for _, tc := range []struct {
		dict ast.PdfDict
		want string
	}{
		{ast.PdfDict{}, "MIME type null of an embedded file is missing or invalid"},
		{ast.PdfDict{"Subtype": ast.PdfName("plain")}, "MIME type plain of an embedded file is missing or invalid"},
		{ast.PdfDict{"Subtype": ast.PdfString("text/plain")}, ""},
	} {
		v := Violation{Rule: Rule_19005_3_6_8_t01, values: []any{embeddedSubtypeValue(ctx, nopDoc(), tc.dict)}}
		if got := statedMessage(t, v); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.dict, got, tc.want)
		}
	}
}

// TestPageBoundaryMessage pins the size the page boundary rule states, and
// that a box with a corner written by reference states none.
//
// # Corpus evidence
//
//   - verapdf: "(valid range: 3 - 14400, height = 14405, width = 14405)".
func TestPageBoundaryMessage(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		box, want string
	}{
		{"[0 0 612 40000.5]", "One of the page boundaries is out of range (valid range: 3 - 14400, height = 40000.5, width = 612)"},
		{"[0 0 612 4 0 R]", ""},
	} {
		doc, cat := objsDocPDF(t,
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox "+tc.box+" >>",
			"40000.5",
		)
		got, ok := messageOf(t, checkPageBoundaries(ctx, doc, cat, "PDF/A-2b"), Rule_19005_2_6_1_13_t11)
		if !ok || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", tc.box, got, ok, tc.want)
		}
	}
}

// TestICCHeaderValues pins the header the output intent profile rule states.
func TestICCHeaderValues(t *testing.T) {
	header := func(version []byte, class, space string) []byte {
		data := make([]byte, iccHeaderSize)
		copy(data[8:10], version)
		copy(data[12:16], class)
		copy(data[16:20], space)
		return data
	}
	const format = "The embedded PDF/A Output Intent colour profile has invalid header (Device Class = %s, color space = %s, version = %s)"
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{"minor version", header([]byte{2, 0x10}, "scnr", "RGB "), fmt.Sprintf(format, "scnr", "RGB ", "2.1")},
		{"major version", header([]byte{5, 0}, "mntr", "GRAY"), fmt.Sprintf(format, "mntr", "GRAY", "5")},
		{"bug-fix digit", header([]byte{2, 0x11}, "scnr", "RGB "), ""},
		{"binary signature", header([]byte{2, 0}, "\x00\x00\x00\x00", "RGB "), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := Violation{Rule: Rule_19005_2_6_2_3_t01, values: iccHeaderValues(tc.data)}
			if got := statedMessage(t, v); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestInlineImageFilterMessage pins the filter the inline image filter rule
// states: the name as written, abbreviation or not.
//
// # Corpus evidence
//
//   - verapdf: "Inline image uses not permitted or unknown filter LZW".
func TestInlineImageFilterMessage(t *testing.T) {
	ops := []content.Operation{{Operator: "BI", Operands: []ast.PdfObject{ast.PdfDict{"F": ast.PdfName("LZW")}}}}
	const want = "Inline image uses not permitted or unknown filter LZW"
	if got, _ := messageOf(t, checkInlineImageFilters(ops, 2, 1), Rule_19005_2_6_1_10_t01); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
