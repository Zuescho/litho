package text

import (
	"context"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// familyFace builds a face of family covering U+0020, A and B, plus extra,
// with the weight and italic bit given.
func familyFace(family, subfamily string, weight uint16, italic bool, extra ...rune) []byte {
	glyphs := []fontbuild.Glyph{
		{Name: "space", Unicode: ' ', Advance: spaceAdvance, Empty: true},
		{Name: "A", Unicode: 'A', Advance: aAdvance},
		{Name: "B", Unicode: 'B', Advance: bAdvance},
	}
	for _, r := range extra {
		glyphs = append(glyphs, fontbuild.Glyph{Name: "u" + strings.ToUpper(string(r)), Unicode: r, Advance: 1000})
	}
	prog := fontbuild.TrueType{
		PostScriptName: strings.ReplaceAll(family+"-"+subfamily, " ", ""),
		Family:         family,
		Subfamily:      subfamily,
		NotdefAdvance:  500,
		Glyphs:         glyphs,
	}.Build()
	return withAspect(prog, weight, italic)
}

func TestMatch_MetricAliases(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t,
		fontFile{name: "a_dejavu.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false)},
		fontFile{name: "liberation_sans.ttf", data: familyFace("Liberation Sans", "Regular", 400, false)},
		fontFile{name: "liberation_serif.ttf", data: familyFace("Liberation Serif", "Regular", 400, false)},
		fontFile{name: "carlito.ttf", data: familyFace("Carlito", "Regular", 400, false)},
		fontFile{name: "cousine.ttf", data: familyFace("Cousine", "Regular", 400, false)},
	)
	for _, tc := range []struct {
		family, want string
	}{
		{"Arial", "Liberation Sans"},
		{"Helvetica", "Liberation Sans"},
		{"Times New Roman", "Liberation Serif"},
		{"Times", "Liberation Serif"},
		{"Calibri", "Carlito"},
		{"Courier New", "Cousine"},
		{"Courier", "Cousine"},
		{"Liberation Sans", "Liberation Sans"},
		{"Tinos", "Liberation Serif"},
		{"Unknown Family", "DejaVu Sans"},
	} {
		if got := f.Match(Style{Families: []string{tc.family}, Size: 10}).Family(); got != tc.want {
			t.Errorf("Match(%s) = %s, want %s", tc.family, got, tc.want)
		}
	}
}

// TestMatch_FontconfigAliasNames checks the names fontconfig's
// conf.d/30-metric-aliases.conf gives the URW base 35 families, the
// image's URW Bookman among them, and the Microsoft families it puts in
// their groups.
func TestMatch_FontconfigAliasNames(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t,
		fontFile{name: "a_dejavu.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false)},
		fontFile{name: "bookman.ttf", data: familyFace("URW Bookman", "Light", 300, false)},
		fontFile{name: "gothic.ttf", data: familyFace("URW Gothic", "Book", 400, false)},
		fontFile{name: "chancery.ttf", data: familyFace("Z003", "Medium Italic", 500, true)},
		fontFile{name: "palatino.ttf", data: familyFace("P052", "Roman", 400, false)},
		fontFile{name: "schoolbook.ttf", data: familyFace("C059", "Roman", 400, false)},
	)
	for _, tc := range []struct {
		family, want string
	}{
		{"ITC Bookman", "URW Bookman"},
		{"Bookman", "URW Bookman"},
		{"Bookman Old Style", "URW Bookman"},
		{"Avant Garde", "URW Gothic"},
		{"Zapf Chancery", "Z003"},
		{"Chancery URW", "Z003"},
		{"Palladio URW", "P052"},
		{"Palatino Linotype", "P052"},
		{"Century Schoolbook", "C059"},
	} {
		if got := f.Match(Style{Families: []string{tc.family}, Size: 10}).Family(); got != tc.want {
			t.Errorf("Match(%s) = %s, want %s", tc.family, got, tc.want)
		}
	}
}

// TestMatch_Equivalents checks the free families that stand in for
// Microsoft families fontconfig does not alias, and that a document whose
// family is installed keeps it.
func TestMatch_Equivalents(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t,
		fontFile{name: "a_dejavu.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false)},
		fontFile{name: "gothic.ttf", data: familyFace("URW Gothic", "Book", 400, false)},
		fontFile{name: "c059.ttf", data: familyFace("C059", "Roman", 400, false)},
		fontFile{name: "selawik.ttf", data: familyFace("Selawik", "Regular", 400, false)},
		fontFile{name: "comic.ttf", data: familyFace("Comic Relief", "Regular", 400, false)},
		fontFile{name: "mono.ttf", data: familyFace("DejaVu Sans Mono", "Book", 400, false)},
		fontFile{name: "ipam.ttf", data: familyFace("IPAMincho", "Regular", 400, false)},
		fontFile{name: "notomono.ttf", data: familyFace("Noto Sans Mono CJK JP", "Regular", 400, false)},
		fontFile{name: "uming.ttf", data: familyFace("AR PL UMing CN", "Light", 300, false)},
		fontFile{name: "gelasio.ttf", data: familyFace("Gelasio", "Regular", 400, false)},
	)
	for _, tc := range []struct {
		family, want string
	}{
		{"Century Gothic", "URW Gothic"},
		{"Century", "C059"},
		{"Segoe UI", "Selawik"},
		{"Comic Sans MS", "Comic Relief"},
		{"Lucida Sans Typewriter", "DejaVu Sans Mono"},
		{"Lucida Console", "DejaVu Sans Mono"},
		{"MS Mincho", "IPAMincho"},
		{"ＭＳ 明朝", "IPAMincho"},
		{"MS Gothic", "Noto Sans Mono CJK JP"},
		{"SimSun", "AR PL UMing CN"},
		{"宋体", "AR PL UMing CN"},
		{"Georgia", "Gelasio"},
	} {
		if got := f.Match(Style{Families: []string{tc.family}, Size: 10}).Family(); got != tc.want {
			t.Errorf("Match(%s) = %s, want %s", tc.family, got, tc.want)
		}
	}
	withGeorgia := newTestFonts(t,
		fontFile{name: "a_gelasio.ttf", data: familyFace("Gelasio", "Regular", 400, false)},
		fontFile{name: "b_georgia.ttf", data: familyFace("Georgia", "Regular", 400, false)},
		fontFile{name: "c_selawik.ttf", data: familyFace("Selawik", "Regular", 400, false)},
		fontFile{name: "d_segoe.ttf", data: familyFace("Segoe UI", "Regular", 400, false)},
	)
	for _, family := range []string{"Georgia", "Segoe UI"} {
		if got := withGeorgia.Match(Style{Families: []string{family}, Size: 10}).Family(); got != family {
			t.Errorf("with %s installed, Match(%s) = %s", family, family, got)
		}
	}
}

func TestMatch_GenericOrder(t *testing.T) {
	t.Parallel()
	// Liberation Serif sorts first, but 60-latin.conf lists DejaVu Serif
	// first.
	f := newTestFonts(t,
		fontFile{name: "a_liberation_serif.ttf", data: familyFace("Liberation Serif", "Regular", 400, false)},
		fontFile{name: "b_dejavu_serif.ttf", data: familyFace("DejaVu Serif", "Regular", 400, false)},
		fontFile{name: "c_noto_serif.ttf", data: familyFace("Noto Serif", "Regular", 400, false)},
		fontFile{name: "d_mono.ttf", data: familyFace("Liberation Mono", "Regular", 400, false)},
	)
	for _, tc := range []struct {
		families []string
		want     string
	}{
		{[]string{"serif"}, "DejaVu Serif"},
		{[]string{"Liberation Serif", "serif"}, "Liberation Serif"},
		{[]string{"monospace"}, "Liberation Mono"},
		// Nothing of sans-serif is indexed: the first face.
		{[]string{"sans-serif"}, "Liberation Serif"},
	} {
		if got := f.Match(Style{Families: tc.families, Size: 10}).Family(); got != tc.want {
			t.Errorf("Match(%q) = %s, want %s", tc.families, got, tc.want)
		}
	}
}

func TestBrowserFamilies_ResolveAsChromium(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in, want []string
	}{
		{nil, []string{"Times New Roman", "serif"}},
		{[]string{"Georgia"}, []string{"Georgia", "Times New Roman", "serif"}},
		{[]string{"Georgia", "Sans-Serif"}, []string{"Georgia", "Arial", "Sans-Serif"}},
		{[]string{"monospace"}, []string{"monospace"}},
		{[]string{"cursive", "fantasy"}, []string{"Comic Sans MS", "cursive", "Impact", "fantasy"}},
		// ui-monospace is no generic Chromium resolves on Linux.
		{[]string{"ui-monospace"}, []string{"ui-monospace", "Times New Roman", "serif"}},
	} {
		in := slices.Clone(tc.in)
		if got := BrowserFamilies(in, ""); !slices.Equal(got, tc.want) {
			t.Errorf("BrowserFamilies(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if !slices.Equal(in, tc.in) {
			t.Errorf("BrowserFamilies(%q) changed its argument", tc.in)
		}
	}
	// The DejaVu faces sort first and lead fontconfig's lists, but Chromium
	// asks for Times New Roman and Arial in place of serif and sans-serif,
	// which their metric aliases turn into the Liberation faces.
	f := newTestFonts(t,
		fontFile{name: "a_dejavu_serif.ttf", data: familyFace("DejaVu Serif", "Regular", 400, false)},
		fontFile{name: "b_dejavu_sans.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false)},
		fontFile{name: "c_dejavu_mono.ttf", data: familyFace("DejaVu Sans Mono", "Regular", 400, false)},
		fontFile{name: "d_liberation_serif.ttf", data: familyFace("Liberation Serif", "Regular", 400, false)},
		fontFile{name: "e_liberation_sans.ttf", data: familyFace("Liberation Sans", "Regular", 400, false)},
		fontFile{name: "f_liberation_mono.ttf", data: familyFace("Liberation Mono", "Regular", 400, false)},
	)
	for _, tc := range []struct {
		families []string
		want     string
	}{
		{[]string{"serif"}, "Liberation Serif"},
		{[]string{"sans-serif"}, "Liberation Sans"},
		{[]string{"Georgia", "serif"}, "Liberation Serif"},
		// An unavailable family alone takes Chromium's standard font.
		{[]string{"Georgia"}, "Liberation Serif"},
		{[]string{"DejaVu Serif", "serif"}, "DejaVu Serif"},
		// Chromium asks for "Monospace", which fontconfig resolves by its
		// own list: DejaVu Sans Mono first.
		{[]string{"monospace"}, "DejaVu Sans Mono"},
		{[]string{"system-ui"}, "DejaVu Sans"},
	} {
		if got := f.Match(Style{Families: BrowserFamilies(tc.families, ""), Size: 10}).Family(); got != tc.want {
			t.Errorf("Match(BrowserFamilies(%q)) = %s, want %s", tc.families, got, tc.want)
		}
	}
	// Without the Liberation faces, fontconfig's lists decide.
	g := newTestFonts(t,
		fontFile{name: "a_noto_serif.ttf", data: familyFace("Noto Serif", "Regular", 400, false)},
		fontFile{name: "b_dejavu_serif.ttf", data: familyFace("DejaVu Serif", "Regular", 400, false)},
	)
	if got := g.Match(Style{Families: BrowserFamilies([]string{"serif"}, ""), Size: 10}).Family(); got != "DejaVu Serif" {
		t.Errorf("serif without Liberation = %s, want DejaVu Serif", got)
	}
}

func TestChromiumHanRegion_ReadsTheScriptOfTheLanguage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		lang, want string
	}{
		{"", ""},
		{"en", ""},
		{"fr-CA", ""},
		{"x-ja", ""},
		{"ja", "JP"},
		{"JA", "JP"},
		{"ja-JP", "JP"},
		{"ja_JP", "JP"},
		{"ja-Hira", "JP"},
		{"ja-Latn", ""},
		{"ko", "KR"},
		{"ko-KP", "KR"},
		{"ko-Latn", ""},
		{"zh", "SC"},
		{"zh-CN", "SC"},
		{"zh-SG", "SC"},
		{"zh-Hans", "SC"},
		{"zh-Hans-HK", "SC"},
		{"zh-TW", "TC"},
		{"zh-HK", "TC"},
		{"zh-MO", "TC"},
		{"zh-Hant", "TC"},
		{"zh-Hant-CN", "TC"},
		{"zh-Latn", ""},
		{"yue", "TC"},
		{"yue-Hans", "SC"},
		{"cmn", "SC"},
		{"wuu", "SC"},
	} {
		if got := chromiumHanRegion(tc.lang); got != tc.want {
			t.Errorf("chromiumHanRegion(%q) = %q, want %q", tc.lang, got, tc.want)
		}
	}
}

