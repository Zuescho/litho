package flatten

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
	"github.com/gotenberg/litho/pkg/models"
)

// coverLevel is how far, as a share of full intensity, the page drawn whole
// may lie from the composite at a glyph's pixel for the glyph to count as
// hidden there: the composite is the page without its text, so where the two
// agree the text shows nothing. A sixteenth of the range absorbs the
// antialiasing of covering edges; a glyph that shows at all departs further.
const coverLevel = 1.0 / 16

// glyphAlpha is the coverage a pixel of the text drawn alone must reach to
// count as a glyph's: the antialiased fringe below it is no part of what a
// reader sees of the text.
const glyphAlpha = 0.25

// approxLevel is how far, as a share of full intensity, the text drawn over
// the composite may lie from the page drawn whole at a visible glyph pixel
// before the pixel counts as approximated: a quarter of the range, the render
// cell's channel tolerance.
const approxLevel = 64.0 / 255

// maxCoverRects bounds the rectangles one overpaint's clipping path holds.
// Anti-DoS guard, not spec-mandated: a covered area of scattered glyph
// pixels gives a rectangle per run, and a page of millions would write a clip
// of millions. 4096 holds the runs of a paragraph partly covered at 300 dpi;
// past it the text is left above the image and counted as approximated.
const maxCoverRects = 4096

// coverage keeps hidden what transparent content drawn later covered in the
// source. ISO 32000-1, 8.2 paints in content order, and a region's image
// holds what a unit drawn after a text object painted over it (11.4), while
// the text stays above the image (the R4 decision). Where the text did not
// show in the source, the image is drawn again after it, clipped to the
// glyph pixels it covered, so they stay hidden as they were. Which pixels
// those are is read from three renderings at the composite's resolution:
// the composite, the page drawn whole, and its text drawn alone
// ([flattener.classifyBand]), each pixel's class kept in classes. The text
// drawn alone is drawn as the output draws it ([page.Options.NoTransparency]):
// a glyph its group or its soft mask left out of the page has its pixels
// there, and stays hidden with the rest. Both draw a glyph of a font the
// document does not embed as its whole box ([page.Options.SolidPlaceholders]):
// a reader holding the font inks anywhere inside it, where litho's hollow
// frame would keep only the frame hidden.
//
// # Corpus evidence
//
//   - pdfjs issue19319.pdf: converting the three renderings of each of its
//     33 flattened CMYK pages to sRGB took 9.5 s of the 75 s of CPU its
//     flattening took; reading the pixels of the text units alone takes
//     about 3 s.
//   - pdfjs perf_transparency_group_stacks.pdf: labels inside groups drawn
//     under a soft mask that hides them came back opaque, 6,075 pixels of
//     484,704 apart from the source at 72 dpi, while the text drawn alone
//     carried its groups' transparency.
//   - pdfjs issue19319.pdf: drawing the page whole at the glyph pixels alone
//     took its flattening from 43 s to 38 s of CPU, and reading each area
//     the text units share once, from 38 s to 37 s.
type coverage struct {
	f *flattener
	g page.Geometry
	// classes holds the class of each page pixel the regions read
	// ([composited.classes]), nil when they read none, and grown is scratch
	// the units share.
	classes *classMap
	grown   []bool
	// areas keeps what [coverage.read] found, by area.
	areas map[image.Rectangle]readArea
	// holes are disjoint boxes, in default user space, no overpaint draws
	// in: [Redaction]'s regions, whose content the redaction removes.
	holes []Rect
}

// glyphPixels returns the pixels whose class region r's covered units read
// ([coverage.read]): each unit's pixels within the pixels px of r's image.
func glyphPixels(a *Analysis, g page.Geometry, r Region, px image.Rectangle) []image.Rectangle {
	var out []image.Rectangle
	for _, u := range coveredUnits(a, r) {
		if p := unitPixels(a, g, u).Intersect(px); !p.Empty() {
			out = append(out, p)
		}
	}
	return out
}

