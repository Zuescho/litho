package ods

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_FormControls locks what Calc prints of a sheet's push button,
// check box and text field: the button a grey box of its frame, its label
// centred across it; the check box a white box of its frame, an outlined
// square at its left edge centred on its height, the label right of it and
// the ✘ mark of its checked state in it; the label of each on one line
// centred on the frame's height, in DejaVu Sans at 8 points; the text
// field a stroked white box.
func TestRead_FormControls(t *testing.T) {
	dirs := []string{
		filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts", "dejavu-2.37"),
		filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts", "opensymbol-102.13"),
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); err != nil {
			t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
		}
	}
	fonts, err := text.NewFonts(context.Background(), nil, dirs)
	if err != nil {
		t.Fatal(err)
	}
	const formNS = `xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0" xmlns:xml="http://www.w3.org/XML/1998/namespace"`
	f := flat{
		auto: `<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties fo:text-align="center"/></style:style>`,
		body: `<table:table table:name="S"><office:forms ` + formNS + `><form:form form:name="Form">` +
			`<form:button form:name="B" form:id="c1" form:label="Push Button"/>` +
			`<form:checkbox form:name="C" xml:id="c2" form:id="c2" form:label="Check Box" form:current-state="checked"/>` +
			`<form:text form:name="T" form:id="c3"/>` +
			`</form:form></office:forms>` +
			`<table:shapes>` +
			`<draw:control draw:text-style-name="P1" svg:x="1in" svg:y="1in" svg:width="60pt" svg:height="20pt" draw:control="c1"/>` +
			`<draw:control svg:x="1in" svg:y="2in" svg:width="120pt" svg:height="40pt" draw:control="c2"/>` +
			`<draw:control svg:x="1in" svg:y="3in" svg:width="120pt" svg:height="40pt" draw:control="c3"/>` +
			`</table:shapes><table:table-row><table:table-cell/></table:table-row></table:table>`,
	}
	doc, w, err := Read(context.Background(), f.bytes(), fonts, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if hasWarning(w, warn.FormWidgetOmitted) {
		t.Errorf("a warning for a drawn control: %v", w)
	}
	ds := doc.Sheets[0].Drawings
	if len(ds) != 3 {
		t.Fatalf("%d drawings, want the button, the check box and the text field", len(ds))
	}
	type textAt struct {
		s       string
		x, y    float64
		size    float64
		clipped bool
	}
	scan := func(i int) (fills []typeset.Color, strokes []typeset.Rect, texts []textAt) {
		d := ds[i]
		var walk func(frags []typeset.Fragment, m typeset.Matrix, clipped bool)
		walk = func(frags []typeset.Fragment, m typeset.Matrix, clipped bool) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Group:
					t := v.Transform
					if t == (typeset.Matrix{}) {
						t = typeset.Matrix{A: 1, D: 1}
					}
					walk(v.Content, mul(m, t), clipped || v.Clip != nil)
				case *typeset.Path:
					if v.Fill != nil {
						fills = append(fills, v.Fill.Color)
					}
					if v.Stroke != nil {
						p0, p2 := v.Ops[0].P[0], v.Ops[2].P[0]
						x0, y0 := apply(m, p0.X, p0.Y)
						x2, y2 := apply(m, p2.X, p2.Y)
						strokes = append(strokes, typeset.Rect{X: x0, Y: y0, Width: x2 - x0, Height: y2 - y0})
					}
				case *typeset.Text:
					var b strings.Builder
					for gi := range v.Glyphs {
						b.WriteString(v.GlyphText(gi))
					}
					x, y := apply(m, v.Origin.X, v.Origin.Y)
					texts = append(texts, textAt{b.String(), x, y, v.Size, clipped})
				}
			}
		}
		walk(d.Picture.Vector(context.Background(), typeset.Rect{Width: d.Width, Height: d.Height}), typeset.Matrix{A: 1, D: 1}, false)
		return fills, strokes, texts
	}
	// DejaVu Sans at 8 points: ascent 7.424, descent 1.888.
	const baseBelowMiddle = (7.424 - 1.888) / 2

	fills, strokes, texts := scan(0)
	if len(fills) != 1 || !near(fills[0].R, 0xc0/255.0) || len(strokes) != 0 {
		t.Errorf("button fills %v strokes %v, want one grey fill", fills, strokes)
	}
	if len(texts) != 1 || texts[0].s != "Push Button" || !texts[0].clipped || texts[0].size != 8 ||
		math.Abs(texts[0].y-(10+baseBelowMiddle)) > 0.05 {
		t.Fatalf("button text %+v", texts)
	}
	ls, _, _ := fonts.Layout(context.Background(), []text.Run{{Text: "Push Button", Style: text.Style{Families: []string{formfield.LayerLabelFamily}, Size: formfield.LayerLabelSize, Weight: 400}}}, 1<<16, text.Options{})
	if math.Abs(texts[0].x-(60-ls[0].Width)/2) > 0.01 {
		t.Errorf("button label at x %v, want centred at %v", texts[0].x, (60-ls[0].Width)/2)
	}

	fills, strokes, texts = scan(1)
	if len(fills) != 1 || fills[0].R != 1 || len(strokes) != 1 {
		t.Fatalf("check box fills %v strokes %v, want one white fill and one square", fills, strokes)
	}
	const side, line = formfield.LayerMarkSide, formfield.LayerMarkLine
	sq := strokes[0]
	if !near(sq.X, line) || !near(sq.Width, side) || !near(sq.Y, 20-side/2) {
		t.Errorf("square %+v, want %v wide at x %v centred on 20", sq, side, line)
	}
	if len(texts) != 2 || texts[0].s != "✘" || texts[1].s != "Check Box" {
		t.Fatalf("check box text %+v, want the mark then the label", texts)
	}
	if mk := texts[0]; !near(mk.x, line+formfield.LayerCrossX) || !near(mk.y, 20+side/2-formfield.LayerCrossY) {
		t.Errorf("mark at (%v, %v)", mk.x, mk.y)
	}
	if lb := texts[1]; !near(lb.x, line+side+formfield.LayerLabelGap) || math.Abs(lb.y-(20+baseBelowMiddle)) > 0.05 || !lb.clipped {
		t.Errorf("label %+v", lb)
	}

	fills, strokes, texts = scan(2)
	if len(fills) != 1 || fills[0].R != 1 || len(strokes) != 1 || len(texts) != 0 {
		t.Errorf("text field fills %v strokes %v texts %v, want a stroked white box", fills, strokes, texts)
	}
}

