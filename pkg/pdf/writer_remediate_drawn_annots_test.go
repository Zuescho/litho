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

// drawnAnnotDoc builds a 200 by 200 page holding one annotation with no
// appearance stream: object 4, whose dictionary body is annot.
func drawnAnnotDoc(annot string) []byte {
	return drawnAnnotDocWith("", "", annot)
}

// drawnAnnotDocWith is [drawnAnnotDoc] with catalog and page entries added to
// the catalog and the page dictionaries.
func drawnAnnotDocWith(catalog, page, annot string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> /Contents 5 0 R /Annots [4 0 R] " + page + " >>",
		"<< /Type /Annot /F 4 " + annot + " >>",
		"<< /Length 0 >>\nstream\n\nendstream",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, start)
	return b.Bytes()
}

// renderDrawnAnnot renders page 1 of data at 72 dpi and reports how many
// annotations have no appearance stream: drawn from one the renderer
// synthesised, or not drawn.
func renderDrawnAnnot(t *testing.T, data []byte) (image.Image, int) {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	img, rep, err := r.RenderPageReport(ctx, 1, WithRenderDPI(72))
	if err != nil {
		t.Fatalf("RenderPageReport: %v", err)
	}
	return img, rep.SynthesizedAnnotations + rep.AnnotationsWithoutAppearance
}

// remediateDrawnAnnot remediates data to profile and returns the output and
// the residual violations of the annotation appearance rule.
func remediateDrawnAnnot(t *testing.T, data []byte, profile models.PDFAProfile) ([]byte, []models.Violation) {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	w := NewWriter(r)
	defer w.Close()
	rep, err := w.RemediatePDFA(ctx, profile)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	var residual []models.Violation
	for _, v := range rep.ResidualViolations() {
		if strings.Contains(v.Description, "appearance") {
			residual = append(residual, v)
		}
	}
	return out.Bytes(), residual
}

// differingPixels counts the pixels whose colour differs between a and b.
func differingPixels(a, b image.Image) int {
	n := 0
	bounds := a.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 {
				n++
			}
		}
	}
	return n
}

