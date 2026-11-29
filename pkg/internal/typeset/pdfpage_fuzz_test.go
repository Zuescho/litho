package typeset_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// FuzzPDFPageImage reads an embedded PDF file and writes its first page
// into a document: no input may panic either.
func FuzzPDFPageImage(f *testing.F) {
	var valid bytes.Buffer
	doc := &typeset.Document{Pages: []*typeset.Page{{
		Width: 100, Height: 50,
		Content: []typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 50, 50), Fill: &typeset.Fill{Color: typeset.Black}}},
	}}}
	if err := typeset.Write(context.Background(), doc, &valid, typeset.Options{}); err != nil {
		f.Fatalf("Write: %v", err)
	}
	f.Add(valid.Bytes())
	f.Add(valid.Bytes()[:valid.Len()/2])
	f.Add(pdfOf(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 50] /Resources << /XObject << /X 5 0 R >> >> /Contents 4 0 R >>",
		stream("", "/P << /MCID 0 >> BDC 0 0 50 50 re f /X Do EMC"),
		stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /StructParent 3 /Resources << /XObject << /X 5 0 R >> >>", "0 0 5 5 re f"),
	))
	f.Add(pdfOf(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 50] /Contents 4 0 R >>",
		stream("/Filter /FlateDecode", "not a zlib stream at all"),
	))
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
		defer done()
		src, err := typeset.PDFPageImage(ctx, data, 0)
		if err != nil {
			return
		}
		var out bytes.Buffer
		page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{&typeset.Image{Rect: typeset.Rect{Width: 100, Height: 100}, Source: src}}}
		_ = typeset.Write(ctx, &typeset.Document{Pages: []*typeset.Page{page}}, &out, typeset.Options{}) // only a panic fails the target
	})
}
