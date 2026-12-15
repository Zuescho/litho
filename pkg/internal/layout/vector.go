package layout

import (
	"fmt"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// typesetGroupDepth is the typeset model's bound on group nesting, 24,
// which the page group, the engine's own groups (at most maxGroupDepth)
// and a vector picture's share.
const typesetGroupDepth = maxGroupDepth + 4

// maxVectorNodes bounds the fragments one vector background paints over
// all its tiles: past it fewer tiles are drawn, with a warning. Anti-DoS
// guard, not spec-mandated: a tiled icon of a few dozen paths covers a
// page in a few hundred tiles.
const maxVectorNodes = 200_000

// pictureParent returns the structure element the picture of the replaced
// box b hangs from: none, an artifact, for a picture its node marks
// decorative (Node.Decorative), else the box's element.
func pictureParent(b *box) *typeset.StructElem {
	if b.node != nil && b.node.Decorative {
		return nil
	}
	return b.elem
}

// pictureFrag returns the fragment that paints pic over r, its leaves
// hanging from parent: an image for a raster picture, a group of the
// vector picture's fragments for a vector one, nil when the vector draws
// nothing.
func (e *engine) pictureFrag(pic *Picture, r typeset.Rect, parent *typeset.StructElem) typeset.Fragment {
	if v := pic.view; v != nil {
		// The whole picture is scaled as its view box is into r, and
		// clipped to r (CSS Images 5, 4.1).
		kx, ky := r.Width/pic.Width, r.Height/pic.Height
		whole := *pic
		whole.view, whole.Width, whole.Height = nil, v.w, v.h
		f := e.pictureFrag(&whole, typeset.Rect{X: r.X - float64(v.x*kx), Y: r.Y - float64(v.y*ky), Width: v.w * kx, Height: v.h * ky}, parent)
		if f == nil {
			return nil
		}
		return &typeset.Group{Opacity: 1, Transform: typeset.Identity, Clip: &typeset.Path{Ops: rectOps(r), Fill: &typeset.Fill{}}, Content: []typeset.Fragment{f}}
	}
	if pic.Gradient != nil {
		return e.gradientRect(pic.Gradient, r)
	}
	if pic.Vector == nil {
		return &typeset.Image{Rect: r, Source: pic.Source, Parent: parent}
	}
	frags := pic.Vector(e.ctx, r)
	if len(frags) == 0 || depthOf(frags) > MaxVectorDepth {
		return nil
	}
	g := &typeset.Group{Opacity: 1, Transform: typeset.Identity, Content: adopt(frags, parent, 0)}
	if pic.Held != nil {
		e.takeOver(pic.Held, typeset.FragmentCost(g))
		// The copies hold the fragments' structs a second time, beside
		// the picture's own.
		e.charge(adoptedCost(g.Content), "vector pictures")
	}
	return g
}

// adoptedCost returns the bytes the copies [adopt] made of frags hold
// besides what they share with the originals: each struct, groups' at
// every depth, and its slot.
func adoptedCost(frags []typeset.Fragment) int64 {
	var n int64
	for _, f := range frags {
		n += 16
		switch v := f.(type) {
		case *typeset.Group:
			n += int64(unsafe.Sizeof(*v)) + adoptedCost(v.Content)
		case *typeset.Text:
			n += int64(unsafe.Sizeof(*v))
		case *typeset.Image:
			n += int64(unsafe.Sizeof(*v))
		case *typeset.Path:
			n += int64(unsafe.Sizeof(*v))
		}
	}
	return n
}

// adopt returns a copy of frags whose leaves hang from parent: a vector
// picture's fragments are shared between its placements.
func adopt(frags []typeset.Fragment, parent *typeset.StructElem, depth int) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(frags))
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Group:
			g := *v
			if depth < MaxVectorDepth {
				g.Content = adopt(v.Content, parent, depth+1)
			}
			out = append(out, &g)
		case *typeset.Text:
			c := *v
			c.Parent = parent
			out = append(out, &c)
		case *typeset.Image:
			c := *v
			c.Parent = parent
			out = append(out, &c)
		case *typeset.Path:
			c := *v
			c.Parent = parent
			out = append(out, &c)
		}
	}
	return out
}

// depthOf returns the group nesting of frags.
func depthOf(frags []typeset.Fragment) int {
	d := 0
	for _, f := range frags {
		if g, ok := f.(*typeset.Group); ok {
			d = max(d, 1+depthOf(g.Content))
		}
	}
	return d
}

// fragNodes returns how many fragments f is, its groups' content and the
// groups themselves counted.
func fragNodes(f typeset.Fragment) int {
	g, ok := f.(*typeset.Group)
	if !ok {
		return 1
	}
	n := 1
	for _, k := range g.Content {
		n += fragNodes(k)
	}
	return n
}

