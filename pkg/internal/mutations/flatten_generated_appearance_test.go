package mutations

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/typography/embed"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/internal/typography/truetype"
)

// flattenDoc builds a one-page document carrying the given widget and returns
// what FlattenForm needs.
func flattenDoc(t *testing.T, widget string, extra ...string) (context.Context, *document.Document, *writer.ObjAllocator) {
	t.Helper()

	objs := append([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /DA (/Helv 9 Tf 0 g) >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] /Contents 5 0 R >>",
		widget,
		"<< /Length 0 >>\nstream\n\nendstream",
	}, extra...)
	return openObjects(t, objs)
}

// openObjects opens the document whose objects, numbered from 1, are objs,
// with an allocator to write it with.
func openObjects(t *testing.T, objs []string) (context.Context, *document.Document, *writer.ObjAllocator) {
	t.Helper()

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	data := buf.Bytes()
	ctx := context.Background()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return ctx, doc, writer.NewObjAllocator(doc.HighestObjectNumber(ctx))
}

// flattenedPage returns the rewritten page and the content of every XObject the
// flatten added to it.
func flattenedPage(t *testing.T, alloc *writer.ObjAllocator) (ast.PdfDict, []string) {
	t.Helper()

	page, ok := alloc.Pending()[3].(ast.PdfDict)
	if !ok {
		t.Fatal("the page was not rewritten")
	}
	res, _ := page["Resources"].(ast.PdfDict)
	xobjs, _ := res["XObject"].(ast.PdfDict)

	var drawn []string
	for _, obj := range xobjs {
		ref, isRef := obj.(ast.PdfIndirectRef)
		if !isRef {
			continue
		}
		stream, isStream := alloc.Pending()[ref.ObjectNum].(ast.PdfStream)
		if !isStream {
			continue
		}
		raw, err := stream.Bytes(context.Background())
		if err != nil {
			t.Fatalf("reading the generated appearance: %v", err)
		}
		drawn = append(drawn, string(raw))
	}
	return page, drawn
}

// TestFlattenDrawsATextFieldWithNoAppearance pins that a field a viewer would
// draw from its value is drawn, rather than left behind.
//
// ISO 32000-1, 12.7.3.3 has a viewer build the appearance of a variable-text
// field from /V and /DA when the widget stores no /AP. Flattening removes the
// widget, so litho kept such a widget rather than lose what it showed, and
// flattening left the form in place. `set-form` produces the same shape,
// writing /V and asking for regeneration without building an /AP, so set-form
// followed by flatten-form was a no-op.
//
// # Corpus evidence
//
//   - pdfjs annotation-tx.pdf: holds a text field with a value and no /AP,
//     and flattening it left the form in place.
func TestFlattenDrawsATextFieldWithNoAppearance(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (Ada Lovelace) /Rect [10 10 130 30] >>")
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}

	page, drawn := flattenedPage(t, alloc)
	if annots, _ := page["Annots"].(ast.PdfArray); len(annots) != 0 {
		t.Errorf("the widget survived the flatten: %v", annots)
	}
	if len(drawn) != 1 {
		t.Fatalf("the flatten drew %d appearances, want 1", len(drawn))
	}
	if !strings.Contains(drawn[0], "(Ada Lovelace) Tj") {
		t.Errorf("the generated appearance does not draw the value: %q", drawn[0])
	}
	if !strings.Contains(drawn[0], "Tf") {
		t.Errorf("the generated appearance selects no font: %q", drawn[0])
	}
}

// TestFlattenMasksAPasswordField pins that the value of a password field is
// drawn as asterisks, one a character, never as the password itself (ISO
// 32000-1, Table 228).
func TestFlattenMasksAPasswordField(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /Ff 8192 /T (pin) /V <FEFF006800E9006C006C006F> /Rect [10 10 130 30] >>")
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}

	_, drawn := flattenedPage(t, alloc)
	if len(drawn) != 1 {
		t.Fatalf("the flatten drew %d appearances, want 1", len(drawn))
	}
	if strings.Contains(drawn[0], "llo") {
		t.Errorf("the generated appearance draws the password: %q", drawn[0])
	}
	if !strings.Contains(drawn[0], "(*****) Tj") {
		t.Errorf("the generated appearance does not draw one asterisk a character: %q", drawn[0])
	}
}

// TestFlattenDrawsACheckedButton pins that a checked button leaves a mark.
func TestFlattenDrawsACheckedButton(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Btn /T (agree) /V /Yes /Rect [10 10 30 30] >>")
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}

	_, drawn := flattenedPage(t, alloc)
	if len(drawn) != 1 {
		t.Fatalf("the flatten drew %d appearances, want 1", len(drawn))
	}
	// The mark is the ZapfDingbats check a check box with no /MK /CA shows.
	if !strings.Contains(drawn[0], "(4) Tj") {
		t.Errorf("the button appearance draws no check: %q", drawn[0])
	}
}

