package docx

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestShapes_WarpedText locks a text box whose body warps its text: a
// picture of the shape with its text warped over it, the text kept for a
// reader; a body of no shape keeps its text box.
func TestShapes_WarpedText(t *testing.T) {
	t.Parallel()
	box := func(warp string) string {
		return `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="2560320" cy="914400"/><wp:docPr id="4" name="t"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:wsp><wps:spPr><a:prstGeom prst="rect"/><a:noFill/></wps:spPr><wps:txbx><w:txbxContent><w:p><w:r><w:rPr><w:sz w:val="72"/></w:rPr><w:t>Wave</w:t></w:r></w:p></w:txbxContent></wps:txbx>` +
			`<wps:bodyPr wrap="none" anchor="ctr"><a:prstTxWarp prst="` + warp + `"><a:avLst/></a:prstTxWarp></wps:bodyPr></wps:wsp>` +
			`</a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	}
	b := build(t, box("textWave1"), nil)
	pics := find(b.root, func(n *layout.Node) bool {
		return n.Kind == layout.Replaced && n.Picture != nil && n.Picture.Vector != nil
	})
	if len(pics) != 1 || pics[0].Alt != "Wave" || pics[0].Role != "Figure" {
		t.Fatalf("%d warped pictures", len(pics))
	}
	frags := pics[0].Picture.Vector(context.Background(), typeset.Rect{X: 10, Y: 10, Width: 201.6, Height: 72})
	var paths, texts int
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Path:
				paths++
			case *typeset.Text:
				texts++
			}
		}
	}
	walk(frags)
	if paths == 0 || texts == 0 {
		t.Errorf("the warped text draws %d outlines and keeps %d texts", paths, texts)
	}
	b = build(t, box("textNoShape"), nil)
	if pics := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced }); len(pics) != 0 {
		t.Errorf("a body of no shape draws %d pictures", len(pics))
	}
}