// fitLeaf returns f, a leaf of the paint tree under depth open groups, or
// nil, with a warning that names it, a frame's document or a vector
// picture, when it is a group too deep for the room the page group and
// those groups leave in the typeset model.
func (e *engine) fitLeaf(f typeset.Fragment, depth int) typeset.Fragment {
	g, ok := f.(*typeset.Group)
	if !ok {
		return f
	}
	inner := depthOf([]typeset.Fragment{g})
	if 1+depth+inner <= typesetGroupDepth {
		return f
	}
	if e.frameLeaves[f] {
		e.warnOnce(warn.LimitReached, warn.Omitted, fmt.Sprintf("a frame's document under groups nested deeper than %d levels was left out", typesetGroupDepth-1-inner), -1)
		return nil
	}
	e.warnOnce(warn.LimitReached, warn.Omitted, fmt.Sprintf("a vector picture under groups nested deeper than %d levels was left out", typesetGroupDepth-1-MaxVectorDepth), -1)
	return nil
}

// naturalPicture returns pic as a background or an object-fit sizes it
// within the area w by h: a vector picture without a natural width or
// height takes the area's, or the size its ratio fits in the area when it
// has one and lacks both (CSS Backgrounds 3, 3.9, and CSS Images 3, 5.5,
// the default sizing algorithm against the area). Any other picture is
// returned as it is.
func naturalPicture(pic *Picture, w, h float64) *Picture {
	if !pic.scalable() || !pic.NoNaturalWidth && !pic.NoNaturalHeight || !numeric.Positive(w) || !numeric.Positive(h) {
		return pic
	}
	p := *pic
	ratio := 0.0
	if !pic.NoRatio && pic.Width > 0 && pic.Height > 0 {
		ratio = pic.Width / pic.Height
	}
	switch {
	case pic.NoNaturalWidth && pic.NoNaturalHeight && ratio > 0:
		p.Width, p.Height = w, w/ratio
		if p.Height > h {
			p.Width, p.Height = h*ratio, h
		}
	case pic.NoNaturalWidth && pic.NoNaturalHeight:
		p.Width, p.Height = w, h
	case pic.NoNaturalWidth:
		p.Width = w
		if ratio > 0 {
			p.Width = p.Height * ratio
		}
	default:
		p.Height = h
		if ratio > 0 {
			p.Height = p.Width / ratio
		}
	}
	p.NoNaturalWidth, p.NoNaturalHeight = false, false
	return &p
}

// scalable reports a picture drawn at any size, a vector or a gradient,
// which may lack a natural size.
func (p *Picture) scalable() bool { return p.Vector != nil || p.Gradient != nil }

// vectorTiles trims the tiles of a vector background to the
// [maxVectorNodes] budget, one fragment per tile counted at least.
func (e *engine) vectorTiles(tiles []typeset.Rect, nodes int, y float64) []typeset.Rect {
	limit := max(maxVectorNodes/max(nodes, 1), 1)
	if len(tiles) <= limit {
		return tiles
	}
	e.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a vector background repeated past %d fragments was drawn %d times", maxVectorNodes, limit), y)
	return tiles[:limit]
}

// pictureRatio returns the natural aspect ratio of pic, 0 for none.
func pictureRatio(pic *Picture) float64 {
	if pic == nil || pic.NoRatio || !numeric.Positive(pic.Width) || !numeric.Positive(pic.Height) {
		return 0
	}
	return pic.Width / pic.Height
}

// objectPicture returns pic as object-fit sizes it in a content box of w
// by h (CSS Images 3, 5.5): a vector picture without natural dimensions
// has the box's, through its ratio for contain, cover, none and
// scale-down.
func objectPicture(st *css.Style, pic *Picture, w, h float64) *Picture {
	if !pic.scalable() || !pic.NoNaturalWidth && !pic.NoNaturalHeight {
		return pic
	}
	if st.ObjectFit == css.FitFill {
		p := *pic
		p.Width, p.Height = w, h
		return &p
	}
	return naturalPicture(pic, w, h)
}

// vectorLinks adds the links of the vector picture of the replaced box b,
// drawn into r, each cut to the box's content box content, as the picture is
// clipped to it: a region outside shows nothing to follow. Each is tagged
// in a Link element of its own under the box's element, the picture's
// content staying there (ISO 14289-1, 7.18.5: a link annotation is
// nested in a Link element); a box of no element, or painted again as an
// artifact, keeps its links untagged or none.
func (p *painter) vectorLinks(b *box, r, content typeset.Rect) {
	if b.picture.Links == nil || p.artifact {
		return
	}
	links := b.picture.Links(p.e.ctx, r)
	if len(links) == 0 {
		return
	}
	var elems []*typeset.StructElem
	if b.elem != nil {
		if p.e.vectorLinks == nil {
			p.e.vectorLinks = map[*box][]*typeset.StructElem{}
		}
		elems = p.e.vectorLinks[b]
		for len(elems) < len(links) {
			el := &typeset.StructElem{Role: "Link"}
			b.elem.Kids = append(b.elem.Kids, el)
			elems = append(elems, el)
		}
		p.e.vectorLinks[b] = elems
	}
	for i, l := range links {
		cut, ok := intersect(l.Rect, content)
		if !ok || l.URI == "" {
			continue
		}
		lk := &link{href: l.URI}
		if elems != nil {
			lk.elem = elems[i]
		}
		if l.Contents != "" {
			lk.contents, lk.described = l.Contents, true
		}
		p.links = append(p.links, pendingLink{lk: lk, rect: cut})
	}
}
