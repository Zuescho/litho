package writer

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestWriteRewrite_MakesObjectsInNumberOrder checks that the objects of a
// made range are asked for one at a time and written among the pending
// ones in number order, and that a number both pending and made is
// refused.
func TestWriteRewrite_MakesObjectsInNumberOrder(t *testing.T) {
	t.Parallel()
	alloc := NewObjAllocator(0)
	alloc.AllocAt(1, ast.PdfDict{"Type": ast.PdfName("Catalog"), "Pages": ast.PdfIndirectRef{ObjectNum: 5}})
	alloc.AllocAt(5, ast.PdfDict{"Type": ast.PdfName("Pages"), "Kids": ast.PdfArray{}, "Count": ast.PdfInt(0)})
	var asked []int
	made := []MadeRange{{First: 2, Count: 3, Object: func(_ context.Context, i int) (ast.PdfObject, error) {
		asked = append(asked, i)
		return ast.PdfInt(100 + i), nil
	}}}
	var buf bytes.Buffer
	cfg := RewriteConfig{Version: "1.7", Allocator: alloc, Trailer: ast.PdfDict{"Root": ast.PdfIndirectRef{ObjectNum: 1}}, Made: made}
	if err := WriteRewrite(t.Context(), &buf, cfg); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	last := -1
	for _, want := range []string{"1 0 obj", "2 0 obj\n100", "3 0 obj\n101", "4 0 obj\n102", "5 0 obj", "/Size 6"} {
		at := strings.Index(out, want)
		if at <= last {
			t.Fatalf("%q at %d, after %d: want the objects in number order\n%s", want, at, last, out)
		}
		last = at
	}
	if len(asked) != 3 || asked[0] != 0 || asked[2] != 2 {
		t.Errorf("objects asked for %v, want 0, 1, 2", asked)
	}

	cfg.Made = []MadeRange{{First: 5, Count: 1, Object: made[0].Object}}
	if err := WriteRewrite(t.Context(), &bytes.Buffer{}, cfg); err == nil {
		t.Error("a number both pending and made was written, want an error")
	}
}

