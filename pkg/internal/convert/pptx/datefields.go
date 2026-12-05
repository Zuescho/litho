package pptx

import (
	"strconv"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/models"
)

// The number format codes the date and time fields print in, in the
// en-US locale (ECMA-376 Part 1, 21.1.2.2.4 fld type datetime and
// datetime1 to datetime13; [MS-OI29500] 2.1.1385 gives datetimeFigureOut
// as datetime1): the clause's formats, as PowerPoint prints them, a
// 12-hour clock's hour without a leading zero. datetime, "the default
// date time format for the rendering application", prints as datetime1.
// The numeric date takes no leading zero on its day, and none on its
// month as Office's en-US short date writes none (Word caches a DATE
// field 2/15/2008).
//
// # Corpus evidence
//
//   - litho/pptx: text-fields prints in PowerPoint on 2 December 2026 at
//     7:08:28 "12/2/2026", "Wednesday, December 2, 2026", "2 December
//     2026", "December 2, 2026", "2-Dec-26", "December 26", "Dec-26",
//     "12/2/2026 7:08 AM", "12/2/2026 7:08:28 AM", "07:08", "07:08:28",
//     "7:08 AM" and "7:08:28 AM", and "12/2/2026" for datetime and
//     datetimeFigureOut.
//   - libreoffice/pptx: sd/numfmt.pptx prints in PowerPoint its datetime
//     field 11/10/2026 and its en-US datetime5 and datetime6 10-Nov-26 and
//     November 26.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/field/simple-field:
//     Word caches DATE \* MERGEFORMAT as 2/15/2008.
//   - probe, pptx: datelang-runs.pptx prints in PowerPoint on 4 December
//     2026 at 18:04:53 the fields of en-US runs "12/4/2026", "Friday,
//     December 4, 2026", "4 December 2026", "December 4, 2026", "4-Dec-26",
//     "December 26", "Dec-26", "12/4/2026 6:04 PM", "12/4/2026 6:04:53
//     PM", "18:04", "18:04:53", "6:04 PM" and "6:04:53 PM".
var usDateFormats = map[string]string{
	"datetime": "M/D/YYYY", "datetime1": "M/D/YYYY", "datetimeFigureOut": "M/D/YYYY",
	"datetime2": "DDDD, MMMM D, YYYY", "datetime3": "D MMMM YYYY", "datetime4": "MMMM D, YYYY",
	"datetime5": "D-MMM-YY", "datetime6": "MMMM YY", "datetime7": "MMM-YY",
	"datetime8": "M/D/YYYY H:MM AM/PM", "datetime9": "M/D/YYYY H:MM:SS AM/PM", "datetime10": "HH:MM",
	"datetime11": "HH:MM:SS", "datetime12": "H:MM AM/PM", "datetime13": "H:MM:SS AM/PM",
}

// fieldCode is how a date or time field prints in a language: a number
// format code, in SpreadsheetML syntax as numfmt reads it, and the way
// the parts no keyword of the syntax writes are written.
type fieldCode struct {
	code string
	// english writes the names and words of en-US, not the language's.
	english bool
	// part writes a part of the code no keyword writes ([codePart]).
	part codePart
}

// codePart names the part of a field's text that the number format
// syntax has no keyword for, which [fieldCode.at] writes as a literal of
// the print date.
type codePart uint8

const (
	// partNone: the code says it all.
	partNone codePart = iota
	// partClock: the code is "H:MM" or "H:MM:SS" on a 12-hour clock
	// without the half of the day, which PowerPoint leaves out in the
	// languages whose Windows locale names none.
	partClock
	// partEra: the Japanese era and its year, then the code.
	partEra
	// partEraNumerals: the whole date in the Japanese era, written in
	// kanji numerals.
	partEraNumerals
	// partLowerMonth: the month's full name in lower case, then the
	// code, as Windows writes the Russian nominative names, which the
	// language's data capitalises.
	partLowerMonth
)

