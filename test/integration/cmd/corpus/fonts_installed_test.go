package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/test/integration/fixture"
)

func TestInstalledFontsDigest_NamesTheFilesOfEachDirectory(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	fonts := filepath.Join(root, "test", "integration", "testdata", "fonts")
	writeFiles(t, fonts, map[string]string{
		"a/A.ttf":   "a",
		"a/OFL.txt": "licence",
		"b/B.otf":   "b",
	})
	if got, err := installedFontsDigest(nil); got != "" || err != nil {
		t.Errorf("no directory: %q, %v; want no digest", got, err)
	}
	ab, err := installedFontsDigest([]string{"a", "b"})
	if err != nil || ab == "" {
		t.Fatalf("a, b: %q, %v", ab, err)
	}
	ba, err := installedFontsDigest([]string{"b", "a"})
	if err != nil || ba == ab {
		t.Errorf("b, a: %q, %v; want another digest than a, b", ba, err)
	}
	writeFiles(t, fonts, map[string]string{"a/A.ttf": "another release"})
	if again, err := installedFontsDigest([]string{"a", "b"}); err != nil || again == ab {
		t.Errorf("a font that changed keeps the digest %q, %v", again, err)
	}
	if _, err := installedFontsDigest([]string{"missing"}); !errors.Is(err, errFontsMissing) {
		t.Errorf("missing directory: %v", err)
	}

	got, err := sourceFontDirs([]string{"image"}, fixture.FormatODT, []string{"a", "b"})
	want := []string{"image", filepath.Join(fixtureFontsRoot(), "a"), filepath.Join(fixtureFontsRoot(), "b")}
	if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("sourceFontDirs = %v, %v; want %v", got, err, want)
	}
	if got, err := sourceFontDirs(nil, fixture.FormatDOCX, []string{"a"}); got != nil || err != nil {
		t.Errorf("system fonts: %v, %v; want nil", got, err)
	}
	if _, err := sourceFontDirs([]string{"image"}, fixture.FormatODT, []string{"missing"}); !errors.Is(err, errFontsMissing) {
		t.Errorf("missing directory: %v", err)
	}

	// The formats Microsoft Office judges take the 2013 Caladea before
	// every other directory and the core fonts and the equivalents after
	// the image's; the others never take any of them.
	if _, err := sourceFontDirs([]string{"image"}, fixture.FormatXLSX, nil); !errors.Is(err, errFontsMissing) || !strings.Contains(err.Error(), "--corpus=fonts/"+caladeaDir) {
		t.Errorf("no Caladea: %v, want the command that fetches it", err)
	}
	writeFiles(t, fonts, map[string]string{caladeaDir + "/Caladea-Regular.ttf": "caladea"})
	if _, err := sourceFontDirs([]string{"image"}, fixture.FormatXLSX, nil); !errors.Is(err, errFontsMissing) || !strings.Contains(err.Error(), "--corpus=fonts/"+coreFontsDir) {
		t.Errorf("no core fonts: %v, want the command that fetches them", err)
	}
	writeFiles(t, fonts, map[string]string{coreFontsDir + "/cour.ttf": "courier"})
	if _, err := sourceFontDirs([]string{"image"}, fixture.FormatPPTX, nil); !errors.Is(err, errFontsMissing) || !strings.Contains(err.Error(), "--corpus=fonts/"+officeEquivalentDirs[0]) {
		t.Errorf("no equivalents: %v, want the command that fetches them", err)
	}
	core := filepath.Join(fixtureFontsRoot(), coreFontsDir)
	caladea := filepath.Join(fixtureFontsRoot(), caladeaDir)
	equivalents := make([]string, 0, len(officeEquivalentDirs))
	for _, d := range officeEquivalentDirs {
		writeFiles(t, fonts, map[string]string{d + "/face.ttf": d})
		equivalents = append(equivalents, filepath.Join(fixtureFontsRoot(), d))
	}
	for _, format := range []fixture.Format{fixture.FormatDOCX, fixture.FormatXLSX, fixture.FormatPPTX} {
		got, err := sourceFontDirs([]string{"image"}, format, []string{"a"})
		want := slices.Concat([]string{caladea, "image", core}, equivalents, []string{filepath.Join(fixtureFontsRoot(), "a")})
		if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: %v, %v; want %v", format, got, err, want)
		}
	}
	for _, format := range []fixture.Format{fixture.FormatODT, fixture.FormatODS, fixture.FormatODP, fixture.FormatCSV, fixture.FormatHTML, fixture.FormatMarkdown, ""} {
		if got, err := sourceFontDirs([]string{"image"}, format, nil); err != nil || strings.Join(got, ",") != "image" {
			t.Errorf("%q: %v, %v; want the image's fonts alone", format, got, err)
		}
	}
}

