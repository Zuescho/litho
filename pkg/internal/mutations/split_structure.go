package mutations

import (
	"context"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// structIndexedKids is how many kids an array holds before [structIndex]
// indexes it by page. Not spec-mandated: a prune looks at each kid of a shorter
// array, which costs less than the index of it holds.
const structIndexedKids = 32

// structFate says what a prune does with an element, or another kid of one,
// when none of the pages it names stays.
type structFate int

const (
	// structStays is the fate of an element that describes no content: it
	// loses nothing, so it stays, and carries nothing (see
	// [structPrune.element]).
	structStays structFate = iota
	// structGoes is the fate of what describes content on named pages alone.
	structGoes
	// structWalked is the fate of what the pages do not settle, as content
	// that names no page: every prune walks it.
	structWalked
)

// structNode is one indirect element of a [structIndex].
type structNode struct {
	fate structFate
	// pages holds the pages the element and what is below it describe content
	// on, by object number, ascending.
	pages []int
	// parent is the element listing this one in /K, 0 for one the tree root
	// or an element written directly in another's /K lists.
	parent int
	// stray is set on an element no /K lists.
	stray bool
}

// structIndex is what [newStructSource] reads of the whole of a structure
// tree, and, for a [SplitSource], the tree itself: a split then walks the
// elements describing its own pages, with those above them, and answers for
// the others from the index.
//
// The verdict of a prune on an element follows from the pages its content
// names, whatever names the element, as long as each element is named once.
// That is what the index requires of a tree (ISO 32000-1, 14.7.2). A split of
// a document whose tree breaks it, or nests deeper than the prune reads, walks
// the whole tree.
type structIndex struct {
	// absent is set when the document has no structure tree, or one a copy
	// cannot carry.
	absent  bool
	rootRef ast.PdfIndirectRef
	root    ast.PdfDict
	// document is the root's Document element (see [rootDocument]).
	document ast.PdfIndirectRef
	// parentTree and nextKey are those of [structSource], and named maps each
	// identifier the /IDTree lists to its element.
	parentTree map[int]ast.PdfObject
	nextKey    int
	named      map[string]ast.PdfObject

	// regular is set when the index holds the tree, in the fields below.
	regular bool
	// highest is the document's highest object number.
	highest int
	nodes   map[int]*structNode
	// lists holds the long /K arrays by the object number of the array, or of
	// the element or tree root holding it directly, and dicts those elements.
	lists map[int]structList
	dicts map[int]ast.PdfDict
	// arrays holds the object numbers of the /K arrays that have one.
	arrays map[int]bool
	// walked holds the elements each prune walks though the /K entries it
	// follows may not lead there: the strays, by page, and the elements that
	// stay without describing content while something else names them.
	walked []ast.PdfIndirectRef
	at     pageIndex
	// ids maps each element the /IDTree names to its identifiers.
	ids map[int][]string
}

// structList is a /K array and the pages of its kids.
type structList struct {
	kids  ast.PdfArray
	index pageIndex
}

// structIndex returns the source's structure tree.
func (s *SplitSource) structIndex(ctx context.Context) (*structIndex, error) {
	annotPages, err := s.annotationPages(ctx)
	if err != nil {
		return nil, err
	}
	return s.structure.get(ctx, func() *structIndex { return newStructIndex(ctx, s.doc.Fork(), annotPages) })
}

// newStructIndex reads the structure tree of doc, whose pages list the
// annotations annotPages holds, and indexes it.
func newStructIndex(ctx context.Context, doc *document.Document, annotPages map[int][]int) *structIndex {
	catalogRef, ok := CatalogRef(ctx, doc)
	if !ok {
		return &structIndex{absent: true}
	}
	catalog, err := CatalogDict(ctx, doc, catalogRef)
	if err != nil {
		return &structIndex{absent: true}
	}
	x := readStructTree(ctx, nil, doc, catalog)
	if x.absent {
		return x
	}
	x.highest = doc.HighestObjectNumber(ctx)
	x.nodes = make(map[int]*structNode)
	x.lists = make(map[int]structList)
	x.dicts = make(map[int]ast.PdfDict)
	x.arrays = make(map[int]bool)
	x.ids = make(map[int][]string)
	w := &structIndexer{index: x, doc: doc, annotPages: annotPages, lone: make(map[int][]int), kept: make(map[int]bool)}
	x.regular = w.run(ctx)
	return x
}

// readStructTree reads the entries of the structure tree catalog names, from
// alloc first.
func readStructTree(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, catalog ast.PdfDict) *structIndex {
	rootObj, has := catalog["StructTreeRoot"]
	if !has {
		return &structIndex{absent: true}
	}
	root, err := resolveDictAllocFirst(ctx, alloc, doc, rootObj)
	if err != nil || root == nil {
		// An unresolvable /StructTreeRoot is null (ISO 32000-1, 7.3.10): no
		// structure tree to copy.
		return &structIndex{absent: true}
	}
	entries, maxKey, ok := readStructParentTree(ctx, alloc, doc, root["ParentTree"])
	if !ok {
		doc.Logger.Debug("structure copy: the /ParentTree cannot be read whole, copying the pages without their structure")
		return &structIndex{absent: true}
	}
	named, ok := readNameTree(ctx, alloc, doc, root["IDTree"])
	if !ok {
		doc.Logger.Debug("structure copy: the /IDTree cannot be read whole, leaving the identifiers out")
	}
	x := &structIndex{
		root:       root,
		document:   rootDocument(ctx, alloc, doc, root),
		parentTree: entries,
		nextKey:    maxKey + 1,
		named:      named,
	}
	x.rootRef, _ = rootObj.(ast.PdfIndirectRef)
	if next, ok := intEntry(ctx, doc, root["ParentTreeNextKey"]); ok && next > x.nextKey {
		x.nextKey = next
	}
	return x
}

// structIndexer builds a [structIndex].
type structIndexer struct {
	index      *structIndex
	doc        *document.Document
	annotPages map[int][]int
	// lone holds the slice of each page that the elements on that page alone
	// share.
	lone map[int][]int
	// kept holds the elements describing no content that something other than
	// their parent's /K names, or that name something else.
	kept map[int]bool
}

// structReach is what the index holds of a kid of an element.
type structReach struct {
	fate  structFate
	pages []int
}

// run indexes the tree and reports whether it is regular.
func (w *structIndexer) run(ctx context.Context) bool {
	x := w.index
	if _, ok := w.kids(ctx, x.root["K"], structOwner{num: x.rootRef.ObjectNum}, 0); !ok {
		return false
	}
	var strays []int
	reach := func(obj ast.PdfObject) bool {
		ref, isRef := obj.(ast.PdfIndirectRef)
		if !isRef {
			return true
		}
		if _, known := x.nodes[ref.ObjectNum]; !known {
			elem, err := document.ResolveDict(ctx, w.doc, ref)
			if err != nil || elem == nil {
				return true
			}
			if _, isElement := elem["S"].(ast.PdfName); !isElement {
				return true
			}
			if _, ok := w.element(ctx, ref, elem, structOwner{}, 0); !ok {
				return false
			}
			x.nodes[ref.ObjectNum].stray = true
			strays = append(strays, ref.ObjectNum)
		}
		w.kept[ref.ObjectNum] = true
		return true
	}
	for _, key := range slices.Sorted(maps.Keys(x.parentTree)) {
		for _, elem := range structKidList(ctx, nil, w.doc, x.parentTree[key]) {
			if !reach(elem) {
				return false
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(x.named)) {
		if !reach(x.named[id]) {
			return false
		}
		if ref, isRef := x.named[id].(ast.PdfIndirectRef); isRef {
			x.ids[ref.ObjectNum] = append(x.ids[ref.ObjectNum], id)
		}
	}

	walk := func(num int, node *structNode, always bool) {
		x.at.add(len(x.walked), node.pages, always)
		x.walked = append(x.walked, ast.PdfIndirectRef{ObjectNum: num})
	}
	for _, num := range strays {
		// One a later stray lists in /K is reached through it.
		if node := x.nodes[num]; node.stray {
			walk(num, node, node.fate != structGoes)
		}
	}
	for _, num := range slices.Sorted(maps.Keys(w.kept)) {
		if node := x.nodes[num]; node != nil && !node.stray && node.fate == structStays {
			walk(num, node, true)
		}
	}
	return ctx.Err() == nil
}

// structOwner is what lists a kid: its object number, 0 when it has none, that
// of the closest element above that has one, and the page its /Pg names.
type structOwner struct {
	num, above int
	page       int
	paged      bool
}

// kids indexes a /K entry as [structPrune.kids] walks it, and returns what
// each kid reaches together. It reports false when the tree is not regular.
func (w *structIndexer) kids(ctx context.Context, kidsObj ast.PdfObject, owner structOwner, depth int) (structReach, bool) {
	if depth > maxStructTreeDepth || ctx.Err() != nil {
		return structReach{}, false
	}
	if kidsObj == nil {
		return structReach{}, true
	}
	arr, err := document.ResolveArray(ctx, w.doc, kidsObj)
	if err != nil {
		return w.kid(ctx, kidsObj, owner, depth)
	}
	at := owner.num
	if ref, isRef := kidsObj.(ast.PdfIndirectRef); isRef {
		if w.index.arrays[ref.ObjectNum] {
			return structReach{}, false
		}
		w.index.arrays[ref.ObjectNum] = true
		at = ref.ObjectNum
	}

	list := structList{kids: arr}
	var out structReach
	pages := make([][]int, 0, len(arr))
	for i, kid := range arr {
		reach, ok := w.kid(ctx, kid, owner, depth)
		if !ok {
			return structReach{}, false
		}
		list.index.add(i, reach.pages, reach.fate != structGoes)
		pages = append(pages, reach.pages)
		out.fate = max(out.fate, reach.fate)
	}
	out.pages = sortedUnion(pages)
	if len(arr) > structIndexedKids && at != 0 {
		w.index.lists[at] = list
	}
	return out, true
}

// kid indexes one kid as [structPrune.kid] decides on it.
func (w *structIndexer) kid(ctx context.Context, kid ast.PdfObject, owner structOwner, depth int) (structReach, bool) {
	onOwnerPage := structReach{fate: structWalked}
	if owner.paged {
		onOwnerPage = w.on(owner.page)
	}
	if _, isInt := kid.(ast.PdfInt); isInt {
		return onOwnerPage, true
	}
	dict, err := document.ResolveDict(ctx, w.doc, kid)
	if err != nil || dict == nil {
		return structReach{}, true
	}
	kind, _ := dict["Type"].(ast.PdfName)
	if kind != "MCR" && kind != "OBJR" {
		return w.element(ctx, kid, dict, owner, depth)
	}
	if own, has := dict["Pg"]; has {
		if ref, isRef := own.(ast.PdfIndirectRef); isRef {
			return w.on(ref.ObjectNum), true
		}
		onOwnerPage = structReach{fate: structWalked}
	}
	if onOwnerPage.fate == structGoes || kind == "MCR" {
		return onOwnerPage, true
	}
	// An object reference naming no page goes with the pages listing its
	// annotation (see [structPrune.objectOnGonePage]).
	if ref, isRef := dict["Obj"].(ast.PdfIndirectRef); isRef {
		if target, err := document.ResolveObject(ctx, w.doc, ref); err == nil {
			if annot, isDict := target.(ast.PdfDict); isDict {
				if _, isAnnotation := annot["Subtype"].(ast.PdfName); isAnnotation {
					return structReach{fate: structGoes, pages: w.annotPages[ref.ObjectNum]}, true
				}
			}
		}
	}
	return onOwnerPage, true
}

// on returns the reach of content on page.
func (w *structIndexer) on(page int) structReach {
	pages, known := w.lone[page]
	if !known {
		pages = []int{page}
		w.lone[page] = pages
	}
	return structReach{fate: structGoes, pages: pages}
}

// element indexes the element at obj, holding elem, as [structPrune.element]
// decides on it.
func (w *structIndexer) element(ctx context.Context, obj ast.PdfObject, elem ast.PdfDict, owner structOwner, depth int) (structReach, bool) {
	x := w.index
	ref, isRef := obj.(ast.PdfIndirectRef)
	if isRef {
		if node, seen := x.nodes[ref.ObjectNum]; seen {
			if node == nil || !node.stray {
				return structReach{}, false
			}
			// Reached first from the /ParentTree or the /IDTree.
			node.stray, node.parent = false, owner.num
			return structReach{fate: node.fate, pages: node.pages}, true
		}
		x.nodes[ref.ObjectNum] = nil
	}

	self := structOwner{num: ref.ObjectNum, above: ref.ObjectNum}
	if !isRef {
		self.above = owner.above
	}
	var pg ast.PdfIndirectRef
	pg, self.paged = elem["Pg"].(ast.PdfIndirectRef)
	self.page = pg.ObjectNum
	reach, ok := w.kids(ctx, elem["K"], self, depth+1)
	if !ok {
		return structReach{}, false
	}
	if self.paged {
		reach.fate = max(reach.fate, structGoes)
		reach.pages = sortedUnion([][]int{w.on(self.page).pages, reach.pages})
	}
	if !isRef {
		// The names of an element written directly in another's /K are the
		// output's too (see [structPrune.keptNames]).
		if _, has := elem["ID"]; has && owner.above != 0 {
			w.kept[owner.above] = true
		}
		return reach, true
	}
	if ref.ObjectNum == x.document.ObjectNum {
		reach.fate = structWalked
	}
	x.nodes[ref.ObjectNum] = &structNode{fate: reach.fate, pages: reach.pages, parent: owner.num}
	if _, listed := x.lists[ref.ObjectNum]; listed {
		x.dicts[ref.ObjectNum] = elem
	}
	_, hasID := elem["ID"]
	_, hasRef := elem["Ref"]
	parent, _ := elem["P"].(ast.PdfIndirectRef)
	if hasID || hasRef || owner.num == 0 || parent.ObjectNum != owner.num {
		w.kept[ref.ObjectNum] = true
	}
	return reach, true
}

// holds reports whether the index speaks for the tree once overrides stand in
// for some of the document's objects: none of them is part of the tree.
func (x *structIndex) holds(overrides map[int]ast.PdfObject) bool {
	if x.absent {
		return true
	}
	for num := range overrides {
		if _, isNode := x.nodes[num]; isNode || x.arrays[num] || num == x.rootRef.ObjectNum {
			return false
		}
	}
	return x.regular
}

// namedElements returns the elements a prune keeping pages walks besides those
// the /K entries lead to: every one the /ParentTree and the /IDTree name, or
// those the index says the walk may miss.
func (x *structIndex) namedElements(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, pages map[int]bool) ast.PdfArray {
	var out ast.PdfArray
	if x.regular {
		for _, at := range x.at.positions(pages) {
			out = append(out, x.walked[at])
		}
		return out
	}
	for _, key := range slices.Sorted(maps.Keys(x.parentTree)) {
		out = append(out, structKidList(ctx, alloc, doc, x.parentTree[key])...)
	}
	for _, id := range slices.Sorted(maps.Keys(x.named)) {
		out = append(out, x.named[id])
	}
	return out
}

// keptIDs returns the entries of the /IDTree whose element p, a prune that
// walked the elements [structIndex.namedElements] returns, kept.
func (x *structIndex) keptIDs(ctx context.Context, p *structPrune) map[string]ast.PdfObject {
	out := make(map[string]ast.PdfObject)
	if x.regular {
		for num := range p.memo {
			if p.kept(num) {
				for _, id := range x.ids[num] {
					out[id] = x.named[id]
				}
			}
		}
		return out
	}
	for id, elem := range x.named {
		if p.subtree(ctx, elem) {
			out[id] = elem
		}
	}
	return out
}

// list returns the kids of kidsObj, the /K entry of owner, when it is an array
// the index holds.
func (x *structIndex) list(owner int, kidsObj ast.PdfObject) (structList, bool) {
	if x == nil {
		return structList{}, false
	}
	if ref, isRef := kidsObj.(ast.PdfIndirectRef); isRef {
		if !x.arrays[ref.ObjectNum] {
			// The entry is a lone kid.
			return structList{}, false
		}
		owner = ref.ObjectNum
	}
	list, long := x.lists[owner]
	return list, long
}

// goes reports whether a prune keeping pages drops element num without
// walking it.
func (x *structIndex) goes(num int, pages map[int]bool) bool {
	node := x.nodes[num]
	return node != nil && node.fate == structGoes && !touchesAny(node.pages, pages)
}

// passedOver returns what the output holds in place of element num, which no
// walk of the prune reached, and false when num is no such element or is held
// as it is. An element that goes is null, and one that stays without
// describing content names the tree root as its parent when its own went: what
// the prune writes for the elements it reaches (see [newStructSource] and
// [structPrune.repointParents]).
func (s *structSource) passedOver(ctx context.Context, num int) (ast.PdfObject, bool) {
	x := s.prune.index
	if x == nil {
		return nil, false
	}
	node := x.nodes[num]
	if _, decided := s.prune.memo[num]; decided || node == nil {
		return nil, false
	}
	if node.fate == structGoes {
		return ast.PdfNull{}, true
	}
	if node.parent == 0 || node.parent == s.rootRef.ObjectNum || s.prune.kept(node.parent) {
		return nil, false
	}
	elem, err := document.ResolveDict(ctx, s.doc, ast.PdfIndirectRef{ObjectNum: num})
	if err != nil || elem == nil {
		return nil, false
	}
	return rootedElement(elem, s.rootRef), true
}
