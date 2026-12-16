package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gotenberg/litho/test/integration/fixture/pdfgen"
)

// testFixtureFaces is a fixture font index of the families the stand-ins
// name, each covering Basic Latin, and Noto Sans CJK JP covering the CJK
// Unified Ideographs too.
func testFixtureFaces() *fixtureFaces {
	latin := coverage{{' ', '~'}}
	f := &fixtureFaces{byFamily: map[string]map[string]coverage{}}
	for _, family := range []string{"liberationsans", "liberationserif", "liberationmono", "dejavusansmono", "carlito", "caladea", "opensymbol"} {
		f.byFamily[family] = map[string]coverage{"": latin, "bold": latin}
	}
	f.byFamily["notosanscjkjp"] = map[string]coverage{"": {{' ', '~'}, {0x4E00, 0x9FFF}}}
	return f
}

func TestFaceCovered(t *testing.T) {
	fixture := testFixtureFaces()
	for name, want := range map[string]bool{
		"Calibri":                  true,
		"Calibri-Bold":             true,
		"Calibri,BoldItalic":       true,
		"Calibri-Light":            false,
		"Calibri-LightItalic":      false,
		"CalibriLight":             false,
		"Cambria-Italic":           true,
		"CambriaMath":              false,
		"ArialMT":                  true,
		"Arial-BoldMT":             true,
		"Arial-Black":              false,
		"ArialNarrow":              false,
		"TimesNewRomanPSMT":        true,
		"TimesNewRomanPS-ItalicMT": true,
		"CourierNewPSMT":           true,
		"Helvetica,Bold":           true,
		"Times-Roman":              true,
		"SymbolMT":                 true,
		"Wingdings-Regular":        true,
		"Webdings":                 false,
		"LiberationSans-Bold":      true,
		"DejaVuSansMono":           true,
		"Carlito-Italic":           true,
		"NotoSansCJKjp-Regular":    true,
		"OpenSymbol":               true,
		"___WRD_EMBED_SUB_1434":    true,
		"Aptos":                    false,
		"Aptos-Narrow":             false,
		"MS Gothic":                false,
		"Tahoma":                   false,
		"SegoeUISymbol":            false,
	} {
		if got := faceCovered(name, nil, fixture); got != want {
			t.Errorf("faceCovered(%q) = %v, want %v", name, got, want)
		}
	}
	// With the core fonts, as the formats Microsoft Office judges convert,
	// Webdings and Courier New are drawn from their own faces, the styles
	// they hold alone.
	core := testFixtureFaces()
	core.byFamily["webdings"] = map[string]coverage{"": {{' ', 0xFF}, {0xF020, 0xF0FF}}}
	core.byFamily["couriernew"] = map[string]coverage{"": {{' ', '~'}}, "bold": {{' ', '~'}}}
	for name, want := range map[string]bool{
		"Webdings":            true,
		"CourierNewPSMT":      true,
		"CourierNewPS-BoldMT": true,
		"Wingdings-Regular":   true,
	} {
		if got := faceCovered(name, nil, core); got != want {
			t.Errorf("with the core fonts, faceCovered(%q) = %v, want %v", name, got, want)
		}
	}
	if !faceCovered("Webdings", []rune{0xF045}, core) || faceCovered("Webdings", []rune{0xF045}, fixture) {
		t.Error("a Webdings code is drawn from Webdings alone")
	}
	// Arial Black, which the core fonts hold under the family Arial, draws
	// its own style alone: Liberation Sans draws Arial's others.
	core.byFamily["arial"] = map[string]coverage{"black": {{' ', '~'}}}
	core.byFamily["liberationsans"] = map[string]coverage{"": {{' ', '~'}, {0x5D0, 0x5EA}}}
	for _, tc := range []struct {
		name, drawn string
		want        bool
	}{
		{"ArialMT", "Hi שלום", true},
		{"Arial-Black", "Hi", true},
		{"Arial-Black", "Hi שלום", false},
	} {
		if got := faceCovered(tc.name, []rune(tc.drawn), core); got != tc.want {
			t.Errorf("with Arial Black, faceCovered(%q, %q) = %v, want %v", tc.name, tc.drawn, got, tc.want)
		}
	}
	for _, tc := range []struct {
		name  string
		drawn string
		want  bool
	}{
		{"ArialMT", "Hello, world", true},
		{"ArialMT", "Hello سلام", false},
		{"Arial-BoldMT", "שלום", false},
		{"Calibri", "Tab\tand line\n", true},
		{"NotoSansCJKjp-Regular", "日本語 text", true},
		{"NotoSansCJKjp-Regular", "日本語ですね", false},
		{"Wingdings-Regular", "\uf0a7", true},
		{"___WRD_EMBED_SUB_1434", "ก", true},
	} {
		if got := faceCovered(tc.name, []rune(tc.drawn), fixture); got != tc.want {
			t.Errorf("faceCovered(%q, %q) = %v, want %v", tc.name, tc.drawn, got, tc.want)
		}
	}
}

