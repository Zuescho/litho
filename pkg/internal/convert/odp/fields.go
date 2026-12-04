package odp

import (
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/models"
)

// fieldCode returns the format code a date or time field of data style
// name prints in: Impress shows a date or time field in one of its own
// formats, in the locale's words and order, and reads the data style
// only to choose which (ODF 1.3 Part 3, 7.3.2 and 7.3.3 leave a field's
// presentation to style:data-style-name; LibreOffice matches the style
// against the formats it writes for its fields). A style that matches
// none of them prints as itself.
//
// loc, when set, is the locale of a field in text that states no
// language ([office.FieldLocale]): a matched format takes that locale's
// code of the same format, and a field without a data style the
// locale's short date or default time, as Impress prints them under a
// locale; "" keeps the en-US codes below, and a field without a data
// style the slides' default.
//
// The formats, under the pinned image's locale, en-US: the numeric date
// of automatic order its short date (two-digit year, no leading zero:
// 12/4/26), of fixed order
// with a four-digit year; the date of an abbreviated month name, of a
// full month name, and of the full day of the week too; the time of
// hours and minutes, of seconds too, each with AM/PM or not, hours of two
// digits.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/numfmt.odp prints dd.mm.yyyy of automatic order
//     11/12/26, of fixed order 11/12/2026, "d. MMM yyyy" Nov 12, 2026,
//     "d. MMMM yyyy" November 12, 2026, "NNNN, d. MMMM yyyy" Thursday,
//     November 12, 2026, HH:MM:SS AM/PM of either order 09:37:29 AM,
//     HH:MM 09:37 and HH:MM AM/PM 09:37 AM.
func (r *reader) fieldCode(scope odf.Scope, name string, time bool, loc models.Locale) string {
	el := r.data.Element(scope, name)
	if el == nil {
		if code := r.data.Code(scope, name); code != "" || loc == "" {
			return code
		}
		if time {
			return numfmt.Code(loc, numfmt.CodeTime)
		}
		return numfmt.Code(loc, numfmt.CodeDateShort)
	}
	if code, index, ok := impressFormat(el); ok {
		if loc != "" {
			return numfmt.Code(loc, index)
		}
		return code
	}
	return r.data.Code(scope, name)
}

// impressFormat returns the format code of the Impress field format the
// date or time style el matches ([reader.fieldCode]) under en-US, and
// the numfmt code of that format in any locale.
func impressFormat(el *odf.Element) (string, int, bool) {
	var weekday, day, month, year, hours, minutes, seconds, ampm, other bool
	var dayLong, monthLong, monthText, yearLong, weekdayLong bool
	for _, c := range el.Children {
		if c.IsText() || c.Name.Space != odf.NSNumber {
			continue
		}
		long := c.A(odf.NSNumber, "style") == "long"
		switch c.Name.Local {
		case "day-of-week":
			weekday, weekdayLong = true, long
		case "day":
			day, dayLong = true, long
		case "month":
			month, monthLong, monthText = true, long, c.A(odf.NSNumber, "textual") == "true"
		case "year":
			year, yearLong = true, long
		case "hours":
			hours = true
		case "minutes":
			minutes = true
		case "seconds":
			seconds = true
		case "am-pm":
			ampm = true
		case "text":
		default:
			other = true
		}
	}
	if other {
		return "", 0, false
	}
	switch el.Name.Local {
	case "date-style":
		if hours || minutes || seconds || !day || !month || !year || !yearLong {
			return "", 0, false
		}
		switch {
		case weekday && weekdayLong && monthText && monthLong:
			return "dddd, mmmm d, yyyy", numfmt.CodeDateNNNNDMMMMYYYY, true
		case weekday:
			return "", 0, false
		case monthText && monthLong:
			return "mmmm d, yyyy", numfmt.CodeDateDMMMMYYYY, true
		case monthText:
			return "mmm d, yyyy", numfmt.CodeDateDMMMYYYY, true
		case dayLong && monthLong && el.A(odf.NSNumber, "automatic-order") == "true":
			return "m/d/yy", numfmt.CodeDateShort, true
		case dayLong && monthLong:
			return "mm/dd/yyyy", numfmt.CodeDateDDMMYYYY, true
		}
	case "time-style":
		if !hours || !minutes {
			return "", 0, false
		}
		code, index := "hh:mm", numfmt.CodeTimeHHMM
		if seconds {
			code, index = code+":ss", numfmt.CodeTimeHHMMSS
		}
		if ampm {
			code += " AM/PM"
			index = numfmt.CodeTimeHHMMAMPM
			if seconds {
				index = numfmt.CodeTimeHHMMSSAMPM
			}
		}
		return code, index, true
	}
	return "", 0, false
}
