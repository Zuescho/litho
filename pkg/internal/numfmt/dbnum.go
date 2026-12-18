package numfmt

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/numeral"
)

// dbnumSystem is the numerals Excel writes a General number in under a
// [DBNumN] tag: the set its whole part is counted in and its decimals
// written digit by digit, and zero, the sign of zero, "" where no
// reference shows it.
type dbnumSystem struct {
	set  numeral.CJK
	zero string
}

// excelDBNum returns the numerals of [DBNum level] in the locale of
// Windows identifier lcid, false for a pair no reference prints: those
// keep their decimal digits.
//
// # Corpus evidence
//
//   - litho/xlsx: numfmt_custom prints 1234.5, -1234.5 and 0 in
//     [DBNum1][$-804]General as 一千二百三十四.五, -一千二百三十四.五 and ○
//     (U+25CB); in [DBNum2][$-804]General as 壹仟贰佰叁拾肆.伍,
//     -壹仟贰佰叁拾肆.伍 and 零; in [DBNum3][$-411]General as 千２百３十４.５,
//     -千２百３十４.５ and ０.
//   - litho/xlsx: intl_cjk prints 12345 in [DBNum1][$-411]General as
//     一万二千三百四十五.
//   - poi/xlsx: 49273.xlsx prints 12323 in [DBNum1][$-804]General as
//     一万二千三百二十三.
func excelDBNum(level uint8, lcid uint16) (dbnumSystem, bool) {
	switch {
	case level == 1 && lcid == 0x0804:
		return dbnumSystem{numeral.ChineseCountingThousand, "○"}, true
	case level == 1 && lcid == 0x0411:
		return dbnumSystem{numeral.JapaneseCounting, ""}, true
	case level == 2 && lcid == 0x0804:
		return dbnumSystem{numeral.LegalSimplified, "零"}, true
	case level == 3 && lcid == 0x0411:
		return dbnumSystem{numeral.FullWidthCounting, "０"}, true
	}
	return dbnumSystem{}, false
}

// dbnumGeneral writes g, a General number of Excel's without its sign and
// with "." for its decimal point, in the numerals of the section's
// [DBNum] tag: its whole part counted, its decimals digit by digit. g is
// returned as it is when the section has no such numerals, and when g is
// in scientific notation or its whole part past what the set counts.
func (s *section) dbnumGeneral(g string) string {
	if s.dbnum == 0 || s.loc == nil {
		return g
	}
	sys, ok := excelDBNum(s.dbnum, s.loc.lcid)
	if !ok {
		return g
	}
	ip, fp, _ := strings.Cut(g, ".")
	if !allDigits(ip) || !allDigits(fp) || len(ip) > 8 {
		return g
	}
	n := 0
	for i := range len(ip) {
		n = n*10 + int(ip[i]-'0')
	}
	var b strings.Builder
	switch {
	case n > 0:
		b.WriteString(sys.set.Count(n))
	case sys.zero != "":
		b.WriteString(sys.zero)
	default:
		b.WriteString(ip)
	}
	if len(fp) > 0 {
		b.WriteByte('.')
		for i := range len(fp) {
			if fp[i] == '0' && sys.zero != "" {
				b.WriteString(sys.zero)
				continue
			}
			b.WriteString(sys.set.Digits[fp[i]-'0'])
		}
	}
	return b.String()
}

// allDigits reports a string of ASCII digits alone, "" included.
func allDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
