package pptx

import (
	"strconv"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/models"
)

// calendar names the calendar a Windows date pattern counts its days,
// months and years in.
type calendar uint8

const (
	// calGregorian: the Gregorian calendar.
	calGregorian calendar = iota
	// calBuddhist: the Thai Buddhist era, the Gregorian calendar with its
	// year 543 later.
	calBuddhist
	// calHijri: the Umm al-Qura calendar of Saudi Arabia, read from
	// [ummAlQuraMonths].
	calHijri
	// calHebrew: the Hebrew calendar, its days and years written in Hebrew
	// numerals.
	calHebrew
	// calSaka: the Indian national calendar, the Saka era.
	calSaka
)

// buddhistOffset is the year of the Thai Buddhist era less the Gregorian
// year (the Thai Buddhist calendar of Windows, CAL_THAI): 2026 is 2569.
const buddhistOffset = 543

// calendarDate is a day in a calendar: its year, its month counted from
// 1, its day of the month, and the month's name in the calendar's own
// table, "" where the language names the month.
type calendarDate struct {
	year, month, day int
	monthName        string
}

// date returns the day of t in the calendar; ok is false outside the
// range the calendar is known in, where a pattern counts in the
// Gregorian calendar.
func (c calendar) date(t time.Time) (calendarDate, bool) {
	g := calendarDate{year: t.Year(), month: int(t.Month()), day: t.Day()}
	switch c {
	case calBuddhist:
		g.year += buddhistOffset
		return g, true
	case calHijri:
		return hijriDate(unixDay(t))
	case calHebrew:
		return hebrewDate(unixDay(t))
	case calSaka:
		return sakaDate(t)
	case calGregorian:
	}
	return g, true
}

// unixDay returns the day of t counted from 1 January 1970.
func unixDay(t time.Time) int {
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return int(day.Unix() / 86400) // fits int: |year| <= 10^5 for any date litho prints, about 3.7e7 days
}

// ummAlQuraFirst is the first day of [ummAlQuraMonths], 1 Muharram 1318
// (30 April 1900), counted from 1 January 1970.
const ummAlQuraFirst = -25448

// ummAlQuraYear is the first Hijri year of [ummAlQuraMonths].
const ummAlQuraYear = 1318

