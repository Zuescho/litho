package office

import (
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/numeral"
)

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
// The alphabetic systems write the nth letter of their alphabet, then,
// past its end, the letter once more for each pass through it
// ([powerPointLetters]): arabic1 Word's arabicAlpha, arabic2 Word's
// arabicAbjad with its last two letters swapped, thaiAlpha Word's
// thaiLetters, hindiAlpha the sixteen Devanagari vowels अ to औ, without
// Word's अं and अः, hindiAlpha1 the consonants क to ह without the nukta
// letters ऩ, ऱ and ऴ, which Word's set holds. hebrew2 writes the nth of the 22 letters after one ת for
// each pass, where Word's hebrew2 writes the ת after the letter. The
// clause leaves them open past the alphabet's end.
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
//   - probe, pptx: ea-numbering prints in PowerPoint thaiAlphaPeriod,
//     arabic1Minus and arabic2Minus at 1 to 25 as the first 25 letters of
//     Word's sets, at 99 as ดดด, ضضضض and سسسس; hindiAlphaPeriod at 17,
//     18 and 99 as अअ, आआ and इइइइइइइ; hindiAlpha1Period at 21 and 99 as प
//     and शशश; hebrew2Minus at 23, 24 and 99 as תא, תב and תתתתכ.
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
		return numeral.DigitByDigit(n, ideographDigits('○')), true
	case "arabic1", "arabic2", "hebrew2", "thaiAlpha", "hindiAlpha", "hindiAlpha1":
		return powerPointLetters(n, system), n <= lettersPrinted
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
	return numeral.DigitByDigit(n, digits)
}

// lettersPrinted is the largest number PowerPoint's print shows in every
// alphabetic system but 1000 and 10000, which take the wrap of
// [powerPointLetters]: past it the wrap rests on those two numbers alone.
const lettersPrinted = 101

// powerPointLetters writes n >= 1 in the alphabetic system of
// [Autonumber]: the letter (n-1) mod L of its alphabet of L letters,
// (n-1)/L + 1 times, hebrew2's ת (n-1)/L times before the letter.
// PowerPoint first takes n past 780, for Thai and Devanagari, or 392,
// for Arabic and Hebrew, back to the start, as its print of 1000 and
// 10000 shows: 1000 as the 220th and 216th label, 10000 as the 640th and
// 200th. 780 is also the last number Word writes in letters (30 times z).
//
// # Corpus evidence
//
//   - probe, pptx: ea-numbering prints in PowerPoint thaiAlphaPeriod at
//     1000 and 10000 as ฒฒฒฒฒฒ and 16 times ผ, hindiAlphaPeriod as 14
//     times ऐ and 40 times औ, hindiAlpha1Period as 7 times त and 19 times
//     ल; arabic1Minus as 8 times ف and 8 times ث, arabic2Minus as 8 times
//     ر and 8 times د, hebrew2Minus as 9 times ת and צ, 9 times ת and ב.
func powerPointLetters(n int, system string) string {
	set, wrap := repeatingSets["thaiLetters"], 780
	switch system {
	case "arabic1":
		set, wrap = repeatingSets["arabicAlpha"], 392
	case "arabic2":
		set, wrap = powerPointAbjad, 392
	case "hebrew2":
		set, wrap = hebrewLetters, 392
	case "hindiAlpha":
		set = powerPointHindiVowels
	case "hindiAlpha1":
		set = powerPointHindiConsonants
	}
	n = (n-1)%wrap + 1
	letter, passes := set[(n-1)%len(set)], (n-1)/len(set)
	if system == "hebrew2" {
		return strings.Repeat("ת", passes) + letter
	}
	return strings.Repeat(letter, passes+1)
}

// The Devanagari alphabets of hindiAlpha and hindiAlpha1, and the abjad
// order of arabic2, as PowerPoint prints them: the abjad ends غ ظ, where
// Word's arabicAbjad ends ظ غ.
//
// # Corpus evidence
//
//   - probe, pptx: ea-alpha-wrap prints in PowerPoint arabic2Minus at 390,
//     391 and 392 as 14 times ض, غ and ظ, and the same at 782 to 784 and
//     1174 to 1176; hindiAlpha1Period at 25 to 35 as म य र ल ळ व श ष स ह
//     कक.
var (
	powerPointHindiVowels     = runeRange(0x0905, 0x0914)
	powerPointHindiConsonants = slices.DeleteFunc(runeRange(0x0915, 0x0939), func(s string) bool { return s == "ऩ" || s == "ऱ" || s == "ऴ" })
	powerPointAbjad           = runes(0x0623, 0x0628, 0x062C, 0x062F, 0x0647, 0x0648, 0x0632, 0x062D, 0x0637, 0x064A, 0x0643, 0x0644, 0x0645, 0x0646, 0x0633, 0x0639, 0x0641, 0x0635, 0x0642, 0x0631, 0x0634, 0x062A, 0x062B, 0x062E, 0x0630, 0x0636, 0x063A, 0x0638)
)
