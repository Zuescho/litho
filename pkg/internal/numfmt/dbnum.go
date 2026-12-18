package numfmt

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/numeral"
)

// excelDBNum returns the numeral set Excel writes a General number in
// under [DBNum level] in the locale of Windows identifier lcid, false for
// a pair that keeps its decimal digits.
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
//   - probe, xlsx: x79-dbnum prints 0, 10, 11, 101, 10000, 0.5 and 1234.56
//     in [DBNum1][$-804]General as ○, 一十, 一十一, 一百○一, 一万, ○.五 and
//     一千二百三十四.五六; under [$-404] as ○, 一十, 一十一, 一百○一, 一萬,
//     ○.五 and 一千二百三十四.五六; under [$-411] as 〇 (U+3007), 十, 十一,
//     百一, 一万, 〇.五 and 千二百三十四.五六; under [$-412] as ０, 一十,
//     一十一, 一百一, 一万, ０.五 and 一千二百三十四.五六 (六 U+F9D1); with
//     no locale tag, and in [DBNum4] under each, in decimal digits.
//   - probe, xlsx: x79-dbnum prints 0, 10, 101, 10000, 12345 and 1234.56
//     in [DBNum2][$-804]General as 零, 壹拾, 壹佰零壹, 壹万, 壹万贰仟叁佰肆拾伍
//     and 壹仟贰佰叁拾肆.伍陆; under [$-404] as 零, 壹拾, 壹佰零壹, 壹萬,
//     壹萬貳仟參佰肆拾伍 and 壹仟貳佰參拾肆.伍陸; under [$-411] as 〇, 壱拾,
//     壱百壱, 壱萬, 壱萬弐阡参百四拾伍 and 壱阡弐百参拾四.伍六; under
//     [$-412] as 零, 壹拾, 壹百壹, 壹萬, 壹萬貳阡參百四拾伍 and 壹阡貳百參拾四.伍六
//     (零 U+F9B2, 參 U+F96B, 六 U+F9D1, 拾 U+F973).
//   - probe, xlsx: x79-dbnum prints 10, 101, 1000, 10000 and 0.5 in
//     [DBNum3][$-804]General as １十, １百０１, １千, １万 and ０.５; under
//     [$-404] as １十, １百０１, １千, １萬 and ０.５; under [$-411] and
//     [$-412] as 十, 百１, 千, １万 and ０.５.
func excelDBNum(level uint8, lcid uint16) (numeral.CJK, bool) {
	switch {
	case level == 1 && lcid == 0x0804:
		return numeral.ExcelCountingSimplified, true
	case level == 1 && lcid == 0x0404:
		return numeral.ExcelCountingTraditional, true
	case level == 1 && lcid == 0x0411:
		return numeral.JapaneseCounting, true
	case level == 1 && lcid == 0x0412:
		return numeral.ExcelCountingKorean, true
	case level == 2 && lcid == 0x0804:
		return numeral.ExcelLegalSimplified, true
	case level == 2 && lcid == 0x0404:
		return numeral.LegalTraditional, true
	case level == 2 && lcid == 0x0411:
		return numeral.ExcelLegalJapanese, true
	case level == 2 && lcid == 0x0412:
		return numeral.ExcelLegalKorean, true
	case level == 3 && lcid == 0x0804:
		return numeral.FullWidthSimplified, true
	case level == 3 && lcid == 0x0404:
		return numeral.FullWidthTraditional, true
	case level == 3 && (lcid == 0x0411 || lcid == 0x0412):
		return numeral.FullWidthCounting, true
	}
	return numeral.CJK{}, false
}

// dbnumGeneral writes g, a General number of Excel's without its sign and
// with "." for its decimal point, in the numerals of the section's
// [DBNum] tag: its whole part counted, zero as the set's zero, its
// decimals digit by digit. g is returned as it is when the section has no
// such numerals, and when g is in scientific notation or its whole part
// past what the set counts.
func (s *section) dbnumGeneral(g string) string {
	if s.dbnum == 0 || s.loc == nil {
		return g
	}
	set, ok := excelDBNum(s.dbnum, s.loc.lcid)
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
	if n > 0 {
		b.WriteString(set.Count(n))
	} else {
		b.WriteString(set.Digits[0])
	}
	if len(fp) > 0 {
		b.WriteByte('.')
		for i := range len(fp) {
			b.WriteString(set.Digits[fp[i]-'0'])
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
