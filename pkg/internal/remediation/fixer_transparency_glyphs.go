package remediation

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"maps"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	gimage "github.com/gotenberg/litho/pkg/internal/graphics/image"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// glyphMaskScale is how many samples a side the explicit mask of a glyph's
// image holds for each sample of the soft mask it stands for. A mask of one
// bit has no partial opacity, so its edge is as smooth as its samples are
// fine: four a side give an emoji of 136 pixels drawn at 144 points an edge of
// 272 dpi, and at a text size one finer than any printer's.
//
// # Corpus evidence
//
//   - probe, html: a page of each of the 5,745 emoji and sequences of Noto
//     Color Emoji, 20.7 MB, weighs 20.8 MB with 2 samples a side, 24.3 with 4
//     and 32.8 with 8. At 150 dpi 0.0037, 0.0032 and 0.0032 percent of the
//     pixels stray from the source by more than 32 levels: past 4 only the
//     size grows.
const glyphMaskScale = 4

// maxGlyphMaskSamples caps the samples of the explicit masks one remediation
// writes for the images of glyphs. Anti-DoS guard, not spec-mandated: a font
// may name any number of images, each within the image budget. The 4,060
// distinct images of a whole colour emoji font take 1.1 billion. The images
// past it keep their soft mask.
const maxGlyphMaskSamples = 1 << 33

// seenMaskError is how far, in 8-bit levels, the mean coverage of an explicit
// mask over a pixel and its eight neighbours may stray from the mean opacity
// of the soft mask there before a reader sees it. The mean over the neighbours
// lets the cut run anywhere within the pixel an edge crosses.
const seenMaskError = 32

// silhouetteShare is the part of its painted area, one over this, a soft mask
// may hold of pixels past [seenMaskError] and still be a silhouette
// ([silhouette]).
const silhouetteShare = 50

// faintOpacity is the soft mask level up to which a pixel drawn over white
// paper cannot be told from the paper ([overPaper]).
const faintOpacity = 4

// glyphImages turns the soft masks of the images Type 3 glyph procedures draw
// into explicit masks (ISO 32000-1, 8.9.6.3), which ISO 19005-1, 6.4 allows
// where it forbids /SMask: a colour emoji is such a glyph. The glyphs stay
// text, in their font, under their codes.
type glyphImages struct {
	doc *document.Document
	// nums holds the images, by object number, in ascending order.
	nums []int
	// faded holds what [glyphImages.overPaper] returned for each image it
	// was asked for.
	faded map[int]*maskedImage
	// samples counts the samples of the masks of the images read.
	samples int64
}

// maskedImage is an image and the explicit mask that stands for the soft mask
// it had.
type maskedImage struct {
	image ast.PdfStream
	mask  ast.PdfStream
}

// newGlyphImages finds the images with a soft mask that the resources of the
// Type 3 fonts of doc and of their glyph procedures name, read as alloc edits
// them.
func newGlyphImages(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) (*glyphImages, error) {
	live := doc.ForkStaged(alloc.Pending())
	g := &glyphImages{doc: live, faded: make(map[int]*maskedImage)}
	pages, err := pagesOf(ctx, live)
	if err != nil {
		return g, unreadBack(ctx, doc, err)
	}
	graph, err := newResourceGraph(ctx, live, pages, pageTreeEntries(ctx, writer.NewObjAllocator(0), live, pages))
	if err != nil {
		return nil, err
	}
	for _, num := range graph.underFonts() {
		if s, ok := g.stream(ctx, num); ok && s.Dict["SMask"] != nil {
			if subtype, _ := document.ResolveName(ctx, live, s.Dict["Subtype"]); subtype == "Image" {
				g.nums = append(g.nums, num)
			}
		}
	}
	return g, nil
}

// stream returns the stream of the object num.
func (g *glyphImages) stream(ctx context.Context, num int) (ast.PdfStream, bool) {
	s, err := document.ResolveStream(ctx, g.doc, ast.PdfIndirectRef{ObjectNum: num, GenNum: g.doc.ObjectGeneration(num)})
	return s, err == nil && s.Dict != nil
}

