package css

import (
	"cmp"
	"context"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// PageSelector names the page a [Resolver.Page] call styles (CSS Page 3,
// 4.2).
type PageSelector struct {
	// Name is the page type name, "" for an unnamed page.
	Name string
	// First is set for the first page of the document; Left and Right for
	// a left or right page of a spread.
	First, Left, Right bool
	// Blank is set for a page a forced break to a left or a right page
	// left empty (CSS Page 3, 4.2.3).
	Blank bool
	// Index is the page's 1-based place in the document, which :nth()
	// matches (CSS GCPM 3, 3.1).
	Index int
	// Groups are the page groups the page belongs to, outermost first
	// (CSS GCPM 3, 3.2), which :nth() of a named page and :nth(An+B of
	// name) match.
	Groups []PageGroup
}

// PageGroup is a page group a page belongs to (CSS GCPM 3, 3.2): the
// pages of one element whose page property names a page and whose
// break-before forces a page break. Name is the element's page type name,
// Index the page's 1-based place in the group.
type PageGroup struct {
	Name  string
	Index int
}

// nthSel is one :nth() pseudo-class of a page selector: An+B, and the name
// of the page groups it counts in, "" for none (CSS GCPM 3, 3.1).
type nthSel struct {
	a, b int
	of   string
}

// pageSel is a parsed page selector. nth holds its :nth() pseudo-classes,
// each of which the page must match.
type pageSel struct {
	name                      string
	first, left, right, blank bool
	nth                       []nthSel
	spec                      uint32
}

// pageRule is an @page rule.
type pageRule struct {
	sels  []pageSel
	decls []pageDecl
	cond  *mediaCond
	// context holds the declarations that style the page context and
	// margins its margin at-rules (CSS Page 3, 4.4 and 5.1).
	context []Declaration
	margins []marginRule
	// layer is the rule's cascade layer index in its sheet.
	layer int
}

// pageSize is a specified size descriptor (CSS Page 3, 5.1).
type pageSize struct {
	w, h   float64
	orient Orientation
}

// pageDecl is one descriptor of an @page rule.
type pageDecl struct {
	important bool
	size      *pageSize
	margins   []entry
	// background holds the background longhands the descriptor sets.
	background []entry
	// bleed and marks are the bleed and marks descriptors (CSS Page 3,
	// 7.1 and 7.2).
	bleed *Dimension
	marks *Marks
	// areaW and areaH are the width and height of the page context.
	areaW, areaH *Dimension
	// turn is the page-orientation descriptor (CSS Page 3, 7.3).
	turn *PageTurn
}

// parsePageSelectors parses a page selector list (CSS Page 3, 4.1); an
// empty prelude matches every page. A list litho cannot match returns
// false, and the pseudo-class it does not support when that is the
// reason: the whole rule is dropped, as an invalid selector drops a style
// rule (Selectors 4, 3.1).
func parsePageSelectors(prelude []token) ([]pageSel, string, bool) {
	l := trimWS(prelude)
	if len(l) == 0 {
		return []pageSel{{}}, "", true
	}
	var out []pageSel
	for _, part := range splitCommas(l) {
		part = trimWS(part)
		if len(part) == 0 {
			return nil, "", false
		}
		s, unsupported, ok := parsePageSelector(part)
		if !ok {
			return nil, unsupported, false
		}
		out = append(out, s)
	}
	return out, "", true
}

// parsePageSelector parses one page selector: an optional page type name
// and its pseudo-classes, :first, :left, :right, :blank (CSS Page 3, 4.2)
// and :nth(An+B [of name]) (CSS GCPM 3, 3.1). A pseudo-class the drafts do
// not define is not supported: the second result names it.
func parsePageSelector(part []token) (pageSel, string, bool) {
	var s pageSel
	i := 0
	if part[0].typ == tIdent {
		s.name = part[0].value
		i++
	}
	for i < len(part) {
		if part[i].typ != tColon || i+1 >= len(part) {
			return pageSel{}, "", false
		}
		t := part[i+1]
		i += 2
		if t.typ == tFunction {
			if lower(t.value) != "nth" {
				return pageSel{}, ":" + lower(t.value) + "()", false
			}
			n, ok := parseNth(t.children)
			if !ok || len(s.nth) == maxPageNth {
				return pageSel{}, "", false
			}
			s.nth = append(s.nth, n)
			continue
		}
		if t.typ != tIdent {
			return pageSel{}, "", false
		}
		switch lower(t.value) {
		case "first":
			s.first = true
		case "left":
			s.left = true
		case "right":
			s.right = true
		case "blank":
			s.blank = true
		default:
			return pageSel{}, ":" + lower(t.value), false
		}
	}
	// CSS Page 3, 4.4: page type names count as f, :first and :blank
	// as g, :left and :right as h. The drafts give :nth() no weight
	// (CSSWG issue 3524): it counts as g, as :first, the page it
	// generalizes, and as WeasyPrint weighs it.
	f, g, h := 0, len(s.nth), 0
	if s.name != "" {
		f = 1
	}
	if s.first {
		g++
	}
	if s.blank {
		g++
	}
	if s.left {
		h++
	}
	if s.right {
		h++
	}
	s.spec = packSpec(f, g, h)
	return s, "", true
}

// parseNth parses the argument of a page :nth(): An+B, optionally followed
// by of and a page type name (CSS GCPM 3, 3.1).
func parseNth(args []token) (nthSel, bool) {
	for i, t := range args {
		if !t.isIdent("of") {
			continue
		}
		rest := significant(args[i+1:])
		if len(rest) != 1 || rest[0].typ != tIdent {
			return nthSel{}, false
		}
		a, b, ok := parseAnB(args[:i])
		return nthSel{a: a, b: b, of: rest[0].value}, ok
	}
	a, b, ok := parseAnB(args)
	return nthSel{a: a, b: b}, ok
}

// maxPageNth bounds the :nth() pseudo-classes of one page selector: 8.
// Anti-DoS guard, not spec-mandated: a selector names one page pattern,
// and every page of the document tests each.
const maxPageNth = 8

// matches reports whether the selector applies to the page sel names.
func (s *pageSel) matches(sel PageSelector) bool {
	if s.name != "" && s.name != sel.Name {
		return false
	}
	for _, n := range s.nth {
		if !n.matches(s.name, sel) {
			return false
		}
	}
	return (!s.first || sel.First) && (!s.left || sel.Left) && (!s.right || sel.Right) && (!s.blank || sel.Blank)
}

// matches reports whether the page sel names matches the :nth() n of a
// selector naming the page type name (CSS GCPM 3, 3.1): with of, its
// index in the innermost page group of that name it belongs to, none
// matching outside one; on a named page, its index in the innermost page
// group of the page's name, its index in the document outside one; on any
// other, its index in the document.
func (n nthSel) matches(name string, sel PageSelector) bool {
	group := n.of
	if group == "" {
		group = name
	}
	if group != "" {
		for _, g := range slices.Backward(sel.Groups) {
			if g.Name == group {
				return nthMatches(n.a, n.b, g.Index)
			}
		}
		if n.of != "" {
			return false
		}
	}
	return nthMatches(n.a, n.b, sel.Index)
}

// HasPageGroups reports whether an @page rule selects pages by their place
// in a page group (CSS GCPM 3, 3.2): :nth() of a named page, or :nth(An+B
// of name).
func (r *Resolver) HasPageGroups() bool {
	for i := range r.pages {
		for _, s := range r.pages[i].rule.sels {
			for _, n := range s.nth {
				if n.of != "" || s.name != "" {
					return true
				}
			}
		}
	}
	return false
}

// pageSizes are the <page-size> keywords in points (CSS Page 3, 5.1,
// Table 1), portrait.
var pageSizes = map[string][2]float64{
	"a5": {148 * 72 / 25.4, 210 * 72 / 25.4}, "a4": {210 * 72 / 25.4, 297 * 72 / 25.4},
	"a3": {297 * 72 / 25.4, 420 * 72 / 25.4}, "b5": {176 * 72 / 25.4, 250 * 72 / 25.4},
	"b4": {250 * 72 / 25.4, 353 * 72 / 25.4}, "jis-b5": {182 * 72 / 25.4, 257 * 72 / 25.4},
	"jis-b4": {257 * 72 / 25.4, 364 * 72 / 25.4}, "letter": {8.5 * 72, 11 * 72},
	"legal": {8.5 * 72, 14 * 72}, "ledger": {11 * 72, 17 * 72},
}

// parsePageSize parses the size descriptor (CSS Page 3, 5.1): auto, one or
// two lengths, or a page size and an orientation in either order.
func parsePageSize(v []token) (pageSize, bool) {
	if k, ok := keyword(v); ok && k == "auto" {
		return pageSize{}, true
	}
	if len(v) < 1 || len(v) > 2 {
		return pageSize{}, false
	}
	lc := lenCtx{fontSize: mediumFontSize, rootFontSize: mediumFontSize}
	if v[0].typ != tIdent {
		var dims [2]float64
		for i := range dims {
			t := v[0]
			if len(v) == 2 {
				t = v[i]
			}
			l, ok := parseLength(t, nonNeg)
			if !ok || l.viewportRelative() {
				return pageSize{}, false
			}
			dims[i] = l.points(lc)
			if dims[i] <= 0 {
				return pageSize{}, false
			}
		}
		return pageSize{w: dims[0], h: dims[1]}, true
	}
	var size *[2]float64
	orient := OrientationAuto
	for _, t := range v {
		if t.typ != tIdent {
			return pageSize{}, false
		}
		k := lower(t.value)
		switch {
		case (k == "portrait" || k == "landscape") && orient == OrientationAuto:
			orient = Portrait
			if k == "landscape" {
				orient = Landscape
			}
		case size == nil:
			s, ok := pageSizes[k]
			if !ok {
				return pageSize{}, false
			}
			size = &s
		default:
			return pageSize{}, false
		}
	}
	if size == nil {
		return pageSize{orient: orient}, true
	}
	w, h := size[0], size[1]
	if orient == Landscape {
		w, h = h, w
	}
	return pageSize{w: w, h: h}, true
}

// pageDecls parses the descriptors of an @page block: size, the margin
// properties and the background properties. [pageCtxDecls] reads the rest.
func pageDecls(block []token, c *declCtx) []pageDecl {
	var out []pageDecl
	newListParser(block).declarations(func(it item) bool {
		if it.kind != itemDeclaration {
			return true
		}
		name := lower(it.name)
		switch name {
		case "size":
			s, ok := parsePageSize(significant(it.value))
			if !ok {
				c.warn(warn.CSSInvalid, warn.Approximated, "invalid value for @page size was ignored")
				return true
			}
			out = append(out, pageDecl{important: it.important, size: &s})
		case "margin", "margin-top", "margin-right", "margin-bottom", "margin-left":
			if containsVar(it.value) {
				c.warn(warn.CSSUnsupported, warn.Approximated, "@page %s: var() is not supported in page descriptors", name)
				return true
			}
			e, ok := c.expand(name, it.value)
			if !ok {
				c.warn(warn.CSSInvalid, warn.Approximated, "invalid value for @page %s was ignored", name)
				return true
			}
			out = append(out, pageDecl{important: it.important, margins: e})
		case "width", "height":
			d, ok := pageAreaSide(significant(it.value))
			if !ok {
				c.warn(warn.CSSInvalid, warn.Approximated, "invalid value for @page %s was ignored", name)
				return true
			}
			pd := pageDecl{important: it.important, areaW: &d}
			if name == "height" {
				pd.areaW, pd.areaH = nil, &d
			}
			out = append(out, pd)
		case "page-orientation":
			t, ok := pageTurns[keywordOf(significant(it.value))]
			if !ok {
				c.warn(warn.CSSInvalid, warn.Approximated, "invalid value for @page %s was ignored", name)
				return true
			}
			out = append(out, pageDecl{important: it.important, turn: &t})
		case "bleed", "marks":
			d, ok := pageMarkDecl(name, significant(it.value))
			if !ok {
				c.warn(warn.CSSInvalid, warn.Approximated, "invalid value for @page %s was ignored", name)
				return true
			}
			d.important = it.important
			out = append(out, d)
		case "background", "background-color", "background-image", "background-repeat",
			"background-position", "background-position-x", "background-position-y",
			"background-size", "background-origin", "background-clip", "background-attachment":
			// CSS Page 3 gives the page box the background properties.
			if containsVar(it.value) {
				c.warn(warn.CSSUnsupported, warn.Approximated, "@page %s: var() is not supported in page descriptors", name)
				return true
			}
			e, ok := c.expand(name, it.value)
			if !ok {
				c.warn(warn.CSSInvalid, warn.Approximated, "invalid value for @page %s was ignored", name)
				return true
			}
			out = append(out, pageDecl{important: it.important, background: e})
		}
		return true
	})
	return out
}

// Page returns the computed style of the page sel names: the @page rules
// that match it cascaded by origin, importance, page selector specificity
// and order (CSS Page 3, 4.2 and 3.3). Margin percentages stay Percent of
// the page size; em units resolve against medium, 16px. ctx's error stops
// it.
func (r *Resolver) Page(ctx context.Context, sel PageSelector) (PageStyle, error) {
	type cand struct {
		d     *pageDecl
		rank  int
		layer int
		spec  uint32
		ord   int
	}
	var cands []cand
	for i := range r.pages {
		if i%pageRulesPerCheck == 0 {
			if err := ctx.Err(); err != nil {
				return PageStyle{}, err
			}
		}
		pr := &r.pages[i]
		var spec uint32
		matched := false
		for j := range pr.rule.sels {
			if s := &pr.rule.sels[j]; s.matches(sel) {
				matched = true
				spec = max(spec, s.spec)
			}
		}
		if !matched {
			continue
		}
		for j := range pr.rule.decls {
			d := &pr.rule.decls[j]
			cands = append(cands, cand{d: d, rank: rank(pr.origin, d.important), layer: layerRank(pr.layer, d.important), spec: spec, ord: pr.order})
		}
	}
	slices.SortStableFunc(cands, func(a, b cand) int {
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		if c := cmp.Compare(a.layer, b.layer); c != 0 {
			return c
		}
		if c := cmp.Compare(a.spec, b.spec); c != 0 {
			return c
		}
		return cmp.Compare(a.ord, b.ord)
	})
	ps := PageStyle{Margin: [4]Dimension{{Kind: Auto}, {Kind: Auto}, {Kind: Auto}, {Kind: Auto}}}
	lc := lenCtx{fontSize: mediumFontSize, rootFontSize: mediumFontSize}
	for _, c := range cands {
		if c.d.size != nil {
			ps.Width, ps.Height, ps.Orientation = c.d.size.w, c.d.size.h, c.d.size.orient
		}
		for _, e := range c.d.margins {
			side := int(e.id) - int(pMarginTop)
			if side < 0 || side > 3 {
				continue
			}
			switch v := e.v.(type) {
			case dimSpec:
				switch v.kind { //nolint:exhaustive // the other kinds take the default
				case Points:
					ps.Margin[side] = v.l.dim(lc, false)
				default:
					ps.Margin[side] = Dimension{Kind: Auto}
				}
			case cssWide:
				ps.Margin[side] = Dimension{Kind: Auto}
			}
		}
		if c.d.areaW != nil {
			ps.AreaWidth = *c.d.areaW
		}
		if c.d.areaH != nil {
			ps.AreaHeight = *c.d.areaH
		}
		if c.d.bleed != nil {
			ps.Bleed = *c.d.bleed
		}
		if c.d.marks != nil {
			ps.Marks = *c.d.marks
		}
		if c.d.turn != nil {
			ps.Turn = *c.d.turn
		}
		for _, e := range c.d.background {
			if ps.Background == nil {
				bg := *initialStyle
				ps.Background = &bg
			}
			pageBackground(ps.Background, e, lc)
		}
	}
	return ps, ctx.Err()
}

// pageRulesPerCheck is how many @page rules [Resolver.Page] and
// [Resolver.PageIn] match between two checks of the context.
const pageRulesPerCheck = 1024

// pageBackground computes the background longhand e into st, a style
// whose other properties keep their initial values: the page box has no
// parent to inherit from, and currentColor is the initial colour, black.
func pageBackground(st *Style, e entry, lc lenCtx) {
	if (e.id < pBgColor || e.id > pBgClip) && e.id != pBgAttachment && e.id != pBgPositionY {
		return
	}
	def := &props[e.id]
	v := e.v
	if _, ok := v.(cssWide); ok {
		v = def.initial
		if v == nil {
			def.copyFrom(st, initialStyle)
			return
		}
	}
	if v != nil {
		def.compute(&styler{parent: initialStyle, lc: lc}, st, v)
	}
}

// PageTurn is the page-orientation descriptor (CSS Page 3, 7.3): how a
// page laid out on its page box is turned on the sheet once laid out.
type PageTurn uint8

// The page turns.
const (
	// TurnUpright leaves the page as it is laid out.
	TurnUpright PageTurn = iota
	// TurnLeft turns the page a quarter turn anticlockwise: its top edge
	// lies along the sheet's left edge.
	TurnLeft
	// TurnRight turns the page a quarter turn clockwise: its top edge lies
	// along the sheet's right edge.
	TurnRight
)

// pageTurns maps the keywords of page-orientation to their turns.
var pageTurns = map[string]PageTurn{"upright": TurnUpright, "rotate-left": TurnLeft, "rotate-right": TurnRight}

// keywordOf returns the lowercased identifier v holds alone, "" for any
// other value.
func keywordOf(v []token) string {
	k, ok := keyword(v)
	if !ok {
		return ""
	}
	return k
}
