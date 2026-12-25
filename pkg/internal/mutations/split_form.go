package mutations

import (
	"context"
	"maps"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// formIndex is the interactive form of a [SplitSource], read once so that a
// split learns what [fieldKidOverrides] would make of a field when it copies
// the field, without walking the others.
type formIndex struct {
	// regular reports that the field tree names each field once and nests no
	// deeper than the walk reads. What a field becomes then follows from the
	// field and the ones above it. The other trees are walked whole by each
	// split, and the index holds nothing of them.
	regular bool
	// annotPages is [SplitSource.annotationPages].
	annotPages map[int][]int
	// dict is the /AcroForm, nil when the source has none, ref its object, and
	// roots its /Fields.
	dict  ast.PdfDict
	ref   ast.PdfIndirectRef
	roots formKids
	// lists holds the /Kids of each field, by the object a split rewrites
	// them at: the array's when it has one, and the field's otherwise.
	lists map[int]formKids
	// parents maps each field to the one whose /Kids names it, 0 for a root.
	parents map[int]int
}

// formKids is a /Kids array of a field, or the /Fields of the form.
type formKids struct {
	// field is the object number of the field, and dict the field itself, nil
	// when the array is an object of its own.
	field int
	dict  ast.PdfDict
	kids  ast.PdfArray
	index pageIndex
}

// formIndex returns the source's form, one with no field when it has none.
func (s *SplitSource) formIndex(ctx context.Context) (*formIndex, error) {
	annotPages, err := s.annotationPages(ctx)
	if err != nil {
		return nil, err
	}
	return s.form.get(ctx, func() *formIndex { return newFormIndex(ctx, s.doc.Fork(), annotPages) })
}

// newFormIndex reads the form of doc, whose pages list the annotations
// annotPages holds.
func newFormIndex(ctx context.Context, doc *document.Document, annotPages map[int][]int) *formIndex {
	x := &formIndex{regular: true, annotPages: annotPages, lists: make(map[int]formKids), parents: make(map[int]int)}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil || catalog == nil {
		return x
	}
	dict, err := document.ResolveDict(ctx, doc, catalog.Dict["AcroForm"])
	if err != nil || dict == nil {
		return x
	}
	fields, err := document.ResolveArray(ctx, doc, dict["Fields"])
	if err != nil {
		return x
	}
	x.dict = dict
	x.ref, _ = catalog.Dict["AcroForm"].(ast.PdfIndirectRef)
	x.roots = formKids{kids: fields, index: x.kidIndex(fields)}
	for _, field := range fields {
		if !x.walk(ctx, doc, field, 0, 0) {
			return &formIndex{}
		}
	}
	return x
}

// walk indexes the field at obj, which parent lists, and the fields below it.
// It reports whether the tree is regular that far.
func (x *formIndex) walk(ctx context.Context, doc *document.Document, obj ast.PdfObject, parent, depth int) bool {
	ref, isRef := obj.(ast.PdfIndirectRef)
	if !isRef {
		return true
	}
	if _, seen := x.parents[ref.ObjectNum]; seen || depth > maxFieldParentDepth || ctx.Err() != nil {
		return false
	}
	x.parents[ref.ObjectNum] = parent
	field, err := document.ResolveDict(ctx, doc, ref)
	if err != nil || field == nil {
		return true
	}
	kidsObj, has := field["Kids"]
	if !has {
		return true
	}
	kids, err := document.ResolveArray(ctx, doc, kidsObj)
	if err != nil {
		return true
	}
	list := formKids{field: ref.ObjectNum, dict: field, kids: kids, index: x.kidIndex(kids)}
	at := ref.ObjectNum
	if array, isArray := kidsObj.(ast.PdfIndirectRef); isArray {
		list.dict, at = nil, array.ObjectNum
	}
	if _, seen := x.lists[at]; seen {
		return false
	}
	x.lists[at] = list
	for _, kid := range kids {
		if !x.walk(ctx, doc, kid, ref.ObjectNum, depth+1) {
			return false
		}
	}
	return true
}

// kidIndex indexes the kids of a field by the pages listing them: a kid no
// page lists is a field of its own, and stays whatever pages go.
func (x *formIndex) kidIndex(kids ast.PdfArray) pageIndex {
	var index pageIndex
	for i, kid := range kids {
		var pages []int
		if ref, isRef := kid.(ast.PdfIndirectRef); isRef {
			pages = x.annotPages[ref.ObjectNum]
		}
		index.add(i, pages, len(pages) == 0)
	}
	return index
}

// on returns the kids an output of taken lists, and whether it leaves some
// out.
func (k formKids) on(taken map[int]bool) (ast.PdfArray, bool) {
	positions := k.index.positions(taken)
	if len(positions) == len(k.kids) {
		return k.kids, false
	}
	kept := make(ast.PdfArray, len(positions))
	for i, at := range positions {
		kept[i] = k.kids[at]
	}
	return kept, true
}

// override returns what an output of the pages numbered taken holds in place
// of object num, and false when num is no object of the form, or one the
// output holds as it is.
func (x *formIndex) override(num int, taken map[int]bool) (ast.PdfObject, bool) {
	if x.dict != nil && num != 0 && num == x.ref.ObjectNum {
		kept, short := x.roots.on(taken)
		if !short {
			return nil, false
		}
		form := maps.Clone(x.dict)
		form["Fields"] = kept
		return form, true
	}
	list, known := x.lists[num]
	if !known {
		return nil, false
	}
	// The walk of the form stops at a widget of a page left out.
	for field := list.field; field != 0; field = x.parents[field] {
		if pages := x.annotPages[field]; len(pages) > 0 && !touchesAny(pages, taken) {
			return nil, false
		}
	}
	kept, short := list.on(taken)
	switch {
	case !short:
		return nil, false
	case list.dict == nil:
		return kept, true
	}
	field := maps.Clone(list.dict)
	field["Kids"] = kept
	return field, true
}

// leftOutFieldOverrides returns the fields of doc's form as an output of pages,
// some of allPages, holds them (see [fieldKidOverrides]).
func leftOutFieldOverrides(ctx context.Context, doc *document.Document, allPages, pages []*document.Page) map[int]ast.PdfObject {
	elsewhere := unselectedPages(allPages, pages)
	if len(elsewhere) == 0 {
		return nil
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil || catalog == nil {
		return nil
	}
	dropped := droppedPageAnnots(ctx, nil, doc, allPages, elsewhere)
	// The truncation flag is dropped here on purpose. A copy goes outward from
	// the pages it takes, so a page it leaves is not reachable from what it
	// copies however deep the field tree runs; measured across chain depths
	// well past the bound, split and insert never carried the excluded page.
	// Only delete, which rewrites whatever the catalog reaches, has to refuse.
	overrides, _ := fieldKidOverrides(ctx, nil, doc, catalog.Dict, dropped)
	return overrides
}
