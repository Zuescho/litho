package mutations

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// destSource is one source whose named destinations a split or a merge
// carries: its document, the copier that carried its pages, and the object
// numbers of those pages. tables are its named destinations, nil when they are
// yet to be read.
type destSource struct {
	doc    *document.Document
	copier *writer.Copier
	pages  map[int]bool
	tables *destTables
}

// pageObjectNums returns the object numbers of pages.
func pageObjectNums(pages []*document.Page) map[int]bool {
	nums := make(map[int]bool, len(pages))
	for _, page := range pages {
		nums[page.Ref.ObjectNum] = true
	}
	return nums
}

// rebuildDestinations writes the named destinations of every source onto dst,
// the output's catalog, or leaves dst untouched when no source names one on a
// page the output holds.
//
// A document names its destinations in the catalog's /Dests dictionary (ISO
// 32000-1, Table 28) or in the /Dests tree of its /Names dictionary (Table 31),
// and a link, an outline item or a view another document opens can name one
// (12.3.2.3). Split and merge build a fresh catalog and copied neither, so a
// table of contents, whose links a browser writes by name, opened nothing.
// The links of the copied pages already name their pages directly (see
// [pageDestOverrides]); the tables keep each name addressable from outside the
// file.
//
// Each table keeps the form its source wrote. A name two sources define keeps
// the first source's entry, as a name tree holds each key once (7.9.6): the
// later source's links still reach their own pages. An entry is carried only
// when its destination names a page the output holds, which also keeps the
// copy from following it into a page a split leaves out. It is written as the
// explicit destination array: the structure destination a dictionary value can
// add (ISO 32000-2, 12.3.2.3) names an element the output's structure tree
// rebuilt, and a destination naming its page by number (12.3.2.2) names a page
// whose number the copy changes.
//
// The tables are read best effort. A tree that cannot be walked whole loses
// the names past the break, never a page or a link.
func rebuildDestinations(ctx context.Context, alloc *writer.ObjAllocator, sources []destSource, dst ast.PdfDict) {
	dests := make(ast.PdfDict)
	var tree []destEntry
	inTree := make(map[string]bool)

	for _, src := range sources {
		if ctx.Err() != nil {
			return
		}
		if src.copier == nil {
			continue
		}
		tables := src.tables
		if tables == nil {
			tables = readDestTables(ctx, src.doc)
		}
		for _, named := range tables.dict.on(src.pages) {
			name := ast.PdfName(named.name)
			if _, taken := dests[name]; taken {
				continue
			}
			if dest, ok := carriedDest(ctx, src, named); ok {
				dests[name] = dest
			}
		}
		for _, named := range tables.tree.on(src.pages) {
			if inTree[named.name] {
				continue
			}
			if dest, ok := carriedDest(ctx, src, named); ok {
				inTree[named.name] = true
				tree = append(tree, destEntry{key: named.name, dest: dest})
			}
		}
	}

	if len(dests) > 0 {
		dst["Dests"] = alloc.Alloc(dests)
	}
	if len(tree) > 0 {
		// Keys are byte strings, ordered by byte value (ISO 32000-1, 7.9.6). A
		// root holding only /Names needs no /Limits or /Kids.
		sort.Slice(tree, func(i, j int) bool { return tree[i].key < tree[j].key })
		pairs := make(ast.PdfArray, 0, 2*len(tree))
		for _, e := range tree {
			pairs = append(pairs, ast.PdfString(e.key), e.dest)
		}
		addNameTree(alloc, dst, "Dests", alloc.Alloc(ast.PdfDict{"Names": pairs}))
	}
}

// destEntry is one key of a /Dests name tree and the destination it maps to.
type destEntry struct {
	key  string
	dest ast.PdfObject
}

// destTables are the named destinations of a document that name a page by
// reference: those of the catalog's /Dests dictionary, by name, and those of
// the /Dests tree of its /Names dictionary, in the tree's order.
type destTables struct {
	dict, tree destTable
}

// destTable is one of the [destTables].
type destTable struct {
	dests []namedDest
	// index says which destinations name each page, nil until
	// [destTables.indexPages] runs.
	index *pageIndex
}

// namedDest is a name and the explicit destination it maps to, on the page of
// object number page.
type namedDest struct {
	name string
	dest ast.PdfArray
	page int
}

// readDestTables returns the named destinations of doc.
func readDestTables(ctx context.Context, doc *document.Document) *destTables {
	tables := &destTables{}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil || catalog == nil {
		return tables
	}
	if dict, err := document.ResolveDict(ctx, doc, catalog.Dict["Dests"]); err == nil && dict != nil {
		for _, name := range slices.Sorted(maps.Keys(dict)) {
			tables.dict.add(ctx, doc, string(name), dict[name])
		}
	}
	names, err := document.ResolveDict(ctx, doc, catalog.Dict["Names"])
	if err != nil || names == nil {
		return tables
	}
	root, ok := names["Dests"]
	if !ok {
		return tables
	}
	walkErr := document.WalkNameTree(ctx, doc, root, func(key string, value ast.PdfObject) {
		if key != "" {
			tables.tree.add(ctx, doc, key, value)
		}
	})
	if walkErr != nil {
		doc.Logger.Debug("reading the named destinations of a source failed", slog.Any("err", walkErr))
	}
	return tables
}

// add records the destination name maps to, unless it names no page by
// reference.
func (t *destTable) add(ctx context.Context, doc *document.Document, name string, value ast.PdfObject) {
	arr, err := document.ResolveDestValue(ctx, doc, value)
	if err != nil || len(arr) == 0 {
		return
	}
	if page, ok := arr[0].(ast.PdfIndirectRef); ok {
		t.dests = append(t.dests, namedDest{name: name, dest: arr, page: page.ObjectNum})
	}
}

// indexPages indexes both tables by page, for a document whose destinations
// are read for a few pages at a time.
func (t *destTables) indexPages() {
	for _, table := range []*destTable{&t.dict, &t.tree} {
		table.index = &pageIndex{}
		for i, named := range table.dests {
			table.index.add(i, []int{named.page}, false)
		}
	}
}

// on returns the destinations on pages, in the table's order.
func (t *destTable) on(pages map[int]bool) []namedDest {
	var out []namedDest
	if t.index != nil {
		for _, at := range t.index.positions(pages) {
			out = append(out, t.dests[at])
		}
		return out
	}
	for _, named := range t.dests {
		if pages[named.page] {
			out = append(out, named)
		}
	}
	return out
}

// carriedDest returns the copy of named's destination, and false when it
// cannot be copied.
func carriedDest(ctx context.Context, src destSource, named namedDest) (ast.PdfObject, bool) {
	copied, err := src.copier.CopyObject(ctx, named.dest)
	if err != nil {
		src.doc.Logger.Debug("copying a named destination failed", slog.Any("err", err))
		return nil, false
	}
	return copied, true
}

// addNameTree names root as the key tree of the /Names dictionary of catalog,
// a catalog a rewrite builds, adding to the dictionary alloc holds for it or
// allocating one.
func addNameTree(alloc *writer.ObjAllocator, catalog ast.PdfDict, key ast.PdfName, root ast.PdfObject) {
	if ref, ok := catalog["Names"].(ast.PdfIndirectRef); ok {
		if names, ok := alloc.Pending()[ref.ObjectNum].(ast.PdfDict); ok {
			names[key] = root
			return
		}
	}
	catalog["Names"] = alloc.Alloc(ast.PdfDict{key: root})
}
