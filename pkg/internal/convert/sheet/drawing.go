package sheet

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// chartPicture returns the picture that draws the chart of d into its
// box rc: chart.Render paints it with the builder's fonts.
func (b *builder) chartPicture(d *Drawing, rc typeset.Rect) *layout.Picture {
	c, fonts := d.Chart, b.fonts
	return &layout.Picture{
		Width:  rc.Width,
		Height: rc.Height,
		Vector: func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
			return chart.Render(ctx, fonts, c, r)
		},
	}
}

// drawings returns the fragments of the drawings of the page's regions:
// each picture over the cells its anchors place it on, clipped to the
// region, in the coordinates of the page's cells. It also returns the
// Figure element of each drawing the page prints, in the order the sheet
// lists them ([figureOf]), and a link over the part of each region a
// drawing that carries one covers, its Figure inside a Link element.
func (b *pageBuilder) drawings(regs []*region) ([]typeset.Fragment, []*typeset.StructElem, []typeset.Link) {
	g := b.g
	var out []typeset.Fragment
	var figs []*typeset.StructElem
	var links []typeset.Link
	for i := range g.sh.Drawings {
		d := &g.sh.Drawings[i]
		rc := g.drawingRect(d)
		// A line along a row or a column, a shape, has no height or no
		// width; a picture of either shows nothing.
		if rc.Width < 0 || rc.Height < 0 || rc.Width+rc.Height <= 0 || (!d.Shape && (rc.Width <= 0 || rc.Height <= 0)) {
			continue
		}
		if d.Field != nil && b.opts.FormFields {
			frags, elems, ok, shown := b.fieldOf(d, rc, regs)
			if ok {
				out = append(out, frags...)
				figs = append(figs, elems...)
				continue
			}
			if shown {
				b.warn(warn.FormFieldOmitted, warn.Omitted, fmt.Sprintf("a form control of sheet %s that a page cuts or that is turned prints without its field", quote(g.sh.Name)))
			}
		}
		pic := d.Picture
		if pic == nil && d.Chart != nil {
			pic = b.chartPicture(d, rc)
		}
		if pic == nil || (pic.Source == nil && pic.Vector == nil) {
			continue
		}
		fig := figureOf(d, b.opts.DerivedAltText, b.lang)
		var link *typeset.StructElem
		href := b.linkHref(d.Href)
		if href != "" {
			link = &typeset.StructElem{Role: "Link"}
		}
		drawn, linked := false, false
		pad := drawnPad(b.p.sp.zoom)
		// reach is how far past its anchors' box the drawing paints, so
		// a region its painted box reaches prints it.
		var reach [4]float64
		if p, ok := g.paintedBox(b.ctx, d, rc); ok {
			reach = [4]float64{max(rc.X-p.X, 0), max(rc.Y-p.Y, 0), max(p.X+p.Width-rc.X-rc.Width, 0), max(p.Y+p.Height-rc.Y-rc.Height, 0)}
		}
		for _, rg := range regs {
			// The drawing's box in the region's coordinates.
			x := rg.x0 + rc.X - g.layoutColX(rg.cols.first)
			if rg.rtl {
				// The columns run from the right, and the drawing with
				// them, unturned ([grid.mirrored]): the box it paints is
				// mirrored, its anchors' box moving with it.
				left, width := rc.X, rc.Width
				if p := d.Painted; p != nil && !d.Absolute && numeric.Finite(p.X) {
					left, width = rc.X+p.X, clampSide(p.Width)
				}
				x = rg.x0 + rg.w - (left + width - g.layoutColX(rg.cols.first)) - (left - rc.X)
			}
			y := rg.y0 + rc.Y - g.layoutRowY(rg.rows.first)
			if x-reach[0] >= rg.x0+rg.w || y-reach[1] >= rg.y0+rg.h ||
				before(x+rc.Width+reach[2], rg.x0, rc.Width+reach[0]+reach[2]) || before(y+rc.Height+reach[3], rg.y0, rc.Height+reach[1]+reach[3]) {
				continue
			}
			r := typeset.Rect{X: x, Y: y, Width: rc.Width, Height: rc.Height}
			shown := typeset.Rect{X: rg.x0, Y: rg.y0, Width: rg.w, Height: rg.h}
			var content []typeset.Fragment
			culled := false
			switch {
			case d.Picture == nil && d.Chart != nil && g.doc.ExcelRules:
				// Excel writes on a page only the chart's text that
				// reaches the page ([chart.RenderPart]).
				content, culled = pageCull{pad: pad}.part(chart.RenderPart(b.ctx, b.fonts, d.Chart, r, shown), typeset.Identity, shown)
				if o := d.Overlay; o != nil && o.Vector != nil {
					over, c := b.vector(o, nil, r, shown, pageCull{text: true, pad: pad})
					content, culled = append(content, over...), culled || c
				}
			case pic.Vector != nil && d.Chart == nil:
				// A shape's text cut by the page's edge is written on the
				// pages it shows on, and only there ([pageCull]).
				content, culled = b.vector(pic, d.Draw, r, shown, pageCull{text: true, pad: pad})
			case pic.Vector != nil:
				content, culled = b.vector(pic, nil, r, shown, pageCull{pad: pad})
			default:
				content = []typeset.Fragment{&typeset.Image{Rect: r, Source: pic.Source}}
			}
			if g.sh.Page.BlackAndWhite && d.Chart == nil && d.Picture != nil && d.Picture.Vector != nil {
				content = inBlackAndWhite(content)
			}
			if fig != nil && adopt(content, fig) {
				drawn = true
			}
			if link != nil {
				x0, y0 := max(x, rg.x0), max(y, rg.y0)
				x1, y1 := min(x+rc.Width, rg.x0+rg.w), min(y+rc.Height, rg.y0+rg.h)
				if x1 > x0 && y1 > y0 {
					links = append(links, typeset.Link{Rect: typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}, URI: href, Parent: link, Contents: cmp.Or(d.Alt, strings.TrimPrefix(d.Href, "#"))})
					linked = true
				}
			}
			if culled && len(content) == 0 {
				// Nothing of the drawing reaches the region.
				continue
			}
			out = append(out, &typeset.Group{
				Transform: typeset.Identity,
				Clip:      &typeset.Path{Ops: rectOps(rg.x0, rg.y0, rg.w, rg.h), Fill: &typeset.Fill{}},
				Opacity:   1,
				Content:   content,
			})
		}
		switch {
		case linked && drawn:
			link.Kids = []*typeset.StructElem{fig}
			figs = append(figs, link)
		case linked:
			figs = append(figs, link)
		case drawn:
			figs = append(figs, fig)
		}
	}
	return out, figs, links
}

