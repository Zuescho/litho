package layout

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// nineSource is the image a border image cuts: a picture, or a gradient
// sized to the border image area, w by h points.
type nineSource struct {
	pic  *Picture
	fill *typeset.Fill
	w, h float64
}

// borderImage paints the border image of st over the border box r of b,
// whose used border widths are bd, the sides in draw (CSS Backgrounds 3,
// 6). It reports false when st has none to draw, no image or one that
// failed to load, and the border styles paint instead (6.1). The border
// image is not clipped by border-radius (6.1).
func (p *painter) borderImage(b *box, st *css.Style, r typeset.Rect, bd [4]float64, draw [4]bool) bool {
	bi := &st.BorderImage
	if !bi.HasImage() {
		return false
	}
	frag, strip := r, p.strip
	if strip != nil && strip.box == b {
		// CSS Backgrounds 3, 6.6 with box-decoration-break: slice: the
		// image is drawn over the strip of the inline box's fragments
		// laid end to end, and this fragment shows its part of it.
		r = typeset.Rect{X: r.X - strip.before, Y: r.Y, Width: strip.total, Height: r.Height}
		bd, draw = b.bd, [4]bool{true, true, true, true}
	} else {
		strip = nil
	}
	src, pieces, area, ok := p.ninePlan(bi, r, bd, draw)
	if !ok {
		return false
	}
	if len(pieces) == 0 {
		return true
	}
	g := &ditem{group: true}
	tiles := 0
	// The picture is decoded once for the nine pieces, on the first cut,
	// and dropped with them.
	var pixels image.Image
	defer func() { typeset.ReleaseImage(p.e.ctx, pixels) }()
	decode := func() image.Image {
		if pixels == nil {
			img, err := src.pic.Source.Decode(p.e.ctx)
			if err != nil {
				return nil
			}
			pixels = img
		}
		return pixels
	}
cut:
	for _, pc := range pieces {
		pc.crop = p.cropSource(src.pic, pc.src, decode)
		for _, t := range pc.tiles() {
			if tiles == maxBackgroundTiles {
				p.e.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a border image repeated more than %d times was cut short", maxBackgroundTiles), r.Y)
				break cut
			}
			if k := p.nineTile(src, pc, t); k != nil {
				if p.e.chargeDrawn(displayCost(k)); p.e.err != nil {
					return true
				}
				g.kids = append(g.kids, k)
				tiles++
			}
		}
	}
	if len(g.kids) == 0 {
		return true
	}
	if strip != nil {
		// The fragment's part: its own span, reaching the area's ends on
		// the edges it draws.
		x0, x1 := frag.X, frag.X+frag.Width
		if strip.left {
			x0 = min(x0, area.X)
		}
		if strip.right {
			x1 = max(x1, area.X+area.Width)
		}
		g.setEffects().clip = &typeset.Path{Ops: rectOps(typeset.Rect{X: x0, Y: area.Y, Width: x1 - x0, Height: area.Height}), Fill: &typeset.Fill{}}
	}
	c := p.holder(b, false)
	c.kids = append(c.kids, g)
	return true
}

// ninePlan returns the image of bi, its nine pieces and the border image
// area over the border box r whose used border widths are bd, the sides
// in draw: the border box grown by the outsets, a number multiplying the
// border width (CSS Backgrounds 3, 6.5). It reports false when the image
// failed to load, and no pieces for an empty area.
func (p *painter) ninePlan(bi *css.BorderImage, r typeset.Rect, bd [4]float64, draw [4]bool) (nineSource, []ninePiece, typeset.Rect, bool) {
	var out [4]float64
	for s := range 4 {
		if !draw[s] {
			continue
		}
		o := bi.Outset[s]
		switch o.Kind { //nolint:exhaustive // the outset is a number or a length
		case css.Number:
			out[s] = clamp(o.Value) * bd[s]
		case css.Points:
			out[s] = clamp(o.Value)
		}
		out[s] = max(out[s], 0)
	}
	area := typeset.Rect{
		X: r.X - out[css.Left], Y: r.Y - out[css.Top],
		Width:  r.Width + out[css.Left] + out[css.Right],
		Height: r.Height + out[css.Top] + out[css.Bottom],
	}
	if !numeric.PositiveFinite(area.Width) || !numeric.PositiveFinite(area.Height) {
		return nineSource{}, nil, area, true
	}
	src, ok := p.nineSource(bi, area, r.Y)
	if !ok {
		return nineSource{}, nil, area, false
	}
	slices := sliceSizes(bi, src)
	widths := imageWidths(bi, slices, bd, draw, area)
	return src, ninePieces(bi, src, slices, widths, area), area, true
}

