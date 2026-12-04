package docx

import (
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/models"
)

func TestFormatPicture(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 3, 4, 15, 7, 9, 0, time.UTC)
	for _, tc := range []struct{ picture, want string }{
		{"M/d/yyyy", "3/4/2026"},
		{"MM/dd/yy", "03/04/26"},
		{"dddd, MMMM d, yyyy", "Wednesday, March 4, 2026"},
		{"ddd d MMM yyyy", "Wed 4 Mar 2026"},
		{"yyyy-MM-dd", "2026-03-04"},
		{"h:mm AM/PM", "3:07 PM"},
		{"hh:mm:ss am/pm", "03:07:09 pm"},
		{"HH:mm", "15:07"},
		{"H'h'mm", "15h07"},
		{"h:mm A/P", "3:07 P"},
		{"'Day' d", "Day 4"},
		{"d 'unterminated", "4 unterminated"},
	} {
		if got := formatPicture(at, tc.picture, nil); got != tc.want {
			t.Errorf("formatPicture(%q) = %q, want %q", tc.picture, got, tc.want)
		}
	}
	if got := formatPicture(time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC), "h:mm AM/PM", nil); got != "12:05 AM" {
		t.Errorf("midnight = %q, want 12:05 AM", got)
	}
}

func TestDateFields(t *testing.T) {
	t.Parallel()
	complexField := func(lock, instr, cached string) string {
		return `<w:p><w:r><w:fldChar w:fldCharType="begin"` + lock + `/></w:r><w:r><w:instrText xml:space="preserve">` + instr +
			`</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + cached +
			`</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	}
	simpleField := func(attrs, instr, cached string) string {
		return `<w:p><w:fldSimple w:instr="` + instr + `"` + attrs + `><w:r><w:t>` + cached + `</w:t></w:r></w:fldSimple></w:p>`
	}
	date := time.Date(2026, 11, 11, 19, 35, 20, 0, time.FixedZone("", -5*3600))
	for _, tc := range []struct {
		name, body, without, with string
	}{
		{"DATE with a picture", complexField("", ` DATE \@ "MMMM d, yyyy" `, "January 1, 2020"), "January 1, 2020", "November 11, 2026"},
		{"DATE without a picture", complexField("", ` DATE \* MERGEFORMAT `, "1/1/2020"), "1/1/2020", "11/11/2026"},
		{"TIME", complexField("", ` TIME `, "9:00 AM"), "9:00 AM", "7:35 PM"},
		{"PRINTDATE", complexField("", ` PRINTDATE `, "0/0/0000 0:00:00 AM"), "0/0/0000 0:00:00 AM", "11/11/2026 7:35:20 PM"},
		{"CREATEDATE keeps its result", complexField("", ` CREATEDATE \@ "yyyy" `, "2019"), "2019", "2019"},
		{"SAVEDATE keeps its result", complexField("", ` SAVEDATE `, "2/3/2019"), "2/3/2019", "2/3/2019"},
		{"locked field", complexField(` w:fldLock="1"`, ` DATE \@ "yyyy" `, "2020"), "2020", "2020"},
		{"Hijri date", complexField("", ` DATE \h `, "cached"), "cached", "cached"},
		{"simple field", simpleField("", ` DATE \@ &quot;yyyy-MM-dd&quot; `, "2020-01-01"), "2020-01-01", "2026-11-11"},
		{"locked simple field", simpleField(` w:fldLock="true"`, ` DATE `, "1/1/2020"), "1/1/2020", "1/1/2020"},
	} {
		for _, c := range []struct {
			date time.Time
			want string
		}{{time.Time{}, tc.without}, {date, tc.with}} {
			b := buildWith(t, tc.body, nil, office.Options{PrintDate: c.date})
			if got := textOf(b.root); got != c.want {
				t.Errorf("%s at %v: %q, want %q", tc.name, c.date, got, c.want)
			}
		}
	}
}

