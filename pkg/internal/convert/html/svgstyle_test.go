package html

import (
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
		for _, g := range tx.Glyphs {
			b.WriteString(g.Text)
		}
		if strings.Contains(b.String(), "Outside") && (tx.Color.R != 1 || tx.Color.G != 0) {
			t.Errorf("the paragraph is %+v, want red", tx.Color)
		}
	}
}
