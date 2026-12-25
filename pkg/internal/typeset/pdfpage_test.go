package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestPDFPageImage checks that an embedded PDF page draws as the page
// itself, scaled to fill the image's rectangle, its text kept as text
// (ISO 32000-1, 8.10).
func TestPDFPageImage(t *testing.T) {
	face := buildFace("Embedded", 100)
	inner := write(t, &typeset.Document{Pages: []*typeset.Page{{
		Width: 100, Height: 50,
		Content: []typeset.Fragment{
			&typeset.Path{Ops: rect(0, 0, 50, 50), Fill: &typeset.Fill{Color: typeset.Black}},
			run(t, face, 10, typeset.Point{X: 60, Y: 30}, "Hi"),
		},
	}}})
	src, err := typeset.PDFPageImage(context.Background(), inner, 0)
	if err != nil {
		t.Fatalf("PDFPageImage: %v", err)
	}
	if src.Width != 100 || src.Height != 50 {
		t.Errorf("size = %d by %d, want 100 by 50", src.Width, src.Height)
	}
	if _, err := src.Decode(context.Background()); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("Decode = %v, want ErrInvalidImage", err)
	}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{letter(&typeset.Image{Rect: typeset.Rect{X: 100, Y: 100, Width: 200, Height: 100}, Source: src})}})
	r := open(t, out)
	img := render(t, r, 1)
	if n := inkIn(img, 105, 105, 195, 195); n < 80*80 {
		t.Errorf("%d dark pixels where the page's square lands, want it filled", n)
	}
	if n := inkIn(img, 205, 105, 235, 140); n != 0 {
		t.Errorf("%d dark pixels right of the square, above the text, want none", n)
	}
	text, err := r.ExtractText(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	if !strings.Contains(text, "Hi") {
		t.Errorf("text = %q, want the embedded page's Hi", text)
	}
}

// TestPDFPageImage_Refuses checks the errors of a file that is no PDF and
// of a page the file does not hold.
func TestPDFPageImage_Refuses(t *testing.T) {
	if _, err := typeset.PDFPageImage(context.Background(), []byte("%PDF-1.7 broken"), 0); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("a broken file = %v, want ErrInvalidImage", err)
	}
	inner := write(t, &typeset.Document{Pages: []*typeset.Page{letter()}})
	if _, err := typeset.PDFPageImage(context.Background(), inner, 1); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("page 2 of 1 = %v, want ErrInvalidImage", err)
	}
}

// pdfOf returns a PDF file of the objects objs, object i+1 being objs[i],
// object 1 the catalog, with its cross-reference table.
func pdfOf(objs ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	at := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, at)
	return b.Bytes()
}

// stream returns a stream object of data with the dictionary entries
// extra.
func stream(extra, data string) string {
	return fmt.Sprintf("<< /Length %d %s >>\nstream\n%s\nendstream", len(data), extra, data)
}

// TestPDFPageImage_ReadsAheadOfTheWrite checks that what can fail is read
// when the source is made: a page whose content stream does not decode is
// refused there, and a page whose resources hold a reference cycle is
// read, its form written.
func TestPDFPageImage_ReadsAheadOfTheWrite(t *testing.T) {
	broken := pdfOf(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 50] /Contents 4 0 R >>",
		stream("/Filter /FlateDecode", "not a zlib stream at all"),
	)
	if _, err := typeset.PDFPageImage(context.Background(), broken, 0); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("content that does not decode = %v, want ErrInvalidImage", err)
	}
	cycle := pdfOf(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 50] /Resources << /XObject << /X 5 0 R >> >> /Contents 4 0 R >>",
		stream("", "0 0 50 50 re f /X Do"),
		stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /X 5 0 R >> >>", "0 0 5 5 re f"),
	)
	src, err := typeset.PDFPageImage(context.Background(), cycle, 0)
	if err != nil {
		t.Fatalf("resources holding a cycle: %v", err)
	}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{letter(&typeset.Image{Rect: typeset.Rect{X: 10, Y: 10, Width: 100, Height: 50}, Source: src})}})
	if n := inkIn(render(t, open(t, out), 1), 12, 12, 58, 58); n == 0 {
		t.Error("the page holding a cycle draws nothing")
	}
}

// TestPDFPageImage_TakesOutMCIDs checks that the marked-content sequences
// of a tagged page that name an MCID, inline or through /Properties, are
// taken out of the form, their content kept, and that other marked
// content stays.
func TestPDFPageImage_TakesOutMCIDs(t *testing.T) {
	tagged := pdfOf(
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 50] /Resources << /Properties << /M1 << /MCID 1 >> >> >> /Contents 4 0 R /StructParents 0 >>",
		stream("", "/P << /MCID 0 >> BDC 0 0 20 20 re f EMC /Span /M1 BDC 30 0 20 20 re f EMC /Artifact BMC 60 0 20 20 re f EMC"),
	)
	src, err := typeset.PDFPageImage(context.Background(), tagged, 0)
	if err != nil {
		t.Fatalf("PDFPageImage: %v", err)
	}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{letter(&typeset.Image{Rect: typeset.Rect{X: 0, Y: 0, Width: 100, Height: 50}, Source: src})}})
	flat := inflated(t, out)
	if bytes.Contains(flat, []byte("MCID")) || !bytes.Contains(flat, []byte("/Artifact BMC")) || bytes.Count(flat, []byte(" re f")) < 3 {
		t.Errorf("content = %q, want no MCID, the artifact and three rectangles", flat)
	}
	if bytes.Contains(objects(t, out), []byte("/StructParents")) {
		t.Error("the page's /StructParents reached the document")
	}
}

// TestPDFPageImage_RefusesEncrypted checks that an encrypted file is
// refused: its streams would be copied still encrypted.
func TestPDFPageImage_RefusesEncrypted(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "encrypted.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := typeset.PDFPageImage(context.Background(), data, 0); !errors.Is(err, typeset.ErrInvalidImage) || !strings.Contains(err.Error(), "encrypted") {
		t.Errorf("an encrypted file = %v, want ErrInvalidImage saying it is encrypted", err)
	}
}
