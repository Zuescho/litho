package mutations

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// maxParentTreeKey is the highest parent tree key an added link takes: the
// largest integer ISO 32000-1, Annex C, Table C.1 expects a reader to handle.
// A tree whose next key is past it pairs no link.
const maxParentTreeKey = math.MaxInt32

// linkRectTolerance is how far apart, in points, two link rectangles may lie
// and still be the same link. Producers write coordinates rounded to a few
// decimals, so the same layout exported twice can differ in the last digit.
const linkRectTolerance = 0.01

// AddMissingLinks adds to the document each internal link of layoutPages that
// the page of the same position lacks, pointing at the page of the same
// position as the layout link's target, at the same place on it. A link is an
// annotation of subtype Link whose destination names a page (ISO 32000-1,
// 12.5.6.5); a link to a URI or another file is left alone. A page holds a
// layout link already when one of its links has the same rectangle.
//
// A tagged document gets a link only where one of its Link structure elements
// (ISO 32000-1, 14.8.4.4.2) is waiting for it: an element on the same page,
// with the same marked-content identifiers as the layout link's element, and
// holding no annotation. The link joins that element as an object reference,
// with a /StructParent the parent tree resolves to it (ISO 32000-1,
// 14.7.4.4), and its page gets /Tabs /S (ISO 14289-1, 7.18.3). Any other
// layout link is skipped, so a tagged document never gets an untagged
// annotation.
//
// It returns how many links it added, and how many it skipped for want of an
// element. A layout of another page count fails with [ErrPageCountMismatch].
func AddMissingLinks(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, readerPages []*document.Page, layoutDoc *document.Document, layoutPages []*document.Page) (MissingLinks, error) {
	pages := StagedPages(ctx, alloc, doc, readerPages)
	if len(pages) != len(layoutPages) {
		return MissingLinks{}, fmt.Errorf("%w: the document has %d pages, the layout %d", ErrPageCountMismatch, len(pages), len(layoutPages))
	}
	layoutPageMap := document.BuildPageMap(layoutPages)

	tags, err := readLinkTags(ctx, alloc, doc, layoutDoc)
	if err != nil {
		return MissingLinks{}, err
	}

	var result MissingLinks
	for i, page := range pages {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		pageDict := latestPageDict(alloc, page)
		annotsObj := pageDict["Annots"]
		annots, _ := resolveArrayAllocFirst(ctx, alloc, doc, annotsObj) //nolint:errcheck // An unresolvable /Annots is null (ISO 32000-1, 7.3.10): the page shows no annotation.
		present := linkRects(ctx, alloc, doc, annots)

		var newAnnots ast.PdfArray
		for _, layoutObj := range layoutAnnots(ctx, layoutDoc, layoutPages[i]) {
			layoutAnnot, err := document.ResolveDict(ctx, layoutDoc, layoutObj)
			if err != nil || layoutAnnot == nil {
				continue
			}
			if name, _ := document.ResolveName(ctx, layoutDoc, layoutAnnot["Subtype"]); name != "Link" {
				continue
			}
			rect, ok := numberArray(ctx, layoutDoc, layoutAnnot["Rect"], 4)
			if !ok || slices.ContainsFunc(present, func(r ast.PdfArray) bool { return sameRect(r, rect) }) {
				continue
			}
			dest := linkDestination(ctx, layoutDoc, layoutAnnot)
			target := document.ResolveDestinationPage(ctx, layoutDoc, dest, layoutPageMap)
			if target == 0 {
				continue
			}
			annot := linkAnnotation(ctx, layoutDoc, layoutAnnot, rect, dest, pages[target-1].Ref, page.Ref)
			if tags == nil {
				newAnnots = append(newAnnots, alloc.Alloc(annot))
				present = append(present, rect)
				continue
			}
			elemRef, ok := tags.claim(ctx, layoutDoc, layoutAnnot, layoutPages[i].Ref, page.Ref)
			if !ok {
				result.Skipped++
				continue
			}
			annot["StructParent"] = ast.PdfInt(tags.nextKey)
			annotRef := alloc.Alloc(annot)
			tags.attach(ctx, alloc, doc, elemRef, annotRef, page.Ref)
			newAnnots = append(newAnnots, annotRef)
			present = append(present, rect)
		}
		if len(newAnnots) == 0 {
			continue
		}

		updated := maps.Clone(pageDict)
		all := append(slices.Clone(annots), newAnnots...)
		if ref, isRef := annotsObj.(ast.PdfIndirectRef); isRef && len(annots) > 0 {
			alloc.AllocAt(ref.ObjectNum, all)
		} else {
			updated["Annots"] = all
		}
		if tags != nil {
			updated["Tabs"] = ast.PdfName("S")
		}
		alloc.AllocAt(page.Ref.ObjectNum, updated)
		result.Added += len(newAnnots)
	}
	if tags != nil && result.Added > 0 {
		tags.write(alloc)
	}
	return result, nil
}

