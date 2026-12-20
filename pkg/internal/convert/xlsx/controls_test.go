package xlsx

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// controlWorkbook returns a workbook of one sheet whose legacy VML
// drawing holds the shapes vml.
func controlWorkbook(t *testing.T, vml string) []byte {
	t.Helper()
	sh := testSheet{
		name: "S",
		xml:  `<sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Red</t></is></c></row><row r="2"><c r="A2" t="inlineStr"><is><t>Green</t></is></c></row></sheetData><legacyDrawing r:id="rIdV"/>`,
		rels: `<Relationship Id="rIdV" Type="` + relVMLDrawing + `" Target="../drawings/vmlDrawing1.vml"/>`,
	}
	files := workbookFiles([]testSheet{sh}, minimalStyles, "", "", map[string]string{
		"xl/drawings/vmlDrawing1.vml": `<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office" xmlns:x="urn:schemas-microsoft-com:office:excel">` + vml + `</xml>`,
	})
	return zipFiles(t, files)
}

// TestControls_PrintedAsExcelPrintsThem locks the form controls of a
// sheet's legacy drawing (ECMA-376 Part 4, 14.4 x:ClientData): each
// control placed by its x:Anchor in cells and pixels, its caption drawn;
// a control whose PrintObject is False and a comment (Note) left out.
func TestControls_PrintedAsExcelPrintsThem(t *testing.T) {
	t.Parallel()
	vml := `<v:shape style="position:absolute"><v:textbox><div><font face="Test Sans" size="160">Check
   Box 1</font></div></v:textbox><x:ClientData ObjectType="Checkbox"><x:Anchor>1, 10, 3, 2, 3, 40, 4, 18</x:Anchor><x:Checked>1</x:Checked></x:ClientData></v:shape>` +
		`<v:shape><x:ClientData ObjectType="Drop"><x:Anchor>1, 0, 6, 0, 3, 0, 7, 0</x:Anchor><x:FmlaRange>$A$1:$A$2</x:FmlaRange><x:Sel>2</x:Sel></x:ClientData></v:shape>` +
		`<v:shape><v:textbox><div>Hidden</div></v:textbox><x:ClientData ObjectType="Button"><x:Anchor>1, 0, 8, 0, 3, 0, 9, 0</x:Anchor><x:PrintObject>False</x:PrintObject></x:ClientData></v:shape>` +
		`<v:shape><x:ClientData ObjectType="Note"><x:Anchor>1, 0, 8, 0, 3, 0, 9, 0</x:Anchor></x:ClientData></v:shape>`
	doc, warnings := readBytes(t, controlWorkbook(t, vml))
	if len(warnings) > 0 {
		t.Errorf("warnings %v", warnings)
	}
	ds := doc.Sheets[0].Drawings
	if len(ds) != 2 {
		t.Fatalf("%d drawings, want the check box and the drop-down", len(ds))
	}
	cb := ds[0]
	if cb.From.Column != 1 || cb.From.Row != 3 || cb.From.DX != 7.5 || cb.From.DY != 1.5 || cb.To == nil || cb.To.Column != 3 || cb.To.DY != 13.5 {
		t.Errorf("check box anchored %+v to %+v", cb.From, cb.To)
	}
	if cb.Alt != "Check Box 1" {
		t.Errorf("caption %q", cb.Alt)
	}
	if ds[1].Alt != "Green" {
		t.Errorf("drop-down shows %q, want its second item", ds[1].Alt)
	}
	box := typeset.Rect{Width: 100, Height: 20}
	var texts []string
	paths := 0
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch f := f.(type) {
			case *typeset.Group:
				walk(f.Content)
			case *typeset.Text:
				for gi := range f.Glyphs {
					texts = append(texts, f.GlyphText(gi))
				}
			case *typeset.Path:
				paths++
			}
		}
	}
	walk(cb.Picture.Vector(t.Context(), box))
	// The square and the check mark, then the caption.
	if paths != 2 || !strings.Contains(strings.Join(texts, ""), "Check") {
		t.Errorf("check box paints %d paths and %q", paths, texts)
	}
}

// TestClientAnchor locks x:Anchor (14.4.2.2): eight integers, the
// offsets in pixels of 0.75 point; anything else is refused.
func TestClientAnchor(t *testing.T) {
	t.Parallel()
	from, to, ok := clientAnchor(" 0, 46, 2, 8,\n 3, 38, 5, 0")
	if !ok || from.Column != 0 || from.DX != 34.5 || from.Row != 2 || from.DY != 6 || to.Column != 3 || to.Row != 5 {
		t.Errorf("anchor %+v %+v %v", from, to, ok)
	}
	for _, bad := range []string{"", "1,2,3", "a,b,c,d,e,f,g,h", "1,2,3,4,5,6,7,8,9"} {
		if _, _, ok := clientAnchor(bad); ok {
			t.Errorf("clientAnchor(%q) reads", bad)
		}
	}
}

