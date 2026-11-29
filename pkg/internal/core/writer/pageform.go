package writer

import (
	"bytes"
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// PageFormDict returns the dictionary of the form XObject that draws
// srcPage of srcDoc as a viewer shows the page (ISO 32000-1, 8.10): its
// /BBox is the region a viewer shows of the page, its /Matrix moves that
// region's lower-left corner to the origin and turns it by the page's
// /Rotate ([ViewedPageMatrix]), and its /Resources is a deep copy, through
// copier, of the resources the page reaches ([PageResourcesEntry]). The
// form's content is the page's, decoded ([PageContents]). Drawn under the
// identity, the form fills [0 0 W H], W and H the page's width and height
// as a viewer shows it. /UserUnit is not applied. This is the standard
// transformation of n-up, stamping and watermarking, and of a PDF page a
// converted document embeds.
//
// # Corpus evidence
//
//   - pdfjs boundingBox_invalid.pdf: page 1 states /MediaBox [0 0 0 0], and
//     read as the rectangle ISO 19005-2, 6.1.13 measures, the /BBox clipped
//     the stamp away whole.
//   - All corpora: 10 pages in 7 files state a media box no viewer uses, or
//     none, and stamping them was refused, among them govdocs
//     thread_400_400739.pdf, pdfjs issue9105_other.pdf and litho
//     pageboxes_2b.pdf.
func PageFormDict(ctx context.Context, srcDoc *document.Document, srcPage *document.Page, copier *Copier) (ast.PdfDict, error) {
	// The /BBox clips the form (ISO 32000-1, 8.10.2, Table 95), and the form
	// clips where a viewer shows the source page: its crop box, reduced to the
	// media box, the media box where the crop box is none a viewer uses, and
	// US Letter where the media box is none either (see
	// [document.Page.ViewedBox]). Showing the whole media box drew what a
	// viewer crops away. Either is four numbers, never a reference to an
	// object of srcDoc, which would name another object in the target.
	box := NormalizedBox(srcPage.ViewedBox())
	bbox := ast.PdfArray{
		ast.PdfReal(box[0]), ast.PdfReal(box[1]),
		ast.PdfReal(box[2]), ast.PdfReal(box[3]),
	}

	// Copy resources into the destination allocator. Use the ones the source
	// page reaches, which it inherits from an ancestor /Pages node when it
	// states none (ISO 32000-1 §7.7.3.4, see [PageResourcesEntry]): the raw
	// page dict often omits /Resources, and a Form XObject built from an empty
	// resource dict would render blank because the copied content stream
	// references fonts and XObjects it no longer declares. The Reader's merged
	// resources would instead let the form reach what the page could not. When
	// the page reaches no resources, emit an empty dict, which Form XObjects
	// require.
	var resources ast.PdfObject = ast.PdfDict{}
	if entry := PageResourcesEntry(srcPage.Dict, srcPage); entry != nil {
		if d, err := document.ResolveDict(ctx, srcDoc, entry); err == nil && d != nil {
			copied, err := copier.CopyObject(ctx, entry)
			if err != nil {
				return nil, fmt.Errorf("copying source resources: %w", err)
			}
			resources = copied
		}
	}
	return ast.PdfDict{
		"Type":      ast.PdfName("XObject"),
		"Subtype":   ast.PdfName("Form"),
		"FormType":  ast.PdfInt(1),
		"BBox":      bbox,
		"Matrix":    ViewedPageMatrix(box, srcPage.Rotate),
		"Resources": resources,
	}, nil
}

// NormalizedBox returns box, four numbers, as [llx lly urx ury]: a rectangle
// may name either pair of opposite corners (ISO 32000-1, 7.9.5).
func NormalizedBox(box ast.PdfArray) [4]float64 {
	x0, y0 := document.Float(box[0]), document.Float(box[1])
	x1, y1 := document.Float(box[2]), document.Float(box[3])
	return [4]float64{min(x0, x1), min(y0, y1), max(x0, x1), max(y0, y1)}
}

// ViewedPageMatrix returns the form matrix (ISO 32000-1, 8.10.1: form space
// to user space) that draws box as a viewer shows a page with that box and
// /Rotate: its lower-left corner at the origin, turned clockwise by rotate
// (ISO 32000-1, 7.7.3.3, Table 30), so that the form spans [0 0 W H], W and H
// the width and height pdf.Reader.Page reports. A /Rotate that is not a
// multiple of 90 is read as 0, as the reader reads it.
func ViewedPageMatrix(box [4]float64, rotate int) ast.PdfArray {
	llx, lly, urx, ury := box[0], box[1], box[2], box[3]
	var m [6]float64
	switch NormalizedRotate(rotate) {
	case 90:
		// (x, y) maps to (y - lly, urx - x): H wide, W tall.
		m = [6]float64{0, -1, 1, 0, -lly, urx}
	case 180:
		m = [6]float64{-1, 0, 0, -1, urx, ury}
	case 270:
		m = [6]float64{0, 1, -1, 0, ury, -llx}
	default:
		m = [6]float64{1, 0, 0, 1, -llx, -lly}
	}
	arr := make(ast.PdfArray, len(m))
	for i, v := range m {
		if v == 0 {
			// An entry that came out as -0 writes as 0.
			v = 0
		}
		arr[i] = ast.PdfReal(v)
	}
	return arr
}

// NormalizedRotate returns rotate as 0, 90, 180 or 270, the clockwise
// rotations ISO 32000-1, Table 30 allows. A value that is not a multiple of
// 90 is read as 0.
func NormalizedRotate(rotate int) int {
	r := rotate % 360
	if r < 0 {
		r += 360
	}
	switch r {
	case 90, 180, 270:
		return r
	}
	return 0
}

// StatesEntry reports whether dict states key: holds it with a value other
// than null. ISO 32000-1, 7.3.7 makes a null dictionary value the same as an
// absent entry, so a page whose inheritable attribute is null takes its
// ancestor's (7.7.3.4).
func StatesEntry(dict ast.PdfDict, key ast.PdfName) bool {
	v, ok := dict[key]
	if !ok || v == nil {
		return false
	}
	_, isNull := v.(ast.PdfNull)
	return !isNull
}

// PageResourcesEntry returns the /Resources entry the content of page
// resolves its names against, dict being the page's latest dictionary:
// dict's own when it states one, else the one page inherits (see
// [document.Page.InheritedResources]), nil when no node states one.
//
// ISO 32000-1, 7.7.3.4 hands a page stating none its nearest ancestor's,
// whole. [document.Page.Resources] merges the ancestors' key by key instead,
// which lets a page reach a resource the dictionary it inherits hides, so an
// edit that writes a page's resources never starts from it. Any value other
// than null ends the search, a reference to a missing object included, as
// veraPDF and compliance read it (see compliance's
// pageObject.inheritedHolder).
func PageResourcesEntry(dict ast.PdfDict, page *document.Page) ast.PdfObject {
	if StatesEntry(dict, "Resources") {
		return dict["Resources"]
	}
	if page == nil {
		return nil
	}
	return page.InheritedResources
}

// ResolvePending resolves obj, preferring the object alloc has queued at its
// number. A nil alloc resolves against the source document only.
func ResolvePending(ctx context.Context, alloc *ObjAllocator, doc *document.Document, obj ast.PdfObject) (ast.PdfObject, error) {
	if ref, ok := obj.(ast.PdfIndirectRef); ok && alloc != nil {
		if pending, ok := alloc.Pending()[ref.ObjectNum]; ok {
			return pending, nil
		}
	}
	resolved, err := document.ResolveObject(ctx, doc, obj)
	if err != nil {
		return nil, fmt.Errorf("resolving object: %w", err)
	}
	return resolved, nil
}

// PageContents decodes the /Contents of pageDict, a stream or an array of
// streams joined by newlines (ISO 32000-1, 7.8.2), each read alloc-first
// ([ResolvePending]); a nil alloc reads the source document only, and a page
// without /Contents has none. The sum is bounded by
// [limits.MaxPageContentBytes].
//
// # Corpus evidence
//
//   - govdocs/pdf: 26 of 1091 documents write /Contents as a reference naming
//     an array, which redaction, excision and stamping all refused until the
//     reference was resolved before the switch.
func PageContents(ctx context.Context, alloc *ObjAllocator, doc *document.Document, pageDict ast.PdfDict) ([]byte, error) {
	obj, ok := pageDict["Contents"]
	if !ok {
		return nil, nil
	}

	// Resolved BEFORE the switch, not inside it. Per ISO 32000-1, 7.7.3.3
	// /Contents is "a stream or an array of streams", and either spelling may
	// itself be written as an indirect reference. Switching on the UNRESOLVED
	// object sent every `/Contents N 0 R` into the stream case, so a reference
	// naming an ARRAY failed as "expected PdfStream, got ast.PdfArray" and
	// redaction, excision and stamping all refused a legal page.
	resolved, err := ResolvePending(ctx, alloc, doc, obj)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	switch v := resolved.(type) {
	case ast.PdfStream:
		data, err := doc.DecodeStream(ctx, v)
		if err != nil {
			return nil, err
		}
		buf.Write(data)
	case ast.PdfArray:
		for _, elem := range v {
			var stream ast.PdfStream
			switch e := elem.(type) {
			case ast.PdfIndirectRef:
				item, err := ResolvePending(ctx, alloc, doc, e)
				if err != nil {
					return nil, err
				}
				s, ok := item.(ast.PdfStream)
				if !ok {
					return nil, fmt.Errorf("/Contents element %d %d R is %T, not a stream", e.ObjectNum, e.GenNum, item)
				}
				stream = s
			case ast.PdfStream:
				// Deliberate leniency: ISO 32000-1, 7.3.8.1 makes every stream
				// an indirect object, but the parser reads one written inline
				// and viewers draw it. Skipping it left what it draws out of
				// the page as a redaction reads it: a region over that content
				// reported success and removed nothing.
				stream = e
			default:
				// A null or any other non-stream draws nothing.
				continue
			}
			data, err := doc.DecodeStream(ctx, stream)
			if err != nil {
				return nil, err
			}
			if buf.Len() > 0 {
				buf.WriteByte('\n')
			}
			buf.Write(data)

			// Bounded for the reason given on limits.MaxPageContentBytes:
			// the per-stream budget says nothing about their sum, so a page
			// naming thousands of streams grows this buffer with the file's
			// object count rather than with anything the page could draw.
			if limit := limits.MaxPageContentBytes(doc.Limits()); int64(buf.Len()) > limit {
				return nil, fmt.Errorf("%w of %d bytes", limits.ErrPageContentTooLarge, limit)
			}
		}
	default:
		return nil, fmt.Errorf("unsupported /Contents type %T", obj)
	}
	return buf.Bytes(), nil
}
