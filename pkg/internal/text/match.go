package text

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/language"
	xlanguage "golang.org/x/text/language"
)

// Slants of a face or a request, in the order CSS Fonts 4 (5.2, font-style)
// falls back from italic.
const (
	slantNormal uint8 = iota
	slantItalic
	slantOblique
)

// widthNormal is the OS/2 usWidthClass of a normal width (ISO/IEC 14496-22,
// OS/2 table, usWidthClass).
const widthNormal = 5

// familyKey returns the form family names are compared in: lower case,
// without spaces or tabs, so "DejaVu Sans" and "dejavusans" match. The
// double quotes that mark a family name spelled like a generic family (see
// [Style.Families]) do not count.
func familyKey(name string) string {
	name = strings.TrimSpace(name)
	if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
		name = name[1 : len(name)-1]
	}
	name = strings.TrimSpace(name)
	// A name of ASCII letters, as nearly every one is, folds in one pass:
	// one already folded costs nothing, another one copy.
	folded := true
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c >= utf8.RuneSelf:
			return strings.Map(func(r rune) rune {
				if r == ' ' || r == '\t' {
					return -1
				}
				return r
			}, strings.ToLower(name))
		case c == ' ' || c == '\t' || 'A' <= c && c <= 'Z':
			folded = false
		}
	}
	if folded {
		return name
	}
	var buf [64]byte
	b := buf[:0]
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == ' ' || c == '\t' {
			continue
		}
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		b = append(b, c)
	}
	return string(b)
}

// isASCII reports whether s holds ASCII bytes alone.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// generic names a CSS generic family.
type generic uint8

const (
	genericNone generic = iota
	genericSerif
	genericSansSerif
	genericMonospace
	genericCursive
	genericFantasy
	genericSystemUI
	genericMath
)

// genericNames are the names of the generic families, lower case.
var genericNames = [...]struct {
	name string
	g    generic
}{
	{"serif", genericSerif},
	{"sans-serif", genericSansSerif},
	{"monospace", genericMonospace},
	{"cursive", genericCursive},
	{"fantasy", genericFantasy},
	{"system-ui", genericSystemUI},
	{"math", genericMath},
}

// genericOf returns the generic family name stands for, genericNone for a
// concrete family. Case does not count; a quoted name is concrete.
func genericOf(name string) generic {
	name = strings.TrimSpace(name)
	if isASCII(name) {
		// ASCII folds as it lower-cases, and comparing so copies nothing.
		for _, n := range genericNames {
			if strings.EqualFold(name, n.name) {
				return n.g
			}
		}
		return genericNone
	}
	lower := strings.ToLower(name)
	for _, n := range genericNames {
		if lower == n.name {
			return n.g
		}
	}
	return genericNone
}

// genericFamilies are the preference lists of the generic families.
//
// The serif, sans-serif and monospace lists mirror the prefer lists of
// fontconfig's conf.d/60-latin.conf. The sans-serif list is that of
// fontconfig 2.15, Noto Sans first, which the Chromium and LibreOffice of
// the reference image fall back through; the serif and monospace lists
// end with the Noto family of the generic as a last resort. The cursive,
// fantasy and system-ui lists mirror the shorter lists of the same file;
// system-ui then takes the sans-serif list. Every family a list names
// brings its metric-compatible aliases ([metricAliases]) right after it.
//
// # Corpus evidence
//
//   - probe, html: in the gotenberg/gotenberg:9.4.1 image, whose
//     fontconfig 2.15 prefers Noto Sans then DejaVu Sans for sans-serif,
//     Chromium prints U+20B9, U+2024 and U+2047 under Liberation Serif
//     and system-ui text in Noto Sans, and U+2190 and U+2713, which Noto
//     Sans lacks, in DejaVu Sans.
//   - probe, odt: LibreOffice of the same image prints U+20B9 and U+2024
//     under Liberation Sans, and text in Aptos or Arial Black, which the
//     image lacks, in Noto Sans.
var genericFamilies = map[generic][]string{
	genericSerif: {
		"DejaVu Serif", "Times New Roman", "Thorndale AMT", "Luxi Serif",
		"Nimbus Roman No9 L", "Nimbus Roman", "Times", "Noto Serif",
	},
	genericSansSerif: {
		"Noto Sans", "DejaVu Sans", "Verdana", "Arial", "Albany AMT", "Luxi Sans",
		"Nimbus Sans L", "Nimbus Sans", "Helvetica", "Lucida Sans Unicode",
		"BPG Glaho International", "Tahoma",
	},
	genericMonospace: {
		"DejaVu Sans Mono", "Inconsolata", "Andale Mono", "Courier New",
		"Cumberland AMT", "Luxi Mono", "Nimbus Mono L", "Nimbus Mono",
		"Nimbus Mono PS", "Courier", "Noto Sans Mono",
	},
	genericCursive: {
		"TeX Gyre Chorus", "URW Chancery L", "Z003", "ITC Zapf Chancery",
		"Zapfino", "Comic Sans MS", "Comic Neue",
	},
	genericFantasy: {
		"Impact", "Copperplate Gothic Std", "Cooper Std", "Bauhaus Std", "Papyrus",
	},
	genericSystemUI: {
		"Cantarell", "Noto Sans UI", "Segoe UI",
	},
	genericMath: mathFamilies,
}

// mathFamilies is the preference list of the generic math family (CSS
// Fonts 4, 2.1.1): the prefer list of the math alias of fontconfig's
// conf.d/60-generic.conf, then DejaVu Math TeX Gyre, the face whose
// characters fontconfig counts as covering the und-zmth orthography that
// 45-generic.conf gives a math request; the sans-serif list follows, as
// fontconfig falls back for a math request.
//
// # Corpus evidence
//
//   - probe, html: in the gotenberg/gotenberg:9.4.1 image, fc-match math
//     gives DejaVu Math TeX Gyre, and fc-list :lang=und-zmth lists it
//     alone (not Noto Sans Math).
var mathFamilies = []string{
	"XITS Math", "STIX Two Math", "Cambria Math", "Latin Modern Math", "Minion Math",
	"Lucida Math", "Asana Math", "DejaVu Math TeX Gyre",
}

// browserDefaults are the families Chromium asks fontconfig for in place of
// a generic family, the defaults of its Linux font settings
// (chrome/app/resources/locale_settings_linux.grd): Times New Roman for
// serif, Arial for sans-serif, Comic Sans MS for cursive and Impact for
// fantasy. Chromium does not ask fontconfig for the generic itself, so
// fontconfig's metric aliases turn these into Liberation Serif and
// Liberation Sans where those are installed, ahead of the DejaVu faces
// 60-latin.conf prefers. Monospace and system-ui have none: Chromium asks
// for "Monospace" and the toolkit's "Sans", which fontconfig resolves by its
// own lists.
var browserDefaults = map[generic]string{
	genericSerif:     "Times New Roman",
	genericSansSerif: "Arial",
	genericCursive:   "Comic Sans MS",
	genericFantasy:   "Impact",
}

