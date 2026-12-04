package pdf

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/models"
)

// localeDate is the conversion date of the locale tests, a Wednesday
// afternoon.
var localeDate = time.Date(2026, 3, 4, 15, 7, 9, 0, time.UTC)

// TestConvert_LocaleFieldsODT locks WithLocale on the fields of an ODT that
// states no language: a date and a time without a data style, a data style
// of textual month and weekday, and a style that names its own language,
// which keeps it.
//
// # Corpus evidence
//
//   - probe, odt: gotenberg/gotenberg:9.10.3 posted locale de-DE prints
//     these fields 04.03.26, 15:07:09, "Mittwoch, 4. März 2026" and
//     "mercredi 4 mars 2026"; fr-FR 04/03/2026, 15:07:09, "mercredi, 4.
//     mars 2026" with the comma Writer drops; none 3/4/26 (litho writes
//     03/04/26), 15:07:09, "Wednesday, 4. March 2026".
func TestConvert_LocaleFieldsODT(t *testing.T) {
	t.Parallel()
	const number = `xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"`
	auto := `<number:date-style ` + number + ` style:name="N2"><number:day-of-week number:style="long"/><number:text>, </number:text><number:day/><number:text>. </number:text><number:month number:textual="true" number:style="long"/><number:text> </number:text><number:year number:style="long"/></number:date-style>` +
		`<number:date-style ` + number + ` style:name="N3" number:language="fr" number:country="FR"><number:day-of-week number:style="long"/><number:text> </number:text><number:day/><number:text> </number:text><number:month number:textual="true" number:style="long"/><number:text> </number:text><number:year number:style="long"/></number:date-style>`
	body := `<text:p>A <text:date/></text:p><text:p>B <text:time/></text:p>` +
		`<text:p>C <text:date style:data-style-name="N2"/></text:p><text:p>D <text:date style:data-style-name="N3"/></text:p>`
	src := wordODT(auto, body)
	fonts := WithConvertFontDirs(convertFontDir(t))
	for _, tc := range []struct {
		loc  models.Locale
		want string
	}{
		{"", "A 03/04/26 B 15:07:09 C Wednesday, 4. March 2026 D mercredi 4 mars 2026"},
		{models.LocaleEnUS, "A 03/04/26 B 15:07:09 C Wednesday, 4. March 2026 D mercredi 4 mars 2026"},
		{models.LocaleDeDE, "A 04.03.26 B 15:07:09 C Mittwoch, 4. März 2026 D mercredi 4 mars 2026"},
		{models.LocaleFrFR, "A 04/03/2026 B 15:07:09 C mercredi, 4. mars 2026 D mercredi 4 mars 2026"},
		{models.LocaleJaJP, "A 03/04/26 B 15:07:09 C Wednesday, 4. March 2026 D mercredi 4 mars 2026"},
	} {
		got, _ := pagesText(t, FromODT(strings.NewReader(src), fonts, WithDate(localeDate), WithLocale(tc.loc)))
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%q: %q, want %q", tc.loc, got, tc.want)
		}
	}
	// A document whose default style states en-US keeps its formats.
	stated := strings.Replace(src, `<office:automatic-styles>`, `<office:styles><style:default-style style:family="paragraph"><style:text-properties fo:language="en" fo:country="US"/></style:default-style></office:styles><office:automatic-styles>`, 1)
	got, _ := pagesText(t, FromODT(strings.NewReader(stated), fonts, WithDate(localeDate), WithLocale(models.LocaleDeDE)))
	if want := "A 03/04/26 B 15:07:09 C Wednesday, 4. March 2026 D mercredi 4 mars 2026"; strings.Join(got, " ") != want {
		t.Errorf("stated en-US: %q, want %q", got, want)
	}
	// A document whose default style states de-DE formats in German,
	// whatever the locale, and a span of fr-FR in French.
	german := strings.Replace(stated, `fo:language="en" fo:country="US"`, `fo:language="de" fo:country="DE"`, 1)
	german = strings.Replace(german, `<text:p>B <text:time/></text:p>`, `<text:p>B <text:span text:style-name="FR"><text:date/></text:span></text:p>`, 1)
	german = strings.Replace(german, `</office:automatic-styles>`, `<style:style style:name="FR" style:family="text"><style:text-properties fo:language="fr" fo:country="FR"/></style:style></office:automatic-styles>`, 1)
	for _, loc := range []models.Locale{"", models.LocaleFrFR} {
		got, _ = pagesText(t, FromODT(strings.NewReader(german), fonts, WithDate(localeDate), WithLocale(loc)))
		if want := "A 04.03.26 B 04/03/2026 C Mittwoch, 4. März 2026 D mercredi 4 mars 2026"; strings.Join(got, " ") != want {
			t.Errorf("stated de-DE under %q: %q, want %q", loc, got, want)
		}
	}
}