// TestFlattenDropsAnEmptyField is the control: a field holding nothing has
// nothing to draw, so no appearance is generated for it, and the widget goes
// with the form rather than outlive it as a field (see widgetDrawsNothing).
func TestFlattenDropsAnEmptyField(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [10 10 130 30] >>")
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}

	page, ok := alloc.Pending()[3].(ast.PdfDict)
	if !ok {
		t.Fatal("the page was left alone, so the empty field survived the flatten")
	}
	if annots, _ := page["Annots"].(ast.PdfArray); len(annots) != 0 {
		t.Errorf("an empty field survived the flatten: %v", annots)
	}
	if _, drawn := flattenedPage(t, alloc); len(drawn) != 0 {
		t.Errorf("the flatten drew %d appearances for a field holding nothing", len(drawn))
	}
}

// TestFlattenDropsAnOffToggleWithNoOffAppearance checks a check box and a
// radio button that are off and store an appearance for their on state
// alone, with the on state's mark as their /MK caption: they draw nothing
// while off, so they leave with the form; a pushbutton's caption is drawn
// whatever its value, so one with no appearance it can be drawn from stays
// and fails the flatten, naming the field and the caption (see
// toggleOffPaints, which holds the evidence).
func TestFlattenDropsAnOffToggleWithNoOffAppearance(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		widget string
		kept   bool
	}{
		"check box":    {"<< /Type /Annot /Subtype /Widget /FT /Btn /T (c) /AS /Off /MK << /CA (4) >> /Rect [10 10 20 20] /AP << /N << /1 6 0 R >> >> >>", false},
		"radio button": {"<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 49152 /T (r) /V /Off /AS /Off /MK << /CA (8) >> /Rect [10 10 20 20] /AP << /N << /1 6 0 R >> >> >>", false},
		"pushbutton":   {"<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 65536 /T (p) /MK << /CA (Go) >> /Rect [10 10 20 20] /AP << /N << /1 6 0 R >> >> >>", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, doc, alloc := flattenDoc(t, tc.widget,
				"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length 14 >>\nstream\n0 0 10 10 re f\nendstream")
			err := FlattenForm(ctx, alloc, doc)
			if tc.kept {
				if !errors.Is(err, ErrFlattenIncomplete) || !strings.Contains(err.Error(), `field "p": the caption or icon`) {
					t.Fatalf("FlattenForm returned %v, want ErrFlattenIncomplete naming the field and its caption", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("FlattenForm: %v", err)
			}
			page, drawn := flattenedPage(t, alloc)
			if annots, _ := page["Annots"].(ast.PdfArray); len(annots) != 0 {
				t.Errorf("an off toggle survived the flatten: %v", annots)
			}
			if len(drawn) != 0 {
				t.Errorf("the flatten drew %d appearances for an off toggle", len(drawn))
			}
		})
	}
}

// TestFlattenDrawsAnEmptyFieldsCharacteristics is the control: an empty field
// whose /MK states a background or a border colour still paints them when a
// viewer builds its appearance (ISO 32000-1, Table 189), so the flatten paints
// them into the page, the background filled and the border stroked at the
// /BS width, and the widget leaves with the form.
func TestFlattenDrawsAnEmptyFieldsCharacteristics(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [10 10 130 30] /MK << /BG [1 1 0] /BC [0] >> /BS << /W 2 >> >>")
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}
	page, drawn := flattenedPage(t, alloc)
	if annots, _ := page["Annots"].(ast.PdfArray); len(annots) != 0 {
		t.Errorf("an empty field with a background colour was kept: %v", annots)
	}
	if len(drawn) != 1 {
		t.Fatalf("the flatten drew %d appearances, want the box", len(drawn))
	}
	for _, want := range []string{"1 1 0 rg 0 0 m 120 0 l 120 20 l 0 20 l h f", "0 G 2 w", "1 1 m 119 1 l 119 19 l 1 19 l h S"} {
		if !strings.Contains(drawn[0], want) {
			t.Errorf("the appearance %q does not paint %q", drawn[0], want)
		}
	}
}

// TestFlattenPrefersAStoredAppearance is the control: a widget that already
// carries an /AP is drawn from it, not from a freshly generated one.
func TestFlattenPrefersAStoredAppearance(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (ignored) /Rect [10 10 130 30] /AP << /N 6 0 R >> >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 120 20] /Length 26 >>\nstream\n1 0 0 RG 0 0 10 10 re S\nendstream")
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}

	_, drawn := flattenedPage(t, alloc)
	for _, d := range drawn {
		if strings.Contains(d, "(ignored) Tj") {
			t.Errorf("the stored appearance was replaced by a generated one: %q", d)
		}
	}
}