// TestWriter_RemediatePDFA_DrawsTheAnnotationAViewerDrew pins that PDF/A
// remediation writes, for a markup annotation with no appearance stream, the
// appearance viewers synthesise from its own entries (ISO 32000-1, 12.5.6.7
// to 12.5.6.13), litho's drawing of a Text or FileAttachment icon (12.5.6.4,
// 12.5.6.15), an empty FreeText's frame (12.5.6.6) and the /MK box of an
// empty form field (12.5.6.19), rather than a blank form that satisfies ISO 19005-2, 6.3.3
// by erasing it. Before remediation the renderer synthesises the drawing; after
// it, the page draws the same pixels from the stored appearance, geometry
// outside /Rect included.
//
// # Corpus evidence
//
//   - litho/pdf annotdrawn_2b.pdf: a PolyLine whose /Vertices lie outside its
//     /Rect lost its 643 pixels at 72 dpi under poppler to the blank form.
func TestWriter_RemediatePDFA_DrawsTheAnnotationAViewerDrew(t *testing.T) {
	t.Parallel()

	// form makes object 4 the form's one field.
	const form = "/AcroForm << /Fields [4 0 R] /DA (/Helv 0 Tf 0 g) >>"
	cases := []struct {
		name    string
		profile models.PDFAProfile
		annot   string
		catalog string
		page    string
	}{
		{name: "Square", profile: models.PDFA2b, annot: "/Subtype /Square /Rect [50 50 150 120] /C [0 0 1] /IC [1 0 0] /BS << /W 3 /S /D /D [4 2] >>"},
		{name: "Circle", profile: models.PDFA2b, annot: "/Subtype /Circle /Rect [50 50 150 120] /C [0 0.5 0] /RD [5 5 5 5]"},
		{name: "Line", profile: models.PDFA2b, annot: "/Subtype /Line /Rect [60 60 140 140] /L [50 50 150 150] /C [1 0 0] /IC [0 0 1] /LE [/OpenArrow /ClosedArrow] /LL 10"},
		{name: "Polygon", profile: models.PDFA2b, annot: "/Subtype /Polygon /Rect [40 40 160 160] /Vertices [50 50 150 60 100 150] /C [0 0 1] /IC [1 1 0]"},
		{name: "PolyLine outside its Rect", profile: models.PDFA2b, annot: "/Subtype /PolyLine /Rect [170 170 190 190] /Vertices [20 20 60 40 100 20 140 40] /C [0 0 1] /BS << /W 2 >>"},
		{name: "Ink", profile: models.PDFA3b, annot: "/Subtype /Ink /Rect [40 40 160 160] /InkList [[50 50 80 120 110 60 150 140] [60 150 140 150]] /C [0.5 0 0.5] /Border [0 0 3]"},
		{name: "Highlight", profile: models.PDFA4, annot: "/Subtype /Highlight /Rect [50 90 150 110] /QuadPoints [50 110 150 110 50 90 150 90] /C [1 1 0]"},
		{name: "Underline", profile: models.PDFA2b, annot: "/Subtype /Underline /Rect [50 90 150 110] /QuadPoints [50 110 150 110 50 90 150 90] /C [0 0 1]"},
		{name: "StrikeOut", profile: models.PDFA2b, annot: "/Subtype /StrikeOut /Rect [50 90 150 110] /QuadPoints [50 110 150 110 50 90 150 90]"},
		{name: "Squiggly", profile: models.PDFA2b, annot: "/Subtype /Squiggly /Rect [50 90 150 110] /QuadPoints [50 110 150 110 50 90 150 90] /C [0 0.6 0]"},
		{name: "Square half opaque", profile: models.PDFA2b, annot: "/Subtype /Square /Rect [50 50 150 120] /C [0 0 1] /IC [1 0 0] /CA 0.5"},
		{name: "PolyLine of width 0", profile: models.PDFA2b, annot: "/Subtype /PolyLine /Rect [40 40 160 160] /Vertices [50 50 150 60 100 150] /C [1 0 0] /Border [0 0 0]"},
		{name: "Line of width 0", profile: models.PDFA2b, annot: "/Subtype /Line /Rect [40 40 160 160] /L [50 50 150 150] /BS << /W 0 >>"},
		{name: "Ink of width 0 and no colour", profile: models.PDFA2b, annot: "/Subtype /Ink /Rect [40 40 160 160] /InkList [[50 50 80 120 110 60 150 140]] /C [] /Border [0 0 0]"},
		{name: "Line of no colour", profile: models.PDFA2b, annot: "/Subtype /Line /Rect [40 40 160 160] /L [50 50 150 150] /C []"},
		{name: "Square of no colour", profile: models.PDFA2b, annot: "/Subtype /Square /Rect [50 50 150 120] /C []"},
		{name: "Polygon of no colour", profile: models.PDFA2b, annot: "/Subtype /Polygon /Rect [40 40 160 160] /Vertices [50 50 150 60 100 150] /C [] /IC [0 0 1]"},
		{name: "Text Note", profile: models.PDFA2b, annot: "/Subtype /Text /Rect [50 100 70 120]"},
		{name: "Text Comment", profile: models.PDFA2b, annot: "/Subtype /Text /Rect [50 100 70 120] /Name /Comment /C [1 1 0]"},
		{name: "Text Key", profile: models.PDFA4, annot: "/Subtype /Text /Rect [50 100 70 120] /Name /Key /C [0 0 0.5]"},
		{name: "Text Help", profile: models.PDFA2b, annot: "/Subtype /Text /Rect [50 100 70 120] /Name /Help"},
		{name: "Text Insert", profile: models.PDFA2b, annot: "/Subtype /Text /Rect [50 100 70 120] /Name /Insert"},
		{name: "Text NewParagraph", profile: models.PDFA2b, annot: "/Subtype /Text /Rect [50 100 70 120] /Name /NewParagraph"},
		{name: "Text Paragraph", profile: models.PDFA3b, annot: "/Subtype /Text /Rect [50 100 70 120] /Name /Paragraph /C [0 1 0]"},
		{name: "Text on a turned page", profile: models.PDFA2b, annot: "/Subtype /Text /Rect [50 100 70 120] /Name /Key", page: "/Rotate 90"},
		{name: "FileAttachment PushPin", profile: models.PDFA2b, annot: "/Subtype /FileAttachment /Rect [50 100 70 120] /FS << /Type /Filespec /F (a.txt) >>"},
		{name: "FileAttachment Paperclip", profile: models.PDFA2b, annot: "/Subtype /FileAttachment /Rect [50 100 74 124] /Name /Paperclip /C [1 0 0] /FS << /Type /Filespec /F (a.txt) >>"},
		{name: "FileAttachment Graph", profile: models.PDFA3b, annot: "/Subtype /FileAttachment /Rect [50 50 150 150] /Name /Graph /FS << /Type /Filespec /F (a.txt) >>"},
		{name: "FileAttachment Tag", profile: models.PDFA4, annot: "/Subtype /FileAttachment /Rect [50 100 70 120] /Name /Tag /FS << /Type /Filespec /F (a.txt) >>"},
		{name: "FreeText with no text", profile: models.PDFA2b, annot: "/Subtype /FreeText /Rect [50 50 150 120] /DA (/Helv 12 Tf 1 0 0 rg) /C [0 0 1] /BS << /W 3 >> /Contents ()"},
		{name: "empty text field", profile: models.PDFA2b, catalog: form, annot: "/Subtype /Widget /FT /Tx /T (a) /Rect [50 50 150 80] /BS << /W 2 >> /MK << /BC [1 0 0] /BG [0.9] >>"},
		{name: "empty text field beveled", profile: models.PDFA2b, catalog: form, annot: "/Subtype /Widget /FT /Tx /T (a) /Rect [50 50 150 80] /BS << /W 2 /S /B >> /MK << /BC [1 0 0] >>"},
		{name: "empty text field inset", profile: models.PDFA2b, catalog: form, annot: "/Subtype /Widget /FT /Tx /T (a) /Rect [50 50 150 80] /BS << /W 2 /S /I >> /MK << /BC [0 0 1] /BG [1 1 0] >>"},
		{name: "empty text field underlined", profile: models.PDFA2b, catalog: form, annot: "/Subtype /Widget /FT /Tx /T (a) /Rect [50 50 150 80] /BS << /W 2 /S /U >> /MK << /BC [0 0 1] >>"},
		{name: "empty choice field dashed", profile: models.PDFA2b, catalog: form, annot: "/Subtype /Widget /FT /Ch /T (a) /Rect [50 50 150 80] /BS << /W 1 /S /D >> /MK << /BC [0 0 0] >>"},
		{name: "check box off", profile: models.PDFA2b, catalog: form, annot: "/Subtype /Widget /FT /Btn /T (a) /Rect [50 50 70 70] /AS /Off /BS << /W 1 >> /MK << /BC [0 0 0] /BG [1 1 0] >>"},
		{name: "push button", profile: models.PDFA2b, catalog: form, annot: "/Subtype /Widget /FT /Btn /Ff 65536 /T (a) /Rect [50 50 150 80] /Border [0 0 2] /MK << /BC [0 0 0] /BG [0.8] >>"},
		{name: "signature field", profile: models.PDFA2b, catalog: form, annot: "/Subtype /Widget /FT /Sig /T (a) /Rect [50 50 150 80] /BS << /W 1 >> /MK << /BC [0 0 1] >>"},
		{name: "empty text field on PDF/A-1b", profile: models.PDFA1b, catalog: form, annot: "/Subtype /Widget /FT /Tx /T (a) /Rect [50 50 150 80] /BS << /W 1 >> /MK << /BC [1 0 0] /BG [0 0 1] >>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := drawnAnnotDocWith(tc.catalog, tc.page, tc.annot)
			before, synthesized := renderDrawnAnnot(t, src)
			if synthesized != 1 {
				t.Fatalf("the source has %d annotations with no appearance stream, want 1", synthesized)
			}
			out, residual := remediateDrawnAnnot(t, src, tc.profile)
			if len(residual) != 0 {
				t.Errorf("residual appearance violations: %v", residual)
			}
			after, synthesized := renderDrawnAnnot(t, out)
			if synthesized != 0 {
				t.Errorf("the output still draws %d annotations with no appearance stream", synthesized)
			}
			if n := differingPixels(before, after); n != 0 {
				t.Errorf("%d pixels differ after remediation: the stored appearance does not draw what the dictionary drew", n)
			}
		})
	}
}

