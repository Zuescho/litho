// Package numeral holds the East Asian positional numeral sets the Office
// converters share: the list and field numbering of Word and PowerPoint
// (ECMA-376 Part 1, 17.18.59 ST_NumberFormat) and the [DBNum] number
// formats of Excel.
package numeral

import (
	"slices"
	"strings"
)

// CJK are the characters a positional East Asian number format writes:
// the digits 0 to 9, the units of a group of four digits (ten, hundred,
// thousand), the unit of ten thousand, whether a ten that opens the
// number drops its one, whether every unit of a group does, whether the
// unit of ten thousand does too, and whether a zero inside the number is
// written.
type CJK struct {
	Digits     [10]string
	Units      [3]string
	Myriad     string
	DropOne    bool
	DropAll    bool
	DropMyriad bool
	Zero       bool
}

// The numeral sets of the counting and legal formats of ECMA-376 Part 1,
// 17.18.59 ST_NumberFormat, as Word prints them.
//
// # Corpus evidence
//
//   - probe, docx: ea-numbering prints in Word chineseCountingThousand at
//     100, 101, 1000 and 10000 as 一百, 一百〇一 (U+3007), 一千 and 一万;
//     taiwaneseCountingThousand as 一百, 一百零一, 一千 and 一萬;
//     japaneseCounting as 百, 百一, 千 and 一万; chineseLegalSimplified
//     as 壹佰, 壹佰零壹, 壹仟 and 壹萬; koreanCounting as 백, 백일, 천 and 만;
//     each at 10, 11 and 20 as 十, 十一 and 二十 in its digits and units.
var (
	ChineseCountingThousand = CJK{
		Digits: [10]string{"〇", "一", "二", "三", "四", "五", "六", "七", "八", "九"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "万", DropOne: true, Zero: true,
	}
	TaiwaneseCountingThousand = CJK{
		Digits: [10]string{"零", "一", "二", "三", "四", "五", "六", "七", "八", "九"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "萬", DropOne: true, Zero: true,
	}
	JapaneseCounting = CJK{
		Digits: [10]string{"〇", "一", "二", "三", "四", "五", "六", "七", "八", "九"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "万", DropAll: true,
	}
	LegalTraditional = CJK{
		Digits: [10]string{"零", "壹", "貳", "參", "肆", "伍", "陸", "柒", "捌", "玖"},
		Units:  [3]string{"拾", "佰", "仟"}, Myriad: "萬", Zero: true,
	}
	LegalSimplified = CJK{
		Digits: [10]string{"零", "壹", "贰", "叁", "肆", "伍", "陆", "柒", "捌", "玖"},
		Units:  [3]string{"拾", "佰", "仟"}, Myriad: "萬", Zero: true,
	}
	KoreanCounting = CJK{
		Digits: [10]string{"영", "일", "이", "삼", "사", "오", "육", "칠", "팔", "구"},
		Units:  [3]string{"십", "백", "천"}, Myriad: "만", DropAll: true, DropMyriad: true,
	}
)

// The numeral sets of Excel's [DBNum1] format where Word's counting
// formats write other characters: the Chinese ones keep the one before
// every unit and write zero ○ (U+25CB), the Korean one keeps the one,
// writes no zero inside the number, and writes zero ０ (U+FF10) and six
// 六 (U+F9D1).
var (
	ExcelCountingSimplified = CJK{
		Digits: [10]string{"○", "一", "二", "三", "四", "五", "六", "七", "八", "九"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "万", Zero: true,
	}
	ExcelCountingTraditional = CJK{
		Digits: [10]string{"○", "一", "二", "三", "四", "五", "六", "七", "八", "九"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "萬", Zero: true,
	}
	ExcelCountingKorean = CJK{
		Digits: [10]string{"０", "一", "二", "三", "四", "五", "\uf9d1", "七", "八", "九"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "万",
	}
)

// The numeral sets of Excel's [DBNum2] format where Word's legal formats
// write other characters: the simplified Chinese one writes ten thousand
// 万; the Japanese and Korean ones write no zero inside the number, and
// the Korean one writes zero 零 (U+F9B2), three 參 (U+F96B), six 六
// (U+F9D1) and ten 拾 (U+F973).
var (
	ExcelLegalSimplified = CJK{
		Digits: [10]string{"零", "壹", "贰", "叁", "肆", "伍", "陆", "柒", "捌", "玖"},
		Units:  [3]string{"拾", "佰", "仟"}, Myriad: "万", Zero: true,
	}
	ExcelLegalJapanese = CJK{
		Digits: [10]string{"〇", "壱", "弐", "参", "四", "伍", "六", "七", "八", "九"},
		Units:  [3]string{"拾", "百", "阡"}, Myriad: "萬",
	}
	ExcelLegalKorean = CJK{
		Digits: [10]string{"\uf9b2", "壹", "貳", "\uf96b", "四", "伍", "\uf9d1", "七", "八", "九"},
		Units:  [3]string{"\uf973", "百", "阡"}, Myriad: "萬",
	}
)

// The numeral sets of Excel's [DBNum3] format: full-width digits between
// the counting units. The Japanese and Korean one drops the one before a
// unit and writes no zero inside the number; the Chinese ones keep both.
var (
	FullWidthCounting = CJK{
		Digits: [10]string{"０", "１", "２", "３", "４", "５", "６", "７", "８", "９"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "万", DropAll: true,
	}
	FullWidthSimplified = CJK{
		Digits: [10]string{"０", "１", "２", "３", "４", "５", "６", "７", "８", "９"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "万", Zero: true,
	}
	FullWidthTraditional = CJK{
		Digits: [10]string{"０", "１", "２", "３", "４", "５", "６", "７", "８", "９"},
		Units:  [3]string{"十", "百", "千"}, Myriad: "萬", Zero: true,
	}
)

// Count writes 1 to 99,999,999 in the numeral set c, "" outside: each
// group of four digits with its units, the zeros inside the number as one
// zero character where c writes them, the upper group followed by the
// unit of ten thousand.
func (c CJK) Count(n int) string {
	if n <= 0 || n > 99_999_999 {
		return ""
	}
	var b strings.Builder
	hi, lo := n/10000, n%10000
	if hi > 0 {
		if hi > 1 || !c.DropMyriad {
			c.group(&b, hi, true)
		}
		b.WriteString(c.Myriad)
		if lo > 0 && lo < 1000 && c.Zero {
			b.WriteString(c.Digits[0])
		}
	}
	if lo > 0 {
		c.group(&b, lo, hi == 0)
	}
	return b.String()
}

// group writes 1 to 9999 to b; first reports the number's leading group,
// whose ten drops its one where c drops it.
func (c CJK) group(b *strings.Builder, n int, first bool) {
	ds := [4]int{n / 1000, n / 100 % 10, n / 10 % 10, n % 10}
	written, gap := false, false
	for i, d := range ds {
		if d == 0 {
			gap = gap || written
			continue
		}
		if gap && c.Zero {
			b.WriteString(c.Digits[0])
		}
		gap = false
		unit := 3 - i
		drop := d == 1 && unit > 0 && (c.DropAll || c.DropOne && unit == 1 && first && !written)
		if !drop {
			b.WriteString(c.Digits[d])
		}
		if unit > 0 {
			b.WriteString(c.Units[unit-1])
		}
		written = true
	}
}

// DigitByDigit writes n's decimal digits each as its character in
// digits, "" for n below 1.
func DigitByDigit(n int, digits [10]string) string {
	if n <= 0 {
		return ""
	}
	var out []string
	for ; n > 0; n /= 10 {
		out = append(out, digits[n%10])
	}
	var b strings.Builder
	for _, o := range slices.Backward(out) {
		b.WriteString(o)
	}
	return b.String()
}
