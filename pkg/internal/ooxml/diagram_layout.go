package ooxml

import (
	"maps"
	"math"
	"sort"
	"strings"
)

// DiagramShape is a shape the layout engine made from a layout node and
// the presentation point it lays out: a group shape (a layout node whose
// shape has no type) or a preset shape, its box relative to its parent's,
// its rotation, the fill and line its data gives it, its style matrix
// references with the colours of the colour definition, and its text.
type DiagramShape struct {
	// Name is the layout node's name.
	Name string
	// Group marks a group shape: it draws nothing but its kids.
	Group bool
	// X, Y, W and H are the box in EMU, relative to the parent's box.
	X, Y, W, H int64
	// Rot is the rotation in 60000ths of a degree, clockwise, about the
	// box's centre; DiagramRot the layout shape's own rotation in degrees
	// (21.4.2.23 shape rot), which turns the geometry inside the box.
	Rot        int64
	DiagramRot float64
	// DataType is the type of the data point the shape presents ("node",
	// "asst", "sibTrans", ...), "" for none.
	DataType string
	// Kids are the shapes inside a group, in stacking order.
	Kids []*DiagramShape
	// FillSpPr is the dgm:spPr whose fill the shape takes over its style's,
	// LineSpPr the one whose line it takes; nil for none.
	FillSpPr, LineSpPr *Element
	// Geometry is the a:prstGeom or a:custGeom a point states in place of
	// the layout shape's preset (setupShape), nil for none.
	Geometry *Element
	// Style holds the shape's style matrix references; StyleColor the
	// colour each takes from the colour definition, nil for the
	// reference's own.
	Style      DiagramStyle
	StyleColor DiagramStyle
	// Paragraphs is the text, nil for none; BodyPr and ListStyle the text
	// body properties and list style of the first data point that gave
	// text.
	Paragraphs        []DiagramParagraph
	BodyPr, ListStyle *Element
	// Insets are the text insets in EMU the constraints set, by left,
	// top, right, bottom; Inset[i] reports which are set.
	Insets [4]int64
	Inset  [4]bool
	// FontSize is the size in points a run without one takes, 0 for none;
	// ChildFontSize the size a run without one takes in a paragraph under
	// the shallowest level, 0 for FontSize.
	FontSize      float64
	ChildFontSize float64
	// Autofit shrinks the text to the box; Anchor is its vertical anchor
	// ("t", "ctr", "b", "" when the text algorithm did not run); TextRot
	// the text's rotation in degrees relative to the shape.
	Autofit bool
	Anchor  string
	TextRot int

	tmpl         *shapeTemplate
	sub          string
	zorder, zoff int
	vcount       int64
	// atom is the layout node the shape lays out, parent the shape of the
	// enclosing layout node, pt the presentation point; nil for none.
	atom   *DiagramAtom
	parent *DiagramShape
	pt     *DiagramPoint
	// text marks a shape the text algorithm laid out.
	text bool
	// user holds the user-defined variables (21.4.7.21 userA to userZ)
	// the enclosing composite's constraints set on the shape, in EMU; nil
	// for none.
	user map[string]int64
	// adjust, when set, replaces the adjust values of the layout shape for
	// this shape alone; level is the pyramid level a pyra algorithm gives
	// the composite, nil for none.
	adjust []DiagramAdjust
	level  *pyraLevel
	// link marks a connector's shape (21.4.2.23 shape type conn), drawn
	// between the nodes it joins; sink a shape whose z-order offset puts
	// it under every shape of the diagram.
	link, sink bool
	// named holds the boxes a composite's constraints give the names of
	// its layout nodes, those that lay no shape out included, in EMU
	// relative to the composite's box, for the connectors among its kids
	// to find their ends; nil for none.
	named map[string]namedBox
}

// namedBox is the box a composite's constraints give one of its layout
// nodes, and the diameter they set for a curved connector (21.4.7.21
// ST_ConstraintType diam), when hasDiam.
type namedBox struct {
	x, y, w, h int64
	diam       int64
	hasDiam    bool
}

// DiagramParagraph is one paragraph of a layout shape's text: a source
// paragraph of a data point, the paragraph properties of that point's
// first paragraph LibreOffice applies to every paragraph it appends, and
// what the text algorithm sets.
type DiagramParagraph struct {
	Source, PPr *Element
	Level       int
	// MarL and Indent are the left margin and first-line indent in EMU
	// when HasMarL and HasIndent; Align the alignment token ("l", "ctr",
	// ...), "" for the paragraph's own; Bullet draws a "•" bullet.
	MarL, Indent       int64
	HasMarL, HasIndent bool
	Align              string
	Bullet             bool
	// LineSpacing and SpaceAfter are the line spacing and the space after
	// the paragraph in thousandths of a per cent of the font size (a:spcPct
	// val), the text algorithm's lnSpPar, lnSpCh, lnSpAfParP and
	// lnSpAfChP; 0 leaves the paragraph's own.
	LineSpacing, SpaceAfter int64
}

// Preset returns the preset geometry the shape draws, "" for none.
func (s *DiagramShape) Preset() string {
	if s.Group || s.tmpl == nil {
		return ""
	}
	return s.tmpl.preset
}

// shapeTemplate is what the copies of one layout shape share: the preset
// and its adjustments. Each copy keeps the line of its own data point.
type shapeTemplate struct {
	preset string
	adjust []DiagramAdjust
}

// mode is what a layout definition walk does at each atom, after
// LibreOffice's layout atom visitors.
type mode uint8

const (
	modeCreate mode = iota
	modeTemplate
	modeLayout
	modeShallow
)

// look is what a walk looks for at a layout node's atoms.
type look uint8

