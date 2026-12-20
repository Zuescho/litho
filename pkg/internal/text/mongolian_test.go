package text

import (
	"context"
	"os"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// mongolianFonts holds the reference image's Noto Sans Mongolian and
// Liberation faces, provisioned with the corpus fonts.
var mongolianFonts = []string{
	"../../../test/integration/testdata/fonts/gotenberg/truetype/noto/NotoSansMongolian-Regular.ttf",
	"../../../test/integration/testdata/fonts/gotenberg/truetype/liberation/LiberationSans-Regular.ttf",
}

// TestLayout_SuffixConnectorShapesWithItsSuffix checks that a narrow
// no-break space before a Mongolian letter is shaped with the letter, in
// its face, so the letter takes the form that follows the connector, as
// LibreOffice prints it: a Latin run before it keeps its own face.
//
// # Corpus evidence
//
//   - libreoffice/odp sd/Tdf112594.fodp: "11", U+202F and U+1824 at 44
//     points print "11" in Liberation Sans and the space and the letter in
//     Noto Sans Mongolian, 33.2 points together, where the letter alone in
//     its isolated form is 41.0.
func TestLayout_SuffixConnectorShapesWithItsSuffix(t *testing.T) {
	t.Parallel()
	files := make([]fontFile, 0, len(mongolianFonts))
	for i, p := range mongolianFonts {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("fixture fonts absent: %v", err)
		}
		files = append(files, repoFont(t, "f"+string(rune('0'+i))+".ttf", p))
	}
	f := newTestFonts(t, files...)
	st := Style{Families: []string{"Liberation Sans", "Noto Sans Mongolian"}, Size: 44, Color: typeset.Black}
	lines, _, err := f.Layout(context.Background(), []Run{{Text: "11\u202f\u1824", Style: st}}, 1000, Options{})
	if err != nil || len(lines) != 1 {
		t.Fatalf("Layout: %d lines, %v", len(lines), err)
	}
	faceOf := map[string]*typeset.Face{}
	for _, r := range lines[0].Runs {
		for gi := range r.Glyphs {
			for _, c := range r.GlyphText(gi) {
				faceOf[string(c)] = r.Face
			}
		}
	}
	if c, l := faceOf["\u202f"], faceOf["\u1824"]; c == nil || c != l {
		t.Errorf("connector in %v, letter in %v: want one face", c, l)
	}
	// "11" is 48.9 points; the connector and the letter's connected form
	// 33.2 more, where the isolated form alone is 41.0.
	if w := lines[0].Width; w > 85 {
		t.Errorf("line %.2f points wide, want about 82.1, the connected form", w)
	}
}
