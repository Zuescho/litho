package bookmarks

import (
	"context"
	"fmt"
	"iter"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// Input bundles the data needed to generate bookmarks. The caller (Reader or
// Writer) is responsible for resolving pages and extracting text elements,
// since this is an internal package without access to the public Reader.
type Input struct {
	// Doc is the parsed PDF document.
	Doc *document.Document
	// PageRefToNum maps page indirect refs to 1-based page numbers.
	PageRefToNum map[ast.PdfIndirectRef]int
	// Pages yields the text elements of each page, in page order. It is run
	// once, and what it yields is not kept: a page's glyphs outweigh its text
	// a hundred times, so a caller extracts each page as it yields it.
	Pages iter.Seq[PageTextElements]
}

// PageTextElements pairs a page number with its extracted text elements.
type PageTextElements = pageTextElements

// Generate analyzes the document and returns a hierarchical bookmark tree.
// When PreferStructureTree is set and a structure tree is present, the
// structure tree source is used. Otherwise, the font size histogram source
// is used.
//
// Once ctx is done it returns ctx's error. Each source skips what a lookup
// failed and stops where ctx ends, and the callers leave out each page whose
// text the ended context failed to extract, so what an ended run found is a
// part of the outline.
func Generate(ctx context.Context, input Input, opts Options) ([]models.Bookmark, error) {
	opts.applyDefaults()

	read := readPages(ctx, input.Pages, opts)
	var out []models.Bookmark
	// Try the structure tree source first if requested.
	if opts.PreferStructureTree {
		bookmarks, err := GenerateFromStructTree(ctx, input.Doc, input.PageRefToNum, read.mcids, opts)
		if err == nil && len(bookmarks) > 0 {
			out = bookmarks
		}
	}
	// Fall back to font-size heuristic.
	if out == nil {
		out = generateFromFontSize(ctx, read, opts)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("generating bookmarks: %w", err)
	}
	return out, nil
}

// reading is what the sources of bookmarks read of the pages.
type reading struct {
	// pages is how many there are.
	pages int
	// sizes weighs the font sizes of the visible text, and sample holds its
	// first characters, to tell the script.
	sizes  sizeHistogram
	sample strings.Builder
	// lines are the lines that may be a heading.
	lines []headingCandidate
	// mcids is the text of each marked-content sequence, by page number and
	// identifier, nil when the structure tree is not read.
	mcids map[int]map[int]string
}

// readPages reads pages, holding one of them at a time.
func readPages(ctx context.Context, pages iter.Seq[PageTextElements], opts Options) *reading {
	r := &reading{sizes: make(sizeHistogram)}
	if opts.PreferStructureTree {
		r.mcids = make(map[int]map[int]string)
	}
	for p := range pages {
		if ctx.Err() != nil {
			break
		}
		r.pages++
		for _, el := range p.Elements {
			if strings.TrimSpace(el.Text) == "" || el.Hidden || el.Invisible {
				continue
			}
			r.sizes.add(el)
			if r.sample.Len() <= maxScriptSample {
				r.sample.WriteString(el.Text)
			}
		}
		if r.mcids != nil {
			r.mcids[p.PageNum] = mcidTexts(p.Elements)
		}
		r.lines = append(r.lines, extractPageHeadings(ctx, p, opts.MaxTitleLength, opts.SkipHeaderFooter)...)
	}
	return r
}

// mcidTexts returns the text of each marked-content sequence of a page, by
// identifier, in content-stream order.
func mcidTexts(elements []models.TextElement) map[int]string {
	texts := make(map[int]*strings.Builder)
	for _, el := range elements {
		if el.MCID < 0 {
			continue
		}
		text, met := texts[el.MCID]
		if !met {
			text = new(strings.Builder)
			texts[el.MCID] = text
		} else {
			text.WriteString(" ")
		}
		text.WriteString(el.Text)
	}
	out := make(map[int]string, len(texts))
	for mcid, text := range texts {
		out[mcid] = text.String()
	}
	return out
}
