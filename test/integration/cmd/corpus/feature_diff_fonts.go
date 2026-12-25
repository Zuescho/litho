package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/width"

	"github.com/gotenberg/litho/pkg/pdf"
)

// metricReferenceFontsMissing counts the fixtures the diff cell leaves
// unscored because their reference draws a face no fixture font draws as it
// does (see [missingReferenceFaces]). An inventory, not gated.
const metricReferenceFontsMissing = "reference_fonts_missing"

// baseFontPattern matches the /BaseFont entry of a font dictionary written
// outside an object stream, capturing the name's bytes as the file spells
// them (ISO 32000-1, 7.3.5: a name ends at white space or a delimiter).
var baseFontPattern = regexp.MustCompile(`/BaseFont\s*/([^\s/\[\]<>(){}%]+)`)

// referenceFonts lists the faces a reference PDF's fonts name by their
// /BaseFont (ISO 32000-1, 9.6 and 9.7), without the subset tag (9.6.4),
// distinct and sorted. litho reads the file and rewrites it whole at PDF 1.4,
// which has no object streams, so every font dictionary is written where the
// names are read from.
func referenceFonts(ctx context.Context, path string) ([]string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // provisioned reference under the corpus testdata root
	if err != nil {
		return nil, err
	}
	r, err := pdf.Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	defer r.Close()
	w := pdf.NewWriter(r, pdf.WithFullRewrite(), pdf.WithVersion("1.4"))
	defer w.Close() //nolint:errcheck // Close removes temp files; a failure leaves one behind and changes no output
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		return nil, fmt.Errorf("rewrite: %w", err)
	}
	seen := map[string]bool{}
	var faces []string
	for _, m := range baseFontPattern.FindAllSubmatch(out.Bytes(), -1) {
		name := stripSubsetTag(decodeName(string(m[1])))
		if name != "" && !seen[name] {
			seen[name] = true
			faces = append(faces, name)
		}
	}
	slices.Sort(faces)
	return faces, nil
}

