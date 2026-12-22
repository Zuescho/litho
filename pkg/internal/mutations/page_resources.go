package mutations

import (
	"bytes"
	"context"
	"maps"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// maxSeparatedResources bounds the resource names [SeparatePageResources]
// looks up for all pages, and so those it writes. Anti-DoS guard, not
// spec-mandated: pages may share one content stream naming a hundred thousand
// resources, and each page would cost a dictionary of that size. A real page
// names some tens of resources, so ten thousand of them stay under it. The
// pages past it keep the dictionary they share.
const maxSeparatedResources = 1_000_000

// SeparatePageResources gives each page that shares its /Resources dictionary
// with another page a dictionary of its own, holding only the resources the
// page uses (ISO 32000-1, 7.8.3). Two pages share one when both name the same
// object, or inherit it from the page tree (7.7.3.4).
//
// A page uses a resource when its content writes the name, whatever for: a
// name that only looks used costs an entry, and one missed would cost what the
// page draws. The default colour spaces apply without being named (8.6.5.6),
// so they are kept.
//
// These pages keep the dictionary they share:
//
//   - One that uses every resource of it.
//   - One whose content does not decode.
//   - One that draws a form, a pattern, a Type 3 font or a soft mask with no
//     /Resources, or shows an annotation whose appearance has none: a reader
//     looks its names up in the page's (ISO 32000-1, 7.8.3 and Table 112).
//   - One written directly in its parent's /Kids, which has no object number
//     to write at.
//   - Every page left once [maxSeparatedResources] is spent.
//
// It returns how many pages got a dictionary.
func SeparatePageResources(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, readerPages []*document.Page) (int, error) {
	pages := StagedPages(ctx, alloc, doc, readerPages)

	entries := make([]ast.PdfIndirectRef, len(pages))
	uses := make(map[ast.PdfIndirectRef]int)
	for i, page := range pages {
		entry := writer.PageResourcesEntry(latestPageDict(alloc, page), page)
		// A dictionary written directly in a page is its own already, and one
		// written directly in a tree node cannot be told from another's.
		if ref, ok := entry.(ast.PdfIndirectRef); ok {
			entries[i] = ref
			uses[ref]++
		}
	}

	shared := make(map[ast.PdfIndirectRef]*sharedResources)
	borrowers := resourceBorrowers{alloc: alloc, doc: doc, settled: make(map[ast.PdfIndirectRef]bool)}
	separated, room := 0, maxSeparatedResources
	for i, page := range pages {
		if err := ctx.Err(); err != nil {
			return separated, err
		}
		if uses[entries[i]] < 2 {
			continue
		}
		res, ok := shared[entries[i]]
		if !ok {
			res = readSharedResources(ctx, alloc, doc, entries[i])
			shared[entries[i]] = res
		}
		if res.names == 0 {
			continue
		}

		pageDict := latestPageDict(alloc, page)
		data, err := writer.PageContents(ctx, alloc, doc, pageDict)
		if err != nil {
			if ctx.Err() != nil {
				return separated, ctx.Err()
			}
			continue // The page keeps every name its unread content may use.
		}
		own, names := res.used(contentNames(data))
		if room -= names; room < 0 {
			break
		}
		if names == res.names ||
			borrowers.inResources(ctx, own) || borrowers.inAnnotations(ctx, pageDict["Annots"]) {
			continue
		}

		next := maps.Clone(pageDict)
		next["Resources"] = own
		if alloc.AllocAt(page.Ref.ObjectNum, next) {
			separated++
		}
	}

	return separated, nil
}

// sharedResources is a /Resources dictionary several pages name.
type sharedResources struct {
	// categories holds the dictionaries of names: /XObject, /Font and so on.
	categories map[ast.PdfName]ast.PdfDict
	// rest holds every other entry, such as /ProcSet.
	rest ast.PdfDict
	// names counts the entries of categories a page can leave out.
	names int
}

// readSharedResources reads the dictionary at ref. One that does not resolve
// has no name to leave out.
func readSharedResources(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, ref ast.PdfIndirectRef) *sharedResources {
	res := &sharedResources{categories: make(map[ast.PdfName]ast.PdfDict), rest: ast.PdfDict{}}
	dict, err := resolveDictAllocFirst(ctx, alloc, doc, ref)
	if err != nil {
		return res
	}
	for key, obj := range dict {
		category, err := resolveDictAllocFirst(ctx, alloc, doc, obj)
		if err != nil || category == nil {
			res.rest[key] = obj
			continue
		}
		res.categories[key] = category
		res.names += len(category)
	}
	for _, name := range defaultColourSpaces {
		if _, ok := res.categories["ColorSpace"][name]; ok {
			res.names--
		}
	}
	return res
}

// defaultColourSpaces are the colour spaces that replace the device ones
// without a content stream naming them (ISO 32000-1, 8.6.5.6).
var defaultColourSpaces = []ast.PdfName{"DefaultGray", "DefaultRGB", "DefaultCMYK"}

// used returns the resource dictionary of a page whose content writes names,
// and how many entries it holds that another page could leave out.
func (r *sharedResources) used(names map[ast.PdfName]bool) (ast.PdfDict, int) {
	own := maps.Clone(r.rest)
	count := 0
	for key, category := range r.categories {
		kept := ast.PdfDict{}
		// The content is bounded, and a shared dictionary may hold many more
		// names than each of many pages uses.
		for name := range names {
			if obj, ok := category[name]; ok {
				kept[name] = obj
			}
		}
		count += len(kept)
		if key == "ColorSpace" {
			for _, name := range defaultColourSpaces {
				if _, ok := kept[name]; ok {
					count--
				} else if obj, ok := category[name]; ok {
					kept[name] = obj
				}
			}
		}
		// An emptied category stays, empty. PDF.js fills the categories a page
		// does not state from the page tree's dictionary, against 7.7.3.4, and
		// would load what this one leaves out.
		own[key] = kept
	}
	return own, count
}

// contentNames returns every name a content stream may write: what follows
// each '/' up to a white space or a delimiter (ISO 32000-1, 7.3.5), as written
// and with its #xx codes read. It parses nothing, so it also returns what looks
// like a name in a string or in an inline image's data, and it misses no name
// where the content is damaged.
func contentNames(data []byte) map[ast.PdfName]bool {
	names := make(map[ast.PdfName]bool)
	for {
		slash := bytes.IndexByte(data, '/')
		if slash < 0 {
			return names
		}
		data = data[slash:]
		end := bytes.IndexAny(data[1:], "\x00\t\n\f\r ()<>[]{}/%") + 1
		if end == 0 {
			end = len(data)
		}
		token, name := data[:end], data[1:end]
		data = data[end:]
		if names[ast.PdfName(name)] {
			continue
		}
		names[ast.PdfName(name)] = true
		if bytes.IndexByte(name, '#') >= 0 {
			if tok, err := lexer.NewLexer(ioat.NewBytesReader(token, 0)).NextToken(); err == nil {
				names[ast.PdfName(strings.TrimPrefix(tok.Value, "/"))] = true
			}
		}
	}
}

// resourceBorrowers finds the content streams that name resources and state no
// /Resources, so that a reader looks the names up in the page's.
type resourceBorrowers struct {
	alloc *writer.ObjAllocator
	doc   *document.Document
	// settled holds what is known of an object reached before: true when it
	// reaches such a stream, false when nothing it reaches is one.
	settled map[ast.PdfIndirectRef]bool
}

// inResources reports whether something the /Resources dictionary res names
// borrows the page's resources.
func (b *resourceBorrowers) inResources(ctx context.Context, res ast.PdfDict) bool {
	return b.settle(func(seen map[ast.PdfIndirectRef]bool) bool {
		return b.resources(ctx, res, seen, 0)
	})
}

// inAnnotations reports whether an appearance stream of the annotations annots
// borrows the page's resources.
func (b *resourceBorrowers) inAnnotations(ctx context.Context, annots ast.PdfObject) bool {
	arr, err := resolveArrayAllocFirst(ctx, b.alloc, b.doc, annots)
	if err != nil {
		return false // An unresolvable /Annots shows no annotation.
	}
	for _, obj := range arr {
		annot, err := resolveDictAllocFirst(ctx, b.alloc, b.doc, obj)
		if err != nil {
			continue
		}
		appearances, err := resolveDictAllocFirst(ctx, b.alloc, b.doc, annot["AP"])
		if err != nil {
			continue
		}
		for _, appearance := range appearances {
			borrows := b.settle(func(seen map[ast.PdfIndirectRef]bool) bool {
				return b.appearance(ctx, appearance, seen)
			})
			if borrows {
				return true
			}
		}
	}
	return false
}

// settle runs walk and keeps what it learned. Only a walk that found nothing
// has read everything its objects reach: one that found a stream stopped there.
func (b *resourceBorrowers) settle(walk func(seen map[ast.PdfIndirectRef]bool) bool) bool {
	seen := make(map[ast.PdfIndirectRef]bool)
	if walk(seen) {
		return true
	}
	for ref := range seen {
		b.settled[ref] = false
	}
	return false
}

// appearance walks a value of an appearance dictionary: a stream, or a
// dictionary of the streams of each state (ISO 32000-1, 12.5.5).
func (b *resourceBorrowers) appearance(ctx context.Context, obj ast.PdfObject, seen map[ast.PdfIndirectRef]bool) bool {
	resolved, err := resolveAllocFirst(ctx, b.alloc, b.doc, obj)
	if err != nil {
		return false
	}
	states, ok := resolved.(ast.PdfDict)
	if !ok {
		return b.object(ctx, obj, seen, 0)
	}
	for _, state := range states {
		if b.object(ctx, state, seen, 0) {
			return true
		}
	}
	return false
}

// resources walks what a /Resources dictionary names.
func (b *resourceBorrowers) resources(ctx context.Context, res ast.PdfDict, seen map[ast.PdfIndirectRef]bool, depth int) bool {
	for _, key := range []ast.PdfName{"XObject", "Pattern", "Font", "ExtGState"} {
		category, err := resolveDictAllocFirst(ctx, b.alloc, b.doc, res[key])
		if err != nil {
			continue
		}
		for _, obj := range category {
			if b.object(ctx, obj, seen, depth) {
				return true
			}
		}
	}
	return false
}

// object walks one resource. Nesting past [maxScanDepth] counts as borrowing:
// the page then keeps the dictionary it shares.
func (b *resourceBorrowers) object(ctx context.Context, obj ast.PdfObject, seen map[ast.PdfIndirectRef]bool, depth int) bool {
	if depth > maxScanDepth {
		return true
	}
	if ref, ok := obj.(ast.PdfIndirectRef); ok {
		if borrows, ok := b.settled[ref]; ok {
			return borrows
		}
		if seen[ref] {
			return false
		}
		seen[ref] = true
		if b.value(ctx, obj, seen, depth) {
			b.settled[ref] = true
			return true
		}
		return false
	}
	return b.value(ctx, obj, seen, depth)
}

func (b *resourceBorrowers) value(ctx context.Context, obj ast.PdfObject, seen map[ast.PdfIndirectRef]bool, depth int) bool {
	resolved, err := resolveAllocFirst(ctx, b.alloc, b.doc, obj)
	if err != nil {
		return false // An unresolvable object is null, and draws nothing.
	}
	switch v := resolved.(type) {
	case ast.PdfStream:
		// A form or a tiling pattern. An image names no resource of a page.
		return v.Dict["Subtype"] != ast.PdfName("Image") && b.drawn(ctx, v.Dict, seen, depth)
	case ast.PdfDict:
		if v["Subtype"] == ast.PdfName("Type3") {
			return b.drawn(ctx, v, seen, depth)
		}
		return b.graphicsState(ctx, v, seen, depth)
	default:
		return false
	}
}

// drawn walks the dictionary of a content stream, or of the font its glyph
// descriptions belong to.
func (b *resourceBorrowers) drawn(ctx context.Context, dict ast.PdfDict, seen map[ast.PdfIndirectRef]bool, depth int) bool {
	own, err := resolveDictAllocFirst(ctx, b.alloc, b.doc, dict["Resources"])
	if err != nil || own == nil {
		return true
	}
	return b.resources(ctx, own, seen, depth+1)
}

// graphicsState walks what a graphics state parameter dictionary draws with
// (ISO 32000-1, Table 58): the group of its soft mask, and its font. A font or
// a shading pattern has neither.
func (b *resourceBorrowers) graphicsState(ctx context.Context, dict ast.PdfDict, seen map[ast.PdfIndirectRef]bool, depth int) bool {
	if mask, err := resolveDictAllocFirst(ctx, b.alloc, b.doc, dict["SMask"]); err == nil && mask["G"] != nil {
		if b.object(ctx, mask["G"], seen, depth+1) {
			return true
		}
	}
	font, err := resolveArrayAllocFirst(ctx, b.alloc, b.doc, dict["Font"])
	return err == nil && len(font) > 0 && b.object(ctx, font[0], seen, depth+1)
}