// vector returns the fragments of the vector picture pic drawn into r,
// by draw when not nil ([Drawing.Draw]), for a region that shows shown,
// without what c leaves out of them, and reports whether c left anything
// out ([pageCull.part]).
//
// The page ends charged for the glyph runs it keeps ([typeset.TextHeld]),
// which it gives back as it is handed over: a picture drawn on each page
// it reaches lays all its text out on each, and the runs a page leaves
// out would otherwise stay charged until the conversion ends. The runs
// are charged as they are laid out, so that a large drawing's text is
// never held uncharged, and a refused charge stops the conversion at its
// next checkpoint. draw charges the runs it returns, and the page gives
// back the charge of those it leaves out. A picture's runs the text stack
// charges; the page counts those charges ([limits.WithRunTally]), gives
// them back and takes the charge of the runs it keeps instead: a picture
// drawn from its cache lays nothing out, and a layout that tries lines
// charges the runs it drops.
//
// # Corpus evidence
//
//   - probe, xlsx: 1,000 text boxes 400 rows tall, each holding 40
//     paragraphs that fit it, over 14 pages, each page laying out the
//     text of every box, were refused at the default budget, charged for
//     every run a page left out; charged for the runs each page keeps,
//     they print, in 26.6 s.
//   - probe, xlsx: a group of 5,000 text boxes of 8,192 characters each,
//     over one page, laid out whole uncharged, took 2.9 GB of memory
//     before it was refused; charged a box at a time, it is refused at
//     1.6 GB, as when every run stayed charged.
//   - probe, xlsx: a chart whose drawing part groups 5,000 such text boxes
//     in one anchor, laid out uncharged, took 2.9 GB before it was
//     refused; charged by the text stack, it is refused at 1.6 GB.
func (b *pageBuilder) vector(pic *layout.Picture, draw func(context.Context, typeset.Rect, typeset.Rect) []typeset.Fragment, r, shown typeset.Rect, c pageCull) ([]typeset.Fragment, bool) {
	mem := limits.BudgetFrom(b.ctx)
	if draw == nil {
		var laid limits.RunTally
		content, culled := c.part(pic.Vector(limits.WithRunTally(b.ctx, &laid), r), typeset.Identity, shown)
		mem.Release(laid.Charged())
		mem.Take(1, typeset.TextHeld(&typeset.Page{Content: content}), "glyph runs")
		return content, culled
	}
	frags := draw(limits.WithLayoutRuns(b.ctx), r, grow(shown, c.pad))
	content, culled := c.part(frags, typeset.Identity, shown)
	if culled {
		mem.Release(typeset.TextHeld(&typeset.Page{Content: frags}) - typeset.TextHeld(&typeset.Page{Content: content}))
	}
	return content, culled
}

