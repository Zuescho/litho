package office

import "strconv"

// Autonumber writes n in the numeral system of the DrawingML automatic
// numbering schemes whose names start with system (ECMA-376 Part 1,
// 21.1.10.62 ST_TextAutonumberScheme: "ea1Chs" for ea1ChsPeriod and
// ea1ChsPlain), as PowerPoint prints it, without the scheme's
// punctuation. It reports whether PowerPoint's print settles n's form:
// false for a system it does not hold, "" then, and for a number whose
// form rests on no print, written as the system's rule goes on.
//
// The East Asian systems, whose forms past 9 the clause names as types
// it does not define ("TypeA", "TypeC"):
//
//   - ea1Chs: Word's chineseCounting (17.18.59), 十 for the tens below
//     100, from 100 each decimal digit as its ideograph, ○ (U+25CB) for
//     zero;
//   - ea1Cht: 10 to 19 as 十 and the ones, else each decimal digit as its
//     ideograph ([traditionalChineseAutonumber]);
//   - ea1JpnKor and ea1JpnChs: each decimal digit as its ideograph, ○ for
//     zero, Word's taiwaneseDigital;
//   - circleNumDb: the circled numbers ① to ⑳ (U+2460), decimal digits
//     from 21, as Word's decimalEnclosedCircle, where the clause shows ①
//     to ⑩ alone.
//
// # Corpus evidence
//
//   - probe, pptx: ea-numbering prints in PowerPoint ea1ChsPlain at 10,
//     11, 20, 21, 99, 100, 101, 1000 and 10000 as 十, 十一, 二十, 二十一,
//     九十九, 一○○, 一○一, 一○○○ and 一○○○○; ea1ChtPlain as 十, 十一,
//     二○, 二一, 九九, 一○○, 一○一, 一○○○ and 一○○○○; ea1JpnKorPlain and
//     ea1JpnChsDbPeriod as 一○, 一一, 二○, 二一, 九九, 一○○, 一○一, 一○○○
//     and 一○○○○; each at 1 to 9 as 一 to 九.
//   - probe, pptx: ea-numbering prints in PowerPoint circleNumDbPlain at 1
//     to 20 as ① to ⑳, at 21 to 25, 99, 100, 101, 1000 and 10000 in
//     decimal digits.
func Autonumber(n int, system string) (string, bool) {
	if n < 1 {
		return "", false
	}
	switch system {
	case "ea1Chs":
		return chineseCounting(n), true
	case "ea1Cht":
		return traditionalChineseAutonumber(n), true
	case "ea1JpnKor", "ea1JpnChs":
		return digitByDigit(n, ideographDigits('○')), true
	case "circleNumDb":
		if n <= 20 {
			return enclosed(n, 0x2460), true
		}
		return strconv.Itoa(n), true
	}
	return "", false
}

// traditionalChineseAutonumber writes n >= 1 in ea1Cht: 10 to 19 as 十
// and the ones, other numbers each decimal digit as its ideograph, ○
// (U+25CB) for zero.
func traditionalChineseAutonumber(n int) string {
	digits := ideographDigits('○')
	if n > 10 && n < 20 {
		return "十" + digits[n-10]
	}
	if n == 10 {
		return "十"
	}
	return digitByDigit(n, digits)
}