func TestBrowserFamilies_CJKLanguageDrawsNotoCJK(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   []string
		lang string
		want []string
	}{
		{in: []string{"serif"}, lang: "ja", want: []string{"Noto Serif CJK JP", "Times New Roman", "serif"}},
		{in: []string{"sans-serif"}, lang: "zh-HK", want: []string{"Noto Sans CJK TC", "Arial", "sans-serif"}},
		{in: []string{"cursive"}, lang: "ko", want: []string{"Noto Sans CJK KR", "Comic Sans MS", "cursive"}},
		{in: []string{"monospace"}, lang: "ja", want: []string{"Noto Sans Mono CJK JP", "monospace"}},
		{in: []string{"monospace"}, lang: "zh-CN", want: []string{"monospace"}},
		{in: []string{"system-ui"}, lang: "ja", want: []string{"system-ui"}},
		{in: []string{"Georgia"}, lang: "zh", want: []string{"Georgia", "Noto Sans CJK SC", "Times New Roman", "serif"}},
		{in: []string{"serif"}, lang: "en", want: []string{"Times New Roman", "serif"}},
	} {
		if got := BrowserFamilies(tc.in, tc.lang); !slices.Equal(got, tc.want) {
			t.Errorf("BrowserFamilies(%q, %q) = %q, want %q", tc.in, tc.lang, got, tc.want)
		}
	}
	f := newTestFonts(t,
		fontFile{name: "a_dejavu_mono.ttf", data: familyFace("DejaVu Sans Mono", "Regular", 400, false)},
		fontFile{name: "b_liberation_serif.ttf", data: familyFace("Liberation Serif", "Regular", 400, false)},
		fontFile{name: "c_liberation_sans.ttf", data: familyFace("Liberation Sans", "Regular", 400, false)},
		fontFile{name: "d_serif_jp.ttf", data: familyFace("Noto Serif CJK JP", "Regular", 400, false)},
		fontFile{name: "e_sans_tc.ttf", data: familyFace("Noto Sans CJK TC", "Regular", 400, false)},
		fontFile{name: "f_mono_kr.ttf", data: familyFace("Noto Sans Mono CJK KR", "Regular", 400, false)},
		fontFile{name: "g_mono_jp.ttf", data: familyFace("Noto Sans Mono CJK JP", "Regular", 400, false)},
	)
	for _, tc := range []struct {
		families []string
		lang     string
		want     string
	}{
		{[]string{"serif"}, "ja", "Noto Serif CJK JP"},
		{[]string{"sans-serif"}, "zh-HK", "Noto Sans CJK TC"},
		{[]string{"Unknown"}, "zh-TW", "Noto Sans CJK TC"},
		{[]string{"monospace"}, "ja", "Noto Sans Mono CJK JP"},
		// fontconfig would prepend Noto Sans Mono CJK KR; Chromium does not.
		{[]string{"monospace"}, "ko", "DejaVu Sans Mono"},
		{[]string{"serif"}, "en", "Liberation Serif"},
		// No Noto Serif CJK KR: the family of a language-neutral page.
		{[]string{"serif"}, "ko", "Liberation Serif"},
	} {
		s := Style{Families: BrowserFamilies(tc.families, tc.lang), Lang: tc.lang, Fallback: FallbackChromium, Size: 10}
		if got := f.Match(s).Family(); got != tc.want {
			t.Errorf("Match(%q in %q) = %s, want %s", tc.families, tc.lang, got, tc.want)
		}
	}
}