// TestConvert_LocaleFieldsDOCX locks WithLocale on the DATE and TIME
// fields of a DOCX that states no language.
//
// # Corpus evidence
//
//   - probe, docx: gotenberg/gotenberg:9.10.3 posted locale de-DE prints
//     DATE 30.11.26, TIME 21:32:56 and DATE \@ "dddd, d MMMM yyyy"
//     "Montag, 30 November 2026"; fr-FR 30/11/2026 and "lundi, 30
//     novembre 2026"; ja-JP as without a locale.
func TestConvert_LocaleFieldsDOCX(t *testing.T) {
	t.Parallel()
	fld := func(code string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` + code + ` </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>X</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	body := `<w:p><w:r><w:t xml:space="preserve">A </w:t></w:r>` + fld("DATE") + `</w:p>` +
		`<w:p><w:r><w:t xml:space="preserve">B </w:t></w:r>` + fld("TIME") + `</w:p>` +
		`<w:p><w:r><w:t xml:space="preserve">C </w:t></w:r>` + fld(`DATE \@ "dddd, d MMMM yyyy h:mm AM/PM"`) + `</w:p>`
	fonts := WithConvertFontDirs(convertFontDir(t))
	for _, tc := range []struct {
		loc  models.Locale
		want string
	}{
		{"", "A 3/4/2026 B 3:07 PM C Wednesday, 4 March 2026 3:07 PM"},
		{models.LocaleDeDE, "A 04.03.26 B 15:07:09 C Mittwoch, 4 März 2026 3:07 nachm."},
		{models.LocaleFrFR, "A 04/03/2026 B 15:07:09 C mercredi, 4 mars 2026 3:07 PM"},
		{models.LocaleJaJP, "A 3/4/2026 B 3:07 PM C Wednesday, 4 March 2026 3:07 PM"},
	} {
		got, _ := pagesText(t, FromDOCX(bytes.NewReader(wordDOCX(t, body)), fonts, WithDate(localeDate), WithLocale(tc.loc)))
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%q: %q, want %q", tc.loc, got, tc.want)
		}
	}
}

// TestConvert_LocaleFieldsODP locks WithLocale on the fields of a deck
// that states no language: Impress's formats in the locale.
//
// # Corpus evidence
//
//   - probe, odp: gotenberg/gotenberg:9.10.3 posted locale de-DE prints a
//     date and a time without a data style and a long date with the day's
//     name 30.11.26, 21:32:06 and "Montag, 30. November 2026"; fr-FR
//     30/11/2026, 21:32:06 and "lundi 30 novembre 2026"; none 11/30/26,
//     09:32:06 PM and "Monday, November 30, 2026".
func TestConvert_LocaleFieldsODP(t *testing.T) {
	t.Parallel()
	const number = `xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"`
	auto := pageLayout("PM1", "28cm", "15.75cm", "") +
		`<number:date-style ` + number + ` style:name="N2"><number:day-of-week number:style="long"/><number:text>, </number:text><number:day/><number:text>. </number:text><number:month number:textual="true" number:style="long"/><number:text> </number:text><number:year number:style="long"/></number:date-style>`
	page := `<draw:page draw:name="S1" draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="20cm" svg:height="6cm"><draw:text-box>` +
		`<text:p>A <text:date/></text:p><text:p>B <text:time/></text:p><text:p>C <text:date style:data-style-name="N2"/></text:p></draw:text-box></draw:frame></draw:page>`
	src := flatODF("presentation", auto, `<style:master-page style:name="Default" style:page-layout-name="PM1"/>`, `<office:presentation>`+page+`</office:presentation>`)
	// A default style that states no language.
	src = strings.Replace(src, `<office:automatic-styles>`, `<office:styles><style:default-style style:family="graphic"><style:text-properties fo:font-size="18pt"/></style:default-style></office:styles><office:automatic-styles>`, 1)
	fonts := WithConvertFontDirs(convertFontDir(t))
	date := time.Date(2026, 11, 30, 21, 32, 6, 0, time.UTC)
	for _, tc := range []struct {
		loc  models.Locale
		want string
	}{
		{"", "A 11/30/26 B 09:32:06 PM C Monday, November 30, 2026"},
		{models.LocaleDeDE, "A 30.11.26 B 21:32:06 C Montag, 30. November 2026"},
		{models.LocaleFrFR, "A 30/11/2026 B 21:32:06 C lundi 30 novembre 2026"},
	} {
		got, _ := pagesText(t, FromODP(strings.NewReader(src), fonts, WithDate(date), WithLocale(tc.loc)))
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%q: %q, want %q", tc.loc, got, tc.want)
		}
	}
	// A deck whose default style states de-DE formats in German, whatever
	// the locale.
	german := strings.Replace(src, `<style:text-properties fo:font-size="18pt"/>`, `<style:text-properties fo:font-size="18pt" fo:language="de" fo:country="DE"/>`, 1)
	for _, loc := range []models.Locale{"", models.LocaleFrFR} {
		got, _ := pagesText(t, FromODP(strings.NewReader(german), fonts, WithDate(date), WithLocale(loc)))
		if want := "A 30.11.26 B 21:32:06 C Montag, 30. November 2026"; strings.Join(got, " ") != want {
			t.Errorf("stated de-DE under %q: %q, want %q", loc, got, want)
		}
	}
}