// maskSilhouettes gives each image whose soft mask is a silhouette
// ([silhouette]) an explicit mask of the same shape, queued on alloc, and
// returns how many it gave. It draws alike over any background, so no page is
// drawn to decide. An image page content draws too takes the mask there as
// well: flattening, which runs before, has composited that content from the
// image as it was, unless it refused the page.
func (g *glyphImages) maskSilhouettes(ctx context.Context, alloc *writer.ObjAllocator) (int, error) {
	// Images that share a soft mask share the explicit one.
	masks := make(map[int]ast.PdfIndirectRef)
	n := 0
	for _, num := range g.nums {
		img, err := g.read(ctx, num)
		if err != nil {
			return 0, err
		}
		if img == nil {
			continue
		}
		cut, err := img.opacity.silhouette(ctx, img.scale)
		if err != nil {
			return 0, err
		}
		if cut == nil {
			continue
		}
		img.spread(func(a uint8) bool { return a >= 128 })
		shared, _ := img.dict["SMask"].(ast.PdfIndirectRef)
		ref, ok := masks[shared.ObjectNum]
		if !ok {
			mask, err := cut.stencil()
			if err != nil {
				return 0, err
			}
			ref = alloc.Alloc(mask)
			if shared.ObjectNum > 0 {
				masks[shared.ObjectNum] = ref
			}
		}
		stream, err := img.stream(ref)
		if err != nil {
			return 0, err
		}
		if alloc.AllocAt(num, stream) {
			n++
		}
	}
	return n, nil
}

// overPaper returns the image num composited over white by its soft mask,
// with an explicit mask of the pixels the soft mask does not leave clear, and
// false for an object that is no image of a glyph or that cannot be so
// composited. Over white paper it draws as the image does; over a colour its
// translucent parts stay white tinted.
func (g *glyphImages) overPaper(ctx context.Context, num int) (*maskedImage, bool) {
	if g == nil {
		return nil, false
	}
	if _, ok := slices.BinarySearch(g.nums, num); !ok {
		return nil, false
	}
	if m, ok := g.faded[num]; ok {
		return m, m != nil
	}
	g.faded[num] = nil
	img, err := g.read(ctx, num)
	if err != nil || img == nil || img.opacity.w != img.w || img.opacity.h != img.h || !img.expand(ctx, g.doc) {
		return nil, false
	}
	white := byte(255)
	if img.comps == 4 {
		white = 0
	}
	for i, a := range img.opacity.a {
		if a == 255 {
			continue
		}
		for k := range img.pix[i*img.comps : (i+1)*img.comps] { // fits int: within pix
			c := &img.pix[i*img.comps+k]
			*c = byte((int(*c)*int(a) + int(white)*(255-int(a)) + 127) / 255) //nolint:gosec // a mean of bytes
		}
	}
	img.spread(func(a uint8) bool { return a > faintOpacity })
	cut := newBitmap(img.w, img.h)
	for i, a := range img.opacity.a {
		if a <= faintOpacity {
			cut.set(i%img.w, i/img.w)
		}
	}
	mask, err := cut.stencil()
	if err != nil {
		g.doc.Logger.Debug("remediation: image of a glyph not composited over white", slog.Int("object", num), slog.Any("err", err))
		return nil, false
	}
	stream, err := img.stream(ast.PdfIndirectRef{})
	if err != nil {
		g.doc.Logger.Debug("remediation: image of a glyph not composited over white", slog.Int("object", num), slog.Any("err", err))
		return nil, false
	}
	g.faded[num] = &maskedImage{image: stream, mask: mask}
	return g.faded[num], true
}

// glyphImage is an image read to change its soft mask: its samples in its own
// colour space, preblending undone, and its opacity.
type glyphImage struct {
	dict        ast.PdfDict
	pix         []byte
	w, h, comps int
	// indexed says that each sample is an index into the colour table of an
	// Indexed space.
	indexed bool
	opacity *opacity
	// scale is how many samples a side its explicit mask takes for each of
	// the soft mask.
	scale int
}

