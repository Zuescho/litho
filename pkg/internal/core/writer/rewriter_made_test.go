package writer

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestWriteRewrite_MakesObjectsInNumberOrder checks that the objects of a
// made range are asked for one at a time and written among the pending
// ones in number order, and that a number both pending and made is
// refused.
func TestWriteRewrite_MakesObjectsInNumberOrder(t *testing.T) {
	t.Parallel()
	alloc := NewObjAllocator(0)
	alloc.AllocAt(1, ast.PdfDict{"Type": ast.PdfName("Catalog"), "Pages": ast.PdfIndirectRef{ObjectNum: 5}})
	alloc.AllocAt(5, ast.PdfDict{"Type": ast.PdfName("Pages"), "Kids": ast.PdfArray{}, "Count": ast.PdfInt(0)})
	var asked []int
	made := []MadeRange{{First: 2, Count: 3, Object: func(_ context.Context, i int) (ast.PdfObject, error) {
		asked = append(asked, i)
		return ast.PdfInt(100 + i), nil
	}}}
	var buf bytes.Buffer
	cfg := RewriteConfig{Version: "1.7", Allocator: alloc, Trailer: ast.PdfDict{"Root": ast.PdfIndirectRef{ObjectNum: 1}}, Made: made}
	if err := WriteRewrite(t.Context(), &buf, cfg); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	last := -1
	for _, want := range []string{"1 0 obj", "2 0 obj\n100", "3 0 obj\n101", "4 0 obj\n102", "5 0 obj", "/Size 6"} {
		at := strings.Index(out, want)
		if at <= last {
			t.Fatalf("%q at %d, after %d: want the objects in number order\n%s", want, at, last, out)
		}
		last = at
	}
	if len(asked) != 3 || asked[0] != 0 || asked[2] != 2 {
		t.Errorf("objects asked for %v, want 0, 1, 2", asked)
	}

	cfg.Made = []MadeRange{{First: 5, Count: 1, Object: made[0].Object}}
	if err := WriteRewrite(t.Context(), &bytes.Buffer{}, cfg); err == nil {
		t.Error("a number both pending and made was written, want an error")
	}
}
