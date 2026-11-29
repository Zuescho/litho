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
	for _, c := range cons {
		if !strings.HasPrefix(c.Type, "user") || c.For != "des" || c.ForName != "" {
			continue
		}
		if v, ok := e.desValue(cons, c, 0); ok {
			if out == nil {
				out = map[string]int64{}
			}
			out[c.Type] = v
		}
	}
	return out
}

// desValue returns the value of a constraint a layout node sets for its
// descendants: its factor of a length of the shape it names, or of
// another such constraint of the type it refers to.
func (e *engine) desValue(cons []DiagramConstraint, c DiagramConstraint, depth int) (int64, bool) {
	if depth >= maxUserChain || c.RefFor != "des" {
		return 0, false
	}
	switch c.RefType {
	case "w", "h":
		if c.RefForName == "" {
			return 0, false
		}
		var size [2]int64
		if s := findShape(e.root, c.RefForName, 0); s != nil {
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
	for i := len(cons) - 1; i >= 0; i-- {
		r := cons[i]
		if r.Type == c.RefType && r.For == "des" && r.ForName == "" && r.Op != "lte" && r.Op != "gte" {
			v, ok := e.desValue(cons, r, depth+1)
			if !ok {
				return 0, false
			}
			return trunc(float64(v) * c.Factor), true
		}
	}
	return 0, false
}

// desLength returns the length along a layout a constraint for the
// descendants gives a kid by name, as a factor of a shape it names (see
// [engine.desValue]).
func (e *engine) desLength(cons []DiagramConstraint, name, along string) (int64, bool) {
	for i := len(cons) - 1; i >= 0; i-- {
		c := cons[i]
		if c.For == "des" && c.ForName == name && c.Type == along && c.RefFor == "des" && c.RefForName != "" && setsLength(c) {
			return e.desValue(cons, c, 0)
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
