package compliance

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// sweepDoc opens a classic-table file holding objs as objects 1 to n, each
// header written with header, which takes the object number.
func sweepDoc(t *testing.T, objs []string, header string) *document.Document {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, header+"\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	data := buf.Bytes()
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// fillerObjects returns a catalog, an empty page tree and n integer objects.
func fillerObjects(n int) []string {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>"}
	for i := range n {
		objs = append(objs, fmt.Sprint(i))
	}
	return objs
}

// TestSweptXRefEntries_NothingOnceDone pins that a sweep started on an ended
// context yields no entry: ranging the index copies and orders all of it
// before the loop body can look at the context.
func TestSweptXRefEntries_NothingOnceDone(t *testing.T) {
	t.Parallel()
	doc := sweepDoc(t, fillerObjects(10), "%d 0 obj")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for objNum := range sweptXRefEntries(ctx, doc) {
		t.Fatalf("yielded object %d on an ended context", objNum)
	}
	count := 0
	for range sweptXRefEntries(context.Background(), doc) {
		count++
	}
	if count != 13 {
		t.Fatalf("yielded %d entries on a live context, want 13", count)
	}
}
