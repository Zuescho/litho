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
	// itself, none when empty, and a pattern's tt, the locale's when empty.
	am, pm string
	// pattern, when not empty, is the whole field as a Windows date and
	// time pattern ([fieldCode.formatPattern]), counted in the calendar
	// cal, written as a literal.
	pattern string
	cal     calendar
	// digits is the zero of the digits a pattern writes, ASCII when 0.
	digits rune
	// longMonths and days, when not nil, are the full month names and the
	// weekday names from Sunday a pattern writes, where Windows' differ
	// from the language's data.
	longMonths *[12]string
	days       *[7]string
	// calMonths, when not nil, are the names of the Umm al-Qura months a
	// pattern counted in calHijri writes, where the language's differ
	// from Saudi Arabia's ([hijriMonths]).
	calMonths *[12]string
	// zero is the zero a partNumerals date writes, 〇 when 0.
	zero rune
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
	// partNumerals: the date in Chinese numerals, the year digit by
	// digit, then the code.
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
// Swedish datetime7 a long date, datetime9 a 12-hour clock and datetime13
// no seconds; German in Austria and Switzerland AM and PM where Germany's
// prints none. Danish, Thai, Hindi, Arabic, Hebrew and Vietnamese print
// their own lists in the types' places: Arabic, Hebrew and Hindi the
// first types in the Umm al-Qura, Hebrew and Indian national calendars,
// Thai every date in the Buddhist era and the last types in Thai digits,
// Hindi some in Devanagari digits, Vietnamese the 12-hour clock in
// datetime8 to datetime11 and the 24-hour one in datetime12 and 13.
// Persian, Urdu, Sindhi, Pashto, Dhivehi and Arabic in every country
// printed count the first types in the Umm al-Qura calendar too, each
// with its own name for the month printed, Jumada II; Uyghur, Syriac,
// Central Kurdish and Yiddish print Gregorian lists of their own, all but
// Syriac the halves of their 12-hour clocks in Latin letters, "am" and
// "pm".
//
// A name the prints show is the name. The names they do not show, every
// month but December and Jumada II and every day but those printed, are
// numfmt's for the language where its printed name is numfmt's, else
// CLDR's (Pashto's, Sindhi's, Syriac's, Uyghur's and Central Kurdish's
// Gregorian names), and Saudi Arabia's for the Hijri months; where a
// print departs from them (Pashto's December, Syriac's December, the
// Arabic Monday, the Wednesday of Urdu, of Yiddish and of Pashto's Hijri
// dates) only the printed name changes. Two weeks follow their printed
// days instead. Sindhi's Monday, Tuesday and Wednesday print CLDR's
// Tuesday, Wednesday and Thursday: each day of its week takes CLDR's
// name of the next. Syriac's Monday, Tuesday and Wednesday print in two
// words, the day's number in its long form, where CLDR writes one: its
// Sunday and Thursday are written the same way.
//
// Chinese datetime3 is the one type that departs from the print. In
// Chinese of China and of Taiwan PowerPoint prints the text the field
// saved there, the date of the last save or whatever a generator left;
// the entries write the print date in Chinese numerals, as Taiwan's
// datetime8 prints it, so the field shows the date its type asks for.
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
//     the saved text, for zh-CN datetime3, which the entry does not copy;
//     at 16:08:20 the same deck prints sv-SE datetime9 "26-12-05 04:08"
//     and zh-CN datetime8 "2026年12月5日4时8分".
//   - probe, pptx: pptdates3-languages.pptx prints in PowerPoint on 5
//     December 2026 at 15:47:40 and 16:08:26 the strings of
//     [TestText_DateFieldFormats] in runs of zh-TW, ar-SA, he-IL, da-DK,
//     nb-NO, fi-FI, el-GR, uk-UA, ro-RO, th-TH, vi-VN, id-ID, sk-SK,
//     hi-IN, es-AR and en-CA, and "X" for zh-TW datetime3, which the
//     entry does not copy.
//   - probe, pptx: pptbidi5-languages.pptx prints in PowerPoint for the
//     web on 6 December 2026 at 08:00 the datetime12 fields of fa-IR,
//     ur-PK and ar-EG runs "06/12/2026 08:00 ق،ظ", "06/12/2026 8:00 صبح"
//     and "06/12/2026 08:00 ص" (logical order, the Arabic comma as the
//     print's text maps it).
//   - probe, pptx: pptdates4-languages.pptx prints in PowerPoint for the
//     web on 7 December 2026 at 16:41:54 the strings of
//     [TestText_DateFieldFormats] in runs of fa-IR, ur-PK, ar-EG, ar-AE,
//     ar-MA, ar-DZ, ar-IQ, ar-JO, ar-KW, ar-LB, ar-TN, ps-AF, ug-CN,
//     sd-Arab-PK, dv-MV, syr-SY, ku-Arab-IQ and yi-001, Monday 27 Jumada
//     II 1448 in the first types; pptbidi7-runs.pptx at 16:34 the
//     afternoon halves of fa-IR, ur-PK and ar-EG, "ب،ظ", "شام" and "م".
//   - probe, pptx: pptdates4-languages.pptx prints in PowerPoint for the
//     web on 8 December 2026 at 06:49:48, Tuesday 28 Jumada II 1448, the
//     strings of [TestText_DateFieldFormats]: the hour "6:49" in the
//     datetime12 of ar-MA, ar-DZ, ar-TN and ps-AF and in the datetime8
//     and datetime9 of ug-CN; sd-Arab-PK "اربع" and "ص", syr-SY
//     "ܬܠܬܐ ܒܫܒܐ" and "ܩ،ܛ"; "am" in ug-CN, ku-Arab-IQ and yi-001.
//   - probe, pptx: pptdates4-languages.pptx prints in PowerPoint for the
//     web on 9 December 2026 at 07:42:04, Wednesday 29 Jumada II 1448,
//     the strings of [TestText_DateFieldFormats]: ur-PK "بدھ", ps-AF
//     "چارشنبه" in its Hijri date and "څلرنۍ" in its Gregorian one, yi-001
//     "מיטוואך", sd-Arab-PK "خميس", syr-SY "ܐܪܒܥܐ ܒܫܒܐ".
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
		"datetime9":  {pattern: "yy-MM-dd hh:mm"},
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
		"datetime8":  {pattern: "yyyy'年'M'月'd'日'h'时'm'分'"},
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
	models.LocaleZhTW: {
		"datetime": {code: "M/D/YYYY", english: true}, "datetime1": {code: "M/D/YYYY", english: true},
		"datetimeFigureOut": {code: "M/D/YYYY", english: true},
		"datetime2":         {code: `YYYY"年"M"月"D"日"`}, "datetime3": {part: partNumerals, zero: '○'},
		"datetime4": {code: `YYYY"年"M"月"D"日"DDDD`}, "datetime5": {code: "D-MMM-YY", english: true},
		"datetime6": {code: "DDDD", part: partNumerals, zero: '○'}, "datetime7": {code: "DDDD", part: partNumerals, zero: '○'},
		"datetime8": {part: partNumerals, zero: '○'}, "datetime9": {code: "DDDD", part: partNumerals, zero: '○'},
		"datetime10": {code: "HH:MM"}, "datetime11": {code: "HH:MM:SS"},
		"datetime12": {code: "H:MM AM/PM", english: true}, "datetime13": {code: "H:MM:SS AM/PM", english: true},
	},
	models.LocaleArSA: arabic("", false), models.LocaleArAE: arabic("", false),
	models.LocaleArIQ: arabic("", false), models.LocaleArJO: arabic("", false),
	models.LocaleArKW: arabic("", false), models.LocaleArLB: arabic("", false),
	models.LocaleArEG: arabic("جمادى الآخرة", false), models.LocaleArDZ: arabic("جمادى الآخرة", true),
	models.LocaleArMA: arabic("", true), models.LocaleArTN: arabic("", true),
	// The Arabic countries not printed take the list most printed ones
	// print ([arabic]).
	models.LocaleArBH: arabic("", false), models.LocaleArLY: arabic("", false),
	models.LocaleArOM: arabic("", false), models.LocaleArQA: arabic("", false),
	models.LocaleArSY: arabic("", false), models.LocaleArYE: arabic("", false),
	models.LocaleFaIR: persian(),
	models.LocaleUrPK: urdu(fieldCode{calMonths: jumadaII("جمادى الثانی"), days: &urduDays, am: "صبح", pm: "شام"}),
	"sd-Arab-PK": urdu(fieldCode{
		calMonths: jumadaII("جمادى الثانی"), longMonths: &sindhiMonths, days: &sindhiDays, am: "ص", pm: "س",
	}),
	"ps-AF":           pashto(),
	models.LocaleUgCN: uyghur(),
	models.LocaleDvMV: dhivehi(),
	"syr-SY":          syriac(),
	"ku-Arab-IQ":      kurdish(),
	models.LocaleYiUS: yiddish(),
	models.LocaleHeIL: hebrew(),
	models.LocaleThTH: thai(),
	models.LocaleHiIN: hindi(),
	models.LocaleViVN: {
		"datetime": {pattern: "dd/MM/yyyy"}, "datetime1": {pattern: "dd/MM/yyyy"}, "datetimeFigureOut": {pattern: "dd/MM/yyyy"},
		"datetime2": {pattern: "dddd, dd MMMM yyyy", longMonths: &vietnameseMonths},
		"datetime3": {pattern: "dd MMMM yyyy", longMonths: &vietnameseMonths}, "datetime4": {pattern: "dd/MM/yy"},
		"datetime5": {pattern: "d-MMM-yy", months: &vietnameseShortMonths},
		"datetime6": {pattern: "d-MMMM-yy", longMonths: &vietnameseMonths},
		"datetime7": {pattern: "MMM-yy", months: &vietnameseShortMonths},
		"datetime8": {pattern: "dd/MM/yyyy h:mm tt", am: "SA", pm: "CH"}, "datetime9": {pattern: "dd/MM/yyyy h:mm:ss tt", am: "SA", pm: "CH"},
		"datetime10": {pattern: "h:mm tt", am: "SA", pm: "CH"}, "datetime11": {pattern: "h:mm:ss tt", am: "SA", pm: "CH"},
		"datetime12": {pattern: "HH:mm"}, "datetime13": {pattern: "HH:mm:ss"},
	},
	models.LocaleDaDK: dayFirst("DD-MM-YYYY", map[string]fieldCode{
		"datetime2": {code: "D. MMMM YYYY"}, "datetime3": {code: "DD.MM.YYYY"},
		"datetime4": {code: "YY-MM-DD"}, "datetime5": {code: "MMMM YYYY"},
		"datetime6": {code: "D.M.YYYY"}, "datetime7": {code: `DD"/"MM YYYY`},
	}),
	models.LocaleNbNO: dayFirst("DD.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD D. MMMM YYYY"}, "datetime3": {code: "YYYY.MM.DD"},
		"datetime4": {code: "D. MMMM YYYY"}, "datetime5": {code: "D. MMM YYYY"}, "datetime7": {code: "D. MMM"},
		"datetime12": {code: "H:MM AM/PM"}, "datetime13": {code: "H:MM:SS AM/PM"},
	}),
	models.LocaleFiFI: dayFirst("D.M.YYYY", map[string]fieldCode{
		"datetime2": {pattern: "dddd d. MMMM yyyy"}, "datetime3": {code: "D/M/YY"},
		"datetime4": {pattern: "d. MMMM yyyy"}, "datetime5": {code: "D-MMM-YY", months: &finnishMonths},
		"datetime7": {code: "MMM-YY", months: &finnishMonths},
		"datetime8": {code: "D.M.YYYY H.MM"}, "datetime9": {code: "D.M.YYYY H.MM.SS"},
		"datetime10": {code: "HH.MM"}, "datetime11": {code: "HH.MM.SS"},
		"datetime12": {code: "H.MM AM/PM"}, "datetime13": {code: "H.MM.SS AM/PM"},
	}),
	models.LocaleElGR: dayFirst("D/M/YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, D MMMM YYYY"}, "datetime3": {code: "D.M.YY"},
		"datetime4": {code: "D MMMM YYYY"}, "datetime6": {pattern: "MMMM yy", longMonths: &greekMonths},
		"datetime8":  {code: "D/M/YYYY H:MM", part: partClock, am: "πμ", pm: "μμ"},
		"datetime9":  {code: "D/M/YYYY H:MM:SS", part: partClock, am: "πμ", pm: "μμ"},
		"datetime12": {code: "H:MM", part: partClock, am: "πμ", pm: "μμ"},
		"datetime13": {code: "H:MM:SS", part: partClock, am: "πμ", pm: "μμ"},
	}),
	models.LocaleUkUA: dayFirst("DD.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: `DDDD, D MMMM YYYY "р."`}, "datetime3": {code: `DD"/"MM"/"YY`},
		"datetime4": {code: `D MMMM YYYY "р."`}, "datetime6": {code: ` YY" р"`, part: partLowerMonth},
	}),
	models.LocaleRoRO: dayFirst("DD.MM.YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, D MMMM YYYY"}, "datetime3": {code: `DD"/"MM"/"YY`},
		"datetime4": {code: "D MMMM YYYY"}, "datetime5": {code: "D-MMM.-YY"}, "datetime7": {code: "MMM.-YY"},
		"datetime12": {code: "H:MM", part: partClock, am: "a.m.", pm: "p.m."},
		"datetime13": {code: "H:MM:SS", part: partClock, am: "a.m.", pm: "p.m."},
	}),
	models.LocaleIdID: dayFirst("DD/MM/YYYY", map[string]fieldCode{
		"datetime2": {code: "DDDD, DD MMMM YYYY"}, "datetime3": {code: "DD.MM.YY"},
		"datetime4": {code: "DD MMMM YYYY"},
		"datetime8": {code: "DD/MM/YYYY HH.MM"}, "datetime9": {code: "DD/MM/YYYY HH.MM.SS"},
		"datetime10": {code: "HH.MM"}, "datetime11": {code: "HH.MM.SS"},
		"datetime12": {code: "H.MM AM/PM", english: true}, "datetime13": {code: "H.MM.SS AM/PM", english: true},
	}),
	models.LocaleSkSK: dayFirst(`D". "M". "YYYY`, map[string]fieldCode{
		"datetime2": {pattern: "dddd d. MMMM yyyy", days: &slovakDays, longMonths: &slovakMonths},
		"datetime3": {code: "D/M/YY"}, "datetime4": {pattern: "d. MMMM yyyy", longMonths: &slovakMonths},
		"datetime5": {code: "D-MMM-YY", months: spelledMonths(models.LocaleSkSK)}, "datetime7": {code: "MMM-YY", months: spelledMonths(models.LocaleSkSK)},
		"datetime8": {code: `D". "M". "YYYY H:MM`}, "datetime9": {code: `D". "M". "YYYY H:MM:SS`},
		"datetime12": {code: "H:MM AM/PM", english: true}, "datetime13": {code: "H:MM:SS AM/PM", english: true},
	}),
	models.LocaleEsAR: dayFirst("D/M/YYYY", map[string]fieldCode{
		"datetime2": {code: `DDDD, D "de" MMMM "de" YYYY`}, "datetime3": {code: "D.M.YY"},
		"datetime4": {code: `D "de" MMMM "de" YYYY`}, "datetime5": {code: "D-MMM.-YY"},
		"datetime6": {code: `MMMM "de" YYYY`}, "datetime7": {code: "MMM.-YY"},
		"datetime12": {code: "H:MM", part: partClock, am: "a. m.", pm: "p. m."},
		"datetime13": {code: "H:MM:SS", part: partClock, am: "a. m.", pm: "p. m."},
	}),
	models.LocaleEnCA: dayFirst("YYYY-MM-DD", map[string]fieldCode{
		"datetime2": {code: "DDDD, MMMM D, YYYY"}, "datetime3": {code: "D MMMM YYYY"},
		"datetime4": {code: "MMMM D, YYYY"}, "datetime5": {code: "YY-MMM-D"},
		"datetime8": {code: "YYYY-MM-DD H:MM AM/PM"}, "datetime9": {code: "YYYY-MM-DD H:MM:SS AM/PM"},
		"datetime12": {code: "H:MM AM/PM"}, "datetime13": {code: "H:MM:SS AM/PM"},
	}),
}