// classifyBand sets the class of every pixel of want within band, the rows of
// the page comp, the composite drawn there, covers: it draws the page's text
// alone over band, keeps its colour at the glyph pixels of want, lets go of
// it, then draws the page whole at the glyph pixels of the units the regions
// keep hidden ([page.Options.Within]), its other pixels costing nothing. So
// it holds two renderings of band at once, the composite and the page whole.
// window is the band as [page.Options.Window] takes it, empty for the whole
// page.
func (f *flattener) classifyBand(ctx context.Context, pg *document.Page, a *Analysis, g page.Geometry, dpi float64, comp *page.Result, band, window image.Rectangle, want []image.Rectangle, classes *classMap, shared *page.Shared) error {
	budget := limits.WithDefaults(f.doc.Limits()).MaxRenderPixels
	text, _, err := page.RenderGroup(ctx, f.doc, pg, page.Options{DPI: dpi, Omit: models.RenderPaths | models.RenderImages | models.RenderShadings | models.RenderAnnotations, NoTransparency: true, GroupSpace: true, DefaultGroupSpace: f.deviceSpace(ctx, pg), Shared: shared, Pool: f.pool, Overprint: f.overprint, SolidPlaceholders: true, WholePixels: true, Window: window})
	if err != nil {
		return fmt.Errorf("rendering the page's text at %v dpi: %w", dpi, err)
	}
	size := comp.Group.Bounds().Size()
	if text.Group.Bounds().Size() != size {
		text.Release(f.pool)
		return fmt.Errorf("%w: renderings of the page at %v dpi differ in size", ErrTooComplex, dpi)
	}
	textPx := text.Group.RGBReader()
	within, err := surface.NewMask(size.X, size.Y, budget)
	if err != nil {
		text.Release(f.pool)
		return fmt.Errorf("%w: the glyph pixels of the page at %v dpi: %w", ErrTooComplex, dpi, err)
	}
	// The units' boxes overlap, often as large as the page: they are marked
	// first, and each marked pixel read once.
	local := image.Rect(0, 0, size.X, size.Y)
	var units image.Rectangle
	for _, r := range a.Regions {
		for _, u := range coveredUnits(a, r) {
			px := unitPixels(a, g, u).Intersect(band).Sub(band.Min).Intersect(local)
			units = units.Union(px)
			for y := px.Min.Y; y < px.Max.Y; y++ {
				row := within.A[y*size.X+px.Min.X : y*size.X+px.Max.X]
				for x := range row {
					row[x] = 1
				}
			}
		}
	}
	for y := units.Min.Y; y < units.Max.Y; y++ {
		for x := units.Min.X; x < units.Max.X; x++ {
			if i := y*size.X + x; within.A[i] != 0 && belowGlyphAlpha(textPx.Alpha(x, y)) {
				within.A[i] = 0
			}
		}
	}
	// The text's colour at the glyph pixels whose class is asked for is kept,
	// and the rendering let go of: the page drawn whole takes its place.
	var glyphs []glyphPixel
	done := make([]bool, size.X*size.Y) // fits int: a band of the page raster (<= MaxRenderPixels), checked by surface.NewMask above
	for _, rect := range want {
		rect = rect.Intersect(band)
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			for x := rect.Min.X; x < rect.Max.X; x++ {
				lx, ly := x-band.Min.X, y-band.Min.Y
				// A pixel of two areas is read once.
				if done[ly*size.X+lx] {
					continue
				}
				done[ly*size.X+lx] = true
				if !(textPx.Alpha(lx, ly) >= glyphAlpha) {
					continue
				}
				tr, tg, tb, ta := textPx.At(lx, ly)
				glyphs = append(glyphs, glyphPixel{x: lx, y: ly, c: [4]float32{tr, tg, tb, ta}})
			}
		}
	}
	text.Release(f.pool)
	if len(glyphs) == 0 {
		return nil
	}
	whole, _, err := page.RenderGroup(ctx, f.doc, pg, page.Options{DPI: dpi, Background: [4]float32{1, 1, 1, 1}, Omit: models.RenderAnnotations, GroupSpace: true, DefaultGroupSpace: f.deviceSpace(ctx, pg), Within: within, Shared: shared, Pool: f.pool, Overprint: f.overprint, SolidPlaceholders: true, WholePixels: true, Window: window})
	if err != nil {
		return fmt.Errorf("rendering the page whole at %v dpi: %w", dpi, err)
	}
	defer whole.Release(f.pool)
	if whole.Group.Bounds().Size() != size {
		return fmt.Errorf("%w: renderings of the page at %v dpi differ in size", ErrTooComplex, dpi)
	}
	wholePx, compPx := whole.Group.RGBReader(), comp.Group.RGBReader()
	for _, p := range glyphs {
		wr, wg, wb, _ := wholePx.At(p.x, p.y)
		cr, cg, cb, _ := compPx.At(p.x, p.y)
		classes.set(p.x+band.Min.X, p.y+band.Min.Y, classify(p.c, [3]float32{wr, wg, wb}, [3]float32{cr, cg, cb}))
	}
	return nil
}

