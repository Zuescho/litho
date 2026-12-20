package typeset

import (
	"context"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typography/embed"
)

// TakeContent removes from p the text runs, images and paths whose parent
// is elem or an element under it, and returns copies of them without a
// parent, in paint order, in page coordinates: a fragment taken from inside a group comes back inside a
// copy of the group, its transform, clip and opacity kept. The groups of p
// it takes from are replaced by copies, so a group the model shares is not
// changed. A nil elem takes nothing. It walks the whole page: a converter
// that moves the content of many elements of one page takes them with
// [SplitContent] and [DropContent], one walk each.
func TakeContent(p *Page, elem *StructElem) []Fragment {
	if elem == nil {
		return nil
	}
	under := map[*StructElem]bool{}
	stack := []*StructElem{elem}
	for len(stack) > 0 && len(under) < MaxStructElems {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e == nil || under[e] {
			continue
		}
		under[e] = true
		stack = append(stack, e.Kids...)
	}
	taken := SplitContent(p.Content, func(e *StructElem) *StructElem {
		if under[e] {
			return elem
		}
		return nil
	})[elem]
	p.Content = DropContent(p.Content, func(e *StructElem) bool { return under[e] })
	return taken
}

// SplitContent returns, for each element owner names for the parent of a
// text run, an image or a path of content, copies of those fragments
// without a parent, in paint order, in page coordinates: what
// [TakeContent] of that element takes, a fragment inside a group coming
// back inside a copy of the group. owner returns nil for a parent whose
// fragments stay. content is not changed. A converter calls it to move
// what the form controls of a page show into the [Field]s that draw them,
// and [DropContent] to remove it from the page, so a page of n controls
// costs two walks, not n.
func SplitContent(content []Fragment, owner func(*StructElem) *StructElem) map[*StructElem][]Fragment {
	out := map[*StructElem][]Fragment{}
	splitContent(content, owner, 0, out)
	return out
}

// splitContent adds to out the fragments of content each owner takes, at
// group depth depth.
func splitContent(content []Fragment, owner func(*StructElem) *StructElem, depth int, out map[*StructElem][]Fragment) {
	for _, f := range content {
		var parent *StructElem
		switch v := f.(type) {
		case *Text:
			parent = v.Parent
		case *Image:
			parent = v.Parent
		case *Path:
			parent = v.Parent
		case *Group:
			if v == nil || depth >= maxGroupDepth {
				continue
			}
			inner := map[*StructElem][]Fragment{}
			splitContent(v.Content, owner, depth+1, inner)
			// Each owner's copy of the group goes where the group is in
			// its fragments; the order the owners are visited in changes
			// no owner's fragments.
			for e, t := range inner {
				g := *v
				g.Content = t
				out[e] = append(out[e], &g)
			}
			continue
		}
		if parent == nil {
			continue
		}
		if e := owner(parent); e != nil {
			out[e] = append(out[e], unparented(f))
		}
	}
}

// DropContent returns content without the text runs, images and paths
// whose parent drop reports, the groups it drops from replaced by copies
// holding the rest, a group left empty dropped, so a group the model
// shares is not changed.
func DropContent(content []Fragment, drop func(*StructElem) bool) []Fragment {
	kept, _ := dropContent(content, drop, 0)
	return kept
}

// dropContent returns content without what drop reports, at group depth
// depth, and whether it dropped anything.
func dropContent(content []Fragment, drop func(*StructElem) bool, depth int) ([]Fragment, bool) {
	kept := content[:0:0]
	dropped := false
	for _, f := range content {
		var parent *StructElem
		switch v := f.(type) {
		case *Text:
			parent = v.Parent
		case *Image:
			parent = v.Parent
		case *Path:
			parent = v.Parent
		case *Group:
			if v == nil || depth >= maxGroupDepth {
				kept = append(kept, f)
				continue
			}
			k, d := dropContent(v.Content, drop, depth+1)
			if !d {
				kept = append(kept, f)
				continue
			}
			dropped = true
			if len(k) > 0 {
				g := *v
				g.Content = k
				kept = append(kept, &g)
			}
			continue
		}
		if parent != nil && drop(parent) {
			dropped = true
			continue
		}
		kept = append(kept, f)
	}
	return kept, dropped
}

// unparented returns a copy of f, a text run, an image or a path, with no
// parent: an appearance stream carries no marked content (see
// [docWriter.appearance]), and the copy keeps no element a pruned tree may
// drop.
func unparented(f Fragment) Fragment {
	switch v := f.(type) {
	case *Text:
		c := *v
		c.Parent = nil
		return &c
	case *Image:
		c := *v
		c.Parent = nil
		return &c
	case *Path:
		c := *v
		c.Parent = nil
		return &c
	}
	return f
}

// Measurer measures fragments with the metrics of their faces, loading each
// face's program once. A face whose program does not load measures
// nothing, and [Measurer.Err] reports it. It is used by one goroutine.
type Measurer struct {
	// ctx is the context the programs load under: a Measurer does not
	// outlive the call it was made for.
	ctx   context.Context
	fonts map[string]*embed.Font
	err   error
}

// NewMeasurer returns an empty Measurer that loads the programs of faces
// under ctx: once ctx is done, a face not loaded yet measures nothing.
func NewMeasurer(ctx context.Context) *Measurer {
	return &Measurer{ctx: ctx, fonts: map[string]*embed.Font{}}
}