// windowsDates returns the formats of a language whose fields print as
// Windows date and time patterns: first, counted in the calendar cal
// with the names of inCal, the numeric date (datetime, datetime1 and
// datetimeFigureOut) and datetime2 to datetime7; last, in the Gregorian
// calendar with the names of greg, datetime8 to datetime13.
func windowsDates(inCal, greg fieldCode, cal calendar, first [7]string, last [6]string) map[string]fieldCode {
	m := make(map[string]fieldCode, 15)
	set := func(typ string, c fieldCode, in calendar, pattern string) {
		c.pattern, c.cal = pattern, in
		m[typ] = c
	}
	for _, typ := range []string{"datetime", "datetime1", "datetimeFigureOut"} {
		set(typ, inCal, cal, first[0])
	}
	for i, p := range first[1:] {
		set("datetime"+strconv.Itoa(i+2), inCal, cal, p)
	}
	for i, p := range last {
		set("datetime"+strconv.Itoa(i+8), greg, calGregorian, p)
	}
	return m
}

// jumadaII returns the names of the Umm al-Qura months of Saudi Arabia
// with the sixth, Jumada II, named name: the one month the prints show.
func jumadaII(name string) *[12]string {
	out := hijriMonths
	out[5] = name
	return &out
}

// arabic returns the formats of Arabic: the dates of the first types in
// the Umm al-Qura calendar, the others in the Gregorian calendar with the
// month names Windows writes, those of the Levant, and a 12-hour clock
// with its halves. jumada, when not empty, names Jumada II where Saudi
// Arabia's name is not the country's; yearFirst writes the numeric dates
// year first and the clock of datetime12 on 24 hours with an hour of
// one digit, as Morocco, Algeria and Tunisia print them.
//
// The ten countries printed agree on every other field. A country not
// printed takes the list most of them print, Saudi Arabia's; left out in
// turn, each printed country is predicted by the others' majority in 127
// of its 150 fields (Egypt's and Algeria's Jumada II, and the numeric
// dates and datetime12 of the three Maghreb countries, are not).
func arabic(jumada string, yearFirst bool) map[string]fieldCode {
	base := fieldCode{longMonths: &arabicMonths, days: &arabicDays, am: "ص", pm: "م"}
	if jumada != "" {
		base.calMonths = jumadaII(jumada)
	}
	numeric, short, clock := "dd/MM/yyyy", "dd/MM/yy", "dd/MM/yyyy hh:mm tt"
	if yearFirst {
		numeric, short, clock = "yyyy-MM-dd", "yy-MM-dd", "yyyy-MM-dd H:mm"
	}
	return windowsDates(base, base, calHijri,
		[7]string{numeric, "dddd، dd MMMM، yyyy", "dd MMMM، yyyy", short, "dd-MM-yyyy", "dd-MMMM-yy", "dd MMMM yyyy"},
		[6]string{"dd MMMM، yy", "d MMMM yyyy", "dddd، dd MMMM، yyyy", "MMMM-yy", clock, "d-MMMM-yy"})
}

