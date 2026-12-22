package remediation

import (
	"context"
	"maps"
	"reflect"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// resourceGraph is what the pages of a document reach through the resources
// and the annotations they name: a node for each object, however many pages
// and resource dictionaries name it, so building one and asking it about
// every page costs what the document holds and not that times its pages. It
// reaches everything [opaqueEntries] does, and the forms of soft masks.
type resourceGraph struct {
	doc *document.Document
	// pages holds the node of each page, by index.
	pages []*resourceNode
	// nodes holds every node, in the order the walk reached them.
	nodes []*resourceNode
	// byKey finds the node of an object.
	byKey map[resourceKey]*resourceNode
	// inherited finds the node of a /Resources pages inherit, by the
	// identity of its dictionary, which the page tree walk hands each.
	inherited map[uintptr]*resourceNode
	// contents holds what the content of each stream or page itself applies,
	// by the number of the object holding it: a glyph procedure several fonts
	// name is read once.
	contents map[int]contentStates
	// reads counts the contents read.
	reads int
	// walks counts the walks of [resourceGraph.applied], and marks the nodes
	// each has reached.
	walks int
}

// resourceKind says how a [resourceNode]'s object is read.
type resourceKind uint8

const (
	// leafNode is an object that names nothing the graph follows.
	leafNode resourceKind = iota
	pageNode
	resourcesNodeKind
	statesNode
	stateNode
	xobjectsNode
	patternsNode
	shadingNode
	fontsNode
	fontNode
	streamNode
)

// resourceKey names the node of an indirect object. scope tells apart the
// nodes of a glyph procedure that states no resources, one for each /Resources
// a font gives it, and is 0 otherwise.
type resourceKey struct {
	kind       resourceKind
	num, scope int
}

// resourceNode is a node of a [resourceGraph].
type resourceNode struct {
	kind resourceKind
	// num is the number of the object, 0 for one written directly.
	num int
	obj ast.PdfObject
	// next and prev are the nodes it names and those that name it.
	next, prev []*resourceNode
	// states is the /ExtGState the content of a page or a stream names its
	// graphics states in. scoped says that a font gives it its resources, and
	// bare that it has none of its own nor of a font's.
	states       ast.PdfDict
	scoped, bare bool
	// changes says that this object or one it reaches is replaced, and set
	// leads to the representative of the nodes it shares a replaced object
	// with ([resourceGraph.sets]).
	changes bool
	set     *resourceNode
	walk    int
}

// contentStates is what a content stream itself applies: the names its gs
// operators name, and unread when it does not parse.
type contentStates struct {
	names  []ast.PdfName
	unread bool
}

// newResourceGraph returns the graph of the pages of doc, entries their
// places in the page tree.
func newResourceGraph(ctx context.Context, doc *document.Document, pages []*document.Page, entries []annotPageEntry) (*resourceGraph, error) {
	g := &resourceGraph{
		doc:       doc,
		byKey:     make(map[resourceKey]*resourceNode),
		inherited: make(map[uintptr]*resourceNode),
		contents:  make(map[int]contentStates),
	}
	none := writer.NewObjAllocator(0)
	for i, pg := range pages {
		n := g.add(pageNode, treeNodeObject(ctx, none, doc, entries[i]), pg.Dict)
		g.pages = append(g.pages, n)
		n.states, _ = document.ResolveDict(ctx, doc, pg.DrawResources["ExtGState"])
		var inherited *resourceNode
		if own, err := document.ResolveDict(ctx, doc, pg.Dict["Resources"]); err == nil && own != nil {
			g.link(n, resourcesNodeKind, pg.Dict["Resources"], 0)
		} else if pg.DrawResources != nil {
			id := reflect.ValueOf(pg.DrawResources).Pointer()
			if inherited = g.inherited[id]; inherited == nil {
				inherited = g.add(resourcesNodeKind, 0, pg.DrawResources)
				g.inherited[id] = inherited
			}
			g.edge(n, inherited)
		}
		// Inherited resources written directly are replaced with the page
		// tree node that states them, which names them for the walk.
		if holder, ok := resourcesNode(ctx, none, doc, entries[i]); ok && !statesResources(pg.Dict) {
			if num := treeNodeObject(ctx, none, doc, holder); num > 0 {
				node := g.link(n, leafNode, ast.PdfIndirectRef{ObjectNum: num}, 0)
				if inherited != nil && len(node.next) == 0 {
					g.edge(node, inherited)
				}
			}
		}
	}
	for i := 0; i < len(g.nodes); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g.expand(ctx, g.nodes[i])
	}
	return g, nil
}

