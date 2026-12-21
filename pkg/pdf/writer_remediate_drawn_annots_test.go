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
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> /Contents 5 0 R /Annots [4 0 R] >>",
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
// to 12.5.6.13), rather than a blank form that satisfies ISO 19005-2, 6.3.3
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

	cases := []struct {
		name    string
		profile models.PDFAProfile
		annot   string
	}{
		{"Square", models.PDFA2b, "/Subtype /Square /Rect [50 50 150 120] /C [0 0 1] /IC [1 0 0] /BS << /W 3 /S /D /D [4 2] >>"},
		{"Circle", models.PDFA2b, "/Subtype /Circle /Rect [50 50 150 120] /C [0 0.5 0] /RD [5 5 5 5]"},
		{"Line", models.PDFA2b, "/Subtype /Line /Rect [60 60 140 140] /L [50 50 150 150] /C [1 0 0] /IC [0 0 1] /LE [/OpenArrow /ClosedArrow] /LL 10"},
		{"Polygon", models.PDFA2b, "/Subtype /Polygon /Rect [40 40 160 160] /Vertices [50 50 150 60 100 150] /C [0 0 1] /IC [1 1 0]"},
		{"PolyLine outside its Rect", models.PDFA2b, "/Subtype /PolyLine /Rect [170 170 190 190] /Vertices [20 20 60 40 100 20 140 40] /C [0 0 1] /BS << /W 2 >>"},
		{"Ink", models.PDFA3b, "/Subtype /Ink /Rect [40 40 160 160] /InkList [[50 50 80 120 110 60 150 140] [60 150 140 150]] /C [0.5 0 0.5] /Border [0 0 3]"},
		{"Highlight", models.PDFA4, "/Subtype /Highlight /Rect [50 90 150 110] /QuadPoints [50 110 150 110 50 90 150 90] /C [1 1 0]"},
		{"Underline", models.PDFA2b, "/Subtype /Underline /Rect [50 90 150 110] /QuadPoints [50 110 150 110 50 90 150 90] /C [0 0 1]"},
		{"StrikeOut", models.PDFA2b, "/Subtype /StrikeOut /Rect [50 90 150 110] /QuadPoints [50 110 150 110 50 90 150 90]"},
		{"Squiggly", models.PDFA2b, "/Subtype /Squiggly /Rect [50 90 150 110] /QuadPoints [50 110 150 110 50 90 150 90] /C [0 0.6 0]"},
		{"Square half opaque", models.PDFA2b, "/Subtype /Square /Rect [50 50 150 120] /C [0 0 1] /IC [1 0 0] /CA 0.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := drawnAnnotDoc(tc.annot)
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
// Text, FreeText, Stamp and FileAttachment show an icon, a stamp or a text
// frame each viewer draws its own way (ISO 32000-1, 12.5.6.4, 12.5.6.6,
// 12.5.6.12, 12.5.6.15). A line of width 0 or of an empty colour array draws
// nothing by ISO 32000-1, 12.5.4 and 12.5.2, while poppler and PDF.js draw it
// one unit wide and black; so do they a Square of an empty colour array.
func TestWriter_RemediatePDFA_KeepsTheViolationOfADrawingItCannotMatch(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		profile models.PDFAProfile
		annot   string
	}{
		{"Text", models.PDFA2b, "/Subtype /Text /Rect [50 100 70 120] /Name /Comment"},
		{"FreeText with no text", models.PDFA2b, "/Subtype /FreeText /Rect [50 50 150 120] /DA (/Helv 12 Tf 0 g) /Contents ()"},
		{"Stamp", models.PDFA4, "/Subtype /Stamp /Rect [50 50 150 120] /Name /Approved"},
		{"FileAttachment", models.PDFA2b, "/Subtype /FileAttachment /Rect [50 100 70 120] /FS << /Type /Filespec /F (a.txt) >>"},
		{"PolyLine of width 0", models.PDFA2b, "/Subtype /PolyLine /Rect [40 40 160 160] /Vertices [50 50 150 60 100 150] /Border [0 0 0]"},
		{"Line of no colour", models.PDFA2b, "/Subtype /Line /Rect [40 40 160 160] /L [50 50 150 150] /C []"},
		{"Square of no colour", models.PDFA2b, "/Subtype /Square /Rect [50 50 150 120] /C []"},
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
// other side: a Caret or a Sound annotation, and a Square whose border has
// width 0 and no interior colour, which neither poppler nor PDF.js draws
// without an appearance, still get the blank appearance 6.3.3 requires, and
// the remediated file conforms.
func TestWriter_RemediatePDFA_StillBlanksAnAnnotationThatDrawsNothing(t *testing.T) {
	t.Parallel()

	for _, annot := range []string{
		"/Subtype /Caret /Rect [50 50 70 70]",
		"/Subtype /Sound /Rect [50 100 70 120] /Name /Speaker",
		"/Subtype /Square /Rect [50 50 150 120] /Border [0 0 0]",
	} {
		out, residual := remediateDrawnAnnot(t, drawnAnnotDoc(annot), models.PDFA2b)
		if len(residual) != 0 {
			t.Errorf("%s: residual appearance violations: %v", annot, residual)
		}
		if _, without := renderDrawnAnnot(t, out); without != 0 {
			t.Errorf("%s: the output gives the annotation no appearance", annot)
		}
	}
}
