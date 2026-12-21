package office

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

func TestShownText(t *testing.T) {
	t.Parallel()
	block, inline := css.Initial(), css.Initial()
	block.Display = css.Block
	inline.Display = css.Inline
	txt := func(s string) *layout.Node { return &layout.Node{Kind: layout.Text, Style: inline, Text: s} }
	p := func(kids ...*layout.Node) *layout.Node {
		return &layout.Node{Kind: layout.Element, Style: block, Children: kids}
	}
	nodes := []*layout.Node{
		p(txt("Hello "), &layout.Node{Kind: layout.Element, Style: inline, Children: []*layout.Node{txt("big")}}, txt("  world")),
		p(txt("next"), &layout.Node{Kind: layout.LineBreak, Style: inline}, txt("line")),
	}
	if got := ShownText(nodes); got != "Hello big world next line" {
		t.Errorf("ShownText = %q", got)
	}
	sym := &layout.Node{Kind: layout.Text, Style: inline, Text: "\ue570", ActualText: "\ufffd"}
	if got := ShownText([]*layout.Node{p(txt("phone "), sym, txt(" mail"))}); got != "phone \ufffd mail" {
		t.Errorf("ShownText of a symbol run = %q, want its ActualText", got)
	}
	// A text box holding a WordArt, whose string is drawn as outlines,
	// and a described picture reads as the string and the description;
	// an undescribed picture adds nothing.
	art := &layout.Node{Kind: layout.Replaced, Style: inline, Alt: "Homer was sleeping"}
	pic := &layout.Node{Kind: layout.Replaced, Style: inline, Role: "Figure", Alt: "A red square"}
	bare := &layout.Node{Kind: layout.Replaced, Style: inline, Role: "Figure"}
	if got := ShownText([]*layout.Node{p(art), p(bare), p(txt("see"), pic)}); got != "Homer was sleeping see A red square" {
		t.Errorf("ShownText of replaced nodes = %q, want their Alt", got)
	}
	if got := ShownText([]*layout.Node{p(pic, txt("Figure 1: Sales"))}); got != "A red square Figure 1: Sales" {
		t.Errorf("ShownText of a picture and its caption = %q, want them apart", got)
	}
	long := ShownText([]*layout.Node{p(txt(strings.Repeat("é", MaxAltText)))})
	if len(long) > MaxAltText || !strings.HasPrefix(long, "éé") || strings.ContainsRune(long, '�') {
		t.Errorf("long text cut to %d bytes", len(long))
	}
}
