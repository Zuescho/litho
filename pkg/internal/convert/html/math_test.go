package html

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// fixtureGotenbergFonts holds the fonts of the reference image,
// provisioned with the corpus fonts.
const fixtureGotenbergFonts = "../../../../test/integration/testdata/fonts/gotenberg"

// gotenbergFonts returns the index of the fonts of the reference image,
// skipping the test when the fixture fonts are absent.
func gotenbergFonts(t *testing.T) *text.Fonts {
	t.Helper()
	if _, err := os.Stat(fixtureGotenbergFonts); err != nil {
		t.Skipf("fixture fonts absent: %v", err)
	}
	f, err := sharedGotenbergFonts()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// sharedGotenbergFonts indexes the fonts of the reference image once for
// the package, as testFonts does the test face: an index a call would
// read and load the faces again for every conversion of every test.
var sharedGotenbergFonts = sync.OnceValues(func() (*text.Fonts, error) {
	return text.NewFonts(context.Background(), nil, []string{fixtureGotenbergFonts})
})

// TestMath_InlineAndBlock builds an inline formula as a replaced box
// with a baseline of its own, and a block formula as such a box centred
// in a block of the math element's style, each a Formula with its
// alternate description (MathML Core, 2.1.1).
func TestMath_InlineAndBlock(t *testing.T) {
	src := `<p>Let <math id=a><msup><mi>x</mi><mn>2</mn></msup></math> be.</p>
<math id=b display="block" alttext="sum of n" style="border:1px solid"><mo>∑</mo><mi>n</mi></math>`
	p, err := prepare(context.Background(), []byte(src), Options{}, testFonts(t))
	if err != nil {
		t.Fatal(err)
	}
	a := byID(t, p.root, "a")
	if a.Kind != layout.Replaced || a.Role != "Formula" || a.Alt != "x 2" || a.Picture == nil || !a.Picture.HasBaseline {
		t.Fatalf("inline formula: kind %d, role %q, alt %q, picture %+v", a.Kind, a.Role, a.Alt, a.Picture)
	}
	if a.Style.Display != css.Inline {
		t.Fatalf("inline formula displayed %d", a.Style.Display)
	}
	b := byID(t, p.root, "b")
	if b.Kind != layout.Element || len(b.Children) != 1 || b.Style.TextAlign != css.AlignCenter || b.Style.Border[css.Top].Width == 0 {
		t.Fatalf("block formula: kind %d, %d children, align %d", b.Kind, len(b.Children), b.Style.TextAlign)
	}
	if f := b.Children[0]; f.Kind != layout.Replaced || f.Role != "Formula" || f.Alt != "sum of n" || f.Style.Border[css.Top].Width != 0 {
		t.Fatalf("block formula's box: kind %d, role %q, alt %q", f.Kind, f.Role, f.Alt)
	}
}

// TestMath_DrawsAFormulaTagged lays a formula out with the fonts of the
// reference image: its text reads back in order, the operator once, and
// it is a Formula element of the structure tree with its description.
func TestMath_DrawsAFormulaTagged(t *testing.T) {
	fonts := gotenbergFonts(t)
	src := `<p>See <math><mrow><mo>(</mo><mfrac><mi>a</mi><mi>b</mi></mfrac><mo>)</mo></mrow><mo>=</mo><msqrt><mn>2</mn></msqrt></math>.</p>`
	doc, err := Convert(context.Background(), strings.NewReader(src), fonts, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var formula *typeset.StructElem
	var find func(e *typeset.StructElem)
	find = func(e *typeset.StructElem) {
		if e.Role == "Formula" && formula == nil {
			formula = e
		}
		for _, k := range e.Kids {
			find(k)
		}
	}
	find(doc.Structure)
	if formula == nil || formula.Alt != "( a b ) = 2" {
		t.Fatalf("formula element %+v", formula)
	}
	var b strings.Builder
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Text:
				if v.Parent == formula {
					for gi := range v.Glyphs {
						b.WriteString(v.GlyphText(gi))
					}
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(doc.Pages[0].Content)
	if got := b.String(); got != "(\U0001D44E\U0001D44F)=√2" {
		t.Fatalf("formula text %q", got)
	}
	for _, w := range doc.Warnings {
		t.Errorf("warning: %s", w.Message)
	}
}

// TestMath_MissingGlyphReportedOnce reports a character no font covers
// once, as omitted, however many formulas hold it.
func TestMath_MissingGlyphReportedOnce(t *testing.T) {
	src := "<p><math><mi>\U000F0001</mi></math> <math><mi>\U000F0001</mi><mo>+</mo><mn>1</mn></math></p>"
	doc, err := Convert(context.Background(), strings.NewReader(src), testFonts(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range doc.Warnings {
		if w.Code == warn.MissingGlyph {
			if w.Effect != warn.Omitted {
				t.Errorf("warning %+v, want omitted", w)
			}
			got = append(got, w.Message)
		}
	}
	if len(got) != 1 {
		t.Errorf("missing glyph warnings %q, want one", got)
	}
}

// TestMath_PositionedChildrenOutOfFlow leaves a child positioned
// absolutely, or displayed none, out of the formula: neither is an
// in-flow child (MathML Core, 3.1.2).
func TestMath_PositionedChildrenOutOfFlow(t *testing.T) {
	src := `<math id=m><mfrac><mi style="position:absolute">p</mi><mn>1</mn><mi style="display:none">q</mi><mn>2</mn></mfrac></math>`
	p, err := prepare(context.Background(), []byte(src), Options{}, testFonts(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := byID(t, p.root, "m").Alt; got != "1 2" {
		t.Fatalf("formula reads %q, want the in-flow children alone", got)
	}
}

// TestMath_SpaceOfNoHeightKeepsItsWidth sizes a formula of no height, an
// mspace of a width alone, at its width, and one of no width at its
// height, written in a unit the cascade resolves (MathML Core, 3.2.5).
func TestMath_SpaceOfNoHeightKeepsItsWidth(t *testing.T) {
	src := `<p style="font-size:10px"><math id=a><mspace width="20ch"/></math><math id=b><mspace height="2rem"/></math></p>`
	p, err := prepare(context.Background(), []byte(src), Options{}, testFonts(t))
	if err != nil {
		t.Fatal(err)
	}
	a := byID(t, p.root, "a")
	if a.Kind != layout.Replaced || a.Style.Width.Kind != css.Points || a.Style.Width.Value <= 0 || a.Style.Height.Value != 0 {
		t.Fatalf("width alone: kind %d, width %+v, height %+v", a.Kind, a.Style.Width, a.Style.Height)
	}
	b := byID(t, p.root, "b")
	if b.Style.Height.Kind != css.Points || b.Style.Height.Value != 24 || b.Style.Width.Value != 0 {
		t.Fatalf("height alone: width %+v, height %+v; want a height of 24pt", b.Style.Width, b.Style.Height)
	}
}
