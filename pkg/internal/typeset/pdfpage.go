package typeset

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// maxPageSide bounds the side of an embedded page an [ImageSource] states
// as its size, in points. Anti-DoS guard, not spec-mandated: it keeps the
// size within the pixels a source may hold, and a page of 14,400 points
// (ISO 32000-1, Annex C.2) fits it.
const maxPageSide = 16384

// pdfPage is the page of an embedded PDF file a source draws: the parsed
// file, the page, its content as the form writes it, and its size.
type pdfPage struct {
	doc  *document.Document
	page *document.Page
	// content is the page's decoded content, its marked-content sequences
	// that name an MCID taken out ([withoutMCIDs]).
	content []byte
	// width and height are the page's size as a viewer shows it, its
	// rotation applied.
	width, height float64
}

// PDFPageImage returns a source that draws page index (from 0) of the PDF
// file data as a viewer shows it: its crop box, turned by its /Rotate
// (ISO 32000-1, 7.7.3.3, Table 30), scaled to fill the rectangle an
// [Image] places it in. The page is written as a form XObject holding its
// content and the resources it reaches (ISO 32000-1, 8.10,
// [writer.PageFormDict]), so its text stays text and its vectors vectors.
// Width and Height are the page's size in points, rounded up.
//
// Everything that can fail is read here, not when the document is written:
// the file is parsed under the budget's limits, the page's content is
// decoded, and the resources the form copies are walked and their streams
// read. A file that is encrypted, does not parse, has no such page, a page
// past [maxPageSide], content that does not decode or resources that do not
// read fail with an error wrapping [ErrInvalidImage]; a caller draws what
// else the document offers in its place. A budget refusal fails with the
// budget's error.
//
// The file's bytes and the page's decoded content are charged to ctx's
// budget and held while the source lives, which is until the conversion
// returns: the document holds every source until it is written. The walk of
// the resources holds what it reads only while it runs, under the same
// limits.
//
// The page's marked-content sequences that name an MCID are taken out of
// the form ([withoutMCIDs]): the form is one figure of the document's
// structure, which owns no element of the embedded file's (ISO 32000-1,
// 14.7.4.2; ISO 14289-1, 7.1).
//
// The source has no pixels: [ImageSource.Decode] fails on it.
func PDFPageImage(ctx context.Context, data []byte, index int) (*ImageSource, error) {
	mem := limits.BudgetFrom(ctx)
	if err := mem.Charge(int64(len(data)), "embedded PDF files"); err != nil {
		return nil, err
	}
	src, err := pdfPageSource(ctx, data, index, mem)
	if err != nil {
		mem.Release(int64(len(data)))
		return nil, err
	}
	return src, nil
}

// pdfPageSource parses data and returns the source of its page index,
// charging the page's decoded content to mem.
func pdfPageSource(ctx context.Context, data []byte, index int, mem *limits.Budget) (*ImageSource, error) {
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(mem.Limits()))
	if err != nil {
		return nil, fmt.Errorf("%w: an embedded PDF file: %w", ErrInvalidImage, err)
	}
	if doc.IsEncrypted {
		// The form copies the file's streams as they are stored: an
		// encrypted file's would be written still encrypted.
		return nil, fmt.Errorf("%w: an embedded PDF file is encrypted", ErrInvalidImage)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, fmt.Errorf("%w: an embedded PDF file: %w", ErrInvalidImage, err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return nil, fmt.Errorf("%w: an embedded PDF file: %w", ErrInvalidImage, err)
	}
	if index < 0 || index >= len(pages) {
		return nil, fmt.Errorf("%w: an embedded PDF file of %d pages has no page %d", ErrInvalidImage, len(pages), index+1)
	}
	pg := pages[index]
	vb := pg.ViewedBox()
	if len(vb) != 4 {
		return nil, fmt.Errorf("%w: an embedded PDF page without a box", ErrInvalidImage)
	}
	box := writer.NormalizedBox(vb)
	w, h := box[2]-box[0], box[3]-box[1]
	if r := writer.NormalizedRotate(pg.Rotate); r == 90 || r == 270 {
		w, h = h, w
	}
	if !(w >= 1) || !(h >= 1) || w > maxPageSide || h > maxPageSide {
		return nil, fmt.Errorf("%w: an embedded PDF page of %v by %v points", ErrInvalidImage, w, h)
	}
	content, err := writer.PageContents(ctx, nil, doc, pg.Dict)
	if err != nil {
		return nil, fmt.Errorf("%w: an embedded PDF page's content: %w", ErrInvalidImage, err)
	}
	content, err = withoutMCIDs(ctx, doc, pg, content)
	if err != nil {
		return nil, fmt.Errorf("%w: an embedded PDF page's content: %w", ErrInvalidImage, err)
	}
	if err := checkPageResources(ctx, doc, pg); err != nil {
		return nil, fmt.Errorf("%w: an embedded PDF page's resources: %w", ErrInvalidImage, err)
	}
	if err := mem.Charge(int64(len(content)), "embedded PDF files"); err != nil {
		return nil, err
	}
	return &ImageSource{
		Width:  int(math.Ceil(w)), // fits int: at most maxPageSide, checked above
		Height: int(math.Ceil(h)), // fits int: as above
		page:   &pdfPage{doc: doc, page: pg, content: content, width: w, height: h},
	}, nil
}