const (
	lookNode look = iota
	lookConstraint
	lookAlgorithm
	lookRule
)

// engine lays a diagram out, after LibreOffice's oox diagram import
// (oox/source/drawingml/diagram).
type engine struct {
	d       *Diagram
	presShp map[*DiagramPoint]*DiagramShape
	// shpPres maps a shape to the earliest presentation point laid out
	// with it, ptIndex a point to its place in the data model.
	shpPres  map[*DiagramShape]*DiagramPoint
	ptIndex  map[*DiagramPoint]int
	tmpls    map[*DiagramAtom]*shapeTemplate
	children map[[2]string]bool
	shapes   int
	steps    int
	// fontCaps bounds the size a font size constraint starts a layout node
	// at, by constraint type and node name, where the shapes a linear
	// layout sizes from that size leave it no more room.
	fontCaps map[string]float64
	// fontUsed is the size, by font size key, the lengths a layout sized
	// from a font size were sized at.
	fontUsed map[string]float64
	// lists caches the constraints and rules of a layout node for a point.
	lists    map[nodePoint]nodeLists
	root     *DiagramShape
	rootAtom *DiagramAtom
	// kidsByName holds [engine.presKids], nil until it is first read.
	kidsByName map[string][]*DiagramPoint
	// hierDone marks the shapes a hierarchy laid out whole (see
	// [engine.hierTree]): the algorithms of the shapes it holds leave them
	// where it put them.
	hierDone map[*DiagramShape]bool
	// hierLinks are the bent connectors of those hierarchies, drawn
	// once the layout is done.
	hierLinks []hierLink
	// known holds the size of the first shape of each name an earlier
	// layout of the diagram drew, for the lengths that refer to a shape
	// laid out after them; pending reports such a length this layout could
	// not resolve.
	known   map[string][2]int64
	pending bool
}

// walker is one walk of the layout definition: the current presentation
// point, the for-each position, and the mode's own state.
type walker struct {
	e         *engine
	m         mode
	cur       *DiagramPoint
	idx, step int
	cnt       int
	// ord is the instance of its name a layout node takes among the
	// presentation points of the point iterated over: the iteration
	// number of the innermost for-each along the children, which a
	// for-each along the following siblings keeps.
	ord int
	// pos is the position among its siblings of the data point the walk
	// stands at, and sibs how many points the for-each along them steps
	// over: a transition follows the point unless it is the last.
	pos, sibs int
	// iterCur is the point the innermost for-each iterates over, the one
	// idx counts the children of.
	iterCur *DiagramPoint
	look    look
	depth   int
	// modeCreate
	parent *DiagramShape
	// modeTemplate
	tmpl *DiagramShape
	// modeLayout
	constraints []DiagramConstraint
	rules       []string
	// modeShallow
	count int
}

// LayOut lays the diagram out in a box of w by h EMU (ECMA-376 Part 1,
// 21.4.2: the layout nodes walked over the data model, each algorithm
// placing its node's shapes), as LibreOffice lays a diagram out when
// PowerPoint saved no drawing of it: its algorithms (composite, conn,
// cycle, hierChild, hierRoot, lin, pyra, snake, sp, tx), the constraints
// and rules they read, its z-order offsets. The result is the diagram's
// group: its first kid the background rectangle when the data model
// gives the background a fill or a line, then the layout's shapes. nil
// when the diagram has no layout or no document point.
//
// The text of each shape takes the size its layout definition's font size
// constraints and rules give it (see [DiagramTextFit]); fit measures it,
// and a nil fit holds every text at its starting size.
func (d *Diagram) LayOut(w, h int64, fit DiagramTextFit) *DiagramShape {
	// Shapes sized from a font size take the size the text is set at: when
	// the text settles under the size the shapes were sized at, the layout
	// runs again from that size, and is kept when every text of the
	// diagram holds the size it had in the shapes that follow. Text that
	// settles lower does not fit shapes that follow it, so the first
	// layout stands.
	caps := map[string]float64{}
	first, found, used := d.layOut(w, h, fit, caps)
	settled, firstUsed := found, used
	root := first
	for i := 1; i < maxFontLayouts; i++ {
		again := false
		for _, key := range sortedKeys(used) {
			if v, ok := found[key]; ok && v > 0 && v < used[key] {
				caps[key] = v
				again = true
			}
		}
		if !again {
			return root
		}
		root, found, used = d.layOut(w, h, fit, caps)
		if !holds(settled, found) {
			return d.largestHolding(w, h, fit, first, settled, firstUsed)
		}
	}
	for _, key := range sortedKeys(used) {
		if v, ok := found[key]; ok && v > 0 && v < used[key] {
			return d.largestHolding(w, h, fit, first, settled, firstUsed)
		}
	}
	return root
}