// metricAliasGroups are the metric-compatible families of fontconfig's
// conf.d/30-metric-aliases.conf: families that share every advance width,
// so text set in one keeps its line breaks in another. Each group is a list
// of clusters. A family's aliases are the rest of its cluster in order, then
// the other clusters of its group in order, so Arial resolves to Liberation
// Sans, Arimo and Albany before Helvetica and its clones, and Liberation
// Sans back to Arial first.
var metricAliasGroups = [][][]string{
	{
		{"Arial", "Liberation Sans", "Arimo", "Albany", "Albany AMT"},
		{"Helvetica", "Nimbus Sans", "Nimbus Sans L", "TeX Gyre Heros"},
	},
	{
		{"Arial Narrow", "Liberation Sans Narrow"},
		{"Helvetica Narrow", "Nimbus Sans Narrow", "TeX Gyre Heros Cn"},
	},
	{
		{"Times New Roman", "Liberation Serif", "Tinos", "Thorndale", "Thorndale AMT"},
		{"Times", "Nimbus Roman", "Nimbus Roman No9 L", "TeX Gyre Termes"},
	},
	{
		{"Courier New", "Liberation Mono", "Cousine", "Cumberland", "Cumberland AMT"},
		{"Courier", "Nimbus Mono PS", "Nimbus Mono", "Nimbus Mono L", "TeX Gyre Cursor"},
	},
	{{"Georgia", "Gelasio"}},
	{{"Cambria", "Caladea"}},
	{{"Calibri", "Carlito"}},
	{{"Symbol", "Standard Symbols PS", "Standard Symbols L", "SymbolNeu"}},
	{{"Zapf Dingbats", "ITC Zapf Dingbats", "D050000L", "Dingbats"}},
	{{"ITC Avant Garde Gothic", "Avant Garde", "URW Gothic", "URW Gothic L", "TeX Gyre Adventor"}},
	{{"ITC Bookman", "Bookman", "Bookman Old Style", "URW Bookman", "Bookman URW", "URW Bookman L", "TeX Gyre Bonum"}},
	{{"ITC Zapf Chancery", "Zapf Chancery", "Z003", "Chancery URW", "URW Chancery L", "TeX Gyre Chorus"}},
	{{"Palatino", "Palatino Linotype", "P052", "Palladio URW", "URW Palladio L", "TeX Gyre Pagella"}},
	{{"New Century Schoolbook", "Century Schoolbook", "C059", "Century Schoolbook URW", "Century Schoolbook L", "TeX Gyre Schola"}},
}

// equivalentGroups are, as clusters of [metricAliasGroups], the Microsoft
// families fontconfig gives no metric alias and the free families that
// carry their advance widths: text set in the free face breaks its lines
// where Office breaks them in the Microsoft face.
//
// # Corpus evidence
//
//   - The Office references of litho/docx, libreoffice/docx,
//     openxmlsdk/docx, poi/docx and the pptx and xlsx corpora: every
//     character a print draws in the Microsoft face, its advance read from
//     the program the print embeds, against the free face's, within 1/1000
//     em. URW Gothic sets Century Gothic's 48 characters of 48 and bold 35
//     of 36 (# 600 against 560); C059 Century's 55 of 55; Selawik 1.01
//     Segoe UI's 64 of 64, bold 17 of 17, light 4 of 4; Comic Relief 1.300
//     Comic Sans MS's 32 of 32; DejaVu Sans Mono Lucida Sans Typewriter's 71
//     of 71 and Lucida Console's 86 of 86, each 0.5/1000 em narrower;
//     IPAMincho 003.03 MS Mincho's 692 of 692; Noto Sans Mono CJK JP MS
//     Gothic's 316 of 316, lacking ☐ and ☒; AR PL UMing CN SimSun's 2445
//     of 2447, · and • a half em off.
var equivalentGroups = [][][]string{
	{{"Century Gothic"}, {"URW Gothic"}},
	{{"Century"}, {"C059"}},
	{{"Segoe UI", "Selawik"}},
	{{"Comic Sans MS", "Comic Relief"}},
	{{"Lucida Sans Typewriter", "Lucida Console"}, {"DejaVu Sans Mono"}},
	{{"MS Mincho"}, {"IPAMincho"}},
	{{"MS Gothic"}, {"Noto Sans Mono CJK JP"}},
	{{"SimSun"}, {"AR PL UMing CN"}},
}

// localizedFamilies are the Windows faces Office documents written on
// Chinese, Japanese or Korean Windows name in that language, each as the
// face names itself in English and in its own script: the family records
// (name ID 1, and 16 where the face has one) for language 0x0409 and for
// the face's other language, as the font programs Office's prints embed
// record them. A document's name in either form is the same face, so each form is
// the other's first metric-compatible family ([buildMetricAliases]) and
// takes its aliases; [englishFamilyKey] reads a localized name as the
// English one.
//
// # Corpus evidence
//
//   - The name tables of the font programs the Office references of
//     litho/docx, libreoffice/docx, openxmlsdk/docx, poi/docx and the pptx
//     and xlsx corpora embed: Batang 바탕, Dotum 돋움, Gulim 굴림 and
//     Malgun Gothic 맑은 고딕 (0x0412; poi/xlsx spreadsheet/1_NoIden.xlsx,
//     libreoffice/docx ooxmlexport/em.docx, litho/xlsx intl_cjk); MS Gothic
//     ＭＳ ゴシック, MS Mincho ＭＳ 明朝, MS PGothic ＭＳ Ｐゴシック, Yu
//     Gothic 游ゴシック, Yu Gothic Light 游ゴシック Light and Yu Mincho 游明朝
//     (0x0411); SimSun 宋体, SimHei 黑体, DengXian 等线, LiSu 隶书, STKaiti
//     华文楷体, STSong 华文宋体 and STXihei 华文细黑 (0x0804); Microsoft
//     JhengHei 微軟正黑體, MingLiU 細明體, PMingLiU 新細明體 and
//     PMingLiU-ExtB 新細明體-ExtB (0x0404).
var localizedFamilies = [][2]string{
	{"Batang", "바탕"},
	{"Dotum", "돋움"},
	{"Gulim", "굴림"},
	{"Malgun Gothic", "맑은 고딕"},
	{"MS Gothic", "ＭＳ ゴシック"},
	{"MS Mincho", "ＭＳ 明朝"},
	{"MS PGothic", "ＭＳ Ｐゴシック"},
	{"Yu Gothic", "游ゴシック"},
	{"Yu Gothic Light", "游ゴシック Light"},
	{"Yu Mincho", "游明朝"},
	{"SimSun", "宋体"},
	{"SimHei", "黑体"},
	{"DengXian", "等线"},
	{"LiSu", "隶书"},
	{"STKaiti", "华文楷体"},
	{"STSong", "华文宋体"},
	{"STXihei", "华文细黑"},
	{"Microsoft JhengHei", "微軟正黑體"},
	{"MingLiU", "細明體"},
	{"PMingLiU", "新細明體"},
	{"PMingLiU-ExtB", "新細明體-ExtB"},
}

// englishFamilies maps the key of each localized name of
// [localizedFamilies] to the key of the face's English name.
var englishFamilies = func() map[string]string {
	m := make(map[string]string, len(localizedFamilies))
	for _, p := range localizedFamilies {
		m[familyKey(p[1])] = familyKey(p[0])
	}
	return m
}()

// englishFamilyKey returns the key of the English name of the face whose
// localized name has key ([localizedFamilies]), key itself for any other.
func englishFamilyKey(key string) string {
	if en, ok := englishFamilies[key]; ok {
		return en
	}
	return key
}

// metricAliases maps a family key to the keys of its metric-compatible
// families, in preference order, built from [metricAliasGroups],
// [equivalentGroups] and [localizedFamilies].
var metricAliases = buildMetricAliases()

