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
	// months, when not nil, are the abbreviated month names the code's
	// MMM writes, where Windows' differ from the language's data.
	months *[12]string
	// am and pm are the halves of the day a partClock clock writes after
	// itself, none when empty.
	am, pm string
}

// codePart names the part of a field's text that the number format
// syntax has no keyword for, which [fieldCode.at] writes as a literal of
// the print date.
type codePart uint8

const (
	// partNone: the code says it all.
	partNone codePart = iota
	// partClock: the code's last word is a clock, "H:MM", "HH:MM:SS"
	// or "H.MM", on a 12-hour clock whose half of the day is the
	// fieldCode's am or pm, or none, which PowerPoint leaves out in the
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
	// partDangi: the year of the Korean Dangi era, then the code.
	partDangi
	// partNumerals: the whole date in Chinese numerals, the year digit
	// by digit.
	partNumerals
)

// officeFieldCodes are the formats PowerPoint prints the date and time
// fields in, for the languages its print was read in, one entry a
// language. They follow the Windows locale data PowerPoint takes them
// from, not the language's LibreOffice data: the language's numeric date
// with a four-digit year, the long date with and without the day's name,
// a third numeric form with a two-digit year, the day, the abbreviated
// month and the year in two digits, the month and the year, the times on
// a 24-hour clock beside the date, and a 12-hour clock with the halves of
// the day Windows names in the language, or none. Each entry copies what
// the print shows where it departs from that shape: Japanese, Chinese
// and Korean print some fields in en-US's forms, Japanese and Korean an
// era of their own; Italian datetime5 prints the month as a number;
// Swedish datetime7 a long date and datetime9 and datetime13 no seconds;
// German in Austria and Switzerland AM and PM where Germany's prints none.
//
// Chinese datetime3 is the one entry that departs from the print.
// PowerPoint prints the text the field saved there, the date of the last
// save or whatever a generator left; the entry writes the print date in
// Chinese numerals, so the field shows the date its type asks for.
//
// # Corpus evidence
//
//   - probe, pptx: datelang-runs.pptx prints in PowerPoint on 4 December
//     2026 at 18:04:53 the strings of [TestText_DateFieldFormats] in runs
//     of de-DE, fr-FR, en-GB, es-ES, ru-RU, ja-JP and en-IN.
//   - probe, pptx: pptdates2-languages.pptx prints in PowerPoint on 5
//     December 2026 at 09:58:22 the strings of [TestText_DateFieldFormats]
//     in runs of it-IT, pt-BR, pt-PT, nl-NL, pl-PL, hu-HU, tr-TR, cs-CZ,
//     sv-SE, de-AT, de-CH, fr-CA, es-MX, en-AU, zh-CN and ko-KR, and "X",
//     the saved text, for zh-CN datetime3, which the entry does not copy.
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
	models.LocaleDeAT: germanTwelveHour(), models.LocaleDeCH: germanTwelveHour(),
	models.LocaleItIT: dayFirst("DD/MM/YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD D MMMM YYYY"}, "datetime3": {code: `MMM". ’"YY`},
		"datetime4": {code: "D MMMM YYYY"}, "datetime5": {code: `D"-"MM".-"YY`},
		"datetime6": {code: `MMMM" ’"YY`},
	}),
	models.LocalePtBR: portuguese(), models.LocalePtPT: portuguese(),
	models.LocaleNlNL: dayFirst(`D"-"M"-"YYYY`, map[string]fieldCode{
		"datetime2": {code: "DDDD D MMMM YYYY"}, "datetime3": {code: `D"/"M"/"YY`},
		"datetime4": {code: "D MMMM YYYY"}, "datetime6": {code: `MMMM" ’"YY`},
	}),
	models.LocalePlPL: dayFirst("DD.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, D MMMM YYYY"}, "datetime3": {code: `DD"/"MM"/"YY`},
		"datetime4": {code: "D MMMM YYYY"}, "datetime5": {code: "D-MMM-YY", months: &polishMonths},
		"datetime7":  {code: "MMM-YY", months: &polishMonths},
		"datetime12": {code: "H:MM AM/PM", english: true}, "datetime13": {code: "H:MM:SS AM/PM", english: true},
	}),
	models.LocaleHuHU: dayFirst("YYYY. MM. DD.", map[string]fieldCode{
		"datetime2": {code: "YYYY. MMMM D., DDDD"}, "datetime3": {code: `"’"YY MMM`, months: &hungarianMonths},
		"datetime4": {code: "YYYY. MMMM D."}, "datetime5": {code: "YY-MMM-D", months: &hungarianMonths},
		"datetime6": {code: `"’"YY MMMM`}, "datetime7": {code: "MMM-YY", months: &hungarianMonths},
		"datetime8": {code: "YYYY. MM. DD. H:MM"}, "datetime9": {code: "YYYY. MM. DD. H:MM:SS"},
		"datetime12": {code: "AM/PM H:MM"}, "datetime13": {code: "AM/PM H:MM:SS"},
	}),
	models.LocaleTrTR: dayFirst("D.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: "D MMMM YYYY DDDD"}, "datetime3": {code: `D"/"MM"/"YY`},
		"datetime4":  {code: "D MMMM YYYY"},
		"datetime12": {code: "H:MM", part: partClock, am: "ÖÖ", pm: "ÖS"},
		"datetime13": {code: "H:MM:SS", part: partClock, am: "ÖÖ", pm: "ÖS"},
	}),
	models.LocaleCsCZ: dayFirst("DD.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD D. MMMM YYYY"}, "datetime3": {code: `DD"/"MM"/"YY`},
		"datetime4": {code: "D. MMMM YYYY"}, "datetime5": {code: "D-MMM-YY", months: &czechMonths},
		"datetime6": {code: `MMMM" ’"YY`}, "datetime7": {code: "MMM-YY", months: &czechMonths},
		"datetime8": {code: "DD.MM.YYYY H:MM"}, "datetime9": {code: "DD.MM.YYYY H:MM:SS"},
		"datetime12": {code: "H:MM AM/PM"}, "datetime13": {code: "H:MM:SS AM/PM"},
	}),
	models.LocaleSvSE: dayFirst("YYYY-MM-DD", map[string]fieldCode{
		"datetime2": {code: `DDDD "den" D MMMM YYYY`}, "datetime3": {code: "YY-MM-DD"},
		"datetime4": {code: "D MMMM YYYY"}, "datetime5": {code: `D MMM "-"YY`},
		"datetime6": {code: "MMMM YYYY"}, "datetime7": {code: `"den" D MMMM YYYY`},
		"datetime9":  {code: "YY-MM-DD HH:MM"},
		"datetime12": {code: "H.MM", part: partClock}, "datetime13": {code: "H.MM", part: partClock},
	}),
	models.LocaleFrCA: dayFirst("YYYY-MM-DD", map[string]fieldCode{
		"datetime2": {code: "DDDD, D MMMM YYYY"}, "datetime3": {code: `YY"/"MM"/"DD`},
		"datetime4": {code: "D MMMM YYYY"}, "datetime5": {code: "YY-MMM-D"},
	}),
	models.LocaleEsMX: dayFirst("DD/MM/YYYY", map[string]fieldCode{
		"datetime2": {code: `DDDD, D "de" MMMM "de" YYYY`}, "datetime3": {code: "DD.MM.YY"},
		"datetime4": {code: `D "de" MMMM "de" YYYY`}, "datetime5": {code: "D-MMM.-YY"},
		"datetime6": {code: `MMMM "de" YYYY`}, "datetime7": {code: "MMM.-YY"},
		"datetime8":  {code: "DD/MM/YYYY HH:MM", part: partClock, am: "a. m.", pm: "p. m."},
		"datetime9":  {code: "DD/MM/YYYY HH:MM:SS", part: partClock, am: "a. m.", pm: "p. m."},
		"datetime12": {code: "H:MM", part: partClock, am: "a. m.", pm: "p. m."},
		"datetime13": {code: "H:MM:SS", part: partClock, am: "a. m.", pm: "p. m."},
	}),
	models.LocaleEnAU: dayFirst("D/MM/YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, D MMMM YYYY"}, "datetime3": {code: "D MMMM, YYYY"},
		"datetime4": {code: "D MMMM YYYY"},
		"datetime8": {code: "D/MM/YYYY H:MM AM/PM"}, "datetime9": {code: "D/MM/YYYY H:MM:SS AM/PM"},
		"datetime12": {code: "H:MM AM/PM"}, "datetime13": {code: "H:MM:SS AM/PM"},
	}),
	models.LocaleZhCN: {
		"datetime": {code: "M/D/YYYY", english: true}, "datetime1": {code: "M/D/YYYY", english: true},
		"datetimeFigureOut": {code: "M/D/YYYY", english: true},
		"datetime2":         {code: `YYYY"年"M"月"D"日"`}, "datetime3": {part: partNumerals},
		"datetime4": {code: `YYYY"年"M"月"D"日"DDDD`}, "datetime5": {code: "D-MMM-YY", english: true},
		"datetime6": {code: `YYYY"年"M"月"`}, "datetime7": {code: "MMM-YY", english: true},
		"datetime8":  {code: `YYYY"年"M"月"D"日"H"时"M"分"`},
		"datetime9":  {code: "M/D/YYYY H:MM:SS AM/PM", english: true},
		"datetime10": {code: "HH:MM"}, "datetime11": {code: "HH:MM:SS"},
		"datetime12": {code: `AM/PMH"时"M"分"`}, "datetime13": {code: `AM/PMH"时"M"分"S"秒"`},
	},
	models.LocaleKoKR: {
		"datetime": {code: "M/D/YYYY", english: true}, "datetime1": {code: "M/D/YYYY", english: true},
		"datetimeFigureOut": {code: "M/D/YYYY", english: true},
		"datetime2":         {code: `YYYY"년" M"월" D"일" DDDD`},
		"datetime3":         {code: `M"월" D"일"`, part: partDangi},
		"datetime4":         {code: `YYYY"년" M"월" D"일"`}, "datetime5": {code: "D-MMM-YY", english: true},
		"datetime6": {code: `YYYY"년" M"월"`}, "datetime7": {code: `M"월"`, part: partDangi},
		"datetime8":  {code: "M/D/YYYY H:MM AM/PM", english: true},
		"datetime9":  {code: "M/D/YYYY H:MM:SS AM/PM", english: true},
		"datetime10": {code: "HH:MM"}, "datetime11": {code: "HH:MM:SS"},
		"datetime12": {code: `AM/PM H"시" M"분"`}, "datetime13": {code: `AM/PM H"시" M"분" S"초"`},
	},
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

