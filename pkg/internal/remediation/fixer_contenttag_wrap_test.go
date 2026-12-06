package remediation

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// wrapTestPDF builds a one-page tagged skeleton: catalog 1, pages 2, the page
// 3 whose /Contents is contents, the structure tree root 4 and its Document
// element 5, then extra as objects 6 onwards.
func wrapTestPDF(contents string, extra ...string) []byte {
	return buildStructPDF(append([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents " + contents + " >>",
		"<< /Type /StructTreeRoot /K 5 0 R >>",
		"<< /Type /StructElem /S /Document /P 4 0 R >>",
	}, extra...)...)
}

// plainStream returns the body of an unfiltered stream holding data.
func plainStream(data string) string {
	return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(data), data)
}

// flateStream returns the body of a FlateDecode stream holding data.
func flateStream(t *testing.T, data string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", buf.Len(), buf.Bytes())
}

// salvagedFlateStream returns the body of a FlateDecode stream holding data
// without its zlib checksum, which decodes whole but not sound
// ([filter.DecodeReport.Salvaged]).
func salvagedFlateStream(data string) string {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	// A bytes.Buffer grows without failing, so neither call can fail.
	_, _ = w.Write([]byte(data))
	_ = w.Close()
	body := buf.Bytes()[:buf.Len()-4]
	return fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", len(body), body)
}

// contentOps parses the content contentsObj names, read by read.
func contentOps(ctx context.Context, t *testing.T, read func(ast.PdfObject) ([]byte, error), contentsObj ast.PdfObject) []content.Operation {
	t.Helper()
	data, err := read(contentsObj)
	if err != nil {
		t.Fatalf("reading %v: %v", contentsObj, err)
	}
	ops, err := content.ParseStreamData(ctx, data)
	if err != nil {
		t.Fatalf("parsing %v: %v", contentsObj, err)
	}
	return ops
}

// TestFixContentTag_WrapsAroundThePageStreams pins that a page is tagged by
// two streams around the streams its /Contents names, whatever the shape of
// /Contents, when every condition of [arrayWrap] holds: the page's streams stay
// at their numbers with their filters and bytes, and the page reads the
// operations of the wrapped copy [wrapPageContent] would have written.
func TestFixContentTag_WrapsAroundThePageStreams(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		contents string
		extra    func(t *testing.T) []string
		streams  []int
	}{
		{
			name:     "one stream",
			contents: "6 0 R",
			extra:    func(*testing.T) []string { return []string{plainStream("0 0 m 10 10 l S")} },
			streams:  []int{6},
		},
		{
			name:     "one filtered stream",
			contents: "6 0 R",
			extra:    func(t *testing.T) []string { return []string{flateStream(t, "0 0 m 10 10 l S")} },
			streams:  []int{6},
		},
		{
			name:     "a direct array",
			contents: "[6 0 R 7 0 R]",
			extra: func(t *testing.T) []string {
				return []string{plainStream("q 1 0 0 rg"), flateStream(t, "0 0 10 10 re f Q")}
			},
			streams: []int{6, 7},
		},
		{
			name:     "an indirect array",
			contents: "8 0 R",
			extra: func(*testing.T) []string {
				return []string{plainStream("q 1 0 0 rg"), plainStream("0 0 10 10 re f Q"), "[6 0 R 7 0 R]"}
			},
			streams: []int{6, 7},
		},
		{
			name:     "an inline image in the last stream",
			contents: "[6 0 R 7 0 R]",
			extra: func(*testing.T) []string {
				return []string{plainStream("0 0 m 10 10 l S"), plainStream("q BI /W 1 /H 1 /CS /G /BPC 8 ID \x00 EI Q")}
			},
			streams: []int{6, 7},
		},
		{
			name:     "operands the closing operator takes",
			contents: "[6 0 R 7 0 R]",
			extra: func(*testing.T) []string {
				return []string{plainStream("0 0 m 10 10 l S"), plainStream("q Q 1 0 0 1 5 5")}
			},
			streams: []int{6, 7},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, wrapTestPDF(tc.contents, tc.extra(t)...))
			read := func(obj ast.PdfObject) ([]byte, error) { return liveContentBytes(ctx, alloc, doc, obj) }
			old := livePage(t, alloc, doc, 3)["Contents"]
			wrapped, ok := wrapPageContent(ctx, alloc, doc, old)
			if !ok {
				t.Fatal("no wrapped copy to compare with")
			}
			want, err := content.ParseStreamData(ctx, wrapped)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fixContentTag(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
				t.Fatalf("fixContentTag: %v", err)
			}
			arr, isArray := pendingDict(t, alloc, 3)["Contents"].(ast.PdfArray)
			if !isArray || len(arr) != len(tc.streams)+2 {
				t.Fatalf("page names %v, want its %d streams between two", pendingDict(t, alloc, 3)["Contents"], len(tc.streams))
			}
			for i, num := range tc.streams {
				if arr[i+1] != (ast.PdfIndirectRef{ObjectNum: num}) {
					t.Errorf("element %d is %v, want stream %d", i+1, arr[i+1], num)
				}
				if _, written := alloc.Pending()[num]; written {
					t.Errorf("stream %d was rewritten", num)
				}
			}
			if got := contentOps(ctx, t, read, arr); !sameOperations(got, want) {
				t.Errorf("page reads %v, want the wrapped copy's %v", got, want)
			}
		})
	}
}

