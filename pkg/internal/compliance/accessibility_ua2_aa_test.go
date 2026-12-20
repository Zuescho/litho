package compliance

import (
	"context"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestActionObjects_AAInKeyOrder pins that an annotation's actions come as
// /A, then the /AA triggers in byte order, the same on every call: their
// violations are listed in that order, and the per-rule cap keeps the first.
func TestActionObjects_AAInKeyOrder(t *testing.T) {
	aa := ast.PdfDict{}
	keys := []ast.PdfName{"Bl", "D", "E", "Fo", "PC", "PI", "PO", "PV", "U", "X"}
	for i, k := range keys {
		aa[k] = ast.PdfInt(i + 1)
	}
	want := []ast.PdfObject{ast.PdfInt(0)}
	for i := range keys {
		want = append(want, ast.PdfInt(i+1))
	}
	for range 50 {
		got := actionObjects(context.Background(), nil, ast.PdfDict{"A": ast.PdfInt(0), "AA": aa})
		if !slices.Equal(got, want) {
			t.Fatalf("actionObjects = %v, want %v", got, want)
		}
	}
}