// MissingLinks counts what [AddMissingLinks] did: the links it added, and
// those a tagged document lacked but got none, as it has no Link element
// waiting for them.
type MissingLinks struct {
	Added   int
	Skipped int
}

// layoutAnnots returns a layout page's /Annots, nil when it has none or they
// do not resolve.
func layoutAnnots(ctx context.Context, doc *document.Document, page *document.Page) ast.PdfArray {
	annots, err := document.ResolveArray(ctx, doc, page.Dict["Annots"])
	if err != nil {
		return nil
	}
	return annots
}

// linkRects returns the rectangles of the links among annots.
func linkRects(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, annots ast.PdfArray) []ast.PdfArray {
	var rects []ast.PdfArray
	for _, obj := range annots {
		annot, err := resolveDictAllocFirst(ctx, alloc, doc, obj)
		if err != nil || annot == nil {
			continue
		}
		if name, _ := document.ResolveName(ctx, doc, annot["Subtype"]); name != "Link" {
			continue
		}
		if rect, ok := numberArray(ctx, doc, annot["Rect"], 4); ok {
			rects = append(rects, rect)
		}
	}
	return rects
}

// numberArray resolves obj to an array of n numbers, written direct.
func numberArray(ctx context.Context, doc *document.Document, obj ast.PdfObject, n int) (ast.PdfArray, bool) {
	arr, err := document.ResolveArray(ctx, doc, obj)
	if err != nil || len(arr) != n {
		return nil, false
	}
	out := make(ast.PdfArray, n)
	for i, v := range arr {
		resolved, err := document.ResolveObject(ctx, doc, v)
		if err != nil {
			return nil, false
		}
		f, ok := document.Number(resolved)
		if !ok {
			return nil, false
		}
		out[i] = ast.PdfReal(f)
	}
	return out, true
}

// sameRect reports whether two rectangles of four numbers lie within
// [linkRectTolerance] of each other, corner by corner.
func sameRect(a, b ast.PdfArray) bool {
	for i := range 4 {
		if math.Abs(document.Float(a[i])-document.Float(b[i])) > linkRectTolerance {
			return false
		}
	}
	return true
}

// linkDestination returns a link's destination: its /Dest, or the /D of its
// GoTo action (ISO 32000-1, 12.6.4.2). nil when it has neither.
func linkDestination(ctx context.Context, doc *document.Document, annot ast.PdfDict) ast.PdfObject {
	if dest, has := annot["Dest"]; has {
		return dest
	}
	action, err := document.ResolveDict(ctx, doc, annot["A"])
	if err != nil || action == nil {
		return nil
	}
	if name, _ := document.ResolveName(ctx, doc, action["S"]); name != "GoTo" {
		return nil
	}
	return action["D"]
}