// errGlyphSpace reports an image in a colour space its samples cannot be
// rewritten in.
var errGlyphSpace = errors.New("the colour space is not Indexed, nor one of gray, RGB or CMYK components")

// glyphSamples returns the samples of an image at one byte each, its /Decode
// applied, and whether they are the indices of an Indexed image.
func glyphSamples(ctx context.Context, doc *document.Document, stream ast.PdfStream) (gimage.NativeSamples, bool, error) {
	space, err := graphics.DescribeColorSpace(ctx, doc, stream.Dict["ColorSpace"])
	if err != nil {
		return gimage.NativeSamples{}, false, err
	}
	indexed := space.Family == "Indexed"
	stretch := byte(1)
	if indexed {
		// The indices read as the levels of a gray image, which are stretched
		// to eight bits. A /Decode may remap them (ISO 32000-1, 8.9.5.2).
		bits, err := document.ResolveInt(ctx, doc, stream.Dict["BitsPerComponent"])
		if _, remapped := stream.Dict["Decode"]; err != nil || remapped || bits != 1 && bits != 2 && bits != 4 && bits != 8 {
			return gimage.NativeSamples{}, false, errGlyphSpace
		}
		stretch = 255 / byte(1<<bits-1)
		stream.Dict = maps.Clone(stream.Dict)
		stream.Dict["ColorSpace"] = ast.PdfName("DeviceGray")
	}
	native, ok, err := gimage.DecodeStreamNative(ctx, doc, &document.Page{}, "glyph", stream)
	if err != nil {
		return gimage.NativeSamples{}, false, err
	}
	if n := native.Components; !ok || n != 1 && n != 3 && n != 4 {
		return gimage.NativeSamples{}, false, errGlyphSpace
	}
	if stretch > 1 {
		for i := range native.Data {
			native.Data[i] /= stretch
		}
	}
	return native, indexed, nil
}

// expand replaces the indices of an Indexed image by the colours of its table,
// in its base space (ISO 32000-1, 8.6.6.3), and reports false when that is no
// space of gray, RGB or CMYK components.
func (img *glyphImage) expand(ctx context.Context, doc *document.Document) bool {
	if !img.indexed {
		return true
	}
	cs, err := document.ResolveArray(ctx, doc, img.dict["ColorSpace"])
	if err != nil || len(cs) < 4 {
		return false
	}
	base, err := graphics.DescribeColorSpace(ctx, doc, cs[1])
	if err != nil {
		return false
	}
	switch base.Family {
	case "DeviceGray", "DeviceRGB", "DeviceCMYK", "CalGray", "CalRGB", "ICCBased":
	default:
		return false
	}
	table, err := document.ResolveObject(ctx, doc, cs[3])
	if err != nil {
		return false
	}
	var lookup []byte
	switch v := table.(type) {
	case ast.PdfString:
		lookup = []byte(v)
	case ast.PdfStream:
		if lookup, err = doc.DecodeStream(ctx, v); err != nil {
			return false
		}
	}
	n := base.Components
	size, ok := intconv.Mul(len(img.pix), n)
	if !ok || n != 1 && n != 3 && n != 4 {
		return false
	}
	pix := make([]byte, size)
	for i, index := range img.pix {
		// An index past the table reads as zero, as the decoder reads it.
		if at := int(index) * n; at+n <= len(lookup) { // fits int: at most 255 x 4
			copy(pix[i*n:], lookup[at:at+n]) // fits int: within pix
		}
	}
	img.dict = maps.Clone(img.dict)
	img.dict["ColorSpace"] = cs[1]
	img.pix, img.comps, img.indexed = pix, n, false
	return true
}