// glyphPixel is the text drawn alone at a glyph pixel whose class is asked
// for: its place in the band and its colour.
type glyphPixel struct {
	x, y int
	c    [4]float32
}

// coveredUnits returns the units showing text whose glyphs region r may
// keep hidden: those r's last transparent unit follows, and the forms
// holding text r removes.
func coveredUnits(a *Analysis, r Region) []int {
	var units []int
	for _, u := range r.Text {
		if u < r.Last && a.Units[u].Kind == KindText {
			units = append(units, u)
		}
	}
	for _, u := range r.Removed {
		if a.Units[u].HasText && a.Units[u].Kind == KindForm {
			units = append(units, u)
		}
	}
	return units
}

// unitPixels returns the device pixels unit u's box touches under g, with a
// pixel of margin for the antialiasing of its glyphs.
func unitPixels(a *Analysis, g page.Geometry, u int) image.Rectangle {
	dev := transformRect(g.Matrix, a.Units[u].Box)
	return image.Rect(int(math.Floor(dev.MinX))-1, int(math.Floor(dev.MinY))-1, int(math.Ceil(dev.MaxX))+1, int(math.Ceil(dev.MaxY))+1)
}

// hideCovered draws region r's image again after each unit showing text that r's
// last transparent unit follows, clipped to the glyph pixels the source did
// not show, and returns how many such units stay visible under transparency
// that the image no longer draws over them.
func (c *coverage) hideCovered(ctx context.Context, a *Analysis, r Region, img regionImg, edit func(int) *opEdit) (int, error) {
	units := coveredUnits(a, r)
	if len(units) == 0 {
		return 0, nil
	}
	transparent := make(map[int]bool, len(a.TransparentText))
	for _, u := range a.TransparentText {
		transparent[u] = true
	}
	for _, u := range units {
		if a.Units[u].textTransparent {
			transparent[u] = true
		}
	}
	approximated := 0
	for _, u := range units {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		px := unitPixels(a, c.g, u).Intersect(img.px)
		if px.Empty() {
			continue
		}
		rects, bad := c.covered(px, transparent[u])
		if len(rects) > maxCoverRects {
			rects, bad = nil, true
		}
		if bad {
			approximated++
		}
		if len(rects) == 0 {
			continue
		}
		e := edit(a.Units[u].Last)
		e.after = append(e.after, c.overpaint(a.positions[a.Units[u].Last+1], rects, img)...)
	}
	return approximated, nil
}

// covered returns the rectangles of px, in device pixels, holding the glyph
// pixels the source page does not show, and whether the visible glyph pixels
// drawn over the composite differ from the source past approxLevel, which
// transparent text, counted already, is spared.
func (c *coverage) covered(px image.Rectangle, transparentText bool) ([]image.Rectangle, bool) {
	// Units whose boxes cover the same pixels, as the page's own often do,
	// read them once.
	got, ok := c.areas[px]
	if !ok {
		got = c.read(px)
		if c.areas == nil {
			c.areas = make(map[image.Rectangle]readArea)
		}
		c.areas[px] = got
	}
	return got.rects, !transparentText && got.bad >= 4 && got.bad*20 > got.visible
}