// TestFixContentTag_WrapsACopyWhenAStreamCannotStay pins each condition of
// [arrayWrap]: a page whose streams fail one keeps its wrapped copy, a stream
// of its own, and its streams stay as they are.
func TestFixContentTag_WrapsACopyWhenAStreamCannotStay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		extra []string
	}{
		{name: "an element that is no stream", extra: []string{plainStream("0 0 m 10 10 l S"), "<< /Foo 1 >>"}},
		{name: "a stream that does not decode", extra: []string{plainStream("0 0 m 10 10 l S"), "<< /Length 5 /Filter /FlateDecode >>\nstream\nxxxxx\nendstream"}},
		{name: "an inline image before the last stream", extra: []string{plainStream("q BI /W 1 /H 1 /CS /G /BPC 8 ID \x00 EI Q"), plainStream("0 0 m S")}},
		{name: "an operation cut between two streams", extra: []string{plainStream("q 1 0 0 1 5 5"), plainStream("cm 0 0 m 10 10 l S Q")}},
		{name: "an undefined operator ending a stream", extra: []string{plainStream("0 0 m S zzop"), plainStream("0 0 m S")}},
		{name: "a string the page never closes", extra: []string{plainStream("0 0 m S"), plainStream("0 0 m S (dangling")}},
		{name: "a filter litho skips", extra: []string{plainStream("0 0 m S"), "<< /Length 7 /Filter [/Foo] >>\nstream\n0 0 m S\nendstream"}},
		{name: "an abbreviated filter name", extra: []string{plainStream("0 0 m S"), "<< /Length 7 /Filter /AHx >>\nstream\n3020533e\nendstream"}},
		{name: "parameters that do not match the chain", extra: []string{plainStream("0 0 m S"), "<< /Length 7 /DecodeParms [5] >>\nstream\n0 0 m S\nendstream"}},
		{name: "data whose checksum is missing", extra: []string{plainStream("0 0 m S"), salvagedFlateStream("0 0 m 10 10 l S")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, wrapTestPDF("[6 0 R 7 0 R]", tc.extra...))
			if _, err := fixContentTag(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
				t.Fatalf("fixContentTag: %v", err)
			}
			ref, ok := pendingDict(t, alloc, 3)["Contents"].(ast.PdfIndirectRef)
			if !ok {
				t.Fatalf("page names %v, want a wrapped copy", pendingDict(t, alloc, 3)["Contents"])
			}
			data, err := liveContentBytes(ctx, alloc, doc, ref)
			if err != nil || !bytes.HasPrefix(data, []byte(documentOpen)) {
				t.Errorf("wrapped copy reads %q (%v)", data, err)
			}
			for _, num := range []int{6, 7} {
				if _, written := alloc.Pending()[num]; written {
					t.Errorf("stream %d was rewritten", num)
				}
			}
		})
	}
}

// TestFixContentTag_LeavesAnEmptyStreamUntagged pins that a page whose one
// stream holds no byte is left as the wrapped copy leaves it: untagged, with
// nothing to wrap.
func TestFixContentTag_LeavesAnEmptyStreamUntagged(t *testing.T) {
	t.Parallel()
	doc, alloc := newTestDoc(t, wrapTestPDF("6 0 R", plainStream("")))
	if _, err := fixContentTag(context.Background(), alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentTag: %v", err)
	}
	if _, written := alloc.Pending()[3]; written {
		t.Errorf("page written as %v, want it left alone", alloc.Pending()[3])
	}
}

// TestFixContentTag_WrapKeepsSharedStreams pins that a stream two pages name,
// one whole and one in an array, and that one of them also draws as a form
// XObject, is wrapped around on both pages and never rewritten, so every
// object naming it draws it as before, and that the two streams opening and
// closing the sequence are the same on both pages.
func TestFixContentTag_WrapKeepsSharedStreams(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	form := "0 0 m 10 10 l S"
	doc, alloc := newTestDoc(t, buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 7 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Fm 7 0 R >> >> /Contents [7 0 R 8 0 R] >>",
		"<< /Type /StructTreeRoot /K 6 0 R >>",
		"<< /Type /StructElem /S /Document /P 5 0 R >>",
		fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Length %d >>\nstream\n%s\nendstream", len(form), form),
		plainStream("q /Fm Do Q"),
	))
	if _, err := fixContentTag(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentTag: %v", err)
	}
	p1, _ := pendingDict(t, alloc, 3)["Contents"].(ast.PdfArray)
	p2, _ := pendingDict(t, alloc, 4)["Contents"].(ast.PdfArray)
	seven := ast.PdfIndirectRef{ObjectNum: 7}
	if len(p1) != 3 || p1[1] != seven || len(p2) != 4 || p2[1] != seven || p2[2] != (ast.PdfIndirectRef{ObjectNum: 8}) {
		t.Fatalf("pages name %v and %v, want their streams between two", p1, p2)
	}
	if p1[0] != p2[0] || p1[2] != p2[3] {
		t.Errorf("pages open and close in %v %v and %v %v, want the same two streams", p1[0], p1[2], p2[0], p2[3])
	}
	for _, num := range []int{7, 8} {
		if _, written := alloc.Pending()[num]; written {
			t.Errorf("stream %d was rewritten", num)
		}
	}
}
