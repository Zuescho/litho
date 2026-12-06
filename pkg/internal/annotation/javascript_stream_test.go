package annotation

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// scriptDoc builds a one-page document from its objects, numbered from 1,
// whose object 1 is the catalog and object 3 the page; objects hold raw
// bytes, so a stream's data is written as given. A text bound of 64 KiB
// applies when bounded is set.
func scriptDoc(t *testing.T, bounded bool, objs ...[]byte) *document.Document {
	t.Helper()

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", i+1)
		buf.Write(o)
		buf.WriteString("\nendobj\n")
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	var opts []document.Option
	if bounded {
		opts = append(opts, document.WithLimits(models.Limits{MaxStreamBytes: formTextBudget}))
	}
	data := buf.Bytes()
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil, opts...)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// streamObject writes data as a stream object, compressed when flate is set.
func streamObject(t *testing.T, data []byte, flate bool) []byte {
	t.Helper()

	filter := ""
	if flate {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		data, filter = z.Bytes(), " /Filter /FlateDecode"
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "<< /Length %d%s >>\nstream\n", len(data), filter)
	b.Write(data)
	b.WriteString("\nendstream")
	return b.Bytes()
}

// hexString writes data as a PDF hexadecimal string (ISO 32000-1, 7.3.4.3).
func hexString(data []byte) []byte {
	return fmt.Appendf(nil, "<%X>", data)
}

// utf16BE encodes s as UTF-16BE behind its byte order mark (ISO 32000-1,
// 7.9.2.2).
func utf16BE(s string) []byte {
	out := []byte{0xFE, 0xFF}
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u>>8), byte(u))
	}
	return out
}

// utf8BOM encodes s as UTF-8 behind its byte order mark (ISO 32000-2,
// 7.9.2.2.1).
func utf8BOM(s string) []byte {
	return append([]byte{0xEF, 0xBB, 0xBF}, s...)
}

// pdfDoc encodes s in PDFDocEncoding (ISO 32000-1, Annex D, Table D.2) for
// the characters the tests below use; every other character is ASCII.
func pdfDoc(t *testing.T, s string) []byte {
	t.Helper()

	var out []byte
	for _, r := range s {
		switch r {
		case '€':
			out = append(out, 0xA0)
		case '•':
			out = append(out, 0x80)
		case 'ß':
			out = append(out, 0xDF)
		default:
			if r > 0x7F {
				t.Fatalf("pdfDoc: no byte for %q", r)
			}
			out = append(out, byte(r))
		}
	}
	return out
}

// scriptEncodings are the forms ISO 32000-1, 12.6.4.16, Table 217 lets a
// JavaScript action's /JS take, a text string or a text stream, each in the
// encodings of a text string (7.9.2.2 and 7.9.3). PDFDocEncoding writes the
// euro sign 0xA0 and the bullet 0x80, which Latin-1 reads as a no-break
// space and a control character.
func scriptEncodings(t *testing.T) map[string]func(string) []byte {
	return map[string]func(string) []byte{
		"string, PDFDocEncoding":             func(s string) []byte { return hexString(pdfDoc(t, s)) },
		"string, UTF-16BE":                   func(s string) []byte { return hexString(utf16BE(s)) },
		"string, UTF-8":                      func(s string) []byte { return hexString(utf8BOM(s)) },
		"stream, PDFDocEncoding":             func(s string) []byte { return streamObject(t, pdfDoc(t, s), false) },
		"stream, PDFDocEncoding, compressed": func(s string) []byte { return streamObject(t, pdfDoc(t, s), true) },
		"stream, UTF-16BE":                   func(s string) []byte { return streamObject(t, utf16BE(s), false) },
		"stream, UTF-8":                      func(s string) []byte { return streamObject(t, utf8BOM(s), false) },
	}
}

// fieldStraße is a text field named "Straße" in PDFDocEncoding, storing 12.
var fieldStraße = []byte("<< /Type /Annot /Subtype /Widget /FT /Tx /T <53747261DF65> /V (12) /Rect [0 0 10 10] >>")