// ummAlQuraMonths holds the lengths of the months of the Umm al-Qura
// calendar from 1318 to 1500 AH (30 April 1900 to 16 November 2077), the
// range of Windows' Umm al-Qura calendar (CAL_UMALQURA), one entry a
// year: bit n set when month n+1 has 30 days, 29 otherwise. The lengths
// are those of ICU's islamic-umalqura calendar (ICU 78.3), which follows
// the calendar's published tables. A day outside the range is printed in
// the Gregorian calendar.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates3-languages.pptx prints in PowerPoint on 5
//     December 2026 the ar-SA datetime1 field "25/06/1448": 1 Jumada II
//     1448 falls on 11 November 2026 in the table.
//   - probe, pptx: pptdates4-languages.pptx prints in PowerPoint for the
//     web on 7 December 2026 the 27th of Jumada II 1448 in the runs of
//     fourteen languages and countries, the table's day; the tabular
//     Hijri calendar of the civil epoch counts the 26th.
var ummAlQuraMonths = [...]uint16{
	0x56d, 0xb5a, 0x752, 0xf25, 0xe8a, 0xd16, 0xa56, 0xab5, 0x6b4, 0xda9, 0xb92, 0xb25,
	0x64b, 0xa9b, 0x35a, 0x6d9, 0x5d4, 0xda5, 0xd4a, 0xa95, 0x536, 0x975, 0x2f4, 0x6e9,
	0x6d4, 0x6a9, 0x535, 0x25d, 0x4bd, 0x9ba, 0x3b4, 0xb69, 0xb2a, 0xa55, 0x4ad, 0xa5d,
	0x2da, 0x6d9, 0xeaa, 0xe94, 0xd2a, 0xc56, 0x4ae, 0xa6d, 0x56a, 0xd55, 0xd4a, 0xa93,
	0x52b, 0xa5b, 0x53a, 0x6b5, 0xea9, 0xd52, 0xd29, 0xa55, 0x4ad, 0x56d, 0xaea, 0x6e4,
	0xed1, 0xda2, 0xaaa, 0x95a, 0x2da, 0x5b9, 0xbb2, 0x764, 0x6c9, 0x555, 0x2ab, 0x4db,
	0xaba, 0x5b4, 0xda9, 0xd52, 0xaa5, 0x92d, 0x26d, 0x8ed, 0x2da, 0xad5, 0xaa5, 0xa4b,
	0x497, 0x937, 0x2b6, 0x975, 0xd69, 0xd52, 0xc95, 0x92b, 0x25b, 0x4db, 0x9d5, 0x5d2,
	0xda5, 0xd4a, 0xa95, 0x54d, 0xaad, 0x3aa, 0xbd2, 0xbc4, 0xb89, 0xa95, 0x52d, 0x5ad,
	0xb6a, 0x6d4, 0xdc9, 0xd92, 0xaa6, 0x956, 0x2ae, 0x56d, 0x36a, 0xb55, 0xaaa, 0x94d,
	0x49d, 0x95d, 0x2ba, 0x5b5, 0x5aa, 0xd55, 0xa9a, 0x92e, 0x26e, 0x55d, 0xada, 0x6d4,
	0x6a5, 0xb27, 0xa4d, 0x4ad, 0x56d, 0xb5a, 0x754, 0xf49, 0xe92, 0xd26, 0xa56, 0x356,
	0x6b5, 0xbaa, 0xb92, 0xb25, 0x68b, 0xa9b, 0x55a, 0xada, 0x5b4, 0xda9, 0xb52, 0xa9a,
	0x536, 0x276, 0x575, 0xaf2, 0x6d4, 0x6a9, 0x555, 0x2ad, 0x4bd, 0x9ba, 0x574, 0xb69,
	0xb52, 0xa95, 0x52d, 0xa5d, 0x4da, 0xad9, 0x6b2, 0xe95, 0xe2a, 0xc96, 0x92e, 0xaad,
	0x56a, 0xd65, 0xd4a,
}

// hijriMonths are the names of the months of the Hijri calendar in
// Arabic, as Windows writes them in Saudi Arabia. The print shows Jumada
// II's alone.
var hijriMonths = [12]string{
	"محرم", "صفر", "ربيع الأول", "ربيع الثاني", "جمادى الأولى", "جمادى الثانية",
	"رجب", "شعبان", "رمضان", "شوال", "ذو القعدة", "ذو الحجة",
}

// hijriDate returns the Umm al-Qura date of the day n counted from 1
// January 1970; ok is false outside [ummAlQuraMonths].
func hijriDate(n int) (calendarDate, bool) {
	if n < ummAlQuraFirst {
		return calendarDate{}, false
	}
	start := ummAlQuraFirst
	for i, mask := range ummAlQuraMonths {
		for m := range 12 {
			length := 29 + int(mask>>m&1)
			if n < start+length {
				return calendarDate{year: ummAlQuraYear + i, month: m + 1, day: n - start + 1, monthName: hijriMonths[m]}, true
			}
			start += length
		}
	}
	return calendarDate{}, false
}

// The Hebrew years litho counts in, those of Windows' Hebrew calendar
// (CAL_HEBREW): 5343 begins in September 1582, 5999 ends in September
// 2239. A day outside is printed in the Gregorian calendar.
const (
	hebrewFirstYear = 5343
	hebrewLastYear  = 5999
)

// hebrewEpoch is the day before 1 Tishri of the year 1 of the Hebrew
// calendar, counted from 1 January 1970 (fixed date -1373427 in
// Reingold and Dershowitz, Calendrical Calculations, 8.3, less the
// fixed date 719163 of 1 January 1970).
const hebrewEpoch = -2092590