// linkAnnotation returns the link to add for a layout link: its rectangle, an
// explicit destination naming target in place of the layout's page, and the
// layout link's look and description where they are written as plain values.
func linkAnnotation(ctx context.Context, layoutDoc *document.Document, layoutAnnot ast.PdfDict, rect ast.PdfArray, dest ast.PdfObject, target, page ast.PdfIndirectRef) ast.PdfDict {
	annot := ast.PdfDict{
		"Type":    ast.PdfName("Annot"),
		"Subtype": ast.PdfName("Link"),
		"Rect":    rect,
		"P":       page,
	}
	annot["Dest"] = explicitDestination(ctx, layoutDoc, dest, target)
	for _, key := range []ast.PdfName{"Border", "C"} {
		if arr, ok := numberArray(ctx, layoutDoc, layoutAnnot[key], lenOf(ctx, layoutDoc, layoutAnnot[key])); ok {
			annot[key] = arr
		}
	}
	if quads, ok := numberArray(ctx, layoutDoc, layoutAnnot["QuadPoints"], lenOf(ctx, layoutDoc, layoutAnnot["QuadPoints"])); ok && len(quads) > 0 && len(quads)%8 == 0 {
		annot["QuadPoints"] = quads
	}
	if f, err := document.ResolveInt(ctx, layoutDoc, layoutAnnot["F"]); err == nil && f != 0 {
		annot["F"] = f
	}
	if h, err := document.ResolveName(ctx, layoutDoc, layoutAnnot["H"]); err == nil && h != "" {
		annot["H"] = h
	}
	if s, err := document.ResolveString(ctx, layoutDoc, layoutAnnot["Contents"]); err == nil && len(s) > 0 {
		annot["Contents"] = s
	}
	return annot
}

// lenOf returns the length of the array obj resolves to, 0 when it is none.
func lenOf(ctx context.Context, doc *document.Document, obj ast.PdfObject) int {
	arr, err := document.ResolveArray(ctx, doc, obj)
	if err != nil {
		return 0
	}
	return len(arr)
}

// explicitDestination returns dest as an explicit destination array (ISO
// 32000-1, 12.3.2.2) naming target, keeping its fit type and its numbers. A
// destination it cannot read whole fits target's page in the window.
func explicitDestination(ctx context.Context, doc *document.Document, dest ast.PdfObject, target ast.PdfIndirectRef) ast.PdfArray {
	fit := ast.PdfArray{target, ast.PdfName("Fit")}
	var arr ast.PdfArray
	resolved, err := document.ResolveObject(ctx, doc, dest)
	if err != nil {
		return fit
	}
	switch v := resolved.(type) {
	case ast.PdfName:
		arr, err = document.ResolveNamedDest(ctx, doc, string(v))
	case ast.PdfString:
		arr, err = document.ResolveNamedDest(ctx, doc, document.DecodePdfString(v))
	default:
		arr, err = document.ResolveDestValue(ctx, doc, v)
	}
	if err != nil || len(arr) < 2 {
		return fit
	}
	out := ast.PdfArray{target}
	for _, v := range arr[1:] {
		resolved, err := document.ResolveObject(ctx, doc, v)
		if err != nil {
			return fit
		}
		switch r := resolved.(type) {
		case ast.PdfName, ast.PdfInt, ast.PdfReal, ast.PdfNull:
			out = append(out, r)
		default:
			return fit
		}
	}
	return out
}

// linkTags pairs the layout's Link structure elements with the document's
// that hold no annotation, and records the parent tree entries the added
// links take.
type linkTags struct {
	rootRef ast.PdfIndirectRef
	root    ast.PdfDict

	parentTree map[int]ast.PdfObject
	nextKey    int

	layoutParentTree map[int]ast.PdfObject

	// waiting maps a Link element that holds no annotation, by its page and
	// marked-content identifiers (see [linkElementKey]), to its reference.
	waiting map[string]ast.PdfIndirectRef

	// elements holds the elements the added links joined, as they now read.
	elements map[int]ast.PdfDict
}

