package remediation

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestSweptObjects_NothingOnceDone pins that a fixer's sweep started on an
// ended context yields no entry: ranging the index copies and orders all of it
// before the loop body can look at the context, and the fixers run one after
// the other.
func TestSweptObjects_NothingOnceDone(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>", "1", "2"}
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
	data := b.Bytes()
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for objNum := range sweptObjects(ctx, doc) {
		t.Fatalf("yielded object %d on an ended context", objNum)
	}
	count := 0
	for range sweptObjects(context.Background(), doc) {
		count++
	}
	if count != len(objs)+1 {
		t.Fatalf("yielded %d entries on a live context, want %d", count, len(objs)+1)
	}
}
