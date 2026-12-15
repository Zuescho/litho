package document

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"
)

// listedAndUnlistedPDF builds a document whose table lists a catalog, a page
// tree and listed integer objects, and whose body goes on to define one object
// past them that the table leaves out.
func listedAndUnlistedPDF(listed int) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>"}
	for i := range listed {
		objs = append(objs, fmt.Sprint(i))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	fmt.Fprintf(&b, "%d 0 obj\n<< /Unlisted true >>\nendobj\n", len(objs)+1)
	xrefAt := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefAt)
	return b.Bytes()
}

// TestAugmentXRef_CancelDuringHeaderReadsChangesNothing pins that the
// augmentation looks at its context while it compares what the scan found
// with the index, which reads the header of every listed object again, and
// that a cancel there leaves the index as it stood and the next run free to
// complete. The comparison comes after the scan of the whole file and ran to
// the end of a million-object file with the write lock held.
func TestAugmentXRef_CancelDuringHeaderReadsChangesNothing(t *testing.T) {
	t.Parallel()
	const listed = 3 * augmentCheckInterval
	data := listedAndUnlistedPDF(listed)
	unlisted := listed + 3

	// The checks of the scan alone; the next one belongs to the comparison.
	counting := &cancelAfterCtx{Context: context.Background(), after: math.MaxInt32}
	if _, err := scanIndirectObjects(counting, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	scanChecks := counting.calls.Load()

	doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.XRefEntry(unlisted); ok {
		t.Fatal("opening the document ran the augmentation")
	}
	ctx := &cancelAfterCtx{Context: context.Background(), after: scanChecks}
	if err := doc.AugmentXRef(ctx); err == nil {
		t.Fatal("a cancel during the comparison returned nil, want the cancellation")
	}
	if _, ok := doc.XRefEntry(unlisted); ok {
		t.Fatal("the cancelled run added the unlisted object")
	}
	if doc.XRefAugmented() {
		t.Fatal("the cancelled run reports the index augmented")
	}
	if err := doc.AugmentXRef(context.Background()); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if _, ok := doc.XRefEntry(unlisted); !ok {
		t.Fatal("the second run did not add the unlisted object")
	}
}
