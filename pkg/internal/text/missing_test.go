package text

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// namedFace builds a face of family covering U+0020, A, B and C.
func namedFace(family string) []byte {
	return fontbuild.TrueType{
		PostScriptName: strings.ReplaceAll(family, " ", ""),
		Family:         family,
		Subfamily:      "Regular",
		NotdefAdvance:  500,
		Glyphs: []fontbuild.Glyph{
			{Name: "space", Unicode: ' ', Advance: spaceAdvance, Empty: true},
			{Name: "A", Unicode: 'A', Advance: aAdvance},
			{Name: "B", Unicode: 'B', Advance: bAdvance},
			{Name: "C", Unicode: 'C', Advance: cAdvance},
		},
	}.Build()
}

// recordingFonts indexes Test Sans, Test Hebrew, a Carlito face and an
// OpenSymbol face, and returns an index that records into subs.
func recordingFonts(t *testing.T) (*Fonts, *Substitutions) {
	t.Helper()
	f := newTestFonts(t,
		fontFile{name: "a_sans.ttf", data: testSans("Regular", 400, false, 100)},
		fontFile{name: "b_hebrew.ttf", data: testHebrew()},
		fontFile{name: "c_carlito.ttf", data: namedFace("Carlito")},
		fontFile{name: "d_opensymbol.ttf", data: namedFace("OpenSymbol")},
	)
	var subs Substitutions
	return f.Recording(&subs), &subs
}

// layoutRuns lays runs out on f, failing the test on error.
func layoutRuns(t *testing.T, f *Fonts, runs ...Run) {
	t.Helper()
	if _, _, err := f.Layout(context.Background(), runs, 1000, Options{}); err != nil {
		t.Fatal(err)
	}
}

// run returns a run of text in families under rule fb.
func run(text string, fb Fallback, families ...string) Run {
	return Run{Text: text, Style: Style{Families: families, Size: 10, Color: typeset.Black, Fallback: fb}}
}

func TestRecording_OfficeReportsTheFirstFamily(t *testing.T) {
	t.Parallel()
	f, subs := recordingFonts(t)
	layoutRuns(t, f,
		run("ABC", FallbackFontconfig, "Calibri", "Noto Sans"),
		run("AB", FallbackLibreOffice, "Gill Sans MT", "Test Sans"),
		run("CA", FallbackFontconfig, "Test Sans", "Gill Sans"),
		run("   ", FallbackFontconfig, "Spaces Only"),
		run("AB", FallbackFontconfig, "sans-serif"),
	)
	want := []Substitution{
		{Family: "Calibri", Replacement: "Carlito", Compatible: true},
		{Family: "Gill Sans MT", Replacement: "Test Sans"},
	}
	if got := subs.List(); !slices.Equal(got, want) {
		t.Errorf("List() = %+v, want %+v", got, want)
	}
}

func TestRecording_ChromiumReadsTheList(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		families []string
		want     []Substitution
	}{
		{[]string{"Gill Sans MT", "Test Sans"}, nil},
		{[]string{"Foo", "Calibri", "sans-serif"}, []Substitution{{Family: "Calibri", Replacement: "Carlito", Compatible: true}}},
		{[]string{"\"Foo\"", "Bar"}, []Substitution{{Family: "Foo", Replacement: "Test Sans"}}},
		{[]string{"-apple-system", "BlinkMacSystemFont", "system-ui"}, nil},
		{[]string{"ui-sans-serif", "Foo"}, []Substitution{{Family: "Foo", Replacement: "Test Sans"}}},
		{[]string{"serif", "Foo"}, nil},
		{[]string{"math"}, nil},
		{[]string{"Foo", "math"}, []Substitution{{Family: "Foo", Replacement: "Test Sans"}}},
		{nil, nil},
	} {
		f, subs := recordingFonts(t)
		layoutRuns(t, f, run("AB", FallbackChromium, BrowserFamilies(tc.families, "")...))
		if got := subs.List(); !slices.Equal(got, tc.want) {
			t.Errorf("%q: List() = %+v, want %+v", tc.families, got, tc.want)
		}
	}
}

func TestRecording_PresentFamilyKeepsItsFallback(t *testing.T) {
	t.Parallel()
	f, subs := recordingFonts(t)
	layoutRuns(t, f, run("AB אב", FallbackFontconfig, "Test Sans"))
	if got := subs.List(); len(got) != 0 {
		t.Errorf("List() = %+v, want none: Test Sans is installed", got)
	}
}

func TestRecording_ReplacementDrewMostCharacters(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text, want string
	}{
		{"AAA אב", "Test Sans"},
		{"ABC אבג אב", "Test Hebrew"},
		// Two characters each: the name that sorts first.
		{"AB אב", "Test Hebrew"},
	} {
		f, subs := recordingFonts(t)
		layoutRuns(t, f, run(tc.text, FallbackFontconfig, "Missing Sans", "Test Sans"))
		got := subs.List()
		if len(got) != 1 || got[0].Replacement != tc.want {
			t.Errorf("%q: List() = %+v, want Missing Sans drawn by %s", tc.text, got, tc.want)
		}
	}
}

