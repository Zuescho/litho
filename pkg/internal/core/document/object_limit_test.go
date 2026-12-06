package document

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// objectLimitDoc builds a document whose object 2 is a dictionary of kids
// direct kids, and whose object stream 4 stores the same dictionary as object
// 3. The table lists object 3 as a plain null, so a test reads the stored copy
// from the stream itself.
func objectLimitDoc(t *testing.T, kids int) []byte {
	t.Helper()
	var b strings.Builder
	b.WriteString("<< /Kids [")
	for i := range kids {
		fmt.Fprintf(&b, "<< /T (k%d) >>", i)
	}
	b.WriteString("] >>")
	body := b.String()

	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	if _, err := w.Write([]byte("3 0 " + body)); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	stm := fmt.Sprintf("<< /Type /ObjStm /N 1 /First 4 /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream", z.Len(), z.Bytes())

	return limitsDocBytes("<< /Type /Catalog /Pages 5 0 R >>", body, "null", stm, "<< /Type /Pages /Kids [] /Count 0 >>")
}

// TestResolve_ObjectPastTheBoundReadsAsDamaged pins what a caller sees of an
// object whose parse would hold more than [limits.MaxObjectBytes]: resolving
// it fails with ErrMalformedPDF, as an object the file cuts short does, and
// so does reading it from an object stream. The bound moves with
// MaxStreamBytes: a budget four times what the object holds reads it.
func TestResolve_ObjectPastTheBoundReadsAsDamaged(t *testing.T) {
	t.Parallel()
	// 100,000 kids of one entry: about 37 MB parsed, past the 16 MiB floor
	// of the bound.
	data := objectLimitDoc(t, 100_000)
	ctx := context.Background()

	small := models.Limits{MaxStreamBytes: 64 << 20}
	if got := limits.MaxObjectBytes(small); got != 16<<20 {
		t.Fatalf("the bound under a 64 MiB stream budget is %d, want its 16 MiB floor", got)
	}
	doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, WithLimits(small))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	if _, err := doc.Resolve(ctx, ast.PdfIndirectRef{ObjectNum: 2}); !errors.Is(err, ErrMalformedPDF) || !errors.Is(err, parser.ErrObjectTooLarge) {
		t.Errorf("resolving the plain object returned %v, want ErrMalformedPDF and ErrObjectTooLarge", err)
	}
	if _, _, err := doc.extractFromObjectStream(ctx, 4, 0, 3, nil, false); !errors.Is(err, parser.ErrObjectTooLarge) {
		t.Errorf("reading the packed object returned %v, want ErrObjectTooLarge", err)
	}
	stm, err := ResolveStream(ctx, doc, ast.PdfIndirectRef{ObjectNum: 4})
	if err != nil {
		t.Fatalf("ResolveStream: %v", err)
	}
	if objs, err := doc.DecodeObjectStream(ctx, 4, stm); err != nil || len(objs) != 0 {
		t.Errorf("DecodeObjectStream returned %d objects, %v; want the refused object left out", len(objs), err)
	}

	large := models.Limits{MaxStreamBytes: 256 << 20}
	doc, err = NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, WithLimits(large))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	obj, err := doc.Resolve(ctx, ast.PdfIndirectRef{ObjectNum: 2})
	if err != nil {
		t.Fatalf("under a 256 MiB stream budget the object failed: %v", err)
	}
	if kids, _ := obj.(ast.PdfDict)["Kids"].(ast.PdfArray); len(kids) != 100_000 {
		t.Errorf("the object read %d kids, want 100,000", len(kids))
	}
	if _, _, err := doc.extractFromObjectStream(ctx, 4, 0, 3, nil, false); err != nil {
		t.Errorf("under a 256 MiB stream budget the packed object failed: %v", err)
	}
}

