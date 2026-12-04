package docx

import (
	"strconv"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// Default pictures of the date fields without a \@ switch. TIME's, Word's
// en-US time h:mm AM/PM, is not measured.
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/field/simple-field:
//     Word caches DATE \* MERGEFORMAT as 2/15/2008.
//   - litho/docx fields-date-doc-info: Word caches a PRINTDATE of a
//     document never printed as 0/0/0000 0:00:00 AM.
const (
	defaultDatePicture      = "M/d/yyyy"
	defaultTimePicture      = "h:mm AM/PM"
	defaultPrintDatePicture = "M/d/yyyy h:mm:ss AM/PM"
)

// fieldLocked reports a field whose w:fldLock is on (17.16.18 fldChar,
// 17.16.19 fldSimple): its result is never updated.
func fieldLocked(e *ooxml.Element) bool {
	v, ok := e.Attr("fldLock")
	return ok && ooxml.OnOff(v, true)
}

// dateField returns what a date field shows on the conversion date,
// office.Options.PrintDate, formatted by its \@ picture or its default
// one in the language of its text, lang ([document.fieldLocale]); false
// without a conversion date and for any other field, which keeps its
// cached result. DATE and TIME (17.16.5.12 and 17.16.5.70) show
// the current date and time, the moment the document prints, and
// PRINTDATE (17.16.5.48) the moment it was last printed, which a
// conversion is. CREATEDATE and SAVEDATE (17.16.5.10 and 17.16.5.58) show
// when the document was created and saved, which a conversion does not
// change: they keep their cached result. A field with the \h or \s switch,
// a Hijri or Saka date, keeps its cached result too.
func (d *document) dateField(instr, lang string) (string, bool) {
	if d.opts.PrintDate.IsZero() {
		return "", false
	}
	args := fieldArgs(instr)
	if len(args) == 0 {
		return "", false
	}
	loc := d.fieldLocale(lang)
	var picture string
	switch strings.ToUpper(args[0]) {
	case "DATE":
		picture = defaultDatePicture
		if loc != "" {
			picture = localePicture(numfmt.Code(loc, numfmt.CodeDateShort))
		}
	case "TIME":
		picture = defaultTimePicture
		if loc != "" {
			picture = localeTimePicture
		}
	case "PRINTDATE":
		picture = defaultPrintDatePicture
		if loc != "" {
			picture = localePicture(numfmt.Code(loc, numfmt.CodeDateShort)) + " " + localeTimePicture
		}
	default:
		return "", false
	}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case `\h`, `\s`:
			return "", false
		case `\@`:
			if i+1 < len(args) {
				picture = args[i+1]
				i++
			}
		}
	}
	return formatPicture(d.opts.PrintDate, picture, localeNames(loc)), true
}

// fieldLocale returns the locale a date field formats in when the run
// that holds it states the language lang, through its style chain and the
// document defaults (17.3.2.20 lang): that language's locale, "" for
// en-US and for a language numfmt lacks ([office.TextLocale]); for a run
// that states none, the conversion's locale unless the theme font
// language states one ([office.FieldLocale]). A field the conversion date
// updates is formatted by an engine that updates it: LibreOffice formats
// the field in the language of its text, its default picture, names and
// halves of the day those of the language, as Writer formats an ODT
// field. Word for the web updates no date field when it prints, so its
// print says nothing of the language; en-US keeps the pictures of Word's
// own cached results.
//
// # Corpus evidence
//
//   - probe, docx: Office for the web prints the cached "X" of DATE, TIME
//     and DATE \@ "dddd, d MMMM yyyy" fields marked dirty, in runs of
//     de-DE, fr-FR and en-US alike.
//   - probe, docx: gotenberg/gotenberg:9.10.3 prints DATE in runs of
//     de-DE, fr-FR, en-GB, es-ES, ru-RU and ja-JP 04.12.26, 04/12/2026,
//     04/12/26, 4/12/26, 4.12.26 and 26/12/4, TIME 13:19:55 in each, the
//     picture "dddd, d MMMM yyyy" "Freitag, 4 Dezember 2026", "vendredi,
//     4 décembre 2026" and "пятница, 4 декабря 2026", "h:mm AM/PM" "1:19
//     nachm." and "1:19 p. m."; the same in a document whose default run
//     language is de-DE or fr-FR and whose runs state none; and en-US
//     names and pictures in a document that states its language only as
//     the theme font language.
func (d *document) fieldLocale(lang string) models.Locale {
	if lang != "" {
		return office.TextLocale(d.opts.Locale, lang)
	}
	return office.FieldLocale(d.opts.Locale, d.sourceLang())
}

