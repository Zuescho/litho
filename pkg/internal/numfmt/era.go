package numfmt

import "time"

// japaneseEra is an era of the Japanese calendar: the Gregorian day it
// starts, the letter g writes, the first character of its name gg writes,
// and the name ggg writes.
type japaneseEra struct {
	year          int
	month         time.Month
	day           int
	letter, short string
	name          string
}

// japaneseEras are the eras of the Japanese calendar from Meiji, as
// Windows lists them (the registry key
// HKLM\SYSTEM\CurrentControlSet\Control\Nls\Calendars\Japanese\Eras),
// Meiji counted from the start of 1868. Excel's dates start in 1900 or
// 1904, so every date it formats falls in one of them.
//
// # Corpus evidence
//
//   - probe, xlsx: x79-era prints in [$-411] g, gg, ggg and e the last
//     and first days of each era from Taisho: July 29 and 30, 1912 as M 明
//     明治 45 and T 大 大正 1; December 24 and 25, 1926 as T 大 大正 15 and S
//     昭 昭和 1; January 7 and 8, 1989 as S 昭 昭和 64 and H 平 平成 1; April
//     30 and May 1, 2019 as H 平 平成 31 and R 令 令和 1; the first year in ee
//     as 01.
var japaneseEras = [...]japaneseEra{
	{1868, time.January, 1, "M", "明", "明治"},
	{1912, time.July, 30, "T", "大", "大正"},
	{1926, time.December, 25, "S", "昭", "昭和"},
	{1989, time.January, 8, "H", "平", "平成"},
	{2019, time.May, 1, "R", "令", "令和"},
}

// eraOf returns the era of the Gregorian day year-month-day and its year
// in that era, counted from 1; false before Meiji.
func eraOf(year int, month time.Month, day int) (japaneseEra, int, bool) {
	for i := len(japaneseEras) - 1; i >= 0; i-- {
		e := japaneseEras[i]
		if year > e.year || year == e.year && (month > e.month || month == e.month && day >= e.day) {
			return e, year - e.year + 1, true
		}
	}
	return japaneseEra{}, 0, false
}

// gannen is the first year of a Japanese era as Excel writes it in e
// under a [$-ja-JP-x-gannen] tag, where it writes the other years in
// digits.
//
// # Corpus evidence
//
//   - probe, xlsx: x79-era prints July 30, 1912, December 25, 1926,
//     January 8, 1989, May 1, 2019 and January 1, 2020 in
//     [$-ja-JP-x-gannen]ggge"年" as 大正元年, 昭和元年, 平成元年, 令和元年 and
//     令和2年, where [$-411]ggge"年"m"月"d"日" prints 大正1年7月30日.
const gannen = "元"

// eraSection reports a section where Excel reads g and e as the Japanese
// era keywords: one in the ja-JP locale, or under a [$] tag naming no
// locale. Elsewhere g writes nothing and e the Gregorian year.
//
// # Corpus evidence
//
//   - litho/xlsx: dates_1900 prints November 9, 2026 in
//     [$-ja-JP]ggge"年"m"月"d"日" as 令和8年11月9日.
//   - libreoffice/xlsx: sc/tdf161301.xlsx prints May 28, 2024 in
//     [$]ggge"年"m"月"d"日" as 令和6年5月28日.
//   - probe, xlsx: x79-era prints January 1, 1900 in [$-404]e, [$-412]e
//     and ge, the last with no locale tag, as 1900.
func (s *section) eraSection() bool {
	return s.bareTag || s.loc != nil && s.loc.lcid == 0x0411
}
