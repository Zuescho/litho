package metafile

import "github.com/gotenberg/litho/pkg/internal/typeset"

// emitter collects a picture's fragments in device units, the fragments
// drawn under one clip gathered in the groups that clip them.
type emitter struct {
	frags []typeset.Fragment
	// clip is the clip of the open group, nil when fragments go to the top.
	clip *clip
	// open is the innermost group fragments under clip go to.
	open *typeset.Group
}

// add appends f under the clip c: fragments drawn one after the other
// under the same clip share its groups, at most two deep, a rectangle's
// and a path's. It returns the groups it opened.
func (e *emitter) add(f typeset.Fragment, c *clip) (groups int) {
	if c != e.clip {
		e.clip, e.open = c, nil
		if c != nil {
			var outer, inner *typeset.Group
			if c.rect != nil {
				outer = &typeset.Group{Transform: typeset.Identity, Clip: &typeset.Path{Ops: rectOps(*c.rect), Fill: &typeset.Fill{}}}
				inner = outer
				groups++
			}
			if c.path != nil {
				g := &typeset.Group{Transform: typeset.Identity, Clip: c.path}
				groups++
				if outer == nil {
					outer = g
				} else {
					outer.Content = append(outer.Content, g)
				}
				inner = g
			}
			e.frags = append(e.frags, outer)
			e.open = inner
		}
	}
	if e.open != nil {
		e.open.Content = append(e.open.Content, f)
		return groups
	}
	e.frags = append(e.frags, f)
	return groups
}