// imageStrip places one fragment of an inline box on the strip of all its
// fragments, laid end to end in the box's direction.
type imageStrip struct {
	box *box
	// before is the width of the strip before the fragment, total the
	// strip's width.
	before, total float64
	// left and right report the fragment draws the box's left or right
	// edge.
	left, right bool
}

// imageStrip returns the place of the fragment f, painted over
// r, on the strip of its box's fragments in the lines of its block
// container (CSS Backgrounds 3, 6.6 and CSS Fragmentation 3, 5.4).
func (p *painter) imageStrip(f *inlineFrag, r typeset.Rect) *imageStrip {
	s := &imageStrip{box: f.box, left: f.left, right: f.right}
	c := f.box.parent
	for c != nil && c.kind == kindInline {
		c = c.parent
	}
	if c == nil {
		s.total = r.Width
		return s
	}
	rtl := f.box.st.Direction == css.RTL
	seen := false
	for _, cl := range c.lines {
		for _, g := range cl.frags {
			if g.box != f.box {
				continue
			}
			w := g.x1 - g.x0
			s.total += w
			if g == f {
				seen = true
				continue
			}
			// Right to left, the fragments run from the strip's right
			// end: those after this one lie left of it.
			if !seen && !rtl || seen && rtl {
				s.before += w
			}
		}
	}
	return s
}

// nineSource loads the image of bi for the border image area: a picture
// at its natural size, a vector one without natural dimensions sized to
// the area, or a gradient, whose concrete size is the area's (CSS
// Backgrounds 3, 6.2, the default object size).
func (p *painter) nineSource(bi *css.BorderImage, area typeset.Rect, y float64) (nineSource, bool) {
	if bi.Gradient != nil {
		fill, ok := p.e.gradientFill(bi.Gradient, area.Width, area.Height, y)
		if !ok {
			// A gradient that paints nothing is still the border image.
			fill = nil
		}
		return nineSource{fill: fill, w: area.Width, h: area.Height}, true
	}
	pic := p.e.picture(bi.Source, y)
	if pic == nil {
		return nineSource{}, false
	}
	pic = naturalPicture(pic, area.Width, area.Height)
	return nineSource{pic: pic, w: pic.Width, h: pic.Height}, true
}

// sliceSizes returns the slice offsets of bi into the image src, top,
// right, bottom and left: a number counts image pixels, CSS pixels for a
// vector image, a percentage the image's height or width, each clamped
// to the image (CSS Backgrounds 3, 6.3).
func sliceSizes(bi *css.BorderImage, src nineSource) [4]float64 {
	var out [4]float64
	for s := range 4 {
		ref := src.h
		if s == int(css.Left) || s == int(css.Right) {
			ref = src.w
		}
		d := bi.Slice[s]
		v := 0.0
		switch d.Kind { //nolint:exhaustive // a slice is a number or a percentage
		case css.Number:
			v = clamp(d.Value) * css.Pt
		case css.Percent:
			v = clamp(d.Value) * ref
		}
		out[s] = min(max(v, 0), ref)
	}
	return out
}

// imageWidths returns the border image widths of bi, top, right, bottom
// and left (CSS Backgrounds 3, 6.4): a number multiplies the border
// width, a percentage takes the area's width or height, auto the slice's
// size; widths whose opposite pairs overlap are scaled down together. A
// side cut away in draw has none.
//
// The clause gives auto the border width for an image without a natural
// size, a gradient or a vector image without one; Chromium takes the
// slice of the image sized to the area there too, on screen and in print,
// and litho follows it.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws border-image of a gradient sliced
//     at 30% with width auto, around a box without a border and one with
//     a 5 pixel border, and -webkit-mask-box-image of a gradient sliced at
//     30% (whose width is auto), with edges 30% of the box's height and
//     width; a width of 1, times a border of 0, draws the middle alone.
func imageWidths(bi *css.BorderImage, slices, bd [4]float64, draw [4]bool, area typeset.Rect) [4]float64 {
	var w [4]float64
	for s := range 4 {
		if !draw[s] {
			continue
		}
		ref := area.Height
		if s == int(css.Left) || s == int(css.Right) {
			ref = area.Width
		}
		d := bi.Width[s]
		switch d.Kind { //nolint:exhaustive // the other kinds do not occur
		case css.Number:
			w[s] = clamp(d.Value) * bd[s]
		case css.Points, css.Percent, css.Calc:
			w[s] = resolve(d, ref)
		case css.Auto:
			w[s] = slices[s]
		}
		w[s] = max(w[s], 0)
	}
	f := 1.0
	if sum := w[css.Left] + w[css.Right]; sum > 0 {
		f = min(f, area.Width/sum)
	}
	if sum := w[css.Top] + w[css.Bottom]; sum > 0 {
		f = min(f, area.Height/sum)
	}
	if f < 1 {
		for s := range w {
			w[s] *= f
		}
	}
	return w
}

