package mutations

import (
	"context"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/models"
)

// PDFStampOptions describes a single PDF-page overlay applied by
// [StampPDF]. It is the internal form of the public PDFStamp API.
type PDFStampOptions struct {
	// SourceDoc is the PDF document the stamp page is copied from. The
	// caller keeps ownership and is responsible for keeping it valid
	// until the enclosing write finishes.
	SourceDoc *document.Document
	// SourcePages is the ordered page list from SourceDoc. Passed in so
	// the mutation doesn't have to re-resolve the page tree.
	SourcePages []*document.Page
	// Page is the 1-based page number to use from SourceDoc. Zero is
	// treated as 1.
	Page int
	// X and Y position the bottom-left corner of the stamp in points. With a
	// Position, they offset the stamp from it instead.
	X, Y float64
	// Position places the source page, as a viewer shows it, against a
	// position of each page (see [stampPlacement]). [models.PositionNone]
	// places it by X and Y.
	Position models.StampPosition
	// Scale is a uniform scale factor. Zero is treated as 1.0.
	Scale float64
	// Opacity is 0.0-1.0; zero is treated as fully opaque.
	Opacity float64
	// Rotation is the counter-clockwise rotation in degrees around (X, Y).
	Rotation float64
}

// StampPDF draws a page from another PDF document as a stamp on each
// selected target page. The stamp page is converted to a Form XObject via
// [pageToFormXObject] and then referenced just like an image stamp.
func StampPDF(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	pages []*document.Page,
	opts PDFStampOptions,
	pageNums []int,
) error {
	if opts.SourceDoc == nil {
		return fmt.Errorf("pdf stamp: source doc is nil")
	}
	if len(opts.SourcePages) == 0 {
		return fmt.Errorf("pdf stamp: source has no pages")
	}
	if err := checkStampPosition(opts.Position); err != nil {
		return err
	}
	pages, pageNums = pagesToEdit(ctx, alloc, doc, pages, pageNums)
	if err := stampPagesInRange(pages, pageNums); err != nil {
		return err
	}

	pageIdx := opts.Page - 1
	if opts.Page == 0 {
		pageIdx = 0
	}
	if pageIdx < 0 || pageIdx >= len(opts.SourcePages) {
		return fmt.Errorf("pdf stamp: source page %d: %w (source has %d pages)",
			opts.Page, ErrInvalidPageNumber, len(opts.SourcePages))
	}

	srcPage := opts.SourcePages[pageIdx]
	copier := writer.NewCopier(opts.SourceDoc, alloc)
	formRef, err := pageToFormXObject(ctx, opts.SourceDoc, srcPage, copier, alloc)
	if err != nil {
		return fmt.Errorf("converting source page to form xobject: %w", err)
	}

	formResName := ast.PdfName(fmt.Sprintf("StampFm%d", formRef.ObjectNum))
	extGSName, extGSRef := buildExtGState(alloc, opts.Opacity)

	scale := opts.Scale
	if scale == 0 {
		scale = 1.0
	}

	var ops strings.Builder
	ops.WriteString("q ")
	ops.WriteString(extGStateInvocation(extGSName))
	// The form fills [0 0 W H] under the identity, W and H the source page's
	// width and height as viewed (see [pageToFormXObject]).
	srcBox := writer.NormalizedBox(srcPage.ViewedBox())
	srcW, srcH := srcBox[2]-srcBox[0], srcBox[3]-srcBox[1]
	if r := writer.NormalizedRotate(srcPage.Rotate); r == 90 || r == 270 {
		srcW, srcH = srcH, srcW
	}
	x, y, place := placedOrigin(opts.Position, opts.X, opts.Y, srcW*scale, srcH*scale, opts.Rotation)
	ops.WriteString(buildTransformMatrix(x, y, scale, scale, opts.Rotation))
	// string(): PdfName.String already adds the slash, and "//Name Do" names
	// no XObject at all, so the stamp never drew.
	fmt.Fprintf(&ops, "/%s Do Q", string(formResName))

	resources := []stampResource{
		{category: "XObject", name: formResName, ref: formRef},
	}
	if extGSName != "" {
		resources = append(resources, stampResource{
			category: "ExtGState", name: extGSName, ref: extGSRef,
		})
	}

	return applyStampToPages(ctx, doc, alloc, pages, pageNums, resources, ops.String(), place)
}