// TestDateFields_TextLanguage locks the language a date field updated at
// the conversion date formats in: the language its run states, else the
// document's default run language, else the locale; en-US and a theme
// font language alone keep Word's en-US pictures.
//
// # Corpus evidence
//
//   - probe, docx: gotenberg/gotenberg:9.10.3 prints DATE, TIME, DATE \@
//     "dddd, d MMMM yyyy" and TIME \@ "h:mm AM/PM" in a de-DE run 04.12.26,
//     13:19:55, "Freitag, 4 Dezember 2026" and "1:19 nachm.", in a fr-FR
//     run 04/12/2026 and "vendredi, 4 décembre 2026", in an es-ES run
//     4/12/26 and "1:19 p. m.", in a ru-RU run 4.12.26 and "пятница, 4
//     декабря 2026"; the same de-DE and fr-FR values in a document whose
//     default run language says so and whose runs state none.
func TestDateFields_TextLanguage(t *testing.T) {
	t.Parallel()
	fld := func(lang, instr string) string {
		rpr := ""
		if lang != "" {
			rpr = `<w:rPr><w:lang w:val="` + lang + `"/></w:rPr>`
		}
		return `<w:p><w:r>` + rpr + `<w:fldChar w:fldCharType="begin"/></w:r><w:r>` + rpr + `<w:instrText xml:space="preserve"> ` + instr +
			` </w:instrText></w:r><w:r>` + rpr + `<w:fldChar w:fldCharType="separate"/></w:r><w:r>` + rpr + `<w:t>X</w:t></w:r><w:r>` + rpr +
			`<w:fldChar w:fldCharType="end"/></w:r></w:p>`
	}
	fields := func(lang string) string {
		return fld(lang, "DATE") + fld(lang, "TIME") + fld(lang, `DATE \@ "dddd, d MMMM yyyy"`) + fld(lang, `TIME \@ "h:mm AM/PM"`) +
			`<w:p><w:fldSimple w:instr=" DATE "><w:r>` + func() string {
			if lang == "" {
				return ""
			}
			return `<w:rPr><w:lang w:val="` + lang + `"/></w:rPr>`
		}() + `<w:t>X</w:t></w:r></w:fldSimple></w:p>`
	}
	styles := func(lang string) map[string]string {
		s := stylesPart("")
		if lang != "" {
			s = strings.Replace(s, `<w:sz w:val="20"/>`, `<w:sz w:val="20"/><w:lang w:val="`+lang+`"/>`, 1)
		}
		return map[string]string{"word/styles.xml": s}
	}
	date := time.Date(2026, 12, 4, 13, 19, 55, 0, time.UTC)
	for _, tc := range []struct {
		name, run, def string
		loc            models.Locale
		want           []string
	}{
		{"de-DE run", "de-DE", "", "", []string{"04.12.26", "13:19:55", "Freitag, 4 Dezember 2026", "1:19 nachm.", "04.12.26"}},
		{"fr-FR run", "fr-FR", "", "", []string{"04/12/2026", "13:19:55", "vendredi, 4 décembre 2026", "1:19 PM", "04/12/2026"}},
		{"es-ES run", "es-ES", "", "", []string{"4/12/26", "13:19:55", "viernes, 4 diciembre 2026", "1:19 p.\u00a0m.", "4/12/26"}},
		{"ru-RU run", "ru-RU", "", "", []string{"4.12.26", "13:19:55", "пятница, 4 декабря 2026", "1:19 PM", "4.12.26"}},
		{"en-US run under a locale", "en-US", "", models.LocaleDeDE, []string{"12/4/2026", "1:19 PM", "Friday, 4 December 2026", "1:19 PM", "12/4/2026"}},
		{"de-DE default", "", "de-DE", "", []string{"04.12.26", "13:19:55", "Freitag, 4 Dezember 2026", "1:19 nachm.", "04.12.26"}},
		{"fr-FR run in a de-DE document", "fr-FR", "de-DE", "", []string{"04/12/2026", "13:19:55", "vendredi, 4 décembre 2026", "1:19 PM", "04/12/2026"}},
		{"nothing stated, a locale", "", "", models.LocaleFrFR, []string{"04/12/2026", "13:19:55", "vendredi, 4 décembre 2026", "1:19 PM", "04/12/2026"}},
	} {
		b := buildWith(t, fields(tc.run), styles(tc.def), office.Options{PrintDate: date, Locale: tc.loc})
		if got := textOf(b.root); got != strings.Join(tc.want, "") {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestMonthCase locks the case of a picture's month names, by
// LibreOffice's rule.
func TestMonthCase(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		picture string
		want    int
	}{
		{"dddd, d MMMM yyyy", casePartitive},
		{"MMMM d, yyyy", caseGenitive},
		{"MMMM yyyy", caseNominative},
		{"d. MMMM yyyy", casePartitive},
		{"d.MMMM yyyy", caseNominative},
		{"d MMMM-yyyy", caseNominative},
		{"d MMM'.' yy", caseNominative},
		{"dd/MM/yyyy", caseNominative},
		{"h:mm AM/PM d MMMM", casePartitive},
	} {
		if got := monthCase(tc.picture); got != tc.want {
			t.Errorf("monthCase(%q) = %d, want %d", tc.picture, got, tc.want)
		}
	}
}
