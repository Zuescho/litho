package remediation

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestFixContentTag_WrapsALetterheadArrayInPlace pins that pages whose direct
// /Contents arrays share a letterhead are tagged by two streams around the
// array, one that opens the marked-content sequence and one that closes it,
// written once for every page (see [arrayWrap]): the letterhead and every
// page's own stream stay at their numbers, and the page reads the operators
// the whole wrap writes. A page whose last stream ends in an unterminated
// string is wrapped whole.
func TestFixContentTag_WrapsALetterheadArrayInPlace(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const n = 6
	data := letterheadArrayPDF(n, "q "+strings.Repeat("0 0 m 10 10 l S\n", compliance.MinSharedPartBytes/16+1)+"Q", "0 0 1 rg", false, true)
	data = bytes.Replace(data, []byte("0 0 1 rg (p6) Tj"), []byte("0 0 1 rg (p6  Tj"), 1)
	doc, alloc := newTestDoc(t, data)
	if _, err := fixContentTag(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentTag: %v", err)
	}
	var opens, ends ast.PdfObject
	for i := range n {
		pageNum := 6 + 2*i
		dict := pendingDict(t, alloc, pageNum)
		got, err := liveContentBytes(ctx, alloc, doc, dict["Contents"])
		if err != nil {
			t.Fatalf("page %d content: %v", i+1, err)
		}
		if !bytes.HasPrefix(got, []byte("/Document <</MCID 0>> BDC")) || !bytes.Contains(got, []byte("\nEMC\n")) {
			t.Errorf("page %d reads %q, want it wrapped", i+1, got)
		}
		arr, isArray := dict["Contents"].(ast.PdfArray)
		if i == n-1 {
			if isArray {
				t.Errorf("page %d, its string unterminated, names %v, want a stream of its own", i+1, arr)
			}
			continue
		}
		want := ast.PdfArray{nil, ast.PdfIndirectRef{ObjectNum: 3}, ast.PdfIndirectRef{ObjectNum: pageNum + 1}, nil}
		if !isArray || len(arr) != len(want) || arr[1] != want[1] || arr[2] != want[2] {
			t.Fatalf("page %d names %v, want the letterhead and its own stream between two streams", i+1, dict["Contents"])
		}
		if i == 0 {
			opens, ends = arr[0], arr[3]
		} else if arr[0] != opens || arr[3] != ends {
			t.Errorf("page %d wraps its array in %v and %v, page 1 in %v and %v, want the same two streams", i+1, arr[0], arr[3], opens, ends)
		}
	}
	if _, written := alloc.Pending()[3]; written {
		t.Error("the letterhead was rewritten")
	}
}
