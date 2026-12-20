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
