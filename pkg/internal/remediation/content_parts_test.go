package remediation

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// letterheadArrayPDF returns a document of n pages whose /Contents are direct
// arrays naming object 3, a letterhead of letterhead, and a stream of the
// page's own drawing "(pN) Tj" after own, the letterhead first or, with last
// set, last. Page i is object 4+2i and its own stream the object after it;
// with structure set the catalog names a structure tree of objects 4 and 5,
// and the pages follow them.
func letterheadArrayPDF(n int, letterhead, own string, last, structure bool) []byte {
	stream := func(s string) string { return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s) }
	catalog := "<< /Type /Catalog /Pages 2 0 R >>"
	first := 4
	if structure {
		catalog = "<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>"
		first = 6
	}
	kids := make([]string, n)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", first+2*i)
	}
	objs := []string{
		catalog,
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n),
		stream(letterhead),
	}
	if structure {
		objs = append(objs, "<< /Type /StructTreeRoot /K 5 0 R >>", "<< /Type /StructElem /S /Document /P 4 0 R >>")
	}
	for i := range n {
		contents := fmt.Sprintf("[3 0 R %d 0 R]", first+2*i+1)
		if last {
			contents = fmt.Sprintf("[%d 0 R 3 0 R]", first+2*i+1)
		}
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %s >>", contents),
			stream(fmt.Sprintf("%s (p%d) Tj", own, i+1)))
	}
	return assemblePDF(objs)
}

// livePage returns the page dictionary at ref, read through alloc.
func livePage(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document, ref int) ast.PdfDict {
	t.Helper()
	if dict, ok := alloc.Pending()[ref].(ast.PdfDict); ok {
		return dict
	}
	dict, err := document.ResolveDict(context.Background(), doc, ast.PdfIndirectRef{ObjectNum: ref})
	if err != nil {
		t.Fatalf("resolving page %d: %v", ref, err)
	}
	return dict
}

// TestWalkContentStreams_RepairsALetterheadOnce walks pages whose direct
// /Contents arrays share a letterhead with a repair that drops BAD (see
// [contentParts]): the letterhead is read, repaired and written in place once,
// whatever the page count, each page's own stream once, every page keeps its
// array and draws the repair, and the repair's tally runs once for each stream
// of each page it changed, as each page's whole repair counted it. A page whose
// own stream ends inside an operation, its operands left for the letterhead
// after it, takes every page naming the letterhead back to the whole repair,
// each page writing a stream of its own, and so does a letterhead under
// [compliance.MinSharedPartBytes].
func TestWalkContentStreams_RepairsALetterheadOnce(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const n = 40
	drawing := strings.Repeat("0 0 m 10 10 l S\n", compliance.MinSharedPartBytes/16+1)
	for _, tc := range []struct {
		name       string
		letterhead string
		own        string
		last       bool
		byStreams  bool
	}{
		{"letterhead first", "q (head) Tj BAD Q " + drawing, "BAD", false, true},
		{"letterhead last", "q (head) Tj BAD Q " + drawing, "BAD", true, true},
		{"own stream cut inside an operation", "cm q (head) Tj BAD Q " + drawing, "", true, false},
		{"letterhead too small", "q (head) Tj BAD Q", "BAD", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := letterheadArrayPDF(n, tc.letterhead, tc.own, tc.last, false)
			if tc.name == "own stream cut inside an operation" {
				// One page only cuts its content inside an operation.
				data = bytes.Replace(data, []byte(" (p1) Tj"), []byte("1 2 3 4 "), 1)
			}
			doc, alloc := newTestDoc(t, data)
			repairs, recorded := 0, 0
			streams, err := walkContentStreams(ctx, alloc, doc, "test", func(_ context.Context, data []byte) ([]byte, func()) {
				repairs++
				if !bytes.Contains(data, []byte("BAD")) {
					return nil, nil
				}
				changes := bytes.Count(data, []byte("BAD"))
				return bytes.ReplaceAll(data, []byte("BAD"), nil), func() { recorded += changes }
			})
			if err != nil {
				t.Fatalf("walkContentStreams: %v", err)
			}
			wantRepairs, wantRecorded := n, n
			if tc.own == "BAD" {
				wantRecorded = 2 * n
			}
			if tc.byStreams {
				wantRepairs = n + 1
			}
			if repairs != wantRepairs || recorded != wantRecorded || streams != n {
				t.Errorf("%d repairs, %d recorded, %d streams, want %d, %d and %d", repairs, recorded, streams, wantRepairs, wantRecorded, n)
			}
			if _, written := alloc.Pending()[3]; written != tc.byStreams {
				t.Errorf("the letterhead written in place: %v, want %v", written, tc.byStreams)
			}
			for i := range n {
				dict := livePage(t, alloc, doc, 4+2*i)
				if _, isArray := dict["Contents"].(ast.PdfArray); isArray != tc.byStreams {
					t.Errorf("page %d /Contents %v, an array: %v, want %v", i+1, dict["Contents"], isArray, tc.byStreams)
				}
				data, err := liveContentBytes(ctx, alloc, doc, dict["Contents"])
				if err != nil {
					t.Fatalf("page %d content: %v", i+1, err)
				}
				if bytes.Contains(data, []byte("BAD")) || !bytes.Contains(data, []byte("(head) Tj")) {
					t.Errorf("page %d draws %q, want the repair of its letterhead", i+1, data)
				}
			}
		})
	}
}
