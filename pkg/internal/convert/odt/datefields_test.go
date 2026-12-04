package odt

import (
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestConvert_DateFields locks the date and time fields of a text
// document: shown on the conversion date unless text:fixed holds them and
// their value reads as a date, which they show whatever the date.
//
// # Corpus evidence
//
//   - probe, odt: gotenberg/gotenberg:9.10.3 prints a fixed text:date of
//     value 2026-03-04 and saved text "X" 3/4/26, a fixed one without a
//     value and a fixed text:time whose value is a duration on the moment
//     of the conversion.
func TestConvert_DateFields(t *testing.T) {
	auto := `<number:date-style style:name="N1"><number:year number:style="long"/><number:text>-</number:text><number:month number:style="long"/><number:text>-</number:text><number:day number:style="long"/></number:date-style>` +
		`<number:date-style style:name="N2"><number:day-of-week number:style="long"/><number:text>, </number:text><number:month number:textual="true" number:style="long"/><number:text> </number:text><number:day/><number:text>, </number:text><number:year number:style="long"/></number:date-style>` +
		`<number:time-style style:name="N3"><number:hours number:style="long"/><number:text>:</number:text><number:minutes number:style="long"/></number:time-style>`
	date := time.Date(2026, 11, 11, 19, 35, 20, 0, time.FixedZone("", 2*3600))
	cases := []struct {
		name, field, without, with string
	}{
		{"date without a style", `<text:date text:date-value="2020-05-06">05/06/20</text:date>`, "05/06/20", "11/11/26"},
		{"date in a style", `<text:date style:data-style-name="N1" text:date-value="2020-05-06">2020-05-06</text:date>`, "2020-05-06", "2026-11-11"},
		{"date with names", `<text:date style:data-style-name="N2">saved</text:date>`, "saved", "Wednesday, November 11, 2026"},
		{"fixed date without a value", `<text:date text:fixed="true" style:data-style-name="N1">2020-05-06</text:date>`, "2020-05-06", "2026-11-11"},
		{"fixed date", `<text:date text:fixed="true" text:date-value="2026-03-04">X</text:date>`, "3/4/26", "3/4/26"},
		{"fixed date in a style", `<text:date text:fixed="true" style:data-style-name="N2" text:date-value="2026-03-04">X</text:date>`, "Wednesday, March 4, 2026", "Wednesday, March 4, 2026"},
		{"fixed adjusted date", `<text:date text:fixed="true" style:data-style-name="N1" text:date-value="2026-03-04T10:11:12" text:date-adjust="P1D">X</text:date>`, "2026-03-05", "2026-03-05"},
		{"fixed time", `<text:time text:fixed="true" text:time-value="2026-03-04T10:11:12">X</text:time>`, "10:11:12", "10:11:12"},
		{"fixed time of a duration", `<text:time text:fixed="true" text:time-value="PT10H11M12S">X</text:time>`, "X", "19:35:20"},
		{"adjusted date", `<text:date style:data-style-name="N1" text:date-adjust="-P1Y2M3D">x</text:date>`, "x", "2025-09-08"},
		{"time without a style", `<text:time text:time-value="10:20:30">10:20:30</text:time>`, "10:20:30", "19:35:20"},
		{"time in a style", `<text:time style:data-style-name="N3">10:20</text:time>`, "10:20", "19:35"},
		{"adjusted time", `<text:time style:data-style-name="N3" text:time-adjust="PT1H30M">x</text:time>`, "x", "21:05"},
		{"fixed time without a value", `<text:time text:fixed="true">10:20:30</text:time>`, "10:20:30", "19:35:20"},
		{"unread adjustment", `<text:date style:data-style-name="N1" text:date-adjust="soon">x</text:date>`, "x", "2026-11-11"},
		{"print date keeps its metadata", `<text:print-date style:data-style-name="N1">2019-01-01</text:print-date>`, "2019-01-01", "2019-01-01"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, c := range []struct {
				date time.Time
				want string
			}{{time.Time{}, tc.without}, {date, tc.with}} {
				res := convertDoc(t, doc{contentAuto: auto, body: `<text:p>` + tc.field + `</text:p>`}.pack(t), office.Options{PrintDate: c.date})
				if got := docText(res); got != c.want {
					t.Errorf("date %v: text = %q, want %q", c.date, got, c.want)
				}
			}
		})
	}
}

// TestAdjusted_TimePastDuration leaves a date whose time adjustment a
// time.Duration cannot hold as it is: 50,000,000 hours, within the days
// the adjustment allows, overflowed into a date thousands of years off.
func TestAdjusted_TimePastDuration(t *testing.T) {
	t.Parallel()
	date := time.Date(2026, 11, 11, 19, 35, 20, 0, time.UTC)
	if got := adjusted(date, "PT50000000H"); !got.Equal(date) {
		t.Errorf("PT50000000H gives %v, want %v", got, date)
	}
	if got, want := adjusted(date, "-PT2000000H"), date.Add(-2_000_000*time.Hour); !got.Equal(want) {
		t.Errorf("-PT2000000H gives %v, want %v", got, want)
	}
}