// TestParseDefaultAppearance covers the /DA forms ISO 32000-1, 12.7.3.3 allows.
func TestParseDefaultAppearance(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		da     string
		font   string
		size   float64
		colour string
	}{
		{"/Helv 9 Tf 0 g", "Helv", 9, "0 g"},
		{"/Helv 0 Tf 0 g", "Helv", 0, "0 g"},
		{"0 0 1 rg /F1 11 Tf", "F1", 11, "0 0 1 rg"},
		{"/F2 8 Tf 0 0 0 1 k", "F2", 8, "0 0 0 1 k"},
		{"/Helv#20Bold 9 Tf 0 g", "Helv Bold", 9, "0 g"},
		{"/F#231 9 Tf 0 g", "F#1", 9, "0 g"},
		{"//Helvetica 12 Tf 0 g", "Helvetica", 12, "0 g"},
		{"", "", 0, ""},
	} {
		font, size, colour := parseDefaultAppearance(tc.da)
		if font != tc.font || size != tc.size || colour != tc.colour {
			t.Errorf("parseDefaultAppearance(%q) = (%q, %v, %q), want (%q, %v, %q)",
				tc.da, font, size, colour, tc.font, tc.size, tc.colour)
		}
	}
}

// TestTextFieldAppearanceSpellsTheFontName pins that the generated appearance
// selects the /DR font its /DA names when that name needs escaping.
//
// A /DA is content-stream syntax (ISO 32000-1, 12.7.3.3), so "/Helv#20Bold"
// names the /DR key "Helv Bold" (ISO 32000-1, 7.3.5). The name used to be kept
// as spelled, which matched no /DR key and fell back to Helvetica, and once
// decoded it has to be escaped again on the way out: written raw, "/Helv Bold
// 9 Tf" gives Tf the operands Bold and 9 and selects no font.
func TestTextFieldAppearanceSpellsTheFontName(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (Ada) /Rect [10 10 130 30] >>")
	font := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type1"), "BaseFont": ast.PdfName("Helvetica-Bold")}
	catalog := ast.PdfDict{"AcroForm": ast.PdfDict{"DR": ast.PdfDict{"Font": ast.PdfDict{"Helv Bold": font}}}}
	annot := ast.PdfDict{"DA": ast.PdfString("/Helv#20Bold 9 Tf 0 g")}

	stream, ok, err := textFieldAppearance(ctx, doc, alloc, catalog, annot, nil, newTextFonts(nil), widgetBox{}, "Ada", 120, 20)
	if err != nil || !ok {
		t.Fatal("no appearance was generated")
	}
	raw, err := stream.Bytes(ctx)
	if err != nil {
		t.Fatalf("reading the appearance: %v", err)
	}
	ops, err := content.ParseStreamData(ctx, raw)
	if err != nil {
		t.Fatalf("parsing the appearance %q: %v", raw, err)
	}
	var tf []ast.PdfObject
	for _, op := range ops {
		if op.Operator == "Tf" {
			tf = op.Operands
		}
	}
	if len(tf) != 2 || tf[0] != ast.PdfName("Helv Bold") {
		t.Fatalf("the appearance %q selects the font with %v, want [/Helv#20Bold 9]", raw, tf)
	}
	res, _ := stream.Dict["Resources"].(ast.PdfDict)
	fonts, _ := res["Font"].(ast.PdfDict)
	if got, _ := fonts["Helv Bold"].(ast.PdfDict); got["BaseFont"] != ast.PdfName("Helvetica-Bold") {
		t.Errorf("the appearance resources map Helv Bold to %v, want the /DR font", fonts["Helv Bold"])
	}
}

// TestTextFieldAppearanceRefusesANullFontName pins the one font name no
// spelling carries: ISO 32000-1, 7.3.5 excludes NUL from every name, so the
// value is refused rather than drawn through a name the writer refuses.
func TestTextFieldAppearanceRefusesANullFontName(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (Ada) /Rect [10 10 130 30] >>")
	font := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type1"), "BaseFont": ast.PdfName("Helvetica")}
	catalog := ast.PdfDict{"AcroForm": ast.PdfDict{"DR": ast.PdfDict{"Font": ast.PdfDict{"F\x001": font}}}}
	annot := ast.PdfDict{"DA": ast.PdfString("/F#001 9 Tf 0 g")}

	if _, ok, err := textFieldAppearance(ctx, doc, alloc, catalog, annot, nil, newTextFonts(nil), widgetBox{}, "Ada", 120, 20); ok || err == nil {
		t.Error("an appearance was generated through a font name holding NUL")
	}
}

