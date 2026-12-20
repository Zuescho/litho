package html

import (
	"context"
	"runtime"
	"strings"
	"testing"
)

// The style element of an inline SVG is a style sheet of the document,
// whose rules style HTML elements outside the drawing too (SVG 2, 6.3),
// and the elements of other drawings.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints a paragraph before an inline SVG
//     red at 30 pixels and one after it on lime, by the rules of the
//     drawing's style element.
func TestInlineSVG_StyleElementStylesTheDocument(t *testing.T) {
	doc := convertDoc(t, `<!doctype html><p class="out">Outside</p><svg width="10" height="10"><style>.out { color: rgb(255, 0, 0) }</style></svg>`, Options{})
	for _, tx := range texts(doc) {
		var b strings.Builder
		for gi := range tx.Glyphs {
			b.WriteString(tx.GlyphText(gi))
		}
		if strings.Contains(b.String(), "Outside") && (tx.Color.R != 1 || tx.Color.G != 0) {
			t.Errorf("the paragraph is %+v, want red", tx.Color)
		}
	}
}

// TestInlineSVG_StyleSheetsReadOnce reads the document's style elements
// once for all its inline drawings: drawings that each hold a long style
// element read the others' without reading their text again, where each
// drawing reading every sheet costs the square of the document.
func TestInlineSVG_StyleSheetsReadOnce(t *testing.T) {
	one := `<svg width="10" height="10"><style>rect { fill: red } /*` + strings.Repeat("x", 20_000) + `*/</style><rect width="5" height="5"/></svg>`
	src := `<!doctype html>` + strings.Repeat(one, 300)
	fonts := testFonts(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Convert(context.Background(), strings.NewReader(src), fonts, Options{}); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 512<<20 {
		t.Errorf("%d MiB allocated for a %d KiB document", got>>20, len(src)>>10)
	}
}