// TestRead_FormControlStyles locks a control drawn as its styles say,
// with or without form fields: no stroke under fo:border none, a red one
// under a red border, a yellow box under fo:background-color, its value
// in the font and alignment of its text style; and the value of a control
// linked to a cell of its sheet, that cell's text.
func TestRead_FormControlStyles(t *testing.T) {
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts")})
	if err != nil || fonts.Len() == 0 {
		t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
	}
	const formNS = `xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"`
	f := flat{
		auto: `<style:style style:name="gn" style:family="graphic"><style:graphic-properties fo:border="none"/></style:style>` +
			`<style:style style:name="gr" style:family="graphic"><style:graphic-properties fo:border="0.06cm solid #ff0000"/></style:style>` +
			`<style:style style:name="gy" style:family="graphic"><style:graphic-properties fo:border="none" fo:background-color="#ffff00"/></style:style>` +
			`<style:style style:name="P" style:family="paragraph"><style:paragraph-properties fo:text-align="center"/><style:text-properties fo:font-size="12pt" fo:font-weight="bold" fo:color="#0000ff"/></style:style>`,
		body: `<table:table table:name="S"><office:forms ` + formNS + `><form:form form:name="Form">` +
			`<form:text form:name="A" form:id="c1" form:current-value="none"/>` +
			`<form:text form:name="B" form:id="c2" form:current-value="red"/>` +
			`<form:text form:name="C" form:id="c3" form:current-value="yellow"/>` +
			`<form:text form:name="D" form:id="c4" form:current-value="Styled"/>` +
			`<form:listbox form:name="E" form:id="c5" form:dropdown="true" form:linked-cell="S.A1"><form:option form:label="Alpha" form:current-selected="true"/><form:option form:label="Beta"/></form:listbox>` +
			`<form:listbox form:name="F" form:id="c6" form:dropdown="true" form:linked-cell="S.B1"><form:option form:label="Alpha" form:current-selected="true"/></form:listbox>` +
			`<form:text form:name="G" form:id="c7" form:current-value="own" form:linked-cell="$S.$A$2"/>` +
			`</form:form></office:forms><table:shapes>` +
			`<draw:control draw:style-name="gn" svg:x="1in" svg:y="1in" svg:width="100pt" svg:height="20pt" draw:control="c1"/>` +
			`<draw:control draw:style-name="gr" svg:x="1in" svg:y="2in" svg:width="100pt" svg:height="20pt" draw:control="c2"/>` +
			`<draw:control draw:style-name="gy" svg:x="1in" svg:y="3in" svg:width="100pt" svg:height="20pt" draw:control="c3"/>` +
			`<draw:control draw:text-style-name="P" svg:x="1in" svg:y="4in" svg:width="100pt" svg:height="20pt" draw:control="c4"/>` +
			`<draw:control svg:x="1in" svg:y="5in" svg:width="100pt" svg:height="20pt" draw:control="c5"/>` +
			`<draw:control svg:x="1in" svg:y="6in" svg:width="100pt" svg:height="20pt" draw:control="c6"/>` +
			`<draw:control svg:x="1in" svg:y="7in" svg:width="100pt" svg:height="20pt" draw:control="c7"/>` +
			`</table:shapes><table:table-row><table:table-cell office:value-type="string"><text:p>Beta</text:p></table:table-cell><table:table-cell/></table:table-row>` +
			`<table:table-row><table:table-cell office:value-type="string"><text:p>Cell text</text:p></table:table-cell></table:table-row></table:table>`,
	}
	for _, fields := range []bool{false, true} {
		doc, _, err := Read(context.Background(), f.bytes(), fonts, office.Options{FormFields: fields})
		if err != nil {
			t.Fatal(err)
		}
		ds := doc.Sheets[0].Drawings
		if len(ds) != 7 {
			t.Fatalf("fields %v: %d drawings", fields, len(ds))
		}
		box := typeset.Rect{Width: 100, Height: 20}
		frame := func(i int) *typeset.Path {
			var p *typeset.Path
			var walk func(frags []typeset.Fragment)
			walk = func(frags []typeset.Fragment) {
				for _, fr := range frags {
					switch v := fr.(type) {
					case *typeset.Group:
						walk(v.Content)
					case *typeset.Path:
						if p == nil {
							p = v
						}
					}
				}
			}
			walk(ds[i].Picture.Vector(context.Background(), box))
			return p
		}
		if p := frame(0); p == nil || p.Stroke != nil {
			t.Errorf("fields %v: border none drawn %+v", fields, p)
		}
		if p := frame(1); p == nil || p.Stroke == nil || p.Stroke.Color != (typeset.Color{R: 1, A: 1}) {
			t.Errorf("fields %v: red border drawn %+v", fields, p)
		}
		if p := frame(2); p == nil || p.Stroke != nil || p.Fill == nil || p.Fill.Color != (typeset.Color{R: 1, G: 1, A: 1}) {
			t.Errorf("fields %v: yellow box drawn %+v", fields, p)
		}
		var styled *typeset.Text
		var find func(frags []typeset.Fragment)
		find = func(frags []typeset.Fragment) {
			for _, fr := range frags {
				switch v := fr.(type) {
				case *typeset.Group:
					find(v.Content)
				case *typeset.Text:
					styled = v
				}
			}
		}
		find(ds[3].Picture.Vector(context.Background(), box))
		if styled == nil || styled.Size != 12 || styled.Color != (typeset.Color{B: 1, A: 1}) || styled.Origin.X < 20 {
			t.Errorf("fields %v: styled value %+v, want 12 points, blue, centred", fields, styled)
		}
		for i, want := range map[int]string{4: "Beta", 5: "", 6: "Cell text"} {
			if got := textsOf(ds[i].Picture.Vector(context.Background(), box)); got != want {
				t.Errorf("fields %v: linked control %d draws %q, want %q", fields, i, got, want)
			}
		}
	}
}