// inBlackAndWhite returns copies of the fragments of a shape as a sheet
// printed in black and white draws them ([PageSetup.BlackAndWhite]):
// solid fills white, lines and text black, each keeping its opacity.
// Gradients, patterns and pictures are kept.
//
// # Corpus evidence
//
//   - probe, xlsx: x23-bw-and-justify prints an orange rectangle with a
//     green outline and blue text, on a sheet of blackAndWhite 1, white
//     with a black outline and black text.
func inBlackAndWhite(frags []typeset.Fragment) []typeset.Fragment {
	out := make([]typeset.Fragment, len(frags))
	for i, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			t := *v
			t.Color = typeset.Color{A: v.Color.A}
			out[i] = &t
		case *typeset.Path:
			p := *v
			if v.Fill != nil && v.Fill.Shading == nil && v.Fill.Tiling == nil && v.Fill.Color.A > 0 {
				fl := *v.Fill
				fl.Color = typeset.Color{R: 1, G: 1, B: 1, A: v.Fill.Color.A}
				p.Fill = &fl
			}
			if v.Stroke != nil {
				st := *v.Stroke
				st.Color = typeset.Color{A: v.Stroke.Color.A}
				p.Stroke = &st
			}
			out[i] = &p
		case *typeset.Group:
			gr := *v
			gr.Content = inBlackAndWhite(v.Content)
			out[i] = &gr
		default:
			out[i] = f
		}
	}
	return out
}

// cullMargin is how far outside a region's printed area, in page points,
// a fragment of a drawing lies before a page leaves it out ([pageCull]):
// two points, two device pixels at 72 dpi. The geometry alone allows any
// distance; the margin covers the renderers that shade a pixel the clip's
// edge cuts by the part of it inside the clip times the part a shape
// covers, which shows a shape that ends short of the edge inside that
// pixel, and the thinnest line, a device pixel wide whatever its width.
const cullMargin = 2.0

// drawnPad returns [cullMargin] in the coordinates of the cells of a page
// drawn at zoom z, and +Inf for a zoom that is not a positive number,
// which keeps every path and picture on the page.
func drawnPad(z float64) float64 {
	if !numeric.PositiveFinite(z) {
		return math.Inf(1)
	}
	return cullMargin / z
}