// writeMade writes a file of pending objects and count made ones numbered
// from 3, each what object returns, under a cross-reference stream.
func writeMade(t *testing.T, count int, object func(i int) ast.PdfObject) string {
	t.Helper()
	alloc := NewObjAllocator(0)
	alloc.AllocAt(1, ast.PdfDict{"Type": ast.PdfName("Catalog"), "Pages": ast.PdfIndirectRef{ObjectNum: 2}})
	alloc.AllocAt(2, ast.PdfDict{"Type": ast.PdfName("Pages"), "Kids": ast.PdfArray{}, "Count": ast.PdfInt(0)})
	var buf bytes.Buffer
	if err := WriteRewrite(t.Context(), &buf, RewriteConfig{
		Version:       "1.7",
		Allocator:     alloc,
		Trailer:       ast.PdfDict{"Root": ast.PdfIndirectRef{ObjectNum: 1}},
		UseXRefStream: true,
		Made: []MadeRange{{First: 3, Count: count, Object: func(_ context.Context, i int) (ast.PdfObject, error) {
			return object(i), nil
		}}},
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(alloc.Pending()); n != 2 {
		t.Errorf("%d objects pending after the write, want the 2 before it", n)
	}
	return buf.String()
}

// checkMade checks that each made object numbered from 3 is where the
// cross-reference stream of out says, and returns how many sit in an object
// stream.
func checkMade(t *testing.T, out string, count int, object func(i int) ast.PdfObject) (packed int) {
	t.Helper()
	entries := decodePackedXRef(t, out)
	streams := map[int64][]string{}
	for i := range count {
		var want strings.Builder
		if _, err := Serialize(t.Context(), &want, object(i)); err != nil {
			t.Fatal(err)
		}
		e := entries[3+i]
		if e.typ == 1 {
			if spelled := fmt.Sprintf("%d 0 obj\n%s\nendobj\n", 3+i, want.String()); !strings.HasPrefix(out[e.field2:], spelled) {
				t.Fatalf("object %d is not at its offset, %d", 3+i, e.field2)
			}
			continue
		}
		packed++
		if streams[e.field2] == nil {
			streams[e.field2] = objStmBodiesAt(t, out, int(e.field2), entries[int(e.field2)])
		}
		bodies := streams[e.field2]
		if n := len(bodies); n > maxObjStmObjects {
			t.Fatalf("%d objects in one object stream, past %d", n, maxObjStmObjects)
		}
		if int(e.field3) >= len(bodies) || bodies[e.field3] != fmt.Sprintf("%d %s", 3+i, want.String()) {
			t.Fatalf("object %d is not at index %d of object stream %d", 3+i, e.field3, e.field2)
		}
	}
	return packed
}

// objStmBodiesAt returns the objects of the object stream num of out, at the
// offset of e, each behind its number.
func objStmBodiesAt(t *testing.T, out string, num int, e packedEntry) []string {
	t.Helper()
	if e.typ != 1 || !strings.HasPrefix(out[e.field2:], fmt.Sprintf("%d 0 obj\n<<", num)) {
		t.Fatalf("object stream %d is not at its offset: %+v", num, e)
	}
	dict, data, _ := strings.Cut(out[e.field2:], "\nstream\r\n")
	data, _, _ = strings.Cut(data, "\r\nendstream")
	var first, n int
	if _, err := fmt.Sscanf(dict[strings.Index(dict, "/First"):], "/First %d", &first); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Sscanf(dict[strings.Index(dict, "/N "):], "/N %d", &n); err != nil {
		t.Fatal(err)
	}
	zr, err := zlib.NewReader(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	header := strings.NewReader(string(payload[:first]))
	bodies := make([]string, n)
	for i := range bodies {
		var objNum, at int
		if _, err := fmt.Fscan(header, &objNum, &at); err != nil {
			t.Fatal(err)
		}
		body, _, _ := strings.Cut(string(payload[first+at:]), "\n")
		bodies[i] = fmt.Sprintf("%d %s", objNum, body)
	}
	return bodies
}

// TestWriteRewrite_PacksMadeObjects checks that the objects made as a file
// with a cross-reference stream is written go into object streams of at most
// [maxObjStmObjects] each, that every one reads back where the
// cross-reference says, and that two writes give the same bytes.
func TestWriteRewrite_PacksMadeObjects(t *testing.T) {
	t.Parallel()
	const count = 2*maxObjStmObjects + 50
	object := func(i int) ast.PdfObject {
		return ast.PdfDict{"Type": ast.PdfName("StructElem"), "S": ast.PdfName("TD"), "P": ast.PdfIndirectRef{ObjectNum: 3 + i/10}, "K": ast.PdfArray{ast.PdfInt(i)}}
	}
	out := writeMade(t, count, object)
	if packed := checkMade(t, out, count, object); packed != count {
		t.Errorf("%d made objects packed, want all %d", packed, count)
	}
	if n := strings.Count(out, "/Type /ObjStm"); n != 3 {
		t.Errorf("%d object streams, want 3", n)
	}
	if again := writeMade(t, count, object); again != out {
		t.Error("two writes of the same objects differ")
	}
}

// TestWriteRewrite_WritesALargeMadeObjectDirectly checks that a made object
// past [maxObjStmPayload] bytes is written as an object of its own, never
// gathered in a batch, and that the ones around it are packed.
func TestWriteRewrite_WritesALargeMadeObjectDirectly(t *testing.T) {
	t.Parallel()
	large := ast.PdfString(strings.Repeat("x", maxObjStmPayload))
	object := func(i int) ast.PdfObject {
		if i == 20 {
			return large
		}
		return ast.PdfDict{"Type": ast.PdfName("StructElem"), "S": ast.PdfName("TD"), "K": ast.PdfInt(i)}
	}
	out := writeMade(t, 41, object)
	if packed := checkMade(t, out, 41, object); packed != 40 {
		t.Errorf("%d made objects packed, want the 40 small ones", packed)
	}
}

// TestWriteRewrite_LeavesMadeObjectsThatWouldGrow checks that a batch an
// object stream does not shrink is written directly, each object at its
// offset.
func TestWriteRewrite_LeavesMadeObjectsThatWouldGrow(t *testing.T) {
	t.Parallel()
	object := func(i int) ast.PdfObject { return ast.PdfInt(100 + i) }
	out := writeMade(t, 3, object)
	if packed := checkMade(t, out, 3, object); packed != 0 || strings.Contains(out, "/ObjStm") {
		t.Errorf("%d made objects packed, want none", packed)
	}
}

// TestObjStmBatch_LeavesOutWhatDoesNotFit checks that an object past the
// bound is refused before it is held, and that the batch keeps the objects it
// had.
func TestObjStmBatch_LeavesOutWhatDoesNotFit(t *testing.T) {
	t.Parallel()
	var b objStmBatch
	if err := b.add(t.Context(), 1, ast.PdfInt(12345), 16); err != nil {
		t.Fatal(err)
	}
	long := make(ast.PdfArray, 1000)
	if err := b.add(t.Context(), 2, long, 16); !errors.Is(err, errObjStmFull) {
		t.Fatalf("add = %v, want %v", err, errObjStmFull)
	}
	if len(b.nums) != 1 || string(b.body(0)) != "12345" || b.bodies.Cap() > 1024 {
		t.Errorf("batch of %v holding %q in %d bytes, want object 1 alone", b.nums, b.bodies.Bytes(), b.bodies.Cap())
	}
	if err := b.add(t.Context(), 3, ast.PdfInt(6789), 16); err != nil || string(b.body(1)) != "6789" {
		t.Errorf("add after a refusal = %v, body %q", err, b.body(1))
	}
}