// TestWriter_RemediatePDFA_KeepsTheViolationOfADrawingItCannotMatch pins the
// annotations a viewer draws for which remediation writes no appearance: the
// 6.3.3 violation stays a residual, and the page still draws what it drew.
//
// A Stamp shows the stamp its /Name names, Draft by default (ISO 32000-1,
// 12.5.6.12), which litho does not draw, and poppler draws its own icon for a
// Text annotation's /Name outside Table 172, where litho draws the Note.
func TestWriter_RemediatePDFA_KeepsTheViolationOfADrawingItCannotMatch(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		profile models.PDFAProfile
		annot   string
	}{
		{"Stamp", models.PDFA4, "/Subtype /Stamp /Rect [50 50 150 120] /Name /Approved"},
		{"Stamp of no name", models.PDFA2b, "/Subtype /Stamp /Rect [50 50 150 120]"},
		{"Text of a name outside Table 172", models.PDFA2b, "/Subtype /Text /Rect [50 100 70 120] /Name /Check"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, residual := remediateDrawnAnnot(t, drawnAnnotDoc(tc.annot), tc.profile)
			if len(residual) == 0 {
				t.Error("no appearance violation is left: the annotation was given an appearance that does not draw what a viewer drew")
			}
			if _, without := renderDrawnAnnot(t, out); without != 1 {
				t.Error("the output gives the annotation an appearance")
			}
		})
	}
}