// ninePiece is one of the nine regions of a border image: the part src of
// the image drawn into dst, tiled per axis by rep at the scales sx and
// sy, which turn image points into page points.
type ninePiece struct {
	src, dst typeset.Rect
	rep      [2]css.ImageRepeat
	sx, sy   float64
	// crop is the part src of a raster image cut out as an image of its
	// own, nil for a vector image, a gradient or a JPEG kept as it is.
	crop *typeset.ImageSource
}

// scaleOf returns w over s, 0 when either is zero.
func scaleOf(w, s float64) float64 {
	if !numeric.Positive(w) || !numeric.Positive(s) {
		return 0
	}
	return w / s
}

// ninePieces cuts the image src and the border image area into the nine
// regions of CSS Backgrounds 3, 6.6: four corners, stretched to their
// region, four edges, scaled to the border image width across them and
// tiled along them, and, with fill, the middle, scaled by the factors of
// the top and left edges, or failing those the bottom and right ones, or
// not at all.
func ninePieces(bi *css.BorderImage, src nineSource, sl, w [4]float64, area typeset.Rect) []ninePiece {
	t, r, b, l := sl[css.Top], sl[css.Right], sl[css.Bottom], sl[css.Left]
	wt, wr, wb, wl := w[css.Top], w[css.Right], w[css.Bottom], w[css.Left]
	mw, mh := src.w-l-r, src.h-t-b
	dx0, dy0 := area.X, area.Y
	dx1, dy1 := area.X+wl, area.Y+wt
	dx2, dy2 := area.X+area.Width-wr, area.Y+area.Height-wb
	dmw, dmh := dx2-dx1, dy2-dy1
	rect := func(x, y, rw, rh float64) typeset.Rect { return typeset.Rect{X: x, Y: y, Width: rw, Height: rh} }
	stretch := [2]css.ImageRepeat{css.ImageStretch, css.ImageStretch}
	h, v := bi.Repeat[0], bi.Repeat[1]
	out := []ninePiece{
		{src: rect(0, 0, l, t), dst: rect(dx0, dy0, wl, wt), rep: stretch},
		{src: rect(src.w-r, 0, r, t), dst: rect(dx2, dy0, wr, wt), rep: stretch},
		{src: rect(src.w-r, src.h-b, r, b), dst: rect(dx2, dy2, wr, wb), rep: stretch},
		{src: rect(0, src.h-b, l, b), dst: rect(dx0, dy2, wl, wb), rep: stretch},
	}
	ft, fr, fb, fl := scaleOf(wt, t), scaleOf(wr, r), scaleOf(wb, b), scaleOf(wl, l)
	out = append(out,
		ninePiece{src: rect(l, 0, mw, t), dst: rect(dx1, dy0, dmw, wt), rep: [2]css.ImageRepeat{h, css.ImageStretch}, sx: ft, sy: ft},
		ninePiece{src: rect(src.w-r, t, r, mh), dst: rect(dx2, dy1, wr, dmh), rep: [2]css.ImageRepeat{css.ImageStretch, v}, sx: fr, sy: fr},
		ninePiece{src: rect(l, src.h-b, mw, b), dst: rect(dx1, dy2, dmw, wb), rep: [2]css.ImageRepeat{h, css.ImageStretch}, sx: fb, sy: fb},
		ninePiece{src: rect(0, t, l, mh), dst: rect(dx0, dy1, wl, dmh), rep: [2]css.ImageRepeat{css.ImageStretch, v}, sx: fl, sy: fl},
	)
	if bi.Fill {
		sx := ft
		if sx == 0 {
			sx = fb
		}
		if sx == 0 {
			sx = 1
		}
		sy := fl
		if sy == 0 {
			sy = fr
		}
		if sy == 0 {
			sy = 1
		}
		out = append(out, ninePiece{src: rect(l, t, mw, mh), dst: rect(dx1, dy1, dmw, dmh), rep: [2]css.ImageRepeat{h, v}, sx: sx, sy: sy})
	}
	return out
}

