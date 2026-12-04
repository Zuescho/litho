package office

import (
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestFieldLocale locks when a locale formats the fields of a text
// document or a deck: a Western locale other than en-US, in text that
// states no language.
func TestFieldLocale(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		loc  models.Locale
		lang string
		want models.Locale
	}{
		{models.LocaleDeDE, "", models.LocaleDeDE},
		{models.LocaleFrFR, "", models.LocaleFrFR},
		{models.LocaleRuRU, "", models.LocaleRuRU},
		{models.LocaleDeDE, "en-US", ""},
		{models.LocaleDeDE, "de", ""},
		{models.LocaleEnUS, "", ""},
		{"", "", ""},
		{models.LocaleJaJP, "", ""},
		{models.LocaleArSA, "", ""},
		{models.LocaleHiIN, "", ""},
		{models.LocaleThTH, "", ""},
		{"xx-XX", "", ""},
	} {
		if got := FieldLocale(tc.loc, tc.lang); got != tc.want {
			t.Errorf("FieldLocale(%q, %q) = %q, want %q", tc.loc, tc.lang, got, tc.want)
		}
	}
}

func TestTextLocale(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		loc  models.Locale
		lang string
		want models.Locale
	}{
		{"", "de-DE", models.LocaleDeDE},
		{models.LocaleFrFR, "de", models.LocaleDeDE},
		{models.LocaleDeDE, "fr-FR", models.LocaleFrFR},
		{models.LocaleDeDE, "en-US", ""},
		{models.LocaleDeDE, "xx-XX", ""},
		{models.LocaleDeDE, "", models.LocaleDeDE},
		{models.LocaleJaJP, "", ""},
		{"", "", ""},
	} {
		if got := TextLocale(tc.loc, tc.lang); got != tc.want {
			t.Errorf("TextLocale(%q, %q) = %q, want %q", tc.loc, tc.lang, got, tc.want)
		}
	}
}
