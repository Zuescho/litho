package ooxml

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// The algorithms of a layout node (ECMA-376 Part 1, 21.4.2.1 alg and
// 21.4.7.1 ST_AlgorithmType), as LibreOffice's AlgAtom::layoutShape
// computes them, in EMU truncated to integers where it truncates. The
// layout box of a shape is relative to its parent's.

// perDegree is the unit of a DrawingML angle, 60000ths of a degree.
const perDegree = 60000

// param returns an algorithm parameter (21.4.2.17 param), def when
// absent.
func param(a *DiagramAtom, typ, def string) string {
	if v, ok := a.Params[typ]; ok {
		return v
	}
	return def
}

// intParam returns an integer algorithm parameter, def when absent or
// not an integer. It reads 64 bits whatever the width of int, so a value
// past 2^31 means the same on every platform.
func intParam(a *DiagramAtom, typ string, def int64) int64 {
	v, ok := a.Params[typ]
	if !ok {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

// trunc converts to an integer EMU as C++ converts a double to an int.
func trunc(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return int64(max(-1<<53, min(1<<53, f)))
}

// verticalShapesCount returns how many shapes a shape stacks vertically
// for the hierarchy algorithms: 1 for a leaf (0 for a connector), the
// kids' sum along a vertical direction, else their maximum.
func verticalShapesCount(a *DiagramAtom, s *DiagramShape) int64 {
	if len(s.Kids) == 0 {
		if s.sub != "conn" {
			return 1
		}
		return 0
	}
	dir := "fromL"
	if a.Alg == "hierRoot" {
		dir = "fromT"
	} else if v, ok := a.Params["linDir"]; ok {
		dir = v
	}
	sec := param(a, "secLinDir", "")
	var n int64
	switch {
	case dir == "fromT" || dir == "fromB":
		for _, k := range s.Kids {
			n += k.vcount
		}
	case (dir == "fromL" || dir == "fromR") && sec == "fromT":
		for _, k := range s.Kids {
			n += k.vcount
		}
		n = (n + 1) / 2
	default:
		for _, k := range s.Kids {
			n = max(n, k.vcount)
		}
	}
	return n
}

// layoutShape runs an algorithm over a shape: it places the shape's kids,
// or for conn and tx the shape itself.
func (e *engine) layoutShape(a *DiagramAtom, s *DiagramShape, cons []DiagramConstraint, rules []string) {
	if a.Alg != "lin" {
		s.Kids = dropEmptyGroups(s.Kids)
	}
	switch a.Alg {
	case "composite":
		e.composite(a, s, cons)
	case "conn":
		connAlg(a, s)
	case "cycle":
		if !e.officeCycle(a, s) {
			cycle(a, s)
		}
	case "hierChild", "hierRoot":
		if !e.hierDone[s] && !e.hierTree(a, s, cons) {
			hierarchy(a, s)
		}
	case "lin":
		e.linear(a, s, cons, rules)
	case "pyra":
		pyramid(a, s)
	case "snake":
		e.snake(a, s, cons)
	case "sp":
		s.Paragraphs = nil
	case "tx":
		e.textAlg(a, s, cons)
	}
}

// layoutProps holds the layout properties constraints set, by layout node
// name ("" for the parent) and property.
type layoutProps map[string]map[string]int64

// set sets a property, making its map.
func (lp layoutProps) set(name, prop string, v int64) {
	m := lp[name]
	if m == nil {
		m = map[string]int64{}
		lp[name] = m
	}
	m[prop] = v
}

// get returns a property and whether it is set.
func (lp layoutProps) get(name, prop string) (int64, bool) {
	v, ok := lp[name][prop]
	return v, ok
}

// composite places each kid by the constraints on its layout node's name
// (21.4.2.1 composite): left, top, width, height, the centres and the far
// edges, each a factor of a reference property, a value in millimetres or
// a factor of a font size read in millimetres, then centres the kids
// vertically in the free height. An equality of no value sets nothing.
//
// Kids sized from a font size that do not fit the composite's box bound
// that size: the lengths are linear in the size, so the size falls by the
// share that brings the kids' far edges back to the box, in whole points
// (see [engine.capFont]).
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-dir's hList1 stacks a parTx 0.8 and a desTx
//     1.22 of the primary size tall in a 182.5-point composite: they fit up
//     to 31.87 points, and Office prints both texts at 31 points, the
//     boxes 177.5 points tall in all.
//   - libreoffice/pptx: smartart-tdf134221's venn2 stands its two smaller
//     circles on the bottom of the largest, centred on it, which no
//     constraint places but the default top left; PowerPoint's drawing
//     saves them at 63.5 and 127.1 points down, where the rule puts them.
//   - libreoffice/pptx: smartart-center-cycle's radial3 places its cycle,
//     which no constraint places, in a composite of ar 1: Office's page
//     lays the cycle out in the 320-point square in the middle of the 480
//     by 320 frame.
//   - libreoffice/pptx: sd/tdf125551's funnel1, a composite of ar 1.25 in
//     a 352.4 by 226.2 point frame, saves its seven shapes in a 282.8-point
//     wide box: laid out in that box, every shape lands within 0.1 point of
//     PowerPoint's drawing, where the whole frame's width drew the funnel
//     and its circles a quarter too wide.
//   - libreoffice/pptx: sd/bnc862510_5's target3 sets userA to 0.3 of its
//     own width and sizes its circle 2 userA wide; unresolved, the
//     variable drew every shape of the diagram with no height.
//   - libreoffice/pptx: sd/bnc862510_5's circle, as tall as wide, 303.5
//     points wide in a 160-point row: PowerPoint saves it 160 points
//     square and its bar from its centre, 80 points in; with these rules
//     the three shapes land on PowerPoint's drawing.
func (e *engine) composite(a *DiagramAtom, s *DiagramShape, cons []DiagramConstraint) {
	run := &compositeRun{e: e, a: a, s: s, cons: cons, keys: map[string]bool{}}
	// A bound (lte) met at one size and not at the next makes the far edges
	// piecewise linear: the share is taken again from the size it gave.
	for range maxCompositeFits {
		run.scale = 1
		run.lay(false)
		if len(run.keys) == 0 {
			break
		}
		r1, b1 := run.right, run.bottom
		run.scale = 0
		run.lay(false)
		r0, b0 := run.right, run.bottom
		f := 1.0
		if b1 > float64(s.H) && b1 > b0 {
			f = min(f, (float64(s.H)-b0)/(b1-b0))
		}
		if r1 > float64(s.W) && r1 > r0 {
			f = min(f, (float64(s.W)-r0)/(r1-r0))
		}
		if f >= 1 {
			break
		}
		for _, key := range sortedKeys(run.keys) {
			e.capFont(key, cons, max(f, 0))
		}
	}
	run.scale = 1
	run.lay(true)
}

// maxCompositeFits caps the times a composite takes the share of a font
// size its kids leave room for. Anti-DoS guard, not spec-mandated: a share
// is taken again only where a bound starts or stops holding, once for
// each bound of the definitions PowerPoint offers (hList1's parTx, at
// most 0.4 of its width tall).
const maxCompositeFits = 4

// compositeRun is one evaluation of a composite's constraints: at scale 1
// with every font-sized length at its size, at 0 without them. It records
// the font sizes the lengths refer to and the far edges of the kids before
// they are cut to the box. It does not outlive the composite's layout.
type compositeRun struct {
	e             *engine
	a             *DiagramAtom
	s             *DiagramShape
	cons          []DiagramConstraint
	scale         float64
	keys          map[string]bool
	right, bottom float64
}

// lay evaluates the constraints and, when place is set, gives the kids
// their boxes.
func (r *compositeRun) lay(place bool) {
	a, s, cons := r.a, r.s, r.cons
	r.right, r.bottom = 0, 0
	props := layoutProps{}
	var xOff, yOff int64
	vmin, vmax := int64(math.MaxInt32), int64(0)
	ratio := a.Ratio > 0 && numeric.Finite(a.Ratio)
	bw, bh := s.W, s.H
	if ratio {
		// The box the kids are laid out in is the largest of the
		// composite's aspect ratio, width over height, in the middle of
		// its box (21.4.7.49 ar).
		if float64(s.W) > float64(float64(s.H)*a.Ratio) {
			bw = trunc(float64(s.H) * a.Ratio)
			xOff = (s.W - bw) / 2
		} else {
			bh = trunc(float64(s.W) / a.Ratio)
			yOff = (s.H - bh) / 2
		}
	}
	props.set("", "w", bw)
	props.set("", "h", bh)
	props.set("", "l", xOff)
	props.set("", "t", yOff)
	props.set("", "r", s.W-xOff)
	props.set("", "b", s.H-yOff)
	// The user-defined variables the nodes above set for their descendants
	// are lengths the kids' constraints refer to (21.4.7.21 userA to
	// userZ).
	vars := r.e.userVars(cons)
	for _, name := range sortedKeys(vars) {
		props.set("", name, vars[name])
	}
	// So are those the composite sets for itself, a factor of its own
	// width or height (21.4.7.21 userA refType w).
	own, _ := r.e.own(a.Node, s.pt)
	for _, c := range own {
		if !strings.HasPrefix(c.Type, "user") || c.ForName != "" || c.RefForName != "" || (c.For != "" && c.For != "self" && c.For != "none") || !geometric[c.RefType] || !numeric.Finite(c.Factor) {
			continue
		}
		if v, ok := props.get("", c.RefType); ok {
			props.set("", c.Type, trunc(float64(v)*c.Factor))
		}
	}
	for _, c := range cons {
		r.apply(c, props)
	}
	type box struct{ x, y, w, h int64 }
	boxes := make([]box, len(s.Kids))
	kidNames := map[string]bool{}
	for _, k := range s.Kids {
		kidNames[k.Name] = true
	}
	users := make([]map[string]int64, len(s.Kids))
	var bounds []DiagramConstraint
	// The composite's own lte and gte constraints bound the lengths the
	// equalities set (21.4.7.10 ST_BoolOperator), a kid's that lays out
	// no shape of its own included: what refers to it reads the bound.
	for _, c := range own {
		if c.ForName != "" && (c.Op == "lte" || c.Op == "gte") && geometric[c.Type] {
			holdToBound(c, props)
		}
	}
	for i, k := range s.Kids {
		for _, c := range cons {
			if c.ForName == k.Name {
				r.apply(c, props)
			}
		}
		for _, c := range own {
			if c.ForName == k.Name && (c.Op == "lte" || c.Op == "gte") && geometric[c.Type] {
				bounds = append(bounds, c)
			}
		}
		for _, n := range a.Node.Kids {
			if n.Kind != AtomLayoutNode || n.Name != k.Name {
				continue
			}
			for _, ca := range n.Kids {
				if ca.Kind != AtomConstraint {
					continue
				}
				c := ca.Constraint
				if c.ForName != "" || c.RefForName != "" || (c.Value == 0 && c.RefType == "none") {
					continue
				}
				c.ForName, c.RefForName = n.Name, n.Name
				if c.Op == "lte" || c.Op == "gte" {
					bounds = append(bounds, c)
					continue
				}
				r.apply(c, props)
			}
		}
		// A kid's own lte or gte constraint bounds a length the others set
		// (21.4.7.10 ST_BoolOperator) and sets none.
		for _, c := range bounds {
			holdToBound(c, props)
		}
		bounds = bounds[:0]
		if s.level != nil && k.Name == s.level.name {
			// The pyra algorithm sizes its level node: the level takes the
			// composite's box, which the kids after it refer to.
			props[k.Name] = map[string]int64{"l": 0, "t": 0, "w": s.W, "h": s.H}
		}
		w, h := s.W, s.H
		var x, y int64
		if p, ok := props[k.Name]; ok {
			// A length is cut to the box before it places the kid; the far
			// edges that bound a font size take it whole.
			rw, rh := w, h
			if v, ok := p["w"]; ok {
				w, rw = min(v, s.W), v
			}
			if v, ok := p["h"]; ok {
				h, rh = min(v, s.H), v
			}
			// A length set equal to the kid's other one follows it when the
			// box cuts that one: a circle stays round.
			// The kids after it refer to the length it takes, through the
			// nodes that lay no shape out (a spacer) too.
			tied := false
			if f, ok := ownTie(cons, k.Name, "h", "w"); ok && h < rh && f > 0 {
				w = min(w, trunc(float64(h)/f))
				p["w"], rw, tied = w, w, true
			}
			if f, ok := ownTie(cons, k.Name, "w", "h"); ok && w < rw && f > 0 {
				h = min(h, trunc(float64(float64(w)*f)))
				p["h"], rh, tied = h, h, true
			}
			if tied {
				delete(p, "ctrX")
				delete(p, "ctrY")
				delete(p, "r")
				delete(p, "b")
				for _, c := range cons {
					if !kidNames[c.ForName] {
						r.apply(c, props)
					}
				}
			}
			if v, ok := p["l"]; ok {
				x = v
			} else if v, ok := p["ctrX"]; ok {
				x = v - w/2
			} else if v, ok := p["r"]; ok {
				x = v - w
			}
			if v, ok := p["t"]; ok {
				y = v
			} else if v, ok := p["ctrY"]; ok {
				y = v - h/2
			} else if v, ok := p["b"]; ok {
				y = v - h
			}
			if l, ok := p["l"]; ok {
				if rr, ok := p["r"]; ok {
					w = rr - l
				}
			}
			if t, ok := p["t"]; ok {
				if b, ok := p["b"]; ok {
					h = b - t
				}
			}
			// The offsets move an edge, a centre or a length the others set
			// (21.4.7.21 ST_ConstraintType lOff, rOff, tOff, bOff, ctrXOff,
			// ctrYOff, wOff, hOff).
			for _, o := range sortedKeys(p) {
				v := p[o]
				switch o {
				case "lOff":
					x, w, rw = x+v, w-v, rw-v
				case "rOff", "wOff":
					w, rw = w+v, rw+v
				case "tOff":
					y, h, rh = y+v, h-v, rh-v
				case "bOff", "hOff":
					h, rh = h+v, rh+v
				case "ctrXOff":
					x += v
				case "ctrYOff":
					y += v
				}
			}
			r.right = max(r.right, float64(x+max(w, rw)))
			r.bottom = max(r.bottom, float64(y+max(h, rh)))
			// The box a kid takes is what a later kid's constraints refer
			// to, its edges the constraints left unstated included.
			for prop, v := range map[string]int64{"l": x, "t": y, "w": w, "h": h, "r": x + w, "b": y + h, "ctrX": x + w/2, "ctrY": y + h/2} {
				if _, ok := p[prop]; !ok {
					p[prop] = v
				}
			}
			x += xOff
			y += yOff
			w = min(w, s.W-x)
			h = min(h, s.H-y)
		} else if ratio {
			// A kid no constraint places takes the composite's box, which
			// its aspect ratio narrows (21.4.7.49 ar).
			x, w = xOff, bw
			y, h = yOff, bh
		}
		boxes[i] = box{x, y, w, h}
		for _, prop := range sortedKeys(props[k.Name]) {
			if strings.HasPrefix(prop, "user") {
				if users[i] == nil {
					users[i] = map[string]int64{}
				}
				users[i][prop] = props[k.Name][prop]
			}
		}
		vmin = min(vmin, y-yOff)
		vmax = max(vmax, y-yOff+h)
	}
	if !place {
		return
	}
	s.named = namedBoxes(props, xOff, yOff)
	for i, k := range s.Kids {
		k.W, k.H, k.X, k.Y = boxes[i].w, boxes[i].h, boxes[i].x, boxes[i].y
		k.user = users[i]
		customSize(k)
		if lv := s.level; lv != nil && k.Name == lv.name {
			k.Rot = lv.rot
			if ss := min(k.W, k.H); ss > 0 {
				k.adjust = []DiagramAdjust{{Idx: 1, Val: float64(lv.inset) / float64(ss)}}
			}
		}
	}
	ph, _ := props.get("", "h")
	if vmin < 0 || vmin > vmax || vmax > ph {
		return
	}
	if diff := ph - (vmax - vmin); diff > 0 {
		for _, k := range s.Kids {
			k.Y += diff / 2
		}
	}
}

// ownTie returns the factor of a composite's equality that sets the
// length typ of the kid name from its own length ref (21.4.2.6 constr op
// equ, refFor ch, refForName the kid itself: circle1's h equal to its w);
// false for none.
func ownTie(cons []DiagramConstraint, name, typ, ref string) (float64, bool) {
	for _, c := range cons {
		if c.ForName == name && c.RefForName == name && c.Type == typ && c.RefType == ref && c.Op == "equ" && numeric.Finite(c.Factor) {
			return c.Factor, true
		}
	}
	return 0, false
}

// apply applies one constraint of a composite: a length that refers to a
// font size is its factor of that size read in millimetres (see
// [engine.fontLength]), times the run's scale; an equality of no value
// sets nothing (21.4.7.10 ST_BoolOperator equ).
func (r *compositeRun) apply(c DiagramConstraint, props layoutProps) {
	if c.ForName == "" || (c.Op == "equ" && !c.HasValue && c.RefType == "none") {
		return
	}
	if v, key, ok := r.e.fontLength(c, r.cons); ok {
		r.keys[key] = true
		props.set(c.ForName, c.Type, trunc(float64(v*r.scale)))
		return
	}
	applyConstraint(c, props)
}

// applyConstraint applies one constraint to the layout properties: its
// reference property times its factor, an edge, centre or length inferred
// from the others the reference states (see [edge]), else its value in
// millimetres (points for a font size reference); a reference to an edge
// or length not known sets nothing.
func applyConstraint(c DiagramConstraint, props layoutProps) {
	if c.ForName == "" {
		return
	}
	ref, ok := props[c.RefForName]
	if !ok {
		return
	}
	if v, ok := ref[c.RefType]; ok {
		props.set(c.ForName, c.Type, trunc(float64(v)*c.Factor))
		return
	}
	if v, ok := edge(ref, c.RefType); ok {
		props.set(c.ForName, c.Type, trunc(float64(v)*c.Factor))
		return
	}
	if geometric[c.RefType] {
		// A length or edge it refers to that is not known sets nothing.
		return
	}
	unit := 36000.0
	if c.RefType == "primFontSz" || c.RefType == "secFontSz" {
		unit = 12700
	}
	props.set(c.ForName, c.Type, trunc(c.Value*unit))
}

// geometric lists the constraint types that are an edge, a centre or a
// length of a box (21.4.7.21 ST_ConstraintType).
var geometric = map[string]bool{"l": true, "t": true, "r": true, "b": true, "w": true, "h": true, "ctrX": true, "ctrY": true}

// edge returns an edge, centre or length of a box that its constraints do
// not state but the others they state make: the right edge is the left
// one plus the width, or the centre plus half of it, and so on across and
// down (21.4.7.21 ST_ConstraintType l, r, ctrX, w; t, b, ctrY, h).
func edge(p map[string]int64, typ string) (int64, bool) {
	axes := [2][4]string{{"l", "r", "ctrX", "w"}, {"t", "b", "ctrY", "h"}}
	for _, ax := range axes {
		near, far, ctr, length := ax[0], ax[1], ax[2], ax[3]
		n, okN := p[near]
		f, okF := p[far]
		c, okC := p[ctr]
		w, okW := p[length]
		switch typ {
		case near:
			switch {
			case okF && okW:
				return f - w, true
			case okC && okW:
				return c - w/2, true
			case okC && okF:
				return 2*c - f, true
			}
		case far:
			switch {
			case okN && okW:
				return n + w, true
			case okC && okW:
				return c + w/2, true
			case okC && okN:
				return 2*c - n, true
			}
		case ctr:
			switch {
			case okN && okW:
				return n + w/2, true
			case okF && okW:
				return f - w/2, true
			case okN && okF:
				return (n + f) / 2, true
			}
		case length:
			switch {
			case okN && okF:
				return f - n, true
			case okC && okN:
				return 2 * (c - n), true
			case okC && okF:
				return 2 * (f - c), true
			}
		}
	}
	return 0, false
}

// connAlg turns a connector shape into the arrow its parameters name
// (begSty, endSty; a bent connector draws nothing) and sizes it by its
// layout node's constraints about its centre.
func connAlg(a *DiagramAtom, s *DiagramShape) {
	if s.sub == "conn" && curvedConn(a, s) {
		return
	}
	if s.sub == "conn" {
		typ := "rightArrow"
		switch beg, end := param(a, "begSty", ""), param(a, "endSty", ""); {
		case param(a, "connRout", "") == "bend":
			typ = ""
		case beg == "arr" && end == "arr":
			typ = "leftRightArrow"
		case beg == "arr":
			typ = "leftArrow"
		}
		s.sub = typ
		if s.tmpl != nil {
			s.tmpl.preset = typ
		}
	}
	props := layoutProps{}
	props.set("", "w", s.W)
	props.set("", "h", s.H)
	props.set("", "l", 0)
	props.set("", "t", 0)
	props.set("", "r", s.W)
	props.set("", "b", s.H)
	for _, ca := range a.Node.Kids {
		if ca.Kind != AtomConstraint {
			continue
		}
		c := ca.Constraint
		if (c.Op != "none" && c.Op != "equ") || c.Type == "none" {
			continue
		}
		if ref, ok := props[c.RefForName]; ok {
			if v, ok := ref[c.RefType]; ok {
				props.set(c.ForName, c.Type, trunc(float64(v)*c.Factor))
			}
		}
	}
	w, _ := props.get("", "w")
	h, _ := props.get("", "h")
	s.X += (s.W - w) / 2
	s.Y += (s.H - h) / 2
	s.W, s.H = w, h
}

// namedBoxes returns the box of every layout node name props holds, moved
// by the offset of the box the kids are laid out in: its left and top
// edges, or its centre, a length the constraints leave unstated taken as
// 0, and the diameter a curved connector's constraint sets.
func namedBoxes(props layoutProps, xOff, yOff int64) map[string]namedBox {
	out := make(map[string]namedBox, len(props))
	for name, p := range props {
		if name == "" {
			continue
		}
		var b namedBox
		b.w, b.h = p["w"], p["h"]
		if v, ok := p["l"]; ok {
			b.x = v
		} else if v, ok := p["ctrX"]; ok {
			b.x = v - b.w/2
		} else if v, ok := p["r"]; ok {
			b.x = v - b.w
		}
		if v, ok := p["t"]; ok {
			b.y = v
		} else if v, ok := p["ctrY"]; ok {
			b.y = v - b.h/2
		} else if v, ok := p["b"]; ok {
			b.y = v - b.h
		}
		b.x += xOff
		b.y += yOff
		b.diam, b.hasDiam = p["diam"]
		out[name] = b
	}
	return out
}

// connPoint returns the point of b a connector's begPts or endPts names
// (21.4.7.18 ST_ConnectorPoint): a corner, the middle of a side, or the
// centre for any other.
func connPoint(b namedBox, at string) (float64, float64) {
	x0, y0 := float64(b.x), float64(b.y)
	x1, y1 := float64(b.x+b.w), float64(b.y+b.h)
	xm, ym := (x0+x1)/2, (y0+y1)/2
	switch at {
	case "tL":
		return x0, y0
	case "tR":
		return x1, y0
	case "bL":
		return x0, y1
	case "bR":
		return x1, y1
	case "tCtr":
		return xm, y0
	case "bCtr":
		return xm, y1
	case "midL":
		return x0, ym
	case "midR":
		return x1, ym
	}
	return xm, ym
}

// curvedConn lays a connector routed as a curve (21.4.7.17
// ST_ConnectorRouting curve, longCurve) between the points of two nodes
// of its composite (srcNode, dstNode, begPts, endPts) out as an arc of
// the circle of the diameter its constraint sets through both points: a
// positive diameter puts the circle's centre on the right of the way
// from the first point to the second, so the arc turns clockwise, a
// negative one on its left; a long curve takes the circle's longer arc.
// The arc is drawn as a circular arrow whose band, half the connector's
// height thick, lies inside the circle and whose head, the connector's
// height wide, ends on the second point. false, the connector left to the
// straight arrow, without both nodes, a diameter or room for the circle.
//
// # Corpus evidence
//
//   - probe, pptx: openxmlsdk/pptx CycleDiagram_TP10174326's cycle8 of
//     five stages in a 720 by 270 point frame prints each arrow as a
//     band from 111 to 124 points out from the pie's centre, on the
//     wedges' circle of radius 124, its head reaching 130.
func curvedConn(a *DiagramAtom, s *DiagramShape) bool {
	rout := param(a, "connRout", "")
	if (rout != "curve" && rout != "longCurve") || s.parent == nil || s.parent.named == nil {
		return false
	}
	src, ok1 := s.parent.named[param(a, "srcNode", "")]
	dst, ok2 := s.parent.named[param(a, "dstNode", "")]
	own, ok3 := s.parent.named[s.Name]
	if !ok1 || !ok2 || !ok3 || !own.hasDiam || own.diam == 0 || s.H <= 0 {
		return false
	}
	px, py := connPoint(src, param(a, "begPts", "auto"))
	qx, qy := connPoint(dst, param(a, "endPts", "auto"))
	dx, dy := qx-px, qy-py
	c := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	r := float64(math.Abs(float64(own.diam)) * 0.5)
	if !(c > 0) || c/2 > r {
		return false
	}
	side := 1.0
	if own.diam < 0 {
		side = -1
	}
	if rout == "longCurve" {
		side = -side
	}
	off := math.Sqrt(max(0, float64(r*r)-float64(float64(c*c)/4))) * side
	cx := float64((px+qx)/2) - float64(dy/c*off)
	cy := float64((py+qy)/2) + float64(dx/c*off)
	h := float64(s.H)
	quarter := float64(h * 0.25)
	half := r + quarter
	ss := 2 * half
	angP := detmath.Atan2(py-cy, px-cx) * 180 / math.Pi
	angQ := detmath.Atan2(qy-cy, qx-cx) * 180 / math.Pi
	// The head is as long along the band's middle as it is wide.
	head := math.Min(90, h/(r-quarter)*180/math.Pi)
	preset := "circularArrow"
	st, en := angP, angQ-head
	ang := head
	if own.diam < 0 != (rout == "longCurve") {
		preset = "leftCircularArrow"
		st, en = angQ+head, angP
		ang = -head
	}
	t := shapeTemplate{preset: preset}
	if s.tmpl != nil {
		t = *s.tmpl
		t.preset = preset
	}
	s.tmpl = &t
	s.sub = preset
	s.X, s.Y = trunc(cx-half), trunc(cy-half)
	s.W, s.H = trunc(ss), trunc(ss)
	s.Rot = 0
	s.adjust = []DiagramAdjust{
		{Idx: 1, Val: h / 2 / ss},
		{Idx: 2, Val: ang},
		{Idx: 3, Val: normDegrees(en)},
		{Idx: 4, Val: normDegrees(st)},
		{Idx: 5, Val: h / 2 / ss},
	}
	return true
}

// normDegrees returns the angle a in [0, 360).
func normDegrees(a float64) float64 {
	a = math.Mod(a, 360)
	if a < 0 {
		a += 360
	}
	return a
}

// cycle places the kids on a circle (21.4.2.1 cycle): a quarter of the
// box each, from stAng over spanAng, the first in the centre for
// ctrShpMap fNode, connectors a twelfth of the box on a smaller radius,
// turned along the path.
func cycle(a *DiagramAtom, s *DiagramShape) {
	if len(s.Kids) == 0 {
		return
	}
	stAng := intParam(a, "stAng", 0)
	spanAng := intParam(a, "spanAng", 360)
	rotPath := param(a, "rotPath", "none")
	ctr := param(a, "ctrShpMap", "none")
	cw, ch := s.W/2, s.H/2
	kw, kh := s.W/4, s.H/4
	connW, connH := s.W/12, s.H/12
	radius := min((s.W-kw)/2, (s.H-kh)/2)
	kids := append([]*DiagramShape(nil), s.Kids...)
	if ctr == "fNode" {
		c := kids[0]
		kids = kids[1:]
		c.X, c.Y, c.W, c.H = cw-kw/2, ch-kh/2, kw, kh
	}
	n := len(kids)
	if n == 0 {
		return
	}
	connRadius := trunc(float64(radius) * detmath.Cos(float64(spanAng/int64(n))*math.Pi/180))
	connAngle := 0
	if spanAng <= 0 {
		connAngle = 180
	}
	for i, k := range kids {
		ang := float64(i)*float64(spanAng)/float64(n) + float64(stAng)
		w, h, r := kw, kh, radius
		if k.sub == "conn" {
			w, h, r = connW, connH, connRadius
		}
		rad := ang * math.Pi / 180
		k.X = trunc(float64(cw) + float64(float64(r)*detmath.Sin(rad)) - float64(w/2))
		k.Y = trunc(float64(ch) - float64(float64(r)*detmath.Cos(rad)) - float64(h/2))
		k.W, k.H = w, h
		if rotPath == "alongPath" {
			k.Rot = trunc(ang * perDegree)
		}
		if k.sub == "conn" {
			k.Rot = trunc((float64(connAngle) + ang) * perDegree)
		}
	}
}

// containsType reports a shape presenting, or holding one presenting, a
// data point of a type.
func containsType(s *DiagramShape, typ string, depth int) bool {
	if s.DataType == typ {
		return true
	}
	if depth >= maxDiagramDepth {
		return false
	}
	for _, k := range s.Kids {
		if containsType(k, typ, depth+1) {
			return true
		}
	}
	return false
}

// hierarchy places the kids of an organisation chart's levels
// (21.4.2.1 hierRoot, the manager above the employees, and hierChild,
// the employees side by side): equal shares along the direction with a
// tenth of a share between them across and three tenths down, a kid as
// tall as the shapes it stacks; connectors one EMU wide.
func hierarchy(a *DiagramAtom, s *DiagramShape) {
	if len(s.Kids) == 0 || s.W == 0 || s.H == 0 {
		return
	}
	dir := "fromL"
	if a.Alg == "hierRoot" {
		dir = "fromT"
	} else if v, ok := a.Params["linDir"]; ok {
		dir = v
	}
	sec := param(a, "secLinDir", "")
	count := int64(len(s.Kids))
	if a.Alg == "hierChild" {
		count = 0
		for _, k := range s.Kids {
			if k.sub != "conn" {
				count++
			}
		}
	}
	const spaceW, spaceH = 0.1, 0.3
	if a.Alg == "hierRoot" && count == 3 {
		k := s.Kids
		if !containsType(k[1], "asst", 0) && containsType(k[2], "asst", 0) {
			k[1], k[2] = k[2], k[1]
		}
	}
	horiz := int64(1)
	if sec == "fromT" {
		horiz = 2
	} else if dir == "fromL" || dir == "fromR" {
		horiz = count
	}
	vc := float64(s.vcount)
	cw := trunc(float64(s.W) / (float64(horiz) + float64(float64(horiz-1)*spaceW)))
	chh := trunc(float64(s.H) / (vc + float64((vc-1)*spaceH)))
	connW, connH := int64(1), chh
	var x, y int64
	if a.Alg == "hierChild" && horiz == 1 {
		const indent = 0.1
		x = trunc(float64(cw) * indent)
		cw = trunc(float64(cw) * (1 - 2*indent))
	}
	var rowH int64
	for i, k := range s.Kids {
		k.X, k.Y = x, y
		if a.Alg == "hierChild" && k.sub == "conn" {
			k.W, k.H = connW, connH
			continue
		}
		kv := float64(k.vcount)
		w, h := cw, trunc(float64(chh)*(kv+float64((kv-1)*spaceH)))
		k.W, k.H = w, h
		if dir == "fromT" || dir == "fromB" {
			y = trunc(float64(y) + float64(h) + float64(float64(chh)*spaceH))
		} else {
			x = trunc(float64(x) + float64(w) + float64(float64(w)*spaceW))
		}
		rowH = max(rowH, h)
		if sec == "fromT" && i%2 == 1 {
			x = 0
			y = trunc(float64(y) + float64(rowH) + float64(float64(chh)*spaceH))
			rowH = 0
		}
	}
}

// linear places the kids in a row or a column (21.4.2.1 lin, linDir):
// equal shares of the box, or the widths and heights the constraints on
// their names give, scaled down to fit, with the spacing the sp, space or
// sibTrans constraint gives; a kid centred across the direction; the
// rules say which kids shrink. A child order "t" reverses the stacking.
// A spacer node named as the kids' spacing stands in the line where it
// is, once. A length of a value is in millimetres.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_'s
//     hProcess7 lays a spacer hSp, a transition column and a spacer
//     sibTrans between each two composites, sibTrans -0.08 of a
//     composite, which sets the tiles 1.035 tile widths apart; Office's
//     page, drawn under a 3-D camera, shows five tiles apart with a
//     transition triangle at the edge between each two.
//   - libreoffice/pptx: sd/tdf125551's chevron2 parts its three rows by
//     spacers of -14.88 millimetres, scaled with the rows to the 254.12
//     point frame: laid out so, five of its six shapes land within 0.1
//     point of PowerPoint's saved drawing (the sixth is moved by the
//     user, prSet custLinFactNeighborY); with each spacer a share of the
//     column the rows were half as tall.
func (e *engine) linear(a *DiagramAtom, s *DiagramShape, cons []DiagramConstraint, rules []string) {
	if len(s.Kids) == 0 || s.W == 0 || s.H == 0 {
		return
	}
	dir := param(a, "linDir", "fromL")
	incX, incY := int64(0), int64(0)
	switch dir {
	case "fromL":
		incX = 1
	case "fromR":
		incX = -1
	case "fromT":
		incY = 1
	case "fromB":
		incY = -1
	}
	horizontal := dir == "fromL" || dir == "fromR"
	vertical := dir == "fromT" || dir == "fromB"
	count := float64(len(s.Kids))
	connAngle := map[string]int64{"fromL": 0, "fromR": 180, "fromT": 270, "fromB": 90}[dir]
	var spaceW, spaceH int64
	spaceFrom := ""
	// resolved holds the kids whose length along the layout a reference to
	// another node gives; selfRatio the lengths a node above gives a kid
	// from its own other length.
	resolved := map[string]bool{}
	var selfRatio []DiagramConstraint
	along, across := "w", "h"
	if vertical {
		along, across = "h", "w"
	}
	fl := e.fontLengths(s, cons, along, across)
	props := layoutProps{}
	for _, c := range cons {
		if c.ForName == "" {
			continue
		}
		if props[c.ForName] == nil {
			props[c.ForName] = map[string]int64{}
		}
		if !setsLength(c) {
			continue
		}
		if v, ok := s.user[c.RefType]; ok && c.RefForName == "" && (c.Type == "w" || c.Type == "h") {
			// A length that refers to a user-defined variable the
			// enclosing composite set on this layout (21.4.7.21 userA to
			// userZ) is its factor of it.
			props.set(c.ForName, c.Type, trunc(float64(v)*c.Factor))
			continue
		}
		value := c.HasValue && c.RefType == "none" && !c.Unbounded && numeric.Finite(c.Value) && (c.Type == "w" || c.Type == "h")
		sib, bySibling := siblingLength(c, props, s)
		switch {
		case value:
			// A value is a length in millimetres (21.4.2.6 constr val), a
			// negative one overlapping the kids it parts.
			props.set(c.ForName, c.Type, trunc(float64(c.Value*36000)))
			if c.Type == along {
				resolved[c.ForName] = true
			}
		case bySibling:
			props.set(c.ForName, c.Type, sib)
			if c.Type == along {
				resolved[c.ForName] = true
			}
		case c.RefForName == c.ForName && c.For == "des" && c.RefType != c.Type && (c.RefType == "w" || c.RefType == "h") && numeric.Finite(c.Factor):
			// A length a node above sets from the kid's own other length
			// is a ratio, taken once the layout has sized the kid.
			selfRatio = append(selfRatio, c)
		case c.Type == "w":
			props.set(c.ForName, "w", min(e.lengthOf(c, cons, fl, s.W), s.W))
		case c.Type == "h":
			props.set(c.ForName, "h", min(e.lengthOf(c, cons, fl, s.H), s.H))
		}
		if c.ForName == "sp" || c.ForName == "space" || c.ForName == "sibTrans" {
			if v, ok := props.get(c.ForName, c.Type); ok && value {
				if c.Type == "w" {
					spaceW = v
				} else {
					spaceH = v
				}
			} else {
				if c.Type == "w" {
					spaceW = trunc(float64(s.W) * c.Factor)
				}
				if c.Type == "h" {
					spaceH = trunc(float64(s.H) * c.Factor)
				}
			}
			spaceFrom = c.ForName
		}
	}
	own, _ := e.own(a.Node, s.pt)
	typed := e.byPointType(append(slices.Clone(cons), own...), s)
	// A length a point type's constraint sets from the kid's own other
	// length is a ratio, taken once the layout has sized the kid.
	ratios := map[string][]DiagramConstraint{}
	for _, c := range selfRatio {
		if v, ok := props.get(c.ForName, c.RefType); ok {
			props.set(c.ForName, c.Type, trunc(float64(float64(v)*c.Factor)))
			continue
		}
		ratios[c.ForName] = append(ratios[c.ForName], c)
	}
	for _, c := range typed {
		if _, ok := props.get(c.ForName, c.Type); ok || !setsLength(c) {
			continue
		}
		if c.RefFor == "ch" {
			ref := c.RefForName
			if ref == "" {
				for _, k := range s.Kids {
					if e.pointType(k) == c.RefPtType {
						ref = k.Name
						break
					}
				}
			}
			if ref == c.ForName && c.RefType != c.Type {
				ratios[c.ForName] = append(ratios[c.ForName], c)
				continue
			}
			if v, ok := props.get(ref, c.RefType); ok && numeric.Finite(c.Factor) {
				props.set(c.ForName, c.Type, trunc(float64(float64(v)*c.Factor)))
				continue
			}
		}
		side := s.W
		if c.Type == "h" {
			side = s.H
		}
		props.set(c.ForName, c.Type, min(e.lengthOf(c, cons, fl, side), side))
	}
	for _, k := range s.Kids {
		if v, ok := e.compositeExtent(k, cons, horizontal); ok {
			props.set(k.Name, along, v)
		}
	}
	shrink := map[string]bool{}
	for _, r := range rules {
		shrink[r] = true
	}
	if vertical {
		shrink = map[string]bool{}
	}
	var fitted map[*DiagramShape]int64
	var spacerRoom int64
	if len(shrink) > 0 {
		deps := map[string]bool{}
		depFactor := map[string]float64{}
		for _, k := range s.Kids {
			if shrink[k.Name] || count <= 1 {
				continue
			}
			count--
			isDep := false
			factor := 0.0
			for _, c := range append(slices.Clone(cons), typed...) {
				if c.ForName != k.Name {
					continue
				}
				if horizontal && c.Type != "w" {
					continue
				}
				if horizontal && c.Type == "w" {
					factor = c.Factor
				}
				if vertical && c.Type != "h" {
					continue
				}
				if vertical && c.Type == "h" {
					factor = c.Factor
				}
				if !shrink[c.RefForName] {
					continue
				}
				count += c.Factor
				deps[k.Name] = true
				depFactor[k.Name] = c.Factor
				isDep = true
				break
			}
			if !isDep && k.Group {
				scale := false
				if horizontal {
					v, ok := props.get(k.Name, "w")
					scale = ok && v > 0
				}
				if !scale && vertical {
					v, ok := props.get(k.Name, "h")
					scale = ok && v > 0
				}
				if scale && len(k.Kids) == 0 {
					count += factor
					deps[k.Name] = true
				}
			}
		}
		for n := range deps {
			shrink[n] = true
		}
		spaceW, spaceH = 0, 0
		if horizontal {
			// Only a rule that shrinks a width shares the row (21.4.2.24).
			ruled := map[string]bool{}
			_, own := e.own(a.Node, s.pt)
			for _, r := range own {
				if r.Type == "w" && r.ForName != "" && r.Value == 0 {
					ruled[r.ForName] = true
				}
			}
			fitted = shrinkToFit(s, props, ruled, depFactor)
		}
	} else {
		// A spacer keeps its room when a font size or a constraint states
		// its length along the layout, a negative one included: Office
		// overlaps the kids it parts.
		// Such a spacer takes its length, not a share of the layout; sp,
		// space and sibTrans space the kids as spaceW and spaceH say.
		spacing := map[string]bool{"sp": true, "space": true, "sibTrans": true}
		keep := maps.Clone(fl.spacers)
		stated := map[string]bool{}
		for _, k := range s.Kids {
			if !k.Group || len(k.Kids) > 0 || fl.spacers[k.Name] {
				continue
			}
			if spacing[k.Name] {
				// A spacer node of the name that spaces the kids stands in
				// the line itself: it takes its length once, where it stands,
				// and no gap opens between the other kids.
				if v, ok := props.get(k.Name, along); ok && k.Name == spaceFrom {
					props.set(k.Name, along, v)
					keep[k.Name], stated[k.Name] = true, true
					if horizontal {
						spaceW = 0
					} else {
						spaceH = 0
					}
				}
				continue
			}
			v, ok := spacerLength(cons, props, k.Name, along)
			if !ok {
				v, ok = e.desLength(cons, k.Name, along)
			}
			if !ok && resolved[k.Name] {
				v, ok = props.get(k.Name, along)
			}
			if ok {
				props.set(k.Name, along, v)
				keep[k.Name], stated[k.Name] = true, true
			}
		}
		s.Kids = dropEmptyGroupsBut(s.Kids, keep)
		count = 0
		for _, k := range s.Kids {
			if stated[k.Name] {
				v, _ := props.get(k.Name, along)
				spacerRoom += v
				continue
			}
			count++
		}
		count = max(count, 1)
	}
	cw, ch := s.W, s.H
	if horizontal {
		cw = trunc(float64(cw-spacerRoom) / count)
	} else if vertical {
		ch = trunc(float64(ch-spacerRoom) / count)
	}
	var x, y int64
	if incX == -1 {
		x = s.W - cw
	}
	if incY == -1 {
		y = s.H - ch
	}
	sizeOf := func(k *DiagramShape) (int64, int64) {
		w, h := cw, ch
		if v, ok := props.get(k.Name, "w"); ok {
			w = v
		}
		if v, ok := props.get(k.Name, "h"); ok {
			h = v
		}
		return w, h
	}
	var totW, totH int64
	for _, k := range s.Kids {
		w, h := sizeOf(k)
		totW += w
		totH += h
	}
	totW = trunc(float64(totW) + float64((count-1)*float64(spaceW)))
	totH = trunc(float64(totH) + float64((count-1)*float64(spaceH)))
	scaleW, scaleH := 1.0, 1.0
	if incX != 0 && totW > s.W {
		scaleW = float64(s.W) / float64(totW)
	}
	if incY != 0 && totH > s.H {
		scaleH = float64(s.H) / float64(totH)
	}
	spaceW = trunc(float64(spaceW) * scaleW)
	spaceH = trunc(float64(spaceH) * scaleH)
	// The set of kids sits along the direction where the definition's
	// horzAlign or vertAlign puts it, when it states one (21.4.2.3 alg lin).
	if horizontal {
		x += incX * alignOffset(param(a, "horzAlign", ""), s.W-trunc(float64(totW)*scaleW))
	} else if vertical {
		y += incY * alignOffset(param(a, "vertAlign", ""), s.H-trunc(float64(totH)*scaleH))
	}
	if fitted != nil {
		scaleW = 1
	}
	for _, k := range s.Kids {
		w, h := sizeOf(k)
		if v, ok := fitted[k]; ok {
			w = v
		}
		if (len(shrink) == 0 || shrink[k.Name]) && fitted == nil {
			w = trunc(float64(w) * scaleW)
			h = trunc(float64(h) * scaleH)
		} else if len(shrink) == 0 || shrink[k.Name] {
			h = trunc(float64(h) * scaleH)
		}
		if !k.Group {
			w, h = e.ownRatio(k, props, ratios[k.Name], w, h, s, horizontal)
		}
		w, h = e.ownBound(k, w, h)
		k.W, k.H = w, h
		// Each kid sits across the direction where nodeVertAlign or
		// nodeHorzAlign puts it, in the middle by default.
		if incX != 0 {
			y = crossOffset(param(a, "nodeVertAlign", "mid"), s.H-h)
		}
		if incY != 0 {
			x = crossOffset(param(a, "nodeHorzAlign", "ctr"), s.W-w)
		}
		x, y = max(x, 0), max(y, 0)
		k.X, k.Y = x, y
		x += incX * (w + spaceW)
		y += incY * (h + spaceH)
		if k.sub == "conn" {
			k.Rot = connAngle * perDegree
		}
	}
	if a.Node != nil && a.Node.ChildOrder == "t" {
		for i, j := 0, len(s.Kids)-1; i < j; i, j = i+1, j-1 {
			s.Kids[i], s.Kids[j] = s.Kids[j], s.Kids[i]
		}
	}
}

// compositeExtent returns the length along a line of a composite kid
// whose own constraints size and place its kids without reference to its
// own box (lengths in millimetres, user-defined variables): the far edge
// of those kids, which Office lays the line out with in place of the
// length the line's constraints give the composite (21.4.2.1 lin,
// composite). false for any other kid.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O12_templates/HorizLabHierChart_TP10220218's
//     bgShapesFlow gives each lane composite the whole frame's width;
//     Office prints the lanes 1.2 userA wide (the composite's bgRect) and
//     28.1 points apart (its spacer's hSp), 199.4 points from lane to lane.
func (e *engine) compositeExtent(k *DiagramShape, cons []DiagramConstraint, horizontal bool) (int64, bool) {
	if !k.Group || k.atom == nil || len(k.Kids) == 0 {
		return 0, false
	}
	var alg *DiagramAtom
	for _, a := range k.atom.Kids {
		if a.Kind == AtomAlg && a.Alg == "composite" {
			alg = a
		}
	}
	if alg == nil || alg.Ratio == 1 {
		return 0, false
	}
	own, _ := e.own(k.atom, k.pt)
	kc := slices.Clone(cons)
	for _, c := range own {
		kc = parseConstraint(c, kc)
	}
	w, h := k.W, k.H
	defer func() { k.W, k.H = w, h }()
	var far [2]float64
	for i, side := range [2]int64{1 << 20, 1 << 22} {
		k.W, k.H = side, side
		run := &compositeRun{e: e, a: alg, s: k, cons: kc, keys: map[string]bool{}, scale: 1}
		run.lay(false)
		far[i] = run.right
		if !horizontal {
			far[i] = run.bottom
		}
	}
	if far[0] <= 0 || far[0] != far[1] {
		return 0, false
	}
	return trunc(far[0]), true
}

// byPointType returns each width or height constraint of cons that a
// layout node states for its children by point type alone (21.4.2.6
// constr ptType: "for ch ptType sibTrans") stated again for the name of
// each kid of that type: the kid takes the length unless a constraint
// names it, and it spaces nothing else.
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-accent-process's process3 sizes its
//     transition 0.3333 of a composite wide by point type: Office prints
//     two composites of 205.6 points and the transition between them in
//     the 480-point frame (2.3333 composites).
//   - openxmlsdk/pptx: O12_templates/CompanyMtg_TP10167121's venn3 sizes
//     its five nodes by point type, as wide as the row and as tall as
//     wide, spaced -0.2 of a node: Office prints five circles 145.4
//     points wide, 116.6 apart; the walk had dropped those constraints
//     and stacked the five in one place.
func (e *engine) byPointType(cons []DiagramConstraint, s *DiagramShape) []DiagramConstraint {
	var out []DiagramConstraint
	for _, c := range cons {
		if c.ForName != "" || c.For != "ch" || (c.Type != "w" && c.Type != "h") || c.PtType == "" || c.PtType == "all" || c.PtType == "none" {
			continue
		}
		seen := map[string]bool{}
		for _, k := range s.Kids {
			if seen[k.Name] || e.pointType(k) != c.PtType {
				continue
			}
			seen[k.Name] = true
			n := c
			n.ForName = k.Name
			out = append(out, n)
		}
	}
	return out
}

// pointType returns the type of the data point a kid presents (21.4.7.51
// ST_PtType): its transition type, else node.
func (e *engine) pointType(k *DiagramShape) string {
	if k.pt != nil {
		if dp := e.d.byID[k.pt.PresAssocID]; dp != nil && (dp.Type == "sibTrans" || dp.Type == "parTrans") {
			return dp.Type
		}
	}
	return "node"
}

// spacerLength returns the length along a linear layout that the
// layout's constraint for its children gives a spacer: its factor of the layout's side, or of the
// length of the kid its refForName names when this layout has resolved
// it (21.4.2.6 constr refFor ch, refForName); false for any other.
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-chevron's chevron1 parts its chevrons by
//     parTxOnlySpace, -0.1 of a chevron's width: Office prints three
//     chevrons 171.4 points wide and 154.1 apart, 2.8 widths filling the
//     480-point frame; smartart-maxdepth's two 252.7 wide, 227.3 apart.
func spacerLength(cons []DiagramConstraint, props layoutProps, name, along string) (int64, bool) {
	for _, c := range cons {
		if c.For != "ch" || c.ForName != name || c.Type != along || !setsLength(c) || c.RefType != along || !numeric.Finite(c.Factor) {
			continue
		}
		if c.RefForName == "" {
			return props.get(name, along)
		}
		if v, ok := props.get(c.RefForName, along); ok {
			return trunc(float64(float64(v) * c.Factor)), true
		}
		return 0, false
	}
	return 0, false
}

// ownRatio returns a linear kid's width and height once its own layout
// node's constraint, or one typed of the layout's for its point type,
// sets its length across the layout from its length along it (21.4.2.6
// constr for self: a chevron's h refType w fact 0.4; venn3's h for ch
// ptType node refType w refFor ch refPtType node), unless the layout's
// constraints set that length by the kid's name; the length is cut to the
// layout's box.
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-chevron's chevron1 chevrons, h refType w
//     fact 0.4, print 171.4 by 69.1 points in Office's page, in the middle
//     of the 320-point frame; smartart-maxdepth's two print 252.7 by 101.5.
func (e *engine) ownRatio(k *DiagramShape, props layoutProps, typed []DiagramConstraint, w, h int64, s *DiagramShape, horizontal bool) (int64, int64) {
	from, to := "w", "h"
	if !horizontal {
		from, to = "h", "w"
	}
	if _, ok := props.get(k.Name, to); ok {
		return w, h
	}
	own, _ := e.own(k.atom, k.pt)
	for _, c := range append(slices.Clone(typed), own...) {
		self := c.For == "self" || c.For == "none" || c.For == "" || ((c.For == "ch" || c.For == "des") && c.ForName == k.Name)
		if !self || (c.ForName != "" && c.ForName != k.Name) || c.Type != to || c.RefType != from || (c.RefForName != "" && c.RefForName != k.Name) || !setsLength(c) || !numeric.Finite(c.Factor) {
			continue
		}
		if horizontal {
			return w, min(trunc(float64(float64(w)*c.Factor)), s.H)
		}
		return min(trunc(float64(float64(h)*c.Factor)), s.W), h
	}
	return w, h
}

// siblingLength returns the length a linear layout's width or height
// constraint gives a kid by reference to another layout node it has
// already sized (21.4.2.6 constr refFor ch or des, refForName): that
// node's length times the factor. false when the constraint names no other
// node or the layout has not sized it.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_'s
//     hProcess7 sizes each transition's vProcSp as wide as its
//     simulatedConn, 0.15 of a composite: Office's page shows the
//     transition triangles a fraction of a tile wide near the tiles' foot,
//     not as wide as the row.
func siblingLength(c DiagramConstraint, props layoutProps, s *DiagramShape) (int64, bool) {
	if (c.Type != "w" && c.Type != "h") || c.RefForName == "" || c.RefForName == c.ForName || (c.RefFor != "ch" && c.RefFor != "des") || !numeric.Finite(c.Factor) {
		return 0, false
	}
	if c.RefType != "w" && c.RefType != "h" {
		return 0, false
	}
	var v int64
	ok := false
	if c.For == "des" && c.RefFor == "ch" {
		// A node above set the length for its descendants by one of its
		// own children, laid out by then beside this layout or above it.
		v, ok = laidOutLength(s, c.RefForName, c.RefType)
	}
	if !ok {
		v, ok = props.get(c.RefForName, c.RefType)
	}
	if !ok {
		return 0, false
	}
	return trunc(float64(float64(v) * c.Factor)), true
}

// laidOutLength returns the width or height of the shape of a name laid
// out beside s or beside one of the shapes above it, the nearest first.
func laidOutLength(s *DiagramShape, name, typ string) (int64, bool) {
	for p, depth := s.parent, 0; p != nil && depth < maxDiagramDepth; p, depth = p.parent, depth+1 {
		for _, k := range p.Kids {
			if k.Name != name || k.W <= 0 || k.H <= 0 {
				continue
			}
			if typ == "w" {
				return k.W, true
			}
			return k.H, true
		}
	}
	return 0, false
}

// ownBound returns a linear kid's width and height held to the bounds its
// own layout node states between them (21.4.2.6 constr for self, op lte or
// gte: a composite's h refType w lte 1.2): the length across the box is cut
// to its factor of the other.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_'s
//     hProcess7 composites are as tall as the row, 320 points, and at most
//     1.2 times as tall as wide: Office's page shows tiles about as tall as
//     wide, not strips the frame's height.
func (e *engine) ownBound(k *DiagramShape, w, h int64) (int64, int64) {
	if k.atom == nil {
		return w, h
	}
	own, _ := e.own(k.atom, k.pt)
	for _, c := range own {
		if c.ForName != "" || c.RefForName != "" || (c.For != "" && c.For != "self" && c.For != "none") || (c.Op != "lte" && c.Op != "gte") || !numeric.Finite(c.Factor) {
			continue
		}
		switch {
		case c.Type == "h" && c.RefType == "w":
			b := trunc(float64(float64(w) * c.Factor))
			if c.Op == "lte" && h > b || c.Op == "gte" && h < b {
				h = b
			}
		case c.Type == "w" && c.RefType == "h":
			b := trunc(float64(float64(h) * c.Factor))
			if c.Op == "lte" && w > b || c.Op == "gte" && w < b {
				w = b
			}
		}
	}
	return w, h
}

// holdToBound holds the length an lte or gte constraint names to the bound it
// gives, when both are known.
func holdToBound(c DiagramConstraint, props layoutProps) {
	b := layoutProps{c.ForName: maps.Clone(props[c.ForName])}
	if c.RefForName != c.ForName {
		b[c.RefForName] = props[c.RefForName]
	}
	applyConstraint(c, b)
	v, okB := b.get(c.ForName, c.Type)
	cur, okC := props.get(c.ForName, c.Type)
	if okB && okC && (c.Op == "lte" && cur > v || c.Op == "gte" && cur < v) {
		props.set(c.ForName, c.Type, v)
	}
}

// shrinkToFit returns the widths a row gives the kids its rules shrink
// (21.4.2.24 rule type w, val 0) when they do not fit and it holds kids of
// a stated width or kids the user widened (prSet custScaleX), nil
// otherwise: the kids that shrink share what the stated widths leave of
// the row, each in proportion to its own scale, and a kid whose width is a
// factor of a shrinking kid's takes that factor of the share.
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-linear-rule's hProcess3 states padding1
//     at 0.08 of the row, padding2 at userP (a quarter of the dummy's
//     height, at most 0.4 of the width), the spaces at 0.2 of a column,
//     and its third column's text is widened 1.42454 times: Office's
//     columns stand 145.02 points apart in the 563.2-point row, which the
//     share gives (1.2 x (0.92 x 563.2 - 56.3) / 3.82454 = 144.9); probe,
//     pptx: hprocess3-narrow and hprocess3-wide, 400 and 920 points wide,
//     103.0 and 243.4 points apart, given alike (102.9, 243.1).
func shrinkToFit(s *DiagramShape, props layoutProps, ruled map[string]bool, depFactor map[string]float64) map[*DiagramShape]int64 {
	var fixed, total, natural float64
	stated, scaled := false, false
	for _, k := range s.Kids {
		switch {
		case depFactor[k.Name] != 0:
			total += depFactor[k.Name]
		case ruled[k.Name]:
			f := customScale(k, 0)
			scaled = scaled || f != 1
			total += f
			v, ok := props.get(k.Name, "w")
			if !ok {
				return nil
			}
			natural += float64(float64(v) * f)
		default:
			v, ok := props.get(k.Name, "w")
			if !ok {
				return nil
			}
			fixed += float64(v)
			stated = stated || v != 0
		}
	}
	room := float64(s.W) - fixed
	// The rule shrinks the row to fit, and never widens it.
	if (!stated && !scaled) || !(total > 0) || !(room > 0) || natural <= room {
		return nil
	}
	share := room / total
	out := map[*DiagramShape]int64{}
	for _, k := range s.Kids {
		switch {
		case depFactor[k.Name] != 0:
			out[k] = trunc(float64(share * depFactor[k.Name]))
		case ruled[k.Name]:
			out[k] = trunc(float64(share * customScale(k, 0)))
		}
	}
	return out
}

// customSize stretches a composite's kid about its centre by the size the
// user gave its point (21.4.3.7 prSet custScaleX, custScaleY), once the
// composite has placed it: the kids whose edges refer to it keep the
// places its unstretched box gives them.
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-composite-infer-right's vList4 picture
//     placeholder, custScaleX 70846 on a box 0.2 of a 612-point row wide
//     (122.4), prints 88.5 points wide in Office's page (its outline from
//     115.5 to 204), the text beside it where the unstretched box puts it.
func customSize(k *DiagramShape) {
	if k.pt == nil {
		return
	}
	if f := k.pt.ScaleX; f > 0 && f != 1 {
		w := trunc(float64(float64(k.W) * f))
		k.X -= (w - k.W) / 2
		k.W = w
	}
	if f := k.pt.ScaleY; f > 0 && f != 1 {
		h := trunc(float64(float64(k.H) * f))
		k.Y -= (h - k.H) / 2
		k.H = h
	}
}

// customScale returns the factor the user widened a shape by, or the
// widest a shape it holds was widened by (prSet custScaleX), 1 for none.
func customScale(s *DiagramShape, depth int) float64 {
	if s.pt != nil && s.pt.ScaleX > 0 {
		return s.pt.ScaleX
	}
	f := 1.0
	if depth >= maxDiagramDepth {
		return f
	}
	for _, k := range s.Kids {
		if v := customScale(k, depth+1); v > f {
			f = v
		}
	}
	return f
}

// setsLength reports a width or height constraint of a linear layout that
// states a length: an equality of no value (21.4.7.10 ST_BoolOperator equ)
// only ties the lengths others set, and an lte or gte one bounds a length
// without setting it.
func setsLength(c DiagramConstraint) bool {
	switch c.Op {
	case "lte", "gte":
		return false
	case "equ":
		return c.HasValue || c.RefType != "none"
	}
	return true
}

// fontKey names the size a font size constraint type starts a layout node
// at.
func fontKey(typ, name string) string { return typ + "\x00" + name }

// fontStart returns the size, in points, the constraints of cons start the
// font size typ of the layout node name at, bounded by the room earlier
// linear layouts left it; 0 for none.
func (e *engine) fontStart(cons []DiagramConstraint, typ, name string) float64 {
	for _, f := range cons {
		if f.Type == typ && f.ForName == name && f.HasValue && f.RefType == "none" && f.Value > 0 {
			v := min(f.Value, maxDiagramFontSize)
			if c, ok := e.fontCaps[fontKey(typ, name)]; ok {
				v = min(v, c)
			}
			return v
		}
	}
	return 0
}

// fontLength returns the length, in EMU, a width or height constraint that
// refers to a font size gives (refType primFontSz or secFontSz): its factor
// of that size read in millimetres, and the size's key; false for another
// constraint or a size no constraint starts.
func (e *engine) fontLength(c DiagramConstraint, cons []DiagramConstraint) (float64, string, bool) {
	if c.RefType != primFontSz && c.RefType != secFontSz {
		return 0, "", false
	}
	start := e.fontStart(cons, c.RefType, c.RefForName)
	if start <= 0 {
		return 0, "", false
	}
	key := fontKey(c.RefType, c.RefForName)
	if old, ok := e.fontUsed[key]; !ok || start < old {
		e.fontUsed[key] = start
	}
	return float64(float64(c.Factor*start) * 36000), key, true
}

// startLength returns the length a width or height constraint that refers
// to a font size gives at the size it starts at, as [engine.fontLength]
// does, without sizing the shape again at the size its text settles at.
func (e *engine) startLength(c DiagramConstraint, cons []DiagramConstraint) (float64, bool) {
	if c.RefType != primFontSz && c.RefType != secFontSz {
		return 0, false
	}
	start := e.fontStart(cons, c.RefType, c.RefForName)
	if start <= 0 {
		return 0, false
	}
	return float64(float64(c.Factor*start) * 36000), true
}

// fontLayout is what the font-sized lengths of a linear layout are: the
// kids whose length along the direction comes from a font size, which keep
// their room even when they draw nothing, and the lengths of the kids that
// grow without limit (val INF), the largest font-sized length of a layout
// node they hold.
type fontLayout struct {
	spacers   map[string]bool
	unbounded map[string]float64
}

// fontLengths bounds the font sizes the kids of a linear layout are sized
// from by the room the layout has, and returns their lengths. PowerPoint
// sizes the shapes from the font and the font from the shapes: a font size
// whose shapes along the direction, with the fixed lengths beside them,
// pass the layout's length falls by the share that makes them fit, and so
// does one whose shape across the direction passes the layout's width. The
// standard is silent on the unit; a font size reads as that many
// millimetres, as the evidence below measures.
//
// # Corpus evidence
//
//   - libreoffice/pptx: smartart-linear-rule's hProcess3 background arrow,
//     twice the primary font size tall, fills its 286-point layout, and
//     PowerPoint's reference prints the text at 50.5 points: 2 x 50.5 mm
//     is 286 points; its text sits where the column's spacers of half the
//     size put it, 0.5 x 50.5 mm under the column's top.
//   - libreoffice/pptx: smartart-linear-rule-vert's list1 items (0.82,
//     -0.41 and 0.7 of the size) repeat every 117.7 points in the
//     reference's 356-point frame: three items of 1.11 mm a point of size
//     fill it at 37.75 points, 118.8 points an item.
func (e *engine) fontLengths(s *DiagramShape, cons []DiagramConstraint, along, across string) fontLayout {
	out := fontLayout{spacers: map[string]bool{}, unbounded: map[string]float64{}}
	alongRoom, acrossRoom := s.W, s.H
	if along == "h" {
		alongRoom, acrossRoom = s.H, s.W
	}
	kids := map[string]*DiagramShape{}
	for _, k := range s.Kids {
		kids[k.Name] = k
	}
	// The unbounded kids take the largest font-sized length of a layout
	// node under them.
	for _, c := range cons {
		k, ok := kids[c.ForName]
		if !ok || !c.Unbounded || c.Type != along {
			continue
		}
		under := map[string]bool{}
		nodeNames(k.atom, under, 0)
		for _, f := range cons {
			if f.Type != along || !under[f.ForName] || !setsLength(f) {
				continue
			}
			if v, _, ok := e.fontLength(f, cons); ok {
				out.unbounded[k.Name] = max(out.unbounded[k.Name], v)
			}
		}
	}
	scale := 1.0
	keys := map[string]bool{}
	alongLen := map[string]float64{}
	fontAlong := map[string]bool{}
	for _, c := range cons {
		k, ok := kids[c.ForName]
		if !ok || !setsLength(c) {
			continue
		}
		v, key, font := e.fontLength(c, cons)
		if !font {
			if c.Type == along {
				alongLen[k.Name] = float64(alongRoom) * c.Factor
				if c.Unbounded {
					if u, ok := out.unbounded[k.Name]; ok {
						alongLen[k.Name], fontAlong[k.Name] = u, true
					}
				}
			}
			continue
		}
		keys[key] = true
		if c.Type == across && v > float64(acrossRoom) {
			scale = min(scale, float64(acrossRoom)/v)
		}
		if c.Type == along {
			alongLen[k.Name], fontAlong[k.Name] = v, true
			out.spacers[k.Name] = true
		}
	}
	if len(keys) == 0 {
		return out
	}
	var fixed, font float64
	all := true
	for _, k := range s.Kids {
		v, ok := alongLen[k.Name]
		if !ok {
			all = false
			break
		}
		if fontAlong[k.Name] {
			font += v
		} else {
			fixed += v
		}
	}
	if all && font > 0 && fixed+font > float64(alongRoom) && float64(alongRoom) > fixed {
		scale = min(scale, (float64(alongRoom)-fixed)/font)
	}
	if scale < 1 {
		for _, key := range sortedKeys(keys) {
			e.capFont(key, cons, scale)
		}
		for n, v := range out.unbounded {
			out.unbounded[n] = float64(v * scale)
		}
	}
	return out
}

// capFont bounds the size a font size constraint starts a layout node at
// by the share f of its present start that the shapes sized from it leave
// room for, in whole points: every size PowerPoint saves in its drawings
// is a whole point (see [engine.sizeText]), and the size search starts
// from this bound. The bound never rises and never falls under
// minDiagramFontSize.
func (e *engine) capFont(key string, cons []DiagramConstraint, f float64) {
	typ, name, _ := strings.Cut(key, "\x00")
	v := e.fontStart(cons, typ, name)
	if v <= 0 {
		return
	}
	c := max(math.Floor(float64(v*f)), minDiagramFontSize)
	if old, ok := e.fontCaps[key]; ok {
		c = min(c, old)
	}
	e.fontCaps[key] = c
}

// nodeNames adds the names of the layout nodes under a, at most
// maxDiagramDepth levels down.
func nodeNames(a *DiagramAtom, out map[string]bool, depth int) {
	if a == nil || depth >= maxDiagramDepth {
		return
	}
	for _, k := range a.Kids {
		if k.Kind == AtomLayoutNode {
			out[k.Name] = true
		}
		nodeNames(k, out, depth+1)
	}
}

// lengthOf returns the length a width or height constraint of a linear
// layout gives, in EMU: its factor of the font size it refers to, read in
// millimetres (see [engine.fontLengths]); the font-sized length of a layout
// node it holds for an unbounded one; else its factor of the side.
func (e *engine) lengthOf(c DiagramConstraint, cons []DiagramConstraint, fl fontLayout, side int64) int64 {
	if v, _, ok := e.fontLength(c, cons); ok {
		return trunc(v)
	}
	if v, ok := fl.unbounded[c.ForName]; ok && c.Unbounded {
		return trunc(v)
	}
	return trunc(float64(side) * c.Factor)
}

// alignOffset returns how far a set of kids that leaves room of a linear
// layout's length moves along the direction, for its horzAlign or
// vertAlign (21.4.7.49 ST_ParameterId): half the room for mid or ctr, all
// of it for b or r, none for t, l or no parameter.
func alignOffset(align string, room int64) int64 {
	if room <= 0 {
		return 0
	}
	switch align {
	case "mid", "ctr":
		return room / 2
	case "b", "r":
		return room
	}
	return 0
}

// crossOffset returns where a kid that leaves room across a linear
// layout's direction sits, for its nodeVertAlign or nodeHorzAlign: at the
// start for t or l, at the end for b or r, in the middle otherwise.
func crossOffset(align string, room int64) int64 {
	switch align {
	case "t", "l":
		return 0
	case "b", "r":
		return room
	}
	return room / 2
}

// dropEmptyGroupsBut returns kids without its group shapes that hold none,
// those keep names aside: their length still spaces the layout.
func dropEmptyGroupsBut(kids []*DiagramShape, keep map[string]bool) []*DiagramShape {
	out := kids[:0]
	for _, k := range kids {
		if k.Group && len(k.Kids) == 0 && !keep[k.Name] {
			continue
		}
		out = append(out, k)
	}
	return out
}

// pyraLevel is what a pyra algorithm hands the composite of one level:
// the name of the layout node that draws the level (pyraLvlNode), the
// inset of the level's top corners from its bottom ones, and its turn.
type pyraLevel struct {
	name  string
	inset int64
	rot   int64
}

// pyramid lays the kids out as the levels of one triangle that fills the
// box (21.4.2.1 pyra; 21.4.7.49 pyraLvlNode, linDir): n levels H/n tall,
// the first at the top, each as wide as the triangle at its foot, so a
// trapezoid whose top corners stand W/(2n) in from its bottom ones
// continues the slopes of the level above; the top level is a triangle.
// Under linDir fromT the triangle stands on its apex: the levels turn
// half a turn, the widest at the top. The composite of each level gives
// its pyraLvlNode kid the level's whole box, whatever its own constraints
// say (see [compositeRun.lay]).
//
// Accent text beside the levels (pyraAcctPos, pyraAcctRatio,
// pyraAcctBkgdNode, pyraAcctTxNode) is not laid out by this rule: the
// accent nodes keep the boxes their composite's constraints give.
//
// # Corpus evidence
//
//   - probe, pptx: pyramid1 with two, three and four levels in a 640 by
//     426.7 point frame: Office prints one triangle, apex at the frame's top
//     centre, base the frame's width along its bottom, the levels split at
//     H/n (270.3; 198.9 and 341.1; 163.3, 270.0 and 376.7 from the page
//     top, the frame at 56.7), the first data point at the top.
//   - libreoffice/pptx: sd/smartart-pyramid-1child's one level prints as a
//     triangle filling the same frame (base 162 to 798, apex at 480, 58).
func pyramid(a *DiagramAtom, s *DiagramShape) {
	if len(s.Kids) == 0 || s.W <= 0 || s.H <= 0 {
		return
	}
	n := int64(len(s.Kids))
	name := param(a, "pyraLvlNode", "")
	inverted := param(a, "linDir", "fromB") == "fromT"
	inset := s.W / (2 * n)
	for i, k := range s.Kids {
		row := int64(i)
		// The width at the level's foot: its own row counted from the apex.
		foot := row + 1
		if inverted {
			foot = n - row
		}
		w := trunc(float64(s.W) * float64(foot) / float64(n))
		y0 := trunc(float64(s.H) * float64(row) / float64(n))
		y1 := trunc(float64(s.H) * float64(row+1) / float64(n))
		k.X, k.Y, k.W, k.H = (s.W-w)/2, y0, w, y1-y0
		lv := &pyraLevel{name: name, inset: inset}
		if inverted {
			lv.rot = 180 * perDegree
		}
		k.level = lv
	}
}

// textAlg sets a text shape's text properties (21.4.2.1 tx): the margins
// the constraints give as a share of its width, the size of a run
// without one from a primFontSz constraint, the autofit unless the text
// was formatted by hand, the text's rotation against the shape's
// (autoTxRot, the turn of the layout shape's own rot counting with the
// algorithm's: upright text stays upright in a turned shape), the
// vertical anchor (txAnchorVert), the levels from the shallowest, the
// bullets from stBulletLvl and the alignment (parTxLTRAlign, else centred
// unless bulleted).
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/smartart-vertical-block-list's descendant text
//     sits in a round2SameRect of rot 90; PowerPoint prints its bullets
//     upright, one under the other.
//   - openxmlsdk/pptx: O12_templates/ListDiagram_TP10174331 (the same
//     vList5 layout) prints "Comments" upright beside each concept.
func (e *engine) textAlg(a *DiagramAtom, s *DiagramShape, cons []DiagramConstraint) {
	fontSize := 0.0
	for _, c := range cons {
		if c.RefType == "w" && c.ForName == "" {
			side := map[string]int{"lMarg": 0, "tMarg": 1, "rMarg": 2, "bMarg": 3}
			if i, ok := side[c.Type]; ok {
				// LibreOffice reads the factor in points as millimetres
				// of the width, then converts the width to 1/100 mm.
				mm := c.Factor * 25.4 / 72
				s.Insets[i] = trunc(float64(s.W)*mm/360) * 360
				s.Inset[i] = true
			}
		}
		if c.Type == "primFontSz" {
			fontSize = min(c.Value, maxDiagramFontSize)
		}
	}
	if len(s.Paragraphs) == 0 {
		return
	}
	s.text = true
	s.FontSize = fontSize
	s.Autofit = !e.customText(s)
	// The rotation of a cycle's kid grows with its stAng, which a
	// document sets: the turn is reduced by a remainder, not by steps.
	rot := s.Rot % (360 * perDegree)
	rot += trunc(math.Mod(s.DiagramRot, 360) * perDegree)
	rot %= 360 * perDegree
	if rot < 0 {
		rot += 360 * perDegree
	}
	switch param(a, "autoTxRot", "upr") {
	case "upr":
		n := 0
		switch {
		case rot >= 315*perDegree:
		case rot > 225*perDegree:
			n = -3
		case rot >= 135*perDegree:
			n = -2
		case rot > 45*perDegree:
			n = -1
		}
		s.TextRot = n * 90
	case "grav":
		if rot > 90*perDegree && rot < 270*perDegree {
			s.TextRot = -180
		}
	}
	start := intParam(a, "stBulletLvl", 2) - 1
	s.Anchor = textAnchor(a, start)
	base := s.Paragraphs[0].Level
	for _, p := range s.Paragraphs {
		base = min(base, p.Level)
	}
	bullets := false
	spacing := [2][2]int64{
		{spacingParam(a, "lnSpPar", 90), spacingParam(a, "lnSpAfParP", 35)},
		{spacingParam(a, "lnSpCh", 90), spacingParam(a, "lnSpAfChP", 15)},
	}
	for i := range s.Paragraphs {
		p := &s.Paragraphs[i]
		p.Level -= base
		sp := spacing[min(max(p.Level, 0), 1)]
		if p.PPr.Child(NSA, "lnSpc") == nil && p.Source.Child(NSA, "pPr").Child(NSA, "lnSpc") == nil {
			p.LineSpacing = sp[0]
		}
		if p.PPr.Child(NSA, "spcAft") == nil && p.Source.Child(NSA, "pPr").Child(NSA, "spcAft") == nil {
			p.SpaceAfter = sp[1]
		}
		if int64(p.Level) >= start {
			if _, ok := p.PPr.Attr("marL"); !ok {
				p.MarL, p.HasMarL = 285750*(int64(p.Level)-start+1), true
			}
			if _, ok := p.PPr.Attr("indent"); !ok {
				p.Indent, p.HasIndent = -285750, true
			}
			p.Bullet = true
			bullets = true
		}
	}
	if v, ok := a.Params["parTxLTRAlign"]; ok {
		for i := range s.Paragraphs {
			s.Paragraphs[i].Align = v
		}
	} else if !bullets {
		for i := range s.Paragraphs {
			s.Paragraphs[i].Align = "ctr"
		}
	}
}

// textAnchor returns the vertical anchor of a text algorithm's shape
// whose bullets start at level start, counted from 0 at its shallowest
// paragraph (21.4.7.49 ST_ParameterId txAnchorVert, 21.4.7.62
// ST_TextAnchorVertical): the parameter when the algorithm states it;
// else the top for text bulleted from its first level, every paragraph a
// bullet, and the middle for the rest.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/smartart-snake-rows (bList2) and
//     sd/smartart-cycle-matrix (cycle4), laid out from their layouts,
//     their tx algorithms of stBulletLvl 1 stating no txAnchorVert, print
//     each box's bullets from its top, where litho centred them.
func textAnchor(a *DiagramAtom, start int64) string {
	v, ok := a.Params["txAnchorVert"]
	if !ok && start <= 0 {
		return "t"
	}
	switch v {
	case "t":
		return "t"
	case "b":
		return "b"
	}
	return "ctr"
}

// maxSpacingPercent caps a spacing parameter of the text algorithm at
// the largest percentage a DrawingML spacing holds (20.1.10.44
// ST_TextSpacingPercentOrPercentString, 13200%).
const maxSpacingPercent = 13200

// spacingParam returns a line spacing parameter of the text algorithm
// (21.4.7.49 ST_ParameterId: lnSpPar "line spacing of the parent", lnSpCh
// "line spacing of the children", lnSpAfParP "line spacing after the
// parent", lnSpAfChP "line spacing after children"), a percentage of the
// font size, in thousandths of a per cent; def when absent, not a number
// or negative. The standard gives no default: the defaults are the
// spacings PowerPoint saves for a text algorithm that states none.
//
// # Corpus evidence
//
//   - libreoffice/pptx, poi/pptx: the 19 PowerPoint drawings of 12
//     layout definitions whose tx algorithms state no spacing save every
//     paragraph of their 98 laid out texts at a:lnSpc 90%, the parent
//     paragraphs with a:spcAft 35% and the child paragraphs (n862510_2,
//     bnc862510_5) with 15%; orgChart1 nodes whose text was formatted by
//     hand (n819614) keep their own.
func spacingParam(a *DiagramAtom, typ string, def float64) int64 {
	v := def
	if p, ok := a.Params[typ]; ok {
		if f := parseDouble(p, -1); f >= 0 {
			v = min(f, maxSpacingPercent)
		}
	}
	return int64(math.Round(v * 1000))
}

// customText reports a text shape whose first data point's text was
// formatted by hand (prSet custT). LibreOffice takes the shape's first
// presentation point in its map's order, by address; the earliest in the
// data model stands for it here.
func (e *engine) customText(s *DiagramShape) bool {
	p, ok := e.shpPres[s]
	if !ok {
		return false
	}
	for _, it := range e.d.presOf[p.ModelID] {
		if dp := e.d.byID[it.src]; dp != nil {
			return dp.CustomText
		}
	}
	return false
}