// readLinkTags reads what pairing needs from a tagged document, the one whose
// catalog has a /StructTreeRoot (ISO 32000-1, 14.7.2). It returns nil for an
// untagged document, and an error only for a cancellation. A tagged document
// whose trees it cannot read whole gets a value that pairs nothing.
func readLinkTags(ctx context.Context, alloc *writer.ObjAllocator, doc, layoutDoc *document.Document) (*linkTags, error) {
	catalogRef, ok := doc.CatalogRef(ctx)
	if !ok {
		return nil, nil
	}
	catalog, err := resolveDictAllocFirst(ctx, alloc, doc, catalogRef)
	if err != nil || catalog == nil {
		return nil, ctx.Err()
	}
	rootRef, isRef := catalog["StructTreeRoot"].(ast.PdfIndirectRef)
	if !isRef {
		return nil, nil
	}
	t := &linkTags{rootRef: rootRef, waiting: make(map[string]ast.PdfIndirectRef), elements: make(map[int]ast.PdfDict)}
	root, err := resolveDictAllocFirst(ctx, alloc, doc, rootRef)
	if err != nil || root == nil {
		return t, ctx.Err()
	}
	parentTree, maxKey, ok := readStructParentTree(ctx, alloc, doc, root["ParentTree"])
	if !ok {
		return t, ctx.Err()
	}
	layoutRoot := layoutStructTreeRoot(ctx, layoutDoc)
	if layoutRoot == nil {
		return t, ctx.Err()
	}
	layoutParentTree, _, ok := readParentTree(ctx, nil, layoutDoc, layoutRoot["ParentTree"])
	if !ok {
		return t, ctx.Err()
	}
	nextKey := max(maxKey, -1) + 1
	if next, err := document.ResolveInt(ctx, doc, root["ParentTreeNextKey"]); err == nil {
		nextKey = max(nextKey, intconv.Clamp(next))
	}
	if maxKey >= maxParentTreeKey || nextKey > maxParentTreeKey {
		return t, ctx.Err()
	}
	t.root = root
	t.parentTree = parentTree
	t.nextKey = nextKey
	t.layoutParentTree = layoutParentTree
	t.collect(ctx, alloc, doc, root["K"])
	return t, ctx.Err()
}

// layoutStructTreeRoot returns the layout's /StructTreeRoot, nil when it has
// none.
func layoutStructTreeRoot(ctx context.Context, doc *document.Document) ast.PdfDict {
	catalogRef, ok := doc.CatalogRef(ctx)
	if !ok {
		return nil
	}
	catalog, err := document.ResolveDict(ctx, doc, catalogRef)
	if err != nil || catalog == nil {
		return nil
	}
	root, err := document.ResolveDict(ctx, doc, catalog["StructTreeRoot"])
	if err != nil {
		return nil
	}
	return root
}

// collect walks the structure tree from kids and records each Link element
// that holds no object reference. Each element is read once, at most
// [maxStructTreeDepth] deep.
func (t *linkTags) collect(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, kids ast.PdfObject) {
	visited := make(map[int]bool)
	var walk func(obj ast.PdfObject, depth int)
	walk = func(obj ast.PdfObject, depth int) {
		if depth > maxStructTreeDepth || ctx.Err() != nil {
			return
		}
		if arr, ok := obj.(ast.PdfArray); ok {
			for _, kid := range arr {
				walk(kid, depth+1)
			}
			return
		}
		ref, isRef := obj.(ast.PdfIndirectRef)
		if !isRef || visited[ref.ObjectNum] {
			return
		}
		visited[ref.ObjectNum] = true
		elem, err := resolveDictAllocFirst(ctx, alloc, doc, ref)
		if err != nil || elem == nil {
			return
		}
		if kind, _ := document.ResolveName(ctx, doc, elem["Type"]); kind != "" && kind != "StructElem" {
			return
		}
		if role, _ := document.ResolveName(ctx, doc, elem["S"]); role == "Link" {
			if key, objr := linkElementKey(ctx, doc, elem); key != "" && !objr {
				if _, taken := t.waiting[key]; !taken {
					t.waiting[key] = ref
				}
			}
		}
		kids, err := resolveAllocFirst(ctx, alloc, doc, elem["K"])
		if err != nil {
			return
		}
		walk(kids, depth+1)
	}
	walk(kids, 0)
}

// linkElementKey returns the key pairing a Link element across documents: the
// object number of the page its marked content sits on and its marked-content
// identifiers in order (ISO 32000-1, 14.7.4.2), and whether the element holds
// an object reference already. The key is empty for an element that holds no
// marked content, or whose marked content spans pages.
func linkElementKey(ctx context.Context, doc *document.Document, elem ast.PdfDict) (string, bool) {
	page, _ := elem["Pg"].(ast.PdfIndirectRef)
	kids, err := document.ResolveObject(ctx, doc, elem["K"])
	if err != nil {
		return "", false
	}
	list, isArray := kids.(ast.PdfArray)
	if !isArray {
		list = ast.PdfArray{kids}
	}
	var mcids []string
	objr := false
	for _, kid := range list {
		resolved, err := document.ResolveObject(ctx, doc, kid)
		if err != nil {
			continue
		}
		switch v := resolved.(type) {
		case ast.PdfInt:
			mcids = append(mcids, strconv.FormatInt(int64(v), 10))
		case ast.PdfDict:
			kind, _ := document.ResolveName(ctx, doc, v["Type"])
			switch kind {
			case "OBJR":
				objr = true
			case "MCR":
				if mcrPage, has := v["Pg"].(ast.PdfIndirectRef); has {
					if page.ObjectNum != 0 && mcrPage.ObjectNum != page.ObjectNum {
						return "", objr
					}
					page = mcrPage
				}
				mcid, err := document.ResolveInt(ctx, doc, v["MCID"])
				if err != nil {
					return "", objr
				}
				mcids = append(mcids, strconv.FormatInt(int64(mcid), 10))
			}
		}
	}
	if page.ObjectNum == 0 || len(mcids) == 0 {
		return "", objr
	}
	return strconv.Itoa(page.ObjectNum) + ":" + strings.Join(mcids, ","), objr
}