// persian returns the formats of Persian: the dates of the first types in
// the Umm al-Qura calendar, the third numeric forms with Arabic commas.
func persian() map[string]fieldCode {
	c := fieldCode{calMonths: jumadaII("جمادی الثانی"), am: "ق،ظ", pm: "ب،ظ"}
	return windowsDates(c, c, calHijri,
		[7]string{"dd/MM/yyyy", "dddd، dd MMMM yyyy", "dd MMMM yyyy", "dd/MM/yy", "dd-MM-yyyy", "dd-MMMM-yy", "dd،MM،yy"},
		[6]string{"dd MMMM yy", "dd،MM،yy", "dddd، dd MMMM yyyy", "MMMM-yy", "dd/MM/yyyy hh:mm tt", "d-MMMM-yy"})
}

// urdu returns the formats of Urdu and of Sindhi, the same but for the
// names of c: Persian's with a comma after the month of a long date and
// an hour of one digit.
func urdu(c fieldCode) map[string]fieldCode {
	return windowsDates(c, c, calHijri,
		[7]string{"dd/MM/yyyy", "dddd، dd MMMM، yyyy", "dd MMMM، yyyy", "dd/MM/yy", "dd-MM-yyyy", "dd-MMMM-yy", "dd،MM،yy"},
		[6]string{"dd MMMM، yy", "dd،MM،yy", "dddd، dd MMMM، yyyy", "MMMM-yy", "dd/MM/yyyy h:mm tt", "d-MMMM-yy"})
}