// treeNodeObject returns the number of the object that holds the page tree
// node: its own, or, for one written directly in its parent's /Kids, that of
// the array or of the node the array is written in ([writeTreeNode]).
func treeNodeObject(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, node annotPageEntry) int {
	for node.ref.ObjectNum <= 0 && node.parent != nil {
		node = *node.parent
		if ref, ok := liveTreeNode(ctx, alloc, doc, node)["Kids"].(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
			return ref.ObjectNum
		}
	}
	return node.ref.ObjectNum
}

// add appends a node to g.
func (g *resourceGraph) add(kind resourceKind, num int, obj ast.PdfObject) *resourceNode {
	n := &resourceNode{kind: kind, num: num, obj: obj}
	n.set = n
	g.nodes = append(g.nodes, n)
	return n
}

// edge records that from names to.
func (g *resourceGraph) edge(from, to *resourceNode) {
	from.next = append(from.next, to)
	to.prev = append(to.prev, from)
}

// link records that from names obj, read as kind, under scope, and returns
// its node, nil when there is no obj.
func (g *resourceGraph) link(from *resourceNode, kind resourceKind, obj ast.PdfObject, scope int) *resourceNode {
	if obj == nil {
		return nil
	}
	ref, ok := obj.(ast.PdfIndirectRef)
	if !ok || ref.ObjectNum <= 0 {
		n := g.add(kind, 0, obj)
		g.edge(from, n)
		return n
	}
	key := resourceKey{kind: kind, num: ref.ObjectNum, scope: scope}
	n := g.byKey[key]
	if n == nil {
		n = g.add(kind, ref.ObjectNum, obj)
		g.byKey[key] = n
	}
	g.edge(from, n)
	return n
}

// expand links n to what its object names.
func (g *resourceGraph) expand(ctx context.Context, n *resourceNode) {
	// An object that is no dictionary names nothing.
	dict, _ := document.ResolveDict(ctx, g.doc, n.obj)
	switch n.kind {
	case leafNode:
	case streamNode:
		g.expandStream(ctx, n)
	case pageNode:
		g.expandAnnotations(ctx, n, dict["Annots"])
	case resourcesNodeKind:
		g.link(n, statesNode, dict["ExtGState"], 0)
		g.link(n, xobjectsNode, dict["XObject"], 0)
		g.link(n, patternsNode, dict["Pattern"], 0)
		g.link(n, fontsNode, dict["Font"], 0)
	case statesNode:
		for _, name := range sortedDictKeys(dict) {
			g.link(n, stateNode, dict[name], 0)
		}
	case stateNode:
		if mask, err := document.ResolveDict(ctx, g.doc, dict["SMask"]); err == nil {
			g.link(n, streamNode, mask["G"], 0)
		}
	case xobjectsNode:
		for _, name := range sortedDictKeys(dict) {
			g.link(n, streamNode, dict[name], 0)
		}
	case patternsNode:
		for _, name := range sortedDictKeys(dict) {
			kind := shadingNode
			if pattern, _ := document.ResolveObject(ctx, g.doc, dict[name]); pattern != nil {
				if _, ok := pattern.(ast.PdfStream); ok {
					kind = streamNode
				}
			}
			g.link(n, kind, dict[name], 0)
		}
	case shadingNode:
		// A shading pattern applies the state it names (ISO 32000-1, 8.7.4.1,
		// Table 76).
		g.link(n, stateNode, dict["ExtGState"], 0)
		g.link(n, resourcesNodeKind, dict["Resources"], 0)
	case fontsNode:
		for _, name := range sortedDictKeys(dict) {
			g.link(n, fontNode, dict[name], 0)
		}
	case fontNode:
		g.expandFont(ctx, n, dict)
	}
}

// expandAnnotations links n to the appearance streams of annots.
func (g *resourceGraph) expandAnnotations(ctx context.Context, n *resourceNode, annotsObj ast.PdfObject) {
	annots, _ := document.ResolveArray(ctx, g.doc, annotsObj)
	for _, obj := range annots {
		annot, err := document.ResolveDict(ctx, g.doc, obj)
		if err != nil {
			continue
		}
		ap, err := document.ResolveDict(ctx, g.doc, annot["AP"])
		if err != nil {
			continue
		}
		for _, which := range []ast.PdfName{"N", "R", "D"} {
			switch v, _ := document.ResolveObject(ctx, g.doc, ap[which]); v := v.(type) {
			case ast.PdfStream:
				g.link(n, streamNode, ap[which], 0)
			case ast.PdfDict:
				for _, state := range sortedDictKeys(v) {
					g.link(n, streamNode, v[state], 0)
				}
			}
		}
	}
}