// TestEscapePdfString pins that a value cannot break out of the literal string
// it is drawn from (ISO 32000-1, 7.3.4.2).
func TestEscapePdfString(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ in, want string }{
		{"plain", "(plain)"},
		{"a(b)c", `(a\(b\)c)`},
		{`back\slash`, `(back\\slash)`},
		{"two\nlines", "(two lines)"},
	} {
		if got := escapePdfString([]byte(tc.in)); got != tc.want {
			t.Errorf("escapePdfString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestFlattenRefusesAValueNoFontCovers pins that a value the form's font
// cannot express, with no other font offered, fails the flatten rather than
// leaving the widget behind or drawing mojibake.
//
// The generated appearance draws through a WinAnsi-encoded font (ISO 32000-1,
// Annex D.2), which covers Latin text and nothing else. Writing the value's
// UTF-8 bytes anyway would reach a viewer decoded one byte per character, so a
// Cyrillic value would be drawn as mojibake. Keeping the widget preserved the
// value, but left a form field in a document the flatten promised had none,
// and the widget outlived the form that gave it meaning.
//
// # Corpus evidence
//
//   - pdfjs issue12963.pdf: carries the Cyrillic value "СУВОРОВ", which would
//     have been drawn as mojibake.
func TestFlattenRefusesAValueNoFontCovers(t *testing.T) {
	t.Parallel()
	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (СУВОРОВ) /Rect [10 10 130 30] >>")
	err := FlattenForm(ctx, alloc, doc)
	if !errors.Is(err, ErrFlattenIncomplete) || !errors.Is(err, ErrNoFontCovers) {
		t.Fatalf("FlattenForm returned %v, want ErrFlattenIncomplete wrapping ErrNoFontCovers", err)
	}
	for _, want := range []string{`"name"`, `'С'`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error %q does not name %s", err, want)
		}
	}
}

// cyrillicGlyphs returns one glyph per distinct letter of "СУВОРОВ".
func cyrillicGlyphs() []fontbuild.Glyph {
	var glyphs []fontbuild.Glyph
	seen := map[rune]bool{}
	for _, r := range "СУВОРОВ" {
		if seen[r] {
			continue
		}
		seen[r] = true
		glyphs = append(glyphs, fontbuild.Glyph{Name: fmt.Sprintf("uni%04X", r), Unicode: r, Advance: 600})
	}
	return glyphs
}

// cyrillicTrueType builds a TrueType program whose glyphs cover the Cyrillic
// letters of "СУВОРОВ" and nothing Latin.
func cyrillicTrueType() []byte {
	return fontbuild.TrueType{PostScriptName: "TestSans", Family: "Test Sans", Subfamily: "Regular", Glyphs: cyrillicGlyphs(), NotdefAdvance: 500}.Build()
}

// offering returns a [TextFontSource] offering programs in that order.
func offering(programs ...[]byte) TextFontSource {
	return func(context.Context, TextFontRequest) ([]TextFontCandidate, error) {
		out := make([]TextFontCandidate, len(programs))
		for i, p := range programs {
			out[i] = func(context.Context) ([]byte, error) { return p, nil }
		}
		return out, nil
	}
}

// TestFlattenDrawsAValueWithAnOfferedFont pins the other way out: a program
// offered for the text draws it, embedded as an Identity-H Type0 font whose
// codes are glyph IDs, subset to the glyphs the value uses, with a ToUnicode
// CMap, so the value shows and extracts. A program that does not cover the
// text gives way to one that does.
func TestFlattenDrawsAValueWithAnOfferedFont(t *testing.T) {
	t.Parallel()
	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (СУВОРОВ) /Rect [10 10 130 30] >>")
	latin := fontbuild.TrueType{
		PostScriptName: "LatinOnly", Family: "Latin Only", Subfamily: "Regular",
		Glyphs: []fontbuild.Glyph{{Name: "A", Unicode: 'A', Advance: 600}}, NotdefAdvance: 500,
	}.Build()
	if err := FlattenFormWith(ctx, alloc, doc, FlattenOptions{Fonts: offering(latin, cyrillicTrueType())}); err != nil {
		t.Fatalf("FlattenFormWith: %v", err)
	}
	page, drawn := flattenedPage(t, alloc)
	if annots, _ := page["Annots"].(ast.PdfArray); len(annots) != 0 {
		t.Errorf("the widget was kept: %v", annots)
	}
	if len(drawn) != 1 {
		t.Fatalf("the flatten drew %d appearances, want 1", len(drawn))
	}
	// Five distinct letters, GIDs 1 to 5 in first-use order: С У В О Р, the
	// repeated О and В mapped back to their glyphs.
	if want := "<0001000200030004000500040003> Tj"; !strings.Contains(drawn[0], want) {
		t.Errorf("the value was not drawn as glyph IDs: %q", drawn[0])
	}
	font := embeddedType0(t, alloc)
	if font["Encoding"] != ast.PdfName("Identity-H") {
		t.Errorf("the font's encoding is %v, want Identity-H", font["Encoding"])
	}
	base, _ := font["BaseFont"].(ast.PdfName)
	if !strings.HasSuffix(string(base), "+TestSans") || len(base) != len("ABCDEF+TestSans") {
		t.Errorf("the font is %q, want a subset of TestSans with a six-letter tag", base)
	}
	if _, ok := font["ToUnicode"].(ast.PdfIndirectRef); !ok {
		t.Error("the font carries no ToUnicode CMap")
	}
	desc := descendantOf(t, alloc, font)
	if desc["Subtype"] != ast.PdfName("CIDFontType2") {
		t.Errorf("the descendant is %v, want a CIDFontType2", desc)
	}
	// Five codes, each mapped to a glyph of the renumbered subset: .notdef
	// then the five letters, in the order the subset numbers them.
	ref, _ := desc["CIDToGIDMap"].(ast.PdfIndirectRef)
	cidToGID, ok := alloc.Pending()[ref.ObjectNum].(ast.PdfStream)
	if !ok {
		t.Fatalf("CIDToGIDMap is %v, want a stream", desc["CIDToGIDMap"])
	}
	if mapping := inflated(t, cidToGID); len(mapping) != 12 || mapping[3] != 1 || mapping[11] != 5 {
		t.Errorf("the CIDToGIDMap holds %x, want codes 1 to 5 mapped to glyphs 1 to 5", mapping)
	}
	fd := flattenPendingDict(t, alloc, desc["FontDescriptor"])
	if _, ok := fd["FontFile2"]; !ok {
		t.Error("the descriptor embeds no FontFile2")
	}
}

// TestFlattenDrawsAValueWithAnOpenTypeCFFFont pins the CFF path: an OpenType
// program with CFF outlines is embedded as a CIDFontType0 over its CFF table
// (ISO 32000-1, 9.9, Table 126), its codes the glyph IDs a name-keyed program
// takes as CIDs (9.7.4.2).
func TestFlattenDrawsAValueWithAnOpenTypeCFFFont(t *testing.T) {
	t.Parallel()
	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (СУВОРОВ) /Rect [10 10 130 30] >>")
	if err := FlattenFormWith(ctx, alloc, doc, FlattenOptions{Fonts: offering(cyrillicOpenTypeCFF())}); err != nil {
		t.Fatalf("FlattenFormWith: %v", err)
	}
	_, drawn := flattenedPage(t, alloc)
	if len(drawn) != 1 || !strings.Contains(drawn[0], "<0001000200030004000500040003> Tj") {
		t.Fatalf("the value was not drawn as glyph IDs: %v", drawn)
	}
	font := embeddedType0(t, alloc)
	desc := descendantOf(t, alloc, font)
	if desc["Subtype"] != ast.PdfName("CIDFontType0") {
		t.Errorf("the descendant is a %v, want CIDFontType0", desc["Subtype"])
	}
	fd := flattenPendingDict(t, alloc, desc["FontDescriptor"])
	ref, _ := fd["FontFile3"].(ast.PdfIndirectRef)
	ff, ok := alloc.Pending()[ref.ObjectNum].(ast.PdfStream)
	if !ok || ff.Dict["Subtype"] != ast.PdfName("CIDFontType0C") {
		t.Fatalf("the descriptor embeds no CIDFontType0C FontFile3: %v", fd["FontFile3"])
	}
	if program := inflated(t, ff); len(program) < 4 || program[0] != 1 {
		t.Errorf("the FontFile3 holds no CFF program: %x", program)
	}
}

// inflated returns the bytes of stream, which the flatten writes under
// FlateDecode.
func inflated(t *testing.T, stream ast.PdfStream) []byte {
	t.Helper()
	if stream.Dict["Filter"] != ast.PdfName("FlateDecode") {
		t.Fatalf("the stream is filtered by %v, want FlateDecode", stream.Dict["Filter"])
	}
	raw, err := stream.Bytes(context.Background())
	if err != nil {
		t.Fatalf("reading the stream: %v", err)
	}
	r, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("inflating the stream: %v", err)
	}
	defer r.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("inflating the stream: %v", err)
	}
	return out
}

