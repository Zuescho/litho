package compliance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// endingContext reports no error for its first after checks of Err, then
// context.Canceled, so a test can end a run at a chosen checkpoint.
type endingContext struct {
	context.Context
	checks atomic.Int64
	after  int64
}

func (c *endingContext) Err() error {
	if c.checks.Add(1) > c.after {
		return context.Canceled
	}
	return nil
}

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

// TestCheckObjHeaderByteFormat_StopsAtCancel pins that the header scan, which
// reads the bytes of every listed object, stops within a check interval of a
// cancel instead of reading the rest of the file.
func TestCheckObjHeaderByteFormat_StopsAtCancel(t *testing.T) {
	t.Parallel()
	const n = 3 * sweepCheckInterval
	// Two spaces after every object number: each header fails.
	doc := sweepDoc(t, fillerObjects(n), "%d  0 obj")
	all := checkObjHeaderByteFormat(context.Background(), doc, "PDF/A-2b")
	if len(all) != n+2 {
		t.Fatalf("live context: %d violations, want %d", len(all), n+2)
	}
	// The sweep looks at ctx once as it starts and once at its first entry,
	// so the third look, a check interval in, ends it.
	ctx := &endingContext{Context: context.Background(), after: 2}
	got := checkObjHeaderByteFormat(ctx, doc, "PDF/A-2b")
	if len(got) == 0 || len(got) > sweepCheckInterval {
		t.Fatalf("cancelled after the first interval: %d violations, want 1 to %d", len(got), sweepCheckInterval)
	}
}

// TestResolveAllObjects_ReportsCancel pins that the object sweep reports the
// cancel that stopped it, so the run returns the context's error before the
// check groups start on the ended context.
func TestResolveAllObjects_ReportsCancel(t *testing.T) {
	t.Parallel()
	doc := sweepDoc(t, fillerObjects(500), "%d 0 obj")
	if err := resolveAllObjects(context.Background(), doc, newObjectSweep(doc, nil, "PDF/A-2b")); err != nil {
		t.Fatalf("live context: %v", err)
	}
	ctx := &endingContext{Context: context.Background(), after: 3}
	if err := resolveAllObjects(ctx, doc, newObjectSweep(doc, nil, "PDF/A-2b")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled sweep: %v, want context.Canceled", err)
	}
}

// TestStructValueWalk_StopsBetweenKids pins that the walk of a /K array stops
// at the first kid after the context ends. A lookup on the ended context
// fails, so the walk read nothing more, but it went on to try every kid of an
// element listing every cell of a large table. The test counts the walk's
// looks at the context, not time.
func TestStructValueWalk_StopsBetweenKids(t *testing.T) {
	t.Parallel()
	const kids = 2000
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>", ""}
	refs := make([]string, kids)
	for i := range kids {
		refs[i] = fmt.Sprintf("%d 0 R", i+4)
		objs = append(objs, "<< /Type /StructElem /S /TD /P 3 0 R /Lang (en) >>")
	}
	objs[2] = fmt.Sprintf("<< /Type /StructElem /S /Table /K [%s] >>", strings.Join(refs, " "))
	doc := sweepDoc(t, objs, "%d 0 obj")
	table, err := document.ResolveDict(context.Background(), doc, ast.PdfIndirectRef{ObjectNum: 3})
	if err != nil {
		t.Fatal(err)
	}

	live := &structValueWalk{doc: doc, seen: make(map[int]bool)}
	live.children(context.Background(), propertyListSite{objNum: 3}, table, 0)
	if len(live.values) != 2*kids {
		t.Fatalf("live context: %d values, want %d", len(live.values), 2*kids)
	}
	ctx := &endingContext{Context: context.Background(), after: 100}
	w := &structValueWalk{doc: doc, seen: make(map[int]bool)}
	w.children(ctx, propertyListSite{objNum: 3}, table, 0)
	if len(w.values) >= kids {
		t.Fatalf("cancelled walk: %d values, want it to stop well before %d kids", len(w.values), kids)
	}
	// The walk ends at the check that first reports the cancel, and its
	// callers each look once more on the way out.
	if checks := ctx.checks.Load(); checks > ctx.after+10 {
		t.Fatalf("cancelled walk looked at the context %d times after it ended, want it to stop at the next kid", checks-ctx.after)
	}
}

// TestTypedRestatements_StopsAmongTypedValues pins that the reading of
// the typed values, one for each structure element and page of a file, looks
// at the context before it groups them by object and every
// sweepCheckInterval objects the values name.
func TestTypedRestatements_StopsAmongTypedValues(t *testing.T) {
	t.Parallel()
	typed := make([]typedValue, 2*sweepCheckInterval+1)
	doc := sweepDoc(t, fillerObjects(len(typed)), "%d 0 obj")
	for i := range typed {
		typed[i].site = propertyListSite{objNum: 3 + i}
	}
	ctx := &endingContext{Context: context.Background(), after: 1 << 40}
	typedRestatements(ctx, doc, typed, "PDF/A-2B")
	if checks := ctx.checks.Load(); checks != 4 {
		t.Fatalf("looked at the context %d times over %d typed values, want 4", checks, len(typed))
	}
}

// TestCheckFormatViolations_StopsAmongRecordedObjects pins that the reading
// of the format record, one entry for every object the file lists, looks at
// the context every sweepCheckInterval objects: a million objects read with
// no check, and the typed values grouped after them, held a cancelled
// validation for up to 80 ms.
func TestCheckFormatViolations_StopsAmongRecordedObjects(t *testing.T) {
	t.Parallel()
	checks := func(objects int) int64 {
		doc := sweepDoc(t, fillerObjects(objects), "%d 0 obj")
		ctx := &endingContext{Context: context.Background(), after: 1 << 40}
		checkFormatViolations(ctx, &validationCtx{doc: doc}, "PDF/A-2B", nil, nil)
		return ctx.checks.Load()
	}
	// fillerObjects(n) lists n+2 objects and the free entry 0.
	if few, many := checks(0), checks(2*sweepCheckInterval); many-few != 2 {
		t.Fatalf("looked at the context %d times over 3 entries and %d over %d, want 2 more", few, many, 2*sweepCheckInterval+3)
	}
}
