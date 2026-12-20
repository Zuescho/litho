package document

import (
	"testing"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// tableD2 returns PDFDocEncoding as ISO 32000-1 Table D.2 (and ISO 32000-2,
// which marks 0xAD undefined) defines it: the rune of each byte, with false
// for a byte the table leaves undefined. It is written out here, apart from
// the decoder's own map, so the two can be checked against each other.
func tableD2() (table [256]rune, defined [256]bool) {
	set := func(b byte, r rune) { table[b], defined[b] = r, true }
	for _, b := range []byte{'\t', '\n', '\f', '\r'} {
		set(b, rune(b))
	}
	for i, r := range []rune{0x02D8, 0x02C7, 0x02C6, 0x02D9, 0x02DD, 0x02DB, 0x02DA, 0x02DC} {
		set(byte(0x18+i), r)
	}
	for b := 0x20; b <= 0x7E; b++ {
		set(byte(b), rune(b))
	}
	for i, r := range []rune{
		0x2022, 0x2020, 0x2021, 0x2026, 0x2014, 0x2013, 0x0192, 0x2044,
		0x2039, 0x203A, 0x2212, 0x2030, 0x201E, 0x201C, 0x201D, 0x2018,
		0x2019, 0x201A, 0x2122, 0xFB01, 0xFB02, 0x0141, 0x0152, 0x0160,
		0x0178, 0x017D, 0x0131, 0x0142, 0x0153, 0x0161, 0x017E,
	} {
		set(byte(0x80+i), r)
	}
	set(0xA0, 0x20AC)
	for b := 0xA1; b <= 0xFF; b++ {
		if b != 0xAD {
			set(byte(b), rune(b))
		}
	}
	return table, defined
}

// TestPDFDocEncoding_DecodesEveryByteAsTableD2 pins the decoder against Table
// D.2 for every byte: a defined byte reads as its rune, an undefined one
// (0x00-0x08, 0x0B, 0x0E-0x17, 0x7F, 0x9F) is dropped. 0xAD is the one
// exception, read as U+00AD SOFT HYPHEN as veraPDF reads it (see
// [pdfDocEncodingUndefined]). Each byte sits between ASCII letters, so no
// UTF-8 reading of the string applies.
func TestPDFDocEncoding_DecodesEveryByteAsTableD2(t *testing.T) {
	table, defined := tableD2()
	for b := range 256 {
		want := "az"
		switch {
		case b == 0xAD:
			want = "a\u00adz"
		case defined[b]:
			want = "a" + string(table[b]) + "z"
		}
		if got := DecodePdfString(ast.PdfString([]byte{'a', byte(b), 'z'})); got != want {
			t.Errorf("byte %#02x read as %q, want %q", b, got, want)
		}
	}
}

// TestPDFDocEncoding_EncodesOnlyTableD2Slots pins the encoder against Table
// D.2 for every rune of the BMP and a few beyond: a rune the encoder writes as
// one byte must own that byte in the table, a rune the table holds must be
// written as its byte, and every rune, whichever form it takes, must read
// back as itself.
func TestPDFDocEncoding_EncodesOnlyTableD2Slots(t *testing.T) {
	table, defined := tableD2()
	slot := make(map[rune]byte, 256)
	for b := range 256 {
		if defined[b] {
			slot[table[b]] = byte(b)
		}
	}
	runes := []rune{0x1F600, 0x10FFFF}
	for r := rune(0); r <= 0xFFFF; r++ {
		if utf8.ValidRune(r) {
			runes = append(runes, r)
		}
	}
	for _, r := range runes {
		b, ok := pdfDocByte(r)
		want, has := slot[r]
		switch {
		case ok && !has:
			t.Errorf("rune %U written as byte %#02x, which Table D.2 does not give it", r, b)
		case !ok && has:
			t.Errorf("rune %U reported unrepresentable, Table D.2 puts it at %#02x", r, want)
		case ok && b != want:
			t.Errorf("rune %U written as %#02x, Table D.2 puts it at %#02x", r, b, want)
		}
		s := "a" + string(r) + "z"
		if got := DecodePdfString(EncodePdfString(s)); got != s {
			t.Errorf("rune %U round trip gave %q", r, got)
		}
	}
}