// readArea is what [coverage.read] finds in an area of the page.
type readArea struct {
	rects        []image.Rectangle
	visible, bad int
}

// read returns the rectangles of px holding the glyph pixels the source page
// does not show, and counts the visible glyph pixels and those of them the
// text drawn over the composite draws past approxLevel.
func (c *coverage) read(px image.Rectangle) readArea {
	if c.classes == nil {
		return readArea{}
	}
	var got readArea
	hidden := 0
	for y := px.Min.Y; y < px.Max.Y; y++ {
		for x := px.Min.X; x < px.Max.X; x++ {
			switch c.classes.at(x, y) {
			case pixelHidden:
				hidden++
			case pixelVisible:
				got.visible++
			case pixelApproximated:
				got.visible++
				got.bad++
			}
		}
	}
	switch {
	case hidden == 0:
	case got.visible == 0:
		got.rects = []image.Rectangle{px}
	default:
		if n := px.Dx() * px.Dy(); len(c.grown) < n { // fits int: px within the page raster: <= MaxRenderPixels, flattener.composite
			c.grown = make([]bool, n)
		}
		got.rects = c.runs(px)
	}
	return got
}

// The classes of a page pixel [classify] tells apart.
const (
	// pixelHidden is a glyph pixel the source page does not show. The class
	// 0 is a pixel holding no glyph of the text drawn alone that the regions
	// read.
	pixelHidden uint8 = iota + 1
	// pixelVisible is a glyph pixel the source shows, which the text drawn
	// over the composite draws within approxLevel, and pixelApproximated
	// one it draws further off.
	pixelVisible
	pixelApproximated
)

// classMap holds the class of each pixel of a page w pixels wide, four to a
// byte: a page is drawn a band at a time, and its classes are what it holds
// whole.
type classMap struct {
	w    int
	bits []uint8
}

// newClassMap returns a map of w x h pixels holding no glyph.
func newClassMap(w, h int) *classMap {
	return &classMap{w: w, bits: make([]uint8, (w*h+3)/4)} // fits int: a page raster (<= MaxRenderPixels <= MaxInt/16), checked in int64 by flattener.composite
}

// at returns the class of pixel (x, y).
func (m *classMap) at(x, y int) uint8 {
	i := y*m.w + x // fits int: inside the page raster, newClassMap
	return m.bits[i/4] >> (i % 4 * 2) & 3
}

// set gives pixel (x, y), which holds no glyph yet, the class c.
func (m *classMap) set(x, y int, c uint8) {
	i := y*m.w + x // fits int: inside the page raster, newClassMap
	m.bits[i/4] |= c << (i % 4 * 2)
}

// classify returns the class of a glyph pixel from the text drawn alone
// there, t, premultiplied with its alpha, the page drawn whole, w, and the
// composite, c.
func classify(t [4]float32, w, c [3]float32) uint8 {
	tr, tg, tb, ta := t[0], t[1], t[2], t[3]
	wr, wg, wb := w[0], w[1], w[2]
	cr, cg, cb := c[0], c[1], c[2]
	// The text drawn over the composite, source over (11.3.3).
	keep := 1 - ta
	switch {
	case max(abs32(wr-cr), abs32(wg-cg), abs32(wb-cb)) <= coverLevel:
		return pixelHidden
	case max(abs32(tr+float32(cr*keep)-wr), abs32(tg+float32(cg*keep)-wg), abs32(tb+float32(cb*keep)-wb)) > approxLevel:
		return pixelApproximated
	}
	return pixelVisible
}