// TestWriter_RemediatePDFA_StillBlanksAnAnnotationThatDrawsNothing pins the
// other side: a Caret or a Sound annotation, a Square, Circle, Polygon or
// empty FreeText whose border has width 0 and no interior colour, and a widget whose /MK
// paints nothing, which poppler does not draw without an appearance, still get the blank appearance 6.3.3 requires, and
// the remediated file conforms.
func TestWriter_RemediatePDFA_StillBlanksAnAnnotationThatDrawsNothing(t *testing.T) {
	t.Parallel()

	for _, annot := range []string{
		"/Subtype /Caret /Rect [50 50 70 70]",
		"/Subtype /Sound /Rect [50 100 70 120] /Name /Speaker",
		"/Subtype /Square /Rect [50 50 150 120] /Border [0 0 0]",
		"/Subtype /Circle /Rect [50 50 150 120] /C [] /BS << /W 0 >>",
		"/Subtype /Polygon /Rect [40 40 160 160] /Vertices [50 50 150 60 100 150] /C [1 0 0] /Border [0 0 0]",
		"/Subtype /FreeText /Rect [50 50 150 120] /Border [0 0 0] /Contents ()",
		"/Subtype /Widget /FT /Tx /T (a) /Rect [50 50 150 80]",
		"/Subtype /Widget /FT /Sig /T (a) /Rect [50 50 150 80] /MK << >>",
	} {
		out, residual := remediateDrawnAnnot(t, drawnAnnotDocWith("/AcroForm << /Fields [4 0 R] >>", "", annot), models.PDFA2b)
		if len(residual) != 0 {
			t.Errorf("%s: residual appearance violations: %v", annot, residual)
		}
		if _, without := renderDrawnAnnot(t, out); without != 0 {
			t.Errorf("%s: the output gives the annotation no appearance", annot)
		}
	}
}
