package odt

import (
	"testing"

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
