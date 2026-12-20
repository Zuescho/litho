package docx

import (
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// glyphPlace is where a glyph of a page is drawn: its origin and text.
type glyphPlace struct {
	x, y float64
	text string
}

// glyphPlaces returns the glyphs of the page content texts in paint
// order, each at its place on the page.
func glyphPlaces(texts []placedText) []glyphPlace {
	var out []glyphPlace
	for _, pt := range texts {
		for gi, g := range pt.text.Glyphs {
			out = append(out, glyphPlace{x: pt.text.Origin.X + g.X, y: pt.y + pt.text.GlyphY(gi), text: pt.text.GlyphText(gi)})
		}
	}
	return out
}

// TestAbsoluteTabs lays an absolute position tab out at its own place
// (ECMA-376 Part 1, 17.3.3.23 ptab): the middle or the right edge of the
// margins or of the paragraph's indents, whatever tab stops the paragraph
// sets, the text after it aligned there, and on the next line when the
// text before it already passed its place.
func TestAbsoluteTabs(t *testing.T) {
	t.Parallel()
	ptab := func(rel, align string) string {
		return `<w:r><w:ptab w:relativeTo="` + rel + `" w:alignment="` + align + `" w:leader="none"/></w:r>`
	}
	run := func(s string) string { return `<w:r><w:t xml:space="preserve">` + s + `</w:t></w:r>` }
	para := func(ppr, content string) string { return `<w:p><w:pPr>` + ppr + `</w:pPr>` + content + `</w:p>` }
	long := strings.Repeat("w ", 29) + "w"
	body := para(`<w:tabs><w:tab w:val="left" w:pos="1000"/></w:tabs>`, run("a")+ptab("margin", "center")+run("B")+ptab("margin", "right")+run("C")) +
		para(`<w:jc w:val="center"/>`, run("B")) +
		para(`<w:jc w:val="right"/>`, run("C")) +
		para(`<w:ind w:left="1440" w:right="1440"/>`, run("f")+ptab("indent", "right")+run("G")) +
		para(`<w:ind w:left="1440" w:right="1440"/><w:jc w:val="right"/>`, run("G")) +
		para(``, run(long)+ptab("margin", "center")+run("I")) +
		`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:left="1440" w:bottom="1440" w:right="1440"/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, nil), office.Options{})
	at := map[string][]glyphPlace{}
	for _, g := range glyphPlaces(placedTexts(doc.Pages[0].Content, 0)) {
		at[g.text] = append(at[g.text], g)
	}
	for _, s := range []string{"B", "C", "G"} {
		if len(at[s]) != 2 {
			t.Fatalf("%d glyphs %q, want 2", len(at[s]), s)
		}
	}
	// A centred tab puts B where a centred paragraph puts it, a right
	// tab C where a right-aligned paragraph puts it, past the stop at
	// 50 points; relative to the indents, the right tab ends G at the
	// right indent.
	for _, s := range []string{"B", "C", "G"} {
		if math.Abs(at[s][0].x-at[s][1].x) > 0.01 {
			t.Errorf("%s after its tab at %.2f, aligned by its paragraph at %.2f", s, at[s][0].x, at[s][1].x)
		}
	}
	// The text before the tab passed the middle, 234 points from the
	// margin the glyphs are placed from: I goes to the next line, centred.
	w := at["w"][len(at["w"])-1]
	if i := at["I"][0]; i.y <= w.y || i.x < 228 || i.x > 234 {
		t.Errorf("tab past its place: I at (%.2f, %.2f), the line before at %.2f", i.x, i.y, w.y)
	}
}

// TestTabs_UnderlinedTab draws the underline of an underlined tab across
// the tab, to its stop, as Word underlines a fill-in line of a form; a tab
// that is not underlined draws none.
func TestTabs_UnderlinedTab(t *testing.T) {
	t.Parallel()
	widest := func(u string) float64 {
		body := `<w:p><w:pPr><w:tabs><w:tab w:val="right" w:pos="6000"/></w:tabs></w:pPr><w:r><w:t xml:space="preserve">Name: </w:t></w:r>` +
			`<w:r><w:rPr>` + u + `</w:rPr><w:tab/></w:r></w:p>`
		doc := convertBytes(t, docx(t, body, nil), office.Options{})
		w := 0.0
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Path:
					lo, hi := math.Inf(1), math.Inf(-1)
					for _, op := range v.Ops {
						for _, p := range op.P {
							if op.Kind != typeset.ClosePath && p != (typeset.Point{}) {
								lo, hi = min(lo, p.X), max(hi, p.X)
							}
						}
					}
					w = max(w, hi-lo)
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(doc.Pages[0].Content)
		return w
	}
	// The stop is 300 points from the margin; "Name: " takes less than 60.
	if w := widest(`<w:u w:val="single"/>`); w < 240 || w > 300 {
		t.Errorf("the underlined tab draws a line %.2f points long, want the tab's width", w)
	}
	if w := widest(""); w != 0 {
		t.Errorf("a tab without an underline draws a path %.2f points long", w)
	}
}
