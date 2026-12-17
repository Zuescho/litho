package remediation

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/models"
)

// matchLinkContents claims ISO 14289-1, 7.18.5 t2, a Link with no /Contents,
// and 7.18.1 t2, an annotation with neither /Contents nor an enclosing /Alt,
// which a Link with a /Contents meets too.
func matchLinkContents(v compliance.Violation) bool {
	if v.Rule.Specification != "ISO_14289_1" || v.Rule.TestNumber != 2 {
		return false
	}
	return v.Rule.Clause == "7.18.5" || v.Rule.Clause == "7.18.1"
}

// fixLinkContents gives each Link annotation that has no /Contents the
// alternate description ISO 14289-1, 7.18.5 asks of it (ISO 32000-1, 14.9.3):
// the text the page shows inside the link's rectangle, which is what a sighted
// reader sees as the link, or, over no text, the URI it opens. Neither is
// invented: both come from the document. A link over no text that opens no URI
// is left for a human.
//
// It runs for PDF/UA-1 only, whose 7.18.5 t2 has no PDF/UA-2 counterpart for a
// Link. An annotation written directly in /Annots, with no object number of its
// own, is left as it is.
//
// See https://github.com/gotenberg/gotenberg/issues/1772: Chromium writes no
// /Contents on the links of its header and footer templates.
func fixLinkContents(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ Options, _ []compliance.Violation, profile string) ([]string, error) {
	if profile != "PDF/UA-1" {
		return nil, nil
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, nil //nolint:nilerr // No catalog holds no link to describe; validation reports the broken document.
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return nil, nil //nolint:nilerr // No page tree holds no link to describe; validation reports the broken document.
	}

	var count int
	for _, page := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// The page's text is extracted once, on its first link that needs it.
		var elements []models.TextElement
		extracted := false
		for _, annotObj := range liveArray(ctx, alloc, doc, livePageDict(ctx, alloc, doc, page)["Annots"]) {
			annotRef, isRef := annotObj.(ast.PdfIndirectRef)
			if !isRef || annotRef.ObjectNum == 0 {
				continue
			}
			annot := liveAnnotation(ctx, alloc, doc, annotRef)
			if annot == nil {
				continue
			}
			if subtype, _ := document.ResolveName(ctx, doc, annot["Subtype"]); subtype != "Link" {
				continue
			}
			if existing, _ := document.ResolveString(ctx, doc, annot["Contents"]); document.DecodePdfString(existing) != "" {
				continue
			}
			if !extracted {
				elements = pageTextElements(ctx, doc, page)
				extracted = true
			}
			description := textInRect(ctx, doc, elements, annot["Rect"])
			if description == "" {
				description = linkURI(ctx, doc, annot)
			}
			if description == "" {
				continue
			}
			newAnnot := make(ast.PdfDict, len(annot)+1)
			maps.Copy(newAnnot, annot)
			newAnnot["Contents"] = document.EncodePdfString(description)
			alloc.AllocAt(annotRef.ObjectNum, newAnnot)
			count++
		}
	}
	if count == 0 {
		return nil, nil
	}
	return []string{fmt.Sprintf("described %d link(s) by their text or URI", count)}, nil
}

// pageTextElements returns the text page shows, as the source document draws
// it, or nil when it cannot be read.
func pageTextElements(ctx context.Context, doc *document.Document, page *document.Page) []models.TextElement {
	ops, err := content.ParsePageContent(ctx, doc, page.Dict, content.SplitGluedOperators())
	if err != nil {
		doc.Logger.Debug("remediation: link-contents cannot read the page text", slog.Any("err", err))
		return nil
	}
	// No clip: the link's rectangle bounds the text taken.
	machine := graphics.NewMachine([4]float64{})
	machine.IgnoreOCVisibility = true
	elements, err := typography.ExtractElements(ctx, doc, machine, page, ops)
	if err != nil {
		doc.Logger.Debug("remediation: link-contents cannot place the page text", slog.Any("err", err))
		return nil
	}
	return elements
}

// textInRect returns the text of the elements whose glyph centre lies in the
// rectangle rect states (ISO 32000-1, 12.5.2), in content order, its white
// space collapsed, or "" when rect is no rectangle or holds no text.
func textInRect(ctx context.Context, doc *document.Document, elements []models.TextElement, rect ast.PdfObject) string {
	arr, err := document.ResolveArray(ctx, doc, rect)
	if err != nil || len(arr) != 4 {
		return ""
	}
	var c [4]float64
	for i, v := range arr {
		f, ok := document.Number(v)
		if !ok {
			return ""
		}
		c[i] = f
	}
	minX, maxX := math.Min(c[0], c[2]), math.Max(c[0], c[2])
	minY, maxY := math.Min(c[1], c[3]), math.Max(c[1], c[3])
	var inside []models.TextElement
	for _, el := range elements {
		cx, cy := el.X+float64(el.Width/2), el.Y+el.FontSize/3
		if el.InkBox != [4]float64{} {
			cx, cy = (el.InkBox[0]+el.InkBox[2])/2, (el.InkBox[1]+el.InkBox[3])/2
		}
		if cx >= minX && cx <= maxX && cy >= minY && cy <= maxY {
			inside = append(inside, el)
		}
	}
	if len(inside) == 0 {
		return ""
	}
	return strings.Join(strings.Fields(typography.ReconstructText(ctx, inside, nil)), " ")
}

// linkURI returns the URI a Link's URI action opens (ISO 32000-1, 12.6.4.7),
// or "" when its action is of another type or there is none.
func linkURI(ctx context.Context, doc *document.Document, annot ast.PdfDict) string {
	action, err := document.ResolveDict(ctx, doc, annot["A"])
	if err != nil || action == nil {
		return ""
	}
	if s, _ := document.ResolveName(ctx, doc, action["S"]); s != "URI" {
		return ""
	}
	uri, _ := document.ResolveString(ctx, doc, action["URI"])
	// The URI is ASCII (ISO 32000-1, 12.6.4.7), not a text string.
	return strings.TrimSpace(string(uri))
}
