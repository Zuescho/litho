package pptx

import (
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/models"
)

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
}

// TestHijriDate locks the Umm al-Qura calendar: the first and last day of
// its table, the days outside it, and month beginnings Saudi Arabia
// announced.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates3-languages.pptx prints in PowerPoint on 5
//     December 2026 the ar-SA date 25/06/1448.
func TestHijriDate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		at      time.Time
		y, m, d int
	}{
		{day(2026, 12, 5), 1448, 6, 25},
		{day(1900, 4, 30), 1318, 1, 1},
		{day(2077, 11, 16), 1500, 12, 30},
		{day(2024, 3, 11), 1445, 9, 1},
		{day(2024, 4, 10), 1445, 10, 1},
		{day(2024, 7, 7), 1446, 1, 1},
		{day(2025, 3, 1), 1446, 9, 1},
		{day(2025, 3, 30), 1446, 10, 1},
	} {
		got, ok := hijriDate(unixDay(c.at))
		if !ok || got.year != c.y || got.month != c.m || got.day != c.d {
			t.Errorf("%s: %+v %v, want %d-%d-%d", c.at.Format(time.DateOnly), got, ok, c.y, c.m, c.d)
		}
	}
	for _, at := range []time.Time{day(1900, 4, 29), day(2077, 11, 17), {}} {
		if got, ok := hijriDate(unixDay(at)); ok {
			t.Errorf("%s: %+v, want outside the table", at.Format(time.DateOnly), got)
		}
	}
}

// TestHebrewDate locks the Hebrew calendar: new years, a deficient and a
// complete year, the two Adars of a leap year, and the range of years.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates3-languages.pptx prints in PowerPoint on 5
//     December 2026 the he-IL date כ"ה/כסלו/תשפ"ז, 25 Kislev 5787.
func TestHebrewDate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		at   time.Time
		y, d int
		name string
	}{
		{day(2026, 12, 5), 5787, 25, "כסלו"},
		{day(2026, 9, 12), 5787, 1, "תשרי"},
		{day(2025, 9, 23), 5786, 1, "תשרי"},
		{day(2024, 3, 11), 5784, 1, "אדר ב"},
		{day(2024, 2, 10), 5784, 1, "אדר א"},
		{day(2025, 3, 1), 5785, 1, "אדר"},
		{day(2025, 12, 20), 5786, 30, "כסלו"},
		{day(2026, 11, 10), 5787, 30, "חשון"},
		{day(1582, 9, 30), 5343, 4, "תשרי"},
		{day(2239, 9, 29), 5999, 29, "אלול"},
	} {
		got, ok := hebrewDate(unixDay(c.at))
		if !ok || got.year != c.y || got.day != c.d || got.monthName != c.name {
			t.Errorf("%s: %+v %v, want %d %s %d", c.at.Format(time.DateOnly), got, ok, c.d, c.name, c.y)
		}
	}
	for _, at := range []time.Time{day(1582, 9, 20), day(2239, 9, 30), {}} {
		if got, ok := hebrewDate(unixDay(at)); ok {
			t.Errorf("%s: %+v, want outside the range", at.Format(time.DateOnly), got)
		}
	}
	for n, want := range map[int]string{1: "א'", 10: "י'", 15: `ט"ו`, 16: `ט"ז`, 25: `כ"ה`, 30: "ל'", 400: "ת'", 787: `תשפ"ז`, 800: `ת"ת`, 999: `תתקצ"ט`} {
		if got := hebrewNumber(n); got != want {
			t.Errorf("hebrewNumber(%d) = %s, want %s", n, got, want)
		}
	}
}

// TestSakaDate locks the Indian national calendar: its new year on 22
// March, on 21 March in a Gregorian leap year, and its months' lengths.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates3-languages.pptx prints in PowerPoint on 5
//     December 2026 the hi-IN date 14 अग्रहायन 1948.
func TestSakaDate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		at      time.Time
		y, m, d int
	}{
		{day(2026, 12, 5), 1948, 9, 14},
		{day(2026, 3, 22), 1948, 1, 1},
		{day(2026, 3, 21), 1947, 12, 30},
		{day(2024, 3, 21), 1946, 1, 1},
		{day(2024, 4, 20), 1946, 1, 31},
		{day(2024, 4, 21), 1946, 2, 1},
		{day(2027, 1, 1), 1948, 10, 11},
	} {
		got, ok := sakaDate(c.at)
		if !ok || got.year != c.y || got.month != c.m || got.day != c.d {
			t.Errorf("%s: %+v %v, want %d-%d-%d", c.at.Format(time.DateOnly), got, ok, c.y, c.m, c.d)
		}
	}
	if got, ok := sakaDate(day(50, 1, 1)); ok {
		t.Errorf("year 50: %+v, want before the era", got)
	}
}

// TestFormatPattern locks the Windows patterns: literals, digits, the
// calendars, and the Gregorian calendar outside a calendar's range.
func TestFormatPattern(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 5, 9, 8, 7, 0, time.UTC)
	for _, c := range []struct {
		code fieldCode
		loc  models.Locale
		at   time.Time
		want string
	}{
		{fieldCode{pattern: "'d' d/M/yy h:mm:ss tt"}, "", at, "d 5/12/26 9:08:07 AM"},
		{fieldCode{pattern: "dd/MM/yy HH:mm", cal: calBuddhist, digits: '๐'}, models.LocaleThTH, at, "๐๕/๑๒/๖๙ ๐๙:๐๘"},
		{fieldCode{pattern: "dddd d MMMM yyyy", cal: calHebrew}, models.LocaleHeIL, at, `שבת כ"ה כסלו תשפ"ז`},
		{fieldCode{pattern: "dd MMMM yyyy", cal: calHijri, longMonths: &arabicMonths}, models.LocaleArSA, time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), "01 كانون الثاني 2100"},
		{fieldCode{pattern: "hh:mm tt", am: "ص", pm: "م"}, models.LocaleArSA, at, "09:08 ص"},
		{fieldCode{pattern: "d MMMM yyyy", cal: calSaka, longMonths: &hindiMonths}, models.LocaleHiIN, day(2027, 1, 1), "11 पौष 1948"},
	} {
		if got := c.code.formatPattern(c.at, c.loc); got != c.want {
			t.Errorf("%q: %q, want %q", c.code.pattern, got, c.want)
		}
	}
}
