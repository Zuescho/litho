package pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// annotationTransparencyPDF draws a line of text under a Highlight whose
// appearance paints yellow in the Multiply blend mode, and a blue square under
// a Square annotation whose appearance fills and strokes black under a
// constant alpha of 0, which paints nothing (ISO 32000-1, 11.3.7.2), as the
// page itself does over its corner. signed adds a signed signature field.
func annotationTransparencyPDF(signed bool) []byte {
	catalog, annots := "<< /Type /Catalog /Pages 2 0 R >>", "[6 0 R 8 0 R]"
	if signed {
		catalog = "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [11 0 R] /SigFlags 3 >> >>"
		annots = "[6 0 R 8 0 R 11 0 R]"
	}
	return pdfA1HeaderedPDF([]string{
		catalog,
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 400] /Contents 4 0 R" +
			" /Resources << /Font << /F1 5 0 R >> /ExtGState << /Z << /ca 0 >> >> >> /Annots " + annots + " >>",
		colorStream("", "BT /F1 24 Tf 40 340 Td (Highlighted text) Tj ET 0 0 1 rg 200 100 100 100 re f"+
			" q /Z gs 0 0 0 rg 0 0 50 50 re f Q"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Annot /Subtype /Highlight /Rect [36 330 250 370] /F 4 /C [1 1 0]" +
			" /QuadPoints [36 370 250 370 36 330 250 330] /Contents (look) /AP << /N 7 0 R >> >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [36 330 250 370] /Resources << /ExtGState << /G << /BM /Multiply >> >> >>",
			"/G gs 1 1 0 rg 36 330 214 40 re f"),
		"<< /Type /Annot /Subtype /Square /Rect [190 90 310 210] /F 4 /AP << /N 9 0 R >> >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [190 90 310 210] /Resources << /ExtGState << /Z << /ca 0 /CA 0 >> >> >>",
			"/Z gs 0 0 0 rg 0 0 0 RG 6 w 190 90 120 120 re B"),
		"<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 100 200 300] /Contents <30820001> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Sig /T (signed) /V 10 0 R /Rect [0 0 0 0] /F 132 /P 3 0 R >>",
	})
}