// expandFont links n, a font, to its resources and glyph procedures when it is
// a Type 3 one. A procedure that states no resources reads the font's (ISO
// 32000-1, 9.6.5).
func (g *resourceGraph) expandFont(ctx context.Context, n *resourceNode, font ast.PdfDict) {
	if subtype, _ := document.ResolveName(ctx, g.doc, font["Subtype"]); subtype != "Type3" {
		return
	}
	g.link(n, resourcesNodeKind, font["Resources"], 0)
	// The scope is the object the resources are, or are written in. No object
	// has a negative number, so a direct font takes one of its own.
	scope := n.num
	if ref, ok := font["Resources"].(ast.PdfIndirectRef); ok {
		scope = ref.ObjectNum
	}
	if scope <= 0 {
		scope = -len(g.nodes)
	}
	own, _ := document.ResolveDict(ctx, g.doc, font["Resources"])
	states, _ := document.ResolveDict(ctx, g.doc, own["ExtGState"])
	procs, _ := document.ResolveDict(ctx, g.doc, font["CharProcs"])
	for _, name := range sortedDictKeys(procs) {
		stream, err := document.ResolveStream(ctx, g.doc, procs[name])
		if err != nil {
			continue
		}
		if res, err := document.ResolveDict(ctx, g.doc, stream.Dict["Resources"]); own == nil || err == nil && res != nil {
			g.link(n, streamNode, procs[name], 0)
			continue
		}
		proc := g.link(n, streamNode, procs[name], scope)
		proc.states, proc.scoped = states, true
	}
}

// expandStream links n, a form, a pattern or a glyph procedure, to its
// resources. An image names nothing the graph follows.
func (g *resourceGraph) expandStream(ctx context.Context, n *resourceNode) {
	stream, err := document.ResolveStream(ctx, g.doc, n.obj)
	if err != nil || stream.Dict == nil {
		n.kind = leafNode
		return
	}
	if subtype, _ := document.ResolveName(ctx, g.doc, stream.Dict["Subtype"]); subtype == "Image" {
		n.kind = leafNode
		return
	}
	res, err := document.ResolveDict(ctx, g.doc, stream.Dict["Resources"])
	if err != nil || res == nil {
		n.bare = !n.scoped
		return
	}
	n.states, _ = document.ResolveDict(ctx, g.doc, res["ExtGState"])
	g.link(n, resourcesNodeKind, stream.Dict["Resources"], 0)
}

// sets returns the pages that reach an object of replaced, by index, in sets
// that share none with each other, each sorted, the sets in the order of
// their first page. It marks the nodes that reach one.
func (g *resourceGraph) sets(replaced map[int]ast.PdfObject) [][]int {
	owner := make(map[int]*resourceNode)
	var reach []*resourceNode
	for _, n := range g.nodes {
		if _, ok := replaced[n.num]; !ok || n.num == 0 {
			continue
		}
		n.changes = true
		reach = append(reach, n)
		if owner[n.num] == nil {
			owner[n.num] = n
		}
		joinNodes(n, owner[n.num])
	}
	// All that a node reaches, its pages reach too: joining each node to
	// those it names joins the pages that share a replaced object, and them
	// alone.
	for len(reach) > 0 {
		n := reach[len(reach)-1]
		reach = reach[:len(reach)-1]
		for _, p := range n.prev {
			joinNodes(p, n)
			if !p.changes {
				p.changes = true
				reach = append(reach, p)
			}
		}
	}
	var sets [][]int
	at := make(map[*resourceNode]int)
	for i, n := range g.pages {
		if !n.changes {
			continue
		}
		root := setOf(n)
		k, ok := at[root]
		if !ok {
			k = len(sets)
			at[root] = k
			sets = append(sets, nil)
		}
		sets[k] = append(sets[k], i)
	}
	return sets
}

