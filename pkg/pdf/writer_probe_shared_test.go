package pdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestSharedPageOperations_ParsesASharedContentOnce reads the operations of
// pages that share one content stream, the stream through a reference and
// a direct array of the same two streams, and a page of its own, in page
// order, as the integrity probe does: each shared content is parsed once,
// its pages reading the same operations, held no longer than its last page,
// and the page of its own reads its content as the extraction parses it.
func TestSharedPageOperations_ParsesASharedContentOnce(t *testing.T) {
	ctx := context.Background()
	stream := func(s string) string { return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s) }
	contents := []string{"3 0 R", "[4 0 R 5 0 R]", "3 0 R", "[4 0 R 5 0 R]", "3 0 R", "6 0 R"}
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "", stream("BT (a) Tj ET"), stream("BT (b) Tj"), stream("ET"), stream("BT (c) Tj ET")}
	kids := make([]string, len(contents))
	for i, c := range contents {
		kids[i] = fmt.Sprintf("%d 0 R", 7+i)
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents "+c+" >>")
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))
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
	r, err := Open(ctx, bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	pages, err := r.resolvePages(ctx)
	if err != nil {
		t.Fatalf("resolvePages: %v", err)
	}
	read := r.sharedPageOperations(ctx)
	first := map[string]*any{}
	for i, pg := range pages {
		ops, err := read(ctx, pg)
		if err != nil || len(ops) == 0 {
			t.Fatalf("page %d: %d operations, %v", i+1, len(ops), err)
		}
		key, _ := contentsKey(pg.Dict["Contents"])
		id := any(&ops[0])
		if f, seen := first[key]; seen && *f != id {
			t.Errorf("page %d parsed the content %s again", i+1, key)
		} else if !seen {
			first[key] = &id
		}
		fresh, _ := r.parsePageOperations(ctx, pg)
		if len(fresh) != len(ops) {
			t.Errorf("page %d reads %d operations, its content parses to %d", i+1, len(ops), len(fresh))
		}
	}
	again, err := read(ctx, pages[0])
	if err != nil || len(again) == 0 || any(&again[0]) == *first["3"] {
		t.Errorf("the pass still held the content of its last page: %d operations, %v", len(again), err)
	}
}