// read returns the image num, and nil for one that does not read, in a colour
// space [glyphSamples] refuses, or past the budgets: it keeps its soft mask.
// The error is the context's alone.
func (g *glyphImages) read(ctx context.Context, num int) (*glyphImage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	leave := func(why string, err error) (*glyphImage, error) {
		g.doc.Logger.Debug("remediation: soft mask of a glyph's image left", slog.Int("object", num), slog.String("why", why), slog.Any("err", err))
		return nil, ctx.Err()
	}
	stream, ok := g.stream(ctx, num)
	if !ok {
		return leave("the image does not read", nil)
	}
	smask, err := document.ResolveStream(ctx, g.doc, stream.Dict["SMask"])
	if err != nil || smask.Dict == nil {
		return leave("the soft mask does not read", err)
	}
	native, indexed, err := glyphSamples(ctx, g.doc, stream)
	if err != nil {
		return leave("the samples do not read", err)
	}
	img := &glyphImage{dict: stream.Dict, pix: native.Data, w: native.Width, h: native.Height, comps: native.Components, indexed: indexed}
	smask.Dict = gimage.SoftMaskDict(ctx, g.doc, smask.Dict, img.w, img.h)
	decoded, err := gimage.DecodeMask(ctx, g.doc, "glyph soft mask", smask)
	if err != nil {
		return leave("the soft mask does not decode", err)
	}
	gray, ok := decoded.(*image.Gray)
	if !ok || gray.Stride != gray.Rect.Dx() {
		return leave("the soft mask is not gray", nil)
	}
	img.opacity = &opacity{a: gray.Pix, w: gray.Rect.Dx(), h: gray.Rect.Dy()}
	if matte := smask.Dict["Matte"]; matte != nil && !indexed && !img.unblend(ctx, g.doc, matte) {
		return leave("the matte does not fit the image", nil)
	}
	for img.scale = glyphMaskScale; ; img.scale /= 2 {
		if img.scale == 0 {
			return leave("its explicit mask is past the image budget", nil)
		}
		if n, ok := intconv.Mul(img.opacity.w, img.scale, img.opacity.h, img.scale); ok && int64(n) <= g.doc.Limits().MaxImagePixels {
			g.samples += int64(n)
			break
		}
	}
	if g.samples > maxGlyphMaskSamples {
		return leave("the explicit masks of the document are past their cap", nil)
	}
	return img, nil
}

// unblend undoes the preblending of the samples with the /Matte of the soft
// mask, c = m + (c' - m) / a (ISO 32000-1, 11.6.5.3), and reports false when
// the matte or the soft mask does not fit the image.
func (img *glyphImage) unblend(ctx context.Context, doc *document.Document, obj ast.PdfObject) bool {
	matte, err := document.ResolveArray(ctx, doc, obj)
	if err != nil || len(matte) != img.comps || img.opacity.w != img.w || img.opacity.h != img.h {
		return false
	}
	for k := range matte {
		v, err := document.ResolveObject(ctx, doc, matte[k])
		if err != nil {
			return false
		}
		m := float64(document.Float(v) * 255)
		for i, a := range img.opacity.a {
			if a == 0 || a == 255 {
				continue
			}
			c := &img.pix[i*img.comps+k]
			*c = byte(min(max(m+float64((float64(*c)-m)*255/float64(a))+0.5, 0), 255))
		}
	}
	return true
}

// spread gives each pixel whose opacity paints refuses the colour of the
// nearest pixel it takes, across and along the diagonals, so that no viewer
// averaging the colours by themselves shows at an edge what the mask hides,
// often black.
func (img *glyphImage) spread(paints func(a uint8) bool) {
	// Steps across cost 3 and along a diagonal 4, which rank distances as
	// Euclid does to 8 percent; past what 16 bits hold any painted colour does.
	const across, diagonal, far = 3, 4, math.MaxUint16 - 4
	w, h, n := img.w, img.h, img.comps
	dist := make([]uint16, len(img.pix)/n)
	for y := range h {
		for x := range w {
			if !paints(img.opacity.at(x, y, w, h)) {
				dist[y*w+x] = far // fits int: within pix
			}
		}
	}
	// take gives pixel i the colour of its neighbour j when that is nearer.
	take := func(i, j int, step uint16) {
		if d := dist[j] + step; d < dist[i] {
			dist[i] = d
			copy(img.pix[i*n:(i+1)*n], img.pix[j*n:]) // fits int: within pix
		}
	}
	for y := range h {
		for x := range w {
			i := y*w + x // fits int: within pix
			if x > 0 {
				take(i, i-1, across)
			}
			if y > 0 {
				take(i, i-w, across)
				if x > 0 {
					take(i, i-w-1, diagonal)
				}
				if x < w-1 {
					take(i, i-w+1, diagonal)
				}
			}
		}
	}
	for y := h - 1; y >= 0; y-- {
		for x := w - 1; x >= 0; x-- {
			i := y*w + x // fits int: within pix
			if x < w-1 {
				take(i, i+1, across)
			}
			if y < h-1 {
				take(i, i+w, across)
				if x < w-1 {
					take(i, i+w+1, diagonal)
				}
				if x > 0 {
					take(i, i+w-1, diagonal)
				}
			}
		}
	}
}

