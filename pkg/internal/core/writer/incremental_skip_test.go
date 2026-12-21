package writer

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestWriteIncremental_LeavesSkippedNumbersOut pins the cross-reference
// section of an update whose objects skip a named number: the number is in no
// subsection and no /Index run, the xref stream's own number skips it too, and
// /Size is one above the highest object written.
func TestWriteIncremental_LeavesSkippedNumbersOut(t *testing.T) {
	t.Parallel()

	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("xref stream %v", stream), func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			doc, src := strayReferencesPDF(t)
			a := NewDocumentAllocator(ctx, doc)
			if !stream {
				a.Alloc(ast.PdfDict{"K": ast.PdfInt(1)})
			}
			// The page replaced at its own number, as an edit in place does.
			a.AllocAt(3, ast.PdfDict{"Type": ast.PdfName("Page"), "Parent": ast.PdfIndirectRef{ObjectNum: 2}, "MediaBox": ast.PdfArray{ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(200), ast.PdfInt(200)}})
			var out bytes.Buffer
			err := WriteIncremental(ctx, &out, IncrementalConfig{
				Source: bytes.NewReader(src), SourceSize: int64(len(src)),
				StartXRefOffset: int64(bytes.LastIndex(src, []byte("xref"))),
				Allocator:       a, Trailer: ast.PdfDict{"Root": ast.PdfIndirectRef{ObjectNum: 1}},
				UseXRefStream: stream,
			})
			if err != nil {
				t.Fatalf("WriteIncremental: %v", err)
			}
			tail := out.Bytes()[len(src):]
			if stream {
				if !bytes.Contains(tail, []byte("\n7 0 obj")) || !bytes.Contains(tail, []byte("/Index [3 1 7 1]")) || !bytes.Contains(tail, []byte("/Size 8")) {
					t.Errorf("xref stream: want object 7, /Index [3 1 7 1] and /Size 8, got %q", tail)
				}
				return
			}
			if !bytes.Contains(tail, []byte("\n7 0 obj")) || !bytes.Contains(tail, []byte("xref\n3 1\n")) || !bytes.Contains(tail, []byte("\n7 1\n")) || !bytes.Contains(tail, []byte("/Size 8")) {
				t.Errorf("xref table: want object 7 in its own subsection and /Size 8, got %q", tail)
			}
		})
	}
}