// TestFaceCovered_FreeEquivalents checks the stand-ins of the free faces
// that carry Microsoft faces' advances: each in the styles it was proven
// in, for the characters it holds, never for one it sets otherwise, and
// the East Asian ones for wide characters alone.
func TestFaceCovered_FreeEquivalents(t *testing.T) {
	latin := coverage{{' ', '~'}, {0xA0, 0x17F}}
	cjk := coverage{{' ', '~'}, {0x3000, 0x30FF}, {0x4E00, 0x9FFF}}
	f := &fixtureFaces{byFamily: map[string]map[string]coverage{}}
	for _, family := range []string{"caladea", "gelasio", "selawik", "winetahoma", "comicrelief", "urwgothic", "c059", "urwbookman", "nimbussansnarrow", "dejavusansmono", "liberationsans"} {
		f.byFamily[family] = map[string]coverage{"": latin, "bold": latin, "italic": latin, "bolditalic": latin, "light": latin, "semilight": latin}
	}
	for _, family := range []string{"ipamincho", "notosansmonocjkjp", "umingcn", "notosanscjktc", "notosanscjkjp", "notoserifcjktc"} {
		f.byFamily[family] = map[string]coverage{"": cjk}
	}
	f.byFamily["umingcn"][""] = append(cjk, runeRange{0x2022, 0x2022})
	for _, tc := range []struct {
		name, drawn string
		want        bool
	}{
		{"Georgia", "Hello, world", true},
		{"Georgia-BoldItalic", "Hello", true},
		{"Georgia-Italic", "Öl", false},
		{"Georgia-Bold", "Σ", false},
		{"SegoeUI", "Hello", true},
		{"SegoeUI-Light", "Hello", true},
		{"SegoeUI-Semibold", "Hello", false},
		{"SegoeUI-Italic", "Hello", false},
		{"Tahoma", "Hello", true},
		{"Tahoma-Bold", "Hello", true},
		{"Tahoma-Bold", "zebra", false},
		{"Tahoma-Italic", "Hello", false},
		{"ComicSansMS", "Hello", true},
		{"ComicSansMS", "š", false},
		{"CenturyGothic-Bold", "No. 1", true},
		{"CenturyGothic-Bold", "#1", false},
		{"CenturySchoolbook-Bold", "Hello", true},
		{"Century", "Hello", true},
		{"BookmanOldStyle", "Hello", true},
		{"ArialNarrow-Bold", "Hello", true},
		{"ArialNarrow", "±1", false},
		{"LucidaSans-Typewriter", "x = 1", true},
		{"LucidaSans-TypewriterBold", "x = 1", true},
		{"LucidaConsole", "x = 1", true},
		{"LucidaSans", "x = 1", false},
		{"MS-Mincho", "日本語 です", true},
		{"MS-Gothic", "日本語", true},
		{"MS Gothic", "日本語", true},
		{"MS-Gothic", "☐", false},
		{"MS-PGothic", "日本語", false},
		{"SimSun", "中文 text", true},
		{"SimSun", "中文•", false},
		{"MicrosoftJhengHeiRegular", "中文 字", true},
		{"MicrosoftJhengHeiRegular", "中文A", false},
		{"MicrosoftJhengHeiBold", "中文", false},
		{"YuGothic-Regular", "日本", true},
		{"PMingLiU", "中文", true},
		{"PMingLiU", "中文 2568", false},
		{"Arial Cyr", "Hello", true},
		{"Cambria-BoldItalic", "Hello", true},
		{"Cambria-BoldItalic", "$5", false},
		{"Cambria", "ƒ", false},
		{"Cambria-Italic", "Ŀ", false},
	} {
		if got := faceCovered(tc.name, []rune(tc.drawn), f); got != tc.want {
			t.Errorf("faceCovered(%q, %q) = %v, want %v", tc.name, tc.drawn, got, tc.want)
		}
	}
}

