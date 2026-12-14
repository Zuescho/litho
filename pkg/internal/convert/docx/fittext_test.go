package docx

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestFitText fits the runs of one w:fitText id to its width (ECMA-376
// Part 1, 17.3.2.14): narrower text spread by a spacing after each of its
// characters but the last, wider text squeezed by a horizontal scale, the
// runs' own spacing giving way; a run after them, and one of ruby text,
// stay as they are.
func TestFitText(t *testing.T) {
	t.Parallel()
	fit := func(id, val, rpr, text string) string {
		return `<w:r><w:rPr>` + rpr + `<w:fitText w:val="` + val + `" w:id="` + id + `"/></w:rPr><w:t>` + text + `</w:t></w:r>`
	}
	body := `<w:p>` + fit("1", "2880", `<w:spacing w:val="60"/>`, "ab") + fit("1", "2880", "", "cd") + `<w:r><w:t>after</w:t></w:r></w:p>` +
		`<w:p>` + fit("2", "200", `<w:spacing w:val="40"/>`, "squeezed") + `</w:p>` +
		`<w:p><w:r><w:rPr><w:fitText w:val="2880" w:id="3"/></w:rPr><w:ruby><w:rubyPr/>` +
		`<w:rt>` + fit("3", "2880", "", "over") + `</w:rt><w:rubyBase>` + fit("3", "2880", "", "base") + `</w:rubyBase></w:ruby></w:r></w:p>`
	b := build(t, body, nil)
	spaced := func(st *css.Style, want float64) bool {
		return st.LetterSpacing.Kind == css.Points && math.Abs(st.LetterSpacing.Value-want) < 1e-9
	}
	ab := runWith(t, b.root, "ab").Style
	if want := (144 - b.d.textWidth("abcd", ab)) / 3; want <= 0 || !spaced(ab, want) || !spaced(runWith(t, b.root, "c").Style, want) {
		t.Errorf("spread runs spaced %+v, want %v points", ab.LetterSpacing, want)
	}
	last := find(b.root, func(x *layout.Node) bool { return x.Kind == layout.Text && x.Text == "d" })
	if len(last) != 1 {
		t.Fatalf("last character in %d nodes of its own, want 1", len(last))
	}
	for _, x := range last {
		if x.Style.LetterSpacing.Kind != css.Normal {
			t.Errorf("last character spaced %+v", x.Style.LetterSpacing)
		}
	}
	if st := runWith(t, b.root, "after").Style; st.LetterSpacing.Kind != css.Normal {
		t.Errorf("run after the fitted text spaced %+v", st.LetterSpacing)
	}
	sq := runWith(t, b.root, "squeezed").Style
	if want := 10 / b.d.textWidth("squeezed", sq); math.Abs(sq.TextScale-want) > 1e-9 || sq.LetterSpacing.Kind != css.Normal {
		t.Errorf("squeezed run scaled %v spaced %+v, want %v unspaced", sq.TextScale, sq.LetterSpacing, want)
	}
	base := runWith(t, b.root, "bas").Style
	if want := (144 - b.d.textWidth("base", base)) / 3; !spaced(base, want) {
		t.Errorf("ruby base spaced %+v, want %v points", base.LetterSpacing, want)
	}
	if st := runWith(t, b.root, "over").Style; st.LetterSpacing.Kind == css.Points && st.LetterSpacing.Value > 1 {
		t.Errorf("ruby text spaced %+v", st.LetterSpacing)
	}
}
