package remediation

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
)

// denseContent is page content FlateDecode shrinks.
var denseContent = []byte(strings.Repeat("0 0 m 10 10 l S\n", 200))

// TestQueuedContent_CompressesRewrittenContent pins that every place
// remediation queues page content it decoded and rewrote queues it compressed
// with FlateDecode, decoding to the bytes it rewrote, so that neither the
// allocator nor the output holds the decoded bytes: a stream repaired in place,
// a stream of the page's own, a stream or array the page's /Contents names
// rewritten whole, a direct array rewritten into its first stream, and the
// wrapped copy of content tagging.
func TestQueuedContent_CompressesRewrittenContent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dangling := string(denseContent) + "(dangling"
	for _, tc := range []struct {
		name     string
		contents string
		extra    []string
		queue    func(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document) ast.PdfObject
		want     string
	}{
		{
			name:     "a stream repaired in place",
			contents: "6 0 R",
			extra:    []string{flateStream(t, "q Q")},
			queue: func(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document) ast.PdfObject {
				stream, _ := liveStream(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 6})
				if !replaceDecodedStream(alloc, new(writer.Deflater), doc, ast.PdfIndirectRef{ObjectNum: 6}, stream.Dict, denseContent) {
					t.Fatal("the repair was not queued")
				}
				return alloc.Pending()[6]
			},
		},
		{
			name:     "a stream of the page's own",
			contents: "[6 0 R]",
			extra:    []string{plainStream("q Q")},
			queue: func(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document) ast.PdfObject {
				page := firstPage(t, ctx, doc)
				sharing := pageContentSharing(ctx, alloc, doc, []*document.Page{page})
				if err := sharing.writeOwnContentStream(ctx, alloc, new(writer.Deflater), doc, denseContent, 1); err != nil {
					t.Fatal(err)
				}
				return pendingDict(t, alloc, 3)["Contents"]
			},
		},
		{
			name:     "a stream rewritten whole",
			contents: "6 0 R",
			extra:    []string{plainStream("q Q")},
			queue: func(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document) ast.PdfObject {
				if err := replaceContentStream(ctx, alloc, new(writer.Deflater), doc, nil, ast.PdfIndirectRef{ObjectNum: 6}, denseContent, 1); err != nil {
					t.Fatal(err)
				}
				return alloc.Pending()[6]
			},
		},
		{
			name:     "an indirect array rewritten whole",
			contents: "8 0 R",
			extra:    []string{plainStream("q"), plainStream("Q"), "[6 0 R 7 0 R]"},
			queue: func(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document) ast.PdfObject {
				if err := replaceContentStream(ctx, alloc, new(writer.Deflater), doc, nil, ast.PdfIndirectRef{ObjectNum: 8}, denseContent, 1); err != nil {
					t.Fatal(err)
				}
				arr, _ := alloc.Pending()[8].(ast.PdfArray)
				if len(arr) != 1 {
					t.Fatalf("array queued as %v", alloc.Pending()[8])
				}
				return arr[0]
			},
		},
		{
			name:     "a direct array rewritten into its first stream",
			contents: "[6 0 R 7 0 R]",
			extra:    []string{plainStream("q"), plainStream("Q")},
			queue: func(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document) ast.PdfObject {
				arr := ast.PdfArray{ast.PdfIndirectRef{ObjectNum: 6}, ast.PdfIndirectRef{ObjectNum: 7}}
				if err := replaceContentArrayStreams(alloc, new(writer.Deflater), doc, arr, denseContent, 1); err != nil {
					t.Fatal(err)
				}
				return alloc.Pending()[6]
			},
		},
		{
			name:     "the wrapped copy of content tagging",
			contents: "6 0 R",
			extra:    []string{plainStream(dangling)},
			queue: func(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document) ast.PdfObject {
				if _, err := fixContentTag(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
					t.Fatal(err)
				}
				return pendingDict(t, alloc, 3)["Contents"]
			},
			want: documentOpen + strings.TrimRight(string(denseContent), "\n") + documentClose,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, wrapTestPDF(tc.contents, tc.extra...))
			obj := tc.queue(t, alloc, doc)
			if ref, ok := obj.(ast.PdfIndirectRef); ok {
				obj = alloc.Pending()[ref.ObjectNum]
			}
			s, ok := obj.(ast.PdfStream)
			if !ok {
				t.Fatalf("queued %T, want a stream", obj)
			}
			raw, err := s.Bytes(ctx)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := filter.DecodeStream(ctx, s)
			if err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if want == "" {
				want = string(denseContent)
			}
			if s.Dict["Filter"] != ast.PdfName("FlateDecode") || len(raw) >= len(decoded) || s.Dict["Length"] != ast.PdfInt(len(raw)) {
				t.Errorf("queued %v holding %d bytes for %d decoded, want it compressed", s.Dict, len(raw), len(decoded))
			}
			if string(decoded) != want {
				t.Errorf("queued content decodes to %q, want %q", decoded, want)
			}
		})
	}
}

// TestQueuedContent_LeavesWhatCompressionDoesNotShrink pins that rewritten
// content compression would not shrink is queued as it is, as the writer
// leaves such a stream ([writer.CompressedStream]).
func TestQueuedContent_LeavesWhatCompressionDoesNotShrink(t *testing.T) {
	t.Parallel()
	doc, alloc := newTestDoc(t, wrapTestPDF("6 0 R", flateStream(t, string(denseContent))))
	stream, _ := liveStream(context.Background(), alloc, doc, ast.PdfIndirectRef{ObjectNum: 6})
	if !replaceDecodedStream(alloc, new(writer.Deflater), doc, ast.PdfIndirectRef{ObjectNum: 6}, stream.Dict, []byte("q Q")) {
		t.Fatal("the repair was not queued")
	}
	s, _ := alloc.Pending()[6].(ast.PdfStream)
	raw, err := s.Bytes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, filtered := s.Dict["Filter"]; filtered || !bytes.Equal(raw, []byte("q Q")) {
		t.Errorf("queued %v holding %q, want q Q unfiltered", s.Dict, raw)
	}
}