// pageCull leaves out of a drawing's fragments, drawn into a region of a
// page, what the region does not show. A drawing that crosses a page's
// edge is drawn on each page it reaches, clipped to the page's cells, and
// a page writes only what it shows: each page cut out of one large drawing
// writes its own part of it, not the whole drawing again.
//
// A path or a picture is left out when nothing it paints comes within the
// margin of the printed area: the bounds of its points carried through
// the transforms above it, a path's grown by the reach of its stroke
// ([reach]), against the region narrowed by the bounds of the clips around
// it, each grown by the margin. A group is left out when all it holds is;
// one whose content is left out in part keeps its transform, clip,
// opacity, blend mode and mask. A soft mask's content and a pattern's cell
// are kept whole: they paint nothing by themselves. A fragment whose
// bounds are not finite numbers is kept.
//
// With text set, a run of text is left out when no part of it shows
// ([runShows]): a reader of the page, a screen reader or a search, must
// not find a letter the page does not show. Without it, every run is kept.
//
// # Corpus evidence
//
//   - probe, xlsx: a text box anchored over 100 columns by 1,600 rows,
//     its 8,000 glyphs filled with a pattern and so written as outlines,
//     wrote the whole box on each of its 396 pages: 3.98 GB of PDF in
//     251 s. Each page writing its part, the PDF is 20.8 MB, made in 17 s.
//   - libreoffice/xlsx, openxmlsdk/xlsx, poi/xlsx, libreoffice/ods: the
//     111 conversions whose bytes this moves, 470 pages, draw the same
//     pixels at 150 dpi as when every page wrote the whole drawing, in
//     9.43 MB where they took 9.57.
type pageCull struct {
	// text leaves out the runs of text the region does not show.
	text bool
	// pad is [cullMargin] in the region's coordinates; +Inf keeps every
	// path and picture.
	pad float64
}

// part returns frags, drawn through m into a region that shows shown,
// without what the region does not show, and reports whether it left
// anything out. Leaving nothing out, it returns frags itself.
func (c pageCull) part(frags []typeset.Fragment, m typeset.Matrix, shown typeset.Rect) ([]typeset.Fragment, bool) {
	return c.cut(frags, m, shown, grow(shown, c.pad))
}

// cut is [pageCull.part] with area, the printed area grown by the margin
// and narrowed by the clips around frags.
func (c pageCull) cut(frags []typeset.Fragment, m typeset.Matrix, shown, area typeset.Rect) ([]typeset.Fragment, bool) {
	var out []typeset.Fragment
	changed := false
	for i, f := range frags {
		kept := f
		switch v := f.(type) {
		case *typeset.Text:
			if c.text && !runShows(v, m, shown) {
				kept = nil
			}
		case *typeset.Path:
			if r, ok := reach(v, m); ok && !meets(r, area) {
				kept = nil
			}
		case *typeset.Image:
			x0, y0, x1, y1 := v.Rect.X, v.Rect.Y, v.Rect.X+v.Rect.Width, v.Rect.Y+v.Rect.Height
			if r, ok := boundsThrough([]typeset.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}}, m); ok && !meets(r, area) {
				kept = nil
			}
		case *typeset.Group:
			gm := matMul(groupMatrix(v.Transform), m)
			gs, ga := shown, area
			if v.Clip != nil {
				var ok bool
				if gs, ok = clipIn(v.Clip.Ops, gm, shown); !ok {
					// The group's clip leaves nothing of the region:
					// none of its text shows.
					gs = typeset.Rect{X: shown.X, Y: shown.Y}
				}
				ga = clipArea(v.Clip.Ops, gm, area, c.pad)
			}
			content, ch := c.cut(v.Content, gm, gs, ga)
			switch {
			case !ch:
			case len(content) == 0:
				kept = nil
			default:
				g := *v
				g.Content = content
				kept = &g
			}
		}
		if kept != f && !changed {
			changed = true
			out = append(make([]typeset.Fragment, 0, len(frags)), frags[:i]...)
		}
		if changed && kept != nil {
			out = append(out, kept)
		}
	}
	if !changed {
		return frags, false
	}
	return out, true
}

