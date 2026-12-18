package docx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestDistribute_JustifiesEveryLineAndSpreadsALoneWord locks how a
// paragraph of w:jc distribute is laid out (ECMA-376 Part 1, 17.18.44):
// every line justified, the last one too, at its spaces, and a line that
// holds none between its characters.
//
// # Corpus evidence
//
//   - openxmlsdk/docx: format-paragrapsimple's "Distributed" alone on its
//     line prints its letters spread across the column, 40.5 points apart.
//   - litho/docx: para-alignment's distributed paragraph prints its last
//     line justified at its spaces, its words at their own widths.
func TestDistribute_JustifiesEveryLineAndSpreadsALoneWord(t *testing.T) {
	b := build(t, `<w:p><w:pPr><w:jc w:val="distribute"/></w:pPr><w:r><w:t>Distributed</w:t></w:r></w:p>`, nil)
	paras := find(b.root, func(n *layout.Node) bool {
		return n.Style != nil && n.Style.Display == css.Block && n.Style.TextAlignLast == css.AlignJustify
	})
	if len(paras) != 1 {
		t.Fatalf("%d distributed paragraphs, want 1", len(paras))
	}
	if st := paras[0].Style; st.TextAlign != css.AlignJustify || st.TextJustify != css.JustifyWordsElseCharacters {
		t.Errorf("text-align %v, text-justify %v; want justify and words else characters", st.TextAlign, st.TextJustify)
	}
}

// TestJustified_SharesAsWord justifies a paragraph of w:jc both of a
// Word 2013 document as Word shares a line's room
// ([css.JustifyWordEastAsian]): at its spaces, and beside its ideographs
// once the spaces have grown by half their width.
//
// # Corpus evidence
//
//   - probe, docx: cjk-justify, justified lines of Calibri words and
//     SimSun ideographs (see [css.WordSpaceGrowth]).
func TestJustified_SharesAsWord(t *testing.T) {
	b := build(t, `<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:t>Justified 文字</w:t></w:r></w:p>`, map[string]string{"word/settings.xml": `<w:settings ` + nsDecl + `><w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat></w:settings>`})
	paras := find(b.root, func(n *layout.Node) bool {
		return n.Style != nil && n.Style.Display == css.Block && n.Style.TextAlign == css.AlignJustify
	})
	if len(paras) != 1 || paras[0].Style.TextJustify != css.JustifyWordEastAsian {
		t.Fatalf("%d justified paragraphs, want 1 of text-justify Word's", len(paras))
	}
	// A document of an earlier compatibility mode justifies as before.
	b = build(t, `<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:t>Justified 文字</w:t></w:r></w:p>`, nil)
	paras = find(b.root, func(n *layout.Node) bool {
		return n.Style != nil && n.Style.Display == css.Block && n.Style.TextAlign == css.AlignJustify
	})
	if len(paras) != 1 || paras[0].Style.TextJustify != css.JustifyAuto {
		t.Fatalf("%d justified paragraphs, want 1 of text-justify auto", len(paras))
	}
}
