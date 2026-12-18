package office

import (
	"cmp"
	"strings"
	"testing"
)

// TestNumeral_AsWordPrints checks each East Asian format against Word's
// print of the ea-numbering probe, label by label at [printedAt], _ for
// a label Word prints empty.
func TestNumeral_AsWordPrints(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ format, want string }{
		{"chineseCounting", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二十 二十一 二十二 二十三 二十四 二十五 九十九 一○○ 一○一 一○○○ 一○○○○"},
		{"chineseCountingThousand", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二十 二十一 二十二 二十三 二十四 二十五 九十九 一百 一百〇一 一千 一万"},
		{"chineseLegalSimplified", "壹 贰 叁 肆 伍 陆 柒 捌 玖 壹拾 壹拾壹 壹拾贰 壹拾叁 壹拾肆 壹拾伍 壹拾陆 壹拾柒 壹拾捌 壹拾玖 贰拾 贰拾壹 贰拾贰 贰拾叁 贰拾肆 贰拾伍 玖拾玖 壹佰 壹佰零壹 壹仟 壹萬"},
		{"ideographDigital", "一 二 三 四 五 六 七 八 九 一〇 一一 一二 一三 一四 一五 一六 一七 一八 一九 二〇 二一 二二 二三 二四 二五 九九 一〇〇 一〇一 一〇〇〇 一〇〇〇〇"},
		{"ideographTraditional", "甲 乙 丙 丁 戊 己 庚 辛 壬 癸 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 99 100 101 1000 10000"},
		{"ideographZodiac", "子 丑 寅 卯 辰 巳 午 未 申 酉 戍 亥 13 14 15 16 17 18 19 20 21 22 23 24 25 99 100 101 1000 10000"},
		{"ideographLegalTraditional", "壹 貳 參 肆 伍 陸 柒 捌 玖 壹拾 壹拾壹 壹拾貳 壹拾參 壹拾肆 壹拾伍 壹拾陸 壹拾柒 壹拾捌 壹拾玖 貳拾 貳拾壹 貳拾貳 貳拾參 貳拾肆 貳拾伍 玖拾玖 壹佰 壹佰零壹 壹仟 壹萬"},
		{"ideographEnclosedCircle", "㈠ ㈡ ㈢ ㈣ ㈤ ㈥ ㈦ ㈧ ㈨ ㈩ 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 99 100 101 1000 10000"},
		{"japaneseCounting", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二十 二十一 二十二 二十三 二十四 二十五 九十九 百 百一 千 一万"},
		{"japaneseLegal", "壱 弐 参 四 伍 六 七 八 九 壱拾 壱拾壱 壱拾弐 壱拾参 壱拾四 壱拾伍 壱拾六 壱拾七 壱拾八 壱拾九 弐拾 弐拾壱 弐拾弐 弐拾参 弐拾四 弐拾伍 九拾九 壱百 壱百壱 壱阡 壱萬"},
		{"japaneseDigitalTenThousand", "一 二 三 四 五 六 七 八 九 一〇 一一 一二 一三 一四 一五 一六 一七 一八 一九 二〇 二一 二二 二三 二四 二五 九九 一〇〇 一〇一 一〇〇〇 _"},
		{"aiueo", "ｱ ｲ ｳ ｴ ｵ ｶ ｷ ｸ ｹ ｺ ｻ ｼ ｽ ｾ ｿ ﾀ ﾁ ﾂ ﾃ ﾄ ﾅ ﾆ ﾇ ﾈ ﾉ ｷ ｸ ｹ ﾒ ﾂ"},
		{"aiueoFullWidth", "ア イ ウ エ オ カ キ ク ケ コ サ シ ス セ ソ タ チ ツ テ ト ナ ニ ヌ ネ ノ キ ク ケ メ ツ"},
		{"ganada", "가 나 다 라 마 바 사 아 자 차 카 타 파 하 가 나 다 라 마 바 사 아 자 차 카 가 나 다 바 라"},
		{"chosung", "ㄱ ㄴ ㄷ ㄹ ㅁ ㅂ ㅅ ㅇ ㅈ ㅊ ㅋ ㅌ ㅍ ㅎ ㄱ ㄴ ㄷ ㄹ ㅁ ㅂ ㅅ ㅇ ㅈ ㅊ ㅋ ㄱ ㄴ ㄷ ㅂ ㄹ"},
		{"iroha", "ｲ ﾛ ﾊ ﾆ ﾎ ﾍ ﾄ ﾁ ﾘ ﾇ ﾙ ｦ ﾜ ｶ ﾖ ﾀ ﾚ ｿ ﾂ ﾈ ﾅ ﾗ ﾑ ｳ ヰ ﾊ ﾆ ﾎ ﾒ ﾀ"},
		{"irohaFullWidth", "イ ロ ハ ニ ホ ヘ ト チ リ ヌ ル ヲ ワ カ ヨ タ レ ソ ツ ネ ナ ラ ム ウ ヰ ハ ニ ホ メ タ"},
		{"decimalFullWidth", "１ ２ ３ ４ ５ ６ ７ ８ ９ １０ １１ １２ １３ １４ １５ １６ １７ １８ １９ ２０ ２１ ２２ ２３ ２４ ２５ ９９ １００ １０１ １０００ １００００"},
		{"decimalEnclosedCircle", "① ② ③ ④ ⑤ ⑥ ⑦ ⑧ ⑨ ⑩ ⑪ ⑫ ⑬ ⑭ ⑮ ⑯ ⑰ ⑱ ⑲ ⑳ 21 22 23 24 25 99 100 101 1000 10000"},
		{"decimalEnclosedCircleChinese", "① ② ③ ④ ⑤ ⑥ ⑦ ⑧ ⑨ ⑩ 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 99 100 101 1000 10000"},
		{"koreanCounting", "일 이 삼 사 오 육 칠 팔 구 십 십일 십이 십삼 십사 십오 십육 십칠 십팔 십구 이십 이십일 이십이 이십삼 이십사 이십오 구십구 백 백일 천 만"},
		{"koreanDigital", "일 이 삼 사 오 육 칠 팔 구 일영 일일 일이 일삼 일사 일오 일육 일칠 일팔 일구 이영 이일 이이 이삼 이사 이오 구구 일영영 일영일 일영영영 일영영영영"},
		{"koreanDigital2", "一 二 三 四 五 六 七 八 九 一零 一一 一二 一三 一四 一五 一六 一七 一八 一九 二零 二一 二二 二三 二四 二五 九九 一零零 一零一 一零零零 一零零零零"},
		{"koreanLegal", "하나 둘 셋 넷 다섯 여섯 일곱 여덟 아홉 열 열하나 열둘 열셋 열넷 열다섯 열여섯 열일곱 열여덟 열아홉 스물 스물하나 스물둘 스물셋 스물넷 스물다섯 아흔아홉 백 백일 천 만"},
		{"taiwaneseCounting", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二十 二十一 二十二 二十三 二十四 二十五 九十九 一○○ 一○一 一○○○ 一○○○○"},
		{"taiwaneseCountingThousand", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二十 二十一 二十二 二十三 二十四 二十五 九十九 一百 一百零一 一千 一萬"},
		{"taiwaneseDigital", "一 二 三 四 五 六 七 八 九 一○ 一一 一二 一三 一四 一五 一六 一七 一八 一九 二○ 二一 二二 二三 二四 二五 九九 一○○ 一○一 一○○○ 一○○○○"},
	} {
		got := make([]string, 0, len(printedAt))
		for _, n := range printedAt {
			s, ok := Numeral(n, tc.format)
			if !ok {
				s = "?"
			}
			got = append(got, cmp.Or(s, "_"))
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.format, g, tc.want)
		}
	}
}