// largestHolding returns the layout at the largest font size whose text
// fits the shapes sized from it, found by halving, when the text of the
// first layout settled under the size its shapes were sized at and
// shapes sized from the size it settled at leave the text less room
// again: shapes whose length grows with the size (a height of 0.82 of the
// size read in millimetres) hold fewer lines of larger text, so the size
// falls until the text takes fewer lines. The sizes that settled lower
// fall together, each in proportion to the size its shapes were first
// sized at, in whole points of the largest, and every other text keeps
// the size it settled at in the first layout. first when no size holds
// within [maxFontBisections] layouts.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/smartart-preserve's list1 sizes its parentText
//     boxes 0.82 of the size tall, in millimetres: PowerPoint saves the
//     text at 30 points on one line, in boxes 69.7 points tall; at 61
//     points, the size the first layout's 148.8-point boxes hold on two
//     lines, the boxes sized from it hold one line less.
func (d *Diagram) largestHolding(w, h int64, fit DiagramTextFit, first *DiagramShape, settled, used map[string]float64) *DiagramShape {
	var low []string
	top := 0.0
	for _, key := range sortedKeys(used) {
		if v, ok := settled[key]; ok && v > 0 && v < used[key] {
			low = append(low, key)
			top = max(top, used[key])
		}
	}
	if len(low) == 0 || top <= 1 {
		return first
	}
	var best *DiagramShape
	lo, hi := 1.0, math.Ceil(top)-1
	for i := 0; i < maxFontBisections && lo <= hi; i++ {
		n := math.Floor((lo + hi) / 2)
		caps := map[string]float64{}
		for _, key := range low {
			caps[key] = max(1, math.Floor(float64(used[key]*n)/top))
		}
		root, found, laid := d.layOut(w, h, fit, caps)
		ok := holds(settledBut(settled, caps), found)
		for _, key := range sortedKeys(laid) {
			want := laid[key]
			if c, capped := caps[key]; capped {
				want = min(want, c)
			}
			if v, set := found[key]; set && v > 0 && v < want {
				ok = false
			}
		}
		if ok {
			best, lo = root, n+1
		} else {
			hi = n - 1
		}
	}
	if best == nil {
		return first
	}
	return best
}

// settledBut returns the sizes of settled but those of the keys of caps.
func settledBut(settled, caps map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for _, key := range sortedKeys(settled) {
		if _, capped := caps[key]; !capped {
			out[key] = settled[key]
		}
	}
	return out
}

// maxFontBisections caps the layouts the search for a font size that
// holds in its shapes runs. Anti-DoS guard, not spec-mandated: twelve
// halvings reach a whole point from the largest size a DrawingML run
// holds, 4000 points.
const maxFontBisections = 12

// holds reports whether the text of a later layout settled at no size
// under the one the first layout set it at: shapes that follow a size
// leave every text of the diagram the room it had.
func holds(first, later map[string]float64) bool {
	for _, key := range sortedKeys(first) {
		if v, ok := later[key]; ok && v < first[key] {
			return false
		}
	}
	return true
}

// maxFontLayouts caps the layouts of one diagram. Anti-DoS guard, not
// spec-mandated: a layout runs again only when text settles under the
// size its shapes were sized at; two layouts settle the diagrams
// PowerPoint offers whose text holds in the shapes that follow it, a
// third covers a size a bound moves once more.
const maxFontLayouts = 3

// layOut runs one layout of the diagram with the font sizes caps bounds,
// and returns its group, the size the text of each font size key settled
// at and the size the shapes sized from each key were sized at.
func (d *Diagram) layOut(w, h int64, fit DiagramTextFit, caps map[string]float64) (*DiagramShape, map[string]float64, map[string]float64) {
	root, found, used, e := d.layOutOnce(w, h, fit, caps, nil)
	if e.pending {
		// A length referred to a shape laid out after it: the layout runs
		// again with the sizes the first one drew.
		known := map[string][2]int64{}
		shapeSizes(root, known, 0)
		root, found, used, _ = d.layOutOnce(w, h, fit, caps, known)
	}
	return root, found, used
}

// shapeSizes records the size of the first drawn shape of each name
// under s.
func shapeSizes(s *DiagramShape, out map[string][2]int64, depth int) {
	if depth >= maxDiagramDepth {
		return
	}
	for _, k := range s.Kids {
		if _, ok := out[k.Name]; !ok && !k.Group && k.W > 0 {
			out[k.Name] = [2]int64{k.W, k.H}
		}
		shapeSizes(k, out, depth+1)
	}
}

// layOutOnce runs one walk of the layout definition, with the sizes an
// earlier walk drew when known is not nil.
func (d *Diagram) layOutOnce(w, h int64, fit DiagramTextFit, caps map[string]float64, known map[string][2]int64) (*DiagramShape, map[string]float64, map[string]float64, *engine) {
	rootPt := d.root()
	root := &DiagramShape{Group: true, W: w, H: h}
	e := &engine{d: d, presShp: map[*DiagramPoint]*DiagramShape{}, shpPres: map[*DiagramShape]*DiagramPoint{}, ptIndex: map[*DiagramPoint]int{}, tmpls: map[*DiagramAtom]*shapeTemplate{}, children: map[[2]string]bool{}, fontCaps: maps.Clone(caps), fontUsed: map[string]float64{}, lists: map[nodePoint]nodeLists{}, root: root, rootAtom: d.Layout, hierDone: map[*DiagramShape]bool{}, known: known}
	for _, c := range d.Connections {
		e.children[[2]string{c.Src, c.Dest}] = true
	}
	for i, p := range d.Points {
		e.ptIndex[p] = i
	}
	var found map[string]float64
	if d.Layout != nil && rootPt != nil {
		c := &walker{e: e, m: modeCreate, cur: rootPt, parent: root}
		c.visit(d.Layout)
		l := &walker{e: e, m: modeLayout, cur: rootPt}
		l.visit(d.Layout)
		e.drawLinks()
		found = e.sizeText(fit)
		sortByZOrder(root, 0)
		sinkShapes(root)
		removeEmptyGroups(root, 0)
		if !d.keepPlace {
			centreDrawing(root)
		}
	}
	if fillOrLine(d.Background) || fillOrLine(d.Whole) {
		bg := &DiagramShape{Name: "background", W: w, H: h, tmpl: &shapeTemplate{preset: "rect"}, FillSpPr: d.Background, LineSpPr: d.Whole}
		root.Kids = append([]*DiagramShape{bg}, root.Kids...)
	}
	return root, found, e.fontUsed, e
}