// hebrewElapsedDays returns the days from the epoch to the molad of
// Tishri of year y, put off by a day when the molad falls on a Sunday,
// Wednesday or Friday (Calendrical Calculations, 8.3,
// hebrew-calendar-elapsed-days). y is at most hebrewLastYear+1: the
// parts stay below 2^31.
func hebrewElapsedDays(y int) int {
	months := (235*y - 234) / 19
	parts := 12084 + 13753*months
	days := 29*months + parts/25920
	if (3*(days+1))%7 < 3 {
		days++
	}
	return days
}

// hebrewNewYear returns the day of 1 Tishri of year y counted from 1
// January 1970, with the delays that keep a year from 356 or 382 days
// (Calendrical Calculations, 8.3, hebrew-year-length-correction).
func hebrewNewYear(y int) int {
	ny0, ny1, ny2 := hebrewElapsedDays(y-1), hebrewElapsedDays(y), hebrewElapsedDays(y+1)
	delay := 0
	switch {
	case ny2-ny1 == 356:
		delay = 2
	case ny1-ny0 == 382:
		delay = 1
	}
	return hebrewEpoch + ny1 + delay
}

// hebrewLeap reports whether year y has 13 months (the 3rd, 6th, 8th,
// 11th, 14th, 17th and 19th of each cycle of 19).
func hebrewLeap(y int) bool {
	return (7*y+1)%19 < 7
}

// The names of the months of the Hebrew calendar from Tishri, as Windows
// writes them in Hebrew, in a common year and in a leap year. The print
// shows Kislev's alone.
var (
	hebrewMonths     = [12]string{"תשרי", "חשון", "כסלו", "טבת", "שבט", "אדר", "ניסן", "אייר", "סיון", "תמוז", "אב", "אלול"}
	hebrewLeapMonths = [13]string{"תשרי", "חשון", "כסלו", "טבת", "שבט", "אדר א", "אדר ב", "ניסן", "אייר", "סיון", "תמוז", "אב", "אלול"}
)

// hebrewDate returns the Hebrew date of the day n counted from 1 January
// 1970, its months counted from Tishri; ok is false outside the years
// hebrewFirstYear to hebrewLastYear.
func hebrewDate(n int) (calendarDate, bool) {
	// The Hebrew year that begins in a Gregorian year is that year plus
	// 3761; n lies in it or in the year before.
	g := time.Unix(int64(n)*86400, 0).UTC().Year()
	y := g + 3761
	if y < hebrewFirstYear-1 || y > hebrewLastYear+1 {
		return calendarDate{}, false
	}
	if n < hebrewNewYear(y) {
		y--
	}
	if y < hebrewFirstYear || y > hebrewLastYear {
		return calendarDate{}, false
	}
	length := hebrewNewYear(y+1) - hebrewNewYear(y)
	// Tishri, Heshvan, Kislev, Tevet, Shevat, then Adar (Adar I and Adar
	// II in a leap year), Nisan, Iyar, Sivan, Tammuz, Av, Elul. Heshvan
	// has 30 days in a complete year (355 or 385 days), Kislev 29 in a
	// deficient one (353 or 383).
	lengths := []int{30, 29, 30, 29, 30, 29, 30, 29, 30, 29, 30, 29}
	names := hebrewMonths[:]
	if hebrewLeap(y) {
		lengths = []int{30, 29, 30, 29, 30, 30, 29, 30, 29, 30, 29, 30, 29}
		names = hebrewLeapMonths[:]
	}
	if length%10 == 5 {
		lengths[1] = 30
	}
	if length%10 == 3 {
		lengths[2] = 29
	}
	day := n - hebrewNewYear(y)
	for m, l := range lengths {
		if day < l {
			return calendarDate{year: y, month: m + 1, day: day + 1, monthName: names[m]}, true
		}
		day -= l
	}
	return calendarDate{}, false
}

