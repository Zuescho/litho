package odt

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestParaStyle_ResolvesEachStyleOnce builds paragraphs on a paragraph
// style chain 64 deep, in the body and in table cells of two cell styles:
// the chain is folded once for each style and cell style, not once a
// paragraph, and a paragraph in a cell still takes its cell's properties.
func TestParaStyle_ResolvesEachStyleOnce(t *testing.T) {
	const depth, n = 64, 2_000
	var styles, body strings.Builder
	for i := range depth {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf(` style:parent-style-name="C%d"`, i-1)
		}
		fmt.Fprintf(&styles, `<style:style style:name="C%d" style:family="paragraph"%s><style:paragraph-properties fo:margin-left="%dmm"/></style:style>`, i, parent, i%20)
	}
	auto := `<style:style style:name="ce1" style:family="table-cell"><style:text-properties fo:font-size="20pt"/></style:style>` +
		`<style:style style:name="ce2" style:family="table-cell"><style:text-properties fo:font-size="30pt"/></style:style>`
	for i := range n {
		fmt.Fprintf(&body, `<text:p text:style-name="C%d">p %d</text:p>`, depth-1, i)
	}
	body.WriteString(`<table:table table:name="T"><table:table-column table:number-columns-repeated="2"/>`)
	for i := range n / 2 {
		fmt.Fprintf(&body, `<table:table-row><table:table-cell table:style-name="ce1"><text:p>a %d</text:p></table:table-cell><table:table-cell table:style-name="ce2"><text:p>b %d</text:p></table:table-cell></table:table-row>`, i, i)
	}
	body.WriteString(`</table:table>`)
	b := newTestBuilder(t, doc{styles: styles.String(), contentAuto: auto, body: body.String()})
	root, _ := b.document(odfBody(b))
	if b.err != nil {
		t.Fatal(b.err)
	}
	if b.resolved > 16 {
		t.Errorf("%d paragraphs resolved their styles %d times, want once a style and cell style", 2*n, b.resolved)
	}
	sizes := map[string]float64{}
	walkNodes(root, func(k *layout.Node) {
		if k.Kind == layout.Text && k.Style != nil {
			sizes[strings.Fields(k.Text)[0]] = k.Style.FontSize
		}
	})
	if sizes["a"] == sizes["b"] || sizes["a"] == sizes["p"] {
		t.Errorf("font sizes of the body, ce1 and ce2 paragraphs: %v, %v, %v; want three", sizes["p"], sizes["a"], sizes["b"])
	}
}