// reach returns the bounds of what the path p paints, carried through m,
// and false when they are not known: a path of no point, or of a point or
// a pen that is not a finite number.
//
// A stroke reaches half its width past the path's points; a square cap
// half the width along the line and across it, √2 halves from the end; a
// miter join the miter limit's halves of the width from the corner, past
// which the join is beveled (ISO 32000-1, 8.4.3.3 to 8.4.3.5). A stroke of
// no width, the thinnest line the device draws, reaches a device pixel,
// which [cullMargin] holds. A fill, a gradient's and a pattern's included,
// paints the path's inside alone, and dashes paint less than the solid
// line. The bounds are taken in the path's own coordinates, where its line
// width applies, and their corners carried through m.
func reach(p *typeset.Path, m typeset.Matrix) (typeset.Rect, bool) {
	x0, y0 := math.Inf(1), math.Inf(1)
	x1, y1 := math.Inf(-1), math.Inf(-1)
	n := 0
	for _, op := range p.Ops {
		k := 0
		switch op.Kind {
		case typeset.MoveTo, typeset.LineTo:
			k = 1
		case typeset.CurveTo:
			k = 3
		case typeset.ClosePath:
		}
		for _, q := range op.P[:k] {
			x0, x1 = min(x0, q.X), max(x1, q.X)
			y0, y1 = min(y0, q.Y), max(y1, q.Y)
			n++
		}
	}
	if n == 0 {
		return typeset.Rect{}, false
	}
	if s := p.Stroke; s != nil {
		if !numeric.Finite(s.Width) || !numeric.Finite(s.Miter) {
			return typeset.Rect{}, false
		}
		k := 1.0
		if s.Cap == typeset.SquareCap {
			k = math.Sqrt2
		}
		if s.Join == typeset.MiterJoin {
			miter := s.Miter
			if miter == 0 {
				miter = 10
			}
			k = max(k, miter)
		}
		e := float64(math.Abs(s.Width) / 2 * k)
		x0, y0, x1, y1 = x0-e, y0-e, x1+e, y1+e
	}
	return boundsThrough([]typeset.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}}, m)
}

// meets reports whether the rectangles r and area share any part, an
// edge included.
func meets(r, area typeset.Rect) bool {
	return r.X <= area.X+area.Width && r.X+r.Width >= area.X && r.Y <= area.Y+area.Height && r.Y+r.Height >= area.Y
}

// grow returns r grown by pad on every side.
func grow(r typeset.Rect, pad float64) typeset.Rect {
	return typeset.Rect{X: r.X - pad, Y: r.Y - pad, Width: r.Width + float64(2*pad), Height: r.Height + float64(2*pad)}
}

