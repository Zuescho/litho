package docx

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestComplexScript_RunProperties sets complex script characters, and
// every character of a run marked cs or rtl, at the run's szCs, bCs and
// iCs, from the run, its style and the document defaults, the rest of a
// run at sz, b and i.
func TestComplexScript_RunProperties(t *testing.T) {
	t.Parallel()
	styles := `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="22"/><w:szCs w:val="28"/></w:rPr></w:rPrDefault></w:docDefaults>` +
		`<w:style w:type="character" w:styleId="Big"><w:name w:val="Big"/><w:rPr><w:szCs w:val="40"/><w:bCs/></w:rPr></w:style></w:styles>`
	body := `<w:p><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">Latin عربي</w:t></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:rStyle w:val="Big"/><w:i/></w:rPr><w:t xml:space="preserve">Mixed שלום</w:t></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:cs/></w:rPr><w:t>Forced</w:t></w:r></w:p><w:sectPr/>`
	bt := build(t, body, map[string]string{"word/styles.xml": styles})
	type want struct {
		size         float64
		bold, italic bool
	}
	wants := map[string]want{
		"Latin": {11, true, false}, "عربي": {14, false, false},
		"Mixed": {11, false, true}, "שלום": {20, true, false},
		"Forced": {14, false, false},
	}
	seen := map[string]bool{}
	for _, n := range find(bt.root, func(x *layout.Node) bool { return x.Kind == layout.Text }) {
		s := strings.TrimSpace(n.Text)
		w, ok := wants[s]
		if !ok {
			continue
		}
		seen[s] = true
		st := n.Style
		if st.FontSize != w.size || (st.FontWeight >= 700) != w.bold || (st.FontStyle == css.FontItalic) != w.italic {
			t.Errorf("%q at %v weight %v style %v, want %v bold %v italic %v", s, st.FontSize, st.FontWeight, st.FontStyle, w.size, w.bold, w.italic)
		}
	}
	if len(seen) != len(wants) {
		t.Errorf("runs found %v, want all of %v", seen, wants)
	}
}

// TestComplexSpans splits text at the complex script ranges, a joiner
// staying with the letters before it.
func TestComplexSpans(t *testing.T) {
	t.Parallel()
	s := "ab שלום‌ cd ไทย"
	var got []string
	for _, sp := range complexSpans(s) {
		got = append(got, s[sp[0]:sp[1]])
	}
	if want := []string{"שלום‌", "ไทย"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("spans %q, want %q", got, want)
	}
	if complexSpans("plain text 123") != nil {
		t.Error("Latin text holds a complex script span")
	}
}
