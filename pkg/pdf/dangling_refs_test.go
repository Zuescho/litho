package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// danglingInfoPDF builds a one-page form whose /Info names objects 8 to 14,
// which the file never defines, above its highest object, 6: the shape of
// pdfjs pr4606.pdf, whose /Info names 52 to 58 over a highest object of 51.
func danglingInfoPDF() []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [5 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Annots [5 0 R] /Resources << >> >>",
		"<< /Length 0 >>\nstream\n\nendstream",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [10 10 150 40] /P 3 0 R >>",
		"<< /Title 8 0 R /Author 9 0 R /Subject 10 0 R /Creator 11 0 R /Keywords 12 0 R /Producer 13 0 R /Trapped 14 0 R >>",
	}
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
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// TestWriteKeepsReferencesToUndefinedObjectsDangling pins that an edit adds
// its objects above every number the file names, not only above the objects
// it defines.
//
// A reference to an object the file does not define is the null object (ISO
// 32000-1, 7.3.10). The allocator started after the highest object the file
// defines, so the objects an attachment, a stamp or a filled field added took
// the numbers /Info names, and its /Title became the attached file's stream.
// Every /Info entry must still read as null after the edit, whether the write
// is incremental or a full rewrite.
//
// # Corpus evidence
//
//   - pdfjs pr4606.pdf: an attachment made /Info /Title its EmbeddedFile
//     stream and /Author its file specification.
func TestWriteKeepsReferencesToUndefinedObjectsDangling(t *testing.T) {
	t.Parallel()

	edits := []struct {
		name string
		edit func(*Writer) error
	}{
		{"attachment", func(w *Writer) error {
			w.AddAttachment("a.txt", []byte("attached"), "text/plain")
			return nil
		}},
		{"metadata", func(w *Writer) error {
			w.SetMetadata(models.Metadata{Keywords: "edited"})
			return nil
		}},
		{"stamp", func(w *Writer) error {
			return w.StampText(TextStamp{Text: "STAMP", X: 10, Y: 100, FontSize: 12, Opacity: 1})
		}},
		{"form fill", func(w *Writer) error {
			w.SetFormField("name", "Julia")
			return nil
		}},
	}
	for _, e := range edits {
		for _, full := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s full=%v", e.name, full), func(t *testing.T) {
				t.Parallel()

				ctx := context.Background()
				in := danglingInfoPDF()
				r, err := Open(ctx, bytes.NewReader(in), int64(len(in)))
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				defer r.Close()
				w := NewWriter(r)
				if err := e.edit(w); err != nil {
					t.Fatalf("edit: %v", err)
				}
				var opts []WriteOption
				if full {
					opts = append(opts, WithFullRewrite())
				}
				var out bytes.Buffer
				if err := w.WriteTo(ctx, &out, opts...); err != nil {
					t.Fatalf("WriteTo: %v", err)
				}

				doc, err := document.NewDocument(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
				if err != nil {
					t.Fatalf("reopening: %v", err)
				}
				info, err := document.ResolveDict(ctx, doc, doc.Index.Trailer["Info"])
				if err != nil || info == nil {
					t.Fatalf("reading /Info: %v", err)
				}
				for key, value := range info {
					ref, isRef := value.(ast.PdfIndirectRef)
					if !isRef {
						continue
					}
					got, err := document.ResolveObject(ctx, doc, ref)
					if err != nil {
						continue
					}
					if _, isNull := got.(ast.PdfNull); !isNull {
						t.Errorf("/Info /%s names %d 0 R, which the output defines as %T: want an undefined object", key, ref.ObjectNum, got)
					}
				}
			})
		}
	}
}

// strayResourcesPDF builds a one-page file of 5 objects whose page names
// /Resources stray 0 R, and whose /Info names /Title stray 0 R, an object it
// does not define.
func strayResourcesPDF(stray int) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources %d 0 R >>", stray),
		"<< /Length 0 >>\nstream\n\nendstream",
		fmt.Sprintf("<< /Producer (probe) /Title %d 0 R >>", stray),
	}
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
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// TestStampNumbersDenselyAroundStrayReferences pins that a stamp's objects
// take the numbers just above the file's own, minus the one a stray reference
// names, and stay below a stray high reference instead of jumping past it.
//
// A reader that bounds object numbers by the file's length ignores objects
// numbered far above it: in a 5 KB file whose page names /Resources 9999 0 R,
// a stamp written at 10000 and up left qpdf reading the stamped pages'
// /Contents as null. The stray reference itself must still read as null.
//
// # Corpus evidence
//
//   - litho/pdf resinherit_2b.pdf: /Resources 9999 0 R over 36 objects; the
//     stamped output defined 10000 to 10030, which qpdf ignored.
//   - pdfjs pr4606.pdf: /Info names the numbers right above its highest object.
func TestStampNumbersDenselyAroundStrayReferences(t *testing.T) {
	t.Parallel()

	for _, stray := range []int{9999, 6} {
		for _, full := range []bool{false, true} {
			t.Run(fmt.Sprintf("stray %d full=%v", stray, full), func(t *testing.T) {
				t.Parallel()

				ctx := context.Background()
				in := strayResourcesPDF(stray)
				r, err := Open(ctx, bytes.NewReader(in), int64(len(in)))
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				defer r.Close()
				w := NewWriter(r)
				if err := w.StampText(TextStamp{Text: "STAMP", X: 10, Y: 100, FontSize: 12, Opacity: 1}); err != nil {
					t.Fatalf("StampText: %v", err)
				}
				var opts []WriteOption
				if full {
					opts = append(opts, WithFullRewrite())
				}
				var out bytes.Buffer
				if err := w.WriteTo(ctx, &out, opts...); err != nil {
					t.Fatalf("WriteTo: %v", err)
				}

				doc, err := document.NewDocument(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
				if err != nil {
					t.Fatalf("reopening: %v", err)
				}
				var defined []int
				for num, entry := range doc.XRefEntries() {
					if !entry.Free && num > 0 {
						defined = append(defined, num)
					}
				}
				if highest := defined[len(defined)-1]; highest >= 9999 {
					t.Errorf("highest object %d, want below the stray reference 9999", highest)
				}
				if !full {
					// The source's objects are 1 to 5; the stamp's follow, densely,
					// around the stray number.
					want := 6
					for _, num := range defined[5:] {
						if want == stray {
							want++
						}
						if num != want {
							t.Fatalf("new objects %v, want them dense from 6, skipping %d", defined[5:], stray)
						}
						want++
					}
					if len(defined) == 5 {
						t.Fatalf("the stamp added no object")
					}
				}
				info, err := document.ResolveDict(ctx, doc, doc.Index.Trailer["Info"])
				if err != nil || info == nil {
					t.Fatalf("reading /Info: %v", err)
				}
				ref, isRef := info["Title"].(ast.PdfIndirectRef)
				if !isRef {
					t.Fatalf("/Info /Title = %v, want a reference", info["Title"])
				}
				if got, err := document.ResolveObject(ctx, doc, ref); err == nil {
					if _, isNull := got.(ast.PdfNull); !isNull {
						t.Errorf("/Info /Title names %d 0 R, which the output defines as %T: want null", ref.ObjectNum, got)
					}
				}
			})
		}
	}
}
