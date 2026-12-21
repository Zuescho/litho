package document

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
)

// TestUndefinedReferences_NextSkipsNamedNumbers pins that Next passes over
// exactly the numbers the set names and nothing else.
func TestUndefinedReferences_NextSkipsNamedNumbers(t *testing.T) {
	t.Parallel()

	u := &UndefinedReferences{}
	for _, n := range []int{40, 38, 37, 9999, 38} {
		u.add(n)
	}
	if want := []int{37, 38, 40, 9999}; !slices.Equal(u.low, want) || u.cut {
		t.Fatalf("set = %v cut %v, want %v uncut", u.low, u.cut, want)
	}
	for _, c := range []struct{ n, want int }{
		{36, 36}, {37, 39}, {39, 39}, {40, 41}, {41, 41}, {9998, 9998}, {9999, 10000},
	} {
		if got := u.Next(c.n); got != c.want {
			t.Errorf("Next(%d) = %d, want %d", c.n, got, c.want)
		}
	}
	var none *UndefinedReferences
	if got := none.Next(5); got != 5 {
		t.Errorf("nil set: Next(5) = %d, want 5", got)
	}
}

// TestUndefinedReferences_CutSetJumpsAboveTheHighest pins the bound: a set
// that names more numbers than it keeps holds the lowest, and a number past
// the last kept one jumps above the highest named, which no reference names.
func TestUndefinedReferences_CutSetJumpsAboveTheHighest(t *testing.T) {
	t.Parallel()

	u := &UndefinedReferences{}
	// Descending, so every number is kept before a lower one evicts it.
	for n := 100 + 3*maxKeptUndefinedReferences; n > 100; n -= 2 {
		u.add(n)
	}
	if len(u.low) != maxKeptUndefinedReferences || !u.cut {
		t.Fatalf("kept %d cut %v, want %d cut", len(u.low), u.cut, maxKeptUndefinedReferences)
	}
	if !slices.IsSorted(u.low) || u.low[0] != 102 {
		t.Fatalf("kept from %d, want the lowest, 102", u.low[0])
	}
	last := u.low[len(u.low)-1]
	if got := u.Next(101); got != 101 {
		t.Errorf("Next(101) = %d, want 101", got)
	}
	if got := u.Next(102); got != 103 {
		t.Errorf("Next(102) = %d, want 103", got)
	}
	if got := u.Next(last); got != u.highest+1 {
		t.Errorf("Next(%d), the last kept = %d, want %d past the highest named", last, got, u.highest+1)
	}
	if got := u.Next(u.highest + 5); got != u.highest+5 {
		t.Errorf("Next above the highest = %d, want it unchanged", got)
	}
}

// TestDocument_UndefinedReferencesNamesOnlyUndefinedAboveTheHighest pins
// what the walk gathers: references above the highest object, from objects
// and the trailer, and none to an object the file defines.
func TestDocument_UndefinedReferencesNamesOnlyUndefinedAboveTheHighest(t *testing.T) {
	t.Parallel()

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources 9999 0 R /Annots [7 0 R 4 0 R] >>",
		"<< /Title 12 0 R >>",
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
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R /Info 4 0 R /X 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	ctx := context.Background()
	doc, err := NewDocument(ctx, bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	u := doc.UndefinedReferences(ctx)
	if want := []int{6, 7, 12, 9999}; !slices.Equal(u.low, want) || u.cut || u.highest != 9999 {
		t.Errorf("set = %v cut %v highest %d, want %v uncut, highest 9999", u.low, u.cut, u.highest, want)
	}
	if again := doc.UndefinedReferences(ctx); again != u {
		t.Errorf("second call walked again: want the cached set")
	}
	if got := u.Next(doc.HighestObjectNumber(ctx) + 1); got != 5 {
		t.Errorf("first new number = %d, want 5", got)
	}
}