// localeTimePicture is the picture of a TIME field without a \@ switch in
// text of a language other than en-US, stated or given by the locale
// ([document.fieldLocale]).
//
// # Corpus evidence
//
//   - probe, docx: gotenberg/gotenberg:9.10.3 posted locale de-DE, fr-FR
//     or none prints a TIME field 21:32:56, and a DATE field 30.11.26,
//     30/11/2026 and 11/30/26, a picture's day and month names in German
//     and French ("Montag", "lundi", "novembre").
const localeTimePicture = "HH:mm:ss"

// localePicture returns the date-time picture (17.16.4.1) of a numfmt
// date code: its day, month and year letters as the picture's, a quoted
// text in single quotes.
func localePicture(code string) string {
	r := strings.NewReplacer("D", "d", "Y", "y", "\"", "'")
	return r.Replace(code)
}

// pictureNames are the names a date-time picture writes: the abbreviated
// and full month names, nominative and in the genitive and partitive
// cases (nil where the language has no other case), the abbreviated and
// full day names from Sunday, and the two halves of the day.
type pictureNames struct {
	months              [12][2]string
	genitive, partitive *[12][2]string
	days                [7][2]string
	am, pm              string
}

// localeNames returns the names of loc, nil for "" or a locale numfmt
// lacks, which writes the English names.
func localeNames(loc models.Locale) *pictureNames {
	if loc == "" {
		return nil
	}
	info, ok := numfmt.Info(loc)
	if !ok {
		return nil
	}
	return &pictureNames{months: info.Months, genitive: info.Genitive, partitive: info.Partitive, days: info.Days, am: info.AM, pm: info.PM}
}

// month returns the name of month mo of a picture whose month names take
// the case monthCase gives, abbreviated when abbr is set.
func (p *pictureNames) month(mo time.Month, abbr bool, c int) string {
	names := &p.months
	switch c {
	case casePartitive:
		if p.partitive != nil {
			names = p.partitive
			break
		}
		fallthrough
	case caseGenitive:
		if p.genitive != nil {
			names = p.genitive
		}
	}
	if abbr {
		return names[mo-1][0]
	}
	return names[mo-1][1]
}

// The cases a month name takes in a picture.
const (
	caseNominative = iota + 1
	caseGenitive
	casePartitive
)

// monthCase returns the case the month names of a date-time picture take,
// by LibreOffice's rule for a number format (svl zformat.cxx,
// ImpUseMonthCase), which a converted field picture follows: the
// nominative when a literal other than a space or a comma follows a month
// name, or one that does not end with a space precedes it, or no day of
// the month is near it; the genitive when the day follows the month; the
// partitive when it precedes it.
//
// # Corpus evidence
//
//   - probe, docx: gotenberg/gotenberg:9.10.3 prints DATE \@ "dddd, d
//     MMMM yyyy" in a ru-RU run "пятница, 4 декабря 2026", the genitive.
func monthCase(picture string) int {
	monthSeen, daySeen := false, false
	// lit is the literal text read since the last keyword.
	var lit strings.Builder
	for i := 0; i < len(picture); {
		c := picture[i]
		if c == '\'' {
			j := strings.IndexByte(picture[i+1:], '\'')
			if j < 0 {
				lit.WriteString(picture[i+1:])
				break
			}
			lit.WriteString(picture[i+1 : i+1+j])
			i += j + 2
			continue
		}
		if c == 'A' || c == 'a' {
			if _, used, ok := half(time.Time{}, picture[i:], nil); ok {
				lit.Reset()
				i += used
				continue
			}
		}
		if !strings.ContainsRune("dMyYhHmsS", rune(c)) {
			lit.WriteByte(c)
			i++
			continue
		}
		n := 1
		for i+n < len(picture) && picture[i+n] == c {
			n++
		}
		switch {
		case c == 'd' && n <= 2:
			if monthSeen {
				return caseGenitive
			}
			daySeen = true
		case c == 'M' && n >= 3:
			prev := lit.Len() > 0 && !strings.HasSuffix(lit.String(), " ")
			if prev || literalFollows(picture[i+n:]) {
				return caseNominative
			}
			if daySeen {
				return casePartitive
			}
			monthSeen = true
		}
		lit.Reset()
		i += n
	}
	return caseNominative
}

