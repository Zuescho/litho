package writer

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// strayReferencesPDF builds a file of four objects whose page names /Resources
// 5 0 R and /Annots [6 0 R 9999 0 R], none of which it defines.
func strayReferencesPDF(t *testing.T) (*document.Document, []byte) {
	t.Helper()
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources 5 0 R /Annots [6 0 R 9999 0 R] /Contents 4 0 R >>",
		"<< /Length 0 >>\nstream\n\nendstream",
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
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc, buf.Bytes()
}

// TestNewDocumentAllocator_SkipsNamedUndefinedNumbers pins that new objects
// take the numbers just above the file's highest object, minus those a
// reference names, and do not jump past the highest reference.
func TestNewDocumentAllocator_SkipsNamedUndefinedNumbers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	doc, _ := strayReferencesPDF(t)
	a := NewDocumentAllocator(ctx, doc)
	snap := a.Snapshot()
	var got []int
	for range 3 {
		got = append(got, a.Alloc(ast.PdfNull{}).ObjectNum)
	}
	if want := []int{7, 8, 9}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("Alloc numbers = %v, want %v", got, want)
	}
	if n := a.NextObjNum(); n != 10 {
		t.Errorf("NextObjNum = %d, want 10", n)
	}
	a.Restore(snap)
	if ref := a.Alloc(ast.PdfNull{}); ref.ObjectNum != 7 {
		t.Errorf("Alloc after Restore = %d, want 7: the skip holds", ref.ObjectNum)
	}
}