// TestRead_FormControlsAsFields reads, when the conversion writes form
// fields, a check box as a field whose widget is its square and draws its
// mark, the page keeping its frame, square and label, and a text field as
// a field whose widget lies formfield.LayerWidgetInset inside its frame
// and draws its value, the page keeping the frame; as LibreOffice prints
// them with fields. A push button stays a drawing, its label at the start.
func TestRead_FormControlsAsFields(t *testing.T) {
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts")})
	if err != nil || fonts.Len() == 0 {
		t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
	}
	const formNS = `xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"`
	f := flat{
		body: `<table:table table:name="S"><office:forms ` + formNS + `><form:form form:name="Form">` +
			`<form:button form:name="B" form:id="c1" form:label="Push Button"/>` +
			`<form:checkbox form:name="C" form:id="c2" form:label="Check Box" form:current-state="checked"/>` +
			`<form:text form:name="T" form:id="c3" form:current-value="Ada"/>` +
			`</form:form></office:forms>` +
			`<table:shapes>` +
			`<draw:control svg:x="1in" svg:y="1in" svg:width="60pt" svg:height="20pt" draw:control="c1"/>` +
			`<draw:control svg:x="1in" svg:y="2in" svg:width="120pt" svg:height="40pt" draw:control="c2"/>` +
			`<draw:control svg:x="1in" svg:y="3in" svg:width="120pt" svg:height="20pt" draw:control="c3"/>` +
			`</table:shapes><table:table-row><table:table-cell/></table:table-row></table:table>`,
	}
	doc, _, err := Read(context.Background(), f.bytes(), fonts, office.Options{FormFields: true})
	if err != nil {
		t.Fatal(err)
	}
	ds := doc.Sheets[0].Drawings
	if len(ds) != 3 || ds[0].Field != nil || ds[1].Field == nil || ds[2].Field == nil {
		t.Fatalf("drawings %+v", ds)
	}
	box := typeset.Rect{Width: 120, Height: 40}
	wr, on, off, ok := ds[1].Field.Widget(context.Background(), box)
	if !ok || !near(wr.X, formfield.LayerMarkLine) || !near(wr.Width, formfield.LayerMarkSide) || !near(wr.Y, 20-formfield.LayerMarkSide/2) || len(on) == 0 || len(off) != 0 {
		t.Errorf("check box widget %+v, on %d, off %d", wr, len(on), len(off))
	}
	if f := ds[1].Field.Field; f.Kind != typeset.FieldCheckBox || !f.Checked || f.Name != "C" {
		t.Errorf("check box field %+v", f)
	}
	if page := ds[1].Field.Page(context.Background(), box); strings.Contains(textsOf(page), "✘") || !strings.Contains(textsOf(page), "Check Box") {
		t.Errorf("check box page %q, want the label without the mark", textsOf(page))
	}
	wr, on, _, ok = ds[2].Field.Widget(context.Background(), typeset.Rect{Width: 120, Height: 20})
	in := formfield.LayerWidgetInset
	if !ok || !near(wr.X, in) || !near(wr.Width, 120-2*in) || !near(wr.Height, 20-2*in) || textsOf(on) != "Ada" {
		t.Errorf("text field widget %+v draws %q", wr, textsOf(on))
	}
	if page := ds[2].Field.Page(context.Background(), typeset.Rect{Width: 120, Height: 20}); textsOf(page) != "" || len(page) == 0 {
		t.Errorf("text field page draws %q, want its frame alone", textsOf(page))
	}
	if page := ds[0].Picture.Vector(context.Background(), typeset.Rect{Width: 60, Height: 20}); textsOf(page) != "Push Button" {
		t.Errorf("button draws %q", textsOf(page))
	}
}