// decodeName decodes the #xx escapes of a name's bytes (ISO 32000-1,
// 7.3.5). A malformed escape is kept as written.
func decodeName(s string) string {
	if !strings.Contains(s, "#") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// stripSubsetTag removes the six capital letters and plus sign a subset
// font's name starts with (ISO 32000-1, 9.6.4).
func stripSubsetTag(name string) string {
	if len(name) > 7 && name[6] == '+' {
		for i := range 6 {
			if name[i] < 'A' || name[i] > 'Z' {
				return name
			}
		}
		return name[7:]
	}
	return name
}

// fourStyles are the styles a metric-compatible stand-in covers: regular,
// bold, italic and bold italic, as a PostScript name's style part reads
// once folded.
var fourStyles = []string{"", "bold", "italic", "bolditalic", "oblique", "boldoblique"}

// standIn is the fixture family that draws a face the fixture fonts lack,
// as a PostScript name's family part reads once folded, and the styles it
// stands in for.
type standIn struct {
	family string
	styles []string
	// differ holds, by style, the characters the stand-in sets at another
	// advance than the face it stands for: a reference that draws one of
	// them in the face is not judged.
	differ map[string]coverage
	// wide limits the stand-in to the space and the characters of East
	// Asian width wide or fullwidth (UAX #11), the only ones whose
	// advances it is known to share.
	wide bool
}

// standIns maps the faces the fixture fonts have a metric-compatible stand-in
// for, by folded family. Carlito for Calibri and Caladea for Cambria, each in
// four styles only (Calibri Light is another family's metrics), Liberation
// Sans, Serif and Mono for Arial, Times New Roman and Courier New, and for
// Helvetica, Times and Courier, the standard 14 fonts whose metrics those
// three share, are the substitutions of the Gotenberg image's fontconfig
// (conf.d/30-metric-aliases.conf). The others are the free faces that carry
// the advances of Microsoft faces, the formats Microsoft Office judges are
// converted with ([officeEquivalentDirs]) or the image holds: each in the
// styles whose advances were compared, and never for a character it sets
// otherwise. A family the fixture fonts hold takes none: the formats
// Microsoft Office judges are converted with Courier New itself
// ([coreFontsDir]), the others with Liberation Mono for it, as their
// references draw it.
//
// # Corpus evidence
//
//   - The Office references of the 315 documents no fixture font drew as
//     they do: the advance of every character a print draws in a face,
//     read from the program it embeds, against each stand-in's, within
//     1/1000 em. Gelasio 1.008 equals Georgia regular 89 of 89, bold 59 of
//     59, bold italic 45 of 45, italic 57 of 58 (Ö); Selawik 1.01 Segoe UI
//     64 of 64, bold 17 of 17, light 4 of 4, semilight 1 of 1; Wine's
//     Tahoma 77 of 77, lacking the 40 Thai characters two references
//     draw; Comic Relief 1.300 Comic Sans MS 32 of 32; URW
//     Gothic Century Gothic 48 of 48, bold 35 of 36 (#); C059 Century
//     Schoolbook 58 of 58 and bold 27 of 27; URW Bookman for Bookman Old
//     Style 26 of 26 and bold 17 of 17; Nimbus Sans Narrow
//     Arial Narrow 1 of 1 and bold 29 of 29; DejaVu Sans Mono Lucida Sans
//     Typewriter 71 of 71 and Lucida Console 86 of 86 (each glyph 0.5/1000
//     em narrower); IPAMincho MS Mincho 692 of 692; Noto Sans Mono CJK JP
//     MS Gothic 316 of 316, lacking ☐ and ☒; AR PL UMing CN SimSun 2445 of
//     2447 (· and •); the Noto CJK faces Microsoft JhengHei, Yu Gothic and
//     PMingLiU on every wide character (60, 13 and 58), none of their
//     Latin.
//   - probe, docx: Word prints Cambria in the four styles at the advances
//     of Caladea 1.002 on 337, 337, 334 and 320 of 338 characters; ƒ
//     differs in each, the soft hyphen, Ŀ and ŉ in italic, and in bold
//     italic $, the spacing accents, ¼, ¾, Ð, Ħ, ľ, Ŀ, ŀ, Ł and ŧ.
//   - The faces of Georgia, Tahoma, Comic Sans MS and Arial Narrow that
//     macOS ships, which give every character the prints draw in them the
//     prints' advances, against their stand-ins on every character both
//     map: the differ lists of Georgia (69, 51, 63 and 63 characters, none
//     ASCII), Tahoma (387: Arabic, a few Latin Extended and Cyrillic
//     letters), Comic Sans MS (6 and 4) and Arial
//     Narrow (228 and 236, Greek and Cyrillic among them).
//   - libreoffice/pptx sd/bnc870233_1 and openxmlsdk/docx
//     O12_templates/RoomForRentFlyer: Wine's Tahoma Bold sets Tahoma
//     Bold's advances (49 of 49) with the regular's outlines, so its text
//     inks thinner and narrower than Office's: Tahoma Bold takes no
//     stand-in.
//   - openxmlsdk/docx O15Conformance/WD/CommentExTest Comment013 to 016
//     and 048: Windows ships Century in one style, and Word draws its bold
//     runs by emboldening it at the regular's advances under the regular's
//     name, where C059 Bold sets its own: Century takes no stand-in.
var standIns = map[string]standIn{
	"calibri": {family: "carlito", styles: fourStyles},
	"cambria": {family: "caladea", styles: fourStyles, differ: map[string]coverage{
		"":           parseRanges("0192"),
		"bold":       parseRanges("0192"),
		"italic":     parseRanges("00AD 013F 0149 0192"),
		"bolditalic": parseRanges("0024 0060 00A8 00AD 00AF 00B4 00B8 00BC 00BE 00D0 0126 013E-0141 0167 02C6 02DC"),
	}},
	"arial":         {family: "liberationsans", styles: fourStyles},
	"timesnewroman": {family: "liberationserif", styles: fourStyles},
	"couriernew":    {family: "liberationmono", styles: fourStyles},
	"helvetica":     {family: "liberationsans", styles: fourStyles},
	"times":         {family: "liberationserif", styles: append([]string{"roman"}, fourStyles...)},
	"courier":       {family: "liberationmono", styles: fourStyles},
	"georgia": {family: "gelasio", styles: []string{"", "bold", "italic", "bolditalic"}, differ: map[string]coverage{
		"": parseRanges("00AF 00B8 0132-0133 013E-013F 014A 018F 01A0-01A1 " +
			"01AF-01B0 01D2 01EB 01ED 020D 020F 022B 022D 022F 0231 " +
			"02BB 02DB 0300-0302 0306 0308 030B-030C 0326 03A3 1E39 " +
			"1E4D 1E4F 1E51 1E53 1ECD 1ECF 1ED1 1ED3 1ED5 1ED7 " +
			"1ED9-1EE3 1EE8-1EF1 20AB 20B9 2105 2206 2215"),
		"bold": parseRanges("00B5 00B8 010F 0132-0133 013E-013F 014A 018F 01A0-01A1 " +
			"01AF-01B0 02BB 02DB 0300-0302 0306 0308 030B-030C 0326 " +
			"03A3 1E39 1EDA-1EE3 1EE8-1EF1 20AB 20B9 2105 2126 2206 " +
			"2215"),
		"italic": parseRanges("00B5 00B8 00BC-00BE 00D2-00D4 00D6 00D8 010F 0132 018F " +
			"01A0-01A1 01AF-01B0 01FE 0259 02BB-02BC 0300-0302 0306 " +
			"0308 030B-030C 0326 03A3 1E39 1EDA-1EE3 1EE8-1EF1 20A7 " +
			"20AB 20B4 20B9 2105 2153-2154 215B-215E 2215"),
		"bolditalic": parseRanges("00A2 00B5 00B8 00BC-00BE 00CC-00CE 010F 0132-0133 0160 " +
			"018F 01A0-01A1 01AF-01B0 0259 02BB-02BC 0300-0302 0306 " +
			"0308 030B-030C 0326 03A3 1E39 1EDA-1EE3 1EE8-1EF1 20A7 " +
			"20AB 20B4 20B9 2105 2153-2154 215B-215E 2215"),
	}},
	"segoeui": {family: "selawik", styles: []string{"", "bold", "light", "semilight"}},
	"tahoma": {family: "winetahoma", styles: []string{""}, differ: map[string]coverage{
		"": parseRanges("00B7 010B 0110-0111 0126-0127 013E 0141 0165 01A0 0326 " +
			"041A 044F 049A-049B 04A2-04A3 04BA 04D8-04D9 060C 061B " +
			"061F 0621-063A 0640-064A 0654-0655 065A 0660-066C " +
			"066E-066F 0674 0679-06BF 06C6 06CC 06CE 06D5 06F0-06F9 " +
			"2116 215E FB52-FBA3 FBAA-FBAD FBD3-FBD6 FBD9-FBDA " +
			"FBE8-FBE9 FBFC-FBFF FE80-FECB FECD-FECF FED1-FEFC"),
	}},
	"comicsansms": {family: "comicrelief", styles: []string{"", "bold"}, differ: map[string]coverage{
		"":     parseRanges("00BA 00FF 010D 0161 02C6 038F"),
		"bold": parseRanges("00A0 0161 01FF 2211"),
	}},
	"centurygothic":     {family: "urwgothic", styles: []string{"", "bold"}, differ: map[string]coverage{"bold": parseRanges("0023")}},
	"centuryschoolbook": {family: "c059", styles: []string{"", "bold"}},
	"bookmanoldstyle":   {family: "urwbookman", styles: []string{"", "bold"}},
	"arialnarrow": {family: "nimbussansnarrow", styles: []string{"", "bold"}, differ: map[string]coverage{
		"": parseRanges("00AF-00B1 00B5 00B7 00F7 010F 0111 0129 0132-0133 0138 " +
			"013E 0140 0149-014A 0165 017F 0384 0387-038A 038C " +
			"038E-0390 0393-0394 0398 039E 03A3 03A6 03A8-03A9 " +
			"03AC-03AD 03AF 03B1-03B2 03B5-03B6 03B9-03BA 03BE " +
			"03C0-03C4 03C6-03C9 03CE 0402-0404 0409-040C 040E-040F " +
			"0411 0413-0414 0416-041B 0423-0424 0426-042E 0431-0434 " +
			"0436-0438 043A-043D 043F 0442 0444 0446-044F 0453-0454 " +
			"0459-045A 045C 045F 0490-0491 2017 2032-2033 207F 20A3 " +
			"20A7 20AC 2105 2113 2116 2126 212E 215B-215E 2190-2195 " +
			"21A8 2202 2206 220F 2211 221A 221E 2229 222B 2248 2260 " +
			"2264-2265 2302 2320-2321 2500 2502 250C 2510 2514 2518 " +
			"251C 2524 252C 2534 253C 2550-256C 2580 2584 2588 258C " +
			"2590-2593 25A0-25A1 25AA-25AC 25B2 25BA 25BC 25C4 " +
			"25CA-25CB 25CF 25D8-25D9 25E6 263A-263C 2640 2642 2660 " +
			"2663 2665-2666 266A-266B"),
		"bold": parseRanges("00A0 00AF-00B1 00B5 00B7 00F7 010F 0111 0132-0133 0138 " +
			"013E 0140 0149-014A 0165 017F 01FA-01FB 01FD 0384-038A " +
			"038C 038E 0390 0393-0394 039E 03A6 03A8-03A9 03AC-03AD " +
			"03B0-03B1 03B3-03B6 03B8 03BA-03BB 03BE 03C0-03C9 03CB " +
			"03CD-03CE 0402-0404 0409-040C 040E-040F 0411 0413-0414 " +
			"0416-041B 0423-0424 0426-042E 0431-0434 0436-0438 " +
			"043A-043D 043F 0442 0444 0446-044F 0453-0454 0459-045A " +
			"045C 045F 0490-0491 1EF3 2017 2032-2033 203E 207F 20A3 " +
			"20A7 20AC 2105 2113 2116 2126 212E 215C-215E 2190-2195 " +
			"21A8 2202 2206 220F 2211 221A 221E 2229 222B 2248 2260 " +
			"2264-2265 2302 2320-2321 2500 2502 250C 2510 2514 2518 " +
			"251C 2524 252C 2534 253C 2550-256C 2580 2584 2588 258C " +
			"2590-2593 25A0-25A1 25AA-25AC 25B2 25BA 25BC 25C4 " +
			"25CA-25CB 25CF 25D8-25D9 25E6 263A-263C 2640 2642 2660 " +
			"2663 2665-2666 266A-266B"),
	}},
	"lucidasanstypewriter": {family: "dejavusansmono", styles: []string{"", "bold"}},
	"lucidaconsole":        {family: "dejavusansmono", styles: []string{""}},
	"msmincho":             {family: "ipamincho", styles: []string{""}},
	"msgothic":             {family: "notosansmonocjkjp", styles: []string{""}},
	"simsun":               {family: "umingcn", styles: []string{""}, differ: map[string]coverage{"": parseRanges("00B7 2022")}},
	"microsoftjhenghei":    {family: "notosanscjktc", styles: []string{""}, wide: true},
	"yugothic":             {family: "notosanscjkjp", styles: []string{""}, wide: true},
	"pmingliu":             {family: "notoserifcjktc", styles: []string{""}, wide: true},
}

// parseRanges reads a list of hexadecimal code points and ranges,
// "00B7 0110-0111", into a coverage. A malformed entry is skipped: the
// lists are [standIns]'s own.
func parseRanges(spec string) coverage {
	var c coverage
	for _, f := range strings.Fields(spec) {
		lo, hi, _ := strings.Cut(f, "-")
		if hi == "" {
			hi = lo
		}
		a, errA := strconv.ParseUint(lo, 16, 21)
		b, errB := strconv.ParseUint(hi, 16, 21)
		if errA != nil || errB != nil || b < a {
			continue
		}
		c = append(c, runeRange{rune(a), rune(b)}) //nolint:gosec // fits rune: 21 bits, parsed above
	}
	slices.SortFunc(c, func(x, y runeRange) int { return int(x.lo - y.lo) })
	return c
}

// differs reports whether the stand-in sets r, drawn in style, otherwise
// than the face it stands for.
func (in standIn) differs(style string, r rune) bool {
	if in.wide && r != ' ' {
		if k := width.LookupRune(r).Kind(); k != width.EastAsianWide && k != width.EastAsianFullwidth {
			return true
		}
	}
	return in.differ[style].covers(r)
}

// symbolFaces are the symbol fonts the converters recode into OpenSymbol,
// as LibreOffice does (the families pkg/internal/symbolfont's tables name):
// a glyph of theirs is drawn from OpenSymbol, a fixture font. Webdings is
// not one: OpenSymbol holds none of the codes LibreOffice recodes it into,
// and the formats Microsoft Office judges draw it from its own face
// ([coreFontsDir]).
var symbolFaces = []string{
	"dingbats", "itczapfdingbats", "monotypesorts", "mtextra", "standardsymbols", "standardsymbolsl",
	"starbats", "starmath", "symbol", "wingdings", "wingdings2", "wingdings3", "zapfdingbats",
}

// embeddedSourceFont is the prefix Word gives a font the document embeds in
// itself: the source carries the program, so the converter draws the face
// the reference draws.
const embeddedSourceFont = "___WRD_EMBED"

// foldFace splits a PostScript font name into its family and style,
// lower-cased: the family before the first hyphen or comma (Calibri-Bold,
// Arial,BoldItalic), with a trailing "MT", "PSMT" or "PS" dropped
// (ArialMT, TimesNewRomanPSMT), and the style after it with "MT" and
// "Regular" dropped (TimesNewRomanPS-BoldMT, Wingdings-Regular). Three
// kinds of name run the family past that point: Microsoft's prefix MS,
// which takes the next part (MS-Mincho, MS-PGothic), the
// families [splitFamilies] lists (LucidaSans-Typewriter), and a family
// whose style is written without a hyphen ([gluedStyles]:
// MicrosoftJhengHeiRegular). A Windows charset name, the family and a word
// for its code page (Arial Cyr, Times New Roman CE), is the family's
// ([charsetSuffixes]).
func foldFace(name string) (family, style string) {
	for _, suffix := range charsetSuffixes {
		if f, ok := strings.CutSuffix(name, suffix); ok && f != "" && !strings.ContainsAny(f, "-,") {
			name = f
			break
		}
	}
	family, style, _ = strings.Cut(name, "-")
	if f, s, ok := strings.Cut(family, ","); ok {
		family, style = f, s
	}
	if family == "MS" && style != "" {
		next, rest, _ := strings.Cut(style, "-")
		family, style = family+next, rest
	}
	family = strings.ToLower(strings.ReplaceAll(family, " ", ""))
	style = strings.ToLower(strings.ReplaceAll(style, " ", ""))
	for _, split := range splitFamilies {
		if family == split.family && strings.HasPrefix(style, split.part) {
			family, style = family+split.part, style[len(split.part):]
		}
	}
	for _, suffix := range []string{"psmt", "mt", "ps"} {
		if f, ok := strings.CutSuffix(family, suffix); ok && f != "" {
			family = f
			break
		}
	}
	if style == "" {
		for _, glued := range gluedStyles {
			if f, ok := strings.CutSuffix(family, glued.name); ok && slices.Contains(glued.families, f) {
				family, style = f, glued.style
				break
			}
		}
	}
	style = strings.TrimSuffix(style, "mt")
	style = strings.TrimSuffix(style, "regular")
	return family, style
}

// charsetSuffixes are the words Windows appends to a family for the fonts
// of a code page (the FontSubstitutes key of the registry), which Office
// draws with the family's own program.
//
// # Corpus evidence
//
//   - libreoffice/xlsx sc/orderOfCNumFmtElements and poi/xlsx
//     spreadsheet/50786-indexed_colours: Excel embeds Arial's program
//     under the name Arial Cyr.
var charsetSuffixes = []string{" Cyr", " CE", " Greek", " Tur", " Baltic"}

// splitFamilies are the families whose PostScript name puts a hyphen
// inside the family name, by the part of the family before the hyphen and
// the start of the style part that belongs to the family, folded.
var splitFamilies = []struct{ family, part string }{
	{"lucidasans", "typewriter"},
}

// gluedStyles are the styles some PostScript names write after the family
// without a hyphen, folded, with the families that do and the style each
// reads as.
var gluedStyles = []struct {
	name, style string
	families    []string
}{
	{"regular", "", []string{"microsoftjhenghei"}},
	{"bold", "bold", []string{"microsoftjhenghei"}},
}

// faceCovered reports whether the fixture fonts draw a face as the
// reference draws it: a font the source document embeds, a symbol font the
// converters recode, or a face of the fixture fonts' own families or a
// metric-compatible stand-in in a style it has, which holds every character
// of drawn, the text the reference draws in the face, and sets each at the
// face's advance ([standIn.differs]). An empty drawn, a face
// whose text the reference draws only where it cannot be attributed, judges
// the face by its name alone.
func faceCovered(name string, drawn []rune, fixture *fixtureFaces) bool {
	if strings.HasPrefix(name, embeddedSourceFont) {
		return true
	}
	family, style := foldFace(name)
	if slices.Contains(symbolFaces, family) {
		return true
	}
	// A stand-in draws the styles of its family the fixture fonts lack:
	// with the core fonts they hold Arial Black, under the family Arial,
	// whose other faces Liberation Sans draws.
	var in standIn
	if _, own := fixture.byFamily[family][style]; !own {
		if s, ok := standIns[family]; ok && slices.Contains(s.styles, style) && fixture.has(s.family) {
			in, family = s, s.family
		} else if !fixture.has(family) {
			return false
		}
	}
	cover := fixture.face(family, style)
	for _, r := range drawn {
		if r >= ' ' && r != unicode.ReplacementChar && (!cover.covers(r) || in.differs(style, r)) {
			return false
		}
	}
	return true
}

// referenceMissingFaces reads the reference PDF at path and returns the faces
// it draws that no face of fixture draws as it does (see
// [missingReferenceFaces]), the characters of each face read with qpdf at
// qpdf; an empty qpdf judges every face by its name alone.
func referenceMissingFaces(ctx context.Context, qpdf, path string, fixture *fixtureFaces) ([]string, error) {
	faces, err := referenceFonts(ctx, path)
	if err != nil {
		return nil, err
	}
	var drawn map[string][]rune
	if qpdf != "" {
		if drawn, err = referenceFaceText(ctx, qpdf, path); err != nil {
			return nil, fmt.Errorf("read the text of each face: %w", err)
		}
	}
	return missingReferenceFaces(faces, drawn, fixture), nil
}

// missingReferenceFaces returns the faces of a reference no fixture font
// draws as the reference does (see [faceCovered]), in the order of faces,
// the faces the reference names; drawn holds the characters it draws in
// each. No converter can match such a reference's metrics or glyphs, so the
// diff cell leaves its fixture unscored rather than holding litho to it.
//
// # Corpus evidence
//
//   - The Microsoft references that draw a face with no stand-in: litho/docx
//     26 of 162, litho/xlsx 9 of 138, litho/pptx 13 of 133,
//     libreoffice/docx 58 of 341, libreoffice/xlsx 24 of 252,
//     libreoffice/pptx 40 of 311, poi/docx 14 of 118, poi/xlsx 25 of 185,
//     poi/pptx 10 of 52, openxmlsdk/docx 46 of 249, openxmlsdk/xlsx 5 of
//     54, openxmlsdk/pptx 34 of 182: 304. By family, the references each
//     draws in and those it alone keeps unscored: Verdana 35 and 14,
//     Calibri Light 31 and 28, SimSun 27 and 18, MS Gothic 20 and 9,
//     Cambria Math 20 and 16, MS Mincho 20 and 6, Tahoma 19 and 14, Aptos
//     15 and 15, Segoe UI 11 and 10, Arial Black 11 and 10, of 73 families.
//   - The same references, advance widths compared glyph by glyph between
//     the programs they embed and the fixture fonts: Carlito matches
//     Calibri on all 288 shared glyphs but Calibri Light on 17 of 86; no
//     fixture font comes within a unit per em on more than a third of the
//     glyphs of Verdana, Tahoma, Segoe UI, Aptos, Georgia, Arial Black,
//     Trebuchet MS or Cambria Math. Noto Sans Mono CJK matches the advances
//     of MS Gothic (321 of 321), SimSun (2445 of 2449) and MS Mincho (690
//     of 697), but its line is 1.448 em high where theirs is 1 em.
//   - The same corpora, each face's characters read from its ToUnicode
//     CMap and checked against the Gotenberg image's fonts: 11 more
//     references draw, in a face with a stand-in, a character the stand-in
//     lacks, 315 in all. Hebrew or Arabic in Calibri, Arial or Times New
//     Roman: litho/xlsx alignment and rtl_sheet, litho/pptx table-large,
//     libreoffice/pptx oox/tdf125085_WordArtFontText.pptx and
//     WordArtFontTheme.pptx, poi/docx document/rtl.docx, openxmlsdk/docx
//     Comment028, Comment044, Comment045 and Comment066; Arabic ligatures
//     in Calibri: poi/xlsx spreadsheet/DataValidationEvaluations.xlsx.
//     Outside them, govdocs/ppt 000/000725.ppt, 100/100756.ppt,
//     100/100779.ppt, 200/200105.ppt and 400/400354.ppt and poi/ppt
//     slideshow/bug58516.ppt draw a private-use bullet in Calibri. No
//     reference went the other way.
func missingReferenceFaces(faces []string, drawn map[string][]rune, fixture *fixtureFaces) []string {
	var out []string
	for _, f := range faces {
		if !faceCovered(f, drawn[f], fixture) {
			out = append(out, f)
		}
	}
	return out
}