// centreDrawing moves the laid out shapes so that the box around those
// that draw, connectors aside, sits in the middle of the frame, on each axis where it
// fits: Office centres the drawing whatever side its algorithms align it
// to.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O12_templates/HorizLabHierChart_TP10220218's lanes
//     and tree both start from the left of their boxes (lin horzAlign l,
//     hierChild chAlign l); Office prints the lanes 38.9 points from either
//     side of the 648-point frame, the tree the lanes' 14.3 points in.
//   - libreoffice/pptx: sd/smartart-picture-strip's three strips stand
//     the same 20.4 and 22.6 points from the frame's top and bottom when
//     the overhang of their text boxes below each strip is counted.
func centreDrawing(root *DiagramShape) {
	x0, y0 := int64(math.MaxInt64), int64(math.MaxInt64)
	x1, y1 := int64(math.MinInt64), int64(math.MinInt64)
	var walk func(s *DiagramShape, ox, oy int64, depth int)
	walk = func(s *DiagramShape, ox, oy int64, depth int) {
		if depth >= maxDiagramDepth {
			return
		}
		for _, k := range s.Kids {
			x, y := ox+k.X, oy+k.Y
			// A connector runs between the nodes it joins, and a shape of
			// no geometry and no text draws nothing: the nodes bound the
			// drawing.
			if !k.Group && !k.link && (k.Preset() != "" || len(k.Paragraphs) > 0) && (k.W > 0 || k.H > 0) {
				x0, y0 = min(x0, x), min(y0, y)
				x1, y1 = max(x1, x+k.W), max(y1, y+k.H)
			}
			walk(k, x, y, depth+1)
		}
	}
	walk(root, 0, 0, 0)
	if x0 > x1 || y0 > y1 {
		return
	}
	var dx, dy int64
	if x0 >= 0 && x1 <= root.W {
		dx = (root.W-(x1-x0))/2 - x0
	}
	if y0 >= 0 && y1 <= root.H {
		dy = (root.H-(y1-y0))/2 - y0
	}
	for _, k := range root.Kids {
		k.X += dx
		k.Y += dy
	}
}

// fillOrLine reports an element holding a DrawingML fill or line.
func fillOrLine(e *Element) bool {
	for _, k := range e.Kids() {
		switch k.Local {
		case "noFill", "solidFill", "gradFill", "blipFill", "pattFill", "ln":
			return true
		}
	}
	return false
}

// visit dispatches an atom to the walk's handler.
func (w *walker) visit(a *DiagramAtom) {
	w.e.steps++
	if w.depth >= 4*maxDiagramDepth || w.e.shapes > maxDiagramShapes || w.e.steps > maxDiagramSteps {
		return
	}
	w.depth++
	defer func() { w.depth-- }()
	switch a.Kind {
	case AtomChoose:
		for _, k := range a.Kids {
			if k.Kind == AtomIf && w.e.decide(k, w.cur) {
				w.visit(k)
				break
			}
		}
	case AtomIf:
		w.kids(a)
	case AtomForEach:
		w.forEach(a)
	case AtomLayoutNode:
		w.layoutNode(a)
	case AtomAlg:
		switch {
		case w.m == modeCreate && w.look == lookAlgorithm:
			w.parent.vcount = verticalShapesCount(a, w.parent)
		case w.m == modeLayout && w.look == lookAlgorithm:
			if s, ok := w.e.presShp[w.cur]; ok {
				w.e.layoutShape(a, s, w.constraints, w.rules)
			}
		}
	case AtomShape:
		if w.m == modeTemplate && w.tmpl == nil {
			w.tmpl = w.e.copyShape(a)
		}
	case AtomConstraint:
		if w.m == modeLayout && w.look == lookConstraint {
			w.constraints = parseConstraint(a.Constraint, w.constraints)
		}
	case AtomRule:
		if w.m == modeLayout && w.look == lookRule && a.Constraint.ForName != "" {
			w.rules = append(w.rules, a.Constraint.ForName)
		}
	}
}

// kids visits an atom's children in order.
func (w *walker) kids(a *DiagramAtom) {
	for _, k := range a.Kids {
		w.visit(k)
	}
}

