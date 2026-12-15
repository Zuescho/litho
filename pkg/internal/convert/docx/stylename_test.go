package docx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestStyle_WithoutIDByName locks that a pStyle naming a style that has a
// name and no styleId, nor type, applies it, and that a style with that
// ID defined first keeps it.
func TestStyle_WithoutIDByName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, first string
		want        float64
	}{
		{"by name", "", 1},
		{"id first", `<w:style w:type="paragraph" w:styleId="Tiny"><w:name w:val="Other"/><w:rPr><w:sz w:val="40"/></w:rPr></w:style>`, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			styles := `<w:styles ` + nsDecl + `>` + tc.first + `<w:style><w:name w:val="Tiny"/><w:rPr><w:sz w:val="2"/></w:rPr></w:style></w:styles>`
			body := `<w:p><w:pPr><w:pStyle w:val="Tiny"/></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`
			b := build(t, body, map[string]string{"word/styles.xml": styles})
			texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text })
			if len(texts) != 1 {
				t.Fatalf("%d texts, want 1", len(texts))
			}
			if got := texts[0].Style.FontSize; got != tc.want {
				t.Errorf("font size %g, want %g", got, tc.want)
			}
		})
	}
}