// germanTwelveHour returns the formats of German in Austria and in
// Switzerland: Germany's, the 12-hour clock with AM and PM.
func germanTwelveHour() map[string]fieldCode {
	return dayFirst("DD.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, D. MMMM YYYY"}, "datetime3": {code: `DD"/"MM"/"YY`},
		"datetime4": {code: "D. MMMM YYYY"}, "datetime5": {code: "YY-MM-DD"},
		"datetime12": {code: "H:MM AM/PM", english: true}, "datetime13": {code: "H:MM:SS AM/PM", english: true},
	})
}

// portuguese returns the formats of Portuguese, the same in Brazil and in
// Portugal.
func portuguese() map[string]fieldCode {
	return dayFirst("DD/MM/YYYY", map[string]fieldCode{
		"datetime2": {code: `DDDD, D "de" MMMM "de" YYYY`}, "datetime3": {code: "DD.MM.YY"},
		"datetime4": {code: `D "de" MMMM "de" YYYY`}, "datetime6": {code: `MMMM "de" YY`},
	})
}

// The abbreviated month names of Windows where the language's data
// writes Roman numerals: Polish, Czech and Hungarian (the Hungarian with
// their full stop).
var (
	polishMonths    = [12]string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"}
	czechMonths     = [12]string{"led", "úno", "bře", "dub", "kvě", "čvn", "čvc", "srp", "zář", "říj", "lis", "pro"}
	hungarianMonths = [12]string{"jan.", "febr.", "márc.", "ápr.", "máj.", "jún.", "júl.", "aug.", "szept.", "okt.", "nov.", "dec."}
)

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
// numeric form from its numeric date's separator, the abbreviated
// months spelled where its data writes Roman numerals; ok is false for a
// language numfmt has no numeric date of, which prints en-US's.
//
// A language not read takes this rule, not the formats of a read
// language of the same language nor en-US's: predicting each read
// language from the others, no such rule does better.
//
// # Corpus evidence
//
//   - probe, pptx: datelang-runs.pptx and pptdates2-languages.pptx print
//     in PowerPoint 23 languages besides en-US, 345 fields. Each language
//     left out in turn, this rule prints 206 of them as PowerPoint does;
//     the formats of a read language of the same language and the same
//     numeric date in the language's data, else this rule, 208 (better
//     for German and Spanish, worse for English, whose British and
//     Australian formats differ); those of any read language of the same
//     language, else this rule, 198; en-US's formats in the language's
//     names 100; en-US's 85.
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
	case "datetime5", "datetime7":
		c := m[typ]
		c.months = spelledMonths(loc)
		return c, true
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

