// Package numfmt formats spreadsheet values by number format codes as
// LibreOffice Calc shows them. A code is in the SpreadsheetML syntax
// (ECMA-376 Part 1, 18.8.31 numFmt and 18.8.30 the built-in formats),
// which Calc reads and writes for its own number formats too and which
// an OpenDocument data style translates to (ODF 1.3 Part 3, 16.29).
//
// [Parse] reads a code once; [Format.Apply] formats a value by it, and
// [Format.Fit] formats it for a cell of a given width, as Calc narrows a
// General number and shows "###" for a number that does not fit. The
// output is Calc's for the en-US locale by default: month and day names
// in English, "." the decimal separator, "," the thousands separator,
// TRUE and FALSE for booleans, and the null date 1899-12-30 for serial
// numbers.
//
// [Format.WithLocale] formats under another locale, one of models' Locale
// constants, each a locale LibreOffice ships: its separators and digit
// grouping, its month names in the case Calc picks, day names, AM and PM,
// boolean words, and its system long date and time for [$-F800] and
// [$-F400]. [Code] gives a locale's built-in formats. The table is
// generated from LibreOffice's locale data by cmd/gen-locales.
//
// What a code can say:
//
//   - Up to four sections separated by ";": positive, negative, zero and
//     text, or two sections chosen by conditions such as [>=100].
//   - Colours [Black] [Blue] [Cyan] [Green] [Magenta] [Red] [White]
//     [Yellow], LibreOffice's [Brown] and [Grey], and [Color n] from the
//     56-colour workbook palette.
//   - Locale tags [$-407] or [$-de-DE], which format their section in
//     that locale, the system tags [$-F800] and [$-F400], which stand for
//     the locale's long date and time, and currency tags [$€-407], which
//     show their symbol and leave the locale as it is.
//   - Literal text in quotes, backslash escapes, and the characters that
//     stand for themselves ($ - + / ( ) : ! ^ & ' ~ { } < > = and space).
//   - "_x", replaced by the spaces LibreOffice inserts for the width of
//     x, and "*x", which repeats x to fill the cell: [Result.Fill] marks
//     where, and the caller, who knows the cell width, repeats it.
//   - The digit placeholders 0 # ?, the decimal point, the thousands
//     separator, scaling commas, percent, scientific notation E+00 and
//     E-00, and fractions such as # ?/? and 0/8.
//   - Dates and times: yy yyyy m mm mmm mmmm mmmmm d dd ddd dddd h hh m
//     mm s ss, fractions of a second, AM/PM and A/P, and the elapsed times
//     [h] [mm] [ss]; m is the minute after an hour or before a second, as
//     LibreOffice and Excel decide, and the month otherwise.
//   - @, the text of a text value, and General, Calc's standard format.
//
// Under [Format.Excel], a [DBNumN] tag writes a General number in the
// East Asian numerals Excel prints for that tag and the section's locale;
// the number system byte of a locale tag ([$-2000000]) writes its native
// digits, its calendar byte the Thai Buddhist years ([$-7041E]); and a
// section in ja-JP or under a [$] tag reads g, gg, ggg, e and ee as the
// Japanese era and the year in it, the first year 元 under
// [$-ja-JP-x-gannen], where another section writes no era and the year. Elsewhere, [NatNum1] writes a
// th-TH section in Thai digits.
//
// Not supported: the calendar and numeral system tags ([~buddhist],
// [NatNum1], [DBNum1] outside the cases above), which are ignored, a
// locale's default calendar when it is not the Gregorian one (fa-IR) and
// its native digits, the era and quarter keywords elsewhere, and the
// other Japanese and Chinese date keywords.
package numfmt