// cyrillicOpenTypeCFF wraps the CFF twin of [cyrillicTrueType] in an OpenType
// program: the TrueType's tables but glyf and loca, with the CFF table in
// their place (OpenType specification, CFF table).
func cyrillicOpenTypeCFF() []byte {
	glyphs := cyrillicGlyphs()
	ttf := fontbuild.TrueType{PostScriptName: "TestSerif", Family: "Test Serif", Subfamily: "Regular", Glyphs: glyphs, NotdefAdvance: 500}.Build()
	cffData := fontbuild.CFF{FontName: "TestSerif", Glyphs: glyphs, NotdefAdvance: 500}.Build()
	records, err := truetype.ParseTableDirectory(ttf)
	if err != nil {
		panic(err)
	}
	tables := map[string][]byte{"CFF ": cffData}
	for _, rec := range records {
		if rec.Tag == "glyf" || rec.Tag == "loca" {
			continue
		}
		data, err := truetype.TableData(ttf, records, rec.Tag)
		if err != nil {
			panic(err)
		}
		tables[rec.Tag] = data
	}
	tags := make([]string, 0, len(tables))
	for tag := range tables {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	var out, body bytes.Buffer
	out.WriteString("OTTO")
	_ = binary.Write(&out, binary.BigEndian, uint16(len(tags))) //nolint:gosec // a handful of tables
	_ = binary.Write(&out, binary.BigEndian, [3]uint16{0, 0, 0})
	offset := 12 + 16*len(tags)
	for _, tag := range tags {
		data := tables[tag]
		out.WriteString(tag)
		_ = binary.Write(&out, binary.BigEndian, uint32(0))
		_ = binary.Write(&out, binary.BigEndian, uint32(offset+body.Len())) //nolint:gosec // a test program of a few hundred bytes
		_ = binary.Write(&out, binary.BigEndian, uint32(len(data)))         //nolint:gosec // a test program of a few hundred bytes
		body.Write(data)
		for body.Len()%4 != 0 {
			body.WriteByte(0)
		}
	}
	out.Write(body.Bytes())
	return out.Bytes()
}

// embeddedType0 returns the one Type0 font pending in alloc.
func embeddedType0(t *testing.T, alloc *writer.ObjAllocator) ast.PdfDict {
	t.Helper()
	for _, obj := range alloc.Pending() {
		if dict, ok := obj.(ast.PdfDict); ok && dict["Subtype"] == ast.PdfName("Type0") {
			return dict
		}
	}
	t.Fatal("no Type0 font was allocated")
	return nil
}

// descendantOf returns the descendant CIDFont of a Type0 font.
func descendantOf(t *testing.T, alloc *writer.ObjAllocator, font ast.PdfDict) ast.PdfDict {
	t.Helper()
	desc, _ := font["DescendantFonts"].(ast.PdfArray)
	if len(desc) != 1 {
		t.Fatalf("the Type0 font has %d descendants, want 1", len(desc))
	}
	return flattenPendingDict(t, alloc, desc[0])
}

// flattenPendingDict returns the dictionary ref names in alloc.
func flattenPendingDict(t *testing.T, alloc *writer.ObjAllocator, ref ast.PdfObject) ast.PdfDict {
	t.Helper()
	r, _ := ref.(ast.PdfIndirectRef)
	dict, ok := alloc.Pending()[r.ObjectNum].(ast.PdfDict)
	if !ok {
		t.Fatalf("%v is not a pending dictionary", ref)
	}
	return dict
}

// TestFlattenDrawsAccentedLatinCorrectly pins that a value WinAnsi does cover
// is written in that encoding rather than as raw UTF-8.
func TestFlattenDrawsAccentedLatinCorrectly(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (Café) /Rect [10 10 130 30] >>")
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}

	_, drawn := flattenedPage(t, alloc)
	if len(drawn) != 1 {
		t.Fatalf("the flatten drew %d appearances, want 1", len(drawn))
	}
	// The accented character is one byte in WinAnsi (0xE9) and two in UTF-8
	// (0xC3 0xA9). Build both explicitly: an escape written in the source would
	// be at the mercy of whatever wrote the source.
	winAnsi := string([]byte{'(', 'C', 'a', 'f', 0xE9, ')'})
	utf8Bytes := string([]byte{0xC3, 0xA9})
	if !strings.Contains(drawn[0], winAnsi) {
		t.Errorf("the value was not written in WinAnsi: %q", drawn[0])
	}
	if strings.Contains(drawn[0], utf8Bytes) {
		t.Errorf("the value reached the stream as raw UTF-8: %q", drawn[0])
	}
}

