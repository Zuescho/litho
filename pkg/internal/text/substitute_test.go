package text

import "testing"

func TestLibreOfficeSubstitute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		family   string
		fixed    bool
		declared string
		want     string
	}{
		{"Comic Sans MS", false, "", "Z003"},
		{"Consolas", false, "", "DejaVu Sans Mono"},
		{"Garamond", false, "", "Noto Serif"},
		{"Georgia", false, "", "Noto Serif"},
		{"Aptos", false, "", "Noto Sans"},
		{"Impact", false, "", "Noto Sans"},
		{"Segoe UI", false, "", "Noto Sans"},
		{"Times-Roman", false, "", "Noto Sans"},
		{"Palatino Linotype", false, "", "P052"},
		{"Century Schoolbook", false, "", "C059"},
		{"Bookman Old Style", false, "", "URW Bookman"},
		// A declared serif or sans-serif generic replaces the family's own,
		// a URW stand-in aside; monospace, cursive and fantasy do not.
		{"Comic Sans MS", false, "serif", "Noto Serif"},
		{"Consolas", false, "sans-serif", "Noto Sans"},
		{"Aptos", false, "serif", "Noto Serif"},
		{"Aptos", false, "monospace", "Noto Sans"},
		{"Comic Sans MS", false, "fantasy", "Z003"},
		{"Palatino Linotype", false, "sans-serif", "P052"},
		// A fixed pitch takes the monospace face over either.
		{"Aptos", true, "", "DejaVu Sans Mono"},
		{"Aptos", true, "serif", "DejaVu Sans Mono"},
		{"Comic Sans MS", true, "", "DejaVu Sans Mono"},
		{"Palatino Linotype", true, "", "P052"},
	} {
		if got := LibreOfficeSubstitute(tc.family, tc.fixed, tc.declared); got != tc.want {
			t.Errorf("LibreOfficeSubstitute(%q, %v, %q) = %q, want %q", tc.family, tc.fixed, tc.declared, got, tc.want)
		}
	}
}

// substituteSink keeps the results of the allocation test alive.
var substituteSink string

func TestLibreOfficeSubstitute_AllocatesNothing(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() {
		substituteSink = LibreOfficeSubstitute("Comic Sans MS", false, "serif")
		substituteSink = LibreOfficeSubstitute("Liberation Serif", false, "")
	}); n != 0 {
		t.Errorf("%v allocations a call, want 0", n)
	}
	for _, name := range []string{"Comic Sans MS", " \"Palatino  Linotype\" ", "DejaVu\tSans", "Times-Roman"} {
		var buf [64]byte
		if got, want := string(asciiFamilyKey(buf[:0], name)), familyKey(name); got != want {
			t.Errorf("asciiFamilyKey(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestLibreOfficeAsianSubstitute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		family, declared, lang, want string
	}{
		{"Noto Sans CJK SC Regular", "", "zh-CN", "Noto Sans CJK SC"},
		{"Noto Sans CJK SC Regular", "", "zh-TW", "Noto Sans CJK TC"},
		{"Noto Sans CJK SC Regular", "", "zh-HK", "Noto Sans CJK HK"},
		{"Noto Sans CJK SC Regular", "", "ja-JP", "Noto Sans CJK JP"},
		{"Noto Sans CJK SC Regular", "", "ko-KR", "Noto Sans CJK KR"},
		// A language of no region takes Simplified Chinese.
		{"Noto Sans CJK SC Regular", "", "", "Noto Sans CJK SC"},
		{"Noto Sans CJK SC Regular", "", "en-US", "Noto Sans CJK SC"},
		// fontconfig gives SimSun serif and NSimSun monospace
		// (conf.d/40-nonlatin.conf), MS Mincho and MS Gothic none.
		{"SimSun", "", "zh-CN", "Noto Serif CJK SC"},
		{"NSimSun", "", "zh-CN", "Noto Sans Mono CJK SC"},
		{"MS Mincho", "", "ja-JP", "Noto Sans CJK JP"},
		{"MS Gothic", "", "ja-JP", "Noto Sans CJK JP"},
		// A declared serif or sans-serif generic replaces the family's own;
		// monospace and the others do not.
		{"Imaginary", "serif", "ja-JP", "Noto Serif CJK JP"},
		{"SimSun", "sans-serif", "zh-CN", "Noto Sans CJK SC"},
		{"Imaginary", "monospace", "zh-CN", "Noto Sans CJK SC"},
		{"Imaginary", "cursive", "zh-CN", "Noto Sans CJK SC"},
	} {
		if got := LibreOfficeAsianSubstitute(tc.family, tc.declared, tc.lang); got != tc.want {
			t.Errorf("LibreOfficeAsianSubstitute(%q, %q, %q) = %q, want %q", tc.family, tc.declared, tc.lang, got, tc.want)
		}
	}
}

func TestLibreOfficeAsianSubstitute_AllocatesNothing(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() {
		substituteSink = LibreOfficeAsianSubstitute("Noto Sans CJK SC Regular", "", "zh-TW")
		substituteSink = LibreOfficeAsianSubstitute("SimSun", "serif", "ja-JP")
	}); n != 0 {
		t.Errorf("%v allocations a call, want 0", n)
	}
}

func TestCJKRegion(t *testing.T) {
	t.Parallel()
	for lang, want := range map[string]string{
		"": "", "en": "", "en-US": "", "ja": "JP", "JA-jp": "JP", "ko_KR": "KR",
		"zh": "SC", "zh-CN": "SC", "zh-SG": "SC", "zh-Hans": "SC", "zh-TW": "TC", "zh-Hant-HK": "TC",
		"zh-HK": "HK", "zh--mo": "HK", "zh-Latn": "SC", "-ja": "JP", "zhx": "", "none": "",
	} {
		if got := cjkRegion(lang); got != want {
			t.Errorf("cjkRegion(%q) = %q, want %q", lang, got, want)
		}
	}
}
