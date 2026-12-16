package compliance

import (
	"context"
	"testing"
)

// messageOf returns the message of the first violation of rule in vs, and
// whether vs holds one.
func messageOf(vs []Violation, rule Rule) (string, bool) {
	for _, v := range vs {
		if v.Rule == rule {
			return v.Structured().Message, true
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
			got, ok := messageOf(checkHeaderBytes([]byte(tc.buf), tc.profile), fileHeaderRule(tc.profile))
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
			got, ok := messageOf(vs, tc.rule)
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
	got, _ := messageOf(checkPDFUAIdentificationIn(ctx, ua(`pdfuaid:part="1"`), "PDF/UA-2"), Rule_14289_2_5_t02)
	if want := `The "part" property of the PDF/UA Identification Schema is 1 instead of 2 for PDF/UA-2 conforming file`; got != want {
		t.Errorf("PDF/UA-2 part: got %q, want %q", got, want)
	}
	got, _ = messageOf(checkPDFUAIdentificationIn(ctx, ua(`pdfuaid:part="2"`), "PDF/UA-2"), Rule_14289_2_5_t05)
	if want := `The value of "pdfuaid:rev" (null) is not "2024"`; got != want {
		t.Errorf("PDF/UA-2 rev: got %q, want %q", got, want)
	}
}
