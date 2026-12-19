package css

// Filter returns the style rules of s that keep accepts, with every other
// rule and at-rule of s, s itself when keep accepts them all. keep is
// given the style keys of a rule: for each of its selectors, the type
// selector alone ("p") or the class selector alone (".note"); nil for a
// rule with any other selector (p.note, div p, #id, p:first-child, ::before,
// a namespace prefix) or in an @media, @container or @scope rule.
func (s *Stylesheet) Filter(keep func(keys []string) bool) *Stylesheet {
	var kept []styleRule
	dropped := false
	for i, r := range s.rules {
		if keep(styleKeys(&r)) {
			if dropped {
				kept = append(kept, r)
			}
			continue
		}
		if !dropped {
			dropped = true
			kept = append(kept, s.rules[:i]...)
		}
	}
	if !dropped {
		return s
	}
	f := *s
	f.rules = kept
	return &f
}

// styleKeys returns the style keys of rule r, nil when it has none (see
// [Stylesheet.Filter]).
func styleKeys(r *styleRule) []string {
	if r.cond != nil || r.cont != nil || r.scope != nil || len(r.selectors) == 0 {
		return nil
	}
	keys := make([]string, 0, len(r.selectors))
	for _, sel := range r.selectors {
		if len(sel.parts) != 1 || sel.lead != 0 || sel.pseudoElement != "" {
			return nil
		}
		c := &sel.parts[0]
		if c.never || c.prefix != "" || c.anyNS || len(c.ids) > 0 || len(c.attrs) > 0 || len(c.pseudos) > 0 ||
			len(c.slotted) > 0 || len(c.partNames) > 0 {
			return nil
		}
		switch {
		case c.tag != "" && len(c.classes) == 0:
			keys = append(keys, c.tag)
		case c.tag == "" && len(c.classes) == 1:
			keys = append(keys, "."+c.classes[0])
		default:
			return nil
		}
	}
	return keys
}