// claim returns the document's waiting Link element that pairs with the
// layout link's element, and removes it from those waiting. layoutPage and
// page are the link's page in either document.
func (t *linkTags) claim(ctx context.Context, layoutDoc *document.Document, layoutAnnot ast.PdfDict, layoutPage, page ast.PdfIndirectRef) (ast.PdfIndirectRef, bool) {
	if t.parentTree == nil {
		return ast.PdfIndirectRef{}, false
	}
	key, err := document.ResolveInt(ctx, layoutDoc, layoutAnnot["StructParent"])
	if _, has := layoutAnnot["StructParent"]; !has || err != nil {
		return ast.PdfIndirectRef{}, false
	}
	layoutElem, err := document.ResolveDict(ctx, layoutDoc, t.layoutParentTree[intconv.Clamp(key)])
	if err != nil || layoutElem == nil {
		return ast.PdfIndirectRef{}, false
	}
	layoutKey, _ := linkElementKey(ctx, layoutDoc, layoutElem)
	prefix := strconv.Itoa(layoutPage.ObjectNum) + ":"
	if !strings.HasPrefix(layoutKey, prefix) {
		return ast.PdfIndirectRef{}, false
	}
	waitingKey := strconv.Itoa(page.ObjectNum) + ":" + strings.TrimPrefix(layoutKey, prefix)
	ref, ok := t.waiting[waitingKey]
	if ok {
		delete(t.waiting, waitingKey)
	}
	return ref, ok
}

// attach makes annotRef a kid of the element elemRef names and records the
// element in the parent tree at the next key, the annotation's /StructParent.
func (t *linkTags) attach(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, elemRef, annotRef, page ast.PdfIndirectRef) {
	elem, ok := t.elements[elemRef.ObjectNum]
	if !ok {
		elem, _ = resolveDictAllocFirst(ctx, alloc, doc, elemRef) //nolint:errcheck // collect read it, so it resolves.
		elem = maps.Clone(elem)
	}
	var kids ast.PdfArray
	if resolved, err := resolveAllocFirst(ctx, alloc, doc, elem["K"]); err == nil {
		switch v := resolved.(type) {
		case nil, ast.PdfNull:
		case ast.PdfArray:
			kids = slices.Clone(v)
		default:
			kids = ast.PdfArray{v}
		}
	}
	elem["K"] = append(kids, ast.PdfDict{"Type": ast.PdfName("OBJR"), "Obj": annotRef, "Pg": page})
	t.elements[elemRef.ObjectNum] = elem
	alloc.AllocAt(elemRef.ObjectNum, elem)

	t.parentTree[t.nextKey] = elemRef
	t.nextKey++
}

// write queues the structure tree root with the parent tree as one node and
// its next key (ISO 32000-1, 14.7.4.4, Table 322).
func (t *linkTags) write(alloc *writer.ObjAllocator) {
	nums := make(ast.PdfArray, 0, 2*len(t.parentTree))
	for _, key := range slices.Sorted(maps.Keys(t.parentTree)) {
		nums = append(nums, ast.PdfInt(key), t.parentTree[key])
	}
	root := maps.Clone(t.root)
	root["ParentTree"] = ast.PdfDict{"Nums": nums}
	root["ParentTreeNextKey"] = ast.PdfInt(t.nextKey)
	alloc.AllocAt(t.rootRef.ObjectNum, root)
}