// font returns the loaded program of face, nil when it does not load.
func (m *Measurer) font(face *Face) *embed.Font {
	if face == nil {
		return nil
	}
	if f, ok := m.fonts[face.Key]; ok {
		return f
	}
	f, err := embed.Load(m.ctx, face.Program)
	if err != nil {
		switch ctxErr := m.ctx.Err(); {
		case m.err != nil:
		case ctxErr != nil:
			// A program that did not load because ctx ended is no fault
			// of the face.
			m.err = ctxErr
		default:
			m.err = fmt.Errorf("%w: face %q: %w", ErrInvalidFont, face.Key, err)
		}
		f = nil
	}
	m.fonts[face.Key] = f
	return f
}

// Err returns the error of the first face whose program did not load,
// wrapping [ErrInvalidFont], or the context's error when it ended before
// the program loaded; nil while every face loads. [Write] refuses a face
// that does not load with the same error.
func (m *Measurer) Err() error {
	return m.err
}

// Glyph returns the glyph of face that draws r, false when the face lacks
// one or does not load.
func (m *Measurer) Glyph(face *Face, r rune) (uint16, bool) {
	f := m.font(face)
	if f == nil {
		return 0, false
	}
	return f.GID(r)
}

// Bounds returns the smallest rectangle that holds frags, in their
// coordinates, false for fragments that hold nothing it measures: a text
// run spans its glyphs' advances, from its face's ascent above the
// baseline to its descent below it; an image its rectangle; a path its
// points and control points, its stroke's half width added; a group what
// it holds under its transform.
func (m *Measurer) Bounds(frags []Fragment) (Rect, bool) {
	b := bounds{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
	m.add(&b, frags, Identity, 0)
	// point adds finite coordinates alone: an empty box keeps its infinite
	// start, x1 below x0.
	if b.x1 < b.x0 || b.y1 < b.y0 {
		return Rect{}, false
	}
	return Rect{X: b.x0, Y: b.y0, Width: b.x1 - b.x0, Height: b.y1 - b.y0}, true
}

// bounds is a growing bounding box.
type bounds struct{ x0, y0, x1, y1 float64 }

// point adds (x, y) under t.
func (b *bounds) point(t Matrix, x, y float64) {
	px, py := float64(t.A*x)+float64(t.C*y)+t.E, float64(t.B*x)+float64(t.D*y)+t.F
	if !numeric.Finite(px) || !numeric.Finite(py) {
		return
	}
	b.x0, b.x1 = math.Min(b.x0, px), math.Max(b.x1, px)
	b.y0, b.y1 = math.Min(b.y0, py), math.Max(b.y1, py)
}

// box adds the rectangle from (x0, y0) to (x1, y1) under t.
func (b *bounds) box(t Matrix, x0, y0, x1, y1 float64) {
	b.point(t, x0, y0)
	b.point(t, x1, y0)
	b.point(t, x0, y1)
	b.point(t, x1, y1)
}

func (m *Measurer) add(b *bounds, frags []Fragment, t Matrix, depth int) {
	for _, f := range frags {
		switch v := f.(type) {
		case *Text:
			m.text(b, v, t)
		case *Image:
			if v != nil {
				b.box(t, v.Rect.X, v.Rect.Y, v.Rect.X+v.Rect.Width, v.Rect.Y+v.Rect.Height)
			}
		case *Path:
			if v == nil {
				continue
			}
			half := 0.0
			if v.Stroke != nil {
				half = v.Stroke.Width / 2
			}
			for _, op := range v.Ops {
				n := 0
				switch op.Kind {
				case MoveTo, LineTo:
					n = 1
				case CurveTo:
					n = 3
				case ClosePath:
				}
				for _, p := range op.P[:n] {
					b.box(t, p.X-half, p.Y-half, p.X+half, p.Y+half)
				}
			}
		case *Group:
			if v == nil || depth >= maxGroupDepth {
				continue
			}
			g := v.Transform
			if g == (Matrix{}) {
				g = Identity
			}
			m.add(b, v.Content, multiply(g, t), depth+1)
		}
	}
}

// text adds the box of the run v under t.
func (m *Measurer) text(b *bounds, v *Text, t Matrix) {
	if v == nil || len(v.Glyphs) == 0 {
		return
	}
	f := m.font(v.Face)
	if f == nil {
		return
	}
	upem := float64(f.UnitsPerEm())
	if upem == 0 {
		upem = 1000
	}
	hs := v.HScale
	if hs == 0 {
		hs = 1
	}
	ascent := float64(float64(f.Ascent()) / upem * v.Size)
	descent := float64(-float64(f.Descent()) / upem * v.Size)
	for i, g := range v.Glyphs {
		w, _ := f.Width(g.GID)
		x := v.Origin.X + float64(g.X*hs)
		y := v.Origin.Y + v.GlyphY(i)
		b.box(t, x, y-ascent, x+float64(float64(w)/upem*v.Size*hs), y+descent)
	}
}

// multiply returns the transform that applies a, then b.
func multiply(a, b Matrix) Matrix {
	return Matrix{
		A: float64(a.A*b.A) + float64(a.B*b.C),
		B: float64(a.A*b.B) + float64(a.B*b.D),
		C: float64(a.C*b.A) + float64(a.D*b.C),
		D: float64(a.C*b.B) + float64(a.D*b.D),
		E: float64(a.E*b.A) + float64(a.F*b.C) + b.E,
		F: float64(a.E*b.B) + float64(a.F*b.D) + b.F,
	}
}