// pageToFormXObject converts a PDF page into a Form XObject stream in the
// allocator's namespace, drawn as a viewer shows the page
// ([writer.PageFormDict]), its content the concatenated decoded bytes of the
// source page's content stream(s), written unfiltered.
func pageToFormXObject(
	ctx context.Context,
	srcDoc *document.Document,
	srcPage *document.Page,
	copier *writer.Copier,
	alloc *writer.ObjAllocator,
) (ast.PdfIndirectRef, error) {
	formDict, err := writer.PageFormDict(ctx, srcDoc, srcPage, copier)
	if err != nil {
		return ast.PdfIndirectRef{}, err
	}
	contents, err := collectPageContents(ctx, srcDoc, srcPage)
	if err != nil {
		return ast.PdfIndirectRef{}, fmt.Errorf("reading source page contents: %w", err)
	}
	return alloc.Alloc(ast.NewStream(formDict, contents)), nil
}

// collectPageContents returns the decoded bytes of a page's content stream,
// concatenating multiple streams with a newline separator as ISO 32000-1, 7.8.2
// allows. The caller writes the result into a form XObject that declares no
// /Filter, so the content has to be decoded here: [ast.PdfStream.Bytes] returns
// the body before filter decoding, and handing a FlateDecode page's compressed
// bytes to an unfiltered stream made the stamp draw nothing.
func collectPageContents(ctx context.Context, doc *document.Document, page *document.Page) ([]byte, error) {
	return writer.PageContents(ctx, nil, doc, page.Dict)
}

// collectLatestPageContents is [collectPageContents] for the page as earlier
// stages staged it: the page dict and every content stream resolve through
// alloc first. A stage that rewrites /Contents queues a new stream object the
// source document has never seen, so reading the source here would edit the
// original content and silently discard that stage's work.
func collectLatestPageContents(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, page *document.Page) ([]byte, error) {
	return writer.PageContents(ctx, alloc, doc, latestPageDict(alloc, page))
}

// resolveAllocFirst resolves obj, preferring the object alloc has queued at
// its number ([writer.ResolvePending]). A nil alloc resolves against the
// source document only.
func resolveAllocFirst(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, obj ast.PdfObject) (ast.PdfObject, error) {
	return writer.ResolvePending(ctx, alloc, doc, obj)
}

// resolveDictAllocFirst resolves obj to a dictionary as [document.ResolveDict]
// does, preferring the object alloc has queued at its number.
func resolveDictAllocFirst(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, obj ast.PdfObject) (ast.PdfDict, error) {
	if ref, ok := obj.(ast.PdfIndirectRef); ok && alloc != nil {
		if pending, ok := alloc.Pending()[ref.ObjectNum]; ok {
			obj = pending
		}
	}
	return document.ResolveDict(ctx, doc, obj)
}

// fieldParentAllocFirst is [document.ResolveFieldParent] preferring the parent
// alloc has queued at its number: a widget whose field an earlier edit set
// reads the value that edit wrote.
func fieldParentAllocFirst(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, dict ast.PdfDict, seen map[int]bool) (ast.PdfObject, ast.PdfDict, bool) {
	return document.ResolveFieldParentWith(dict, seen, func(obj ast.PdfObject) (ast.PdfDict, error) {
		return resolveDictAllocFirst(ctx, alloc, doc, obj)
	})
}

// resolveArrayAllocFirst resolves obj to an array as [document.ResolveArray]
// does, preferring the object alloc has queued at its number.
func resolveArrayAllocFirst(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, obj ast.PdfObject) (ast.PdfArray, error) {
	if ref, ok := obj.(ast.PdfIndirectRef); ok && alloc != nil {
		if pending, ok := alloc.Pending()[ref.ObjectNum]; ok {
			obj = pending
		}
	}
	return document.ResolveArray(ctx, doc, obj)
}
