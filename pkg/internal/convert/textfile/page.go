package textfile

import (
	"strings"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

// page is a character encoding a text is read in.
type page struct {
	// name is the encoding's name as a warning gives it.
	name string
	enc  encoding.Encoding
	// wide marks a code page of several bytes a character, in which most
	// texts of another encoding are not valid.
	wide bool
}

// The encodings a byte order mark names, and the code pages Windows gives
// the languages it does not write in windows1252.
var (
	utf16LE     = page{name: "UTF-16", enc: unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)}
	utf16BE     = page{name: "UTF-16", enc: unicode.UTF16(unicode.BigEndian, unicode.UseBOM)}
	windows874  = page{name: "Windows-874", enc: charmap.Windows874}
	windows1250 = page{name: "Windows-1250", enc: charmap.Windows1250}
	windows1251 = page{name: "Windows-1251", enc: charmap.Windows1251}
	windows1252 = page{name: "Windows-1252", enc: charmap.Windows1252}
	windows1253 = page{name: "Windows-1253", enc: charmap.Windows1253}
	windows1254 = page{name: "Windows-1254", enc: charmap.Windows1254}
	windows1255 = page{name: "Windows-1255", enc: charmap.Windows1255}
	windows1256 = page{name: "Windows-1256", enc: charmap.Windows1256}
	windows1257 = page{name: "Windows-1257", enc: charmap.Windows1257}
	windows1258 = page{name: "Windows-1258", enc: charmap.Windows1258}
	shiftJIS    = page{name: "Shift_JIS", enc: japanese.ShiftJIS, wide: true}
	windows949  = page{name: "Windows-949", enc: korean.EUCKR, wide: true}
	gb18030     = page{name: "GB18030", enc: simplifiedchinese.GB18030, wide: true}
	big5        = page{name: "Big5", enc: traditionalchinese.Big5, wide: true}
)

// languagePages are the code pages of the languages Windows writes in
// another than windows1252, by ISO 639 code. A language of several scripts
// takes the page of the one it is written in most; [pageOf] reads the others
// from the tag.
var languagePages = map[string]page{
	"cs": windows1250, "sk": windows1250, "pl": windows1250, "hu": windows1250, "sl": windows1250,
	"hr": windows1250, "sq": windows1250, "ro": windows1250, "bs": windows1250, "tk": windows1250,
	"ru": windows1251, "uk": windows1251, "be": windows1251, "bg": windows1251, "mk": windows1251,
	"sr": windows1251, "kk": windows1251, "ky": windows1251, "mn": windows1251, "tt": windows1251,
	"ba": windows1251, "tg": windows1251,
	"el": windows1253,
	"tr": windows1254, "az": windows1254, "uz": windows1254, "ku": windows1254,
	"he": windows1255, "iw": windows1255, "yi": windows1255,
	"ar": windows1256, "fa": windows1256, "ur": windows1256, "ug": windows1256, "ps": windows1256,
	"ckb": windows1256, "sd": windows1256,
	"et": windows1257, "lv": windows1257, "lt": windows1257,
	"vi": windows1258,
	"th": windows874,
	"ja": shiftJIS,
	"ko": windows949,
}

// pageOf returns the code page Windows writes the language of locale in, a
// BCP 47 tag in any case: windows1252 for a language it lists no other for
// and for "".
func pageOf(locale string) page {
	language, rest, _ := strings.Cut(strings.ToLower(locale), "-")
	script, region := "", ""
	for sub := range strings.SplitSeq(rest, "-") {
		switch {
		case len(sub) == 4 && script == "" && region == "":
			script = sub
		case len(sub) == 2 && region == "":
			region = sub
		}
	}
	switch {
	case language == "zh" && (script == "hant" || script == "" && (region == "tw" || region == "hk" || region == "mo")):
		return big5
	case language == "zh":
		return gb18030
	case script == "cyrl":
		return windows1251
	case script == "arab":
		return windows1256
	case language == "sr" && script == "latn":
		return windows1250
	}
	if p, ok := languagePages[language]; ok {
		return p
	}
	return windows1252
}