func TestMatch_AspectScoring(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t,
		fontFile{name: "a_bold.ttf", data: familyFace("Fam", "Bold", 700, false)},
		fontFile{name: "b_light.ttf", data: familyFace("Fam", "Light", 300, false)},
		fontFile{name: "c_regular.ttf", data: familyFace("Fam", "Regular", 400, false)},
		fontFile{name: "d_italic.ttf", data: familyFace("Fam", "Italic", 400, true)},
		fontFile{name: "e_black.ttf", data: familyFace("Fam", "Black", 900, false)},
	)
	for _, tc := range []struct {
		weight int
		italic bool
		want   string
	}{
		{700, false, "a_bold"},
		{500, false, "c_regular"},
		{450, false, "c_regular"},
		{400, false, "c_regular"},
		{600, false, "a_bold"},
		{800, false, "e_black"},
		{350, false, "b_light"},
		{200, false, "b_light"},
		{400, true, "d_italic"},
	} {
		got := f.Match(Style{Families: []string{"Fam"}, Weight: tc.weight, Italic: tc.italic, Size: 10})
		if !strings.Contains(got.Key(), tc.want) {
			t.Errorf("Match(weight %d, italic %v) = %s, want %s", tc.weight, tc.italic, got.Key(), tc.want)
		}
	}
}