// buildMetricAliases flattens [metricAliasGroups], then
// [equivalentGroups]. A family listed in two groups keeps the aliases of
// the first. Each name of [localizedFamilies] then takes the English
// name and its aliases, and stands right after the English name in every
// list that holds it.
func buildMetricAliases() map[string][]string {
	out := make(map[string][]string)
	for _, group := range slices.Concat(metricAliasGroups, equivalentGroups) {
		for ci, cluster := range group {
			for fi, family := range cluster {
				key := familyKey(family)
				if _, ok := out[key]; ok {
					continue
				}
				var aliases []string
				for k, other := range cluster {
					if k != fi {
						aliases = append(aliases, familyKey(other))
					}
				}
				for cj, rest := range group {
					if cj == ci {
						continue
					}
					for _, other := range rest {
						aliases = append(aliases, familyKey(other))
					}
				}
				out[key] = aliases
			}
		}
	}
	for _, p := range localizedFamilies {
		en, loc := familyKey(p[0]), familyKey(p[1])
		for k, aliases := range out {
			if i := slices.Index(aliases, en); i >= 0 && k != loc {
				out[k] = slices.Insert(aliases, i+1, loc)
			}
		}
		out[loc] = append([]string{en}, out[en]...)
		out[en] = append([]string{loc}, out[en]...)
	}
	return out
}

// cjkRegion names the Noto CJK variant a language reads: JP, SC, TC, HK or
// KR, "" for a language that is not Chinese, Japanese or Korean. It
// allocates nothing.
func cjkRegion(lang string) string {
	first, zh := true, false
	for lang != "" {
		part := lang
		if i := strings.IndexAny(lang, "-_"); i >= 0 {
			part, lang = lang[:i], lang[i+1:]
		} else {
			lang = ""
		}
		if part == "" {
			continue
		}
		if first {
			first = false
			switch {
			case strings.EqualFold(part, "ja"):
				return "JP"
			case strings.EqualFold(part, "ko"):
				return "KR"
			case strings.EqualFold(part, "zh"):
				zh = true
				continue
			}
			return ""
		}
		switch {
		case strings.EqualFold(part, "hk"), strings.EqualFold(part, "mo"):
			return "HK"
		case strings.EqualFold(part, "tw"), strings.EqualFold(part, "hant"):
			return "TC"
		case strings.EqualFold(part, "cn"), strings.EqualFold(part, "sg"), strings.EqualFold(part, "hans"):
			return "SC"
		}
	}
	if zh {
		return "SC"
	}
	return ""
}

// cjkRegions is the order the Noto CJK variants are tried in for a
// character of a CJK script: Japanese first, as fontconfig's
// conf.d/70-noto-cjk.conf orders them for a pattern without a language.
var cjkRegions = []string{"JP", "SC", "TC", "HK", "KR"}

// cjkFamily returns the Noto CJK family of region for the generic g:
// Noto Serif CJK for serif, Noto Sans Mono CJK for monospace, Noto Sans CJK
// otherwise, as conf.d/70-noto-cjk.conf prepends them.
func cjkFamily(g generic, region string) string {
	if g == genericSerif {
		return "Noto Serif CJK " + region
	}
	if g == genericMonospace {
		return "Noto Sans Mono CJK " + region
	}
	return "Noto Sans CJK " + region
}

// familyList builds a list of family keys without duplicates.
type familyList struct {
	keys []string
}

// add appends key, unless it is empty or already listed.
func (l *familyList) add(key string) {
	if key != "" && !slices.Contains(l.keys, key) {
		l.keys = append(l.keys, key)
	}
}

// addWithAliases appends name and its metric-compatible aliases.
func (l *familyList) addWithAliases(name string) {
	key := familyKey(name)
	l.add(key)
	for _, alias := range metricAliases[key] {
		l.add(alias)
	}
}

// addGeneric appends the preference list of g. For a CJK region, the Noto
// CJK family of the region comes first, as conf.d/70-noto-cjk.conf prepends
// it to the generic family of a pattern in that language.
func (l *familyList) addGeneric(g generic, region string) {
	if region != "" && g != genericNone && g != genericMath {
		l.add(familyKey(cjkFamily(g, region)))
	}
	for _, name := range genericFamilies[g] {
		l.addWithAliases(name)
	}
	if g == genericSystemUI || g == genericMath {
		l.addGeneric(genericSansSerif, "")
	}
}

// buildRequested returns the keys of the families a list asks for in the
// CJK region region, in preference order: each concrete family followed by
// its metric-compatible aliases, each generic family replaced by its
// preference list. An empty list asks for sans-serif.
func buildRequested(families []string, region string, office bool) []string {
	var l familyList
	if len(families) == 0 {
		l.addGeneric(genericSansSerif, region)
		return l.keys
	}
	for _, name := range families {
		if g := genericOf(name); g != genericNone {
			l.addGeneric(g, region)
			continue
		}
		l.addWithAliases(name)
		if office {
			l.addOfficeStyled(name)
		}
	}
	return l.keys
}

// familyLists are the family keys a list of families resolves to in one
// language: the ones it asks for ([buildRequested]) and the ones
// [Fonts.Match] tries ([matchFamilies]), and the concrete families the
// source names ([sourceFamilies]). All are read and never written, their
// capacity their length, so an append copies them.
type familyLists struct {
	requested, match []string
	source           []sourceFamily
}

// eastAsianFace is the design of a Windows face Office draws East Asian
// text in: the generic family of its PANOSE serif style (2 to 10 serif,
// 11 and up sans-serif), and the Noto CJK variant of its script.
type eastAsianFace struct {
	g      generic
	region string
}

// officeEastAsianFaces are the Korean faces of Windows a document names
// for its Korean text, by the key of their English name: a character of a
// CJK script they do not draw takes the Noto CJK face of their design and
// script ([eastAsianFallback]).
//
// # Corpus evidence
//
//   - The font programs the Office references embed: Malgun Gothic (litho/xlsx
//     intl_cjk, poi/xlsx spreadsheet/1_NoIden.xlsx), Dotum (1_NoIden.xlsx)
//     and Gulim (intl_cjk) record a PANOSE serif style of 11, sans-serif;
//     Batang (libreoffice/docx ooxmlexport/em.docx) of 3, serif. Each
//     covers Hangul and records a family name in Korean (0x0412).
//   - litho/docx intl-cjk-layout: Word prints the Hangul of its runs of
//     East Asian font Malgun Gothic in Malgun Gothic, a sans-serif face,
//     not in a serif one after the serif family the list ends with.
//     poi/xlsx spreadsheet/1_NoIden.xlsx: Excel prints its cells of 돋움
//     and 맑은 고딕 in Dotum and Malgun Gothic, Korean sans-serif faces.
var officeEastAsianFaces = map[string]eastAsianFace{
	familyKey("Malgun Gothic"): {genericSansSerif, "KR"},
	familyKey("Dotum"):         {genericSansSerif, "KR"},
	familyKey("Gulim"):         {genericSansSerif, "KR"},
	familyKey("Batang"):        {genericSerif, "KR"},
}

// eastAsianFallback returns the keys a character of a CJK script tries
// first under fontconfig's rule, after the primary face's family, when
// families names a face of [officeEastAsianFaces] before any generic
// family: the families up to that face, each with its aliases, then the
// Noto CJK families of its design and script, sans-serif second. nil
// when families names none, which it finds without allocating.
func eastAsianFallback(families []string) []string {
	if !slices.ContainsFunc(families, OfficeEastAsianFamily) {
		return nil
	}
	var l familyList
	for _, name := range families {
		if genericOf(name) != genericNone {
			return nil
		}
		l.addWithAliases(name)
		if f, ok := officeEastAsianFaces[englishFamilyKey(familyKey(name))]; ok {
			l.add(familyKey(cjkFamily(f.g, f.region)))
			l.add(familyKey(cjkFamily(genericSansSerif, f.region)))
			return slices.Clip(l.keys)
		}
	}
	return nil
}