// span is one tile along an axis: its start and length.
type span struct{ at, size float64 }

// tileSpans returns the tiles along one axis of a region starting at
// start, size long, of an image part n points long scaled by k (CSS
// Backgrounds 3, 6.6, with Blink's tile placement): stretch draws one
// tile over the region; repeat draws tiles of the scaled size, one
// centred on the region; round fits a whole number of them, stretched to
// fill; space fits as many whole ones as it can, the room left spread
// evenly before, between and after them, and none when not one fits.
func tileSpans(rep css.ImageRepeat, start, size, n, k float64) []span {
	if !numeric.Positive(size) || !numeric.Positive(n) {
		return nil
	}
	t := float64(n * k)
	if rep == css.ImageStretch || !numeric.PositiveFinite(t) {
		return []span{{start, size}}
	}
	limit := float64(maxBackgroundTiles)
	switch rep { //nolint:exhaustive // stretch is handled above
	case css.ImageRound:
		c := max(math.Round(size/t), 1)
		if c > limit {
			return nil
		}
		out := make([]span, 0, int(c)) // fits int: at most limit, checked above
		for i := 0.0; i < c; i++ {
			out = append(out, span{start + i*size/c, size / c})
		}
		return out
	case css.ImageSpace:
		c := math.Floor(size / t)
		if c < 1 || c > limit {
			return nil
		}
		gap := (size - float64(c*t)) / (c + 1)
		out := make([]span, 0, int(c)) // fits int: at most limit, checked above
		for i := 0.0; i < c; i++ {
			out = append(out, span{start + gap + float64(i*(t+gap)), t})
		}
		return out
	}
	// Repeat: a tile centred on the region, then as many as cover it on
	// either side.
	first := start + float64((size-t)/2)
	first -= float64(math.Ceil((first-start)/t) * t)
	c := math.Ceil((start + size - first) / t)
	if c > limit {
		return nil
	}
	out := make([]span, 0, numeric.ClampInt(c, 0, math.MaxInt))
	for i := 0.0; i < c; i++ {
		out = append(out, span{first + float64(i*t), t})
	}
	return out
}

// tiles returns the placements of the piece's image part over its
// region.
func (pc ninePiece) tiles() []typeset.Rect {
	if !numeric.Positive(pc.src.Width) || !numeric.Positive(pc.src.Height) || !numeric.Positive(pc.dst.Width) || !numeric.Positive(pc.dst.Height) {
		return nil
	}
	xs := tileSpans(pc.rep[0], pc.dst.X, pc.dst.Width, pc.src.Width, pc.sx)
	ys := tileSpans(pc.rep[1], pc.dst.Y, pc.dst.Height, pc.src.Height, pc.sy)
	if len(xs)*len(ys) > maxBackgroundTiles { // fits int: each tileSpans result <= maxBackgroundTiles (10,000)
		return nil
	}
	out := make([]typeset.Rect, 0, len(xs)*len(ys)) // fits int: <= maxBackgroundTiles (10,000), checked at line 423
	for _, y := range ys {
		for _, x := range xs {
			out = append(out, typeset.Rect{X: x.at, Y: y.at, Width: x.size, Height: y.size})
		}
	}
	return out
}

// nineTile returns the display item drawing the piece's image part into
// the tile t, clipped to the tile and the piece's region ([nineFrag]).
func (p *painter) nineTile(src nineSource, pc ninePiece, t typeset.Rect) *ditem {
	f, clip, ok := p.e.nineFrag(src, pc, t)
	if !ok {
		return nil
	}
	page := -1
	if p.mono >= 0 {
		page = p.mono
	}
	if clip == t {
		if _, cut := f.(*typeset.Image); cut && pc.crop != nil {
			return &ditem{frag: f, y0: t.Y, y1: t.Y + t.Height, page: page}
		}
	}
	return &ditem{
		group: true,
		fx:    &groupFx{opacity: 1, clip: &typeset.Path{Ops: rectOps(clip), Fill: &typeset.Fill{}}},
		kids:  []*ditem{{frag: f, y0: clip.Y, y1: clip.Y + clip.Height, page: page}},
	}
}

