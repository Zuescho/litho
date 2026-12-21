package mutations

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestSetFormFieldPassesOverACompositeFont pins that a value is not shown
// through a Type0 font the field's /DA names: the appearance writes the value
// as WinAnsiEncoding bytes, which the font's CMap would read as codes of its
// own (ISO 32000-1, 9.7.6), two bytes a code under UniJIS-UTF16-H.
func TestSetFormFieldPassesOverACompositeFont(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := setFormDoc(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /DR << /Font << /MSGothic 5 0 R >> >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /DA (/MSGothic 9 Tf 0 g) /Rect [10 10 130 30] >>",
		"<< /Type /Font /Subtype /Type0 /BaseFont /MSGothic /Encoding /UniJIS-UTF16-H /DescendantFonts [6 0 R] >>",
		"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /MSGothic /CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 6 >> /DW 1000 >>",
	})
	if err := SetFormField(ctx, alloc, doc, "name", "Ada", FieldOptions{}); err != nil {
		t.Fatalf("SetFormField: %v", err)
	}

	widget, ok := alloc.Pending()[4].(ast.PdfDict)
	if !ok {
		t.Fatal("the widget was not rewritten")
	}
	ap, _ := widget["AP"].(ast.PdfDict)
	ref, ok := ap["N"].(ast.PdfIndirectRef)
	if !ok {
		t.Fatalf("the widget has no normal appearance: %v", widget["AP"])
	}
	stream, ok := alloc.Pending()[ref.ObjectNum].(ast.PdfStream)
	if !ok {
		t.Fatal("the appearance was not written")
	}
	raw, err := stream.Bytes(ctx)
	if err != nil {
		t.Fatalf("reading the appearance: %v", err)
	}
	body := string(raw)
	if strings.Contains(body, "/MSGothic") {
		t.Errorf("the appearance shows WinAnsiEncoding bytes through the Type0 font: %q", body)
	}
	if !strings.Contains(body, "(Ada) Tj") {
		t.Errorf("the appearance does not draw the value: %q", body)
	}
}