// textsOf returns the text the fragments draw, in order.
func textsOf(frags []typeset.Fragment) string {
	var b strings.Builder
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Group:
			b.WriteString(textsOf(v.Content))
		case *typeset.Text:
			for gi := range v.Glyphs {
				b.WriteString(v.GlyphText(gi))
			}
		}
	}
	return b.String()
}

// TestRead_FormControlResizedWithCells draws a control anchored to a cell
// and resized with its cells (table:end-cell-address) as any other: its
// face and label, from the box its cells give it.
func TestRead_FormControlResizedWithCells(t *testing.T) {
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts")})
	if err != nil || fonts.Len() == 0 {
		t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
	}
	const formNS = `xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"`
	f := flat{
		body: `<table:table table:name="S"><office:forms ` + formNS + `><form:form form:name="Form">` +
			`<form:button form:name="B" form:id="c1" form:label="Push Button"/></form:form></office:forms>` +
			`<table:table-row><table:table-cell><draw:control table:end-cell-address="S.A4" table:end-x="2.204cm" table:end-y="0.288cm" ` +
			`svg:width="2.093cm" svg:height="0.662cm" svg:x="0.111cm" svg:y="0.077cm" draw:control="c1"/></table:table-cell></table:table-row>` +
			`<table:table-row table:number-rows-repeated="4"><table:table-cell/></table:table-row></table:table>`,
	}
	for _, fields := range []bool{false, true} {
		doc, _, err := Read(context.Background(), f.bytes(), fonts, office.Options{FormFields: fields})
		if err != nil {
			t.Fatal(err)
		}
		ds := doc.Sheets[0].Drawings
		if len(ds) != 1 || ds[0].To == nil {
			t.Fatalf("fields %v: drawings %+v, want one resized with its cells", fields, ds)
		}
		if got := textsOf(ds[0].Picture.Vector(context.Background(), typeset.Rect{Width: ds[0].Width, Height: ds[0].Height})); got != "Push Button" {
			t.Errorf("fields %v: draws %q, want its label", fields, got)
		}
	}
}