// forEach walks a for-each (21.4.2.8): the one it references, else its
// atoms once per point: the most points any of its layout nodes presents
// for a node, nonAsst or asst iteration, one for any other, as LibreOffice
// counts them but for assistants, cut at cnt; a transition iteration after
// the last sibling is skipped when hideLastTrans says so. A for-each along
// the children that steps over several points at a time runs once per
// layout node instance, its points step times as many; one along the
// following siblings stands at the point after the one the walk stands
// at, the k-th for its k-th iteration, and its layout nodes take the
// instance of their name the enclosing iteration takes.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: HierarchyDiagram_TP10174325's orgChart1 prints both
//     of its assistants, either side of the line under the root, where an
//     iteration of one point left the second out.
//   - openxmlsdk/pptx: O12_templates/ProcessDiagram_TP10174324's hProcess4
//     steps over its four phases two at a time, the second of each pair
//     the following sibling: PowerPoint prints all four, alternately
//     labelled below and above, where one iteration printed the first
//     alone across the frame.
func (w *walker) forEach(a *DiagramAtom) {
	switch w.m {
	case modeTemplate:
		return
	case modeShallow:
		w.kids(a)
		return
	case modeCreate, modeLayout:
	}
	if a.Ref != "" {
		if r, ok := w.e.d.forEach[a.Ref]; ok {
			w.visit(r)
		}
		return
	}
	followSib := len(a.Iter.Axis) > 0 && a.Iter.Axis[0] == "followSib"
	if a.Iter.HideLastTrans && followSib && a.Iter.PtType != "node" && w.pos+1 >= w.sibs {
		return
	}
	n := 1
	if a.Iter.PtType == "node" || a.Iter.PtType == "nonAsst" || a.Iter.PtType == "asst" {
		s := &walker{e: w.e, m: modeShallow, cur: w.cur, depth: w.depth}
		s.kids(a)
		n = s.count
	}
	step := a.Iter.Step
	if step > 1 && !followSib {
		// A layout node instanced once an iteration counts the
		// iterations; the points they step over are step times as many.
		n = min(n, maxForEachPoints/step) * step // fits int: at most maxForEachPoints
	}
	cnt := n
	if a.Iter.Cnt != -1 {
		cnt = min(n, a.Iter.Cnt)
	}
	oldIdx, oldStep, oldCnt, oldIter := w.idx, w.step, w.cnt, w.iterCur
	oldOrd, oldPos, oldSibs := w.ord, w.pos, w.sibs
	w.step, w.cnt, w.iterCur = step, cnt, w.cur
	if !followSib {
		w.sibs = cnt
	}
	for w.idx = 0; w.idx < cnt && step > 0; w.idx += step {
		switch {
		case !followSib:
			w.ord, w.pos = w.idx/step, w.idx
		case a.Iter.PtType == "node":
			// The k-th following sibling node, when there is one.
			w.pos = oldPos + w.idx + 1
			if w.pos >= w.sibs {
				continue
			}
		}
		w.kids(a)
	}
	w.idx, w.step, w.cnt, w.iterCur = oldIdx, oldStep, oldCnt, oldIter
	w.ord, w.pos, w.sibs = oldOrd, oldPos, oldSibs
}

// maxForEachPoints caps the points a stepping for-each walks over.
// Anti-DoS guard, not spec-mandated: a diagram's points are bounded far
// below it, and the cap keeps step times the count in range.
const maxForEachPoints = 1 << 20

// childPoint returns the presentation point a layout node lays out at
// the walk's position: the ord-th of its name when it is a child of the
// current point, as LibreOffice picks it; outside a for-each over the
// current point, where ord counts another point's children, the current
// point's first child of its name (21.4.3.2 cxn presParOf) when the
// ord-th is none; nil otherwise.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: SmartArt_OrgChart1 prints the assistant of Temp,
//     the only child of its parent, under Temp, the hierChild5 that holds
//     it standing first among Temp's children but not first of its name
//     in the data model.
func (w *walker) childPoint(a *DiagramAtom) *DiagramPoint {
	if w.cur == nil {
		return nil
	}
	list := w.e.d.presNames[a.Name]
	if w.ord >= 0 && w.ord < len(list) && w.e.children[[2]string{w.cur.ModelID, list[w.ord].ModelID}] {
		return list[w.ord]
	}
	if w.iterCur != w.cur {
		if kids := w.e.presKids()[w.cur.ModelID+"\x00"+a.Name]; len(kids) > 0 {
			return kids[0]
		}
	}
	return nil
}

// presKids returns, by parent model id and layout node name, the
// presentation points a presParOf connection gives each presentation
// point, by their order among the parent's.
func (e *engine) presKids() map[string][]*DiagramPoint {
	if e.kidsByName != nil {
		return e.kidsByName
	}
	e.kidsByName = map[string][]*DiagramPoint{}
	type ordered struct {
		p   *DiagramPoint
		ord int
	}
	byKey := map[string][]ordered{}
	for _, c := range e.d.Connections {
		if c.Type != "presParOf" {
			continue
		}
		p := e.d.byID[c.Dest]
		if p == nil || p.PresName == "" {
			continue
		}
		key := c.Src + "\x00" + p.PresName
		byKey[key] = append(byKey[key], ordered{p, c.SrcOrd})
	}
	for _, key := range sortedKeys(byKey) {
		list := byKey[key]
		sort.SliceStable(list, func(i, j int) bool { return list[i].ord < list[j].ord })
		for _, o := range list {
			e.kidsByName[key] = append(e.kidsByName[key], o.p)
		}
	}
	return e.kidsByName
}

// layoutNode handles a layout node for the walk's mode.
func (w *walker) layoutNode(a *DiagramAtom) {
	switch w.m {
	case modeTemplate:
		return
	case modeShallow:
		w.count = max(w.count, len(w.e.d.presNames[a.Name]))
		return
	case modeCreate, modeLayout:
	}
	if w.look != lookNode {
		return
	}
	p := w.childPoint(a)
	if p == nil {
		return
	}
	prev := w.cur
	if w.m == modeLayout {
		n := len(w.constraints)
		w.cur = p
		for _, l := range []look{lookConstraint, lookRule, lookAlgorithm, lookNode} {
			w.look = l
			w.kids(a)
		}
		w.cur = prev
		w.constraints = w.constraints[:n]
		return
	}
	parent := w.parent
	if a == w.e.rootAtom {
		s := w.e.root
		w.e.setupShape(a, s, p, w.idx)
		s.Name = a.Name
		s.atom, s.pt = a, p
		w.e.bind(p, s)
	} else {
		t := &walker{e: w.e, m: modeTemplate, cur: p, depth: w.depth}
		t.kids(a)
		if t.tmpl == nil {
			t.tmpl = w.e.groupShape(a)
		}
		if s := t.tmpl; s != nil {
			w.e.setupShape(a, s, p, w.idx)
			s.Name = a.Name
			s.atom, s.parent, s.pt = a, parent, p
			parent.Kids = append(parent.Kids, s)
			parent = s
			w.e.bind(p, s)
		}
	}
	prevParent := w.parent
	w.cur, w.parent = p, parent
	w.look = lookNode
	w.kids(a)
	w.look = lookAlgorithm
	w.kids(a)
	w.look = lookNode
	w.cur, w.parent = prev, prevParent
}

