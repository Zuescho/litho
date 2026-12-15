package mutations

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
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// endingContext reports no error for its first after checks of Err, then
// context.DeadlineExceeded, so a test can end a run at each of its checks.
type endingContext struct {
	context.Context
	checks atomic.Int64
	after  int64
}

func (c *endingContext) Err() error {
	if c.checks.Add(1) > c.after {
		return context.DeadlineExceeded
	}
	return nil
}

// taggedCheckBoxesPDF builds a tagged page holding n check boxes, each widget
// the object reference of a Form element of its own, the elements kids of one
// P element.
func taggedCheckBoxesPDF(n int) []byte {
	// 1 catalog, 2 pages, 3 page, 4 root, 5 P, 6 parent tree, 7 and 8 the
	// appearances, then a widget and a Form element per box.
	objs := make([]string, 8, 8+2*n)
	var annots, forms, nums []string
	for i := range n {
		widget, form := 9+2*i, 10+2*i
		annots = append(annots, fmt.Sprintf("%d 0 R", widget))
		forms = append(forms, fmt.Sprintf("%d 0 R", form))
		nums = append(nums, fmt.Sprintf("%d %d 0 R", i+1, form))
		x := 20 + (i%20)*25
		y := 40 + (i/20)*25
		objs = append(objs,
			fmt.Sprintf("<< /Type /Annot /Subtype /Widget /FT /Btn /T (cb%d) /V /Yes /AS /Yes /F 4 /P 3 0 R /Rect [%d %d %d %d] /StructParent %d /AP << /N << /Yes 7 0 R /Off 8 0 R >> >> >>", i, x, y, x+12, y+12, i+1),
			fmt.Sprintf("<< /Type /StructElem /S /Form /P 5 0 R /Pg 3 0 R /K << /Type /OBJR /Obj %d 0 R /Pg 3 0 R >> >>", widget))
	}
	objs[0] = fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /MarkInfo << /Marked true >> /AcroForm << /Fields [%s] >> >>", strings.Join(annots, " "))
	objs[1] = "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"
	objs[2] = fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /StructParents 0 /Annots [%s] >>", strings.Join(annots, " "))
	objs[3] = fmt.Sprintf("<< /Type /StructTreeRoot /K 5 0 R /ParentTree 6 0 R /ParentTreeNextKey %d >>", n+1)
	objs[4] = fmt.Sprintf("<< /Type /StructElem /S /P /P 4 0 R /K [%s] >>", strings.Join(forms, " "))
	objs[5] = fmt.Sprintf("<< /Nums [0 [] %s] >>", strings.Join(nums, " "))
	objs[6] = "<< /Type /XObject /Subtype /Form /BBox [0 0 12 12] /Length 16 >>\nstream\n0 g 2 2 8 8 re f\nendstream"
	objs[7] = "<< /Type /XObject /Subtype /Form /BBox [0 0 12 12] /Length 0 >>\nstream\n\nendstream"

	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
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
	return b.Bytes()
}

// TestFlattenTagsCommit_StopsAmongOwners pins that the rewrite of the
// structure elements a flatten changed looks at the context at each element and
// fails with its error. A form holds an element for each widget, and the loop
// over them ran to the last one after a cancel, passing over each element whose
// lookup the cancel failed, and the commit then reported success.
func TestFlattenTagsCommit_StopsAmongOwners(t *testing.T) {
	t.Parallel()
	const boxes = 30
	data := taggedCheckBoxesPDF(boxes)
	commit := func(ctx context.Context) (*writer.ObjAllocator, error) {
		bg := context.Background()
		doc, err := document.NewDocument(bg, bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatal(err)
		}
		alloc := writer.NewObjAllocator(doc.HighestObjectNumber(bg))
		catalogRef := ast.PdfIndirectRef{ObjectNum: 1}
		catalog, err := document.ResolveDict(bg, doc, catalogRef)
		if err != nil {
			t.Fatal(err)
		}
		tags := newFlattenTags(bg, alloc, doc, catalogRef, catalog)
		tags.load(bg, alloc, doc)
		if !tags.usable {
			t.Fatal("the fixture's parent tree does not read whole")
		}
		for i := range boxes {
			tags.kids[10+2*i] = map[int]ast.PdfObject{9 + 2*i: ast.PdfInt(i)}
		}
		return alloc, tags.commit(ctx, alloc, doc)
	}

	alloc, err := commit(context.Background())
	if err != nil {
		t.Fatalf("live context: %v", err)
	}
	if elem, _ := alloc.Pending()[10].(ast.PdfDict); fmt.Sprint(elem["K"]) != "[0]" {
		t.Fatalf("live context: Form element 10 /K = %v, want [0], the replacement", elem["K"])
	}
	// The commit looks at ctx once as it starts.
	ctx := &endingContext{Context: context.Background(), after: 1}
	if _, err := commit(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ended at the first element: %v, want context.DeadlineExceeded", err)
	}
}

// TestFlattenForm_DeadlineNeverLeavesAHalfFlattenedTree pins that a flatten
// whose context ends at any of its checks either fails with the context's
// error or rewrites every Form element the flatten emptied of its widget. A
// lookup the deadline failed read as the document's own state: an unreadable
// structure root as an untagged document, which flattened the widgets and left
// the Form elements naming them, and an unreadable appearance as a widget
// litho cannot draw, which failed as the document's fault.
func TestFlattenForm_DeadlineNeverLeavesAHalfFlattenedTree(t *testing.T) {
	t.Parallel()
	const boxes = 4
	data := taggedCheckBoxesPDF(boxes)
	sawDeadline := false
	for after := int64(0); ; after++ {
		doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatal(err)
		}
		alloc := writer.NewObjAllocator(doc.HighestObjectNumber(context.Background()))
		ctx := &endingContext{Context: context.Background(), after: after}
		err = FlattenFormWith(ctx, alloc, doc, FlattenOptions{})
		if err != nil {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("ending after %d checks: %v, want context.DeadlineExceeded", after, err)
			}
			sawDeadline = true
			continue
		}
		for i := range boxes {
			num := 10 + 2*i
			elem, ok := alloc.Pending()[num].(ast.PdfDict)
			if !ok {
				t.Fatalf("ending after %d checks: the flatten succeeded and left Form element %d unwritten", after, num)
			}
			if kid, ok := elem["K"].(ast.PdfDict); ok && kid["Type"] == ast.PdfName("OBJR") {
				t.Fatalf("ending after %d checks: the flatten succeeded and Form element %d still names its widget", after, num)
			}
		}
		if ctx.checks.Load() <= after {
			if !sawDeadline {
				t.Fatal("the flatten never checked its context")
			}
			return
		}
	}
}
