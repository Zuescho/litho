package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestAutoColor locks that text of the automatic colour prints white on a
// dark background, its own, its paragraph's or its cell's, and black on a
// light one, and that a stated colour stays (see [builder.autoColor]).
func TestAutoColor(t *testing.T) {
	auto := `<style:style style:name="Dark" style:family="paragraph"><style:paragraph-properties fo:background-color="#bf819e"/></style:style>` +
		`<style:style style:name="Light" style:family="paragraph"><style:paragraph-properties fo:background-color="#ffff99"/></style:style>` +
		`<style:style style:name="Red" style:family="text"><style:text-properties fo:color="#ff0000"/></style:style>` +
		`<style:style style:name="Hi" style:family="text"><style:text-properties fo:background-color="#000080"/></style:style>` +
		`<style:style style:name="C" style:family="table-cell"><style:table-cell-properties fo:background-color="#333333"/></style:style>`
	body := `<text:p text:style-name="Dark">DARK <text:span text:style-name="Red">RED</text:span></text:p>` +
		`<text:p text:style-name="Light">LIGHT <text:span text:style-name="Hi">HIGH</text:span></text:p>` +
		`<text:p>PLAIN</text:p>` +
		`<table:table><table:table-column/><table:table-row><table:table-cell table:style-name="C"><text:p>CELL</text:p></table:table-cell></table:table-row></table:table>`
	pg := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]
	white, black, red := typeset.Color{R: 1, G: 1, B: 1, A: 1}, typeset.Color{A: 1}, typeset.Color{R: 1, A: 1}
	want := map[string]typeset.Color{"DARK": white, "RED": red, "LIGHT": black, "HIGH": white, "PLAIN": black, "CELL": white}
	got := map[string]typeset.Color{}
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				var sb strings.Builder
				for gi := range v.Glyphs {
					sb.WriteString(v.GlyphText(gi))
				}
				got[strings.TrimSpace(sb.String())] = v.Color
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(pg.Content)
	for word, c := range want {
		if g, ok := got[word]; !ok || g != c {
			t.Errorf("%s: colour %+v (found %v), want %+v", word, g, ok, c)
		}
	}
}
