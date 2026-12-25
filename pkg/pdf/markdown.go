package pdf

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/annotation"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/heuristics"
	"github.com/gotenberg/litho/pkg/internal/markdown"
	"github.com/gotenberg/litho/pkg/internal/tagging"
	"github.com/gotenberg/litho/pkg/internal/typography"
)

// ExtractMarkdown returns the text of the given 1-based pages as Markdown:
// CommonMark, with the tables of GitHub Flavored Markdown. A nil or empty
// pages reads every page. The pages are read in document order, each once,
// whatever order pages lists them in.
//
// The document's structure tree gives the structure when it reaches the
// text (ISO 32000-1, 14.7), as in a tagged PDF. Otherwise it is read from
// the layout, as auto-tagging reads it: larger text is a heading, and lines
// set as a list, a table or a running header or footer are read as one. The
// running headers and footers of a document that shows nothing else are its
// text.
//
// Headings, paragraphs, lists, tables, block quotes, strong and emphasized
// text and code carry over, and so do links to a URI. A figure is written as
// an image with its alternative text and no destination, and is left out
// when it has none. Text the structure does not reach, such as text drawn by
// a form XObject on an untagged page, follows the page's other blocks, a
// paragraph per line.
//
// The options select the text as they do for [Reader.ExtractText].
// [WithArtifacts] keeps the running headers, footers and page numbers, and
// [WithAnnotationText] adds the text annotations show after the page's other
// blocks. A page whose content shows no text and whose images cover it as a
// scan's do ([WithOCREngine]) contributes the text that engine reads, and
// nothing without one; the text of its annotations follows it.
//
// Not supported: images themselves, colour and font styling beyond strong
// and emphasized text, and footnotes as Markdown footnotes.
//
// It returns [ErrInvalidPageNumber] when a page is out of range.
func (r *Reader) ExtractMarkdown(ctx context.Context, pages []int, opts ...ExtractTextOption) (_ string, err error) {
	defer recoverToError(r.logger(), "Reader.ExtractMarkdown", &err)
	var o extractTextOpts
	for _, opt := range opts {
		opt(&o)
	}

	all, err := r.resolvePages(ctx)
	if err != nil {
		return "", err
	}
	selected := slices.Clone(pages)
	if len(selected) == 0 {
		selected = make([]int, len(all))
		for i := range all {
			selected[i] = i + 1
		}
	}
	slices.Sort(selected)
	selected = slices.Compact(selected)
	for _, num := range selected {
		if num < 1 || num > len(all) {
			return "", fmt.Errorf("page %d: %w: the document has %d pages", num, ErrInvalidPageNumber, len(all))
		}
	}

	ctx, release, err := holdDocuments(ctx, updateCost, r.doc)
	if err != nil {
		return "", err
	}
	defer release()

	pageMap := document.BuildPageMap(all)
	read := make([]markdown.Page, len(selected))
	for i, num := range selected {
		read[i] = markdown.Page{Page: all[num-1], Index: num - 1}
	}
	recognized := make(map[*document.Page]string)
	return markdown.Write(ctx, r.doc, read, func(ctx context.Context, i int) (markdown.Content, error) {
		content, err := r.markdownPage(ctx, read[i].Page, pageMap, o, recognized)
		if err != nil {
			return markdown.Content{}, fmt.Errorf("page %d: %w", selected[i], err)
		}
		return content, nil
	}, markdown.Options{Artifacts: o.includeHidden || o.includeArtifacts})
}

// markdownPage extracts what [markdown.Write] reads of page. recognized holds
// what the OCR engine read, by page: a page read again does not go to the
// engine again.
func (r *Reader) markdownPage(ctx context.Context, page *document.Page, pageMap map[ast.PdfIndirectRef]int, o extractTextOpts, recognized map[*document.Page]string) (markdown.Content, error) {
	var read markdown.Content

	// The text is read from the bytes the layout's structure addresses, so a
	// glyph is found by the offset of the operation that drew it.
	data, err := tagging.PageContent(ctx, r.doc, page)
	if err != nil {
		return markdown.Content{}, err
	}
	ops, ranges, err := content.ParseStreamDataWithOffsets(ctx, data, content.WholeStream(), content.SplitGluedOperators())
	if err != nil {
		return markdown.Content{}, err
	}
	machine, config := r.textExtraction(page, o)
	read.Shown, err = typography.ExtractShownText(ctx, r.doc, machine, page, ops, config)
	if err != nil {
		if errors.Is(err, typography.ErrFontNotFound) {
			return markdown.Content{}, fmt.Errorf("text extraction halted: %w", ErrFontMissing)
		}
		return markdown.Content{}, err
	}
	read.Ranges = ranges

	annots, err := annotation.ExtractAnnotations(ctx, r.doc, page, pageMap)
	if err != nil {
		return markdown.Content{}, err
	}
	for _, a := range annots {
		if a.Subtype == "Link" && a.URI != "" {
			read.Links = append(read.Links, markdown.Link{Rect: a.Rect, URI: a.URI})
		}
	}

	if !showsOwnText(read.Shown) && r.ocr != nil {
		if text, done := recognized[page]; done {
			read.Recognized = text
			return read, nil
		}
		pictures, err := r.drawnPictures(ctx, page, ops)
		if err != nil {
			return markdown.Content{}, err
		}
		scan, err := heuristics.RequiresOCR(ctx, pictures, boxToRect(page.ViewedBox()))
		if err != nil {
			return markdown.Content{}, err
		}
		if scan {
			read.Recognized, err = r.runOCR(ctx, page, pictures, o.includeAnnotations)
			if err != nil {
				return markdown.Content{}, err
			}
		}
		recognized[page] = read.Recognized
	}
	return read, nil
}