// TestWinAnsiEncode covers the encoder the appearance depends on.
func TestWinAnsiEncode(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		in   string
		want []byte
		ok   bool
	}{
		{"plain", []byte("plain"), true},
		{"Café", []byte{'C', 'a', 'f', 0xE9}, true},
		{"€uro", []byte{0x80, 'u', 'r', 'o'}, true},
		{"СУВОРОВ", nil, false},
		{"日本語", nil, false},
	} {
		got, ok := winAnsiEncode(tc.in)
		if ok != tc.ok {
			t.Errorf("winAnsiEncode(%q) ok = %v, want %v", tc.in, ok, tc.ok)
			continue
		}
		if ok && string(got) != string(tc.want) {
			t.Errorf("winAnsiEncode(%q) = % x, want % x", tc.in, got, tc.want)
		}
	}
}

// TestFlattenDrawsAGlyphTwoCharactersShare pins that a character whose glyph
// another character shares is covered, and that the ToUnicode CMap names the
// character the value held. Noto Sans CJK draws U+2F47 KANGXI RADICAL SUN and
// U+65E5 CJK UNIFIED IDEOGRAPH-65E5 with one glyph: with the coverage read
// from an inverted glyph to code point map, which keeps the radical alone, a
// value holding 日 was refused by every face of the family.
func TestFlattenDrawsAGlyphTwoCharactersShare(t *testing.T) {
	t.Parallel()
	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V <FEFF65E5672C> /Rect [10 10 130 30] >>")
	program := fontbuild.TrueType{
		PostScriptName: "TestCJK", Family: "Test CJK", Subfamily: "Regular",
		Glyphs: []fontbuild.Glyph{
			{Name: "uni65E5", Unicode: 0x65E5, Advance: 1000},
			{Name: "uni672C", Unicode: 0x672C, Advance: 1000},
		}, NotdefAdvance: 500,
	}.Build()
	windows := truetype.CmapSubtable{PlatformID: 3, EncodingID: 1}
	program, err := truetype.RewriteCmap(ctx, program, []truetype.CmapAlias{
		{Target: windows, From: windows, Codes: map[uint32]uint16{0x2F47: 1, 0x65E5: 1, 0x672C: 2}},
	})
	if err != nil {
		t.Fatalf("RewriteCmap: %v", err)
	}
	font, err := embed.Load(t.Context(), program)
	if err != nil {
		t.Fatalf("embed.Load: %v", err)
	}
	if missing := font.Uncovered("日本⽇"); len(missing) != 0 {
		t.Fatalf("the program lacks %q, want every character covered", string(missing))
	}
	if err := FlattenFormWith(ctx, alloc, doc, FlattenOptions{Fonts: offering(program)}); err != nil {
		t.Fatalf("FlattenFormWith: %v", err)
	}
	_, drawn := flattenedPage(t, alloc)
	if len(drawn) != 1 || !strings.Contains(drawn[0], "<00010002> Tj") {
		t.Errorf("the value was drawn as %q, want codes 1 and 2", drawn)
	}
	ref, _ := embeddedType0(t, alloc)["ToUnicode"].(ast.PdfIndirectRef)
	cmap, ok := alloc.Pending()[ref.ObjectNum].(ast.PdfStream)
	if !ok {
		t.Fatal("the font carries no ToUnicode stream")
	}
	raw, err := cmap.Bytes(ctx)
	if err != nil {
		t.Fatalf("reading the ToUnicode CMap: %v", err)
	}
	if !strings.Contains(string(raw), "<0001> <65E5>") || strings.Contains(string(raw), "<2F47>") {
		t.Errorf("the ToUnicode CMap holds %q, want code 1 named U+65E5, the character the value held, not the radical", raw)
	}
}