// runs returns the rectangles holding the hidden pixels of px, each grown by
// a pixel onto pixels no visible glyph holds, so the antialiased edge of a
// hidden glyph is covered too: runs along each row, the same run on
// consecutive rows joined into one rectangle.
func (c *coverage) runs(px image.Rectangle) []image.Rectangle {
	w, h := px.Dx(), px.Dy()
	grown := c.grown[:w*h] // fits int: px within the page raster, coverage.read
	clear(grown)
	for y := range h {
		for x := range w {
			if c.classes.at(px.Min.X+x, px.Min.Y+y) != pixelHidden {
				continue
			}
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if nx < 0 || ny < 0 || nx >= w || ny >= h {
						continue
					}
					if cl := c.classes.at(px.Min.X+nx, px.Min.Y+ny); cl != pixelVisible && cl != pixelApproximated {
						grown[ny*w+nx] = true
					}
				}
			}
		}
	}
	var out []image.Rectangle
	open := make(map[[2]int]int)
	for y := range h {
		next := make(map[[2]int]int)
		for x := 0; x < w; {
			if !grown[y*w+x] {
				x++
				continue
			}
			x0 := x
			for x < w && grown[y*w+x] {
				x++
			}
			key := [2]int{x0, x}
			if k, ok := open[key]; ok {
				out[k].Max.Y = px.Min.Y + y + 1
				next[key] = k
				continue
			}
			out = append(out, image.Rect(px.Min.X+x0, px.Min.Y+y, px.Min.X+x, px.Min.Y+y+1))
			next[key] = len(out) - 1
		}
		open = next
	}
	return out
}

// overpaint returns the operators that draw img again at pos, clipped to
// rects, device pixel rectangles, in default user space with the CTM in
// force there undone. Outside marked content the image is an artifact, as
// [flattener.drawImage] draws it.
func (c *coverage) overpaint(pos position, rects []image.Rectangle, img regionImg) []byte {
	inv, ok := c.g.Matrix.Invert()
	if !ok {
		return nil
	}
	var b strings.Builder
	b.WriteString("\n")
	artifact := pos.marked == 0 && (c.f == nil || !c.f.unmarked)
	if artifact {
		b.WriteString("/Artifact BMC\n")
	}
	b.WriteString("q\n")
	if pos.ctm != geom.Identity {
		if back, ok := pos.ctm.Invert(); ok {
			b.WriteString(matrixOperands(back) + " cm\n")
		}
	}
	c.f.setOpaque(&b, pos)
	var reach image.Rectangle
	for _, r := range rects {
		reach = reach.Union(r)
		u := transformRect(inv, Rect{float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y)})
		for _, v := range []float64{u.MinX, u.MinY, u.MaxX - u.MinX, u.MaxY - u.MinY} {
			b.WriteString(number(v) + " ")
		}
		b.WriteString("re\n")
	}
	// Only the tiles holding a pixel of the clip draw anything under it.
	var tiles []tileImg
	for _, t := range img.tiles {
		if t.px.Overlaps(reach) {
			tiles = append(tiles, t)
		}
	}
	b.WriteString("W n\n")
	if len(c.holes) > 0 {
		// A second clip narrows the first (ISO 32000-2, 8.5.4): an outer box
		// holding the glyph pixels, the holes cut out by the even-odd rule.
		outer := transformRect(inv, Rect{float64(reach.Min.X), float64(reach.Min.Y), float64(reach.Max.X), float64(reach.Max.Y)}).Outset(1)
		for _, r := range append([]Rect{outer}, c.holes...) {
			for _, v := range []float64{r.MinX, r.MinY, r.MaxX - r.MinX, r.MaxY - r.MinY} {
				b.WriteString(number(v) + " ")
			}
			b.WriteString("re\n")
		}
		b.WriteString("W* n\n")
	}
	b.WriteString(drawTiles(tiles) + "Q\n")
	if artifact {
		b.WriteString("EMC\n")
	}
	return []byte(b.String())
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// belowGlyphAlpha reports whether a, the coverage of a pixel of the text drawn
// alone, falls short of [glyphAlpha]. A NaN coverage falls short.
func belowGlyphAlpha(a float32) bool {
	return a < glyphAlpha || math.IsNaN(float64(a))
}
