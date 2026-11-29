package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestDropCap locks Writer's drop caps (see [builder.dropCap] and the
// layout's Writer initial letter): the letters' ink spans their lines,
// their baseline on the last one's, the lines beside them start past
// their advance and the distance, a paragraph shorter than the drop cap
// shrinks it to its lines, and a paragraph of one line keeps its letters
// at its own size.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 prints a
//     3-line 'H' of Liberation Serif 12 pt at 57.9 points on the third
//     baseline, 109.30 points from the page top, the lines beside it at
//     98.55; with a 0.5 cm distance at 112.7; the word "Hgjpy" at 44.2 on
//     a baseline 99.75 from the top; a 3-line drop cap of a 2-line
//     paragraph at 37.3 on the second baseline; and a paragraph of one
//     line in line at 12 points.
func TestDropCap(t *testing.T) {
	text := strings.Repeat("Lorem ipsum dolor sit amet, consectetur adipiscing elit. ", 6)
	para := func(drop string) doc {
		return doc{
			contentAuto: `<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties>` + drop + `</style:paragraph-properties></style:style>`,
		}
	}
	tests := []struct {
		name, drop, body string
		size, base, x    float64
	}{
		{"three lines", `<style:drop-cap style:lines="3"/>`, "H" + text, 57.9, 109.30, 98.55},
		{"distance", `<style:drop-cap style:lines="3" style:distance="0.5cm"/>`, "H" + text, 57.9, 109.30, 112.7},
		{"word", `<style:drop-cap style:lines="3" style:length="word"/>`, "Hgjpy " + text, 44.2, 99.75, 0},
		{"two-line paragraph", `<style:drop-cap style:lines="3"/>`, "HLorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna.", 37.3, 95.50, 83.7},
		{"one-line paragraph", `<style:drop-cap style:lines="3"/>`, "HHello world.", 12, 81.70, 65.36},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := para(tt.drop)
			d.body = `<text:p>Before.</text:p><text:p text:style-name="P1">` + tt.body + `</text:p>`
			pg := convertDoc(t, d.flat(), office.Options{}).Pages[0]
			var letter *run
			rs := runs(pg)
			for i := range rs {
				if strings.HasPrefix(tt.body, rs[i].text) && rs[i].text != "" && rs[i].x < 60 && rs[i].y > 75 {
					letter = &rs[i]
					break
				}
			}
			if letter == nil {
				t.Fatalf("no drop cap among %v", rs)
			}
			// The page's margin is 56.69 points, LibreOffice's 56.8.
			if !near(letter.size, tt.size, 0.15) || !near(letter.y, tt.base, 0.15) {
				t.Errorf("letters %q at %.2f points on baseline %.2f, want %.1f on %.2f", letter.text, letter.size, letter.y, tt.size, tt.base)
			}
			if tt.x == 0 {
				return
			}
			for _, r := range rs {
				if near(r.y, 81.70, 0.15) && r.x > letter.x+1 {
					if !near(r.x, tt.x-0.11, 0.15) {
						t.Errorf("first line beside the letters at x %.2f, want %.2f", r.x, tt.x-0.11)
					}
					return
				}
			}
			t.Errorf("no text beside the letters on the first line: %v", rs)
		})
	}
}