// stream returns the image XObject of the samples, mask the explicit one in
// place of its soft mask and of any /Mask, which an /SMask overrides (ISO
// 32000-1, 8.9.5, Table 89).
func (img *glyphImage) stream(mask ast.PdfIndirectRef) (ast.PdfStream, error) {
	data, parms, _, err := filter.EncodeFlateSamples(img.pix, img.w, img.comps, 8, -1, 0, false)
	if err != nil {
		return ast.PdfStream{}, fmt.Errorf("encoding the image of a glyph: %w", err)
	}
	dict := make(ast.PdfDict, len(img.dict))
	for k, v := range img.dict {
		switch k {
		case "SMask", "SMaskInData", "Mask", "Decode", "Filter", "DecodeParms", "Length", "DL", "F", "FFilter", "FDecodeParms":
		default:
			dict[k] = v
		}
	}
	dict["Width"], dict["Height"], dict["BitsPerComponent"] = ast.PdfInt(img.w), ast.PdfInt(img.h), ast.PdfInt(8)
	dict["Filter"] = ast.PdfName("FlateDecode")
	if parms != nil {
		dict["DecodeParms"] = parms
	}
	if mask.ObjectNum > 0 {
		dict["Mask"] = mask
	}
	return ast.NewStream(dict, data), nil
}

// opacity is a soft mask: w x h levels in rows, 255 opaque.
type opacity struct {
	a    []uint8
	w, h int
}

// at returns the level at the centre of pixel (x, y) of an image of w x h
// pixels, over whose unit square the mask lies (ISO 32000-1, 11.6.5.3).
func (o *opacity) at(x, y, w, h int) uint8 {
	if o.w != w || o.h != h {
		x = int((2*int64(x) + 1) * int64(o.w) / (2 * int64(w))) // fits int: under o.w
		y = int((2*int64(y) + 1) * int64(o.h) / (2 * int64(h))) // fits int: under o.h
	}
	return o.a[y*o.w+x] // fits int: within a
}