// excelHangulFaces are the faces Excel prints the Hangul of a run in, by
// the key of the Japanese face of Windows it prints the run's kana in:
// Malgun Gothic for MS Gothic, Batang for MS Mincho. Dotum follows Malgun
// Gothic: a Korean sans-serif face of Windows whose Hangul is 1 em wide, as
// Malgun Gothic's is, where the Noto CJK faces that draw Hangul when
// neither is installed set it 0.92 em wide.
//
// # Corpus evidence
//
//   - probe, xlsx: xlsx-cjk-theme and xlsx-cjk-named print the Hangul of
//     the cells whose kana they print in MS Gothic in Malgun Gothic, and
//     xlsx-cjk-named, xlsx-cjk-faces, xlsx-cjk-faces2 and
//     xlsx-cjk-theme-tnr the Hangul of those whose kana they print in MS
//     Mincho in Batang, both 11.04 wide at 11.04 points.
var excelHangulFaces = map[string][]string{
	familyKey("MS Gothic"): {"Malgun Gothic", "Dotum"},
	familyKey("MS Mincho"): {"Batang"},
}

// hangulFallback returns the keys a Hangul character tries first under
// [FallbackExcel], after the primary face's family. A list that names a
// face of [officeEastAsianFaces] before any face of [excelHangulFaces]
// tries what [eastAsianFallback] gives. A list that names a face of
// excelHangulFaces first tries that face's Korean faces, each with its
// aliases, then the Noto CJK families of the first one's design and
// script, sans-serif second. Both stop at a generic family. It returns nil
// when families names neither.
func hangulFallback(families []string) []string {
	for _, name := range families {
		if genericOf(name) != genericNone {
			return nil
		}
		if OfficeEastAsianFamily(name) {
			return eastAsianFallback(families)
		}
		linked, ok := excelHangulFaces[englishFamilyKey(familyKey(name))]
		if !ok {
			continue
		}
		first := officeEastAsianFaces[familyKey(linked[0])]
		var l familyList
		for _, k := range linked {
			l.addWithAliases(k)
		}
		l.add(familyKey(cjkFamily(first.g, first.region)))
		l.add(familyKey(cjkFamily(genericSansSerif, first.region)))
		return slices.Clip(l.keys)
	}
	return nil
}

// OfficeEastAsianFamily reports whether name, in English or in its own
// script ([localizedFamilies]), is a face of [officeEastAsianFaces].
// Spaces and case do not count. It allocates nothing.
func OfficeEastAsianFamily(name string) bool {
	for _, p := range localizedFamilies {
		if !foldedEqual(name, p[0]) && !foldedEqual(name, p[1]) {
			continue
		}
		for key := range officeEastAsianFaces {
			if foldedEqual(p[0], key) {
				return true
			}
		}
		return false
	}
	return false
}

// foldedEqual reports whether a and b are the same family name to
// [familyKey]: equal without regard to case, spaces and tabs. It
// allocates nothing.
func foldedEqual(a, b string) bool {
	for {
		a, b = strings.TrimLeft(a, " \t"), strings.TrimLeft(b, " \t")
		if a == "" || b == "" {
			return a == b
		}
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if ra != rb && unicode.ToLower(ra) != unicode.ToLower(rb) {
			return false
		}
		a, b = a[na:], b[nb:]
	}
}

// maxFamilyCache caps the family lists [resolvedFamilies] keeps. Memory
// guard, not spec-mandated: a document names a few dozen font lists in a
// few languages. A table that is full is emptied before the next list
// goes in, so the lists of the documents being converted are the ones
// kept, whatever an earlier document filled it with.
const maxFamilyCache = 4096

// maxFamilyKeyBytes caps the key, the language and the family names, of a
// list [resolvedFamilies] keeps: 512 bytes. Anti-DoS guard, not
// spec-mandated: the table outlives the conversion that fills it, so a
// document must not park kilobytes of names in it. The font list of a
// stylesheet is a few dozen bytes; a longer one is resolved at each call,
// to the same keys.
const maxFamilyKeyBytes = 512

// familyCache holds the family lists of each list of families and
// language resolved, for every conversion of the process: a list resolves
// alike whatever the index, so a paragraph does not expand the generic
// families' preference lists again.
var familyCache = struct {
	mu sync.RWMutex
	m  map[string]familyLists
}{m: map[string]familyLists{}}

// resolvedFamilies returns the family lists of style's families and
// language.
func resolvedFamilies(style Style, office bool) familyLists {
	// The key is built on the stack and looked up without a copy: a
	// paragraph whose list was resolved before allocates nothing here.
	// Each name is written after its length, so that no two lists, nor a
	// list and its language, write one key. A key under Chromium's rule
	// starts with c, one under [Fonts.WithOfficeFamilies] with o, any
	// other with a digit.
	//
	// Under Chromium's rule the language reaches the families through
	// [BrowserFamilies] alone: a generic family keeps fontconfig's list
	// without the Noto CJK family of the language in front.
	chromium := style.Fallback.rule() == FallbackChromium
	var buf [256]byte
	kb := buf[:0]
	if chromium {
		kb = append(kb, 'c')
	}
	if office {
		kb = append(kb, 'o')
	}
	kb = strconv.AppendInt(kb, int64(len(style.Lang)), 10)
	kb = append(kb, ':')
	kb = append(kb, style.Lang...)
	for _, f := range style.Families {
		kb = strconv.AppendInt(kb, int64(len(f)), 10)
		kb = append(kb, ':')
		kb = append(kb, f...)
	}
	kept := len(kb) <= maxFamilyKeyBytes
	if kept {
		familyCache.mu.RLock()
		l, ok := familyCache.m[string(kb)]
		familyCache.mu.RUnlock()
		if ok {
			return l
		}
	}
	region := cjkRegion(style.Lang)
	if chromium {
		region = ""
	}
	requested := slices.Clip(buildRequested(style.Families, region, office))
	m := familyList{keys: requested}
	m.addGeneric(genericSansSerif, region)
	l := familyLists{requested: requested, match: slices.Clip(m.keys), source: sourceFamilies(style.Families)}
	if kept {
		familyCache.mu.Lock()
		if len(familyCache.m) >= maxFamilyCache {
			familyCache.m = make(map[string]familyLists, maxFamilyCache/4)
		}
		familyCache.m[string(kb)] = l
		familyCache.mu.Unlock()
	}
	return l
}

// BrowserFamilies returns families as Chromium resolves them, a new list
// for [Style.Families]; families itself is not modified.
//
// Chromium does not ask fontconfig for a generic family: it asks for the
// family its settings name in its place ([browserDefaults]), Times New
// Roman for serif, Arial for sans-serif, Comic Sans MS for cursive and
// Impact for fantasy, which fontconfig's metric aliases turn into Liberation
// Serif and Liberation Sans where those are installed, ahead of the DejaVu
// faces fontconfig's own lists prefer. BrowserFamilies puts that family
// right before each generic it stands for, so the generic's list stays the
// fallback. Monospace and system-ui keep fontconfig's lists, as Chromium
// asks for "Monospace" and the toolkit's "Sans".
//
// A list that names no generic family [Style.Families] resolves, nil and
// empty lists included, ends with serif. CSS Fonts 4, 5 (Font Matching
// Algorithm), has the user agent fall back to its default font when no
// family of the list is available, and Chromium's default is its standard
// font, Times New Roman, the family it asks for in place of serif. So
// Georgia alone draws with Liberation Serif, not with the sans-serif face
// [Fonts.Match] falls back to.
//
// In a language written in Han, Chinese, Japanese or Korean, lang selects
// the Noto CJK family Chromium draws with in place of its settings' family
// ([chromiumCJKFamily]), which comes before it; with lang empty, or in any
// other language, the list is the one above. Only a style under
// [FallbackChromium] passes a language.
//
// For the math generic family Chromium asks for the family its settings
// name, [chromiumMathFamily], and never for fontconfig's own math list.
// BrowserFamilies puts that family in the generic's place, so where it is
// not installed a list of math alone draws with the standard font,
// Liberation Serif in the reference image, and a formula takes that
// font's metrics and no MATH table.
func BrowserFamilies(families []string, lang string) []string {
	region := chromiumHanRegion(lang)
	n := len(families) + 2
	if region != "" {
		n++
	}
	out := make([]string, 0, n)
	hasGeneric := false
	for _, name := range families {
		g := genericOf(name)
		if g == genericMath {
			out = append(out, chromiumMathFamily)
			continue
		}
		if g != genericNone {
			hasGeneric = true
			if c := chromiumCJKFamily(g, region); c != "" {
				out = append(out, c)
			}
			if d := browserDefaults[g]; d != "" {
				out = append(out, d)
			}
		}
		out = append(out, name)
	}
	if !hasGeneric {
		if c := chromiumCJKFamily(genericNone, region); c != "" {
			out = append(out, c)
		}
		out = append(out, browserDefaults[genericSerif], "serif")
	}
	return out
}