// TestControls_Fields reads, when the conversion writes form fields, a
// check box as a check box field whose widget is its square, the option
// buttons from one marked FirstButton as one radio group named by their
// captions, a drop-down as a combo box and a list as a list box of the
// cells of their range, named as Excel names them; a button and a label
// are no field. Without the option no control is a field.
func TestControls_Fields(t *testing.T) {
	t.Parallel()
	shape := func(kind, caption, extra string, row int) string {
		tb := ""
		if caption != "" {
			tb = `<v:textbox><div><font face="Test Sans" size="160">` + caption + `</font></div></v:textbox>`
		}
		return `<v:shape>` + tb + `<x:ClientData ObjectType="` + kind + `"><x:Anchor>1, 0, ` + strconv.Itoa(row) + `, 0, 3, 0, ` + strconv.Itoa(row+1) + `, 0</x:Anchor>` + extra + `</x:ClientData></v:shape>`
	}
	vml := shape("Checkbox", "Agree", `<x:Checked>1</x:Checked>`, 3) +
		shape("Radio", "Red", `<x:FirstButton/>`, 5) + shape("Radio", "Blue", `<x:Checked>1</x:Checked>`, 6) +
		shape("Drop", "", `<x:FmlaRange>$A$1:$A$2</x:FmlaRange><x:Sel>2</x:Sel>`, 8) +
		shape("List", "", `<x:FmlaRange>$A$1:$A$2</x:FmlaRange><x:Sel>1</x:Sel>`, 10) +
		shape("Button", "Go", ``, 12)
	data := controlWorkbook(t, vml)
	doc, _, err := load(context.Background(), bytes.NewReader(data), testFonts(t), office.Options{FormFields: true})
	if err != nil {
		t.Fatal(err)
	}
	ds := doc.Sheets[0].Drawings
	if len(ds) != 6 || ds[5].Field != nil {
		t.Fatalf("%d drawings, the button a field: %v", len(ds), len(ds) == 6 && ds[5].Field != nil)
	}
	f := ds[0].Field.Field
	if f.Kind != typeset.FieldCheckBox || f.Name != "Agree" || !f.Checked {
		t.Errorf("check box field %+v", f)
	}
	box := typeset.Rect{Width: 100, Height: 20}
	wr, on, off, ok := ds[0].Field.Widget(context.Background(), box)
	if !ok || wr.Width != markSide+markLine || len(on) != 2 || len(off) != 1 {
		t.Errorf("check box widget %+v, on %d, off %d", wr, len(on), len(off))
	}
	red, blue := ds[1].Field.Field, ds[2].Field.Field
	if red.Kind != typeset.FieldRadio || red.Name != blue.Name || red.OnState != "Red" || blue.OnState != "Blue" || red.Checked || !blue.Checked {
		t.Errorf("radio fields %+v and %+v", red, blue)
	}
	drop, list := ds[3].Field.Field, ds[4].Field.Field
	if drop.Kind != typeset.FieldCombo || drop.Name != "Drop Down 4" || drop.Value != "Green" || !slices.Equal(drop.Options, []string{"Red", "Green"}) {
		t.Errorf("drop-down field %+v", drop)
	}
	if list.Kind != typeset.FieldList || list.Name != "List Box 5" || list.Value != "Red" {
		t.Errorf("list field %+v", list)
	}
	plain, _ := readBytes(t, data)
	for _, d := range plain.Sheets[0].Drawings {
		if d.Field != nil {
			t.Error("a field without the option")
		}
	}
}

// TestControls_OptionButtonCaptionedOff names the on state of an option
// button captioned Off as one of no caption, since Off names a button's
// off state (ISO 32000-1, 12.7.4.2.3), and the page it is on writes.
func TestControls_OptionButtonCaptionedOff(t *testing.T) {
	t.Parallel()
	vml := `<v:shape><v:textbox><div><font face="Test Sans" size="160">Off</font></div></v:textbox><x:ClientData ObjectType="Radio"><x:Anchor>1, 0, 3, 0, 3, 0, 4, 0</x:Anchor><x:FirstButton/><x:Checked>1</x:Checked></x:ClientData></v:shape>`
	doc, err := Convert(context.Background(), bytes.NewReader(controlWorkbook(t, vml)), testFonts(t), office.Options{FormFields: true})
	if err != nil {
		t.Fatal(err)
	}
	var fields []typeset.Field
	for _, pg := range doc.Pages {
		fields = append(fields, pg.Fields...)
	}
	if len(fields) != 1 || fields[0].OnState != "Choice_1" || !fields[0].Checked {
		t.Fatalf("fields %+v", fields)
	}
	if err := typeset.Write(context.Background(), doc, io.Discard, typeset.Options{}); err != nil {
		t.Errorf("writing the page: %v", err)
	}
}
