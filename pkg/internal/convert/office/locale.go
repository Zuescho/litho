package office

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/models"
)

// FieldLocale returns the locale a field of a text document or a deck
// formats in when the text it sits in states the language lang: "" for
// any stated language, which keeps the field's formats as they are without
// a locale, else loc when it is a locale other than en-US whose language
// LibreOffice writes in the Western script type, else "".
//
// LibreOffice gives the locale to a document that states no language as
// its Western default language when the locale's language is a Western
// one, and as its Asian or complex default language otherwise: the text
// of fields, in Latin script, keeps the Western default, en-US (i18nlangtag
// MsLangId::getScriptType).
//
// # Corpus evidence
//
//   - probe, odt: gotenberg/gotenberg:9.10.3 posted locale de-DE prints a
//     date field of a document that states no language 04.03.26, fr-FR
//     04/03/2026, ru-RU 30.11.26 with Russian names, and ja-JP, zh-CN,
//     ko-KR, ar-SA, he-IL, hi-IN and th-TH as without a locale, 3/4/26; a
//     document whose default style states en-US prints 3/4/26 under de-DE.
//   - probe, odp, docx and pptx: the same of their date fields.
func FieldLocale(loc models.Locale, lang string) models.Locale {
	if lang != "" || numfmt.IsDefault(loc) || !numfmt.Known(loc) {
		return ""
	}
	primary, _, _ := strings.Cut(string(loc), "-")
	if nonWestern[primary] {
		return ""
	}
	return loc
}

// nonWestern holds the languages of the models Locale constants that
// LibreOffice writes in the Asian or the complex script type
// (i18nlangtag's MsLangId::getScriptType): Chinese, Japanese and Korean;
// Arabic, Hebrew, Yiddish, the Indic, Thai, Lao, Khmer, Tibetan, Burmese,
// Persian, Urdu, Uyghur and Dhivehi scripts.
var nonWestern = map[string]bool{
	"zh": true, "ja": true, "ko": true,
	"ar": true, "he": true, "yi": true, "fa": true, "ur": true, "ug": true, "dv": true,
	"hi": true, "mr": true, "ne": true, "mai": true, "sat": true, "yom": true,
	"bn": true, "pa": true, "gu": true, "or": true, "ta": true, "te": true, "kn": true, "ml": true,
	"th": true, "lo": true, "km": true, "bo": true, "dz": true, "my": true,
}