// pashto returns the formats of Pashto: the dates of the first types in
// the Umm al-Qura calendar with the Persian day names but Wednesday's,
// "چارشنبه", the others in the
// Gregorian calendar with Pashto's, the year first and joined to the day
// and month by د, on a 24-hour clock with an hour of one digit.
func pashto() map[string]fieldCode {
	return windowsDates(
		fieldCode{calMonths: jumadaII("جمادى الثانى"), days: &pashtoHijriDays},
		fieldCode{longMonths: &pashtoMonths, days: &pashtoDays}, calHijri,
		[7]string{"yyyy/M/d", "dddd د yyyy د MMMM d", "yyyy د MMMM d", "yy/M/d", "dd-MM-yyyy", "yy-MMMM-d", "yy،M،d"},
		[6]string{"yy د MMMM d", "yy،M،d", "dddd د yyyy د MMMM d", "MMMM-yy", "yyyy/M/d H:mm", "yy-MMMM-d"})
}

// dhivehi returns the formats of Dhivehi: the dates of the first types in
// the Umm al-Qura calendar, its long dates with the day's name twice and
// the day's number after the month, as the print shows them.
func dhivehi() map[string]fieldCode {
	long := strings.Repeat("dddd، ", 2) + "yyyy MMMM dd"
	return windowsDates(fieldCode{calMonths: jumadaII("ޖުމާދަލްއާޚިރާ")}, fieldCode{}, calHijri,
		[7]string{"dd/MM/yy", long, "dd، yyyy MMMM dd", "dd/MM/yyyy", "dd-MM-yyyy", "dd-MMMM-yy", "dd،MM،yyyy"},
		[6]string{"dd، yy MMMM d", "dd،MM،yyyy", long, "MMMM-yy", "dd/MM/yy HH:mm", "d-MMMM-yy"})
}