// Not parallel: it changes the working directory, where the corpus, its
// testdata and the fixture fonts are found.
//
// TestBuildReferences_OneConverterPerInstalledFontSet checks that a build
// asks one converter for the sources that name no installed fonts and one
// for each set of installed fonts, records the fonts' digest beside the
// sources that name some and none beside the others, and that a font that
// changes makes those references alone stale.
func TestBuildReferences_OneConverterPerInstalledFontSet(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	m := stubCorpus(t, dir, "stub/fonts", engineChromium, map[string]map[string]string{
		"page":  {"index.html": "<p>x</p>"},
		"flex":  {"index.html": "<p>x</p>", "options.json": `{"installedFonts": ["a"]}`},
		"flex2": {"index.html": "<p>y</p>", "options.json": `{"installedFonts": ["a"]}`},
	})
	fonts := filepath.Join("test", "integration", "testdata", "fonts")
	writeFiles(t, fonts, map[string]string{"a/A.ttf": "a"})
	var (
		opened []string
		convs  = map[string]*recordingConverter{}
	)
	open := func(_ context.Context, fonts []string) (referenceConverter, error) {
		key := strings.Join(fonts, ",")
		opened = append(opened, key)
		convs[key] = &recordingConverter{}
		return convs[key], nil
	}
	pins := &resolvedPins{Values: map[string]string{"GOTENBERG_IMAGE": "img:1"}}
	if err := buildReferences(t.Context(), open, m, pins, nil); err != nil {
		t.Fatal(err)
	}
	slices.Sort(opened)
	if !slices.Equal(opened, []string{"", "a"}) {
		t.Errorf("opened %q, want one plain converter and one with a", opened)
	}
	if got := convs[""].names; !slices.Equal(got, []string{"page"}) {
		t.Errorf("the plain converter built %v", got)
	}
	got := convs["a"].names
	slices.Sort(got)
	if !slices.Equal(got, []string{"flex", "flex2"}) {
		t.Errorf("the converter with a built %v", got)
	}
	man := readReferenceManifest(t, m)
	if man.References["page"].FontsSHA256 != "" || man.References["flex"].FontsSHA256 == "" {
		t.Errorf("fonts digests %q and %q, want none for page", man.References["page"].FontsSHA256, man.References["flex"].FontsSHA256)
	}

	fixtures := []Fixture{
		{ID: "page", PDFPath: filepath.Join(m.SourceDir(), "sources", "page")},
		{ID: "flex", PDFPath: filepath.Join(m.SourceDir(), "sources", "flex")},
	}
	for _, fx := range fixtures {
		if why, _ := checkReference(man, m.References, fx.ID, fx, pins.Values); why != "" {
			t.Errorf("%s: %s", fx.ID, why)
		}
	}
	writeFiles(t, fonts, map[string]string{"a/A.ttf": "another release"})
	if why, rebuild := checkReference(man, m.References, "flex", fixtures[1], pins.Values); !rebuild || !strings.Contains(why, "installed fonts changed") {
		t.Errorf("flex after its font changed: %q, %v", why, rebuild)
	}
	if why, _ := checkReference(man, m.References, "page", fixtures[0], pins.Values); why != "" {
		t.Errorf("page after another font changed: %s", why)
	}
}