// TestFlattenTurnsTheValueOfATurnedWidget pins that a widget turned by its /MK
// /R (ISO 32000-1, Table 189) has its value laid out in the box of /Rect's
// sides swapped, and that the form's /Matrix turns that box back onto /Rect:
// a value laid out in /Rect as it stands ran across the widget and was cut.
func TestFlattenTurnsTheValueOfATurnedWidget(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		r      int
		bbox   [4]float64
		matrix [6]float64
	}{
		{90, [4]float64{0, 0, 120, 20}, [6]float64{0, 1, -1, 0, 20, 0}},
		{180, [4]float64{0, 0, 20, 120}, [6]float64{-1, 0, 0, -1, 20, 120}},
		{-90, [4]float64{0, 0, 120, 20}, [6]float64{0, -1, 1, 0, 0, 120}},
	} {
		ctx, doc, alloc := flattenDoc(t, fmt.Sprintf(
			"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (Ada) /MK << /R %d >> /Rect [10 10 30 130] >>", tc.r))
		if err := FlattenForm(ctx, alloc, doc); err != nil {
			t.Fatalf("FlattenForm: %v", err)
		}
		page, _ := flattenedPage(t, alloc)
		res, _ := page["Resources"].(ast.PdfDict)
		xobjs, _ := res["XObject"].(ast.PdfDict)
		var ap ast.PdfStream
		for _, obj := range xobjs {
			if ref, ok := obj.(ast.PdfIndirectRef); ok {
				ap, _ = alloc.Pending()[ref.ObjectNum].(ast.PdfStream)
			}
		}
		if ap.Dict == nil {
			t.Fatalf("/R %d: the flatten drew no appearance", tc.r)
		}
		var bbox [4]float64
		for i, v := range ap.Dict["BBox"].(ast.PdfArray) {
			bbox[i] = document.Float(v)
		}
		var matrix [6]float64
		m, _ := ap.Dict["Matrix"].(ast.PdfArray)
		for i, v := range m {
			matrix[i] = document.Float(v)
		}
		if bbox != tc.bbox || matrix != tc.matrix {
			t.Errorf("/R %d: /BBox %v /Matrix %v, want %v and %v", tc.r, bbox, matrix, tc.bbox, tc.matrix)
		}
	}
}

