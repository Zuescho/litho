package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestHeadingTitle_LeavesOutAnchoredDrawings reads a heading's outline
// title from its text alone, a frame floated or positioned in it left
// out.
func TestHeadingTitle_LeavesOutAnchoredDrawings(t *testing.T) {
	text := func(s string) *layout.Node { return &layout.Node{Kind: layout.Text, Text: s} }
	box := func(mod func(*css.Style), kids ...*layout.Node) *layout.Node {
		st := baseStyle()
		if mod != nil {
			mod(st)
		}
		return &layout.Node{Kind: layout.Element, Style: st, Children: kids}
	}
	h := box(nil, text("1 "),
		box(func(s *css.Style) { s.Position = css.Absolute }, text("13,09mm")),
		box(func(s *css.Style) { s.Float = css.FloatLeft }, text("float")),
		box(nil, text("a")))
	if got := headingTitle(h); got != "1 a" {
		t.Errorf("title %q, want %q", got, "1 a")
	}
}

// TestConvert_HeadingTitleLeavesOutNoteCitations titles a heading that
// calls a footnote with its text alone, in the outline and in an updated
// table of contents.
//
// # Corpus evidence
//
//   - libreoffice/odt layout/abi11870-2.odt: a heading "(c) Schematische
//     Darstellung von Wiederaufnahmerelationen" calling footnote 22 is that
//     outline entry and that contents entry, without the 22.
func TestConvert_HeadingTitleLeavesOutNoteCitations(t *testing.T) {
	body := tocSource("", "") +
		`<text:h text:outline-level="1">Title<text:note text:id="n1" text:note-class="footnote"><text:note-citation>1</text:note-citation><text:note-body><text:p>note</text:p></text:note-body></text:note></text:h>`
	res := convertDoc(t, doc{body: body}.pack(t), office.Options{UpdateIndexes: true})
	if len(res.Outline) != 1 || res.Outline[0].Title != "Title" {
		t.Errorf("outline = %+v", res.Outline)
	}
	if got := tocLines(t, res.Pages[0], 2); got != "Contents|Title.1" {
		t.Errorf("table = %q, want %q", got, "Contents|Title.1")
	}
}
