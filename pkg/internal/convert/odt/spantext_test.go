package odt

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestSpanText_ResolvesEachStyleOnce builds spans of a text style chained
// 64 deep in paragraphs of two paragraph styles: the chain is folded once
// for each paragraph style the spans sit in, not once a span, and each
// span still takes its paragraph's font size under the style's colour.
func TestSpanText_ResolvesEachStyleOnce(t *testing.T) {
	const depth, n = 64, 2_000
	var styles, body strings.Builder
	for i := range depth {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf(` style:parent-style-name="T%d"`, i-1)
		}
		fmt.Fprintf(&styles, `<style:style style:name="T%d" style:family="text"%s><style:text-properties fo:color="#%02x0000"/></style:style>`, i, parent, i)
	}
	styles.WriteString(`<style:style style:name="P20" style:family="paragraph"><style:text-properties fo:font-size="20pt"/></style:style>` +
		`<style:style style:name="P30" style:family="paragraph"><style:text-properties fo:font-size="30pt"/></style:style>`)
	for i := range n / 10 {
		p := "P20"
		if i%2 == 1 {
			p = "P30"
		}
		fmt.Fprintf(&body, `<text:p text:style-name="%s">`, p)
		for j := range 10 {
			fmt.Fprintf(&body, `<text:span text:style-name="T%d">%s%d </text:span>`, depth-1, p, j)
		}
		body.WriteString(`</text:p>`)
	}
	b := newTestBuilder(t, doc{styles: styles.String(), body: body.String()})
	root, _ := b.document(odfBody(b))
	if b.err != nil {
		t.Fatal(b.err)
	}
	if b.spansResolved > 4 {
		t.Errorf("%d spans resolved their style %d times, want once a paragraph style", n, b.spansResolved)
	}
	sizes := map[string]float64{}
	colors := map[string]bool{}
	walkNodes(root, func(k *layout.Node) {
		if k.Kind == layout.Text && k.Style != nil {
			sizes[k.Text[:3]] = k.Style.FontSize
			colors[fmt.Sprint(k.Style.Color)] = true
		}
	})
	if sizes["P20"] != 20 || sizes["P30"] != 30 {
		t.Errorf("font sizes of the spans in P20 and P30: %v, %v; want 20 and 30", sizes["P20"], sizes["P30"])
	}
	if len(colors) != 1 {
		t.Errorf("span colours %v, want the style's one", colors)
	}
}