func TestMatch_SlantBeforeWeight(t *testing.T) {
	t.Parallel()
	files := []fontFile{
		{name: "a_regular.ttf", data: familyFace("Fam", "Regular", 400, false)},
		{name: "b_bold.ttf", data: familyFace("Fam", "Bold", 700, false)},
		{name: "c_italic.ttf", data: familyFace("Fam", "Italic", 400, true)},
	}
	boldItalic := Style{Families: []string{"Fam"}, Weight: 700, Italic: true, Size: 10}
	// CSS Fonts 4, 5.2: font-style narrows the set before font-weight.
	if got := newTestFonts(t, files...).Match(boldItalic); !strings.Contains(got.Key(), "c_italic") {
		t.Errorf("bold italic without a bold italic face = %s, want the italic face", got.Key())
	}
	files = append(files, fontFile{name: "d_bold_italic.ttf", data: familyFace("Fam", "Bold Italic", 700, true)})
	if got := newTestFonts(t, files...).Match(boldItalic); !strings.Contains(got.Key(), "d_bold_italic") {
		t.Errorf("bold italic = %s, want the bold italic face", got.Key())
	}
}

func TestLayout_CJKFallbackByLang(t *testing.T) {
	t.Parallel()
	const han = '日'
	f := newTestFonts(t,
		fontFile{name: "a_sans.ttf", data: familyFace("Test Sans", "Regular", 400, false)},
		fontFile{name: "b_other_cjk.ttf", data: familyFace("Other CJK", "Regular", 400, false, han)},
		fontFile{name: "c_kr.ttf", data: familyFace("Noto Sans CJK KR", "Regular", 400, false, han)},
		fontFile{name: "d_sc.ttf", data: familyFace("Noto Sans CJK SC", "Regular", 400, false, han)},
		fontFile{name: "e_jp.ttf", data: familyFace("Noto Sans CJK JP", "Regular", 400, false, han)},
	)
	for _, tc := range []struct {
		lang, want string
	}{
		{"", "e_jp"},
		{"ja", "e_jp"},
		{"zh-CN", "d_sc"},
		{"ko-KR", "c_kr"},
		{"fr", "e_jp"},
	} {
		s := style()
		s.Lang = tc.lang
		lines, rep := layout(t, f, "A日", s, 100, Collapse)
		if len(rep.MissingGlyphs) != 0 || len(lines[0].Runs) != 2 {
			t.Fatalf("lang %q: report %+v, runs %d", tc.lang, rep, len(lines[0].Runs))
		}
		if k := lines[0].Runs[1].Face.Key; !strings.Contains(k, tc.want) {
			t.Errorf("lang %q: 日 drawn with %s, want %s", tc.lang, k, tc.want)
		}
	}
	// A generic family in a CJK language matches the Noto CJK face first,
	// as 70-noto-cjk.conf prepends it.
	if got := f.Match(Style{Families: []string{"sans-serif"}, Lang: "zh-Hans", Size: 10}).Family(); got != "Noto Sans CJK SC" {
		t.Errorf("sans-serif in zh-Hans = %s", got)
	}
}

