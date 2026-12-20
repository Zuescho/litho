package odt

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// formulaRuns returns the glyph runs of frags tagged Formula.
func formulaRuns(frags []typeset.Fragment, out *[]*typeset.Text) {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if v.Parent != nil && v.Parent.Role == "Formula" {
				*out = append(*out, v)
			}
		case *typeset.Group:
			formulaRuns(v.Content, out)
		}
	}
}

// TestFormula_DrawsAnAsCharacterFormula locks the drawing of a formula
// object anchored as a character: its glyphs on the page, under a Formula
// structure element whose alternate description is the frame's title.
func TestFormula_DrawsAnAsCharacterFormula(t *testing.T) {
	d := doc{body: `<text:p>Before <draw:frame text:anchor-type="as-char" svg:width="44.3pt" svg:height="15.05pt">` +
		`<svg:title>Euler</svg:title><draw:object><math xmlns="http://www.w3.org/1998/Math/MathML" display="block"><semantics><mrow>` +
		`<msup><mi mathvariant="normal">e</mi><mrow><mi>i</mi><mi>π</mi></mrow></msup><mo stretchy="false">+</mo><mn>1</mn>` +
		`<mo stretchy="false">=</mo><mn>0</mn></mrow><annotation encoding="StarMath 5.0">{func e}^{i %pi} + 1 = 0</annotation>` +
		`</semantics></math></draw:object></draw:frame> after</text:p>`}
	out := convertDoc(t, d.flat(), office.Options{})
	var fr []*typeset.Text
	formulaRuns(out.Pages[0].Content, &fr)
	if len(fr) == 0 {
		t.Fatal("no formula glyphs drawn")
	}
	var b strings.Builder
	for _, r := range fr {
		if r.Parent.Alt != "Euler" {
			t.Errorf("formula's alternate description %q, want the frame's title", r.Parent.Alt)
		}
		for gi := range r.Glyphs {
			b.WriteString(r.GlyphText(gi))
		}
	}
	if got := b.String(); got != "eiπ+1=0" {
		t.Errorf("formula draws %q, want eiπ+1=0", got)
	}
	if got := pageText(out.Pages[0]); !strings.Contains(got, "Before") || !strings.Contains(got, "after") {
		t.Errorf("page text %q, want the paragraph's text around the formula", got)
	}
}

// TestFormula_MissingGlyphsNamedOnce reports each character no font
// covers in the formulas of a document as omitted, once each: two
// formulas of different missing characters report both, a third
// repeating one adds nothing.
func TestFormula_MissingGlyphsNamedOnce(t *testing.T) {
	frame := func(c string) string {
		return `<draw:frame text:anchor-type="as-char" svg:width="20pt" svg:height="12pt"><draw:object><math xmlns="http://www.w3.org/1998/Math/MathML"><semantics><mrow><mi>` +
			c + `</mi><mo>+</mo><mn>1</mn></mrow></semantics></math></draw:object></draw:frame>`
	}
	d := doc{body: `<text:p>a ` + frame("\U000F0001") + ` b ` + frame("\U000F0002") + ` c ` + frame("\U000F0001") + `</text:p>`}
	out := convertDoc(t, d.flat(), office.Options{})
	var got []string
	for _, w := range out.Warnings {
		if w.Code == warn.MissingGlyph {
			if w.Effect != warn.Omitted {
				t.Errorf("warning %+v, want omitted", w)
			}
			got = append(got, w.Message)
		}
	}
	if len(got) != 2 || !strings.Contains(got[0], "f0001") || !strings.Contains(got[1], "f0002") {
		t.Errorf("missing glyph warnings %q, want one for each character", got)
	}
}

// TestFormula_LaysAnObjectOutOnce lays a formula object out once for all
// its references: a document that names one object 300 times peaks well
// under one that names 300 copies of it, and draws the same.
func TestFormula_LaysAnObjectOutOnce(t *testing.T) {
	const refs = 300
	math := `<?xml version="1.0" encoding="UTF-8"?><math xmlns="http://www.w3.org/1998/Math/MathML"><semantics><mrow>` +
		strings.Repeat(`<mi>x</mi><mo>+</mo>`, 20) + `<mn>1</mn></mrow></semantics></math>`
	peak := func(objects int) (int64, string) {
		d := doc{pictures: map[string][]byte{}}
		var body strings.Builder
		body.WriteString(`<text:p>`)
		for i := range refs {
			obj := fmt.Sprintf("Object %d", i%objects)
			d.pictures[obj+"/content.xml"] = []byte(math)
			body.WriteString(`<draw:frame text:anchor-type="as-char" svg:width="200pt" svg:height="12pt"><draw:object xlink:href="./` + obj + `" xlink:type="simple"/></draw:frame> `)
		}
		body.WriteString(`</text:p>`)
		d.body = body.String()
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		out, err := Convert(ctx, bytes.NewReader(d.pack(t)), fixtureFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, pg := range out.Pages {
			var fr []*typeset.Text
			formulaRuns(pg.Content, &fr)
			for _, r := range fr {
				fmt.Fprintf(&b, "%.2f,%.2f:", r.Origin.X, r.Origin.Y)
				for gi := range r.Glyphs {
					b.WriteString(r.GlyphText(gi))
				}
			}
		}
		return mem.Peak(), b.String()
	}
	shared, drawn := peak(1)
	copies, want := peak(refs)
	if drawn == "" || drawn != want {
		t.Errorf("one object named %d times draws %d bytes of formula text, %d copies of it draw %d", refs, len(drawn), refs, len(want))
	}
	if shared*2 > copies {
		t.Errorf("one object named %d times peaks at %d bytes charged, over half the %d of %d copies of it", refs, shared, copies, refs)
	}
}
