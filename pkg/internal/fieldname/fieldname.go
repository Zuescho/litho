package fieldname

import (
	"context"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Partials decodes the partial names (/T) of the fields one walk reads, each
// string object, and each partial name an indirect field states directly,
// once: fields that name one string object, or widgets that climb to one
// parent, would otherwise decode it again at every field.
type Partials struct {
	ctx   context.Context
	doc   *document.Document
	byObj map[int]string
}

// NewPartials returns the decoder of one walk of doc's field tree.
func NewPartials(ctx context.Context, doc *document.Document) *Partials {
	return &Partials{ctx: ctx, doc: doc, byObj: make(map[int]string)}
}

// Of returns the partial name field states, "" when it states none or one
// that decodes to nothing; obj is the object field was read from.
func (p *Partials) Of(obj ast.PdfObject, field ast.PdfDict) string {
	t, has := field["T"]
	if !has {
		return ""
	}
	// A string object and a field object never share a number.
	ref, isRef := t.(ast.PdfIndirectRef)
	if !isRef {
		ref, isRef = obj.(ast.PdfIndirectRef)
	}
	if isRef {
		if partial, done := p.byObj[ref.ObjectNum]; done {
			return partial
		}
	}
	partial := ""
	if s, err := document.ResolveString(p.ctx, p.doc, t); err == nil && s != "" {
		partial = document.DecodePdfString(s)
	}
	if isRef {
		p.byObj[ref.ObjectNum] = partial
	}
	return partial
}

// Targets are the fully qualified names a walk looks for, sorted and without
// duplicates.
type Targets []string

// NewTargets returns names as [Targets].
func NewTargets(names ...string) Targets {
	t := slices.Clone(names)
	slices.Sort(t)
	return slices.Compact(t)
}

// Cursor is where a field's fully qualified name stands against the targets:
// the targets it begins are those in [lo, hi), and while there is one, the
// name is n bytes long. Sorted targets that share a beginning are adjacent,
// so the range narrows as the name grows, and a field whose range is empty
// begins no target, nor does any field under it.
type Cursor struct {
	lo, hi, n int
}

// Len returns the length of the name at c while it begins a target; past
// that it no longer grows.
func (c Cursor) Len() int {
	return c.n
}

// Root returns the cursor of a field whose ancestors and itself carry no
// partial name: an empty name begins every target.
func (t Targets) Root() Cursor {
	return Cursor{hi: len(t)}
}

// Child returns the cursor of a field whose partial name is partial, under the
// field at c: its name is its parent's, then a period and partial when both
// are not empty (ISO 32000-1, 12.7.3.2).
func (t Targets) Child(c Cursor, partial string) Cursor {
	if partial == "" {
		return c
	}
	if c.n > 0 {
		c = t.narrow(c, '.')
	}
	for i := 0; i < len(partial) && c.lo < c.hi; i++ {
		if c.hi-c.lo == 1 {
			// One target left: the rest of partial is compared at once.
			rest := partial[i:]
			if !strings.HasPrefix(t[c.lo][c.n:], rest) {
				// The name is not empty, though it begins no target.
				return Cursor{lo: c.lo, hi: c.lo, n: c.n + 1}
			}
			return Cursor{lo: c.lo, hi: c.hi, n: c.n + len(rest)}
		}
		c = t.narrow(c, partial[i])
	}
	return c
}

// narrow returns c with the byte b added to the name.
func (t Targets) narrow(c Cursor, b byte) Cursor {
	if c.lo >= c.hi {
		return c
	}
	// Within [lo, hi) the targets share the name's n bytes: one no longer
	// sorts first, then the others by their byte at n.
	in := t[c.lo:c.hi]
	lo := sort.Search(len(in), func(i int) bool { return len(in[i]) > c.n && in[i][c.n] >= b })
	hi := sort.Search(len(in), func(i int) bool { return len(in[i]) > c.n && in[i][c.n] > b })
	return Cursor{lo: c.lo + lo, hi: c.lo + hi, n: c.n + 1}
}

// Equal reports whether the name at c is one of the targets.
func (t Targets) Equal(c Cursor) bool {
	return c.lo < c.hi && len(t[c.lo]) == c.n
}

// Below reports whether a field under the one at c can be named as a target:
// its name is empty, which any kid may extend, or begins a target that goes
// on with a period.
func (t Targets) Below(c Cursor) bool {
	if c.n == 0 {
		return true
	}
	d := t.narrow(c, '.')
	return d.lo < d.hi
}

// Match compares the places of fields' names with targets, the cursor of each
// place worked out once: places that share their ancestors, as the widgets of
// one field do, compare the ancestors' names with the targets once.
type Match struct {
	t  Targets
	at map[*Path]Cursor
}

// Match returns a comparison of places with t.
func (t Targets) Match() *Match {
	return &Match{t: t, at: make(map[*Path]Cursor)}
}

// Equal reports whether the fully qualified name at p is one of the targets.
func (m *Match) Equal(p *Path) bool {
	return m.t.Equal(m.cursor(p))
}

// cursor returns the cursor of the name at p.
func (m *Match) cursor(p *Path) Cursor {
	var todo []*Path
	c := m.t.Root()
	for q := p; q != nil; q = q.parent {
		if known, done := m.at[q]; done {
			c = known
			break
		}
		todo = append(todo, q)
	}
	for _, q := range slices.Backward(todo) {
		c = m.t.Child(c, q.partial)
		m.at[q] = c
	}
	return c
}

// Path is a field's place in the field tree: the partial names of the fields
// from the root down to it that carry one, from which its fully qualified
// name is built only when a result needs it. A field with no partial name
// shares its parent's place, nil at the root.
type Path struct {
	parent  *Path
	partial string
}

// Child returns the place of a field whose partial name is partial under p.
func (p *Path) Child(partial string) *Path {
	if partial == "" {
		return p
	}
	return &Path{parent: p, partial: partial}
}

// Size returns the length of the fully qualified name at p.
func (p *Path) Size() int {
	n := 0
	for q := p; q != nil; q = q.parent {
		if n > 0 {
			n++
		}
		n += len(q.partial)
	}
	return n
}

// Build returns the first limit bytes of the fully qualified name at p, all of
// it when limit is negative.
func (p *Path) Build(limit int) string {
	var parts []string
	for q := p; q != nil; q = q.parent {
		parts = append(parts, q.partial)
	}
	var b strings.Builder
	for i, part := range slices.Backward(parts) {
		if i < len(parts)-1 {
			b.WriteByte('.')
		}
		b.WriteString(part)
		if limit >= 0 && b.Len() > limit {
			return b.String()[:limit]
		}
	}
	return b.String()
}

// Shown returns the fully qualified name at p as a message quotes it
// ([warn.Shown]), building no more of it than the message shows.
func (p *Path) Shown() string {
	return warn.Shown(p.Build(warn.MaxShown + 1))
}

// Text counts the names a walk builds for its result against the bound the
// listing of the form keeps on the text it makes, [limits.MaxFormTextBytes].
type Text struct {
	left int64
}

// NewText returns the count of one walk of doc's field tree.
func NewText(doc *document.Document) *Text {
	return &Text{left: limits.MaxFormTextBytes(doc.Limits())}
}

// Name returns the fully qualified name at p, and false when it would pass
// what is left of the bound: the walk stops there, as the listing does.
func (f *Text) Name(p *Path) (string, bool) {
	n := int64(p.Size())
	if n > f.left {
		return "", false
	}
	f.left -= n
	return p.Build(-1), true
}

// Cut returns the first bytes of the fully qualified name at p that what is
// left of the bound holds, cut on a character boundary, and spends them.
func (f *Text) Cut(p *Path) string {
	n := min(p.Size(), intconv.Clamp(f.left))
	f.left -= int64(n)
	s := p.Build(n)
	for i := len(s) - 1; i >= 0 && i >= len(s)-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			if !utf8.FullRuneInString(s[i:]) {
				s = s[:i]
			}
			break
		}
	}
	return s
}
