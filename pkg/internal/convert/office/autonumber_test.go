package office

import (
	"strings"
	"testing"
)

// printedAt are the numbers of the ea-numbering probes, which PowerPoint
// and Word printed in each system.
var printedAt = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 99, 100, 101, 1000, 10000}

// TestAutonumber_AsPowerPointPrints checks each system against
// PowerPoint's print of the ea-numbering probe, label by label.
func TestAutonumber_AsPowerPointPrints(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ system, want string }{
		{"ea1Chs", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二十 二十一 二十二 二十三 二十四 二十五 九十九 一○○ 一○一 一○○○ 一○○○○"},
		{"ea1Cht", "一 二 三 四 五 六 七 八 九 十 十一 十二 十三 十四 十五 十六 十七 十八 十九 二○ 二一 二二 二三 二四 二五 九九 一○○ 一○一 一○○○ 一○○○○"},
		{"ea1JpnKor", "一 二 三 四 五 六 七 八 九 一○ 一一 一二 一三 一四 一五 一六 一七 一八 一九 二○ 二一 二二 二三 二四 二五 九九 一○○ 一○一 一○○○ 一○○○○"},
		{"circleNumDb", "① ② ③ ④ ⑤ ⑥ ⑦ ⑧ ⑨ ⑩ ⑪ ⑫ ⑬ ⑭ ⑮ ⑯ ⑰ ⑱ ⑲ ⑳ 21 22 23 24 25 99 100 101 1000 10000"},
		{"ea1JpnChs", "一 二 三 四 五 六 七 八 九 一○ 一一 一二 一三 一四 一五 一六 一七 一八 一九 二○ 二一 二二 二三 二四 二五 九九 一○○ 一○一 一○○○ 一○○○○"},
	} {
		got := make([]string, 0, len(printedAt))
		for _, n := range printedAt {
			s, ok := Autonumber(n, tc.system)
			if !ok {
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
