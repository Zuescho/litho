package html

import (
	"fmt"
	"strings"
	"testing"
)

// TestMulticol_SpannerAtPageEndDrawsEachWordOnce converts two columns
// whose spanner ends at every distance from the end of a page: the
// paragraph after it starts in the columns of the next page when no line
// fits what is left, and every word is drawn once.
func TestMulticol_SpannerAtPageEndDrawsEachWordOnce(t *testing.T) {
	t.Parallel()
	const style = `<style>
		@page { size: 300pt 200pt; margin: 20pt }
		body { font: 10pt/12pt "Test Serif"; margin: 0 }
		article { column-count: 2; column-gap: 10pt }
		h2 { column-span: all; font-size: 10pt; line-height: 12pt; margin: 0 }
		p { margin: 0 }
	</style>`
	words := func(prefix string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("%s%03d", prefix, i)
		}
		return out
	}
	after := words("b", 40)
	for n := 150; n <= 260; n += 2 {
		before := words("a", n)
		src := "<!DOCTYPE html>" + style + "<article><p>" + strings.Join(before, " ") + "</p><h2>Heading</h2><p>" + strings.Join(after, " ") + "</p></article>"
		doc := convertDoc(t, src, Options{PreferCSSPageSize: true})
		count := map[string]int{}
		for _, pg := range doc.Pages {
			for _, w := range strings.Fields(pageText(pg)) {
				count[w]++
			}
		}
		for _, w := range append(before, after...) {
			if count[w] != 1 {
				t.Fatalf("%d words before the heading: %q drawn %d times", n, w, count[w])
			}
		}
	}
}