// uyghur returns the formats of Uyghur, in the Gregorian calendar: the
// year of a long date marked يىل, the hour after a date of one digit,
// the 12-hour clock's halves in Latin letters.
func uyghur() map[string]fieldCode {
	c := fieldCode{longMonths: &uyghurMonths, am: "am", pm: "pm"}
	return windowsDates(c, c, calGregorian,
		[7]string{"d-M-yyyy", "dddd, yyyy-'يىل' d-MMMM", "yy/M/d", "yyyy-'يىل' d-MMMM", "yy-MMMM-d", "yy-MMMM", "MMMM-yy"},
		[6]string{"d-M-yyyy H:mm", "d-M-yyyy H:mm:ss", "HH:mm", "HH:mm:ss", "h:mm tt", "h:mm:ss tt"})
}

// syriac returns the formats of Syriac, in the Gregorian calendar.
func syriac() map[string]fieldCode {
	c := fieldCode{longMonths: &syriacMonths, days: &syriacDays, am: "ܩ،ܛ", pm: "ܒ،ܛ"}
	return windowsDates(c, c, calGregorian,
		[7]string{"dd/MM/yyyy", "dddd، dd MMMM، yyyy", "dd MMMM، yyyy", "dd/MM/yy", "dd-MM-yyyy", "d-MMMM-yy", "dd،MM،yyyy"},
		[6]string{"dd MMMM، yy", "dd،MM،yy", "MMMM yy", "MMMM-yy", "dd/MM/yyyy hh:mm tt", "dd/MM/yyyy hh:mm:ss tt"})
}