// hebrewNumber writes n, 1 to 999, in Hebrew numerals as Windows does:
// the hundreds from tav, 15 and 16 as tet-vav and tet-zayin, a geresh
// after a single letter and gershayim before the last of several, both
// written as ASCII marks.
func hebrewNumber(n int) string {
	var b []rune
	for n >= 400 {
		b = append(b, 'ת')
		n -= 400
	}
	if n >= 100 {
		b = append(b, []rune("קרש")[n/100-1])
		n %= 100
	}
	switch n {
	case 15:
		b = append(b, 'ט', 'ו')
	case 16:
		b = append(b, 'ט', 'ז')
	default:
		if n >= 10 {
			b = append(b, []rune("יכלמנסעפצ")[n/10-1])
		}
		if n%10 != 0 {
			b = append(b, []rune("אבגדהוזחט")[n%10-1])
		}
	}
	switch len(b) {
	case 0:
		return ""
	case 1:
		return string(b) + "'"
	}
	return string(b[:len(b)-1]) + `"` + string(b[len(b)-1])
}

// sakaMonths are the names of the months of the Indian national
// calendar in Hindi, from Chaitra. The print shows Agrahayana's alone,
// spelt with a dental na.
var sakaMonths = [12]string{
	"चैत्र", "वैशाख", "ज्येष्ठ", "आषाढ़", "श्रावण", "भाद्रपद",
	"आश्विन", "कार्तिक", "अग्रहायन", "पौष", "माघ", "फाल्गुन",
}

// sakaDate returns the date of t in the Indian national calendar: its
// year begins on 22 March (21 March in a Gregorian leap year) as the
// Saka year 78 less than the Gregorian one; Chaitra has 30 days (31 in a
// year that begins in a Gregorian leap year), the next five months 31,
// the last six 30. ok is false before the Saka year 1.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates3-languages.pptx prints in PowerPoint on 5
//     December 2026 the hi-IN datetime1 field "शनिवार, 14 अग्रहायन 1948".
func sakaDate(t time.Time) (calendarDate, bool) {
	start := func(y int) time.Time {
		if gregorianLeap(y) {
			return time.Date(y, time.March, 21, 0, 0, 0, 0, time.UTC)
		}
		return time.Date(y, time.March, 22, 0, 0, 0, 0, time.UTC)
	}
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	g := t.Year()
	if day.Before(start(g)) {
		g--
	}
	if g-78 < 1 {
		return calendarDate{}, false
	}
	d := int(day.Sub(start(g)) / (24 * time.Hour)) // fits int: less than 366 days
	for m := range 12 {
		l := 30
		switch {
		case m == 0 && gregorianLeap(g):
			l = 31
		case m >= 1 && m <= 5:
			l = 31
		}
		if d < l {
			return calendarDate{year: g - 78, month: m + 1, day: d + 1, monthName: sakaMonths[m]}, true
		}
		d -= l
	}
	return calendarDate{}, false
}

// gregorianLeap reports whether the Gregorian year y has 366 days.
func gregorianLeap(y int) bool {
	return y%4 == 0 && (y%100 != 0 || y%400 == 0)
}