// TestActionScriptDecodesEveryEncoding pins that a calculate script reads the
// same as a text string and as a text stream, in each encoding of a text
// string: the field it names by a name outside ASCII is found and the
// characters it writes are kept. A stream was read as its raw bytes, which
// a script parser refuses as UTF-8 and a UTF-16 one reads as garbage.
func TestActionScriptDecodesEveryEncoding(t *testing.T) {
	t.Parallel()

	const script = `event.value = this.getField("Straße").value + " €•";`
	const want = "12 €•"
	for name, encode := range scriptEncodings(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			doc := scriptDoc(t, false,
				[]byte("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R] >> >>"),
				[]byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
				[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R 5 0 R] >>"),
				fieldStraße,
				[]byte("<< /Type /Annot /Subtype /Widget /FT /Tx /T (total) /V (kept) /Rect [0 20 10 30] /AA << /C 6 0 R >> >>"),
				[]byte("<< /S /JavaScript /JS 7 0 R >>"),
				encode(script),
			)
			f := formFields(t, doc)["total"]
			if f.Value != want || f.CalculationError != "" {
				t.Errorf("total = %q (%q), want %q", f.Value, f.CalculationError, want)
			}
		})
	}
}

// TestDocumentScriptDecodesEveryEncoding pins that a document-level script of
// the /Names /JavaScript tree reads as a text string or a text stream in each
// encoding: the function it defines, which writes characters outside ASCII,
// is there for the field script that calls it.
func TestDocumentScriptDecodesEveryEncoding(t *testing.T) {
	t.Parallel()

	const script = `function priced(v) { return v + " €•"; }`
	const want = "12 €•"
	for name, encode := range scriptEncodings(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			doc := scriptDoc(t, false,
				[]byte("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R] >> /Names << /JavaScript << /Names [(init) 6 0 R] >> >> >>"),
				[]byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
				[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R 5 0 R] >>"),
				fieldStraße,
				[]byte(`<< /Type /Annot /Subtype /Widget /FT /Tx /T (total) /V (kept) /Rect [0 20 10 30] /AA << /C << /S /JavaScript /JS (event.value = priced\(this.getField\("Stra\337e"\).value\);) >> >> >>`),
				[]byte("<< /S /JavaScript /JS 7 0 R >>"),
				encode(script),
			)
			f := formFields(t, doc)["total"]
			if f.Value != want || f.CalculationError != "" {
				t.Errorf("total = %q (%q), want %q", f.Value, f.CalculationError, want)
			}
		})
	}
}

// TestActionScriptCountsItsDecodedText pins that a calculate script held in a
// stream counts its text as decoded against the walk's text bound, not its
// stream's bytes. A PDFDocEncoding stream of 30,000 euro signs is 90,000
// bytes of text and passes a bound of 64 KiB: the listing fails with
// fieldname.ErrFormTooLarge. A UTF-16BE stream of 100,000 bytes is 50,000
// bytes of text: it fits, computes, and the walk goes on.
func TestActionScriptCountsItsDecodedText(t *testing.T) {
	t.Parallel()

	const set = `event.value = "computed"; //`
	cases := []struct {
		name     string
		script   []byte
		tooLarge bool
	}{
		{"PDFDocEncoding grows", pdfDoc(t, set+strings.Repeat("€", 30000)), true},
		{"UTF-16BE halves", utf16BE(set + strings.Repeat("x", 49999-len(set))), false},
	}
	bound := limits.MaxFormTextBytes(models.Limits{MaxStreamBytes: formTextBudget})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			doc := scriptDoc(t, true,
				[]byte("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R 8 0 R] >> >>"),
				[]byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
				[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"),
				[]byte("<< /FT /Tx /T (first) /V (1) >>"),
				[]byte("<< /FT /Tx /T (second) /V (2) /AA << /C 6 0 R >> >>"),
				[]byte("<< /S /JavaScript /JS 7 0 R >>"),
				streamObject(t, tc.script, false),
				[]byte("<< /FT /Tx /T (third) /V (3) >>"),
			)
			if tc.tooLarge {
				fields, err := ExtractFormFields(context.Background(), doc)
				if !errors.Is(err, fieldname.ErrFormTooLarge) || fields != nil {
					t.Errorf("ExtractFormFields under a text bound of %d bytes = %d fields, %v; want none and ErrFormTooLarge", bound, len(fields), err)
				}
				return
			}
			f := formFields(t, doc)
			if got := f["second"].Value; got != "computed" {
				t.Errorf("second = %q under a text bound of %d bytes, want %q", got, bound, "computed")
			}
			if _, got := f["third"]; !got {
				t.Errorf("third is not listed under a text bound of %d bytes", bound)
			}
		})
	}
}
