package docx

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestTables_PatternShadingAndDiagonals locks a cell's pattern shading,
// tiled from Word's 8 by 8 bitmap in its two colours, and its diagonal
// borders, drawn corner to corner over the shading.
func TestTables_PatternShadingAndDiagonals(t *testing.T) {
	t.Parallel()
	cell := func(pr string) string {
		return `<w:tc><w:tcPr>` + pr + `</w:tcPr><w:p/></w:tc>`
	}
	body := `<w:tbl><w:tblGrid><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/></w:tblGrid><w:tr>` +
		cell(`<w:shd w:val="horzStripe" w:color="2F5496" w:fill="FBE4D5"/><w:tcBorders><w:tl2br w:val="single" w:sz="4" w:color="C00000"/><w:tr2bl w:val="double" w:sz="12"/></w:tcBorders>`) +
		cell(`<w:shd w:val="pct50" w:color="000000" w:fill="FFFFFF"/>`) +
		cell(`<w:shd w:val="thinVertStripe" w:color="auto" w:fill="auto"/>`) +
		`</w:tr></w:tbl>`
	b := build(t, body, nil)
	tds := role(b.root, "TD")
	if len(tds) != 3 {
		t.Fatalf("%d cells", len(tds))
	}
	first := tds[0].Style
	if first.BackgroundImage != diagScheme+"C00000/0.5;000000/4.5" {
		t.Errorf("diagonals %q", first.BackgroundImage)
	}
	if first.BackgroundLayerCount() != 2 || first.BackgroundLayer(1).Image != shadeScheme+"horzStripe/2F5496/FBE4D5" || first.BackgroundLayer(1).Size.Width != css.Pts(shadeTile) {
		t.Errorf("pattern layer %+v", first.BackgroundLayer(1))
	}
	if tds[1].Style.HasBackgroundImage() {
		t.Error("a percentage shading is a blend of its colours, not a pattern")
	}
	if got := tds[2].Style.BackgroundImage; got != shadeScheme+"thinVertStripe/000000/FFFFFF" {
		t.Errorf("auto colours %q", got)
	}
	ctx := context.Background()
	pic, err := b.d.loadShade(ctx, first.BackgroundLayer(1).Image)
	if err != nil || pic.Source == nil || pic.Source.Width != 8 || pic.Source.Height != 8 || pic.Width != shadeTile {
		t.Fatalf("pattern tile %+v, %v", pic, err)
	}
	if again, _ := b.d.loadShade(ctx, first.BackgroundLayer(1).Image); again != pic {
		t.Error("a pattern's tile is drawn twice")
	}
	diag, err := b.d.loadShade(ctx, first.BackgroundImage)
	if err != nil || diag.Vector == nil {
		t.Fatalf("diagonals %+v, %v", diag, err)
	}
	frags := diag.Vector(ctx, typeset.Rect{X: 10, Y: 20, Width: 100, Height: 40})
	if len(frags) != 2 {
		t.Fatalf("%d diagonals", len(frags))
	}
	down, up := frags[0].(*typeset.Path), frags[1].(*typeset.Path)
	if down.Ops[0].P[0] != (typeset.Point{X: 10, Y: 20}) || down.Ops[1].P[0] != (typeset.Point{X: 110, Y: 60}) || down.Stroke.Width != 0.5 || down.Stroke.Color.R != 0xC0/255.0 {
		t.Errorf("tl2br %+v %+v", down.Ops, down.Stroke)
	}
	if up.Ops[0].P[0] != (typeset.Point{X: 110, Y: 20}) || up.Ops[1].P[0] != (typeset.Point{X: 10, Y: 60}) {
		t.Errorf("tr2bl %+v", up.Ops)
	}
	for _, bad := range []string{shadeScheme + "weave/000000/FFFFFF", shadeScheme + "horzStripe/zz/FFFFFF", diagScheme + "nope", "word-other:x"} {
		if _, err := b.d.loadShade(ctx, bad); err == nil {
			t.Errorf("%q loads", bad)
		}
	}
}

// TestParagraphs_PatternShading paints a paragraph's pattern shading with
// the tile a cell's takes.
func TestParagraphs_PatternShading(t *testing.T) {
	t.Parallel()
	b := build(t, `<w:p><w:pPr><w:shd w:val="horzStripe" w:color="2F5496" w:fill="FBE4D5"/></w:pPr><w:r><w:t>a</w:t></w:r></w:p>`+
		`<w:p><w:pPr><w:shd w:val="thinVertStripe" w:color="auto" w:fill="auto"/></w:pPr><w:r><w:t>b</w:t></w:r></w:p>`, nil)
	ps := role(b.root, "P")
	if len(ps) != 2 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	if got := ps[0].Style.BackgroundImage; got != shadeScheme+"horzStripe/2F5496/FBE4D5" {
		t.Errorf("pattern %q", got)
	}
	if got := ps[1].Style.BackgroundImage; got != shadeScheme+"thinVertStripe/000000/FFFFFF" {
		t.Errorf("auto colours %q", got)
	}
}