// officeFieldCodes are the formats PowerPoint prints the date and time
// fields in, for the languages its print was read in. They follow the
// Windows locale data PowerPoint takes them from, not the language's
// LibreOffice data: a numeric date with a two-digit day and month and a
// four-digit year (en-IN's parted by hyphens), the long date with and
// without the day's name, a third numeric form whose separator is the
// other of the full stop and the solidus, the day, the abbreviated month
// and the year in two digits (German's the year, month and day in
// digits), the month and the year, the times on a
// 24-hour clock beside the date, and a 12-hour clock with no half of the
// day in German, French, Spanish and Russian. Japanese prints the en-US
// numeric and long dates and its own era for three of the fields.
//
// # Corpus evidence
//
//   - probe, pptx: datelang-runs.pptx prints in PowerPoint on 4 December
//     2026 at 18:04:53 the strings of [TestText_DateFieldFormats] in runs
//     of de-DE, fr-FR, en-GB, es-ES, ru-RU, ja-JP and en-IN.
//   - litho/pptx: text-fields prints in PowerPoint a datetime1 field of a
//     de-DE run "02.12.2026".
//   - libreoffice/pptx: sd/numfmt.pptx prints in PowerPoint its en-IN
//     datetime11, datetime10, datetime12 and datetime13 as "19:07:11",
//     "19:07", "7:07 PM" and "7:07:11 PM", and its datetime1 "10-11-2026".
var officeFieldCodes = map[models.Locale]map[string]fieldCode{
	models.LocaleDeDE: dayFirst("DD.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, D. MMMM YYYY"}, "datetime3": {code: `DD"/"MM"/"YY`},
		"datetime4": {code: "D. MMMM YYYY"}, "datetime5": {code: "YY-MM-DD"},
	}),
	models.LocaleFrFR: dayFirst("DD/MM/YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD D MMMM YYYY"}, "datetime3": {code: "DD.MM.YY"},
		"datetime4": {code: "D MMMM YYYY"},
	}),
	models.LocaleEnGB: dayFirst("DD/MM/YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, DD MMMM YYYY"}, "datetime3": {code: "D MMMM, YYYY"},
		"datetime4":  {code: "DD MMMM YYYY"},
		"datetime12": {code: "H:MM AM/PM"}, "datetime13": {code: "H:MM:SS AM/PM"},
	}),
	models.LocaleEnIN: dayFirst("DD-MM-YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, DD MMMM YYYY"}, "datetime3": {code: "D MMMM YYYY"},
		"datetime4":  {code: "DD MMMM YYYY"},
		"datetime12": {code: "H:MM AM/PM"}, "datetime13": {code: "H:MM:SS AM/PM"},
	}),
	models.LocaleEsES: dayFirst("DD/MM/YYYY", map[string]fieldCode{
		"datetime2": {code: `DDDD, D "de" MMMM "de" YYYY`}, "datetime3": {code: "DD.MM.YY"},
		"datetime4": {code: `D "de" MMMM "de" YYYY`}, "datetime5": {code: "D-MMM.-YY"},
		"datetime6": {code: `MMMM "de" YYYY`}, "datetime7": {code: "MMM.-YY"},
	}),
	models.LocaleRuRU: dayFirst("DD.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: `DDDD, D MMMM YYYY "г."`}, "datetime3": {code: `DD"/"MM"/"YY`},
		"datetime4": {code: `D MMMM YYYY "г."`}, "datetime6": {code: " YY", part: partLowerMonth},
	}),
	models.LocaleJaJP: {
		"datetime": {code: "M/D/YYYY", english: true}, "datetime1": {code: "M/D/YYYY", english: true},
		"datetimeFigureOut": {code: "M/D/YYYY", english: true},
		"datetime2":         {code: "DDDD, MMMM D, YYYY", english: true},
		"datetime3":         {code: `M"月"D"日"`, part: partEra}, "datetime4": {code: `YYYY"年"M"月"D"日"`},
		"datetime5": {code: "D-MMM-YY", english: true}, "datetime6": {code: `M"月"`, part: partEra},
		"datetime7": {part: partEraNumerals},
		"datetime8": {code: `YY"/"M"/"D H"時"M"分"`}, "datetime9": {code: `YY"/"M"/"D H"時"M"分"S"秒"`},
		"datetime10": {code: "HH:MM"}, "datetime11": {code: "HH:MM:SS"},
		"datetime12": {code: `H"時"M"分"`}, "datetime13": {code: `H"時"M"分"S"秒"`},
	},
}