// TestFlattenDrawsEachButtonInTheStateItShows pins that a button widget is
// drawn in the state its /AS selects (ISO 32000-1, 12.7.4.2.3): a check box
// whose field's /V names the state of another widget of the field, Off itself
// and with no Off appearance, draws nothing and goes with the form, rather
// than drawing a tick.
func TestFlattenDrawsEachButtonInTheStateItShows(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /Parent 6 0 R /AS /Off /AP << /N << /A 7 0 R >> >> /Rect [10 10 30 30] >>",
		"<< /FT /Btn /T (pick) /V /B /Kids [4 0 R] >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Length 18 >>\nstream\n0 g 5 5 10 10 re f\nendstream",
	)
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}

	page, drawn := flattenedPage(t, alloc)
	if len(drawn) != 0 {
		t.Errorf("the flatten drew a box that is off: %q", drawn)
	}
	if annots, _ := page["Annots"].(ast.PdfArray); len(annots) != 0 {
		t.Errorf("the widget survived the flatten: %v", annots)
	}
}

// TestFlattenKeepsAPrecedingAnnotationBeneathTheField pins the z-order of a
// flatten: an annotation /Annots lists before a field it overlaps was drawn
// beneath the field, so its appearance is drawn into the page before the
// field's, and the annotation stays with an appearance that paints nothing.
// One the field does not overlap is left as it is.
func TestFlattenKeepsAPrecedingAnnotationBeneathTheField(t *testing.T) {
	t.Parallel()

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [5 0 R] /DA (/Helv 9 Tf 0 g) >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R 5 0 R 7 0 R] /Contents 8 0 R >>",
		"<< /Type /Annot /Subtype /Square /Rect [0 0 100 100] /Contents (note) /AP << /N 6 0 R >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /V (Ada) /Rect [10 10 90 30] >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 100 100] /Length 18 >>\nstream\n0 0 1 rg 0 0 100 100 re f\nendstream",
		"<< /Type /Annot /Subtype /Square /Rect [150 150 190 190] /AP << /N 6 0 R >> >>",
		"<< /Length 0 >>\nstream\n\nendstream",
	}
	ctx, doc, alloc := openObjects(t, objs)
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}

	page, ok := alloc.Pending()[3].(ast.PdfDict)
	if !ok {
		t.Fatal("the page was not rewritten")
	}
	annots, _ := page["Annots"].(ast.PdfArray)
	if len(annots) != 2 || annots[0] != (ast.PdfIndirectRef{ObjectNum: 4}) || annots[1] != (ast.PdfIndirectRef{ObjectNum: 7}) {
		t.Fatalf("/Annots = %v, want both squares kept", annots)
	}
	square, ok := alloc.Pending()[4].(ast.PdfDict)
	if !ok {
		t.Fatal("the covering square was not rewritten")
	}
	if ap, _ := square["AP"].(ast.PdfDict); ap == nil || ap["N"] == (ast.PdfIndirectRef{ObjectNum: 6}) || square["Contents"] == nil {
		t.Errorf("the covering square kept its appearance or lost its text: %v", square)
	}
	if _, rewritten := alloc.Pending()[7]; rewritten {
		t.Error("the square the field does not overlap was rewritten")
	}
	var content string
	for _, obj := range alloc.Pending() {
		if s, ok := obj.(ast.PdfStream); ok {
			if b, err := s.Bytes(ctx); err == nil && strings.Contains(string(b), "/FlatAP") {
				content = string(b)
			}
		}
	}
	under, over := strings.Index(content, "/FlatAnnot"), strings.Index(content, "/FlatAP")
	if under < 0 || over < 0 || under > over {
		t.Errorf("the page draws %q, want the square drawn before the field", content)
	}
}

// TestFlattenRegeneratesAStaleAppearance pins that, in a form that asks
// viewers to build appearances, a text field's stored appearance that does
// not show the field's value is drawn anew from the value: an empty field's
// leaves nothing, and a stale value's is replaced by the value. A button's
// stored state appearance stays.
func TestFlattenRegeneratesAStaleAppearance(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := openObjects(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R 7 0 R] /NeedAppearances true /DA (/Helv 9 Tf 0 g) >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R 5 0 R 7 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (empty) /Rect [10 10 90 30] /AP << /N 6 0 R >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (stale) /V (new) /Rect [10 40 90 60] /AP << /N 8 0 R >> >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 80 20] /Length 20 >>\nstream\n0 g 0 0 80 20 re f\nendstream",
		"<< /Type /Annot /Subtype /Widget /FT /Btn /T (box) /V /Yes /AS /Yes /Rect [10 70 30 90] /AP << /N << /Yes 6 0 R /Off 6 0 R >> >> >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 80 20] /Resources << /Font << /Helv << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> /Length 33 >>\nstream\nBT /Helv 9 Tf 2 6 Td (old) Tj ET\nendstream",
	})
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}
	_, drawn := flattenedPage(t, alloc)
	all := strings.Join(drawn, "\n")
	if len(drawn) != 2 || !strings.Contains(all, "(new) Tj") || strings.Contains(all, "(old) Tj") || !strings.Contains(all, "0 0 80 20 re f") {
		t.Errorf("the flatten drew %q, want the box's state and the value new in place of old", drawn)
	}
}