// checkPageResources copies the resources the form of pg copies
// ([writer.PageFormDict]) into an allocator of its own and reads the
// stored bytes of every stream copied, so that a resource the writer could
// not copy refuses the page here. The copy is dropped when it returns.
func checkPageResources(ctx context.Context, doc *document.Document, pg *document.Page) error {
	alloc := writer.NewObjAllocator(0)
	if _, err := writer.PageFormDict(ctx, doc, pg, writer.NewCopier(doc, alloc)); err != nil {
		return err
	}
	pending := alloc.Pending()
	nums := make([]int, 0, len(pending))
	for n := range pending {
		nums = append(nums, n)
	}
	slices.Sort(nums)
	for _, n := range nums {
		s, ok := pending[n].(ast.PdfStream)
		if !ok {
			continue
		}
		if _, err := s.Bytes(ctx); err != nil {
			return err
		}
	}
	return nil
}

// pageXObject writes the form XObject of a page source: the form
// [writer.PageFormDict] makes of the page, its resources copied into the
// document, its matrix followed by the scale that maps the viewed page,
// [0 0 W H], onto the unit square an image fills, so the form is placed as
// an image is ([pageWriter.image]). A copied form XObject's /StructParent
// and /StructParents are left out: they index the embedded file's
// structure, not the document's (ISO 32000-1, 14.7.4.4).
func (w *docWriter) pageXObject(ctx context.Context, src *ImageSource) (ast.PdfStream, error) {
	pp := src.page
	copier := writer.NewCopier(pp.doc, w.alloc)
	dict, err := writer.PageFormDict(ctx, pp.doc, pp.page, copier)
	if err != nil {
		return ast.PdfStream{}, fmt.Errorf("%w: copying an embedded page's resources: %w", ErrInvalidImage, err)
	}
	m, _ := dict["Matrix"].(ast.PdfArray)
	scaled := make(ast.PdfArray, len(m))
	for i, v := range m {
		k := 1 / pp.width
		if i%2 == 1 {
			k = 1 / pp.height
		}
		scaled[i] = ast.PdfReal(float64(document.Float(v) * k))
	}
	dict["Matrix"] = scaled
	w.dropStructParents(copier)
	return w.flateStream(dict, pp.content)
}

// dropStructParents rewrites the objects copier copied that carry
// /StructParent or /StructParents without them.
func (w *docWriter) dropStructParents(copier *writer.Copier) {
	pending := w.alloc.Pending()
	nums := make([]int, 0, len(copier.Mapping()))
	for _, dst := range copier.Mapping() {
		nums = append(nums, dst)
	}
	slices.Sort(nums)
	for _, n := range nums {
		switch v := pending[n].(type) {
		case ast.PdfStream:
			if d, ok := withoutStructParents(v.Dict); ok {
				w.alloc.AllocAt(n, ast.NewLazyStream(d, v.Bytes))
			}
		case ast.PdfDict:
			if d, ok := withoutStructParents(v); ok {
				w.alloc.AllocAt(n, d)
			}
		}
	}
}

// withoutStructParents returns a copy of d without /StructParent and
// /StructParents, and whether d held either.
func withoutStructParents(d ast.PdfDict) (ast.PdfDict, bool) {
	_, a := d["StructParent"]
	_, b := d["StructParents"]
	if !a && !b {
		return d, false
	}
	out := make(ast.PdfDict, len(d))
	for k, v := range d {
		if k != "StructParent" && k != "StructParents" {
			out[k] = v
		}
	}
	return out, true
}