// chromiumMathFamily is the family Chromium on Linux asks for in place of
// the math generic family, MathML included: the one its settings name.
// It does not ask fontconfig for a math font, so a math font of another
// name stays unused except for the characters the standard font lacks.
//
// # Corpus evidence
//
//   - probe, html: in the gotenberg/gotenberg:9.4.1 image, where fc-match
//     math gives DejaVu Math TeX Gyre, Chromium's PDF of a paragraph of
//     font-family: math and of two MathML formulas draws the paragraph,
//     the digits, the operators, ∑ and ∞ in Liberation Serif, and only
//     the characters Liberation Serif lacks, the mathematical italic
//     letters and √, in DejaVu Math TeX Gyre; its display ∑ keeps the
//     size of its text, as a font without a MATH table lays it out.
//   - probe, html: with a copy of DejaVu Math TeX Gyre installed in that
//     image under the family name Latin Modern Math, Chromium's PDF of
//     the same paragraph and of a formula embeds that font alone, and its
//     display ∑ is the large variant with its limits above and below.
const chromiumMathFamily = "Latin Modern Math"

// chromiumCJKFamily returns the Noto CJK family Chromium draws the generic
// family g with in the Han variant region (JP, SC, TC or KR; "" for none),
// genericNone standing for its standard font, the default of a list without
// a generic family: Noto Serif CJK for serif, Noto Sans Mono CJK JP for
// monospace in Japanese alone, none for system-ui, and Noto Sans CJK for the
// others. The names are those fontconfig's conf.d/70-fonts-noto-cjk.conf
// prepends to serif, sans-serif and monospace in each language.
//
// CSS Fonts 4, 2.1.5 leaves the face of a generic family to the user agent
// and lets it depend on the content language of the element, so this
// follows Chromium's choice.
//
// # Corpus evidence
//
//   - probe, html: in the gotenberg/gotenberg:9.4.1 image, Chromium prints
//     Latin text under lang="ja", "ko", "zh", "zh-CN", "zh-TW" and "zh-HK"
//     in Noto Serif CJK JP, KR, SC, TC and TC for serif, in Noto Sans CJK of
//     the same variant for sans-serif, cursive, fantasy, an unavailable
//     family and no family, in Noto Sans Mono CJK JP for monospace under
//     "ja" alone and DejaVu Sans Mono under the others, in Noto Sans for
//     system-ui under each, and in Liberation Serif for serif under "en",
//     "ja-Latn", "ko-Latn" and "zh-Latn".
//   - wpt: css/css-content/quotes-016, quotes-025, quotes-026, quotes-027
//     and quotes-032 set serif under lang="ja" or "zh-Hans".
func chromiumCJKFamily(g generic, region string) string {
	switch {
	case region == "", g == genericSystemUI, g == genericMath:
		return ""
	case g == genericMonospace:
		if region == "JP" {
			return cjkFamily(genericMonospace, region)
		}
		return ""
	case g == genericSerif:
		return cjkFamily(genericSerif, region)
	}
	return cjkFamily(genericSansSerif, region)
}

// maxHanRegions caps the languages [chromiumHanRegion] remembers. Memory
// guard, not spec-mandated: a document names a handful of languages, and a
// table that is full is emptied before the next one goes in.
const maxHanRegions = 256

// maxHanRegionLangBytes caps the length of a language tag
// [chromiumHanRegion] remembers. Anti-DoS guard, not spec-mandated: the
// table outlives the conversion, and a BCP 47 tag of real use is a few
// dozen bytes; a longer one is resolved at each call, to the same region.
const maxHanRegionLangBytes = 64

// hanRegions holds the region of each language [chromiumHanRegion] resolved.
var hanRegions = struct {
	mu sync.RWMutex
	m  map[string]string
}{m: map[string]string{}}

// chromiumHanRegion returns the Han variant Chromium picks a generic
// family's face by for the content language lang: JP, SC, TC or KR, "" when
// lang is not written in Han. The script decides, explicit or the likely
// script of CLDR's likely subtags (Unicode TR35, Likely Subtags): Hans gives
// SC, Hant TC, Jpan, Hira, Kana and Hrkt JP, Kore and Hang KR. So zh-HK
// reads TC, as Chromium prints it, although fontconfig's
// 70-fonts-noto-cjk.conf has a rule of its own for zh-hk.
func chromiumHanRegion(lang string) string {
	if lang == "" {
		return ""
	}
	kept := len(lang) <= maxHanRegionLangBytes
	if kept {
		hanRegions.mu.RLock()
		r, ok := hanRegions.m[lang]
		hanRegions.mu.RUnlock()
		if ok {
			return r
		}
	}
	r := ""
	if tag, err := xlanguage.Parse(lang); err == nil {
		if script, conf := tag.Script(); conf != xlanguage.No {
			switch script.String() {
			case "Hans":
				r = "SC"
			case "Hant":
				r = "TC"
			case "Jpan", "Hira", "Kana", "Hrkt":
				r = "JP"
			case "Kore", "Hang":
				r = "KR"
			}
		}
	}
	if kept {
		hanRegions.mu.Lock()
		if len(hanRegions.m) >= maxHanRegions {
			hanRegions.m = make(map[string]string, maxHanRegions/4)
		}
		hanRegions.m[lang] = r
		hanRegions.mu.Unlock()
	}
	return r
}

// Fallback names the program whose font fallback [Fonts.Layout] follows
// for a character the face [Fonts.Match] picks lacks. The zero value
// follows fontconfig's resolution of the style's families; a converter sets
// the rule of the program whose output its format is judged against.
type Fallback uint8

const (
	// FallbackFontconfig tries the families the style asks for with their
	// generic lists expanded, then the preferences of the character's
	// script under the style's first generic family.
	FallbackFontconfig Fallback = iota
	// FallbackChromium follows Chromium on Linux. Each family of the style
	// stands for one family: a concrete family for itself and its metric
	// aliases, a generic family for the family [BrowserFamilies] puts
	// before it, or, for monospace and system-ui, the first family of the
	// generic's list the index holds. A character none of them covers then
	// takes the face fontconfig ranks first for a pattern that names no
	// family: the sans-serif preferences, the Noto CJK family of the
	// language, Japanese without one.
	FallbackChromium
	// FallbackLibreOffice follows LibreOffice. The concrete families of
	// the style come first, each with its metric aliases. A character none
	// of them covers then takes the face fontconfig ranks first for a
	// pattern that names the style's first family: the preferences of that
	// family's generic family (fontconfig's conf.d/45-latin.conf, sans-serif
	// for a family it does not name), the Noto CJK family of the language,
	// Simplified Chinese without one. A character of a CJK script takes the
	// preferences of the generic family of the style's first family alone,
	// sans-serif for one fontconfig gives none. [LibreOfficeFallback]
	// reads the generic family from the list as the document names it;
	// FallbackLibreOffice alone reads it from [Style.Families], which
	// [BrowserFamilies] may have given a serif family the document did not
	// name.
	FallbackLibreOffice
	// FallbackExcel follows Excel, which links one face to each East Asian
	// script. It is [FallbackFontconfig], with two differences:
	//
	//   - a space separator the primary face holds is set in that face,
	//     whatever face the text around it takes, as under
	//     FallbackChromium;
	//   - a Hangul character of a run whose list names MS Gothic or MS
	//     Mincho tries the Korean face Excel links to it first, after the
	//     primary face ([hangulFallback]).
	//
	// # Corpus evidence
	//
	//   - probe, xlsx: xlsx-cjk-theme, xlsx-cjk-named: Excel prints the
	//     spaces between the Hangul, Han and kana words of cells of Calibri
	//     2.50 wide at 11.04 points, in Calibri. It prints those of Arial and
	//     of a face it does not hold 3.07 wide, in Arial.
	//   - probe, xlsx: the same prints, xlsx-cjk-faces and xlsx-cjk-faces2:
	//     Excel prints the Hangul of a cell whose kana it prints in MS Gothic
	//     in Malgun Gothic, and the Hangul of one whose kana it prints in MS
	//     Mincho in Batang, 11.04 wide at 11.04 points.
	FallbackExcel
)