// literalFollows reports whether rest, the picture after a month name,
// opens with a literal character other than a space or a comma.
func literalFollows(rest string) bool {
	if rest == "" {
		return false
	}
	c := rest[0]
	if c == '\'' {
		if len(rest) < 2 || rest[1] == '\'' {
			return false
		}
		c = rest[1]
	}
	return c != ' ' && c != ',' && !strings.ContainsRune("dMyYhHmsSAa", rune(c))
}

// formatPicture formats t, read in its own location, by a date-time
// picture (17.16.4.1): d to dddd the day and its name, M to MMMM the month
// and its name, y and yy the year in two digits, yyy and more in four, h
// and hh the hour on a 12-hour clock, H and HH on a 24-hour one, m and mm
// the minutes, s and ss the seconds, AM/PM, am/pm, A/P and a/p the half of
// the day; text in single quotes as it stands, any other character too.
// Names are English, or those of names when set.
func formatPicture(t time.Time, picture string, names *pictureNames) string {
	var b strings.Builder
	monthCases := caseNominative
	if names != nil {
		monthCases = monthCase(picture)
	}
	for i := 0; i < len(picture); {
		c := picture[i]
		n := 1
		for i+n < len(picture) && picture[i+n] == c {
			n++
		}
		switch c {
		case '\'':
			j := strings.IndexByte(picture[i+1:], '\'')
			if j < 0 {
				b.WriteString(picture[i+1:])
				return b.String()
			}
			b.WriteString(picture[i+1 : i+1+j])
			i += j + 2
			continue
		case 'd':
			switch {
			case n >= 4 && names != nil:
				b.WriteString(names.days[t.Weekday()][1])
			case n == 3 && names != nil:
				b.WriteString(names.days[t.Weekday()][0])
			case n >= 4:
				b.WriteString(t.Weekday().String())
			case n == 3:
				b.WriteString(t.Weekday().String()[:3])
			default:
				pad(&b, t.Day(), n)
			}
		case 'M':
			switch {
			case n >= 3 && names != nil:
				b.WriteString(names.month(t.Month(), n == 3, monthCases))
			case n >= 4:
				b.WriteString(t.Month().String())
			case n == 3:
				b.WriteString(t.Month().String()[:3])
			default:
				pad(&b, int(t.Month()), n)
			}
		case 'y', 'Y':
			if n <= 2 {
				pad(&b, t.Year()%100, 2)
			} else {
				pad(&b, t.Year(), 4)
			}
		case 'h':
			h := t.Hour() % 12
			if h == 0 {
				h = 12
			}
			pad(&b, h, min(n, 2))
		case 'H':
			pad(&b, t.Hour(), min(n, 2))
		case 'm':
			pad(&b, t.Minute(), min(n, 2))
		case 's', 'S':
			pad(&b, t.Second(), min(n, 2))
		case 'A', 'a':
			if s, used, ok := half(t, picture[i:], names); ok {
				b.WriteString(s)
				i += used
				continue
			}
			b.WriteString(picture[i : i+n])
		default:
			b.WriteString(picture[i : i+n])
		}
		i += n
	}
	return b.String()
}

// pad writes v with at least width digits.
func pad(b *strings.Builder, v, width int) {
	s := strconv.Itoa(v)
	for range width - len(s) {
		b.WriteByte('0')
	}
	b.WriteString(s)
}

// half returns the half of the day of t that the AM/PM, am/pm, A/P or a/p
// opening rest names, in its case, and the bytes it takes. AM/PM writes
// the words of names when set.
func half(t time.Time, rest string, names *pictureNames) (string, int, bool) {
	pm := t.Hour() >= 12
	if names != nil && strings.HasPrefix(rest, "AM/PM") {
		if pm {
			return names.pm, len("AM/PM"), true
		}
		return names.am, len("AM/PM"), true
	}
	for _, f := range []struct{ token, am, pm string }{
		{"AM/PM", "AM", "PM"}, {"am/pm", "am", "pm"}, {"A/P", "A", "P"}, {"a/p", "a", "p"},
	} {
		if strings.HasPrefix(rest, f.token) {
			if pm {
				return f.pm, len(f.token), true
			}
			return f.am, len(f.token), true
		}
	}
	return "", 0, false
}
