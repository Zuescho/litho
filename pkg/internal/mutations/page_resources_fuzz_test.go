package mutations

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// FuzzContentNames checks that no operand the content parser reads as a name is
// missing from the names [contentNames] finds.
func FuzzContentNames(f *testing.F) {
	f.Add([]byte("/Im1 Do /F#31 12 Tf (a/b) Tj /OC /MC0 BDC [/A/B] /P <</K /V>> DP"))
	f.Add([]byte("BI /W 1 /H 1 /CS /Cs1 /BPC 8 ID x EI /Im#4"))
	f.Add([]byte("/#00##00 A"))
	f.Add([]byte("/"))
	f.Fuzz(func(t *testing.T, data []byte) {
		names := contentNames(data)
		ops, err := content.ParseStreamData(context.Background(), data)
		if err != nil {
			return
		}
		var check func(obj ast.PdfObject)
		check = func(obj ast.PdfObject) {
			switch v := obj.(type) {
			case ast.PdfName:
				if !names[v] {
					t.Fatalf("contentNames(%q) misses %q", data, v)
				}
			case ast.PdfArray:
				for _, e := range v {
					check(e)
				}
			case ast.PdfDict:
				for _, e := range v {
					check(e)
				}
			}
		}
		for _, op := range ops {
			for _, operand := range op.Operands {
				check(operand)
			}
		}
	})
}
