package pdf

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// countingReaderAt counts the bytes read through it.
type countingReaderAt struct {
	r    io.ReaderAt
	read atomic.Int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.read.Add(int64(n))
	return n, err
}

// splitSourcePDF returns a tagged document of n pages: each has a paragraph in
// the structure tree, a link to the next page through a named destination, a
// form field, an outline item and a page label.
func splitSourcePDF(n int) []byte {
	const perPage = 5
	at := func(page, what int) int { return 7 + page*perPage + what }
	var kids, elems, nums, names, fields, labels strings.Builder
	objs := make([]string, 6, 6+n*perPage)
	for i := range n {
		page, content, elem, link, item := at(i, 0), at(i, 1), at(i, 2), at(i, 3), at(i, 4)
		fmt.Fprintf(&kids, "%d 0 R ", page)
		fmt.Fprintf(&elems, "%d 0 R ", elem)
		fmt.Fprintf(&nums, "%d [%d 0 R] ", i, elem)
		fmt.Fprintf(&names, "(p%06d) [%d 0 R /Fit] ", i, page)
		fmt.Fprintf(&fields, "<< /FT /Tx /T (f%d) /Kids [] >> ", i)
		fmt.Fprintf(&labels, "%d << /S /D /St %d >> ", i, i+3)
		siblings := ""
		if i > 0 {
			siblings += fmt.Sprintf("/Prev %d 0 R ", at(i-1, 4))
		}
		if i < n-1 {
			siblings += fmt.Sprintf("/Next %d 0 R ", at(i+1, 4))
		}
		text := fmt.Sprintf("/P << /MCID 0 >> BDC BT (Page %d) Tj ET EMC", i+1)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /StructParents %d /Annots [%d 0 R] >>", content, i, link),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(text), text),
			fmt.Sprintf("<< /Type /StructElem /S /P /P 3 0 R /Pg %d 0 R /K 0 >>", page),
			fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [0 0 9 9] /Dest (p%06d) >>", (i+1)%n),
			fmt.Sprintf("<< /Title (Page %d) /Parent 4 0 R /Dest [%d 0 R /Fit] %s>>", item, page, siblings),
		)
	}
	objs[0] = "<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R /Outlines 4 0 R" +
		" /Names << /Dests 5 0 R >> /AcroForm 6 0 R /PageLabels << /Nums [" + labels.String() + "] >> >>"
	objs[1] = fmt.Sprintf("<< /Type /Pages /Count %d /MediaBox [0 0 200 200] /Kids [%s] >>", n, kids.String())
	objs[2] = fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] /ParentTree << /Nums [%s] >> /ParentTreeNextKey %d >>", elems.String(), nums.String(), n)
	objs[3] = fmt.Sprintf("<< /Type /Outlines /First %d 0 R /Last %d 0 R /Count %d >>", at(0, 4), at(n-1, 4), n)
	objs[4] = "<< /Names [" + names.String() + "] >>"
	objs[5] = "<< /Fields [" + fields.String() + "] >>"
	return buildPDF(objs)
}

// TestSplit_LaterSplitsReadTheirOwnPages pins that the splits of one Reader
// read the whole document once: each one after the first reads the pages it
// writes, however long the document is.
func TestSplit_LaterSplitsReadTheirOwnPages(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := splitSourcePDF(600)
	source := &countingReaderAt{r: bytes.NewReader(data)}
	r, err := Open(ctx, source, int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	split := func(page int) int64 {
		before := source.read.Load()
		if _, err := NewPipeline().Open(r).Split([]int{page}).WriteTo(ctx, io.Discard); err != nil {
			t.Fatalf("splitting page %d: %v", page, err)
		}
		return source.read.Load() - before
	}
	split(1)
	for _, page := range []int{2, 300, 600} {
		if read := split(page); read > int64(len(data)/5) {
			t.Errorf("splitting page %d read %d bytes of a document of %d", page, read, len(data))
		}
	}
}

// TestSplit_ConcurrentSplitsOfOneReader pins that splits running at once on one
// Reader each write what a split of a Reader of its own writes.
func TestSplit_ConcurrentSplitsOfOneReader(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := splitSourcePDF(40)
	open := func() *Reader {
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		return r
	}
	parts := make([][]int, 0, 40)
	for page := 1; page <= 40; page++ {
		parts = append(parts, []int{page, page%40 + 1, page})
	}
	want := make([][]byte, len(parts))
	for i, pages := range parts {
		var out bytes.Buffer
		if err := Split(ctx, open(), pages, &out); err != nil {
			t.Fatalf("Split %v: %v", pages, err)
		}
		want[i] = out.Bytes()
	}

	shared := open()
	var wg sync.WaitGroup
	for i, pages := range parts {
		wg.Go(func() {
			var out bytes.Buffer
			if err := Split(ctx, shared, pages, &out); err != nil {
				t.Errorf("Split %v: %v", pages, err)
				return
			}
			if !bytes.Equal(out.Bytes(), want[i]) {
				t.Errorf("Split %v beside other splits differs from a split alone", pages)
			}
		})
	}
	wg.Wait()
}

// TestSplit_CancelledSplitLeavesTheReaderUsable pins that a split whose
// context is done returns its error, and that the next split of the Reader
// writes what a first one writes.
func TestSplit_CancelledSplitLeavesTheReaderUsable(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := splitSourcePDF(20)
	var outputs [2]bytes.Buffer
	for i := range outputs {
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if i == 0 {
			done, cancel := context.WithCancel(ctx)
			cancel()
			if err := Split(done, r, []int{3}, io.Discard); err == nil {
				t.Fatal("a split under a done context succeeded")
			}
		}
		if err := Split(ctx, r, []int{3}, &outputs[i]); err != nil {
			t.Fatalf("Split: %v", err)
		}
	}
	if !bytes.Equal(outputs[0].Bytes(), outputs[1].Bytes()) {
		t.Error("the split after a cancelled one differs from a first split")
	}
}
