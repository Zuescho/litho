package compliance

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// statedMessage returns the message of v, and fails t when the context a
// caller reads of v restates a value the message states ([restatedValues]).
func statedMessage(t *testing.T, v Violation) string {
	t.Helper()
	sv := v.Structured()
	if restated := restatedValues(v); len(restated) > 0 {
		t.Errorf("context %q restates %q of its message %q", sv.Context, restated, sv.Message)
	}
	return sv.Message
}

// restatedValues returns the argument values the message of v states and the
// context a caller reads of v states again. Null and the empty string are
// not looked for, since a context states an absent value in words of its
// own, nor is a number that follows a word naming the place ([placeWords]).
func restatedValues(v Violation) []string {
	sv := v.Structured()
	if sv.Message == "" {
		return nil
	}
	var restated []string
	for _, x := range v.values {
		text, ok := argumentText(x)
		if !ok || text == "null" || text == `""` {
			continue
		}
		if restates(sv.Context, text) {
			restated = append(restated, text)
		}
	}
	return restated
}

// placeWords end the words of a context that name a place by its number: a
// value of the message that follows one is the number of the place, not a
// value found there.
var placeWords = []string{"page ", "annot ", "object ", "char ", "CID ", "OutputIntent["}

// restates reports whether context holds text as a word of its own, outside
// the number of a place.
func restates(context, text string) bool {
	for from := 0; from < len(context); {
		i := strings.Index(context[from:], text)
		if i < 0 {
			return false
		}
		at, end := from+i, from+i+len(text)
		if wordEdge(context, at, true) && wordEdge(context, end, false) && !afterPlaceWord(context[:at]) {
			return true
		}
		from = at + 1
	}
	return false
}

// wordEdge reports whether a word may start (before) or end at i of s: no
// letter, digit, hyphen or underscore sits on the other side, so that a
// value inside a name, such as Japan1 in the CMap Adobe-Japan1-2, is not
// the value.
func wordEdge(s string, i int, before bool) bool {
	var r rune
	switch {
	case before && i == 0, !before && i == len(s):
		return true
	case before:
		r, _ = utf8.DecodeLastRuneInString(s[:i])
	default:
		r, _ = utf8.DecodeRuneInString(s[i:])
	}
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
}

// afterPlaceWord reports whether prefix ends with one of [placeWords].
func afterPlaceWord(prefix string) bool {
	for _, w := range placeWords {
		if strings.HasSuffix(prefix, w) {
			return true
		}
	}
	return false
}

// TestRestates pins what [restates] counts as a context stating a value.
func TestRestates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		context, text string
		want          bool
	}{
		{"page 1, ExtGState H, ca=0.5", "0.5", true},
		{"page 1, ExtGState H", "0.5", false},
		{"page 1, annot 11 (/FileAttachment)", "FileAttachment", true},
		{"page 1, annot 0 (/Text)", "1", false},
		{"page 1, annot 0 (/Text)", "0", false},
		{"object 12 uses LZWDecode filter", "12", false},
		{"font F12 on page 1", "F1", false},
		{`font C0_0 on page 1: encoding "Adobe-Japan1-2"`, "Japan1", false},
	}
	for _, tc := range tests {
		if got := restates(tc.context, tc.text); got != tc.want {
			t.Errorf("restates(%q, %q) = %v, want %v", tc.context, tc.text, got, tc.want)
		}
	}
}