// dayFirst returns the formats of a language whose numeric date is
// short, the fields of the same shape in every such language PowerPoint
// was read in, with the language's own over them.
func dayFirst(short string, own map[string]fieldCode) map[string]fieldCode {
	m := map[string]fieldCode{
		"datetime": {code: short}, "datetime1": {code: short}, "datetimeFigureOut": {code: short},
		"datetime5": {code: "D-MMM-YY"}, "datetime6": {code: "MMMM YY"}, "datetime7": {code: "MMM-YY"},
		"datetime8": {code: short + " HH:MM"}, "datetime9": {code: short + " HH:MM:SS"},
		"datetime10": {code: "HH:MM"}, "datetime11": {code: "HH:MM:SS"},
		"datetime12": {code: "H:MM", part: partClock}, "datetime13": {code: "H:MM:SS", part: partClock},
	}
	for k, v := range own {
		m[k] = v
	}
	return m
}

// languageCode returns the format of a field of type typ in the locale
// loc of a language PowerPoint's print was not read in, by the rules
// [officeFieldCodes] shares, the dates written by loc's own data: its
// numeric date with a four-digit year, its long dates, and the third
// numeric form from its numeric date's separator; ok is false for a
// language numfmt has no numeric date of, which prints en-US's.
func languageCode(typ string, loc models.Locale) (fieldCode, bool) {
	short := numfmt.Code(loc, numfmt.CodeDateDDMMYYYY)
	if short == "" {
		return fieldCode{}, false
	}
	m := dayFirst(short, nil)
	english := strings.HasPrefix(string(loc), "en-")
	switch typ {
	case "datetime2":
		return fieldCode{code: numfmt.Code(loc, numfmt.CodeDateNNNNDMMMMYYYY)}, true
	case "datetime3":
		if english {
			return fieldCode{code: "D MMMM YYYY"}, true
		}
		switch short {
		case "DD.MM.YYYY":
			return fieldCode{code: `DD"/"MM"/"YY`}, true
		case "DD/MM/YYYY":
			return fieldCode{code: "DD.MM.YY"}, true
		}
		return fieldCode{code: numfmt.Code(loc, numfmt.CodeDateDMMMMYYYY)}, true
	case "datetime4":
		return fieldCode{code: numfmt.Code(loc, numfmt.CodeDateDMMMMYYYY)}, true
	case "datetime12", "datetime13":
		if english {
			return fieldCode{code: usDateFormats[typ]}, true
		}
	}
	c, ok := m[typ]
	return c, ok
}

// dateFormat returns the format code a date or time field of type typ
// prints in, in the locale loc of the language of its text ([fieldLocale]),
// "" for another field, and the locale whose names and words the code
// writes, "" for en-US's; at is the print date, of which a part the
// syntax has no keyword for is written as a literal.
func dateFormat(typ string, loc models.Locale, at time.Time) (string, models.Locale) {
	if loc == "" {
		return usDateFormats[typ], ""
	}
	c, ok := officeFieldCodes[loc][typ]
	if !ok {
		if _, known := usDateFormats[typ]; !known {
			return "", loc
		}
		if c, ok = languageCode(typ, loc); !ok || c.code == "" {
			return usDateFormats[typ], loc
		}
	}
	if c.english {
		loc = ""
	}
	return c.at(at, loc), loc
}