// nineFrag returns the fragment drawing the piece's image part into the
// tile t and the rectangle it is clipped to, the tile and the piece's
// region: the whole image scaled so the part lands on the tile; false
// for a tile outside the region or an image that draws nothing.
func (e *engine) nineFrag(src nineSource, pc ninePiece, t typeset.Rect) (typeset.Fragment, typeset.Rect, bool) {
	clip, ok := intersect(t, pc.dst)
	if !ok {
		return nil, typeset.Rect{}, false
	}
	kx, ky := t.Width/pc.src.Width, t.Height/pc.src.Height
	img := typeset.Rect{X: t.X - float64(pc.src.X*kx), Y: t.Y - float64(pc.src.Y*ky), Width: src.w * kx, Height: src.h * ky}
	// A vector image and a gradient are drawn at the image's size, then
	// scaled: the image is cut after it is sized (CSS Backgrounds 3,
	// 6.2), so a vector one keeps its own aspect ratio inside it.
	natural := typeset.Rect{Width: src.w, Height: src.h}
	var inner typeset.Fragment
	switch {
	case pc.crop != nil:
		// The cut-out part fills the tile: no neighbouring pixel bleeds
		// into it, as Blink draws each piece from its own sub-image.
		return &typeset.Image{Rect: t, Source: pc.crop}, clip, true
	case src.pic != nil && src.pic.Vector == nil:
		inner = &typeset.Image{Rect: img, Source: src.pic.Source}
	case src.pic != nil:
		inner = e.pictureFrag(src.pic, natural, nil)
	case src.fill != nil:
		inner = &typeset.Path{Ops: rectOps(natural), Fill: src.fill}
	}
	if inner == nil {
		return nil, typeset.Rect{}, false
	}
	if _, raster := inner.(*typeset.Image); raster {
		return inner, clip, true
	}
	return &typeset.Group{Opacity: 1, Transform: typeset.Matrix{A: kx, D: ky, E: img.X, F: img.Y}, Content: []typeset.Fragment{inner}}, clip, true
}

// cropKey identifies a part of a raster image cut out by [cropSource].
type cropKey struct {
	src  *typeset.ImageSource
	rect image.Rectangle
}

// cropSource returns the part r, in points, of the raster picture pic as
// an image of its own, its edges rounded to whole image pixels; nil for a
// vector picture, a JPEG kept as it is, an empty part, or pixels that do
// not decode. decode returns the picture's pixels, nil when they do not
// decode; it is called only for a part to cut. The parts are cut once per
// paint.
func (p *painter) cropSource(pic *Picture, r typeset.Rect, decode func() image.Image) *typeset.ImageSource {
	if pic == nil || pic.Source == nil || pic.Source.IsJPEG() || !numeric.Positive(pic.Width) || !numeric.Positive(pic.Height) {
		return nil
	}
	bounds := image.Rect(0, 0, pic.Source.Width, pic.Source.Height)
	kx, ky := float64(bounds.Dx())/pic.Width, float64(bounds.Dy())/pic.Height
	rect := image.Rect(
		int(math.Round(r.X*kx)), int(math.Round(r.Y*ky)),
		int(math.Round((r.X+r.Width)*kx)), int(math.Round((r.Y+r.Height)*ky)),
	).Intersect(bounds)
	if rect.Empty() {
		return nil
	}
	if rect == bounds {
		return pic.Source
	}
	key := cropKey{pic.Source, rect}
	if c, ok := p.crops[key]; ok {
		return c
	}
	img := decode()
	if img == nil {
		return nil
	}
	if err := typeset.ChargeImage(p.e.ctx, rect.Dx(), rect.Dy(), color.NRGBAModel); err != nil {
		// The refusal stops the conversion, which reports it.
		return nil
	}
	out := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(out, out.Bounds(), img, rect.Min, draw.Src)
	c, err := typeset.EncodeImage(p.e.ctx, out)
	if err != nil {
		return nil
	}
	if p.crops == nil {
		p.crops = map[cropKey]*typeset.ImageSource{}
	}
	p.crops[key] = c
	return c
}

// intersect returns the overlap of a and b, false when they do not
// overlap.
func intersect(a, b typeset.Rect) (typeset.Rect, bool) {
	x0, y0 := max(a.X, b.X), max(a.Y, b.Y)
	x1, y1 := min(a.X+a.Width, b.X+b.Width), min(a.Y+a.Height, b.Y+b.Height)
	if x1 <= x0 || y1 <= y0 {
		return typeset.Rect{}, false
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}, true
}