func TestFoldFace(t *testing.T) {
	for name, want := range map[string][2]string{
		"Calibri-Bold":              {"calibri", "bold"},
		"TimesNewRomanPS-BoldMT":    {"timesnewroman", "bold"},
		"Arial,BoldItalic":          {"arial", "bolditalic"},
		"MS-Mincho":                 {"msmincho", ""},
		"MS-PGothic":                {"mspgothic", ""},
		"MS Gothic":                 {"msgothic", ""},
		"LucidaSans-TypewriterBold": {"lucidasanstypewriter", "bold"},
		"LucidaSans":                {"lucidasans", ""},
		"MicrosoftJhengHeiRegular":  {"microsoftjhenghei", ""},
		"MicrosoftJhengHeiBold":     {"microsoftjhenghei", "bold"},
		"Arial Cyr":                 {"arial", ""},
		"Times New Roman CE":        {"timesnewroman", ""},
		"Wingdings-Regular":         {"wingdings", ""},
	} {
		if family, style := foldFace(name); family != want[0] || style != want[1] {
			t.Errorf("foldFace(%q) = %q, %q; want %q, %q", name, family, style, want[0], want[1])
		}
	}
}

func TestStripSubsetTagAndDecodeName(t *testing.T) {
	for in, want := range map[string]string{
		"BCDEEE+Calibri-Light": "Calibri-Light",
		"Calibri":              "Calibri",
		"bcdeee+Calibri":       "bcdeee+Calibri",
		"BCD+Calibri":          "BCD+Calibri",
	} {
		if got := stripSubsetTag(in); got != want {
			t.Errorf("stripSubsetTag(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"MS#20Gothic": "MS Gothic", "A#2": "A#2", "Plain": "Plain", "#zz": "#zz"} {
		if got := decodeName(in); got != want {
			t.Errorf("decodeName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestReferenceFonts reads the faces of a file whose font dictionaries sit
// in an object stream, one of them twice under two subset tags and one with
// a space its name escapes, and names the ones no fixture font stands in
// for.
func TestReferenceFonts(t *testing.T) {
	d := pdfgen.New()
	font := func(name string) *pdfgen.Dict {
		return d.Indirect(pdfgen.D("Type", pdfgen.N("Font"), "Subtype", pdfgen.N("TrueType"), "BaseFont", pdfgen.N(name)))
	}
	d.AddPage(pdfgen.D(
		"Type", pdfgen.N("Page"),
		"MediaBox", pdfgen.A(0, 0, 200, 200),
		"Contents", d.Stream([]byte("BT /F1 12 Tf 10 10 Td (a) Tj ET")),
		"Resources", pdfgen.D("Font", pdfgen.D(
			"F1", font("BCDEEE+Calibri-Light"),
			"F2", font("BCDFEE+Calibri"),
			"F3", font("MS Gothic"),
			"F4", font("BCDGEE+Calibri"),
		)),
	))
	out, err := d.Save(pdfgen.SaveOptions{GenerateObjectStreams: true, CompressStreams: true})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "ref.pdf")
	if err := os.WriteFile(path, out.Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	faces, err := referenceFonts(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Calibri", "Calibri-Light", "MS Gothic"}; !slices.Equal(faces, want) {
		t.Errorf("referenceFonts = %q, want %q", faces, want)
	}
	if got, want := missingReferenceFaces(faces, nil, testFixtureFaces()), []string{"Calibri-Light", "MS Gothic"}; !slices.Equal(got, want) {
		t.Errorf("missingReferenceFaces = %q, want %q", got, want)
	}
}

// TestDiffCompare_LeavesMissingFontsUnscored checks that a fixture whose
// reference draws a face no fixture font stands in for is skipped, its
// scores kept, and counted in reference_fonts_missing.
func TestDiffCompare_LeavesMissingFontsUnscored(t *testing.T) {
	f := newDiffFeature()
	out := []byte(`{"outcome":"pass","scores":{"pages":1,"text_f1":0.9,"link_recall":1,"layout":0.8,"strict":0,"outline_recall":1},"reference_fonts_missing":["Aptos","Calibri-Light"]}`)
	v := f.Compare("doc", out)
	if !v.Skipped || v.Match || v.Metrics[metricReferenceFontsMissing] != 1 || v.Scores[scoreLayout] != 0.8 {
		t.Errorf("verdict %+v, want skipped with its scores and the metric", v)
	}
	if want := "unscored: the reference draws Aptos, Calibri-Light"; len(v.Reason) < len(want) || v.Reason[:len(want)] != want {
		t.Errorf("reason %q", v.Reason)
	}
	v = f.Compare("doc", []byte(`{"outcome":"pass","scores":{"pages":1,"text_f1":1,"link_recall":1,"layout":1,"strict":1,"outline_recall":1}}`))
	if v.Skipped || !v.Match {
		t.Errorf("verdict %+v, want a match", v)
	}
	if n, ok := v.Metrics[metricReferenceFontsMissing]; !ok || n != 0 {
		t.Errorf("reference_fonts_missing %d, %v, want 0", n, ok)
	}
}

// TestDiffCompare_RelaysThePDFHash checks that the hash of litho's PDF
// reaches the verdict of a scored fixture and of an unscored one, so two
// runs can be compared for the bytes they wrote.
func TestDiffCompare_RelaysThePDFHash(t *testing.T) {
	f := newDiffFeature()
	scores := `"scores":{"pages":1,"text_f1":1,"link_recall":1,"layout":1,"strict":1,"outline_recall":1}`
	for _, out := range []string{
		`{"outcome":"pass",` + scores + `,"pdf_sha256":"ab12"}`,
		`{"outcome":"fail",` + scores + `,"pdf_sha256":"ab12"}`,
		`{"outcome":"pass",` + scores + `,"reference_fonts_missing":["Aptos"],"pdf_sha256":"ab12"}`,
	} {
		if v := f.Compare("doc", []byte(out)); v.PDFSHA256 != "ab12" {
			t.Errorf("verdict of %s carries the hash %q", out, v.PDFSHA256)
		}
	}
	if v := f.Compare("doc", []byte(`{"outcome":"error",`+scores+`}`)); v.PDFSHA256 != "" {
		t.Errorf("a fixture that wrote no PDF carries the hash %q", v.PDFSHA256)
	}
}

// skippingFeature skips every fixture with one metric, counting skipped
// metrics when counts is set.
type skippingFeature struct{ countingFeature }

func (f *skippingFeature) Compare(id string, _ []byte) Verdict {
	return Verdict{FixtureID: id, Skipped: true, Metrics: map[string]int{metricReferenceFontsMissing: 1}}
}

// countingSkipsFeature is a skippingFeature that counts its skips' metrics.
type countingSkipsFeature struct{ skippingFeature }

func (f *countingSkipsFeature) CountsSkippedMetrics() {}

// TestRunFeatureAcrossFixtures_CountsSkippedMetricsOnRequest checks that the
// metrics of skipped verdicts count only in a cell whose feature asks.
func TestRunFeatureAcrossFixtures_CountsSkippedMetricsOnRequest(t *testing.T) {
	fixtures := []Fixture{{ID: "a", PDFPath: "unused.pdf"}, {ID: "b", PDFPath: "unused.pdf"}}
	plain := &FeatureReport{}
	runFeatureAcrossFixtures(context.Background(), &skippingFeature{}, fixtures, 1, plain)
	if plain.Skipped != 2 || plain.Metrics[metricReferenceFontsMissing] != 0 {
		t.Errorf("plain feature: skipped %d, metrics %v", plain.Skipped, plain.Metrics)
	}
	counted := &FeatureReport{}
	runFeatureAcrossFixtures(context.Background(), &countingSkipsFeature{}, fixtures, 1, counted)
	if counted.Skipped != 2 || counted.Matched+counted.Mismatched != 0 || counted.Metrics[metricReferenceFontsMissing] != 2 {
		t.Errorf("counting feature: %+v", counted)
	}
}