// pdfA1HeaderedPDF assembles a classic-xref PDF from objs, numbered from 1,
// object 1 the catalog, whose file structure PDF/A-1 accepts as it is
// (ISO 19005-1, 6.1.2 and 6.1.3): a remediation then has no reason of its own
// to rewrite it.
func pdfA1HeaderedPDF(objs []string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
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
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R /ID [<0123456789abcdef0123456789abcdef> <0123456789abcdef0123456789abcdef>] >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// TestRemediatePDFA1DrawsTransparentAnnotationsAsTheyShow pins that a PDF/A-1b
// remediation draws the annotations painting with transparency into the page
// and flattens them with it, rather than setting their transparency opaque:
// the Square painting at a constant alpha of 0 stays invisible, where opaque
// it covered the blue square black, and the Multiply highlight keeps the text
// it marks legible, where opaque it covered it yellow.
//
// The measure: rendered at 72 dpi, no pixel of the Square's box differs from
// the source at all, and the pixels of the whole page that do
// stay under 1 %, the antialiased edges of the 300 dpi composite of the
// highlight; the text is still extracted, and the highlighted box still holds
// as many dark pixels, the glyphs, as in the source.
func TestRemediatePDFA1DrawsTransparentAnnotationsAsTheyShow(t *testing.T) {
	t.Parallel()
	takeHeavySlot(t)
	ctx := context.Background()
	in := annotationTransparencyPDF(false)
	if clause64(t, in) == 0 {
		t.Fatal("the source shows no transparency to PDF/A-1b: the check cannot see it")
	}
	src := openColorPDF(t, in)
	w := NewWriter(src)
	t.Cleanup(func() { _ = w.Close() })
	report, err := w.RemediatePDFA(ctx, models.PDFA1b)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if !slicesContainPrefix(report.Fixed, "drew 2 annotation(s) painting with transparency") {
		t.Errorf("Fixed = %q, want the two annotations drawn into the page", report.Fixed)
	}
	if !slicesContainPrefix(report.Fixed, "left out 2 painting operation(s) under a constant alpha of 0") {
		t.Errorf("Fixed = %q, want the invisible fills of the page and the Square left out", report.Fixed)
	}
	var buf bytes.Buffer
	if err := w.WriteTo(ctx, &buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if n := clause64(t, buf.Bytes()); n != 0 {
		t.Errorf("the output fails ISO 19005-1, 6.4 %d times", n)
	}
	out := openColorPDF(t, buf.Bytes())
	before, after := renderRGBA(t, src, 72), renderRGBA(t, out, 72)
	if d := pixelsApart(before, after, 8); d > 0.01 {
		t.Errorf("%.2f%% of the pixels differ", 100*d)
	}
	// The Square's box, 190 to 310 points, is rows 190 to 310 from the top
	// of the 400-point page at 72 dpi.
	for y := 190; y < 310; y++ {
		for x := 190; x < 310; x++ {
			r1, g1, b1, _ := before.At(x, y).RGBA()
			r2, g2, b2, _ := after.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 {
				t.Fatalf("pixel (%d, %d) under the alpha-0 Square differs: %v, was %v", x, y, after.At(x, y), before.At(x, y))
			}
		}
	}
	if dark(after, 36, 30, 250, 70) < dark(before, 36, 30, 250, 70)*9/10 {
		t.Errorf("the highlighted text lost its glyphs: %d dark pixels, %d in the source", dark(after, 36, 30, 250, 70), dark(before, 36, 30, 250, 70))
	}
	text, err := out.ExtractText(ctx, 1)
	if err != nil || !strings.Contains(text, "Highlighted text") {
		t.Errorf("ExtractText = %q, %v; want the highlighted text", text, err)
	}
	annots, err := out.ExtractAnnotations(ctx, 1)
	if err != nil || len(annots) != 2 {
		t.Errorf("ExtractAnnotations = %d, %v; want both annotations kept", len(annots), err)
	}
}

// TestRemediatePDFA1DrawsTransparentAnnotationsOfASignedDocument pins that
// the drawing, and the paint left out, keep a signed document's write
// incremental, as the remediation writes one: the output is written without
// [WithSignatureRemoval], its signature kept.
func TestRemediatePDFA1DrawsTransparentAnnotationsOfASignedDocument(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	in := annotationTransparencyPDF(true)
	w := NewWriter(openColorPDF(t, in))
	t.Cleanup(func() { _ = w.Close() })
	report, err := w.RemediatePDFA(ctx, models.PDFA1b)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if !slicesContainPrefix(report.Fixed, "drew 2 annotation(s) painting with transparency") {
		t.Errorf("Fixed = %q, want the two annotations drawn into the page", report.Fixed)
	}
	var buf bytes.Buffer
	if err := w.WriteTo(ctx, &buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if !bytes.HasPrefix(buf.Bytes(), in) {
		t.Error("the output does not append to the signed input")
	}
}

// TestRemediatePDFA1DrawsNoAnnotationUnderAWidget pins that the drawing keeps
// the order a viewer stacks annotations in: a Square at a constant alpha of
// 0.5 most of whose box a text field's widget, which stays an annotation,
// covers would go under the widget drawn into the page, so it stays an
// annotation too, while one clear of the widget is drawn.
func TestRemediatePDFA1DrawsNoAnnotationUnderAWidget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src := openColorPDF(t, colorFixturePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 400] /Annots [4 0 R 6 0 R 8 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [50 300 250 330] /F 4 /AP << /N 5 0 R >> >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [0 0 200 30]", "1 1 1 rg 0 0 200 30 re f"),
		"<< /Type /Annot /Subtype /Square /Rect [40 290 260 340] /F 4 /CA 0.5 /AP << /N 7 0 R >> >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [40 290 260 340]", "1 0 0 rg 40 290 220 50 re f"),
		"<< /Type /Annot /Subtype /Square /Rect [40 40 140 140] /F 4 /CA 0.5 /AP << /N 9 0 R >> >>",
		colorStream("/Type /XObject /Subtype /Form /BBox [40 40 140 140]", "0 0 1 rg 40 40 100 100 re f"),
	}))
	w := NewWriter(src)
	t.Cleanup(func() { _ = w.Close() })
	report, err := w.RemediatePDFA(ctx, models.PDFA1b)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if !slicesContainPrefix(report.Fixed, "drew 1 annotation(s) painting with transparency") {
		t.Errorf("Fixed = %q, want the Square clear of the widget drawn alone", report.Fixed)
	}
}

// dark counts the pixels of img in the box from (x0, y0) to (x1, y1) whose
// channels all lie below a quarter of full scale: glyphs, on white or yellow.
func dark(img image.Image, x0, y0, x1, y1 int) int {
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r < 0x4000 && g < 0x4000 && b < 0x4000 {
				n++
			}
		}
	}
	return n
}
