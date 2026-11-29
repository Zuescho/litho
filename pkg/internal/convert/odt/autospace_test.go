package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestConvert_WriterAutospace spaces ideographs from Latin letters and
// digits by a fifth of the size of the character before the boundary, as
// Writer does unless the paragraph's style:text-autospace is none (see
// [writerAutospace]): LibreOffice prints "abc" of "日本語abc日本語" in
// Noto Sans CJK JP 10.5 and Liberation Serif 12 points 2.1 points past
// the ideographs, and the ideographs after it 2.4 points past it (probe
// through the pinned image).
func TestConvert_WriterAutospace(t *testing.T) {
	props := `<style:text-properties style:font-name="Liberation Serif" fo:font-size="12pt" style:font-family-asian="'Noto Sans CJK JP'" style:font-size-asian="10.5pt" style:language-asian="ja" style:country-asian="JP"/>`
	auto := `<style:style style:name="D" style:family="paragraph">` + props + `</style:style>` +
		`<style:style style:name="N" style:family="paragraph"><style:paragraph-properties style:text-autospace="none"/>` + props + `</style:style>`
	place := func(style string) (abc, after float64) {
		res := convertDoc(t, doc{contentAuto: auto, body: `<text:p text:style-name="` + style + `">日本語abc日本語</text:p>`}.pack(t), office.Options{})
		rs := runs(res.Pages[0])
		for i, r := range rs {
			if r.text == "abc" && i+1 < len(rs) {
				return r.x, rs[i+1].x
			}
		}
		t.Fatalf("%s: runs %v, want abc between ideographs", style, rs)
		return 0, 0
	}
	abc0, after0 := place("N")
	abc, after := place("D")
	if !near(abc-abc0, 2.1, 0.02) || !near(after-after0, 4.5, 0.02) {
		t.Errorf("abc %.2f and the ideographs after it %.2f further than without autospace, want 2.10 and 4.50", abc-abc0, after-after0)
	}
}