// at returns the code with the parts no keyword writes written as
// literals of the print date t, names in the locale loc.
func (c fieldCode) at(t time.Time, loc models.Locale) string {
	code := c.code
	if c.months != nil {
		code = abbreviatedMonth(code, c.months[t.Month()-1])
	}
	switch c.part {
	case partLowerMonth:
		return quoted(strings.ToLower(monthName("MMMM", t.Month(), loc))) + code
	case partClock:
		head, clock := "", code
		if i := strings.LastIndexByte(code, ' '); i >= 0 {
			head, clock = code[:i+1], code[i+1:]
		}
		return head + quoted(c.clock(t, clock))
	case partEra:
		name, year, ok := japaneseEra(t)
		if !ok {
			return `YYYY"年"` + code
		}
		return quoted(name+strconv.Itoa(year)+"年") + code
	case partEraNumerals:
		name, year, ok := japaneseEra(t)
		if !ok {
			return `YYYY"年"M"月"D"日"`
		}
		return quoted(name + kanjiNumber(year) + "年" + kanjiNumber(int(t.Month())) + "月" + kanjiNumber(t.Day()) + "日")
	case partDangi:
		return quoted("단기 "+strconv.Itoa(t.Year()+dangiOffset)+"년 ") + code
	case partNumerals:
		return quoted(kanjiNumber(t.Year()) + "年" + kanjiNumber(int(t.Month())) + "月" + kanjiNumber(t.Day()) + "日")
	case partNone:
	}
	return code
}

