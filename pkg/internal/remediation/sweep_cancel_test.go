package remediation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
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

// TestClassify_StopsOnceDone pins that matching the violations to the fixers,
// which reads every distinct violation once a fixer, returns the context's
// error once the context ends instead of a plan, and looks at the context
// while it gathers the distinct violations and among those of one fixer: a
// file whose million objects each fail a rule states a million distinct
// violations, and one fixer matching them ran past a second.
func TestClassify_StopsOnceDone(t *testing.T) {
	t.Parallel()
	v := compliance.Violation{Rule: compliance.Rule_19005_2_6_1_7_1_t02, Context: "object 3"}
	plan, err := classify(context.Background(), []compliance.Violation{v})
	if err != nil || len(plan) == 0 {
		t.Fatalf("live context: %d plan entries, err %v, want a plan", len(plan), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if plan, err := classify(ctx, []compliance.Violation{v}); !errors.Is(err, context.Canceled) || plan != nil {
		t.Fatalf("ended context: %d plan entries, err %v, want none and context.Canceled", len(plan), err)
	}

	many := make([]compliance.Violation, 2*classifyCheckInterval+1)
	for i := range many {
		many[i] = compliance.Violation{Rule: v.Rule, Context: fmt.Sprintf("object %d", i)}
	}
	counting := &endingContext{Context: context.Background(), after: math.MaxInt64}
	if _, err := classify(counting, many); err != nil {
		t.Fatal(err)
	}
	if checks, want := counting.checks.Load(), int64(3*(len(registry)+1)); checks != want {
		t.Fatalf("classify looked at the context %d times, want %d: three times while gathering and a fixer for %d distinct violations", checks, want, len(many))
	}
}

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