func TestLayout_ArabicAndHebrewFallBackToDejaVuSansFirst(t *testing.T) {
	t.Parallel()
	const alef, hebrewAlef = 'ا', 'א'
	f := newTestFonts(t,
		fontFile{name: "a_sans.ttf", data: familyFace("Test Sans", "Regular", 400, false)},
		fontFile{name: "b_arabic.ttf", data: familyFace("Noto Sans Arabic", "Regular", 400, false, alef)},
		fontFile{name: "c_naskh.ttf", data: familyFace("Noto Naskh Arabic", "Regular", 400, false, alef)},
		fontFile{name: "d_hebrew.ttf", data: familyFace("Noto Sans Hebrew", "Regular", 400, false, hebrewAlef)},
		fontFile{name: "e_dejavu.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false, alef, hebrewAlef)},
	)
	for _, text := range []string{"A" + string(alef), "A" + string(hebrewAlef)} {
		lines, rep := layout(t, f, text, style(), 100, Collapse)
		if len(rep.MissingGlyphs) != 0 || len(lines[0].Runs) != 2 {
			t.Fatalf("%q: report %+v, runs %d", text, rep, len(lines[0].Runs))
		}
		for _, r := range lines[0].Runs {
			if r.Face.Key != lines[0].Runs[0].Face.Key && !strings.Contains(r.Face.Key, "e_dejavu") {
				t.Errorf("%q: drawn with %s, want DejaVu Sans", text, r.Face.Key)
			}
		}
	}
}

func TestLayout_SymbolsFallBackToTheSansSerifListBeforeOtherFaces(t *testing.T) {
	t.Parallel()
	const star = '★'
	f := newTestFonts(t,
		fontFile{name: "a_sans.ttf", data: familyFace("Test Sans", "Regular", 400, false)},
		fontFile{name: "b_cjk.ttf", data: familyFace("Noto Sans CJK JP", "Regular", 400, false, star)},
		fontFile{name: "c_dejavu.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false, star)},
	)
	lines, rep := layout(t, f, "A"+string(star), style(), 100, Collapse)
	if len(rep.MissingGlyphs) != 0 || len(lines[0].Runs) != 2 {
		t.Fatalf("report %+v, runs %d", rep, len(lines[0].Runs))
	}
	if k := lines[0].Runs[1].Face.Key; !strings.Contains(k, "c_dejavu") {
		t.Errorf("★ drawn with %s, want DejaVu Sans", k)
	}
}

func TestFonts_LoadsFacesLazily(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "digits.ttf", data: testDigits()})...)
	if n := f.loadedFaces(); n != 0 {
		t.Fatalf("NewFonts loaded %d fonts", n)
	}
	for _, fc := range f.faces {
		if fc.font != nil {
			t.Fatalf("face %s holds a parsed font", fc.Key())
		}
	}
	if m := f.Match(style()).Metrics(10); m.Ascent <= 0 || f.loadedFaces() != 0 {
		t.Errorf("Metrics %+v loaded %d fonts", m, f.loadedFaces())
	}
	layout(t, f, "AB", style(), 100, Collapse)
	if n := f.loadedFaces(); n != 1 {
		t.Errorf("a layout drawing with one face loaded %d fonts", n)
	}
	layout(t, f, "AD", style(), 100, Collapse)
	if n := f.loadedFaces(); n != 2 {
		t.Errorf("a fallback face loaded %d fonts in all, want 2", n)
	}
}

func TestFonts_EvictsPastTheCountCap(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, sansFamily()...)
	f.maxLoaded = 2
	bold, italic := style(), style()
	bold.Weight = 700
	italic.Italic = true
	want, _ := layout(t, f, "AB", style(), 100, Collapse)
	layout(t, f, "AB", bold, 100, Collapse)
	layout(t, f, "AB", italic, 100, Collapse)
	if n := f.loadedFaces(); n != 2 {
		t.Fatalf("cache holds %d fonts, cap 2", n)
	}
	regular := f.Match(style())
	f.mu.Lock()
	evicted := regular.font == nil
	f.mu.Unlock()
	if !evicted {
		t.Error("the least recently used font stayed loaded")
	}
	// A face that left the cache loads again and lays out the same.
	got, _ := layout(t, f, "AB", style(), 100, Collapse)
	if lineText(got[0]) != lineText(want[0]) || got[0].Width != want[0].Width || got[0].Runs[0].Face != want[0].Runs[0].Face {
		t.Error("a reloaded face lays out differently")
	}
	if n := f.loadedFaces(); n != 2 {
		t.Errorf("cache holds %d fonts after a reload, cap 2", n)
	}
}