// fallbackRuleBits are the low bits of a [Fallback] that name its rule;
// the fallbackGenericBits above them hold the generic family
// [LibreOfficeFallback] read for the run, and the next ones that for a
// character of a CJK script, 0 for none.
const (
	fallbackRuleBits    = 2
	fallbackGenericBits = 3
)

// rule returns the rule fb names.
func (fb Fallback) rule() Fallback {
	return fb & (1<<fallbackRuleBits - 1)
}

// generic returns the generic family fb carries, genericNone for none.
func (fb Fallback) generic() generic {
	return generic(fb>>fallbackRuleBits) & (1<<fallbackGenericBits - 1)
}

// cjkGeneric returns the generic family fb carries for a character of a
// CJK script, genericNone for none.
func (fb Fallback) cjkGeneric() generic {
	return generic(fb >> (fallbackRuleBits + fallbackGenericBits))
}

// LibreOfficeFallback returns [FallbackLibreOffice] for a run whose
// document names the families named, before [BrowserFamilies] rewrites
// them, its script's own family first: it carries the generic family
// fontconfig ranks the run's fallback faces by, that of the first entry of
// named that is a generic family or a family fontconfig gives one,
// sans-serif when none is; and for a character of a CJK script that of
// the first family alone, sans-serif when fontconfig gives it none, since
// LibreOffice asks fontconfig for the Asian family by itself.
//
// # Corpus evidence
//
//   - probe, odt: in the gotenberg/gotenberg:9.4.1 image, LibreOffice
//     prints Han under an Asian family it lacks in Noto Sans CJK SC
//     whatever the western family, and under Liberation Serif or DejaVu
//     Serif named as the Asian family in Noto Serif CJK SC.
func LibreOfficeFallback(named []string) Fallback {
	_, g := libreOfficeFamilies(named)
	cjk := genericSansSerif
	if len(named) > 0 {
		if first := genericOf(named[0]); first != genericNone {
			cjk = first
		} else if first := familyGeneric(familyKey(named[0])); first != genericNone {
			cjk = first
		}
	}
	return FallbackLibreOffice | Fallback(g)<<fallbackRuleBits | Fallback(cjk)<<(fallbackRuleBits+fallbackGenericBits)
}

// fontconfigGenerics are the generic families fontconfig gives the families
// it knows, by family key: the defaults of conf.d/40-nonlatin.conf, of
// conf.d/45-latin.conf and of the URW base 35 files conf.d/61-urw-*.conf;
// ZYSong18030, which 40-nonlatin.conf gives all three, takes serif, the
// first. ＭＳ 明朝 and ＭＳ ゴシック are left out: [familyGeneric] would
// lend their generic families to MS Mincho and MS Gothic through
// [equivalentGroups], which fontconfig does not, and fontconfig gives
// those two sans-serif. fontconfig appends sans-serif to a pattern that
// names none of them (conf.d/49-sansserif.conf).
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, Writer prints Latin
//     text under the missing families SimSun and FreeSerif in Noto Serif,
//     NSimSun and NanumGothicCoding in DejaVu Sans Mono, Kochi Gothic in
//     Noto Sans.
var fontconfigGenerics = func() map[string]generic {
	m := make(map[string]generic)
	for g, names := range map[generic][]string{
		genericSerif: {
			"Bitstream Vera Serif", "Cambria", "Constantia", "DejaVu Serif", "Elephant", "Garamond",
			"Georgia", "Liberation Serif", "Luxi Serif", "MS Serif", "Nimbus Roman No9 L", "Nimbus Roman",
			"Palatino Linotype", "Thorndale AMT", "Thorndale", "Times New Roman", "Times",
			"C059", "P052", "Standard Symbols PS", "URW Bookman",
			"Nazli", "Lotoos", "Mitra", "Ferdosi", "Badr", "Zar", "Titr", "Jadid", "Kochi Mincho",
			"AR PL SungtiL GB", "AR PL Mingti2L Big5", "NanumMyeongjo", "UnBatang",
			"Baekmuk Batang", "MgOpen Canonica", "Sazanami Mincho", "AR PL ZenKai Uni", "ZYSong18030",
			"FreeSerif", "SimSun",
		},
		genericSansSerif: {
			"Albany AMT", "Albany", "Arial Unicode MS", "Arial", "Bitstream Vera Sans", "Britannic",
			"Calibri", "Candara", "Century Gothic", "Corbel", "DejaVu Sans", "Helvetica LT Std",
			"Helvetica", "Haettenschweiler", "Liberation Sans", "MS Sans Serif", "Nimbus Sans L",
			"Nimbus Sans", "Luxi Sans", "Tahoma", "Trebuchet MS", "Twentieth Century", "Verdana",
			"Nimbus Sans Narrow", "URW Gothic",
			"Arshia", "Elham", "Farnaz", "Nasim", "Sina", "Roya", "Koodak", "Terafik", "Kochi Gothic",
			"AR PL KaitiM GB", "AR PL KaitiM Big5", "NanumGothic", "UnDotum",
			"Baekmuk Dotum", "MgOpen Moderna", "MgOpen Modata", "MgOpen Cosmetica", "Sazanami Gothic",
			"AR PL ShanHeiSun Uni", "FreeSans",
		},
		genericMonospace: {
			"Andale Mono", "Bitstream Vera Sans Mono", "Consolas", "Courier New", "Courier Std",
			"Courier", "Cumberland AMT", "Cumberland", "DejaVu Sans Mono", "Fixedsys", "Inconsolata",
			"Liberation Mono", "Luxi Mono", "Nimbus Mono L", "Nimbus Mono", "Nimbus Mono PS", "Terminal",
			"NSimSun", "NanumGothicCoding", "FreeMono",
		},
		genericFantasy:  {"Bauhaus Std", "Cooper Std", "Copperplate Gothic Std", "Impact"},
		genericCursive:  {"Comic Sans MS", "ITC Zapf Chancery Std", "Zapfino", "Z003"},
		genericSystemUI: {"Cantarell", "Noto Sans UI", "Segoe UI", "Segoe UI Historic", "Segoe UI Symbol"},
	} {
		for _, name := range names {
			m[familyKey(name)] = g
		}
	}
	return m
}()

// familyGeneric returns the generic family fontconfig gives the family of
// key: its own, else that of its first metric-compatible alias fontconfig
// names, as conf.d/30-metric-aliases.conf adds the aliases to the pattern
// before 45-latin.conf runs; genericNone for a family neither names.
func familyGeneric(key string) generic {
	if g, ok := fontconfigGenerics[key]; ok {
		return g
	}
	for _, alias := range metricAliases[key] {
		if g, ok := fontconfigGenerics[alias]; ok {
			return g
		}
	}
	return genericNone
}