func TestRecording_ShapeRecords(t *testing.T) {
	t.Parallel()
	f, subs := recordingFonts(t)
	if _, _, err := f.Shape(context.Background(), []ParagraphRun{{Text: "ABC", Style: Style{Families: []string{"Calibri"}, Size: 10}}}, ParagraphOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := subs.List(); len(got) != 1 || got[0] != (Substitution{Family: "Calibri", Replacement: "Carlito", Compatible: true}) {
		t.Errorf("List() = %+v", got)
	}
}

func TestRecording_SymbolFontThroughOpenSymbol(t *testing.T) {
	t.Parallel()
	f, subs := recordingFonts(t)
	layoutRuns(t, f, run("AB", FallbackLibreOffice, "OpenSymbol", "Wingdings", "Noto Sans"))
	if got := subs.List(); len(got) != 1 || got[0] != (Substitution{Family: "Wingdings", Replacement: "OpenSymbol"}) {
		t.Errorf("List() = %+v, want Wingdings drawn by OpenSymbol", got)
	}
}

func TestRecording_OverlaysRecordToo(t *testing.T) {
	t.Parallel()
	f, subs := recordingFonts(t)
	layoutRuns(t, f.ForConversion().WithPlainGlyphs(), run("AB", FallbackFontconfig, "Calibri"))
	if got := subs.List(); len(got) != 1 {
		t.Errorf("List() = %+v, want Calibri", got)
	}
	if f.Recording(nil) != f || (*Fonts)(nil).Recording(subs) != nil {
		t.Error("Recording(nil) and nil.Recording must return the index itself")
	}
}

func TestRecording_WithoutSubstitutionsRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, fontFile{name: "a_sans.ttf", data: testSans("Regular", 400, false, 100)})
	layoutRuns(t, f, run("AB", FallbackFontconfig, "Calibri"))
	if f.subs != nil {
		t.Fatal("an index of its own records nothing")
	}
}

func TestSubstitutions_CapKeepsTheFirstKeys(t *testing.T) {
	t.Parallel()
	var subs Substitutions
	const n = 4 * maxSubstitutions
	// Recorded from the last family to the first, from several goroutines,
	// the list must still hold the families whose keys sort first.
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := n - 1 - w; i >= 0; i -= 4 {
				name := fmt.Sprintf("Family %04d", i)
				subs.add(&sourceFamily{name: name, key: familyKey(name)}, "Test Sans", 1)
			}
		})
	}
	wg.Wait()
	got := subs.List()
	if len(got) != maxSubstitutions {
		t.Fatalf("len(List()) = %d, want the cap %d", len(got), maxSubstitutions)
	}
	for i, s := range got {
		if want := fmt.Sprintf("Family %04d", i); s.Family != want {
			t.Fatalf("List()[%d] = %q, want %q", i, s.Family, want)
		}
	}
}

func TestSubstitutions_CapsReplacementsAndNames(t *testing.T) {
	t.Parallel()
	var subs Substitutions
	long := strings.Repeat("é", maxSubstitutionNameBytes)
	src := &sourceFamily{name: long, key: familyKey(long)}
	for i := range 4 * maxSubstitutionFaces {
		subs.add(src, fmt.Sprintf("Face %03d", 4*maxSubstitutionFaces-1-i), 1)
	}
	subs.add(src, "Face 999", 10)
	if n := len(subs.byKey[src.key].drawn); n != maxSubstitutionFaces {
		t.Errorf("replacements kept = %d, want the cap %d", n, maxSubstitutionFaces)
	}
	got := subs.List()
	if len(got) != 1 || got[0].Replacement != "Face 000" {
		t.Fatalf("List() = %+v, want Face 000: Face 999 is past the cap", got)
	}
	if n := len(got[0].Family); n > maxSubstitutionNameBytes || n != maxSubstitutionNameBytes || !strings.HasPrefix(long, got[0].Family) {
		t.Errorf("name of %d bytes, want %d cut on a character", n, maxSubstitutionNameBytes)
	}
}

func TestSubstitutions_SpellingThatSortsFirst(t *testing.T) {
	t.Parallel()
	var subs Substitutions
	for _, name := range []string{"gill sans mt", "Gill Sans MT", "GillSans MT"} {
		subs.add(&sourceFamily{name: name, key: familyKey(name)}, "Test Sans", 1)
	}
	if got := subs.List(); len(got) != 1 || got[0].Family != "Gill Sans MT" {
		t.Errorf("List() = %+v, want one Gill Sans MT", got)
	}
	if (*Substitutions)(nil).List() != nil {
		t.Error("nil List() must be nil")
	}
}

func TestRecording_CloneLeavesItsFallbackOut(t *testing.T) {
	t.Parallel()
	f, subs := recordingFonts(t)
	// Carlito, Calibri's clone, lacks Hebrew as Calibri's coverage does:
	// the Hebrew face's characters say nothing of Calibri.
	layoutRuns(t, f, run("AB אבגאבג", FallbackFontconfig, "Calibri"))
	if got := subs.List(); len(got) != 1 || got[0] != (Substitution{Family: "Calibri", Replacement: "Carlito", Compatible: true}) {
		t.Errorf("List() = %+v, want Calibri drawn by Carlito", got)
	}
	f, subs = recordingFonts(t)
	layoutRuns(t, f, run("אבג", FallbackFontconfig, "Calibri"))
	if got := subs.List(); len(got) != 0 {
		t.Errorf("List() = %+v, want none: the clone drew nothing", got)
	}
}