// underFonts returns the numbers of the objects the Type 3 fonts reach through
// their resources and their glyph procedures, in ascending order.
func (g *resourceGraph) underFonts() []int {
	g.walks++
	var todo []*resourceNode
	for _, n := range g.nodes {
		if n.kind == fontNode {
			todo = append(todo, n)
		}
	}
	nums := make(map[int]bool)
	for len(todo) > 0 {
		n := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, next := range n.next {
			if next.walk == g.walks {
				continue
			}
			next.walk = g.walks
			todo = append(todo, next)
			if next.num > 0 {
				nums[next.num] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(nums))
}

// changing returns the numbers of the objects marked by [resourceGraph.sets].
func (g *resourceGraph) changing() map[int]bool {
	nums := make(map[int]bool)
	for _, n := range g.nodes {
		if n.changes && n.num > 0 {
			nums[n.num] = true
		}
	}
	return nums
}

// setOf returns the representative of the nodes joined to n.
func setOf(n *resourceNode) *resourceNode {
	for n.set != n {
		n.set = n.set.set
		n = n.set
	}
	return n
}

// joinNodes joins the nodes joined to a and those joined to b.
func joinNodes(a, b *resourceNode) {
	setOf(a).set = setOf(b)
}

// appliedStates holds the graphics state parameter dictionaries the content
// of some pages applies (ISO 32000-1, 8.4.5): the names its gs operators
// name, and the numbers of the objects they resolve to, which other pages may
// name otherwise. all is set when some content does not read, and any state
// may be applied.
type appliedStates struct {
	names   map[ast.PdfName]bool
	objects map[int]bool
	all     bool
}

// applied reports whether the state named name, the object num or 0 for one
// written directly, may be applied. A nil s, a walk that does not ask, knows
// of none.
func (s *appliedStates) applied(name ast.PdfName, num int) bool {
	return s != nil && (s.all || s.names[name] || num > 0 && s.objects[num])
}

// applied returns what the content of the pages of set applies, and that of
// every form, pattern, glyph procedure, soft mask and appearance their
// resources and annotations name, painted or not. A stream that states no
// resources and is given none by a font reads those in force where it is
// painted (ISO 32000-1, 7.8.3), which its place among the resources does not
// tell: any state may then be the one it applies.
func (g *resourceGraph) applied(ctx context.Context, set []int) *appliedStates {
	s := &appliedStates{names: make(map[ast.PdfName]bool), objects: make(map[int]bool)}
	g.walks++
	var todo []*resourceNode
	reach := func(n *resourceNode) {
		if n.walk != g.walks {
			n.walk = g.walks
			todo = append(todo, n)
		}
	}
	for _, i := range set {
		reach(g.pages[i])
	}
	for len(todo) > 0 && !s.all {
		n := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if n.kind == pageNode || n.kind == streamNode {
			own := g.content(ctx, n)
			if own.unread || n.bare && len(own.names) > 0 {
				s.all = true
			}
			for _, name := range own.names {
				s.names[name] = true
				if ref, ok := n.states[name].(ast.PdfIndirectRef); ok {
					s.objects[ref.ObjectNum] = true
				}
			}
		}
		if n.kind == shadingNode {
			for _, state := range n.next {
				if state.kind == stateNode && state.num > 0 {
					s.objects[state.num] = true
				}
			}
		}
		for _, next := range n.next {
			reach(next)
		}
	}
	return s
}

// content returns what the content of n, a page or a stream, itself applies,
// reading it the first time.
func (g *resourceGraph) content(ctx context.Context, n *resourceNode) contentStates {
	num := n.num
	if page, ok := n.obj.(ast.PdfDict); ok {
		ref, _ := page["Contents"].(ast.PdfIndirectRef)
		num = ref.ObjectNum
	}
	if own, ok := g.contents[num]; ok && num > 0 {
		return own
	}
	g.reads++
	var own contentStates
	node, err := document.ResolveObject(ctx, g.doc, n.obj)
	var ops []content.Operation
	if err == nil {
		ops, err = content.ParsePageContent(ctx, g.doc, node, content.SplitGluedOperators(), content.ViewerFilterChains())
	}
	own.unread = err != nil
	seen := make(map[ast.PdfName]bool)
	for _, op := range ops {
		if op.Operator != "gs" || len(op.Operands) == 0 {
			continue
		}
		if name, ok := op.Operands[len(op.Operands)-1].(ast.PdfName); ok && !seen[name] {
			seen[name] = true
			own.names = append(own.names, name)
		}
	}
	if num > 0 {
		g.contents[num] = own
	}
	return own
}