func TestFonts_EvictsPastTheByteCap(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, sansFamily()...)
	f.maxLoadedBytes = 1
	bold := style()
	bold.Weight = 700
	layout(t, f, "AB", style(), 100, Collapse)
	layout(t, f, "AB", bold, 100, Collapse)
	// The font just loaded stays, past the byte cap.
	if n := f.loadedFaces(); n != 1 {
		t.Errorf("cache holds %d fonts, want only the last", n)
	}
}

// systemFontsDir is the macOS system font directory the memory test
// indexes.
const systemFontsDir = "/System/Library/Fonts"

// TestNewFonts_SystemFontsFootprint indexes the system fonts of the machine
// and checks that the index stays small and fast: a font set of about 800
// faces, CJK collections included.
func TestNewFonts_SystemFontsFootprint(t *testing.T) {
	if _, err := os.Stat(systemFontsDir); err != nil {
		t.Skipf("no %s", systemFontsDir)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	f, err := NewFonts(context.Background(), nil, []string{systemFontsDir})
	if err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&after)
	kept := int64(after.HeapAlloc) - int64(before.HeapAlloc) //nolint:gosec // heap sizes fit int64
	t.Logf("%d faces indexed in %v, %.1f MiB kept", f.Len(), elapsed, float64(kept)/(1<<20))
	if f.Len() == 0 {
		t.Fatal("no face indexed")
	}
	if kept > 64<<20 {
		t.Errorf("index keeps %d bytes, want under 64 MiB", kept)
	}
	if !raceEnabled && elapsed > testlimit.Duration(time.Second) {
		t.Errorf("indexing took %v, want under 1 s", elapsed)
	}
	if f.loadedFaces() != 0 {
		t.Errorf("indexing loaded %d fonts", f.loadedFaces())
	}
	runtime.KeepAlive(f)
}

// loadedFaces returns the number of parsed fonts the cache of f holds.
func (f *Fonts) loadedFaces() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loaded
}

func TestGenericOfIgnoresCaseAndSpaces(t *testing.T) {
	for name, want := range map[string]generic{
		"serif": genericSerif, " Sans-Serif ": genericSansSerif, "MONOSPACE": genericMonospace,
		"System-UI": genericSystemUI, "Liberation Sans": genericNone, "": genericNone,
		// U+017F folds to s but lower-cases to itself: not serif.
		"ſerif": genericNone,
		// CSS Fonts 4, 2.1.1: a quoted name is a family name.
		`"fantasy"`: genericNone, `"serif"`: genericNone,
	} {
		if got := genericOf(name); got != want {
			t.Errorf("genericOf(%q) = %d, want %d", name, got, want)
		}
	}
}

func TestQuotedGenericNamesAFamily(t *testing.T) {
	// CSS Fonts 4, 2.1.1: "cursive" in quotes names a family called
	// cursive, never the generic family's preference list.
	got := requestedFamilies(Style{Families: []string{`"cursive"`, "serif"}})
	if want := append([]string{"cursive"}, requestedFamilies(Style{Families: []string{"serif"}})...); !slices.Equal(got, want) {
		t.Errorf("quoted cursive requests %q, want %q", got, want)
	}
	if got := familyKey(`"Fantasy"`); got != "fantasy" {
		t.Errorf("familyKey of a quoted name = %q, want the quotes dropped", got)
	}
}

func TestResolvedFamiliesKeepListsAndLanguagesApart(t *testing.T) {
	sans := requestedFamilies(Style{Families: []string{"sans-serif"}})
	cases := []Style{
		{Families: []string{"a:b"}},
		{Families: []string{"a", "b"}},
		{Families: []string{""}},
		{},
		{Families: []string{"sans-serif"}, Lang: "ja"},
	}
	seen := map[string]Style{}
	for _, st := range cases {
		key := strings.Join(requestedFamilies(st), ",")
		if prev, ok := seen[key]; ok {
			t.Errorf("%+v and %+v resolve to one list %q", prev, st, key)
		}
		seen[key] = st
	}
	if got := requestedFamilies(Style{}); !slices.Equal(got, sans) {
		t.Errorf("no family resolves to %q, sans-serif to %q", got, sans)
	}
}

func TestMatchFamiliesLeavesTheRequestedListAlone(t *testing.T) {
	st := Style{Families: []string{"Liberation Sans", "serif"}}
	want := slices.Clone(requestedFamilies(st))
	for range 2 {
		if m := matchFamilies(st, false); len(m) <= len(want) {
			t.Fatalf("matchFamilies = %q, no fallback after %q", m, want)
		}
	}
	if got := requestedFamilies(st); !slices.Equal(got, want) {
		t.Errorf("requestedFamilies = %q after matchFamilies, want %q", got, want)
	}
}