// at returns the code with the part no keyword writes written as a
// literal of the print date t, names in the locale loc.
func (c fieldCode) at(t time.Time, loc models.Locale) string {
	switch c.part {
	case partLowerMonth:
		f, err := numfmt.Parse("MMMM")
		if err != nil {
			return "MMMM" + c.code
		}
		// The serial number of the 15th of the month in 2001, days since
		// 30 December 1899.
		mid := time.Date(2001, t.Month(), 15, 0, 0, 0, 0, time.UTC)
		serial := float64(mid.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)) / (24 * time.Hour))
		name := f.WithLocale(loc).Apply(numfmt.Value{Kind: numfmt.Number, Number: serial}).Text
		return quoted(strings.ToLower(name)) + c.code
	case partClock:
		h := t.Hour() % 12
		if h == 0 {
			h = 12
		}
		s := strconv.Itoa(h) + ":" + twoDigits(t.Minute())
		if strings.HasSuffix(c.code, ":SS") {
			s += ":" + twoDigits(t.Second())
		}
		return quoted(s)
	case partEra:
		name, year, ok := japaneseEra(t)
		if !ok {
			return `YYYY"年"` + c.code
		}
		return quoted(name+strconv.Itoa(year)+"年") + c.code
	case partEraNumerals:
		name, year, ok := japaneseEra(t)
		if !ok {
			return `YYYY"年"M"月"D"日"`
		}
		return quoted(name + kanjiNumber(year) + "年" + kanjiNumber(int(t.Month())) + "月" + kanjiNumber(t.Day()) + "日")
	case partNone:
	}
	return c.code
}

// twoDigits writes n, 0 to 59, in two digits.
func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// quoted returns s as a literal of a number format code.
func quoted(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, "") + `"`
}

// japaneseEras are the eras of the Japanese calendar Windows names, from
// the day each begins (the ja-JP calendar of Windows, CAL_JAPAN).
var japaneseEras = []struct {
	name  string
	start time.Time
}{
	{"令和", time.Date(2019, 5, 1, 0, 0, 0, 0, time.UTC)},
	{"平成", time.Date(1989, 1, 8, 0, 0, 0, 0, time.UTC)},
	{"昭和", time.Date(1926, 12, 25, 0, 0, 0, 0, time.UTC)},
	{"大正", time.Date(1912, 7, 30, 0, 0, 0, 0, time.UTC)},
	{"明治", time.Date(1868, 9, 8, 0, 0, 0, 0, time.UTC)},
}

// japaneseEra returns the era of the day of t and the year in it, the
// first year 1; ok is false before the first era.
func japaneseEra(t time.Time) (string, int, bool) {
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	for _, e := range japaneseEras {
		if !day.Before(e.start) {
			return e.name, t.Year() - e.start.Year() + 1, true
		}
	}
	return "", 0, false
}

// kanjiNumber writes n, at least 0, in kanji numerals: 八, 十二, 二十四;
// past 99 digit by digit, 一〇五.
func kanjiNumber(n int) string {
	digits := []rune("〇一二三四五六七八九")
	digit := func(d int) string { return string(digits[d]) }
	if n < 10 {
		return digit(n)
	}
	if n > 99 {
		s := ""
		for _, c := range strconv.Itoa(n) {
			s += digit(int(c - '0'))
		}
		return s
	}
	s := ""
	if n >= 20 {
		s = digit(n / 10)
	}
	s += "十"
	if n%10 != 0 {
		s += digit(n % 10)
	}
	return s
}

// fieldLocale returns the locale a date or time field prints in when its
// own run states the language lang: that language's locale, "" for en-US
// and for a language numfmt lacks; for a run that states none, the
// conversion's locale loc ([office.FieldLocale]), whatever language the
// presentation's text styles, its masters or its properties state.
// PowerPoint formats a field by the language its own run states, and a
// run that states none in its own language, en-US.
//
// # Corpus evidence
//
//   - litho/pptx: text-fields prints in PowerPoint a datetime1 field of a
//     de-DE run "02.12.2026" among en-US runs printing "12/2/2026".
//   - probe, pptx: datelang-deck-de-de.pptx, whose presentation and
//     master text styles state de-DE, prints in PowerPoint the fields of
//     its runs that state no language in en-US: "12/4/2026", "Friday,
//     December 4, 2026", "6:04 PM".
func fieldLocale(loc models.Locale, lang string) models.Locale {
	return office.TextLocale(loc, lang)
}
