package docx

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestRuns_WordAutospace spaces East Asian text from Latin letters unless
// autoSpaceDE is off and from digits unless autoSpaceDN is off, at a
// paragraph, its style or the document defaults, in a document under
// useFELayout only, by a quarter of the run's size rounded up to a
// quarter point (see document.autospace and wordAutospace).
func TestRuns_WordAutospace(t *testing.T) {
	t.Parallel()
	const both = css.AutospaceIdeographAlpha | css.AutospaceIdeographNumeric
	for _, tc := range []struct {
		name, compat, defaults, style, ppr string
		want                               css.TextAutospace
	}{
		{"absent", `<w:useFELayout/>`, ``, ``, ``, both},
		{"no east asian layout", ``, ``, ``, ``, 0},
		{"east asian layout off", `<w:useFELayout w:val="0"/>`, ``, ``, ``, 0},
		{"letters off", `<w:useFELayout/>`, ``, ``, `<w:autoSpaceDE w:val="0"/>`, css.AutospaceIdeographNumeric},
		{"digits off", `<w:useFELayout/>`, ``, ``, `<w:autoSpaceDN w:val="0"/>`, css.AutospaceIdeographAlpha},
		{"style off", `<w:useFELayout/>`, ``, `<w:autoSpaceDE w:val="0"/><w:autoSpaceDN w:val="0"/>`, ``, 0},
		{"defaults off", `<w:useFELayout/>`, `<w:autoSpaceDE w:val="0"/>`, ``, ``, css.AutospaceIdeographNumeric},
		{"paragraph on over style", `<w:useFELayout/>`, ``, `<w:autoSpaceDE w:val="0"/>`, `<w:autoSpaceDE/>`, both},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			settings := `<w:settings ` + nsDecl + `><w:compat>` + tc.compat + `</w:compat></w:settings>`
			styles := `<w:styles ` + nsDecl + `><w:docDefaults><w:pPrDefault><w:pPr>` + tc.defaults + `</w:pPr></w:pPrDefault></w:docDefaults>` +
				`<w:style w:type="paragraph" w:styleId="P"><w:pPr>` + tc.style + `</w:pPr></w:style></w:styles>`
			body := `<w:p><w:pPr><w:pStyle w:val="P"/>` + tc.ppr + `</w:pPr><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>中文English混排123数字</w:t></w:r></w:p>`
			b := build(t, body, map[string]string{"word/settings.xml": settings, "word/styles.xml": styles})
			texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text })
			if len(texts) != 1 {
				t.Fatalf("%d texts, want 1", len(texts))
			}
			st := texts[0].Style
			if st.TextAutospace != tc.want {
				t.Fatalf("text-autospace %b, want %b", st.TextAutospace, tc.want)
			}
			if tc.want != 0 {
				if got := st.TextAutospaceSize * st.FontSize; math.Abs(got-2.75) > 1e-9 {
					t.Errorf("autospace %.4f points at 10.5, want 2.75", got)
				}
			}
		})
	}
}

// TestWordAutospace rounds a quarter of the size up to a quarter point.
func TestWordAutospace(t *testing.T) {
	t.Parallel()
	for size, want := range map[float64]float64{10: 2.5, 10.5: 2.75, 11: 2.75, 11.5: 3, 12: 3, 18: 4.5, 9.000000001: 2.25} {
		if got := wordAutospace(size); got != want {
			t.Errorf("wordAutospace(%v) = %v, want %v", size, got, want)
		}
	}
}