// TestMatch_StaticWeightUnderChromium pins that the static faces of an
// installed family rank by weight as Chromium ranks them through
// fontconfig under [FallbackChromium] (see [fontconfigDistance], which
// holds the measurements), and by CSS Fonts 4, 5.2 under the other rules.
func TestMatch_StaticWeightUnderChromium(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t,
		fontFile{name: "a_bold.ttf", data: familyFace("Fam", "Bold", 700, false)},
		fontFile{name: "b_medium.ttf", data: familyFace("Fam", "Medium", 500, false)},
		fontFile{name: "c_regular.ttf", data: familyFace("Fam", "Regular", 400, false)},
		fontFile{name: "d_semibold.ttf", data: familyFace("Fam", "SemiBold", 600, false)},
	)
	for _, tc := range []struct {
		weight int
		rule   Fallback
		want   string
	}{
		{449, FallbackChromium, "c_regular"},
		{450, FallbackChromium, "b_medium"},
		{510, FallbackChromium, "b_medium"},
		{551, FallbackChromium, "b_medium"},
		{552, FallbackChromium, "d_semibold"},
		{649, FallbackChromium, "d_semibold"},
		{650, FallbackChromium, "a_bold"},
		{510, FallbackLibreOffice, "d_semibold"},
		{450, FallbackLibreOffice, "b_medium"},
		{649, FallbackLibreOffice, "a_bold"},
	} {
		s := Style{Families: []string{"Fam"}, Weight: tc.weight, Size: 10, Fallback: tc.rule}
		if got := f.Match(s); !strings.Contains(got.Key(), tc.want) {
			t.Errorf("weight %d, rule %v: %s, want %s", tc.weight, tc.rule, got.Key(), tc.want)
		}
	}
}

// TestMatch_GenericMath resolves the math family to the math faces of
// fontconfig's lists, then to sans-serif; Chromium resolves it to its
// standard font.
func TestMatch_GenericMath(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t,
		fontFile{name: "a_liberation_serif.ttf", data: familyFace("Liberation Serif", "Regular", 400, false)},
		fontFile{name: "b_dejavu_sans.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false)},
		fontFile{name: "c_dejavu_math.ttf", data: familyFace("DejaVu Math TeX Gyre", "Regular", 400, false)},
	)
	if got := f.Match(Style{Families: []string{"math"}, Size: 10}).Family(); got != "DejaVu Math TeX Gyre" {
		t.Errorf("Match(math) = %s, want DejaVu Math TeX Gyre", got)
	}
	if got := f.Match(Style{Families: []string{"math"}, Size: 10, Lang: "ja"}).Family(); got != "DejaVu Math TeX Gyre" {
		t.Errorf("Match(math) in Japanese = %s, want DejaVu Math TeX Gyre", got)
	}
	g := newTestFonts(t,
		fontFile{name: "a_liberation_serif.ttf", data: familyFace("Liberation Serif", "Regular", 400, false)},
		fontFile{name: "b_dejavu_sans.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false)},
	)
	if got := g.Match(Style{Families: []string{"math"}, Size: 10}).Family(); got != "DejaVu Sans" {
		t.Errorf("Match(math) without a math face = %s, want the sans-serif DejaVu Sans", got)
	}
	// Chromium asks for the family its settings name for math, then for
	// its standard font.
	if got := BrowserFamilies([]string{"math"}, ""); !slices.Equal(got, []string{"Latin Modern Math", "Times New Roman", "serif"}) {
		t.Errorf("BrowserFamilies(math) = %q", got)
	}
}

// requestedFamilies returns the keys of the families style asks for, as
// [resolvedFamilies] lists them. The list is shared: the caller reads it
// and never writes it.
func requestedFamilies(style Style) []string {
	return resolvedFamilies(style, false).requested
}

// TestMatch_LocalizedFamilies locks that a Windows face named in its own
// script resolves as its English name does: to an installed face of the
// family, to the family's metric-compatible faces, and to a face that
// records the localized name itself.
func TestMatch_LocalizedFamilies(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t,
		fontFile{name: "a_dejavu.ttf", data: familyFace("DejaVu Sans", "Regular", 400, false)},
		fontFile{name: "dotum.ttf", data: familyFace("Dotum", "Regular", 400, false)},
		fontFile{name: "ipamincho.ttf", data: familyFace("IPAMincho", "Regular", 400, false)},
		fontFile{name: "uming.ttf", data: familyFace("AR PL UMing CN", "Light", 400, false)},
		fontFile{name: "yahei.ttf", data: familyFace("微软雅黑", "Regular", 400, false)},
	)
	for _, tc := range []struct {
		family, want string
	}{
		{"돋움", "Dotum"},
		{"Dotum", "Dotum"},
		{"ＭＳ 明朝", "IPAMincho"},
		{"MS Mincho", "IPAMincho"},
		{"宋体", "AR PL UMing CN"},
		{"굴림", "DejaVu Sans"},
		{"微软雅黑", "微软雅黑"},
	} {
		if got := f.Match(Style{Families: []string{tc.family}, Size: 10}).Family(); got != tc.want {
			t.Errorf("Match(%s) = %s, want %s", tc.family, got, tc.want)
		}
	}
	if !f.Covers("돋움", true, 'A') || f.Covers("돋움", false, 'A') {
		t.Error("Covers(돋움): want Dotum's coverage through the aliases alone")
	}
	if got := metricAliases[familyKey("IPAMincho")]; strings.Join(got, ",") != "msmincho,ｍｓ明朝" {
		t.Errorf("IPAMincho's aliases %q, want MS Mincho then ＭＳ 明朝", got)
	}
}