// chromiumFamilies returns the keys of the families [FallbackChromium]
// tries for a character the matched face lacks, in order: each concrete
// family of families with its metric aliases, the families
// [BrowserFamilies] inserts included, and for a generic family without a
// browser default the first family of its list f holds.
func (f *Fonts) chromiumFamilies(families []string) []string {
	var l familyList
	for _, name := range families {
		g := genericOf(name)
		switch {
		case g == genericNone:
			l.addWithAliases(name)
		case browserDefaults[g] == "":
			var gl familyList
			gl.addGeneric(g, "")
			for _, key := range gl.keys {
				if len(f.byFamily[key]) > 0 {
					l.add(key)
					break
				}
			}
		}
	}
	return l.keys
}

// withoutBrowserDefaults returns families, a list [BrowserFamilies]
// rewrote, as close as it tells to the list it was given: without the
// families it puts before a generic family, and without the serif family
// it appends after the last of them. It returns families itself when
// [BrowserFamilies] inserted nothing, a new list otherwise.
func withoutBrowserDefaults(families []string) []string {
	var out []string
	for i, name := range families {
		switch {
		case isBrowserDefault(families, i):
		case i == len(families)-1 && i > 0 && genericOf(name) == genericSerif && isBrowserDefault(families, i-1) && !slices.ContainsFunc(families[:i-1], func(n string) bool { return genericOf(n) != genericNone }):
		default:
			if out != nil {
				out = append(out, name)
			}
			continue
		}
		if out == nil {
			out = append(make([]string, 0, len(families)), families[:i]...)
		}
	}
	if out == nil {
		return families
	}
	return out
}

// isBrowserDefault reports whether families[i] is the family
// [BrowserFamilies] puts before the generic family that follows it.
func isBrowserDefault(families []string, i int) bool {
	if i+1 >= len(families) {
		return false
	}
	d := browserDefaults[genericOf(families[i+1])]
	return d != "" && familyKey(d) == familyKey(families[i])
}

// libreOfficeFamilies returns the keys of the families
// [FallbackLibreOffice] tries for a character the matched face lacks, the
// concrete families of named with their metric aliases, and the generic
// family fontconfig ranks the rest of the faces by: that of the first entry
// of named that is a generic family or a family fontconfig gives one
// ([familyGeneric]), sans-serif when none is.
func libreOfficeFamilies(named []string) ([]string, generic) {
	var l familyList
	g := genericNone
	for _, name := range named {
		ng := genericOf(name)
		if ng == genericNone {
			l.addWithAliases(name)
			ng = familyGeneric(familyKey(name))
		}
		if g == genericNone {
			g = ng
		}
	}
	if g == genericNone {
		g = genericSansSerif
	}
	return l.keys, g
}

// matchFamilies returns the families [Fonts.Match] tries for style: the
// requested ones, then sans-serif, which takes an unknown family.
func matchFamilies(style Style, office bool) []string {
	return resolvedFamilies(style, office).match
}

// firstGeneric returns the first generic family style names, sans-serif
// when it names none.
func firstGeneric(style Style) generic {
	for _, name := range style.Families {
		if g := genericOf(name); g != genericNone {
			return g
		}
	}
	return genericSansSerif
}

// scriptFamilies returns the families fontconfig prefers for a character of
// script, as keys: the generic list of g for Latin, Greek and Cyrillic, the
// Noto CJK families for a CJK script with region's first, DejaVu Sans then
// the Noto families of the script for Arabic and Hebrew, and the Noto family
// of the script for Devanagari and Thai, after the orth-based preferences of
// fontconfig's conf.d/65-nonlatin.conf and conf.d/70-noto-cjk.conf. Other
// scripts have no preference.
//
// DejaVu Sans comes first for Arabic and Hebrew because fontconfig sorts the
// faces that cover a character by its family lists, and 60-latin.conf names
// DejaVu Sans in the sans-serif and serif lists where no list names a Noto
// Arabic or Hebrew family.
//
// # Corpus evidence
//
//   - probe, html: in the gotenberg/gotenberg:9.4.1 image, Chromium prints
//     a paragraph of Arabic that names no font in DejaVu Sans, although Noto
//     Sans Arabic, Noto Naskh Arabic and Noto Kufi Arabic are installed.
//   - probe, odt: LibreOffice in the same image prints the paragraph in
//     DejaVu Sans, and a paragraph of Hebrew too; fc-match -s there ranks
//     DejaVu Sans first for U+0627 and U+05D0 under sans-serif and serif.
func scriptFamilies(script language.Script, g generic, region string) []string {
	var l familyList
	switch script { //nolint:exhaustive // only the scripts the fontconfig confs prefer families for have a list
	case language.Latin, language.Greek, language.Cyrillic:
		l.addGeneric(g, "")
	case language.Han, language.Hiragana, language.Katakana, language.Hangul, language.Bopomofo:
		for _, rg := range append([]string{region}, cjkRegions...) {
			if rg == "" {
				continue
			}
			l.add(familyKey(cjkFamily(g, rg)))
			l.add(familyKey(cjkFamily(genericSansSerif, rg)))
		}
	case language.Arabic:
		for _, name := range []string{"DejaVu Sans", "Noto Sans Arabic", "Noto Naskh Arabic"} {
			l.add(familyKey(name))
		}
	case language.Hebrew:
		for _, name := range []string{"DejaVu Sans", "Noto Sans Hebrew"} {
			l.add(familyKey(name))
		}
	case language.Devanagari:
		l.add(familyKey("Noto Sans Devanagari"))
	case language.Thai:
		l.add(familyKey("Noto Sans Thai"))
	}
	return l.keys
}

// fallbackFamilies are the keys of the sans-serif list, aliases expanded,
// which a character no requested or script family covers tries before any
// other face. fontconfig adds sans-serif to a pattern that names no generic
// family (conf.d/49-sansserif.conf), and Chromium asks fontconfig for a
// character's fallback with no family at all, so the sans-serif list ranks
// the faces that cover the character where no other list names one.
//
// # Corpus evidence
//
//   - probe, html: in the gotenberg/gotenberg:9.4.1 image, Chromium prints
//     U+2605, U+2606, U+2713 and U+2717 of a paragraph that names no font
//     in DejaVu Sans, which neither Liberation Serif nor DejaVu Serif covers,
//     where litho drew them in Noto Sans CJK JP, the first face in index
//     order to cover them.
//   - probe, odt: LibreOffice in the same image prints them in DejaVu Sans.
var fallbackFamilies = func() []string {
	var l familyList
	l.addGeneric(genericSansSerif, "")
	return l.keys
}()

// request is the aspect a [Style] asks for.
type request struct {
	weight int
	slant  uint8
	// stretch is the width in percent; oblique the angle of an oblique
	// request, 0 for italic.
	stretch float64
	oblique float64
	// noBold and noItalic forbid synthesis.
	noBold, noItalic bool
	// rule is the fallback rule of the style, which ranks the instances of
	// a variable font (see [instanceWeightRank]).
	rule Fallback
}

// requestOf returns the aspect style asks for.
func requestOf(style Style) request {
	req := request{weight: int(style.weight()), stretch: style.stretch(), noBold: style.NoSyntheticBold, noItalic: style.NoSyntheticItalic, rule: style.Fallback.rule()}
	if style.Italic {
		req.slant = slantItalic
		req.oblique = style.Oblique
	}
	return req
}

// width returns the width r asks for in percent, 100 when unset.
func (r request) width() float64 {
	if r.stretch <= 0 {
		return 100
	}
	return r.stretch
}

