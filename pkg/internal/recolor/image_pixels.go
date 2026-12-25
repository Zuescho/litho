package recolor

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"maps"
	"math"
	"math/bits"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/filter"
	pdfimage "github.com/gotenberg/litho/pkg/internal/graphics/image"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/imgpaint"
)

// memoBits caps the table a pixel conversion remembers colours in at 65536
// slots, and an image of fewer pixels gets a table no larger than its pixel
// count rounded up to a power of two. Anti-DoS guard, not spec-mandated: the
// table is direct-mapped and never grows, so an image of a million distinct
// colours costs a million conversions and at most a megabyte, while the
// colours of a flat illustration and most of a photograph's fit. It is not
// the renderer's colour memo (colorconv's memoBits, 4096 slots), which
// serves the few colours of one page's operators, not an image's pixels.
//
// # Corpus evidence
//
//   - pdfjs issue17289.pdf: its six JPEG 2000 photographs, 1.9 to 7.9
//     megapixels, hold 30014 to 128930 distinct colours each, of which 4096
//     slots catch 80 to 87% of the pixels and 65536 slots 95 to 98%.
const memoBits = 16

// memoMultiplier spreads a pixel's key over the memo's slots: the slot is
// the top bits of their product, Fibonacci hashing (Knuth, TAOCP vol. 3,
// 6.4), 2^64 over the golden ratio, so every bit of the key reaches the
// top bits.
//
// # Corpus evidence
//
//   - pdfjs issue17289.pdf: the FNV-1a step it replaces, a multiplication
//     by a 40-bit prime, left the blue sample of an RGB key out of the top
//     bits, and 4096 slots caught 18 to 39% of the pixels, not 80 to 87%.
const memoMultiplier = 0x9E3779B97F4A7C15

// sampleEntries are the image dictionary entries that describe the samples
// as stored, which a re-encoded image replaces (ISO 32000-1, 8.9.5, Table
// 89, and 7.3.8.2, Table 5).
var sampleEntries = []ast.PdfName{"Filter", "DecodeParms", "Decode", "Length", "BitsPerComponent", "ColorSpace", "SMaskInData", "DL"}