// TestLocalizedNames reads the family names a name table records in
// Chinese, Japanese or Korean on the Windows platform, and leaves the
// other languages, the other name IDs, the other platforms and a record
// past the table's end.
func TestLocalizedNames(t *testing.T) {
	t.Parallel()
	type rec struct {
		platform, encoding, lang, id uint16
		s                            string
	}
	recs := []rec{
		{3, 1, 0x0409, 1, "Malgun Gothic"},
		{3, 1, 0x0412, 1, "맑은 고딕"},
		{3, 1, 0x0412, 4, "맑은 고딕 Bold"},
		{3, 1, 0x0411, 16, "游ゴシック"},
		{3, 1, 0x0804, 1, "맑은 고딕"},
		{3, 1, 0x040c, 1, "Gothique"},
		{3, 1, 0x0c04, 1, "微軟正黑體"},
		{1, 0, 0, 1, "Mac"},
		{3, 1, 0x0412, 1, "\U0001F600"},
	}
	var strs []byte
	table := []byte{0, 0, 0, byte(len(recs)), 0, byte(6 + 12*len(recs))}
	for _, r := range recs {
		var enc []byte
		for _, u := range utf16.Encode([]rune(r.s)) {
			enc = append(enc, byte(u>>8), byte(u))
		}
		off := len(strs)
		strs = append(strs, enc...)
		for _, v := range []uint16{r.platform, r.encoding, r.lang, r.id, uint16(len(enc)), uint16(off)} {
			table = append(table, byte(v>>8), byte(v))
		}
	}
	raw := append(table, strs...)
	if got := localizedNames(raw); strings.Join(got, "|") != "맑은 고딕|游ゴシック|微軟正黑體|\U0001F600" {
		t.Errorf("localizedNames = %q", got)
	}
	if got := localizedNames(raw[:6+12*3]); strings.Join(got, "|") != "" {
		t.Errorf("records with no strings: %q, want none", got)
	}
	if got := localizedNames(raw[:4]); got != nil {
		t.Errorf("a cut header: %q, want nil", got)
	}
}

// TestOfficeEastAsianFamily locks the Korean faces of Windows by their
// English and Korean names, spaces and case aside, and that asking
// allocates nothing.
func TestOfficeEastAsianFamily(t *testing.T) {
	// Not parallel: testing.AllocsPerRun refuses a parallel test.
	for name, want := range map[string]bool{
		"Malgun Gothic": true, "MALGUNGOTHIC": true, "맑은 고딕": true, "맑은고딕": true,
		"Dotum": true, "돋움": true, "Gulim": true, "Batang": true, " 바탕 ": true,
		"ＭＳ 明朝": false, "MS Mincho": false, "Arial": false, "Malgun": false, "": false,
	} {
		if got := OfficeEastAsianFamily(name); got != want {
			t.Errorf("OfficeEastAsianFamily(%q) = %v, want %v", name, got, want)
		}
	}
	for _, name := range []string{"Times New Roman", "MS Gothic", "Dotum"} {
		if n := testing.AllocsPerRun(100, func() { OfficeEastAsianFamily(name) }); n != 0 {
			t.Errorf("%s: %v allocations, want none", name, n)
		}
	}
}

// TestHangulFallback locks the keys a Hangul character tries first under
// [FallbackExcel].
func TestHangulFallback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		named []string
		want  []string
	}{
		{[]string{"Calibri", "Arial", "MS Gothic", "serif"}, []string{"malgungothic", "맑은고딕", "dotum", "돋움", "notosanscjkkr"}},
		{[]string{"Times New Roman", "Arial", "MS Mincho"}, []string{"batang", "바탕", "notoserifcjkkr", "notosanscjkkr"}},
		{[]string{"돋움", "MS Gothic"}, []string{"돋움", "dotum", "notosanscjkkr"}},
		{[]string{"Calibri", "serif", "MS Gothic"}, nil},
		{[]string{"Calibri", "Arial"}, nil},
	} {
		if got := hangulFallback(tc.named); !slices.Equal(got, tc.want) {
			t.Errorf("hangulFallback(%q) = %q, want %q", tc.named, got, tc.want)
		}
	}
}