// bind records the shape laid out for a presentation point.
func (e *engine) bind(p *DiagramPoint, s *DiagramShape) {
	e.presShp[p] = s
	if q, ok := e.shpPres[s]; !ok || e.ptIndex[p] < e.ptIndex[q] {
		e.shpPres[s] = p
	}
}

// copyShape returns a new shape from a layout shape: copies share the
// shape's preset and line, as LibreOffice's copies share their custom
// shape and line properties.
func (e *engine) copyShape(a *DiagramAtom) *DiagramShape {
	t, ok := e.tmpls[a]
	if !ok {
		t = &shapeTemplate{preset: a.ShapeType, adjust: a.Adjust}
		e.tmpls[a] = t
	}
	e.shapes++
	return &DiagramShape{tmpl: t, Group: a.Group, sub: a.ShapeType, link: a.ShapeType == "conn", DiagramRot: a.Rot, zoff: a.ZOrderOff}
}

// groupShape returns a new shape for a layout node that states no shape:
// a group that draws nothing, whose box its algorithm lays its kids out
// in (21.4.2.19 layoutNode: the shape element is optional; 21.4.2.23
// shape: a shape of no type draws no geometry). Without it the node's
// kids would be laid out by the algorithm of the node above.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_'s
//     hProcess7 states no shape for its compositeNode: Office's page shows
//     five tiles in a row, a transition triangle between each two; the
//     composites' kids laid out by the row printed fifteen strips the
//     frame's height.
func (e *engine) groupShape(a *DiagramAtom) *DiagramShape {
	t, ok := e.tmpls[a]
	if !ok {
		t = &shapeTemplate{}
		e.tmpls[a] = t
	}
	e.shapes++
	return &DiagramShape{tmpl: t, Group: true}
}

// setupShape fills a shape from the presentation point it lays out, as
// LibreOffice's LayoutNode::setupShape does: the fill and line of the
// shallowest data point it presents, the geometry the presentation point
// states, else that data point's ([geometryChild]), the text of every one in order with
// its depth as the paragraphs' level, and the quick style and colours of
// the point's style label (the layout node's when the point has none),
// the colour of each list at the point's index among the points of its
// label (21.4.3.7 prSet presStyleIdx), else at idx, its place in its
// for-each. Each copy of a layout shape keeps the line of its own data
// point, as PowerPoint prints it; LibreOffice gives every copy the line
// the last point set.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_'s
//     hProcess7 states a dark line (tx2 at 75 %) on its third parent
//     point alone: Office outlines that tile dark and the four others in
//     the style's white.
//   - openxmlsdk/pptx: O12_templates/CycleDiagram_TP10174326's cycle8
//     lays its five wedges out by name, outside any for-each, their points
//     at presStyleIdx 0 to 4 of node1: Office prints them in the five
//     accents of colorful1, one each.
func (e *engine) setupShape(node *DiagramAtom, s *DiagramShape, p *DiagramPoint, idx int) {
	if items, ok := e.d.presOf[p.ModelID]; ok {
		minDepth := math.MaxInt
		for _, it := range items {
			minDepth = min(minDepth, it.depth)
		}
		for _, it := range items {
			dp := e.d.byID[it.src]
			if dp == nil || (dp.SpPr == nil && dp.Text == nil) {
				continue
			}
			s.DataType = dp.Type
			if it.depth == minDepth {
				s.LineSpPr = dp.SpPr
				s.FillSpPr = dp.SpPr
				if s.Geometry == nil {
					s.Geometry = geometryChild(dp.SpPr)
				}
			}
			paras := dp.Text.childrenOf(NSA, "p")
			if len(paras) == 0 || !hasRuns(paras[0]) {
				continue
			}
			if s.Paragraphs == nil {
				s.BodyPr = dp.Text.Child(NSA, "bodyPr")
				s.ListStyle = dp.Text.Child(NSA, "lstStyle")
			}
			ppr := paras[0].Child(NSA, "pPr")
			for _, sp := range paras {
				level := 0
				if it.depth != -1 {
					level = it.depth
				}
				if v, ok := ppr.Attr("lvl"); ok {
					if n, ok := Int(v); ok && n != 0 {
						level = n
					}
				}
				s.Paragraphs = append(s.Paragraphs, DiagramParagraph{Source: sp, PPr: ppr, Level: level})
			}
		}
	} else if fillOrLine(p.SpPr) {
		s.FillSpPr = p.SpPr
	}
	if g := geometryChild(p.SpPr); g != nil {
		s.Geometry = g
	}
	label := p.PresStyleLbl
	if label == "" {
		label = node.StyleLbl
	}
	if p.PresStyleIdx >= 0 {
		idx = p.PresStyleIdx
	}
	if label == "" {
		return
	}
	if st, ok := e.d.Styles[label]; ok {
		s.Style = *st
		s.StyleColor = DiagramStyle{}
	}
	if c, ok := e.d.Colors[label]; ok {
		s.StyleColor.Fill = colorAt(c.Fill, idx, s.StyleColor.Fill)
		s.StyleColor.Line = colorAt(c.Line, idx, s.StyleColor.Line)
		s.StyleColor.Effect = colorAt(c.Effect, idx, s.StyleColor.Effect)
		s.StyleColor.Font = colorAt(c.TextFill, idx, s.StyleColor.Font)
	}
}

// colorAt returns the idx-th colour of a list, cycling, def for an empty
// list.
func colorAt(list []*Element, idx int, def *Element) *Element {
	if len(list) == 0 {
		return def
	}
	if idx < 0 {
		return list[len(list)-1]
	}
	return list[idx%len(list)]
}