// convertPixels converts an image's samples one pixel at a time and
// re-encodes them losslessly under FlateDecode, or, under
// [ImageConfig.JPEGQuality], a DCTDecode or JPXDecode source as JPEG (see
// [Images.encodeJPEG] and [Images.jpegSource]). An image of one component at 8 bits or fewer is
// converted by its colour table instead, see [Images.convertToIndexed].
//
// The samples are read as the filters leave them, not through the image
// decoder's sRGB reading, and each pixel's components are taken through the
// /Decode array, which is folded into the result and dropped (8.9.5.2). The
// result has 16 bits a component when the source has 16, and 8 otherwise. A
// /SMask is kept, its /Matte converted with the samples (11.6.5.3). A
// colour-key /Mask compares the source samples, which the converted ones are
// not, so it is replaced by the stencil mask it describes (8.9.6.4, 8.9.6.3).
func (im *Images) convertPixels(ctx context.Context, label ast.PdfName, stream ast.PdfStream, sp imageSpace, resources, page ast.PdfDict, inline bool) (ast.PdfStream, ImageOutcome, error) {
	dict := stream.Dict
	if inline && im.cfg.InlineSpace == nil {
		return stream, ImageUnchanged, fmt.Errorf("%w: an inline image cannot name the target space", ErrImageNotConverted)
	}
	w64, h64, past, err := im.imageSides(ctx, dict)
	if err != nil {
		return stream, ImageUnchanged, err
	}
	if past {
		return im.convertPixelsByRows(ctx, label, stream, sp, resources, page, inline, w64, h64)
	}
	ctx, release, err := limits.HoldImage(ctx, w64, h64, limits.ReencodeCost)
	if err != nil {
		return stream, ImageUnchanged, err
	}
	defer release()
	width, height := intconv.Clamp(w64), intconv.Clamp(h64)
	dataMask, err := im.readSMaskInData(ctx, stream, width, height)
	if err != nil {
		return stream, ImageUnchanged, err
	}
	filterName := lastFilter(ctx, im.doc, dict)
	bpc := 8
	if filterName != "DCTDecode" && filterName != "JPXDecode" {
		v, err := document.ResolveInt(ctx, im.doc, dict["BitsPerComponent"])
		if err != nil {
			return stream, ImageUnchanged, fmt.Errorf("%w: /BitsPerComponent: %w", ErrImageNotConverted, err)
		}
		bpc = intconv.Clamp(v)
	}
	readable := func() error {
		raw, err := readRawSamples(ctx, im.doc, stream, width, height, 1, bpc)
		if err == nil && len(raw.data) == 0 {
			err = fmt.Errorf("the samples hold no byte of the %dx%d image", width, height)
		}
		return err
	}
	if out, ok, err := im.convertToIndexed(ctx, stream, sp, resources, page, inline, filterName, bpc, readable); err != nil {
		return stream, ImageUnchanged, err
	} else if ok {
		return out, ImageConverted, nil
	}
	// Held whole, the samples padded to the image's rows and the converted
	// ones each stay within the stream budget, as they do read by rows:
	// past it, a short stream of many components would pad to up to 64
	// bytes a pixel of the pixel budget.
	if im.wholePastStreamBudget(w64, h64, sp.comps, bpc) {
		return im.convertPixelsByRows(ctx, label, stream, sp, resources, page, inline, w64, h64)
	}
	raw, err := readRawSamples(ctx, im.doc, stream, width, height, sp.comps, bpc)
	if err != nil {
		return stream, ImageUnchanged, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	if filterName == "DCTDecode" {
		if sp, raw, err = measureDCT(sp, raw); err != nil {
			return stream, ImageUnchanged, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
		}
	}
	// A sample the data lacks is zero (see [rawSamples.padded]).
	raw = raw.padded()
	if raw.rows == 0 {
		return stream, ImageUnchanged, fmt.Errorf("%w: the samples hold no byte of the %dx%d image", ErrImageNotConverted, width, height)
	}
	if dataMask != nil && dataMask.Premultiplied {
		// The JPXDecode filter hands on 8 bits a component (7.4.9), the
		// data's samples before /Decode, which maps them afterwards.
		pdfimage.Unpremultiply(raw.data, dataMask.Alpha, width*raw.rows, raw.comps)
	}
	dec := imageDecode(ctx, im.doc, dict, raw.comps, sp.decodeDefault(raw.bpc))
	conv, err := im.cfg.Colors.Converter(ctx, sp.obj, resources, page, im.imageIntent(ctx, dict))
	if err != nil {
		return stream, ImageUnchanged, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	matte, err := im.readMatte(ctx, label, dict, raw.comps, width, height)
	if err != nil {
		return stream, ImageUnchanged, err
	}

	outBPC := 8
	if raw.bpc == 16 {
		outBPC = 16
	}
	px := pixelConverter{conv: conv, raw: raw, dec: dec, maps: decodeMaps(dec, raw.comps, raw.bpc), tc: im.cfg.Components, outBytes: outBPC / 8}
	if matte != nil {
		px.matte = matte
		px.matteTarget = make([]float64, px.tc)
		conv.Convert(matte.color, px.matteTarget)
	}
	out, err := px.run(ctx)
	if err != nil {
		return stream, ImageUnchanged, err
	}
	encoded, parms, outFilter, err := im.encodeImage(ctx, out, width, height, px.tc, outBPC, filterName, outBPC == 8 && im.jpegSource(ctx, stream, filterName))
	if err != nil {
		return stream, ImageUnchanged, err
	}

	newDict := im.convertedDict(dict, inline, outBPC, outFilter, parms)
	if err := im.attachDataMask(newDict, dataMask, width, height); err != nil {
		return stream, ImageUnchanged, err
	}
	if err := im.rewriteMasks(ctx, newDict, matte, px.matteTarget, colourKeyOf(label, raw, im.doc.Limits().MaxImagePixels)); err != nil {
		return stream, ImageUnchanged, err
	}
	im.recordSize(ctx, stream, filterName, len(encoded))
	return ast.NewStream(newDict, encoded), ImageConverted, nil
}

// dimensions reads an image's /Width and /Height and holds them to the
// document's pixel budget.
func (im *Images) dimensions(ctx context.Context, dict ast.PdfDict) (int, int, error) {
	w, h, past, err := im.imageSides(ctx, dict)
	if err != nil {
		return 0, 0, err
	}
	if past {
		return 0, 0, im.pastBudget(w, h, "")
	}
	return intconv.Clamp(w), intconv.Clamp(h), nil
}

// imageSides reads an image's /Width and /Height, refusing a side that is
// not positive, and reports whether the image is past the document's pixel
// budget.
func (im *Images) imageSides(ctx context.Context, dict ast.PdfDict) (int64, int64, bool, error) {
	w, err := document.ResolveInt(ctx, im.doc, dict["Width"])
	if err != nil {
		return 0, 0, false, fmt.Errorf("%w: /Width: %w", ErrImageNotConverted, err)
	}
	h, err := document.ResolveInt(ctx, im.doc, dict["Height"])
	if err != nil {
		return 0, 0, false, fmt.Errorf("%w: /Height: %w", ErrImageNotConverted, err)
	}
	if w <= 0 || h <= 0 {
		return 0, 0, false, im.pastBudget(int64(w), int64(h), "")
	}
	return int64(w), int64(h), int64(w) > im.doc.Limits().MaxImagePixels/int64(h), nil
}

// wholePastStreamBudget reports whether converting an image of w x h
// pixels of comps components at bpc bits whole would hold its samples,
// padded to its rows, or the converted ones past the stream budget,
// models.Limits.MaxStreamBytes, which [Images.convertPixelsByRows] holds
// them to.
func (im *Images) wholePastStreamBudget(w, h int64, comps, bpc int) bool {
	outBytes := int64(1)
	switch bpc {
	case 1, 2, 4, 8:
	case 16:
		outBytes = 2
	default:
		return false // a depth Table 89 does not permit is refused as it is read
	}
	maxStream := im.doc.Limits().MaxStreamBytes
	rowBytes := (w*int64(comps*bpc) + 7) / 8 // fits int: comps <= 32 (maxImageComponents), bpc <= 16 (the switch above); in int64, w <= MaxImagePixels
	pixelBytes := int64(im.cfg.Components) * outBytes
	return rowBytes > maxStream/h || w*pixelBytes > maxStream/h // in int64: w <= MaxImagePixels, Components <= 32 (NewImages)
}

// pastBudget returns the error of an image of w x h pixels refused at the
// pixel budget, why naming what keeps it from being read by rows. An image
// within the pixel budget comes to be read by rows for the bytes it would
// hold whole ([Images.wholePastStreamBudget]), and its error says so. The
// error matches the one of the budget the caller can raise.
func (im *Images) pastBudget(w, h int64, why string) error {
	if why != "" {
		why = ", " + why
	}
	lim := im.doc.Limits()
	switch {
	case w <= 0 || h <= 0:
		return fmt.Errorf("%w: %dx%d pixels%s", ErrImageNotConverted, w, h, why)
	case w <= lim.MaxImagePixels/h:
		return fmt.Errorf("%w: %w: %dx%d pixels held whole, more than %d bytes%s", ErrImageNotConverted, filter.ErrDecompressionBomb, w, h, lim.MaxStreamBytes, why)
	default:
		return fmt.Errorf("%w: %w: %dx%d is more than %d pixels%s", ErrImageNotConverted, filter.ErrImageTooLarge, w, h, lim.MaxImagePixels, why)
	}
}

// convertedDict returns a copy of dict describing converted samples of bpc
// bits a component in the target space, under filter and parms.
func (im *Images) convertedDict(dict ast.PdfDict, inline bool, bpc int, filter ast.PdfName, parms ast.PdfDict) ast.PdfDict {
	newDict := maps.Clone(dict)
	for _, key := range sampleEntries {
		delete(newDict, key)
	}
	newDict["ColorSpace"] = im.cfg.Space
	if inline {
		newDict["ColorSpace"] = im.cfg.InlineSpace
	}
	newDict["BitsPerComponent"] = ast.PdfInt(bpc)
	newDict["Filter"] = filter
	if parms != nil {
		newDict["DecodeParms"] = parms
	}
	return newDict
}

// measureDCT takes a JPEG's component count from its decoded samples, as
// the image decoder does: the codestream, not the dictionary, says how many
// components it holds, and a greyscale JPEG declared DeviceRGB is common. A
// count that differs from the space's reads in the device space of that
// count; a Lab JPEG keeps its space.
func measureDCT(sp imageSpace, raw rawSamples) (imageSpace, rawSamples, error) {
	pixels := raw.width * raw.height // fits int: width*height <= MaxImagePixels, checked by imageSides (not past)
	if len(raw.data)%pixels != 0 {
		return sp, raw, fmt.Errorf("the decoded JPEG is %d bytes, not whole pixels of %dx%d", len(raw.data), raw.width, raw.height)
	}
	n := len(raw.data) / pixels
	if n == sp.comps {
		return sp, raw, nil
	}
	device := map[int]ast.PdfName{1: familyGray, 3: familyRGB, 4: familyCMYK}[n]
	if device == "" || sp.family == familyLab {
		return sp, raw, fmt.Errorf("the decoded JPEG holds %d components a pixel for a space of %d", n, sp.comps)
	}
	raw.comps = n
	raw.rows = raw.height
	return imageSpace{obj: device, family: device, comps: n, ranges: unitRanges(n)}, raw, nil
}

// matteData is a soft mask's /Matte (ISO 32000-1, 11.6.5.3): the colour the
// image's samples were preblended with, in the image's space, and the mask's
// opacity per pixel when its grid is the image's.
type matteData struct {
	ref   ast.PdfObject
	mask  ast.PdfStream
	color []float64
	alpha []uint8
}

// readMatte reads the /Matte of an image's soft mask, or returns nil when it
// has none.
func (im *Images) readMatte(ctx context.Context, label ast.PdfName, dict ast.PdfDict, comps, width, height int) (*matteData, error) {
	ref, ok := dict["SMask"]
	if !ok {
		return nil, nil
	}
	resolved, err := document.ResolveObject(ctx, im.doc, ref)
	if err != nil {
		return nil, fmt.Errorf("%w: its soft mask: %w", ErrImageNotConverted, err)
	}
	mask, isStream := resolved.(ast.PdfStream)
	if !isStream || mask.Dict == nil {
		// /SMask /None, or anything that is no stream, masks nothing.
		return nil, nil
	}
	obj, ok := mask.Dict["Matte"]
	if !ok {
		return nil, nil
	}
	arr, err := document.ResolveArray(ctx, im.doc, obj)
	if err != nil || len(arr) != comps {
		return nil, fmt.Errorf("%w: its soft mask's /Matte does not hold the %d components of its space", ErrImageNotConverted, comps)
	}
	m := &matteData{ref: ref, mask: mask, color: make([]float64, comps)}
	for i, v := range arr {
		r, err := document.ResolveObject(ctx, im.doc, v)
		if err != nil {
			return nil, fmt.Errorf("%w: /Matte: %w", ErrImageNotConverted, err)
		}
		m.color[i] = document.Float(r)
	}
	// 11.6.5.3 requires a mask with /Matte to have the image's dimensions.
	// One that does not is converted without undoing the preblending.
	img, err := pdfimage.DecodeMask(ctx, im.doc, label+" soft mask", mask)
	if err != nil {
		return nil, fmt.Errorf("%w: its soft mask: %w", ErrImageNotConverted, err)
	}
	if b := img.Bounds(); b.Dx() == width && b.Dy() == height {
		m.alpha = grayPlane(img)
	}
	return m, nil
}

// grayPlane returns the grey level of each pixel of img, rows top to bottom.
func grayPlane(img image.Image) []uint8 {
	b := img.Bounds()
	out := make([]uint8, 0, b.Dx()*b.Dy()) // fits int: Dx*Dy <= MaxImagePixels, checked by validateImageDimensions (DecodeMask)
	g, isGray := img.(*image.Gray)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if isGray {
			i := g.PixOffset(b.Min.X, y)
			out = append(out, g.Pix[i:i+b.Dx()]...)
			continue
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			out = append(out, color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y)
		}
	}
	return out
}

// colourKey returns the stencil mask a colour-key /Mask of ranges keys
// describes over an image's samples, compressed under FlateDecode with its
// width and height, or false when no sample falls in the ranges. Its error
// wraps [ErrImageNotConverted].
type colourKey func(keys []int) (stencil []byte, width, height int, masked bool, err error)

// colourKeyOf is the [colourKey] of raw, samples held whole.
func colourKeyOf(label ast.PdfName, raw rawSamples, maxPixels int64) colourKey {
	return func(keys []int) ([]byte, int, int, bool, error) {
		plane, err := imgpaint.ColorKey(raw.data, raw.width, raw.height, raw.comps, raw.bpc, keys, maxPixels)
		if err != nil {
			return nil, 0, 0, false, fmt.Errorf("%w: %s colour key: %w", ErrImageNotConverted, label, err)
		}
		stencil, masked := packStencil(plane)
		if !masked {
			return nil, 0, 0, false, nil
		}
		compressed, _, err := flateCompress(stencil, -1)
		if err != nil {
			return nil, 0, 0, false, fmt.Errorf("%w: compressing the stencil mask: %w", ErrImageNotConverted, err)
		}
		return compressed, plane.Width, plane.Height, true, nil
	}
}

// rewriteMasks fixes the masks of a converted image, whose dictionary dict
// is a copy carrying the source's /SMask and /Mask.
//
// A soft mask with /Matte is copied with the matte converted, its encoded
// samples kept: the matte is in the parent image's colour space (ISO
// 32000-1, 11.6.5.3, Table 146). The source's mask object is not edited,
// since another image may share it.
//
// A colour-key /Mask names ranges of the source's raw samples (8.9.6.4),
// which no longer exist. The image's /SMask overrides it (Table 89), so with
// one present it is dropped. Otherwise it becomes the stencil mask it
// describes, an explicit mask (8.9.6.3), which every PDF version since 1.3
// reads and PDF/A-1 permits, where a soft mask would need PDF 1.4. key
// builds that stencil from the source's samples.
func (im *Images) rewriteMasks(ctx context.Context, dict ast.PdfDict, matte *matteData, matteTarget []float64, key colourKey) error {
	if matte != nil {
		md := maps.Clone(matte.mask.Dict)
		arr := make(ast.PdfArray, len(matteTarget))
		for i, v := range matteTarget {
			arr[i] = ast.PdfReal(v)
		}
		md["Matte"] = arr
		copied := matte.mask
		copied.Dict = md
		dict["SMask"] = im.alloc.Alloc(copied)
	}
	obj, ok := dict["Mask"]
	if !ok {
		return nil
	}
	resolved, err := document.ResolveObject(ctx, im.doc, obj)
	if err != nil {
		return fmt.Errorf("%w: its /Mask: %w", ErrImageNotConverted, err)
	}
	ranges, isKey := resolved.(ast.PdfArray)
	if !isKey {
		// A stencil /Mask is a shape, which the conversion keeps.
		return nil
	}
	if _, hasSMask := dict["SMask"]; hasSMask {
		delete(dict, "Mask")
		return nil
	}
	keys := make([]int, len(ranges))
	for i, v := range ranges {
		n, err := document.ResolveInt(ctx, im.doc, v)
		if err != nil {
			return fmt.Errorf("%w: colour-key range %d: %w", ErrImageNotConverted, i, err)
		}
		keys[i] = intconv.Clamp(n)
	}
	compressed, width, height, masked, err := key(keys)
	if err != nil {
		return err
	}
	if !masked {
		// No sample falls in the ranges: the key masks nothing.
		delete(dict, "Mask")
		return nil
	}
	dict["Mask"] = im.alloc.Alloc(ast.NewStream(ast.PdfDict{
		"Type":             ast.PdfName("XObject"),
		"Subtype":          ast.PdfName("Image"),
		"Width":            ast.PdfInt(width),
		"Height":           ast.PdfInt(height),
		"ImageMask":        ast.PdfBool(true),
		"BitsPerComponent": ast.PdfInt(1),
		"Filter":           ast.PdfName("FlateDecode"),
	}, compressed))
	return nil
}

// packStencil packs an opacity plane as the samples of a stencil mask, one
// bit a pixel, rows padded to a byte: under the default /Decode [0 1] a 1
// masks the image out and a 0 lets it paint (ISO 32000-1, 8.9.6.3). It
// reports whether any pixel is masked.
func packStencil(plane *imgpaint.Alpha) ([]byte, bool) {
	rowBytes := (plane.Width + 7) / 8
	out := make([]byte, rowBytes*plane.Height) // fits int: rowBytes <= Width, so rowBytes*Height <= len(plane.A) = W*H
	masked := false
	for y := range plane.Height {
		for x := range plane.Width {
			if plane.A[y*plane.Width+x] == 0 {
				out[y*rowBytes+x/8] |= 0x80 >> (x % 8)
				masked = true
			}
		}
	}
	return out, masked
}

// recordSize adds a converted image's encoded sizes to the report.
func (im *Images) recordSize(ctx context.Context, stream ast.PdfStream, filterName ast.PdfName, after int) {
	before, err := stream.Bytes(ctx)
	if err != nil {
		before = nil
	}
	e := im.report.Encoded[string(filterName)]
	e.Images++
	e.Before += int64(len(before))
	e.After += int64(after)
	im.report.Encoded[string(filterName)] = e
}

// pixelConverter converts the pixels of one image.
type pixelConverter struct {
	conv     Converter
	raw      rawSamples
	dec      []float64
	maps     [][]float64
	tc       int
	outBytes int

	matte       *matteData
	matteTarget []float64

	// The scratch and the memo [pixelConverter.start] sets up, which
	// [pixelConverter.convertRow] keeps from one row to the next.
	in       []float64
	res      []float64
	values   []uint32
	useMemo  bool
	shift    int
	memoKeys []uint64
	memoVals []byte
}

// run returns the converted samples, rows of width x tc components at
// outBytes bytes each.
func (p *pixelConverter) run(ctx context.Context) ([]byte, error) {
	r := p.raw
	pixelBytes := p.tc * p.outBytes
	size, ok := intconv.Mul(r.width, r.height, pixelBytes)
	if !ok {
		return nil, fmt.Errorf("%dx%d pixels of %d bytes past the platform's int", r.width, r.height, pixelBytes)
	}
	out := make([]byte, size)
	p.start()
	rowBytes := r.rowBytes()
	for y := range r.height {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.convertRow(out[y*r.width*pixelBytes:(y+1)*r.width*pixelBytes], r.data[y*rowBytes:(y+1)*rowBytes], y) // fits int: y*width*pixelBytes < len(out) = width*height*pixelBytes, allocated above
	}
	return out, nil
}

// start sets up the scratch and the memo of the conversion. The memo only
// remembers conversions, so the result is the same whatever it holds.
func (p *pixelConverter) start() {
	r := p.raw
	pixelBytes := p.tc * p.outBytes
	p.in = make([]float64, r.comps)
	p.res = make([]float64, p.tc)
	p.values = make([]uint32, r.comps)
	// A pixel of fewer than 64 bits of samples is its own memo key; the
	// preblended samples of a matted image depend on its opacity too, so it
	// is converted pixel by pixel.
	p.useMemo = p.matte == nil && r.comps*r.bpc < 64 // fits int: comps <= 32 (maxImageComponents), bpc <= 16 (readRawSamples)
	// The slot is the top shift bits of the hash.
	p.shift = 64
	if p.useMemo {
		slotBits := min(memoBits, bits.Len64(uint64(r.width)*uint64(r.height)-1)) //nolint:gosec // width and height are positive.
		p.shift -= slotBits
		p.memoKeys = make([]uint64, 1<<slotBits)
		p.memoVals = make([]byte, (1<<slotBits)*pixelBytes) // fits int: slotBits <= memoBits (16), pixelBytes = tc*outBytes <= 64
	}
}

// convertRow converts row y of the raw samples, row, into dst, width x tc
// components at outBytes bytes each. [pixelConverter.start] runs first.
func (p *pixelConverter) convertRow(dst, row []byte, y int) {
	r := p.raw
	pixelBytes := p.tc * p.outBytes // fits int: tc <= 32 (NewImages), outBytes <= 2
	for x := range r.width {
		var key uint64
		for c := range r.comps {
			p.values[c] = r.sample(row, x*r.comps+c)
			key = key<<r.bpc | uint64(p.values[c])
		}
		px := dst[x*pixelBytes : (x+1)*pixelBytes]
		if p.useMemo {
			// The key is stored plus one so the zero key is told from
			// an empty slot.
			slot := int((key * memoMultiplier) >> p.shift) //nolint:gosec // fits int: below 1 << memoBits.
			if p.memoKeys[slot] == key+1 {
				copy(px, p.memoVals[slot*pixelBytes:(slot+1)*pixelBytes]) // fits int: slot < 1<<memoBits (65536), pixelBytes <= 64
				continue
			}
			p.convertPixel(p.values, p.in, p.res, y*r.width+x)
			p.quantize(p.res, px)
			p.memoKeys[slot] = key + 1
			copy(p.memoVals[slot*pixelBytes:], px) // fits int: slot < 1<<memoBits (65536), pixelBytes <= 64
			continue
		}
		p.convertPixel(p.values, p.in, p.res, y*r.width+x)
		p.quantize(p.res, px)
	}
}

// convertPixel converts the raw samples values of pixel i into res.
func (p *pixelConverter) convertPixel(values []uint32, in, res []float64, i int) {
	top := float64(int(1)<<p.raw.bpc - 1)
	for c, v := range values {
		if p.maps != nil {
			in[c] = p.maps[c][v]
		} else {
			lo, hi := p.dec[2*c], p.dec[2*c+1]
			in[c] = lo + float64(v)*(hi-lo)/top
		}
	}
	if p.matte == nil || p.matte.alpha == nil {
		p.conv.Convert(in, res)
		return
	}
	// ISO 32000-1, 11.6.5.3: a preblended sample is c' = m + a(c - m).
	// The colour is recovered, converted, and blended again with the
	// converted matte, so the result is preblended in the target.
	a := float64(p.matte.alpha[i]) / 255
	m := p.matte.color
	for c := range in {
		if a > 0 {
			in[c] = m[c] + (in[c]-m[c])/a
		} else {
			in[c] = m[c]
		}
	}
	p.conv.Convert(in, res)
	for c := range res {
		res[c] = p.matteTarget[c] + float64(a*(res[c]-p.matteTarget[c]))
	}
}

// quantize writes target components on [0, 1] as samples of outBytes bytes,
// big-endian (ISO 32000-1, 8.9.3), clipping to the range.
func (p *pixelConverter) quantize(res []float64, dst []byte) {
	for c, v := range res {
		v = min(max(v, 0), 1)
		if math.IsNaN(v) {
			v = 0
		}
		if p.outBytes == 2 {
			binary.BigEndian.PutUint16(dst[2*c:], uint16(math.Round(v*65535)))
			continue
		}
		dst[c] = byte(math.Round(v * 255))
	}
}

// convertJPXColour converts a JPXDecode image that takes its colour from its
// own data (ISO 32000-1, 7.4.9). Its samples are read through the image
// decoder, which colour-manages that data to sRGB, and converted from sRGB,
// at 8 bits a component.
func (im *Images) convertJPXColour(ctx context.Context, label ast.PdfName, stream ast.PdfStream, resources, page ast.PdfDict, inline bool) (ast.PdfStream, ImageOutcome, error) {
	dict := stream.Dict
	if inline && im.cfg.InlineSpace == nil {
		return stream, ImageUnchanged, fmt.Errorf("%w: an inline image cannot name the target space", ErrImageNotConverted)
	}
	width, height, err := im.dimensions(ctx, dict)
	if err != nil {
		return stream, ImageUnchanged, err
	}
	ctx, release, err := limits.HoldImage(ctx, int64(width), int64(height), limits.ReencodeCost)
	if err != nil {
		return stream, ImageUnchanged, err
	}
	defer release()
	dataMask, err := im.readSMaskInData(ctx, stream, width, height)
	if err != nil {
		return stream, ImageUnchanged, err
	}
	// The decoder undoes a /Matte against the JPEG 2000 data's own colour,
	// and a /Mask colour key compares samples in it: neither carries over
	// to sRGB exactly.
	if sm, err := document.ResolveStream(ctx, im.doc, dict["SMask"]); err == nil && sm.Dict != nil {
		if _, ok := sm.Dict["Matte"]; ok {
			return stream, ImageUnchanged, fmt.Errorf("%w: a JPEG 2000 image in its own colour space with a matted soft mask", ErrImageNotConverted)
		}
	}
	if m, err := document.ResolveObject(ctx, im.doc, dict["Mask"]); err == nil {
		if _, isKey := m.(ast.PdfArray); isKey {
			return stream, ImageUnchanged, fmt.Errorf("%w: a JPEG 2000 image in its own colour space with a colour-key mask", ErrImageNotConverted)
		}
	}
	// The decoder applies the data's soft mask as it reads it, with the
	// colour straight: premultiplication is undone on the data's values,
	// before the data's colour is read. The data's colour reaches sRGB under
	// the rendering intent and black point compensation of the graphics
	// state the image is painted under, as the renderer decodes it (ISO
	// 32000-1, 8.6.5.8 and 8.9.5, Table 89 /Intent): a copy painted under a
	// state of its own ([session.variantCopy]) is decoded under that state.
	img, err := im.decodePainted(ctx, label, stream, resources, page)
	if err != nil {
		return stream, ImageUnchanged, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	if b := img.Bounds(); b.Dx() != width || b.Dy() != height {
		return stream, ImageUnchanged, fmt.Errorf("%w: the decoded image is %dx%d, not %dx%d", ErrImageNotConverted, b.Dx(), b.Dy(), width, height)
	}
	b := img.Bounds()
	samples := make([]byte, 0, width*height*3) // fits int: width*height <= MaxImagePixels <= MaxInt/4, checked by dimensions
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			samples = append(samples, c.R, c.G, c.B)
		}
	}
	conv, err := im.cfg.Colors.Converter(ctx, srgbSpace(), nil, nil, im.imageIntent(ctx, dict))
	if err != nil {
		return stream, ImageUnchanged, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	raw := rawSamples{data: samples, width: width, height: height, comps: 3, bpc: 8, rows: height}
	dec := unitRanges(3)
	px := pixelConverter{conv: conv, raw: raw, dec: dec, maps: decodeMaps(dec, 3, 8), tc: im.cfg.Components, outBytes: 1}
	out, err := px.run(ctx)
	if err != nil {
		return stream, ImageUnchanged, err
	}
	encoded, parms, outFilter, err := im.encodeImage(ctx, out, width, height, px.tc, 8, "JPXDecode", im.jpegSource(ctx, stream, "JPXDecode"))
	if err != nil {
		return stream, ImageUnchanged, err
	}
	newDict := maps.Clone(dict)
	for _, key := range sampleEntries {
		delete(newDict, key)
	}
	newDict["ColorSpace"] = im.cfg.Space
	if inline {
		newDict["ColorSpace"] = im.cfg.InlineSpace
	}
	newDict["BitsPerComponent"] = ast.PdfInt(8)
	newDict["Filter"] = outFilter
	if parms != nil {
		newDict["DecodeParms"] = parms
	}
	if err := im.attachDataMask(newDict, dataMask, width, height); err != nil {
		return stream, ImageUnchanged, err
	}
	im.recordSize(ctx, stream, "JPXDecode", len(encoded))
	return ast.NewStream(newDict, encoded), ImageConverted, nil
}

// convertToIndexed converts an image of one component at 8 bits or fewer a
// sample, a greyscale scan or a one-colorant tint, by writing its samples as
// indices into a colour table of the target (ISO 32000-1, 8.6.6.3): entry i
// is the conversion of what sample value i stands for under the image's
// /Decode, which the table then carries. At most 256 colours exist, so the
// table holds every one exactly, and the samples, their filters and their
// masks are kept as encoded: a JBIG2 or CCITT scan stays one bit a pixel
// rather than growing to 8 bits a component of the target. A colour-key
// /Mask compares the same raw samples, which are unchanged (8.9.6.4).
//
// It reports false, to convert pixel by pixel, for a DCTDecode or JPXDecode
// image, whose codestream rather than its dictionary says how many
// components it has, and for one whose soft mask has a /Matte, which is in
// the image's own space. readable reports why the samples do not decode,
// or nil when they do.
func (im *Images) convertToIndexed(ctx context.Context, stream ast.PdfStream, sp imageSpace, resources, page ast.PdfDict, inline bool, filterName ast.PdfName, bpc int, readable func() error) (ast.PdfStream, bool, error) {
	dict := stream.Dict
	if sp.comps != 1 || bpc > 8 || filterName == "DCTDecode" || filterName == "JPXDecode" {
		return stream, false, nil
	}
	switch bpc {
	case 1, 2, 4, 8:
	default:
		return stream, false, nil
	}
	if sm, err := document.ResolveStream(ctx, im.doc, dict["SMask"]); err == nil && sm.Dict != nil {
		if _, matted := sm.Dict["Matte"]; matted {
			return stream, false, nil
		}
	}
	// The samples are kept, but only samples that decode are: what the
	// pixel path refuses, this path refuses too.
	if err := readable(); err != nil {
		return stream, false, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	target := im.cfg.Space
	if inline {
		target = im.cfg.InlineSpace
	}
	conv, err := im.cfg.Colors.Converter(ctx, sp.obj, resources, page, im.imageIntent(ctx, dict))
	if err != nil {
		return stream, false, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	entries := 1 << bpc
	values := decodeMaps(imageDecode(ctx, im.doc, dict, 1, sp.decodeDefault(bpc)), 1, bpc)[0]
	tc := im.cfg.Components
	table := make([]byte, entries*tc) // fits int: entries = 1<<bpc <= 256, tc <= 32 (NewImages)
	res := make([]float64, tc)
	for i, v := range values {
		conv.Convert([]float64{v}, res)
		for c, r := range res {
			r = min(max(r, 0), 1)
			if math.IsNaN(r) {
				r = 0
			}
			table[i*tc+c] = byte(math.Round(r * 255))
		}
	}
	out := stream
	out.Dict = maps.Clone(dict)
	delete(out.Dict, "Decode")
	out.Dict["ColorSpace"] = ast.PdfArray{familyIndexed, target, ast.PdfInt(entries - 1), ast.PdfString(table)}
	encoded, err := stream.Bytes(ctx)
	if err != nil {
		return stream, false, fmt.Errorf("%w: %w", ErrImageNotConverted, err)
	}
	im.recordSize(ctx, stream, filterName, len(encoded))
	return out, true, nil
}
