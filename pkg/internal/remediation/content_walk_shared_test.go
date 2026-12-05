package remediation

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// manyPagesSharedContentPDF returns a document of n pages whose /Contents is object 3,
// a stream drawing "(a) Tj BAD", and, when arrayPage is set, one more page
// whose /Contents is the direct array [3 0 R 4 0 R], object 4 drawing
// "(b) Tj". Its pages are objects 5 on.
func manyPagesSharedContentPDF(n int, arrayPage bool) []byte {
	stream := func(s string) string { return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s) }
	pages := n
	if arrayPage {
		pages++
	}
	kids := make([]string, pages)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", 5+i)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages),
		stream("(a) Tj BAD"),
		stream("(b) Tj"),
	}
	for range n {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 3 0 R >>")
	}
	if arrayPage {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents [3 0 R 4 0 R] >>")
	}
	return assemblePDF(objs)
}

// TestWalkContentStreams_RepairsASharedContentOnce walks pages that share
// one content stream with a repair that drops BAD: the stream is read and
// repaired once, whatever the page count, and every page draws the repair.
// When every page names the stream as its whole /Contents, the repair is
// written once at the stream's number, which every page then draws. When a
// page also names it in an array, the pages naming it whole still share one
// repair, written to a stream of each page's own, the array page gets the
// repair of its own content, the stream and the stream after it, and the
// shared stream stays as the document has it.
func TestWalkContentStreams_RepairsASharedContentOnce(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const n = 50
	for _, arrayPage := range []bool{false, true} {
		doc, alloc := newTestDoc(t, manyPagesSharedContentPDF(n, arrayPage))
		repairs, recorded := 0, 0
		streams, err := walkContentStreams(ctx, alloc, doc, "test", func(_ context.Context, data []byte) ([]byte, func()) {
			repairs++
			if !bytes.Contains(data, []byte("BAD")) {
				return nil, nil
			}
			return bytes.ReplaceAll(data, []byte("BAD"), nil), func() { recorded++ }
		})
		if err != nil {
			t.Fatalf("arrayPage=%v: walkContentStreams: %v", arrayPage, err)
		}
		pages, wantRepairs := n, 1
		if arrayPage {
			pages, wantRepairs = n+1, 2
		}
		if repairs != wantRepairs {
			t.Errorf("arrayPage=%v: %d pages repaired their content %d times, want %d", arrayPage, pages, repairs, wantRepairs)
		}
		if recorded != pages || streams != pages {
			t.Errorf("arrayPage=%v: recorded %d repairs and counted %d streams, want %d each, one a page", arrayPage, recorded, streams, pages)
		}
		_, sharedWritten := alloc.Pending()[3]
		if sharedWritten == arrayPage {
			t.Errorf("arrayPage=%v: the shared stream written in place: %v", arrayPage, sharedWritten)
		}
		for i := range pages {
			ref := ast.PdfIndirectRef{ObjectNum: 5 + i}
			dict, ok := alloc.Pending()[ref.ObjectNum].(ast.PdfDict)
			if !ok {
				dict, err = document.ResolveDict(ctx, doc, ref)
				if err != nil {
					t.Fatalf("resolving page %d: %v", i+1, err)
				}
			}
			data, err := liveContentBytes(ctx, alloc, doc, dict["Contents"])
			if err != nil {
				t.Fatalf("arrayPage=%v: page %d content: %v", arrayPage, i+1, err)
			}
			want := "(a) Tj"
			if i == n {
				want = "(b) Tj"
			}
			if bytes.Contains(data, []byte("BAD")) || !bytes.Contains(data, []byte(want)) {
				t.Errorf("arrayPage=%v: page %d draws %q, want the repair holding %s", arrayPage, i+1, data, want)
			}
		}
	}
}