// formatPattern writes the time t by a Windows date and time pattern:
// d and dd the day, ddd and dddd the day's name, M and MM the month, MMM
// and MMMM its name, yy and yyyy the year, h and hh the hour on a 12-hour
// clock, H and HH on a 24-hour clock, m and mm the minutes, s and ss the
// seconds, tt the half of the day, text between single quotes as it
// stands. The calendar counts the date ([calendar.date]); a Hebrew day
// and year are written in Hebrew numerals, the year without its
// thousands. Names come from the fieldCode's tables, else from the
// calendar's or the locale loc's; the digits are the fieldCode's.
func (c fieldCode) formatPattern(t time.Time, loc models.Locale) string {
	cal := c.cal
	d, ok := cal.date(t)
	if !ok {
		cal = calGregorian
		d, _ = cal.date(t)
	}
	number := func(n, width int) string {
		s := strconv.Itoa(n)
		for len(s) < width {
			s = "0" + s
		}
		return s
	}
	var b strings.Builder
	p := c.pattern
	for i := 0; i < len(p); {
		ch := p[i]
		if ch == '\'' {
			j := strings.IndexByte(p[i+1:], '\'')
			if j < 0 {
				b.WriteString(p[i+1:])
				break
			}
			b.WriteString(p[i+1 : i+1+j])
			i += j + 2
			continue
		}
		if !strings.ContainsRune("dMyhHmst", rune(ch)) {
			b.WriteByte(ch)
			i++
			continue
		}
		j := i
		for j < len(p) && p[j] == ch {
			j++
		}
		w := j - i
		i = j
		switch ch {
		case 'd':
			switch {
			case w >= 3:
				b.WriteString(c.dayName(t.Weekday(), loc))
			case cal == calHebrew:
				b.WriteString(hebrewNumber(d.day))
			default:
				b.WriteString(number(d.day, w))
			}
		case 'M':
			switch {
			case w >= 4 && cal == calHijri && c.calMonths != nil:
				b.WriteString(c.calMonths[d.month-1])
			case w >= 4 && d.monthName != "":
				b.WriteString(d.monthName)
			case w >= 3:
				b.WriteString(c.monthOf(time.Month(d.month), w >= 4, loc))
			default:
				b.WriteString(number(d.month, w))
			}
		case 'y':
			switch {
			case cal == calHebrew:
				b.WriteString(hebrewNumber(d.year % 1000))
			case w <= 2:
				b.WriteString(number(d.year%100, w))
			default:
				b.WriteString(number(d.year, w))
			}
		case 'h':
			h := t.Hour() % 12
			if h == 0 {
				h = 12
			}
			b.WriteString(number(h, w))
		case 'H':
			b.WriteString(number(t.Hour(), w))
		case 'm':
			b.WriteString(number(t.Minute(), w))
		case 's':
			b.WriteString(number(t.Second(), w))
		case 't':
			b.WriteString(c.half(t, loc))
		}
	}
	return nativeDigits(b.String(), c.digits)
}

// dayName returns the name of the weekday wd from the fieldCode's table,
// else in the locale loc.
func (c fieldCode) dayName(wd time.Weekday, loc models.Locale) string {
	if c.days != nil {
		return c.days[wd]
	}
	// 2 January 2000 is a Sunday.
	return localeDate("DDDD", time.Date(2000, time.January, 2+int(wd), 12, 0, 0, 0, time.UTC), loc)
}

// monthOf returns the full or abbreviated name of the Gregorian month mo
// from the fieldCode's tables, else in the locale loc.
func (c fieldCode) monthOf(mo time.Month, full bool, loc models.Locale) string {
	switch {
	case full && c.longMonths != nil:
		return c.longMonths[mo-1]
	case !full && c.months != nil:
		return c.months[mo-1]
	case full:
		return monthName("MMMM", mo, loc)
	}
	return monthName("MMM", mo, loc)
}

// half returns the half of the day of t, the fieldCode's am or pm when it
// names them, else the locale loc's.
func (c fieldCode) half(t time.Time, loc models.Locale) string {
	if c.am != "" {
		if t.Hour() >= 12 {
			return c.pm
		}
		return c.am
	}
	return localeDate("AM/PM", time.Date(2000, time.January, 1, t.Hour(), 0, 0, 0, time.UTC), loc)
}

// localeDate writes t by the number format code in the locale loc.
func localeDate(code string, t time.Time, loc models.Locale) string {
	f, err := numfmt.Parse(code)
	if err != nil {
		return ""
	}
	serial := float64(t.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC))) / float64(24*time.Hour)
	return f.WithLocale(loc).Apply(numfmt.Value{Kind: numfmt.Number, Number: serial}).Text
}

// nativeDigits returns s with its ASCII digits written in the digits whose
// zero is zero, s itself when zero is 0.
func nativeDigits(s string, zero rune) string {
	if zero == 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return zero + r - '0'
		}
		return r
	}, s)
}
