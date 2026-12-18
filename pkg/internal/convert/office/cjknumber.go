package office

import "github.com/gotenberg/litho/pkg/internal/numeral"

// cycle returns the nth of signs, 1-based, "" past them: LibreOffice
// writes the heavenly stems and earthly branches for their first cycle
// alone, decimal digits after it.
func cycle(n int, signs []string) string {
	if n < 1 || n > len(signs) {
		return ""
	}
	return signs[n-1]
}

// koreanNative writes 1 to 99 in native Korean numerals, as LibreOffice
// writes koreanLegal; larger numbers take the Sino-Korean counting
// numerals.
func koreanNative(n int) string {
	if n >= 100 {
		return numeral.KoreanCounting.Count(n)
	}
	nativeOnes := [10]string{"", "하나", "둘", "셋", "넷", "다섯", "여섯", "일곱", "여덟", "아홉"}
	nativeTens := [10]string{"", "열", "스물", "서른", "마흔", "쉰", "예순", "일흔", "여든", "아흔"}
	if n <= 0 {
		return ""
	}
	return nativeTens[n/10] + nativeOnes[n%10]
}

// cjkFormat writes n in the East Asian ST_NumberFormat format (ECMA-376
// Part 1, 17.18.59), and reports whether format is one; "" when the
// format has no form for n, which then prints in decimal digits.
// Each prints as Word prints it.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/cjklist30.docx to cjklist44.docx print
//     their labels in these formats as the probe below does.
//   - litho/docx: numbering-formats prints in Word every one of these
//     formats as the probe at 1 to 3, and chineseCounting at 99 to 101 as
//     九十九, 一○○ and 一○一, where the probe prints 一百 and 一百零一.
//   - probe, docx: ea-numbering prints in Word every one of these
//     formats at 1 to 25, 99, 100, 101, 1000 and 10000 as they write it;
//     the stems and branches stop after 癸 and 亥, decimal digits after.
func cjkFormat(n int, format string) (string, bool) {
	switch format {
	case "chineseCounting", "taiwaneseCounting":
		return chineseCounting(n), true
	case "chineseCountingThousand":
		return numeral.ChineseCountingThousand.Count(n), true
	case "taiwaneseCountingThousand":
		return numeral.TaiwaneseCountingThousand.Count(n), true
	case "japaneseCounting":
		return numeral.JapaneseCounting.Count(n), true
	case "ideographLegalTraditional":
		return numeral.LegalTraditional.Count(n), true
	case "chineseLegalSimplified":
		return numeral.LegalSimplified.Count(n), true
	case "koreanCounting":
		return numeral.KoreanCounting.Count(n), true
	case "koreanDigital":
		return numeral.DigitByDigit(n, numeral.KoreanCounting.Digits), true
	case "koreanDigital2":
		return numeral.DigitByDigit(n, [10]string{"零", "一", "二", "三", "四", "五", "六", "七", "八", "九"}), true
	case "koreanLegal":
		return koreanNative(n), true
	case "ideographTraditional":
		return cycle(n, []string{"甲", "乙", "丙", "丁", "戊", "己", "庚", "辛", "壬", "癸"}), true
	case "ideographZodiac":
		return cycle(n, zodiac), true
	}
	return "", false
}

// zodiac are the earthly branches of ideographZodiac (17.18.59) as Word
// writes them: the eleventh is 戍 (U+620D), where the branch is 戌
// (U+620C).
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/cjklist31.docx, printed by Word, numbers
//     its eleventh item 戍. and the other eleven of the first twelve with
//     the branches.
var zodiac = []string{"子", "丑", "寅", "卯", "辰", "巳", "午", "未", "申", "酉", "戍", "亥"}
