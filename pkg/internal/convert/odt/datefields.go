package odt

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// Default codes of a date or time field that names no data style.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice 26.8 (the pinned gotenberg/gotenberg:9.0.0
//     image) prints an en-US text:date without a data style as
//     11/11/26 and a text:time as 19:35:20.
//   - probe, odt: gotenberg/gotenberg:9.10.3 prints the date without a
//     data style 3/4/26 and 12/4/26: no leading zero.
const (
	defaultDateCode = "m/d/yy"
	defaultTimeCode = "hh:mm:ss"
)

// maxAdjustDays bounds the shift a text:date-adjust or text:time-adjust
// applies, in days: 3,660,000, about 10,000 years. Anti-DoS guard, not
// spec-mandated: past it the date leaves the range a data style prints,
// and the shift is ignored.
const maxAdjustDays = 3_660_000

// durationRE matches an XML Schema duration (ODF 1.3, Part 3, 19.369 and
// 19.375 take one): sign, years, months, days, hours, minutes, seconds.
var durationRE = regexp.MustCompile(`^(-)?P(?:(\d{1,9})Y)?(?:(\d{1,9})M)?(?:(\d{1,9})D)?(?:T(?:(\d{1,9})H)?(?:(\d{1,9})M)?(?:(\d{1,9})(?:\.\d+)?S)?)?$`)

// dateField returns what a text:date or text:time (ODF 1.3, Part 3, 7.3.2
// and 7.3.3) shows, shifted by its text:date-adjust or text:time-adjust,
// in its data style, or a default one, in the language of the text it
// sits in ([office.TextLocale]): a field text:fixed holds shows the
// moment its text:date-value or text:time-value states (19.873, 19.878),
// whatever the conversion date; any other field, and a fixed one whose
// value does not read as a date, shows the conversion date, the moment
// Writer prints it. false without a conversion date for those, which
// show the content the document saved.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice 26.8 prints a text:date and a text:time
//     that are not fixed on the moment of the conversion, a date adjusted
//     by P1D a day later; a text:print-date or text:creation-date shows
//     the document's metadata, not that moment.
//   - probe, odt: gotenberg/gotenberg:9.10.3 prints fixed fields whose
//     saved text is "X" from their values: a date of value 2026-03-04
//     3/4/26 without a data style, "Wednesday, 4 March 2026" in a long
//     one, 04.03.26 in a de-DE span, 3/5/26 adjusted by P1D; a time of
//     value 2026-03-04T10:11:12 10:11:12, 10h11 in a style of hours and
//     minutes; a fixed date without a value, and a time whose value is a
//     duration, on the moment of the conversion.
func (b *builder) dateField(c *odf.Element, lang string) (string, bool) {
	t, ok := fixedValue(c)
	if !ok {
		if b.date.IsZero() {
			return "", false
		}
		t = b.date
	}
	loc := office.TextLocale(b.locale, lang)
	code := defaultDateCode
	if loc != "" {
		code = numfmt.Code(loc, numfmt.CodeDateShort)
	}
	adjust := c.A(odf.NSText, "date-adjust")
	if c.Name.Local == "time" {
		code, adjust = defaultTimeCode, c.A(odf.NSText, "time-adjust")
		if loc != "" {
			code = numfmt.Code(loc, numfmt.CodeTimeHHMMSS)
		}
	}
	if adjust != "" {
		t = adjusted(t, adjust)
	}
	v := numfmt.Value{Kind: numfmt.Number, Number: serial(t)}
	if s, ok := b.formatValue(c.A(odf.NSStyle, "data-style-name"), v, loc); ok {
		return s, true
	}
	f, err := numfmt.Parse(code)
	if err != nil {
		// The default codes are constants that parse, and so are the
		// locales' codes, which numfmt's tests parse.
		return "", false
	}
	return f.WithLocale(loc).Apply(v).Text, true
}

// fixedValue returns the moment a text:date or text:time that text:fixed
// holds states, its text:date-value or text:time-value read as an XML
// Schema date or dateTime, its fraction and zone left out; false for a
// field that is not fixed or whose value does not read so.
func fixedValue(c *odf.Element) (time.Time, bool) {
	if c.A(odf.NSText, "fixed") != "true" {
		return time.Time{}, false
	}
	v := c.A(odf.NSText, c.Name.Local+"-value")
	if i := strings.IndexAny(v, ".Z+"); i >= 0 {
		v = v[:i]
	}
	if i := strings.LastIndexByte(v, '-'); i > len("2006-01-02") {
		v = v[:i]
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// adjusted returns t shifted by the XML Schema duration d, t itself for
// a duration it does not read, one past [maxAdjustDays] or one whose
// hours, minutes and seconds a time.Duration cannot hold.
func adjusted(t time.Time, d string) time.Time {
	m := durationRE.FindStringSubmatch(d)
	if m == nil {
		return t
	}
	var n [6]int64
	for i := range n {
		if m[i+2] != "" {
			// The pattern matched at most nine digits, which always parse.
			n[i], _ = strconv.ParseInt(m[i+2], 10, 64)
		}
	}
	if days := n[0]*366 + n[1]*31 + n[2] + n[3]/24 + n[4]/1440 + n[5]/86400; days > maxAdjustDays {
		return t
	}
	secs := n[3]*3600 + n[4]*60 + n[5]
	if secs > maxDurationSeconds {
		return t
	}
	sign := 1
	if m[1] == "-" {
		sign = -1
	}
	t = t.AddDate(sign*int(n[0]), sign*int(n[1]), sign*int(n[2])) // fits int: each at most maxAdjustDays, checked above
	return t.Add(time.Duration(sign) * time.Duration(secs) * time.Second)
}

// maxDurationSeconds is the most seconds a time.Duration holds, some 292
// years.
const maxDurationSeconds = math.MaxInt64 / int64(time.Second)

// serialNudge is added to a serial's time of day, in seconds: a serial
// of this century holds its time of day to about 0.6 microseconds, and a
// data style showing whole seconds cuts the time to the second, so the
// nudge keeps the binary error from cutting a whole second short.
const serialNudge = 2e-6

// serial returns the wall-clock date and time t reads in its own location
// as days since [nullDate].
func serial(t time.Time) float64 {
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	days := math.Round(day.Sub(nullDate).Hours() / 24)
	secs := float64(t.Hour()*3600+t.Minute()*60+t.Second()) + float64(t.Nanosecond())/1e9
	return days + (secs+serialNudge)/86400
}