// widthPercents maps an OS/2 usWidthClass, 1 to 9, to its font-stretch
// percentage (CSS Fonts 4, 2.3, Table 2).
var widthPercents = [10]float64{100, 50, 62.5, 75, 87.5, 100, 112.5, 125, 150, 200}

// widthPercent returns the font-stretch percentage of an OS/2 width class.
func widthPercent(class int) float64 {
	if class < 1 || class >= len(widthPercents) {
		return 100
	}
	return widthPercents[class]
}

// stretchOrder ranks a face of width have for a request of width want
// (CSS Fonts 4, 5.2, step 4a): the width itself, then, for a width up to
// 100%, the narrower ones, nearest first, then the wider ones; above
// 100%, the wider ones first.
func stretchOrder(want, have float64) (int, float64) {
	switch {
	case have == want:
		return 0, 0
	case want <= 100 && have < want, want > 100 && have > want:
		return 1, math.Abs(have - want)
	}
	return 2, math.Abs(have - want)
}

// skewOf returns the synthetic shear of a slanted request. CSS Fonts 4,
// 2.4 has a synthetic oblique face generated where no oblique face exists,
// slanted clockwise for a positive angle and counter-clockwise for a
// negative one, and leaves the slant to the user agent. Chromium shears
// italic, and oblique by an angle of at least [italicThreshold] degrees,
// by [syntheticItalicSkew] whatever the angle, and draws a smaller or a
// negative angle upright; litho follows Chromium.
//
// # Corpus evidence
//
//   - probe, html: Chromium in gotenberg/gotenberg:9.4.1 draws an
//     @font-face face with no oblique (Ahem) sheared by 0.25 for oblique
//     14, 15, 20, 30, 45, 60, 80, 89 and 90 degrees and for italic, and
//     upright for oblique 0.5 to 13.9 degrees and for every negative
//     angle tried (-1 to -90 degrees); again for 10, -10, 20 and -20
//     degrees in a screenshot: only 20 degrees is sheared.
func skewOf(req request) float64 {
	if req.oblique == 0 || req.oblique >= italicThreshold {
		return syntheticItalicSkew
	}
	return 0
}

// italicThreshold is the oblique angle, in degrees, from which Chromium
// counts a style as italic (FontSelectionValue's italic threshold) and
// synthesises a slant.
const italicThreshold = 14

// aspectRank orders fc for req: lower is better, compared field by field.
type aspectRank [6]int

// rankFace ranks fc against req in the order of CSS Fonts Level 4, 5.2
// (Matching font styles), which fontconfig shares: width (font-stretch)
// first, then slant (font-style), then weight (font-weight). Bold italic in a
// family of regular, bold and italic faces takes the italic face.
//
// A normal width is asked for, and narrower widths come before wider ones.
// An italic request takes italic, then oblique, then normal; a normal one
// normal, then oblique, then italic. For a weight between 400 and 500,
// weights up to 500 come first in ascending order, then the lighter ones in
// descending order, then the heavier ones. Below 400 lighter weights come
// first, above 500 heavier ones. The faces of a variable font, its named
// instances, rank by weight as [instanceWeightRank] says. Index order breaks
// ties.
//
// Under [FallbackChromium] a static face ranks by weight as fontconfig
// ranks it for Chromium, nearest in fontconfig's weight scale
// ([fontconfigDistance]), which departs from CSS Fonts 4, 5.2, step 4c:
// Chromium draws font-weight 510 to 551 with a family's 500 face where
// the clause takes its 600 one, on screen and in print alike. A tie goes
// to the face first in index order, as fontconfig's goes to the first
// face of its set.
func rankFace(req request, fc *Face) aspectRank {
	var r aspectRank
	k, d := stretchOrder(req.width(), widthPercent(fc.width))
	r[0], r[1] = k, int(d*8)
	if fc.slant != req.slant {
		r[2] = 2
		if fc.slant == slantOblique {
			r[2] = 1
		}
	}
	w, want := fc.weight, req.weight
	switch {
	case fc.axes != nil:
		r[3], r[4] = instanceWeightRank(want, w, req.rule)
	case req.rule == FallbackChromium:
		r[3] = fontconfigDistance(want, w)
	case want >= 400 && want <= 500:
		switch {
		case w >= want && w <= 500:
			r[3], r[4] = 0, w-want
		case w < want:
			r[3], r[4] = 1, want-w
		default:
			r[3], r[4] = 2, w-want
		}
	case want < 400:
		if w <= want {
			r[3], r[4] = 0, want-w
		} else {
			r[3], r[4] = 1, w-want
		}
	default:
		if w >= want {
			r[3], r[4] = 0, w-want
		} else {
			r[3], r[4] = 1, want-w
		}
	}
	r[5] = fc.order
	return r
}

// less reports whether a ranks before b.
func (a aspectRank) less(b aspectRank) bool {
	return slices.Compare(a[:], b[:]) < 0
}

// bestInFamily returns the face of family key that covers r, by its
// footprint, and ranks best for req, nil when none does. Ties go to index
// order.
func (f *Fonts) bestInFamily(key string, req request, r rune) *Face {
	var best *Face
	var bestRank aspectRank
	for _, fc := range f.byFamily[key] {
		if !fc.covers(r) {
			continue
		}
		if rank := rankFace(req, fc); best == nil || rank.less(bestRank) {
			best, bestRank = fc, rank
		}
	}
	return best
}

// The synthetic bold of Skia, which Chromium draws with: the outline is
// stroked with a line of fakeBoldSmallRatio of the size up to
// fakeBoldSmallSize points, fakeBoldLargeRatio from fakeBoldLargeSize
// points, interpolated linearly between (SkScalerContext's
// kStdFakeBoldInterpKeys and kStdFakeBoldInterpValues).
const (
	fakeBoldSmallSize  = 9.0
	fakeBoldLargeSize  = 36.0
	fakeBoldSmallRatio = 1.0 / 24
	fakeBoldLargeRatio = 1.0 / 32
)

// syntheticBoldDelta is how much heavier than the face a requested weight
// must be for Chromium to embolden it: a 700 request on a 400 face, not a
// 600 one.
const syntheticBoldDelta = 200

// syntheticItalicSkew is the shear Chromium slants a face without italic
// by, about 14 degrees.
const syntheticItalicSkew = 0.25

// synthesis returns the stroke width and skew that synthesise the bold and
// italic req asks for and fc lacks, at size points, as Chromium does (CSS
// Fonts 4, 3.5, font-synthesis: weight and style allowed by default): bold
// when the requested weight exceeds the face's by more than
// [syntheticBoldDelta], italic when an italic or oblique face is asked for
// and fc is upright.
func synthesis(req request, fc *Face, size float64) (stroke, skew float64) {
	if fc == nil {
		return 0, 0
	}
	if fc.doc != nil {
		return fc.doc.synthesis(req, size)
	}
	if req.weight > fc.weight+syntheticBoldDelta && !req.noBold {
		stroke = fakeBoldStroke(size)
	}
	if req.slant != slantNormal && fc.slant == slantNormal && !req.noItalic {
		skew = skewOf(req)
	}
	return stroke, skew
}

// fakeBoldStroke returns the width of the line Skia strokes a synthetic
// bold outline with at size points.
func fakeBoldStroke(size float64) float64 {
	ratio := fakeBoldSmallRatio
	switch {
	case size >= fakeBoldLargeSize:
		ratio = fakeBoldLargeRatio
	case size > fakeBoldSmallSize:
		t := (size - fakeBoldSmallSize) / (fakeBoldLargeSize - fakeBoldSmallSize)
		ratio = fakeBoldSmallRatio + float64(t*(fakeBoldLargeRatio-fakeBoldSmallRatio))
	}
	return size * ratio
}
