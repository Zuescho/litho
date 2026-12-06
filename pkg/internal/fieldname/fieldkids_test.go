package fieldname

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestFieldKidsReadsASharedArrayOnce pins that a /Kids array written as an
// object of its own is scanned once a walk, however many fields name it, and
// that a done context ends a scan.
func TestFieldKidsReadsASharedArrayOnce(t *testing.T) {
	t.Parallel()

	widget := ast.PdfDict{"Subtype": ast.PdfName("Widget")}
	reads := 0
	resolve := func(ast.PdfObject) (ast.PdfDict, error) { reads++; return widget, nil }
	name := func(obj ast.PdfObject) (ast.PdfName, error) { n, _ := obj.(ast.PdfName); return n, nil }
	kids := make(ast.PdfArray, 100)
	for i := range kids {
		kids[i] = ast.PdfIndirectRef{ObjectNum: 10 + i}
	}
	shared := ast.PdfIndirectRef{ObjectNum: 5}

	k := NewFieldKids(context.Background(), resolve, name)
	for range 50 {
		if k.Has(shared, kids) {
			t.Fatal("widgets alone read as a field kid")
		}
	}
	if reads != len(kids) {
		t.Errorf("%d kids read for 50 fields naming one array, want %d", reads, len(kids))
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reads = 0
	if NewFieldKids(ctx, resolve, name).Has(shared, kids); reads != 0 {
		t.Errorf("%d kids read under a done context, want 0", reads)
	}
}