// kurdish returns the formats of Central Kurdish in the Arabic script, in
// the Gregorian calendar, the 12-hour clock's halves in Latin letters.
func kurdish() map[string]fieldCode {
	c := fieldCode{longMonths: &kurdishMonths, days: &kurdishDays, am: "am", pm: "pm"}
	return windowsDates(c, c, calGregorian,
		[7]string{"yyyy/MM/dd", "dddd, dd MMMM, yyyy", "yy.MM.dd", "dd MMMM, yyyy", "yy-MMMM-d", "MMMM yy", "MMMM-yy"},
		[6]string{"yyyy/MM/dd hh:mm tt", "yyyy/MM/dd hh:mm:ss tt", "HH:mm", "HH:mm:ss", "h:mm tt", "h:mm:ss tt"})
}

// yiddish returns the formats of Yiddish, in the Gregorian calendar: the
// day of a long date as an ordinal, the 12-hour clock's halves in Latin
// letters.
func yiddish() map[string]fieldCode {
	c := fieldCode{days: &yiddishDays, am: "am", pm: "pm"}
	return windowsDates(c, c, calGregorian,
		[7]string{"dd/MM/yyyy", "dddd, d'טן' MMMM yyyy", "dd.MM.yy", "d'טן' MMMM yyyy", "d-MMMM-yy", "MMMM yy", "MMMM-yy"},
		[6]string{"dd/MM/yyyy HH:mm", "dd/MM/yyyy HH:mm:ss", "HH:mm", "HH:mm:ss", "h:mm tt", "h:mm:ss tt"})
}

// hebrew returns the formats of Hebrew: the dates of the first types in
// the Hebrew calendar, the others in the Gregorian calendar.
func hebrew() map[string]fieldCode {
	heb := func(p string) fieldCode { return fieldCode{pattern: p, cal: calHebrew} }
	greg := func(p string) fieldCode { return fieldCode{pattern: p} }
	return map[string]fieldCode{
		"datetime": heb("d/MMMM/yyyy"), "datetime1": heb("d/MMMM/yyyy"), "datetimeFigureOut": heb("d/MMMM/yyyy"),
		"datetime2": heb("dddd d MMMM yyyy"), "datetime3": heb("d MMMM yyyy"),
		"datetime4": heb("d.MMMM.yyyy"), "datetime5": heb("d/MMMM/yyyy HH:mm"),
		"datetime6": heb("d-MMMM-yyyy"), "datetime7": heb("d/MMMM/yyyy HH:mm:ss"),
		"datetime8": greg("dd MMMM yy"), "datetime9": greg("d MMMM, yyyy"),
		"datetime10": greg("MMMM yy"), "datetime11": greg("dddd dd MMMM yyyy"),
		"datetime12": greg("dd/MM/yyyy HH:mm"), "datetime13": greg("dd.MM.yyyy"),
	}
}

// thai returns the formats of Thai: every date in the Buddhist era, the
// last types in Thai digits.
func thai() map[string]fieldCode {
	be := func(p string, digits rune) fieldCode { return fieldCode{pattern: p, cal: calBuddhist, digits: digits} }
	const thaiZero = '๐'
	return map[string]fieldCode{
		"datetime": be("dd/MM/yy", 0), "datetime1": be("dd/MM/yy", 0), "datetimeFigureOut": be("dd/MM/yy", 0),
		"datetime2": be("'วัน'dddd'ที่' d MMMM 'พ.ศ.' yyyy", 0), "datetime3": be("d MMMM yyyy", 0),
		"datetime4": be("dd MMM yy", 0), "datetime5": be("MMMM yy", 0),
		"datetime6": be("dd/MM/yy HH:mm 'น.'", 0), "datetime7": be("dd/MM/yy HH:mm:ss 'น.'", 0),
		"datetime8": be("dd/MM/yy", thaiZero), "datetime9": be("'วัน'dddd'ที่' d MMMM 'พ.ศ.' yyyy", thaiZero),
		"datetime10": be("d MMMM yyyy", thaiZero), "datetime11": be("d MMM yy", thaiZero),
		"datetime12": be("dd/MM/yy HH:mm 'น.'", thaiZero), "datetime13": be("dd/MM/yyyy HH:mm:ss 'น.'", thaiZero),
	}
}