// TestContextSaysWhere pins, across the families of rules whose message
// states values, the context a caller reads: where the violation is, in the
// words the check writes it, once the message states every value found
// there; and the whole context when the message is empty or does not state
// them all.
func TestContextSaysWhere(t *testing.T) {
	t.Parallel()
	page := func(extra, res, content string, more ...string) []byte {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R " + extra + " >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << " + res + " >> /Contents 4 0 R >>",
			defaultStream("", content),
		}
		return cyclePDF(append(objs, more...)...)
	}
	annotPage := func(annot string, more ...string) []byte {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [" + annot + "] >>",
		}
		return cyclePDF(append(objs, more...)...)
	}
	tests := []struct {
		name    string
		pdf     []byte
		profile models.PDFAProfile
		rule    Rule
		context string
		message string
	}{
		{
			name:    "fill alpha",
			pdf:     page("", "/ExtGState << /H << /ca 0.5 >> >>", "/H gs"),
			profile: models.PDFA1b,
			rule:    Rule_19005_1_6_4_t06,
			context: "page 1, ExtGState H",
			message: "An ExtGState dictionary contains the ca key (fill alpha) with value 0.5 other than 1.0",
		},
		{
			name:    "blend mode",
			pdf:     page("", "/ExtGState << /GS0 << /BM /Multiply >> >>", "/GS0 gs"),
			profile: models.PDFA1b,
			rule:    Rule_19005_1_6_4_t04,
			context: "page 1, ExtGState GS0",
			message: "An ExtGState dictionary contains the BM key (blend mode) with value Multiply that is neither Normal or Compatible",
		},
		{
			name:    "forbidden annotation type",
			pdf:     annotPage("<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /F 4 >>"),
			profile: models.PDFA1b,
			rule:    Rule_19005_1_6_5_2_t01,
			context: "page 1, annot 0",
			message: "Unknown or not permitted Annotation type FileAttachment",
		},
		{
			name:    "hidden annotation keeps the subtype the message does not state",
			pdf:     annotPage("<< /Type /Annot /Subtype /Text /Rect [0 0 10 10] /F 6 >>"),
			profile: models.PDFA1b,
			rule:    Rule_19005_1_6_5_3_t02,
			context: "page 1, annot 0 (/Text)",
			message: "Annotation flags are either missing or set the annotation to be hidden/invisible or non-printable (F = 6, Print = 1, Hidden = 1, Invisible = 0, NoView = 0)",
		},
		{
			name:    "annotation without flags",
			pdf:     annotPage("<< /Type /Annot /Subtype /Text /Rect [0 0 10 10] >>"),
			profile: models.PDFA2b,
			rule:    Rule_19005_2_6_3_2_t01,
			context: "page 1, annot 0",
			message: "A dictionary of Text annotation does not contain F key",
		},
		{
			name:    "page boundary",
			pdf:     cyclePDF("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 1 1] >>"),
			profile: models.PDFA2b,
			rule:    Rule_19005_2_6_1_13_t11,
			context: "page 1 /MediaBox",
			message: "One of the page boundaries is out of range (valid range: 3 - 14400, height = 1, width = 1)",
		},
		{
			name:    "undefined operator",
			pdf:     page("", "", "lithoOp"),
			profile: models.PDFA2b,
			rule:    Rule_19005_2_6_2_2_t01,
			context: "page 1",
			message: "A content stream contains operator lithoOp not defined in ISO 32000-1",
		},
		{
			name:    "LZW filter",
			pdf:     page("", "", "", defaultStream("/Filter /LZWDecode", "x")),
			profile: models.PDFA1b,
			rule:    Rule_19005_1_6_1_10_t01,
			context: "object 5",
			message: "Unknown or not permitted Stream filter LZWDecode is used",
		},
		{
			name:    "a real past the bound the description states",
			pdf:     page("", "", "40000.5 0 m"),
			profile: models.PDFA1b,
			rule:    Rule_19005_1_6_1_12_t02,
			context: "page 1 (stream content)",
			message: "Real value 40000.5 out of range",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			doc, err := document.NewDocument(ctx, bytes.NewReader(tc.pdf), int64(len(tc.pdf)), nil)
			if err != nil {
				t.Fatalf("NewDocument: %v", err)
			}
			errs, err := ValidatePDFA(ctx, doc, tc.profile)
			if err != nil {
				t.Fatalf("ValidatePDFA: %v", err)
			}
			for _, e := range errs {
				v, ok := e.(Violation)
				if !ok || v.Rule != tc.rule {
					continue
				}
				if got := statedMessage(t, v); got != tc.message {
					t.Errorf("message %q, want %q", got, tc.message)
				}
				if got := v.Structured().Context; got != tc.context {
					t.Errorf("context %q, want %q (Context %q)", got, tc.context, v.Context)
				}
				return
			}
			t.Fatalf("no violation of %v in %v", tc.rule, errs)
		})
	}
}

// TestDocInfoContextSaysNothingMore pins that an Info entry and its XMP
// analogue, which the message names and states both, leave the context
// empty, and that a context quoting a value with an escape keeps it.
func TestDocInfoContextSaysNothingMore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, info, context, message string
	}{
		{
			name:    "Creator",
			info:    "<< /Creator (Acme) >>",
			message: `The value of Creator entry from the document Info dictionary and its matching XMP property "xmp:CreatorTool" are not equivalent (Info /Creator = Acme, XMP xmp:CreatorTool = null)`,
		},
		{
			name:    "a quotation mark the context escapes",
			info:    `<< /Creator (Acme "A") >>`,
			context: `/Creator="Acme \"A\"" vs xmp:CreatorTool=""`,
			message: `The value of Creator entry from the document Info dictionary and its matching XMP property "xmp:CreatorTool" are not equivalent (Info /Creator = Acme "A", XMP xmp:CreatorTool = null)`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, _ := objsDocPDF(t, "<< /Type /Catalog >>", tc.info)
			doc.Index.Trailer["Info"] = ast.PdfIndirectRef{ObjectNum: 2}
			packet := xmpPacket(`<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/"/>`)
			var results []Violation
			xmpCheckDocInfoSync(context.Background(), doc, packet, 1, &results)
			got, ok := messageOf(t, results, Rule_19005_1_6_7_3_t06)
			if !ok {
				t.Fatalf("no Creator violation in %v", results)
			}
			if got != tc.message {
				t.Errorf("message %q, want %q", got, tc.message)
			}
			for _, v := range results {
				if v.Rule == Rule_19005_1_6_7_3_t06 {
					if c := v.Structured().Context; c != tc.context {
						t.Errorf("context %q, want %q", c, tc.context)
					}
				}
			}
		})
	}
}

// TestShownContextKeepsValuesWithoutMessage pins that a located violation
// whose message is empty, a value its message cannot state, shows its whole
// context, and that one with a message shows where alone.
func TestShownContextKeepsValuesWithoutMessage(t *testing.T) {
	t.Parallel()
	v := locatedAt(withValues(failf(Rule_19005_1_6_4_t06, "page 1, ExtGState H, ca=%g", 0.5), unstated{}), "page 1, ExtGState H")[0]
	if got := v.Structured().Context; got != "page 1, ExtGState H, ca=0.5" {
		t.Errorf("no message: context %q, want the whole context", got)
	}
	v = locatedAt(withValues(failf(Rule_19005_1_6_4_t06, "page 1, ExtGState H, ca=%g", 0.5), 0.5), "page 1, ExtGState H")[0]
	if got := v.Structured().Context; got != "page 1, ExtGState H" {
		t.Errorf("message: context %q, want where alone", got)
	}
	if got, want := v.Error(), "clause 6.4 test 6: An ExtGState dictionary contains the ca key (fill alpha) with value 0.5 other than 1.0 [page 1, ExtGState H]"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if v.Context != "page 1, ExtGState H, ca=0.5" {
		t.Errorf("Context %q: remediation reads the whole context", v.Context)
	}
}
