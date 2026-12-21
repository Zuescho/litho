package numfmt

import (
	"strings"
	"unicode/utf8"
)

// excelDigitZero returns the zero of the native digits Excel writes a
// section in when its locale tag's number system, the highest byte of
// [$-NNCCLLLL], is system, 0 for the Western digits and for a system no
// reference prints.
//
// # Corpus evidence
//
//   - litho/xlsx: numfmt_custom prints 1234.5, -1234.5 and 0 in
//     [$-2000000]0 as ١٢٣٥, -١٢٣٥ and ٠ (Arabic-Indic, 02).
//   - litho/xlsx: intl_scripts prints [$-4000439]#,##,##0.00 in Devanagari
//     digits (04), १,२३४,५६७.८९, and [$-D07041E]d mmmm yyyy in Thai ones
//     (0D), ๙ พฤศจิกายน ๒๕๖๙.
func excelDigitZero(system uint64) rune {
	switch system {
	case 0x02:
		return '٠'
	case 0x04:
		return '०'
	case 0x0D:
		return '๐'
	}
	return 0
}

// calcNatNumZero returns the zero of the digits Calc writes a section of
// [NatNum level] in, in the locale of Windows identifier lcid; 0 for the
// Western digits and for a pair no reference prints.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/bug-fixes.ods prints 1 in a style of two decimals
//     whose transliteration-format is ๑ in th-TH as ๑.๐๐.
func calcNatNumZero(level uint8, lcid uint16) rune {
	if level == 1 && lcid == 0x041E {
		return '๐'
	}
	return 0
}

// nativeDigits writes r's ASCII digits as the digits from zero, moving
// its fill and blanks with the bytes they gain.
func (r *Result) nativeDigits(zero rune) {
	if zero == 0 || strings.IndexFunc(r.Text, isASCIIDigit) < 0 {
		return
	}
	extra := utf8.RuneLen(zero) - 1
	at := func(off int) int {
		n := 0
		for i := 0; i < off && i < len(r.Text); i++ {
			if isASCIIDigit(rune(r.Text[i])) {
				n++
			}
		}
		return off + n*extra
	}
	if r.Fill != 0 {
		r.FillAt = at(r.FillAt)
	}
	for i := range r.Blanks {
		r.Blanks[i].Start, r.Blanks[i].End = at(r.Blanks[i].Start), at(r.Blanks[i].End)
	}
	var b strings.Builder
	b.Grow(len(r.Text) + extra*len(r.Text)) // fits int: extra <= 2; r.Text is one number formatted by a code <= 1024 bytes
	for _, c := range r.Text {
		if isASCIIDigit(c) {
			b.WriteRune(zero + c - '0')
			continue
		}
		b.WriteRune(c)
	}
	r.Text = b.String()
}

// isASCIIDigit reports 0 to 9.
func isASCIIDigit(c rune) bool {
	return c >= '0' && c <= '9'
}