// childrenOf returns e's children space:local.
func (e *Element) childrenOf(space, local string) []*Element {
	var out []*Element
	for _, k := range e.Kids() {
		if k.Is(space, local) {
			out = append(out, k)
		}
	}
	return out
}

// hasRuns reports a paragraph holding a run, a break or a field.
func hasRuns(p *Element) bool {
	for _, k := range p.Kids() {
		if k.Space == NSA && (k.Local == "r" || k.Local == "br" || k.Local == "fld") {
			return true
		}
	}
	return false
}

// parseConstraint appends a constraint a layout walk keeps: an equality
// with a type, naming the layout node it is for unless it sets spacing
// or margins, is for transitions or sets a user-defined variable for the
// descendants.
func parseConstraint(c DiagramConstraint, out []DiagramConstraint) []DiagramConstraint {
	required := true
	switch c.Type {
	case "sp", "lMarg", "rMarg", "tMarg", "bMarg":
		required = false
	}
	if c.PtType == "sibTrans" || (c.For == "des" && strings.HasPrefix(c.Type, "user")) {
		required = false
	}
	if required && c.ForName == "" {
		return out
	}
	if (c.Op == "none" || c.Op == "equ") && c.Type != "none" {
		out = append(out, c)
	}
	return out
}

// decide evaluates an if (21.4.2.11) for a presentation point, as
// LibreOffice does: the dir and hierBranch variables, the count of the
// point's children and the depth below it; any other function holds.
func (e *engine) decide(a *DiagramAtom, p *DiagramPoint) bool {
	if a.Else {
		return true
	}
	if p == nil {
		return false
	}
	switch a.Func {
	case "var":
		switch a.Arg {
		case "dir":
			return compareTokens(a.Op, e.dir(p), a.Val)
		case "hierBranch":
			hb := p.HierBranch
			if hb == "" {
				hb = "std"
				if par := e.d.byID[e.navigate("presParOf", p.ModelID, false)]; par != nil && par.HierBranch != "" {
					hb = par.HierBranch
				}
			}
			return compareTokens(a.Op, hb, a.Val)
		}
	case "cnt":
		return compareInts(a.Op, e.nodeCount(a, p), toInt32(a.Val))
	case "maxDepth":
		return compareInts(a.Op, e.maxDepth(p.PresAssocID, 0), toInt32(a.Val))
	case "pos", "revPos", "posEven", "posOdd":
		pos, n := e.position(a, p)
		if pos == 0 {
			return true
		}
		switch a.Func {
		case "revPos":
			pos = n - pos + 1
		case "posEven":
			return compareInts(a.Op, 1-pos%2, toInt32(a.Val))
		case "posOdd":
			return compareInts(a.Op, pos%2, toInt32(a.Val))
		}
		return compareInts(a.Op, pos, toInt32(a.Val))
	}
	return true
}

// position returns the place of a presentation point's data point among
// its siblings of the if's point type, from 1, and their count
// (21.4.7.33 ST_FunctionType pos, revPos: "the position of the current
// node in the list of nodes on the axis", self axis); 0 when the point
// has no parent.
//
// # Corpus evidence
//
//   - probe, pptx: pyramid1's lower levels narrow their text to 0.65 of
//     the level under an if of func pos equ 1; Office prints "B" to "D"
//     centred in the levels either way.
func (e *engine) position(a *DiagramAtom, p *DiagramPoint) (int, int) {
	id := p.PresAssocID
	parent := e.navigate("parOf", id, false)
	if parent == "" {
		return 0, 0
	}
	type sib struct {
		ord int
		id  string
	}
	var sibs []sib
	for _, c := range e.d.Connections {
		if c.Type != "parOf" || c.Src != parent {
			continue
		}
		typ := "node"
		if dp := e.d.byID[c.Dest]; dp != nil {
			typ = dp.Type
		}
		switch a.Iter.PtType {
		case "", "all":
		case "nonAsst":
			if typ == "asst" {
				continue
			}
		default:
			if typ != a.Iter.PtType {
				continue
			}
		}
		sibs = append(sibs, sib{c.SrcOrd, c.Dest})
	}
	sort.SliceStable(sibs, func(i, j int) bool { return sibs[i].ord < sibs[j].ord })
	for i, s := range sibs {
		if s.id == id {
			return i + 1, len(sibs)
		}
	}
	return 0, len(sibs)
}

// dir returns the diagram direction a point lays out in (21.4.2.33 dir):
// the one it states, else the nearest one a presentation point above it
// states, "norm" for none: the direction set on the diagram's root turns
// the whole diagram.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: FamilyTree_TP10107970 states dir rev on the
//     hierarchy5 root's point alone; Office prints the whole tree from the
//     right, "Me" on the right and the grandparents on the left.
func (e *engine) dir(p *DiagramPoint) string {
	for i := 0; p != nil && i < maxDiagramDepth; i++ {
		if p.DirSet {
			return p.Dir
		}
		p = e.d.byID[e.navigate("presParOf", p.ModelID, false)]
	}
	return "norm"
}

// compareTokens compares two tokens for equ and neq; any other operator
// fails.
func compareTokens(op, a, b string) bool {
	switch op {
	case "equ":
		return a == b
	case "neq":
		return a != b
	}
	return false
}

// compareInts compares two numbers by an operator (21.4.7.20
// ST_FunctionOperator); an unknown operator fails.
func compareInts(op string, a, b int) bool {
	switch op {
	case "equ":
		return a == b
	case "gt":
		return a > b
	case "gte":
		return a >= b
	case "lt":
		return a < b
	case "lte":
		return a <= b
	case "neq":
		return a != b
	}
	return false
}