// hindi returns the formats of Hindi: the dates of the first types in
// the Indian national calendar, the others in the Gregorian calendar,
// some in Devanagari digits.
func hindi() map[string]fieldCode {
	f := func(p string, cal calendar, digits rune) fieldCode {
		return fieldCode{pattern: p, cal: cal, digits: digits, longMonths: &hindiMonths, am: "पूर्वाह्न", pm: "अपराह्न"}
	}
	const deva = '०'
	return map[string]fieldCode{
		"datetime": f("dddd, d MMMM yyyy", calSaka, 0), "datetime1": f("dddd, d MMMM yyyy", calSaka, 0),
		"datetimeFigureOut": f("dddd, d MMMM yyyy", calSaka, 0),
		"datetime2":         f("d MMMM yyyy", calSaka, 0), "datetime3": f("dd/MM/yyyy", calSaka, deva),
		"datetime4": f("d-MMMM-yyyy", calSaka, 0), "datetime5": f("d MMMM. yyyy", calSaka, deva),
		"datetime6": f("dd/MM/yy HH:mm", calSaka, deva), "datetime7": f("HH:mm tt", calSaka, deva),
		"datetime8": f("dd/MM/yy", calGregorian, deva), "datetime9": f("dddd, d MMMM yyyy", calGregorian, 0),
		"datetime10": f("d-MMMM-yyyy", calGregorian, 0), "datetime11": f("MMMM-yy", calGregorian, deva),
		"datetime12": f("dd/MM/yy HH:mm", calGregorian, deva), "datetime13": f("HH:mm:ss tt", calGregorian, deva),
	}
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

// The month and day names of Windows where they differ from the
// language's data: Finnish abbreviations; Greek and Vietnamese full
// names, the Greek in the nominative; Vietnamese abbreviations; Slovak
// day names in lower case and month names in the genitive; Hindi
// Gregorian month names; Arabic Gregorian month names, those of the
// Levant. The prints show December's alone.
var (
	finnishMonths         = [12]string{"tammik", "helmik", "maalisk", "huhtik", "toukok", "kesäk", "heinäk", "elok", "syysk", "lokak", "marrask", "jouluk"}
	greekMonths           = [12]string{"Ιανουάριος", "Φεβρουάριος", "Μάρτιος", "Απρίλιος", "Μάιος", "Ιούνιος", "Ιούλιος", "Αύγουστος", "Σεπτέμβριος", "Οκτώβριος", "Νοέμβριος", "Δεκέμβριος"}
	vietnameseMonths      = [12]string{"Tháng Giêng", "Tháng Hai", "Tháng Ba", "Tháng Tư", "Tháng Năm", "Tháng Sáu", "Tháng Bảy", "Tháng Tám", "Tháng Chín", "Tháng Mười", "Tháng Mười Một", "Tháng Mười Hai"}
	vietnameseShortMonths = [12]string{"Thg1", "Thg2", "Thg3", "Thg4", "Thg5", "Thg6", "Thg7", "Thg8", "Thg9", "Thg10", "Thg11", "Thg12"}
	slovakDays            = [7]string{"nedeľa", "pondelok", "utorok", "streda", "štvrtok", "piatok", "sobota"}
	slovakMonths          = [12]string{"januára", "februára", "marca", "apríla", "mája", "júna", "júla", "augusta", "septembra", "októbra", "novembra", "decembra"}
	hindiMonths           = [12]string{"जनवरी", "फरवरी", "मार्च", "अप्रैल", "मई", "जून", "जुलाई", "अगस्त", "सितम्बर", "अक्टूबर", "नवम्बर", "दिसम्बर"}
	arabicMonths          = [12]string{"كانون الثاني", "شباط", "آذار", "نيسان", "أيار", "حزيران", "تموز", "آب", "أيلول", "تشرين الأول", "تشرين الثاني", "كانون الأول"}
	arabicDays            = [7]string{"الأحد", "الإثنين", "الثلاثاء", "الأربعاء", "الخميس", "الجمعة", "السبت"}
	pashtoHijriDays       = [7]string{"یکشنبه", "دوشنبه", "سه\u200cشنبه", "چارشنبه", "پنجشنبه", "جمعه", "شنبه"}
	pashtoDays            = [7]string{"يونۍ", "دونۍ", "درېنۍ", "څلرنۍ", "پينځنۍ", "جمعه", "اونۍ"}
	pashtoMonths          = [12]string{"جنوري", "فبروري", "مارچ", "اپریل", "مۍ", "جون", "جولای", "اګست", "سېپتمبر", "اکتوبر", "نومبر", "مرغومى"}
	uyghurMonths          = [12]string{"يانۋار", "فېۋرال", "مارت", "ئاپرېل", "ماي", "ئىيۇن", "ئىيۇل", "ئاۋغۇست", "سېنتەبىر", "ئۆكتەبىر", "نويابىر", "دېكابىر"}
	sindhiMonths          = [12]string{"جنوري", "فيبروري", "مارچ", "اپريل", "مئي", "جون", "جولاءِ", "آگسٽ", "سيپٽمبر", "آڪٽوبر", "نومبر", "ڊسمبر"}
	urduDays              = [7]string{"اتوار", "پير", "منگل", "بدھ", "جمعرات", "جمعہ", "ہفتہ"}
	sindhiDays            = [7]string{"سومر", "اڱارو", "اربع", "خميس", "جمعو", "ڇنڇر", "آچر"}
	syriacMonths          = [12]string{"ܟܢܘܢ ܐܚܪܝܐ", "ܫܒܛ", "ܐܕܪ", "ܢܝܣܢ", "ܐܝܪ", "ܚܙܝܪܢ", "ܬܡܘܙ", "ܐܒ", "ܐܝܠܘܠ", "ܬܫܪܝܢ ܩܕܡܝܐ", "ܬܫܪܝܢ ܐܚܪܝܐ", "ܟܢܘܢ ܩܕܝܡ"}
	syriacDays            = [7]string{"ܚܕ ܒܫܒܐ", "ܬܪܝܢ ܒܫܒܐ", "ܬܠܬܐ ܒܫܒܐ", "ܐܪܒܥܐ ܒܫܒܐ", "ܚܡܫܐ ܒܫܒܐ", "ܥܪܘܒܬܐ", "ܫܒܬܐ"}
	kurdishMonths         = [12]string{"کانوونی دووەم", "شوبات", "ئازار", "نیسان", "ئایار", "حوزەیران", "تەمووز", "ئاب", "ئەیلوول", "تشرینی یەکەم", "تشرینی دووەم", "کانونی یەکەم"}
	yiddishDays           = [7]string{"זונטיק", "מאָנטיק", "דינסטיק", "מיטוואך", "דאָנערשטיק", "פֿרײַטיק", "שבת"}
	kurdishDays           = [7]string{"یەکشەممە", "دووشەممە", "سێشەممە", "چوارشەممە", "پێنجشەممە", "ھەینی", "شەممە"}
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
	if c.pattern != "" {
		return quoted(c.formatPattern(t, loc))
	}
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
		s := kanjiNumber(t.Year()) + "年" + kanjiNumber(int(t.Month())) + "月" + kanjiNumber(t.Day()) + "日"
		if c.zero != 0 {
			s = strings.ReplaceAll(s, "〇", string(c.zero))
		}
		return quoted(s) + code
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

// quoted returns s as a literal of a number format code, a quotation
// mark in it escaped.
func quoted(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `"\""`) + `"`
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
	if l := office.TextLocale(loc, lang); l != "" || lang == "" {
		return l
	}
	return unlistedLocale(lang)
}

// unlistedLocales are the languages PowerPoint's print of the date fields
// was read in that numfmt holds no data for, by the tag the print's runs
// state; bare is whether a tag of the language alone names it, as CLDR's
// likely subtags complete it (Kurdish alone is written in the Latin
// script).
var unlistedLocales = [...]struct {
	tag  models.Locale
	bare bool
}{{"ps-AF", true}, {"sd-Arab-PK", true}, {"syr-SY", true}, {"ku-Arab-IQ", false}}

// unlistedLocale returns the entry of [unlistedLocales] the language tag
// lang names, "" for none: the same primary language, and a script and
// a region, where lang states them, the same as the entry's.
func unlistedLocale(lang string) models.Locale {
	want := langSubtags(lang)
	for _, e := range unlistedLocales {
		have := langSubtags(string(e.tag))
		if want.lang == have.lang && (want.script == "" || want.script == have.script) && (want.region == "" || want.region == have.region) &&
			(e.bare || want.script != "" || want.region != "") {
			return e.tag
		}
	}
	return ""
}

// subtags are the language, script and region subtags of a BCP 47 tag,
// in lower case, "" where it states none.
type subtags struct{ lang, script, region string }

// langSubtags reads the language, script and region subtags of the tag
// lang (BCP 47, 2.2.3 and 2.2.4: a script of four letters, a region of
// two letters or three digits), separated by hyphens or underscores.
func langSubtags(lang string) subtags {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(lang)), func(r rune) bool { return r == '-' || r == '_' })
	var out subtags
	for i, p := range parts {
		switch {
		case i == 0:
			out.lang = p
		case i == 1 && len(p) == 4:
			out.script = p
		case out.region == "" && (len(p) == 2 || len(p) == 3 && p[0] >= '0' && p[0] <= '9'):
			out.region = p
		}
	}
	return out
}
