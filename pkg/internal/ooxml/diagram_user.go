package ooxml

import "strings"

// maxUserChain caps the constraints followed to resolve one user-defined
// variable. Anti-DoS guard, not spec-mandated: the definitions PowerPoint
// offers refer from a variable to a spacing and from it to a shape's
// length, two steps.
const maxUserChain = 4

// userVars returns the user-defined variables (21.4.7.21 ST_ConstraintType
// userA to userZ) that the constraints of the layout nodes above a node
// set for their descendants and that resolve, in EMU: a factor of a
// length of the first shape laid out under a name (refFor des,
// refForName), or of a spacing those constraints set the same way. A
// variable resolves against the shapes laid out so far, so a node that
// follows the one it measures reads that node's final length.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O12_templates/HorizLabHierChart_TP10220218's
//     hierarchy5 sets userA to the width of level1Shape and userB to sp,
//     0.4 of it; Office prints each lane 1.2 userA wide (171.4 points for
//     boxes 142.6 wide) and the lanes 28.1 apart, sp less 0.2 userA.
func (e *engine) userVars(cons []DiagramConstraint) map[string]int64 {
	var out map[string]int64
	r := desRefs{e: e, cons: cons}
	for _, c := range cons {
		if !strings.HasPrefix(c.Type, "user") || c.For != "des" || c.ForName != "" {
			continue
		}
		if v, ok := r.value(c, 0); ok {
			if out == nil {
				out = map[string]int64{}
			}
			out[c.Type] = v
		}
	}
	return out
}

// desRefs resolves the constraints a layout node sets for its
// descendants against each other and the shapes laid out so far. It finds
// the constraint a type refers to and the shape a name refers to once a
// resolution, so the constraints of one node cost their count and the
// shapes of the drawing, not their product. It lives for one resolution,
// during which the shapes laid out do not change.
type desRefs struct {
	e    *engine
	cons []DiagramConstraint
	// last maps a type to the index of the last constraint for the
	// descendants that sets it as a length; shapes a name to the first
	// drawn shape of it, nil for none. Both are filled on first use.
	last   map[string]int
	shapes map[string]*DiagramShape
}

// desValue returns the value of a constraint a layout node sets for its
// descendants: its factor of a length of the shape it names, or of
// another such constraint of the type it refers to.
func (e *engine) desValue(cons []DiagramConstraint, c DiagramConstraint) (int64, bool) {
	r := desRefs{e: e, cons: cons}
	return r.value(c, 0)
}

// value is [engine.desValue] at depth constraints down a chain.
func (r *desRefs) value(c DiagramConstraint, depth int) (int64, bool) {
	e := r.e
	if depth >= maxUserChain || c.RefFor != "des" {
		return 0, false
	}
	switch c.RefType {
	case "w", "h":
		if c.RefForName == "" {
			return 0, false
		}
		var size [2]int64
		if s := r.shape(c.RefForName); s != nil {
			size = [2]int64{s.W, s.H}
		} else if k, ok := e.known[c.RefForName]; ok {
			size = k
		} else {
			e.pending = e.known == nil
			return 0, false
		}
		v := size[0]
		if c.RefType == "h" {
			v = size[1]
		}
		return trunc(float64(v) * c.Factor), true
	case "none", "":
		return 0, false
	}
	if r.last == nil {
		r.last = map[string]int{}
		for i, d := range r.cons {
			if d.For == "des" && d.ForName == "" && d.Op != "lte" && d.Op != "gte" {
				r.last[d.Type] = i
			}
		}
	}
	i, ok := r.last[c.RefType]
	if !ok {
		return 0, false
	}
	v, ok := r.value(r.cons[i], depth+1)
	if !ok {
		return 0, false
	}
	return trunc(float64(v) * c.Factor), true
}

// shape returns the first drawn shape of a name, nil for none.
func (r *desRefs) shape(name string) *DiagramShape {
	if s, ok := r.shapes[name]; ok {
		return s
	}
	if r.shapes == nil {
		r.shapes = map[string]*DiagramShape{}
	}
	s := findShape(r.e.root, name, 0)
	r.shapes[name] = s
	return s
}

// desLength returns the length along a layout a constraint for the
// descendants gives a kid by name, as a factor of a shape it names (see
// [engine.desValue]).
func (e *engine) desLength(cons []DiagramConstraint, name, along string) (int64, bool) {
	for i := len(cons) - 1; i >= 0; i-- {
		c := cons[i]
		if c.For == "des" && c.ForName == name && c.Type == along && c.RefFor == "des" && c.RefForName != "" && setsLength(c) {
			return e.desValue(cons, c)
		}
	}
	return 0, false
}

// findShape returns the first drawn shape of a name under s, nil for
// none.
func findShape(s *DiagramShape, name string, depth int) *DiagramShape {
	if s == nil || depth >= maxDiagramDepth {
		return nil
	}
	for _, k := range s.Kids {
		if k.Name == name && !k.Group && k.W > 0 {
			return k
		}
		if f := findShape(k, name, depth+1); f != nil {
			return f
		}
	}
	return nil
}