// toInt32 parses the leading integer of s, 0 for none, as
// OUString::toInt32 does.
func toInt32(s string) int {
	s = strings.TrimSpace(s)
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9' && n < 1<<30; i++ {
		n = n*10 + int(s[i]-'0')
	}
	if neg {
		return -n
	}
	return n
}

// navigate follows the first connection of a type from a point, source
// to destination or back; "" for none.
func (e *engine) navigate(typ, from string, forward bool) string {
	for _, c := range e.d.Connections {
		if c.Type != typ {
			continue
		}
		if forward && c.Src == from {
			return c.Dest
		}
		if !forward && c.Dest == from {
			return c.Src
		}
	}
	return ""
}

// nodeCount counts the children of a presentation point's data point
// (of its first child for the axis "ch ch") of the if's point type
// (21.4.2.11 ptType: node, asst, nonAsst or all).
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-org-chart2's B2 and C2, whose children
//     are no assistants, hang them 0.25 of a width right of their own
//     left edge, the alignOff orgChart1 gives a root without assistants
//     (an if of axis ch, ptType asst, cnt gte 1 picks 0.65 otherwise).
func (e *engine) nodeCount(a *DiagramAtom, p *DiagramPoint) int {
	id := p.PresAssocID
	if len(a.Iter.Axis) == 2 && a.Iter.Axis[0] == "ch" && a.Iter.Axis[1] == "ch" {
		id = e.navigate("parOf", id, true)
	}
	if id == "" {
		return 0
	}
	n := 0
	for _, c := range e.d.Connections {
		if c.Type != "parOf" || c.Src != id {
			continue
		}
		typ := "node"
		if dp := e.d.byID[c.Dest]; dp != nil {
			typ = dp.Type
		}
		switch a.Iter.PtType {
		case "node", "asst":
			if typ != a.Iter.PtType {
				continue
			}
		case "nonAsst":
			if typ == "asst" {
				continue
			}
		}
		n++
	}
	return n
}

// maxDepth returns the length of the longest parOf chain below a data
// point.
func (e *engine) maxDepth(id string, depth int) int {
	if depth >= maxDiagramDepth {
		return 0
	}
	n := 0
	for _, c := range e.d.Connections {
		if c.Type == "parOf" && c.Src == id {
			n = max(n, e.maxDepth(c.Dest, depth+1)+1)
		}
	}
	return n
}

// sortByZOrder orders a shape's kids by their z-order offsets (21.4.2.23
// zOrderOff): a kid moves above the next ones by a positive offset, as
// LibreOffice does, and under the ones before it by a negative one. A kid
// whose negative offset reaches past the first of its siblings is marked
// to sink under every shape of the diagram ([sinkShapes]).
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-linear-rule-vert's list1 childText
//     rectangles, of zOrderOff -2, lie under the parentText shapes they
//     overlap in PowerPoint's reference.
func sortByZOrder(s *DiagramShape, depth int) {
	if depth >= maxDiagramDepth {
		return
	}
	k := s.Kids
	for i := range k {
		k[i].zorder = i
	}
	for i := range k {
		off := k[i].zoff
		k[i].zoff = 0
		switch {
		case off > 0:
			k[i].zorder += off
			for j := range off {
				n := i + j + 1
				if n >= len(k) {
					break
				}
				k[n].zorder--
			}
		case off < 0:
			// A negative offset moves the kid under the ones before it.
			k[i].sink = depth > 0 && off+i < 0
			off = max(off, -i)
			k[i].zorder += off
			for j := range -off {
				k[i-j-1].zorder++
			}
		}
	}
	sort.SliceStable(k, func(a, b int) bool { return k[a].zorder < k[b].zorder })
	for _, c := range k {
		sortByZOrder(c, depth+1)
	}
}

// sinkShapes moves the shapes [sortByZOrder] marked out of their groups to
// the bottom of the diagram, in the order they had, their boxes made
// relative to the diagram's: a zOrderOff that reaches past a shape's
// siblings puts it under the shapes of the other groups too.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O12_templates/HorizLabHierChart_TP10220218's lanes
//     (bgRect, zOrderOff -999), laid out after the tree in another group,
//     print under its boxes.
func sinkShapes(root *DiagramShape) {
	var sunk []*DiagramShape
	var walk func(s *DiagramShape, ox, oy int64, depth int)
	walk = func(s *DiagramShape, ox, oy int64, depth int) {
		if depth >= maxDiagramDepth {
			return
		}
		kept := s.Kids[:0]
		for _, k := range s.Kids {
			x, y := ox+k.X, oy+k.Y
			if k.sink {
				k.sink = false
				walk(k, x, y, depth+1)
				k.X, k.Y = x, y
				sunk = append(sunk, k)
				continue
			}
			walk(k, x, y, depth+1)
			kept = append(kept, k)
		}
		s.Kids = kept
	}
	walk(root, 0, 0, 0)
	if len(sunk) > 0 {
		root.Kids = append(sunk, root.Kids...)
	}
}

// removeEmptyGroups drops the group shapes without kids, once their
// spacing influenced the layout.
func removeEmptyGroups(s *DiagramShape, depth int) {
	if depth >= maxDiagramDepth {
		return
	}
	s.Kids = dropEmptyGroups(s.Kids)
	for _, c := range s.Kids {
		removeEmptyGroups(c, depth+1)
	}
}

// dropEmptyGroups returns kids without its group shapes that hold none.
func dropEmptyGroups(kids []*DiagramShape) []*DiagramShape {
	out := kids[:0]
	for _, k := range kids {
		if k.Group && len(k.Kids) == 0 {
			continue
		}
		out = append(out, k)
	}
	return out
}
