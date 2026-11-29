package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestConvert_BuiltinHeadingSpacing spaces the headings of levels 1 to 3
// no style of the document defines as Writer's built-in heading styles
// do, over the document's own "Heading": LibreOffice prints them with
// their baselines at these points from the page top, 85.6, 124.3, 172.95,
// 207.4, 250.75 and 279.85 without a "Heading", 85.5 to 279.7 with one
// that sets 5 mm below (probe through the pinned image).
func TestConvert_BuiltinHeadingSpacing(t *testing.T) {
	heading := `<style:style style:name="Heading" style:family="paragraph" style:parent-style-name="Standard"><style:paragraph-properties fo:margin-bottom="5mm"/><style:text-properties fo:font-size="14pt"/></style:style>`
	body := ""
	for _, l := range []string{"1", "2", "3"} {
		body += `<text:h text:outline-level="` + l + `">Head</text:h><text:h text:outline-level="` + l + `">Head</text:h><text:p>Body.</text:p>`
	}
	want := []float64{85.6, 124.3, 145.3, 172.95, 207.4, 228.0, 250.75, 279.85, 300.0}
	for _, styles := range []string{"", heading} {
		res := convertDoc(t, doc{styles: styles, body: body}.pack(t), office.Options{})
		ls := lines(res.Pages[0])
		if len(ls) != len(want) {
			t.Fatalf("%d lines, want %d", len(ls), len(want))
		}
		for i, l := range ls {
			if !near(l.y, want[i], 0.2) {
				t.Errorf("document Heading %t: line %d %q on baseline %.2f, want %.2f", styles != "", i, l.text, l.y, want[i])
			}
		}
	}
}