// clipArea returns the part of area the bounds of the clipping path ops,
// carried through m and grown by pad, leave: area itself when the bounds
// are not known, an area no rectangle meets when they share no part.
func clipArea(ops []typeset.PathOp, m typeset.Matrix, area typeset.Rect, pad float64) typeset.Rect {
	r, ok := opsBounds(ops, m)
	if !ok {
		return area
	}
	r = grow(r, pad)
	x0, y0 := max(r.X, area.X), max(r.Y, area.Y)
	x1, y1 := min(r.X+r.Width, area.X+area.Width), min(r.Y+r.Height, area.Y+area.Height)
	if x1 < x0 || y1 < y0 {
		return typeset.Rect{X: math.Inf(1), Y: math.Inf(1), Width: math.Inf(-1), Height: math.Inf(-1)}
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// runShows reports whether any part of the box of the run t, carried
// through m, lies inside shown ([pageCull]).
//
// A run's box is its glyph origins, from an em above the baseline to a
// fifth of one below, and from its first origin to an em past its last:
// the run holds no advances, so the box takes the widest glyph a run can
// end with.
func runShows(t *typeset.Text, m typeset.Matrix, shown typeset.Rect) bool {
	if len(t.Glyphs) == 0 || shown.Width <= 0 || shown.Height <= 0 {
		return false
	}
	x0, x1 := t.Glyphs[0].X, t.Glyphs[0].X
	y0, y1 := t.GlyphY(0), t.GlyphY(0)
	for i, g := range t.Glyphs[1:] {
		y := t.GlyphY(i + 1)
		x0, x1 = min(x0, g.X), max(x1, g.X)
		y0, y1 = min(y0, y), max(y1, y)
	}
	em := math.Abs(t.Size)
	box := [4]float64{t.Origin.X + x0 - em, t.Origin.Y + y0 - em, t.Origin.X + x1 + em, t.Origin.Y + y1 + em/5}
	r, ok := boundsThrough([]typeset.Point{{X: box[0], Y: box[1]}, {X: box[2], Y: box[1]}, {X: box[2], Y: box[3]}, {X: box[0], Y: box[3]}}, m)
	if !ok {
		// A matrix of non-numbers: keep the run, as before.
		return true
	}
	return r.X < shown.X+shown.Width && r.X+r.Width > shown.X && r.Y < shown.Y+shown.Height && r.Y+r.Height > shown.Y
}

// clipIn returns the part of shown the clipping path ops, carried through
// m, leaves: the intersection of shown with the path's bounds, and false
// when they share no area.
func clipIn(ops []typeset.PathOp, m typeset.Matrix, shown typeset.Rect) (typeset.Rect, bool) {
	r, ok := opsBounds(ops, m)
	if !ok {
		return shown, true
	}
	x0, y0 := max(r.X, shown.X), max(r.Y, shown.Y)
	x1, y1 := min(r.X+r.Width, shown.X+shown.Width), min(r.Y+r.Height, shown.Y+shown.Height)
	if x1 <= x0 || y1 <= y0 {
		return typeset.Rect{}, false
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}, true
}

// opsBounds returns the bounding box of the points of the path ops, its
// curves' control points included, carried through m, and false when
// there are none or a coordinate is not a finite number
// ([boundsThrough]).
func opsBounds(ops []typeset.PathOp, m typeset.Matrix) (typeset.Rect, bool) {
	x0, y0 := math.Inf(1), math.Inf(1)
	x1, y1 := math.Inf(-1), math.Inf(-1)
	n := 0
	for _, op := range ops {
		k := 0
		switch op.Kind {
		case typeset.MoveTo, typeset.LineTo:
			k = 1
		case typeset.CurveTo:
			k = 3
		case typeset.ClosePath:
		}
		for _, p := range op.P[:k] {
			x := float64(m.A*p.X) + float64(m.C*p.Y) + m.E
			y := float64(m.B*p.X) + float64(m.D*p.Y) + m.F
			if !numeric.Finite(x) || !numeric.Finite(y) {
				return typeset.Rect{}, false
			}
			x0, x1 = min(x0, x), max(x1, x)
			y0, y1 = min(y0, y), max(y1, y)
			n++
		}
	}
	if n == 0 {
		return typeset.Rect{}, false
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}, true
}

// boundsThrough returns the bounding box of pts carried through m, and
// false when there are none or a coordinate is not a finite number.
func boundsThrough(pts []typeset.Point, m typeset.Matrix) (typeset.Rect, bool) {
	if len(pts) == 0 {
		return typeset.Rect{}, false
	}
	x0, y0 := math.Inf(1), math.Inf(1)
	x1, y1 := math.Inf(-1), math.Inf(-1)
	for _, p := range pts {
		x := float64(m.A*p.X) + float64(m.C*p.Y) + m.E
		y := float64(m.B*p.X) + float64(m.D*p.Y) + m.F
		if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
			return typeset.Rect{}, false
		}
		x0, x1 = min(x0, x), max(x1, x)
		y0, y1 = min(y0, y), max(y1, y)
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}, true
}

// groupMatrix returns a group's transform, [typeset.Identity] for the zero
// value, as the writer reads it.
func groupMatrix(m typeset.Matrix) typeset.Matrix {
	if m == (typeset.Matrix{}) {
		return typeset.Identity
	}
	return m
}

// matMul returns the transform that applies a, then b.
func matMul(a, b typeset.Matrix) typeset.Matrix {
	return typeset.Matrix{
		A: float64(a.A*b.A) + float64(a.B*b.C), B: float64(a.A*b.B) + float64(a.B*b.D),
		C: float64(a.C*b.A) + float64(a.D*b.C), D: float64(a.C*b.B) + float64(a.D*b.D),
		E: float64(a.E*b.A) + float64(a.F*b.C) + b.E, F: float64(a.E*b.B) + float64(a.F*b.D) + b.F,
	}
}

// before reports a drawing side ending at end, size long, before a
// region starting at start: a side of no length, a line's, ends there
// within it.
func before(end, start, size float64) bool {
	return end < start || (size > 0 && end <= start)
}

// figureOf returns the Figure element a drawing d is read as, nil for
// one drawn as an artifact. A picture or a chart is a Figure (ISO
// 32000-1, 14.8.4.5, Table 340) carrying the description its source
// gives it, a chart without one its title, as ISO 14289-1, 7.3 asks of a
// Figure's alternate description; a picture its source does not describe
// stays a Figure without one, which only the workbook's author can give
// and a PDF/UA conversion reports. A drawing its source marks decorative,
// and one of shapes alone its source does not describe, is an artifact
// (ISO 32000-1, 14.8.2.2.2; ISO 14289-1, 7.1), as the undescribed shapes
// of a slide or a text document are. An undescribed drawing of shapes
// that shows text is a Figure carrying that text ([Drawing.Text]).
//
// With derived set, a chart its source does not describe takes the
// description [chart.AltText] derives from its model, its title first,
// in English, which the Figure states when lang, the workbook's
// language, is another ([chart.AltTextLang]). A title alone names a
// chart and says nothing of what it shows; the derived sentence keeps it
// and adds the kind, the series, the categories and the axes. A picture
// is never described so: a workbook gives a picture no caption.
func figureOf(d *Drawing, derived bool, lang string) *typeset.StructElem {
	if d.Decorative || (d.Shape && d.Alt == "" && d.Text == "") {
		return nil
	}
	if d.Shape && d.Alt == "" {
		return &typeset.StructElem{Role: "Figure", Alt: d.Text}
	}
	if derived && d.Alt == "" && d.Chart != nil && !d.Formula {
		return &typeset.StructElem{Role: "Figure", Alt: chart.AltText(d.Chart), Lang: chart.AltTextLang(lang)}
	}
	alt := d.Alt
	if alt == "" && d.Chart != nil && d.Chart.Title != nil {
		alt = strings.Join(strings.Fields(d.Chart.Title.Text), " ")
	}
	if d.Formula {
		return &typeset.StructElem{Role: "Formula", Alt: alt}
	}
	return &typeset.StructElem{Role: "Figure", Alt: alt}
}

// ShownText returns the text of the paragraphs paras as the Alt of a
// drawing's Figure repeats it ([Drawing.Text]): its white space collapsed,
// the paragraphs joined by a space, cut at a character to
// [office.MaxAltText] bytes.
func ShownText(paras []string) string {
	var sb strings.Builder
	for _, p := range paras {
		for _, w := range strings.Fields(p) {
			if sb.Len() > office.MaxAltText {
				break
			}
			if sb.Len() > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteString(w)
		}
	}
	out := sb.String()
	for len(out) > office.MaxAltText {
		_, size := utf8.DecodeLastRuneInString(out)
		out = out[:len(out)-size]
	}
	return out
}

// adopt makes parent the structure element of the fragments frags paint,
// those inside groups included, and reports whether any paints.
func adopt(frags []typeset.Fragment, parent *typeset.StructElem) bool {
	painted := false
	for _, fr := range frags {
		switch v := fr.(type) {
		case *typeset.Text:
			v.Parent, painted = parent, true
		case *typeset.Image:
			v.Parent, painted = parent, true
		case *typeset.Path:
			v.Parent, painted = parent, true
		case *typeset.Group:
			if adopt(v.Content, parent) {
				painted = true
			}
		}
	}
	return painted
}
