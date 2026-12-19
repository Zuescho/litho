package office

import (
	"strings"
	"testing"
)

// printedAt are the numbers of the ea-numbering probes, which PowerPoint
// and Word printed in each system.
var printedAt = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 99, 100, 101, 1000, 10000}

// TestAutonumber_AsPowerPointPrints checks each system against
// PowerPoint's print of the ea-numbering probe, label by label, each
// settled but an alphabet's past [lettersPrinted].
func TestAutonumber_AsPowerPointPrints(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ system, want string }{
		{"ea1Chs", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二十 二十一 二十二 二十三 二十四 二十五 九十九 一○○ 一○一 一○○○ 一○○○○"},
		{"ea1Cht", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二○ 二一 二二 二三 二四 二五 九九 一○○ 一○一 一○○○ 一○○○○"},
		{"ea1JpnKor", "一 二 三 四 五 六 七 八 九 一○ 一一 一二 一三 一四 一五 一六 一七 一八 一九 二○ 二一 二二 二三 二四 二五 九九 一○○ 一○一 一○○○ 一○○○○"},
		{"circleNumDb", "① ② ③ ④ ⑤ ⑥ ⑦ ⑧ ⑨ ⑩ ⑪ ⑫ ⑬ ⑭ ⑮ ⑯ ⑰ ⑱ ⑲ ⑳ 21 22 23 24 25 99 100 101 1000 10000"},
		{"thaiAlpha", "ก ข ค ง จ ฉ ช ซ ฌ ญ ฎ ฏ ฐ ฑ ฒ ณ ด ต ถ ท ธ น บ ป ผ ดดด ตตต ถถถ ฒฒฒฒฒฒ ผผผผผผผผผผผผผผผผ"},
		{"hindiAlpha", "अ आ इ ई उ ऊ ऋ ऌ ऍ ऎ ए ऐ ऑ ऒ ओ औ अअ आआ इइ ईई उउ ऊऊ ऋऋ ऌऌ ऍऍ इइइइइइइ ईईईईईईई उउउउउउउ ऐऐऐऐऐऐऐऐऐऐऐऐऐऐ औऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔऔ"},
		{"hindiAlpha1", "क ख ग घ ङ च छ ज झ ञ ट ठ ड ढ ण त थ द ध न प फ ब भ म शशश षषष ससस ततततततत ललललललललललललललललललल"},
		{"arabic1", "أ ب ت ث ج ح خ د ذ ر ز س ش ص ض ط ظ ع غ ف ق ك ل م ن ضضضض طططط ظظظظ فففففففف ثثثثثثثث"},
		{"arabic2", "أ ب ج د ه و ز ح ط ي ك ل م ن س ع ف ص ق ر ش ت ث خ ذ سسسس عععع فففف رررررررر دددددددد"},
		{"hebrew2", "א ב ג ד ה ו ז ח ט י כ ל מ נ ס ע פ צ ק ר ש ת תא תב תג תתתתכ תתתתל תתתתמ תתתתתתתתתצ תתתתתתתתתב"},
		{"ea1JpnChs", "一 二 三 四 五 六 七 八 九 一○ 一一 一二 一三 一四 一五 一六 一七 一八 一九 二○ 二一 二二 二三 二四 二五 九九 一○○ 一○一 一○○○ 一○○○○"},
	} {
		got := make([]string, 0, len(printedAt))
		for _, n := range printedAt {
			s, ok := Autonumber(n, tc.system)
			if !ok && n <= lettersPrinted {
				s = "?" + s
			}
			got = append(got, s)
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.system, g, tc.want)
		}
	}
	if s, ok := Autonumber(1, "alphaLc"); ok || s != "" {
		t.Errorf("alphaLc = %q, %v; want no system", s, ok)
	}
}

// TestAutonumber_PowerPointAlphabetEnds checks the last letters of the
// alphabets and their wrap against PowerPoint's print of the ea-alpha-wrap
// probe.
func TestAutonumber_PowerPointAlphabetEnds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		system string
		from   int
		want   string
	}{
		{"arabic2", 390, "ضضضضضضضضضضضضضض غغغغغغغغغغغغغغ ظظظظظظظظظظظظظظ أ"},
		{"arabic2", 1174, "ضضضضضضضضضضضضضض غغغغغغغغغغغغغغ ظظظظظظظظظظظظظظ أ"},
		{"hindiAlpha1", 28, "ल ळ व श ष स ह कक"},
		{"thaiAlpha", 780, "กกกกกกกกกกกกกกกกกกกก ก ข ค"},
	} {
		n := len(strings.Fields(tc.want))
		got := make([]string, 0, n)
		for i := range n {
			s, _ := Autonumber(tc.from+i, tc.system)
			got = append(got, s)
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%s from %d:\n got %s\nwant %s", tc.system, tc.from, g, tc.want)
		}
	}
}