// TestResolve_DenseReferencesStayWithinTheBound pins that an object of many
// references, which hold little each, reads under the default budget: a
// structure tree's /ParentTree written as one flat /Nums with an array of
// references a page, as LibreOffice writes it, for 2,000 pages of 300
// marked-content items, 600,000 references in 6.9 MB of syntax.
//
// # Corpus evidence
//
//   - probe, txt: Gotenberg 9.10.3 converting a text file with nativePdfua
//     writes its /ParentTree as one object /Nums [0 [5 0 R 6 0 R ...] 1 [...]],
//     uncompressed, about 8 bytes a reference.
func TestResolve_DenseReferencesStayWithinTheBound(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("<< /Nums [")
	ref := 3
	for page := range 2000 {
		fmt.Fprintf(&b, "%d [", page)
		for range 300 {
			fmt.Fprintf(&b, "%d 0 R ", 100000+ref)
			ref++
		}
		b.WriteString("]\n")
	}
	b.WriteString("] >>")
	data := limitsDocBytes("<< /Type /Catalog /Pages 3 0 R >>", b.String(), "<< /Type /Pages /Kids [] /Count 0 >>")
	ctx := context.Background()
	doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	obj, err := doc.Resolve(ctx, ast.PdfIndirectRef{ObjectNum: 2})
	if err != nil {
		t.Fatalf("a /ParentTree of 600,000 references in %d bytes failed: %v", b.Len(), err)
	}
	held := ast.ValueBytes(obj)
	if limit := limits.MaxObjectBytes(models.Limits{}); held > limit/2 {
		t.Errorf("the tree holds %d bytes, more than half the %d bytes bound", held, limit)
	}
}

// TestResolve_ObjectPastTheBoundIsParsedOnce pins that an object refused
// for its size is refused from then on without parsing it again: each parse
// reads up to the bound, so a document naming the object many times would
// otherwise pay that bound at each name.
func TestResolve_ObjectPastTheBoundIsParsedOnce(t *testing.T) {
	t.Parallel()
	data := objectLimitDoc(t, 100_000)
	ctx := context.Background()
	src := &countingReaderAt{r: bytes.NewReader(data), reads: map[[2]int64]int{}}
	doc, err := NewDocument(ctx, src, int64(len(data)), nil, WithLimits(models.Limits{MaxStreamBytes: 64 << 20}))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	ref := ast.PdfIndirectRef{ObjectNum: 2}
	_, first := doc.Resolve(ctx, ref)
	if !errors.Is(first, parser.ErrObjectTooLarge) {
		t.Fatalf("resolving the object returned %v, want ErrObjectTooLarge", first)
	}
	src.mu.Lock()
	clear(src.reads)
	src.mu.Unlock()
	for range 10 {
		if _, err := doc.Resolve(ctx, ref); err == nil || err.Error() != first.Error() {
			t.Fatalf("resolving the object again returned %v, want %v", err, first)
		}
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.reads) != 0 {
		t.Errorf("resolving the refused object again read the file %d times", len(src.reads))
	}
}

// TestCheckFormat_RecordKeepsTheFirstOfEachClass pins what the record of
// format violations holds for a document whose objects each hold 200,000
// odd hex strings (ISO 19005-2, 6.1.6 t1): the first
// [limits.MaxViolationsPerRule] of the document, all in the lowest object,
// and an exact count of the others on each object, whatever order the objects
// are parsed in; and that a caller visiting an object's findings gets every
// one of them.
func TestCheckFormat_RecordKeepsTheFirstOfEachClass(t *testing.T) {
	t.Parallel()
	const n = 200_000
	strs := "[" + strings.Repeat("<0>", n) + "]"
	data := limitsDocBytes("<< /Type /Catalog /Pages 5 0 R >>", strs, strs, strs, "<< /Type /Pages /Kids [] /Count 0 >>")
	ctx := context.Background()
	for _, order := range [][]int{{2, 3, 4}, {4, 3, 2}} {
		doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatalf("NewDocument: %v", err)
		}
		doc.SetComplianceMode(true)
		for _, num := range order {
			obj, err := doc.Resolve(ctx, ast.PdfIndirectRef{ObjectNum: num})
			if err != nil {
				t.Fatalf("resolving object %d: %v", num, err)
			}
			if got := len(obj.(ast.PdfArray)); got != n {
				t.Fatalf("object %d read %d strings, want %d", num, got, n)
			}
		}
		total := 0
		for _, num := range []int{2, 3, 4} {
			kept, dropped := doc.ObjectFormatRecord(num)
			want := 0
			if num == 2 {
				want = limits.MaxViolationsPerRule
			}
			if len(kept) != want {
				t.Errorf("order %v: object %d keeps %d violations, want %d", order, num, len(kept), want)
			}
			total += len(kept) + dropped[parser.ErrHexStringOddDigits]
		}
		if total != 3*n {
			t.Errorf("order %v: the record counts %d violations, want %d", order, total, 3*n)
		}
		visited := 0
		doc.VisitObjectFormatViolations(ctx, 3, func(v error) {
			if errors.Is(v, parser.ErrHexStringOddDigits) {
				visited++
			}
		})
		if visited != n {
			t.Errorf("order %v: visiting object 3 gave %d violations, want %d", order, visited, n)
		}
	}
}
