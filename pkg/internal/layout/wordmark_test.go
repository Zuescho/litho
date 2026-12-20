package layout

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestWordMark_SpaceAfterParagraph ends each paragraph and each forced
// break of a container laid out by Word's rules in a table cell of side
// padding narrower than a space with a space glyph at the pen position
// past its last glyph, in the paragraph's structure element, as Word
// writes its paragraph marks and break characters, and moves no other
// glyph: the space hangs, so a centred line stays centred on its text. A
// container laid out by CSS writes none, nor does a paragraph outside a
// cell, nor one in a cell whose side padding is as wide as the space, nor
// a layout that does not ask for marks.
//
// # Corpus evidence
//
//   - poi/docx document/Bug66263-table.docx: Word writes a space after the
//     text of each cell, at its pen position, in the cell's marked
//     content.
//   - litho/docx para-alignment: the space of a centred line sits past the
//     line, which is centred on its text.
func TestWordMark_SpaceAfterParagraph(t *testing.T) {
	layoutAt := func(word int, marks, cell bool, cellMods ...func(*css.Style)) []placedText {
		st := sty(width(120), func(s *css.Style) {
			s.WordRules = word
			s.TextAlign = css.AlignCenter
		})
		p := el(st, txt(st, "ab cd"), br(st), txt(st, "ef"))
		p.Role = "P"
		root := p
		if cell {
			root = table(nil, tr(nil, part(css.TableCell, cellMods, p)))
		}
		return texts(runWith(t, doc(root), Options{Page: page(200, 100), CellMarks: marks}), 1)
	}
	css0, word := layoutAt(0, true, true), layoutAt(15, true, true)
	// A cell whose side padding is as wide as a space keeps its words
	// apart without one.
	wide := layoutAt(15, true, true, padding(0, 5, 0, 5))
	for name, rs := range map[string][]placedText{"without CellMarks": layoutAt(15, false, true), "outside a cell": layoutAt(15, true, false), "in a padded cell": wide} {
		for _, r := range rs {
			if strings.HasSuffix(r.text, " ") {
				t.Fatalf("a paragraph %s writes a mark after %q", name, r.text)
			}
		}
	}
	for _, r := range css0 {
		if strings.HasSuffix(r.text, " ") {
			t.Fatalf("a CSS container writes a lone space at %v", r.x)
		}
	}
	// The mark is the last glyph of its line's run, in the run's face
	// and size: the run's other glyphs are those of the CSS layout.
	if len(word) != len(css0) {
		t.Fatalf("runs %v, want those of the CSS layout %v", word, css0)
	}
	for i, r := range word {
		gs := r.run.Glyphs
		if len(gs) == 0 || r.run.GlyphText(len(gs)-1) != " " {
			t.Fatalf("run %q ends with no mark", r.text)
		}
		if got := strings.TrimSuffix(r.text, " "); got != css0[i].text || !near(r.x, css0[i].x) {
			t.Errorf("run %q at %v, want %q at %v and the mark", r.text, r.x, css0[i].text, css0[i].x)
		}
		end := float64(float64(len([]rune(css0[i].text))) * r.run.Size)
		if x := gs[len(gs)-1].X; !near(x, end) {
			t.Errorf("mark of %q at %v in its run, want the pen position %v", css0[i].text, x, end)
		}
		if r.run.Parent == nil || r.run.Parent.Role != "P" {
			t.Errorf("mark of %q hangs from %v, want the paragraph", css0[i].text, r.run.Parent)
		}
	}
}