// silhouette returns o cut at one half into an explicit mask of scale samples
// a side for each of its own, read between their centres by linear
// interpolation, so that an edge crosses a pixel where its opacity puts it.
//
// It returns nil when o is no silhouette, opaque inside and clear outside with
// partial levels along the edge alone: glass, smoke, a shadow or a glow, whose
// partial levels the cut would fill or drop. The test is what the cut changes:
// the levels past [seenMaskError] weigh more than one part in
// [silhouetteShare] of what o paints.
//
// # Corpus evidence
//
//   - probe, html: of the 4,060 distinct images of Noto Color Emoji, the
//     levels astray weigh at most 1.7 percent of what 3,969 paint, and 2.5
//     percent or more of what the other 91 do: magnifying glass, hourglass,
//     bubbles, drinks, steam, glows and shadows.
func (o *opacity) silhouette(ctx context.Context, scale int) (*bitmap, error) {
	w, h := o.w, o.h
	cut := newBitmap(w*scale, h*scale) // fits int: checked by read
	cells := int32(scale * scale)      //nolint:gosec // fits int: at most glyphMaskScale squared
	// off holds, for three rows of o, how far the covered cells of each
	// sample stray from its level, in 1/(255 cells), and covered those of the
	// row under way.
	var off [3][]int32
	for i := range off {
		off[i] = make([]int32, w)
	}
	covered := make([]int32, w)
	line := make([]int32, w)
	var painted, seen int64
	// judge counts the samples of row y seen astray, off holding the rows
	// around it.
	judge := func(y int) {
		rows := int32(3)
		if y == 0 {
			rows--
		}
		if y == h-1 {
			rows--
		}
		for x := range w {
			var sum, cols int32
			for i := max(x-1, 0); i <= min(x+1, w-1); i++ {
				sum += off[0][i] + off[1][i] + off[2][i]
				cols++
			}
			if bound := seenMaskError * cells * rows * cols; sum > bound || sum < -bound {
				seen++
			}
		}
	}
	// A sample of the cut lies at t/2scale from a sample of o to the next.
	full := int32(2 * scale) //nolint:gosec // at most 2 x glyphMaskScale
	half := 255 * full * full / 2
	for y := range h {
		if y%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		clear(covered)
		for sub := range scale {
			at := 2*sub + 1 - scale
			top := y
			if at < 0 {
				top--
				at += 2 * scale
			}
			above := o.a[max(top, 0)*w:][:w]     // fits int: within a
			below := o.a[min(top+1, h-1)*w:][:w] // fits int: within a
			for x := range line {
				line[x] = int32(above[x])*(full-int32(at)) + int32(below[x])*int32(at) //nolint:gosec // at is under 2 x scale
			}
			row := y*scale + sub // fits int: under h x scale
			for x := range w {
				for cell := range scale {
					t := 2*cell + 1 - scale
					left := x
					if t < 0 {
						left--
						t += 2 * scale
					}
					v := line[max(left, 0)]*(full-int32(t)) + line[min(left+1, w-1)]*int32(t) //nolint:gosec // t is under 2 x scale
					if v >= half {
						covered[x]++
					} else {
						cut.set(x*scale+cell, row) // fits int: under w x scale
					}
				}
			}
		}
		off[0], off[1], off[2] = off[1], off[2], off[0]
		for x, a := range o.a[y*w:][:w] { // fits int: within a
			painted += int64(a)
			off[2][x] = covered[x]*255 - int32(a)*cells
		}
		if y > 0 {
			judge(y - 1)
		}
	}
	off[0], off[1], off[2] = off[1], off[2], off[0]
	clear(off[2])
	judge(h - 1)
	if seen*255*silhouetteShare > painted {
		return nil, nil
	}
	return cut, nil
}

// bitmap is an explicit mask: w x h bits in rows padded to a byte, 1 where it
// masks the image out (ISO 32000-1, 8.9.6.3).
type bitmap struct {
	bits    []byte
	w, h, n int
}

// newBitmap returns a mask that masks nothing out.
func newBitmap(w, h int) *bitmap {
	n := (w + 7) / 8
	return &bitmap{bits: make([]byte, n*h), w: w, h: h, n: n} // fits int: at most the pixels the caller holds
}

// set masks out the sample (x, y).
func (b *bitmap) set(x, y int) {
	b.bits[y*b.n+x/8] |= 0x80 >> (x % 8) // fits int: within bits
}

// stencil returns the mask as an image mask (ISO 32000-1, 8.9.6.2).
func (b *bitmap) stencil() (ast.PdfStream, error) {
	data, parms, _, err := filter.EncodeFlateSamples(b.bits, b.w, 1, 1, -1, 0, false)
	if err != nil {
		return ast.PdfStream{}, fmt.Errorf("encoding the mask of a glyph's image: %w", err)
	}
	dict := ast.PdfDict{
		"Type": ast.PdfName("XObject"), "Subtype": ast.PdfName("Image"), "ImageMask": ast.PdfBool(true),
		"Width": ast.PdfInt(b.w), "Height": ast.PdfInt(b.h), "BitsPerComponent": ast.PdfInt(1),
		"Filter": ast.PdfName("FlateDecode"),
	}
	if parms != nil {
		dict["DecodeParms"] = parms
	}
	return ast.NewStream(dict, data), nil
}
