package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/remediation"
	"github.com/gotenberg/litho/pkg/models"
)

// probedPDF builds three Letter pages of Helvetica text, objects 3, 4 and 5,
// whose content streams are objects 6, 7 and 8 and whose resources are
// objects 9, 10 and 11. Page 1 also paints two 1-by-1 gray images, objects 13
// and 14, and object 12 is the font. extra are objects 15 on.
func probedPDF(extra ...string) []byte {
	const image = "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1 >>\nstream\n\x80\nendstream"
	page := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources %d 0 R /Contents %d 0 R >>"
	text := func(n int, extra string) string {
		body := fmt.Sprintf("BT /F1 12 Tf 72 700 Td (Page %d holds a line of text the probe counts.) Tj ET\n%s", n, extra)
		return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(body), body)
	}
	return buildPDF(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		fmt.Sprintf(page, 9, 6),
		fmt.Sprintf(page, 10, 7),
		fmt.Sprintf(page, 11, 8),
		text(1, "q 10 0 0 10 72 600 cm /Im1 Do Q q 10 0 0 10 92 600 cm /Im2 Do Q\n"),
		text(2, ""),
		text(3, ""),
		"<< /Font << /F1 12 0 R >> /XObject << /Im1 13 0 R /Im2 14 0 R >> >>",
		"<< /Font << /F1 12 0 R >> >>",
		"<< /Font << /F1 12 0 R >> >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		image,
		image,
	}, extra...))
}

// regressingEngine is a remediation run that makes one repair the integrity
// probe refuses, as edit makes it, with no content snapshot to roll it back,
// so the remediation fails naming what the probe found.
type regressingEngine struct {
	edit func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error
}

// run is the [remediationRun] of the engine.
func (e regressingEngine) run(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ []string) (*remediation.Report, error) {
	if err := e.edit(ctx, alloc, doc); err != nil {
		return nil, err
	}
	return &remediation.Report{Fixed: []string{"made a repair the probe refuses"}}, nil
}

// stagedDictAt returns a copy of the dictionary at object number num.
func stagedDictAt(ctx context.Context, doc *document.Document, num int) (ast.PdfDict, error) {
	d, err := document.ResolveDict(ctx, doc, ast.PdfIndirectRef{ObjectNum: num})
	if err != nil {
		return nil, err
	}
	return maps.Clone(d), nil
}

// TestRemediateProbeRefusesEachRegression pins that the integrity probe
// refuses an output for each regression it weighs ([evaluateRegression]): a
// page lost or added, the text of one page dropped, the text of the document
// dropped when pages may be lost, images dropped, and an output the
// revalidation cannot read, each with the reason the probe gives.
func TestRemediateProbeRefusesEachRegression(t *testing.T) {
	t.Parallel()
	allowPageLoss := models.RegressionTolerance{MaxTextDropRatio: 0.1, MaxImageDropRatio: 0.5, AllowPageLoss: true}
	emptyContent := func(alloc *writer.ObjAllocator, nums ...int) {
		for _, n := range nums {
			alloc.AllocAt(n, ast.NewStream(ast.PdfDict{}, nil))
		}
	}
	setKids := func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, kids ...int) error {
		pages, err := stagedDictAt(ctx, doc, 2)
		if err != nil {
			return err
		}
		arr := make(ast.PdfArray, len(kids))
		for i, k := range kids {
			arr[i] = ast.PdfIndirectRef{ObjectNum: k}
		}
		pages["Kids"], pages["Count"] = arr, ast.PdfInt(len(kids))
		alloc.AllocAt(2, pages)
		return nil
	}
	for _, tc := range []struct {
		name       string
		tol        models.RegressionTolerance
		edit       func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error
		revalidate func(context.Context, *Reader) ([]error, error)
		want       string
	}{
		{
			name: "a page lost",
			tol:  models.DefaultRegressionTolerance,
			edit: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
				return setKids(ctx, alloc, doc, 3, 4)
			},
			want: "page count changed from 3 to 2",
		},
		{
			name: "a page added where pages may be lost",
			tol:  allowPageLoss,
			edit: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
				return setKids(ctx, alloc, doc, 3, 4, 5, 15)
			},
			want: "page count grew from 3 to 4",
		},
		{
			name: "the text of one page",
			tol:  models.DefaultRegressionTolerance,
			edit: func(_ context.Context, alloc *writer.ObjAllocator, _ *document.Document) error {
				emptyContent(alloc, 7)
				return nil
			},
			want: "extracted text of page 2 dropped from 45 to 0 characters (min 40)",
		},
		{
			name: "the text of the document where pages may be lost",
			tol:  allowPageLoss,
			edit: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
				emptyContent(alloc, 6, 7)
				return setKids(ctx, alloc, doc, 3, 4)
			},
			want: "extracted text dropped from 135 to 0 characters (min 121)",
		},
		{
			name: "the images",
			tol:  models.DefaultRegressionTolerance,
			edit: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
				res, err := stagedDictAt(ctx, doc, 9)
				if err != nil {
					return err
				}
				delete(res, "XObject")
				alloc.AllocAt(9, res)
				return nil
			},
			want: "image count dropped from 2 to 0 (min 1)",
		},
		{
			name: "an output the revalidation cannot read",
			tol:  models.DefaultRegressionTolerance,
			edit: func(_ context.Context, _ *writer.ObjAllocator, _ *document.Document) error {
				return nil
			},
			revalidate: func(context.Context, *Reader) ([]error, error) {
				return nil, errors.New("unreadable output")
			},
			want: "output failed to reopen or revalidate",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			// Object 15 is a page no page tree names, which draws page 3's
			// content.
			data := probedPDF("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources 11 0 R /Contents 8 0 R >>")
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			w := NewWriter(r)
			defer w.Close()
			revalidate := tc.revalidate
			if revalidate == nil {
				revalidate = func(context.Context, *Reader) ([]error, error) { return nil, nil }
			}
			_, err = w.remediate(ctx, engineTarget, tc.tol, revalidate, regressingEngine{edit: tc.edit}.run)
			if !errors.Is(err, ErrRemediationBrokePDF) {
				t.Fatalf("remediate returned %v, want %v", err, ErrRemediationBrokePDF)
			}
			if !strings.HasSuffix(err.Error(), ": "+tc.want) {
				t.Errorf("remediate returned %q, want the reason %q", err, tc.want)
			}
		})
	}
}