// clock writes the time of t on a 12-hour clock in the shape of the
// clock word, "H:MM", "HH:MM:SS" or "H.MM": the hour with a leading zero
// under "HH", the word's separator, the seconds under a final "SS", then
// the half of the day when the fieldCode names it.
func (c fieldCode) clock(t time.Time, word string) string {
	h := t.Hour() % 12
	if h == 0 {
		h = 12
	}
	hour := strconv.Itoa(h)
	if strings.HasPrefix(word, "HH") && h < 10 {
		hour = "0" + hour
	}
	sep := ":"
	if rest := strings.TrimLeft(word, "H"); rest != "" {
		sep = rest[:1]
	}
	s := hour + sep + twoDigits(t.Minute())
	if strings.HasSuffix(word, "SS") {
		s += sep + twoDigits(t.Second())
	}
	half := c.am
	if t.Hour() >= 12 {
		half = c.pm
	}
	if half != "" {
		s += " " + half
	}
	return s
}

// abbreviatedMonth returns code with each MMM outside its quoted
// literals, and not part of a longer run of M, written as the literal
// name.
func abbreviatedMonth(code, name string) string {
	var b strings.Builder
	quote := false
	for i := 0; i < len(code); {
		switch ch := code[i]; {
		case ch == '"':
			quote = !quote
		case ch == 'M' && !quote:
			j := i
			for j < len(code) && code[j] == 'M' {
				j++
			}
			if j-i == 3 {
				b.WriteString(quoted(name))
			} else {
				b.WriteString(code[i:j])
			}
			i = j
			continue
		}
		b.WriteByte(code[i])
		i++
	}
	return b.String()
}

// dangiOffset is the year of the Korean Dangi era less the Gregorian
// year (the Korean Tangun Era calendar of Windows, CAL_KOREA): 2026 is
// 4359.
const dangiOffset = 2333

// monthName returns the name of the month mo the code "MMM" or "MMMM"
// writes in the locale loc, "" when the code does not parse.
func monthName(code string, mo time.Month, loc models.Locale) string {
	f, err := numfmt.Parse(code)
	if err != nil {
		return ""
	}
	// The serial number of the 15th of the month in 2001, days since
	// 30 December 1899.
	mid := time.Date(2001, mo, 15, 0, 0, 0, 0, time.UTC)
	serial := float64(mid.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)) / (24 * time.Hour))
	return f.WithLocale(loc).Apply(numfmt.Value{Kind: numfmt.Number, Number: serial}).Text
}

// spelledMonths returns, for a locale whose data abbreviates the months
// as Roman numerals, the first three letters of each month's full name,
// nil for another locale. No print of PowerPoint shows a Roman numeral
// for a month: where the language's data writes them, Windows writes
// letters, the first three of the full name in Polish and Czech
// December.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates2-languages.pptx prints in PowerPoint the
//     datetime5 and datetime7 fields of pl-PL and cs-CZ runs "5-gru-26",
//     "gru-26", "5-pro-26" and "pro-26", where the language's data
//     abbreviates December XII; hu-HU's "dec." keeps a full stop.
func spelledMonths(loc models.Locale) *[12]string {
	var out [12]string
	for mo := time.January; mo <= time.December; mo++ {
		if strings.Trim(monthName("MMM", mo, loc), "IVX.") != "" {
			return nil
		}
		name := []rune(monthName("MMMM", mo, loc))
		out[mo-1] = string(name[:min(len(name), 3)])
	}
	return &out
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
