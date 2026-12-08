package odp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/odf"
)

// TestParaLayers_FoldsEachStyleOnceAShape reads a text box of a graphic
// style chained 64 deep holding paragraphs of two paragraph styles, each
// chained 64 deep: the layers are folded once for each style of the
// shape, not once a paragraph, and each paragraph keeps its style's size
// over the shape's colour.
func TestParaLayers_FoldsEachStyleOnceAShape(t *testing.T) {
	const depth, n = 64, 2_000
	var styles, body strings.Builder
	for _, fam := range []string{"graphic", "paragraph"} {
		for i := range depth {
			parent := ""
			if i > 0 {
				parent = fmt.Sprintf(` style:parent-style-name="%s%d"`, fam, i-1)
			}
			fmt.Fprintf(&styles, `<style:style style:name="%s%d" style:family="%s"%s><style:paragraph-properties fo:margin-left="%dmm"/><style:text-properties fo:color="#%02x0000"/></style:style>`, fam, i, fam, parent, i%20, i)
		}
	}
	fmt.Fprintf(&styles, `<style:style style:name="P20" style:family="paragraph" style:parent-style-name="paragraph%d"><style:text-properties fo:font-size="20pt"/></style:style>`, depth-1)
	fmt.Fprintf(&styles, `<style:style style:name="P30" style:family="paragraph" style:parent-style-name="paragraph%d"><style:text-properties fo:font-size="30pt"/></style:style>`, depth-1)
	for i := range n {
		p := "P20"
		if i%2 == 1 {
			p = "P30"
		}
		fmt.Fprintf(&body, `<text:p text:style-name="%s">%s</text:p>`, p, p)
	}
	f := flat{
		styles: styles.String(),
		body: page(fmt.Sprintf(`<draw:frame draw:style-name="graphic%d" svg:width="20cm" svg:height="10cm"><draw:text-box>%s</draw:text-box></draw:frame>`,
			depth-1, body.String())),
	}
	ctx := context.Background()
	pkg, err := odf.Open(ctx, f.bytes(), odf.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := newReader(ctx, pkg, nil)
	doc := r.document(odf.Section(pkg.Content, "body").Child(odf.NSOffice, "presentation"))
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.paraFolds > 4 {
		t.Errorf("%d paragraphs folded their layers %d times, want once a style", n, r.paraFolds)
	}
	ps := doc.Slides[0].Shapes[0].Text.Paragraphs
	if len(ps) != n {
		t.Fatalf("paragraphs = %d, want %d", len(ps), n)
	}
	red := ps[0].Style.Color
	for i, p := range ps {
		want := 20.0
		if i%2 == 1 {
			want = 30
		}
		if p.Style.Size != want || p.Style.Color != red || p.Runs[0].Text != fmt.Sprintf("P%d", int(want)) {
			t.Fatalf("paragraph %d: size %v colour %v text %q, want %v in %v", i, p.Style.Size, p.Style.Color, p.Runs[0].Text, want, red)
		}
	}
}
