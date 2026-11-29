package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestConvert_EscapedLineHeight lays a line holding automatic superscripts
// or subscripts alone out as tall as a line of the full-size font: the
// next line starts where it would after a line of plain text.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/footnote-collect-at-end-of-section.fodt
//     prints a paragraph of two 58% superscripts as tall as a 12-point
//     line of Liberation Serif.
func TestConvert_EscapedLineHeight(t *testing.T) {
	auto := `<style:style style:name="sup" style:family="text"><style:text-properties style:text-position="super 58%"/></style:style>` +
		`<style:style style:name="sub" style:family="text"><style:text-properties style:text-position="sub 58%"/></style:style>`
	gap := func(first string) float64 {
		res := convertDoc(t, doc{contentAuto: auto, body: first + `<text:p>next</text:p>`}.pack(t), office.Options{})
		ls := lines(res.Pages[0])
		if len(ls) != 2 {
			t.Fatalf("lines %+v", ls)
		}
		return ls[1].y
	}
	plain := gap(`<text:p>plain</text:p>`)
	for _, style := range []string{"sup", "sub"} {
		if y := gap(`<text:p><text:span text:style-name="` + style + `">12</text:span></text:p>`); !near(y, plain, 0.05) {
			t.Errorf("%s: the next line at %.2f, want %.2f, as after a plain line", style, y, plain)
		}
	}
}
